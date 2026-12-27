// Favicon: upload (only here, not in the media library), selection from the
// previous favicons (tag "favicon"), reset and /favicon.ico.

package site

import (
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/web"
)

// maxFaviconChoices: at most this many previous favicons are shown in the selection.
const maxFaviconChoices = 60

// faviconSectionData feeds the section "Favicon" of the page "Darstellung".
type faviconSectionData struct {
	Favicon      Favicon
	FaviconImage *media.Item  // active favicon in the media library; nil = default
	Choices      []media.Item // all images with tag "favicon"
	SizePixels   int          // edge length of uploaded favicons
}

// loadFaviconSection loads the active favicon and the selection (only tag "favicon").
func (h *Handler) loadFaviconSection(r *http.Request) (faviconSectionData, error) {
	favicon := h.settings.Favicon()
	faviconImage, err := h.loadImage(r, favicon.MediaID)
	if err != nil {
		return faviconSectionData{}, err
	}
	choices, _, err := h.library.List(r.Context(), auth.CurrentUserFrom(r.Context()), media.Filter{Tag: media.TagFavicon, Limit: maxFaviconChoices})
	if err != nil {
		return faviconSectionData{}, err
	}
	return faviconSectionData{Favicon: favicon, FaviconImage: faviconImage, Choices: choices, SizePixels: media.FaviconSize}, nil
}

// uploadFavicon (POST /admin/settings/appearance/favicon/upload) processes an image into a
// favicon (square, media.FaviconSize px, PNG, one file) and activates it.
func (h *Handler) uploadFavicon(w http.ResponseWriter, r *http.Request) {
	uploadedFiles, err := media.ParseUploads(w, r)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	defer r.MultipartForm.RemoveAll()

	uploaded, err := h.library.UploadFavicon(r.Context(), uploadedFiles[0], auth.CurrentUserFrom(r.Context()).ID)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.applyFavicon(w, r, Favicon{MediaID: uploaded.ID, ImageURL: uploaded.URL}, messages.Text("site.favicon_uploaded"))
}

// selectFavicon (POST /admin/settings/appearance/favicon/select) activates the chosen
// image (field "media_id"). Only images with tag "favicon" are allowed – others
// are mostly not square and look distorted or tiny in the tab.
func (h *Handler) selectFavicon(w http.ResponseWriter, r *http.Request) {
	item, err := h.library.GetSelected(r.Context(), media.ReadSelectedID(r))
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	if !item.HasTag(media.TagFavicon) {
		h.render.Error(w, r, http.StatusUnprocessableEntity, messages.Text("site.favicon_tag_required"))
		return
	}
	// Real favicons deliver their one square file (the original), other images their thumbnail.
	h.applyFavicon(w, r, Favicon{MediaID: item.ID, ImageURL: item.ThumbnailURL()}, messages.Text("site.favicon_changed"))
}

// resetFavicon (DELETE /admin/settings/appearance/favicon) returns to the default favicon.
func (h *Handler) resetFavicon(w http.ResponseWriter, r *http.Request) {
	h.applyFavicon(w, r, Favicon{}, messages.Text("site.favicon_reset"))
}

// applyFavicon saves the favicon and reloads the page (the browser then shows the new favicon in the tab).
func (h *Handler) applyFavicon(w http.ResponseWriter, r *http.Request, favicon Favicon, successMessage string) {
	if err := h.settings.SetFavicon(r.Context(), favicon); err != nil {
		h.render.Fail(w, r, err)
		return
	}
	web.SetFlash(w, web.KindSuccess, successMessage)
	web.Redirect(w, r, AdminURL)
}

// redirectFaviconICO (GET /favicon.ico) redirects to the current favicon.
// Browsers often request this address directly, even without <link rel="icon"> –
// and then expect a raster image, hence the PNG instead of the SVG.
func (h *Handler) redirectFaviconICO(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-cache") // so that the new one shows immediately after a change
	http.Redirect(w, r, h.settings.Favicon().PNGURL(), http.StatusFound)
}
