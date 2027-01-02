// Seat selection on the public event page (/events/{id}): the seat map below the event card,
// choosing a seat and releasing it. The page itself belongs to internal/events; it fetches the
// section via LoadEventSeats.
//
// Who sees what: everyone sees the map with free, occupied and blocked seats; logged-in viewers also
// see who sits where (nickname only, nothing else of the account) and why a seat is blocked – guests
// only "belegt" and "gesperrt".
// Participants pick a seat while the selection is open – with an entry fee once they have paid, in a free event
// as soon as they are registered (attendance.Rules); the orga's members are placed by the orga.

package seats

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"respawn/internal/attendance"
	"respawn/internal/auth"
	"respawn/internal/locations"
	"respawn/internal/messages"
	"respawn/web"
)

// Handler serves the seat selection on the event page and the seat assignment in the management.
type Handler struct {
	service  *Service
	render   *web.Renderer
	guard    auth.Guard
	location *time.Location // time zone of the dates in texts
}

// NewHandler creates the handler; location is the time zone of the dates it shows.
func NewHandler(service *Service, render *web.Renderer, guard auth.Guard, location *time.Location) *Handler {
	return &Handler{service: service, render: render, guard: guard, location: location}
}

// Register registers the routes: choosing and releasing one's own seat need a login (who may
// is checked by the service), the seat assignment management.access, events.manage and
// seats.manage (management.go).
func (h *Handler) Register(mux web.Router) {
	mux.HandleFunc("POST /events/{id}/seat", h.guard.RequireLogin(h.chooseOwnSeat))
	mux.HandleFunc("DELETE /events/{id}/seat", h.guard.RequireLogin(h.releaseOwnSeat))
	h.registerManagement(mux)
}

// ---------- Seat map ----------

// States of a seat on the map (CSS modifier seat-map__seat--<state>).
const (
	seatStateFree       = "free"       // nobody sits there
	seatStateTaken      = "taken"      // someone else sits there
	seatStateOwn        = "own"        // the viewer sits there
	seatStateCurrent    = "current"    // the person the orga picks a seat for sits there (seat assignment)
	seatStateBlocked    = "blocked"    // blocked – by the orga for this event or by the seating plan (mapCell.BlockOrigin)
	seatStateUnnumbered = "unnumbered" // seat without group – cannot be reserved
)

// seatMap is the seating plan with the state of every seat (fragment seat_map).
type seatMap struct {
	Width  int
	Height int
	Cells  []mapCell
	// IsAssigning: the orga picks a seat for one person on this map (mapOptions.assigneeID); the
	// legend then says "jetziger Platz" instead of "dein Platz".
	IsAssigning bool
	// HidesOwnSeatLegend leaves "dein Platz" out of the legend: on the maps of the orga nobody is "me"
	// (mapOptions.hidesOwnSeatLegend)
	HidesOwnSeatLegend bool
	// ChooseURL is where a click on a free seat sends it after a question (mapOptions.chooseURL);
	// empty = the surrounding form sends it at once
	ChooseURL  string
	ViewerSeat string // the viewer's own seat, which a change frees; empty = none
}

// mapCell is a field of the map; for seats with their state and who sits there.
type mapCell struct {
	locations.ViewCell
	State        string // seatState…; empty for fields that are not seats
	Nickname     string // who sits there – only filled when the viewer may see it
	BlockNote    string // why the seat is blocked – only filled when the viewer may see it
	BlockOrigin  string // BlockOriginEvent or BlockOriginPlan for a blocked seat
	IsSelectable bool   // the viewer may pick this seat (a button)
}

// mapOptions controls what buildSeatMap shows.
type mapOptions struct {
	viewerID          int64 // the viewer's seat is "own"; 0 = nobody
	assigneeID        int64 // the seat of the person the orga assigns a seat to is "current"; 0 = nobody
	showsDetails      bool  // logged-in viewers see who sits where and why a seat is blocked
	canSelectFreeSeat bool  // free seats become buttons
	// canSelectBlockedSeat makes blocked seats buttons too – the orga can assign them (the block is lifted
	// for the event then); participants never can
	canSelectBlockedSeat bool
	// hidesOwnSeatLegend: nobody sits "here" from the viewer's point of view (the maps of the orga that
	// show the seats or block one), so the legend has no entry for the own seat
	hidesOwnSeatLegend bool
	chooseURL          string // the participants' own choice: where the free seats send it (seatMap.ChooseURL)
}

// buildSeatMap combines the plan with the occupied seats (Store.LoadOccupancy: people and blocks of
// both origins): the state of every seat, and the free reservable seats in the order of the groups
// (as in the editor), then by number.
func buildSeatMap(plan locations.SeatingPlan, reservations []Reservation, options mapOptions) (seatMap, []Seat) {
	// 1. Who sits where
	reservationsBySeat := make(map[Seat]Reservation, len(reservations))
	for _, reservation := range reservations {
		reservationsBySeat[reservation.Seat] = reservation
	}

	// 2. The cells with their state
	view := locations.NewPlanView(plan)
	occupancy := seatMap{Width: view.Width, Height: view.Height, Cells: make([]mapCell, len(view.Cells)), IsAssigning: options.assigneeID != 0,
		HidesOwnSeatLegend: options.hidesOwnSeatLegend && options.assigneeID == 0, ChooseURL: options.chooseURL}
	var freeSeats []Seat
	for i, viewCell := range view.Cells {
		cell := mapCell{ViewCell: viewCell}
		switch {
		case !viewCell.IsSeat():
		case !viewCell.IsReservable():
			cell.State = seatStateUnnumbered
		default:
			seat := Seat{Group: viewCell.SeatGroup, Number: viewCell.SeatNumber}
			reservation, isOccupied := reservationsBySeat[seat]
			switch {
			case !isOccupied:
				cell.State, cell.IsSelectable = seatStateFree, options.canSelectFreeSeat
				freeSeats = append(freeSeats, seat)
			case reservation.IsBlock():
				cell.State, cell.BlockOrigin = seatStateBlocked, reservation.BlockOrigin
				cell.IsSelectable = options.canSelectBlockedSeat
				if options.showsDetails {
					cell.BlockNote = reservation.BlockNote
				}
			case options.viewerID != 0 && *reservation.UserID == options.viewerID:
				cell.State, cell.Nickname = seatStateOwn, reservation.Nickname
				occupancy.ViewerSeat = seat.Label()
			case options.assigneeID != 0 && *reservation.UserID == options.assigneeID:
				cell.State, cell.Nickname = seatStateCurrent, reservation.Nickname
			default:
				cell.State = seatStateTaken
				if options.showsDetails {
					cell.Nickname = reservation.Nickname
				}
			}
		}
		occupancy.Cells[i] = cell
	}

	// 3. Free seats in the order of the groups, then by number
	groupOrder := make(map[string]int, len(plan.SeatGroups))
	for index, seatGroup := range plan.SeatGroups {
		groupOrder[seatGroup.Name] = index
	}
	slices.SortFunc(freeSeats, func(first, second Seat) int {
		if first.Group != second.Group {
			return groupOrder[first.Group] - groupOrder[second.Group]
		}
		return first.Number - second.Number
	})
	return occupancy, freeSeats
}

// ---------- Section on the event page ----------

// EventSeats feeds the section "Sitzplan" on the event page (fragment event_seats). internal/events
// puts it as .Data.Seats into the page event_show; nil = no section.
type EventSeats struct {
	EventID       int64
	Phase         string // Phase… of the window
	OpensAtLabel  string // "13.11.2026, 18:00 Uhr"; empty when off
	ClosesAtLabel string // empty = until the end of the event
	IsLoggedIn    bool
	ViewerStatus  string           // attendance.Status…; empty = not registered
	Rules         attendance.Rules // what a status allows in this event
	ViewerSeat    string           // the viewer's seat label; empty = none
	Map           seatMap
	FreeSeats     []Seat
	Occupied      []Reservation // who sits where and blocked seats with their reason – only for logged-in viewers
	SeatCount     int           // reservable seats of the plan
}

// IsOff reports whether the seat selection is off (only the orga assigns seats).
func (seats EventSeats) IsOff() bool { return seats.Phase == PhaseOff }

// IsPending reports whether the seat selection opens later.
func (seats EventSeats) IsPending() bool { return seats.Phase == PhasePending }

// IsOpen reports whether participants pick their seats now.
func (seats EventSeats) IsOpen() bool { return seats.Phase == PhaseOpen }

// IsClosed reports whether the seat selection is over (the seats are fixed).
func (seats EventSeats) IsClosed() bool { return seats.Phase == PhaseClosed }

// CanChoose reports whether the viewer picks a seat now: their status allows it and the selection is open.
func (seats EventSeats) CanChoose() bool {
	return seats.IsOpen() && seats.Rules.CanChooseOwnSeat(seats.ViewerStatus)
}

// IsViewerOrga reports whether the viewer takes part as orga (the orga places them).
func (seats EventSeats) IsViewerOrga() bool { return seats.ViewerStatus == attendance.StatusOrga }

// IsViewerUnpaid reports whether the viewer is registered but still has to pay the entry fee.
func (seats EventSeats) IsViewerUnpaid() bool {
	return seats.ViewerStatus == attendance.StatusRegistered && !seats.Rules.IsFree
}

// LoadEventSeats loads the section for the event page; nil if the event has no seating plan, or
// the seat selection is off and nobody has a seat yet (then there is nothing to show).
func (h *Handler) LoadEventSeats(ctx context.Context, eventID int64, currentUser *auth.CurrentUser) (*EventSeats, error) {
	// 1. Event, plan and occupied seats (people and blocks)
	event, err := h.service.GetEvent(ctx, eventID)
	if err != nil || !event.HasSeatingPlan() {
		return nil, err
	}
	occupancy, err := h.service.LoadOccupancy(ctx, event)
	if err != nil {
		return nil, err
	}
	reservations, plan := occupancy.Reservations, occupancy.Plan
	phase := event.Window.Phase(time.Now())
	if phase == PhaseOff && len(reservations) == 0 {
		return nil, nil
	}

	// 2. The viewer
	section := &EventSeats{EventID: eventID, Phase: phase, IsLoggedIn: currentUser != nil, Rules: event.Rules()}
	var viewerID int64
	if currentUser != nil {
		viewerID = currentUser.ID
		section.ViewerStatus, err = h.service.GetAttendeeStatus(ctx, eventID, viewerID)
		if err != nil {
			return nil, err
		}
	}
	section.OpensAtLabel, section.ClosesAtLabel = h.formatWindow(event.Window)

	// 3. The map; who sits where and why a seat is blocked only for logged-in viewers
	section.Map, section.FreeSeats = buildSeatMap(plan, reservations, mapOptions{
		viewerID: viewerID, showsDetails: currentUser != nil, canSelectFreeSeat: section.CanChoose(),
		chooseURL: web.EventURL(eventID) + "/seat"})
	for _, reservation := range reservations {
		if reservation.UserID != nil && *reservation.UserID == viewerID {
			section.ViewerSeat = reservation.Label()
		}
		if currentUser != nil {
			section.Occupied = append(section.Occupied, reservation)
		}
	}
	section.SeatCount = countReservableSeats(plan.Cells)
	return section, nil
}

// ---------- Choosing and releasing ----------

// chooseOwnSeat (POST /events/{id}/seat, field seat = "A-07", login required) puts the viewer
// on a free seat; a seat they had before becomes free. Only who may choose their own seat, while the
// selection is open (Store.Reserve checks it under locks). With HTMX the section comes back
// with a toast – also after an error (seat just taken, window closed): the map then shows the
// current state. Without HTMX: flash and redirect to the event page, errors with their status
// (403 not allowed, 404 seat not in the plan, 409 taken or window closed, 422 invalid label).
func (h *Handler) chooseOwnSeat(w http.ResponseWriter, r *http.Request) {
	eventID, found := web.PathID(r, "id")
	if !found {
		h.render.Fail(w, r, web.ErrEventNotFound)
		return
	}
	seat, isValid := ParseSeat(r.PostFormValue("seat"))
	if !isValid {
		h.respondAfterChange(w, r, eventID, "", errInvalidSeat)
		return
	}
	result, err := h.service.Choose(r.Context(), eventID, auth.CurrentUserFrom(r.Context()).ID, seat)
	message := messages.TextWith("seats.seat_chosen", seat.Label())
	if result.PreviousSeat != nil {
		message = messages.TextWith("seats.seat_changed", map[string]string{"Previous": result.PreviousSeat.Label(), "Seat": seat.Label()})
	}
	h.respondAfterChange(w, r, eventID, message, h.translateError(r.Context(), eventID, seat, err))
}

// releaseOwnSeat (DELETE /events/{id}/seat, login required) frees the viewer's seat while the
// selection is open. Response like chooseOwnSeat.
func (h *Handler) releaseOwnSeat(w http.ResponseWriter, r *http.Request) {
	eventID, found := web.PathID(r, "id")
	if !found {
		h.render.Fail(w, r, web.ErrEventNotFound)
		return
	}
	releasedSeat, err := h.service.ReleaseOwn(r.Context(), eventID, auth.CurrentUserFrom(r.Context()).ID)
	message := messages.Text("seats.no_seat_to_release")
	if releasedSeat != nil {
		message = messages.TextWith("seats.seat_released", releasedSeat.Label())
	}
	h.respondAfterChange(w, r, eventID, message, h.translateError(r.Context(), eventID, Seat{}, err))
}

// respondAfterChange answers choosing or releasing. Without HTMX: an error with its status,
// success as flash and redirect to the event page. With HTMX: the reloaded section (status 200,
// so HTMX swaps it) with the message or the error as toast. Should the section be gone (the orga
// switched the selection off meanwhile), the page reloads and shows the message as flash.
func (h *Handler) respondAfterChange(w http.ResponseWriter, r *http.Request, eventID int64, message string, err error) {
	// 1. Without HTMX, and unexpected errors
	var userError *web.UserError
	isUserError := errors.As(err, &userError)
	if err != nil && (!isUserError || !web.IsHTMX(r)) {
		h.render.Fail(w, r, err)
		return
	}
	if !web.IsHTMX(r) {
		web.SetFlash(w, web.KindSuccess, message)
		http.Redirect(w, r, web.EventURL(eventID), http.StatusSeeOther)
		return
	}

	// 2. HTMX: the current section and the outcome as toast
	toastKind := web.KindSuccess
	if isUserError {
		toastKind, message = web.KindError, userError.Message
	}
	section, err := h.LoadEventSeats(r.Context(), eventID, auth.CurrentUserFrom(r.Context()))
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	if section == nil {
		web.SetFlash(w, toastKind, message)
		w.Header().Set("HX-Refresh", "true")
		w.WriteHeader(http.StatusOK)
		return
	}
	web.Toast(w, toastKind, message)
	h.render.Partial(w, http.StatusOK, "event_seats_response", section)
}

// errInvalidSeat answers a seat field that is not a seat label.
var errInvalidSeat = &web.UserError{Message: messages.Text("seats.seat_invalid")}

// translateError turns the errors of the service into messages for the participant; nil stays nil.
// For a closed window it loads the event once more to say why (not open yet, over, off).
func (h *Handler) translateError(ctx context.Context, eventID int64, seat Seat, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrEventNotFound):
		return web.ErrEventNotFound
	case errors.Is(err, ErrNoSeatingPlan):
		return &web.UserError{Status: http.StatusNotFound, Message: messages.Text("seats.no_seating_plan")}
	case errors.Is(err, ErrNotRegistered):
		return &web.UserError{Status: http.StatusForbidden, Message: messages.Text("seats.not_registered")}
	case errors.Is(err, ErrNotEligible):
		return &web.UserError{Status: http.StatusForbidden, Message: messages.Text("seats.not_eligible")}
	case errors.Is(err, ErrSeatNotInPlan):
		return &web.UserError{Status: http.StatusNotFound, Message: messages.TextWith("seats.seat_not_in_plan", seat.Label())}
	case errors.Is(err, ErrSeatTaken):
		return &web.UserError{Status: http.StatusConflict, Message: messages.TextWith("seats.seat_taken", seat.Label())}
	case errors.Is(err, ErrSeatingPlanChanged):
		return &web.UserError{Status: http.StatusConflict, Message: messages.Text("seats.seating_plan_changed")}
	case errors.Is(err, ErrSelectionNotOpen):
		return h.selectionNotOpenError(ctx, eventID)
	}
	return err
}

// selectionNotOpenError says why the seat selection is not open: not yet (with the date), over,
// or off (the orga assigns the seats).
func (h *Handler) selectionNotOpenError(ctx context.Context, eventID int64) error {
	event, err := h.service.GetEvent(ctx, eventID)
	if err != nil {
		return err
	}
	message := messages.Text("seats.selection_closed")
	switch event.Window.Phase(time.Now()) {
	case PhaseOff:
		message = messages.Text("seats.selection_off")
	case PhasePending:
		message = messages.TextWith("seats.selection_not_open_yet", web.FormatDateTime(*event.Window.OpensAt, h.location))
	}
	return &web.UserError{Status: http.StatusConflict, Message: message}
}
