// Accounts: reading, creating and saving them, and the actions beside the form.

package admin

import (
	"context"
	"errors"
	"net/http"
	"time"

	"respawn/internal/auth"
	"respawn/internal/credentials"
	"respawn/internal/discord"
	"respawn/internal/emailconfirm"
	"respawn/internal/messages"
	"respawn/internal/secondfactor"
	"respawn/internal/textcheck"
	"respawn/internal/userdeletion"
	"respawn/web"
)

// UserForm is the submitted user form. What the acting account may not change is ignored (applyUserForm).
type UserForm struct {
	Profile   auth.Profile
	LANCardID string
	Password  string // "" leaves the password as it is
	IsActive  bool
	RoleIDs   map[int64]bool // the ticked roles
}

// UserPage is one page of the user list.
type UserPage struct {
	Users []auth.User
	Total int // all matches of the filter
	// HasInternalNote names the accounts of the page with a note of the orga (only the fact, never the text).
	HasInternalNote map[int64]bool
}

// ---------- Read ----------

// ListUsers returns the accounts matching the filter.
func (s *Service) ListUsers(ctx context.Context, filter auth.UserFilter) (UserPage, error) {
	users, total, err := s.accounts.ListUsers(ctx, filter)
	if err != nil {
		return UserPage{}, err
	}
	userIDs := make([]int64, len(users))
	for i, user := range users {
		userIDs[i] = user.ID
	}
	hasNote, err := s.accounts.ListUserIDsWithInternalNote(ctx, userIDs)
	return UserPage{Users: users, Total: total, HasInternalNote: hasNote}, err
}

// CountUsers returns the number of all accounts.
func (s *Service) CountUsers(ctx context.Context) (int, error) {
	return s.accounts.CountUsers(ctx)
}

// GetUser returns an account; auth.ErrNotFound if it does not exist.
func (s *Service) GetUser(ctx context.Context, userID int64) (auth.User, error) {
	return s.accounts.GetUser(ctx, userID)
}

// GetInternalNote returns the note of the orga about an account ("" = none).
func (s *Service) GetInternalNote(ctx context.Context, userID int64) (string, error) {
	return s.accounts.GetInternalNote(ctx, userID)
}

// GetDiscordLink returns the Discord link of an account, nil if there is none.
func (s *Service) GetDiscordLink(ctx context.Context, userID int64) (*discord.Link, error) {
	link, err := s.discord.GetLink(ctx, userID)
	if errors.Is(err, discord.ErrNotLinked) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &link, nil
}

// ---------- Create and save ----------

// CreateUser creates an account and returns its ID. Whoever may not assign roles always creates accounts with
// the default roles. Refused during an impersonation: creating an account sets credentials, which an
// impersonation never does. Invalid or taken values come back as web.FieldErrors. The route checks users.manage.
func (s *Service) CreateUser(ctx context.Context, actor *auth.CurrentUser, form UserForm) (int64, error) {
	if err := checkNoImpersonation(actor); err != nil {
		return 0, err
	}
	roles, err := s.accounts.ListRoles(ctx)
	if err != nil {
		return 0, err
	}
	input := newUserInput(actor, roles, form)
	if fieldErrors := input.Validate(true); len(fieldErrors) > 0 {
		return 0, web.FieldErrors(fieldErrors)
	}
	userID, err := s.credentials.CreateUser(ctx, input)
	return userID, translateUserError(err)
}

// UpdateUser saves the form of an account and returns the account as saved. Only what the acting account may
// change is taken from the form, everything else stays (applyUserForm); an account with more permissions, or any
// account during an impersonation, is refused with 403. loadedUpdatedAt is updated_at of the account as the form
// was loaded: auth.ErrChanged if somebody has saved it since then. Invalid or taken values come back as
// web.FieldErrors. A new password or a lock logs the account out everywhere.
func (s *Service) UpdateUser(ctx context.Context, actor *auth.CurrentUser, userID int64, form UserForm,
	loadedUpdatedAt time.Time) (auth.User, error) {
	// 1. May the account be changed at all?
	user, err := s.accounts.GetUser(ctx, userID)
	if err != nil {
		return auth.User{}, err
	}
	if err := checkUserUpdate(actor, user); err != nil {
		return auth.User{}, err
	}

	// 2. Take over what may be changed, and validate it
	roles, err := s.accounts.ListRoles(ctx)
	if err != nil {
		return auth.User{}, err
	}
	input := applyUserForm(actor, user, roles, form)
	if fieldErrors := validateUserUpdate(user, input); len(fieldErrors) > 0 {
		return auth.User{}, web.FieldErrors(fieldErrors)
	}

	// 3. Save here and in Keycloak
	savedUser, err := s.credentials.UpdateUser(ctx, user, loadedUpdatedAt, input,
		rightsFor(actor, &user).canEditRoles, actor.SessionHash())
	return savedUser, translateUserError(err)
}

// translateUserError turns the known errors of saving an account into messages at the fields ("form" = above
// the form); others, also nil, stay as they are.
func translateUserError(err error) error {
	var nameRefusal *credentials.NameRefusedError
	switch {
	case errors.Is(err, credentials.ErrEmailTaken):
		return web.FieldErrors{"email": messages.Text("admin.email_taken")}
	case errors.Is(err, credentials.ErrPasswordRejected):
		return web.FieldErrors{"password": messages.Text("admin.password_rejected")}
	case errors.As(err, &nameRefusal):
		return nameRefusal.FieldErrors(messages.Text("admin.name_refused"))
	case errors.Is(err, credentials.ErrAccountRefused): // before ErrUnavailable, which it is as well
		return web.FieldErrors{"form": messages.Text("admin.keycloak_refused")}
	case errors.Is(err, credentials.ErrUnavailable):
		return web.FieldErrors{"form": messages.Text("admin.keycloak_unavailable")}
	case errors.Is(err, auth.ErrNicknameTaken):
		return web.FieldErrors{"nickname": messages.Text("common.nickname_taken")}
	case errors.Is(err, auth.ErrLANCardTaken):
		return web.FieldErrors{"lan_card_id": messages.Text("common.lan_card_taken")}
	case errors.Is(err, auth.ErrLastSuperuser):
		return web.FieldErrors{"form": messages.Text("admin.last_admin_required")}
	case errors.Is(err, auth.ErrFirstAdmin):
		return web.FieldErrors{"form": messages.Text("admin.first_admin_protected")}
	}
	return err
}

// ---------- Actions beside the form ----------

// SetInternalNote saves the note of the orga about an account ("" removes it) and returns the account. It is
// stored directly, not through credentials: nothing goes to Keycloak. Refused during an impersonation and for
// accounts with more permissions; a too long note comes back as web.FieldErrors (internal_note).
func (s *Service) SetInternalNote(ctx context.Context, actor *auth.CurrentUser, userID int64, note string) (auth.User, error) {
	user, err := s.accounts.GetUser(ctx, userID)
	if err != nil {
		return auth.User{}, err
	}
	if err := checkInternalNoteChange(actor, user); err != nil {
		return auth.User{}, err
	}
	note = auth.NormalizeInternalNote(note)
	if err := auth.ValidateInternalNote(note); err != nil {
		return auth.User{}, web.FieldErrors{"internal_note": messages.TextWith("auth.max_length", auth.MaxInternalNoteLength)}
	}
	if err := s.accounts.SetInternalNote(ctx, user.ID, note); err != nil {
		return auth.User{}, err
	}
	// Who changed it, never the text
	s.logUserAction(actor, "internal note saved", user.ID)
	return user, nil
}

// LogOutUser ends all sessions of an account, except the one of the acting account, and returns the account.
// Refused for accounts with more permissions.
func (s *Service) LogOutUser(ctx context.Context, actor *auth.CurrentUser, userID int64) (auth.User, error) {
	user, err := s.accounts.GetUser(ctx, userID)
	if err != nil {
		return auth.User{}, err
	}
	if err := checkUserManagement(actor, user); err != nil {
		return auth.User{}, err
	}
	if err := s.accounts.DeleteUserSessions(ctx, user.ID, actor.SessionHash()); err != nil {
		return auth.User{}, err
	}
	s.logUserAction(actor, "account logged out everywhere", user.ID)
	return user, nil
}

// MarkEmailConfirmed marks the address of an account as confirmed – for when confirmation mails do not
// arrive – and unlocks a login that waited for it. shownEmail is the address on the page the actor decided on: if the
// account has another one by now, nothing changes (web.ErrFormOutdated). A linked Keycloak account is enabled through the confirmed
// listener; isLoginUpdatePending reports that this failed and follows later. Refused during an impersonation
// and for accounts with more permissions.
func (s *Service) MarkEmailConfirmed(ctx context.Context, actor *auth.CurrentUser, userID int64, shownEmail string) (user auth.User, isLoginUpdatePending bool, err error) {
	user, err = s.accounts.GetUser(ctx, userID)
	if err != nil {
		return auth.User{}, false, err
	}
	if err := checkEmailConfirmation(actor, user); err != nil {
		return auth.User{}, false, err
	}
	if !textcheck.IsStorable(shownEmail) {
		return auth.User{}, false, web.ErrFormOutdated // no account has such an address
	}
	isLoginUpdatePending, err = s.confirmation.MarkConfirmed(ctx, user.ID, shownEmail)
	if errors.Is(err, emailconfirm.ErrAddressChanged) {
		return auth.User{}, false, web.ErrFormOutdated
	}
	if err != nil {
		return auth.User{}, false, err
	}
	s.logUserAction(actor, "e-mail address marked as confirmed", user.ID)
	return user, isLoginUpdatePending, nil
}

// LoadSecondFactor returns the status of the one-time code of an account, nil if none is set up.
func (s *Service) LoadSecondFactor(ctx context.Context, userID int64) (*secondfactor.Status, error) {
	return s.secondFactor.LoadStatus(ctx, userID)
}

// RemoveSecondFactor removes the one-time code of somebody who has lost it, ends all sessions of the account and returns it. A mail tells the
// owner. Errors: those of checkSecondFactorRemoval, errNoSecondFactor.
func (s *Service) RemoveSecondFactor(ctx context.Context, actor *auth.CurrentUser, userID int64) (auth.User, error) {
	user, err := s.accounts.GetUser(ctx, userID)
	if err != nil {
		return auth.User{}, err
	}
	if err := checkSecondFactorRemoval(actor, user); err != nil {
		return auth.User{}, err
	}
	if err := s.secondFactor.RemoveForAccount(ctx, user); err != nil {
		if errors.Is(err, auth.ErrNoSecondFactor) {
			err = errNoSecondFactor
		}
		return auth.User{}, err
	}
	s.logUserAction(actor, "one-time code removed", user.ID)
	return user, nil
}

// DeleteUser deletes an account here, in Keycloak and in Discord (the shared sequence lives in userdeletion) and
// returns it as it was. The first and the last active administrator are protected (409), one's own account and
// accounts with more permissions are refused (403); 503 if Keycloak cannot be reached. Authored news remain.
func (s *Service) DeleteUser(ctx context.Context, actor *auth.CurrentUser, userID int64) (auth.User, error) {
	user, err := s.accounts.GetUser(ctx, userID)
	if err != nil {
		return auth.User{}, err
	}
	if err := checkUserDeletion(actor, user); err != nil {
		return auth.User{}, err
	}
	if err := s.userDeletion.Delete(ctx, user); err != nil {
		return auth.User{}, translateUserDeletionError(err)
	}
	s.logUserAction(actor, "account deleted", user.ID)
	return user, nil
}

// translateUserDeletionError turns the refusals of the deletion sequence into answers for the user; other
// errors stay as they are.
func translateUserDeletionError(err error) error {
	switch {
	case errors.Is(err, userdeletion.ErrKeycloakUnavailable):
		return &web.UserError{Status: http.StatusServiceUnavailable, Message: messages.Text("keycloaksync.delete_unavailable")}
	case errors.Is(err, auth.ErrLastSuperuser):
		return &web.UserError{Status: http.StatusConflict, Message: messages.Text("admin.last_admin_undeletable")}
	case errors.Is(err, auth.ErrFirstAdmin):
		return errFirstAdminUndeletable
	}
	return err
}

// StartImpersonation lets the session of the acting account run as another one and returns that account. Only
// for active, foreign accounts whose permissions one holds entirely, and not nested (impersonationError). The route
// checks users.impersonate.
func (s *Service) StartImpersonation(ctx context.Context, actor *auth.CurrentUser, userID int64) (auth.User, error) {
	target, err := s.accounts.GetUser(ctx, userID)
	if err != nil {
		return auth.User{}, err
	}
	if userError := impersonationError(actor, target); userError != nil {
		return auth.User{}, userError
	}
	if err := s.accounts.StartImpersonation(ctx, actor.SessionHash(), target.ID); err != nil {
		return auth.User{}, err
	}
	s.log.Info("user impersonated", "by", actor.ID, "by_nickname", actor.Nickname,
		"target_id", target.ID, "target_nickname", target.Nickname)
	return target, nil
}

// errNoSecondFactor: the account has no one-time code (any more); the owner or somebody else was faster.
var errNoSecondFactor = &web.UserError{Status: http.StatusConflict, Message: messages.Text("admin.user_second_factor_missing")}

// logUserAction writes who did something to the account userID. Logging out and deleting stay allowed during
// an impersonation – nobody gains rights by it –, so the line also names the real user then.
func (s *Service) logUserAction(actor *auth.CurrentUser, logMessage string, userID int64) {
	s.log.Info(logMessage, append([]any{"user_id", userID}, actor.LogAttributes()...)...)
}
