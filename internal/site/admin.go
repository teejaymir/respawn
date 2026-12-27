// Admin area "Darstellung": change page title and public address; upload a banner, choose it from the
// media library, set the alternative text or return to the placeholder;
// favicon (see favicon.go). The card "Theme-Ordner" on the same page comes from package theme, which
// imports this one; it is handed in as a function (see NewHandler).

package site

import (
	"errors"
	"log/slog"
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/web"
)

// AdminURL is the page of the area (also the target in the usage record of the media library, and
// the base of the actions of the theme folder in package theme).
const AdminURL = "/admin/settings/appearance"

// bannerPickerURL returns the results of the image picker for the banner as a fragment.
const bannerPickerURL = AdminURL + "/banner/picker"

// pickerPerPage: images per page in the image picker.
const pickerPerPage = 24

// Handler serves the admin areas "Darstellung" and "AGPL" (admin_source_link.go).
type Handler struct {
	settings *Settings
	library  *media.Library
	// loadThemeFolder returns the data of the card "Theme-Ordner" (theme.FolderSection)
	loadThemeFolder func() any
	render          *web.Renderer
	guard           auth.Guard
	log             *slog.Logger
}

// NewHandler creates the handler; library is needed for upload and image picker. loadThemeFolder gives the data
// of the card "Theme-Ordner" (theme.Handler), which the page only passes on to the template.
func NewHandler(settings *Settings, library *media.Library, loadThemeFolder func() any, render *web.Renderer, guard auth.Guard,
	log *slog.Logger) *Handler {
	return &Handler{settings: settings, library: library, loadThemeFolder: loadThemeFolder, render: render, guard: guard, log: log}
}

// Register registers the routes. All require admin.access and site.manage,
// uploading additionally media.upload. The public address is for administrators only: it is the
// base of the links in mails, whoever moves it receives their tokens. After each change the
// page is reloaded so that title, banner and favicon are immediately visible everywhere.
func (h *Handler) Register(mux web.Router) {
	requireManage := func(next http.HandlerFunc, permissions ...auth.Permission) http.HandlerFunc {
		return h.guard.RequireAdmin(next, append([]auth.Permission{PermManage}, permissions...)...)
	}
	mux.HandleFunc("GET "+AdminURL, requireManage(h.showAppearance))
	mux.HandleFunc("POST "+AdminURL+"/title", requireManage(h.updateSiteTitle))
	mux.HandleFunc("POST "+AdminURL+"/formats", requireManage(h.updateFormats))
	mux.HandleFunc("POST "+AdminURL+"/public-url", h.guard.RequireAdministrator(h.updatePublicURL, PermManage))

	mux.HandleFunc("GET "+bannerPickerURL, requireManage(h.showBannerPicker))
	mux.HandleFunc("POST "+AdminURL+"/banner/upload", requireManage(h.uploadBanner, media.PermUpload))
	mux.HandleFunc("POST "+AdminURL+"/banner/select", requireManage(h.selectBanner))
	mux.HandleFunc("POST "+AdminURL+"/banner/alt-text", requireManage(h.updateBannerAltText))
	mux.HandleFunc("DELETE "+AdminURL+"/banner", requireManage(h.removeBanner))

	mux.HandleFunc("POST "+AdminURL+"/favicon/upload", requireManage(h.uploadFavicon, media.PermUpload))
	mux.HandleFunc("POST "+AdminURL+"/favicon/select", requireManage(h.selectFavicon))
	mux.HandleFunc("DELETE "+AdminURL+"/favicon", requireManage(h.resetFavicon))
	mux.HandleFunc("GET /favicon.ico", h.redirectFaviconICO) // public

	h.registerSourceLinkRoutes(mux)
}

// ---------- Page ----------

// appearancePageData feeds the page "Darstellung".
type appearancePageData struct {
	SiteTitle        string
	DefaultSiteTitle string
	PublicURL        string
	// CanChangePublicURL: only administrators may save it; everybody else sees the field disabled.
	CanChangePublicURL bool
	Formats            web.Formats
	Banner             Banner
	BannerImage        *media.Item // current banner image; nil = placeholder
	BannerPicker       media.SinglePicker
	Favicon            faviconSectionData
	ThemeFolder        any // theme.FolderSection, for the fragment theme_folder
	CanUpload          bool
}

// showAppearance (GET /admin/settings/appearance) shows page title, favicon, banner and the theme
// folder including the options to change them.
func (h *Handler) showAppearance(w http.ResponseWriter, r *http.Request) {
	banner := h.settings.Banner()
	bannerImage, err := h.loadImage(r, banner.MediaID)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	bannerPicker, err := h.loadBannerPicker(r)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	faviconSection, err := h.loadFaviconSection(r)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	currentUser := auth.CurrentUserFrom(r.Context())
	h.render.Page(w, r, http.StatusOK, "admin_appearance", web.PageData{
		Title: messages.Text("site.admin_title"), MenuItem: "admin", AreaMenuItem: "appearance",
		Data: appearancePageData{
			SiteTitle: h.settings.SiteTitle(), DefaultSiteTitle: DefaultSiteTitle,
			PublicURL: h.settings.PublicURL(), CanChangePublicURL: currentUser.IsSuperuser(),
			Formats: h.settings.Formats(),
			Banner:  banner, BannerImage: bannerImage, BannerPicker: bannerPicker,
			Favicon:     faviconSection,
			ThemeFolder: h.loadThemeFolder(),
			CanUpload:   currentUser.Can(media.PermUpload),
		},
	})
}

// loadImage loads an image of the media library for display. An empty ID (no
// image chosen) or an image that no longer exists yields nil – the page
// then shows the default or placeholder.
func (h *Handler) loadImage(r *http.Request, mediaID string) (*media.Item, error) {
	if mediaID == "" {
		return nil, nil
	}
	item, err := h.library.GetItem(r.Context(), auth.CurrentUserFrom(r.Context()), mediaID)
	if errors.Is(err, media.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &item, nil
}

// ---------- Page title ----------

// updateSiteTitle (POST /admin/settings/appearance/title) saves the page title and
// reloads the page so that tab, footer and banner placeholder show it.
// Invalid titles: message (as a toast with HTMX).
func (h *Handler) updateSiteTitle(w http.ResponseWriter, r *http.Request) {
	if err := h.settings.SetSiteTitle(r.Context(), r.PostFormValue("title")); err != nil {
		h.render.Fail(w, r, err)
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.Text("site.title_saved"))
	web.Redirect(w, r, AdminURL)
}

// ---------- Public address ----------

// updatePublicURL (POST /admin/settings/appearance/public-url, field public_url, administrators
// only, otherwise 403) saves the public address of Respawn (empty = not set), logs who did it
// and reloads the page. Invalid addresses: message (as a toast with HTMX), nothing is saved.
func (h *Handler) updatePublicURL(w http.ResponseWriter, r *http.Request) {
	publicURL, err := h.settings.SetPublicURL(r.Context(), r.PostFormValue("public_url"))
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.log.Info("public address saved", append(auth.CurrentUserFrom(r.Context()).LogAttributes(), "public_url", publicURL)...)
	web.SetFlash(w, web.KindSuccess, messages.Text("site.public_url_saved"))
	web.Redirect(w, r, AdminURL)
}

// ---------- Date and number formats ----------

// updateFormats (POST /admin/settings/appearance/formats) saves the display formats from the
// fields date_format, time_format and decimal_separator and reloads the page.
// Unknown values: message (as a toast with HTMX).
func (h *Handler) updateFormats(w http.ResponseWriter, r *http.Request) {
	formats := web.Formats{
		Date:             r.PostFormValue("date_format"),
		Time:             r.PostFormValue("time_format"),
		DecimalSeparator: r.PostFormValue("decimal_separator"),
	}
	if err := h.settings.SetFormats(r.Context(), formats); err != nil {
		h.render.Fail(w, r, err)
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.Text("site.formats_saved"))
	web.Redirect(w, r, AdminURL)
}

// ---------- Banner ----------

// uploadBanner (POST /admin/settings/appearance/banner/upload) uploads an image into the
// media library and makes it the banner. With several files only the first counts.
func (h *Handler) uploadBanner(w http.ResponseWriter, r *http.Request) {
	uploaded, err := media.UploadFirst(h.library, w, r, auth.CurrentUserFrom(r.Context()).ID)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.applyBanner(w, r, uploaded.ID, messages.Text("site.banner_uploaded"))
}

// selectBanner (POST /admin/settings/appearance/banner/select) makes the chosen image of the
// media library (field "media_id") the banner.
func (h *Handler) selectBanner(w http.ResponseWriter, r *http.Request) {
	item, err := h.library.GetSelected(r.Context(), media.ReadSelectedID(r))
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.applyBanner(w, r, item.ID, messages.Text("site.banner_changed"))
}

// updateBannerAltText (POST /admin/settings/appearance/banner/alt-text) saves the
// alternative text (for screen readers and if the image does not load). The field
// saves on leaving, so the route only responds with a toast.
func (h *Handler) updateBannerAltText(w http.ResponseWriter, r *http.Request) {
	if err := h.settings.SetBannerAltText(r.Context(), r.PostFormValue("alt_text")); err != nil {
		h.render.Fail(w, r, err)
		return
	}
	web.Toast(w, web.KindSuccess, messages.Text("site.alt_text_saved"))
	w.WriteHeader(http.StatusOK)
}

// removeBanner (DELETE /admin/settings/appearance/banner) removes the banner image; afterwards
// the placeholder appears again. The image stays in the media library, but loses
// its auto tag "banner".
func (h *Handler) removeBanner(w http.ResponseWriter, r *http.Request) {
	h.applyBanner(w, r, "", messages.Text("site.banner_removed"))
}

// applyBanner sets the banner image (empty = placeholder) and reloads the page.
func (h *Handler) applyBanner(w http.ResponseWriter, r *http.Request, mediaID, successMessage string) {
	if err := h.settings.SetBannerImage(r.Context(), mediaID); err != nil {
		h.render.Fail(w, r, err)
		return
	}
	web.SetFlash(w, web.KindSuccess, successMessage)
	web.Redirect(w, r, AdminURL)
}

// ---------- Image picker for the banner ----------

// loadBannerPicker loads a page of the media library for the image picker
// (fragment media_single_picker; search, tag and page from the URL). The current
// banner is marked instead of offered.
func (h *Handler) loadBannerPicker(r *http.Request) (media.SinglePicker, error) {
	pickerPage, err := h.library.LoadPickerPage(r.Context(), media.ReadPickerRequest(r), pickerPerPage, bannerPickerURL, "banner-picker-results")
	if err != nil {
		return media.SinglePicker{}, err
	}
	return media.SinglePicker{
		PickerPage: pickerPage, Purpose: media.PickerPurposeBanner,
		SelectURL: AdminURL + "/banner/select", CurrentMediaID: h.settings.Banner().MediaID,
	}, nil
}

// showBannerPicker (GET /admin/settings/appearance/banner/picker) returns only the
// results of the image picker – after searching, choosing a tag or paging.
func (h *Handler) showBannerPicker(w http.ResponseWriter, r *http.Request) {
	bannerPicker, err := h.loadBannerPicker(r)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.Partial(w, http.StatusOK, "media_single_picker", bannerPicker)
}
