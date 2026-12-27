// Creating accounts and changing passwords ("Mein Konto",
// registration) – always in Keycloak and the local database together.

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

// ---------- Registration ----------

// Register creates an account from the registration form and returns its ID. This is the
// plain local registration while Keycloak is switched off and, with Keycloak on, for everybody
// who does not belong there – the normal case, since new accounts get the default roles. Only
// if one of those is a team role, the user is created in Keycloak first (with the password)
// and then in the database, linked to it.
// Validation of the input stays with the caller. Errors: ErrEmailTaken,
// auth.ErrNicknameTaken, ErrPasswordRejected, ErrAccountRefused (*NameRefusedError for a name), ErrUnavailable, ErrBusy.
func (s *Service) Register(ctx context.Context, input auth.UserInput) (int64, error) {
	if err := s.refuseTakenValues(ctx, input); err != nil {
		return 0, err
	}
	settings, isEnabled := s.currentSettings()
	if !isEnabled {
		return s.createLocally(ctx, input, s.users.RegisterUser)
	}
	// Keycloak is not asked about a participant at all, so the registration also works while it
	// is down. An address Keycloak knows does no harm: nothing gets linked by it.
	_, isTeamMember, err := s.loadDefaultRoles(ctx)
	if err != nil {
		return 0, err
	}
	if !isTeamMember {
		return s.createLocally(ctx, input, s.users.RegisterUser)
	}
	// While the address must be confirmed first, the Keycloak user stays disabled and unverified
	// until ConfirmEmailInKeycloak – otherwise it could log in to other apps right away
	return s.createInKeycloakThenLocally(ctx, input, settings, accountOrigin{
		createLocalAccount:          s.users.RegisterUser,
		isAwaitingEmailConfirmation: input.RequiresEmailConfirmation,
		passwordRejectedLogMessage:  "keycloak refused the password of a registration",
		createdLogMessage:           "account created and linked to keycloak",
	})
}

// confirmTimeout limits ConfirmEmailInKeycloak: four requests to Keycloak (token, reading, writing, once more without the user name), ten
// seconds each. What it does after that has time of its own.
const confirmTimeout = time.Minute

// ConfirmEmailInKeycloak follows a confirmed address (link in the confirmation mail or
// „Als bestätigt markieren“, internal/emailconfirm calls it after saving locally): the linked
// Keycloak user gets this address as verified and is enabled if the account is active – the
// counterpart of the disabled user created by Register. For an unlinked team member, who may be linked now,
// and for a linked account that left the team, which must be released instead of enabled, it
// only asks the synchronisation (keycloaksync.SyncUser). Nothing else happens for local accounts
// or while Keycloak is off. A Keycloak failure never undoes the local confirmation: it is logged
// and returned as ErrUnavailable (the caller tells the user that the login may take a while); the
// periodic account synchronisation (keycloaksync, rule 3) repairs it when it is switched on.
// It does not end with the request: the confirmation is saved already, and nobody would pass it on later.
func (s *Service) ConfirmEmailInKeycloak(ctx context.Context, userID int64) error {
	ctx, cancel := detach.FromRequest(ctx, confirmTimeout)
	defer cancel()
	user, err := s.users.GetUser(ctx, userID)
	if err != nil {
		return err
	}
	if !user.IsEmailConfirmed() {
		return nil
	}
	if !s.usesKeycloak(user) || !user.BelongsInKeycloak() {
		// An unlinked team member may be linked now that the address is proven; an account that
		// left the team is released and must not be enabled here
		s.sync.SyncUser(ctx, user.ID)
		return nil
	}
	client, err := s.keycloakClient(ctx)
	if err != nil {
		return err
	}
	// With the address that was confirmed: Keycloak may have another one, which nobody has proven
	isEnabled, isEmailVerified := user.IsActive, true
	err = client.UpdateAccount(ctx, user.KeycloakSubject,
		keycloak.AccountChanges{Email: &user.Email, IsEnabled: &isEnabled, IsEmailVerified: &isEmailVerified})
	keycloaksync.DisableIfReleased(ctx, s.users, client, user, s.log)
	if err != nil {
		s.log.Warn("keycloak: enabling the account after the confirmation failed", "user_id", user.ID, "error", err)
		return ErrUnavailable
	}
	s.log.Info("keycloak account enabled after the e-mail confirmation", "user_id", user.ID)
	s.sync.SyncUser(ctx, user.ID)
	return nil
}

// ---------- Password ----------

// ChangePassword changes the password of a logged-in user after checking the current one
// and ends the user's other sessions (keepSession stays). Errors: ErrInvalidCredentials
// (current password wrong), ErrNoPassword (there is none), ErrPasswordRejected, ErrUnavailable, ErrBusy.
func (s *Service) ChangePassword(ctx context.Context, user auth.User, currentPassword, newPassword, keepSession string) error {
	return s.withCurrentLink(ctx, user, func(user auth.User) error {
		return s.changePassword(ctx, user, currentPassword, newPassword, keepSession)
	})
}

// withCurrentLink runs change, which saves a password or an address here or in Keycloak depending on the link of user. If the account was linked
// or released meanwhile, change runs once more with the account as it is now; after that the caller has to try again (ErrUnavailable).
func (s *Service) withCurrentLink(ctx context.Context, user auth.User, change func(auth.User) error) error {
	err := change(user)
	if !errors.Is(err, auth.ErrLinkChanged) {
		return err
	}
	if user, err = s.users.GetUser(ctx, user.ID); err != nil {
		return err
	}
	if err = change(user); errors.Is(err, auth.ErrLinkChanged) {
		return ErrUnavailable
	}
	return err
}

// changePassword is ChangePassword for user as loaded; auth.ErrLinkChanged if it is linked to another Keycloak user by now, or to none.
func (s *Service) changePassword(ctx context.Context, user auth.User, currentPassword, newPassword, keepSession string) error {
	// 1. A linked account: hash first, then check and change the password in Keycloak with nothing in between. Keycloak
	// takes no condition, so a password set there by somebody else meanwhile would be overwritten
	if s.usesKeycloak(user) {
		newCopy, err := hashLocalCopy(ctx, newPassword, user, s.keycloak.Current())
		if err != nil {
			return err
		}
		if _, err := s.requirePassword(ctx, user, currentPassword); err != nil {
			return err
		}
		return s.setPasswordInKeycloak(ctx, user, newPassword, newCopy, keepSession, "keycloak refused a new password")
	}

	// 2. A local one: check, hash, and write only if the checked password is still the current one
	proof, err := s.requirePassword(ctx, user, currentPassword)
	if err != nil {
		return err
	}
	return s.setLocalPassword(ctx, user, newPassword, proof, keepSession)
}

// requirePassword is verifyPassword for a change that needs the current password: a wrong one is
// ErrInvalidCredentials. The change is written with the proof.
func (s *Service) requirePassword(ctx context.Context, user auth.User, password string) (auth.PasswordProof, error) {
	proof, isCorrect, err := s.verifyPassword(ctx, user, password)
	if err == nil && !isCorrect {
		return auth.PasswordProof{}, ErrInvalidCredentials
	}
	return proof, err
}

// verifyPassword checks the password of an account the same way the login does (rule steps 2 and 3):
// locally, or for a linked account in Keycloak with the local password as the fallback when Keycloak has none yet or
// cannot be reached. Errors: ErrUnavailable if neither can answer, ErrNoPassword for an account without a password and without a link,
// and auth.ErrLinkChanged if the local password of user as loaded is gone – only a login that links the account and moves the password
// to Keycloak removes it – or if Keycloak calls an account disabled that is being released.
func (s *Service) verifyPassword(ctx context.Context, user auth.User, password string) (auth.PasswordProof, bool, error) {
	if !s.usesKeycloak(user) {
		proof, isCorrect, err := s.verifyLocalPassword(ctx, user.ID, password)
		switch {
		case err != nil || proof.HasLocalPassword():
			return proof, isCorrect, err
		case user.HasLocalPassword:
			return proof, false, auth.ErrLinkChanged
		case user.KeycloakSubject == "":
			return proof, false, ErrNoPassword
		}
		return proof, false, nil // linked, but Keycloak is switched off
	}
	client, err := s.keycloakClient(ctx)
	if err != nil {
		return s.verifyCopyIfPresent(ctx, user, password, err)
	}
	proof, err := s.loadCopyProof(ctx, user)
	if err != nil {
		return auth.PasswordProof{}, false, err
	}
	identity, err := client.Authenticate(ctx, user.Email, password)
	switch {
	case err == nil:
		// Same subject check as at the login
		return proof, identity.Subject == user.KeycloakSubject, nil
	case errors.Is(err, keycloak.ErrInvalidCredentials) && user.HasLocalPassword:
		return s.verifyAfterRefusal(ctx, client, user, password)
	case errors.Is(err, keycloak.ErrInvalidCredentials):
		return auth.PasswordProof{}, false, nil
	case errors.Is(err, keycloak.ErrAccountDisabled):
		return auth.PasswordProof{}, false, s.refuseWhileReleased(ctx, user)
	case errors.Is(err, keycloak.ErrAccountNotReady):
		return auth.PasswordProof{}, false, ErrUnavailable
	}
	s.log.Warn("keycloak: verifying the password failed", "user_id", user.ID, "error", err)
	return s.verifyCopyIfPresent(ctx, user, password, ErrUnavailable)
}

// refuseWhileReleased returns auth.ErrLinkChanged if user, as loaded, has been released from Keycloak meanwhile or is about to be. Its
// Keycloak account is disabled for that, which says nothing against the password. Nil if somebody has disabled it there by hand.
func (s *Service) refuseWhileReleased(ctx context.Context, user auth.User) error {
	current, err := s.users.GetUser(ctx, user.ID)
	if err != nil {
		return err
	}
	if current.KeycloakSubject != user.KeycloakSubject || !current.BelongsInKeycloak() {
		return auth.ErrLinkChanged
	}
	return nil
}

// verifyAfterRefusal is verifyPassword after a no from Keycloak while there is a local password (see checkAfterRefusal). The
// password stays where it is: the caller changes it anyway, or the next login moves it.
func (s *Service) verifyAfterRefusal(ctx context.Context, client *keycloak.Client, user auth.User, password string) (auth.PasswordProof, bool, error) {
	proof, identity, err := s.checkAfterRefusal(ctx, client, user, password)
	switch {
	case errors.Is(err, ErrInvalidCredentials):
		return auth.PasswordProof{}, false, nil
	case err != nil:
		return auth.PasswordProof{}, false, err
	}
	return proof, identity == nil || identity.Subject == user.KeycloakSubject, nil
}

// verifyCopyIfPresent checks the local copy of the password if there is one; without a
// copy it returns fallbackError.
func (s *Service) verifyCopyIfPresent(ctx context.Context, user auth.User, password string, fallbackError error) (auth.PasswordProof, bool, error) {
	if !user.HasLocalPassword {
		return auth.PasswordProof{}, false, fallbackError
	}
	return s.verifyLocalPassword(ctx, user.ID, password)
}

// ---------- Administration ----------

// CreateUser creates an account from the user administration (an administrator filled in
// the form) and returns its ID. This is the plain local creation while Keycloak is switched
// off, for accounts without a team role and for locked accounts (a locked team member joins
// once unlocked – nothing is opened in Keycloak for it before). With Keycloak on, a new active
// team member is created there first (with the password) and then in the database, linked to
// it. Validation stays with the caller. It is never used for the first administrator. Errors:
// ErrEmailTaken, auth.ErrNicknameTaken, auth.ErrLANCardTaken, ErrPasswordRejected,
// ErrAccountRefused (*NameRefusedError for a name), ErrUnavailable, ErrBusy.
func (s *Service) CreateUser(ctx context.Context, input auth.UserInput) (int64, error) {
	if err := s.refuseTakenValues(ctx, input); err != nil {
		return 0, err
	}
	settings, isEnabled := s.currentSettings()
	if !isEnabled {
		return s.createLocally(ctx, input, s.users.CreateUser)
	}
	isTeamMember, err := s.users.HasTeamRole(ctx, input.RoleIDs)
	if err != nil {
		return 0, err
	}
	if !isTeamMember || !input.IsActive {
		return s.createLocally(ctx, input, s.users.CreateUser)
	}
	return s.createInKeycloakThenLocally(ctx, input, settings, accountOrigin{
		createLocalAccount:         s.users.CreateUser,
		passwordRejectedLogMessage: "keycloak refused the password of a new user",
		createdLogMessage:          "account created by an administrator and linked to keycloak",
	})
}

// ResetPassword sets a new password for an account without the old one, for somebody who has opened a link that was sent
// to the address email, and ends all sessions. The account must still have this address: a link proves nothing about any
// other (auth.ErrEmailChanged). Linked accounts get the password in Keycloak; the local copy is refreshed
// or removed depending on the setting. Everything else (and the first administrator,
// whatever the database says) gets a local password; for a team member that is not linked yet, the Keycloak
// account with its address gets it first if there is one with a password (resetUnlinkedPassword). Errors:
// auth.ErrEmailChanged, auth.ErrNotFound, ErrPasswordRejected, ErrUnavailable, ErrBusy.
func (s *Service) ResetPassword(ctx context.Context, user auth.User, email, newPassword string) error {
	return s.withCurrentLink(ctx, user, func(user auth.User) error { return s.resetPassword(ctx, user, email, newPassword) })
}

// resetPassword is ResetPassword for user as loaded; auth.ErrLinkChanged as in changePassword.
func (s *Service) resetPassword(ctx context.Context, user auth.User, email, newPassword string) error {
	// 1. A local password
	if !s.usesKeycloak(user) {
		return s.resetUnlinkedPassword(ctx, user, email, newPassword)
	}

	// 2. A linked account: Keycloak takes no condition, so compare as late as possible, after the wait for hashing
	newCopy, err := hashLocalCopy(ctx, newPassword, user, s.keycloak.Current())
	if err != nil {
		return err
	}
	current, err := s.loadForReset(ctx, user, email)
	if err != nil {
		return err
	}
	return s.setPasswordInKeycloak(ctx, current, newPassword, newCopy, "", "keycloak refused the password of a reset link")
}

// CreateFirstAdmin creates the first administrator of the initial setup (auth.Store.CreateFirstAdmin) and
// returns its ID. It always lives in the local database, so Keycloak is not asked. Errors:
// auth.ErrSetupDone, ErrBusy.
func (s *Service) CreateFirstAdmin(ctx context.Context, input auth.UserInput) (int64, error) {
	return s.createLocally(ctx, input, s.users.CreateFirstAdmin)
}

// UpdateIdentityDetails saves first name, last name, birth date and LAN card of an account (short form of
// the check-in desk) and nothing else: neither password nor e-mail address, roles or lock, so what somebody
// changes there at the same moment stays. That is why it needs none of the steps UpdateUser takes in
// Keycloak first; the new names reach Keycloak and Discord like after UpdateUser, best effort after the
// local save. Validation stays with the caller. Errors: auth.ErrLANCardTaken, auth.ErrNotFound.
func (s *Service) UpdateIdentityDetails(ctx context.Context, userID int64, details auth.IdentityDetails) error {
	if err := s.users.UpdateIdentityDetails(ctx, userID, details); err != nil {
		return err
	}
	s.sync.SyncUser(ctx, userID)
	s.discordSync.SyncUser(ctx, userID)
	return nil
}

// ---------- Shared steps ----------

// accountOrigin holds what differs between a self-registration and an account created by an
// administrator when both go through Keycloak (createInKeycloakThenLocally).
type accountOrigin struct {
	// createLocalAccount inserts the local row (auth.Store.RegisterUser or CreateUser).
	createLocalAccount func(context.Context, auth.UserInput, auth.PasswordHash) (int64, error)
	// isAwaitingEmailConfirmation creates the Keycloak user disabled.
	isAwaitingEmailConfirmation bool
	// passwordRejectedLogMessage and createdLogMessage tell both ways apart in the log.
	passwordRejectedLogMessage string
	createdLogMessage          string
}

// refuseTakenValues is the first step of Register and CreateUser: an address, nickname or LAN card of another
// account is refused before a password is hashed, which costs a place of all logins (hashPassword), and
// before Keycloak is touched. Otherwise a failed local insert would leave a Keycloak account with a password
// for an address that its creator may not own. The unique indexes stay the real guard. Errors: ErrEmailTaken,
// auth.ErrNicknameTaken, auth.ErrLANCardTaken.
func (s *Service) refuseTakenValues(ctx context.Context, input auth.UserInput) error {
	if _, err := s.users.FindUserByEmail(ctx, input.Email); err == nil {
		return ErrEmailTaken
	} else if !errors.Is(err, auth.ErrNotFound) {
		return err
	}
	return s.users.CheckNicknameAndLANCardFree(ctx, 0, input.Nickname, input.LANCardID)
}

// createLocally creates an account that has nothing to do with Keycloak: hash the password, then insert it
// with createAccount (a Create or Register function of auth.Store).
func (s *Service) createLocally(ctx context.Context, input auth.UserInput,
	createAccount func(context.Context, auth.UserInput, auth.PasswordHash) (int64, error)) (int64, error) {
	passwordHash, err := hashPassword(ctx, input.Password)
	if err != nil {
		return 0, err
	}
	return createAccount(ctx, input, passwordHash)
}

// createInKeycloakThenLocally is the shared part of Register and CreateUser while Keycloak
// is on, after refuseTakenValues: hash the copy of the password (only if copies are kept), create the
// Keycloak user with the password, then the local account linked to it. An aborted request does not stop it. Errors:
// ErrEmailTaken, ErrPasswordRejected, ErrAccountRefused (*NameRefusedError for a name), ErrUnavailable, ErrBusy and those of
// origin.createLocalAccount.
func (s *Service) createInKeycloakThenLocally(ctx context.Context, input auth.UserInput, settings keycloak.Settings, origin accountOrigin) (int64, error) {
	// 1. Hash before Keycloak changes (see hashPassword), then create the user there
	newCopy, err := hashLocalCopy(ctx, input.Password, auth.User{}, settings)
	if err != nil {
		return 0, err
	}
	client, err := s.keycloakClient(ctx)
	if err != nil {
		return 0, err
	}
	// From here on it runs to its end without the browser as well: a Keycloak user without an account here would block the
	// address, and nobody could log in with it, because it is not verified there
	ctx, cancel := detach.FromRequest(ctx, keycloakChangeTimeout)
	defer cancel()
	subject, err := client.CreateUser(ctx, keycloak.NewUser{
		Email: input.Email, FirstName: input.FirstName, LastName: input.LastName, Password: input.Password,
		IsEmailVerified: input.IsEmailConfirmed, IsAwaitingEmailConfirmation: origin.isAwaitingEmailConfirmation})
	var nameRefusal *keycloak.NameRefusedError
	switch {
	case errors.Is(err, keycloak.ErrEmailTaken):
		return 0, ErrEmailTaken
	case isPasswordPolicyError(err):
		s.log.Info(origin.passwordRejectedLogMessage, "reason", err.Error())
		return 0, ErrPasswordRejected
	case errors.As(err, &nameRefusal):
		s.log.Info("keycloak refused the name of a new account", "is_first_name", nameRefusal.IsFirstNameRefused, "is_last_name", nameRefusal.IsLastNameRefused)
		return 0, &NameRefusedError{IsFirstNameRefused: nameRefusal.IsFirstNameRefused, IsLastNameRefused: nameRefusal.IsLastNameRefused}
	case errors.Is(err, keycloak.ErrAccountRefused):
		s.log.Warn("keycloak refused a new account", "error", err)
		return 0, ErrAccountRefused
	case err != nil:
		s.log.Warn("keycloak: creating the user failed", "error", err)
		return 0, ErrUnavailable
	}

	// 2. Create the local account, linked. The password stays local only as a copy.
	input.KeycloakSubject = subject
	userID, err := origin.createLocalAccount(ctx, input, newCopy.hash)
	if err != nil {
		// The Keycloak user stays, because somebody else may use it by now. A new try says that the address is taken until
		// an administrator deletes the user in Keycloak (docs/betrieb/keycloak.md); a login does not help, the address is not
		// verified there. It takes somebody who got the same nickname or address since refuseTakenValues
		s.log.Warn("keycloak user created but the local account failed", "subject", subject, "error", err)
		return 0, err
	}
	s.log.Info(origin.createdLogMessage, "user_id", userID, "email", input.Email)
	s.sync.SyncUser(ctx, userID)
	return userID, nil
}

// setLocalPassword is the end of ChangePassword for an account that Keycloak does not manage: hashes the
// new password, stores it as long as proof holds and ends all sessions of the user except keepSession.
func (s *Service) setLocalPassword(ctx context.Context, user auth.User, newPassword string, proof auth.PasswordProof, keepSession string) error {
	passwordHash, err := hashPassword(ctx, newPassword)
	if err != nil {
		return err
	}
	if err := s.users.ChangePassword(ctx, user, passwordHash, proof, keepSession); err != nil {
		return err
	}
	s.firePasswordChanged(ctx, user)
	return nil
}

// keycloakChangeTimeout limits what has to follow a change in Keycloak even without the browser, from that change on
// (setPasswordInKeycloak, saveWithPasswordInKeycloak, createInKeycloakThenLocally): twice the ten seconds of a request there (a token
// first, then the change) and 30 seconds for a row here that somebody else holds.
const keycloakChangeTimeout = 50 * time.Second

// setPasswordInKeycloak sets the password of a linked account in Keycloak, stores or removes the local copy
// (newCopy) and ends all sessions of the user except keepSession (the old
// password is gone everywhere). An aborted request does not stop it. Errors: ErrPasswordRejected, ErrUnavailable.
func (s *Service) setPasswordInKeycloak(ctx context.Context, user auth.User, newPassword string, newCopy localCopy,
	keepSession, rejectedLogMessage string) error {
	// 1. Keycloak
	client, err := s.keycloakClient(ctx)
	if err != nil {
		return err
	}
	// From here on it runs to its end without the browser as well: once Keycloak has the new password, the old copy and the
	// other sessions must go
	ctx, cancel := detach.FromRequest(ctx, keycloakChangeTimeout)
	defer cancel()
	if err := s.replaceKeycloakPassword(ctx, client, passwordChangeOf(user), newPassword, rejectedLogMessage); err != nil {
		return err
	}
	// The new password is valid from here on, whatever happens to the local copy. The hook comes last: its receivers may take
	// longer than this context lasts, and the old copy and the other sessions must not wait for them
	defer s.firePasswordChanged(ctx, user)

	// 2. Local copy and sessions
	return s.replaceCopyAndEndSessions(ctx, user, newCopy, keepSession)
}

// replaceCopyAndEndSessions follows a new password in Keycloak: it stores or removes the local copy (saveLocalCopy) and ends all
// sessions of the user except keepSession, because other devices have to log in again. The password is valid already, so the
// sessions end whatever happens to the copy, with time of their own: waiting for the row may have used up that of ctx.
func (s *Service) replaceCopyAndEndSessions(ctx context.Context, user auth.User, newCopy localCopy, keepSession string) error {
	copyError := s.saveLocalCopy(ctx, user, newCopy)
	ctx, cancel := detach.FromRequest(ctx, restoreTimeout)
	defer cancel()
	return errors.Join(copyError, s.users.DeleteUserSessions(ctx, user.ID, keepSession))
}
