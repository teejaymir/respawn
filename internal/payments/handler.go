// HTTP: "Mit PayPal bezahlen" on the event card, the return from PayPal and the cancel page
// (the admin list is in admin.go).

package payments

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"respawn/internal/auth"
	"respawn/internal/eventaccess"
	"respawn/internal/messages"
	"respawn/web"
)

// Handler serves the payment routes.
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

// Register registers the routes. Starting a payment needs a login; the return and the cancel
// page do not, because PayPal on a phone often returns in another browser (the PayPal app opens
// the default browser), where nobody is logged in. The admin list needs management.access and
// manageEventsPermission – events.PermManage, handed in by internal/server because payments
// must not import internal/events (events imports payments).
func (h *Handler) Register(mux web.Router, manageEventsPermission auth.Permission) {
	mux.HandleFunc("POST /events/{id}/payment", h.guard.RequireLogin(h.startPayment))
	mux.HandleFunc("GET /events/{id}/payment/others", h.guard.RequireLogin(h.showOthers))
	mux.HandleFunc("POST /events/{id}/payment/others", h.guard.RequireLogin(h.editOthers))
	mux.HandleFunc("GET /events/{id}/payment/return", h.completePayment)
	mux.HandleFunc("GET /events/{id}/payment/cancel", h.cancelPayment)
	mux.HandleFunc("GET /management/events/{id}/payments", h.guard.RequireManagement(h.showAdminPayments, manageEventsPermission))
	mux.HandleFunc("POST /management/events/{id}/payments/shares/{shareID}/refund",
		h.guard.RequireManagement(h.refundShare, manageEventsPermission, PermRefund))
}

// startErrorMessage translates an error of Service.Start into a message with status; nil for
// errors without a message (logged and answered with 500).
func startErrorMessage(err error) *web.UserError {
	conflict := func(message string) *web.UserError {
		return &web.UserError{Status: http.StatusConflict, Message: message}
	}
	switch {
	case errors.Is(err, ErrEventNotFound):
		return web.ErrEventNotFound
	case errors.Is(err, ErrPayerNotFound):
		return web.ErrAccountNotFound
	case errors.Is(err, ErrUnavailable):
		return conflict(messages.Text("payments.unavailable"))
	case errors.Is(err, ErrNoEntryFee):
		return conflict(messages.Text("payments.no_entry_fee"))
	case errors.Is(err, ErrEventEnded):
		return conflict(messages.Text("payments.event_ended"))
	case errors.Is(err, ErrEventFull):
		var notEnoughSeats *NotEnoughSeatsError
		if errors.As(err, &notEnoughSeats) && notEnoughSeats.PeopleCount > 1 {
			return conflict(messages.TextWith("payments.event_full_people", notEnoughSeats.PeopleCount))
		}
		return conflict(messages.Text("payments.event_full"))
	case errors.Is(err, ErrRecipientsUnavailable):
		// The nicknames are what the payer typed: text only, escaped when shown
		var unavailable *RecipientsUnavailableError
		errors.As(err, &unavailable)
		return conflict(messages.TextWith("payments.recipients_unavailable", strings.Join(unavailable.Nicknames, ", ")))
	case errors.Is(err, ErrTooManyPeople):
		return &web.UserError{Status: http.StatusUnprocessableEntity, Message: messages.TextWith("payments.too_many_people", maxSharesPerPayment)}
	case errors.Is(err, ErrNoPeople):
		return &web.UserError{Status: http.StatusUnprocessableEntity, Message: messages.Text("payments.no_people")}
	case errors.Is(err, ErrTooManyLookups):
		return &web.UserError{Status: http.StatusTooManyRequests, Message: messages.Text("payments.too_many_lookups")}
	case errors.Is(err, ErrNotRegistered):
		return conflict(messages.Text("payments.not_registered"))
	case errors.Is(err, ErrAlreadyPaid):
		return conflict(messages.Text("payments.already_paid"))
	case errors.Is(err, ErrOrgaPaysNothing):
		return conflict(messages.Text("payments.orga_pays_nothing"))
	case errors.Is(err, ErrPaymentPending):
		return conflict(messages.Text("payments.payment_pending"))
	case errors.Is(err, ErrTooManyAttempts):
		return &web.UserError{Status: http.StatusTooManyRequests, Message: messages.Text("payments.too_many_attempts")}
	case errors.Is(err, ErrPayPalFailed):
		return &web.UserError{Status: http.StatusServiceUnavailable, Message: messages.Text("payments.paypal_failed")}
	}
	return nil
}

// startPayment (POST /events/{id}/payment, login required) starts paying the entry fee with
// PayPal – the payer's own and/or that of other people – and redirects (303, with HTMX HX-Redirect) to PayPal's approval page. The link comes
// from PayPal's answer and is checked by internal/paypal (https, PayPal's checkout host) – the
// documented exception to "redirects only to own paths". The card sends a plain form without
// hx-post, so the browser follows the redirect itself.
//
// Errors: 403 while impersonating (nobody pays with someone else's account), 404 for an unknown
// event or when the own account was just deleted, 409 if online payment is unavailable, the event is free, over or full (for all the
// people), the registration does not need a payment, or somebody cannot be paid for (the
// message names them but not why), 422 for more than ten or no people, 429 after too many
// attempts or lookups of nicknames, 503 if PayPal failed.
// Without HTMX these (except 403 and 404) become a flash on the event page, where the card
// explains the state; with HTMX the message comes as a toast.
//
// Form fields: "nickname" (repeatable; the other people to pay for) and "is_self_included"
// (only the value "false" leaves the payer out). The button on the event card sends neither:
// the payer pays for themselves, like before.
func (h *Handler) startPayment(w http.ResponseWriter, r *http.Request) {
	// 1. Who and which event
	currentUser := auth.CurrentUserFrom(r.Context())
	if currentUser.IsImpersonating() {
		h.render.Fail(w, r, &web.UserError{Status: http.StatusForbidden, Message: messages.Text("payments.impersonating")})
		return
	}
	eventID, found := web.PathID(r, "id")
	if !found {
		h.render.Fail(w, r, web.ErrEventNotFound)
		return
	}

	// 2. Start; errors with a message go back to the event page. The body is not trusted: more
	//    nickname values than MaxNicknamesRead are refused before anything is looked up
	_ = r.ParseForm() // an unreadable body leaves the fields empty: the payer pays for themselves
	nicknames := r.PostForm["nickname"]
	var err error
	var approveURL string
	if len(nicknames) > MaxNicknamesRead {
		err = ErrTooManyPeople
	} else {
		approveURL, err = h.service.Start(r.Context(), StartInput{EventID: eventID, PayerUserID: currentUser.ID, PayerNickname: currentUser.Nickname,
			IsSelfIncluded: r.PostFormValue("is_self_included") != "false", Nicknames: nicknames})
	}
	if err != nil {
		userError := startErrorMessage(err)
		switch {
		case userError == nil:
			h.render.Fail(w, r, err)
		case web.IsHTMX(r) || userError.Status == http.StatusNotFound:
			h.render.Fail(w, r, userError)
		default:
			web.SetFlash(w, web.KindError, userError.Message)
			http.Redirect(w, r, errorRedirectURL(eventID, err, nicknames), http.StatusSeeOther)
		}
		return
	}

	// 3. Off to PayPal
	web.Redirect(w, r, approveURL)
}

// errorRedirectURL is where a failed start goes: errors that are about the people (somebody cannot
// be paid for, too many or no people, too many lookups, not enough seats for several) go back to
// the page where the payer corrects the list; all others to the event page, whose card explains
// the state. The addresses are built from the event ID alone. A payment for the payer alone,
// as the button on the card starts it (no nicknames), always returns to the event page.
func errorRedirectURL(eventID int64, err error, nicknames []string) string {
	isAboutPeople := errors.Is(err, ErrRecipientsUnavailable) || errors.Is(err, ErrTooManyPeople) ||
		errors.Is(err, ErrNoPeople) || errors.Is(err, ErrTooManyLookups) || errors.Is(err, ErrEventFull)
	if isAboutPeople && len(nicknames) > 0 {
		return web.EventURL(eventID) + "/payment/others"
	}
	return web.EventURL(eventID)
}

// completePayment (GET /events/{id}/payment/return?token=<order ID>, no login) is where PayPal
// sends the payer after "Jetzt bezahlen": it captures the money (Service.CompleteReturn) and
// redirects to the event page (returnPath) with a flash for the outcome. For a restricted event
// the gate in internal/server lets it pass only for a viewer or a payer of the order who may see it.
//
// The documented exception to "GET changes nothing" (like the Discord OAuth2 return): PayPal
// returns with GET, the payer has already confirmed the payment at PayPal, the order is bound
// to account and event, and completing is idempotent – whoever knows a foreign order ID can
// only complete what its owner approved. Without login for the reason in Register. An unknown
// or malformed token, or one of another event, gets 404. If PayPal cannot be reached, nothing
// is charged yet; the flash says that the ticker tries again.
func (h *Handler) completePayment(w http.ResponseWriter, r *http.Request) {
	eventID, found := web.PathID(r, "id")
	if !found {
		h.render.Fail(w, r, web.ErrEventNotFound)
		return
	}
	result, err := h.service.CompleteReturn(r.Context(), eventID, r.URL.Query().Get("token"))
	switch {
	case errors.Is(err, ErrNotFound):
		h.render.Fail(w, r, web.ErrEventNotFound)
		return
	case errors.Is(err, ErrPayPalFailed) || errors.Is(err, ErrUnavailable):
		h.log.Warn("completing a payment after the return failed", "event", eventID, "error", err)
		web.SetFlash(w, web.KindInfo, messages.Text("payments.return_paypal_failed"))
		http.Redirect(w, r, h.returnPath(r, eventID), http.StatusSeeOther)
		return
	case err != nil:
		h.render.Fail(w, r, err)
		return
	}
	kind, message := returnFlash(result)
	web.SetFlash(w, kind, message)
	http.Redirect(w, r, h.returnPath(r, eventID), http.StatusSeeOther)
}

// returnPath is the page the way back from PayPal ends on: the event page, or – when the event is
// restricted and whoever is in this browser cannot see it (mostly: nobody is logged in there) –
// the login with the event page behind it, which would answer 404 otherwise. If that cannot be
// found out, the event page: the outcome of the payment is in the flash either way.
func (h *Handler) returnPath(r *http.Request, eventID int64) string {
	isVisible, err := h.service.IsEventVisible(r.Context(), eventID, eventaccess.ViewerOf(auth.CurrentUserFrom(r.Context())))
	if err != nil {
		h.log.Error("visibility of the event after the return from paypal unknown", "event", eventID, "err", err)
		return web.EventURL(eventID)
	}
	if !isVisible {
		return "/login?return_to=" + web.EventURL(eventID)
	}
	return web.EventURL(eventID)
}

// returnFlash returns kind and text of the flash after the return for the outcome of a payment.
// A payment of the payer for themselves alone keeps the messages that speak to "you"; every other
// one (several people, or one other person) gets messages that name the number of people and,
// when the capture was stopped by people's registrations, their nicknames.
func returnFlash(result ReturnResult) (kind, message string) {
	payment := result.Payment
	amount := web.FormatEuroCents(payment.AmountCents)
	if result.Summary.PeopleCount > 0 && !result.Summary.IsOnlyPayer {
		if kind, message, isHandled := returnFlashForPeople(result, amount); isHandled {
			return kind, message
		}
	}
	switch payment.Status {
	case StatusCompleted:
		return web.KindSuccess, messages.TextWith("payments.completed", amount)
	case StatusPending:
		return web.KindInfo, messages.Text("payments.pending")
	case StatusDeclined:
		return web.KindError, messages.Text("payments.declined")
	case StatusRefunded:
		return web.KindInfo, messages.Text("payments.refunded")
	case StatusExpired:
		if payment.HasStrandedCapture() {
			return web.KindError, messages.Text("payments.expired_captured")
		}
		return web.KindError, messages.Text("payments.expired")
	case StatusNotCaptured:
		switch payment.NotCapturedReason {
		case ReasonEventFull:
			return web.KindError, messages.Text("payments.not_captured_event_full")
		case ReasonEventEnded:
			return web.KindError, messages.Text("payments.not_captured_event_ended")
		case ReasonNotRegistered:
			return web.KindError, messages.Text("payments.not_captured_not_registered")
		default:
			return web.KindInfo, messages.Text("payments.not_captured_already_paid")
		}
	}
	return web.KindInfo, messages.Text("payments.not_approved")
}

// returnFlashForPeople returns the flash for the outcomes of a payment for other people that
// differ from the one for oneself (isHandled false = the plain message fits).
func returnFlashForPeople(result ReturnResult, amount string) (kind, message string, isHandled bool) {
	people := map[string]any{"People": result.Summary.PeopleCount, "Amount": amount,
		"Nicknames": strings.Join(result.Summary.BlockedNicknames, ", ")}
	switch result.Payment.Status {
	case StatusCompleted:
		return web.KindSuccess, messages.TextWith("payments.completed_people", people), true
	case StatusPending:
		return web.KindInfo, messages.TextWith("payments.pending_people", people), true
	case StatusNotCaptured:
		switch result.Payment.NotCapturedReason {
		case ReasonEventFull:
			return web.KindError, messages.TextWith("payments.not_captured_event_full_people", people), true
		case ReasonNotRegistered, ReasonAlreadyPaid:
			return web.KindError, messages.TextWith("payments.not_captured_people_blocked", people), true
		}
	}
	return "", "", false
}

// cancelPayment (GET /events/{id}/payment/cancel, no login) is where PayPal sends the payer
// after "Abbrechen". It changes nothing – the unapproved order expires and the ticker gives the
// payment up – and redirects to the event page (returnPath) with a flash that nothing was charged.
func (h *Handler) cancelPayment(w http.ResponseWriter, r *http.Request) {
	eventID, found := web.PathID(r, "id")
	if !found {
		h.render.Fail(w, r, web.ErrEventNotFound)
		return
	}
	web.SetFlash(w, web.KindInfo, messages.Text("payments.cancelled"))
	http.Redirect(w, r, h.returnPath(r, eventID), http.StatusSeeOther)
}
