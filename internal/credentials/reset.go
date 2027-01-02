// Password reset of users that exist only in Keycloak ("Passwort vergessen?"). Local and
// linked accounts are reset through ResetPassword; the mail, the links and their limits live
// in internal/passwordreset, which calls the two methods here.

package credentials

import (
	"context"
	"errors"
	"strings"

	"respawn/internal/auth"
	"respawn/internal/keycloak"
	"respawn/internal/mail"
)

// FindKeycloakUserForReset looks for a Keycloak user that may reset its password although
// Respawn has no account with this address yet. Found only if Keycloak is on, the settings
// allow new users (the account is created when the link is redeemed), the Keycloak user is
// enabled with a verified address, and no local account is linked to it yet (a linked
// account is reset through ResetPassword). Errors of Keycloak are logged and returned as
// ErrUnavailable.
//
// address is the one Keycloak has, and the mail must go there: The comparison ignores case, and
// for that it also takes characters as equal that belong to different mailboxes (the Kelvin sign
// and k). A link sent to the address as typed could reach somebody else.
func (s *Service) FindKeycloakUserForReset(ctx context.Context, email string) (subject, address string, isFound bool, err error) {
	// 1. Only with Keycloak on and new users allowed
	settings, isEnabled := s.currentSettings()
	if !isEnabled || !settings.AllowsNewUsers {
		return "", "", false, nil
	}

	// 2. Ask Keycloak
	client, err := s.keycloakClient(ctx)
	if err != nil {
		return "", "", false, err
	}
	keycloakUser, err := client.FindUserByEmail(ctx, email)
	if err != nil {
		// No address in the log: the request comes from anybody
		s.log.Warn("keycloak: looking up the account for a password reset failed", "error", err)
		return "", "", false, ErrUnavailable
	}
	if keycloakUser == nil || !isResettableKeycloakUser(*keycloakUser, email) {
		return "", "", false, nil
	}
	address = strings.TrimSpace(keycloakUser.Email)
	if !mail.IsValidAddress(address) {
		return "", "", false, nil
	}

	// 3. Not linked to a Respawn account yet
	_, err = s.users.FindUserByKeycloakSubject(ctx, keycloakUser.ID)
	switch {
	case err == nil:
		return "", "", false, nil
	case !errors.Is(err, auth.ErrNotFound):
		return "", "", false, err
	}
	return keycloakUser.ID, address, true, nil
}

// ResetPasswordOfKeycloakUser redeems a reset link of a Keycloak user without Respawn
// account (see FindKeycloakUserForReset). If the Respawn account is managed by Keycloak (see
// isResetInKeycloak), the new password is set in Keycloak and the account is found, linked or
// created exactly like the login does it. Otherwise the password is set locally, and the Keycloak user gets it
// as well only if the account is a team member that will be linked to it (resetLocallyForKeycloakUser). Either way
// all sessions of the account end and nobody is logged in. The account is only created here, when the owner of the
// address has proven it by clicking the link – never when somebody merely requests a reset
// for an address, so strangers cannot create accounts (decision of issue #63).
//
// Errors: ErrInvalidCredentials (the Keycloak user is gone, disabled, unverified or has
// another address than the link was sent to; or no account may be created or changed),
// ErrPasswordRejected (Keycloak's password policy), ErrUserInactive, auth.ErrEmailChanged and auth.ErrNotFound (the
// Respawn account got another address in the last moment or is gone), ErrUnavailable (also for an account that was linked
// meanwhile and has no place for the password of this link any more), ErrBusy (nothing was changed) or an internal error.
func (s *Service) ResetPasswordOfKeycloakUser(ctx context.Context, subject, email, newPassword string) (auth.User, error) {
	// 1. Keycloak must be on
	settings, isEnabled := s.currentSettings()
	if !isEnabled {
		return auth.User{}, ErrUnavailable
	}
	client, err := s.keycloakClient(ctx)
	if err != nil {
		return auth.User{}, err
	}

	// 2. Hash before anything is compared or changed: it may wait for a place. Without one the link stays valid (ErrBusy)
	passwordHash, err := hashPassword(ctx, newPassword)
	if err != nil {
		return auth.User{}, err
	}

	// 3. If the account is linked just then, its password belongs in Keycloak from that moment on: decide once more. Linked to another Keycloak
	// user it is refused the second time, but a new link, which then goes to the account itself, will work
	user, err := s.resetForKeycloakUser(ctx, client, settings, subject, email, passwordHash, newPassword)
	if !errors.Is(err, auth.ErrLinkChanged) {
		return user, err
	}
	user, err = s.resetForKeycloakUser(ctx, client, settings, subject, email, passwordHash, newPassword)
	if errors.Is(err, auth.ErrLinkChanged) || errors.Is(err, ErrInvalidCredentials) {
		return auth.User{}, ErrUnavailable
	}
	return user, err
}

// resetForKeycloakUser is ResetPasswordOfKeycloakUser with a hashed password. It checks the Keycloak user and decides on which side the
// password belongs; auth.ErrLinkChanged if the account got a link after that.
func (s *Service) resetForKeycloakUser(ctx context.Context, client *keycloak.Client, settings keycloak.Settings, subject, email string,
	passwordHash auth.PasswordHash, newPassword string) (auth.User, error) {
	// 1. The Keycloak user must still be the one the link was sent to
	keycloakUser, err := client.GetUser(ctx, subject)
	switch {
	case errors.Is(err, keycloak.ErrNotFound):
		return auth.User{}, ErrInvalidCredentials
	case err != nil:
		s.log.Warn("keycloak: reading the account for a password reset failed", "subject", subject, "error", err)
		return auth.User{}, ErrUnavailable
	}
	if keycloakUser.ID != subject || !isResettableKeycloakUser(*keycloakUser, email) || !keycloakUser.HasExactEmail(email) {
		return auth.User{}, ErrInvalidCredentials
	}

	// 2. Not a team member, or one with a local password: the password is local
	identity := identityFromKeycloakUser(*keycloakUser)
	isInKeycloak, err := s.isResetInKeycloak(ctx, identity)
	if err != nil {
		return auth.User{}, err
	}
	if !isInKeycloak {
		return s.resetLocallyForKeycloakUser(ctx, client, *keycloakUser, settings, passwordHash, newPassword)
	}

	// 3. Set the password in Keycloak
	if err := s.replaceKeycloakPassword(ctx, client, PasswordChange{KeycloakSubject: subject, Email: identity.Email}, newPassword,
		"keycloak refused the password of a password reset"); err != nil {
		return auth.User{}, err
	}
	return s.finishResetInKeycloak(ctx, identity, settings, passwordHash)
}

// finishResetInKeycloak is the local part of ResetPasswordOfKeycloakUser after Keycloak has taken the new
// password: account, local copy, sessions. PasswordChanged fires in any case, also if one of them fails.
func (s *Service) finishResetInKeycloak(ctx context.Context, identity keycloak.Identity, settings keycloak.Settings,
	passwordHash auth.PasswordHash) (auth.User, error) {
	change := PasswordChange{KeycloakSubject: identity.Subject, Email: identity.Email}
	defer func() { s.PasswordChanged.Fire(ctx, change) }()

	// 1. Find, link or create the Respawn account, as the login would on the next attempt. The own one-time code is not asked for: nobody is
	// logged in here, and the next login still needs it
	user, err := s.resolveAccountForIdentity(ctx, identity, settings, withoutLogin, func() (auth.PasswordHash, error) { return passwordHash, nil })
	if err != nil {
		return auth.User{}, err
	}
	change.UserID = user.ID

	// 2. Local copy, and no session survives the reset
	if err := s.replaceCopyAndEndSessions(ctx, user, localCopyOf(passwordHash, settings), ""); err != nil {
		return auth.User{}, err
	}
	s.log.Info("password of keycloak account reset", "user_id", user.ID)
	return user, nil
}

// isResetInKeycloak reports whether redeeming the link of a Keycloak user sets the password in
// Keycloak: an account is linked to that user meanwhile, the account with this address is a
// team member that the reset can link (unlinked, no local password), or there is no account
// yet and the new one gets a team role by default. ErrInvalidCredentials if the account found has an address that only
// looks alike (keycloak.AdminUser.HasExactEmail): the link has not proven that one, so neither side may change.
func (s *Service) isResetInKeycloak(ctx context.Context, identity keycloak.Identity) (bool, error) {
	// 1. Linked meanwhile
	_, err := s.users.FindUserByKeycloakSubject(ctx, identity.Subject)
	if err == nil {
		return true, nil
	}
	if !errors.Is(err, auth.ErrNotFound) {
		return false, err
	}

	// 2. An account with this address
	existingUser, err := s.users.FindUserByEmail(ctx, identity.Email)
	if err == nil {
		if !identity.HasExactEmail(existingUser.Email) {
			s.log.Warn("keycloak: password reset refused, the account has another e-mail address that only looks alike",
				"user_id", existingUser.ID, "subject", identity.Subject)
			return false, ErrInvalidCredentials
		}
		return existingUser.BelongsInKeycloak() && existingUser.KeycloakSubject == "" && !existingUser.HasLocalPassword, nil
	}
	if !errors.Is(err, auth.ErrNotFound) {
		return false, err
	}

	// 3. No account yet: the default roles decide
	_, isTeamMember, err := s.loadDefaultRoles(ctx)
	return isTeamMember, err
}

// resetLocallyForKeycloakUser redeems the link for an account whose password is here: the
// account with the address of the Keycloak user gets the new local password, or the account is
// created unlinked with it (only if settings allow new users). The link proved that the person
// owns the address, which is all a local password reset asks for. The Keycloak user stays untouched unless the
// account is a team member that will be linked to it (resetExistingOfKeycloakUser). Returns the account and ends
// all of its sessions. Errors: ErrInvalidCredentials (first administrator, account linked to
// another Keycloak user or with an address that only looks alike, or no account may be created), ErrUserInactive, ErrPasswordRejected, auth.ErrEmailChanged and
// auth.ErrNotFound (the account got another address meanwhile or is gone), auth.ErrLinkChanged (it was linked meanwhile), ErrUnavailable
// (Keycloak failed) or an internal error.
func (s *Service) resetLocallyForKeycloakUser(ctx context.Context, client *keycloak.Client, keycloakUser keycloak.AdminUser, settings keycloak.Settings,
	passwordHash auth.PasswordHash, newPassword string) (auth.User, error) {
	identity := identityFromKeycloakUser(keycloakUser)
	user, err := s.users.FindUserByEmail(ctx, identity.Email)
	switch {
	case errors.Is(err, auth.ErrNotFound):
		if !settings.AllowsNewUsers {
			return auth.User{}, ErrInvalidCredentials
		}
		// Created with the new password. The account is not linked, but links from before it existed belong to the Keycloak user
		if user, err = s.createUserFromIdentity(ctx, identity, passwordHash); err != nil {
			return auth.User{}, err
		}
		s.PasswordChanged.Fire(ctx, PasswordChange{UserID: user.ID, KeycloakSubject: identity.Subject, Email: identity.Email})
	case err != nil:
		return auth.User{}, err
	case user.IsFirstAdmin || user.KeycloakSubject != "" || !identity.HasExactEmail(user.Email):
		return auth.User{}, ErrInvalidCredentials
	case !user.IsActive:
		return auth.User{}, ErrUserInactive
	default:
		if err := s.resetExistingOfKeycloakUser(ctx, client, user, keycloakUser, passwordHash, newPassword); err != nil {
			return auth.User{}, err
		}
	}
	s.log.Info("password of local account reset through a keycloak user's link", "user_id", user.ID)
	return user, nil
}

// resetExistingOfKeycloakUser is resetLocallyForKeycloakUser for user, an account that exists and is not linked. If it is a team member, it
// will be linked to keycloakUser, so that one gets the new password first. Only the address is proven, and only an account without a link
// belongs here: linked meanwhile is auth.ErrLinkChanged.
func (s *Service) resetExistingOfKeycloakUser(ctx context.Context, client *keycloak.Client, user auth.User, keycloakUser keycloak.AdminUser,
	passwordHash auth.PasswordHash, newPassword string) error {
	subject := ""
	if user.BelongsInKeycloak() {
		var err error
		if subject, err = s.subjectWithPassword(ctx, client, user, keycloakUser); err != nil {
			return err
		}
	}
	// The hook gets the Keycloak user in any case: open links may belong to it
	change := PasswordChange{UserID: user.ID, KeycloakSubject: keycloakUser.ID, Email: keycloakUser.Email}
	return s.saveWithPasswordInKeycloak(ctx, client, subject, change, newPassword, "keycloak refused the password of a password reset",
		func(ctx context.Context) error {
			return s.saveReset(ctx, user, passwordHash, keycloakUser.Email, subject)
		})
}

// isResettableKeycloakUser reports whether a Keycloak user may reset its password through a
// link sent to email: enabled, with a verified address that equals email (regardless of
// case). An unverified address proves nothing, so it never gets a link. It is asked for an address somebody typed, and the
// link goes to the one in Keycloak; whoever redeems the link asks HasExactEmail as well.
func isResettableKeycloakUser(keycloakUser keycloak.AdminUser, email string) bool {
	return keycloakUser.IsEnabled && keycloakUser.IsEmailVerified && keycloakUser.Email != "" &&
		strings.EqualFold(strings.TrimSpace(keycloakUser.Email), strings.TrimSpace(email))
}

// identityFromKeycloakUser turns the admin view of a Keycloak user into the identity that
// resolveAccountForIdentity expects (as the ID token of a login would carry it). Callers
// check the verified address first (isResettableKeycloakUser).
func identityFromKeycloakUser(keycloakUser keycloak.AdminUser) keycloak.Identity {
	return keycloak.Identity{
		Subject:           keycloakUser.ID,
		Email:             keycloakUser.Email,
		IsEmailVerified:   keycloakUser.IsEmailVerified,
		PreferredUsername: keycloakUser.Username,
		GivenName:         keycloakUser.FirstName,
		FamilyName:        keycloakUser.LastName,
	}
}
