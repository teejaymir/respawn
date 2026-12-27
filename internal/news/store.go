// Database access for news.

package news

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/auth"
	"respawn/internal/database"
)

// Store encapsulates all SQL queries for news.
type Store struct {
	db *pgxpool.Pool
}

// NewStore creates a store on the shared connection pool.
func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// postColumns are the columns that pgx reads into Post by name (db tags).
const postColumns = `id, title, body, author_name, author_id, is_pinned, notifies_on_publish, published_at, created_at, updated_at`

// PublishedCondition returns the SQL condition for a post that is public: published, and a scheduled
// one only from its time on (NULL = draft, never public). table is the name or alias of the table news
// in the query – always a constant of the code, never input. The same rule in Go: StatusOf.
func PublishedCondition(table string) string {
	return table + ".published_at <= now()"
}

// ListPublished returns published news (scheduled ones only from their time):
// pinned first, then newest first.
func (s *Store) ListPublished(ctx context.Context, limit, offset int) ([]Post, error) {
	rows, err := s.db.Query(ctx, `
		SELECT `+postColumns+` FROM news
		WHERE `+PublishedCondition("news")+`
		ORDER BY is_pinned DESC, published_at DESC
		LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Post])
}

// Filter for the administration list.
type Filter struct {
	Query  string // searches title and author
	Status string // empty = all, otherwise one of the status values
	Limit  int
	Offset int
}

// List returns all news incl. drafts (latest change first) and the hit count.
func (s *Store) List(ctx context.Context, filter Filter) ([]Post, int, error) {
	rows, err := s.db.Query(ctx, `
		SELECT `+postColumns+`, count(*) OVER () AS total FROM news
		WHERE ($1 = '' OR title ILIKE $1 OR author_name ILIKE $1)
		  AND CASE $2
		        WHEN 'draft'     THEN published_at IS NULL
		        WHEN 'scheduled' THEN published_at > now()
		        WHEN 'published' THEN `+PublishedCondition("news")+`
		        ELSE true
		      END
		ORDER BY updated_at DESC, id DESC
		LIMIT $3 OFFSET $4`, database.SearchPattern(filter.Query), filter.Status, filter.Limit, filter.Offset)
	if err != nil {
		return nil, 0, err
	}
	return database.CollectRowsWithTotal[Post](rows)
}

// Get returns a news post; drafts and scheduled posts only with includeDrafts.
func (s *Store) Get(ctx context.Context, id int64, includeDrafts bool) (Post, error) {
	rows, err := s.db.Query(ctx, `
		SELECT `+postColumns+` FROM news
		WHERE id = $1 AND ($2 OR `+PublishedCondition("news")+`)`, id, includeDrafts)
	if err != nil {
		return Post{}, err
	}
	post, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Post])
	if errors.Is(err, pgx.ErrNoRows) {
		return Post{}, ErrNotFound
	}
	return post, err
}

// CreateInTx creates a news post. published_at depends on the status: immediately = now,
// scheduled = requested time, draft = empty. If the account of the author is being deleted right now,
// the post only keeps the name.
func (s *Store) CreateInTx(ctx context.Context, tx pgx.Tx, input Input, author auth.User) (Post, error) {
	rows, err := tx.Query(ctx, `
		INSERT INTO news (title, body, author_name, author_id, is_pinned, notifies_on_publish, published_at)
		VALUES ($1, $2, $3, (SELECT id FROM users WHERE id = $4 FOR KEY SHARE), $5, $8, CASE $6::text
			WHEN 'published' THEN now()
			WHEN 'scheduled' THEN $7::timestamptz
		END)
		RETURNING `+postColumns,
		input.Title, input.Body, author.Nickname, author.ID, input.IsPinned, input.Status, input.PublishAt, input.NotifiesOnPublish)
	if err != nil {
		return Post{}, err
	}
	return pgx.CollectOneRow(rows, pgx.RowToStructByName[Post])
}

// UpdateInTx saves changes of a post the caller has locked (LockInTx). published_at is set depending on
// the status: draft = NULL, scheduled = requested time, published = previous
// time (if already published) or now.
func (s *Store) UpdateInTx(ctx context.Context, tx pgx.Tx, id int64, input Input) (Post, error) {
	rows, err := tx.Query(ctx, `
		UPDATE news SET
			title        = $2,
			body         = $3,
			is_pinned    = $4,
			notifies_on_publish = $7,
			published_at = CASE $5::text
				WHEN 'scheduled' THEN $6::timestamptz
				WHEN 'published' THEN CASE WHEN `+PublishedCondition("news")+` THEN published_at ELSE now() END
			END,
			updated_at   = now()
		WHERE id = $1
		RETURNING `+postColumns,
		id, input.Title, input.Body, input.IsPinned, input.Status, input.PublishAt, input.NotifiesOnPublish)
	if err != nil {
		return Post{}, err
	}
	return pgx.CollectOneRow(rows, pgx.RowToStructByName[Post])
}

// ListNotifiablePublishedBetween returns the posts with the notification switch on that became
// public after `after` up to and including `until`, oldest first (at most 100). The notification
// core uses it to find posts to announce.
func (s *Store) ListNotifiablePublishedBetween(ctx context.Context, after, until time.Time) ([]Post, error) {
	rows, err := s.db.Query(ctx, `
		SELECT `+postColumns+` FROM news
		WHERE notifies_on_publish AND published_at > $1 AND published_at <= $2
		ORDER BY published_at, id
		LIMIT 100`, after, until)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Post])
}

// DeleteInTx permanently deletes a post the caller has locked (LockForDeletionInTx).
func (s *Store) DeleteInTx(ctx context.Context, tx pgx.Tx, id int64) error {
	_, err := tx.Exec(ctx, `DELETE FROM news WHERE id = $1`, id)
	return err
}
