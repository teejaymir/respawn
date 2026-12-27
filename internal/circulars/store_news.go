// Database access for the news posts circular mails are made from. The SQL stands here, because
// internal/news does not import this package.

package circulars

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"respawn/internal/news"
)

// GetNews returns the news post as it is now, drafts included; ErrNewsNotFound.
func (s *Store) GetNews(ctx context.Context, newsID int64) (SourceNews, error) {
	rows, err := s.db.Query(ctx, `SELECT id, title, published_at FROM news WHERE id = $1`, newsID)
	if err != nil {
		return SourceNews{}, err
	}
	post, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[SourceNews])
	if errors.Is(err, pgx.ErrNoRows) {
		return SourceNews{}, ErrNewsNotFound
	}
	return post, err
}

// lockNewsInTx holds a news post while a circular mail is made from it (FOR SHARE: it can neither be changed
// nor deleted) and returns it with its text; ErrNewsNotFound.
func lockNewsInTx(ctx context.Context, tx pgx.Tx, newsID int64) (post SourceNews, body string, err error) {
	err = tx.QueryRow(ctx, `SELECT id, title, body, published_at FROM news WHERE id = $1 FOR SHARE`, newsID).
		Scan(&post.ID, &post.Title, &body, &post.PublishedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return SourceNews{}, "", ErrNewsNotFound
	}
	return post, body, err
}

// IsNewsPublic reports whether a news post exists and is public.
func (s *Store) IsNewsPublic(ctx context.Context, newsID int64) (bool, error) {
	var isPublic bool
	err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM news WHERE id = $1 AND `+news.PublishedCondition("news")+`)`, newsID).Scan(&isPublic)
	return isPublic, err
}
