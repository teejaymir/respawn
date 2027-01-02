// New passwords for accounts that are not linked, although Keycloak may have an account with their address already.

package credentials

import (
	"context"
	"errors"
	"time"

	"respawn/internal/auth"
	"respawn/internal/detach"
	"respawn/internal/keycloak"
)

// A team member that is not linked yet is linked sooner or later: by the synchronisation right after the save, at the end of a full
// run, or at the next login. If Keycloak has an account with its address and a password, that password decides from then on, and nobody
// knows the new one any more. So Keycloak gets the new password before it is saved here (#242). All three ways – user administration,
// reset link of the account and reset link of its Keycloak user – take the same steps: hash, load the account again and compare,
// find the Keycloak account, saveWithPasswordInKeycloak.

// ---------- Finding the Keycloak account ----------

// findAccountWithPassword returns the Keycloak account that user would be linked to, if it has a password; "" if there is none, then the
// new password belongs only here. The caller makes sure that user is a team member and has proven user.Email. Errors:
// ErrUnavailable or an internal error.
func (s *Service) findAccountWithPassword(ctx context.Context, client *keycloak.Client, user auth.User) (subject string, err error) {
	existing, err := client.FindUserByEmail(ctx, user.Email)
	if err != nil {
		s.log.Warn("keycloak: looking up the account for a new password failed", "user_id", user.ID, "error", err)
		return "", ErrUnavailable
	}
	if existing == nil {
		return "", nil
	}
	return s.subjectWithPassword(ctx, client, user, *existing)
}

// subjectWithPassword is findAccountWithPassword for a Keycloak account that is loaded already. Its address must be proven there as well
// and exactly that of user, or the password of a stranger would be replaced. Whether it is enabled does not count: it is
// disabled after leaving the team, and the link enables it.
func (s *Service) subjectWithPassword(ctx context.Context, client *keycloak.Client, user auth.User, existing keycloak.AdminUser) (subject string, err error) {
	if !existing.IsEmailVerified || !existing.HasExactEmail(user.Email) {
		return "", nil
	}
	_, err = s.users.FindUserByKeycloakSubject(ctx, existing.ID)
	switch {
	case err == nil:
		return "", nil // it belongs to an account already
	case !errors.Is(err, auth.ErrNotFound):
		return "", err
	}
	methods, err := client.LoginMethods(ctx, existing.ID)
	if err != nil {
		s.log.Warn("keycloak: checking for a password failed", "user_id", user.ID, "error", err)
		return "", ErrUnavailable
	}
	if !methods.HasPassword {
		return "", nil
	}
	return existing.ID, nil
}

// ---------- Setting the password there and here ----------

// saveWithPasswordInKeycloak sets the new password in the Keycloak account subject and then calls save, which stores it here. Without a
// subject there is only save. From Keycloak on, both run to their end without the browser as well. PasswordChanged fires once, as
// soon as one of the two sides has the password: also if save fails afterwards, because Keycloak keeps it (nobody knows the old one).
// change is what the hook tells; a subject replaces the one in it. Errors: ErrPasswordRejected and ErrUnavailable, then save was not
// called, and those of save.
func (s *Service) saveWithPasswordInKeycloak(ctx context.Context, client *keycloak.Client, subject string, change PasswordChange,
	newPassword, rejectedLogMessage string, save func(context.Context) error) error {
	// 1. Only here
	if subject == "" {
		if err := save(ctx); err != nil {
			return err
		}
		s.PasswordChanged.Fire(ctx, change)
		return nil
	}

	// 2. Keycloak
	change.KeycloakSubject = subject
	ctx, cancel := detach.FromRequest(ctx, keycloakChangeTimeout)
	defer cancel()
	if err := s.replaceKeycloakPassword(ctx, client, change, newPassword, rejectedLogMessage); err != nil {
		return err
	}
	// The hook comes last, see setPasswordInKeycloak
	defer s.PasswordChanged.Fire(ctx, change)

	// 3. Here
	err := save(ctx)
	if err != nil {
		s.log.Warn("keycloak has the new password but saving it here failed", append(change.logFields(), "error", err)...)
	}
	return err
}

// replaceKeycloakPassword sets the password of the Keycloak account change.KeycloakSubject. Errors: ErrPasswordRejected if the password
// policy refuses it, or ErrUnavailable; then PasswordChanged has fired with change, because only the answer may be missing.
func (s *Service) replaceKeycloakPassword(ctx context.Context, client *keycloak.Client, change PasswordChange, newPassword, rejectedLogMessage string) error {
	err := client.SetPassword(ctx, change.KeycloakSubject, newPassword)
	switch {
	case isPasswordPolicyError(err):
		s.log.Info(rejectedLogMessage, append(change.logFields(), "reason", err.Error())...)
		return ErrPasswordRejected
	case err != nil:
		s.log.Warn("keycloak: setting the password failed", append(change.logFields(), "error", err)...)
		s.PasswordChanged.Fire(ctx, change)
		return ErrUnavailable
	}
	return nil
}

// ---------- User administration ----------

// updateUnlinkedUser is the part of UpdateUser for an account whose password is saved here: not linked, or about to leave the team.
// A new password for a team member goes to Keycloak first if there is an account to link.
func (s *Service) updateUnlinkedUser(ctx context.Context, user auth.User, loadedUpdatedAt time.Time, input auth.UserInput, shouldUpdateRoles bool,
	save func(context.Context, auth.PasswordHash) (auth.User, error)) (auth.User, error) {
	// 1. Without a new password there is only the database
	if input.Password == "" {
		return save(ctx, auth.PasswordHash{})
	}

	// 2. Hash before anything is compared or changed: it may wait for a place
	passwordHash, err := hashPassword(ctx, input.Password)
	if err != nil {
		return auth.User{}, err
	}

	// 3. The Keycloak account the save will link
	client, subject, err := s.findAccountForUpdate(ctx, user, loadedUpdatedAt, input, shouldUpdateRoles)
	if err != nil {
		return auth.User{}, err
	}

	// 4. The password there, then everything here
	var savedUser auth.User
	change := PasswordChange{UserID: user.ID, KeycloakSubject: user.KeycloakSubject, Email: input.Email}
	err = s.saveWithPasswordInKeycloak(ctx, client, subject, change, input.Password, "keycloak refused a password set by an administrator",
		func(ctx context.Context) error {
			var err error
			savedUser, err = save(ctx, passwordHash)
			return err
		})
	return savedUser, err
}

// findAccountForUpdate returns the Keycloak account that gets the password of the form as well, "" if there is none. It is only for a team
// member after the save whose address is confirmed here and stays the same: anything else is not linked by it. Whatever the
// store would refuse is refused here already, as far as it is known, because Keycloak cannot take the password back.
// Errors: auth.ErrChanged, auth.ErrNotFound, auth.ErrNicknameTaken, auth.ErrLANCardTaken, ErrUnavailable.
func (s *Service) findAccountForUpdate(ctx context.Context, user auth.User, loadedUpdatedAt time.Time, input auth.UserInput,
	shouldUpdateRoles bool) (client *keycloak.Client, subject string, err error) {
	// 1. An account that is still linked is about to leave the team, the first administrator is never linked
	if !s.keycloak.IsEnabled() || user.KeycloakSubject != "" || user.IsFirstAdmin {
		return nil, "", nil
	}

	// 2. Keycloak takes no condition, so compare as late as possible, after the wait for hashing
	current, err := s.users.GetUser(ctx, user.ID)
	if err != nil {
		return nil, "", err
	}
	if !current.UpdatedAt.Equal(loadedUpdatedAt) || current.KeycloakSubject != "" {
		return nil, "", auth.ErrChanged
	}
	if !current.IsEmailConfirmed() || !auth.IsSameEmail(current.Email, input.Email) {
		return nil, "", nil
	}
	isTeamMember := current.BelongsInKeycloak()
	if shouldUpdateRoles {
		if isTeamMember, err = s.users.HasTeamRole(ctx, input.RoleIDs); err != nil {
			return nil, "", err
		}
	}
	if !isTeamMember {
		return nil, "", nil
	}
	if err := s.users.CheckNicknameAndLANCardFree(ctx, user.ID, input.Nickname, input.LANCardID); err != nil {
		return nil, "", err
	}

	// 3. Ask Keycloak
	if client, err = s.keycloakClient(ctx); err != nil {
		return nil, "", err
	}
	subject, err = s.findAccountWithPassword(ctx, client, current)
	return client, subject, err
}

// ---------- Reset links ----------

// resetUnlinkedPassword is the part of resetPassword for an account whose password is here. A team member's goes to Keycloak first if
// there is an account to link: the link has proven the address, whether it was confirmed before or not.
func (s *Service) resetUnlinkedPassword(ctx context.Context, user auth.User, email, newPassword string) error {
	// 1. Hash, then compare
	passwordHash, err := hashPassword(ctx, newPassword)
	if err != nil {
		return err
	}
	current, err := s.loadForReset(ctx, user, email)
	if err != nil {
		return err
	}

	// 2. The Keycloak account that will be linked
	var client *keycloak.Client
	subject := ""
	if s.keycloak.IsEnabled() && current.KeycloakSubject == "" && current.BelongsInKeycloak() {
		if client, err = s.keycloakClient(ctx); err != nil {
			return err
		}
		current.Email = email // the spelling the link was sent to is the one that is proven
		if subject, err = s.findAccountWithPassword(ctx, client, current); err != nil {
			return err
		}
	}

	// 3. The password there, then here
	return s.saveWithPasswordInKeycloak(ctx, client, subject, passwordChangeOf(current), newPassword, "keycloak refused the password of a reset link",
		func(ctx context.Context) error { return s.saveReset(ctx, current, passwordHash, email, subject) })
}

// loadForReset loads the account of a reset link again, right before its password changes: it must still have the address the link was
// sent to (auth.ErrEmailChanged) and the Keycloak link of user (auth.ErrLinkChanged).
func (s *Service) loadForReset(ctx context.Context, user auth.User, email string) (auth.User, error) {
	current, err := s.users.GetUser(ctx, user.ID)
	switch {
	case err != nil:
		return auth.User{}, err
	case !auth.IsSameEmail(current.Email, email):
		return auth.User{}, auth.ErrEmailChanged
	case current.KeycloakSubject != user.KeycloakSubject:
		return auth.User{}, auth.ErrLinkChanged
	}
	return current, nil
}

// saveReset stores the password of a reset link here (auth.Store.ResetPassword). subject is the Keycloak account that has it already, "" if
// none has. If the account was linked to that one meanwhile, only the local copy and the sessions are left to do: setting
// the password there a second time could be refused by a policy against recent passwords.
func (s *Service) saveReset(ctx context.Context, user auth.User, passwordHash auth.PasswordHash, email, subject string) error {
	err := s.users.ResetPassword(ctx, user, passwordHash, email)
	if subject == "" || !errors.Is(err, auth.ErrLinkChanged) {
		return err
	}
	linkedUser, loadError := s.users.GetUser(ctx, user.ID)
	if loadError != nil {
		return loadError
	}
	if linkedUser.KeycloakSubject != subject {
		return err
	}
	return s.replaceCopyAndEndSessions(ctx, linkedUser, localCopyOf(passwordHash, s.keycloak.Current()), "")
}
