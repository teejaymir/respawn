// Admin area "PayPal": set up the connection and test it.

package paypal

import (
	"errors"
	"log/slog"
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/lasterror"
	"respawn/internal/messages"
	"respawn/internal/secrets"
	"respawn/web"
)

// adminURL is the page of the area.
const adminURL = "/admin/settings/paypal"

// Handler serves the admin area "PayPal" (permission paypal.manage).
type Handler struct {
	service *Service
	// publicURL returns Respawn's public address (Admin → Darstellung): without it PayPal
	// would not know where to send the payer back, so the page warns.
	publicURL func() string
	render    *web.Renderer
	guard     auth.Guard
	log       *slog.Logger
}

// NewHandler creates the handler. publicURL is site.Settings.PublicURL.
func NewHandler(service *Service, publicURL func() string, render *web.Renderer, guard auth.Guard, log *slog.Logger) *Handler {
	return &Handler{service: service, publicURL: publicURL, render: render, guard: guard, log: log}
}

// Register registers the routes. All require admin.access and paypal.manage; saving is for
// administrators only: other credentials send every payment to another PayPal account.
func (h *Handler) Register(mux web.Router) {
	mux.HandleFunc("GET "+adminURL, h.guard.RequireAdmin(h.showSettings, PermManage))
	mux.HandleFunc("POST "+adminURL, h.guard.RequireAdministrator(h.saveSettings, PermManage))
	mux.HandleFunc("POST "+adminURL+"/test", h.guard.RequireAdmin(h.testConnection, PermManage))
}

// pageData feeds the page and its fragments. The secret is deliberately not part of it:
// templates only learn whether one is stored (HasClientSecret).
type pageData struct {
	Values             SettingsInput // the form; ClientSecret always empty
	Errors             map[string]string
	HasClientSecret    bool
	HasSecretKey       bool
	IsSecretUnreadable bool
	// IsUsable: switched on with credentials; HasCredentials: the connection can be tested.
	IsUsable       bool
	HasCredentials bool
	// IsSandbox is the saved mode (the form may show another one after a failed save).
	IsSandbox bool
	LastError lasterror.LastError
	// HasPublicURL: Respawn's public address is set (needed for the way back from PayPal).
	HasPublicURL bool
	// CanChangeSettings: only administrators may save; everybody else sees the form disabled. The
	// same people set the public address, so the warning about a missing one links there for them.
	CanChangeSettings bool
}

// newPageData builds the page data from the saved settings.
func (h *Handler) newPageData(r *http.Request) pageData {
	settings := h.service.Current()
	return pageData{
		Values:             SettingsInput{IsEnabled: settings.IsEnabled, Mode: settings.Mode(), ClientID: settings.ClientID},
		HasClientSecret:    settings.HasClientSecret(),
		HasSecretKey:       h.service.HasSecretKey(),
		IsSecretUnreadable: h.service.IsSecretUnreadable(),
		IsUsable:           settings.IsUsable(),
		HasCredentials:     settings.HasCredentials(),
		IsSandbox:          h.service.IsSandbox(),
		LastError:          h.service.LastError(),
		HasPublicURL:       h.publicURL != nil && h.publicURL() != "",
		CanChangeSettings:  auth.CurrentUserFrom(r.Context()).IsSuperuser(),
	}
}

// showSettings (GET /admin/settings/paypal) shows the settings, the warnings, the last error and the
// connection test.
func (h *Handler) showSettings(w http.ResponseWriter, r *http.Request) {
	h.renderPage(w, r, http.StatusOK, h.newPageData(r))
}

// renderPage renders the whole page.
func (h *Handler) renderPage(w http.ResponseWriter, r *http.Request, status int, data pageData) {
	h.render.AdminPage(w, r, status, "admin_paypal", messages.Text("paypal.admin_title"), "paypal", data)
}

// saveSettings (POST /admin/settings/paypal, administrators only, otherwise 403) saves the form.
// Invalid input: the form with field errors (HTMX: only the form with status 200 because HTMX
// does not swap 4xx; without HTMX the whole page with 422). Success: a log line with who saved
// what (never the secret), flash message and reload of the page.
func (h *Handler) saveSettings(w http.ResponseWriter, r *http.Request) {
	// 1. Read the form
	input := SettingsInput{
		IsEnabled:                r.PostFormValue("is_enabled") != "",
		Mode:                     r.PostFormValue("mode"),
		ClientID:                 r.PostFormValue("client_id"),
		ClientSecret:             r.PostFormValue("client_secret"),
		ShouldRemoveClientSecret: r.PostFormValue("should_remove_client_secret") != "",
	}
	input.Normalize() // a secret of spaces counts as none, also in the log line

	// 2. Save
	err := h.service.Update(r.Context(), input)
	fieldErrors := web.FieldErrors{}
	switch {
	case err == nil:
		h.log.Info("paypal settings saved", append(auth.CurrentUserFrom(r.Context()).LogAttributes(),
			"is_enabled", input.IsEnabled, "mode", input.Mode, "client_id", input.ClientID,
			"is_secret_replaced", input.ClientSecret != "", "is_secret_removed", input.ClientSecret == "" && input.ShouldRemoveClientSecret)...)
		web.SetFlash(w, web.KindSuccess, messages.Text("paypal.settings_saved"))
		web.Redirect(w, r, adminURL)
		return
	case errors.As(err, &fieldErrors):
	case errors.Is(err, secrets.ErrNoKey):
		fieldErrors["client_secret"] = messages.Text("paypal.secret_key_missing")
	default:
		h.render.Fail(w, r, err)
		return
	}

	// 3. Show the form again with the entered values (never with the secret)
	input.ClientSecret = ""
	data := h.newPageData(r)
	data.Values = input
	data.Errors = fieldErrors
	if web.IsPartial(r) {
		h.render.Partial(w, http.StatusOK, "paypal_settings_form", data)
		return
	}
	h.renderPage(w, r, http.StatusUnprocessableEntity, data)
}

// testConnection (POST /admin/settings/paypal/test) fetches an access token with the saved settings
// and waits for it (at most 15 seconds). With HTMX the answer is the status fragment (last
// error) plus a toast with success or failure; without HTMX a flash message and a redirect to
// the page. A failure is logged as a warning – PayPal refusing a secret is not an error of
// Respawn.
func (h *Handler) testConnection(w http.ResponseWriter, r *http.Request) {
	err := h.service.TestConnection(r.Context())
	kind, message := web.KindSuccess, messages.Text("paypal.test_succeeded")
	if err != nil {
		h.log.Warn("paypal connection test failed", "error", err)
		kind, message = web.KindError, messages.TextWith("paypal.test_failed", DescribeError(err))
	}

	if web.IsPartial(r) {
		web.Toast(w, kind, message)
		h.render.Partial(w, http.StatusOK, "paypal_status", h.newPageData(r))
		return
	}
	web.SetFlash(w, kind, message)
	web.Redirect(w, r, adminURL)
}

// DescribeError turns an error of the client into a sentence for administrators (German,
// from the message files). The technical details stay in the log and in the last error.
func DescribeError(err error) string {
	switch {
	case errors.Is(err, ErrNotConfigured):
		return messages.Text("paypal.error_not_configured")
	case errors.Is(err, ErrSecretUnreadable):
		return messages.Text("paypal.error_secret_unreadable")
	case errors.Is(err, ErrAuthentication):
		return messages.Text("paypal.error_authentication")
	case errors.Is(err, ErrUnavailable):
		return messages.Text("paypal.error_unavailable")
	case errors.Is(err, ErrDeclined):
		return messages.Text("paypal.error_declined")
	case errors.Is(err, ErrOrderNotApproved):
		return messages.Text("paypal.error_order_not_approved")
	case errors.Is(err, ErrAlreadyCaptured):
		return messages.Text("paypal.error_already_captured")
	case errors.Is(err, ErrNotFound):
		return messages.Text("paypal.error_not_found")
	case errors.Is(err, ErrUntrustedLink):
		return messages.Text("paypal.error_untrusted_link")
	}
	return messages.Text("paypal.error_rejected")
}
