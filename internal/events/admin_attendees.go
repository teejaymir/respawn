// Participant list of an event in the management area: filter, registering through the orga,
// status changes, withdrawing and refunding. What follows such a change is in service_attendees.go.

package events

import (
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"respawn/internal/attendance"
	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/internal/payments"
	"respawn/web"
)

// ---------- Participant list ----------

// attendeesData feeds the participant list (fragment admin_event_attendees)
// including summary, filter and search for registering. The counts always apply
// to all registrations, the rows only to the filter.
type attendeesData struct {
	Event           Event
	Rows            []attendeeRow
	StatusOptions   []statusOption // all statuses, for the filter
	PaidCount       int
	RegisteredCount int
	OrgaCount       int
	// CanRefund: the viewer has payments.refund – only then the rows show "Erstatten".
	// Precomputed here; the refund route checks the permission itself.
	CanRefund bool

	// Filter and paging (URL parameters q, status, page – like the user list)
	Query        string
	StatusFilter string
	Total        int
	Offset       int // for the running number in the table
	web.Pagination
	// FilterQuery holds q, status and page as URL parameters. They are appended to the
	// addresses for changing status and withdrawing, so that the list is reloaded afterwards with
	// the same filter. template.URL, because html/template would otherwise escape "&"
	// and "="; built with url.Values.Encode, so it is safe.
	FilterQuery template.URL
}

// attendeeRow is a row of the participant list with the age at the start of the event.
type attendeeRow struct {
	Attendee
	AgeAtStart int
	HasNoAge   bool // birth date missing (account created from a Keycloak login): no age to show
	IsUnderage bool // younger than the minimum age – only possible if the orga registered them
	// StatusChoices are the statuses the orga can give the person (newStatusChoices).
	StatusChoices []statusOption
	// Share is the pending or completed PayPal share of the registration (the part of a PayPal
	// payment that pays this person); nil = none. Removing or downgrading such a person warns
	// that the money is not refunded on its own.
	Share *payments.HeldShare
}

// IsPaidByOther tells whether somebody else than the participant paid the share (also a payer
// whose account was deleted): the badge then names the payer and the refund dialog says where
// the money goes.
func (row attendeeRow) IsPaidByOther() bool {
	return row.Share != nil && row.Share.PayerUserID != row.UserID
}

// IsPayerDeleted tells whether the account that paid the share is gone, so there is no name to show.
func (row attendeeRow) IsPayerDeleted() bool {
	return row.Share != nil && row.Share.PayerUserID == 0
}

// statusOption is an entry of the status choice.
type statusOption struct {
	Value string
	Label string
}

// newStatusOptions returns all statuses in the order of the selection fields.
func newStatusOptions() []statusOption {
	options := make([]statusOption, len(attendance.Statuses))
	for i, status := range attendance.Statuses {
		options[i] = statusOption{Value: status, Label: attendance.StatusLabel(status)}
	}
	return options
}

// newStatusChoices returns the statuses the orga can give a person with currentStatus ("" = not registered yet). A free
// event does not offer "bezahlt", because nobody pays there; who has the status from earlier keeps it. Only the
// choice – the server accepts the status anyway, it takes nothing away from anybody.
func newStatusChoices(event Event, currentStatus string) []statusOption {
	return slices.DeleteFunc(newStatusOptions(), func(option statusOption) bool {
		return event.IsFree() && option.Value == attendance.StatusPaid && currentStatus != attendance.StatusPaid
	})
}

// candidatesData feeds the hit list of the search "Teilnehmer anmelden"
// (fragment admin_event_candidates).
type candidatesData struct {
	Event         Event
	Query         string
	Candidates    []Candidate
	StatusOptions []statusOption
}

// loadAttendees loads the participant list of an event with the filter from the
// URL (q, status, page; the page capped like web.PageNumber). The event is reloaded for this
// so that the counts match after changes. A page behind the end shows the last page instead.
func (h *Handler) loadAttendees(r *http.Request, eventID int64) (attendeesData, error) {
	// 1. Read the filter from the URL (also for POST/DELETE: there it is on the address);
	//    an unknown status shows all
	urlValues := r.URL.Query()
	data := attendeesData{Query: strings.TrimSpace(urlValues.Get("q")), StatusFilter: urlValues.Get("status"),
		StatusOptions: newStatusOptions(), CanRefund: auth.CurrentUserFrom(r.Context()).Can(payments.PermRefund)}
	if !attendance.IsKnownStatus(data.StatusFilter) {
		data.StatusFilter = ""
	}
	loaded, err := h.service.LoadAttendeePage(r.Context(), eventID, data.Query, data.StatusFilter, web.PageNumberFrom(urlValues))
	if err != nil {
		return attendeesData{}, err
	}

	// 2. Rows with age at the start, counts, paging
	data.Event, data.Total, data.Offset = loaded.Event, loaded.Total, web.Offset(loaded.Page, attendeesPerPage)
	data.PaidCount = loaded.CountsByStatus[attendance.StatusPaid]
	data.RegisteredCount = loaded.CountsByStatus[attendance.StatusRegistered]
	data.OrgaCount = loaded.CountsByStatus[attendance.StatusOrga]
	startDay := data.Event.StartsAt.In(h.location)
	for _, attendee := range loaded.Attendees {
		var share *payments.HeldShare
		if successfulShare, hasShare := loaded.SharesByUserID[attendee.UserID]; hasShare {
			share = &successfulShare
		}
		data.Rows = append(data.Rows, newAttendeeRow(data.Event, attendee, share, startDay))
	}
	data.Pagination = web.NewPagination(loaded.Page, loaded.Total, attendeesPerPage, func(pageNumber int) string {
		return web.ListURL(managementEventURL(eventID), attendeeFilter(data.Query, data.StatusFilter), pageNumber)
	})
	data.FilterQuery = template.URL(web.ListQuery(attendeeFilter(data.Query, data.StatusFilter), loaded.Page))
	return data, nil
}

// newAttendeeRow builds a row of the participant list: the age on startDay (the start of the
// event in the configured time zone), whether it is below the minimum age, the PayPal share (nil = none), and the
// statuses to choose from.
func newAttendeeRow(event Event, attendee Attendee, share *payments.HeldShare, startDay time.Time) attendeeRow {
	row := attendeeRow{Attendee: attendee, Share: share, StatusChoices: newStatusChoices(event, attendee.Status)}
	row.AgeAtStart, row.HasNoAge, row.IsUnderage = ageOnDay(attendee.BirthDate, startDay, event.MinAge)
	// The list shows the age, not the birth date: templates get only what the viewer may see
	row.BirthDate = time.Time{}
	return row
}

// attendeeFilter returns the participant filter as URL parameters for web.ListURL / web.ListQuery.
func attendeeFilter(query, status string) url.Values {
	return url.Values{"q": {query}, "status": {status}}
}

// ---------- Registered users ----------

// removeAttendee (DELETE /management/events/{id}/attendees/{userID}) withdraws a
// user from the event (Service.RemoveAttendee). The response is
// the reloaded list (fragment admin_event_attendees), so that the
// count is correct too.
func (h *Handler) removeAttendee(w http.ResponseWriter, r *http.Request) {
	event, found := h.loadAdminEvent(w, r)
	if !found {
		return
	}
	userID, found := web.PathID(r, "userID")
	if !found {
		h.render.Fail(w, r, errAttendeeNotFound)
		return
	}
	change, err := h.service.RemoveAttendee(r.Context(), event.ID, userID)
	if err != nil {
		h.render.Fail(w, r, goneError(err))
		return
	}
	attendees, err := h.loadAttendees(r, event.ID)
	if err != nil {
		h.render.Fail(w, r, goneError(err))
		return
	}
	toastKind := web.KindSuccess
	if change.IsPaymentHeld {
		toastKind = web.KindInfo
	}
	web.Toast(w, toastKind, messages.Text("events.attendee_removed")+attendeeChangeNotes(change))
	h.render.Partial(w, http.StatusOK, "admin_event_attendees", attendees)
}

// showAttendeeCandidates (GET /management/events/{id}/attendees/candidates?q=…)
// searches active users who are not registered yet, for the section "Teilnehmer anmelden". Empty search =
// empty list. The response is the fragment admin_event_candidates (HTMX only).
func (h *Handler) showAttendeeCandidates(w http.ResponseWriter, r *http.Request) {
	event, found := h.loadAdminEvent(w, r)
	if !found {
		return
	}
	data := candidatesData{Event: event, Query: strings.TrimSpace(r.FormValue("q")), StatusOptions: newStatusChoices(event, "")}
	candidates, err := h.service.SearchCandidates(r.Context(), event.ID, data.Query)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	data.Candidates = candidates
	h.render.Partial(w, http.StatusOK, "admin_event_candidates", data)
}

// addAttendee (POST /management/events/{id}/attendees, fields user_id and status)
// registers a user through the orga, or sets the status of an existing registration
// (Service.AddAttendee). The response is the reloaded list (HTMX only).
// Unknown and blocked accounts get 404, an unknown status 422.
func (h *Handler) addAttendee(w http.ResponseWriter, r *http.Request) {
	event, found := h.loadAdminEvent(w, r)
	if !found {
		return
	}
	// An unreadable ID becomes one no account has: the service then checks the status first
	userID, _ := strconv.ParseInt(r.PostFormValue("user_id"), 10, 64)
	status := r.PostFormValue("status")
	change, err := h.service.AddAttendee(r.Context(), auth.CurrentUserFrom(r.Context()), event.ID, userID, status)
	if err != nil {
		h.render.Fail(w, r, goneError(err))
		return
	}
	h.respondWithAttendees(w, r, event.ID, messages.TextWith("events.attendee_registered_as",
		map[string]any{"Nickname": change.Nickname, "Status": attendance.StatusLabel(status)}), change)
}

// updateAttendeeStatus (POST /management/events/{id}/attendees/{userID}/status,
// field status) changes the status of a registration (Service.ChangeAttendeeStatus) – triggered by the
// choice field in the list. The toast reports what went with the old status. The response
// is the reloaded list (HTMX only).
func (h *Handler) updateAttendeeStatus(w http.ResponseWriter, r *http.Request) {
	event, found := h.loadAdminEvent(w, r)
	if !found {
		return
	}
	// An unreadable ID belongs to nobody who is registered: the service then checks the status first
	userID, _ := web.PathID(r, "userID")
	status := r.PostFormValue("status")
	change, err := h.service.ChangeAttendeeStatus(r.Context(), event.ID, userID, status)
	if err != nil {
		h.render.Fail(w, r, goneError(err))
		return
	}
	h.respondWithAttendees(w, r, event.ID, messages.TextWith("events.status_changed", attendance.StatusLabel(status)), change)
}

// refundAttendee (POST /management/events/{id}/attendees/{userID}/refund, management.access,
// events.manage and payments.refund) refunds the newest completed PayPal share of the
// registration in full (Service.RefundAttendee). The response is the reloaded list with
// the toast "25,00 € an X erstattet" (HTMX only).
//
// Errors: 404 for an unknown event (or a malformed user ID), 409 without a completed payment,
// while PayPal is not set up, while money of the payment went back that nobody accounts for or when PayPal refuses the refund, 503 when PayPal cannot be
// reached – in every error case nothing changed (the message comes as a toast).
func (h *Handler) refundAttendee(w http.ResponseWriter, r *http.Request) {
	event, found := h.loadAdminEvent(w, r)
	if !found {
		return
	}
	userID, found := web.PathID(r, "userID")
	if !found {
		h.render.Fail(w, r, errAttendeeNotFound)
		return
	}
	change, err := h.service.RefundAttendee(r.Context(), auth.CurrentUserFrom(r.Context()), event.ID, userID)
	if err != nil {
		if userError := payments.RefundErrorMessage(err); userError != nil {
			err = userError
		}
		h.render.Fail(w, r, goneError(err))
		return
	}
	h.respondWithAttendees(w, r, event.ID, messages.TextWith("events.payment_refunded", map[string]any{
		"Amount": web.FormatEuroCents(change.RefundedCents), "Nickname": change.Nickname}), change)
}

// respondWithAttendees returns the participant list anew after a change and
// shows the message – in case of overbooking a warning instead (the orga may
// assign more seats, but should notice it). What the change took away is appended to both
// (attendeeChangeNotes).
func (h *Handler) respondWithAttendees(w http.ResponseWriter, r *http.Request, eventID int64, message string, change AttendeeChange) {
	data, err := h.loadAttendees(r, eventID)
	if err != nil {
		h.render.Fail(w, r, goneError(err))
		return
	}
	notes := attendeeChangeNotes(change)
	switch {
	case data.Event.IsOverbooked():
		web.Toast(w, web.KindInfo, messages.TextWith("events.limit_exceeded", data.Event)+notes)
	case change.IsRefundRepeated:
		web.Toast(w, web.KindInfo, message+notes)
	default:
		web.Toast(w, web.KindSuccess, message+notes)
	}
	h.render.Partial(w, http.StatusOK, "admin_event_attendees", data)
}

// ---------- Notes after a change ----------

// tournamentEntriesRemovedNote adds to the message when someone had to leave tournaments.
var tournamentEntriesRemovedNote = " " + messages.Text("events.tournament_entries_removed_note")

// attendeeChangeNotes returns the additions for the toast after a change by the orga: attendance and shifts,
// tournaments, money at PayPal, the seat, a repeated refund – in this order. "" or starting with a space.
func attendeeChangeNotes(change AttendeeChange) string {
	notes := ""
	if change.HasLeftTeam {
		notes += " " + messages.Text("events.team_data_removed_note")
	}
	if change.HasLeftTournaments {
		notes += tournamentEntriesRemovedNote
	}
	if change.IsPaymentHeld {
		notes += " " + messages.Text("events.payment_not_refunded_note")
	}
	if change.ReleasedSeat != nil {
		notes += " " + messages.TextWith("events.seat_released_note", change.ReleasedSeat.Label())
	}
	if change.IsRefundRepeated {
		notes += " " + messages.Text("payments.refund_repeated_note")
	}
	return notes
}
