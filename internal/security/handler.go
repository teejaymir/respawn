// The page Admin → Sicherheit: warnings of published credentials and of an address that all visitors share, active blocks with "Entsperren" and the list of the incidents.

package security

import (
	"net/http"
	"net/url"
	"slices"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/internal/ratelimit"
	"respawn/web"
)

const (
	// pageURL is the address of the page.
	pageURL = "/admin/security"
	// incidentsPerPage is the number of incidents per page.
	incidentsPerPage = 50
	// maxListedBlocks bounds the list of blocks: an attack from many networks can cause thousands.
	// The latest come first, so somebody who was just blocked is always in it.
	maxListedBlocks = 200
)

// Handler serves the page.
type Handler struct {
	service *Service
	render  *web.Renderer
	guard   auth.Guard
}

// NewHandler creates the handler.
func NewHandler(service *Service, render *web.Renderer, guard auth.Guard) *Handler {
	return &Handler{service: service, render: render, guard: guard}
}

// Register registers the routes; both need admin.access and security.manage.
func (h *Handler) Register(mux web.Router) {
	mux.HandleFunc("GET "+pageURL, h.guard.RequireAdmin(h.showPage, PermManage))
	mux.HandleFunc("POST "+pageURL+"/blocks/{id}/unblock", h.guard.RequireAdmin(h.unblock, PermManage))
}

// ---------- Page data ----------

// incidentListData feeds the fragment admin_security_incidents.
type incidentListData struct {
	Incidents []incidentRow
	Total     int
	web.Pagination
}

// pageData feeds the page admin_security.
type pageData struct {
	KnownCredentials KnownCredentials // empty unless the viewer is an administrator
	SharedAddress    SharedAddress
	Blocks           []blockRow
	// HiddenBlockCount is how many blocks did not fit into the list.
	HiddenBlockCount int
	Kinds            []Kind // selection of the filter
	Kind             Kind   // selected kind, "" = all
	Incidents        incidentListData
}

// ---------- Page ----------

// showPage (GET /admin/security, parameters kind and page) shows the active blocks of this
// instance, the incidents and whether nearly everybody comes from the same address, administrators also which published credentials are
// in use. HTMX requests of filter and paging get only the incidents.
func (h *Handler) showPage(w http.ResponseWriter, r *http.Request) {
	kind := knownFilterKind(r.URL.Query().Get("kind"))
	blocks := h.service.activeBlocks()
	incidents, err := h.loadIncidents(r, kind, blocks)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	if web.SelectPartial(w, r) {
		h.render.Partial(w, http.StatusOK, "admin_security_incidents", incidents)
		return
	}
	listedBlocks := blocks[:min(len(blocks), maxListedBlocks)]
	blockRows, err := h.service.describeBlocks(r.Context(), listedBlocks)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	knownCredentials, err := h.service.KnownCredentials(r.Context(), auth.CurrentUserFrom(r.Context()))
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	sharedAddress, err := h.service.SharedAddress(r.Context())
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.AdminPage(w, r, http.StatusOK, "admin_security", messages.Text("security.title"), "security", pageData{
		KnownCredentials: knownCredentials, SharedAddress: sharedAddress, Blocks: blockRows, HiddenBlockCount: len(blocks) - len(listedBlocks),
		Kinds: filterKinds, Kind: kind, Incidents: incidents})
}

// knownFilterKind returns the requested kind if the page can filter by it, otherwise "" (all), so
// that no arbitrary input gets into links and query.
func knownFilterKind(requested string) Kind {
	if kind := Kind(requested); slices.Contains(filterKinds, kind) {
		return kind
	}
	return ""
}

// loadIncidents loads the requested page of the incidents with the links of the paging.
func (h *Handler) loadIncidents(r *http.Request, kind Kind, blocks []ratelimit.Block) (incidentListData, error) {
	page := web.PageNumber(r)
	incidents, total, err := h.service.listIncidents(r.Context(), kind, blocks, incidentsPerPage, web.Offset(page, incidentsPerPage))
	if err != nil {
		return incidentListData{}, err
	}
	return incidentListData{Incidents: incidents, Total: total, Pagination: web.NewPagination(page, total, incidentsPerPage, func(page int) string {
		return web.ListURL(pageURL, url.Values{"kind": {string(kind)}}, page)
	})}, nil
}

// ---------- Lifting a block ----------

// unblock (POST /admin/security/blocks/{id}/unblock) lifts an active block, records who did it and
// leads back to the page. 404 for a block that is over or an ID that never existed, 403 during an
// impersonation.
func (h *Handler) unblock(w http.ResponseWriter, r *http.Request) {
	if err := h.service.unblock(r.Context(), auth.CurrentUserFrom(r.Context()), r.PathValue("id")); err != nil {
		h.render.Fail(w, r, err)
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.Text("security.unblocked"))
	web.Redirect(w, r, pageURL)
}
