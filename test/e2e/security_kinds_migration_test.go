//go:build e2e

package e2e

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/database"
)

// applyMigrationsBefore spielt alle Migrationen vor der mit der Nummer (z. B. "0050") ein und liefert
// den Pfad dieser Migration, damit ein Test dazwischen Altzeilen anlegen kann. Der Runner selbst kennt
// keine Zielversion.
func applyMigrationsBefore(t *testing.T, pool *pgxpool.Pool, number string) (migrationPath string) {
	t.Helper()
	migrationPaths, err := filepath.Glob("../../internal/database/migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(migrationPaths)
	position := slices.IndexFunc(migrationPaths, func(path string) bool { return strings.HasPrefix(filepath.Base(path), number+"_") })
	if position < 0 {
		t.Fatalf("migration %s not found", number)
	}
	for _, path := range migrationPaths[:position] {
		applyMigrationFile(t, pool, path)
	}
	return migrationPaths[position]
}

// firstSecurityKinds sind die Arten der Vorfälle aus der Migration 0045.
var firstSecurityKinds = []string{"login_blocked", "registration_blocked", "registration_bot_rejected", "email_confirmation_blocked",
	"password_reset_blocked", "payment_lookup_blocked", "csp_violation", "unblocked", "suppressed"}

// TestSecurityKindsMigration prüft die Migration 0050 (Passwortabfrage im Konto gesperrt).
func TestSecurityKindsMigration(t *testing.T) {
	checkSecurityKindMigration(t, "0050", firstSecurityKinds, "account_password_blocked")
}

// TestTeamChangeBlocksMigration prüft die Migration 0051 (Team-Änderungen gesperrt).
func TestTeamChangeBlocksMigration(t *testing.T) {
	checkSecurityKindMigration(t, "0051", append(slices.Clone(firstSecurityKinds), "account_password_blocked"), "team_changes_blocked")
}

// checkSecurityKindMigration legt vor der Migration mit der Nummer je einen Vorfall jeder alten Art an und prüft, dass
// alle unverändert bleiben, die neue Art erst danach gilt und erfundene Arten weiter abgelehnt werden.
func checkSecurityKindMigration(t *testing.T, number string, oldKinds []string, newKind string) {
	t.Helper()
	ctx := context.Background()
	pool := newFreshDatabase(t)
	migrationPath := applyMigrationsBefore(t, pool, number)

	// 1. Je Art ein Vorfall im alten Stand
	insertIncident := func(kind string) error {
		_, err := pool.Exec(ctx, `INSERT INTO security_incidents (occurred_at, kind, client_network, subject, detail, suppressed_count)
			VALUES (now(), $1, '192.0.2.1', 'alt@example.org', 'login_per_account', 3)`, kind)
		return err
	}
	for _, kind := range oldKinds {
		if err := insertIncident(kind); err != nil {
			t.Fatalf("old kind %s: %v", kind, err)
		}
	}
	readIncidents := func() []string {
		rows, err := pool.Query(ctx, `SELECT incident::text FROM security_incidents incident ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		incidents, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return incidents
	}
	incidentsBefore := readIncidents()
	const kindCheck = "security_incidents_kind_check"
	if constraint := database.ViolatedConstraintName(insertIncident(newKind)); constraint != kindCheck {
		t.Errorf("new kind before the migration: refused by %q, want %q", constraint, kindCheck)
	}

	// 2. Migration: alte Zeilen unverändert, neue Art erlaubt, erfundene nicht
	applyMigrationFile(t, pool, migrationPath)
	if incidentsAfter := readIncidents(); len(incidentsAfter) != len(oldKinds) || !slices.Equal(incidentsBefore, incidentsAfter) {
		t.Errorf("incidents changed:\nbefore %v\nafter  %v", incidentsBefore, incidentsAfter)
	}
	for _, kind := range append(slices.Clone(oldKinds), newKind) {
		if err := insertIncident(kind); err != nil {
			t.Errorf("kind %s after the migration: %v", kind, err)
		}
	}
	if constraint := database.ViolatedConstraintName(insertIncident("made_up")); constraint != kindCheck {
		t.Errorf("made-up kind after the migration: refused by %q, want %q", constraint, kindCheck)
	}
}
