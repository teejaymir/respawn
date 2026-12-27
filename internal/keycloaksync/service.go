// The service: when it runs at all, the Keycloak client, and the full run started by hand (Admin → Keycloak →
// "Jetzt abgleichen").

package keycloaksync

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"

	"respawn/internal/auth"
	"respawn/internal/keycloak"
	"respawn/internal/messages"
	"respawn/internal/syncgate"
	"respawn/web"
)

// Service synchronises groups and accounts. All methods are nil-safe (a nil *Service does
// nothing) and safe for concurrent use. A full run and single updates never interleave: they
// share gate, and a single update that finds a full run going is queued and applied by that
// run when it is done instead of waiting for it (package syncgate).
type Service struct {
	users    *auth.Store
	keycloak *keycloak.Service
	log      *slog.Logger

	gate *syncgate.Gate[singleUpdate]

	// pendingUserIDs are the accounts waiting for SyncTeamMembership, guarded by pendingMutex
	pendingMutex   sync.Mutex
	pendingUserIDs []int64
}

// NewService creates the service; keycloakService may be nil (then nothing is synchronised).
func NewService(users *auth.Store, keycloakService *keycloak.Service, log *slog.Logger) *Service {
	service := &Service{users: users, keycloak: keycloakService, log: log}
	service.gate = syncgate.New(service.applySingleUpdate, singleUpdateTimeout)
	return service
}

// IsConnectionUsable reports whether the Keycloak connection is switched on and complete, so a
// full run has something to talk to. The ticker uses it to stay silent without Keycloak.
func (s *Service) IsConnectionUsable() bool {
	return s != nil && s.keycloak.IsEnabled()
}

// IsAccountSyncEnabled reports whether the connection is usable and Respawn controls groups
// and accounts in Keycloak; the admin pages use it to show what the sync does. Nil-safe.
func (s *Service) IsAccountSyncEnabled() bool {
	return s.isActive()
}

// isActive reports whether single updates should run at all.
func (s *Service) isActive() bool {
	return s != nil && s.keycloak.IsAccountSyncEnabled()
}

// client returns the Keycloak client; a failure is returned as ErrUnavailable (the cause is
// logged by the caller together with its context).
func (s *Service) client(ctx context.Context) (*keycloak.Client, error) {
	client, err := s.keycloak.Client(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return client, nil
}

// wrapUnavailable marks an error of a Keycloak call as ErrUnavailable, keeping the cause.
func wrapUnavailable(err error) error {
	if errors.Is(err, ErrUnavailable) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrUnavailable, err)
}

// GroupPath returns the Keycloak path of a role's group, e.g. "/Respawn/Orga", using the
// current parent group name.
func (s *Service) GroupPath(roleName string) string {
	if s == nil {
		return ""
	}
	return "/" + s.keycloak.Current().GroupParentName + "/" + roleName
}

// LastSyncRun returns the last full run since the start; false if there was none.
func (s *Service) LastSyncRun() (keycloak.SyncRun, bool) {
	return s.keycloak.LastSyncRun()
}

// ---------- Started by hand ----------

// Answers of SynchronizeNow for the admin page.
var (
	errSyncDisabled    = &web.UserError{Status: http.StatusConflict, Message: messages.Text("keycloaksync.sync_disabled")}
	errSyncUnavailable = &web.UserError{Status: http.StatusServiceUnavailable, Message: messages.Text("keycloaksync.sync_unavailable")}
)

// SynchronizeNow runs a full synchronisation in the name of actor. The account synchronisation must be
// switched on (409 otherwise): switched off, Synchronize would delete the groups. Keycloak not usable is
// 503; the log keeps the cause.
func (s *Service) SynchronizeNow(ctx context.Context, actor *auth.CurrentUser) (Report, error) {
	if !s.keycloak.IsAccountSyncEnabled() {
		return Report{}, errSyncDisabled
	}
	s.log.Info("keycloak sync started by hand", actor.LogAttributes()...)
	report, err := s.Synchronize(ctx)
	if errors.Is(err, ErrUnavailable) {
		s.log.Warn("manual keycloak sync failed", "error", err)
		return report, errSyncUnavailable
	}
	return report, err
}
