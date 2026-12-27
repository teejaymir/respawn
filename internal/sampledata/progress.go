// Marker for the creation of the sample data: makes an aborted creation visible instead of
// leaving a half-filled system behind silently.

package sampledata

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// creationInProgressKey is the row in site_settings that exists while Create is running. The
// stores used by Create each work on the pool, so the steps cannot share one transaction;
// instead the marker is set before the first step and removed after the last one. If it is
// still there at the next start, a step failed in between.
const creationInProgressKey = "sampledata.creation_started_at"

// ErrIncomplete reports that an earlier start aborted while creating the sample data: some
// accounts or events exist, others do not, and Create cannot tell which. The dev system has
// to be set up anew.
var ErrIncomplete = errors.New("sample data incomplete: an earlier start aborted while creating them – run make dev-reset")

// isCreationIncomplete reports whether the marker of an unfinished creation exists.
func isCreationIncomplete(ctx context.Context, db *pgxpool.Pool) (bool, error) {
	var exists bool
	err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM site_settings WHERE key = $1)`, creationInProgressKey).Scan(&exists)
	return exists, err
}

// markCreationStarted sets the marker (the value is the start time, for a look with psql).
func markCreationStarted(ctx context.Context, db *pgxpool.Pool) error {
	_, err := db.Exec(ctx, `
		INSERT INTO site_settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`,
		creationInProgressKey, time.Now().UTC().Format(time.RFC3339))
	return err
}

// markCreationFinished removes the marker after the last step.
func markCreationFinished(ctx context.Context, db *pgxpool.Pool) error {
	_, err := db.Exec(ctx, `DELETE FROM site_settings WHERE key = $1`, creationInProgressKey)
	return err
}
