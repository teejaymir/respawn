// HTTP for the page "In PayPal erstattet" (Verwaltung → Events → PayPal-Zahlungen): shows what PayPal says about the
// refunds of a payment and records it. The page takes the place of a confirmation, because Respawn has to ask PayPal
// before it can name amounts and people. It lives here and not in internal/payments, because the people who lose the
// status "paid" also have to leave tournaments.

package events

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/internal/payments"
	"respawn/web"
)

// payPalRefundPageData feeds the page management_event_paypal_refund.
type payPalRefundPageData struct {
	ListURL string // the payment list with the filter the orga came from
	Form    payPalRefundFormData
}

// payPalRefundFormData feeds the fragment admin_paypal_refund_form.
type payPalRefundFormData struct {
	Preview     payments.PayPalRefundPreview
	ShareID     int64  // the person whose button was clicked; 0 for a payment with stranded money
	ActionURL   string // where the form goes, with the filter of the list
	ListURL     string
	AmountValue string
	Errors      web.FieldErrors
	// ErrorMessage stands above the button: PayPal could not be asked, or its answer changed since the page was loaded.
	ErrorMessage string
}

// IsAmountTooSmall reports whether what went back does not cover the full entry fee of the person: the page then warns,
// and leaves the field empty.
func (form payPalRefundFormData) IsAmountTooSmall() bool {
	return form.Preview.UnassignedCents < form.Preview.Person().AmountCents
}

// showPayPalRefund (GET /management/events/{id}/payments/{paymentID}/paypal-refund?share_id=…, management.access,
// events.manage and payments.refund) asks PayPal what went back of the payment and shows what can be recorded. Changes
// nothing, not even the last error under Admin → PayPal. status and page of the query are the filter of the list.
//
// If PayPal cannot be asked, the page says why. Errors: 404 for an unknown event or payment, one of another event, or a
// person who does not belong to it; 409 if the payment or the person holds no money any more.
func (h *Handler) showPayPalRefund(w http.ResponseWriter, r *http.Request) {
	event, paymentID, found := h.loadPaymentAddress(w, r)
	if !found {
		return
	}
	shareID, _ := strconv.ParseInt(r.URL.Query().Get("share_id"), 10, 64)
	form, err := h.loadPayPalRefundForm(r, event.ID, paymentID, shareID)
	if err != nil {
		h.render.Fail(w, r, payPalRefundError(err))
		return
	}
	h.renderPayPalRefundPage(w, r, http.StatusOK, form)
}

// recordPayPalRefund (POST, same address and permissions) asks PayPal again and records what went back: for the person
// share_id with amount, or with is_whole_payment for everybody the page named. On success a flash message and the
// redirect to the list (HX-Redirect with HTMX).
//
// An amount that does not fit, or an answer of PayPal that changed since the page was loaded, shows the form again with the
// new state (200 with HTMX, else the page with 422). Errors: those of showPayPalRefund, 409 while PayPal is not
// set up, in the other mode or if it does not know the payment, 503 when it cannot be reached. Nothing changed then.
// Only if taking somebody out of the tournaments fails, the refund is recorded already although the answer is a 500.
func (h *Handler) recordPayPalRefund(w http.ResponseWriter, r *http.Request) {
	// 1. Read the form; an unreadable amount is 0, which the service refuses at the field
	event, paymentID, found := h.loadPaymentAddress(w, r)
	if !found {
		return
	}
	shareID, _ := strconv.ParseInt(r.PostFormValue("share_id"), 10, 64)
	amountValue := web.TruncateRunes(r.PostFormValue("amount"), maxAmountLength)
	amountCents, _ := web.ParseEuroCents(amountValue)
	input := payments.PayPalRefundInput{EventID: event.ID, PaymentID: paymentID, ShareID: shareID, AmountCents: amountCents,
		IsWholePayment: r.PostFormValue("is_whole_payment") == "true"}

	// 2. Record it; whatever the orga can correct comes back as the form with what PayPal says now
	recorded, hasLeftTournaments, err := h.service.RecordPayPalRefund(r.Context(), auth.CurrentUserFrom(r.Context()), input)
	var fieldErrors web.FieldErrors
	if errors.As(err, &fieldErrors) || errors.Is(err, payments.ErrRefundsChanged) {
		form, err := h.loadPayPalRefundForm(r, event.ID, paymentID, shareID)
		if err != nil {
			h.render.Fail(w, r, payPalRefundError(err))
			return
		}
		form.AmountValue = amountValue
		form.showInputError(fieldErrors)
		h.render.InvalidForm(w, r, "admin_paypal_refund_form", form, func(status int) { h.renderPayPalRefundPage(w, r, status, form) })
		return
	}
	if err != nil {
		h.render.Fail(w, r, payPalRefundError(err))
		return
	}

	// 3. The list again with the message
	web.SetFlash(w, web.KindSuccess, recordedRefundMessage(recorded, hasLeftTournaments))
	web.Redirect(w, r, payments.ReadListFilter(r).ListURL(event.ID))
}

// ---------- Parts ----------

// maxAmountLength is the maxlength of the amount field.
const maxAmountLength = 12

// loadPaymentAddress loads the event of the address and reads the ID of the payment; on errors the response is already written.
func (h *Handler) loadPaymentAddress(w http.ResponseWriter, r *http.Request) (event Event, paymentID int64, found bool) {
	event, found = h.loadAdminEvent(w, r)
	if !found {
		return Event{}, 0, false
	}
	paymentID, found = web.PathID(r, "paymentID")
	if !found {
		h.render.Fail(w, r, payPalRefundError(payments.ErrNotFound))
	}
	return event, paymentID, found
}

// loadPayPalRefundForm asks PayPal and prepares the form. The amount is filled in only if it covers the full entry fee:
// otherwise the money may be for several people, and only the orga knows how much of it was for this one.
func (h *Handler) loadPayPalRefundForm(r *http.Request, eventID, paymentID, shareID int64) (payPalRefundFormData, error) {
	preview, err := h.service.PreviewPayPalRefund(r.Context(), eventID, paymentID, shareID)
	if err != nil {
		return payPalRefundFormData{}, err
	}
	filter := payments.ReadListFilter(r)
	form := payPalRefundFormData{Preview: preview, ShareID: shareID, ListURL: filter.ListURL(eventID),
		ActionURL: filter.AddTo(fmt.Sprintf("/management/events/%d/payments/%d/paypal-refund", eventID, paymentID))}
	if preview.Outcome == payments.RefundOutcomePart && !form.IsAmountTooSmall() {
		form.AmountValue = formatEntryFeeValue(preview.Person().AmountCents)
	}
	if userError := payments.RecordErrorMessage(preview.Problem); userError != nil {
		form.ErrorMessage = userError.Message
	}
	return form, nil
}

// showInputError puts the errors of a submitted form where the page can show them: at the amount if there still is a
// field, else above the button. Without fieldErrors PayPal's answer changed; a problem with PayPal itself goes first.
func (form *payPalRefundFormData) showInputError(fieldErrors web.FieldErrors) {
	switch {
	case form.ErrorMessage != "":
	case len(fieldErrors) == 0:
		form.ErrorMessage = messages.Text("payments.refunds_changed")
	case form.Preview.Outcome == payments.RefundOutcomePart:
		form.Errors = fieldErrors
	default:
		form.ErrorMessage = fieldErrors["amount"]
	}
}

// renderPayPalRefundPage writes the whole page.
func (h *Handler) renderPayPalRefundPage(w http.ResponseWriter, r *http.Request, status int, form payPalRefundFormData) {
	h.render.ManagementPage(w, r, status, "management_event_paypal_refund", messages.Text("payments.record_title"), "events",
		payPalRefundPageData{ListURL: form.ListURL, Form: form})
}

// payPalRefundError gives an error of the refund page its message and status. It comes before goneError, which takes a
// missing payment for a missing event.
func payPalRefundError(err error) error {
	if userError := payments.RecordErrorMessage(err); userError != nil {
		return userError
	}
	return goneError(err)
}

// recordedRefundMessage tells what was recorded, for whom, and what those people lost.
func recordedRefundMessage(recorded payments.RecordedPayPalRefund, hasLeftTournaments bool) string {
	refundedCents, releasedSeatCount := 0, 0
	for _, person := range recorded.People {
		refundedCents += person.RefundedCents
		if person.ReleasedSeat != nil {
			releasedSeatCount++
		}
	}
	nickname := ""
	if len(recorded.People) == 1 {
		nickname = recorded.People[0].Nickname
	}
	message := messages.TextWith("payments.refund_recorded", map[string]any{"IsDeclined": recorded.Payment.Status == payments.StatusDeclined,
		"Amount": web.FormatEuroCents(refundedCents), "PeopleCount": len(recorded.People), "Nickname": nickname})
	if hasLeftTournaments {
		message += tournamentEntriesRemovedNote
	}
	if releasedSeatCount > 0 {
		message += " " + messages.TextWith("payments.seats_released_note", releasedSeatCount)
	}
	return message
}
