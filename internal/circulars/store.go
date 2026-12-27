// Database access for circular mails.

package circulars

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/auth"
	"respawn/internal/database"
)

// Store encapsulates all SQL queries of the package.
type Store struct {
	db *pgxpool.Pool
}

// NewStore creates a store on the shared connection pool.
func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// circularColumns are the columns that pgx reads into CircularMail by name (db tags).
// due_at is the fixed time or, for a mail planned with its news, the time of the news.
const circularColumns = `id, subject, body, status, edit_count, scheduled_at, is_scheduled_with_news,
	CASE WHEN is_scheduled_with_news
	     THEN (SELECT published_at FROM news WHERE news.id = circular_mails.source_news_id)
	     ELSE scheduled_at END AS due_at,
	source_news_id, author_name, sender_user_id, sender_name, created_at, updated_at, sent_at`

// ---------- Reading ----------

// Filter for the list of circular mails.
type Filter struct {
	Query  string // searches the subject
	Status string // empty = all, otherwise one of the status values
	Limit  int
	Offset int
}

// List returns circular mails (latest change first) and the hit count.
func (s *Store) List(ctx context.Context, filter Filter) ([]CircularMail, int, error) {
	rows, err := s.db.Query(ctx, `
		SELECT `+circularColumns+`, count(*) OVER () AS total FROM circular_mails
		WHERE ($1 = '' OR subject ILIKE $1)
		  AND ($2 = '' OR status = $2)
		ORDER BY COALESCE(sent_at, updated_at) DESC, id DESC
		LIMIT $3 OFFSET $4`, database.SearchPattern(filter.Query), filter.Status, filter.Limit, filter.Offset)
	if err != nil {
		return nil, 0, err
	}
	return database.CollectRowsWithTotal[CircularMail](rows)
}

// Get returns one circular mail or ErrNotFound.
func (s *Store) Get(ctx context.Context, circularID int64) (CircularMail, error) {
	rows, err := s.db.Query(ctx, `SELECT `+circularColumns+` FROM circular_mails WHERE id = $1`, circularID)
	if err != nil {
		return CircularMail{}, err
	}
	circular, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[CircularMail])
	if errors.Is(err, pgx.ErrNoRows) {
		return CircularMail{}, ErrNotFound
	}
	return circular, err
}

// ---------- Writing drafts ----------

// CreateInTx creates a draft written by author; sourceNewsID is the news post it is made from (nil = none).
// If the account of the author is deleted at the same moment, the draft keeps only the name.
func (s *Store) CreateInTx(ctx context.Context, tx pgx.Tx, input Input, author auth.User, sourceNewsID *int64) (CircularMail, error) {
	rows, err := tx.Query(ctx, `
		INSERT INTO circular_mails (subject, body, source_news_id, author_user_id, author_name)
		VALUES ($1, $2, $3, (SELECT id FROM users WHERE id = $4 FOR KEY SHARE), $5)
		RETURNING `+circularColumns,
		input.Subject, input.Body, sourceNewsID, author.ID, author.Nickname)
	if err != nil {
		return CircularMail{}, err
	}
	return pgx.CollectOneRow(rows, pgx.RowToStructByName[CircularMail])
}

// UpdateInTx saves the text of a draft the caller has locked (lockDraftInTx).
func (s *Store) UpdateInTx(ctx context.Context, tx pgx.Tx, circularID int64, input Input) (CircularMail, error) {
	rows, err := tx.Query(ctx, `
		UPDATE circular_mails SET subject = $2, body = $3, edit_count = edit_count + 1, updated_at = now()
		WHERE id = $1
		RETURNING `+circularColumns, circularID, input.Subject, input.Body)
	if err != nil {
		return CircularMail{}, err
	}
	return pgx.CollectOneRow(rows, pgx.RowToStructByName[CircularMail])
}

// DeleteInTx permanently deletes a draft the caller has locked (lockDraftInTx).
func (s *Store) DeleteInTx(ctx context.Context, tx pgx.Tx, circularID int64) error {
	_, err := tx.Exec(ctx, `DELETE FROM circular_mails WHERE id = $1`, circularID)
	return err
}
