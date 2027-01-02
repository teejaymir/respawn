// The service: sends reset mails within the limits and redeems tokens.

package passwordreset

import (
	"context"
	"errors"
	"log/slog"
	"net/url"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/auth"
	"respawn/internal/credentials"
	"respawn/internal/emailconfirm"
	"respawn/internal/linktoken"
	"respawn/internal/mail"
	"respawn/web"
)

// Mail templates in web/templates/mail/.
const (
	// resetMailTemplate carries the link (resetMailData).
	resetMailTemplate = "password_reset"
	// changedMailTemplate tells the owner of the address that the password was changed
	// (changedMailData).
	changedMailTemplate = "password_changed"
)

// resetMailData is what the mail password_reset gets as .Data.
type resetMailData struct {
	// ResetURL is the absolute link with the token – the secret of the mail.
	ResetURL string
	Email    string
	// ValidMinutes is the lifetime of the link in minutes (60).
	ValidMinutes int
}

// changedMailData is what the mail password_changed gets as .Data.
type changedMailData struct {
	Email string
	// LoginURL is the absolute address of the login page.
	LoginURL string
}

// accountReader is what the service needs of auth.Store: it only looks accounts up, credentials changes them.
type accountReader interface {
	GetUser(ctx context.Context, id int64) (auth.User, error)
	FindUserByEmail(ctx context.Context, email string) (auth.User, error)
	FindUserByKeycloakSubject(ctx context.Context, subject string) (auth.User, error)
}

// Service sends reset mails and sets new passwords. All methods are safe for concurrent use;
// a nil *Service reports "not available" (IsAvailable).
type Service struct {
	store *Store
	users accountReader
	// credentials sets the password locally and in Keycloak, and finds Keycloak users without
	// Respawn account.
	credentials *credentials.Service
	// confirmation confirms an unconfirmed address after a successful reset.
	confirmation *emailconfirm.Service
	// mail sends the mails; its PublicURL is the address the links are built from (never the
	// Host header of a request: forged links).
	mail *mail.Service
	log  *slog.Logger
}

// NewService creates the service.
func NewService(db *pgxpool.Pool, users accountReader, credentialsService *credentials.Service,
	confirmationService *emailconfirm.Service, mailService *mail.Service, log *slog.Logger) *Service {
	return &Service{store: NewStore(db), users: users, credentials: credentialsService,
		confirmation: confirmationService, mail: mailService, log: log}
}

// IsAvailable reports whether reset mails can go out: the mail server is switched on and the
// public address (for the absolute link) is set.
func (s *Service) IsAvailable() bool {
	return s != nil && s.mail.IsEnabled() && s.mail.PublicURL() != ""
}

// ---------- Requesting ----------

// RequestReset sends a reset mail to email if an account (or a Keycloak user without Respawn
// account) may reset its password through it. It answers nothing: the caller shows the same
// text in every case, and the work runs in the background so that the response time does not
// tell whether an account exists either. The limits apply; outcomes are only logged, without
// address or token.
func (s *Service) RequestReset(ctx context.Context, email string) {
	if !s.IsAvailable() || !mail.IsValidAddress(email) {
		return
	}
	backgroundContext := context.WithoutCancel(ctx)
	go s.sendResetMail(backgroundContext, email)
}

// sendResetMail is the background part of RequestReset: find whose password it is, reserve
// the mail within the limits, send it, and remove the reservation if sending fails.
func (s *Service) sendResetMail(ctx context.Context, email string) {
	// 1. Whose password? Nobody: nothing happens
	target, isFound, err := s.findResetTarget(ctx, email)
	if err != nil {
		s.log.Warn("looking up the account for a password reset failed", "error", err)
		return
	}
	if !isFound {
		return
	}

	// 2. Token and reservation (limits; the address of an account is read under lock)
	token, tokenHash, err := linktoken.New()
	if err != nil {
		s.log.Warn("creating a password reset token failed", "error", err)
		return
	}
	booked, err := s.store.reserveSend(ctx, target, tokenHash)
	switch {
	case errors.Is(err, errTooSoon), errors.Is(err, errDailyLimit):
		s.log.Info("password reset mail refused by the limits", "user_id", target.userID, "reason", err.Error())
		return
	case errors.Is(err, ErrAccountNotEligible):
		return
	case err != nil:
		s.log.Warn("reserving a password reset mail failed", "user_id", target.userID, "error", err)
		return
	}

	// 3. Compose and send. The link is built here and leaves the process only in the mail.
	resetURL := s.mail.PublicURL() + resetPath + "?" + url.Values{"token": {token}}.Encode()
	err = s.mail.SendTemplate(ctx, booked.email, resetMailTemplate,
		resetMailData{ResetURL: resetURL, Email: booked.email, ValidMinutes: int(tokenLifetime.Minutes())})

	// 4. A mail that did not go out does not count and its token is removed
	if err != nil {
		if cancelError := s.store.cancelSend(ctx, booked); cancelError != nil {
			s.log.Warn("removing the token of a failed password reset mail failed", "user_id", target.userID, "error", cancelError)
		}
		s.log.Warn("password reset mail could not be sent", "user_id", target.userID, "error", err)
		return
	}
	s.log.Info("password reset mail sent", "user_id", target.userID, "is_keycloak_only", target.userID == 0)
}

// findResetTarget finds whose password a reset mail to email is for: an active account other
// than the first administrator, otherwise a Keycloak user without Respawn account. false when
// nobody may get a mail. The address is always the stored one, never the one that was typed.
func (s *Service) findResetTarget(ctx context.Context, email string) (resetTarget, bool, error) {
	user, err := s.users.FindUserByEmail(ctx, email)
	switch {
	case err == nil:
		if !user.IsActive || user.IsFirstAdmin {
			return resetTarget{}, false, nil
		}
		return resetTarget{userID: user.ID}, true, nil
	case !errors.Is(err, auth.ErrNotFound):
		return resetTarget{}, false, err
	}
	subject, address, isFound, err := s.credentials.FindKeycloakUserForReset(ctx, email)
	if err != nil || !isFound {
		return resetTarget{}, false, err
	}
	return resetTarget{keycloakSubject: subject, email: address}, true, nil
}

// ---------- Redeeming ----------

// LookUp returns the link of a valid token without using it – the page behind the link.
// Errors: ErrTokenUnknown (also for malformed text), ErrTokenUsed, ErrTokenExpired,
// ErrAddressChanged.
func (s *Service) LookUp(ctx context.Context, token string) (Link, error) {
	if !linktoken.IsWellFormed(token) {
		return Link{}, ErrTokenUnknown
	}
	return s.store.lookUp(ctx, linktoken.Hash(token))
}

// Redeem sets newPassword for the account of the link. Nobody is logged in, and every
// session of the account ends. All other open links of the account stop working (InvalidateLinks,
// through the hook of credentials), an unconfirmed address counts as confirmed (the owner just proved it), and a notice mail
// goes to the address (best effort).
//
// The token is claimed before the password is set and given back only when the password
// policy refuses the password (ErrPasswordRejected) or the server had no processor left to
// hash it (credentials.ErrBusy) – then nothing was set anywhere. Every
// other failure leaves the link used up, because Keycloak may already have the new password.
// From the claim on, the end of the request stops nothing: whoever leaves the page while it waits would
// otherwise find the link used up without a new password. Hashing and Keycloak have time limits of their own.
//
// Errors: web.FieldErrors (password too short or too long), ErrTokenUnknown, ErrTokenUsed,
// ErrTokenExpired, ErrAddressChanged, ErrAccountNotEligible, ErrPasswordRejected,
// ErrUnavailable, credentials.ErrBusy or an internal error.
func (s *Service) Redeem(ctx context.Context, token, newPassword string) error {
	// 1. Password rules first: a too short password must not use up the link
	if err := auth.ValidatePassword(newPassword); err != nil {
		return web.FieldErrors{"password": err.Error()}
	}
	if !linktoken.IsWellFormed(token) {
		return ErrTokenUnknown
	}

	// 2. Claim the token; from here on the reset runs to its end, even without the browser
	ctx = context.WithoutCancel(ctx)
	tokenHash := linktoken.Hash(token)
	link, err := s.store.claim(ctx, tokenHash)
	if err != nil {
		return err
	}

	// 3. Set the password (account, or Keycloak user without account)
	ctx = auth.WithPasswordCheckAccount(ctx, link.Email, false)
	user, err := s.setPassword(ctx, link, newPassword)
	if errors.Is(err, ErrPasswordRejected) || errors.Is(err, credentials.ErrBusy) {
		if releaseError := s.store.release(ctx, tokenHash); releaseError != nil {
			s.log.Warn("giving back a password reset token failed", "user_id", link.UserID, "error", releaseError)
		}
		return err
	}
	if err != nil {
		return err
	}
	s.log.Info("password reset", "user_id", user.ID)

	// 4. Follow-ups: the confirmation of the address, the notice mail. The password is set
	//    already, so failures here are logged and do not fail the reset.
	if !user.IsEmailConfirmed() {
		if _, err := s.confirmation.MarkConfirmed(ctx, user.ID, link.Email); err != nil {
			s.log.Warn("confirming the address after a password reset failed", "user_id", user.ID, "error", err)
		}
	}
	loginURL := s.mail.PublicURL() + "/login"
	if err := s.mail.SendTemplate(ctx, user.Email, changedMailTemplate, changedMailData{Email: user.Email, LoginURL: loginURL}); err != nil {
		s.log.Warn("password changed mail could not be sent", "user_id", user.ID, "error", err)
	}
	return nil
}

// InvalidateLinks ends all open links to an account whose password is new, however it was changed: whoever
// reads the mailbox could otherwise take the account back with an old link. internal/app adds it to
// credentials.Service.PasswordChanged.
func (s *Service) InvalidateLinks(ctx context.Context, change credentials.PasswordChange) error {
	return s.store.invalidateLinks(ctx, change.UserID, change.KeycloakSubject, change.Email)
}

// setPassword sets the password of the link's owner after repeating the checks of the
// request (the account may have been locked meanwhile): through credentials.ResetPassword for
// an account, credentials.ResetPasswordOfKeycloakUser for a Keycloak user without account
// (which finds, links or creates the account and changes Keycloak only for team members). Returns the account as it was before the reset.
func (s *Service) setPassword(ctx context.Context, link Link, newPassword string) (auth.User, error) {
	// 1. Account: load it and check it again
	if link.UserID != 0 {
		user, err := s.users.GetUser(ctx, link.UserID)
		if errors.Is(err, auth.ErrNotFound) {
			return auth.User{}, ErrAccountNotEligible
		}
		if err != nil {
			return auth.User{}, err
		}
		if !user.IsActive || user.IsFirstAdmin {
			return auth.User{}, ErrAccountNotEligible
		}
		if err := s.credentials.ResetPassword(ctx, user, link.Email, newPassword); err != nil {
			return auth.User{}, translateCredentialsError(err)
		}
		return user, nil
	}

	// 2. Keycloak user: an account that exists meanwhile (by subject, or by address, which the
	//    login would link) must pass the same checks before Keycloak changes anything
	existingBySubject, err := s.users.FindUserByKeycloakSubject(ctx, link.KeycloakSubject)
	if err := checkExistingAccount(existingBySubject, err); err != nil {
		return auth.User{}, err
	}
	existingByEmail, err := s.users.FindUserByEmail(ctx, link.Email)
	if err := checkExistingAccount(existingByEmail, err); err != nil {
		return auth.User{}, err
	}
	user, err := s.credentials.ResetPasswordOfKeycloakUser(ctx, link.KeycloakSubject, link.Email, newPassword)
	if err != nil {
		return auth.User{}, translateCredentialsError(err)
	}
	return user, nil
}

// checkExistingAccount checks the result of looking up an account before a Keycloak user
// resets its password: no account (auth.ErrNotFound) is fine, a locked account or the first
// administrator is ErrAccountNotEligible, other lookup errors are returned.
func checkExistingAccount(existingUser auth.User, lookupError error) error {
	switch {
	case errors.Is(lookupError, auth.ErrNotFound):
		return nil
	case lookupError != nil:
		return lookupError
	case !existingUser.IsActive || existingUser.IsFirstAdmin:
		return ErrAccountNotEligible
	}
	return nil
}

// translateCredentialsError maps the errors of internal/credentials to those of Redeem:
// a Keycloak user that is gone, changed or locked, or an account that is locked or deleted, is
// ErrAccountNotEligible; an account with another address by now is ErrAddressChanged; ErrPasswordRejected, ErrUnavailable and credentials.ErrBusy stay; anything else is
// returned unchanged (internal error).
func translateCredentialsError(err error) error {
	switch {
	case errors.Is(err, credentials.ErrInvalidCredentials), errors.Is(err, credentials.ErrUserInactive), errors.Is(err, auth.ErrNotFound):
		return ErrAccountNotEligible
	case errors.Is(err, auth.ErrEmailChanged):
		return ErrAddressChanged
	}
	return err
}

// ---------- Cleanup ----------

// DeleteOldRows deletes what no reset needs any more (see Store.deleteOldRows). The ticker of the
// notifications calls it once a minute (internal/app).
func (s *Service) DeleteOldRows(ctx context.Context) error {
	return s.store.deleteOldRows(ctx)
}
