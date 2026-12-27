// The page on which the orga picks a seat on the seating plan (Verwaltung → Events → Platzvergabe →
// "Zuweisen"/"Umsetzen" and "Platz sperren"). It is a management page of its own that shows nothing
// but the plan: title, a hint, the optional reason, "Abbrechen", the map and its legend. The map is
// the one of the seat selection (buildSeatMap), free seats are submit buttons (name="seat"), so a
// click posts the seat to assignSeat or blockSeat – plain forms, no JavaScript needed. Search,
// filter and page of the list are in the addresses, so that "Abbrechen" and the message after the
// click lead back to the list as it was.

package seats

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"respawn/internal/messages"
	"respawn/web"
)

// The two things the page is used for.
const (
	seatPickAssign = "assign" // pick the seat of one person (assign or move)
	seatPickBlock  = "block"  // pick a free seat to block it
)

// seatPickData feeds the page management_event_seat_pick.
type seatPickData struct {
	Event Event
	// IsAssign: a seat is picked for Assignee; otherwise a seat is picked to block it
	IsAssign bool
	Assignee *SeatHolder // the person the seat is for; nil when blocking
	Map      seatMap
	// HasFreeSeat: at least one seat is free; HasBlockedSeat: the plan has a blocked seat (it can be
	// assigned, which lifts its block, so the hint says so)
	HasFreeSeat    bool
	HasBlockedSeat bool
	// ErrorMessage: why the last click did not work (seat taken in the meantime …); empty on a first visit.
	// ReasonValue is what the orga had typed in the field of the reason, so that it is not lost.
	ErrorMessage string
	ReasonValue  string
	SubmitURL    string // the form posts here (with the filter and page of the list)
	BackURL      string // "Abbrechen" and the link above the title: the list as it was
	// Limits of the field of the reason (assign) and of the note (block)
	MaxReasonLength int
	MaxNoteLength   int
}

// showAssignPick (GET /management/events/{id}/seats/assign?user_id=…&q=…&seat=…&page=…,
// management.access, events.manage and seats.manage) is the page "Platz für <Nickname> wählen":
// the map with the free seats – and the blocked ones, which the orga may assign – as buttons.
// Unknown event or no seating plan 404, unknown person 404, a person who may not hold a seat 422.
func (h *Handler) showAssignPick(w http.ResponseWriter, r *http.Request) {
	h.renderSeatPick(w, r, seatPickAssign, nil)
}

// showBlockPick (GET /management/events/{id}/seats/blocks/new?q=…&seat=…&page=…, management.access,
// events.manage and seats.manage) is the page "Platz sperren": the map with the free seats as
// buttons. Unknown event or no seating plan 404.
func (h *Handler) showBlockPick(w http.ResponseWriter, r *http.Request) {
	h.renderSeatPick(w, r, seatPickBlock, nil)
}

// failSeatPick answers a failed click of assignSeat or blockSeat. A message for the orga (UserError)
// shows the page of the picking again – with the message, a fresh map (the seat may be taken by now)
// and the reason as typed – in the status of the error. Everything else, and every failure of a
// HTMX request, is answered like any error (render.Fail).
func (h *Handler) failSeatPick(w http.ResponseWriter, r *http.Request, mode string, err error) {
	var userError *web.UserError
	if web.IsHTMX(r) || !errors.As(err, &userError) {
		h.render.Fail(w, r, err)
		return
	}
	h.renderSeatPick(w, r, mode, userError)
}

// renderSeatPick loads the data and renders the page; failure is the message of a failed click (nil on
// a first visit).
func (h *Handler) renderSeatPick(w http.ResponseWriter, r *http.Request, mode string, failure *web.UserError) {
	data, found := h.loadSeatPick(w, r, mode)
	if !found {
		return
	}
	status := http.StatusOK
	if failure != nil {
		status = failure.Status
		if status == 0 {
			status = http.StatusUnprocessableEntity
		}
		data.ErrorMessage = failure.Message
		data.ReasonValue = r.PostFormValue("reason")
		if mode == seatPickBlock {
			data.ReasonValue = r.PostFormValue("note")
		}
	}
	title := messages.Text("seats.pick_block_title")
	if data.Assignee != nil {
		title = messages.TextWith("seats.pick_assign_title", data.Assignee.Nickname)
	}
	h.render.ManagementPage(w, r, status, "management_event_seat_pick", title, "events", data)
}

// loadSeatPick loads what the page shows: the event of the path (404 without seating plan), the
// person to assign a seat to (field user_id of the address or of the form), the map and the
// addresses that keep search, filter and page of the list. On errors the response is already written.
func (h *Handler) loadSeatPick(w http.ResponseWriter, r *http.Request, mode string) (seatPickData, bool) {
	// 1. The event
	event, found := h.loadEventWithSeatingPlan(w, r)
	if !found {
		return seatPickData{}, false
	}
	ctx := r.Context()
	data := seatPickData{Event: event, IsAssign: mode == seatPickAssign,
		MaxReasonLength: MaxSeatChangeReasonLength, MaxNoteLength: maxBlockNoteLength}

	// 2. The person the seat is for
	options := mapOptions{showsDetails: true, hidesOwnSeatLegend: true, canSelectFreeSeat: true}
	if data.IsAssign {
		userID, err := strconv.ParseInt(r.FormValue("user_id"), 10, 64)
		if err != nil {
			h.render.Fail(w, r, errAttendeeNotFound)
			return seatPickData{}, false
		}
		holder, err := h.service.GetSeatHolder(ctx, event.ID, userID)
		if err != nil {
			h.render.Fail(w, r, translateManagementError(err, Seat{}))
			return seatPickData{}, false
		}
		data.Assignee = &holder
		// Free and blocked seats are buttons: the orga can assign a blocked seat, which lifts its block
		options.assigneeID, options.canSelectBlockedSeat = holder.UserID, true
	}

	// 3. The map
	occupancy, err := h.service.LoadOccupancy(ctx, event)
	if err != nil {
		h.render.Fail(w, r, err)
		return seatPickData{}, false
	}
	var freeSeats []Seat
	data.Map, freeSeats = buildSeatMap(occupancy.Plan, occupancy.Reservations, options)
	data.HasFreeSeat = len(freeSeats) > 0
	for _, reservation := range occupancy.Reservations {
		if reservation.IsBlock() && planHasSeat(occupancy.Plan.Cells, reservation.Seat) {
			data.HasBlockedSeat = true
			break
		}
	}

	// 4. The way back and the address of the form keep search, filter and page of the list
	query := r.URL.Query()
	filter := holderFilter(strings.TrimSpace(query.Get("q")), query.Get("seat"))
	page := web.PageNumber(r)
	data.BackURL = web.ListURL(managementSeatsURL(event.ID), filter, page)
	data.SubmitURL = data.BackURL
	if !data.IsAssign {
		data.SubmitURL = web.ListURL(managementSeatsURL(event.ID)+"/blocks", filter, page)
	}
	return data, true
}
