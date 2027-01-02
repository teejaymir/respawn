// What the orga changes in the seat assignment (Verwaltung → Events → Platzvergabe): assigning and moving,
// releasing, blocking, unblocking and freeing everything. The service does the work and tells the people
// whose seat changed; the handlers read the form, choose the message and answer with the page as it is then.

package seats

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"respawn/internal/messages"
	"respawn/web"
)

// respondWithAssignment answers an action: with HTMX the reloaded content and the message as toast,
// without HTMX flash and redirect to the page (filter and page kept).
func (h *Handler) respondWithAssignment(w http.ResponseWriter, r *http.Request, eventID int64, message string) {
	if !web.IsHTMX(r) {
		web.SetFlash(w, web.KindSuccess, message)
		query := r.URL.Query()
		http.Redirect(w, r, web.ListURL(managementSeatsURL(eventID), holderFilter(query.Get("q"), query.Get("seat")),
			web.PageNumber(r)), http.StatusSeeOther)
		return
	}
	data, found := h.loadAssignment(w, r)
	if !found {
		return
	}
	web.Toast(w, web.KindSuccess, message)
	h.render.Partial(w, http.StatusOK, "management_event_seats_content", data)
}

// ---------- Seats of people ----------

// assignSeat (POST /management/events/{id}/seats, fields user_id, seat and the optional reason –
// the click on a free or blocked seat on the page of seatPickData) puts a person on a seat or
// moves them – without the window, but only who may hold a seat in the event
// (Service.Assign). A blocked seat can be assigned: that lifts its block for this event, and the
// message says so (a block of the seating plan stays in the plan and in other events). A
// change is reported by the hook SeatChanged (mail and push to the person, with the reason
// if there is one; the reason is not stored at the seat). Errors: unknown person or not registered
// 404, status not allowed 422, invalid seat 422, a reason that is too long or has invalid characters 422,
// seat not in the plan 404, taken by another person 409. Response: respondWithAssignment (flash
// and redirect to the list); a failure shows the page of the picking again with the message
// (failSeatPick).
func (h *Handler) assignSeat(w http.ResponseWriter, r *http.Request) {
	eventID, found := web.PathID(r, "id")
	if !found {
		h.render.Fail(w, r, web.ErrEventNotFound)
		return
	}
	message, err := h.assignSeatFromForm(r, eventID)
	if err != nil {
		h.failSeatPick(w, r, seatPickAssign, err)
		return
	}
	h.respondWithAssignment(w, r, eventID, message)
}

// assignSeatFromForm does the work of assignSeat and returns the message for the orga; every
// failure is an error for failSeatPick.
func (h *Handler) assignSeatFromForm(r *http.Request, eventID int64) (string, error) {
	userID, err := strconv.ParseInt(r.PostFormValue("user_id"), 10, 64)
	if err != nil {
		return "", errAttendeeNotFound
	}
	seat, isValid := ParseSeat(r.PostFormValue("seat"))
	if !isValid {
		return "", errInvalidSeat
	}
	result, err := h.service.Assign(r.Context(), eventID, userID, seat, strings.TrimSpace(r.PostFormValue("reason")))
	if err != nil {
		return "", translateManagementError(err, seat)
	}
	nickname, err := h.service.GetNickname(r.Context(), userID)
	if err != nil {
		return "", err
	}
	messageData := map[string]any{"Nickname": nickname, "Seat": seat.Label(), "HasLiftedBlock": result.HasLiftedBlock}
	message := messages.TextWith("seats.seat_assigned", messageData)
	if result.PreviousSeat != nil {
		messageData["Previous"] = result.PreviousSeat.Label()
		message = messages.TextWith("seats.seat_moved", messageData)
	}
	return message, nil
}

// releaseSeatOf (DELETE /management/events/{id}/seats/{userID}) frees the seat of a person at
// any time; the person is told. Response: respondWithAssignment (HTMX).
func (h *Handler) releaseSeatOf(w http.ResponseWriter, r *http.Request) {
	eventID, found := web.PathID(r, "id")
	if !found {
		h.render.Fail(w, r, web.ErrEventNotFound)
		return
	}
	userID, found := web.PathID(r, "userID")
	if !found {
		h.render.Fail(w, r, errAttendeeNotFound)
		return
	}
	releasedSeat, err := h.service.Release(r.Context(), eventID, userID)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	if releasedSeat == nil {
		h.render.Fail(w, r, errNoSeatOfPerson)
		return
	}
	nickname, err := h.service.GetNickname(r.Context(), userID)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.respondWithAssignment(w, r, eventID, messages.TextWith("seats.seat_released_by_orga",
		map[string]string{"Nickname": nickname, "Seat": releasedSeat.Label()}))
}

// blockSeat (POST /management/events/{id}/seats/blocks, fields seat and note – the click on a free
// seat on the page of seatPickData) blocks a free seat for this event; the note (checked by
// Service.Block) says why. Errors like assignSeat; a seat that is taken or already blocked (also by the
// seating plan) is a 409. Response: respondWithAssignment; a failure shows the page of the picking again
// with the message (failSeatPick).
func (h *Handler) blockSeat(w http.ResponseWriter, r *http.Request) {
	eventID, found := web.PathID(r, "id")
	if !found {
		h.render.Fail(w, r, web.ErrEventNotFound)
		return
	}
	seat, isValid := ParseSeat(r.PostFormValue("seat"))
	if !isValid {
		h.failSeatPick(w, r, seatPickBlock, errInvalidSeat)
		return
	}
	if err := h.service.Block(r.Context(), eventID, seat, strings.TrimSpace(r.PostFormValue("note"))); err != nil {
		h.failSeatPick(w, r, seatPickBlock, translateManagementError(err, seat))
		return
	}
	h.respondWithAssignment(w, r, eventID, messages.TextWith("seats.seat_blocked", seat.Label()))
}

// unblockSeat (DELETE /management/events/{id}/seats/blocks/{seat}) frees a blocked seat: a block of
// the orga for this event is deleted, a block of the seating plan is lifted for this event only (the
// message says which). 404 if the seat is not blocked. Response: respondWithAssignment (HTMX).
func (h *Handler) unblockSeat(w http.ResponseWriter, r *http.Request) {
	eventID, found := web.PathID(r, "id")
	if !found {
		h.render.Fail(w, r, web.ErrEventNotFound)
		return
	}
	seat, isValid := ParseSeat(r.PathValue("seat"))
	if !isValid {
		h.render.Fail(w, r, errInvalidSeat)
		return
	}
	origin, err := h.service.Unblock(r.Context(), eventID, seat)
	if errors.Is(err, ErrBlockNotFound) {
		err = &web.UserError{Status: http.StatusNotFound, Message: messages.TextWith("seats.block_not_found", seat.Label())}
	} else if err != nil {
		err = translateManagementError(err, seat)
	}
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.respondWithAssignment(w, r, eventID, messages.TextWith("seats.seat_unblocked",
		map[string]any{"Seat": seat.Label(), "IsPlanBlock": origin == BlockOriginPlan}))
}

// clearAllSeats (DELETE /management/events/{id}/seats) frees every seat of the event – reservations
// and blocks of the orga – and brings back the blocks of the seating plan that were lifted for it,
// e.g. before the event gets another seating plan. The button asks first. Everybody who
// loses their seat is told. Response: respondWithAssignment (HTMX).
func (h *Handler) clearAllSeats(w http.ResponseWriter, r *http.Request) {
	eventID, found := web.PathID(r, "id")
	if !found {
		h.render.Fail(w, r, web.ErrEventNotFound)
		return
	}
	releasedSeats, blockCount, err := h.service.ClearAll(r.Context(), eventID)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.respondWithAssignment(w, r, eventID, messages.TextWith("seats.all_cleared",
		map[string]int{"Reserved": len(releasedSeats), "Blocked": blockCount}))
}

// ---------- Errors ----------

// Messages of the seat assignment.
var (
	errNoSeatingPlan    = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("seats.no_seating_plan")}
	errAttendeeNotFound = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("seats.attendee_not_found")}
	errNoSeatOfPerson   = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("seats.person_has_no_seat")}
)

// translateManagementError turns the errors of the service into messages for the orga.
func translateManagementError(err error, seat Seat) error {
	switch {
	case errors.Is(err, ErrEventNotFound):
		return web.ErrEventNotFound
	case errors.Is(err, ErrNoSeatingPlan):
		return errNoSeatingPlan
	case errors.Is(err, ErrNotRegistered):
		return errAttendeeNotFound
	case errors.Is(err, ErrNotEligible):
		return &web.UserError{Message: messages.Text("seats.person_not_eligible")}
	case errors.Is(err, ErrSeatNotInPlan):
		return &web.UserError{Status: http.StatusNotFound, Message: messages.TextWith("seats.seat_not_in_plan", seat.Label())}
	case errors.Is(err, ErrSeatTaken):
		return &web.UserError{Status: http.StatusConflict, Message: messages.TextWith("seats.seat_taken", seat.Label())}
	case errors.Is(err, ErrSeatingPlanChanged):
		return &web.UserError{Status: http.StatusConflict, Message: messages.Text("seats.seating_plan_changed")}
	}
	return err
}
