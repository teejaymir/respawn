// Admin area "Web-Push": switch push messages on and off, set the contact, create new keys and send
// a test message to one's own devices.

package webpush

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
const adminURL = "/admin/settings/push"

// Handler serves the admin area "Web-Push" (permission push.manage).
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

// Register registers the routes. All require admin.access and push.manage.
func (h *Handler) Register(mux web.Router) {
	mux.HandleFunc("GET "+adminURL, h.guard.RequireAdmin(h.showSettings, PermManage))
	mux.HandleFunc("POST "+adminURL, h.guard.RequireAdmin(h.saveSettings, PermManage))
	mux.HandleFunc("POST "+adminURL+"/keys", h.guard.RequireAdmin(h.regenerateKeys, PermManage))
	mux.HandleFunc("POST "+adminURL+"/test", h.guard.RequireAdmin(h.sendTestMessage, PermManage))
}

// pageData feeds the page and its fragments. Neither key is part of it: templates only learn
// whether keys exist (HasKeys).
type pageData struct {
	Values SettingsInput // the form
	Errors map[string]string
	// HasKeys: a key pair exists; HasSecretKey: APP_SECRET_KEY is set (needed to make one).
	HasKeys      bool
	HasSecretKey bool
	// IsSecretUnreadable: the stored private key could not be decrypted (APP_SECRET_KEY changed).
	IsSecretUnreadable bool
	// IsUsable: switched on and complete; IsComplete: a test message can be sent.
	IsUsable   bool
	IsComplete bool
	// DeviceCount is the number of devices of all members, OwnDeviceCount those of the current
	// administrator – where the test message goes.
	DeviceCount    int
	OwnDeviceCount int
	LastError      lasterror.LastError
}

// newPageData builds the page data from the saved settings and the devices.
func (h *Handler) newPageData(r *http.Request) (pageData, error) {
	settings := h.service.Current()
	data := pageData{
		Values:             SettingsInput{IsEnabled: settings.IsEnabled, Contact: settings.Contact},
		HasKeys:            settings.HasKeys(),
		HasSecretKey:       h.service.HasSecretKey(),
		IsSecretUnreadable: h.service.IsSecretUnreadable(),
		IsUsable:           settings.IsUsable(),
		IsComplete:         settings.IsComplete(),
		LastError:          h.service.LastError(),
	}
	var err error
	if data.DeviceCount, err = h.service.CountDevices(r.Context()); err != nil {
		return pageData{}, err
	}
	if currentUser := auth.CurrentUserFrom(r.Context()); currentUser != nil {
		ownDevices, err := h.service.ListDevices(r.Context(), currentUser.ID)
		if err != nil {
			return pageData{}, err
		}
		data.OwnDeviceCount = len(ownDevices)
	}
	return data, nil
}

// showSettings (GET /admin/settings/push) shows the settings, the last error and the test button.
func (h *Handler) showSettings(w http.ResponseWriter, r *http.Request) {
	data, err := h.newPageData(r)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.renderPage(w, r, http.StatusOK, data)
}

// renderPage renders the whole page.
func (h *Handler) renderPage(w http.ResponseWriter, r *http.Request, status int, data pageData) {
	h.render.AdminPage(w, r, status, "admin_push", messages.Text("push.admin_title"), "push", data)
}

// saveSettings (POST /admin/settings/push) saves the form. Invalid input: the form with field errors
// (HTMX: only the form with status 200 because HTMX does not swap 4xx; without HTMX the
// whole page with 422). Success: flash message and reload of the page.
func (h *Handler) saveSettings(w http.ResponseWriter, r *http.Request) {
	// 1. Read the form
	input := SettingsInput{IsEnabled: r.PostFormValue("is_enabled") != "", Contact: r.PostFormValue("contact")}

	// 2. Save
	err := h.service.Update(r.Context(), auth.CurrentUserFrom(r.Context()), input)
	fieldErrors := web.FieldErrors{}
	switch {
	case err == nil:
		web.SetFlash(w, web.KindSuccess, messages.Text("push.settings_saved"))
		web.Redirect(w, r, adminURL)
		return
	case errors.As(err, &fieldErrors):
	default:
		h.render.Fail(w, r, err)
		return
	}

	// 3. Show the form again with the entered values
	input.Normalize()
	data, err := h.newPageData(r)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	data.Values = input
	data.Errors = fieldErrors
	if web.IsPartial(r) {
		h.render.Partial(w, http.StatusOK, "push_settings_form", data)
		return
	}
	h.renderPage(w, r, http.StatusUnprocessableEntity, data)
}

// regenerateKeys (POST /admin/settings/push/keys) makes a new key pair and deletes every device.
// The page asks for confirmation first (hx-confirm). Without APP_SECRET_KEY nothing changes and
// an error shows; otherwise a flash message and a reload of the page.
func (h *Handler) regenerateKeys(w http.ResponseWriter, r *http.Request) {
	err := h.service.RegenerateKeys(r.Context(), auth.CurrentUserFrom(r.Context()))
	switch {
	case err == nil:
		web.SetFlash(w, web.KindSuccess, messages.Text("push.keys_regenerated"))
		web.Redirect(w, r, adminURL)
	case errors.Is(err, secrets.ErrNoKey):
		h.render.Fail(w, r, &web.UserError{Message: messages.Text("push.secret_key_missing")})
	default:
		h.render.Fail(w, r, err)
	}
}

// sendTestMessage (POST /admin/settings/push/test) sends a test message to the devices of the current
// user with the saved settings and waits for it (at most about ten seconds). With HTMX the
// answer is the status fragment (last error) plus a toast with success or failure; without HTMX
// a flash message and a redirect to the page. A failure is logged as a warning – a push service
// that is down is not an error of Respawn.
func (h *Handler) sendTestMessage(w http.ResponseWriter, r *http.Request) {
	currentUser := auth.CurrentUserFrom(r.Context())
	kind, message := web.KindSuccess, ""
	report, err := h.service.SendTestMessage(r.Context(), currentUser.ID)
	switch {
	case errors.Is(err, ErrNotConfigured):
		kind, message = web.KindError, messages.Text("push.test_not_configured")
	case err != nil:
		h.render.Fail(w, r, err)
		return
	case report.DeviceCount == 0:
		kind, message = web.KindError, messages.Text("push.test_no_device")
	case report.Delivered > 0:
		message = messages.TextWith("push.test_sent", report.Delivered)
	case report.Failure != nil:
		h.log.Warn("test push message failed", "error", report.Failure)
		kind, message = web.KindError, messages.TextWith("push.test_failed", DescribeError(report.Failure))
	default:
		// every device was gone and has been removed
		kind, message = web.KindError, messages.Text("push.test_no_device")
	}

	if web.IsPartial(r) {
		data, err := h.newPageData(r)
		if err != nil {
			h.render.Fail(w, r, err)
			return
		}
		web.Toast(w, kind, message)
		h.render.Partial(w, http.StatusOK, "push_status", data)
		return
	}
	web.SetFlash(w, kind, message)
	web.Redirect(w, r, adminURL)
}

// DescribeError turns an error of sending into a sentence for administrators (German, from the
// message files). The technical details stay in the log and in the last error.
func DescribeError(err error) string {
	switch {
	case errors.Is(err, ErrConnection):
		return messages.Text("push.error_connection")
	case errors.Is(err, ErrTemporary):
		return messages.Text("push.error_temporary")
	case errors.Is(err, ErrRejected):
		return messages.Text("push.error_rejected")
	}
	return messages.Text("push.error_delivery")
}
