// Seat assignment of the orga (Verwaltung → Events → Platzvergabe): the page with the map, the list of the
// people who may hold a seat and the blocked seats, and the card on the management page of the event
// (LoadSummary, included by internal/events). The orga assigns, moves, releases and blocks at any time, also
// outside the seat selection window (management_changes.go). A seat is picked on the seating plan, on a page
// of its own that shows nothing else (seat_pick.go): "Zuweisen"/"Umsetzen" in the list of people opens it
// for that person, "Platz sperren" in the card of the blocked seats opens it to block a seat; one click on a
// seat posts it.

package seats

import (
	"context"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"respawn/internal/auth"
	"respawn/internal/locations"
	"respawn/internal/messages"
	"respawn/web"
)

// permEventsManage is the permission events.manage of internal/events – only by its name,
// because seats must not import events (events imports seats). The seat assignment belongs to
// the management of the event; seats.manage is needed on top of it.
const permEventsManage = auth.Permission("events.manage")

// holdersPerPage: rows of the list in the seat assignment per page.
const holdersPerPage = 50

// registerManagement registers the routes of the seat assignment: management.access,
// events.manage and seats.manage.
func (h *Handler) registerManagement(mux web.Router) {
	requireManage := func(next http.HandlerFunc) http.HandlerFunc {
		return h.guard.RequireManagement(next, permEventsManage, PermManage)
	}
	mux.HandleFunc("GET /management/events/{id}/seats", requireManage(h.showAssignment))
	mux.HandleFunc("GET /management/events/{id}/seats/assign", requireManage(h.showAssignPick))
	mux.HandleFunc("GET /management/events/{id}/seats/blocks/new", requireManage(h.showBlockPick))
	mux.HandleFunc("POST /management/events/{id}/seats", requireManage(h.assignSeat))
	mux.HandleFunc("DELETE /management/events/{id}/seats", requireManage(h.clearAllSeats))
	mux.HandleFunc("DELETE /management/events/{id}/seats/{userID}", requireManage(h.releaseSeatOf))
	mux.HandleFunc("POST /management/events/{id}/seats/blocks", requireManage(h.blockSeat))
	mux.HandleFunc("DELETE /management/events/{id}/seats/blocks/{seat}", requireManage(h.unblockSeat))
}

// managementSeatsURL is the address of the seat assignment of an event.
func managementSeatsURL(eventID int64) string {
	return fmt.Sprintf("/management/events/%d/seats", eventID)
}

// ---------- Card on the management page of the event ----------

// Summary feeds the card "Platzvergabe" on the management page of the event (fragment
// admin_event_seats_summary).
type Summary struct {
	EventID       int64
	Phase         string // Phase… of the window
	OpensAtLabel  string
	ClosesAtLabel string
	SeatCount     int // reservable seats of the plan
	ReservedCount int // seats with a person
	// Blocked seats: blocked by the orga for this event, and blocked by the seating plan (set in the
	// editor; not counted where the orga lifted the block or a person holds the seat). BlockedCount is both together.
	EventBlockedCount int
	PlanBlockedCount  int
	BlockedCount      int
	// LiftedPlanBlockCount: blocks of the seating plan the orga lifted for this event ("Alle Plätze
	// freigeben" brings them back)
	LiftedPlanBlockCount int
	HolderCount          int  // registrations that may hold a seat
	IsFree               bool // the event has no entry fee, so registering is enough for a seat
	CanManage            bool // the viewer has seats.manage – only then the card links to the seat assignment
}

// LoadSummary loads the card for the management page of the event; nil if the event has no
// seating plan (then there is nothing to assign). currentUser decides whether the card links to
// the seat assignment (seats.manage).
func (h *Handler) LoadSummary(ctx context.Context, eventID int64, currentUser *auth.CurrentUser) (*Summary, error) {
	event, err := h.service.GetEvent(ctx, eventID)
	if err != nil || !event.HasSeatingPlan() {
		return nil, err
	}
	occupancy, err := h.service.LoadOccupancy(ctx, event)
	if err != nil {
		return nil, err
	}
	return h.summarize(ctx, event, occupancy, currentUser)
}

// summarize builds the card from an event and its occupancy, adding the number of registrations
// that may hold a seat.
func (h *Handler) summarize(ctx context.Context, event Event, occupancy Occupancy, currentUser *auth.CurrentUser) (*Summary, error) {
	holderCount, err := h.service.CountSeatHolders(ctx, event.ID)
	if err != nil {
		return nil, err
	}
	summary := &Summary{EventID: event.ID, Phase: event.Window.Phase(time.Now()), SeatCount: countReservableSeats(occupancy.Plan.Cells),
		HolderCount: holderCount, IsFree: event.Rules().IsFree, LiftedPlanBlockCount: occupancy.LiftedPlanBlockCount, CanManage: currentUser.Can(PermManage)}
	summary.ReservedCount, summary.EventBlockedCount, summary.PlanBlockedCount = occupancy.Counts()
	summary.BlockedCount = summary.EventBlockedCount + summary.PlanBlockedCount
	summary.OpensAtLabel, summary.ClosesAtLabel = h.formatWindow(event.Window)
	return summary, nil
}

// formatWindow returns the opening and closing time of the window as text; empty where not set.
func (h *Handler) formatWindow(window Window) (opensAtLabel, closesAtLabel string) {
	if window.OpensAt != nil {
		opensAtLabel = web.FormatDateTime(*window.OpensAt, h.location)
	}
	if window.ClosesAt != nil {
		closesAtLabel = web.FormatDateTime(*window.ClosesAt, h.location)
	}
	return opensAtLabel, closesAtLabel
}

// ---------- Page of the seat assignment ----------

// assignmentData feeds the page management_event_seats and its fragment
// management_event_seats_content, which every action returns anew.
type assignmentData struct {
	Event        Event
	Summary      Summary
	Map          seatMap       // only shown here; the seats are picked on the page of seat_pick.go
	Rows         []SeatHolder  // the list below, filtered and paged
	Blocks       []Reservation // blocked seats
	MissingSeats []Reservation // reservations of seats the plan no longer has (only past events)
	Query        string
	SeatFilter   string
	Total        int // rows matching the filter
	// ListQuery holds filter and page as URL parameters (without "?"), appended to the addresses of
	// the actions so the list stays as it is. template.URL: encoded by url.Values, so the template
	// must not escape the "&" again.
	ListQuery template.URL
	web.Pagination
}

// AssignPickURL is the address of the page on which the seat of the holder is picked – the link of
// "Zuweisen"/"Umsetzen". Search, filter and page of the list are kept, so that the way back and the
// message after the click lead to the same list.
func (data assignmentData) AssignPickURL(holder SeatHolder) string {
	filter := holderFilter(data.Query, data.SeatFilter)
	filter.Set("user_id", strconv.FormatInt(holder.UserID, 10))
	return web.ListURL(managementSeatsURL(data.Event.ID)+"/assign", filter, data.Pagination.Page)
}

// BlockPickURL is the address of the page on which a seat is picked to block it – the button
// "Platz sperren". Search, filter and page of the list are kept.
func (data assignmentData) BlockPickURL() string {
	return web.ListURL(managementSeatsURL(data.Event.ID)+"/blocks/new", holderFilter(data.Query, data.SeatFilter), data.Pagination.Page)
}

// IsHolderSeatMissing reports whether the seat of a person is not in the plan anymore.
func (data assignmentData) IsHolderSeatMissing(holder SeatHolder) bool {
	for _, reservation := range data.MissingSeats {
		if reservation.UserID != nil && *reservation.UserID == holder.UserID {
			return true
		}
	}
	return false
}

// loadAssignment loads everything the page shows for the event from the path; filter and page
// come from the query string – also for the actions, which post to addresses that carry filter
// and page. On errors the response is already written.
func (h *Handler) loadAssignment(w http.ResponseWriter, r *http.Request) (assignmentData, bool) {
	// 1. The event; without seating plan there is no seat assignment
	event, found := h.loadEventWithSeatingPlan(w, r)
	if !found {
		return assignmentData{}, false
	}
	eventID, ctx := event.ID, r.Context()

	// 2. Plan, occupied seats (people and blocks of both origins), summary
	occupancy, err := h.service.LoadOccupancy(ctx, event)
	if err != nil {
		h.render.Fail(w, r, err)
		return assignmentData{}, false
	}
	summary, err := h.summarize(ctx, event, occupancy, auth.CurrentUserFrom(ctx))
	if err != nil {
		h.render.Fail(w, r, err)
		return assignmentData{}, false
	}
	data := assignmentData{Event: event, Summary: *summary}
	// Only shown here (no buttons): the seats are picked on the page of seat_pick.go
	data.Map, _ = buildSeatMap(occupancy.Plan, occupancy.Reservations, mapOptions{showsDetails: true, hidesOwnSeatLegend: true})
	for _, reservation := range occupancy.Reservations {
		switch {
		case !planHasSeat(occupancy.Plan.Cells, reservation.Seat):
			data.MissingSeats = append(data.MissingSeats, reservation)
		case reservation.IsBlock():
			data.Blocks = append(data.Blocks, reservation)
		}
	}

	// 3. People: one page for the list
	query := r.URL.Query()
	data.Query = strings.TrimSpace(query.Get("q"))
	data.SeatFilter = query.Get("seat")
	if data.SeatFilter != SeatFilterWithSeat && data.SeatFilter != SeatFilterWithoutSeat {
		data.SeatFilter = ""
	}
	page := web.PageNumber(r)
	data.Rows, data.Total, err = h.service.ListSeatHolders(ctx, eventID, SeatHolderFilter{Query: data.Query, Seat: data.SeatFilter,
		Limit: holdersPerPage, Offset: web.Offset(page, holdersPerPage)})
	if err != nil {
		h.render.Fail(w, r, err)
		return assignmentData{}, false
	}
	filter := holderFilter(data.Query, data.SeatFilter)
	data.ListQuery = template.URL(web.ListQuery(filter, page))
	data.Pagination = web.NewPagination(page, data.Total, holdersPerPage, func(pageNumber int) string {
		return web.ListURL(managementSeatsURL(eventID), filter, pageNumber)
	})
	return data, true
}

// loadEventWithSeatingPlan loads the event of the path for the seat assignment: unknown event or an
// event without seating plan (there is nothing to assign) is a 404. On errors the response is
// already written.
func (h *Handler) loadEventWithSeatingPlan(w http.ResponseWriter, r *http.Request) (Event, bool) {
	return web.LoadByPathID(h.render, w, r, "id", web.ErrEventNotFound, func(ctx context.Context, eventID int64) (Event, error) {
		event, err := h.service.GetEvent(ctx, eventID)
		if err == nil && !event.HasSeatingPlan() {
			err = errNoSeatingPlan
		}
		return event, err
	})
}

// holderFilter returns search and seat filter as URL parameters.
func holderFilter(query, seatFilter string) url.Values {
	return url.Values{"q": {query}, "seat": {seatFilter}}
}

// planHasSeat reports whether the plan still has the seat (reservations of past events may point
// at seats removed since).
func planHasSeat(cells []locations.Cell, seat Seat) bool {
	return locations.HasSeat(cells, seat.Group, seat.Number)
}

// countReservableSeats counts the seats with group and number – only those can be reserved.
func countReservableSeats(cells []locations.Cell) int {
	seatCount := 0
	for _, cell := range cells {
		if cell.Type == "seat" && cell.Group != "" {
			seatCount++
		}
	}
	return seatCount
}

// showAssignment (GET /management/events/{id}/seats?q=…&seat=…&page=…, management.access,
// events.manage and seats.manage) shows the seat assignment: the map with nicknames and blocks
// (to look at), the list of people who may hold a seat with "Zuweisen"/"Umsetzen" and the blocked
// seats with "Platz sperren". With HTMX (search, filter, paging) only the result list. Unknown
// event or no seating plan: 404.
func (h *Handler) showAssignment(w http.ResponseWriter, r *http.Request) {
	data, found := h.loadAssignment(w, r)
	if !found {
		return
	}
	if web.SelectPartial(w, r) {
		h.render.Partial(w, http.StatusOK, "management_event_seat_holders", data)
		return
	}
	h.render.ManagementPage(w, r, http.StatusOK, "management_event_seats",
		messages.TextWith("seats.assignment_title", data.Event.Name), "events", data)
}
