// The use cases of the login: logging in, the first administrator and the end of an impersonation.

package account

import (
	"context"
	"errors"

	"respawn/internal/auth"
	"respawn/internal/credentials"
)

// maxLoginChecks is how often one login checks the password when the account changes meanwhile. The second time it sees
// what the change has left; one more covers another change in between.
const maxLoginChecks = 3

// LogIn checks the credentials of the typed address (local or in the background against Keycloak, see
// internal/credentials) for a visitor from clientIP, and calls startSession for the account they belong to, with the
// proof of the password for auth.Sessions.Login. Failed attempts are counted per address and client network and, with a larger limit, per network alone
// (see loginGuard). Errors: ratelimit.ErrTooManyRunning, ratelimit.ErrTooManyAttempts, those of
// credentials.Authenticate and those of startSession.
func (s *Service) LogIn(ctx context.Context, email, password, clientIP string,
	startSession func(userID int64, proof auth.PasswordProof) error) (auth.User, error) {
	var login credentials.Login
	err := s.loginGuard.attempt(email, clientIP, func() (err error) {
		// The account may change between the check and the session. If its password is another one now, checking again
		// refuses this one like any wrong password. But it may also be a second login of the same person that has just
		// moved the password to Keycloak or renewed the copy: then this one is still right
		for range maxLoginChecks {
			if login, err = s.credentials.Authenticate(ctx, email, password); err == nil {
				err = startSession(login.User.ID, login.Proof)
			}
			if !errors.Is(err, auth.ErrPasswordChanged) && !errors.Is(err, auth.ErrNotFound) {
				return err
			}
		}
		return err
	})
	return login.User, err
}

// IsPasswordResetAvailable reports whether the login page offers "Passwort vergessen?": only with mail server and
// public address, the same condition as internal/passwordreset.
func (s *Service) IsPasswordResetAvailable() bool {
	return s.confirmation.IsAvailable() && s.confirmation.HasPublicURL()
}

// CreateFirstAdmin creates the first administrator and returns the ID. The table is locked, so two
// simultaneous calls cannot both create one: auth.ErrSetupDone if there is an account already.
func (s *Service) CreateFirstAdmin(ctx context.Context, input auth.UserInput) (int64, error) {
	userID, err := s.credentials.CreateFirstAdmin(ctx, input)
	if err != nil {
		return 0, err
	}
	s.log.Info("initial setup completed", "email", input.Email)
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
