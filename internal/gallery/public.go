// Public gallery: album overview, album grid and single image view.
// Visible to everyone; whoever has gallery.manage also sees drafts.

package gallery

import (
	"fmt"
	"log/slog"
	"net/http"
	"strconv"

	"respawn/internal/auth"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/web"
)

// errAlbumNotFound is the message when an album or image does not (or no longer)
// exist or is not visible (as a draft).
var errAlbumNotFound = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("gallery.not_found")}

// Handler serves the public gallery and (in admin.go) its management.
type Handler struct {
	service *Service
	library *media.Library
	render  *web.Renderer
	guard   auth.Guard
	log     *slog.Logger
}

// NewHandler creates the handler; library is needed for the image picker and the upload into the album.
func NewHandler(service *Service, library *media.Library, render *web.Renderer, guard auth.Guard, log *slog.Logger) *Handler {
	return &Handler{service: service, library: library, render: render, guard: guard, log: log}
}

// Register registers the routes. Viewing is public; management requires
// admin.access and gallery.manage, direct upload additionally media.upload.
func (h *Handler) Register(mux web.Router) {
	mux.HandleFunc("GET /gallery", h.showOverview)
	mux.HandleFunc("GET /gallery/{id}", h.showAlbum)
	mux.HandleFunc("GET /gallery/{id}/{number}", h.showPhoto)

	requireManage := func(next http.HandlerFunc, permissions ...auth.Permission) http.HandlerFunc {
		return h.guard.RequireAdmin(next, append([]auth.Permission{PermManage}, permissions...)...)
	}
	mux.HandleFunc("GET /admin/gallery", requireManage(h.listAlbums))
	mux.HandleFunc("GET /admin/gallery/new", requireManage(h.showNewForm))
	mux.HandleFunc("POST /admin/gallery", requireManage(h.createAlbum))
	mux.HandleFunc("GET /admin/gallery/{id}", requireManage(h.showAlbumEditor))
	mux.HandleFunc("POST /admin/gallery/{id}", requireManage(h.updateAlbum))
	mux.HandleFunc("DELETE /admin/gallery/{id}", requireManage(h.deleteAlbum))

	mux.HandleFunc("GET /admin/gallery/{id}/picker", requireManage(h.showImagePicker))
	mux.HandleFunc("POST /admin/gallery/{id}/items", requireManage(h.addSelectedImages))
	mux.HandleFunc("POST /admin/gallery/{id}/upload", requireManage(h.uploadImages, media.PermUpload))
	mux.HandleFunc("POST /admin/gallery/{id}/order", requireManage(h.saveOrder))
	mux.HandleFunc("POST /admin/gallery/{id}/items/{mediaID}/move", requireManage(h.moveItem))
	mux.HandleFunc("POST /admin/gallery/{id}/items/{mediaID}/cover", requireManage(h.setCover))
	mux.HandleFunc("POST /admin/gallery/{id}/items/{mediaID}/caption", requireManage(h.updateCaption))
	mux.HandleFunc("DELETE /admin/gallery/{id}/items/{mediaID}", requireManage(h.removeItem))
}

// canManage reports whether the caller may manage the gallery (then also sees drafts).
func canManage(r *http.Request) bool {
	return auth.CurrentUserFrom(r.Context()).Can(PermManage)
}

// overviewData feeds the album overview.
type overviewData struct {
	Albums    []Album
	CanManage bool
}

// showOverview (GET /gallery) shows all published albums with cover image.
// Empty albums are only visible to the editorial team – for everyone else there would be nothing to see.
func (h *Handler) showOverview(w http.ResponseWriter, r *http.Request) {
	albums, err := h.service.ListVisible(r.Context(), auth.CurrentUserFrom(r.Context()))
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.Page(w, r, http.StatusOK, "gallery_index", web.PageData{
		Title: messages.Text("gallery.title"), MenuItem: "gallery",
		Data: overviewData{Albums: albums, CanManage: canManage(r)},
	})
}

// albumPageData feeds the album page.
type albumPageData struct {
	Album     Album
	Items     []Item
	CanManage bool
}

// showAlbum (GET /gallery/{id}) shows all images of an album as a grid.
func (h *Handler) showAlbum(w http.ResponseWriter, r *http.Request) {
	album, items, found := h.loadVisibleAlbum(w, r)
	if !found {
		return
	}
	h.render.Page(w, r, http.StatusOK, "gallery_album", web.PageData{
		Title: album.Title, MenuItem: "gallery",
		Data: albumPageData{Album: album, Items: items, CanManage: canManage(r)},
	})
}

// photoPageData feeds the single image view; PreviousURL and NextURL are
// empty at the start or end respectively.
type photoPageData struct {
	Album       Album
	Item        Item
	Number      int // from 1
	Total       int
	AlbumURL    string
	PreviousURL string
	NextURL     string
}

// showPhoto (GET /gallery/{id}/{number}) shows the image at position number (from 1)
// large with caption, back/forward and link to the original. Its own address
// per image, so that images can be linked and the browser's back button
// works.
func (h *Handler) showPhoto(w http.ResponseWriter, r *http.Request) {
	album, items, found := h.loadVisibleAlbum(w, r)
	if !found {
		return
	}
	number, err := strconv.Atoi(r.PathValue("number"))
	if err != nil || number < 1 || number > len(items) {
		h.render.Fail(w, r, errAlbumNotFound)
		return
	}

	albumURL := fmt.Sprintf("/gallery/%d", album.ID)
	data := photoPageData{Album: album, Item: items[number-1], Number: number, Total: len(items), AlbumURL: albumURL}
	if number > 1 {
		data.PreviousURL = fmt.Sprintf("%s/%d", albumURL, number-1)
	}
	if number < len(items) {
		data.NextURL = fmt.Sprintf("%s/%d", albumURL, number+1)
	}
	h.render.Page(w, r, http.StatusOK, "gallery_photo", web.PageData{
		Title: messages.TextWith("gallery.photo_title", map[string]any{"Title": album.Title, "Number": number}), MenuItem: "gallery", Data: data,
	})
}

// loadVisibleAlbum loads album and images from the path. Drafts exist only for
// the editorial team – everyone else gets 404. On errors the response is
// already written.
func (h *Handler) loadVisibleAlbum(w http.ResponseWriter, r *http.Request) (Album, []Item, bool) {
	albumID, found := web.PathID(r, "id")
	if !found {
		h.render.Fail(w, r, errAlbumNotFound)
		return Album{}, nil, false
	}
	album, items, err := h.service.GetVisible(r.Context(), auth.CurrentUserFrom(r.Context()), albumID)
	if err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errAlbumNotFound))
		return Album{}, nil, false
	}
	return album, items, true
}
