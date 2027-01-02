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
// ErrInvalidCredentials (password wrong, or its one-time code), ErrNoPassword (there is none), ErrAccountNotReady, ErrEmailTaken, ErrAccountRefused, ErrUnavailable, ErrBusy,
// auth.ErrNotFound.
func (s *Service) ChangeOwnEmail(ctx context.Context, user auth.User, current CurrentPassword, email, keepSession string) error {
	return s.withCurrentLink(ctx, user, func(user auth.User) error {
		return s.changeOwnEmail(ctx, user, current, email, keepSession)
	})
}

// changeOwnEmail is ChangeOwnEmail for user as loaded; auth.ErrLinkChanged if it is linked to another Keycloak user by now, or to none.
func (s *Service) changeOwnEmail(ctx context.Context, user auth.User, current CurrentPassword, email, keepSession string) error {
	proof, err := s.requirePassword(ctx, user, current)
	if err != nil {
		return err
	}
	return s.replaceOwnEmail(ctx, user, email, func() error {
		oldEmail, err := s.users.ChangeOwnEmail(ctx, user, email, proof, keepSession)
		if err != nil && s.usesKeycloak(user) && !isEmailRefusedByStore(err) {
			oldEmail = user.Email // Keycloak has the new address, the next login brings it here
		} else if err != nil {
			return err // nothing has changed anywhere, or not for long
		}
		s.reportEmailChange(ctx, user.ID, oldEmail, email)
		return err
	})
}

// CheckNewEmail checks the current password of a logged-in user and whether another account has the address email, here or for a linked
// account in Keycloak. It changes nothing: the address is only noted until its owner has confirmed it (internal/emailconfirm), and
// with the proof it is noted only while the password is still the same. Somebody else can get the address until then, so
// ReplaceWithConfirmedEmail finds out again. Errors: as ChangeOwnEmail without ErrAccountRefused.
func (s *Service) CheckNewEmail(ctx context.Context, user auth.User, current CurrentPassword, email string) (auth.PasswordProof, error) {
	var proof auth.PasswordProof
	err := s.withCurrentLink(ctx, user, func(user auth.User) error {
		var err error
		if proof, err = s.requirePassword(ctx, user, current); err != nil {
			return err
		}
		if err := s.requireEmailFree(ctx, user, email); err != nil || !s.usesKeycloak(user) {
			return err
		}
		return s.requireEmailFreeInKeycloak(ctx, user, email)
	})
	return proof, err
}

// ReplaceWithConfirmedEmail gives an account that still has the address oldEmail the address email, whose mailbox was proven with a
// link: it counts as confirmed right away. The sessions of the account end except keepSession, and EmailChanged fires once the address
// is saved. In Keycloak it is still unverified afterwards, the caller goes on with ConfirmEmailInKeycloak. Errors: ErrEmailTaken,
// ErrAccountRefused, auth.ErrEmailChanged, auth.ErrUserInactive and auth.ErrNotFound are final, another try would end the same way;
// ErrUnavailable and any other error are not.
func (s *Service) ReplaceWithConfirmedEmail(ctx context.Context, userID int64, oldEmail, email, keepSession string) error {
	user, err := s.users.GetUser(ctx, userID)
	if err != nil {
		return err
	}
	return s.withCurrentLink(ctx, user, func(user auth.User) error {
		// Before Keycloak changes; the store compares again when it holds the row
		switch {
		case user.Email != oldEmail:
			return auth.ErrEmailChanged
		case !user.IsActive:
			return auth.ErrUserInactive
		}
		return s.replaceOwnEmail(ctx, user, email, func() error {
			if err := s.users.SetConfirmedEmail(ctx, user, email, keepSession); err != nil {
				return err
			}
			s.reportEmailChange(ctx, user.ID, oldEmail, email)
			return nil
		})
	})
}

// replaceOwnEmail is changeEmail for an address the owner of the account has chosen. If the store refuses it in save, although Keycloak
// has taken it, Keycloak gets the old one back: otherwise it would stand there unproven, and with "Edit username" on nobody
// could log in with the old one any more.
func (s *Service) replaceOwnEmail(ctx context.Context, user auth.User, email string, save func() error) error {
	isRefused := false
	previousEmail, err := s.changeEmail(ctx, user, email, func() error {
		err := save()
		isRefused = isEmailRefusedByStore(err)
		return err
	})
	if isRefused && s.usesKeycloak(user) {
		s.restoreEmailInKeycloak(ctx, user, previousEmail)
	}
	return err
}

// isEmailRefusedByStore reports whether err, from saving a new address here, means that the account keeps the one it has: its password,
// link or address changed meanwhile, it was locked, or somebody else has the new address by now. After any other error only the answer
// may be missing.
func isEmailRefusedByStore(err error) bool {
	return errors.Is(err, auth.ErrPasswordChanged) || errors.Is(err, auth.ErrLinkChanged) || errors.Is(err, ErrEmailTaken) ||
		errors.Is(err, auth.ErrEmailChanged) || errors.Is(err, ErrUserInactive)
}

// reportEmailChange fires EmailChanged unless oldEmail and newEmail are the same mailbox.
func (s *Service) reportEmailChange(ctx context.Context, userID int64, oldEmail, newEmail string) {
	if !auth.IsSameEmail(oldEmail, newEmail) {
		s.EmailChanged.Fire(ctx, EmailChange{UserID: userID, OldEmail: oldEmail})
	}
}

// requireEmailFree returns ErrEmailTaken if another account than user has the address email here.
func (s *Service) requireEmailFree(ctx context.Context, user auth.User, email string) error {
	owner, err := s.users.FindUserByEmail(ctx, email)
	switch {
	case errors.Is(err, auth.ErrNotFound):
		return nil
	case err != nil:
		return err
	case owner.ID != user.ID:
		return ErrEmailTaken
	}
	return nil
}

// requireEmailFreeInKeycloak is requireEmailFree for the users of Keycloak, who need not have an account here; user is linked.
// ErrUnavailable if Keycloak does not answer.
func (s *Service) requireEmailFreeInKeycloak(ctx context.Context, user auth.User, email string) error {
	client, err := s.keycloakClient(ctx)
	if err != nil {
		return err
	}
	owner, err := client.FindUserByEmail(ctx, email)
	switch {
	case err != nil:
		s.log.Warn("keycloak: looking up a new e-mail address failed", "user_id", user.ID, "error", err)
		return ErrUnavailable
	case owner != nil && owner.ID != user.KeycloakSubject:
		return ErrEmailTaken
	}
	return nil
}

// changeEmail is the common part of replaceOwnEmail and UpdateUser; save writes the address into the
// database – UpdateUser also sets the password and saves the rest there –, for a linked account after Keycloak
// has taken the address. There it counts as unverified until it is confirmed here (ConfirmEmailInKeycloak); previous
// is what Keycloak had before. Errors: ErrEmailTaken, ErrUnavailable and those of save. ErrAccountRefused if Keycloak does not
// take a value, never a *NameRefusedError: a name it refuses here is the one it has stored, not the one in the form.
func (s *Service) changeEmail(ctx context.Context, user auth.User, email string, save func() error) (previous keycloak.StoredEmail, err error) {
	if !s.usesKeycloak(user) {
		return keycloak.StoredEmail{}, save()
	}

	// 1. Refuse an address of another local account before Keycloak changes
	if err := s.requireEmailFree(ctx, user, email); err != nil {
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
	// (restoreEmailInKeycloak): UpdateUser if the password was refused, replaceOwnEmail if the store refused the address
	if err := save(); err != nil {
		s.log.Warn("keycloak took the new e-mail address but the rest of the change failed", "user_id", user.ID, "error", err)
		return previous, err
	}
	s.sync.SyncUser(ctx, user.ID)
	return previous, nil
}
