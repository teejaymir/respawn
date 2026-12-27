// The mail service: holds the settings in memory, saves the form and sends mails.

package mail

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/detach"
	"respawn/internal/lasterror"
	"respawn/internal/secrets"
	"respawn/web"
)

// sendTimeout limits sending one mail outside of the queue (SendTemplate, SendTestMail): often a request
// waits for it.
const sendTimeout = 15 * time.Second

// recordTimeout limits storing the outcome of a delivery, which ignores the cancellation of the caller (recordOutcome).
const recordTimeout = 10 * time.Second

// saveTimeout ends a save that hangs, so that it does not keep the following ones waiting. The save does not end with
// the request (detach.FromRequest): if the browser is gone while PostgreSQL commits, memory would keep the old
// settings, and a mail server that was switched off would still get mails.
const saveTimeout = 10 * time.Second

// Site tells the service what the layout of every mail shows: the site title and the public
// address of the site (links in mails must be absolute). Both are read anew for every mail;
// nil functions mean "Respawn" and "unknown".
type Site struct {
	Title     func() string
	PublicURL func() string
}

// Service is the entry point of the rest of the app. Like keycloak.Service it keeps the
// settings in memory (they are only changed through this process). It never keeps a
// connection open: every mail opens its own.
type Service struct {
	store *Store
	box   *secrets.Box
	log   *slog.Logger
	site  Site
	now   func() time.Time // the clock for the baseline and the Date header; tests replace it
	// rootCAs replaces the system's certificate pool (tests trust the fake server); nil = system.
	rootCAs *x509.CertPool
	// sendTimeout is the limit of SendTemplate and SendTestMail; tests shorten it.
	sendTimeout time.Duration

	// updateMutex serialises Update, so two saves cannot both see the server as switched off
	// and both move the baseline (or one overwrite the other half-way).
	updateMutex sync.Mutex
	mutex       sync.RWMutex
	settings    Settings
	// isSecretUnreadable: a password is stored but could not be decrypted at startup
	// (APP_SECRET_KEY changed); cleared when a new one is saved or the old one removed.
	isSecretUnreadable bool
	// lastError is the last failure shown on the admin page (see recordOutcome).
	lastError *lasterror.Tracker

	// themeLayout is the mail layout of the active theme (see SetTemplateOverrides).
	themeLayout themeLayoutState

	// onSwitchedOn is called before saving a switch that turns the mail server on (see
	// SetSwitchedOnListener).
	onSwitchedOn func(ctx context.Context, switchedOnAt time.Time) error
}

// Load reads the settings and creates the service. An undecryptable password
// (APP_SECRET_KEY changed) is logged as a warning and the password stays empty, so the app
// still starts; an administrator then enters it again. Loading never contacts the mail server.
func Load(ctx context.Context, db *pgxpool.Pool, box *secrets.Box, site Site, log *slog.Logger) (*Service, error) {
	store := NewStore(db)
	settings, lastError, err := store.Load(ctx, box)
	isSecretUnreadable := errors.Is(err, ErrSecretUnreadable)
	if isSecretUnreadable {
		log.Warn("mail server password cannot be decrypted – enter it again under Admin → E-Mail", "error", err)
	} else if err != nil {
		return nil, err
	}
	return &Service{store: store, box: box, log: log, site: site, now: time.Now, sendTimeout: sendTimeout,
		settings: settings, lastError: lasterror.NewTracker(lastError, store.SaveLastError),
		isSecretUnreadable: isSecretUnreadable}, nil
}

// Current returns a copy of the settings (including the password – keep it away from
// templates and logs).
func (s *Service) Current() Settings {
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	return s.settings
}

// IsEnabled reports whether the mail server is switched on and complete, i.e. whether
// notification and confirmation mails go out. A nil service reports false, so handlers can
// hold a nil *Service when the feature is not wired.
func (s *Service) IsEnabled() bool {
	if s == nil {
		return false
	}
	return s.Current().IsUsable()
}

// RequiresRegistrationConfirmation reports whether new self-registered accounts must
// confirm their address before logging in: the switch under Admin → E-Mail, only while the
// mail server is enabled (otherwise nobody could ever log in). Nil-safe.
func (s *Service) RequiresRegistrationConfirmation() bool {
	if s == nil {
		return false
	}
	settings := s.Current()
	return settings.IsUsable() && settings.RequiresRegistrationConfirmation
}

// HasSecretKey reports whether APP_SECRET_KEY is configured (needed to store a password).
func (s *Service) HasSecretKey() bool {
	return s != nil && s.box.IsAvailable()
}

// IsSecretUnreadable reports whether a stored password could not be decrypted at startup
// (APP_SECRET_KEY changed), so Admin → E-Mail asks to enter it again. Nil-safe.
func (s *Service) IsSecretUnreadable() bool {
	if s == nil {
		return false
	}
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	return s.isSecretUnreadable
}

// LastError returns the last recorded failure of sending (zero value = none).
func (s *Service) LastError() lasterror.LastError {
	return s.lastError.Current()
}

// SetSwitchedOnListener registers the function that moves the baseline of the notification
// core (internal/notifications) whenever the mail server is switched on: what already runs in
// the event is then not announced by mail afterwards. It is called before the switch is
// saved – if it fails, nothing is saved and the error is returned, so mails are never on
// without a fresh baseline. Called once while the app is wired, before requests arrive.
func (s *Service) SetSwitchedOnListener(listener func(ctx context.Context, switchedOnAt time.Time) error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.onSwitchedOn = listener
}

// ---------- Saving ----------

// Update validates and saves the form and replaces the settings in memory. Invalid fields
// are returned as web.FieldErrors; secrets.ErrNoKey if a password is entered but no key is
// configured; the error of the switched-on listener if it fails (then nothing is saved).
// The stored password is dropped when host, port or encryption change (see keepsStoredPassword).
// It returns the settings before and after this very save – for the log line, where Current could
// already hold what somebody else saved at the same time.
func (s *Service) Update(ctx context.Context, input SettingsInput) (before, after Settings, err error) {
	s.updateMutex.Lock()
	defer s.updateMutex.Unlock()

	// 1. Validate; a password that is dropped does not count as stored
	input.Normalize()
	current := s.Current()
	keepsPassword := keepsStoredPassword(current, input)
	if fieldErrors := input.Validate(keepsPassword && current.HasPassword()); len(fieldErrors) > 0 {
		return Settings{}, Settings{}, web.FieldErrors(fieldErrors)
	}
	port, _ := parsePort(input.Port)

	// 2. The new settings; an empty password field keeps the stored one (unless the server
	// changed), the checkbox removes it
	password, shouldReplacePassword, err := s.box.DecideReplacement(current.Password, input.Password,
		keepsPassword && !input.ShouldRemovePassword)
	if err != nil {
		return Settings{}, Settings{}, err
	}
	updated := Settings{
		IsEnabled: input.IsEnabled, Host: input.Host, Port: port, Encryption: input.Encryption,
		Username: input.Username, Password: password, FromAddress: input.FromAddress,
		FromName: input.FromName, ReplyToAddress: input.ReplyToAddress,
		RequiresRegistrationConfirmation: input.RequiresRegistrationConfirmation,
	}

	// 3. Switched on now: move the baseline of the notification core first
	if updated.IsUsable() && !current.IsUsable() {
		if err := s.notifySwitchedOn(ctx); err != nil {
			return Settings{}, Settings{}, err
		}
	}

	// 4. Save and replace memory, even if the request ends meanwhile (see saveTimeout)
	saveContext, cancel := detach.FromRequest(ctx, saveTimeout)
	defer cancel()
	if err := s.store.Save(saveContext, updated, s.box, shouldReplacePassword); err != nil {
		return Settings{}, Settings{}, err
	}
	s.mutex.Lock()
	s.settings = updated
	if shouldReplacePassword {
		s.isSecretUnreadable = false
	}
	s.mutex.Unlock()
	return current, updated, nil
}

// keepsStoredPassword reports whether the stored password may stay with the (normalized)
// input: only while it goes to the same server the same way – host (host names are
// case-insensitive), port and encryption unchanged. Another port may belong to another service
// on that host, and without encryption the password would cross the network in plain text. The
// form then asks for the password again. An unreadable port counts as changed.
func keepsStoredPassword(current Settings, input SettingsInput) bool {
	port, isValidPort := parsePort(input.Port)
	return strings.EqualFold(input.Host, current.Host) && isValidPort && port == current.Port &&
		input.Encryption == current.Encryption
}

// changedFields names the settings that differ between two states, for the log line after
// saving. Only names: user name, password and addresses do not belong into the log.
func changedFields(before, after Settings) []string {
	comparisons := []struct {
		fieldName string
		isChanged bool
	}{
		{"is_enabled", before.IsEnabled != after.IsEnabled},
		{"host", before.Host != after.Host},
		{"port", before.Port != after.Port},
		{"encryption", before.Encryption != after.Encryption},
		{"username", before.Username != after.Username},
		{"password", before.Password != after.Password},
		{"from_address", before.FromAddress != after.FromAddress},
		{"from_name", before.FromName != after.FromName},
		{"reply_to_address", before.ReplyToAddress != after.ReplyToAddress},
		{"requires_registration_confirmation", before.RequiresRegistrationConfirmation != after.RequiresRegistrationConfirmation},
	}
	var fieldNames []string
	for _, comparison := range comparisons {
		if comparison.isChanged {
			fieldNames = append(fieldNames, comparison.fieldName)
		}
	}
	return fieldNames
}

// notifySwitchedOn tells the notification core that mails were switched on now (see
// SetSwitchedOnListener); nothing without a listener.
func (s *Service) notifySwitchedOn(ctx context.Context) error {
	s.mutex.RLock()
	listener := s.onSwitchedOn
	s.mutex.RUnlock()
	if listener == nil {
		return nil
	}
	return listener(ctx, s.now())
}

// ---------- Composing ----------

// Compose renders the mail templateName (web/templates/mail/<templateName>.txt and .html)
// for the recipient to; data is available in the templates as .Data. The HTML part takes the
// mail layout of the active theme, if it has one. The result goes to send. ErrTemplate when the template
// cannot be filled in.
func (s *Service) Compose(to, templateName string, data any) (Message, error) {
	layoutData := LayoutData{SiteTitle: "Respawn", Data: data}
	if s.site.Title != nil {
		layoutData.SiteTitle = s.site.Title()
	}
	layoutData.SiteURL = s.PublicURL()
	if layoutData.SiteURL != "" {
		layoutData.NotificationsURL = layoutData.SiteURL + notificationSettingsPath
	}
	subject, text, html, err := renderMail(templateName, layoutData)
	if err != nil {
		return Message{}, fmt.Errorf("%w: %w", ErrTemplate, err)
	}
	html = s.applyThemeLayout(templateName, layoutData, html)
	return Message{To: to, Subject: subject, Text: text, HTML: html}, nil
}

// PublicURL returns the public address of the site without trailing slash, or "" when it
// is unknown or not an absolute http(s) address. Links in mails are built only from it,
// never from the Host header of a request; internal/emailconfirm uses it for its
// confirmation links. A nil *Service returns "".
func (s *Service) PublicURL() string {
	if s == nil || s.site.PublicURL == nil {
		return ""
	}
	publicURL := strings.TrimRight(strings.TrimSpace(s.site.PublicURL()), "/")
	parsed, err := url.Parse(publicURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return ""
	}
	return publicURL
}

// ehloName is the name the client introduces itself with: the host of the public address,
// or "localhost" when it is unknown.
func (s *Service) ehloName() string {
	if parsed, err := url.Parse(s.PublicURL()); err == nil && parsed.Hostname() != "" {
		return parsed.Hostname()
	}
	return "localhost"
}

// ---------- Sending ----------

// send delivers message right away (one SMTP connection) while the mail server is enabled;
// otherwise ErrNotConfigured. Errors wrap the Err… sentinels of this package; a refused
// message (header injection, bad address) is ErrInvalidMessage before any connection. It does not
// record the outcome (SendTemplateWithin does).
func (s *Service) send(ctx context.Context, message Message) error {
	settings := s.Current()
	if !settings.IsUsable() {
		return ErrNotConfigured
	}
	return s.deliver(ctx, settings, message)
}

// deliver builds the raw message and hands it to the SMTP client.
func (s *Service) deliver(ctx context.Context, settings Settings, message Message) error {
	rawMessage, err := buildMessage(message, sender{Address: settings.FromAddress, Name: settings.FromName,
		ReplyToAddress: settings.ReplyToAddress}, s.now())
	if err != nil {
		return err
	}
	return deliver(ctx, settings, transport{ehloName: s.ehloName(), rootCAs: s.rootCAs},
		envelope{From: settings.FromAddress, To: message.To}, rawMessage)
}

// SendTemplate composes the mail templateName for the address to (see Compose) and sends it right away,
// waiting at most 15 seconds, because often a request waits for it. See SendTemplateWithin.
func (s *Service) SendTemplate(ctx context.Context, to, templateName string, data any) error {
	return s.SendTemplateWithin(ctx, s.sendTimeout, to, templateName, data)
}

// SendTemplateWithin is the one way to compose a mail and send it at once: like SendTemplate, but it waits at
// most timeout, for callers nobody waits for. The outcome is recorded for Admin → E-Mail (recordOutcome).
// Errors: ErrTemplate for a template that cannot be filled in – nothing was sent, and it is not recorded because it
// is no fault of the mail server –, ErrNotConfigured while the mail server is off, and those of the delivery
// (IsPermanentFailure says whether another attempt makes sense).
func (s *Service) SendTemplateWithin(ctx context.Context, timeout time.Duration, to, templateName string, data any) error {
	message, err := s.Compose(to, templateName, data)
	if err != nil {
		return err
	}
	sendContext, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	sendError := s.send(sendContext, message)
	if err := s.recordOutcome(ctx, sendError); err != nil {
		s.log.Warn("recording the mail result failed", "error", err)
	}
	return sendError
}

// SendTestMail sends the test mail (template "test") to the address to with the saved
// settings – also while the mail server is switched off, so it can be tried before. It
// waits at most 15 seconds. A failure is recorded as the last error (shown under Admin →
// E-Mail) and returned; success clears a recorded error (recordOutcome).
func (s *Service) SendTestMail(ctx context.Context, to string) error {
	settings := s.Current()
	if !settings.IsComplete() {
		return ErrNotConfigured
	}
	message, err := s.Compose(to, "test", nil)
	if err != nil {
		return err
	}
	sendContext, cancel := context.WithTimeout(ctx, s.sendTimeout)
	defer cancel()
	sendError := s.deliver(sendContext, settings, message)
	if err := s.recordOutcome(ctx, sendError); err != nil {
		return errors.Join(sendError, err)
	}
	return sendError
}

// recordOutcome remembers the outcome of one delivery for the admin page: an error is stored as the last error (its
// English text, cut to 500 characters, with the time), success (nil) clears a stored error. It writes only when
// something changes (see lasterror.Tracker). ctx is the context of the caller, without the
// limit of the delivery. The outcome is written even when ctx has ended: a mail the server accepted counts as sent.
// Only when the caller itself gave up (context.Canceled) a failure is left out – whoever aborts a request must not
// cause an error everybody sees. A deadline that passed, also one of the caller, is a failure of the mail server.
func (s *Service) recordOutcome(ctx context.Context, sendError error) error {
	if sendError != nil && errors.Is(ctx.Err(), context.Canceled) {
		return nil
	}
	recordContext, cancel := detach.FromRequest(ctx, recordTimeout)
	defer cancel()
	if err := s.lastError.Record(recordContext, sendError, s.now()); err != nil {
		return fmt.Errorf("saving the last mail error: %w", err)
	}
	return nil
}
