// Admin area "E-Mail": set up the mail server and send a test mail.

package mail

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"respawn/internal/auth"
	"respawn/internal/lasterror"
	"respawn/internal/messages"
	"respawn/internal/secrets"
	"respawn/web"
)

// adminURL is the page of the area.
const adminURL = "/admin/settings/mail"

// Handler serves the admin area "E-Mail" (permission mail.manage).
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

// Register registers the routes. All require admin.access and mail.manage; saving is for
// administrators only: whoever chooses the mail server reads every mail, also the links that
// reset passwords.
func (h *Handler) Register(mux web.Router) {
	mux.HandleFunc("GET "+adminURL, h.guard.RequireAdmin(h.showSettings, PermManage))
	mux.HandleFunc("POST "+adminURL, h.guard.RequireAdministrator(h.saveSettings, PermManage))
	mux.HandleFunc("POST "+adminURL+"/test", h.guard.RequireAdmin(h.sendTestMail, PermManage))
}

// pageData feeds the page and its fragments. The password is deliberately not part of it:
// templates only learn whether one is stored (HasPassword).
type pageData struct {
	Values       SettingsInput // the form; Password always empty
	Errors       map[string]string
	HasPassword  bool
	HasSecretKey bool
	// CanChangeSettings: only administrators may save; everybody else sees the form disabled.
	CanChangeSettings bool
	// IsSecretUnreadable: a stored secret could not be decrypted (APP_SECRET_KEY changed).
	IsSecretUnreadable bool
	// IsUsable: switched on and complete; IsComplete: a test mail can be sent.
	IsUsable   bool
	IsComplete bool
	LastError  lasterror.LastError
	// RecipientAddress is the address of the current user – where the test mail goes.
	RecipientAddress string
}

// newPageData builds the page data from the saved settings.
func (h *Handler) newPageData(r *http.Request) pageData {
	settings := h.service.Current()
	currentUser := auth.CurrentUserFrom(r.Context())
	data := pageData{
		Values: SettingsInput{
			IsEnabled: settings.IsEnabled, Host: settings.Host, Port: strconv.Itoa(settings.Port),
			Encryption: settings.Encryption, Username: settings.Username, FromAddress: settings.FromAddress,
			FromName: settings.FromName, ReplyToAddress: settings.ReplyToAddress,
			RequiresRegistrationConfirmation: settings.RequiresRegistrationConfirmation,
		},
		HasPassword:        settings.HasPassword(),
		HasSecretKey:       h.service.HasSecretKey(),
		CanChangeSettings:  currentUser.IsSuperuser(),
		IsSecretUnreadable: h.service.IsSecretUnreadable(),
		IsUsable:           settings.IsUsable(),
		IsComplete:         settings.IsComplete(),
		LastError:          h.service.LastError(),
	}
	if currentUser != nil {
		data.RecipientAddress = currentUser.Email
	}
	return data
}

// showSettings (GET /admin/settings/mail) shows the settings, the last error and the test mail button.
func (h *Handler) showSettings(w http.ResponseWriter, r *http.Request) {
	h.renderPage(w, r, http.StatusOK, h.newPageData(r))
}

// renderPage renders the whole page.
func (h *Handler) renderPage(w http.ResponseWriter, r *http.Request, status int, data pageData) {
	h.render.AdminPage(w, r, status, "admin_mail", messages.Text("mail.admin_title"), "mail", data)
}

// saveSettings (POST /admin/settings/mail, administrators only, otherwise 403) saves the form.
// Invalid input: the form with field errors (HTMX: only the form with status 200 because HTMX
// does not swap 4xx; without HTMX the whole page with 422). Success: a log line with who changed
// what, flash message and reload of the page.
func (h *Handler) saveSettings(w http.ResponseWriter, r *http.Request) {
	// 1. Read the form
	input := SettingsInput{
		IsEnabled:                        r.PostFormValue("is_enabled") != "",
		Host:                             r.PostFormValue("host"),
		Port:                             r.PostFormValue("port"),
		Encryption:                       r.PostFormValue("encryption"),
		Username:                         r.PostFormValue("username"),
		Password:                         r.PostFormValue("password"),
		ShouldRemovePassword:             r.PostFormValue("should_remove_password") != "",
		FromAddress:                      r.PostFormValue("from_address"),
		FromName:                         r.PostFormValue("from_name"),
		ReplyToAddress:                   r.PostFormValue("reply_to_address"),
		RequiresRegistrationConfirmation: r.PostFormValue("requires_registration_confirmation") != "",
	}

	// 2. Save
	before, after, err := h.service.Update(r.Context(), input)
	fieldErrors := web.FieldErrors{}
	switch {
	case err == nil:
		h.log.Info("mail settings saved", append(auth.CurrentUserFrom(r.Context()).LogAttributes(),
			"changed", changedFields(before, after), "is_enabled", after.IsEnabled, "host", after.Host, "port", after.Port,
			"encryption", after.Encryption)...)
		web.SetFlash(w, web.KindSuccess, messages.Text("mail.settings_saved"))
		web.Redirect(w, r, adminURL)
		return
	case errors.As(err, &fieldErrors):
	case errors.Is(err, secrets.ErrNoKey):
		fieldErrors["password"] = messages.Text("mail.secret_key_missing")
	default:
		h.render.Fail(w, r, err)
		return
	}

	// 3. Show the form again with the entered values (never with the password)
	input.Normalize()
	input.Password = ""
	data := h.newPageData(r)
	data.Values = input
	data.Errors = fieldErrors
	if web.IsPartial(r) {
		h.render.Partial(w, http.StatusOK, "mail_settings_form", data)
		return
	}
	h.renderPage(w, r, http.StatusUnprocessableEntity, data)
}

// sendTestMail (POST /admin/settings/mail/test) sends the test mail to the current user's address
// with the saved settings and waits for it (at most 15 seconds). With HTMX the answer is the
// status fragment (last error) plus a toast with success or failure; without HTMX a flash
// message and a redirect to the page. A failure is logged as a warning – a mail server that
// is down is not an error of Respawn.
func (h *Handler) sendTestMail(w http.ResponseWriter, r *http.Request) {
	currentUser := auth.CurrentUserFrom(r.Context())
	recipientAddress := ""
	if currentUser != nil {
		recipientAddress = currentUser.Email
	}

	err := h.service.SendTestMail(r.Context(), recipientAddress)
	kind, message := web.KindSuccess, messages.TextWith("mail.test_sent", recipientAddress)
	if err != nil {
		h.log.Warn("test mail failed", "error", err)
		kind, message = web.KindError, messages.TextWith("mail.test_failed", DescribeError(err))
	}

	if web.IsPartial(r) {
		web.Toast(w, kind, message)
		h.render.Partial(w, http.StatusOK, "mail_status", h.newPageData(r))
		return
	}
	web.SetFlash(w, kind, message)
	web.Redirect(w, r, adminURL)
}

// DescribeError turns an error of Send into a sentence for administrators (German, from the
// message files). The technical details stay in the log and in the last error.
func DescribeError(err error) string {
	switch {
	case errors.Is(err, ErrNotConfigured):
		return messages.Text("mail.error_not_configured")
	case errors.Is(err, ErrInvalidMessage):
		return messages.Text("mail.error_invalid_message")
	case errors.Is(err, ErrConnection):
		return messages.Text("mail.error_connection")
	case errors.Is(err, ErrStartTLSUnsupported):
		return messages.Text("mail.error_starttls")
	case errors.Is(err, ErrTLS):
		return messages.Text("mail.error_tls")
	case errors.Is(err, ErrAuthentication):
		return messages.Text("mail.error_authentication")
	case errors.Is(err, ErrRecipientRejected):
		return messages.Text("mail.error_rejected")
	case errors.Is(err, ErrTimeout):
		return messages.Text("mail.error_timeout")
	}
	return messages.Text("mail.error_delivery")
}
