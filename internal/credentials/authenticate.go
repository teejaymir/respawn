// The login rule: where a password is checked. What needs the account behind a Keycloak user is in
// authenticate_keycloak.go, how accounts and passwords move there in move_to_keycloak.go.

package credentials

import (
	"context"
	"errors"

	"respawn/internal/auth"
	"respawn/internal/keycloak"
	"respawn/internal/textcheck"
)

// Login is the result of a login that was accepted.
type Login struct {
	User auth.User
	// Proof ties the session to the password that was checked (auth.Sessions.Login).
	Proof auth.PasswordProof
}

// Authenticate checks e-mail and password and returns the account. Errors:
// ErrInvalidCredentials (also as ErrUnknownDuringOutage), ErrUserInactive, ErrEmailNotConfirmed,
// ErrUnavailable, ErrBusy, ErrIncompleteIdentity or an internal error. auth.ErrNotFound and auth.ErrPasswordChanged mean
// that the account was deleted or got another local hash (or address) while its password was checked. That may as well be another
// login of the same person that moved or refreshed the hash, so the caller asks once more. The caller
// (account.Service.LogIn) has already passed the login lockout, so every call to Keycloak below happens only for
// attempts that are still allowed.
func (s *Service) Authenticate(ctx context.Context, email, password string) (Login, error) {
	login, err := s.authenticate(ctx, email, password)
	if err != nil {
		return Login{}, err
	}
	// The steps below refuse an unconfirmed account before anything moves to Keycloak; this
	// last check covers every path at once
	if login.User.IsAwaitingEmailConfirmation() {
		return Login{}, ErrEmailNotConfirmed
	}
	return login, nil
}

// authenticate is the login rule, step by step (see Authenticate).
func (s *Service) authenticate(ctx context.Context, email, password string) (Login, error) {
	settings, isEnabled := s.currentSettings()

	// 1. Find the account by e-mail address. Unknown address: step 5.
	user, err := s.users.FindUserByEmail(ctx, email)
	if errors.Is(err, auth.ErrNotFound) {
		return s.authenticateUnknownEmail(ctx, email, password, settings, isEnabled)
	}
	if err != nil {
		return Login{}, err
	}

	// 2. First administrator or Keycloak switched off: only the local password counts.
	// The first administrator is the emergency door and must work when Keycloak is down.
	if user.IsFirstAdmin || !isEnabled {
		return s.authenticateLocally(ctx, user, password)
	}

	// 3. Linked account: Keycloak decides.
	if user.KeycloakSubject != "" {
		return s.authenticateLinked(ctx, user, email, password, settings)
	}

	// 4. Local account while Keycloak is on.
	return s.authenticateLocalAccount(ctx, user, email, password, settings)
}

// authenticateLocally is step 2: checks the local password. The password is checked
// before the active flag, so a locked account does not reveal itself to strangers.
func (s *Service) authenticateLocally(ctx context.Context, user auth.User, password string) (Login, error) {
	proof, isCorrect, err := s.verifyLocalPassword(ctx, user.ID, password)
	if err != nil {
		return Login{}, err
	}
	if !isCorrect {
		return Login{}, ErrInvalidCredentials
	}
	if !user.IsActive {
		return Login{}, ErrUserInactive
	}
	// Before step 4c: an unconfirmed account must not be moved to Keycloak, where it could
	// log in to other apps
	if user.IsAwaitingEmailConfirmation() {
		return Login{}, ErrEmailNotConfirmed
	}
	return s.recordLogin(ctx, user, proof)
}

// recordLogin is the last step of every accepted login: it stores the moment, unless the password was replaced meanwhile.
func (s *Service) recordLogin(ctx context.Context, user auth.User, proof auth.PasswordProof) (Login, error) {
	if err := s.users.RecordLogin(ctx, user.ID, proof); err != nil {
		return Login{}, err
	}
	return Login{User: user, Proof: proof}, nil
}

// authenticateLinked is step 3: the account is linked to a Keycloak user.
func (s *Service) authenticateLinked(ctx context.Context, user auth.User, email, password string, settings keycloak.Settings) (Login, error) {
	// 3a. Ask Keycloak, with the proof loaded before. If it cannot be reached, a local copy of the password is the fallback.
	client, err := s.keycloakClient(ctx)
	if err != nil {
		return s.fallBackToLocalCopy(ctx, user, password)
	}
	proof, err := s.loadCopyProof(ctx, user)
	if err != nil {
		return Login{}, err
	}
	identity, err := client.Authenticate(ctx, email, password)

	switch {
	case err == nil:
		return s.acceptLinked(ctx, user, identity, password, proof, settings)

	case errors.Is(err, keycloak.ErrInvalidCredentials):
		// 3c/3d. Keycloak says no. Without a local password that is final.
		if !user.HasLocalPassword {
			return Login{}, ErrInvalidCredentials
		}
		return s.moveLocalPasswordToKeycloak(ctx, client, user, password, settings)

	case errors.Is(err, keycloak.ErrAccountDisabled):
		// A self-registration waiting for its confirmation is disabled in Keycloak on purpose
		// (Register); it gets the hint to confirm, not "locked". This tells no more than
		// "locked" already does for disabled accounts.
		if user.IsAwaitingEmailConfirmation() {
			return Login{}, ErrEmailNotConfirmed
		}
		return Login{}, ErrUserInactive

	case errors.Is(err, keycloak.ErrAccountNotReady):
		s.log.Warn("keycloak account is not fully set up", "user_id", user.ID)
		return Login{}, ErrUnavailable
	}

	// 3e. Keycloak unreachable or misconfigured: use the local copy if there is one
	s.log.Warn("keycloak login failed", "user_id", user.ID, "error", err)
	if errors.Is(err, keycloak.ErrRequestRefused) && !user.HasLocalPassword {
		// No outage: Keycloak cannot take what was typed, so it is a wrong password. Answered like at an unknown
		// address (step 5c), otherwise it would tell that this account exists
		return Login{}, refuseUnknownEmail(ctx, password)
	}
	return s.fallBackToLocalCopy(ctx, user, password)
}

// acceptLinked is step 3b: Keycloak accepted the password.
func (s *Service) acceptLinked(ctx context.Context, user auth.User, identity keycloak.Identity, password string,
	proof auth.PasswordProof, settings keycloak.Settings) (Login, error) {
	// The subject must be the linked one, otherwise somebody else's Keycloak account uses this e-mail address
	if identity.Subject != user.KeycloakSubject {
		s.log.Warn("keycloak subject mismatch", "user_id", user.ID,
			"stored_subject", user.KeycloakSubject, "token_subject", identity.Subject)
		return Login{}, ErrInvalidCredentials
	}
	// The local active flag (and a missing confirmation) always wins over Keycloak
	if !user.IsActive {
		return Login{}, ErrUserInactive
	}
	if user.IsAwaitingEmailConfirmation() {
		return Login{}, ErrEmailNotConfirmed
	}
	proof, err := s.refreshLocalCopyAtLogin(ctx, user, password, proof, settings)
	if err != nil {
		return Login{}, err
	}
	s.makeUpForConfirmation(ctx, user, keycloak.StoredEmail{Address: identity.Email, IsVerified: identity.IsEmailVerified})
	return s.recordLogin(ctx, user, proof)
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

// replaceOutdatedCopy is the work of refreshLocalCopyAtLogin: the copy is removed if copies are not kept, and written
// if it is missing or belongs to another password.
func (s *Service) replaceOutdatedCopy(ctx context.Context, user auth.User, password string, proof auth.PasswordProof,
	settings keycloak.Settings) (auth.PasswordProof, error) {
	if !settings.KeepsLocalPasswords {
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
// locally (that is what the copy is for), otherwise the login is not possible right now.
func (s *Service) fallBackToLocalCopy(ctx context.Context, user auth.User, password string) (Login, error) {
	if !user.HasLocalPassword {
		return Login{}, ErrUnavailable
	}
	return s.authenticateLocally(ctx, user, password)
}

// authenticateLocalAccount is step 4: the account is not linked, not the first
// administrator, and Keycloak is switched on. Only team members have anything to do with
// Keycloak here; everybody else is checked locally, as if Keycloak were off.
func (s *Service) authenticateLocalAccount(ctx context.Context, user auth.User, email, password string, settings keycloak.Settings) (Login, error) {
	// 4a. A team member without local password: only Keycloak can know the password (link by
	// verified e-mail). Without a team role nothing is linked; the local check of step 4b then
	// refuses like a wrong password (same timing), and "Passwort vergessen" sets a password.
	if !user.HasLocalPassword && user.BelongsInKeycloak() {
		login, err := s.authenticateThroughKeycloak(ctx, email, password, settings)
		if errors.Is(err, errInputRefused) {
			return Login{}, refuseUnknownEmail(ctx, password) // as in step 3e
		}
		return login, err
	}

	// 4b. Check the local password
	login, err := s.authenticateLocally(ctx, user, password)
	if err != nil {
		return Login{}, err
	}

	// 4c. Correct: move a team member to Keycloak. Best effort – the local login succeeded
	// already, so a Keycloak problem never blocks it. The password of anybody else never leaves
	// Respawn.
	if user.BelongsInKeycloak() {
		login.Proof = s.moveAccountToKeycloak(ctx, user, password, login.Proof, settings)
	}
	return login, nil
}

// authenticateUnknownEmail is step 5: no account has this e-mail address.
func (s *Service) authenticateUnknownEmail(ctx context.Context, email, password string, settings keycloak.Settings, isEnabled bool) (Login, error) {
	// 5a. Keycloak off, or an address no account can have (NUL, broken UTF-8): behave like a wrong
	// password (same timing through the dummy hash)
	if !isEnabled || !textcheck.IsStorable(email) {
		return Login{}, refuseUnknownEmail(ctx, password)
	}
	// 5b. Keycloak may know the user (new user, or an account whose address changed there).
	// Without "allow new users" this still runs, because an address change must be followed;
	// creating the account is refused further down.
	login, err := s.authenticateThroughKeycloak(ctx, email, password, settings)
	isOutage := errors.Is(err, errNoAnswer)
	if !isOutage && !errors.Is(err, errInputRefused) {
		return login, err
	}
	// 5c. Keycloak is down or cannot take the input: answer like a wrong password of a local account
	if err := refuseUnknownEmail(ctx, password); !errors.Is(err, ErrInvalidCredentials) {
		return Login{}, err
	}
	if !isOutage {
		return Login{}, ErrInvalidCredentials
	}
	return Login{}, ErrUnknownDuringOutage
}
