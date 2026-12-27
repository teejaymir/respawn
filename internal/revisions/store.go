// Database access for versions.

package revisions

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/database"
)

// ErrNotFound: version does not exist.
var ErrNotFound = fmt.Errorf("revision: %w", database.ErrNotFound)

// Store encapsulates all SQL queries for versions.
type Store struct {
	db *pgxpool.Pool
}

// NewStore creates a store on the shared connection pool.
func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// RecordInTx records a new state inside the caller's transaction, after the entry was locked: then both are
// saved or neither. If the change of the entry waits for an account itself (its editor), the version comes
// before it. Nothing happens if the state equals the last version.
//
// userID is the account that saved (0 = unknown). The version waits for that account, so the caller must
// hold nothing that the deletion of an account needs and does not lock itself beforehand
// (internal/userdeletion/locks.go). If the account is gone by then, the version has no author.
func RecordInTx(ctx context.Context, tx pgx.Tx, kind string, entityID int64, snapshot Snapshot, userID int64) error {
	if snapshot.Settings == nil {
		snapshot.Settings = map[string]string{}
	}
	// 1. Process simultaneous saves of the same entry one after another, so that no version number is
	//    assigned twice, even if a caller has not locked the entry
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1), $2::int)`, kind, int32(entityID)); err != nil {
		return err
	}

	// 2. Only a changed state is a new version
	latest, err := latestRevision(ctx, tx, kind, entityID) // ErrNotFound: version 0, the next one is 1
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if err == nil && latest.equals(snapshot) {
		return nil
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO revisions (kind, entity_id, version, title, body, settings, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, (SELECT id FROM users WHERE id = $7 FOR KEY SHARE))`,
		kind, entityID, latest.Version+1, snapshot.Title, snapshot.Body, snapshot.Settings, userID)
	return err
}

// revisionColumns are the columns that pgx reads into Revision by name (db tags).
const revisionColumns = `r.version, r.title, r.body, r.settings, COALESCE(u.nickname, '') AS created_by_name, r.created_at`

// revisionSource joins versions with the name of their author.
const revisionSource = `FROM revisions r LEFT JOIN users u ON u.id = r.created_by`

// collectRevision reads the only row of a query with revisionColumns; no row = ErrNotFound.
func collectRevision(rows pgx.Rows, err error) (Revision, error) {
	if err != nil {
		return Revision{}, err
	}
	revision, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Revision])
	if errors.Is(err, pgx.ErrNoRows) {
		return Revision{}, ErrNotFound
	}
	return revision, err
}

// latestRevision returns the newest version (within a transaction).
func latestRevision(ctx context.Context, tx pgx.Tx, kind string, entityID int64) (Revision, error) {
	return collectRevision(tx.Query(ctx, `SELECT `+revisionColumns+` `+revisionSource+`
		WHERE r.kind = $1 AND r.entity_id = $2 ORDER BY r.version DESC LIMIT 1`, kind, entityID))
}

// ListPage returns one page of the versions of an entry, newest first, and the number of all
// versions. The page has up to limit versions plus the next older one, if there is one: every
// version is shown with its changes compared to the one before it, also the last of the page.
func (s *Store) ListPage(ctx context.Context, kind string, entityID int64, limit, offset int) ([]Revision, int, error) {
	rows, err := s.db.Query(ctx, `SELECT `+revisionColumns+`, count(*) OVER () AS total `+revisionSource+`
		WHERE r.kind = $1 AND r.entity_id = $2 ORDER BY r.version DESC LIMIT $3 OFFSET $4`, kind, entityID, limit+1, offset)
	if err != nil {
		return nil, 0, err
	}
	return database.CollectRowsWithTotal[Revision](rows)
}

// LatestVersion returns the number of the newest version of an entry; 0 without versions.
func (s *Store) LatestVersion(ctx context.Context, kind string, entityID int64) (int, error) {
	var version int
	err := s.db.QueryRow(ctx, `SELECT COALESCE(max(version), 0) FROM revisions WHERE kind = $1 AND entity_id = $2`,
		kind, entityID).Scan(&version)
	return version, err
}

// Get returns a specific version. The cast lets a number from the address that is too large for the
// column find nothing instead of failing.
func (s *Store) Get(ctx context.Context, kind string, entityID, version int64) (Revision, error) {
	return collectRevision(s.db.Query(ctx, `SELECT `+revisionColumns+` `+revisionSource+`
		WHERE r.kind = $1 AND r.entity_id = $2 AND r.version = $3::bigint`, kind, entityID, version))
}

// DeleteAllInTx removes all versions of an entry inside the caller's transaction. Call it before the
// DELETE of the entry: its cascade holds rows that the deletion of an account needs while that one
// already holds versions (LockForUserDeletionInTx). For the same reason the versions are locked
// ascending by ID first.
func DeleteAllInTx(ctx context.Context, tx pgx.Tx, kind string, entityID int64) error {
	if _, err := tx.Exec(ctx, `
		SELECT 1 FROM revisions WHERE kind = $1 AND entity_id = $2
		ORDER BY id
		FOR UPDATE`, kind, entityID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM revisions WHERE kind = $1 AND entity_id = $2`, kind, entityID)
	return err
}
