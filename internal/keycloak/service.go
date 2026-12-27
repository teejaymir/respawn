// The Keycloak service: holds the settings in memory and the lazily built client.

package keycloak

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
	"respawn/internal/hooks"
	"respawn/internal/messages"
	"respawn/internal/secrets"
	"respawn/web"
)

// Service is the entry point of the rest of the app. Like site.Settings it keeps the
// settings in memory (they are only changed through this process) and builds the
// Client on first use – so the app starts and runs even when Keycloak is down.
type Service struct {
	store      *Store
	accounts   *auth.Store // only for the numbers of LoadOverview; set by Load
	box        *secrets.Box
	log        *slog.Logger
	httpClient *http.Client
	// retryInterval is the pause after a failed build (see clientRetryInterval); tests set 0.
	retryInterval time.Duration

	// updateMutex serialises Update (like mail and paypal), so the order of the saves in the
	// database is also the order in memory.
	updateMutex sync.Mutex

	mutex    sync.RWMutex
	settings Settings
	client   *Client // nil until built; dropped when the settings change
	// isSecretUnreadable: a client secret is stored but could not be decrypted at startup
	// (APP_SECRET_KEY changed); cleared when a new one is saved or the old one removed.
	isSecretUnreadable bool
	// lastBuildError and lastBuildFailedAt remember a failed build for the backoff;
	// cleared by a successful build and by changed settings.
	lastBuildError    error
	lastBuildFailedAt time.Time

	// SettingsChanged fires after every successful Update once the new settings are active (the
	// account synchronisation runs when it was switched on or off). internal/app adds the receiver,
	// so this package does not know keycloaksync.
	SettingsChanged *hooks.Hook[struct{}]

	// lastSyncRun is the result of the last account synchronisation (see RecordSyncRun).
	lastSyncRun    SyncRun
	hasLastSyncRun bool
}

// SyncRun is the outcome of one full account synchronisation, kept in memory for the admin
// page. It is a plain type so this package does not need to import keycloaksync.
type SyncRun struct {
	FinishedAt                                  time.Time
	GroupsCreated, GroupsRenamed, GroupsDeleted int
	MembersAdded, MembersRemoved                int
	AccountsUpdated                             int
	AccountsLinked, AccountsReleased            int
	Problems                                    []string
	IsFailed                                    bool
}

// RecordSyncRun remembers the result of a synchronisation run (called by keycloaksync).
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

// clientRetryInterval: after a failed build (Keycloak down, discovery failed) the next
// build is attempted only after this pause. Without it every login of a local user would
// wait for the discovery timeout as long as Keycloak is down.
const clientRetryInterval = 30 * time.Second

// saveTimeout ends a save that hangs, so that it does not keep the following ones waiting. The save does not end with
// the request (detach.FromRequest): if the browser is gone while PostgreSQL commits, memory would keep the old
// settings, and a connection that was switched off would go on.
const saveTimeout = 10 * time.Second

// Load reads the settings and creates the service; accounts holds the accounts of Respawn. An
// undecryptable client secret (APP_SECRET_KEY changed) is logged as a warning and the secret stays
// empty, so the app still starts; an administrator then enters the secret again.
func Load(ctx context.Context, db *pgxpool.Pool, accounts *auth.Store, box *secrets.Box, log *slog.Logger) (*Service, error) {
	store := NewStore(db)
	settings, err := store.Load(ctx, box)
	isSecretUnreadable := errors.Is(err, ErrSecretUnreadable)
	if isSecretUnreadable {
		log.Warn("keycloak client secret cannot be decrypted – enter it again under Admin → Keycloak", "error", err)
	} else if err != nil {
		return nil, err
	}
	service := New(store, box, settings, log)
	service.accounts = accounts
	service.isSecretUnreadable = isSecretUnreadable
	return service, nil
}

// New creates the service around settings that were read already. store and box are only needed to save
// others, so tests of other packages get along without a database.
func New(store *Store, box *secrets.Box, settings Settings, log *slog.Logger) *Service {
	return &Service{
		store: store, box: box, log: log,
		httpClient:      &http.Client{Timeout: requestTimeout},
		retryInterval:   clientRetryInterval,
		settings:        settings,
		SettingsChanged: hooks.New[struct{}]("keycloak settings changed", log),
	}
}

// Current returns a copy of the settings (including the secret – keep it away from templates and logs).
func (s *Service) Current() Settings {
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	return s.settings
}

// IsEnabled reports whether Keycloak is switched on and complete. A nil service reports
// false, so handlers can hold a nil *Service when the feature is not wired.
func (s *Service) IsEnabled() bool {
	if s == nil {
		return false
	}
	return s.Current().IsUsable()
}

// IsSwitchedOn reports whether an administrator switched the connection on, even if it cannot be used at the moment
// because the client secret cannot be decrypted any more. Linked accounts then still open other apps. Nil-safe like
// IsEnabled.
func (s *Service) IsSwitchedOn() bool {
	return s != nil && s.Current().IsEnabled
}

// IsAccountSyncEnabled reports whether the connection is usable and Respawn controls
// groups and accounts in Keycloak. Nil-safe like IsEnabled.
func (s *Service) IsAccountSyncEnabled() bool {
	if s == nil {
		return false
	}
	settings := s.Current()
	return settings.IsUsable() && settings.IsAccountSyncEnabled
}

// SetGroupParentID stores the Keycloak ID of the parent group (written by the sync after
// creating it) in the database and in memory. It keeps the cached client: the connection
// itself did not change.
func (s *Service) SetGroupParentID(ctx context.Context, groupParentID string) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := s.store.SaveGroupParentID(ctx, groupParentID); err != nil {
		return err
	}
	s.settings.GroupParentID = groupParentID
	return nil
}

// IsSecretUnreadable reports whether a stored client secret could not be decrypted at startup
// (APP_SECRET_KEY changed), so Admin → Keycloak asks to enter it again. Nil-safe.
func (s *Service) IsSecretUnreadable() bool {
	if s == nil {
		return false
	}
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	return s.isSecretUnreadable
}

// HasSecretKey reports whether APP_SECRET_KEY is configured (needed to store the client secret).
func (s *Service) HasSecretKey() bool {
	return s != nil && s.box.IsAvailable()
}

// Overview is what Admin → Keycloak shows about the connection. The client secret is deliberately not
// part of it: templates only learn whether one is stored (HasClientSecret).
type Overview struct {
	Values          SettingsInput // the stored settings as the form shows them; ClientSecret always empty
	HasClientSecret bool
	HasSecretKey    bool
	// IsSecretUnreadable: a stored secret could not be decrypted (APP_SECRET_KEY changed).
	IsSecretUnreadable bool
	// IsUsable: the connection is on and complete, so the transfer card is shown.
	IsUsable bool
	// UnlinkedTeamMemberCount: accounts a transfer would move (team members without a Keycloak
	// link); LocalCopyCount: linked accounts that still hold a local password hash. Both only while
	// the connection is usable.
	UnlinkedTeamMemberCount int
	LocalCopyCount          int
	// IsAccountSyncEnabled and GroupParentName describe the account synchronisation; LastSyncRun
	// is nil until a run happened since the start.
	IsAccountSyncEnabled bool
	GroupParentName      string
	LastSyncRun          *SyncRun
}

// LoadOverview returns the saved settings without the secret, the last synchronisation and what a
// transfer would move.
func (s *Service) LoadOverview(ctx context.Context) (Overview, error) {
	settings := s.Current()
	overview := Overview{
		Values: SettingsInput{
			IsEnabled: settings.IsEnabled, IssuerURL: settings.IssuerURL, InternalURL: settings.InternalURL,
			ClientID: settings.ClientID, AllowsNewUsers: settings.AllowsNewUsers,
			KeepsLocalPasswords:  settings.KeepsLocalPasswords,
			IsAccountSyncEnabled: settings.IsAccountSyncEnabled, GroupParentName: settings.GroupParentName,
		},
		HasClientSecret:      settings.HasClientSecret(),
		HasSecretKey:         s.HasSecretKey(),
		IsSecretUnreadable:   s.IsSecretUnreadable(),
		IsUsable:             settings.IsUsable(),
		IsAccountSyncEnabled: settings.IsAccountSyncEnabled,
		GroupParentName:      settings.GroupParentName,
	}
	if run, hasRun := s.LastSyncRun(); hasRun {
		overview.LastSyncRun = &run
	}
	if !overview.IsUsable {
		return overview, nil
	}
	var err error
	if overview.UnlinkedTeamMemberCount, err = s.accounts.CountUnlinkedTeamMembers(ctx); err != nil {
		return Overview{}, err
	}
	if overview.LocalCopyCount, err = s.accounts.CountLinkedUsersWithLocalPassword(ctx); err != nil {
		return Overview{}, err
	}
	return overview, nil
}

// Update validates and saves the form, replaces the settings in memory and drops the
// cached client. Invalid fields are returned as web.FieldErrors; secrets.ErrNoKey if
// a secret is entered but no key is configured. The stored client secret is dropped when
// the issuer URL, the internal URL or the client ID change (see keepsStoredSecret). The log says
// that actor saved and what the connection is now, never the secret.
func (s *Service) Update(ctx context.Context, actor *auth.CurrentUser, input SettingsInput) error {
	s.updateMutex.Lock()
	defer s.updateMutex.Unlock()

	// 1. Validate; a secret that is dropped does not count as stored
	input.Normalize()
	current := s.Current()
	keepsSecret := keepsStoredSecret(current, input)
	if fieldErrors := input.Validate(keepsSecret && current.HasClientSecret()); len(fieldErrors) > 0 {
		return web.FieldErrors(fieldErrors)
	}

	// 2. Save; an empty secret in the form keeps the stored one unless the connection changed
	clientSecret, shouldReplaceSecret, err := s.box.DecideReplacement(current.ClientSecret, input.ClientSecret, keepsSecret)
	if err != nil {
		return err
	}
	updated := Settings{
		IsEnabled: input.IsEnabled, IssuerURL: input.IssuerURL, InternalURL: input.InternalURL,
		ClientID: input.ClientID, ClientSecret: clientSecret,
		AllowsNewUsers: input.AllowsNewUsers, KeepsLocalPasswords: input.KeepsLocalPasswords,
		IsAccountSyncEnabled: input.IsAccountSyncEnabled, GroupParentName: input.GroupParentName,
	}
	// A secret that cannot be read is stored as well, although memory holds none
	isSecretRemoved := shouldReplaceSecret && input.ClientSecret == "" && (current.HasClientSecret() || s.IsSecretUnreadable())
	// Even if the request ends meanwhile (see saveTimeout)
	saveContext, cancel := detach.FromRequest(ctx, saveTimeout)
	defer cancel()
	if err := s.store.Save(saveContext, updated, s.box, shouldReplaceSecret); err != nil {
		return err
	}
	s.log.Info("keycloak settings saved", append(actor.LogAttributes(),
		"is_enabled", updated.IsEnabled, "issuer_url", updated.IssuerURL, "internal_url", updated.InternalURL,
		"client_id", updated.ClientID, "is_secret_replaced", input.ClientSecret != "",
		"is_secret_removed", isSecretRemoved,
		"allows_new_users", updated.AllowsNewUsers, "keeps_local_passwords", updated.KeepsLocalPasswords,
		"is_account_sync_enabled", updated.IsAccountSyncEnabled, "group_parent_name", updated.GroupParentName)...)

	// 3. Replace memory and drop the client (it was built from the old settings). The ID
	// of the parent group is taken from memory now, not from before the save: only the sync
	// writes it (SetGroupParentID), and it may have done so while this save ran.
	s.mutex.Lock()
	updated.GroupParentID = s.settings.GroupParentID
	s.settings = updated
	s.client = nil
	s.lastBuildError = nil
	if shouldReplaceSecret {
		s.isSecretUnreadable = false
	}
	s.mutex.Unlock()

	// 4. Tell the others – after the unlock, because the receiver uses this service again
	s.SettingsChanged.Fire(ctx, struct{}{})
	return nil
}

// keepsStoredSecret reports whether the stored client secret may stay with the (normalized)
// input: only while issuer URL, internal URL and client ID are unchanged. Otherwise the
// secret would be sent to a server it was never meant for – somebody who may change the
// settings could point them to their own server and catch the secret with the next token
// request. The form then asks for the secret again.
func keepsStoredSecret(current Settings, input SettingsInput) bool {
	return input.IssuerURL == current.IssuerURL && input.InternalURL == current.InternalURL &&
		input.ClientID == current.ClientID
}

// Client returns the Keycloak client, building it (discovery) on first use. A failed
// build is remembered only for retryInterval (backoff), then the next call tries again.
// ErrNotConfigured unless the settings are usable.
func (s *Service) Client(ctx context.Context) (*Client, error) {
	if s == nil {
		return nil, ErrNotConfigured
	}
	s.mutex.RLock()
	settings, client := s.settings, s.client
	lastBuildError, lastBuildFailedAt := s.lastBuildError, s.lastBuildFailedAt
	s.mutex.RUnlock()
	if !settings.IsUsable() {
		return nil, ErrNotConfigured
	}
	if client != nil {
		return client, nil
	}
	// Backoff: a build that just failed is not repeated right away – otherwise every
	// login of a local user would wait for the discovery timeout while Keycloak is down
	if lastBuildError != nil && time.Since(lastBuildFailedAt) < s.retryInterval {
		return nil, lastBuildError
	}

	newlyBuilt, err := newClient(ctx, settings, s.httpClient)
	if err != nil {
		s.mutex.Lock()
		// Only remember failures of the current settings, and none that the end of the request caused: a
		// visitor who gives up says nothing about Keycloak and must not switch it off for everybody
		if s.settings == settings && ctx.Err() == nil {
			s.lastBuildError, s.lastBuildFailedAt = err, time.Now()
		}
		s.mutex.Unlock()
		return nil, err
	}
	newlyBuilt.log = s.log

	// Another request may have built one meanwhile, or the settings changed while we
	// were building: keep the existing client, and cache ours only for unchanged settings
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.client != nil {
		return s.client, nil
	}
	if s.settings == settings {
		s.client = newlyBuilt
		s.lastBuildError = nil
	}
	return newlyBuilt, nil
}

// ---------- Connection test ----------

// ConnectionStep is one line of the connection report. Name and Detail are already
// resolved texts for the admin page (the German words live in the message files).
type ConnectionStep struct {
	Name   string
	Detail string
	IsOK   bool
}

// ConnectionReport lists the steps of a connection test in order. After the first
// failed step no further steps run.
type ConnectionReport struct {
	Steps []ConnectionStep
}

// TestConnection checks the saved settings step by step: discovery (issuer confirmed),
// service account (token received) and users (count in the realm). It never returns a
// Go error and never panics – every outcome goes into the report. Failures are logged
// as warnings only: a Keycloak that is down is not an error of Respawn.
func (s *Service) TestConnection(ctx context.Context) ConnectionReport {
	var report ConnectionReport
	addStep := func(name, detail string, isOK bool) {
		report.Steps = append(report.Steps, ConnectionStep{Name: name, Detail: detail, IsOK: isOK})
	}

	// 1. Discovery: builds the client (the cache is not used, so a stale client cannot hide a problem)
	settings := s.Current()
	if !settings.IsUsable() {
		addStep(messages.Text("keycloak.step_discovery"), messages.Text("keycloak.report_not_configured"), false)
		return report
	}
	client, err := newClient(ctx, settings, s.httpClient)
	if err != nil {
		s.log.Warn("keycloak connection test: discovery failed", "error", err)
		addStep(messages.Text("keycloak.step_discovery"), describeFailure(err), false)
		return report
	}
	client.log = s.log
	addStep(messages.Text("keycloak.step_discovery"), messages.TextWith("keycloak.report_issuer_ok", settings.IssuerURL), true)

	// 2. Service account: a token via client credentials
	if err := client.CheckServiceAccount(); err != nil {
		s.log.Warn("keycloak connection test: service account failed", "error", err)
		addStep(messages.Text("keycloak.step_service_account"), messages.Text("keycloak.report_service_account_failed"), false)
		return report
	}
	addStep(messages.Text("keycloak.step_service_account"), messages.Text("keycloak.report_service_account_ok"), true)

	// 3. Users: needs view-users on the service account
	userCount, err := client.CountUsers(ctx)
	if err != nil {
		s.log.Warn("keycloak connection test: counting users failed", "error", err)
		addStep(messages.Text("keycloak.step_users"), describeFailure(err), false)
		return report
	}
	addStep(messages.Text("keycloak.step_users"), messages.TextWith("keycloak.report_users", userCount), true)
	return report
}

// describeFailure turns an error of the client into a sentence for the report.
func describeFailure(err error) string {
	var mismatch *issuerMismatchError
	switch {
	case errors.As(err, &mismatch):
		return messages.TextWith("keycloak.report_issuer_mismatch",
			map[string]string{"Expected": mismatch.Expected, "Actual": mismatch.Actual})
	case errors.Is(err, ErrForbidden):
		return messages.Text("keycloak.report_forbidden")
	}
	return messages.Text("keycloak.report_unreachable")
}
