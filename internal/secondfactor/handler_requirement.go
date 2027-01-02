// The page Admin → Zwei-Faktor-Anmeldung: which areas ask for a second factor, and how many have one.

package secondfactor

import (
	"errors"
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/keycloak"
	"respawn/internal/messages"
	"respawn/web"
)

// requirementURL is the address of the page.
const requirementURL = "/admin/settings/second-factor"

// Handler serves the page.
type Handler struct {
	requirement *Requirement
	reporter    *accountReporter
	render      *web.Renderer
	guard       auth.Guard
}

// NewHandler creates the handler; keycloakService says which accounts have a code there.
func NewHandler(requirement *Requirement, keycloakService *keycloak.Service, render *web.Renderer, guard auth.Guard) *Handler {
	return &Handler{requirement: requirement, reporter: newAccountReporter(requirement, keycloakService), render: render, guard: guard}
}

// Register registers the routes, only for administrators who also have permission: they decide who gets in, and the numbers tell how well that is protected.
func (h *Handler) Register(mux web.Router, permission auth.Permission) {
	mux.HandleFunc("GET "+requirementURL, h.guard.RequireAdministrator(h.showRequirement, permission))
	mux.HandleFunc("POST "+requirementURL, h.guard.RequireAdministrator(h.saveRequirement, permission))
	mux.HandleFunc("GET "+requirementURL+"/accounts", h.guard.RequireAdministrator(h.showAccounts, permission))
}

// requirementPageData feeds the page admin_second_factor and its form (fragment second_factor_requirement_form).
type requirementPageData struct {
	IsRequiredForAdmin      bool
	IsRequiredForManagement bool
	FormVersion             string
	Error                   string // above the switches
	HasSecretKey            bool
	// IsWithoutEffect: a switch is on, but without APP_SECRET_KEY nobody is asked.
	IsWithoutEffect bool
	CanSave         bool
	IsImpersonating bool
	// Accounts is set when the numbers are rendered as part of the whole page; otherwise the page loads it separately.
	Accounts *accountReport
}

// newRequirementPageData returns the page for the switches that apply right now.
func (h *Handler) newRequirementPageData(currentUser *auth.CurrentUser) requirementPageData {
	settings := *h.requirement.settings.Load()
	hasSecretKey := h.requirement.codes.IsAvailable()
	return requirementPageData{
		IsRequiredForAdmin: settings.IsRequiredForAdmin, IsRequiredForManagement: settings.IsRequiredForManagement,
		FormVersion: web.FormatFormVersion(settings.UpdatedAt), HasSecretKey: hasSecretKey,
		IsWithoutEffect: settings.isSwitchedOn() && !hasSecretKey,
		CanSave:         canSave(currentUser), IsImpersonating: currentUser.IsImpersonating(),
	}
}

// showRequirement (GET /admin/settings/second-factor, administrators only) shows the two switches. How many have a code loads separately, because Keycloak
// may be slow.
func (h *Handler) showRequirement(w http.ResponseWriter, r *http.Request) {
	h.renderPage(w, r, http.StatusOK, h.newRequirementPageData(auth.CurrentUserFrom(r.Context())))
}

// renderPage renders the whole page.
func (h *Handler) renderPage(w http.ResponseWriter, r *http.Request, status int, data requirementPageData) {
	h.render.AdminPage(w, r, status, "admin_second_factor", messages.Text("menu.admin_second_factor"), "second-factor", data)
}

// saveRequirement (POST /admin/settings/second-factor, administrators only, fields is_required_for_admin, is_required_for_management, form_version) turns the
// switches. Success: a flash message and the page again. 403 without a second factor in this session and during an impersonation, 409 if somebody else has
// saved since; without APP_SECRET_KEY the form shows why (422 without HTMX).
func (h *Handler) saveRequirement(w http.ResponseWriter, r *http.Request) {
	currentUser := auth.CurrentUserFrom(r.Context())
	input := requirementInput{IsRequiredForAdmin: r.PostFormValue("is_required_for_admin") != "",
		IsRequiredForManagement: r.PostFormValue("is_required_for_management") != "", LoadedVersion: web.ReadFormVersion(r)}
	err := h.requirement.save(r.Context(), currentUser, input)
	if errors.Is(err, errKeyMissing) {
		data := h.newRequirementPageData(currentUser)
		data.IsRequiredForAdmin, data.IsRequiredForManagement = input.IsRequiredForAdmin, input.IsRequiredForManagement
		data.FormVersion, data.Error = web.FormatFormVersion(input.LoadedVersion), errKeyMissing.Message
		h.render.InvalidForm(w, r, "second_factor_requirement_form", data, func(status int) { h.renderPage(w, r, status, data) })
		return
	}
	if err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, nil))
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.Text("second_factor.requirement_saved"))
	web.Redirect(w, r, requirementURL)
}

// showAccounts (GET /admin/settings/second-factor/accounts, administrators only) shows how many accounts have a code, asking Keycloak about the linked ones. HTMX
// (hx-trigger="load" on the page) gets only the fragment second_factor_accounts, otherwise the whole page with the numbers. 403 during an impersonation.
func (h *Handler) showAccounts(w http.ResponseWriter, r *http.Request) {
	currentUser := auth.CurrentUserFrom(r.Context())
	isPartial := web.SelectPartial(w, r)
	report, err := h.reporter.load(r.Context(), currentUser)
	if r.Context().Err() != nil {
		return // the visitor is gone, that is no error for the log
	}
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	if isPartial {
		h.render.Partial(w, http.StatusOK, "second_factor_accounts", report)
		return
	}
	data := h.newRequirementPageData(currentUser)
	data.Accounts = &report
	h.renderPage(w, r, http.StatusOK, data)
}
