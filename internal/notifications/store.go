// Database access of the notifications. The Store holds the connection pool and all SQL of the package; only Service
// has one. What belongs together is written in a transaction that the Service opens: the functions …InTx run in it.
// Which of them lock what, and in which order, is in store_queue.go and store_subjects.go.
//
// This file: the type and the baseline – when a channel was switched on last and up to when that was applied
// (Service.applyBaseline in service.go). The announcements are in store_announcements.go, the subjects of messages in
// store_subjects.go, the queue in store_queue.go with store_team_changes.go, store_circulars.go and store_messages.go,
// the switches of the members in store_preferences.go.

package notifications

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Store encapsulates the SQL queries of the notifications.
type Store struct {
	db *pgxpool.Pool
}

// newStore creates the store on the shared connection pool.
func newStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// ---------- Baseline ----------

// baseline is the row notification_settings: the moment something was switched on last and the moment that was
// applied last, both nil while never set.
type baseline struct {
	EnabledAt *time.Time
	AppliedAt *time.Time
}

// isPending reports whether the baseline is set and not applied yet.
func (current baseline) isPending() bool {
	return current.EnabledAt != nil && !isSameMoment(current.EnabledAt, current.AppliedAt)
}

// isSameMoment reports whether both moments are equal or both are missing.
func isSameMoment(first, second *time.Time) bool {
	if first == nil || second == nil {
		return first == second
	}
	return first.Equal(*second)
}

const selectBaselineSQL = `SELECT enabled_at, baseline_applied_at FROM notification_settings WHERE id = 1`

// loadBaseline reads the baseline without holding it.
func (s *Store) loadBaseline(ctx context.Context) (baseline, error) {
	var current baseline
	err := s.db.QueryRow(ctx, selectBaselineSQL).Scan(&current.EnabledAt, &current.AppliedAt)
	return current, err
}

// lockBaselineInTx reads the baseline and holds it until the end of tx, so two runs never apply the same one twice.
func lockBaselineInTx(ctx context.Context, tx pgx.Tx) (baseline, error) {
	var current baseline
	err := tx.QueryRow(ctx, selectBaselineSQL+` FOR UPDATE`).Scan(&current.EnabledAt, &current.AppliedAt)
	return current, err
}

// saveAppliedBaselineInTx remembers up to which moment the baseline was applied.
func saveAppliedBaselineInTx(ctx context.Context, tx pgx.Tx, enabledAt time.Time) error {
	_, err := tx.Exec(ctx, `UPDATE notification_settings SET baseline_applied_at = $1 WHERE id = 1`, enabledAt)
	return err
}

// saveMovedBaselineInTx sets the baseline to a moment that is applied in the same transaction.
func saveMovedBaselineInTx(ctx context.Context, tx pgx.Tx, enabledAt time.Time) error {
	_, err := tx.Exec(ctx, `UPDATE notification_settings SET enabled_at = $1, baseline_applied_at = $1 WHERE id = 1`, enabledAt)
	return err
}
