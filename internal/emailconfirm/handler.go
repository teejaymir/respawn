// HTTP handlers: the page behind the link, the confirmation itself and "erneut senden".
//
// Exception to "no secrets in URLs": the token travels in the query string of the link in
// the mail (GET /account/confirm-email?token=…), because a mail can only carry a link. It is
// kept safe in every other place: the request log leaves the query string out, the page sets
// Referrer-Policy: no-referrer and Cache-Control: no-store, the token is only stored as a
// hash, works once and for 48 hours, and only the POST from the page (token in a hidden
// field) confirms anything – GET changes nothing.

package emailconfirm

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"respawn/internal/auth"
	"respawn/internal/clientip"
	"respawn/internal/messages"
	"respawn/internal/ratelimit"
	"respawn/web"
)

// Handler serves the routes of the confirmation.
type Handler struct {
	service *Service
	render  *web.Renderer
	guard   auth.Guard
	// requestLimiter counts the requests of "Bestätigungsmail erneut anfordern" per client
	// network: the form needs no login, so without a limit it could be used to flood addresses.
	requestLimiter *ratelimit.Window
}

// maxRequestsPerClientNetwork is how many requests for a new mail one client network may send
// per requestWindow.
const maxRequestsPerClientNetwork = 20

// requestWindow is the period of maxRequestsPerClientNetwork.
const requestWindow = time.Hour

// NewHandler creates the handler.
func NewHandler(service *Service, render *web.Renderer, guard auth.Guard) *Handler {
	return &Handler{service: service, render: render, guard: guard, requestLimiter: ratelimit.NewWindow(maxRequestsPerClientNetwork, requestWindow)}
}

// Limiters returns the counter of this package that turns visitors away, for the registry behind
// Admin → Sicherheit.
func (h *Handler) Limiters() []ratelimit.Limiter {
	return []ratelimit.Limiter{{Name: ratelimit.LimiterEmailConfirmation, Window: h.requestLimiter, Describe: ratelimit.DescribeClientNetwork}}
}

// Register registers the routes. The page and the confirmation work with and without login
// (the link is opened wherever the mail is read); "erneut senden" for the own account needs a
// login, the form on the refused login does not.
func (h *Handler) Register(mux web.Router) {
	mux.HandleFunc("GET "+confirmPath, h.showConfirmPage)
	mux.HandleFunc("POST "+confirmPath, h.confirm)
	mux.HandleFunc("POST "+confirmPath+"/resend", h.guard.RequireLogin(h.resend))
	mux.HandleFunc("POST "+confirmPath+"/request", h.requestForLogin)
}

// ---------- Page behind the link ----------

// confirmPageData feeds the page confirm_email.
type confirmPageData struct {
	// Token goes into the hidden field of the form – the only place in HTML where it appears.
	Token string
	// MaskedEmail is the address of the link, shortened (MaskEmail).
	MaskedEmail string
	// Error is the message for an unusable link (then there is no form).
	Error string
	// IsAddressChange: the link was sent to a new address.
	IsAddressChange bool
	// ReplacesAddress: that address (still) replaces the one of the account, which ends its sessions elsewhere. Not if
	// the account has it already, for instance because the orga has entered it: then the link only confirms it.
	ReplacesAddress bool
	// IsAccountLocked: Error says so, there is nothing its owner could look up.
	IsAccountLocked bool
	// IsConfirmed: the POST succeeded.
	IsConfirmed bool
	// IsLoggedIn decides whether the success page links to Mein Konto or to the login.
	IsLoggedIn bool
	// IsLoginUpdatePending: confirmed, but the login through Keycloak follows a little later.
	IsLoginUpdatePending bool
}

// describeLink fills in what the page says about link and err, the answer of LookUp or Confirm.
func (data *confirmPageData) describeLink(link Link, err error) {
	data.IsAddressChange = link.IsAddressChange()
	data.ReplacesAddress = link.isReplacementPending
	data.IsAccountLocked = errors.Is(err, errAccountLocked)
}

// showConfirmPage (GET /account/confirm-email?token=…, no login needed) shows the masked
// address and a button that confirms it. It changes nothing: mail scanners that open links
// in advance must not confirm anything. An unusable link shows its reason (404/409/410).
func (h *Handler) showConfirmPage(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	data := confirmPageData{IsLoggedIn: auth.CurrentUserFrom(r.Context()) != nil}
	status := http.StatusOK
	link, err := h.service.LookUp(r.Context(), token)
	data.describeLink(link, err)
	if err != nil {
		var isKnownError bool
		if status, data.Error, isKnownError = tokenErrorMessage(link, err); !isKnownError {
			h.render.Fail(w, r, err)
			return
		}
	} else {
		data.Token = token
		data.MaskedEmail = MaskEmail(link.Email)
	}
	h.renderConfirmPage(w, r, status, data)
}

// confirm (POST /account/confirm-email, token in the hidden field, no login needed) confirms
// the address of the link and shows the success page. A new address replaces the one of the account; the session of this browser
// goes on if it belongs to that account. Refused with 403 while the session
// impersonates an account (confirming is a change of the account's credentials). Unusable
// links show their reason like the GET page, also if Keycloak does not take the new address or cannot be reached (503).
func (h *Handler) confirm(w http.ResponseWriter, r *http.Request) {
	currentUser := auth.CurrentUserFrom(r.Context())
	if currentUser.IsImpersonating() {
		h.render.Fail(w, r, errLockedDuringImpersonation)
		return
	}
	data := confirmPageData{IsLoggedIn: currentUser != nil}
	link, err := h.service.Confirm(r.Context(), r.PostFormValue("token"), currentUser.SessionHash())
	data.describeLink(link, err)
	if err != nil {
		status, message, isKnownError := tokenErrorMessage(link, err)
		if !isKnownError {
			h.render.Fail(w, r, err)
			return
		}
		data.Error = message
		h.renderConfirmPage(w, r, status, data)
		return
	}
	data.IsConfirmed = true
	data.IsLoginUpdatePending = link.IsLoginUpdatePending
	h.renderConfirmPage(w, r, http.StatusOK, data)
}

// renderConfirmPage shows the page and keeps the token out of caches and Referer headers.
func (h *Handler) renderConfirmPage(w http.ResponseWriter, r *http.Request, status int, data confirmPageData) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	h.render.Page(w, r, status, "confirm_email", web.PageData{Title: messages.Text("emailconfirm.page_title"), Data: data})
}

// tokenErrorMessage translates the errors of LookUp/Confirm for link into status and message; false
// for anything else (an internal error).
func tokenErrorMessage(link Link, err error) (int, string, bool) {
	switch {
	case errors.Is(err, ErrTokenUnknown):
		return http.StatusNotFound, messages.Text("emailconfirm.token_unknown"), true
	case errors.Is(err, ErrTokenUsed) && link.IsAddressChange(): // also after a new password or "verwerfen"
		return http.StatusConflict, messages.Text("emailconfirm.change_token_used"), true
	case errors.Is(err, ErrTokenUsed):
		return http.StatusConflict, messages.Text("emailconfirm.token_used"), true
	case errors.Is(err, ErrTokenExpired) && link.IsAddressChange():
		return http.StatusGone, messages.Text("emailconfirm.change_token_expired"), true
	case errors.Is(err, ErrTokenExpired):
		return http.StatusGone, messages.Text("emailconfirm.token_expired"), true
	case errors.Is(err, ErrAddressChanged):
		return http.StatusConflict, messages.Text("emailconfirm.address_changed"), true
	case errors.Is(err, errAccountLocked):
		return http.StatusForbidden, messages.Text("emailconfirm.account_locked"), true
	case errors.Is(err, errAddressTaken):
		return http.StatusConflict, messages.Text("emailconfirm.address_taken"), true
	case errors.Is(err, errAddressRefused):
		return http.StatusUnprocessableEntity, messages.Text("emailconfirm.address_refused"), true
	case errors.Is(err, errChangeUnavailable):
		return http.StatusServiceUnavailable, messages.Text("emailconfirm.change_unavailable"), true
	}
	return 0, "", false
}

// ---------- Resend ----------

// resend (POST /account/confirm-email/resend, login) sends a confirmation mail for the own
// address: for the registration if the login waits for it, otherwise the double opt-in of
// notification mails. Success: toast (HTMX) or flash and redirect to /account. Errors (limits,
// mail server off, public address missing, sending failed) as message; 403 during an
// impersonation – the impersonating admin must not confirm somebody else's address.
func (h *Handler) resend(w http.ResponseWriter, r *http.Request) {
	currentUser := auth.CurrentUserFrom(r.Context())
	if currentUser.IsImpersonating() {
		h.render.Fail(w, r, errLockedDuringImpersonation)
		return
	}
	var err error
	switch {
	case currentUser.IsEmailConfirmed():
		err = ErrAlreadyConfirmed
	case currentUser.IsAwaitingEmailConfirmation():
		err = h.service.SendConfirmation(r.Context(), currentUser.User, PurposeRegistration)
	default:
		err = h.service.RequestNotificationsConfirmation(r.Context(), currentUser.User)
	}
	if err != nil {
		h.render.Fail(w, r, UserErrorFor(err))
		return
	}
	successMessage := messages.TextWith("emailconfirm.sent", currentUser.Email)
	if web.IsHTMX(r) {
		web.Toast(w, web.KindSuccess, successMessage)
		w.WriteHeader(http.StatusOK)
		return
	}
	web.SetFlash(w, web.KindSuccess, successMessage)
	web.Redirect(w, r, "/account")
}

// PendingPageData feeds the page confirm_email_pending: after a registration that needs a
// confirmation and after the form on the refused login.
type PendingPageData struct {
	// Email is the address the mail went to (after the registration; empty after the form).
	Email string
	// Notice replaces the usual text (e.g. the neutral answer of the form).
	Notice string
	// Error: the mail could not be sent (the form to send it again is shown anyway).
	Error string
}

// RenderPendingPage shows the page "Bitte bestätige deine E-Mail-Adresse" with the form to
// send the mail again (also used by internal/account after the registration).
func RenderPendingPage(render *web.Renderer, w http.ResponseWriter, r *http.Request, status int, data PendingPageData) {
	render.Page(w, r, status, "confirm_email_pending", web.PageData{Title: messages.Text("emailconfirm.pending_title"), Data: data})
}

// requestForLogin (POST /account/confirm-email/request, field email, no login needed) sends a
// new registration mail if an account with this address waits for its confirmation. The
// answer is always the same page and text, whether such an account exists or not, and the
// mail goes out in the background (Service.ResendForLogin); the limits apply as always, plus a
// limit per client network (429 with an error on the page).
func (h *Handler) requestForLogin(w http.ResponseWriter, r *http.Request) {
	if auth.CurrentUserFrom(r.Context()).IsImpersonating() {
		h.render.Fail(w, r, errLockedDuringImpersonation)
		return
	}
	if !h.requestLimiter.Allow(ratelimit.ClientNetworkKey(clientip.From(r))) {
		RenderPendingPage(h.render, w, r, http.StatusTooManyRequests, PendingPageData{Error: messages.Text("emailconfirm.too_many_requests")})
		return
	}
	h.service.ResendForLogin(r.Context(), strings.TrimSpace(r.PostFormValue("email")))
	RenderPendingPage(h.render, w, r, http.StatusOK, PendingPageData{Notice: messages.Text("emailconfirm.request_answer")})
}

// ---------- Messages ----------

// errLockedDuringImpersonation refuses confirmations while an admin impersonates an account.
var errLockedDuringImpersonation = &web.UserError{Status: http.StatusForbidden, Message: messages.Text("emailconfirm.locked_during_impersonation")}

// UserErrorFor translates the errors of SendConfirmation, RequestAddressChange, ResendAddressChange and DiscardAddressChange into a *web.UserError for
// render.Fail, 404 if the account was deleted meanwhile; any other error is returned unchanged
// (logged as internal error).
func UserErrorFor(err error) error {
	switch {
	case errors.Is(err, ErrMailUnavailable):
		return &web.UserError{Status: http.StatusServiceUnavailable, Message: messages.Text("emailconfirm.mail_unavailable")}
	case errors.Is(err, ErrNoPublicURL):
		return &web.UserError{Status: http.StatusServiceUnavailable, Message: messages.Text("emailconfirm.public_url_missing")}
	case errors.Is(err, ErrAlreadyConfirmed):
		return &web.UserError{Status: http.StatusConflict, Message: messages.Text("emailconfirm.already_confirmed")}
	case errors.Is(err, ErrNoAddressChange):
		return &web.UserError{Status: http.StatusConflict, Message: messages.Text("emailconfirm.no_address_change")}
	case errors.Is(err, ErrTooSoon):
		return &web.UserError{Status: http.StatusTooManyRequests, Message: messages.Text("emailconfirm.too_soon")}
	case errors.Is(err, ErrDailyLimit):
		return &web.UserError{Status: http.StatusTooManyRequests, Message: messages.Text("emailconfirm.daily_limit")}
	case errors.Is(err, ErrSendFailed):
		return &web.UserError{Status: http.StatusBadGateway, Message: messages.Text("emailconfirm.send_failed")}
	}
	return web.TranslateStoreError(err, web.ErrAccountNotFound)
}
