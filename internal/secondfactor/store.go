// Database access for the two switches (table second_factor_settings, exactly one row). The codes themselves belong to internal/auth.

package secondfactor

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/database"
)

// errRequirementChanged: somebody else has saved the switches since the form was loaded.
var errRequirementChanged = fmt.Errorf("requirement of the second factor: %w", database.ErrChanged)

// Store encapsulates the SQL queries for the switches.
type Store struct {
	db *pgxpool.Pool
}

// NewStore creates a store on the shared connection pool.
func NewStore(db *pgxpool.Pool) *Store { return &Store{db: db} }

// LoadRequirement reads the switches.
func (s *Store) LoadRequirement(ctx context.Context) (RequirementSettings, error) {
	var settings RequirementSettings
	err := s.db.QueryRow(ctx, `SELECT is_required_for_admin, is_required_for_management, updated_at FROM second_factor_settings WHERE id = 1`).
		Scan(&settings.IsRequiredForAdmin, &settings.IsRequiredForManagement, &settings.UpdatedAt)
	return settings, err
}

// SaveRequirement writes the switches and returns the new version. errRequirementChanged if they are no longer those of loadedVersion.
func (s *Store) SaveRequirement(ctx context.Context, isRequiredForAdmin, isRequiredForManagement bool, loadedVersion time.Time) (RequirementSettings, error) {
	settings := RequirementSettings{IsRequiredForAdmin: isRequiredForAdmin, IsRequiredForManagement: isRequiredForManagement}
	err := s.db.QueryRow(ctx, `
		UPDATE second_factor_settings SET is_required_for_admin = $1, is_required_for_management = $2, updated_at = now()
		WHERE id = 1 AND updated_at = $3
		RETURNING updated_at`, isRequiredForAdmin, isRequiredForManagement, loadedVersion).Scan(&settings.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return RequirementSettings{}, errRequirementChanged
	}
	return settings, err
}
