// Package admin contains the admin area for users, roles & permissions and the
// overview page (news, media etc. have their own packages).
//
// Basic rule against privilege escalation: someone who is not an administrator can only
// grant permissions and roles they hold themselves, and only manage accounts
// that have no more permissions than they do themselves.
package admin

import (
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/keycloaksync"
	"respawn/internal/messages"
	"respawn/internal/overview"
	"respawn/web"
)

// Handler holds the pages of the admin area for users and roles.
type Handler struct {
	service      *Service
	keycloakSync *keycloaksync.Service // nil-safe; only what the forms say about the synchronisation
	overview     *overview.Service     // the cards of the overview page
	render       *web.Renderer
	guard        auth.Guard
}

// NewHandler creates the handler for the admin area.
func NewHandler(service *Service, keycloakSync *keycloaksync.Service, overviewService *overview.Service, render *web.Renderer, guard auth.Guard) *Handler {
	return &Handler{service: service, keycloakSync: keycloakSync, overview: overviewService, render: render, guard: guard}
}

// Register registers the admin routes. Finer checks (e.g. "may edit this
// user") happen in the service.
func (h *Handler) Register(mux web.Router) {
	requireAdmin := h.guard.RequireAdmin

	mux.HandleFunc("GET /admin", requireAdmin(h.showDashboard))

	mux.HandleFunc("GET /admin/users", requireAdmin(h.listUsers, auth.PermUsersView))
	mux.HandleFunc("GET /admin/users/new", requireAdmin(h.showNewUserForm, auth.PermUsersManage))
	mux.HandleFunc("POST /admin/users", requireAdmin(h.createUser, auth.PermUsersManage))
	mux.HandleFunc("GET /admin/users/{id}", requireAdmin(h.showUser, auth.PermUsersView))
	mux.HandleFunc("POST /admin/users/{id}", requireAdmin(h.updateUser, auth.PermUsersView))
	mux.HandleFunc("POST /admin/users/{id}/internal-note", requireAdmin(h.updateInternalNote, auth.PermUsersManage))
	mux.HandleFunc("POST /admin/users/{id}/logout", requireAdmin(h.logoutUser, auth.PermUsersManage))
	mux.HandleFunc("POST /admin/users/{id}/email-confirmed", requireAdmin(h.markEmailConfirmed, auth.PermUsersManage))
	mux.HandleFunc("POST /admin/users/{id}/second-factor/remove", requireAdmin(h.removeSecondFactor, auth.PermUsersManage))
	mux.HandleFunc("POST /admin/users/{id}/impersonate", requireAdmin(h.startImpersonation, auth.PermUsersImpersonate))
	mux.HandleFunc("DELETE /admin/users/{id}", requireAdmin(h.deleteUser, auth.PermUsersManage))

	mux.HandleFunc("GET /admin/roles", requireAdmin(h.listRoles, auth.PermRolesManage))
	mux.HandleFunc("GET /admin/roles/new", requireAdmin(h.showNewRoleForm, auth.PermRolesManage))
	mux.HandleFunc("POST /admin/roles", requireAdmin(h.createRole, auth.PermRolesManage))
	mux.HandleFunc("GET /admin/roles/{id}", requireAdmin(h.showRole, auth.PermRolesManage))
	mux.HandleFunc("POST /admin/roles/{id}", requireAdmin(h.updateRole, auth.PermRolesManage))
	mux.HandleFunc("DELETE /admin/roles/{id}", requireAdmin(h.deleteRole, auth.PermRolesManage))
}

// showDashboard (GET /admin, admin.access) shows the cards of the overview (security, who is active,
// the connections, the accounts, the system – each only with the permission of its own page). The cards
// reload themselves every 30 seconds with HTMX; that request gets only the fragment admin_overview_cards.
// The figures of the accounts and roles live on the user list (listUsers), behind the permission of that page.
func (h *Handler) showDashboard(w http.ResponseWriter, r *http.Request) {
	// 1. Which answer: page or fragment
	isFragment := web.SelectPartial(w, r)

	// 2. The cards
	snapshot := h.overview.Snapshot(r.Context(), auth.CurrentUserFrom(r.Context()))
	if isFragment {
		h.render.Partial(w, http.StatusOK, "admin_overview_cards", snapshot)
		return
	}
	h.render.AdminPage(w, r, http.StatusOK, "admin_dashboard", messages.Text("admin.dashboard_title"), "dashboard", snapshot)
}

// renderForm renders a form: with HTMX only the fragment (always 200, since
// HTMX does not swap 4xx), otherwise the whole page.
func (h *Handler) renderForm(w http.ResponseWriter, r *http.Request, status int, pageName, partialName, title, areaMenuItem string, data any) {
	if web.IsHTMX(r) {
		h.render.Partial(w, http.StatusOK, partialName, data)
		return
	}
	h.render.AdminPage(w, r, status, pageName, title, areaMenuItem, data)
}

// respondSaved answers a successful save of an edit form (user, role): without HTMX a flash
// and a redirect to redirectURL; with HTMX a toast and the form fragment partialName again,
// filled by reloadFormData from the freshly stored state.
func (h *Handler) respondSaved(w http.ResponseWriter, r *http.Request, successMessage, redirectURL, partialName string, reloadFormData func() (any, error)) {
	if !web.IsHTMX(r) {
		web.SetFlash(w, web.KindSuccess, successMessage)
		http.Redirect(w, r, redirectURL, http.StatusSeeOther)
		return
	}
	formData, err := reloadFormData()
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	web.Toast(w, web.KindSuccess, successMessage)
	h.render.Partial(w, http.StatusOK, partialName, formData)
}

// pathID reads the ID of the account or role from the path; answers 404 if it is none.
func (h *Handler) pathID(w http.ResponseWriter, r *http.Request) (id int64, isValid bool) {
	id, isValid = web.PathID(r, "id")
	if !isValid {
		h.render.Fail(w, r, errNotFound)
	}
	return id, isValid
}

// errNotFound answers for an account or a role that does not exist (any more).
var errNotFound = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("admin.not_found")}

// fail answers the error of a change: 404 if the account or role does not exist (any more), 409 if the form is
// outdated, everything else as render.Fail does.
func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	h.render.Fail(w, r, web.TranslateStoreError(err, errNotFound))
}
