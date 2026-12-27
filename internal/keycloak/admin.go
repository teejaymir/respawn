// Admin area "Keycloak": set up the connection and test it.

package keycloak

import (
	"context"
	"errors"
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/internal/secrets"
	"respawn/web"
)

// adminURL is the page of the area.
const adminURL = "/admin/settings/keycloak"

// Handler serves the admin area "Keycloak" (permission keycloak.manage). Only administrators
// may change the settings: whoever sets the URLs sees every password checked by Keycloak and
// signs the tokens Respawn trusts, which would make keycloak.manage an administrator permission.
type Handler struct {
	service *Service
	render  *web.Renderer
	guard   auth.Guard
}

// NewHandler creates the handler.
func NewHandler(service *Service, render *web.Renderer, guard auth.Guard) *Handler {
	return &Handler{service: service, render: render, guard: guard}
}

// Register registers the routes. All require admin.access and keycloak.manage; saving
// additionally requires an administrator.
func (h *Handler) Register(mux web.Router) {
	mux.HandleFunc("GET "+adminURL, h.guard.RequireAdmin(h.showSettings, PermManage))
	mux.HandleFunc("POST "+adminURL, h.guard.RequireAdministrator(h.saveSettings, PermManage))
	mux.HandleFunc("POST "+adminURL+"/test", h.guard.RequireAdmin(h.testConnection, PermManage))
}

// pageData feeds the page and the form fragment.
type pageData struct {
	Overview
	Errors map[string]string
	// CanChangeSettings: the current user is an administrator and may save the settings and
	// start the transfer actions; everybody else with keycloak.manage only reads and tests.
	CanChangeSettings bool
	Report            *ConnectionReport
}

// loadPage loads what the page shows to the user of the request.
func (h *Handler) loadPage(ctx context.Context) (pageData, error) {
	overview, err := h.service.LoadOverview(ctx)
	return pageData{Overview: overview, CanChangeSettings: auth.CurrentUserFrom(ctx).IsSuperuser()}, err
}

// showSettings (GET /admin/settings/keycloak) shows the settings and the connection test.
func (h *Handler) showSettings(w http.ResponseWriter, r *http.Request) {
	data, err := h.loadPage(r.Context())
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.renderPage(w, r, http.StatusOK, data)
}

// renderPage renders the whole page.
func (h *Handler) renderPage(w http.ResponseWriter, r *http.Request, status int, data pageData) {
	h.render.AdminPage(w, r, status, "admin_keycloak", messages.Text("keycloak.admin_title"), "keycloak", data)
}

// saveSettings (POST /admin/settings/keycloak, administrators only, otherwise 403) saves the form.
// Invalid input: the form with field errors (HTMX: only the form with status 200 because
// HTMX does not swap 4xx; without HTMX the whole page with 422). Success: flash message and
// reload of the page.
func (h *Handler) saveSettings(w http.ResponseWriter, r *http.Request) {
	// 1. Read the form
	input := SettingsInput{
		IsEnabled:            r.PostFormValue("is_enabled") != "",
		IssuerURL:            r.PostFormValue("issuer_url"),
		InternalURL:          r.PostFormValue("internal_url"),
		ClientID:             r.PostFormValue("client_id"),
		ClientSecret:         r.PostFormValue("client_secret"),
		AllowsNewUsers:       r.PostFormValue("allows_new_users") != "",
		KeepsLocalPasswords:  r.PostFormValue("keeps_local_passwords") != "",
		IsAccountSyncEnabled: r.PostFormValue("is_account_sync_enabled") != "",
		GroupParentName:      r.PostFormValue("group_parent_name"),
	}

	// 2. Save
	err := h.service.Update(r.Context(), auth.CurrentUserFrom(r.Context()), input)
	fieldErrors := web.FieldErrors{}
	switch {
	case err == nil:
		web.SetFlash(w, web.KindSuccess, messages.Text("keycloak.settings_saved"))
		web.Redirect(w, r, adminURL)
		return
	case errors.As(err, &fieldErrors):
	case errors.Is(err, secrets.ErrNoKey):
		fieldErrors["client_secret"] = messages.Text("keycloak.secret_key_missing")
	default:
		h.render.Fail(w, r, err)
		return
	}

	// 3. Show the form again with the entered values (never with the secret)
	input.Normalize()
	input.ClientSecret = ""
	data, err := h.loadPage(r.Context())
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	data.Values = input
	data.Errors = fieldErrors
	if web.IsPartial(r) {
		h.render.Partial(w, http.StatusOK, "keycloak_settings_form", data)
		return
	}
	h.renderPage(w, r, http.StatusUnprocessableEntity, data)
}

// testConnection (POST /admin/settings/keycloak/test) tests the saved settings and shows the
// report: with HTMX only the report fragment, otherwise the whole page.
func (h *Handler) testConnection(w http.ResponseWriter, r *http.Request) {
	report := h.service.TestConnection(r.Context())
	if web.IsPartial(r) {
		h.render.Partial(w, http.StatusOK, "keycloak_connection_report", &report)
		return
	}
	data, err := h.loadPage(r.Context())
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	data.Report = &report
	h.renderPage(w, r, http.StatusOK, data)
}
