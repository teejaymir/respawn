// Row locks of the gallery: always the album first, then its images (ascending by ID).

package gallery

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Modes of lockAlbumInTx.
const (
	// albumLockForOrder suffices if only the rows of the images change: it keeps the album from being
	// deleted, while others may still change it or add images.
	albumLockForOrder = "FOR KEY SHARE"
	// albumLockForChange is for a transaction that changes which images belong to the album, or the album
	// itself: these run one after another and never hold images the other one needs.
	albumLockForChange = "FOR NO KEY UPDATE"
)

// lockAlbumInTx locks the album (mode: albumLockForOrder or albumLockForChange); ErrNotFound if it does not
// exist (anymore). Whoever changes the images of an album calls it first: deleting an album holds it while
// the cascade removes the images, so the opposite order could make both wait for each other. A single
// statement that changes only the row of one image (SetCaption) does not need it.
func lockAlbumInTx(ctx context.Context, tx pgx.Tx, albumID int64, mode string) error {
	return requireRow(tx.Exec(ctx, `SELECT 1 FROM gallery_albums WHERE id = $1 `+mode, albumID))
}

// LockForUpdateInTx locks an album whose form is saved and reports whether it is published. loadedAt is
// updated_at of the album as the caller loaded it: ErrChanged if somebody has saved it since then. Of two
// simultaneous saves the second one waits here and then gets ErrChanged. ErrNotFound as in lockAlbumInTx.
func (s *Store) LockForUpdateInTx(ctx context.Context, tx pgx.Tx, albumID int64, loadedAt time.Time) (isPublished bool, err error) {
	var updatedAt time.Time
	err = tx.QueryRow(ctx, `SELECT is_published, updated_at FROM gallery_albums WHERE id = $1 `+albumLockForChange, albumID).Scan(&isPublished, &updatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrNotFound
	}
	if err != nil {
		return false, err
	}
	if !updatedAt.Equal(loadedAt) {
		return false, ErrChanged
	}
	return isPublished, nil
}

// LockItemsInTx locks an album for sorting together with all its images and returns their IDs in the current
// order. Sorting writes them in the order of its list, so two people sorting at the same time could
// otherwise wait for each other. The order is read in a statement of its own: the locking one still shows
// the positions from before it had to wait.
func (s *Store) LockItemsInTx(ctx context.Context, tx pgx.Tx, albumID int64) ([]string, error) {
	if err := lockAlbumInTx(ctx, tx, albumID, albumLockForOrder); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM gallery_items WHERE album_id = $1 ORDER BY media_id FOR UPDATE`, albumID); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, listMediaIDs, albumID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
