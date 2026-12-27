// HTTP: delivery of images, upload and media library in the admin area.

package media

import (
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// itemsPerPage: images per page in the media library.
const itemsPerPage = 48

// Handler serves delivery, upload and the media library.
type Handler struct {
	library      *Library
	editorUpload http.HandlerFunc // uploads of the Markdown editor (EditorUpload)
	render       *web.Renderer
	guard        auth.Guard
	log          *slog.Logger
}

// NewHandler creates the handler based on the shared library.
func NewHandler(library *Library, render *web.Renderer, guard auth.Guard, log *slog.Logger) *Handler {
	return &Handler{library: library, editorUpload: EditorUpload(library, log), render: render, guard: guard, log: log}
}

// Register registers the routes. The images themselves are public (they appear in
// news); the media library needs media.view, uploading media.upload, tags/deletion media.manage.
func (h *Handler) Register(mux web.Router) {
	mux.HandleFunc("GET /media/{id}", h.serveVariant(VariantWeb))
	mux.HandleFunc("GET /media/{id}/"+VariantThumbnail, h.serveVariant(VariantThumbnail))
	mux.HandleFunc("GET /media/{id}/"+VariantOriginal, h.serveVariant(VariantOriginal))

	requireAdmin := h.guard.RequireAdmin
	mux.HandleFunc("GET /admin/media", requireAdmin(h.showLibrary, PermView))
	mux.HandleFunc("POST /admin/media", requireAdmin(h.upload, PermUpload))
	mux.HandleFunc("GET /admin/media/{id}", requireAdmin(h.showItem, PermView))
	mux.HandleFunc("POST /admin/media/{id}/tags", requireAdmin(h.updateTags, PermView, PermManage))
	mux.HandleFunc("DELETE /admin/media/{id}", requireAdmin(h.deleteItem, PermView, PermManage))
}

// ---------- Delivery ----------

// serveVariant delivers a variant directly from the file system (incl. range requests).
// Responses are plain text instead of HTML pages – images are loaded by <img>
// and not displayed.
func (h *Handler) serveVariant(variant string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		info, err := h.library.GetFileInfo(r.Context(), r.PathValue("id"))
		if errors.Is(err, ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			h.log.Error("loading medium", "err", err)
			http.Error(w, messages.Text("common.internal_error"), http.StatusInternalServerError)
			return
		}

		// Open the file of the requested variant – if it is missing, that is an error in storage, not a user error
		storedVariant := info.StoredVariant(variant)
		contentType := info.ContentTypeOf(storedVariant)
		file, err := h.library.OpenFile(info, storedVariant)
		if err != nil {
			h.log.Error("media file missing", "id", info.ID, "variant", storedVariant, "err", err)
			http.NotFound(w, r)
			return
		}
		defer file.Close()
		fileStatus, err := file.Stat()
		if err != nil {
			http.Error(w, messages.Text("common.internal_error"), http.StatusInternalServerError)
			return
		}

		// Contents never change (new file = new ID) → cacheable permanently.
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("ETag", `"`+info.ID+"-"+storedVariant+`"`)
		if storedVariant == VariantOriginal {
			// When saving in the browser, suggest the original file name
			downloadName := strings.TrimSuffix(info.Filename, path.Ext(info.Filename)) + fileExtensions[contentType]
			w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": downloadName}))
		}
		http.ServeContent(w, r, "", fileStatus.ModTime(), file)
	}
}

// ---------- Upload ----------

// upload (POST /admin/media) accepts one or more images from the field "file".
//   - Media library (HTMX): toast + updated grid.
//   - Markdown editor of the articles (fetch): see EditorUpload.
func (h *Handler) upload(w http.ResponseWriter, r *http.Request) {
	if !web.IsHTMX(r) {
		h.editorUpload(w, r)
		return
	}

	// 1. Accept files (size limit in ParseUploads)
	uploadedFiles, err := ParseUploads(w, r)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	defer r.MultipartForm.RemoveAll()

	// 2. Process each file individually; collect errors per file instead of aborting
	currentUser := auth.CurrentUserFrom(r.Context())
	stored, rejected, _ := h.library.UploadAll(r.Context(), uploadedFiles, currentUser.ID, LogUploadError(h.log))

	// 3. Message + updated grid (new images are on page 1)
	message, allAccepted := UploadSummary(len(stored), rejected)
	kind := web.KindSuccess
	if !allAccepted {
		kind = web.KindError
	}
	web.Toast(w, kind, message)
	filter, _ := readFilter(r)
	filter.Offset = 0
	h.renderResults(w, r, filter)
}

// ---------- Media library ----------

// libraryData feeds the media library (fragment admin_media_results).
type libraryData struct {
	Query      string
	Tag        string
	OnlyUnused bool
	Tags       []TagCount
	Items      []Item
	Total      int
	web.Pagination
	CanUpload bool
}

// ImageCountText returns the hit count as text, e.g. "1 Bild" or "3 Bilder".
func (data libraryData) ImageCountText() string { return ImageCountText(data.Total) }

// readFilter reads the filter from the URL or – on upload via hx-include –
// from the form fields.
func readFilter(r *http.Request) (Filter, int) {
	page := web.PageNumber(r)
	return Filter{
		Query:      r.FormValue("q"),
		Tag:        r.FormValue("tag"),
		OnlyUnused: r.FormValue("only_unused") == "on",
		Limit:      itemsPerPage,
		Offset:     web.Offset(page, itemsPerPage),
	}, page
}

// loadLibraryData loads a result page including the tag list and page links.
func (h *Handler) loadLibraryData(r *http.Request, filter Filter) (libraryData, error) {
	items, total, err := h.library.List(r.Context(), auth.CurrentUserFrom(r.Context()), filter)
	if err != nil {
		return libraryData{}, err
	}
	tags, err := h.library.ListTags(r.Context())
	if err != nil {
		return libraryData{}, err
	}
	return libraryData{
		Query: filter.Query, Tag: filter.Tag, OnlyUnused: filter.OnlyUnused, Tags: tags,
		Items: items, Total: total,
		Pagination: web.NewPagination(filter.Offset/itemsPerPage+1, total, itemsPerPage, func(page int) string {
			return libraryURL(filter, page)
		}),
		CanUpload: auth.CurrentUserFrom(r.Context()).Can(PermUpload),
	}, nil
}

// libraryURL builds the address of a result page including the filter.
func libraryURL(filter Filter, page int) string {
	parameters := url.Values{"q": {filter.Query}, "tag": {filter.Tag}}
	if filter.OnlyUnused {
		parameters.Set("only_unused", "on")
	}
	return web.ListURL("/admin/media", parameters, page)
}

// renderResults renders only the grid (for HTMX).
func (h *Handler) renderResults(w http.ResponseWriter, r *http.Request, filter Filter) {
	data, err := h.loadLibraryData(r, filter)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.Partial(w, http.StatusOK, "admin_media_results", data)
}

// showLibrary (GET /admin/media) shows the media library; HTMX requests get only the grid.
func (h *Handler) showLibrary(w http.ResponseWriter, r *http.Request) {
	filter, _ := readFilter(r)
	if web.SelectPartial(w, r) {
		h.renderResults(w, r, filter)
		return
	}
	data, err := h.loadLibraryData(r, filter)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.Page(w, r, http.StatusOK, "admin_media", web.PageData{Title: messages.Text("media.admin_title"), MenuItem: "admin", AreaMenuItem: "media", Data: data})
}

// ---------- Detail ----------

// tagFormData feeds the tag form on the detail page (fragment admin_media_tags).
type tagFormData struct {
	Item      Item
	Value     string // input (unchanged on errors)
	Error     string
	AllTags   []TagCount
	CanManage bool
}

// itemPageData feeds the detail page of an image.
type itemPageData struct {
	Item      Item
	TagForm   tagFormData
	CanManage bool
}

// loadItem loads the image from the path; on errors the response is already written.
func (h *Handler) loadItem(w http.ResponseWriter, r *http.Request) (Item, bool) {
	item, err := h.library.GetItem(r.Context(), auth.CurrentUserFrom(r.Context()), r.PathValue("id"))
	if err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errItemMissing))
		return Item{}, false
	}
	return item, true
}

// newTagFormData assembles the data for the tag form (incl. suggestion list).
func (h *Handler) newTagFormData(r *http.Request, item Item, value, errorMessage string) (tagFormData, error) {
	allTags, err := h.library.ListTags(r.Context())
	if err != nil {
		return tagFormData{}, err
	}
	return tagFormData{
		Item: item, Value: value, Error: errorMessage, AllTags: allTags,
		CanManage: auth.CurrentUserFrom(r.Context()).Can(PermManage),
	}, nil
}

// showItem (GET /admin/media/{id}) shows preview, variants, tags and usages of an image.
func (h *Handler) showItem(w http.ResponseWriter, r *http.Request) {
	item, found := h.loadItem(w, r)
	if !found {
		return
	}
	tagForm, err := h.newTagFormData(r, item, item.ManualTagsText(), "")
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.Page(w, r, http.StatusOK, "admin_media_item", web.PageData{
		Title: item.Filename, MenuItem: "admin", AreaMenuItem: "media",
		Data: itemPageData{Item: item, TagForm: tagForm, CanManage: tagForm.CanManage},
	})
}

// updateTags (POST /admin/media/{id}/tags) replaces the manual tags. Invalid
// input stays in the field so that it can be corrected.
func (h *Handler) updateTags(w http.ResponseWriter, r *http.Request) {
	item, found := h.loadItem(w, r)
	if !found {
		return
	}
	// 1. Split input and save; on invalid input change nothing
	value := r.PostFormValue("tags")
	errorMessage := ""
	if tags, err := ParseTags(value); err != nil {
		errorMessage = err.Error()
	} else {
		// The image may be deleted between loading it and saving: 404 as well
		if err := h.library.SetManualTags(r.Context(), item.ID, tags); err != nil {
			h.render.Fail(w, r, web.TranslateStoreError(err, errItemMissing))
			return
		}
		if item, err = h.library.GetItem(r.Context(), auth.CurrentUserFrom(r.Context()), item.ID); err != nil {
			h.render.Fail(w, r, web.TranslateStoreError(err, errItemMissing))
			return
		}
		value = item.ManualTagsText() // show the cleaned-up spelling
	}

	// 2. Response: without HTMX redirect with flash, with HTMX the form again
	if !web.IsHTMX(r) {
		if errorMessage != "" {
			web.SetFlash(w, web.KindError, errorMessage)
		} else {
			web.SetFlash(w, web.KindSuccess, messages.Text("media.tags_saved"))
		}
		http.Redirect(w, r, "/admin/media/"+item.ID, http.StatusSeeOther)
		return
	}
	tagForm, err := h.newTagFormData(r, item, value, errorMessage)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	if errorMessage == "" {
		web.Toast(w, web.KindSuccess, messages.Text("media.tags_saved"))
	}
	h.render.Partial(w, http.StatusOK, "admin_media_tags", tagForm)
}

// deleteItem (DELETE /admin/media/{id}) deletes an unused image and goes back to the library; an image in
// use answers 409. If somebody else deletes it at the same moment, that is a success as well.
func (h *Handler) deleteItem(w http.ResponseWriter, r *http.Request) {
	item, found := h.loadItem(w, r)
	if !found {
		return
	}
	err := h.library.Delete(r.Context(), h.log, item.ID)
	if errors.Is(err, ErrInUse) {
		h.render.Error(w, r, http.StatusConflict, messages.TextWith("media.in_use", item.Filename))
		return
	}
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.TextWith("media.deleted", item.Filename))
	web.Redirect(w, r, "/admin/media")
}
