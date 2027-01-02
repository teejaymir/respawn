//go:build e2e

package e2e

import (
	"context"
	"testing"

	"respawn/internal/database"
)

// TestSecondFactorSettingsMigration prüft die Migration 0060: genau eine Zeile, beide Schalter aus, damit ein Update niemanden aussperrt.
func TestSecondFactorSettingsMigration(t *testing.T) {
	ctx := context.Background()
	pool := newFreshDatabase(t)
	applyMigrationFile(t, pool, applyMigrationsBefore(t, pool, "0060"))
	var settings string
	if err := pool.QueryRow(ctx, `SELECT string_agg(concat_ws('|', id, is_required_for_admin, is_required_for_management, updated_at IS NOT NULL), ',')
		FROM second_factor_settings`).Scan(&settings); err != nil || settings != "1|f|f|t" {
		t.Errorf("settings = %q, %v, want one row with both switches off", settings, err)
	}
	_, err := pool.Exec(ctx, "INSERT INTO second_factor_settings (id) VALUES (2)")
	if constraint := database.ViolatedConstraintName(err); constraint != "second_factor_settings_id_check" {
		t.Errorf("a second row was refused by %q", constraint)
	}
}
