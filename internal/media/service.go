// The service: everything that can be done with the images of the media library, for its own pages and for
// the areas that use images. Taking in new images is in service_upload.go.

package media

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"os"

	"github.com/jackc/pgx/v5"

	"respawn/internal/auth"
	"respawn/web"
)

// Library bundles database and file storage and processes uploads. There is
// exactly one library per application, so that the limit on simultaneous
// image processing applies to all areas together.
type Library struct {
	store *Store
	files *Files
	// processingSlots limits simultaneous image processing (high-resolution
	// photos need a lot of memory when decoding).
	processingSlots chan struct{}
}

// NewLibrary creates the library; at most 2 images are processed at the same time.
func NewLibrary(store *Store, files *Files) *Library {
	return &Library{store: store, files: files, processingSlots: make(chan struct{}, 2)}
}

// ---------- Reading ----------

// List returns a page of the media library (newest first) and the hit count. Usages the viewer may not see
// come without title and address (DefineUsageSource).
func (library *Library) List(ctx context.Context, viewer *auth.CurrentUser, filter Filter) ([]Item, int, error) {
	items, total, err := library.store.List(ctx, filter)
	if err != nil {
		return nil, 0, err
	}
	if err := library.attachVisibleUsages(ctx, viewer, items); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// GetItem loads an image with tags and usages; usages the viewer may not see come without title and address
// (DefineUsageSource). ErrNotFound if the image does not exist (anymore).
func (library *Library) GetItem(ctx context.Context, viewer *auth.CurrentUser, id string) (Item, error) {
	item, err := library.store.GetItem(ctx, id)
	if err != nil {
		return Item{}, err
	}
	items := []Item{item}
	if err := library.attachVisibleUsages(ctx, viewer, items); err != nil {
		return Item{}, err
	}
	return items[0], nil
}

// attachVisibleUsages loads the usages of images and hides what the viewer may not see.
func (library *Library) attachVisibleUsages(ctx context.Context, viewer *auth.CurrentUser, items []Item) error {
	if err := library.store.AttachUsages(ctx, items); err != nil {
		return err
	}
	hideForeignUsages(items, viewer)
	return nil
}

// ListTags returns all assigned tags with the number of images (for filters and suggestions).
func (library *Library) ListTags(ctx context.Context) ([]TagCount, error) {
	return library.store.ListTags(ctx)
}

// GetFileInfo returns the details needed to deliver the files of an image; ErrNotFound if it does not exist
// (anymore).
func (library *Library) GetFileInfo(ctx context.Context, id string) (FileInfo, error) {
	return library.store.GetFileInfo(ctx, id)
}

// OpenFile opens the file of a variant for reading; the caller closes it. variant is one that exists
// (FileInfo.StoredVariant). An error means that the file is missing although the image exists.
func (library *Library) OpenFile(info FileInfo, variant string) (*os.File, error) {
	return library.files.Open(info.ID, variant, info.ContentTypeOf(variant))
}

// ---------- Changing ----------

// SetManualTags replaces the manual tags of an image (ParseTags); the automatic ones follow from its usages.
// ErrNotFound if the image does not exist (anymore).
func (library *Library) SetManualTags(ctx context.Context, id string, tags []string) error {
	return library.store.SetManualTags(ctx, id, tags)
}

// Delete deletes an unused image: first the record (after that it is no longer reachable), then the files.
// ErrInUse if it is used somewhere. An image that is already gone counts as deleted, its files are removed
// all the same. Files that cannot be removed are only logged: they merely take up space.
func (library *Library) Delete(ctx context.Context, log *slog.Logger, id string) error {
	if err := library.store.Delete(ctx, id); err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if err := library.files.Remove(id); err != nil {
		log.Error("removing media files", "media_id", id, "err", err)
	}
	return nil
}

// ---------- Images of other areas ----------

// LockInTx holds an image until the end of the caller's transaction, so that nobody deletes it meanwhile. For
// areas that take over an image without a foreign key on it, or that would otherwise fail at the foreign key
// with a 500. If the image does not exist (anymore), the error is a message for the user (*web.UserError, 404).
func LockInTx(ctx context.Context, tx pgx.Tx, mediaID string) error {
	err := lockInTx(ctx, tx, mediaID)
	if errors.Is(err, ErrNotFound) {
		return errItemMissing
	}
	return err
}

// ---------- Image pickers ----------

// LoadPickerPage loads a page of the media library for an image picker. pickerURL is the address under
// which the area delivers the results as a fragment – the paging parameters are appended to it. resultsID
// is the HTML id of the results element (see PickerPage.ResultsID). The images come without usages: no
// picker shows them, and they would have to be filtered for the viewer.
func (library *Library) LoadPickerPage(ctx context.Context, request PickerRequest, perPage int, pickerURL, resultsID string) (PickerPage, error) {
	items, total, err := library.store.List(ctx, Filter{
		Query: request.Query, Tag: request.Tag, Limit: perPage, Offset: web.Offset(request.Page, perPage)})
	if err != nil {
		return PickerPage{}, err
	}
	tags, err := library.store.ListTags(ctx)
	if err != nil {
		return PickerPage{}, err
	}
	return PickerPage{
		Query: request.Query, Tag: request.Tag, Tags: tags, Items: items, Total: total,
		Pagination: web.NewPagination(request.Page, total, perPage, func(page int) string {
			return web.ListURL(pickerURL, url.Values{"q": {request.Query}, "tag": {request.Tag}}, page)
		}),
		ResultsID: resultsID,
	}, nil
}

// GetSelected loads the image that was selected in an image picker (ReadSelectedID), without usages. If it
// does not exist, the error is a message for the user (*web.UserError, 404).
func (library *Library) GetSelected(ctx context.Context, id string) (Item, error) {
	item, err := library.store.GetItem(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return Item{}, errItemMissing
	}
	return item, err
}
