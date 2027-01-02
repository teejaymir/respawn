// The use cases of "Mein Konto": profile, password and colour mode. The e-mail address is in service_email.go.

package account

import (
	"context"
	"errors"
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/credentials"
	"respawn/internal/discord"
	"respawn/internal/messages"
	"respawn/web"
)

var (
	// errLockedDuringImpersonation locks login credentials (email, password) during
	// an impersonation: whoever takes over an account should not be able to change its access.
	errLockedDuringImpersonation = &web.UserError{Status: http.StatusForbidden, Message: messages.Text("account.locked_during_impersonation")}
)

// ---------- Page ----------

// loadSections loads what "Mein Konto" shows of currentUser besides the forms: the Discord section (nil while the
// connection is off) and the block "Benachrichtigungen" (nil while no channel is active).
func (s *Service) loadSections(ctx context.Context, currentUser *auth.CurrentUser) (*discord.AccountSection, *notificationsSection, error) {
	discordSection, err := s.discord.LoadAccountSection(ctx, currentUser)
	if err != nil {
		return nil, nil, err
	}
	notificationsSection, err := s.loadNotificationsSection(ctx, currentUser, discordSection)
	return discordSection, notificationsSection, err
}

// ---------- Profile ----------

// SaveProfile checks and saves the personal details of currentUser. The stored e-mail address stays: it is the
// login and changes only via ChangeEmail. It is not checked either, because an old one may hold a letter that is refused today,
// and this form has no field for it. Afterwards Keycloak (names) and Discord (nickname) follow, best effort.
// Errors: web.FieldErrors, also for a nickname that is taken, and web.ErrAccountNotFound for a deleted account.
func (s *Service) SaveProfile(ctx context.Context, currentUser *auth.CurrentUser, profile auth.Profile) error {
	profile.Email = currentUser.Email
	fieldErrors := profile.Validate()
	delete(fieldErrors, "email")
	if len(fieldErrors) > 0 {
		return web.FieldErrors(fieldErrors)
	}
	err := s.users.UpdateProfile(ctx, currentUser.ID, profile)
	if errors.Is(err, auth.ErrNicknameTaken) {
		return web.FieldErrors{"nickname": messages.Text("common.nickname_taken")}
	}
	if err != nil {
		return web.TranslateStoreError(err, web.ErrAccountNotFound)
	}

	s.keycloakSync.SyncUser(ctx, currentUser.ID)
	s.discordSync.SyncUser(ctx, currentUser.ID)
	return nil
}

// ---------- Password ----------

// CanNeedCode reports whether the forms for password and e-mail address offer a field for the one-time code: only where one can be needed.
func (s *Service) CanNeedCode(user auth.User) bool {
	return s.credentials.CanNeedCode(user)
}

// passwordChange is the form "Passwort ändern".
type passwordChange struct {
	Current         credentials.CurrentPassword
	NewPassword     string
	PasswordConfirm string // repetition of the new password
}

// ChangePassword sets a new password for currentUser after checking the current one and logs out all other
// devices; the current session remains. Errors: errLockedDuringImpersonation, web.FieldErrors, those of
// attemptOwnPassword, credentials.ErrInvalidCredentials, credentials.ErrNoPassword and other web.UserError.
func (s *Service) ChangePassword(ctx context.Context, currentUser *auth.CurrentUser, change passwordChange) error {
	if currentUser.IsImpersonating() {
		return errLockedDuringImpersonation
	}

	// 1. Check the new password and its repetition
	if err := auth.ValidatePassword(change.NewPassword); err != nil {
		return web.FieldErrors{"password": err.Error()}
	}
	if change.NewPassword != change.PasswordConfirm {
		return web.FieldErrors{"password_confirm": messages.Text("account.passwords_differ")}
	}

	// 2. Check the current password and save the new one
	err := s.attemptOwnPassword(ctx, currentUser, func() error {
		return s.credentials.ChangePassword(ctx, currentUser.User, change.Current, change.NewPassword, currentUser.SessionHash())
	})
	if errors.Is(err, credentials.ErrPasswordRejected) {
		return web.FieldErrors{"password": messages.Text("account.password_rejected")}
	}
	return translateChangeError(err)
}

// translateChangeError turns a Keycloak that refuses the change, waits for a step of the user or cannot be reached and a deleted account into messages
// for the user, without naming Keycloak (ChangePassword, ChangeEmail); every other error, also nil, stays as it is.
func translateChangeError(err error) error {
	switch {
	case errors.Is(err, credentials.ErrAccountRefused): // before ErrUnavailable, which it is as well
		return &web.UserError{Message: messages.Text("account.change_refused")}
	case errors.Is(err, credentials.ErrAccountNotReady):
		return &web.UserError{Status: http.StatusForbidden, Message: messages.Text("account.not_ready")}
	case errors.Is(err, credentials.ErrUnavailable):
		return &web.UserError{Status: http.StatusServiceUnavailable, Message: messages.Text("account.change_unavailable")}
	}
	return web.TranslateStoreError(err, web.ErrAccountNotFound)
}

// ---------- Colour mode ----------

// SetColorMode stores the colour mode of currentUser. It changes no credentials, so like the other personal
// settings it also works while impersonating and then applies to the impersonated account. An unknown value:
// web.UserError 422, nothing stored.
func (s *Service) SetColorMode(ctx context.Context, currentUser *auth.CurrentUser, colorMode string) error {
	if !auth.IsKnownColorMode(colorMode) {
		return &web.UserError{Status: http.StatusUnprocessableEntity, Message: messages.Text("account.color_mode_invalid")}
	}
	return web.TranslateStoreError(s.users.SetColorMode(ctx, currentUser.ID, colorMode), web.ErrAccountNotFound)
}
