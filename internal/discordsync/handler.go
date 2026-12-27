// Admin route of the manual synchronisation (Admin → Discord → "Jetzt abgleichen"). It lives
// here and not in internal/discord because discordsync imports discord, never the other way
// round (same pattern as keycloaksync.Handler).

package discordsync

import (
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/discord"
	"respawn/internal/messages"
	"respawn/web"
)

// syncPageURL is the admin page the action belongs to.
const syncPageURL = "/admin/settings/discord"

// Handler serves the manual synchronisation (permission discord.manage).
type Handler struct {
	service *Service
	render  *web.Renderer
	guard   auth.Guard
}

// NewHandler creates the handler.
func NewHandler(service *Service, render *web.Renderer, guard auth.Guard) *Handler {
	return &Handler{service: service, render: render, guard: guard}
}

// Register registers the route. It requires admin.access and discord.manage and is POST
// only, because it changes roles in Discord (protected by the CSRF check of the server).
func (h *Handler) Register(mux web.Router) {
	mux.HandleFunc("POST "+syncPageURL+"/sync", h.guard.RequireAdmin(h.synchronizeNow, discord.PermManage))
}

// synchronizeNow (POST /admin/settings/discord/sync) runs a full synchronisation. HTMX gets the
// fragment discord_sync_report (status 200); without HTMX a flash message and a redirect.
// Connection switched off is 409, Discord not usable is 503.
func (h *Handler) synchronizeNow(w http.ResponseWriter, r *http.Request) {
	report, err := h.service.SynchronizeNow(r.Context(), auth.CurrentUserFrom(r.Context()))
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	if web.IsPartial(r) {
		run, _ := h.service.LastSyncRun()
		h.render.Partial(w, http.StatusOK, "discord_sync_report", &run)
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.TextWith("discordsync.sync_done", report))
	web.Redirect(w, r, syncPageURL)
}
