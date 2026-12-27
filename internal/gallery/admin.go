// Gallery management in the admin area: create and edit albums, select images
// from the media library or upload them directly, sort and caption them.

package gallery

import (
	"errors"
	"fmt"
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/web"
)

// pickerPerPage: images per page in the image picker.
const pickerPerPage = 36

// itemsChangedEvent is fired after every change to the images of an album;
// the image picker then reloads itself (already contained images get
// marked).
const itemsChangedEvent = "gallery-changed"

// editorURL is the edit page of an album (also the target in the
// usage record of the media library).
func editorURL(albumID int64) string { return fmt.Sprintf("/admin/gallery/%d", albumID) }

// ---------- Album list ----------

// listAlbums (GET /admin/gallery) shows all albums including drafts.
func (h *Handler) listAlbums(w http.ResponseWriter, r *http.Request) {
	albums, err := h.service.List(r.Context())
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.AdminPage(w, r, http.StatusOK, "admin_gallery", messages.Text("gallery.title"), "gallery", albums)
}

// ---------- Album form ----------

// albumFormData feeds the album form (fragment gallery_album_form).
type albumFormData struct {
	IsNew   bool
	AlbumID int64
	Values  AlbumInput
	Errors  map[string]string
	// FormVersion is the state of the album the form was loaded with (web.FormatFormVersion); "" when IsNew
	FormVersion string
}

// newAlbumForm builds the form of a saved album.
func newAlbumForm(album Album) albumFormData {
	return albumFormData{AlbumID: album.ID, Values: inputFromAlbum(album), FormVersion: web.FormatFormVersion(album.UpdatedAt)}
}

// readAlbumForm reads the album form.
func readAlbumForm(r *http.Request) AlbumInput {
	input := AlbumInput{
		Title:       r.PostFormValue("title"),
		Description: r.PostFormValue("description"),
		EventDate:   r.PostFormValue("event_date"),
		IsPublished: r.PostFormValue("status") == "published",
	}
	input.Normalize()
	return input
}

// inputFromAlbum takes a saved album into the form.
func inputFromAlbum(album Album) AlbumInput {
	input := AlbumInput{Title: album.Title, Description: album.Description, IsPublished: album.IsPublished}
	if album.EventDate != nil {
		input.EventDate = album.EventDate.Format(eventDateLayout)
	}
	return input
}

// showNewForm (GET /admin/gallery/new) shows the empty album form; new albums start as drafts.
func (h *Handler) showNewForm(w http.ResponseWriter, r *http.Request) {
	h.render.AdminPage(w, r, http.StatusOK, "admin_gallery_new", messages.Text("gallery.create_title"), "gallery", albumFormData{IsNew: true})
}

// createAlbum (POST /admin/gallery) creates an album and opens it for filling.
func (h *Handler) createAlbum(w http.ResponseWriter, r *http.Request) {
	input := readAlbumForm(r)
	albumID, err := h.service.Create(r.Context(), auth.CurrentUserFrom(r.Context()), input)
	var fieldErrors web.FieldErrors
	if errors.As(err, &fieldErrors) {
		form := albumFormData{IsNew: true, Values: input, Errors: fieldErrors}
		h.render.InvalidForm(w, r, "gallery_album_form", form, func(status int) {
			h.render.AdminPage(w, r, status, "admin_gallery_new", messages.Text("gallery.create_title"), "gallery", form)
		})
		return
	}
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.TextWith("gallery.created", input.Title))
	web.Redirect(w, r, editorURL(albumID))
}

// editorPageData feeds the edit page of an album.
type editorPageData struct {
	Album       Album
	Form        albumFormData
	Items       albumItemsData
	ImagePicker imagePickerData
	CanUpload   bool
}

// showAlbumEditor (GET /admin/gallery/{id}) shows the album data, the images of the
// album and the options to add images.
func (h *Handler) showAlbumEditor(w http.ResponseWriter, r *http.Request) {
	album, found := h.loadAlbum(w, r)
	if !found {
		return
	}
	h.renderEditorPage(w, r, http.StatusOK, album, newAlbumForm(album))
}

// renderEditorPage shows the edit page of an album with the given state of its form.
func (h *Handler) renderEditorPage(w http.ResponseWriter, r *http.Request, status int, album Album, form albumFormData) {
	albumItems, err := h.loadAlbumItems(r, album.ID)
	if err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errAlbumNotFound))
		return
	}
	imagePicker, err := h.loadImagePicker(r, album.ID)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.AdminPage(w, r, status, "admin_gallery_album", album.Title, "gallery", editorPageData{
		Album:       album,
		Form:        form,
		Items:       albumItems,
		ImagePicker: imagePicker,
		CanUpload:   auth.CurrentUserFrom(r.Context()).Can(media.PermUpload),
	})
}

// updateAlbum (POST /admin/gallery/{id}) saves title, description, date and status. If somebody has saved
// the album since the form was loaded, nothing is saved and 409 asks to reload (with HTMX as a toast, the
// form stays). With errors the form keeps the submitted state of the album: with the current one the next
// attempt would overwrite what somebody saved meanwhile.
func (h *Handler) updateAlbum(w http.ResponseWriter, r *http.Request) {
	album, found := h.loadAlbum(w, r)
	if !found {
		return
	}
	// 1. Save; the form shows invalid input again
	input, loadedAt := readAlbumForm(r), web.ReadFormVersion(r)
	updatedAlbum, wasPublished, err := h.service.Update(r.Context(), album.ID, loadedAt, input)
	var fieldErrors web.FieldErrors
	if errors.As(err, &fieldErrors) {
		form := albumFormData{AlbumID: album.ID, Values: input, Errors: fieldErrors, FormVersion: web.FormatFormVersion(loadedAt)}
		h.render.InvalidForm(w, r, "gallery_album_form", form, func(status int) { h.renderEditorPage(w, r, status, album, form) })
		return
	}
	if err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errAlbumNotFound))
		return
	}

	// 2. Response with a message depending on the status change
	message := messages.Text("gallery.saved")
	switch {
	case updatedAlbum.IsPublished && !wasPublished:
		message = messages.Text("gallery.published")
	case !updatedAlbum.IsPublished && wasPublished:
		message = messages.Text("gallery.unpublished")
	}
	if !web.IsHTMX(r) {
		web.SetFlash(w, web.KindSuccess, message)
		http.Redirect(w, r, editorURL(album.ID), http.StatusSeeOther)
		return
	}
	web.Toast(w, web.KindSuccess, message)
	h.render.Partial(w, http.StatusOK, "gallery_album_form", newAlbumForm(updatedAlbum))
}

// deleteAlbum (DELETE /admin/gallery/{id}) deletes an album. The images remain
// in the media library; their usage record for this album is removed.
func (h *Handler) deleteAlbum(w http.ResponseWriter, r *http.Request) {
	album, found := h.loadAlbum(w, r)
	if !found {
		return
	}
	if err := h.service.Delete(r.Context(), album.ID); err != nil && !errors.Is(err, ErrNotFound) {
		h.render.Fail(w, r, err)
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.TextWith("gallery.deleted", album.Title))
	web.Redirect(w, r, "/admin/gallery")
}

// ---------- Images of the album ----------

// albumItemsData feeds the grid of images in the album (fragment gallery_album_items).
type albumItemsData struct {
	AlbumID      int64
	Items        []Item
	CoverMediaID string // current cover image
	LastIndex    int    // index of the last image (the "move back" arrow is disabled there)
}

// loadAlbumItems loads the images of an album for the grid.
func (h *Handler) loadAlbumItems(r *http.Request, albumID int64) (albumItemsData, error) {
	album, items, err := h.service.GetWithItems(r.Context(), albumID)
	if err != nil {
		return albumItemsData{}, err
	}
	return albumItemsData{AlbumID: albumID, Items: items, CoverMediaID: album.CoverMediaID, LastIndex: len(items) - 1}, nil
}

// renderAlbumItems responds with the updated grid including a toast (empty
// message = none). itemsChangedEvent makes the image picker reload.
func (h *Handler) renderAlbumItems(w http.ResponseWriter, r *http.Request, album Album, toastKind, toastMessage string) {
	albumItems, err := h.loadAlbumItems(r, album.ID)
	if err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errAlbumNotFound))
		return
	}
	if toastMessage != "" {
		web.Toast(w, toastKind, toastMessage)
	}
	web.Trigger(w, itemsChangedEvent, true)
	h.render.Partial(w, http.StatusOK, "gallery_album_items", albumItems)
}

// addSelectedImages (POST /admin/gallery/{id}/items) appends the images checked in
// the image picker (field "media_id", multiple) to the end of the album.
func (h *Handler) addSelectedImages(w http.ResponseWriter, r *http.Request) {
	album, found := h.loadAlbum(w, r)
	if !found {
		return
	}
	_ = r.ParseForm()
	addedCount, err := h.service.AddItems(r.Context(), album.ID, r.PostForm["media_id"])
	if err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errAlbumNotFound))
		return
	}
	if addedCount == 0 {
		h.renderAlbumItems(w, r, album, web.KindInfo, messages.Text("gallery.no_new_images"))
		return
	}
	h.renderAlbumItems(w, r, album, web.KindSuccess, messages.TextWith("gallery.images_added", media.ImageCountText(addedCount)))
}

// uploadImages (POST /admin/gallery/{id}/upload) uploads images to the media library
// and adds them directly to the album. Rejected files are named individually
// in the toast.
func (h *Handler) uploadImages(w http.ResponseWriter, r *http.Request) {
	album, found := h.loadAlbum(w, r)
	if !found {
		return
	}
	uploadedFiles, err := media.ParseUploads(w, r)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	defer r.MultipartForm.RemoveAll()

	// 1. Upload to the media library (processing, strip metadata, variants)
	stored, rejected, _ := h.library.UploadAll(r.Context(), uploadedFiles, auth.CurrentUserFrom(r.Context()).ID, media.LogUploadError(h.log))

	// 2. Add saved images to the album in upload order
	storedIDs := make([]string, len(stored))
	for i, uploaded := range stored {
		storedIDs[i] = uploaded.ID
	}
	if _, err := h.service.AddItems(r.Context(), album.ID, storedIDs); err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errAlbumNotFound))
		return
	}

	// 3. Grid with message
	message, allAccepted := media.UploadSummary(len(stored), rejected)
	toastKind := web.KindSuccess
	if !allAccepted {
		toastKind = web.KindError
	}
	h.renderAlbumItems(w, r, album, toastKind, message)
}

// saveOrder (POST /admin/gallery/{id}/order) saves the order set via drag & drop
// (field "order" = image IDs in the new sequence).
func (h *Handler) saveOrder(w http.ResponseWriter, r *http.Request) {
	album, found := h.loadAlbum(w, r)
	if !found {
		return
	}
	_ = r.ParseForm()
	if err := h.service.Reorder(r.Context(), album.ID, r.PostForm["order"]); err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errAlbumNotFound))
		return
	}
	h.renderAlbumItems(w, r, album, web.KindSuccess, messages.Text("gallery.order_saved"))
}

// moveItem (POST /admin/gallery/{id}/items/{mediaID}/move?direction=up|down)
// moves an image by one position – an alternative to drag & drop, also
// operable via keyboard.
func (h *Handler) moveItem(w http.ResponseWriter, r *http.Request) {
	album, found := h.loadAlbum(w, r)
	if !found {
		return
	}
	direction := 1
	if r.URL.Query().Get("direction") == "up" {
		direction = -1
	}
	if err := h.service.Move(r.Context(), album.ID, r.PathValue("mediaID"), direction); err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errAlbumNotFound))
		return
	}
	h.renderAlbumItems(w, r, album, "", "")
}

// setCover (POST /admin/gallery/{id}/items/{mediaID}/cover) makes an image the cover image.
func (h *Handler) setCover(w http.ResponseWriter, r *http.Request) {
	album, found := h.loadAlbum(w, r)
	if !found {
		return
	}
	if err := h.service.SetCover(r.Context(), album.ID, r.PathValue("mediaID")); err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errAlbumNotFound))
		return
	}
	h.renderAlbumItems(w, r, album, web.KindSuccess, messages.Text("gallery.cover_set"))
}

// updateCaption (POST /admin/gallery/{id}/items/{mediaID}/caption) saves the
// image caption. Triggered when leaving the field; the response is
// empty (toast only) so that the focus is not lost.
func (h *Handler) updateCaption(w http.ResponseWriter, r *http.Request) {
	album, found := h.loadAlbum(w, r)
	if !found {
		return
	}
	if err := h.service.SetCaption(r.Context(), album.ID, r.PathValue("mediaID"), r.PostFormValue("caption")); err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errAlbumNotFound))
		return
	}
	web.Toast(w, web.KindSuccess, messages.Text("gallery.caption_saved"))
	w.WriteHeader(http.StatusOK)
}

// removeItem (DELETE /admin/gallery/{id}/items/{mediaID}) removes an image from the
// album; the image itself remains in the media library.
func (h *Handler) removeItem(w http.ResponseWriter, r *http.Request) {
	album, found := h.loadAlbum(w, r)
	if !found {
		return
	}
	if err := h.service.RemoveItem(r.Context(), album.ID, r.PathValue("mediaID")); err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errAlbumNotFound))
		return
	}
	h.renderAlbumItems(w, r, album, web.KindSuccess, messages.Text("gallery.image_removed"))
}

// ---------- Image picker from the media library ----------

// imagePickerData feeds the image picker (fragment gallery_image_picker).
type imagePickerData struct {
	media.PickerPage
	AlbumID         int64
	MediaIDsInAlbum map[string]bool // already in the album → cannot be selected again
}

// loadImagePicker loads a page of the media library for the image picker (search, tag
// and page from the URL) and records which images are already in the album.
func (h *Handler) loadImagePicker(r *http.Request, albumID int64) (imagePickerData, error) {
	pickerPage, err := h.library.LoadPickerPage(r.Context(), media.ReadPickerRequest(r), pickerPerPage, fmt.Sprintf("/admin/gallery/%d/picker", albumID), "image-picker-results")
	if err != nil {
		return imagePickerData{}, err
	}
	mediaIDs, err := h.service.ListMediaIDs(r.Context(), albumID)
	if err != nil {
		return imagePickerData{}, err
	}
	mediaIDsInAlbum := make(map[string]bool, len(mediaIDs))
	for _, mediaID := range mediaIDs {
		mediaIDsInAlbum[mediaID] = true
	}
	return imagePickerData{PickerPage: pickerPage, AlbumID: albumID, MediaIDsInAlbum: mediaIDsInAlbum}, nil
}

// showImagePicker (GET /admin/gallery/{id}/picker) returns only the results of the
// image picker – on filter change, paging or after changes to the album.
func (h *Handler) showImagePicker(w http.ResponseWriter, r *http.Request) {
	album, found := h.loadAlbum(w, r)
	if !found {
		return
	}
	imagePicker, err := h.loadImagePicker(r, album.ID)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.Partial(w, http.StatusOK, "gallery_image_picker", imagePicker)
}

// ---------- Helper functions ----------

// loadAlbum loads the album from the path (including drafts); on errors the
// response is already written.
func (h *Handler) loadAlbum(w http.ResponseWriter, r *http.Request) (Album, bool) {
	return web.LoadByPathID(h.render, w, r, "id", errAlbumNotFound, h.service.Get)
}
