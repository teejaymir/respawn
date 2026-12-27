// Admin route of the manual synchronisation (Admin → Keycloak → "Jetzt abgleichen"). It lives
// here and not in internal/keycloak because keycloaksync imports keycloak, never the other way
// round (same pattern as credentials.TransferHandler).

package keycloaksync

import (
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/keycloak"
	"respawn/internal/messages"
	"respawn/web"
)

// syncPageURL is the admin page the action belongs to.
const syncPageURL = "/admin/settings/keycloak"

// Handler serves the manual synchronisation (permission keycloak.manage).
type Handler struct {
	service *Service
	render  *web.Renderer
	guard   auth.Guard
}

// NewHandler creates the handler.
func NewHandler(service *Service, render *web.Renderer, guard auth.Guard) *Handler {
	return &Handler{service: service, render: render, guard: guard}
}

// Register registers the route. It requires admin.access and keycloak.manage and is POST
// only, because it changes data in Keycloak (protected by the CSRF check of the server).
func (h *Handler) Register(mux web.Router) {
	mux.HandleFunc("POST "+syncPageURL+"/sync", h.guard.RequireAdmin(h.synchronizeNow, keycloak.PermManage))
}

// synchronizeNow (POST /admin/settings/keycloak/sync) runs a full synchronisation. HTMX gets the
// fragment keycloak_sync_report (status 200); without HTMX a flash message and a redirect.
// Switched off is 409, Keycloak not usable is 503.
func (h *Handler) synchronizeNow(w http.ResponseWriter, r *http.Request) {
	report, err := h.service.SynchronizeNow(r.Context(), auth.CurrentUserFrom(r.Context()))
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	if web.IsHTMX(r) {
		run, _ := h.service.LastSyncRun()
		h.render.Partial(w, http.StatusOK, "keycloak_sync_report", &run)
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.TextWith("keycloaksync.sync_done", report))
	web.Redirect(w, r, syncPageURL)
}
