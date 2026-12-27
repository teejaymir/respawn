// Team planning on the public event page (/events/{id}): team members
// (registration status orga) see their own shifts, tick their attendance
// in the grid and sign themselves up for or off shifts.
//
// Everyone else sees none of it – not even the headings – and the routes
// answer them with 404 instead of 403, so that not even it is revealed whether there is
// a team planning. The page /events/{id} itself belongs to internal/events;
// it fetches the team section via LoadEventTeam. What it shares with the admin page
// (times, grid, error messages) is in handler.go.

package teamplan

import (
	"context"
	"net/http"
	"time"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// registerEventPage registers the routes of the team planning on the event page
// (only login needed; whether someone belongs to the team is checked by loadTeamMemberContext).
func (h *Handler) registerEventPage(mux web.Router) {
	mux.HandleFunc("GET /events/{id}/team/shifts", h.guard.RequireLogin(h.showOwnTeamShifts))
	mux.HandleFunc("POST /events/{id}/presence", h.guard.RequireLogin(h.setOwnPresence))
	mux.HandleFunc("POST /events/{id}/presence/day", h.guard.RequireLogin(h.setOwnPresenceForDay))
	mux.HandleFunc("POST /events/{id}/shifts/{shiftID}/assignment", h.guard.RequireLogin(h.assignSelf))
	mux.HandleFunc("DELETE /events/{id}/shifts/{shiftID}/assignment", h.guard.RequireLogin(h.unassignSelf))
}

// ---------- Data for the templates ----------

// EventTeam feeds the fragment event_team (partials/teamplan.html): own
// shifts, attendance grid with own ticks and the shift plan.
// internal/events puts it as .Data.Team into the page event_show.
// ActiveTab is the ID of the shift type whose tab is open in the shift plan
// (empty if there is no shift type); the fragment event_team_shifts shows
// only its shifts.
type EventTeam struct {
	EventID    int64
	MyShifts   []myShiftView
	Presence   *teamPresenceData
	ShiftTypes []teamShiftTypeView
	ActiveTab  string
}

// myShiftView is a row under "Meine Schichten".
type myShiftView struct {
	Shift
	PeriodLabel string // e.g. "Fr 13.11., 18:00–22:00"
	HasStarted  bool   // then signing oneself off is no longer possible
}

// teamShiftTypeView is a shift type in the shift plan of the event page.
type teamShiftTypeView struct {
	ShiftType
	shiftTypeLabels
	OpenSeatCount int // free seats in shifts that have not started yet (number in the tab)
	Rows          []teamShiftRowView
}

// teamShiftRowView is a row in the shift plan from the viewer's point of view.
// If they are signed up, the row shows "Austragen" (before the start); otherwise
// "Eintragen" – or, if that is not possible, BlockedReason instead of the button.
type teamShiftRowView struct {
	Shift
	PeriodLabel   string
	IsFull        bool
	IsAssigned    bool   // the viewer is in this shift
	HasStarted    bool   // the start is no longer in the future
	BlockedReason string // reason text (started, full, not present, overlap); empty = signing up possible
}

// ---------- Loading ----------

// errTeamViewNotFound is the answer of the team routes when the user does not
// belong to the team or there is no team planning – both deliberately with
// the same message, so that nobody learns anything about the plans from it.
var errTeamViewNotFound = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("common.page_not_found")}

// LoadEventTeam loads the team section of the event page for the viewer –
// called by internal/events when showing /events/{id}. Result nil
// (without error) if they are not logged in, do not have the status orga, or
// no team planning exists – then the page shows none of it.
// requestedTab is the URL parameter tab (see activeTeamShiftTab).
func (h *Handler) LoadEventTeam(ctx context.Context, eventID int64, currentUser *auth.CurrentUser, requestedTab string) (*EventTeam, error) {
	if currentUser == nil {
		return nil, nil
	}
	isTeamMember, err := h.service.IsTeamMember(ctx, eventID, currentUser.ID)
	if err != nil || !isTeamMember {
		return nil, err
	}
	return h.loadEventTeam(ctx, eventID, currentUser, requestedTab)
}

// loadEventTeam loads the team section for a team member (LoadEventTeam or
// loadTeamMemberContext check this beforehand). Result nil (without
// error) if no team planning exists.
func (h *Handler) loadEventTeam(ctx context.Context, eventID int64, currentUser *auth.CurrentUser, requestedTab string) (*EventTeam, error) {
	// 1. Only with a team planning created
	plan, hasPlan, err := h.loadTeamPlan(ctx, eventID)
	if err != nil || !hasPlan {
		return nil, err
	}

	// 2. Load everyone's attendance, team members, own shifts and shift plan
	members, err := h.service.ListTeamMembers(ctx, eventID)
	if err != nil {
		return nil, err
	}
	presenceByUser, err := h.service.ListPresence(ctx, eventID)
	if err != nil {
		return nil, err
	}
	myShifts, err := h.service.ListShiftsOfUser(ctx, eventID, currentUser.ID)
	if err != nil {
		return nil, err
	}
	shiftTypes, err := h.service.ListShiftTypes(ctx, eventID)
	if err != nil {
		return nil, err
	}

	// 3. Prepare
	now := time.Now()
	view := &EventTeam{EventID: eventID, ActiveTab: activeTeamShiftTab(shiftTypes, requestedTab),
		Presence: h.buildTeamPresence(plan, members, presenceByUser, currentUser.ID)}
	for _, shift := range myShifts {
		view.MyShifts = append(view.MyShifts, myShiftView{Shift: shift,
			PeriodLabel: h.formatShortPeriod(shift.StartsAt, shift.EndsAt), HasStarted: !shift.StartsAt.After(now)})
	}
	isSelfPresent := map[time.Time]bool{}
	for _, blockStart := range presenceByUser[currentUser.ID] {
		isSelfPresent[blockStart.UTC()] = true
	}
	blocks := plan.Blocks()
	for _, shiftType := range shiftTypes {
		typeView := teamShiftTypeView{ShiftType: shiftType, shiftTypeLabels: newShiftTypeLabels(shiftType),
			OpenSeatCount: countOpenSeats(shiftType.Shifts, now)}
		for _, shift := range shiftType.Shifts {
			typeView.Rows = append(typeView.Rows, h.newTeamShiftRow(shift, currentUser.ID, myShifts, isSelfPresent, blocks, now))
		}
		view.ShiftTypes = append(view.ShiftTypes, typeView)
	}
	return view, nil
}

// activeTeamShiftTab determines the open tab in the shift plan of the event page
// from the URL parameter tab – like activeShiftTab in the admin, only without the tab
// "+ Schichtart": if "new" is requested, the first shift type applies as for unknown
// values. Without shift types the result is empty.
func activeTeamShiftTab(shiftTypes []ShiftType, requested string) string {
	if len(shiftTypes) == 0 {
		return ""
	}
	if requested == shiftTabNew {
		requested = ""
	}
	return activeShiftTab(shiftTypes, requested)
}

// countOpenSeats counts the free seats (number of people − signed-up) in the
// shifts that have not started yet at the time now – in started shifts
// nobody can sign up anymore, so their gaps do not count.
func countOpenSeats(shifts []Shift, now time.Time) int {
	openSeatCount := 0
	for _, shift := range shifts {
		if shift.StartsAt.After(now) && shift.Capacity > len(shift.Members) {
			openSeatCount += shift.Capacity - len(shift.Members)
		}
	}
	return openSeatCount
}

// newTeamShiftRow prepares a shift for the viewer and gives the reason
// why they cannot sign up. The checks are the same as in
// Store.Assign (IsCovered, Overlaps); "begonnen" comes first, because
// nothing can change about it – unlike full or absent.
func (h *Handler) newTeamShiftRow(shift Shift, viewerID int64, myShifts []Shift,
	isSelfPresent map[time.Time]bool, blocks []Block, now time.Time) teamShiftRowView {
	row := teamShiftRowView{Shift: shift, PeriodLabel: h.formatShortPeriod(shift.StartsAt, shift.EndsAt),
		IsFull: len(shift.Members) >= shift.Capacity, HasStarted: !shift.StartsAt.After(now)}
	for _, member := range shift.Members {
		if member.UserID == viewerID {
			row.IsAssigned = true
		}
	}
	if row.IsAssigned {
		return row
	}
	switch {
	case row.HasStarted:
		row.BlockedReason = messages.Text("teamplan.reason_started")
	case row.IsFull:
		row.BlockedReason = messages.Text("teamplan.reason_full")
	case !IsCovered(isSelfPresent, blocks, shift):
		row.BlockedReason = messages.Text("teamplan.reason_not_present")
	case overlapsAny(shift, myShifts):
		row.BlockedReason = messages.Text("teamplan.reason_overlap")
	}
	return row
}

// overlapsAny reports whether shift overlaps with one of the other shifts.
func overlapsAny(shift Shift, otherShifts []Shift) bool {
	for _, otherShift := range otherShifts {
		if otherShift.ID != shift.ID && Overlaps(shift, otherShift) {
			return true
		}
	}
	return false
}

// loadTeamMemberContext loads the event for the team routes and checks whether the
// logged-in user is a team member and a team planning exists – otherwise
// 404 (errTeamViewNotFound). On errors the response is already written.
func (h *Handler) loadTeamMemberContext(w http.ResponseWriter, r *http.Request) (EventInfo, *auth.CurrentUser, bool) {
	event, found := h.loadEvent(w, r)
	if !found {
		return EventInfo{}, nil, false
	}
	currentUser := auth.CurrentUserFrom(r.Context())
	if currentUser == nil {
		h.render.Fail(w, r, errTeamViewNotFound)
		return EventInfo{}, nil, false
	}
	isTeamMember, err := h.service.IsTeamMember(r.Context(), event.ID, currentUser.ID)
	if err == nil && !isTeamMember {
		err = errTeamViewNotFound
	}
	if err != nil {
		h.render.Fail(w, r, err)
		return EventInfo{}, nil, false
	}
	_, hasPlan, err := h.loadTeamPlan(r.Context(), event.ID)
	if err == nil && !hasPlan {
		err = errTeamViewNotFound
	}
	if err != nil {
		h.render.Fail(w, r, err)
		return EventInfo{}, nil, false
	}
	return event, currentUser, true
}

// respondWithTeam answers after a change to the own team planning:
// with HTMX it returns the fragment event_team anew (counts and reasons have
// changed) with the tab requestedTab in the shift plan, HX-Replace-Url to
// /events/{id}?tab=… (so that reloading shows the same tab without adding a
// history entry per click) and – if message
// is not empty – a toast; without HTMX it goes (with a flash) back to this
// address.
func (h *Handler) respondWithTeam(w http.ResponseWriter, r *http.Request, event EventInfo, message, requestedTab string) {
	view, err := h.loadEventTeam(r.Context(), event.ID, auth.CurrentUserFrom(r.Context()), requestedTab)
	if err == nil && view == nil {
		err = errTeamViewNotFound
	}
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	tabURL := eventURL(event.ID)
	if view.ActiveTab != "" {
		tabURL += "?tab=" + view.ActiveTab
	}
	if !web.IsHTMX(r) {
		if message != "" {
			web.SetFlash(w, web.KindSuccess, message)
		}
		web.Redirect(w, r, tabURL)
		return
	}
	// Replace instead of push: toggling presence never changes the address, so a push would add an
	// identical history entry per click and make "Back" look broken. Replace still keeps the tab for reloads.
	w.Header().Set("HX-Replace-Url", tabURL)
	if message != "" {
		web.Toast(w, web.KindSuccess, message)
	}
	h.render.Partial(w, http.StatusOK, "event_team", view)
}

// ---------- Shift plan tabs ----------

// showOwnTeamShifts (GET /events/{id}/team/shifts?tab=…, login needed) returns
// only the card "Schichtplan" (fragment event_team_shifts) with the chosen
// tab – the tabs load it via hx-get (without HTMX they follow their href
// to the whole page /events/{id}?tab=…). Not in the team or no
// team planning → 404.
func (h *Handler) showOwnTeamShifts(w http.ResponseWriter, r *http.Request) {
	event, currentUser, found := h.loadTeamMemberContext(w, r)
	if !found {
		return
	}
	view, err := h.loadEventTeam(r.Context(), event.ID, currentUser, r.URL.Query().Get("tab"))
	if err == nil && view == nil {
		err = errTeamViewNotFound
	}
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.Partial(w, http.StatusOK, "event_team_shifts", view)
}

// ---------- Attendance ----------

// setOwnPresence (POST /events/{id}/presence, login needed, fields block_start
// as RFC3339 and is_present "true"/"false", URL parameter tab = the open
// tab in the shift plan) ticks a block of one's own
// attendance or unticks it. Not in the team or no team planning →
// 404; no block start → 404; unticking a block with an own shift → 409
// with the shifts. Success: fragment event_team anew (without toast – the grid
// shows the change itself, and with many clicks the messages were annoying) with
// the same tab as before.
func (h *Handler) setOwnPresence(w http.ResponseWriter, r *http.Request) {
	event, currentUser, found := h.loadTeamMemberContext(w, r)
	if !found {
		return
	}
	// 1. Read the input
	blockStart, err := time.Parse(time.RFC3339, r.PostFormValue("block_start"))
	if err != nil {
		h.render.Fail(w, r, translateTeamplanError(ErrInvalidBlock, "", h.formatShortPeriod))
		return
	}
	isPresent, err := readPresenceChoice(r)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}

	// 2. Save (the rules are checked in a transaction)
	if err := h.service.SetPresence(r.Context(), event.ID, currentUser.ID, blockStart, isPresent); err != nil {
		h.render.Fail(w, r, translateTeamplanError(err, "", h.formatShortPeriod))
		return
	}
	h.respondWithTeam(w, r, event, "", r.URL.Query().Get("tab"))
}

// setOwnPresenceForDay (POST /events/{id}/presence/day, login needed, fields
// day as 2006-01-02 in the time zone of the display and is_present
// "true"/"false", URL parameter tab) ticks or unticks all blocks of one row of
// the grid at once. Not in the team or no team planning → 404; a day without
// blocks → 404; unticking a day with an own shift → 409 with the shifts, then
// nothing changes. Success: fragment event_team anew, like setOwnPresence.
func (h *Handler) setOwnPresenceForDay(w http.ResponseWriter, r *http.Request) {
	event, currentUser, found := h.loadTeamMemberContext(w, r)
	if !found {
		return
	}
	// 1. Read the input
	day, err := time.ParseInLocation(time.DateOnly, r.PostFormValue("day"), h.location)
	if err != nil {
		h.render.Fail(w, r, translateTeamplanError(ErrInvalidDay, "", h.formatShortPeriod))
		return
	}
	isPresent, err := readPresenceChoice(r)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}

	// 2. Save (the blocks of the day come from the team planning)
	if err := h.service.SetPresenceForDay(r.Context(), event.ID, currentUser.ID, day, isPresent); err != nil {
		h.render.Fail(w, r, translateTeamplanError(err, "", h.formatShortPeriod))
		return
	}
	h.respondWithTeam(w, r, event, "", r.URL.Query().Get("tab"))
}

// readPresenceChoice reads the form field is_present of the attendance routes:
// "true" or "false", anything else is a *web.UserError (422).
func readPresenceChoice(r *http.Request) (bool, error) {
	switch r.PostFormValue("is_present") {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	return false, &web.UserError{Message: messages.Text("teamplan.presence_choice_required")}
}

// ---------- Signing oneself up and off ----------

// assignSelf (POST /events/{id}/shifts/{shiftID}/assignment, login needed)
// signs the user up for a shift themselves. Not in the team, no
// team planning or foreign shift → 404; full, not present, overlap
// or already started → 409. Success: fragment event_team anew + toast, with
// the tab of the shift type of this shift.
func (h *Handler) assignSelf(w http.ResponseWriter, r *http.Request) {
	event, currentUser, found := h.loadTeamMemberContext(w, r)
	if !found {
		return
	}
	shiftID, shiftTab, found := h.loadShiftID(w, r, event)
	if !found {
		return
	}
	if err := h.service.SignUp(r.Context(), event.ID, shiftID, currentUser.ID); err != nil {
		h.render.Fail(w, r, translateTeamplanError(err, "", h.formatShortPeriod))
		return
	}
	h.respondWithTeam(w, r, event, messages.Text("teamplan.self_assigned"), shiftTab)
}

// unassignSelf (DELETE /events/{id}/shifts/{shiftID}/assignment, login needed)
// signs the user off a shift themselves – only before its start (otherwise
// 409). 404 as with assignSelf. Success: fragment event_team anew + toast, with
// the tab of the shift type of this shift (also when signing off under "Meine Schichten").
func (h *Handler) unassignSelf(w http.ResponseWriter, r *http.Request) {
	event, currentUser, found := h.loadTeamMemberContext(w, r)
	if !found {
		return
	}
	shiftID, shiftTab, found := h.loadShiftID(w, r, event)
	if !found {
		return
	}
	if err := h.service.SignOff(r.Context(), event.ID, shiftID, currentUser.ID); err != nil {
		h.render.Fail(w, r, translateTeamplanError(err, "", h.formatShortPeriod))
		return
	}
	h.respondWithTeam(w, r, event, messages.Text("teamplan.self_unassigned"), shiftTab)
}
