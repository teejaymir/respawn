// HTTP in the admin: the list of all payments of an event (Verwaltung → Events → PayPal-Zahlungen)
// with the people of each payment, the refund of a share whose account was deleted, and the
// messages for a failed refund. The refund of a person with an account and the page "In PayPal erstattet"
// live in internal/events, because both take people out of tournaments.

package payments

import (
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// adminPaymentsPerPage: rows per page of the admin list.
const adminPaymentsPerPage = 50

// adminPaymentsPageData feeds the page management_event_payments.
type adminPaymentsPageData struct {
	EventID       int64
	EventName     string
	Summary       Summary
	Rows          []PaymentRow
	Statuses      []string // the choices of the status filter
	StatusFilter  string   // "" = all
	Total         int      // rows matching the filter
	IsPayPalReady bool     // PayPal is set up – otherwise the page says so
	CanRefund     bool     // the viewer has payments.refund – only then the rows show "Erstatten"
	// FilterQuery holds status and page as URL parameters; the refund buttons carry them, so the
	// orga lands on the same list again.
	FilterQuery template.URL
	web.Pagination
}

// refundLinkData feeds the fragment admin_paypal_refund_link.
type refundLinkData struct {
	EventID, PaymentID, ShareID int64
	FilterQuery                 template.URL
}

// RefundLink describes the button "In PayPal erstattet" of a person, or of a payment with stranded money (shareID 0).
func (data adminPaymentsPageData) RefundLink(paymentID, shareID int64) refundLinkData {
	return refundLinkData{EventID: data.EventID, PaymentID: paymentID, ShareID: shareID, FilterQuery: data.FilterQuery}
}

// ListFilter says which part of the payment list somebody looks at. The addresses of the actions carry it, so the orga
// lands on the same list again.
type ListFilter struct {
	Status string // one of Statuses; "" = all
	Page   int    // from 1
}

// ReadListFilter reads status and page of the query; an unknown status shows all.
func ReadListFilter(r *http.Request) ListFilter {
	filter := ListFilter{Status: r.URL.Query().Get("status"), Page: web.PageNumber(r)}
	if !IsKnownStatus(filter.Status) {
		filter.Status = ""
	}
	return filter
}

// AddTo appends the filter to an address without a query.
func (filter ListFilter) AddTo(path string) string {
	return web.ListURL(path, url.Values{"status": {filter.Status}}, filter.Page)
}

// ListURL is the address of the payment list of an event with this filter.
func (filter ListFilter) ListURL(eventID int64) string {
	return filter.AddTo(fmt.Sprintf("/management/events/%d/payments", eventID))
}

// showAdminPayments (GET /management/events/{id}/payments?status=…&page=…, management.access and
// events.manage) lists every payment of the event, the newest first, adminPaymentsPerPage per
// page, optionally filtered by status (an unknown status shows all). Only reads. An unknown
// event is a 404.
func (h *Handler) showAdminPayments(w http.ResponseWriter, r *http.Request) {
	// 1. Event and filter
	eventID, found := web.PathID(r, "id")
	if !found {
		h.render.Fail(w, r, web.ErrEventNotFound)
		return
	}
	filter := ReadListFilter(r)

	// 2. Counts and one page of rows
	list, err := h.service.LoadPaymentList(r.Context(), eventID, filter.Status, adminPaymentsPerPage, web.Offset(filter.Page, adminPaymentsPerPage))
	if err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, web.ErrEventNotFound))
		return
	}
	data := adminPaymentsPageData{EventID: eventID, EventName: list.EventName, Summary: list.Summary, Rows: list.Rows,
		Statuses: Statuses, StatusFilter: filter.Status, Total: list.Total, IsPayPalReady: list.IsPayPalReady,
		CanRefund:   auth.CurrentUserFrom(r.Context()).Can(PermRefund),
		FilterQuery: template.URL(web.ListQuery(url.Values{"status": {filter.Status}}, filter.Page))}
	data.Pagination = web.NewPagination(filter.Page, list.Total, adminPaymentsPerPage, func(pageNumber int) string {
		return ListFilter{Status: filter.Status, Page: pageNumber}.ListURL(eventID)
	})
	h.render.ManagementPage(w, r, http.StatusOK, "management_event_payments",
		messages.TextWith("payments.admin_title", list.EventName), "events", data)
}

// refundShare (POST /management/events/{id}/payments/shares/{shareID}/refund, management.access,
// events.manage and payments.refund) refunds a paid share whose participant deleted their
// account. The optional parameters status and page of the query say which list to return to.
// On success a flash message with the amount and the redirect to the list (HX-Redirect with
// HTMX); the address is built from the event ID and the checked filter only.
//
// Errors: 404 for an unknown share or one of another event, 409 for a share that is not paid
// or still has an account (that one is refunded in the participant list), while PayPal is not
// set up, while money went back that nobody accounts for or when PayPal refuses the refund, 503 when PayPal cannot be reached – in every error
// case nothing changed.
func (h *Handler) refundShare(w http.ResponseWriter, r *http.Request) {
	// 1. IDs
	eventID, isEventFound := web.PathID(r, "id")
	shareID, isShareFound := web.PathID(r, "shareID")
	if !isEventFound || !isShareFound {
		h.render.Fail(w, r, errShareNotFound())
		return
	}

	// 2. Refund at PayPal and in Respawn
	result, err := h.service.RefundShare(r.Context(), auth.CurrentUserFrom(r.Context()), eventID, shareID)
	if userError := RefundErrorMessage(err); userError != nil {
		err = userError
	}
	if err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errShareNotFound()))
		return
	}

	// 3. The list again with the message
	message := messages.TextWith("payments.share_refunded", web.FormatEuroCents(result.Share.AmountCents))
	if result.IsRepeated {
		web.SetFlash(w, web.KindInfo, message+" "+messages.Text("payments.refund_repeated_note"))
	} else {
		web.SetFlash(w, web.KindSuccess, message)
	}
	web.Redirect(w, r, ReadListFilter(r).ListURL(eventID))
}

// errShareNotFound is the 404 for an unknown share or one of another event.
func errShareNotFound() *web.UserError {
	return &web.UserError{Status: http.StatusNotFound, Message: messages.Text("payments.share_not_found")}
}

// RefundErrorMessage translates an error of Service.Refund or RefundShare into a message with status for the
// participant list; nil for errors without a message (logged and answered with 500).
func RefundErrorMessage(err error) *web.UserError {
	var unassigned *UnassignedRefundError
	switch {
	case errors.As(err, &unassigned):
		return &web.UserError{Status: http.StatusConflict,
			Message: messages.TextWith("payments.refund_unassigned", web.FormatEuroCents(unassigned.AmountCents))}
	case errors.Is(err, ErrNothingToRefund):
		return &web.UserError{Status: http.StatusConflict, Message: messages.Text("payments.nothing_to_refund")}
	case errors.Is(err, ErrUnavailable):
		return &web.UserError{Status: http.StatusConflict, Message: messages.Text("payments.refund_unavailable")}
	case errors.Is(err, ErrRefundOtherMode):
		return &web.UserError{Status: http.StatusConflict, Message: messages.Text("payments.refund_other_mode")}
	case errors.Is(err, ErrRefundRefused):
		return &web.UserError{Status: http.StatusConflict, Message: messages.Text("payments.refund_refused")}
	case errors.Is(err, ErrRefundAmountUnknown):
		return &web.UserError{Status: http.StatusConflict, Message: messages.Text("payments.refund_amount_unknown")}
	case errors.Is(err, ErrPayPalFailed):
		return &web.UserError{Status: http.StatusServiceUnavailable, Message: messages.Text("payments.refund_paypal_failed")}
	}
	return nil
}

// RecordErrorMessage translates an error of Service.PreviewPayPalRefund or RecordPayPalRefund into a message with
// status, also for the Problem of a preview; nil for nil and for errors without a message (logged and answered with 500).
func RecordErrorMessage(err error) *web.UserError {
	conflict := func(message string) *web.UserError {
		return &web.UserError{Status: http.StatusConflict, Message: message}
	}
	switch {
	case errors.Is(err, ErrNotFound):
		return errShareNotFound()
	case errors.Is(err, ErrNothingToRecord):
		return conflict(messages.Text("payments.nothing_to_record"))
	case errors.Is(err, ErrUnavailable):
		return conflict(messages.Text("payments.record_unavailable"))
	case errors.Is(err, ErrRefundOtherMode):
		return conflict(messages.Text("payments.record_other_mode"))
	case errors.Is(err, ErrCaptureNotShown):
		return conflict(messages.Text("payments.record_capture_not_shown"))
	case errors.Is(err, ErrPayPalFailed):
		return &web.UserError{Status: http.StatusServiceUnavailable, Message: messages.Text("payments.record_paypal_failed")}
	}
	return nil
}
