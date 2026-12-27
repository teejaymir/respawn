// The push service: holds the settings in memory, saves the admin form, manages the key pair,
// registers and removes devices and sends messages to them.

package webpush

import (
	"context"
	"crypto/ecdh"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/auth"
	"respawn/internal/detach"
	"respawn/internal/lasterror"
	"respawn/internal/messages"
	"respawn/internal/secrets"
	"respawn/web"
)

// bookkeepingTimeout limits the writes after sending (devices to delete, last success). They
// ignore the cancellation of the attempt: a message the push service accepted must be recorded.
const bookkeepingTimeout = 10 * time.Second

// saveTimeout ends a save that hangs, so that it does not keep the following ones waiting. The save does not end with
// the request (detach.FromRequest): if the browser is gone while PostgreSQL commits, memory would keep the old
// settings, and the app would go on with a switch or a key that no longer applies.
const saveTimeout = 10 * time.Second

// Service is the entry point of the rest of the app. Like mail.Service it keeps the settings in
// memory (they are only changed through this process); the devices are read from the database
// when needed. A nil *Service stands for "push is not wired" where the methods say so.
type Service struct {
	store      *Store
	box        *secrets.Box
	log        *slog.Logger
	now        func() time.Time // the clock; tests replace it
	policy     endpointPolicy
	httpClient *http.Client
	// deviceHostTimeout limits a request to a host only the device names; tests shorten it.
	deviceHostTimeout time.Duration

	// updateMutex serialises Update and RegenerateKeys, so two saves cannot both see push as
	// switched off and both move the baseline (or one overwrite the other half-way).
	updateMutex sync.Mutex
	mutex       sync.RWMutex
	settings    Settings
	// isSecretUnreadable: a private key is stored but could not be decrypted at startup
	// (APP_SECRET_KEY changed); cleared when new keys are made.
	isSecretUnreadable bool
	// lastError is the last failure shown on the admin page (see RecordError).
	lastError *lasterror.Tracker

	// onSwitchedOn is called before saving a switch that turns push on (see SetSwitchedOnListener).
	onSwitchedOn func(ctx context.Context, switchedOnAt time.Time) error
}

// Load reads the settings and creates the service. An undecryptable private key (APP_SECRET_KEY
// changed) is logged as a warning and the key stays empty, so the app still starts; an
// administrator then creates new keys. Loading never contacts a push service.
func Load(ctx context.Context, db *pgxpool.Pool, box *secrets.Box, options Options, log *slog.Logger) (*Service, error) {
	store := NewStore(db)
	settings, lastError, err := store.LoadSettings(ctx, box)
	isSecretUnreadable := errors.Is(err, ErrSecretUnreadable)
	if isSecretUnreadable {
		log.Warn("push private key cannot be decrypted – create new keys under Admin → Web-Push", "error", err)
	} else if err != nil {
		return nil, err
	}
	return &Service{store: store, box: box, log: log, now: time.Now, policy: newEndpointPolicy(options),
		httpClient: newHTTPClient(), deviceHostTimeout: deviceHostTimeout, settings: settings,
		lastError: lasterror.NewTracker(lastError, store.SaveLastError), isSecretUnreadable: isSecretUnreadable}, nil
}

// Current returns a copy of the settings (including the private key – keep it away from
// templates and logs).
func (s *Service) Current() Settings {
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	return s.settings
}

// IsEnabled reports whether push is switched on and complete, i.e. whether messages go out. A
// nil service reports false.
func (s *Service) IsEnabled() bool {
	if s == nil {
		return false
	}
	return s.Current().IsUsable()
}

// PublicKey returns the public VAPID key the browsers subscribe with, "" while there is none.
func (s *Service) PublicKey() string {
	return s.Current().PublicKey
}

// HasSecretKey reports whether APP_SECRET_KEY is configured (needed to store the private key).
func (s *Service) HasSecretKey() bool {
	return s != nil && s.box.IsAvailable()
}

// IsSecretUnreadable reports whether the stored private key could not be decrypted at startup
// (APP_SECRET_KEY changed), so Admin → Web-Push asks to create new keys. Nil-safe.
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

// RecordError remembers the outcome of sending for the admin page: an error is stored as the
// last error (English text, cut to 500 characters, with the time), success (nil) clears a stored
// error. Writes only when something changes (see lasterror.Tracker).
func (s *Service) RecordError(ctx context.Context, sendError error) error {
	if err := s.lastError.Record(ctx, sendError, s.now()); err != nil {
		return fmt.Errorf("saving the last push error: %w", err)
	}
	return nil
}

// SetSwitchedOnListener registers the function that moves the baseline of the notification
// core (internal/notifications) whenever push is switched on: what already runs in the event is
// then not announced by push afterwards. It is called before the switch is saved – if it fails,
// nothing is saved and the error is returned, so push is never on without a fresh baseline.
// Called once while the app is wired, before requests arrive.
func (s *Service) SetSwitchedOnListener(listener func(ctx context.Context, switchedOnAt time.Time) error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.onSwitchedOn = listener
}

// notifySwitchedOn tells the notification core that push was switched on now; nothing without a listener.
func (s *Service) notifySwitchedOn(ctx context.Context) error {
	s.mutex.RLock()
	listener := s.onSwitchedOn
	s.mutex.RUnlock()
	if listener == nil {
		return nil
	}
	return listener(ctx, s.now())
}

// ---------- Settings ----------

// Update validates and saves the admin form and replaces the settings in memory. Invalid
// fields are returned as web.FieldErrors; the error of the switched-on listener if it fails
// (then nothing is saved). The first time push is switched on, the key pair is made – that needs
// APP_SECRET_KEY to store the private key (field error on "is_enabled" without it). currentUser is who
// saves, for the log line.
func (s *Service) Update(ctx context.Context, currentUser *auth.CurrentUser, input SettingsInput) error {
	s.updateMutex.Lock()
	defer s.updateMutex.Unlock()

	// 1. Validate
	input.Normalize()
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		return web.FieldErrors(fieldErrors)
	}
	current := s.Current()

	// 2. Keys: needed as soon as push is switched on, made once
	updated := Settings{IsEnabled: input.IsEnabled, Contact: input.Contact, PublicKey: current.PublicKey, PrivateKey: current.PrivateKey}
	var newKeys *keyPair
	var encryptedPrivateKey string
	if input.IsEnabled && !current.HasKeys() {
		if !s.box.IsAvailable() {
			return web.FieldErrors{"is_enabled": messages.Text("push.secret_key_missing")}
		}
		pair, err := newKeyPair()
		if err != nil {
			return err
		}
		if encryptedPrivateKey, err = s.box.Encrypt(pair.PrivateKey); err != nil {
			return err
		}
		newKeys = &pair
		updated.PublicKey, updated.PrivateKey = pair.PublicKey, pair.PrivateKey
	}

	// 3. Switched on now: move the baseline of the notification core first
	if updated.IsUsable() && !current.IsUsable() {
		if err := s.notifySwitchedOn(ctx); err != nil {
			return err
		}
	}

	// 4. Save and replace memory, even if the request ends meanwhile (see saveTimeout)
	saveContext, cancel := detach.FromRequest(ctx, saveTimeout)
	defer cancel()
	if newKeys != nil {
		if err := s.store.ReplaceKeys(saveContext, updated.IsEnabled, updated.Contact, updated.PublicKey, encryptedPrivateKey); err != nil {
			return err
		}
	} else if err := s.store.SaveSettings(saveContext, updated.IsEnabled, updated.Contact); err != nil {
		return err
	}
	s.mutex.Lock()
	s.settings = updated
	if newKeys != nil {
		s.isSecretUnreadable = false
	}
	s.mutex.Unlock()
	s.log.Info("push settings saved", append(currentUser.LogAttributes(),
		"changed", changedFields(current, updated), "is_enabled", updated.IsEnabled)...)
	return nil
}

// changedFields names the settings that differ between two states, for the log line after saving. Only
// names: keys and addresses do not belong into the log.
func changedFields(before, after Settings) []string {
	var fieldNames []string
	if before.IsEnabled != after.IsEnabled {
		fieldNames = append(fieldNames, "is_enabled")
	}
	if before.Contact != after.Contact {
		fieldNames = append(fieldNames, "contact")
	}
	if before.PublicKey != after.PublicKey || before.PrivateKey != after.PrivateKey {
		fieldNames = append(fieldNames, "keys")
	}
	return fieldNames
}

// RegenerateKeys makes a new key pair and deletes every device (a subscription only works with the
// key it was made for) – for the case that the private key leaked or became unreadable. Members
// then have to activate their devices again. currentUser is who does it, for the log line.
// secrets.ErrNoKey without APP_SECRET_KEY.
func (s *Service) RegenerateKeys(ctx context.Context, currentUser *auth.CurrentUser) error {
	s.updateMutex.Lock()
	defer s.updateMutex.Unlock()
	if !s.box.IsAvailable() {
		return secrets.ErrNoKey
	}
	pair, err := newKeyPair()
	if err != nil {
		return err
	}
	encryptedPrivateKey, err := s.box.Encrypt(pair.PrivateKey)
	if err != nil {
		return err
	}
	current := s.Current()
	updated := Settings{IsEnabled: current.IsEnabled, Contact: current.Contact, PublicKey: pair.PublicKey, PrivateKey: pair.PrivateKey}
	saveContext, cancel := detach.FromRequest(ctx, saveTimeout)
	defer cancel()
	if err := s.store.ReplaceKeys(saveContext, updated.IsEnabled, updated.Contact, updated.PublicKey, encryptedPrivateKey); err != nil {
		return err
	}
	s.mutex.Lock()
	s.settings = updated
	s.isSecretUnreadable = false
	s.mutex.Unlock()
	s.log.Info("push keys regenerated", currentUser.LogAttributes()...)
	return nil
}

// ---------- Devices ----------

// AddDevice registers a device of the account, bound to the login (sessionTokenHash) it was
// made with. ErrNotConfigured while push is off; ErrInvalidSubscription for an endpoint that is
// not a push service or keys that are not a P-256 key and a 16-byte secret; ErrTooManyDevices
// at the limit; ErrNotFound when the account or the login ended meanwhile. An endpoint that exists
// already is updated (see Store.AddSubscription).
func (s *Service) AddDevice(ctx context.Context, userID int64, sessionTokenHash string, device NewSubscription, userAgent string) (Subscription, error) {
	if !s.IsEnabled() {
		return Subscription{}, ErrNotConfigured
	}
	if _, err := s.policy.check(device.Endpoint); err != nil {
		return Subscription{}, fmt.Errorf("%w: %w", ErrInvalidSubscription, err)
	}
	publicKey, err := decodeKey(device.PublicKey, publicKeyLength)
	if err != nil {
		return Subscription{}, err
	}
	if _, err := ecdh.P256().NewPublicKey(publicKey); err != nil {
		return Subscription{}, fmt.Errorf("%w: public key is not a P-256 point", ErrInvalidSubscription)
	}
	authSecret, err := decodeKey(device.AuthSecret, authSecretSize)
	if err != nil {
		return Subscription{}, err
	}
	device.PublicKey = base64url.EncodeToString(publicKey)
	device.AuthSecret = base64url.EncodeToString(authSecret)
	device.DeviceLabel = web.TruncateRunes(deviceLabelOf(userAgent), maxDeviceLabelLength)
	return s.store.AddSubscription(ctx, userID, sessionTokenHash, device)
}

// decodeKey reads a base64url value (padding tolerated) that must be exactly length bytes long.
func decodeKey(encoded string, length int) ([]byte, error) {
	decoded, err := base64url.DecodeString(strings.TrimRight(strings.TrimSpace(encoded), "="))
	if err != nil || len(decoded) != length {
		return nil, fmt.Errorf("%w: a key has the wrong form", ErrInvalidSubscription)
	}
	return decoded, nil
}

// ListDevices returns the devices of an account whose login is still valid, oldest first.
func (s *Service) ListDevices(ctx context.Context, userID int64) ([]Subscription, error) {
	return s.store.ListSubscriptions(ctx, userID)
}

// RemoveDevice removes a device of the account; ErrNotFound if it is not one of this account's.
func (s *Service) RemoveDevice(ctx context.Context, userID, deviceID int64) error {
	return s.store.DeleteSubscription(ctx, userID, deviceID)
}

// FilterUsersWithDevice returns which of the accounts have at least one device with a valid login.
func (s *Service) FilterUsersWithDevice(ctx context.Context, userIDs []int64) (map[int64]bool, error) {
	return s.store.FilterUsersWithSubscription(ctx, userIDs)
}

// CountDevices returns the number of devices with a valid login of all accounts (Admin → Web-Push).
func (s *Service) CountDevices(ctx context.Context) (int, error) {
	return s.store.CountSubscriptions(ctx)
}

// ---------- Sending ----------

// Payload limits: a notification shows a short title and a few lines; the whole JSON stays far
// below the 4 KB a push message may carry.
const (
	maxTitleRunes = 100
	maxBodyRunes  = 300
	maxURLLength  = 500
)

// ErrInvalidPayload: the address a message opens is not a path of this site.
var ErrInvalidPayload = errors.New("webpush: invalid payload")

// EncodePayload builds the JSON the service worker shows ({"title", "body", "url"}). url is the page
// a tap on the notification opens: a path of this site ("/dashboard"), never an absolute address –
// the worker accepts nothing else, and no foreign link reaches a lock screen.
func EncodePayload(title, body, url string) ([]byte, error) {
	if !strings.HasPrefix(url, "/") || strings.HasPrefix(url, "//") || strings.Contains(url, `\`) || len(url) > maxURLLength {
		return nil, ErrInvalidPayload
	}
	return json.Marshal(map[string]string{
		"title": web.TruncateRunes(title, maxTitleRunes),
		"body":  web.TruncateRunes(body, maxBodyRunes),
		"url":   url,
	})
}

// DeliveryReport is what happened when a message went to all devices of one account.
type DeliveryReport struct {
	DeviceCount int // devices the account had
	Delivered   int // the push service accepted the message
	Removed     int // devices that were gone (or no longer allowed) and were deleted
	Temporary   int // the push service asked to try again later, or the host of this one device cannot be reached
	Unreachable int // the push service could not be reached
	Rejected    int // the push service refused the message for good
	// Failure is the first failure that was not a gone device (nil if there was none); for the log
	// and the answer to a test message.
	Failure error
}

// addFailure counts a failed device that stays registered and keeps the first failure. A host only the device
// names counts as temporary: the message is tried again later, but the push services are not "unreachable".
func (report *DeliveryReport) addFailure(sendError error) {
	switch {
	case errors.Is(sendError, ErrTemporary), errors.Is(sendError, ErrDeviceHostUnreachable):
		report.Temporary++
	case errors.Is(sendError, ErrConnection):
		report.Unreachable++
	default:
		report.Rejected++
	}
	if report.Failure == nil {
		report.Failure = sendError
	}
}

// isDeviceGone reports whether the device of a failed message is gone for good or is never going to work.
func isDeviceGone(sendError error) bool {
	return errors.Is(sendError, ErrSubscriptionGone) || errors.Is(sendError, ErrEndpointNotAllowed) ||
		errors.Is(sendError, ErrInvalidSubscription)
}

// findServiceFailure returns the first failure that concerns the push services or the settings, so everybody:
// this one belongs on the admin page. Left out are a gone device, the host only a device names and a connection
// that ended because the caller gave up (callerError is the error of its context; an expired deadline is a failure
// like any other). What a push service answers stays in on purpose, a refusal (4xx) as well as a 5xx, although a single
// device can cause it: only so an administrator sees that the keys are not valid. The entry holds nobody up
// and goes with the next delivery.
func findServiceFailure(sendErrors []error, callerError error) error {
	hasCallerGivenUp := errors.Is(callerError, context.Canceled)
	for _, sendError := range sendErrors {
		switch {
		case sendError == nil, isDeviceGone(sendError), errors.Is(sendError, ErrDeviceHostUnreachable):
		case hasCallerGivenUp && errors.Is(sendError, ErrConnection):
		default:
			return sendError
		}
	}
	return nil
}

// SendToUser sends payload to every device of the account – all at once, so a slow push service
// does not hold up the others – and keeps the devices tidy: a device the push service reports as
// gone is deleted, a delivered one gets its time. The error is only for the database and the
// configuration (ErrNotConfigured); what happened to the devices is in the report. The last error of the
// admin page follows: cleared when a device was reached, set when none was because of a failure that
// concerns everybody (findServiceFailure), otherwise left as it is.
func (s *Service) SendToUser(ctx context.Context, userID int64, payload []byte, options SendOptions) (DeliveryReport, error) {
	if !s.Current().IsComplete() {
		return DeliveryReport{}, ErrNotConfigured
	}
	devices, err := s.store.ListSubscriptions(ctx, userID)
	if err != nil {
		return DeliveryReport{}, err
	}

	// 1. All devices at once (at most MaxDevicesPerAccount requests)
	sendErrors := make([]error, len(devices))
	var waitGroup sync.WaitGroup
	for index, device := range devices {
		waitGroup.Go(func() {
			sendErrors[index] = s.sendToDevice(ctx, device, payload, options)
		})
	}
	waitGroup.Wait()
	serviceFailure := findServiceFailure(sendErrors, ctx.Err())

	// 2. Sort out the results; writes ignore a cancelled attempt (see bookkeepingTimeout)
	bookkeepingContext, cancel := detach.FromRequest(ctx, bookkeepingTimeout)
	defer cancel()
	report := DeliveryReport{DeviceCount: len(devices)}
	for index, sendError := range sendErrors {
		switch {
		case sendError == nil:
			report.Delivered++
			if err := s.store.markSuccess(bookkeepingContext, devices[index].ID, s.now()); err != nil {
				s.log.Warn("saving the time of a delivered push message", "device_id", devices[index].ID, "error", err)
			}
		case isDeviceGone(sendError):
			report.Removed++
			if err := s.store.deleteSubscriptionByID(bookkeepingContext, devices[index].ID); err != nil {
				return report, err
			}
		case errors.Is(sendError, ErrNotConfigured):
			return report, sendError
		default:
			report.addFailure(sendError)
		}
	}

	// 3. The admin page: reached somebody = fine; nobody reached because of the push services = show it
	switch {
	case report.Delivered > 0:
		err = s.RecordError(bookkeepingContext, nil)
	case serviceFailure != nil:
		err = s.RecordError(bookkeepingContext, serviceFailure)
	}
	if err != nil {
		s.log.Warn("recording the push result", "error", err)
	}
	return report, nil
}

// SendTestMessage sends a test message to the devices of the account (Admin → Web-Push). It
// works while push is switched off, as long as contact and keys exist, so it can be tried before.
func (s *Service) SendTestMessage(ctx context.Context, userID int64) (DeliveryReport, error) {
	payload, err := EncodePayload(messages.Text("push.test_title"), messages.Text("push.test_body"), "/account")
	if err != nil {
		return DeliveryReport{}, err
	}
	return s.SendToUser(ctx, userID, payload, SendOptions{TimeToLive: time.Hour, Urgency: UrgencyNormal})
}
