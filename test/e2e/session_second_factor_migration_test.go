//go:build e2e

package e2e

import (
	"context"
	"testing"

	"respawn/internal/database"
)

// TestSessionSecondFactorMigration prüft die Migration 0058: Laufende Sitzungen bleiben, wie sie sind, und gelten als nicht belegt.
// Danach sind nur die drei Arten erlaubt.
func TestSessionSecondFactorMigration(t *testing.T) {
	ctx := context.Background()
	pool := newFreshDatabase(t)
	migrationPath := applyMigrationsBefore(t, pool, "0058")
	if _, err := pool.Exec(ctx, `
		WITH owner AS (INSERT INTO users (nickname, email, first_name, last_name, street, postal_code, city)
			VALUES ('Alt', 'alt@example.org', 'F', 'L', 'S', '12345', 'C') RETURNING id)
		INSERT INTO sessions (token_hash, user_id, expires_at, user_agent, ip)
		SELECT 'alt', id, now() + interval '1 day', 'Browser', '192.0.2.1' FROM owner`); err != nil {
		t.Fatal(err)
	}
	readSession := func() (session string) {
		if err := pool.QueryRow(ctx, `SELECT (to_jsonb(session) - 'second_factor')::text FROM sessions session`).Scan(&session); err != nil {
			t.Fatal(err)
		}
		return session
	}
	before := readSession()

	applyMigrationFile(t, pool, migrationPath)
	if after := readSession(); after != before {
		t.Errorf("session changed:\nbefore %s\nafter  %s", before, after)
	}
	var isUnproven bool
	if err := pool.QueryRow(ctx, `SELECT second_factor IS NULL FROM sessions`).Scan(&isUnproven); err != nil || !isUnproven {
		t.Errorf("old session: unproven %t, %v", isUnproven, err)
	}

	setFactor := func(factor string) error {
		_, err := pool.Exec(ctx, `UPDATE sessions SET second_factor = $1`, factor)
		return err
	}
	for _, factor := range []string{"app_code", "recovery_code", "keycloak"} {
		if err := setFactor(factor); err != nil {
			t.Errorf("%s: %v", factor, err)
		}
	}
	for _, factor := range []string{"", "made_up", "Keycloak"} {
		if constraint := database.ViolatedConstraintName(setFactor(factor)); constraint != "sessions_second_factor_check" {
			t.Errorf("%q: refused by %q", factor, constraint)
		}
	}
}
