// The part of the login rule that moves accounts and passwords from the local database to Keycloak.

package credentials

import (
	"context"
	"errors"
	"time"

	"respawn/internal/auth"
	"respawn/internal/detach"
	"respawn/internal/keycloak"
	"respawn/internal/keycloaksync"
)

// moveLocalPasswordToKeycloak is step 3c: the linked Keycloak account may have no password
// yet (it was created by a transfer without one, or its policy refused this one) while the local hash still exists. The
// password moves to Keycloak on the first login, the user notices nothing.
func (s *Service) moveLocalPasswordToKeycloak(ctx context.Context, client *keycloak.Client, user auth.User, password string, settings keycloak.Settings) (Login, error) {
	// 1. Is it right although Keycloak said no?
	proof, identity, err := s.checkAfterRefusal(ctx, client, user, password)
	if err != nil {
		return Login{}, err
	}
	if identity != nil {
		return s.acceptLinked(ctx, user, *identity, password, proof, settings)
	}
	if !user.IsActive {
		return Login{}, ErrUserInactive
	}
	if user.IsAwaitingEmailConfirmation() {
		return Login{}, ErrEmailNotConfirmed
	}

	// 2. Hand the password over
	if proof, err = s.handPasswordOver(ctx, client, user, password, proof, settings); err != nil {
		return Login{}, err
	}

	// 3. Keycloak has refused the login, so it has not said yet whether the address is verified there
	if user.IsEmailConfirmed() {
		if stored, err := client.GetUser(ctx, user.KeycloakSubject); err != nil {
			s.log.Warn("keycloak: reading the account failed", "user_id", user.ID, "error", err)
		} else {
			s.makeUpForConfirmation(ctx, user, keycloak.StoredEmail{Address: stored.Email, IsVerified: stored.IsEmailVerified})
		}
	}
	return s.recordLogin(ctx, user, proof)
}

// checkAfterRefusal checks the password of a linked account with a local one after Keycloak has said no to it: Keycloak may
// have none yet. Without an error the password is right: identity is what Keycloak says about it now, or nil if Keycloak has
// no password and only the local one was checked. proof is that of the local one. Errors: ErrInvalidCredentials,
// ErrUnavailable, ErrBusy or an internal error.
func (s *Service) checkAfterRefusal(ctx context.Context, client *keycloak.Client, user auth.User, password string) (proof auth.PasswordProof,
	identity *keycloak.Identity, err error) {
	// 1. With a wrong local password too the attempt is wrong, whatever Keycloak knows. This comes first: an answer that
	// depends on the Admin API would not count as a failed attempt while that is down, and the password could be guessed
	// without limit
	proof, isCorrect, err := s.verifyLocalPassword(ctx, user.ID, password)
	if err != nil {
		return proof, nil, err
	}

	// 2. If Keycloak has a password, the local one may be outdated. If there is none here any more, a login has moved it
	// since Keycloak said no
	if proof.HasLocalPassword() {
		if !isCorrect {
			return proof, nil, ErrInvalidCredentials
		}
		hasKeycloakPassword, err := client.HasPassword(ctx, user.KeycloakSubject)
		if err != nil {
			s.log.Warn("keycloak: checking for a password failed", "user_id", user.ID, "error", err)
			return proof, nil, ErrUnavailable
		}
		if !hasKeycloakPassword {
			return proof, nil, nil
		}
	}

	// 3. It is another password, or a login has moved this one there meanwhile. Keycloak is asked exactly once more, because
	// its brute force detection counts every wrong password; its answer is final
	answer, err := client.Authenticate(ctx, user.Email, password)
	if err != nil {
		if !errors.Is(err, keycloak.ErrInvalidCredentials) {
			s.log.Warn("keycloak: asking again for the password failed", "user_id", user.ID, "error", err)
		}
		return proof, nil, ErrInvalidCredentials
	}
	return proof, &answer, nil
}

// handPasswordOver gives the checked password to the linked Keycloak account and drops the local hash, unless local copies are
// kept. The account has to be linked: a password in a Keycloak account that is not would come to life with any later
// link, although another one may be stored here by then. saveWithPasswordInKeycloak may do without the link: it has a new
// password, newer than the ones on both sides, and stores it here right afterwards. A failure in Keycloak is only a warning: the login is valid and
// the local hash stays, so the next one tries again. It returns the proof that holds afterwards.
func (s *Service) handPasswordOver(ctx context.Context, client *keycloak.Client, user auth.User, password string,
	proof auth.PasswordProof, settings keycloak.Settings) (auth.PasswordProof, error) {
	if err := client.SetPassword(ctx, user.KeycloakSubject, password); err != nil {
		s.log.Warn("keycloak: moving the password failed, keeping the local one", "user_id", user.ID, "error", err)
		return proof, nil
	}
	s.log.Info("password moved to keycloak", "user_id", user.ID, "email", user.Email)
	return s.dropMovedPassword(ctx, user, proof, settings)
}

// dropMovedPassword removes the local hash of a password that Keycloak has, unless local copies are kept.
func (s *Service) dropMovedPassword(ctx context.Context, user auth.User, proof auth.PasswordProof, settings keycloak.Settings) (auth.PasswordProof, error) {
	if settings.KeepsLocalPasswords {
		return proof, nil
	}
	return s.dropLocalCopy(ctx, user, proof)
}

// keycloakAccount is the Keycloak account that step 4c links.
type keycloakAccount struct {
	subject string
	// isNew: created just now, without a password.
	isNew bool
	// hasCheckedPassword: Keycloak has just accepted the password of this login; otherwise the account has none.
	hasCheckedPassword bool
	// isEnabledNow: it was disabled and got enabled for the link.
	isEnabledNow bool
}

// accountMoveTimeout limits moveAccountToKeycloak. Up to the link that is at most 80 seconds: five requests to Keycloak of ten seconds
// each (token, search, password and enabling, or creation) and 30 seconds for the row of the account if somebody else holds it. The next
// login makes up for what is missing after the link.
const accountMoveTimeout = 2 * time.Minute

// moveAccountToKeycloak is step 4c: links a team member to its Keycloak account, created if there is none, and moves the
// password there. The order matters: Keycloak gets the password only once the account is linked, and it is linked only while
// proof, that of password, holds and the account has the address the Keycloak account was found for. So a password replaced
// meanwhile keeps the old one out of Keycloak, and a new address keeps the account away from the owner of the old one. An aborted
// request does not stop it. Every failure is a warning. It returns the proof that holds afterwards.
func (s *Service) moveAccountToKeycloak(ctx context.Context, user auth.User, password string, proof auth.PasswordProof,
	settings keycloak.Settings) auth.PasswordProof {
	// 1. Find or create the Keycloak account
	client, err := s.keycloakClient(ctx)
	if err != nil {
		return proof
	}
	// Without the browser as well: a new Keycloak account that stays unlinked has an unverified address if it is unconfirmed here, and
	// then no later login would link it
	ctx, cancel := detach.FromRequest(ctx, accountMoveTimeout)
	defer cancel()
	account, canLink := s.prepareKeycloakAccount(ctx, client, user, password)
	if !canLink {
		return proof
	}

	// 2. Link. The local hash stays until Keycloak has the password
	if err := s.users.LinkKeycloakSubject(ctx, user, account.subject, proof); err != nil {
		s.log.Warn("keycloak: linking the account failed", "user_id", user.ID, "error", err)
		s.abandonLink(ctx, client, user, account, err)
		return proof
	}
	user.KeycloakSubject = account.subject
	s.log.Info("account linked to keycloak", "user_id", user.ID, "email", user.Email)
	switch {
	case !account.isNew:
		// Linked to a Keycloak user that verified this address before
		s.confirmEmailFromKeycloak(ctx, user.ID, user.Email)
	case !user.IsEmailConfirmed():
		// The new account is unverified. Confirmed since user was read, the address has to be passed on now: whoever confirmed it
		// found no link. Nothing happens if it is still unconfirmed
		if err := s.ConfirmEmailInKeycloak(ctx, user.ID); err != nil && !errors.Is(err, ErrUnavailable) { // that one is logged already
			s.log.Warn("keycloak: passing the confirmed e-mail address on failed", "user_id", user.ID, "error", err)
		}
	}

	// 3. The password, then groups and status
	movedProof, err := s.movePasswordAfterLink(ctx, client, user, account, password, proof, settings)
	if err != nil {
		s.log.Warn("keycloak: moving the password of a linked account failed", "user_id", user.ID, "error", err)
		movedProof = proof
	}
	s.sync.SyncUser(ctx, user.ID)
	return movedProof
}

// movePasswordAfterLink is the last part of step 4c: the account was linked just now. The link may have waited for the row
// of the account, so Keycloak is asked again whether it has a password: one set there meanwhile is newer than this one.
func (s *Service) movePasswordAfterLink(ctx context.Context, client *keycloak.Client, user auth.User, account keycloakAccount,
	password string, proof auth.PasswordProof, settings keycloak.Settings) (auth.PasswordProof, error) {
	if account.hasCheckedPassword {
		return s.dropMovedPassword(ctx, user, proof, settings)
	}
	hasPassword, err := client.HasPassword(ctx, account.subject)
	if err != nil || hasPassword {
		return proof, err
	}
	return s.handPasswordOver(ctx, client, user, password, proof, settings)
}

// prepareKeycloakAccount finds the Keycloak account with the address of the user or creates one without a password, and says
// whether the user may be linked to it. Every no is logged as a warning.
func (s *Service) prepareKeycloakAccount(ctx context.Context, client *keycloak.Client, user auth.User, password string) (account keycloakAccount, canLink bool) {
	existing, err := client.FindUserByEmail(ctx, user.Email)
	if err != nil {
		s.log.Warn("keycloak: looking up the account failed", "user_id", user.ID, "error", err)
		return keycloakAccount{}, false
	}
	if existing != nil {
		return s.checkExisting(ctx, client, user, *existing, password)
	}
	subject, err := client.CreateUser(ctx, keycloak.NewUser{
		Email: user.Email, FirstName: user.FirstName, LastName: user.LastName, IsEmailVerified: user.IsEmailConfirmed()})
	if err != nil {
		s.log.Warn("keycloak: creating the account failed, keeping the local password", "user_id", user.ID, "error", err)
		return keycloakAccount{}, false
	}
	return keycloakAccount{subject: subject, isNew: true}, true
}

// checkExisting decides whether the user may be linked to the Keycloak account with its address: both sides must have proven
// exactly this address, and that account must have the same password – or none yet, then it gets this one after the link.
func (s *Service) checkExisting(ctx context.Context, client *keycloak.Client, user auth.User, existing keycloak.AdminUser,
	password string) (account keycloakAccount, canLink bool) {
	account = keycloakAccount{subject: existing.ID}
	switch {
	case !existing.HasExactEmail(user.Email):
		// Found although only alike: another mailbox, which this user has not proven
		s.log.Warn("keycloak: the account found has another e-mail address that only looks alike, not linking", "user_id", user.ID)
		return account, false
	case !existing.IsEmailVerified:
		// An unverified address proves nothing – linking could hand the account to a stranger
		s.log.Warn("keycloak: account with this e-mail address is not verified, not linking", "user_id", user.ID)
		return account, false
	case !user.IsEmailConfirmed():
		// The Respawn side must prove the address too: a local account can change its
		// address under "Mein Konto" without any proof, and linking (or setting the
		// password of a Keycloak account without one) would hand that account to it
		s.log.Warn("keycloak: e-mail address of the local account is not confirmed, not linking", "user_id", user.ID)
		return account, false
	}
	hasPassword, err := client.HasPassword(ctx, existing.ID)
	if err != nil {
		s.log.Warn("keycloak: checking for a password failed", "user_id", user.ID, "error", err)
		return account, false
	}
	if !hasPassword {
		return s.enableForLink(ctx, client, user, existing)
	}

	identity, err := client.Authenticate(ctx, user.Email, password)
	switch {
	case errors.Is(err, keycloak.ErrInvalidCredentials):
		s.log.Warn("keycloak: account exists with a different password, not linking", "user_id", user.ID)
		return account, false
	case err != nil:
		s.log.Warn("keycloak: checking the password failed", "user_id", user.ID, "error", err)
		return account, false
	case identity.Subject != existing.ID:
		s.log.Warn("keycloak subject mismatch", "user_id", user.ID,
			"stored_subject", existing.ID, "token_subject", identity.Subject)
		return account, false
	}
	account.hasCheckedPassword = true
	return account, true
}

// enableForLink enables a Keycloak account without a password that is about to be linked. It is disabled if the person left
// the team before, and a linked but disabled account could not log in at all. Not if it belongs to another account here.
func (s *Service) enableForLink(ctx context.Context, client *keycloak.Client, user auth.User, existing keycloak.AdminUser) (account keycloakAccount, canLink bool) {
	account = keycloakAccount{subject: existing.ID}
	if existing.IsEnabled {
		return account, true
	}
	owner, err := s.users.FindUserByKeycloakSubject(ctx, existing.ID)
	if err == nil && owner.ID != user.ID {
		err = auth.ErrKeycloakSubjectTaken
	}
	if err == nil || errors.Is(err, auth.ErrNotFound) {
		account.isEnabledNow = true
		if err = client.SetEnabled(ctx, existing.ID, true); err != nil {
			s.abandonLink(ctx, client, user, account, err) // maybe only the answer is missing
		}
	}
	if err != nil {
		s.log.Warn("keycloak: enabling the account failed, not linking", "user_id", user.ID, "error", err)
		return account, false
	}
	return account, true
}

// abandonLink cleans up after a link that did not happen (linkError): a Keycloak account that was enabled for it is disabled again, and
// so is a new one, unless somebody is linked to it by now (keycloaksync.DisableUnlinked). A new one may stay while the account still
// waits for a link and has the same address: it has no password, and the next login or synchronisation links it. With an address
// that was not confirmed when it was created that takes a step by hand, because it is not verified there (docs/betrieb/keycloak.md).
// It has time of its own, that of the login may be used up. Best effort, a failure is only logged.
func (s *Service) abandonLink(ctx context.Context, client *keycloak.Client, user auth.User, account keycloakAccount, linkError error) {
	if !account.isNew && !account.isEnabledNow || errors.Is(linkError, auth.ErrKeycloakSubjectTaken) {
		return
	}
	ctx, cancel := detach.FromRequest(ctx, restoreTimeout)
	defer cancel()

	var ownerID int64
	current, err := s.users.GetUser(ctx, user.ID)
	if err == nil && account.isNew && current.KeycloakSubject == "" && keycloak.IsStoredAs(user.Email, current.Email) {
		return
	}
	if err == nil || errors.Is(err, auth.ErrNotFound) {
		ownerID, err = keycloaksync.DisableUnlinked(ctx, s.users, client, account.subject)
	}
	if err != nil {
		s.log.Warn("keycloak: cleaning up after a failed link failed", "user_id", user.ID, "subject", account.subject, "owner_id", ownerID, "error", err)
	}
}
