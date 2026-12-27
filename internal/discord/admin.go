// Admin area "Discord": the page, the checklist that asks Discord whether it all works, and the button that
// switches the intent on. The setup steps (bot token, server, login with Discord, announcements, roles,
// activation) are in admin_steps.go.

package discord

import (
	"errors"
	"log/slog"
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// adminURL is the page of the area; every step posts to a route below it.
const adminURL = "/admin/settings/discord"

// Handler serves the admin area "Discord" (permission discord.manage).
type Handler struct {
	service *Service
	render  *web.Renderer
	guard   auth.Guard
	log     *slog.Logger
}

// NewHandler creates the handler.
func NewHandler(service *Service, render *web.Renderer, guard auth.Guard, log *slog.Logger) *Handler {
	return &Handler{service: service, render: render, guard: guard, log: log}
}

// Register registers the routes. All require admin.access and discord.manage. Bot, server, client
// secret and channels are for administrators only: they decide which server and which channel
// gets the messages, ticket data included. The rest (roles, switch, banner) stays with the
// permission.
func (h *Handler) Register(mux web.Router) {
	mux.HandleFunc("GET "+adminURL, h.guard.RequireAdmin(h.showPage, PermManage))
	mux.HandleFunc("GET "+adminURL+"/checks", h.guard.RequireAdmin(h.showChecks, PermManage))
	mux.HandleFunc("POST "+adminURL+"/bot", h.guard.RequireAdministrator(h.saveBot, PermManage))
	mux.HandleFunc("POST "+adminURL+"/server", h.guard.RequireAdministrator(h.saveGuild, PermManage))
	mux.HandleFunc("POST "+adminURL+"/login", h.guard.RequireAdministrator(h.saveLogin, PermManage))
	mux.HandleFunc("POST "+adminURL+"/options", h.guard.RequireAdministrator(h.saveOptions, PermManage))
	mux.HandleFunc("POST "+adminURL+"/server-card", h.guard.RequireAdmin(h.saveServerCard, PermManage))
	mux.HandleFunc("POST "+adminURL+"/activation", h.guard.RequireAdmin(h.saveActivation, PermManage))
	mux.HandleFunc("POST "+adminURL+"/intent", h.guard.RequireAdmin(h.enableIntent, PermManage))
	mux.HandleFunc("POST "+adminURL+"/roles", h.guard.RequireAdmin(h.saveRoleMappings, PermManage))
	mux.HandleFunc("POST "+adminURL+"/roles/{id}/create", h.guard.RequireAdmin(h.createDiscordRole, PermManage))
}

// ---------- Page data ----------

// checksData feeds the checklist fragment.
type checksData struct {
	Checks []Check
}

// pageData feeds the page and the fragments of the steps.
type pageData struct {
	SetupPage
	Errors map[string]string
	// Checks is set when the checklist is rendered as part of the whole page (request
	// without HTMX); otherwise the page loads it separately.
	Checks *checksData
}

// loadPage loads what the page shows to the user of the request.
func (h *Handler) loadPage(r *http.Request) pageData {
	return pageData{SetupPage: h.service.LoadSetup(r.Context(), auth.CurrentUserFrom(r.Context()))}
}

// roleMappingRow is one line of step 6: a Respawn role, the Discord role chosen for it and
// what the page warns about.
type roleMappingRow struct {
	Role          auth.Role
	FieldName     string // discord_role_id_<role ID>
	DiscordRoleID string // "" = not transferred
	// IsUnknownInDiscord: a role is chosen that Discord does not offer (any more) – deleted,
	// managed or never existing.
	IsUnknownInDiscord bool
	// IsAboveBot: the bot cannot assign the chosen role (at or above its highest role).
	IsAboveBot bool
	// HasAdministrativePermissions: the chosen role has one of the administrativePermissions.
	HasAdministrativePermissions bool
	Error                        string
}

// RoleRows builds the lines of step 6 from the Respawn roles, the chosen Discord roles
// (stored or entered), the server's roles and the field errors.
func (data pageData) RoleRows() []roleMappingRow {
	assignableRoles := data.AssignableRoles()
	rows := make([]roleMappingRow, 0, len(data.RespawnRoles))
	for _, role := range data.RespawnRoles {
		row := roleMappingRow{Role: role, FieldName: RoleFieldName(role.ID), DiscordRoleID: data.Values.DiscordRoleIDs[role.ID],
			Error: data.Errors[RoleFieldName(role.ID)]}
		if row.DiscordRoleID != "" {
			discordRole, isAssignable := findRole(assignableRoles, row.DiscordRoleID)
			row.IsUnknownInDiscord = !isAssignable
			row.IsAboveBot = isAssignable && IsAboveBot(discordRole, data.BotTopPosition)
			row.HasAdministrativePermissions = isAssignable && HasAdministrativePermissions(discordRole)
		}
		rows = append(rows, row)
	}
	return rows
}

// renderPage renders the whole page.
func (h *Handler) renderPage(w http.ResponseWriter, r *http.Request, status int, data pageData) {
	h.render.AdminPage(w, r, status, "admin_discord", messages.Text("discord.admin_title"), "discord", data)
}

// ---------- Page and checklist ----------

// showPage (GET /admin/settings/discord) shows the setup steps; the checklist loads separately.
func (h *Handler) showPage(w http.ResponseWriter, r *http.Request) {
	h.renderPage(w, r, http.StatusOK, h.loadPage(r))
}

// showChecks (GET /admin/settings/discord/checks) runs the checklist (read-only Discord calls).
// HTMX (hx-trigger="load" on the page): only the fragment discord_checks; without HTMX
// the whole page with the checklist filled in.
func (h *Handler) showChecks(w http.ResponseWriter, r *http.Request) {
	checks := &checksData{Checks: h.service.RunChecks(r.Context())}
	if web.IsPartial(r) {
		h.render.Partial(w, http.StatusOK, "discord_checks", checks)
		return
	}
	data := h.loadPage(r)
	data.Checks = checks
	h.renderPage(w, r, http.StatusOK, data)
}

// enableIntent (POST /admin/settings/discord/intent) switches the Server Members Intent on; a bot
// that Discord took offline with 4014 then connects again by itself.
// Success: HTMX gets a toast and the refreshed checklist fragment, without HTMX a flash
// and a redirect to the page. Discord refusing (403, e.g. a bot on 100 or more servers
// needs Discord's verification) or being unreachable: an error message.
func (h *Handler) enableIntent(w http.ResponseWriter, r *http.Request) {
	// 1. Ask Discord to switch it on (wakes the gateway runner, see Service.EnableGuildMembersIntent)
	err := h.service.EnableGuildMembersIntent(r.Context(), auth.CurrentUserFrom(r.Context()))
	if errors.Is(err, ErrForbidden) {
		h.log.Warn("discord refused to enable the server members intent", "error", err)
		h.render.Fail(w, r, &web.UserError{Status: http.StatusConflict, Message: messages.Text("discord.intent_forbidden")})
		return
	}
	if err != nil {
		h.render.Fail(w, r, h.userFacingError(err))
		return
	}

	// 2. Show the result
	if web.IsPartial(r) {
		web.Toast(w, web.KindSuccess, messages.Text("discord.intent_enabled"))
		h.render.Partial(w, http.StatusOK, "discord_checks", &checksData{Checks: h.service.RunChecks(r.Context())})
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.Text("discord.intent_enabled"))
	web.Redirect(w, r, adminURL)
}
