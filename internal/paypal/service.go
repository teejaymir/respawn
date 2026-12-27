// The PayPal service: holds the settings in memory, saves the form, tests the connection
// and hands out the client.

package paypal

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/detach"
	"respawn/internal/lasterror"
	"respawn/internal/secrets"
	"respawn/web"
)

// connectionTestTimeout limits the connection test from the admin page: the request waits for it.
const connectionTestTimeout = 15 * time.Second

// saveTimeout ends a save that hangs, so that it does not keep the following ones waiting. The save does not end with
// the request (detach.FromRequest): if the browser is gone while PostgreSQL commits, memory would keep the old
// settings, and payments would still go to the previous account.
const saveTimeout = 10 * time.Second

// Service is the entry point of the rest of the app. Like mail.Service it keeps the settings
// in memory (they are only changed through this process), together with one client whose
// access token is reused until the settings change.
type Service struct {
	store   *Store
	box     *secrets.Box
	baseURL string // config.PayPalBaseURL; "" = PayPal's address of the mode
	log     *slog.Logger
	now     func() time.Time // the clock of the last error; tests replace it

	// updateMutex serialises Update, so two saves cannot overwrite each other half-way.
	updateMutex sync.Mutex
	mutex       sync.RWMutex
	settings    Settings
	// lastError is the last failure shown on the admin page (see RecordError).
	lastError *lasterror.Tracker
	// isSecretUnreadable: a secret is stored but could not be decrypted at startup
	// (APP_SECRET_KEY changed); cleared when a new secret is saved or the old one removed.
	isSecretUnreadable bool
	// client belongs to the current settings; nil until first needed, reset on every save.
	client *Client
}

// Load reads the settings and creates the service. baseURL is config.PayPalBaseURL ("" in
// production). An undecryptable secret (APP_SECRET_KEY changed) is logged as a warning and
// stays empty, so the app still starts; an administrator then enters it again. Loading never
// contacts PayPal.
func Load(ctx context.Context, db *pgxpool.Pool, box *secrets.Box, baseURL string, log *slog.Logger) (*Service, error) {
	store := NewStore(db)
	settings, lastError, err := store.Load(ctx, box)
	isSecretUnreadable := errors.Is(err, ErrSecretUnreadable)
	if isSecretUnreadable {
		log.Warn("paypal client secret cannot be decrypted – enter it again under Admin → PayPal", "error", err)
	} else if err != nil {
		return nil, err
	}
	return &Service{store: store, box: box, baseURL: baseURL, log: log, now: time.Now,
		settings: settings, lastError: lasterror.NewTracker(lastError, store.SaveLastError),
		isSecretUnreadable: isSecretUnreadable}, nil
}

// Current returns a copy of the settings (including the secret – keep it away from templates
// and logs). A nil service returns empty settings.
func (s *Service) Current() Settings {
	if s == nil {
		return Settings{}
	}
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	return s.settings
}

// IsReady reports whether payments can go through PayPal: switched on, client ID and a
// readable secret present. Nil-safe, so handlers can hold a nil *Service.
func (s *Service) IsReady() bool {
	return s.Current().IsUsable()
}

// IsSandbox reports whether the connection uses PayPal's sandbox (payments are not real).
func (s *Service) IsSandbox() bool {
	return s.Current().IsSandbox
}

// HasSecretKey reports whether APP_SECRET_KEY is configured (needed to store the secret).
func (s *Service) HasSecretKey() bool {
	return s != nil && s.box.IsAvailable()
}

// IsSecretUnreadable reports whether a stored secret could not be decrypted at startup. Nil-safe.
func (s *Service) IsSecretUnreadable() bool {
	if s == nil {
		return false
	}
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	return s.isSecretUnreadable
}

// LastError returns the last recorded failure of a PayPal call (zero value = none). Nil-safe.
func (s *Service) LastError() lasterror.LastError {
	if s == nil {
		return lasterror.LastError{}
	}
	return s.lastError.Current()
}

// Client returns the client for the current settings while PayPal is ready; otherwise
// ErrSecretUnreadable (secret lost with the key) or ErrNotConfigured. The client is shared,
// so its access token is reused across requests.
func (s *Service) Client() (*Client, error) {
	if s == nil {
		return nil, ErrNotConfigured
	}
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if !s.settings.IsUsable() {
		if s.settings.IsEnabled && s.isSecretUnreadable {
			return nil, ErrSecretUnreadable
		}
		return nil, ErrNotConfigured
	}
	if s.client == nil {
		s.client = s.newClient(s.settings)
	}
	return s.client, nil
}

// newClient builds a client for settings.
func (s *Service) newClient(settings Settings) *Client {
	return NewClient(ClientOptions{BaseURL: s.baseURL, IsSandbox: settings.IsSandbox,
		ClientID: settings.ClientID, ClientSecret: settings.ClientSecret})
}

// ---------- Saving ----------

// Update validates and saves the form and replaces the settings in memory (and with them
// the client). Invalid fields are returned as web.FieldErrors; secrets.ErrNoKey if a secret
// is entered but no key is configured. Saving never contacts PayPal – "Verbindung prüfen" does.
func (s *Service) Update(ctx context.Context, input SettingsInput) error {
	s.updateMutex.Lock()
	defer s.updateMutex.Unlock()

	// 1. Validate
	input.Normalize()
	current := s.Current()
	if fieldErrors := input.Validate(current.HasClientSecret()); len(fieldErrors) > 0 {
		return web.FieldErrors(fieldErrors)
	}

	// 2. The new settings; an empty secret field keeps the stored one, the checkbox removes it
	clientSecret, shouldReplaceClientSecret, err := s.box.DecideReplacement(current.ClientSecret,
		input.ClientSecret, !input.ShouldRemoveClientSecret)
	if err != nil {
		return err
	}
	updated := Settings{IsEnabled: input.IsEnabled, IsSandbox: input.Mode == ModeSandbox,
		ClientID: input.ClientID, ClientSecret: clientSecret}

	// 3. Save and replace memory, even if the request ends meanwhile (see saveTimeout); the next call builds a
	//    client with a fresh token
	saveContext, cancel := detach.FromRequest(ctx, saveTimeout)
	defer cancel()
	if err := s.store.Save(saveContext, updated, s.box, shouldReplaceClientSecret); err != nil {
		return err
	}
	s.mutex.Lock()
	s.settings = updated
	s.client = nil
	if shouldReplaceClientSecret {
		s.isSecretUnreadable = false
	}
	s.mutex.Unlock()
	return nil
}

// ---------- Connection test and last error ----------

// TestConnection fetches an access token with the saved client ID and secret – also while
// PayPal is switched off, so it can be tried before. It waits at most 15 seconds and uses a
// client of its own (the shared token stays untouched). The outcome is recorded as the last
// error (success clears it) and returned.
func (s *Service) TestConnection(ctx context.Context) error {
	settings := s.Current()
	if !settings.HasCredentials() {
		if s.IsSecretUnreadable() {
			return ErrSecretUnreadable
		}
		return ErrNotConfigured
	}
	testContext, cancel := context.WithTimeout(ctx, connectionTestTimeout)
	defer cancel()
	testError := s.newClient(settings).FetchToken(testContext)
	if err := s.RecordError(ctx, testError); err != nil {
		return errors.Join(testError, err)
	}
	return testError
}

// RecordError remembers the outcome of a PayPal call for the admin page: an error is stored
// as the last error (its English text, cut to 500 characters, with the time), nil clears a
// stored error. Writes only when something changes (see lasterror.Tracker). The payments
// package calls it after its PayPal calls.
func (s *Service) RecordError(ctx context.Context, callError error) error {
	if err := s.lastError.Record(ctx, callError, s.now()); err != nil {
		return fmt.Errorf("saving the last paypal error: %w", err)
	}
	return nil
}
