// Team planning in the management area for an event (/management/events/{id}/team): the page with
// the team's attendance and the shifts, and the form of the attendance window. Plus the card
// "Teamplanung" on the management page of the event (LoadSummary, included by
// internal/events). Changing shift types and shifts is in admin_shifts.go, signing team members up
// and off in admin_members.go.
//
// What it shares with the event page (loading, times, grid, error messages)
// is in handler.go.

package teamplan

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"respawn/internal/messages"
	"respawn/web"
)

// registerAdmin registers the routes of the team planning in the admin – all with
// management.access + events.manage (requireManage from Register).
func (h *Handler) registerAdmin(mux web.Router, requireManage func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /management/events/{id}/team", requireManage(h.showTeamPlan))
	mux.HandleFunc("POST /management/events/{id}/team", requireManage(h.saveTeamPlan))
	mux.HandleFunc("GET /management/events/{id}/team/shifts", requireManage(h.showTeamShifts))
	mux.HandleFunc("POST /management/events/{id}/team/shift-types", requireManage(h.createShiftType))
	mux.HandleFunc("POST /management/events/{id}/team/shift-types/{typeID}", requireManage(h.updateShiftType))
	mux.HandleFunc("DELETE /management/events/{id}/team/shift-types/{typeID}", requireManage(h.deleteShiftType))
	mux.HandleFunc("POST /management/events/{id}/team/shift-types/{typeID}/shifts", requireManage(h.addShifts))
	mux.HandleFunc("POST /management/events/{id}/team/shifts/{shiftID}", requireManage(h.updateShift))
	mux.HandleFunc("DELETE /management/events/{id}/team/shifts/{shiftID}", requireManage(h.deleteShift))
	mux.HandleFunc("POST /management/events/{id}/team/shifts/{shiftID}/assignments", requireManage(h.assignMember))
	mux.HandleFunc("DELETE /management/events/{id}/team/shifts/{shiftID}/assignments/{userID}", requireManage(h.unassignMember))
}

// ---------- Data for the templates ----------

// Summary feeds the card "Teamplanung" on the admin page of the event
// (fragment admin_teamplan_summary); internal/events loads it with LoadSummary.
type Summary struct {
	EventID     int64
	HasPlan     bool
	Plan        Plan
	ShiftCount  int
	MemberCount int
}

// teamPageData feeds the page management_event_team. Presence and Shifts are
// nil as long as no team planning exists – then the page shows only the
// form for the attendance window.
type teamPageData struct {
	Event    EventInfo
	PlanForm teamPlanFormData
	Presence *teamPresenceData
	Shifts   *teamShiftsData
}

// teamPlanFormData feeds the form of the attendance window (fragment
// admin_teamplan_plan_form). The values stay as entered on errors.
type teamPlanFormData struct {
	EventID           int64
	HasPlan           bool
	StartsAtValue     string
	EndsAtValue       string
	BlockHours        int // chosen block length (0 = invalid/none)
	BlockHoursOptions []int
	TimeZoneName      string
	Errors            map[string]string
}

// teamShiftsData feeds the section "Schichten" (fragment
// admin_teamplan_shifts): tab bar with one tab per shift type and the
// tab "+ Schichtart"; below it only the content of the active tab (ActiveTab:
// TabValue of a shift type or shiftTabNew for the form for creating one).
type teamShiftsData struct {
	EventID      int64
	ShiftTypes   []shiftTypeView
	ActiveTab    string
	CreateForm   shiftTypeFormData
	TimeZoneName string
}

// shiftBatchValues holds the raw values of a series of shifts (start,
// duration, people, count) – shared by the forms "Schichtart anlegen" and
// "Schichten hinzufügen", so that invalid inputs are shown unchanged again.
type shiftBatchValues struct {
	StartsAtValue      string
	DurationHoursValue string
	CapacityValue      string
	CountValue         string
}

// shiftTypeFormData holds the raw values of the forms of a shift type (creating:
// all fields; changing: only name and people) including errors per field.
type shiftTypeFormData struct {
	TypeID int64 // 0 = form "Schichtart anlegen"
	Name   string
	shiftBatchValues
	ApplyToShifts bool // changing: apply the number of people to all shifts as well
	Errors        map[string]string
}

// shiftBatchFormData holds the raw values of the form "Schichten hinzufügen"
// in the tab of a shift type including errors per field.
type shiftBatchFormData struct {
	TypeID int64 // shift type the form belongs to (0 = no inputs with errors)
	shiftBatchValues
	Errors map[string]string
}

// shiftTypeView is a shift type with prepared shifts for the table.
type shiftTypeView struct {
	ShiftType
	shiftTypeLabels
	Rows      []shiftRowView
	EditForm  shiftTypeFormData  // change name/people (with the inputs on errors)
	BatchForm shiftBatchFormData // "Schichten hinzufügen" (prefilled or with the inputs)
}

// shiftRowView is a row of the shift table.
type shiftRowView struct {
	Shift
	IsFull            bool
	StartsAtValue     string   // start for the field in the expandable "Ändern"
	AssignableMembers []Member // team members who are not signed up yet
}

// formatHoursValue returns a length in minutes as hours with a point ("1.5")
// – this is what an <input type="number"> expects.
func formatHoursValue(minutes int) string {
	return strconv.FormatFloat(float64(minutes)/60, 'f', -1, 64)
}

// ---------- Loading ----------

// managementTeamTabURL is the address of the team planning with the chosen tab in the
// section "Schichten" (without anchor) – for HX-Push-Url and redirects.
func managementTeamTabURL(eventID int64, tab string) string {
	return managementTeamURL(eventID) + "?tab=" + url.QueryEscape(tab)
}

// LoadSummary loads the short info for the card "Teamplanung" on the
// admin page of the event (number of team members, window and shifts, if
// a team planning has been created).
func (h *Handler) LoadSummary(ctx context.Context, eventID int64) (Summary, error) {
	summary := Summary{EventID: eventID}
	members, err := h.service.ListTeamMembers(ctx, eventID)
	if err != nil {
		return Summary{}, err
	}
	summary.MemberCount = len(members)
	plan, err := h.service.GetPlan(ctx, eventID)
	if errors.Is(err, ErrPlanNotFound) {
		return summary, nil
	}
	if err != nil {
		return Summary{}, err
	}
	summary.HasPlan, summary.Plan = true, plan
	if summary.ShiftCount, err = h.service.CountShifts(ctx, eventID); err != nil {
		return Summary{}, err
	}
	return summary, nil
}

// loadAdminTeamPlan loads event and team planning for the routes that need
// a created team planning (shifts). Without team planning 404; on
// errors the response is already written.
func (h *Handler) loadAdminTeamPlan(w http.ResponseWriter, r *http.Request) (EventInfo, Plan, bool) {
	event, found := h.loadEvent(w, r)
	if !found {
		return EventInfo{}, Plan{}, false
	}
	plan, hasPlan, err := h.loadTeamPlan(r.Context(), event.ID)
	if err == nil && !hasPlan {
		err = errTeamPlanNotFound
	}
	if err != nil {
		h.render.Fail(w, r, err)
		return EventInfo{}, Plan{}, false
	}
	return event, plan, true
}

// newTeamPlanForm fills the form of the attendance window: with the
// saved team planning or – without one – with event start − 1 day to
// event end + 1 day (setup/teardown) and the default block length.
func (h *Handler) newTeamPlanForm(event EventInfo, plan Plan, hasPlan bool) teamPlanFormData {
	form := teamPlanFormData{EventID: event.ID, HasPlan: hasPlan, BlockHoursOptions: AllowedBlockHours(),
		TimeZoneName: h.location.String()}
	if hasPlan {
		form.StartsAtValue = web.FormatDateTimeLocal(plan.PresenceStartsAt, h.location)
		form.EndsAtValue = web.FormatDateTimeLocal(plan.PresenceEndsAt, h.location)
		form.BlockHours = plan.BlockHours
		return form
	}
	form.StartsAtValue = web.FormatDateTimeLocal(event.StartsAt.AddDate(0, 0, -1), h.location)
	form.EndsAtValue = web.FormatDateTimeLocal(event.EndsAt.AddDate(0, 0, 1), h.location)
	form.BlockHours = DefaultBlockHours
	return form
}

// newShiftTypeCreateForm returns the empty form "Schichtart anlegen",
// prefilled with start = event start, duration 4 hours and one shift.
func (h *Handler) newShiftTypeCreateForm(event EventInfo) shiftTypeFormData {
	return shiftTypeFormData{shiftBatchValues: shiftBatchValues{
		StartsAtValue:      web.FormatDateTimeLocal(event.StartsAt, h.location),
		DurationHoursValue: "4",
		CountValue:         "1",
	}}
}

// newShiftBatchForm returns the prefilled form "Schichten hinzufügen"
// of a shift type: start = end of its last shift (without shifts the
// event start), duration and people = suggestions of the shift type, one shift.
func (h *Handler) newShiftBatchForm(event EventInfo, shiftType ShiftType) shiftBatchFormData {
	nextStart := event.StartsAt
	if len(shiftType.Shifts) > 0 {
		nextStart = shiftType.Shifts[len(shiftType.Shifts)-1].EndsAt
	}
	return shiftBatchFormData{TypeID: shiftType.ID, shiftBatchValues: shiftBatchValues{
		StartsAtValue:      web.FormatDateTimeLocal(nextStart, h.location),
		DurationHoursValue: formatHoursValue(shiftType.DurationMinutes),
		CapacityValue:      strconv.Itoa(shiftType.Capacity),
		CountValue:         "1",
	}}
}

// loadTeamShiftsSection loads the section "Schichten" on its own (tab change,
// after a change or with form errors) – like loadTeamShifts, but loads the
// team members itself.
func (h *Handler) loadTeamShiftsSection(ctx context.Context, event EventInfo, plan Plan, requestedTab string,
	createForm, editForm shiftTypeFormData, batchForm shiftBatchFormData) (*teamShiftsData, error) {
	members, err := h.service.ListTeamMembers(ctx, event.ID)
	if err != nil {
		return nil, err
	}
	return h.loadTeamShifts(ctx, event, plan, members, requestedTab, createForm, editForm, batchForm)
}

// loadTeamShifts loads the section "Schichten"; members are all team members
// (for "Eintragen" in each row). requestedTab is the wanted tab (see
// activeShiftTab); the template only shows its content. createForm are the
// values of the form "Schichtart anlegen"; editForm resp. batchForm (TypeID ≠ 0)
// replace, after an error, the values in the form "Ändern" resp. "Schichten
// hinzufügen" of this shift type.
func (h *Handler) loadTeamShifts(ctx context.Context, event EventInfo, plan Plan, members []Member, requestedTab string,
	createForm, editForm shiftTypeFormData, batchForm shiftBatchFormData) (*teamShiftsData, error) {
	// 1. Load shift types with shifts
	shiftTypes, err := h.service.ListShiftTypes(ctx, event.ID)
	if err != nil {
		return nil, err
	}

	// 2. Prepare the rows for each shift type
	data := &teamShiftsData{EventID: event.ID, ActiveTab: activeShiftTab(shiftTypes, requestedTab),
		CreateForm: createForm, TimeZoneName: h.location.String()}
	for _, shiftType := range shiftTypes {
		view := shiftTypeView{ShiftType: shiftType, shiftTypeLabels: newShiftTypeLabels(shiftType),
			EditForm: shiftTypeFormData{TypeID: shiftType.ID, Name: shiftType.Name,
				shiftBatchValues: shiftBatchValues{CapacityValue: strconv.Itoa(shiftType.Capacity)}}}
		if editForm.TypeID == shiftType.ID {
			view.EditForm = editForm
		}
		view.BatchForm = h.newShiftBatchForm(event, shiftType)
		if batchForm.TypeID == shiftType.ID {
			view.BatchForm = batchForm
		}
		for _, shift := range shiftType.Shifts {
			view.Rows = append(view.Rows, shiftRowView{Shift: shift, IsFull: len(shift.Members) >= shift.Capacity,
				StartsAtValue: web.FormatDateTimeLocal(shift.StartsAt, h.location), AssignableMembers: membersNotIn(members, shift.Members)})
		}
		data.ShiftTypes = append(data.ShiftTypes, view)
	}
	return data, nil
}

// membersNotIn returns the team members who are not among assigned (order stays).
func membersNotIn(members, assigned []Member) []Member {
	isAssigned := make(map[int64]bool, len(assigned))
	for _, member := range assigned {
		isAssigned[member.UserID] = true
	}
	var remaining []Member
	for _, member := range members {
		if !isAssigned[member.UserID] {
			remaining = append(remaining, member)
		}
	}
	return remaining
}

// loadTeamPage loads all data of the page; requestedTab is the wanted
// tab in the section "Schichten". Without team planning, attendance and
// shifts stay empty.
func (h *Handler) loadTeamPage(ctx context.Context, event EventInfo, planForm teamPlanFormData, requestedTab string,
	createForm, editForm shiftTypeFormData, batchForm shiftBatchFormData) (teamPageData, error) {
	data := teamPageData{Event: event, PlanForm: planForm}
	plan, hasPlan, err := h.loadTeamPlan(ctx, event.ID)
	if err != nil || !hasPlan {
		return data, err
	}
	members, err := h.service.ListTeamMembers(ctx, event.ID)
	if err != nil {
		return teamPageData{}, err
	}
	presenceByUser, err := h.service.ListPresence(ctx, event.ID)
	if err != nil {
		return teamPageData{}, err
	}
	data.Presence = h.buildTeamPresence(plan, members, presenceByUser, 0)
	data.Shifts, err = h.loadTeamShifts(ctx, event, plan, members, requestedTab, createForm, editForm, batchForm)
	return data, err
}

// renderTeamPage renders the whole page of the team planning (with the status,
// e.g. 422 for form errors without HTMX) and requestedTab as the wanted
// tab in the section "Schichten".
func (h *Handler) renderTeamPage(w http.ResponseWriter, r *http.Request, status int, event EventInfo,
	planForm teamPlanFormData, requestedTab string, createForm, editForm shiftTypeFormData, batchForm shiftBatchFormData) {
	data, err := h.loadTeamPage(r.Context(), event, planForm, requestedTab, createForm, editForm, batchForm)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.ManagementPage(w, r, status, "management_event_team", messages.TextWith("teamplan.admin_title", event.Name), "events", data)
}

// ---------- Page and attendance window ----------

// showTeamPlan (GET /management/events/{id}/team, optional ?tab=<shift-type-ID>|new)
// shows the team planning of an event: form for the attendance window,
// attendance of the team and shifts with the chosen tab. Without
// team planning only the (prefilled) form for creating one.
func (h *Handler) showTeamPlan(w http.ResponseWriter, r *http.Request) {
	event, found := h.loadEvent(w, r)
	if !found {
		return
	}
	plan, hasPlan, err := h.loadTeamPlan(r.Context(), event.ID)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.renderTeamPage(w, r, http.StatusOK, event, h.newTeamPlanForm(event, plan, hasPlan),
		r.URL.Query().Get("tab"), h.newShiftTypeCreateForm(event), shiftTypeFormData{}, shiftBatchFormData{})
}

// showTeamShifts (GET /management/events/{id}/team/shifts?tab=…, management.access +
// events.manage) returns only the section "Schichten" with the chosen tab –
// the tabs load it via hx-get (without JavaScript they follow their href
// to the whole page). Without team planning 404.
func (h *Handler) showTeamShifts(w http.ResponseWriter, r *http.Request) {
	event, plan, found := h.loadAdminTeamPlan(w, r)
	if !found {
		return
	}
	data, err := h.loadTeamShiftsSection(r.Context(), event, plan, r.URL.Query().Get("tab"),
		h.newShiftTypeCreateForm(event), shiftTypeFormData{}, shiftBatchFormData{})
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.Partial(w, http.StatusOK, "admin_teamplan_shifts", data)
}

// saveTeamPlan (POST /management/events/{id}/team, fields presence_starts_at,
// presence_ends_at, block_hours) creates the team planning or changes window
// and block length. Input errors show the form again (HTMX 200, otherwise
// 422); rule violations (block length locked, window too small) come as 409.
// On success it goes back to the page with a flash (with HTMX via
// HX-Redirect) – after creating, new sections do appear.
func (h *Handler) saveTeamPlan(w http.ResponseWriter, r *http.Request) {
	event, found := h.loadEvent(w, r)
	if !found {
		return
	}
	_, hasPlan, err := h.loadTeamPlan(r.Context(), event.ID)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}

	// 1. Read and check the input
	form := teamPlanFormData{EventID: event.ID, HasPlan: hasPlan, BlockHoursOptions: AllowedBlockHours(),
		TimeZoneName:  h.location.String(),
		StartsAtValue: strings.TrimSpace(r.PostFormValue("presence_starts_at")),
		EndsAtValue:   strings.TrimSpace(r.PostFormValue("presence_ends_at")),
	}
	input := PlanInput{
		StartsAt:   web.ParseDateTimeLocal(form.StartsAtValue, h.location),
		EndsAt:     web.ParseDateTimeLocal(form.EndsAtValue, h.location),
		BlockHours: web.ParseFormNumber(strings.TrimSpace(r.PostFormValue("block_hours"))),
	}
	if input.BlockHours != nil {
		form.BlockHours = *input.BlockHours
	}
	if form.Errors = input.Validate(); len(form.Errors) > 0 {
		h.render.InvalidForm(w, r, "admin_teamplan_plan_form", form, func(status int) {
			h.renderTeamPage(w, r, status, event, form, "", h.newShiftTypeCreateForm(event), shiftTypeFormData{}, shiftBatchFormData{})
		})
		return
	}

	// 2. Save (the rules are checked in a transaction)
	if err := h.service.SavePlan(r.Context(), event.ID, input); err != nil {
		h.render.Fail(w, r, translateTeamplanError(err, "", h.formatShortPeriod))
		return
	}
	message := messages.Text("teamplan.window_saved")
	if !hasPlan {
		message = messages.Text("teamplan.plan_created")
	}
	web.SetFlash(w, web.KindSuccess, message)
	web.Redirect(w, r, managementTeamURL(event.ID))
}
