// Row locks on articles: what saving, sorting and deleting take first, and what a deletion in another area
// takes before its own rows. Whoever holds an article may then wait for its versions, for an account and for
// images, in this order.

package articles

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// LockInTx locks an article for a change and returns it as it is now. loadedAt is updated_at of the article
// as the caller loaded it: ErrChanged if somebody has saved it since then. Of two simultaneous saves the
// second one waits here and then gets ErrChanged. ErrNotFound if the article does not exist (anymore).
func (s *Store) LockInTx(ctx context.Context, tx pgx.Tx, articleID int64, loadedAt time.Time) (Article, error) {
	article, err := scanArticle(tx.QueryRow(ctx, `SELECT `+articleColumns+` `+articleSource+` WHERE a.id = $1 FOR NO KEY UPDATE OF a`, articleID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Article{}, ErrNotFound
	}
	if err != nil {
		return Article{}, err
	}
	if !article.UpdatedAt.Equal(loadedAt) {
		return Article{}, ErrChanged
	}
	return article, nil
}

// LockForDeletionInTx locks an article that is about to be deleted; ErrNotFound if it does not exist
// (anymore).
func (s *Store) LockForDeletionInTx(ctx context.Context, tx pgx.Tx, articleID int64) error {
	result, err := tx.Exec(ctx, `SELECT 1 FROM articles WHERE id = $1 FOR UPDATE`, articleID)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// LockAllInTx locks all articles (ascending by ID) and returns their IDs in their current order. Sorting
// writes them in the order of its list, so two people sorting at the same time could otherwise wait for
// each other. The order is read in a statement of its own: the locking one still shows the positions from
// before it had to wait.
func (s *Store) LockAllInTx(ctx context.Context, tx pgx.Tx) ([]int64, error) {
	if _, err := tx.Exec(ctx, `SELECT 1 FROM articles ORDER BY id FOR UPDATE`); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT id FROM articles ORDER BY position, id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// LockForUserDeletionInTx locks all articles (ascending by ID) before an account is deleted: saving an article
// holds it while it waits for the account that does it, and sorting holds all of them. The deletion clears the
// editor in the order the rows are stored, which may be any.
//
// All and not only those the account edited last: until the deletion holds the account, it may save one more.
// Sorting could hold that one already and wait for the others, and the deletion would have to start again. There are
// only a few articles.
func LockForUserDeletionInTx(ctx context.Context, tx pgx.Tx, _ int64) error {
	_, err := tx.Exec(ctx, `SELECT 1 FROM articles ORDER BY id FOR NO KEY UPDATE`)
	return err
}
