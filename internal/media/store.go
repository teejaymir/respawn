// Database access: details, tags and usages of the images (the files themselves: files.go).

package media

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/database"
	"respawn/internal/textcheck"
)

// Store encapsulates all SQL queries of the package.
type Store struct {
	db *pgxpool.Pool
}

// NewStore creates a store on the shared connection pool.
func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// Create stores the details of an image already placed in the file system,
// together with manual (permanent) tags in one transaction – a favicon without
// its tag "favicon" would never appear in the favicon picker.
// kind is KindImage or KindFavicon.
func (s *Store) Create(ctx context.Context, id, filename, kind string, image processedImage, uploadedBy int64, manualTags ...string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO media (id, kind, filename, content_type, size, width, height,
			                   web_content_type, web_size, thumbnail_content_type, thumbnail_size, sha256, uploaded_by)
			VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
			id, kind, filename, image.Original.ContentType, len(image.Original.Data), image.Original.Width, image.Original.Height,
			image.Web.ContentType, len(image.Web.Data), image.Thumbnail.ContentType, len(image.Thumbnail.Data), image.SHA256, uploadedBy)
		if err != nil || len(manualTags) == 0 {
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO media_tags (media_id, tag)
			SELECT $1::uuid, unnest($2::text[])
			ON CONFLICT (media_id, tag) DO NOTHING`, id, manualTags)
		return err
	})
}

// GetFileInfo returns the details needed to deliver the files.
func (s *Store) GetFileInfo(ctx context.Context, id string) (FileInfo, error) {
	if !IsID(id) {
		return FileInfo{}, ErrNotFound
	}
	info := FileInfo{ID: id}
	err := s.db.QueryRow(ctx, `
		SELECT kind, filename, content_type, web_content_type, thumbnail_content_type FROM media
		WHERE id = $1::uuid`, id).
		Scan(&info.Kind, &info.Filename, &info.OriginalContentType, &info.WebContentType, &info.ThumbnailContentType)
	if errors.Is(err, pgx.ErrNoRows) {
		return FileInfo{}, ErrNotFound
	}
	return info, err
}

// ---------- Media library ----------

// itemColumns are the columns that scanItem expects (mind the order!).
const itemColumns = `m.id::text, m.kind, m.filename, m.content_type, m.size, m.width, m.height,
	m.web_content_type, m.web_size, m.thumbnail_content_type, m.thumbnail_size, m.created_at, COALESCE(u.nickname, '')`

// scanItem reads a row into an Item; extraColumns takes additional columns at the end.
func scanItem(row pgx.Row, extraColumns ...any) (Item, error) {
	var item Item
	destinations := append([]any{&item.ID, &item.Kind, &item.Filename, &item.ContentType, &item.Size, &item.Width, &item.Height,
		&item.WebContentType, &item.WebSize, &item.ThumbnailContentType, &item.ThumbnailSize, &item.CreatedAt, &item.UploadedByName},
		extraColumns...)
	err := row.Scan(destinations...)
	return item, err
}

// Filter controls search, tag filter, "only unused" and paged display of the media library.
type Filter struct {
	Query      string
	Tag        string
	OnlyUnused bool
	Limit      int
	Offset     int
}

// List returns a page of the media library (newest first) with tags and the hit count.
func (s *Store) List(ctx context.Context, filter Filter) ([]Item, int, error) {
	rows, err := s.db.Query(ctx, `
		SELECT `+itemColumns+`, count(*) OVER ()
		FROM media m LEFT JOIN users u ON u.id = m.uploaded_by
		WHERE ($1 = '' OR m.filename ILIKE $1)
		  AND ($2 = '' OR EXISTS (SELECT 1 FROM media_tags t WHERE t.media_id = m.id AND t.tag = $2))
		  AND (NOT $3 OR NOT EXISTS (SELECT 1 FROM media_usages used WHERE used.media_id = m.id))
		ORDER BY m.created_at DESC, m.id
		LIMIT $4 OFFSET $5`,
		database.SearchPattern(filter.Query), textcheck.MakeStorable(filter.Tag), filter.OnlyUnused, filter.Limit, filter.Offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var (
		items []Item
		total int
	)
	for rows.Next() {
		item, err := scanItem(rows, &total)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return items, total, s.attachTags(ctx, items)
}

// GetItem loads an image with tags; ErrNotFound if it does not exist (anymore).
func (s *Store) GetItem(ctx context.Context, id string) (Item, error) {
	if !IsID(id) {
		return Item{}, ErrNotFound
	}
	item, err := scanItem(s.db.QueryRow(ctx, `
		SELECT `+itemColumns+`
		FROM media m LEFT JOIN users u ON u.id = m.uploaded_by
		WHERE m.id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Item{}, ErrNotFound
	}
	if err != nil {
		return Item{}, err
	}
	items := []Item{item}
	if err := s.attachTags(ctx, items); err != nil {
		return Item{}, err
	}
	return items[0], nil
}

// indexItems returns the IDs of images and the position of each one in items.
func indexItems(items []Item) (itemIDs []string, indexByID map[string]int) {
	itemIDs = make([]string, len(items))
	indexByID = make(map[string]int, len(items))
	for index, item := range items {
		itemIDs[index] = item.ID
		indexByID[item.ID] = index
	}
	return itemIDs, indexByID
}

// attachTags loads the tags of images – one query for all of them instead of one per image.
func (s *Store) attachTags(ctx context.Context, items []Item) error {
	if len(items) == 0 {
		return nil
	}
	itemIDs, indexByID := indexItems(items)
	rows, err := s.db.Query(ctx, `
		SELECT media_id::text, tag, is_auto FROM media_tags
		WHERE media_id = ANY($1::text[]::uuid[])
		ORDER BY is_auto DESC, tag`, itemIDs)
	if err != nil {
		return err
	}
	var (
		mediaID string
		tag     Tag
	)
	_, err = pgx.ForEachRow(rows, []any{&mediaID, &tag.Name, &tag.IsAuto}, func() error {
		items[indexByID[mediaID]].Tags = append(items[indexByID[mediaID]].Tags, tag)
		return nil
	})
	return err
}

// AttachUsages loads the usages of images – one query for all of them, like attachTags.
func (s *Store) AttachUsages(ctx context.Context, items []Item) error {
	if len(items) == 0 {
		return nil
	}
	itemIDs, indexByID := indexItems(items)
	rows, err := s.db.Query(ctx, `
		SELECT media_id::text, source_type, source_id, title, url FROM media_usages
		WHERE media_id = ANY($1::text[]::uuid[])
		ORDER BY source_type, title`, itemIDs)
	if err != nil {
		return err
	}
	var (
		mediaID string
		usage   Usage
	)
	_, err = pgx.ForEachRow(rows, []any{&mediaID, &usage.SourceType, &usage.SourceID, &usage.Title, &usage.URL}, func() error {
		items[indexByID[mediaID]].Usages = append(items[indexByID[mediaID]].Usages, usage)
		return nil
	})
	return err
}

// ListTags returns all assigned tags with count (for filters and suggestions).
func (s *Store) ListTags(ctx context.Context) ([]TagCount, error) {
	rows, err := s.db.Query(ctx, `
		SELECT tag, bool_and(is_auto), count(*) FROM media_tags
		GROUP BY tag ORDER BY tag`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tags []TagCount
	for rows.Next() {
		var tag TagCount
		if err := rows.Scan(&tag.Name, &tag.IsAuto, &tag.Count); err != nil {
			return nil, err
		}
		tags = append(tags, tag)
	}
	return tags, rows.Err()
}

// SetManualTags replaces the manual tags of an image. Automatic tags remain;
// if an automatic tag is also assigned manually, it counts as manual until it is removed again.
// ErrNotFound if the image does not exist (anymore).
func (s *Store) SetManualTags(ctx context.Context, id string, tags []string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock the image before its tags, like Delete, which removes the tags with it
		if err := lockInTx(ctx, tx, id); err != nil {
			return err
		}
		if err := lockTagWritersInTx(ctx, tx); err != nil {
			return err
		}

		// 2. Replace
		if _, err := tx.Exec(ctx, `DELETE FROM media_tags WHERE media_id = $1::uuid AND NOT is_auto`, id); err != nil {
			return err
		}
		if len(tags) > 0 {
			if _, err := tx.Exec(ctx, `
				INSERT INTO media_tags (media_id, tag)
				SELECT $1::uuid, unnest($2::text[])
				ON CONFLICT (media_id, tag) DO UPDATE SET is_auto = false`, id, tags); err != nil {
				return err
			}
		}

		// 3. A removed tag may be one the usages give the image anyway: then it is automatic again
		return deriveAutoTagsInTx(ctx, tx, []string{id})
	})
}

// lockInTx holds an image until the end of the transaction, so that nobody deletes it meanwhile;
// ErrNotFound if it does not exist (anymore) or is being deleted right now. FOR KEY SHARE is what a foreign
// key takes; several images are locked ascending by ID.
func lockInTx(ctx context.Context, tx pgx.Tx, mediaID string) error {
	if !IsID(mediaID) {
		return ErrNotFound
	}
	result, err := tx.Exec(ctx, `SELECT 1 FROM media WHERE id = $1::uuid FOR KEY SHARE`, mediaID)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// lockTagWritersInTx lets only one transaction at a time change the tags of existing images; the others
// wait here until it ends. Row locks are not enough: they only cover the tags a statement sees, and a tag
// that was removed and written again in the meantime is a new row, which somebody else may hold already.
//
// One lock for all images and not one per image: an album can have so many that their locks would fill
// the lock table of PostgreSQL, and changing tags takes only a moment. Call it after the images are
// locked, because Delete holds an image while it removes the tags, and as late as possible: everybody
// else who saves images waits until the transaction ends, so it must not wait for anything after that.
// New images (Create) do not need it, nobody else knows them yet.
func lockTagWritersInTx(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('media_tags'))`)
	return err
}

// Delete deletes an image – but only if it is used nowhere.
//
// Why lock first and check in a separate statement: areas that add an image
// (album, logo, photo) write their reference and the usage in one transaction;
// the foreign key on the image row holds a share lock until that commits.
// FOR UPDATE waits for it, and the following statement sees the committed
// usage (READ COMMITTED takes a new snapshot per statement). A single
// DELETE … WHERE NOT EXISTS would decide with the old snapshot and let
// ON DELETE CASCADE silently remove the image from the album.
func (s *Store) Delete(ctx context.Context, id string) error {
	if !IsID(id) {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock the image (waits for transactions that are just adding a reference)
		var lockedID string
		err := tx.QueryRow(ctx, `SELECT id::text FROM media WHERE id = $1::uuid FOR UPDATE`, id).Scan(&lockedID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}

		// 2. Still used somewhere?
		var isUsed bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM media_usages WHERE media_id = $1::uuid)`, id).Scan(&isUsed); err != nil {
			return err
		}
		if isUsed {
			return ErrInUse
		}

		// 3. Delete
		_, err = tx.Exec(ctx, `DELETE FROM media WHERE id = $1::uuid`, id)
		return err
	})
}

// SyncSingleUsageInTx is SyncUsagesInTx for sources with at most one image (banner,
// favicon, team photos); an empty mediaID removes the usage.
func SyncSingleUsageInTx(ctx context.Context, tx pgx.Tx, sourceType string, sourceID int64, title, url, mediaID string) error {
	var mediaIDs []string
	if mediaID != "" {
		mediaIDs = []string{mediaID}
	}
	return SyncUsagesInTx(ctx, tx, sourceType, sourceID, title, url, mediaIDs)
}

// SyncUsagesInTx records which images a source (e.g. a news post) uses and re-derives their automatic
// tags; the tag is the sourceType. title is the name of the source for the library (see Usage). With an
// empty mediaIDs (e.g. when deleting the source) all usages of the source are removed.
//
// Areas call it in the transaction of their change: then the record and the deletion protection of its
// images appear together, and Delete cannot slip in between (see Delete).
//
// An image that does not exist or is being deleted right now is left out. Call it last in the
// transaction: from here on everybody else who reports images waits (lockTagWritersInTx), so nothing may
// follow that waits for an account or an entry of another area.
func SyncUsagesInTx(ctx context.Context, tx pgx.Tx, sourceType string, sourceID int64, title, url string, mediaIDs []string) error {
	mediaIDs = slices.DeleteFunc(slices.Clone(mediaIDs), func(id string) bool { return !IsID(id) })
	// 1. Remove the source's previous usages (and note which images this affected)
	rows, err := tx.Query(ctx, `
		DELETE FROM media_usages WHERE source_type = $1 AND source_id = $2
		RETURNING media_id::text`, sourceType, sourceID)
	if err != nil {
		return err
	}
	previouslyUsedIDs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}

	// 2. Insert current usages (only images that exist). The lock waits for a deletion that is just
	//    running, and its image drops out; without it the foreign key would fail the whole transaction.
	//    Nothing stronger than the foreign key itself: the deletion of an account changes its images
	//    (uploaded_by) in no fixed order
	if len(mediaIDs) > 0 {
		if _, err := tx.Exec(ctx, `
			INSERT INTO media_usages (media_id, source_type, source_id, title, url)
			SELECT id, $2, $3, $4, $5 FROM media WHERE id = ANY($1::text[]::uuid[])
			ORDER BY id
			FOR KEY SHARE`,
			mediaIDs, sourceType, sourceID, title, url); err != nil {
			return err
		}
	}

	// 3. Re-derive the automatic tags of all affected images
	affectedIDs := append(previouslyUsedIDs, mediaIDs...)
	if len(affectedIDs) == 0 {
		return nil
	}
	if err := lockTagWritersInTx(ctx, tx); err != nil {
		return err
	}
	return deriveAutoTagsInTx(ctx, tx, affectedIDs)
}

// deriveAutoTagsInTx replaces the automatic tags of images by the kinds of their usages; a manual tag of
// the same name stays manual. The caller holds the lock of lockTagWritersInTx.
func deriveAutoTagsInTx(ctx context.Context, tx pgx.Tx, mediaIDs []string) error {
	if _, err := tx.Exec(ctx, `
		DELETE FROM media_tags WHERE is_auto AND media_id = ANY($1::text[]::uuid[])`, mediaIDs); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO media_tags (media_id, tag, is_auto)
		SELECT DISTINCT media_id, source_type, true FROM media_usages
		WHERE media_id = ANY($1::text[]::uuid[])
		ON CONFLICT (media_id, tag) DO NOTHING`, mediaIDs)
	return err
}
