// Database access for the gallery: albums and the assignment of images.

package gallery

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/database"
)

var (
	// ErrNotFound: album or image in the album does not exist (or is invisible to the caller).
	ErrNotFound = fmt.Errorf("gallery: %w", database.ErrNotFound)
	// ErrChanged: album was saved by somebody else after it was loaded.
	ErrChanged = fmt.Errorf("gallery album: %w", database.ErrChanged)
)

// Store encapsulates all SQL queries of the gallery.
type Store struct {
	db *pgxpool.Pool
}

// NewStore creates a store on the shared connection pool.
func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// ---------- Albums ----------

// albumColumns returns, besides the album fields, the displayed cover image
// (set or first image) and the number of images (order as in scanAlbum).
const albumColumns = `a.id, a.title, a.description, a.event_date, a.is_published,
	COALESCE(a.cover_media_id::text,
	         (SELECT gi.media_id::text FROM gallery_items gi
	          WHERE gi.album_id = a.id ORDER BY gi.position, gi.media_id LIMIT 1), ''),
	(SELECT count(*) FROM gallery_items gi WHERE gi.album_id = a.id),
	a.created_at, a.updated_at`

// scanAlbum reads a row with albumColumns.
func scanAlbum(row pgx.Row) (Album, error) {
	var album Album
	err := row.Scan(&album.ID, &album.Title, &album.Description, &album.EventDate, &album.IsPublished,
		&album.CoverMediaID, &album.ImageCount, &album.CreatedAt, &album.UpdatedAt)
	return album, err
}

// albumOrder: latest event first, albums without a date at the end.
const albumOrder = ` ORDER BY a.event_date DESC NULLS LAST, a.created_at DESC`

// ListAlbums returns all albums.
func (s *Store) ListAlbums(ctx context.Context) ([]Album, error) {
	return s.queryAlbums(ctx, `SELECT `+albumColumns+` FROM gallery_albums a`+albumOrder)
}

// maxOverviewCount limits the public overview – far more albums than any site has.
const maxOverviewCount = 500

// ListOverview returns the published albums with at least one image, at most maxOverviewCount; drafts and
// empty albums only with includeAll.
func (s *Store) ListOverview(ctx context.Context, includeAll bool) ([]Album, error) {
	return s.queryAlbums(ctx, `SELECT `+albumColumns+` FROM gallery_albums a
		WHERE $1 OR (a.is_published AND EXISTS (SELECT 1 FROM gallery_items gi WHERE gi.album_id = a.id))`+albumOrder+`
		LIMIT $2`, includeAll, maxOverviewCount)
}

// queryAlbums runs a query with albumColumns and reads all rows.
func (s *Store) queryAlbums(ctx context.Context, query string, args ...any) ([]Album, error) {
	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Album, error) { return scanAlbum(row) })
}

// GetAlbum loads an album; drafts only with includeDrafts.
func (s *Store) GetAlbum(ctx context.Context, id int64, includeDrafts bool) (Album, error) {
	album, err := scanAlbum(s.db.QueryRow(ctx, `
		SELECT `+albumColumns+` FROM gallery_albums a
		WHERE a.id = $1 AND ($2 OR a.is_published)`, id, includeDrafts))
	if errors.Is(err, pgx.ErrNoRows) {
		return Album{}, ErrNotFound
	}
	return album, err
}

// CreateAlbum creates an album and returns its ID. If the account that creates it is being deleted right
// now, the album has no creator.
func (s *Store) CreateAlbum(ctx context.Context, input AlbumInput, createdBy int64) (int64, error) {
	eventDate, err := input.parseEventDate()
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.db.QueryRow(ctx, `
		INSERT INTO gallery_albums (title, description, event_date, is_published, created_by)
		VALUES ($1, $2, $3, $4, (SELECT id FROM users WHERE id = $5 FOR KEY SHARE)) RETURNING id`,
		input.Title, input.Description, eventDate, input.IsPublished, createdBy).Scan(&id)
	return id, err
}

// UpdateAlbumInTx saves title, description, date and status of an album the caller has locked
// (LockForUpdateInTx) and returns it as saved. Only this changes updated_at, the state of the album form.
func (s *Store) UpdateAlbumInTx(ctx context.Context, tx pgx.Tx, id int64, input AlbumInput) (Album, error) {
	eventDate, err := input.parseEventDate()
	if err != nil {
		return Album{}, err
	}
	return scanAlbum(tx.QueryRow(ctx, `
		UPDATE gallery_albums a SET title = $2, description = $3, event_date = $4,
		       is_published = $5, updated_at = now()
		WHERE a.id = $1
		RETURNING `+albumColumns, id, input.Title, input.Description, eventDate, input.IsPublished))
}

// DeleteAlbumInTx deletes an album including its assignments; ErrNotFound if it does not exist (anymore).
func (s *Store) DeleteAlbumInTx(ctx context.Context, tx pgx.Tx, id int64) error {
	return requireRow(tx.Exec(ctx, `DELETE FROM gallery_albums WHERE id = $1`, id))
}

// GetUsageInTx returns what the media library records about an album: its title and its images in their
// order, as the transaction sees them.
func (s *Store) GetUsageInTx(ctx context.Context, tx pgx.Tx, albumID int64) (title string, mediaIDs []string, err error) {
	err = tx.QueryRow(ctx, `
		SELECT a.title, ARRAY(SELECT gi.media_id::text FROM gallery_items gi WHERE gi.album_id = a.id ORDER BY gi.position, gi.media_id)
		FROM gallery_albums a WHERE a.id = $1`, albumID).Scan(&title, &mediaIDs)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, ErrNotFound
	}
	return title, mediaIDs, err
}

// requireRow turns the result of a statement that has to find a row into an error: ErrNotFound without one.
func requireRow(result pgconn.CommandTag, err error) error {
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------- Images in the album ----------

// ListItems returns the images of an album in their order.
func (s *Store) ListItems(ctx context.Context, albumID int64) ([]Item, error) {
	rows, err := s.db.Query(ctx, `
		SELECT gi.media_id::text, m.filename, m.width, m.height, gi.position, gi.caption
		FROM gallery_items gi JOIN media m ON m.id = gi.media_id
		WHERE gi.album_id = $1
		ORDER BY gi.position, gi.media_id`, albumID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Item])
}

// listMediaIDs selects the IDs of all images of an album in their order.
const listMediaIDs = `SELECT media_id::text FROM gallery_items WHERE album_id = $1 ORDER BY position, media_id`

// ListMediaIDs returns the IDs of all images of an album in their order.
func (s *Store) ListMediaIDs(ctx context.Context, albumID int64) ([]string, error) {
	rows, err := s.db.Query(ctx, listMediaIDs, albumID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// AddItemsInTx appends images to the end of an album the caller has locked and returns how many were added.
// Images already contained and unknown ones are skipped. mediaIDs are valid IDs.
func (s *Store) AddItemsInTx(ctx context.Context, tx pgx.Tx, albumID int64, mediaIDs []string) (int, error) {
	// 1. Hold the images, ascending by ID. One that is deleted right now is gone in the next statement
	//    instead of failing at the foreign key
	if _, err := tx.Exec(ctx, `SELECT 1 FROM media WHERE id = ANY($1::text[]::uuid[]) ORDER BY id FOR KEY SHARE`, mediaIDs); err != nil {
		return 0, err
	}
	// 2. Append them in the order of the list
	result, err := tx.Exec(ctx, `
		INSERT INTO gallery_items (album_id, media_id, position)
		SELECT $1, m.id,
		       (SELECT COALESCE(max(position), 0) FROM gallery_items WHERE album_id = $1) + added.ordinality
		FROM unnest($2::text[]) WITH ORDINALITY AS added(media_id, ordinality)
		JOIN media m ON m.id = added.media_id::uuid
		ON CONFLICT (album_id, media_id) DO NOTHING`, albumID, mediaIDs)
	return int(result.RowsAffected()), err
}

// RemoveItemInTx removes an image from an album the caller has locked, also as its cover image; ErrNotFound
// if it is not in the album.
func (s *Store) RemoveItemInTx(ctx context.Context, tx pgx.Tx, albumID int64, mediaID string) error {
	if err := requireRow(tx.Exec(ctx, `
		DELETE FROM gallery_items WHERE album_id = $1 AND media_id = $2::uuid`, albumID, mediaID)); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
		UPDATE gallery_albums SET cover_media_id = NULL WHERE id = $1 AND cover_media_id = $2::uuid`, albumID, mediaID)
	return err
}

// SetCoverInTx makes an image the cover image of an album the caller has locked; ErrNotFound if it is not in
// the album.
func (s *Store) SetCoverInTx(ctx context.Context, tx pgx.Tx, albumID int64, mediaID string) error {
	return requireRow(tx.Exec(ctx, `
		UPDATE gallery_albums SET cover_media_id = $2::uuid
		WHERE id = $1 AND EXISTS (
			SELECT 1 FROM gallery_items WHERE album_id = $1 AND media_id = $2::uuid)`, albumID, mediaID))
}

// SetCaption saves the caption of an image; ErrNotFound if it is not in the album.
func (s *Store) SetCaption(ctx context.Context, albumID int64, mediaID, caption string) error {
	return requireRow(s.db.Exec(ctx, `
		UPDATE gallery_items SET caption = $3 WHERE album_id = $1 AND media_id = $2::uuid`,
		albumID, mediaID, caption))
}

// SaveOrderInTx puts the named images first, in this sequence, and all others of the album behind them in
// their previous order. The caller has locked the images (LockItemsInTx).
func (s *Store) SaveOrderInTx(ctx context.Context, tx pgx.Tx, albumID int64, mediaIDs []string) error {
	// 1. Put named images at their position in the list (from 1)
	if _, err := tx.Exec(ctx, `
		UPDATE gallery_items gi SET position = requested.ordinality
		FROM unnest($2::text[]) WITH ORDINALITY AS requested(media_id, ordinality)
		WHERE gi.album_id = $1 AND gi.media_id = requested.media_id::uuid`, albumID, mediaIDs); err != nil {
		return err
	}
	// 2. Line up remaining images behind them
	_, err := tx.Exec(ctx, `
		UPDATE gallery_items gi SET position = $3 + remaining.new_position
		FROM (SELECT media_id, row_number() OVER (ORDER BY position, media_id) AS new_position
		      FROM gallery_items
		      WHERE album_id = $1 AND NOT (media_id::text = ANY($2::text[]))) remaining
		WHERE gi.album_id = $1 AND gi.media_id = remaining.media_id`, albumID, mediaIDs, len(mediaIDs))
	return err
}
