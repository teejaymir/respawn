// Management of the events in the management area: list, page of an event, deletion. The form
// is in admin_form.go, the participant list in admin_attendees.go.

package events

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/internal/payments"
	"respawn/internal/seats"
	"respawn/internal/teamplan"
	"respawn/internal/tournaments"
	"respawn/web"
)

// adminPerPage: entries per page in the management list.
const adminPerPage = 25

// ---------- List ----------

// adminListData feeds the management list.
type adminListData struct {
	Events []Event
	Total  int
	web.Pagination
}

// listEvents (GET /management/events) shows all events (latest start first) with
// status and number of registered users.
func (h *Handler) listEvents(w http.ResponseWriter, r *http.Request) {
	page := web.PageNumber(r)
	allEvents, total, err := h.service.List(r.Context(), adminPerPage, web.Offset(page, adminPerPage))
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	data := adminListData{
		Events: allEvents, Total: total,
		Pagination: web.NewPagination(page, total, adminPerPage, func(pageNumber int) string {
			return web.ListURL("/management/events", nil, pageNumber)
		}),
	}
	h.render.ManagementPage(w, r, http.StatusOK, "management_events", messages.Text("events.admin_title"), "events", data)
}

// ---------- Page of an event ----------

// eventPageData feeds the page of an event in the admin (management_event): key data,
// team planning (short info), tournaments, PayPal payments, participant list and deletion.
type eventPageData struct {
	Event       Event
	Team        teamplan.Summary
	Seats       *seats.Summary      // card "Platzvergabe"; nil without seating plan – then no card
	Tournaments *tournamentsSummary // nil without permission tournaments.manage – then no card
	// VisibleRoles see a restricted event (empty if none is selected or it is not restricted)
	VisibleRoles []VisibleRole
	// Payments feeds the card "PayPal-Zahlungen" (shown with an entry fee or any payment).
	Payments  payments.Summary
	Attendees attendeesData
}

// tournamentsSummary feeds the card "Tournaments" on the admin page of the
// event (fragment admin_event_tournaments in partials/tournaments_admin.html).
type tournamentsSummary struct {
	EventID int64
	Rows    []tournamentRow
}

// tournamentRow is a tournament in the card "Tournaments" (admin and
// event page) with a preformatted start time ("Sa 21.11., 14:00" as in team planning).
type tournamentRow struct {
	tournaments.Tournament
	StartsAtLabel string
}

// loadAdminEvent loads the event from the path; on errors the response is
// already written.
func (h *Handler) loadAdminEvent(w http.ResponseWriter, r *http.Request) (Event, bool) {
	return web.LoadByPathID(h.render, w, r, "id", web.ErrEventNotFound, func(ctx context.Context, eventID int64) (Event, error) {
		return h.service.Get(ctx, eventID, 0)
	})
}

// showAdminEvent (GET /management/events/{id}?q=…&status=…&page=…) shows the page of an
// event: key data (edit only via the button), participant list with
// search, status filter and paging, deletion. If HTMX filters the list, only
// the result table is returned (fragment admin_event_attendee_results).
func (h *Handler) showAdminEvent(w http.ResponseWriter, r *http.Request) {
	event, found := h.loadAdminEvent(w, r)
	if !found {
		return
	}
	attendees, err := h.loadAttendees(r, event.ID)
	if err != nil {
		h.render.Fail(w, r, goneError(err))
		return
	}
	if web.SelectPartial(w, r) {
		h.render.Partial(w, http.StatusOK, "admin_event_attendee_results", attendees)
		return
	}
	team, err := h.teamplanHandler.LoadSummary(r.Context(), event.ID)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	paymentSummary, err := h.paymentService.LoadSummary(r.Context(), event.ID)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	seatSummary, err := h.seatHandler.LoadSummary(r.Context(), event.ID, auth.CurrentUserFrom(r.Context()))
	if err != nil {
		h.render.Fail(w, r, goneError(err))
		return
	}
	data := eventPageData{Event: attendees.Event, Team: team, Seats: seatSummary, Payments: paymentSummary, Attendees: attendees}
	if data.VisibleRoles, err = h.service.ListVisibleRoles(r.Context(), event.ID); err != nil {
		h.render.Fail(w, r, err)
		return
	}
	// The card "Tournaments" only with the permission to manage tournaments
	if auth.CurrentUserFrom(r.Context()).Can(tournaments.PermManage) {
		data.Tournaments, err = h.loadTournamentsSummary(r.Context(), event.ID)
		if err != nil {
			h.render.Fail(w, r, err)
			return
		}
	}
	h.render.ManagementPage(w, r, http.StatusOK, "management_event", event.Name, "events", data)
}

// loadTournamentsSummary loads the tournaments of the event for the card "Tournaments".
func (h *Handler) loadTournamentsSummary(ctx context.Context, eventID int64) (*tournamentsSummary, error) {
	eventTournaments, err := h.service.ListTournaments(ctx, eventID)
	if err != nil {
		return nil, err
	}
	return &tournamentsSummary{EventID: eventID, Rows: h.newTournamentRows(eventTournaments)}, nil
}

// newTournamentRows formats the start of the tournaments for the cards of the admin and the event page.
func (h *Handler) newTournamentRows(eventTournaments []tournaments.Tournament) []tournamentRow {
	var rows []tournamentRow
	for _, tournament := range eventTournaments {
		rows = append(rows, tournamentRow{Tournament: tournament, StartsAtLabel: web.FormatWeekdayTime(tournament.StartsAt, h.location)})
	}
	return rows
}

// ---------- Deletion ----------

// deleteEvent (DELETE /management/events/{id}) deletes an event including registrations –
// not if it has paid participants or PayPal payments that were not refunded (409). From the page of the event
// (?from=editor) it goes back to the list, in the list only the row disappears.
func (h *Handler) deleteEvent(w http.ResponseWriter, r *http.Request) {
	event, found := h.loadAdminEvent(w, r)
	if !found {
		return
	}
	err := h.service.Delete(r.Context(), event.ID)
	switch {
	case errors.Is(err, ErrHasPaidAttendees):
		err = errEventHasPaidAttendees
	case errors.Is(err, ErrHasPayments):
		err = errEventHasPayments
	}
	if err != nil && !errors.Is(err, ErrNotFound) {
		h.render.Fail(w, r, err)
		return
	}
	message := messages.TextWith("events.deleted", event.Name)
	if r.URL.Query().Get("from") == "editor" {
		web.SetFlash(w, web.KindSuccess, message)
		web.Redirect(w, r, "/management/events")
		return
	}
	web.Toast(w, web.KindSuccess, message)
	w.WriteHeader(http.StatusOK)
}

// Messages of the deletion.
var (
	errEventHasPaidAttendees = &web.UserError{Status: http.StatusConflict,
		Message: messages.Text("events.has_paid_attendees")}
	errEventHasPayments = &web.UserError{Status: http.StatusConflict, Message: messages.Text("events.has_payments")}
)

// ---------- Helper functions ----------

// managementEventURL is the address of an event in the management.
func managementEventURL(eventID int64) string { return fmt.Sprintf("/management/events/%d", eventID) }
