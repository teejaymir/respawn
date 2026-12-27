// HTTP: management of the sponsors in the management area – routes, list, page and deletion. The form is in
// admin_form.go, the logo in admin_logo.go, the levels in admin_levels.go.

package sponsors

import (
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"

	"respawn/internal/auth"
	"respawn/internal/markdown"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/web"
)

// sponsorListURL is the list of sponsors.
const sponsorListURL = "/management/sponsors"

// Routes of the Markdown editor of the info text: live preview and image upload.
const (
	editorPreviewURL = "/management/sponsors/preview"
	editorUploadURL  = "/management/sponsors/upload"
)

// errSponsorNotFound is the answer to an unknown or deleted sponsor.
var errSponsorNotFound = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("sponsors.not_found")}

// Handler serves the sponsor management (permission sponsors.manage).
type Handler struct {
	service *Service
	library *media.Library
	render  *web.Renderer
	guard   auth.Guard
	log     *slog.Logger
}

// NewHandler creates the handler; library is needed for logo uploads and the logo picker.
func NewHandler(service *Service, library *media.Library, render *web.Renderer, guard auth.Guard, log *slog.Logger) *Handler {
	return &Handler{service: service, library: library, render: render, guard: guard, log: log}
}

// Register registers the routes. All require management.access + sponsors.manage
// (uploading the logo or an image of the info text additionally media.upload).
func (h *Handler) Register(mux web.Router) {
	requireManage := func(next http.HandlerFunc, permissions ...auth.Permission) http.HandlerFunc {
		return h.guard.RequireManagement(next, append([]auth.Permission{PermManage}, permissions...)...)
	}
	mux.HandleFunc("GET /management/sponsors", requireManage(h.listSponsors))
	mux.HandleFunc("GET /management/sponsors/new", requireManage(h.showNewSponsorForm))
	mux.HandleFunc("POST /management/sponsors", requireManage(h.createSponsor))
	// the fixed paths take precedence over /management/sponsors/{id}
	mux.HandleFunc("POST "+editorPreviewURL, requireManage(web.MarkdownPreview("info")))
	mux.HandleFunc("POST "+editorUploadURL, requireManage(media.EditorUpload(h.library, h.log), media.PermUpload))
	mux.HandleFunc("GET /management/sponsors/{id}", requireManage(h.showSponsor))
	mux.HandleFunc("GET /management/sponsors/{id}/edit", requireManage(h.showEditSponsorForm))
	mux.HandleFunc("POST /management/sponsors/{id}", requireManage(h.updateSponsor))
	mux.HandleFunc("DELETE /management/sponsors/{id}", requireManage(h.deleteSponsor))
	// Logo
	mux.HandleFunc("GET /management/sponsors/{id}/picker", requireManage(h.showLogoPicker))
	mux.HandleFunc("POST /management/sponsors/{id}/logo/upload", requireManage(h.uploadLogo, media.PermUpload))
	mux.HandleFunc("POST /management/sponsors/{id}/logo/select", requireManage(h.selectLogo))
	mux.HandleFunc("DELETE /management/sponsors/{id}/logo", requireManage(h.removeLogo))
	// Levels under their own address (like /management/tournament-templates): under
	// /management/sponsors/levels/{id} DELETE collided with …/{id}/logo – both
	// patterns match /management/sponsors/levels/logo, neither is more specific, and
	// ServeMux aborts at startup.
	mux.HandleFunc("GET /management/sponsor-levels", requireManage(h.listLevels))
	mux.HandleFunc("POST /management/sponsor-levels", requireManage(h.createLevel))
	mux.HandleFunc("POST /management/sponsor-levels/{id}", requireManage(h.updateLevel))
	mux.HandleFunc("DELETE /management/sponsor-levels/{id}", requireManage(h.deleteLevel))
}

// ---------- List ----------

// statusTab is a filter tab above the list.
type statusTab struct {
	Status     string
	Label      string
	URL        string
	IsSelected bool
}

// sponsorListData feeds the list (management_sponsors, fragment admin_sponsors_results).
type sponsorListData struct {
	Status   string
	Query    string
	Tabs     []statusTab
	Sponsors []Sponsor
}

// listSponsors (GET /management/sponsors?status=active|inactive|all&q=…) shows the
// sponsors for the filter (default: active) with search; HTMX requests of the search
// get only the results table.
func (h *Handler) listSponsors(w http.ResponseWriter, r *http.Request) {
	// 1. Read the filter from the URL; an unknown status shows the active ones
	filter := ListFilter{Status: r.FormValue("status"), Query: r.FormValue("q")}
	if filter.Status != StatusInactive && filter.Status != StatusAll {
		filter.Status = StatusActive
	}

	// 2. Load
	sponsorsInFilter, err := h.service.List(r.Context(), filter)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	data := sponsorListData{Status: filter.Status, Query: filter.Query, Sponsors: sponsorsInFilter}
	for _, tab := range []statusTab{{Status: StatusActive, Label: messages.Text("sponsors.tab_active")}, {Status: StatusInactive, Label: messages.Text("sponsors.tab_inactive")},
		{Status: StatusAll, Label: messages.Text("sponsors.tab_all")}} {
		tab.URL = listURL(tab.Status, filter.Query)
		tab.IsSelected = tab.Status == filter.Status
		data.Tabs = append(data.Tabs, tab)
	}

	// 3. With HTMX only the table
	if web.SelectPartial(w, r) {
		h.render.Partial(w, http.StatusOK, "admin_sponsors_results", data)
		return
	}
	h.render.ManagementPage(w, r, http.StatusOK, "management_sponsors", messages.Text("sponsors.admin_title"), "sponsors", data)
}

// listURL builds the address of the list with filter and search.
func listURL(status, query string) string {
	parameters := url.Values{"q": {query}}
	if status != StatusActive {
		parameters.Set("status", status)
	}
	return web.ListURL(sponsorListURL, parameters, 1)
}

// ---------- Page of a sponsor ----------

// sponsorPageData feeds the page of a sponsor (management_sponsor).
type sponsorPageData struct {
	Sponsor    Sponsor
	InfoHTML   template.HTML // rendered info text
	LogoPicker media.SinglePicker
	CanUpload  bool
}

// loadSponsor loads the sponsor from the path; on errors the response is
// already written.
func (h *Handler) loadSponsor(w http.ResponseWriter, r *http.Request) (Sponsor, bool) {
	return web.LoadByPathID(h.render, w, r, "id", errSponsorNotFound, h.service.Get)
}

// showSponsor (GET /management/sponsors/{id}) shows all details of a sponsor:
// logo (with selection/upload), level, status, website, info text, contact,
// internal notes and deletion.
func (h *Handler) showSponsor(w http.ResponseWriter, r *http.Request) {
	sponsor, found := h.loadSponsor(w, r)
	if !found {
		return
	}
	logoPicker, err := h.loadLogoPicker(r, sponsor)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.ManagementPage(w, r, http.StatusOK, "management_sponsor", sponsor.Name, "sponsors", sponsorPageData{
		Sponsor:    sponsor,
		InfoHTML:   markdown.Render(sponsor.Info),
		LogoPicker: logoPicker,
		CanUpload:  auth.CurrentUserFrom(r.Context()).Can(media.PermUpload),
	})
}

// ---------- Delete ----------

// deleteSponsor (DELETE /management/sponsors/{id}) deletes a sponsor including its
// usages in the media library. From the page (?from=page) it goes with flash
// to the list; in the list only the row disappears (empty response, toast).
func (h *Handler) deleteSponsor(w http.ResponseWriter, r *http.Request) {
	sponsor, found := h.loadSponsor(w, r)
	if !found {
		return
	}
	err := h.service.Delete(r.Context(), sponsor.ID)
	// Already deleted (e.g. second tab): the goal is reached, so no error
	if err != nil && !errors.Is(err, ErrNotFound) {
		h.render.Fail(w, r, err)
		return
	}
	message := messages.TextWith("sponsors.deleted", sponsor.Name)
	if r.URL.Query().Get("from") == "page" {
		web.SetFlash(w, web.KindSuccess, message)
		web.Redirect(w, r, sponsorListURL)
		return
	}
	web.Toast(w, web.KindSuccess, message)
	w.WriteHeader(http.StatusOK)
}

// ---------- Helper functions ----------

// managementSponsorURL is the page of a sponsor in the management (also the target in the usage record).
func managementSponsorURL(sponsorID int64) string {
	return fmt.Sprintf("/management/sponsors/%d", sponsorID)
}
