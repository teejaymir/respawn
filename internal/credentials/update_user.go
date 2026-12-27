// Saving the form of the user administration – in Keycloak and the local database together.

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

// restoreTimeout limits what still puts Keycloak right after a change that went no further (restoreEmailInKeycloak,
// abandonLink) or took a new password (replaceCopyAndEndSessions). It does not end with the request. Disabling a Keycloak
// account that belongs to nobody has a time limit of its own (keycloaksync.DisableUnlinked).
const restoreTimeout = 20 * time.Second

// UpdateUser saves the user administration form for an existing account (user is the
// stored state, input the submitted one) and returns the account afterwards. loadedUpdatedAt is
// updated_at of the account as the form was loaded; an outdated form changes nothing, in Keycloak
// neither. Password and e-mail address change only when the rest is expected to be saved as well:
//   - Accounts not managed by Keycloak save everything – password included – in one
//     transaction of the store, so a field error (nickname or LAN card taken, last
//     administrator) changes nothing at all.
//   - A new password for a team member that is not linked yet goes to the Keycloak account with its
//     address first, if there is one with a password (updateUnlinkedUser): the link would bring back the old one.
//   - An account that loses its last team role with this save is treated like a local one:
//     address and password are only saved here, then it is released from Keycloak.
//   - Linked accounts change Keycloak first (updateLinkedUser), because a Keycloak failure
//     must not leave a half-changed local row.
//
// Errors: ErrEmailTaken, ErrPasswordRejected, ErrAccountRefused, ErrUnavailable, ErrBusy and those of auth.Store.UpdateUser,
// above all auth.ErrChanged.
func (s *Service) UpdateUser(ctx context.Context, user auth.User, loadedUpdatedAt time.Time, input auth.UserInput,
	shouldUpdateRoles bool, keepSession string) (auth.User, error) {
	// 1. Refuse an outdated form before anything is hashed or changed in Keycloak. This is only the early answer:
	// the store compares again when it holds the row
	if !user.UpdatedAt.Equal(loadedUpdatedAt) {
		return auth.User{}, auth.ErrChanged
	}

	// 2. Leaving the team: a password sent to Keycloak now would be lost with the release
	isManagedByKeycloak := s.usesKeycloak(user)
	if isManagedByKeycloak && shouldUpdateRoles {
		staysInTeam, err := s.users.HasTeamRole(ctx, input.RoleIDs)
		if err != nil {
			return auth.User{}, err
		}
		isManagedByKeycloak = staysInTeam
	}

	// 3. Save, for local accounts including the password (the store ends the other sessions in the same transaction)
	save := func(ctx context.Context, passwordHash auth.PasswordHash) (auth.User, error) {
		return s.users.UpdateUser(ctx, user, loadedUpdatedAt, input, passwordHash, shouldUpdateRoles, keepSession)
	}
	var (
		savedUser auth.User
		err       error
	)
	if isManagedByKeycloak {
		savedUser, err = s.updateLinkedUser(ctx, user, input, keepSession, save)
	} else {
		savedUser, err = s.updateUnlinkedUser(ctx, user, loadedUpdatedAt, input, shouldUpdateRoles, save)
	}
	if err != nil {
		return auth.User{}, err
	}

	// 4. Joining or leaving the team, roles, lock and names are visible in Keycloak. After the local save, best effort;
	// also reached when changeEmail has synchronised already (UpdateAccount then sends nothing). Roles, lock and
	// nickname are visible in Discord too.
	s.sync.SyncUser(ctx, user.ID)
	s.discordSync.SyncUser(ctx, user.ID)

	// 5. The synchronisation may have linked or released the account. If it was deleted by now, the saved
	// state is the answer: the change itself did succeed.
	if synchronizedUser, err := s.users.GetUser(ctx, user.ID); err == nil {
		savedUser = synchronizedUser
	}
	return savedUser, nil
}

// updateLinkedUser is the part of UpdateUser for an account whose credentials are in Keycloak: address and password
// change there first, then save writes everything into the database at once. The address must not be saved here before
// the rest, or the form would be outdated by its own save; and nothing may synchronise the account in between, or
// Keycloak would get the old address back (changeEmail synchronises after save).
//
// If Keycloak takes the address but not the password, or does not answer to it, nothing is saved here and Keycloak
// gets the stored address back (restoreEmailInKeycloak): whoever gives up then can still log in with it.
// What the store refuses after both (a form outdated in the last moment, the last administrator, a value taken in
// between) leaves the change in Keycloak: the next login follows the address there through the subject, and with
// the account synchronisation on its next run puts the one from here back.
func (s *Service) updateLinkedUser(ctx context.Context, user auth.User, input auth.UserInput, keepSession string,
	save func(context.Context, auth.PasswordHash) (auth.User, error)) (auth.User, error) {
	// 1. Refuse taken values before Keycloak changes
	if err := s.users.CheckNicknameAndLANCardFree(ctx, user.ID, input.Nickname, input.LANCardID); err != nil {
		return auth.User{}, err
	}

	// 2. Hash before anything changes in Keycloak (see hashPassword)
	newCopy, err := hashLocalCopy(ctx, input.Password, user, s.keycloak.Current())
	if err != nil {
		return auth.User{}, err
	}

	// 3. The password in Keycloak, including the copy – nothing is left of it for the store –, then the database
	var (
		savedUser       auth.User
		isPasswordUnset bool // Keycloak refused the password or did not answer
	)
	savePasswordAndRest := func() error {
		if input.Password != "" {
			userWithNewEmail := user
			userWithNewEmail.Email = input.Email
			if err := s.setPasswordInKeycloak(ctx, userWithNewEmail, input.Password, newCopy, keepSession,
				"keycloak refused a password set by an administrator"); err != nil {
				isPasswordUnset = errors.Is(err, ErrPasswordRejected) || errors.Is(err, ErrUnavailable)
				return err
			}
		}
		var err error
		savedUser, err = save(ctx, auth.PasswordHash{})
		return err
	}

	// 4. All of that after the address has changed in Keycloak
	if input.Email == user.Email {
		err = savePasswordAndRest()
	} else {
		var previousEmail keycloak.StoredEmail
		previousEmail, err = s.changeEmail(ctx, user, input.Email, savePasswordAndRest)
		if isPasswordUnset {
			s.restoreEmailInKeycloak(ctx, user, previousEmail)
		}
	}
	return savedUser, err
}

// restoreEmailInKeycloak gives a linked account the address stored here back in Keycloak, after a save that changed
// it there went no further. The stored address is read again: a login in between may have brought the new one here.
// If it is still that of user and the one Keycloak had before the save (previous), it is as verified there as it was. For any other
// only its confirmation here counts, or an unproven address would inherit what was proven for another one: Keycloak has the same k
// for a Kelvin sign and for the k it was corrected to meanwhile.
// It also runs when the request has ended meanwhile. Best effort: a failure is only logged, then the next login
// with the new address or the account synchronisation brings both sides together.
func (s *Service) restoreEmailInKeycloak(ctx context.Context, user auth.User, previous keycloak.StoredEmail) {
	ctx, cancel := detach.FromRequest(ctx, restoreTimeout)
	defer cancel()
	storedUser, err := s.users.GetUser(ctx, user.ID)
	if err == nil {
		isVerified := storedUser.IsEmailConfirmed()
		if auth.IsSameEmail(user.Email, storedUser.Email) && keycloak.IsStoredAs(previous.Address, storedUser.Email) {
			isVerified = previous.IsVerified
		}
		var client *keycloak.Client
		if client, err = s.keycloakClient(ctx); err == nil {
			err = client.UpdateAccount(ctx, user.KeycloakSubject, keycloak.AccountChanges{Email: &storedUser.Email, IsEmailVerified: &isVerified})
			keycloaksync.DisableIfReleased(ctx, s.users, client, user, s.log)
		}
	}
	if err != nil {
		s.log.Warn("keycloak: restoring the e-mail address after a failed save failed", "user_id", user.ID, "error", err)
		return
	}
	s.log.Info("keycloak: e-mail address restored after a failed save", "user_id", user.ID)
}
