// The service: sends confirmation mails within the limits and confirms tokens.

package emailconfirm

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/auth"
	"respawn/internal/linktoken"
	"respawn/internal/mail"
	"respawn/internal/ratelimit"
)

// Mail templates in web/templates/mail/ per purpose.
var mailTemplateByPurpose = map[string]string{
	PurposeRegistration:  "confirm_registration",
	PurposeNotifications: "confirm_notifications",
}

// mailData is what the confirmation mails get as .Data.
type mailData struct {
	// ConfirmURL is the absolute link with the token – the secret of the mail.
	ConfirmURL string
	Email      string
	// ValidHours is the lifetime of the link in hours (48).
	ValidHours int
}

// accountReader is what the service needs of auth.Store: it only looks accounts up.
type accountReader interface {
	FindUserByEmail(ctx context.Context, email string) (auth.User, error)
}

// Service sends confirmation mails and confirms addresses. All methods are safe for
// concurrent use; a nil *Service reports "not available" (IsAvailable), so handlers can hold
// nil where the feature is not wired.
type Service struct {
	store *Store
	users accountReader
	// mail sends the confirmation mails; its PublicURL is the address the links are built
	// from (never the Host header of a request: forged links).
	mail *mail.Service
	log  *slog.Logger
	// noticesPerAccount and noticesPerAddress count the notices of NotifyAddressChanged in the last 24
	// hours. In memory: they matter only against somebody who keeps changing the address.
	noticesPerAccount *ratelimit.Window
	noticesPerAddress *ratelimit.Window
	// onConfirmed follows a confirmed address outside the database (see SetConfirmedListener).
	onConfirmed func(ctx context.Context, userID int64) error
}

// SetConfirmedListener registers what happens after an address was confirmed locally – by
// link or by hand: internal/app points it at credentials.Service.ConfirmEmailInKeycloak, which
// enables the linked Keycloak account (created disabled while the address was unconfirmed) and
// marks it verified. The local confirmation always stands; a failing listener is logged and
// reported as IsLoginUpdatePending / isLoginUpdatePending, never as an error. Call it once while
// wiring the app (emailconfirm does not import credentials).
func (s *Service) SetConfirmedListener(listener func(ctx context.Context, userID int64) error) {
	s.onConfirmed = listener
}

// notifyConfirmed runs the confirmed listener; true when it failed (the login update is pending).
func (s *Service) notifyConfirmed(ctx context.Context, userID int64) bool {
	if s.onConfirmed == nil {
		return false
	}
	if err := s.onConfirmed(ctx, userID); err != nil {
		s.log.Warn("following the confirmed address failed", "user_id", userID, "error", err)
		return true
	}
	return false
}

// NewService creates the service.
func NewService(db *pgxpool.Pool, users accountReader, mailService *mail.Service, log *slog.Logger) *Service {
	return &Service{store: NewStore(db), users: users, mail: mailService, log: log,
		noticesPerAccount: ratelimit.NewWindow(maxSendsPerAccountPerDay, 24*time.Hour),
		noticesPerAddress: ratelimit.NewWindow(maxSendsPerAddressPerDay, 24*time.Hour)}
}

// IsAvailable reports whether confirmation mails can go out at all (mail server switched on).
func (s *Service) IsAvailable() bool {
	return s != nil && s.mail.IsEnabled()
}

// IsRegistrationConfirmationRequired reports whether a new self-registered account must
// confirm its address before it can log in (switch under Admin → E-Mail, only while the
// mail server is enabled).
func (s *Service) IsRegistrationConfirmationRequired() bool {
	return s != nil && s.mail.RequiresRegistrationConfirmation()
}

// HasPublicURL reports whether the public address is set (needed for the absolute link).
func (s *Service) HasPublicURL() bool {
	return s != nil && s.mail.PublicURL() != ""
}

// ---------- Sending ----------

// SendConfirmation sends a confirmation mail for the current address of user right away
// (at most 15 seconds) and reports the outcome; purpose is PurposeRegistration or
// PurposeNotifications. The request waits for it, so the user sees a failure immediately.
// Errors: ErrMailUnavailable, ErrNoPublicURL, ErrAlreadyConfirmed, ErrTooSoon, ErrDailyLimit,
// ErrSendFailed (wrapping the mail error) or an internal error.
func (s *Service) SendConfirmation(ctx context.Context, user auth.User, purpose string) error {
	// 1. Preconditions: mail server, public address, a known purpose
	templateName, isKnownPurpose := mailTemplateByPurpose[purpose]
	switch {
	case !isKnownPurpose:
		return fmt.Errorf("emailconfirm: unknown purpose %q", purpose)
	case !s.IsAvailable():
		return ErrMailUnavailable
	case user.IsEmailConfirmed():
		return ErrAlreadyConfirmed
	}
	siteURL := s.mail.PublicURL()
	if siteURL == "" {
		return ErrNoPublicURL
	}

	// 2. Token and reservation (limits, address read under lock)
	token, tokenHash, err := linktoken.New()
	if err != nil {
		return err
	}
	booked, err := s.store.reserveSend(ctx, user.ID, tokenHash, purpose)
	if err != nil {
		return err
	}

	// 3. Compose and send. The link is built here and leaves the process only in the mail.
	confirmURL := siteURL + confirmPath + "?" + url.Values{"token": {token}}.Encode()
	err = s.mail.SendTemplate(ctx, booked.email, templateName,
		mailData{ConfirmURL: confirmURL, Email: booked.email, ValidHours: int(tokenLifetime.Hours())})

	// 4. A mail that did not go out does not count and its token is removed
	if err != nil {
		if cancelError := s.store.cancelSend(context.WithoutCancel(ctx), booked); cancelError != nil {
			s.log.Warn("removing the token of a failed confirmation mail failed", "user_id", user.ID, "error", cancelError)
		}
		s.log.Warn("confirmation mail could not be sent", "user_id", user.ID, "purpose", purpose, "error", err)
		return fmt.Errorf("%w: %w", ErrSendFailed, err)
	}
	s.log.Info("confirmation mail sent", "user_id", user.ID, "purpose", purpose)
	return nil
}

// RequestNotificationsConfirmation is the double opt-in for notification mails: Mein Konto
// (internal/account) calls it when an e-mail switch is turned on or the address
// changes while one is on. A confirmed address needs nothing (nil); otherwise the errors of
// SendConfirmation.
func (s *Service) RequestNotificationsConfirmation(ctx context.Context, user auth.User) error {
	if user.IsEmailConfirmed() {
		return nil
	}
	return s.SendConfirmation(ctx, user, PurposeNotifications)
}

// ResendForLogin sends a new registration mail to email if an active account with this
// address is waiting for its confirmation (the form on the refused login). It answers
// nothing: the caller shows the same text in every case, and the mail goes out in the
// background so that the response time does not tell whether an account exists either. The
// limits apply as always; outcomes are only logged.
func (s *Service) ResendForLogin(ctx context.Context, email string) {
	if !s.IsAvailable() || !mail.IsValidAddress(email) {
		return
	}
	backgroundContext := context.WithoutCancel(ctx)
	go func() {
		user, err := s.users.FindUserByEmail(backgroundContext, email)
		switch {
		case errors.Is(err, auth.ErrNotFound):
			return
		case err != nil:
			s.log.Warn("looking up the account for a confirmation mail failed", "error", err)
			return
		case !user.IsActive || !user.IsAwaitingEmailConfirmation():
			return
		}
		err = s.SendConfirmation(backgroundContext, user, PurposeRegistration)
		if errors.Is(err, ErrTooSoon) || errors.Is(err, ErrDailyLimit) {
			s.log.Info("confirmation mail refused by the limits", "user_id", user.ID, "reason", err.Error())
		} else if err != nil && !errors.Is(err, ErrSendFailed) {
			// ErrSendFailed is logged by SendConfirmation already
			s.log.Warn("confirmation mail for the login not sent", "user_id", user.ID, "error", err)
		}
	}()
}

// NotifyAddressChanged tells the old address of an account that it was replaced, so that its owner notices
// a change by somebody else. The mail names neither the account nor the new address: the old one may belong
// to a stranger. It goes out in the background and only within two limits a day: per address, or changing back
// and forth would flood a mailbox, and per account, or changing on and on would mail any number of strangers.
// The change stands without it, so outcomes are only logged.
func (s *Service) NotifyAddressChanged(ctx context.Context, userID int64, oldEmail string) {
	if !s.IsAvailable() {
		return
	}
	if !s.noticesPerAccount.Allow(ratelimit.UserKey(userID)) || !s.noticesPerAddress.Allow(strings.ToLower(oldEmail)) {
		s.log.Info("notice about a changed e-mail address refused by the limit", "user_id", userID)
		return
	}
	backgroundContext := context.WithoutCancel(ctx)
	go func() {
		if err := s.mail.SendTemplate(backgroundContext, oldEmail, "email_changed", nil); err != nil {
			s.log.Warn("notice about a changed e-mail address could not be sent", "user_id", userID, "error", err)
			return
		}
		s.log.Info("notice about a changed e-mail address sent", "user_id", userID)
	}()
}

// ---------- Confirming ----------

// LookUp returns the link of a valid token without using it – the page behind the link.
// Errors: ErrTokenUnknown (also for malformed text), ErrTokenUsed, ErrTokenExpired,
// ErrAddressChanged.
func (s *Service) LookUp(ctx context.Context, token string) (Link, error) {
	if !linktoken.IsWellFormed(token) {
		return Link{}, ErrTokenUnknown
	}
	return s.store.lookUp(ctx, linktoken.Hash(token))
}

// Confirm uses a token: the address counts as confirmed, a locked login is unlocked and all
// other open links of the account stop working. Errors as LookUp.
func (s *Service) Confirm(ctx context.Context, token string) (Link, error) {
	if !linktoken.IsWellFormed(token) {
		return Link{}, ErrTokenUnknown
	}
	link, err := s.store.confirm(ctx, linktoken.Hash(token))
	if err == nil {
		s.log.Info("e-mail address confirmed", "user_id", link.UserID, "purpose", link.Purpose)
		link.IsLoginUpdatePending = s.notifyConfirmed(ctx, link.UserID)
	}
	return link, err
}

// MarkConfirmed confirms the address email of an account without a confirmation link and unlocks a locked login: by
// hand (Admin → Nutzer, for when mails do not arrive) or after a password reset, whose link proves the address as
// well. email is the address the administrator saw or the link went to: if the account has another one by now, nobody has proven
// that, and nothing changes (ErrAddressChanged). An account that is gone is database.ErrNotFound. Reports whether
// enabling its Keycloak account failed (the confirmation stands anyway, see SetConfirmedListener).
func (s *Service) MarkConfirmed(ctx context.Context, userID int64, email string) (isLoginUpdatePending bool, err error) {
	if err := s.store.markConfirmed(ctx, userID, email); err != nil {
		return false, err
	}
	return s.notifyConfirmed(ctx, userID), nil
}

// ---------- Cleanup ----------

// DeleteOldRows deletes what no confirmation needs any more (see Store.deleteOldRows). The ticker of the
// notifications calls it once a minute (internal/app).
func (s *Service) DeleteOldRows(ctx context.Context) error {
	return s.store.deleteOldRows(ctx)
}
