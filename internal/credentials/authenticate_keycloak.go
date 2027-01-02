// The part of the login rule in which Keycloak vouches for somebody: finding, linking or creating the Respawn
// account of a Keycloak user. The password reset and the import use it too.

package credentials

import (
	"context"
	"errors"
	"strings"

	"respawn/internal/auth"
	"respawn/internal/detach"
	"respawn/internal/keycloak"
)

// maxNicknameAttempts is how many numbered nicknames ("anna-2" …) are tried before a
// random suffix is used; maxNicknameRandomAttempts bounds the random ones.
const (
	maxNicknameAttempts       = 20
	maxNicknameRandomAttempts = 5
)

// authenticateThroughKeycloak is step 5b (also reached from 4a): Keycloak checks password
// and one-time code, then resolveAccountForIdentity finds the Respawn account by subject, links it by
// verified e-mail address (team members) or creates it, and the login is recorded. known is the account with the typed address, nil
// without one. errNoAnswer (an ErrUnavailable) if Keycloak does not answer, errRefusedUnhashed if it or Respawn says no.
func (s *Service) authenticateThroughKeycloak(ctx context.Context, known *auth.User, attempt *LoginAttempt, settings keycloak.Settings) (Login, error) {
	// 1. Ask Keycloak, also if the visitor leaves meanwhile (see authenticateLinked)
	questionContext, cancel := detach.FromRequest(ctx, keycloakQuestionTimeout)
	defer cancel()
	client, err := s.keycloakClient(questionContext)
	if err != nil {
		return Login{}, errNoAnswer
	}
	identity, err := client.Authenticate(questionContext, attempt.Email, attempt.Password, attempt.sendCode())
	if known != nil && (errors.Is(err, keycloak.ErrAccountDisabled) || errors.Is(err, keycloak.ErrAccountNotReady)) {
		// Keycloak says so only after the right password
		if _, err := s.requireOwnCode(ctx, *known, attempt); err != nil {
			return Login{}, err
		}
	}
	switch {
	case errors.Is(err, keycloak.ErrInvalidCredentials):
		return Login{}, errRefusedUnhashed
	case errors.Is(err, keycloak.ErrAccountDisabled):
		return Login{}, ErrUserInactive
	case errors.Is(err, keycloak.ErrAccountNotReady):
		s.log.Warn("keycloak account is not fully set up", "email", attempt.Email)
		return Login{}, ErrAccountNotReady
	case errors.Is(err, keycloak.ErrRequestRefused):
		s.log.Warn("keycloak login failed", "error", err)
		return Login{}, errRefusedUnhashed // no outage: Keycloak cannot take what was typed
	case err != nil:
		s.log.Warn("keycloak login failed", "error", err)
		return Login{}, errNoAnswer
	}

	// 2. The identity must carry the entered e-mail address – anything else could attach a foreign
	// Keycloak account to somebody's Respawn account. Keycloak also takes the user name, which stays the
	// old address after a change; that one must not log in any more. Whether it must be verified depends on the account
	// (resolveAccountForIdentity)
	if identity.Email == "" || !strings.EqualFold(identity.Email, attempt.Email) {
		s.log.Warn("keycloak identity without matching e-mail address", "subject", identity.Subject)
		return Login{}, errRefusedUnhashed
	}

	// 3. Find, link or create the Respawn account. One that exists may have a code of its own
	provenThere := s.proofFromKeycloak(ctx, client, identity)
	secondFactor := provenThere
	user, err := s.resolveAccountForIdentity(ctx, identity, settings, func(user auth.User) (err error) {
		secondFactor, err = s.requireCodeUnlessProven(ctx, user, attempt, provenThere)
		return err
	}, func() (auth.PasswordHash, error) { return s.hashForNewAccount(ctx, identity, attempt.Password) })
	if errors.Is(err, auth.ErrEmailChanged) {
		return Login{}, auth.ErrPasswordChanged // the address belongs to nobody any more: the caller asks once more
	}
	if err != nil {
		return Login{}, err
	}

	// 4. Log in. The account was not known before Keycloak was asked, so only what changes from here on counts
	proof, err := s.users.LoadPasswordProof(ctx, user.ID)
	if err != nil {
		return Login{}, err
	}
	return s.recordLogin(ctx, user, proof, secondFactor)
}

// hashForNewAccount returns the hash of the password Keycloak has just accepted, for an account that is about to be created; empty if the
// account gets none.
func (s *Service) hashForNewAccount(ctx context.Context, identity keycloak.Identity, password string) (auth.PasswordHash, error) {
	// Keycloak may accept longer passwords than bcrypt can hash. Such an account is created
	// without one (and sets one with "Passwort vergessen") instead of refusing the login.
	if !auth.CanHashPassword(password) {
		s.log.Warn("password from keycloak cannot be stored locally", "subject", identity.Subject)
		return auth.PasswordHash{}, nil
	}
	// A new team member is linked and keeps no local password, so there is nothing to hash. Should
	// the default roles change before the account is created, it has no password like the one above.
	if _, isTeamMember, err := s.loadDefaultRoles(ctx); err != nil || isTeamMember {
		return auth.PasswordHash{}, err
	}
	return hashPassword(ctx, password)
}

// accountCheck decides whether the account found for a Keycloak user may be used. It runs before the account changes in any way and before
// anybody learns that it is locked.
type accountCheck func(user auth.User) error

// withoutLogin is the accountCheck for whoever logs nobody in: the owner of an own code is still asked for it at the next login.
func withoutLogin(auth.User) error { return nil }

// resolveAccountForIdentity returns the Respawn account of a Keycloak user who has proven to be
// one: found by subject, linked by e-mail address (team members only) or created (only if settings
// allow new users). Linking and creating need an address that is verified in Keycloak; an account that
// is linked to this very user already also follows an unverified one. check comes between finding an account that fits and
// changing it (link, address); its error is returned. It is not asked for a new account. loadPasswordHash returns the hash
// of the password Keycloak just accepted or got; it is only asked for a new account, which keeps
// it if it stays unlinked. The login hashes in there, the reset has done it before it changed
// Keycloak. No login is recorded – the login (authenticateThroughKeycloak) does that itself, the
// password reset (ResetPasswordOfKeycloakUser) logs nobody in; it only gets here with a verified
// address (isResettableKeycloakUser). Errors: ErrInvalidCredentials (no fitting account, or new
// users are not allowed, or an address that is not verified; as errRefusedUnhashed as long as nothing was hashed),
// ErrUserInactive, those of loadPasswordHash or an internal error.
func (s *Service) resolveAccountForIdentity(ctx context.Context, identity keycloak.Identity, settings keycloak.Settings,
	check accountCheck, loadPasswordHash func() (auth.PasswordHash, error)) (auth.User, error) {
	// 1. Self-healing: an account that is already linked to this Keycloak user wins, even if
	// the address was changed in Keycloak – the account follows it instead of a second one being created
	linkedUser, err := s.users.FindUserByKeycloakSubject(ctx, identity.Subject)
	if err == nil {
		return s.followKeycloakAddress(ctx, linkedUser, identity, check)
	}
	if !errors.Is(err, auth.ErrNotFound) {
		return auth.User{}, err
	}

	// 2. From here on only the address says whose account it is, so it must be proven
	if !identity.IsEmailVerified {
		s.log.Warn("keycloak identity without verified e-mail address", "subject", identity.Subject)
		return auth.User{}, errRefusedUnhashed
	}

	// 3. An account with this address: link it if it is a team member without a way to log in yet
	existingUser, err := s.users.FindUserByEmail(ctx, identity.Email)
	switch {
	case err == nil:
		return s.linkExistingUser(ctx, existingUser, identity, check)
	case !errors.Is(err, auth.ErrNotFound):
		return auth.User{}, err
	}

	// 4. No account at all: create one if the settings allow it
	if !settings.AllowsNewUsers {
		return auth.User{}, errRefusedUnhashed
	}
	passwordHash, err := loadPasswordHash()
	if err != nil {
		return auth.User{}, err
	}
	return s.createUserFromIdentity(ctx, identity, passwordHash)
}

// followKeycloakAddress returns the account that is linked to the identity, with the address Keycloak has (adoptKeycloakAddress). A locked
// account is refused with ErrUserInactive. check comes before both (resolveAccountForIdentity).
func (s *Service) followKeycloakAddress(ctx context.Context, user auth.User, identity keycloak.Identity, check accountCheck) (auth.User, error) {
	if err := check(user); err != nil {
		return auth.User{}, err
	}
	if !keycloak.IsStoredAs(identity.Email, user.Email) {
		var err error
		if user, err = s.adoptKeycloakAddress(ctx, user); err != nil {
			return auth.User{}, err
		}
	}
	if !user.IsActive {
		return auth.User{}, ErrUserInactive
	}
	return user, nil
}

// adoptKeycloakAddress stores the address that the Keycloak account of user has, fires EmailChanged and returns the account as it is
// afterwards. Keycloak is asked again: the answer to the login may be older than a change that is stored on both sides by now. The
// address may be unverified: Keycloak takes a changed one before it is stored here (changeEmail), and if storing it failed, its owner must
// not be locked out. Then it is not confirmed here either. Without an answer or an address the stored one stays, and the
// next login tries again. Errors: auth.ErrNotFound (the account is gone) or an internal error.
func (s *Service) adoptKeycloakAddress(ctx context.Context, user auth.User) (auth.User, error) {
	// 1. What does Keycloak have right now?
	client, err := s.keycloakClient(ctx)
	if err != nil {
		return user, nil // logged there
	}
	current, err := client.GetUser(ctx, user.KeycloakSubject)
	if err != nil {
		s.log.Warn("keycloak: reading the changed e-mail address failed, keeping the old one", "user_id", user.ID, "error", err)
		return user, nil
	}
	if current.Email == "" || keycloak.IsStoredAs(current.Email, user.Email) {
		return user, nil
	}

	// 2. Store it, unless somebody has changed the address or the link here since the account was loaded
	switch err := s.users.UpdateEmail(ctx, user, current.Email); {
	case errors.Is(err, auth.ErrEmailTaken):
		s.log.Warn("keycloak: new e-mail address is taken locally, keeping the old one", "user_id", user.ID)
		return user, nil
	case err != nil && !errors.Is(err, auth.ErrEmailChanged):
		return auth.User{}, err
	case err == nil:
		s.log.Info("e-mail address adopted from keycloak", "user_id", user.ID, "email", current.Email, "is_verified", current.IsEmailVerified)
		// Verified in Keycloak it counts as confirmed here as well; otherwise the new address has lost the confirmation of the old one
		if current.IsEmailVerified {
			s.confirmEmailFromKeycloak(ctx, user.ID, current.Email)
		}
		s.EmailChanged.Fire(ctx, EmailChange{UserID: user.ID, OldEmail: user.Email})
	}
	return s.users.GetUser(ctx, user.ID)
}

// linkExistingUser links an unlinked team member without local password to the identity.
// Anything else (no team member, linked to another Keycloak user, with a local password
// that was not asked, or with an address that only looks alike) is refused. auth.ErrEmailChanged if it got another address since it
// was found by the one of the identity. check comes before anything is changed (resolveAccountForIdentity).
func (s *Service) linkExistingUser(ctx context.Context, user auth.User, identity keycloak.Identity, check accountCheck) (auth.User, error) {
	// BelongsInKeycloak is false for the first administrator as well. An address that only looks alike belongs to somebody else
	if !user.BelongsInKeycloak() || user.KeycloakSubject != "" || user.HasLocalPassword || !identity.HasExactEmail(user.Email) {
		s.log.Warn("keycloak identity does not fit the account with this e-mail address",
			"user_id", user.ID, "token_subject", identity.Subject, "stored_subject", user.KeycloakSubject)
		return auth.User{}, errRefusedUnhashed
	}
	if err := check(user); err != nil {
		return auth.User{}, err
	}
	if !user.IsActive {
		return auth.User{}, ErrUserInactive
	}
	// The proof of an account without a local password: whoever has set one meanwhile keeps it
	err := s.users.LinkKeycloakSubject(ctx, user, identity.Subject, auth.PasswordProof{})
	if errors.Is(err, auth.ErrKeycloakSubjectTaken) || errors.Is(err, auth.ErrLinkChanged) {
		return auth.User{}, errRefusedUnhashed
	}
	if err != nil {
		return auth.User{}, err
	}
	user.KeycloakSubject = identity.Subject
	s.log.Info("account linked to keycloak", "user_id", user.ID, "email", user.Email)
	// The identity carries this address verified (checked by resolveAccountForIdentity)
	s.confirmEmailFromKeycloak(ctx, user.ID, user.Email)
	if refreshed, err := s.users.GetUser(ctx, user.ID); err == nil {
		user = refreshed
	}
	s.sync.SyncUser(ctx, user.ID)
	return user, nil
}

// createUserFromIdentity creates the Respawn account of an unknown Keycloak user (default
// roles, address and birth date still empty) and returns it. Whether it is linked is decided
// by createAccountForKeycloakUser; an unlinked one keeps passwordHash as its local
// password, so the next login works without asking Keycloak.
func (s *Service) createUserFromIdentity(ctx context.Context, identity keycloak.Identity, passwordHash auth.PasswordHash) (auth.User, error) {
	baseNickname := deriveNickname(identity, identity.Email)
	input := auth.UserInput{
		Profile: auth.Profile{
			Email:     identity.Email,
			FirstName: cleanLine(identity.GivenName),
			LastName:  cleanLine(identity.FamilyName),
		},
		IsActive:        true,
		KeycloakSubject: identity.Subject,
		// Keycloak verified the address: checked by resolveAccountForIdentity, and by the password reset
		// for an account that stays local
		IsEmailConfirmed: true,
	}

	userID, err := s.createAccountForKeycloakUser(ctx, input, passwordHash, baseNickname)
	if errors.Is(err, auth.ErrEmailTaken) || errors.Is(err, auth.ErrKeycloakSubjectTaken) {
		// A parallel login created the account meanwhile
		return auth.User{}, ErrInvalidCredentials
	}
	if err != nil {
		return auth.User{}, err
	}

	user, err := s.users.GetUser(ctx, userID)
	if err != nil {
		return auth.User{}, err
	}
	s.log.Info("account created from keycloak", "user_id", user.ID, "email", user.Email, "is_linked", user.KeycloakSubject != "")
	s.sync.SyncUser(ctx, user.ID)
	return user, nil
}

// loadDefaultRoles returns the roles every new account gets and whether one of them is a team
// role, i.e. whether an account created for a Keycloak user belongs in Keycloak.
func (s *Service) loadDefaultRoles(ctx context.Context) (roleIDs []int64, includesTeamRole bool, err error) {
	roleIDs, err = s.users.DefaultRoleIDs(ctx)
	if err != nil {
		return nil, false, err
	}
	includesTeamRole, err = s.users.HasTeamRole(ctx, roleIDs)
	return roleIDs, includesTeamRole, err
}

// createAccountForKeycloakUser creates the Respawn account for a Keycloak user (login and
// import; the import only calls it for accounts that belong to the team) with the default
// roles. input carries the subject of that user:
//   - If a default role is a team role, the new account belongs in Keycloak: it is linked and
//     gets no local password (auth.Store.CreateLinkedUser).
//   - Otherwise it is created unlinked, with passwordHash if it is not empty. The subject is
//     dropped and Respawn never changes that Keycloak user: it did not create it, and a
//     participant is none of its business.
func (s *Service) createAccountForKeycloakUser(ctx context.Context, input auth.UserInput, passwordHash auth.PasswordHash, baseNickname string) (int64, error) {
	defaultRoleIDs, isTeamMember, err := s.loadDefaultRoles(ctx)
	if err != nil {
		return 0, err
	}
	if isTeamMember {
		return s.createWithFreeNickname(ctx, input, baseNickname, s.users.CreateLinkedUser)
	}
	input.KeycloakSubject = ""
	input.RoleIDs = defaultRoleIDs
	return s.createWithFreeNickname(ctx, input, baseNickname, func(ctx context.Context, input auth.UserInput) (int64, error) {
		return s.users.CreateUser(ctx, input, passwordHash)
	})
}

// createWithFreeNickname creates the account with createAccount, trying the base nickname
// first and then "base-2", "base-3" … (nicknames are unique), as a last resort with a
// random suffix. Other errors (e-mail or subject taken …) are returned unchanged.
func (s *Service) createWithFreeNickname(ctx context.Context, input auth.UserInput, baseNickname string,
	createAccount func(context.Context, auth.UserInput) (int64, error)) (int64, error) {
	for attempt := 1; attempt <= maxNicknameAttempts+maxNicknameRandomAttempts; attempt++ {
		input.Nickname = numberedNickname(baseNickname, attempt)
		userID, err := createAccount(ctx, input)
		if !errors.Is(err, auth.ErrNicknameTaken) {
			return userID, err
		}
	}
	return 0, errors.New("credentials: no free nickname found")
}
