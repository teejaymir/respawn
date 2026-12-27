// HTTP of the team planning: handler and routes as well as everything that the pages in the
// management area (admin.go, admin_shifts.go, admin_members.go, /management/events/{id}/team…) and the
// event page (event_page.go, /events/{id}/…) share – loading the event and team planning, display
// of times, the attendance grid and the translation of the errors from the
// service into messages.
//
// internal/events includes the card in the management area (LoadSummary) and the
// team section on the event page (LoadEventTeam) via this handler.

package teamplan

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// permEventsManage is the permission events.manage from internal/events – here only
// by its name, because teamplan must not import events (events
// imports teamplan). The team planning in the admin belongs to the management of the event.
const permEventsManage = auth.Permission("events.manage")

// Handler serves the team planning in the admin and on the event page.
type Handler struct {
	service  *Service
	render   *web.Renderer
	guard    auth.Guard
	location *time.Location // time zone for entering and displaying the times
}

// NewHandler creates the handler; location is the time zone for forms, grid and messages.
func NewHandler(service *Service, render *web.Renderer, guard auth.Guard, location *time.Location) *Handler {
	return &Handler{service: service, render: render, guard: guard, location: location}
}

// Register registers the routes: in the management area with management.access + events.manage,
// on the event page only with login (whether someone belongs to the team is checked by
// loadTeamMemberContext).
func (h *Handler) Register(mux web.Router) {
	requireManage := func(next http.HandlerFunc) http.HandlerFunc { return h.guard.RequireManagement(next, permEventsManage) }
	h.registerAdmin(mux, requireManage)
	h.registerEventPage(mux)
}

// ---------- Addresses ----------

// eventURL is the public address of an event.
func eventURL(eventID int64) string { return fmt.Sprintf("/events/%d", eventID) }

// managementTeamURL is the address of the team planning of an event in the admin.
func managementTeamURL(eventID int64) string {
	return fmt.Sprintf("/management/events/%d/team", eventID)
}

// ---------- Loading ----------

// loadEvent loads the event from the path ({id}); on errors the response is
// already written (404 if the event does not exist).
func (h *Handler) loadEvent(w http.ResponseWriter, r *http.Request) (EventInfo, bool) {
	return web.LoadByPathID(h.render, w, r, "id", web.ErrEventNotFound, h.service.GetEventInfo)
}

// loadTeamPlan loads the team planning of the event; hasPlan is false if none has been created yet.
func (h *Handler) loadTeamPlan(ctx context.Context, eventID int64) (plan Plan, hasPlan bool, err error) {
	plan, err = h.service.GetPlan(ctx, eventID)
	if errors.Is(err, ErrPlanNotFound) {
		return Plan{}, false, nil
	}
	return plan, err == nil, err
}

// loadShiftID reads the shift from the path and returns the tab of its shift
// type, which stays active after the change (admin and event page). A shift of
// another event counts as not found (404, checked in SQL); every change to the shift
// checks this once more itself. On errors the response is already written.
func (h *Handler) loadShiftID(w http.ResponseWriter, r *http.Request, event EventInfo) (shiftID int64, shiftTypeTab string, found bool) {
	shiftID, found = web.PathID(r, "shiftID")
	if !found {
		h.render.Fail(w, r, errShiftNotFound)
		return 0, "", false
	}
	shiftTypeID, err := h.service.ShiftTypeIDOfShift(r.Context(), event.ID, shiftID)
	if err != nil {
		h.render.Fail(w, r, translateTeamplanError(err, "", h.formatShortPeriod))
		return 0, "", false
	}
	return shiftID, strconv.FormatInt(shiftTypeID, 10), true
}

// ---------- Display of times and shift types ----------

// formatShortPeriod describes a period briefly: on the same day
// "Fr 13.11., 18:00–22:00", across midnight "Fr 13.11., 22:00 – Sa 14.11., 02:00".
func (h *Handler) formatShortPeriod(startsAt, endsAt time.Time) string {
	localStart, localEnd := startsAt.In(h.location), endsAt.In(h.location)
	if localStart.YearDay() == localEnd.YearDay() && localStart.Year() == localEnd.Year() {
		return messages.TextWith("teamplan.period_same_day", map[string]any{"Start": web.FormatWeekdayTime(startsAt, h.location), "End": localEnd.Format("15:04")})
	}
	return messages.TextWith("teamplan.period_across_days", map[string]any{"Start": web.FormatWeekdayTime(startsAt, h.location), "End": web.FormatWeekdayTime(endsAt, h.location)})
}

// formatShiftDurations describes the lengths of the shifts of a shift type:
// all of equal length "4 Std.", different "2–6 Std." (shortest–longest).
// Without shifts the suggested length of the shift type applies (fallbackMinutes).
func formatShiftDurations(shifts []Shift, fallbackMinutes int) string {
	if len(shifts) == 0 {
		return web.FormatDurationHours(fallbackMinutes)
	}
	shortest := shifts[0].EndsAt.Sub(shifts[0].StartsAt)
	longest := shortest
	for _, shift := range shifts[1:] {
		length := shift.EndsAt.Sub(shift.StartsAt)
		shortest, longest = min(shortest, length), max(longest, length)
	}
	if shortest == longest {
		return web.FormatDurationHours(int(shortest.Minutes()))
	}
	// "2–6 Std.": the first number without its own unit
	return messages.TextWith("teamplan.duration_range", map[string]any{
		"Shortest": web.FormatHours(int(shortest.Minutes())), "Longest": web.FormatDurationHours(int(longest.Minutes()))})
}

// formatShiftCapacities describes the numbers of people of the shifts of a
// shift type like formatShiftDurations: all equal "2 Personen je Schicht"
// (for 1 "1 Person je Schicht"), different "2–4 Personen je Schicht"
// (smallest–largest). Without shifts the suggestion applies (fallbackCapacity).
func formatShiftCapacities(shifts []Shift, fallbackCapacity int) string {
	smallest, largest := fallbackCapacity, fallbackCapacity
	if len(shifts) > 0 {
		smallest, largest = shifts[0].Capacity, shifts[0].Capacity
		for _, shift := range shifts[1:] {
			smallest, largest = min(smallest, shift.Capacity), max(largest, shift.Capacity)
		}
	}
	return messages.TextWith("teamplan.capacity_per_shift", map[string]any{"Smallest": smallest, "Largest": largest})
}

// shiftTypeLabels are the labels of a shift type that the admin and the shift
// plan of the event page both show in its tab – embedded in both views.
type shiftTypeLabels struct {
	TabValue      string // value of the URL parameter tab for this shift type (ID as text)
	DurationLabel string // e.g. "4 Std." or "2–6 Std." (from the shifts)
	CapacityLabel string // e.g. "2 Personen je Schicht" or "2–4 Personen je Schicht"
}

// newShiftTypeLabels computes the labels of a shift type from its shifts (or
// its suggestions, as long as it has none).
func newShiftTypeLabels(shiftType ShiftType) shiftTypeLabels {
	return shiftTypeLabels{
		TabValue:      strconv.FormatInt(shiftType.ID, 10),
		DurationLabel: formatShiftDurations(shiftType.Shifts, shiftType.DurationMinutes),
		CapacityLabel: formatShiftCapacities(shiftType.Shifts, shiftType.Capacity),
	}
}

// ---------- Tabs of the shift types ----------

// shiftTabNew is the value of the URL parameter tab for the tab "+ Schichtart" (only in the admin).
const shiftTabNew = "new"

// activeShiftTab determines the active tab in the section "Schichten" from the
// URL parameter tab: the ID of an existing shift type or shiftTabNew.
// If the value is missing or unknown (e.g. a deleted shift type),
// the first shift type applies (shiftTypes is sorted by name); if there is
// none, the form for creating one.
func activeShiftTab(shiftTypes []ShiftType, requested string) string {
	if requested == shiftTabNew {
		return shiftTabNew
	}
	for _, shiftType := range shiftTypes {
		if strconv.FormatInt(shiftType.ID, 10) == requested {
			return requested
		}
	}
	if len(shiftTypes) > 0 {
		return strconv.FormatInt(shiftTypes[0].ID, 10)
	}
	return shiftTabNew
}

// ---------- Attendance grid ----------

// teamPresenceData feeds the overview "Anwesenheit des Teams" (fragment
// admin_teamplan_presence) and the grid on the event page: grid by
// days and periods per member.
type teamPresenceData struct {
	Days          []presenceDay
	ColumnsPerDay int // columns of the grid: 24 / block length, one more on the day of the autumn time change
	MemberCount   int
	Members       []memberPresence
}

// presenceDay is a row of the attendance grid (one calendar day).
type presenceDay struct {
	Label                 string // e.g. "Fr 13.11."
	DayValue              string // e.g. "2026-11-13" – value for day and part of the button id on the event page
	IsSelfPresentWholeDay bool   // the viewer has ticked every block of the day (event page only)
	Cells                 []presenceCell
}

// presenceCell is a block in the grid with the number of present team members.
// Column is the column by time of day (from 1), so that equal times in all
// day rows are below each other – even if the first day only starts at noon.
// Within a day the columns always rise (see buildTeamPresence for the time change).
type presenceCell struct {
	StartsAt      time.Time
	EndsAt        time.Time
	StartsAtValue string // start as RFC3339 – value for block_start on the event page
	TimeLabel     string // start, e.g. "18:00"
	PeriodLabel   string // e.g. "Fr 13.11., 18:00–20:00" (for the tooltip)
	Column        int
	PresentCount  int
	IsSelfPresent bool // the viewer has ticked the block (event page only)
}

// memberPresence is a row of the list "Mitglied → Zeiträume".
type memberPresence struct {
	Nickname string
	Summary  string // e.g. "Do 12.11., 10:00 – Sa 14.11., 22:00"; without entries "–"
}

// buildTeamPresence builds the grid and member list of the attendance from the
// ticked blocks of all team members. viewerID is, on the event page,
// the viewing member (marks their own blocks), in the admin 0.
func (h *Handler) buildTeamPresence(plan Plan, members []Member,
	presenceByUser map[int64][]time.Time, viewerID int64) *teamPresenceData {
	// 1. How many members are there per block? (key in UTC, see IsCovered)
	presentCountByBlock := map[time.Time]int{}
	for _, blockStarts := range presenceByUser {
		for _, blockStart := range blockStarts {
			presentCountByBlock[blockStart.UTC()]++
		}
	}
	isSelfPresent := map[time.Time]bool{}
	for _, blockStart := range presenceByUser[viewerID] {
		isSelfPresent[blockStart.UTC()] = true
	}

	// 2. Grid by days; the column results from the local time of the block start,
	// so that equal times in all day rows are below each other. 24 is divisible by
	// every selectable block length, so a normal day fits into 24 / block length columns.
	// On the day of a time change the blocks keep their fixed length (UTC) while the
	// local clock jumps: in autumn the day has one block more and two block starts
	// (02:00 and 03:00) would fall into the same column. The grid would then push
	// the second cell and all following ones into an extra row. Hence a cell always
	// gets at least the column after its predecessor (the order of the blocks wins
	// over the clock), and the grid gets as many columns as the fullest day needs.
	data := &teamPresenceData{ColumnsPerDay: 24 / plan.BlockHours, MemberCount: len(members)}
	blockMinutes := plan.BlockHours * 60
	for _, day := range GroupBlocksByDay(plan.Blocks(), h.location) {
		row := presenceDay{Label: web.FormatWeekdayDate(day.Day), DayValue: day.Day.Format(time.DateOnly),
			IsSelfPresentWholeDay: true} // until a block without a tick turns up
		previousColumn := 0
		for _, block := range day.Blocks {
			localStart := block.StartsAt.In(h.location)
			column := max((localStart.Hour()*60+localStart.Minute())/blockMinutes+1, previousColumn+1)
			previousColumn = column
			row.IsSelfPresentWholeDay = row.IsSelfPresentWholeDay && isSelfPresent[block.StartsAt.UTC()]
			data.ColumnsPerDay = max(data.ColumnsPerDay, column)
			row.Cells = append(row.Cells, presenceCell{
				StartsAt: block.StartsAt, EndsAt: block.EndsAt,
				StartsAtValue: block.StartsAt.UTC().Format(time.RFC3339),
				TimeLabel:     web.FormatTime(block.StartsAt, h.location),
				PeriodLabel:   h.formatShortPeriod(block.StartsAt, block.EndsAt),
				Column:        column,
				PresentCount:  presentCountByBlock[block.StartsAt.UTC()],
				IsSelfPresent: isSelfPresent[block.StartsAt.UTC()],
			})
		}
		data.Days = append(data.Days, row)
	}

	// 3. Per member the contiguous periods
	for _, member := range members {
		var rangeLabels []string
		for _, presenceRange := range SummarizePresence(presenceByUser[member.UserID], plan) {
			rangeLabels = append(rangeLabels, messages.TextWith("teamplan.period_across_days", map[string]any{"Start": web.FormatWeekdayTime(presenceRange.StartsAt, h.location), "End": web.FormatWeekdayTime(presenceRange.EndsAt, h.location)}))
		}
		summary := strings.Join(rangeLabels, ", ")
		if summary == "" {
			summary = messages.Text("teamplan.no_presence")
		}
		data.Members = append(data.Members, memberPresence{Nickname: member.Nickname, Summary: summary})
	}
	return data
}

// ---------- Error messages ----------

// Messages of the team planning (without reference to a specific person).
var (
	errTeamPlanNotFound   = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("teamplan.plan_not_found")}
	errShiftTypeNotFound  = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("teamplan.shift_type_not_found")}
	errShiftNotFound      = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("teamplan.shift_not_found")}
	errShiftTypeNameTaken = &web.UserError{Status: http.StatusConflict, Message: messages.Text("teamplan.shift_type_name_taken")}
	errShiftStartMissing  = &web.UserError{Message: messages.Text("common.start_required")}
)

// translateTeamplanError translates errors from the service into messages
// (*web.UserError: 404 for not found, 409 for rule violations); other
// errors stay unchanged (→ 500 with log). memberNickname is empty if
// someone signs up or off themselves (message with "du"), otherwise the name
// of the member whom the orga signs up. formatPeriod describes shifts in
// the messages ("Fr 13.11., 18:00–22:00").
func translateTeamplanError(err error, memberNickname string, formatPeriod func(startsAt, endsAt time.Time) string) error {
	conflict := func(message string) error { return &web.UserError{Status: http.StatusConflict, Message: message} }

	// Errors with details about shifts
	var overlapError *OverlapError
	if errors.As(err, &overlapError) {
		shift, nickname := overlapError.Shift, memberNickname
		if nickname == "" {
			nickname = overlapError.Nickname // set when a shift is moved, see OverlapError
		}
		return conflict(messages.TextWith("teamplan.overlap", map[string]any{
			"TypeName": shift.TypeName, "Period": formatPeriod(shift.StartsAt, shift.EndsAt), "Nickname": nickname}))
	}
	var conflictError *ConflictError
	if errors.As(err, &conflictError) {
		shiftLabels := make([]string, len(conflictError.Shifts))
		for i, shift := range conflictError.Shifts {
			shiftLabels[i] = messages.TextWith("teamplan.shift_label", map[string]any{
				"TypeName": shift.TypeName, "Period": formatPeriod(shift.StartsAt, shift.EndsAt)})
		}
		return conflict(messages.TextWith("teamplan.unassign_first", strings.Join(shiftLabels, ", ")))
	}
	var capacityError *CapacityError
	if errors.As(err, &capacityError) {
		shift := capacityError.Shift
		return conflict(messages.TextWith("teamplan.shift_capacity_exceeded", map[string]any{
			"TypeName": shift.TypeName, "Period": formatPeriod(shift.StartsAt, shift.EndsAt), "Occupancy": capacityError.Occupancy}))
	}

	switch {
	// Not found
	case errors.Is(err, ErrEventNotFound):
		return web.ErrEventNotFound
	case errors.Is(err, ErrPlanNotFound):
		return errTeamPlanNotFound
	case errors.Is(err, ErrShiftTypeNotFound):
		return errShiftTypeNotFound
	case errors.Is(err, ErrShiftNotFound):
		return errShiftNotFound
	case errors.Is(err, ErrInvalidBlock):
		return &web.UserError{Status: http.StatusNotFound, Message: messages.Text("teamplan.block_not_found")}
	case errors.Is(err, ErrInvalidDay):
		return &web.UserError{Status: http.StatusNotFound, Message: messages.Text("teamplan.day_not_found")}

	// Rule violations
	case errors.Is(err, ErrNameTaken):
		return errShiftTypeNameTaken
	case errors.Is(err, ErrBlockSizeLocked):
		return conflict(messages.Text("teamplan.block_size_locked"))
	case errors.Is(err, ErrWindowTooSmall):
		return conflict(messages.Text("teamplan.window_too_small"))
	case errors.Is(err, ErrShiftOutsideWindow):
		return conflict(messages.Text("teamplan.shift_outside_window"))
	case errors.Is(err, ErrTooManyShiftTypes):
		return conflict(messages.TextWith("teamplan.too_many_shift_types", maxShiftTypesPerEvent))
	case errors.Is(err, ErrTooManyShifts):
		return conflict(messages.TextWith("teamplan.too_many_shifts", maxShiftsPerEvent))
	case errors.Is(err, ErrShiftFull):
		return conflict(messages.Text("teamplan.shift_full"))
	case errors.Is(err, ErrShiftStarted):
		return conflict(messages.Text("teamplan.shift_started"))
	case errors.Is(err, ErrCapacityTooSmall):
		return conflict(messages.Text("teamplan.capacity_too_small"))
	case errors.Is(err, ErrShiftNotCovered):
		return conflict(messages.Text("teamplan.shift_not_covered"))
	case errors.Is(err, ErrNotPresent) && memberNickname == "":
		return conflict(messages.Text("teamplan.self_not_present"))
	case errors.Is(err, ErrNotPresent):
		return conflict(messages.TextWith("teamplan.member_not_present", memberNickname))
	case errors.Is(err, ErrNotTeamMember) && memberNickname == "":
		return conflict(messages.Text("teamplan.self_not_team_member"))
	case errors.Is(err, ErrNotTeamMember):
		return conflict(messages.TextWith("teamplan.member_not_team_member", memberNickname))
	}
	return err
}
