// The steps of the check-in desk: registering on site, taking the entry fee, checking in and taking a
// check-in back. Each answers with the list in its current search, filter and page, the counts of the
// top bar and the person panel (HTMX out of band swaps).

package events

import (
	"net/http"
	"strconv"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// ---------- Registering on site ----------

// registerAttendee (POST /management/check-in/{id}/attendees, fields user_id and status) registers
// an existing account on site (Service.RegisterAtDesk) – nothing else: no payment and no check-in.
// The status must be "registered", every other value is refused. Like the orga in the participant
// list the desk may exceed the participant limit and the minimum age; the toast warns, about the
// limit already when all places are taken. The new registration is reported (Service.Registered,
// confirmation mail). 404 for unknown and blocked accounts, 409 if the account is registered already.
func (h *CheckInHandler) registerAttendee(w http.ResponseWriter, r *http.Request) {
	eventID, _ := deskPathIDs(r)
	// An unreadable ID becomes one no account has: the service checks the event and the status first
	userID, _ := strconv.ParseInt(r.PostFormValue("user_id"), 10, 64)
	registration, err := h.service.RegisterAtDesk(r.Context(), auth.CurrentUserFrom(r.Context()), eventID, userID, r.PostFormValue("status"))
	if err != nil {
		h.render.Fail(w, r, deskError(err))
		return
	}
	message := messages.TextWith("events.check_in_registered", registration.Nickname) + attendeeChangeNotes(registration.AttendeeChange)
	if registration.IsUnderage {
		message += " " + messages.TextWith("events.under_min_age_note", registration.MinAge)
	}
	h.respondAfterAction(w, r, eventID, userID, deskAnswer{message: message, isNotice: registration.IsUnderage,
		panel: panelAtNextStep, isRegistration: true})
}

// ---------- Checking in and out ----------

// checkIn (POST /management/check-in/{id}/attendees/{userID}/checked-in) checks a registered
// person in and closes their panel – the desk is free for the next one. Idempotent: checked in
// already only tells the time. 409 for an unpaid registration of an event with an entry fee.
func (h *CheckInHandler) checkIn(w http.ResponseWriter, r *http.Request) {
	eventID, userID := deskPathIDs(r)
	result, err := h.service.CheckIn(r.Context(), auth.CurrentUserFrom(r.Context()), eventID, userID)
	if err != nil {
		h.render.Fail(w, r, deskError(err))
		return
	}
	if result.EarlierCheckInAt != nil {
		h.respondAfterAction(w, r, eventID, userID, deskAnswer{isNotice: true, panel: panelClosed,
			message: messages.TextWith("events.already_checked_in",
				map[string]any{"Nickname": result.Nickname, "Time": h.formatCheckInTime(*result.EarlierCheckInAt)})})
		return
	}
	h.respondAfterAction(w, r, eventID, userID, deskAnswer{panel: panelClosed,
		message: messages.TextWith("events.checked_in", result.Nickname)})
}

// undoCheckIn (DELETE /management/check-in/{id}/attendees/{userID}/checked-in) takes a check-in
// back.
func (h *CheckInHandler) undoCheckIn(w http.ResponseWriter, r *http.Request) {
	eventID, userID := deskPathIDs(r)
	nickname, err := h.service.UndoCheckIn(r.Context(), eventID, userID)
	if err != nil {
		h.render.Fail(w, r, deskError(err))
		return
	}
	h.respondAfterAction(w, r, eventID, userID, deskAnswer{panel: panelOpen,
		message: messages.TextWith("events.check_in_undone", nickname)})
}

// markPaid (POST /management/check-in/{id}/attendees/{userID}/paid) records that the person paid
// the entry fee at the desk: status registered → paid, without checking them in. 409 for any other
// status and while PayPal checks a payment of the person.
func (h *CheckInHandler) markPaid(w http.ResponseWriter, r *http.Request) {
	eventID, userID := deskPathIDs(r)
	change, err := h.service.MarkPaid(r.Context(), eventID, userID)
	if err != nil {
		h.render.Fail(w, r, deskError(err))
		return
	}
	h.respondAfterAction(w, r, eventID, userID, deskAnswer{panel: panelAtNextStep,
		message: messages.TextWith("events.check_in_marked_paid", change.Nickname) + attendeeChangeNotes(change)})
}

// checkInResponse feeds the fragments that answer the desk: the results, the person panel (nil =
// empty) and the counts (nil = not part of the answer).
type checkInResponse struct {
	Results checkInResults
	Person  *checkInPersonView
	Counts  *checkInCountsView
}

// panelAfterAction says what the answer to an action does with the person panel.
type panelAfterAction int

const (
	// panelClosed: the person is done (checked in), the panel is emptied for the next one.
	panelClosed panelAfterAction = iota
	// panelOpen: the panel stays, the focus goes back to the search.
	panelOpen
	// panelAtNextStep: the panel stays with the button of the next step focused, so that a
	// keyboard or card workflow needs one Enter per step.
	panelAtNextStep
)

// deskAnswer is what an action of the desk asks respondAfterAction to answer.
type deskAnswer struct {
	message  string           // text of the toast
	isNotice bool             // toast as information instead of success
	panel    panelAfterAction // what happens to the person panel
	// isRegistration: somebody was registered, so the toast warns already when all places are taken
	// (limitWarning).
	isRegistration bool
}

// respondAfterAction answers an action of the desk with the reloaded list, counts and person
// panel (as answer.panel says) and shows answer.message as a toast – as information if
// answer.isNotice or if a warning about the participant limit is added.
func (h *CheckInHandler) respondAfterAction(w http.ResponseWriter, r *http.Request, eventID, userID int64,
	answer deskAnswer) {
	// The event anew: the number of taken places may have changed
	event, err := h.service.Get(r.Context(), eventID, 0)
	if err != nil {
		h.render.Fail(w, r, goneError(err))
		return
	}
	results, err := h.loadCheckInResults(r, event)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	counts, err := h.loadCheckInCounts(r.Context(), event)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	counts.IsOutOfBand = true
	var person *checkInPersonView
	if answer.panel != panelClosed {
		if person, err = h.loadPersonView(r, event, userID); err != nil {
			h.render.Fail(w, r, goneError(err))
			return
		}
		person.IsStepFocused = answer.panel == panelAtNextStep
	}
	message := answer.message
	toastKind := web.KindSuccess
	if answer.isNotice {
		toastKind = web.KindInfo
	}
	if warning := limitWarning(event, answer.isRegistration); warning != "" {
		toastKind = web.KindInfo
		message += " " + warning
	}
	web.Toast(w, toastKind, message)
	h.render.Partial(w, http.StatusOK, "check_in_action_response", checkInResponse{Results: results, Person: person, Counts: &counts})
}

// limitWarning is what the toast adds about the participant limit: after every action that the
// event is overbooked; after a registration already that all places are taken, before the money is
// taken. In a free event registering took the place already, so the last one is no reason to warn.
// "" = nothing to warn about.
func limitWarning(event Event, isRegistration bool) string {
	switch {
	case event.IsOverbooked():
		return messages.TextWith("events.limit_exceeded", event)
	case isRegistration && event.IsFull() && !event.IsFree():
		return allPlacesTakenText(event)
	}
	return ""
}
