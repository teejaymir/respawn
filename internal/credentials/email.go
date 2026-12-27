// Changing the login e-mail address – in Keycloak and the local database together.

package credentials

import (
	"context"
	"errors"

	"respawn/internal/auth"
	"respawn/internal/keycloak"
	"respawn/internal/keycloaksync"
)

// ChangeOwnEmail changes the login e-mail address of a logged-in user after checking the current password,
// ends the user's other sessions (keepSession stays) and fires EmailChanged: a stolen session alone must not
// be enough to move the account to another mailbox, from where the password could be reset. The caller refuses
// an impersonation: the administrator is not the owner, and only the caller knows the session. Errors:
// ErrInvalidCredentials (password wrong), ErrNoPassword (there is none), ErrEmailTaken, ErrAccountRefused, ErrUnavailable, ErrBusy,
// auth.ErrNotFound.
func (s *Service) ChangeOwnEmail(ctx context.Context, user auth.User, currentPassword, email, keepSession string) error {
	return s.withCurrentLink(ctx, user, func(user auth.User) error {
		return s.changeOwnEmail(ctx, user, currentPassword, email, keepSession)
	})
}

// changeOwnEmail is ChangeOwnEmail for user as loaded; auth.ErrLinkChanged if it is linked to another Keycloak user by now, or to none.
func (s *Service) changeOwnEmail(ctx context.Context, user auth.User, currentPassword, email, keepSession string) error {
	proof, err := s.requirePassword(ctx, user, currentPassword)
	if err != nil {
		return err
	}
	isRefused := false // the store refused the change: Keycloak gets the old address back, if it had taken the new one
	previousEmail, err := s.changeEmail(ctx, user, email, func() error {
		oldEmail, err := s.users.ChangeOwnEmail(ctx, user, email, proof, keepSession)
		isRefused = errors.Is(err, auth.ErrPasswordChanged) || errors.Is(err, auth.ErrLinkChanged)
		if isRefused || err != nil && !s.usesKeycloak(user) {
			return err // nothing has changed anywhere, or not for long
		}
		if err != nil {
			oldEmail = user.Email // Keycloak has the new address, the next login brings it here
		}
		if !auth.IsSameEmail(oldEmail, email) {
			s.EmailChanged.Fire(ctx, EmailChange{UserID: user.ID, OldEmail: oldEmail})
		}
		return err
	})
	if isRefused && s.usesKeycloak(user) {
		s.restoreEmailInKeycloak(ctx, user, previousEmail)
	}
	return err
}

// changeEmail is the common part of ChangeOwnEmail and UpdateUser; save writes the address into the
// database – UpdateUser also sets the password and saves the rest there –, for a linked account after Keycloak
// has taken the address. There it counts as unverified until it is confirmed here (ConfirmEmailInKeycloak); previous
// is what Keycloak had before. Errors: ErrEmailTaken, ErrUnavailable and those of save. ErrAccountRefused if Keycloak does not
// take a value, never a *NameRefusedError: a name it refuses here is the one it has stored, not the one in the form.
func (s *Service) changeEmail(ctx context.Context, user auth.User, email string, save func() error) (previous keycloak.StoredEmail, err error) {
	if !s.usesKeycloak(user) {
		return keycloak.StoredEmail{}, save()
	}

	// 1. Refuse an address of another local account before Keycloak changes
	owner, err := s.users.FindUserByEmail(ctx, email)
	if err == nil && owner.ID != user.ID {
		return keycloak.StoredEmail{}, ErrEmailTaken
	}
	if err != nil && !errors.Is(err, auth.ErrNotFound) {
		return keycloak.StoredEmail{}, err
	}

	// 2. Keycloak first
	client, err := s.keycloakClient(ctx)
	if err != nil {
		return keycloak.StoredEmail{}, err
	}
	previous, err = client.UpdateEmail(ctx, user.KeycloakSubject, email, !auth.IsSameEmail(user.Email, email))
	keycloaksync.DisableIfReleased(ctx, s.users, client, user, s.log)
	switch {
	case errors.Is(err, keycloak.ErrEmailTaken):
		return keycloak.StoredEmail{}, ErrEmailTaken
	case errors.Is(err, keycloak.ErrAccountRefused):
		s.log.Warn("keycloak refused to change the e-mail address", "user_id", user.ID, "error", err)
		return keycloak.StoredEmail{}, ErrAccountRefused
	case err != nil:
		s.log.Warn("keycloak: changing the e-mail address failed", "user_id", user.ID, "error", err)
		return keycloak.StoredEmail{}, ErrUnavailable
	}

	// 3. Then the rest. If this fails the next login follows the Keycloak address, unless the caller puts the old one back
	// (restoreEmailInKeycloak): UpdateUser if the password was refused, ChangeOwnEmail if it was replaced or the link changed meanwhile
	if err := save(); err != nil {
		s.log.Warn("keycloak took the new e-mail address but the rest of the change failed", "user_id", user.ID, "error", err)
		return previous, err
	}
	s.sync.SyncUser(ctx, user.ID)
	return previous, nil
}
