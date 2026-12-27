// Migration runner: applies the SQL files from migrations/ at startup.

package database

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// migrationLockID is the key of the PostgreSQL advisory lock that serializes migration runs
// (any fixed number; it only has to be the same for every instance of Respawn).
const migrationLockID = 7_266_001

// Migrate applies all SQL files from migrations/ that have not been applied yet.
// The files run in lexicographic order (0001_…, 0002_…),
// each in its own transaction; which ones have already run is recorded in
// schema_migrations.
//
// The whole run holds an advisory lock on a connection of its own: when two instances start
// at the same time (a second container, an image update with overlap), the second one waits
// and then finds everything applied, instead of running the same migration twice and failing
// with "relation … already exists".
func Migrate(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger) error {
	// 1. Take the lock; it belongs to the session of lockConnection and ends with it at the latest
	lockConnection, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer lockConnection.Release()
	if _, err := lockConnection.Exec(ctx, `SELECT pg_advisory_lock($1)`, migrationLockID); err != nil {
		return fmt.Errorf("taking the migration lock: %w", err)
	}
	// Unlock with a fresh context: also when ctx has ended, the connection goes back to the
	// pool without the lock
	defer func() {
		_, _ = lockConnection.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1)`, migrationLockID)
	}()

	// 2. Bookkeeping table, then read the applied versions – only now, under the lock, so a
	//    run of another instance that just finished is seen
	if _, err := pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    TEXT PRIMARY KEY,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)`); err != nil {
		return fmt.Errorf("creating schema_migrations: %w", err)
	}
	availableVersions, err := listMigrationVersions()
	if err != nil {
		return err
	}
	appliedVersions, err := loadAppliedVersions(ctx, pool)
	if err != nil {
		return err
	}

	// 3. Detect a foreign migration state before anything is applied.
	if unknownVersions := findUnknownVersions(appliedVersions, availableVersions); len(unknownVersions) > 0 {
		return fmt.Errorf("database is from another migration state (%s unknown) – in production start a matching version "+
			"or restore a backup (docs/betrieb/fehlersuche.md), in the dev system make dev-reset",
			strings.Join(unknownVersions, ", "))
	}

	// 4. Apply the missing files in order
	isApplied := make(map[string]bool, len(appliedVersions))
	for _, version := range appliedVersions {
		isApplied[version] = true
	}
	for _, version := range availableVersions {
		if isApplied[version] {
			continue
		}
		if err := applyMigration(ctx, pool, version); err != nil {
			return err
		}
		log.Info("migration applied", "version", version)
	}

	return nil
}

// listMigrationVersions returns the versions (file names without .sql) of the embedded
// migrations in lexicographic order.
func listMigrationVersions() ([]string, error) {
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		return nil, err
	}
	var versions []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".sql") {
			versions = append(versions, strings.TrimSuffix(entry.Name(), ".sql"))
		}
	}
	return versions, nil
}

// applyMigration runs one migration file and records it in schema_migrations, both in one
// transaction (a failing file leaves nothing behind).
func applyMigration(ctx context.Context, pool *pgxpool.Pool, version string) error {
	statements, err := migrationFiles.ReadFile("migrations/" + version + ".sql")
	if err != nil {
		return err
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }() // no-op after Commit
	if _, err := tx.Exec(ctx, string(statements)); err != nil {
		return fmt.Errorf("migration %s: %w", version, err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, version); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// loadAppliedVersions reads the versions that are already applied according to
// schema_migrations.
func loadAppliedVersions(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	rows, err := pool.Query(ctx, `SELECT version FROM schema_migrations ORDER BY version`)
	if err != nil {
		return nil, fmt.Errorf("reading schema_migrations: %w", err)
	}
	defer rows.Close()
	var appliedVersions []string
	for rows.Next() {
		var version string
		if err := rows.Scan(&version); err != nil {
			return nil, err
		}
		appliedVersions = append(appliedVersions, version)
	}
	return appliedVersions, rows.Err()
}

// findUnknownVersions returns the applied versions for which there is no
// file (any more). Why: the version is the file name. If the
// migrations were set up anew (refactoring 2026-11), an old database no
// longer fits – the runner would e.g. consider 0004_news done and apply
// 0010_events to a completely different schema. A clear abort is better than an
// SQL error in the middle of a migration.
func findUnknownVersions(appliedVersions, availableVersions []string) []string {
	isAvailable := make(map[string]bool, len(availableVersions))
	for _, version := range availableVersions {
		isAvailable[version] = true
	}
	var unknownVersions []string
	for _, version := range appliedVersions {
		if !isAvailable[version] {
			unknownVersions = append(unknownVersions, version)
		}
	}
	return unknownVersions
}
