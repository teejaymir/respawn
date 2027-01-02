// The login rule: where a password is checked. What needs the account behind a Keycloak user is in
// authenticate_keycloak.go, how accounts and passwords move there in move_to_keycloak.go.

package credentials

import (
	"context"
	"errors"
	"time"

	"respawn/internal/auth"
	"respawn/internal/detach"
	"respawn/internal/keycloak"
	"respawn/internal/textcheck"
)

// keycloakQuestionTimeout is how long asking Keycloak about a password may take, with connecting to it. It is more than the time limits of
// the Keycloak client allow together, so a slow answer ends there and not here.
const keycloakQuestionTimeout = 30 * time.Second

// Login is the result of a login that was accepted.
type Login struct {
	User auth.User
	// Proof ties the session to the password that was checked (auth.Sessions.Login).
	Proof auth.PasswordProof
	// SecondFactor is what the session remembers about the second factor. Creating the session uses up a code that Respawn has checked.
	SecondFactor auth.SecondFactorProof
	isCodeSent   bool // see LoginAttempt
}

// SessionError turns err, with which creating the session of this login has failed, into the error of the login. As with those of
// Authenticate the caller checks once more after auth.ErrNotFound and auth.ErrPasswordChanged, and also after auth.ErrSecondFactorChanged, but not
// once a one-time code has gone to Keycloak. The password was right by then, so ErrChangedAfterCode tells nobody else about the account.
func (login Login) SessionError(err error) error {
	if login.isCodeSent && (errors.Is(err, auth.ErrNotFound) || errors.Is(err, auth.ErrPasswordChanged) || errors.Is(err, auth.ErrSecondFactorChanged)) {
		return ErrChangedAfterCode
	}
	return err
}

// Authenticate checks e-mail, password and, where Keycloak or Respawn asks for one, the one-time code, and returns the account. Errors:
// ErrInvalidCredentials (also as ErrUnknownDuringOutage or ErrChangedAfterCode), ErrUserInactive, ErrEmailNotConfirmed, ErrAccountNotReady,
// ErrUnavailable, ErrBusy or an internal error. After the right password also secondfactor.ErrCodeMissing (or ErrCodeMissingAfterRefusal) and
// secondfactor.ErrWrongCode: the account has a code of its own in Respawn. auth.ErrNotFound and auth.ErrPasswordChanged mean
// that the account was deleted or got another local hash (or address) while its password was checked. That may as well be another
// login of the same person that moved or refreshed the hash, so the caller asks once more. Not after a one-time code has gone
// to Keycloak: then it is ErrChangedAfterCode or ErrInvalidCredentials. The caller
// (account.Service.LogIn) has already passed the login lockout, so every call to Keycloak below happens only for
// attempts that are still allowed.
func (s *Service) Authenticate(ctx context.Context, attempt LoginAttempt) (Login, error) {
	login, err := s.authenticate(ctx, &attempt)
	if err != nil {
		return Login{}, attempt.end(finishRefusal(ctx, attempt.Password, err))
	}
	// The steps below refuse an unconfirmed account before anything moves to Keycloak; this
	// last check covers every path at once
	if login.User.IsAwaitingEmailConfirmation() {
		return Login{}, ErrEmailNotConfirmed
	}
	login.isCodeSent = attempt.isCodeSent
	return login, nil
}

// authenticate is the login rule, step by step (see Authenticate). Whoever refuses a login below has either checked the password here, which
// takes a place for hashing, or returns errRefusedUnhashed. Whoever finds the password right asks for the own code of the account
// (requireOwnCode) before anything else happens: without it nobody learns more about the account than that, and a login changes nothing. That the
// password is right is the one thing the second step of the login tells, so a refusal for the code alone needs no place for hashing.
func (s *Service) authenticate(ctx context.Context, attempt *LoginAttempt) (Login, error) {
	settings, isEnabled := s.currentSettings()

	// 1. Find the account by e-mail address. Unknown address: step 5.
	user, err := s.users.FindUserByEmail(ctx, attempt.Email)
	if errors.Is(err, auth.ErrNotFound) {
		return s.authenticateUnknownEmail(ctx, attempt, settings, isEnabled)
	}
	if err != nil {
		return Login{}, err
	}

	// 2. First administrator or Keycloak switched off: only the local password counts.
	// The first administrator is the emergency door and must work when Keycloak is down.
	if user.IsFirstAdmin || !isEnabled {
		return s.authenticateLocally(ctx, user, attempt)
	}

	// 3. Linked account: Keycloak decides.
	if user.KeycloakSubject != "" {
		return s.authenticateLinked(ctx, user, attempt, settings)
	}

	// 4. Local account while Keycloak is on.
	return s.authenticateLocalAccount(ctx, user, attempt, settings)
}

// authenticateLocally is step 2: checks the local password and then the own code. Both are checked
// before the active flag, so a locked account does not reveal itself to strangers.
func (s *Service) authenticateLocally(ctx context.Context, user auth.User, attempt *LoginAttempt) (Login, error) {
	proof, isCorrect, err := s.verifyLocalPassword(ctx, user.ID, attempt.Password)
	if err != nil {
		return Login{}, err
	}
	if !isCorrect {
		return Login{}, ErrInvalidCredentials
	}
	secondFactor, err := s.requireOwnCode(ctx, user, attempt)
	if err != nil {
		return Login{}, err
	}
	if !user.IsActive {
		return Login{}, ErrUserInactive
	}
	// Before step 4c: an unconfirmed account must not be moved to Keycloak, where it could
	// log in to other apps
	if user.IsAwaitingEmailConfirmation() {
		return Login{}, ErrEmailNotConfirmed
	}
	return s.recordLogin(ctx, user, proof, secondFactor)
}

// recordLogin is the last step of every accepted login: it stores the moment, unless the password was replaced meanwhile. secondFactor is
// what the way to it has proven besides the password. Without the own code of the account it would be of no use: no session is created then.
func (s *Service) recordLogin(ctx context.Context, user auth.User, proof auth.PasswordProof, secondFactor auth.SecondFactorProof) (Login, error) {
	if err := s.users.RecordLogin(ctx, user.ID, proof); err != nil {
		return Login{}, err
	}
	return Login{User: user, Proof: proof, SecondFactor: secondFactor}, nil
}

// authenticateLinked is step 3: the account is linked to a Keycloak user.
func (s *Service) authenticateLinked(ctx context.Context, user auth.User, attempt *LoginAttempt, settings keycloak.Settings) (Login, error) {
	// 3a. Ask Keycloak, with the proof loaded before. If it cannot be reached, a local copy of the password is the fallback.
	questionContext, cancel := detach.FromRequest(ctx, keycloakQuestionTimeout)
	defer cancel()
	client, err := s.keycloakClient(questionContext)
	if err != nil {
		return s.fallBackToLocalCopy(ctx, user, attempt)
	}
	proof, err := s.loadCopyProof(questionContext, user)
	if err != nil {
		return Login{}, err
	}
	identity, err := client.Authenticate(questionContext, attempt.Email, attempt.Password, attempt.sendCode())

	switch {
	case err == nil:
		return s.acceptLinked(ctx, client, user, identity, attempt, proof, settings)

	case errors.Is(err, keycloak.ErrInvalidCredentials):
		// 3c/3d. Keycloak says no. Without a local password that is final.
		if !user.HasLocalPassword {
			return Login{}, errRefusedUnhashed
		}
		return s.moveLocalPasswordToKeycloak(ctx, client, user, attempt, settings)

	case errors.Is(err, keycloak.ErrAccountDisabled):
		// Keycloak says so only after the right password
		if _, err := s.requireOwnCode(ctx, user, attempt); err != nil {
			return Login{}, err
		}
		// A self-registration waiting for its confirmation is disabled in Keycloak on purpose
		// (Register); it gets the hint to confirm, not "locked". This tells no more than
		// "locked" already does for disabled accounts.
		if user.IsAwaitingEmailConfirmation() {
			return Login{}, ErrEmailNotConfirmed
		}
		return Login{}, ErrUserInactive

	case errors.Is(err, keycloak.ErrAccountNotReady): // only after the right password as well
		if _, err := s.requireOwnCode(ctx, user, attempt); err != nil {
			return Login{}, err
		}
		s.log.Warn("keycloak account is not fully set up", "user_id", user.ID)
		return Login{}, ErrAccountNotReady
	}

	// 3e. Keycloak unreachable or misconfigured: use the local copy if there is one
	s.log.Warn("keycloak login failed", "user_id", user.ID, "error", err)
	if errors.Is(err, keycloak.ErrRequestRefused) && !user.HasLocalPassword {
		// No outage: Keycloak cannot take what was typed, so it is a wrong password
		return Login{}, errRefusedUnhashed
	}
	return s.fallBackToLocalCopy(ctx, user, attempt)
}

// acceptLinked is step 3b: Keycloak accepted the password.
func (s *Service) acceptLinked(ctx context.Context, client *keycloak.Client, user auth.User, identity keycloak.Identity, attempt *LoginAttempt,
	proof auth.PasswordProof, settings keycloak.Settings) (Login, error) {
	// The subject must be the linked one, otherwise somebody else's Keycloak account uses this e-mail address
	if identity.Subject != user.KeycloakSubject {
		s.log.Warn("keycloak subject mismatch", "user_id", user.ID,
			"stored_subject", user.KeycloakSubject, "token_subject", identity.Subject)
		return Login{}, errRefusedUnhashed
	}
	secondFactor, err := s.requireCodeUnlessProven(ctx, user, attempt, s.proofFromKeycloak(ctx, client, identity))
	if err != nil {
		return Login{}, err
	}
	// The local active flag (and a missing confirmation) always wins over Keycloak
	if !user.IsActive {
		return Login{}, ErrUserInactive
	}
	if user.IsAwaitingEmailConfirmation() {
		return Login{}, ErrEmailNotConfirmed
	}
	if proof, err = s.refreshLocalCopyAtLogin(ctx, user, attempt.Password, proof, settings); err != nil {
		return Login{}, err
	}
	s.makeUpForConfirmation(ctx, user, keycloak.StoredEmail{Address: identity.Email, IsVerified: identity.IsEmailVerified})
	return s.recordLogin(ctx, user, proof, secondFactor)
}

// makeUpForConfirmation passes a confirmed address on that is not verified in Keycloak: it was gone when the address was
// confirmed, and without the account synchronisation nobody else does it. stored is what Keycloak has for the account. Only for
// exactly this address, another one has not been proven. The login does not depend on it: a failure is only logged. An account
// that is still disabled in Keycloak does not get this far, there it takes an administrator.
func (s *Service) makeUpForConfirmation(ctx context.Context, user auth.User, stored keycloak.StoredEmail) {
	if !user.IsEmailConfirmed() || stored.IsVerified || !auth.IsSameEmail(stored.Address, user.Email) {
		return
	}
	if err := s.ConfirmEmailInKeycloak(ctx, user.ID); err != nil && !errors.Is(err, ErrUnavailable) { // that one is logged already
		s.log.Warn("keycloak: passing the confirmed e-mail address on failed", "user_id", user.ID, "error", err)
	}
}

// refreshLocalCopyAtLogin brings the local copy in line with the password Keycloak just accepted and returns the proof
// that holds afterwards. A copy that fits already stays: written again it would get another salt, and a second login at
// the same moment would take it for a new password. A failure is only a warning: the login is valid, and the next one
// tries again. The only errors are auth.ErrPasswordChanged and auth.ErrNotFound.
func (s *Service) refreshLocalCopyAtLogin(ctx context.Context, user auth.User, password string, proof auth.PasswordProof,
	settings keycloak.Settings) (auth.PasswordProof, error) {
	refreshed, err := s.replaceOutdatedCopy(ctx, user, password, proof, settings)
	switch {
	case errors.Is(err, auth.ErrPasswordChanged), errors.Is(err, auth.ErrNotFound):
		return proof, err
	case err != nil:
		s.log.Warn("refreshing the local password copy failed", "user_id", user.ID, "error", err)
		return proof, nil
	}
	return refreshed, nil
}

// replaceOutdatedCopy is the work of refreshLocalCopyAtLogin: the copy is removed if copies are not kept or cannot hold the password,
// and written if it is missing or belongs to another password.
func (s *Service) replaceOutdatedCopy(ctx context.Context, user auth.User, password string, proof auth.PasswordProof,
	settings keycloak.Settings) (auth.PasswordProof, error) {
	canKeepCopy := auth.CanHashPassword(password) // Keycloak takes longer passwords than bcrypt
	if settings.KeepsLocalPasswords && !canKeepCopy {
		s.log.Warn("password from keycloak cannot be stored locally", "user_id", user.ID)
	}
	if !settings.KeepsLocalPasswords || !canKeepCopy {
		if !user.HasLocalPassword {
			return proof, nil
		}
		return s.dropLocalCopy(ctx, user, proof)
	}
	isUpToDate, err := proof.MatchesPassword(ctx, password)
	if err != nil || isUpToDate {
		return proof, translateBusy(err)
	}
	passwordHash, err := hashPassword(ctx, password)
	if err != nil {
		return proof, err
	}
	return s.users.SetLocalPassword(ctx, user.ID, passwordHash, proof)
}

// fallBackToLocalCopy is step 3e: with a local copy of the password the login is checked
// locally (that is what the copy is for), otherwise the login is not possible right now. Keycloak has been asked by then, so
// hanging up does not save the attempt.
func (s *Service) fallBackToLocalCopy(ctx context.Context, user auth.User, attempt *LoginAttempt) (Login, error) {
	if !user.HasLocalPassword {
		return Login{}, ErrUnavailable
	}
	login, err := s.authenticateLocally(ctx, user, attempt)
	return login, refuseIfAborted(ctx, err)
}

// authenticateLocalAccount is step 4: the account is not linked, not the first
// administrator, and Keycloak is switched on. Only team members have anything to do with
// Keycloak here; everybody else is checked locally, as if Keycloak were off.
func (s *Service) authenticateLocalAccount(ctx context.Context, user auth.User, attempt *LoginAttempt, settings keycloak.Settings) (Login, error) {
	// 4a. A team member without local password: only Keycloak can know the password (link by
	// verified e-mail). Without a team role nothing is linked; the local check of step 4b then
	// refuses like a wrong password, and "Passwort vergessen" sets a password.
	if !user.HasLocalPassword && user.BelongsInKeycloak() {
		return s.authenticateThroughKeycloak(ctx, &user, attempt, settings)
	}

	// 4b. Check the local password
	login, err := s.authenticateLocally(ctx, user, attempt)
	if err != nil {
		return Login{}, err
	}

	// 4c. Correct: move a team member to Keycloak. Best effort – the local login succeeded
	// already, so a Keycloak problem never blocks it. The password of anybody else never leaves
	// Respawn.
	if user.BelongsInKeycloak() {
		var checkedByKeycloak auth.SecondFactorProof
		login.Proof, checkedByKeycloak = s.moveAccountToKeycloak(ctx, user, attempt, login.Proof, settings)
		// The own code stays the proof: only then the session uses it up
		if login.SecondFactor.IsEmpty() {
			login.SecondFactor = checkedByKeycloak
		}
	}
	return login, nil
}

// authenticateUnknownEmail is step 5: no account has this e-mail address.
func (s *Service) authenticateUnknownEmail(ctx context.Context, attempt *LoginAttempt, settings keycloak.Settings, isEnabled bool) (Login, error) {
	// 5a. Keycloak off, or an address no account can have (NUL, broken UTF-8): refuse like a wrong password. Not with
	// errRefusedUnhashed: nobody was asked, so whoever leaves while waiting for a place goes uncounted, as at an account
	if !isEnabled || !textcheck.IsStorable(attempt.Email) {
		return Login{}, refuseLogin(ctx, attempt.Password)
	}
	// 5b. Keycloak may know the user (new user, or an account whose address changed there).
	// Without "allow new users" this still runs, because an address change must be followed;
	// creating the account is refused further down.
	login, err := s.authenticateThroughKeycloak(ctx, nil, attempt, settings)
	if !errors.Is(err, errNoAnswer) {
		return login, err
	}
	// 5c. Keycloak is down: answer like a wrong password of a local account
	if err := refuseIfAborted(ctx, refuseLogin(ctx, attempt.Password)); !errors.Is(err, ErrInvalidCredentials) {
		return Login{}, err
	}
	return Login{}, ErrUnknownDuringOutage
}
