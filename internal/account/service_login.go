// The use cases of the login: logging in, the first administrator and the end of an impersonation.

package account

import (
	"context"
	"errors"
	"maps"

	"respawn/internal/auth"
	"respawn/internal/credentials"
	"respawn/internal/messages"
	"respawn/internal/readablecode"
	"respawn/web"
)

// maxLoginChecks is how often one login checks the password when the account changes meanwhile. The second time it sees
// what the change has left; one more covers another change in between.
const maxLoginChecks = 3

// loginSubmission is the login form as the service needs it.
type loginSubmission struct {
	Email        string // as typed, without surrounding spaces
	Password     string
	Code         string // one-time code as typed, "" = none; of Respawn in the second step, otherwise of Keycloak
	ClientIP     string
	KnownDevices string // value of the cookie, see AddKnownAccount
}

// LogIn checks the credentials of the typed address (local or in the background against Keycloak, see
// internal/credentials) and calls startSession for the login they are good for, with the proofs for
// auth.Sessions.Login. Creating the session uses up a one-time code of Respawn. Failed attempts are counted per address and client network and, with a larger limit, per network
// alone; a known device has attempts of its own (see loginGuard). Errors: ratelimit.ErrTooManyRunning, ratelimit.ErrTooManyBusy,
// ratelimit.ErrTooManyAttempts, those of credentials.Authenticate and those of startSession; credentials.ErrBusy if the
// visitor is gone. After secondfactor.ErrCodeMissing the same login is checked from the beginning once the code is there (SealLoginStep), so
// whatever changes in between counts.
func (s *Service) LogIn(ctx context.Context, submission loginSubmission,
	startSession func(login credentials.Login) error) (credentials.Login, error) {
	var login credentials.Login
	isKnownDevice := s.isKnownDevice(submission.KnownDevices, submission.Email)
	attempt := credentials.LoginAttempt{Email: submission.Email, Password: submission.Password, Code: submission.Code, IsKnownDevice: isKnownDevice}
	ctx = auth.WithPasswordCheckAccount(ctx, submission.Email, isKnownDevice)
	guarded := guardedLogin{email: submission.Email, clientIP: submission.ClientIP, isKnownDevice: isKnownDevice, mayAskKeycloak: s.credentials.IsKeycloakEnabled()}
	err := s.loginGuard.attempt(ctx, guarded, func() (err error) {
		// The account may change between the check and the session. If its password is another one now, checking again
		// refuses this one like any wrong password. But it may also be a second login of the same person that has just
		// moved the password to Keycloak or renewed the copy: then this one is still right. The same goes for the one-time code of
		// Respawn, which is still valid without a session: used by another login meanwhile it is wrong the next time, and after the app was removed
		// it takes none. After a one-time code has gone to Keycloak none of these errors comes back, because that one is used up
		// (credentials.ErrChangedAfterCode)
		for range maxLoginChecks {
			if login, err = s.credentials.Authenticate(ctx, attempt); err == nil {
				err = login.SessionError(startSession(login))
				if err != nil && ctx.Err() != nil {
					return credentials.ErrBusy // the visitor left while the account moved to Keycloak: no error for the log
				}
			}
			if !errors.Is(err, auth.ErrPasswordChanged) && !errors.Is(err, auth.ErrNotFound) && !errors.Is(err, auth.ErrSecondFactorChanged) {
				return err
			}
		}
		return err
	})
	return login, err
}

// CountRecoveryCodes returns how many recovery codes are left after a login that has used one up; isKnown is false for every other
// login. The login does not depend on it: a failure is only logged.
func (s *Service) CountRecoveryCodes(ctx context.Context, login credentials.Login) (remaining int, isKnown bool) {
	if !login.SecondFactor.IsRecoveryCode() {
		return 0, false
	}
	status, err := s.secondFactor.LoadStatus(ctx, login.User.ID)
	if err != nil {
		s.log.Warn("counting the recovery codes after a login failed", "user_id", login.User.ID, "error", err)
	}
	if status == nil { // also if the code was removed at this moment
		return 0, false
	}
	return status.RecoveryCodeCount, true
}

// IsKeycloakEnabled reports whether Keycloak checks passwords; then a refused login may only lack a one-time code of Keycloak.
func (s *Service) IsKeycloakEnabled() bool { return s.credentials.IsKeycloakEnabled() }

// IsPasswordResetAvailable reports whether the login page offers "Passwort vergessen?": only with mail server and
// public address, the same condition as internal/passwordreset.
func (s *Service) IsPasswordResetAvailable() bool {
	return s.confirmation.IsAvailable() && s.confirmation.HasPublicURL()
}

// AnnounceSetup writes the setup code to the log as long as there is no account. The app calls it once per start, after
// everything that reads data or templates has worked.
//
// Secrets otherwise never go to the log. This one has to: before the first account there is no other way to reach only the
// person who runs the server. It is of use only until there is an account, and every start brings a new one.
func (s *Service) AnnounceSetup(ctx context.Context) error {
	hasAccounts, err := s.HasAccounts(ctx)
	if err != nil {
		return err
	}
	if !hasAccounts {
		s.log.Warn("no users yet – initial setup at /setup", "setup_code", s.setupCode)
	}
	return nil
}

// firstAdminSubmission is the form of the initial setup as the service needs it.
type firstAdminSubmission struct {
	Input       auth.UserInput
	FieldErrors web.FieldErrors // what is wrong with Input
	SetupCode   string          // as typed
}

// CreateFirstAdmin creates the first administrator and returns the ID. Only the setup code of this process allows it: otherwise
// whoever finds a new installation first would own it. It is checked before the password is hashed, so a stranger cannot
// occupy the places for that. The table is locked, so two simultaneous calls cannot both create an account.
// Errors: web.FieldErrors, auth.ErrSetupDone if there is an account already, credentials.ErrBusy.
func (s *Service) CreateFirstAdmin(ctx context.Context, submission firstAdminSubmission) (int64, error) {
	// 1. The code, together with the other fields, so that the page shows everything at once
	fieldErrors := web.FieldErrors{}
	maps.Copy(fieldErrors, submission.FieldErrors)
	if readablecode.Normalize(submission.SetupCode) == "" {
		fieldErrors["setup_code"] = messages.Text("account.setup_code_missing")
	} else if !isSetupCodeCorrect(s.setupCode, submission.SetupCode) {
		s.log.Warn("initial setup refused", "reason", "wrong setup code")
		fieldErrors["setup_code"] = messages.Text("account.setup_code_wrong")
	}
	if len(fieldErrors) > 0 {
		return 0, fieldErrors
	}

	// 2. The account
	userID, err := s.credentials.CreateFirstAdmin(ctx, submission.Input)
	if err != nil {
		return 0, err
	}
	s.log.Info("initial setup completed", "email", submission.Input.Email)
	return userID, nil
}

// EndImpersonation ends the impersonation of currentUser; the session goes on as the real user.
func (s *Service) EndImpersonation(ctx context.Context, currentUser *auth.CurrentUser) error {
	if err := s.users.EndImpersonation(ctx, currentUser.SessionHash()); err != nil {
		return err
	}
	s.log.Info("impersonation ended", "by", currentUser.Impersonator.ID, "by_nickname", currentUser.Impersonator.Nickname,
		"target_id", currentUser.ID, "target_nickname", currentUser.Nickname)
	return nil
}
