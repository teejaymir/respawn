// The Discord service: holds the settings in memory, hands out REST clients and offers the hooks other packages
// hear of changes through. The setup steps of Admin → Discord are in service_setup.go, what the page shows in
// service_setup_page.go, the role mapping in service_roles.go and the linked accounts in service_linking.go.

package discord

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/auth"
	"respawn/internal/detach"
	"respawn/internal/discord/gateway"
	"respawn/internal/hooks"
	"respawn/internal/secrets"
)

// Service is the entry point of the rest of the app. Like keycloak.Service it keeps the
// settings in memory (they are only changed through this process); loading never contacts
// Discord, so the app starts and runs even without internet.
type Service struct {
	store    *Store
	accounts *auth.Store // the Respawn roles of the role mapping and the account of a link
	box      *secrets.Box
	log      *slog.Logger
	baseURL  string // https://discord.com, or the fake Discord in the integration tests
	// cdnBaseURL is where server icons and banners come from (see SetCDNBaseURL); guarded by mutex.
	cdnBaseURL string
	// publicURL returns Respawn's address from the site settings (Admin → Darstellung);
	// Current copies it into Settings.PublicURL. nil = not set (unit tests).
	publicURL  func() string
	httpClient *http.Client
	now        func() time.Time // the clock for the notification baseline; tests replace it

	// updateMutex runs the setup steps one after another: each reads the current settings,
	// decides (e.g. the notification baseline) and saves – two at once would mix them up.
	// Taken with Lock and released with unlockUpdate, which fires the hooks.
	updateMutex sync.Mutex
	// dueHooks are the hooks the running setup step decided to fire; guarded by updateMutex,
	// fired by unlockUpdate after the unlock.
	dueHooks dueHooks

	// The hooks below are how internal/discordsync hears of changes without being imported here;
	// internal/app adds the receivers. They fire without any lock of this service, because the
	// receivers use it again.

	// SettingsChanged fires after every successful save once the new settings are active, and after
	// Respawn's address has changed (PublicURLChanged).
	SettingsChanged *hooks.Hook[struct{}]
	// LinkChanged fires after every link, relink and unlink.
	LinkChanged *hooks.Hook[LinkChange]
	// RoleMappingChanged fires after every saved change of the mapping with the Discord role IDs no
	// Respawn role is mapped to any more; an empty list when nothing dropped out.
	RoleMappingChanged *hooks.Hook[[]string]

	mutex    sync.RWMutex
	settings Settings
	// isSecretUnreadable: bot token or client secret is stored but could not be decrypted
	// (APP_SECRET_KEY changed); set anew by every load, so it clears once both are readable
	// again (entered anew).
	isSecretUnreadable bool
	// onNotificationsSwitchedOn is called before saving a switch that turns messages on (see
	// SetNotificationsSwitchedOnListener).
	onNotificationsSwitchedOn func(ctx context.Context, switchedOnAt time.Time) error

	// lastSyncRun is the result of the last full role synchronisation (see RecordSyncRun).
	lastSyncRun    SyncRun
	hasLastSyncRun bool

	// serverCard is the Discord server card of the public sidebar (server_card.go);
	// linkedMembers tells which button it shows to whom.
	serverCard    serverCardMemory
	linkedMembers linkedMemberStates

	// settingsSignal is closed (and replaced by a new channel) after every reload – a
	// broadcast to the gateway runner, independent of the hook SettingsChanged.
	settingsSignal chan struct{}
	// gatewayStatus is the state of the running gateway session (see gateway_runner.go);
	// hasGatewayStatus is false while none runs.
	gatewayStatus    gateway.Status
	hasGatewayStatus bool
}

// SyncRun is the outcome of one full synchronisation of roles and nicknames, kept in memory
// for the admin page. It is a plain type so this package does not need to import
// internal/discordsync (same pattern as keycloak.SyncRun).
type SyncRun struct {
	FinishedAt       time.Time
	MembersChecked   int
	RolesAdded       int
	RolesRemoved     int
	NicknamesChanged int
	Problems         []string
	IsFailed         bool
}

// RecordSyncRun remembers the result of a synchronisation run (called by discordsync).
func (s *Service) RecordSyncRun(run SyncRun) {
	if s == nil {
		return
	}
	run.Problems = append([]string(nil), run.Problems...)
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.lastSyncRun, s.hasLastSyncRun = run, true
}

// LastSyncRun returns the last recorded run; false if none ran since the start.
func (s *Service) LastSyncRun() (SyncRun, bool) {
	if s == nil {
		return SyncRun{}, false
	}
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	run := s.lastSyncRun
	run.Problems = append([]string(nil), run.Problems...)
	return run, s.hasLastSyncRun
}

// Load reads the settings and creates the service. accounts holds the accounts and roles of Respawn,
// baseURL is where the REST client sends its requests (config.DiscordBaseURL), publicURL returns
// Respawn's address from the site settings (internal/app passes site.Settings.PublicURL). An
// undecryptable secret (APP_SECRET_KEY changed) is logged as a warning and stays empty, so the app
// still starts; an administrator then enters it again.
func Load(ctx context.Context, db *pgxpool.Pool, accounts *auth.Store, box *secrets.Box, baseURL string,
	publicURL func() string, log *slog.Logger) (*Service, error) {
	service := newService(NewStore(db), box, baseURL, log)
	service.accounts = accounts
	service.publicURL = publicURL
	settings, err := service.store.Load(ctx, box)
	service.isSecretUnreadable = errors.Is(err, ErrSecretUnreadable)
	if service.isSecretUnreadable {
		log.Warn("discord bot token or client secret cannot be decrypted – enter it again under Admin → Discord", "error", err)
	} else if err != nil {
		return nil, err
	}
	service.settings = settings
	// The links decide which button the server card shows to a logged-in member
	links, err := service.store.ListLinks(ctx)
	if err != nil {
		return nil, err
	}
	service.linkedMembers.replaceAll(links)
	return service, nil
}

// newService creates a service with empty settings (Load fills them; unit tests use it
// directly and never reach the store).
func newService(store *Store, box *secrets.Box, baseURL string, log *slog.Logger) *Service {
	return &Service{
		store: store, box: box, log: log, baseURL: baseURL,
		httpClient:         &http.Client{Timeout: requestTimeout},
		now:                time.Now,
		cdnBaseURL:         defaultCDNBaseURL,
		settingsSignal:     make(chan struct{}),
		serverCard:         serverCardMemory{wakeups: make(chan struct{}, 1)},
		SettingsChanged:    hooks.New[struct{}]("discord settings changed", log),
		LinkChanged:        hooks.New[LinkChange]("discord link changed", log),
		RoleMappingChanged: hooks.New[[]string]("discord role mapping changed", log),
	}
}

// Current returns a copy of the settings (including the secrets – keep them away from
// templates and logs) with Respawn's current address from the site settings. A nil
// service returns empty settings.
func (s *Service) Current() Settings {
	if s == nil {
		return Settings{}
	}
	s.mutex.RLock()
	settings := s.settings
	s.mutex.RUnlock()
	settings.PublicURL = ""
	if s.publicURL != nil {
		settings.PublicURL = s.publicURL()
	}
	return settings
}

// IsEnabled reports whether the connection is switched on and complete. A nil service
// reports false, so handlers can hold a nil *Service when the feature is not wired.
func (s *Service) IsEnabled() bool {
	return s.Current().IsUsable()
}

// IsSecretUnreadable reports whether a stored bot token or client secret could not be
// decrypted (APP_SECRET_KEY changed), so Admin → Discord asks to enter it again. Nil-safe.
func (s *Service) IsSecretUnreadable() bool {
	if s == nil {
		return false
	}
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	return s.isSecretUnreadable
}

// HasSecretKey reports whether APP_SECRET_KEY is configured – without it neither token nor
// secret can be stored, and Admin → Discord says so.
func (s *Service) HasSecretKey() bool {
	return s != nil && s.box.IsAvailable()
}

// Client returns a REST client for the stored bot token; ErrNotConfigured without one.
// Building it is cheap (no request), so there is no cache to keep in sync with the settings.
func (s *Service) Client() (*Client, error) {
	settings := s.Current()
	if !settings.HasBotToken() {
		return nil, ErrNotConfigured
	}
	return newClient(s.baseURL, settings.BotToken, s.httpClient), nil
}

// SetNotificationsSwitchedOnListener registers the function that moves the baseline of the
// notification core (internal/notifications) whenever the connection or a kind of tournament
// message is switched on: what already runs in the event is then not announced afterwards.
// It is called before the switch is saved – if it fails, nothing is saved and the error is
// returned, so the messages are never on without a fresh baseline. That is why it is a plain
// function and no hook. Called once while the app is wired, before requests arrive.
func (s *Service) SetNotificationsSwitchedOnListener(listener func(ctx context.Context, switchedOnAt time.Time) error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.onNotificationsSwitchedOn = listener
}

// notifySwitchedOn tells the notification core that messages were switched on now (see
// SetNotificationsSwitchedOnListener); nothing without a listener.
func (s *Service) notifySwitchedOn(ctx context.Context) error {
	s.mutex.RLock()
	listener := s.onNotificationsSwitchedOn
	s.mutex.RUnlock()
	if listener == nil {
		return nil
	}
	return listener(ctx, s.now())
}

// ---------- Changing the settings in memory ----------

// saveTimeout ends a save, or the reading back after it, that hangs, so that it does not keep the following steps
// waiting. Nothing that sends a request to Discord holds a lock on the settings or the role mapping, so nobody waits
// here for Discord.
const saveTimeout = 10 * time.Second

// reload reads the saved settings back into memory and marks the hook SettingsChanged as due
// (unlockUpdate calls it); the caller holds updateMutex. Reading back
// (instead of patching the copy in memory) keeps memory and database identical, including
// the values a step did not touch. A secret that became unreadable is logged, not returned:
// the save itself worked. It has a time limit of its own (saveTimeout) and does not end with ctx, see saveStep.
func (s *Service) reload(ctx context.Context) error {
	// 1. Read back
	loadContext, cancel := detach.FromRequest(ctx, saveTimeout)
	defer cancel()
	settings, err := s.store.Load(loadContext, s.box)
	isSecretUnreadable := errors.Is(err, ErrSecretUnreadable)
	if isSecretUnreadable {
		s.log.Warn("discord secret cannot be decrypted after saving", "error", err)
	} else if err != nil {
		return err
	}
	s.mutex.Lock()
	s.isSecretUnreadable = isSecretUnreadable
	s.mutex.Unlock()

	// 2. Replace memory and wake the gateway runner now; the hook follows after the unlock
	s.replaceSettings(settings)
	s.dueHooks.isSettingsChanged = true
	s.wakeServerCard()
	return nil
}

// PublicURLChanged is called after Respawn's address was saved under Admin → Darstellung
// (wired in internal/app). The address is part of IsComplete, so the gateway runner and the
// receivers of SettingsChanged must hear of it like of a save here – e.g. clearing it takes the
// bot offline.
func (s *Service) PublicURLChanged(ctx context.Context) {
	if s == nil {
		return
	}
	s.wakeGatewayRunner()
	s.wakeServerCard() // the address is part of IsUsable, which decides whether the card shows
	s.SettingsChanged.Fire(ctx, struct{}{})
}

// wakeGatewayRunner closes the signal the gateway runner waits on (and replaces it): the
// runner reads the settings again and starts a stopped session anew; a running one goes on.
func (s *Service) wakeGatewayRunner() {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	close(s.settingsSignal)
	s.settingsSignal = make(chan struct{})
}

// replaceSettings replaces the settings in memory and wakes the gateway runner, which reads
// them again.
func (s *Service) replaceSettings(settings Settings) {
	s.mutex.Lock()
	s.settings = settings
	s.mutex.Unlock()
	s.wakeGatewayRunner()
}

// ---------- Hooks after a setup step ----------

// dueHooks are the hooks a setup step decided to fire while holding updateMutex.
type dueHooks struct {
	isSettingsChanged     bool
	isRoleMappingChanged  bool
	removedDiscordRoleIDs []string
}

// unlockUpdate releases updateMutex and then fires the hooks the step decided on, in this order:
// save → unlock → synchronise. The receiver runs a full synchronisation; under the lock every other
// setup step (and every request of Admin → Discord that saves) waited for it. Still synchronous, so
// the page after a save shows the synchronised state.
func (s *Service) unlockUpdate(ctx context.Context) {
	due := s.dueHooks
	s.dueHooks = dueHooks{}
	s.updateMutex.Unlock()

	// The mapping first: it takes dropped Discord roles away before a full run hands out the rest
	if due.isRoleMappingChanged {
		s.RoleMappingChanged.Fire(ctx, due.removedDiscordRoleIDs)
	}
	if due.isSettingsChanged {
		s.SettingsChanged.Fire(ctx, struct{}{})
	}
}
