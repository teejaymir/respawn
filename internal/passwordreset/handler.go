// HTTP handlers: the form "Passwort vergessen?" and the page behind the link in the reset mail.
//
// Exception to "no secrets in URLs": the token travels in the query string of the link in the
// mail (GET /account/reset-password?token=…), because a mail can only carry a link. It is kept
// safe in every other place: the request log leaves the query string out, the page sets
// Referrer-Policy: no-referrer and Cache-Control: no-store, the token is only stored as a hash,
// works once and for one hour, and only the POST from the page (token in a hidden field)
// changes anything – GET changes nothing.

package passwordreset

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"respawn/internal/auth"
	"respawn/internal/clientip"
	"respawn/internal/emailconfirm"
	"respawn/internal/messages"
	"respawn/internal/ratelimit"
	"respawn/web"
)

// Limit of the reset requests per client address (in memory), so that one client cannot use
// the form to send mails to many addresses. The limits per address live in the database
// (password_reset_sends, see Store.reserveSend).
const (
	maxRequestsPerClient = 20
	requestWindow        = time.Hour
)

// forgotPath is the page with the form "Passwort vergessen?".
const forgotPath = "/account/forgot-password"

// Handler serves the routes of the password reset.
type Handler struct {
	service *Service
	render  *web.Renderer
	// requestLimiter limits the reset requests per client address.
	requestLimiter *ratelimit.Window
}

// NewHandler creates the handler.
func NewHandler(service *Service, render *web.Renderer) *Handler {
	return &Handler{service: service, render: render,
		requestLimiter: ratelimit.NewWindow(maxRequestsPerClient, requestWindow)}
}

// Limiters returns the counter of this package that turns visitors away, for the registry behind
// Admin → Sicherheit.
func (h *Handler) Limiters() []ratelimit.Limiter {
	return []ratelimit.Limiter{{Name: ratelimit.LimiterPasswordReset, Window: h.requestLimiter, Describe: ratelimit.DescribeClientNetwork}}
}

// Register registers the routes. All of them work without login – whoever forgot the password
// cannot log in; no permission is needed.
func (h *Handler) Register(mux web.Router) {
	mux.HandleFunc("GET "+forgotPath, h.showForgotPage)
	mux.HandleFunc("POST "+forgotPath, h.requestReset)
	mux.HandleFunc("GET "+resetPath, h.showResetPage)
	mux.HandleFunc("POST "+resetPath, h.resetPassword)
}

// ---------- Forgot password ----------

// forgotPageData feeds the page forgot_password.
type forgotPageData struct {
	// Email is the address entered (written back after a refused request).
	Email string
	// IsAvailable: mail server on and public address set; otherwise the page shows a notice
	// instead of the form.
	IsAvailable bool
	// IsRequested: the form was sent – the page shows the neutral answer.
	IsRequested bool
	// Error is the message of a refused request (too many requests).
	Error string
}

// showForgotPage (GET /account/forgot-password, no login needed) shows the form for the
// address. Logged-in users land on Mein Konto, where they change their password; without mail
// server or public address the page shows a notice instead of the form.
func (h *Handler) showForgotPage(w http.ResponseWriter, r *http.Request) {
	if auth.CurrentUserFrom(r.Context()) != nil {
		http.Redirect(w, r, "/account", http.StatusSeeOther)
		return
	}
	h.renderForgotPage(w, r, http.StatusOK, forgotPageData{IsAvailable: h.service.IsAvailable()})
}

// requestReset (POST /account/forgot-password, field email, no login needed) sends a reset
// mail in the background if the address belongs to an account that may reset its password
// (Service.RequestReset). The answer is always the same page and text with status 200,
// whether such an account exists or not; only too many requests from one client address give
// 429. Refused with 403 while the session impersonates an account.
func (h *Handler) requestReset(w http.ResponseWriter, r *http.Request) {
	if auth.CurrentUserFrom(r.Context()).IsImpersonating() {
		h.render.Fail(w, r, errLockedDuringImpersonation)
		return
	}
	data := forgotPageData{Email: strings.TrimSpace(r.PostFormValue("email")), IsAvailable: h.service.IsAvailable()}
	if !h.requestLimiter.Allow(ratelimit.ClientNetworkKey(clientip.From(r))) {
		data.Error = messages.Text("passwordreset.too_many_requests")
		h.renderForgotPage(w, r, http.StatusTooManyRequests, data)
		return
	}
	h.service.RequestReset(r.Context(), data.Email)
	h.renderForgotPage(w, r, http.StatusOK, forgotPageData{IsAvailable: data.IsAvailable, IsRequested: true})
}

// renderForgotPage shows the page "Passwort vergessen?".
func (h *Handler) renderForgotPage(w http.ResponseWriter, r *http.Request, status int, data forgotPageData) {
	h.render.Page(w, r, status, "forgot_password", web.PageData{Title: messages.Text("passwordreset.forgot_title"), MenuItem: "login", Data: data})
}

// ---------- Page behind the link ----------

// resetPageData feeds the page reset_password.
type resetPageData struct {
	// Token goes into the hidden field of the form – the only place in HTML where it appears.
	Token string
	// MaskedEmail is the address of the link, shortened (emailconfirm.MaskEmail).
	MaskedEmail string
	// Error is the message for an unusable link or a refused reset (then there is no form).
	Error string
	// Errors are the field errors of the form (password, password_confirm).
	Errors map[string]string
	// IsReset: the new password is set.
	IsReset bool
}

// showResetPage (GET /account/reset-password?token=…, no login needed) shows the masked address
// and the form for the new password. It changes nothing: mail scanners that open links in
// advance must not use them up. An unusable link shows its reason (404/409/410).
func (h *Handler) showResetPage(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	data, status, err := h.loadResetForm(r, token)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.renderResetPage(w, r, status, data)
}

// resetPassword (POST /account/reset-password, fields token, password, password_confirm, no
// login needed) sets the new password and shows a page with a link to the login – nobody is
// logged in automatically, and every session of the account ends. Field errors (too short,
// repetition differs, refused by the password policy) show the form again: with HTMX status
// 200 (HTMX swaps no 4xx), otherwise 422. An unusable link shows its reason like the GET page.
// Refused with 403 while the session impersonates an account (a change of credentials).
func (h *Handler) resetPassword(w http.ResponseWriter, r *http.Request) {
	if auth.CurrentUserFrom(r.Context()).IsImpersonating() {
		h.render.Fail(w, r, errLockedDuringImpersonation)
		return
	}
	token := r.PostFormValue("token")
	newPassword := r.PostFormValue("password")

	// 1. Check the form; the repetition only here, the rules again in Redeem
	fieldErrors := web.FieldErrors{}
	if err := auth.ValidatePassword(newPassword); err != nil {
		fieldErrors["password"] = err.Error()
	} else if newPassword != r.PostFormValue("password_confirm") {
		fieldErrors["password_confirm"] = messages.Text("passwordreset.passwords_differ")
	}

	// 2. Redeem the link
	var err error
	if len(fieldErrors) > 0 {
		err = fieldErrors
	} else {
		err = h.service.Redeem(r.Context(), token, newPassword)
	}
	if err == nil {
		h.renderResetPage(w, r, http.StatusOK, resetPageData{IsReset: true})
		return
	}

	// 3. Field errors: the form again (the link is still valid)
	if errors.Is(err, ErrPasswordRejected) {
		err = web.FieldErrors{"password": messages.Text("passwordreset.password_rejected")}
	}
	if errors.As(err, &fieldErrors) {
		data, status, loadError := h.loadResetForm(r, token)
		if loadError != nil {
			h.render.Fail(w, r, loadError)
			return
		}
		if data.Error == "" {
			data.Errors = fieldErrors
			status = http.StatusUnprocessableEntity
			if web.IsHTMX(r) {
				status = http.StatusOK
			}
		}
		h.renderResetPage(w, r, status, data)
		return
	}

	// 4. Unusable link or refused reset: the reason instead of the form
	status, message, isKnownError := resetErrorMessage(err)
	if !isKnownError {
		h.render.Fail(w, r, err)
		return
	}
	h.renderResetPage(w, r, status, resetPageData{Error: message})
}

// loadResetForm looks up the token for the form: the data with token and masked address, or
// with the reason and its status when the link is unusable. Other errors are returned.
func (h *Handler) loadResetForm(r *http.Request, token string) (resetPageData, int, error) {
	link, err := h.service.LookUp(r.Context(), token)
	if err != nil {
		status, message, isKnownError := resetErrorMessage(err)
		if !isKnownError {
			return resetPageData{}, 0, err
		}
		return resetPageData{Error: message}, status, nil
	}
	return resetPageData{Token: token, MaskedEmail: emailconfirm.MaskEmail(link.Email)}, http.StatusOK, nil
}

// renderResetPage shows the page and keeps the token out of caches and Referer headers.
func (h *Handler) renderResetPage(w http.ResponseWriter, r *http.Request, status int, data resetPageData) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	h.render.Page(w, r, status, "reset_password", web.PageData{Title: messages.Text("passwordreset.reset_title"), MenuItem: "login", Data: data})
}

// resetErrorMessage translates the errors of LookUp/Redeem (other than field errors) into
// status and message; false for anything else (an internal error).
func resetErrorMessage(err error) (int, string, bool) {
	switch {
	case errors.Is(err, ErrTokenUnknown):
		return http.StatusNotFound, messages.Text("passwordreset.token_unknown"), true
	case errors.Is(err, ErrTokenUsed):
		return http.StatusConflict, messages.Text("passwordreset.token_used"), true
	case errors.Is(err, ErrTokenExpired):
		return http.StatusGone, messages.Text("passwordreset.token_expired"), true
	case errors.Is(err, ErrAddressChanged):
		return http.StatusConflict, messages.Text("passwordreset.address_changed"), true
	case errors.Is(err, ErrAccountNotEligible):
		return http.StatusForbidden, messages.Text("passwordreset.account_not_eligible"), true
	case errors.Is(err, ErrUnavailable):
		return http.StatusServiceUnavailable, messages.Text("passwordreset.unavailable"), true
	}
	return 0, "", false
}

// ---------- Messages ----------

// errLockedDuringImpersonation refuses password resets while an admin impersonates an account.
var errLockedDuringImpersonation = &web.UserError{Status: http.StatusForbidden, Message: messages.Text("passwordreset.locked_during_impersonation")}
