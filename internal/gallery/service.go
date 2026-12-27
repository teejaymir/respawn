// The service: everything that can be done with albums, for the public pages and the administration. The
// handlers only read forms and answer.

package gallery

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/auth"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/internal/textcheck"
	"respawn/web"
)

// Service reads and changes albums. An album and the images it reports to the media library are saved in
// one transaction: either both or nothing.
type Service struct {
	db    *pgxpool.Pool
	store *Store
}

// NewService creates the service on the shared connection pool.
func NewService(db *pgxpool.Pool) *Service {
	return &Service{db: db, store: NewStore(db)}
}

// ---------- Reading ----------

// List returns all albums for the administration, also drafts and empty ones.
func (s *Service) List(ctx context.Context) ([]Album, error) {
	return s.store.ListAlbums(ctx)
}

// ListVisible returns the albums of the public overview (at most maxOverviewCount). Whoever may manage the
// gallery also sees drafts and empty albums; for everyone else there would be nothing to see.
func (s *Service) ListVisible(ctx context.Context, viewer *auth.CurrentUser) ([]Album, error) {
	return s.store.ListOverview(ctx, viewer.Can(PermManage))
}

// GetVisible returns an album with its images as far as viewer (nil = not logged in) may see it: drafts
// only with gallery.manage, for everyone else they do not exist (ErrNotFound).
func (s *Service) GetVisible(ctx context.Context, viewer *auth.CurrentUser, albumID int64) (Album, []Item, error) {
	return s.getWithItems(ctx, albumID, viewer.Can(PermManage))
}

// GetWithItems returns an album with its images for the administration, also a draft; ErrNotFound.
func (s *Service) GetWithItems(ctx context.Context, albumID int64) (Album, []Item, error) {
	return s.getWithItems(ctx, albumID, true)
}

func (s *Service) getWithItems(ctx context.Context, albumID int64, includeDrafts bool) (Album, []Item, error) {
	album, err := s.store.GetAlbum(ctx, albumID, includeDrafts)
	if err != nil {
		return Album{}, nil, err
	}
	items, err := s.store.ListItems(ctx, albumID)
	return album, items, err
}

// Get returns an album for the administration, also a draft; ErrNotFound.
func (s *Service) Get(ctx context.Context, albumID int64) (Album, error) {
	return s.store.GetAlbum(ctx, albumID, true)
}

// ListMediaIDs returns the IDs of all images of an album in their order.
func (s *Service) ListMediaIDs(ctx context.Context, albumID int64) ([]string, error) {
	return s.store.ListMediaIDs(ctx, albumID)
}

// ---------- Albums ----------

// Create creates an album without images and returns its ID. input is normalized (AlbumInput.Normalize);
// what is invalid comes back as web.FieldErrors.
func (s *Service) Create(ctx context.Context, currentUser *auth.CurrentUser, input AlbumInput) (int64, error) {
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		return 0, web.FieldErrors(fieldErrors)
	}
	return s.store.CreateAlbum(ctx, input, currentUser.ID)
}

// Update saves title, description, date and status of an album and reports whether it was published before.
// input is normalized (AlbumInput.Normalize); what is invalid comes back as web.FieldErrors.
//
// loadedAt is updated_at of the album as the form was loaded. If somebody has saved the album since then,
// nothing is saved and ErrChanged comes back – otherwise a stale tab would publish a withdrawn album
// again. Changes to the images do not count: they are on the same page as the form. ErrNotFound if the
// album does not exist (anymore).
func (s *Service) Update(ctx context.Context, albumID int64, loadedAt time.Time, input AlbumInput) (album Album, wasPublished bool, err error) {
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		return Album{}, false, web.FieldErrors(fieldErrors)
	}
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		wasPublished, err = s.store.LockForUpdateInTx(ctx, tx, albumID, loadedAt)
		if err != nil {
			return err
		}
		if album, err = s.store.UpdateAlbumInTx(ctx, tx, albumID, input); err != nil {
			return err
		}
		return s.syncMediaUsagesInTx(ctx, tx, albumID) // the title of the usage follows the album
	})
	return album, wasPublished, err
}

// Delete deletes an album including its assignments and its usages in the media library; the images stay
// there. ErrNotFound if it does not exist (anymore).
func (s *Service) Delete(ctx context.Context, albumID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := s.store.DeleteAlbumInTx(ctx, tx, albumID); err != nil {
			return err
		}
		return media.SyncUsagesInTx(ctx, tx, mediaUsageSource, albumID, "", "", nil)
	})
}

// syncMediaUsagesInTx reports the current images of an album to the media library (usage record, auto tag
// "gallery", deletion protection) – inside the transaction that changes the album, so that an image cannot
// be deleted between adding it and reporting it. It comes last: media.SyncUsagesInTx.
func (s *Service) syncMediaUsagesInTx(ctx context.Context, tx pgx.Tx, albumID int64) error {
	title, mediaIDs, err := s.store.GetUsageInTx(ctx, tx, albumID)
	if err != nil {
		return err
	}
	return media.SyncUsagesInTx(ctx, tx, mediaUsageSource, albumID, title, editorURL(albumID), mediaIDs)
}

// ---------- Images in the album ----------

// Limits of one request: far more than anybody selects or sorts by hand. A longer list is refused and not
// cut off – the rest of the order would be lost without a word.
const (
	maxAddCount     = 500
	maxReorderCount = 5000
)

// errTooManyImages is the message for a request above one of the limits.
var errTooManyImages = &web.UserError{Message: messages.Text("gallery.too_many_images")}

// AddItems appends images in the given order to the end of the album. Images already contained and unknown
// images are skipped; the return value is the number of images actually added. ErrNotFound if the album was
// deleted in the meantime, a *web.UserError above maxAddCount.
func (s *Service) AddItems(ctx context.Context, albumID int64, mediaIDs []string) (addedCount int, err error) {
	if len(mediaIDs) > maxAddCount {
		return 0, errTooManyImages
	}
	mediaIDs = withoutInvalidIDs(mediaIDs)
	if len(mediaIDs) == 0 {
		return 0, nil
	}
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockAlbumInTx(ctx, tx, albumID, albumLockForChange); err != nil {
			return err
		}
		if addedCount, err = s.store.AddItemsInTx(ctx, tx, albumID, mediaIDs); err != nil {
			return err
		}
		return s.syncMediaUsagesInTx(ctx, tx, albumID)
	})
	return addedCount, err
}

// RemoveItem removes an image from the album (it stays in the media library). If it was the chosen cover
// image, the first image applies afterwards. ErrNotFound if the album or the image in it does not exist.
func (s *Service) RemoveItem(ctx context.Context, albumID int64, mediaID string) error {
	return s.changeItem(ctx, albumID, mediaID, func(tx pgx.Tx) error {
		if err := s.store.RemoveItemInTx(ctx, tx, albumID, mediaID); err != nil {
			return err
		}
		return s.syncMediaUsagesInTx(ctx, tx, albumID)
	})
}

// SetCover makes an image of the album the cover image; ErrNotFound as in RemoveItem.
func (s *Service) SetCover(ctx context.Context, albumID int64, mediaID string) error {
	return s.changeItem(ctx, albumID, mediaID, func(tx pgx.Tx) error {
		return s.store.SetCoverInTx(ctx, tx, albumID, mediaID)
	})
}

// changeItem runs change for an image of an album the transaction has locked. The lock comes in a statement
// of its own: change then sees what the one before it has done, e.g. that the image was removed.
func (s *Service) changeItem(ctx context.Context, albumID int64, mediaID string, change func(tx pgx.Tx) error) error {
	if !media.IsID(mediaID) {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockAlbumInTx(ctx, tx, albumID, albumLockForChange); err != nil {
			return err
		}
		return change(tx)
	})
}

// SetCaption saves the caption of an image in the album. ErrNotFound as in RemoveItem, a *web.UserError if
// the caption is invalid.
func (s *Service) SetCaption(ctx context.Context, albumID int64, mediaID, caption string) error {
	caption = strings.Join(strings.Fields(caption), " ")
	switch {
	case utf8.RuneCountInString(caption) > maxCaptionLength:
		return &web.UserError{Message: messages.Text("gallery.caption_too_long")}
	case !textcheck.IsLine(caption):
		return &web.UserError{Message: messages.Text("common.invalid_characters")}
	case !media.IsID(mediaID):
		return ErrNotFound
	}
	return s.store.SetCaption(ctx, albumID, mediaID, caption)
}

// Reorder sets the order: mediaIDs in the desired sequence. Images that are missing there (e.g. added at the
// same time by someone else) move to the end in their previous order. ErrNotFound if the album was deleted
// in the meantime, a *web.UserError above maxReorderCount.
func (s *Service) Reorder(ctx context.Context, albumID int64, mediaIDs []string) error {
	if len(mediaIDs) > maxReorderCount {
		return errTooManyImages
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := s.store.LockItemsInTx(ctx, tx, albumID); err != nil {
			return err
		}
		return s.store.SaveOrderInTx(ctx, tx, albumID, withoutInvalidIDs(mediaIDs))
	})
}

// Move moves an image one position forward (direction -1) or backward (+1); at the very front or back
// nothing happens. ErrNotFound as in RemoveItem.
func (s *Service) Move(ctx context.Context, albumID int64, mediaID string, direction int) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// The order is read under the lock: of two simultaneous moves the second one builds on the first
		mediaIDs, err := s.store.LockItemsInTx(ctx, tx, albumID)
		if err != nil {
			return err
		}
		currentIndex := slices.Index(mediaIDs, mediaID)
		if currentIndex < 0 {
			return ErrNotFound
		}
		targetIndex := currentIndex + direction
		if targetIndex < 0 || targetIndex >= len(mediaIDs) {
			return nil
		}
		mediaIDs[currentIndex], mediaIDs[targetIndex] = mediaIDs[targetIndex], mediaIDs[currentIndex]
		return s.store.SaveOrderInTx(ctx, tx, albumID, mediaIDs)
	})
}

// withoutInvalidIDs removes everything that is not a valid image ID (input from forms) without modifying
// the list passed in.
func withoutInvalidIDs(mediaIDs []string) []string {
	return slices.DeleteFunc(slices.Clone(mediaIDs), func(mediaID string) bool { return !media.IsID(mediaID) })
}
