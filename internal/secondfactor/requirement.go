// Which areas ask for a second factor: two switches in the database, held in memory because every request to an area reads them.

package secondfactor

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/auth"
)

// RequirementSettings are the two switches of Admin → Zwei-Faktor-Anmeldung.
type RequirementSettings struct {
	IsRequiredForAdmin      bool
	IsRequiredForManagement bool
	// UpdatedAt is the version of the form, so that nobody overwrites a change they have not seen.
	UpdatedAt time.Time
}

// Requirement decides which areas somebody enters only with a second factor. It is safe for concurrent use.
type Requirement struct {
	store *Store
	codes *Service
	log   *slog.Logger
	// updateMutex lets one save finish before the next one. form_version already puts two saves in order, but a failed one reads the switches back (reload)
	// and would otherwise put an older state over a newer one in memory.
	updateMutex sync.Mutex
	// settings is what applies right now; it is replaced as a whole after saving.
	settings atomic.Pointer[RequirementSettings]
}

// LoadRequirement loads the switches and tells codes about them (Service.IsRequired). An error stops the start: without knowing them an area would be
// open that should not be. It is called once at the start, before the first request.
func LoadRequirement(ctx context.Context, db *pgxpool.Pool, codes *Service, log *slog.Logger) (*Requirement, error) {
	requirement := &Requirement{store: NewStore(db), codes: codes, log: log}
	settings, err := requirement.store.LoadRequirement(ctx)
	if err != nil {
		return nil, fmt.Errorf("loading the settings of the second factor: %w", err)
	}
	requirement.settings.Store(&settings)
	requirement.warnWithoutKey(settings)
	codes.requirement = requirement
	return requirement, nil
}

// IsRequired reports whether area asks for a second factor. Never without APP_SECRET_KEY: nobody could set up a code then, and the area
// would be closed for everybody. Only somebody with access to the server can take the key away.
func (requirement *Requirement) IsRequired(area auth.Area) bool {
	if !requirement.codes.IsAvailable() {
		return false
	}
	settings := requirement.settings.Load()
	switch area {
	case auth.AreaAdmin:
		return settings.IsRequiredForAdmin
	case auth.AreaManagement:
		return settings.IsRequiredForManagement
	}
	return false
}

// isSwitchedOn reports whether at least one switch is on, also if it has no effect without APP_SECRET_KEY.
func (settings RequirementSettings) isSwitchedOn() bool {
	return settings.IsRequiredForAdmin || settings.IsRequiredForManagement
}

// warnWithoutKey logs that a switch is on, but nobody is asked for a second factor because APP_SECRET_KEY is missing.
func (requirement *Requirement) warnWithoutKey(settings RequirementSettings) {
	if settings.isSwitchedOn() && !requirement.codes.IsAvailable() {
		requirement.log.Warn("a second factor is required for an area, but APP_SECRET_KEY is not set – the areas are open without one",
			"is_required_for_admin", settings.IsRequiredForAdmin, "is_required_for_management", settings.IsRequiredForManagement)
	}
}
