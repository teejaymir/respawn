// Database access for articles.

package articles

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/database"
	"respawn/internal/textcheck"
)

// Store encapsulates all SQL queries for articles.
type Store struct {
	db *pgxpool.Pool
}

// NewStore creates a store on the shared connection pool.
func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// articleColumns are the columns that scanArticle expects (mind the order!).
const articleColumns = `a.id, a.slug, a.title, a.body, a.is_published, a.placement,
	COALESCE(u.nickname, ''), a.created_at, a.updated_at`

// articleSource joins articles with the name of the last edit.
const articleSource = `FROM articles a LEFT JOIN users u ON u.id = a.updated_by`

// scanArticle reads a row with articleColumns.
func scanArticle(row pgx.Row) (Article, error) {
	var article Article
	err := row.Scan(&article.ID, &article.Slug, &article.Title, &article.Body, &article.IsPublished,
		&article.Placement, &article.UpdatedByName, &article.CreatedAt, &article.UpdatedAt)
	return article, err
}

// List returns all articles in the order set by the orga (for administration).
func (s *Store) List(ctx context.Context) ([]Article, error) {
	return s.queryArticles(ctx, `SELECT `+articleColumns+` `+articleSource+` ORDER BY a.position, a.id`)
}

// maxPublishedCount limits what /info and the menu load – far more articles than any site has.
const maxPublishedCount = 500

// ListPublished returns the published articles in the order set by the orga, at most maxPublishedCount
// (for /info and the links in footer and menu).
func (s *Store) ListPublished(ctx context.Context) ([]Article, error) {
	return s.queryArticles(ctx, `SELECT `+articleColumns+` `+articleSource+` WHERE a.is_published
		ORDER BY a.position, a.id LIMIT $1`, maxPublishedCount)
}

// queryArticles runs a query with articleColumns and reads all rows.
func (s *Store) queryArticles(ctx context.Context, query string, args ...any) ([]Article, error) {
	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var articles []Article
	for rows.Next() {
		article, err := scanArticle(rows)
		if err != nil {
			return nil, err
		}
		articles = append(articles, article)
	}
	return articles, rows.Err()
}

// GetBySlug loads an article via its slug; drafts only with includeDrafts. The slug comes straight from the
// address: one PostgreSQL would refuse belongs to no article.
func (s *Store) GetBySlug(ctx context.Context, slug string, includeDrafts bool) (Article, error) {
	if !textcheck.IsStorable(slug) {
		return Article{}, ErrNotFound
	}
	article, err := scanArticle(s.db.QueryRow(ctx, `SELECT `+articleColumns+` `+articleSource+`
		WHERE a.slug = $1 AND ($2 OR a.is_published)`, slug, includeDrafts))
	if errors.Is(err, pgx.ErrNoRows) {
		return Article{}, ErrNotFound
	}
	return article, err
}

// Get loads an article via its ID (incl. drafts, for administration).
func (s *Store) Get(ctx context.Context, id int64) (Article, error) {
	article, err := scanArticle(s.db.QueryRow(ctx, `SELECT `+articleColumns+` `+articleSource+` WHERE a.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Article{}, ErrNotFound
	}
	return article, err
}

// CreateInTx creates an article at the end of the order. If the account of the editor is being deleted
// right now, the article has no editor. ErrSlugTaken if another article uses the slug.
func (s *Store) CreateInTx(ctx context.Context, tx pgx.Tx, input Input, userID int64) (Article, error) {
	var id int64
	// Two articles created at the same moment may get the same position; the
	// id breaks the tie in every ORDER BY, and the next reorder separates them.
	err := tx.QueryRow(ctx, `
		INSERT INTO articles (slug, title, body, is_published, placement, updated_by, position)
		VALUES ($1, $2, $3, $4, $5, (SELECT id FROM users WHERE id = $6 FOR KEY SHARE),
		        (SELECT COALESCE(MAX(position), 0) + 1 FROM articles))
		RETURNING id`,
		input.Slug, input.Title, input.Body, input.IsPublished, input.Placement, userID).Scan(&id)
	if err != nil {
		return Article{}, mapSlugViolation(err)
	}
	return getInTx(ctx, tx, id)
}

// UpdateInTx saves an article the caller has locked (LockInTx) and returns it as saved; the "Zuletzt
// aktualisiert" timestamp is set to now. The editor and ErrSlugTaken are as in CreateInTx.
func (s *Store) UpdateInTx(ctx context.Context, tx pgx.Tx, id int64, input Input, userID int64) (Article, error) {
	_, err := tx.Exec(ctx, `
		UPDATE articles SET slug = $2, title = $3, body = $4, is_published = $5, placement = $6,
		       updated_by = (SELECT id FROM users WHERE id = $7 FOR KEY SHARE), updated_at = now()
		WHERE id = $1`,
		id, input.Slug, input.Title, input.Body, input.IsPublished, input.Placement, userID)
	if err != nil {
		return Article{}, mapSlugViolation(err)
	}
	return getInTx(ctx, tx, id)
}

// getInTx reads an article the transaction has just written, with the name of its editor.
func getInTx(ctx context.Context, tx pgx.Tx, id int64) (Article, error) {
	return scanArticle(tx.QueryRow(ctx, `SELECT `+articleColumns+` `+articleSource+` WHERE a.id = $1`, id))
}

// DeleteInTx permanently deletes an article the caller has locked (LockForDeletionInTx).
func (s *Store) DeleteInTx(ctx context.Context, tx pgx.Tx, id int64) error {
	_, err := tx.Exec(ctx, `DELETE FROM articles WHERE id = $1`, id)
	return err
}

// SaveOrderInTx puts the named articles first, in this sequence, and all others behind them in their
// previous order; unknown IDs are ignored. The caller has locked all articles (LockAllInTx).
func (s *Store) SaveOrderInTx(ctx context.Context, tx pgx.Tx, articleIDs []int64) error {
	// 1. Put named articles at their position in the list (from 1)
	if _, err := tx.Exec(ctx, `
		UPDATE articles a SET position = requested.ordinality
		FROM unnest($1::bigint[]) WITH ORDINALITY AS requested(article_id, ordinality)
		WHERE a.id = requested.article_id`, articleIDs); err != nil {
		return err
	}
	// 2. Line up remaining articles behind them
	_, err := tx.Exec(ctx, `
		UPDATE articles a SET position = $2 + remaining.new_position
		FROM (SELECT id, row_number() OVER (ORDER BY position, id) AS new_position
		      FROM articles WHERE NOT (id = ANY($1::bigint[]))) remaining
		WHERE a.id = remaining.id`, articleIDs, len(articleIDs))
	return err
}

// mapSlugViolation translates a duplicate slug (UNIQUE index
// articles_slug_key from migration 0006_articles) into ErrSlugTaken.
func mapSlugViolation(err error) error {
	if database.IsUniqueViolation(err, "articles_slug_key") {
		return ErrSlugTaken
	}
	return err
}
