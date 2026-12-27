// Row locks on news: what saving and deleting a post take first, and what a deletion in another area
// takes before its own rows. Whoever holds a post may then wait for its versions, for the circular mails
// made from it, for an account and for images, in this order.

package news

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// LockInTx locks a post for a change and returns it as it is now. loadedAt is updated_at of the post as
// the caller loaded it: ErrChanged if somebody has saved it since then. Of two simultaneous saves the
// second one waits here and then gets ErrChanged. ErrNotFound if the post does not exist (anymore).
func (s *Store) LockInTx(ctx context.Context, tx pgx.Tx, postID int64, loadedAt time.Time) (Post, error) {
	rows, err := tx.Query(ctx, `SELECT `+postColumns+` FROM news WHERE id = $1 FOR NO KEY UPDATE`, postID)
	if err != nil {
		return Post{}, err
	}
	post, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Post])
	if errors.Is(err, pgx.ErrNoRows) {
		return Post{}, ErrNotFound
	}
	if err != nil {
		return Post{}, err
	}
	if !post.UpdatedAt.Equal(loadedAt) {
		return Post{}, ErrChanged
	}
	return post, nil
}

// LockForDeletionInTx locks a post that is about to be deleted; ErrNotFound if it does not exist
// (anymore).
func (s *Store) LockForDeletionInTx(ctx context.Context, tx pgx.Tx, postID int64) error {
	result, err := tx.Exec(ctx, `SELECT 1 FROM news WHERE id = $1 FOR UPDATE`, postID)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// lockCircularsInTx locks all circular mails made from a post (ascending by ID) before the DELETE of the
// post clears their reference to it. The DELETE alone would take them as they are stored, while the
// deletion of an account takes the same ones by ID (circulars.DetachForUserDeletionInTx) – each would hold
// one the other needs. No circular mail can be added meanwhile: making one needs the locked post.
// The SQL stands here, because circulars imports this package and not the other way round.
func lockCircularsInTx(ctx context.Context, tx pgx.Tx, postID int64) error {
	_, err := tx.Exec(ctx, `SELECT 1 FROM circular_mails WHERE source_news_id = $1 ORDER BY id FOR NO KEY UPDATE`, postID)
	return err
}

// LockForUserDeletionInTx locks all news posts (ascending by ID) an account wrote, before the account
// is deleted: saving a post and making a circular mail from it (circulars.CreateFromNews) hold the post
// while they wait for the account that does it, and the deletion clears the author. FOR NO KEY UPDATE is
// what clearing the author needs; a stronger lock would also wait for the announcements
// (internal/notifications), which keep several posts from being deleted without a fixed order.
func LockForUserDeletionInTx(ctx context.Context, tx pgx.Tx, userID int64) error {
	_, err := tx.Exec(ctx, `SELECT 1 FROM news WHERE author_id = $1 ORDER BY id FOR NO KEY UPDATE`, userID)
	return err
}
