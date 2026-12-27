// Package management is the entry of the management area (/management): the place where the
// orga writes news and circular mails and runs events (with attendees, payments, team planning and tournaments),
// tournament templates, locations, support tickets and sponsors. The pages themselves live in
// their feature packages (news, circulars, events, tournaments, locations, support, sponsors …) under
// /management/… and are protected with auth.Guard.RequireManagement (management.access plus
// the feature permission). This package only owns the start route, which forwards to the first page of the
// area the user may open. It imports no feature package: internal/server hands it the entries of the side menu.
package management

import (
	"net/http"

	"respawn/internal/auth"
	"respawn/web"
)

// Handler serves the start route of the management area.
type Handler struct {
	guard auth.Guard
	// pages are the pages of the area in the order of the side menu, with the permissions they need.
	pages []web.MenuEntry
}

// NewHandler creates the handler of the management area. pages: see Handler.
func NewHandler(guard auth.Guard, pages []web.MenuEntry) *Handler {
	return &Handler{guard: guard, pages: pages}
}

// Register registers GET /management (management.access, no feature permission).
func (h *Handler) Register(mux web.Router) {
	mux.HandleFunc("GET /management", h.guard.RequireManagement(h.redirectToFirstPage))
}

// redirectToFirstPage (GET /management, management.access) forwards to the first page of the
// area the user may open, with HTMX via HX-Redirect. Without any feature permission the area is
// empty, so the answer is the guard's 403 page instead of an empty menu.
func (h *Handler) redirectToFirstPage(w http.ResponseWriter, r *http.Request) {
	pageURL, hasPage := h.FirstPageURL(web.NewViewer(auth.CurrentUserFrom(r.Context())))
	if !hasPage {
		h.guard.Forbidden(w, r)
		return
	}
	web.Redirect(w, r, pageURL)
}

// FirstPageURL returns the address of the first page the viewer may open, by the same rule that shows
// its link in the side menu (web.MenuEntry.IsVisibleTo); hasPage is false if there is none. It is
// exported for the test in internal/server that checks the real menu against it.
func (h *Handler) FirstPageURL(viewer *web.Viewer) (pageURL string, hasPage bool) {
	for _, page := range h.pages {
		if page.IsVisibleTo(viewer) {
			return page.URL, true
		}
	}
	return "", false
}
