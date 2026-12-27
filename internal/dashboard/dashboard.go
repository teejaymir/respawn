// Package dashboard provides the personal page "Meine LAN" (/dashboard): everything a
// participant needs during a LAN party in one view – status in the event, own seat, own
// tournaments with the next match, free tokens, own shifts (orga) and open support tickets.
// The site shows information for everybody; this page shows only what concerns the viewer.
//
// The package has no data of its own and no table: like internal/home it assembles building
// blocks of other areas (events, seats, tournaments, teamplan, support) for the logged-in
// viewer. The cards are plain information with links – every action (reporting a result,
// picking a seat, answering a ticket) stays on its own page, so the template has no forms and
// stays safe for theme folders.
//
// The page refreshes itself with HTMX every 30 seconds (hx-trigger "every 30s"), so a changed
// match time or a new assignment shows up without reloading.
//
// The service (service.go) loads the cards, which are built in cards.go; the page is here.
package dashboard

import (
	"net/http"
	"time"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// Handler serves the personal page.
type Handler struct {
	service *Service
	render  *web.Renderer
	guard   auth.Guard
}

// NewHandler creates the handler.
func NewHandler(service *Service, render *web.Renderer, guard auth.Guard) *Handler {
	return &Handler{service: service, render: render, guard: guard}
}

// Register registers the page; it needs a login but no permission.
func (h *Handler) Register(mux web.Router) {
	mux.HandleFunc("GET /dashboard", h.guard.Require(h.showDashboard))
}

// showDashboard (GET /dashboard, login required) shows the personal page. HTMX requests (the
// 30-second refresh) get only the fragment dashboard_content, everything else the whole page.
func (h *Handler) showDashboard(w http.ResponseWriter, r *http.Request) {
	// 1. Which answer: page or fragment
	isFragment := web.SelectPartial(w, r)

	// 2. Put the cards together for the logged-in viewer
	data, err := h.service.Load(r.Context(), auth.CurrentUserFrom(r.Context()), time.Now())
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}

	// 3. Render
	if isFragment {
		h.render.Partial(w, http.StatusOK, "dashboard_content", data)
		return
	}
	h.render.Page(w, r, http.StatusOK, "dashboard", web.PageData{Title: messages.Text("dashboard.page_title"),
		MenuItem: "dashboard", Data: data})
}
