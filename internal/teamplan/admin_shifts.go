// Team planning in the management area: shift types and single shifts – forms, saving and the answer with the
// section "Schichten".

package teamplan

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"respawn/internal/messages"
	"respawn/web"
)

// ---------- Shift types ----------

// readShiftBatch reads the fields of a series of shifts (starts_at,
// duration_hours, capacity, count) and returns the checked values and the raw
// inputs. The length may also come with a comma ("1,5").
func (h *Handler) readShiftBatch(r *http.Request) (ShiftBatchInput, shiftBatchValues) {
	values := shiftBatchValues{
		StartsAtValue:      strings.TrimSpace(r.PostFormValue("starts_at")),
		DurationHoursValue: strings.TrimSpace(r.PostFormValue("duration_hours")),
		CapacityValue:      strings.TrimSpace(r.PostFormValue("capacity")),
		CountValue:         strings.TrimSpace(r.PostFormValue("count")),
	}
	input := ShiftBatchInput{
		StartsAt:      web.ParseDateTimeLocal(values.StartsAtValue, h.location),
		DurationHours: parseDurationHours(values.DurationHoursValue),
		Capacity:      web.ParseFormNumber(values.CapacityValue),
		Count:         web.ParseFormNumber(values.CountValue),
	}
	return input, values
}

// readShiftTypeForm reads the fields of a shift type (name, the series of
// shifts, when changing apply_to_shifts) and returns the checked values and the
// raw inputs.
func (h *Handler) readShiftTypeForm(r *http.Request) (ShiftTypeInput, shiftTypeFormData) {
	batchInput, batchValues := h.readShiftBatch(r)
	form := shiftTypeFormData{
		Name:             strings.TrimSpace(r.PostFormValue("name")),
		shiftBatchValues: batchValues,
		ApplyToShifts:    r.PostFormValue("apply_to_shifts") != "",
	}
	return ShiftTypeInput{Name: form.Name, ShiftBatchInput: batchInput}, form
}

// readShiftBatchForm reads the form "Schichten hinzufügen" of the shift type
// typeID and returns the checked values and the raw inputs.
func (h *Handler) readShiftBatchForm(r *http.Request, typeID int64) (ShiftBatchInput, shiftBatchFormData) {
	input, values := h.readShiftBatch(r)
	return input, shiftBatchFormData{TypeID: typeID, shiftBatchValues: values}
}

// parseDurationHours reads a length in hours, also with a comma ("1,5");
// nil if empty or invalid.
func parseDurationHours(value string) *float64 {
	durationHours, err := strconv.ParseFloat(strings.Replace(value, ",", ".", 1), 64)
	if err != nil {
		return nil
	}
	return &durationHours
}

// renderShiftsWithErrors shows the section "Schichten" with form errors
// in the tab activeTab (shiftTabNew when creating, otherwise the changed
// shift type): with HTMX only the section (200, since HTMX does not swap 4xx) with
// HX-Push-Url to this tab, otherwise the whole page with 422.
func (h *Handler) renderShiftsWithErrors(w http.ResponseWriter, r *http.Request, event EventInfo, plan Plan,
	activeTab string, createForm, editForm shiftTypeFormData, batchForm shiftBatchFormData) {
	if !web.IsHTMX(r) {
		h.renderTeamPage(w, r, http.StatusUnprocessableEntity, event, h.newTeamPlanForm(event, plan, true), activeTab, createForm, editForm, batchForm)
		return
	}
	data, err := h.loadTeamShiftsSection(r.Context(), event, plan, activeTab, createForm, editForm, batchForm)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	w.Header().Set("HX-Push-Url", managementTeamTabURL(event.ID, data.ActiveTab))
	h.render.Partial(w, http.StatusOK, "admin_teamplan_shifts", data)
}

// respondWithShifts answers after a successful change to shifts;
// activeTab is the tab that should be active afterwards ("" = default, see
// activeShiftTab). With HTMX come the reloaded section, a toast and
// HX-Push-Url to the tab (so that reloading keeps it); without HTMX a flash and
// redirect to the page with ?tab=…#shifts.
func (h *Handler) respondWithShifts(w http.ResponseWriter, r *http.Request, event EventInfo, plan Plan,
	activeTab, message string) {
	// Load first: the actual tab (e.g. after deleting a
	// shift type) is only fixed with the remaining shift types.
	data, err := h.loadTeamShiftsSection(r.Context(), event, plan, activeTab, h.newShiftTypeCreateForm(event), shiftTypeFormData{}, shiftBatchFormData{})
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	tabURL := managementTeamTabURL(event.ID, data.ActiveTab)
	if !web.IsHTMX(r) {
		web.SetFlash(w, web.KindSuccess, message)
		web.Redirect(w, r, tabURL+"#shifts")
		return
	}
	w.Header().Set("HX-Push-Url", tabURL)
	web.Toast(w, web.KindSuccess, message)
	h.render.Partial(w, http.StatusOK, "admin_teamplan_shifts", data)
}

// createShiftType (POST /management/events/{id}/team/shift-types, fields name,
// capacity, starts_at, duration_hours, count) creates a shift type; from the
// start, count shifts of the duration with capacity people each follow
// directly one after another. Duration and number of people are saved as
// suggestions of the shift type.
// Input errors and duplicate names show the form with errors, shifts
// outside the attendance window come as 409.
func (h *Handler) createShiftType(w http.ResponseWriter, r *http.Request) {
	event, plan, found := h.loadAdminTeamPlan(w, r)
	if !found {
		return
	}
	// 1. Read and check the input, create shifts
	input, form := h.readShiftTypeForm(r)
	form.Errors = input.Validate()
	if len(form.Errors) > 0 {
		h.renderShiftsWithErrors(w, r, event, plan, shiftTabNew, form, shiftTypeFormData{}, shiftBatchFormData{})
		return
	}

	shiftTimes := ConsecutiveShiftTimes(*input.StartsAt, input.Duration(), *input.Count)

	// 2. Save
	typeID, err := h.service.CreateShiftType(r.Context(), event.ID, input, shiftTimes)
	if errors.Is(err, ErrNameTaken) {
		form.Errors["name"] = errShiftTypeNameTaken.Message
		h.renderShiftsWithErrors(w, r, event, plan, shiftTabNew, form, shiftTypeFormData{}, shiftBatchFormData{})
		return
	}
	if err != nil {
		h.render.Fail(w, r, translateTeamplanError(err, "", h.formatShortPeriod))
		return
	}
	h.respondWithShifts(w, r, event, plan, strconv.FormatInt(typeID, 10), messages.TextWith("teamplan.shift_type_created", map[string]any{"Name": input.Name, "Count": len(shiftTimes)}))
}

// readShiftTypeID reads the shift type from the path; every change checks in SQL whether
// it belongs to the event of the address (otherwise 404 – foreign IDs should
// reveal nothing). On errors the response is already written.
func (h *Handler) readShiftTypeID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	typeID, found := web.PathID(r, "typeID")
	if !found {
		h.render.Fail(w, r, errShiftTypeNotFound)
		return 0, false
	}
	return typeID, true
}

// updateShiftType (POST /management/events/{id}/team/shift-types/{typeID}, fields
// name, capacity, apply_to_shifts) changes name and suggested number of people of
// a shift type; with apply_to_shifts all its shifts also get
// this number of people. Input errors and duplicate names appear on the form
// of the shift type; if a shift would lie below its filling, nothing is
// changed and 409 is reported (message names the shift).
func (h *Handler) updateShiftType(w http.ResponseWriter, r *http.Request) {
	event, plan, found := h.loadAdminTeamPlan(w, r)
	if !found {
		return
	}
	typeID, found := h.readShiftTypeID(w, r)
	if !found {
		return
	}
	// 1. Check the input
	input, form := h.readShiftTypeForm(r)
	form.TypeID = typeID
	if form.Errors = input.ValidateNameAndCapacity(); len(form.Errors) > 0 {
		h.renderShiftsWithErrors(w, r, event, plan, strconv.FormatInt(typeID, 10), h.newShiftTypeCreateForm(event), form, shiftBatchFormData{})
		return
	}

	// 2. Save
	err := h.service.UpdateShiftType(r.Context(), event.ID, typeID, input.Name, *input.Capacity, form.ApplyToShifts)
	if errors.Is(err, ErrNameTaken) {
		form.Errors["name"] = errShiftTypeNameTaken.Message
		h.renderShiftsWithErrors(w, r, event, plan, strconv.FormatInt(typeID, 10), h.newShiftTypeCreateForm(event), form, shiftBatchFormData{})
		return
	}
	if err != nil {
		h.render.Fail(w, r, translateTeamplanError(err, "", h.formatShortPeriod))
		return
	}
	h.respondWithShifts(w, r, event, plan, strconv.FormatInt(typeID, 10), messages.TextWith("teamplan.shift_type_saved", input.Name))
}

// deleteShiftType (DELETE /management/events/{id}/team/shift-types/{typeID})
// deletes a shift type including shifts and entries (confirmation prompt in the
// template). The response is the section "Schichten" anew.
func (h *Handler) deleteShiftType(w http.ResponseWriter, r *http.Request) {
	event, plan, found := h.loadAdminTeamPlan(w, r)
	if !found {
		return
	}
	typeID, found := h.readShiftTypeID(w, r)
	if !found {
		return
	}
	if err := h.service.DeleteShiftType(r.Context(), event.ID, typeID); err != nil {
		h.render.Fail(w, r, translateTeamplanError(err, "", h.formatShortPeriod))
		return
	}
	h.respondWithShifts(w, r, event, plan, "", messages.Text("teamplan.shift_type_deleted"))
}

// ---------- Single shifts ----------

// readShiftStart reads the field starts_at (start of a shift); on an empty
// or invalid value the response (422) is already written.
func (h *Handler) readShiftStart(w http.ResponseWriter, r *http.Request) (time.Time, bool) {
	startsAt := web.ParseDateTimeLocal(strings.TrimSpace(r.PostFormValue("starts_at")), h.location)
	if startsAt == nil {
		h.render.Fail(w, r, errShiftStartMissing)
		return time.Time{}, false
	}
	return *startsAt, true
}

// addShifts (POST /management/events/{id}/team/shift-types/{typeID}/shifts,
// fields starts_at, duration_hours, capacity, count) adds count
// shifts of the duration with capacity people each directly one after another from the start – all or
// none. Input errors show the form in the tab with errors; if a
// shift lies outside the attendance window, 409 comes (toast).
func (h *Handler) addShifts(w http.ResponseWriter, r *http.Request) {
	event, plan, found := h.loadAdminTeamPlan(w, r)
	if !found {
		return
	}
	typeID, found := h.readShiftTypeID(w, r)
	if !found {
		return
	}
	// 1. Read and check the input
	input, form := h.readShiftBatchForm(r, typeID)
	if form.Errors = input.Validate(); len(form.Errors) > 0 {
		h.renderShiftsWithErrors(w, r, event, plan, strconv.FormatInt(typeID, 10), h.newShiftTypeCreateForm(event), shiftTypeFormData{}, form)
		return
	}

	// 2. Create and save shifts
	shiftTimes := ConsecutiveShiftTimes(*input.StartsAt, input.Duration(), *input.Count)
	if err := h.service.AddShifts(r.Context(), event.ID, typeID, shiftTimes, *input.Capacity); err != nil {
		h.render.Fail(w, r, translateTeamplanError(err, "", h.formatShortPeriod))
		return
	}
	message := messages.Text("teamplan.shift_added")
	if len(shiftTimes) > 1 {
		message = messages.TextWith("teamplan.shifts_added", len(shiftTimes))
	}
	h.respondWithShifts(w, r, event, plan, strconv.FormatInt(typeID, 10), message)
}

// updateShift (POST /management/events/{id}/team/shifts/{shiftID}, fields
// starts_at, capacity) moves a shift to a new start and
// sets its number of people (expandable "Ändern" in the table row).
// Missing details → 422; 409 if it would then lie outside the window, signed-up people
// do not cover the new period or are in another shift then (the message names person and shift),
// or the number of people is below the filling ("Die Schicht hat schon N Eingetragene.").
func (h *Handler) updateShift(w http.ResponseWriter, r *http.Request) {
	event, plan, found := h.loadAdminTeamPlan(w, r)
	if !found {
		return
	}
	shiftID, shiftTypeTab, found := h.loadShiftID(w, r, event)
	if !found {
		return
	}
	startsAt, found := h.readShiftStart(w, r)
	if !found {
		return
	}
	capacity := web.ParseFormNumber(strings.TrimSpace(r.PostFormValue("capacity")))
	if !IsValidCapacity(capacity) {
		h.render.Fail(w, r, &web.UserError{Message: CapacityErrorMessage()})
		return
	}
	err := h.service.UpdateShift(r.Context(), event.ID, shiftID, startsAt, *capacity)
	// Here it is clear which shift is meant – the message does not name it.
	var capacityError *CapacityError
	if errors.As(err, &capacityError) {
		h.render.Fail(w, r, &web.UserError{Status: http.StatusConflict,
			Message: messages.TextWith("teamplan.shift_occupied", capacityError.Occupancy)})
		return
	}
	if err != nil {
		h.render.Fail(w, r, translateTeamplanError(err, "", h.formatShortPeriod))
		return
	}
	h.respondWithShifts(w, r, event, plan, shiftTypeTab, messages.Text("teamplan.shift_saved"))
}

// deleteShift (DELETE /management/events/{id}/team/shifts/{shiftID}) deletes a
// single shift including entries (confirmation prompt in the template).
func (h *Handler) deleteShift(w http.ResponseWriter, r *http.Request) {
	event, plan, found := h.loadAdminTeamPlan(w, r)
	if !found {
		return
	}
	shiftID, shiftTypeTab, found := h.loadShiftID(w, r, event)
	if !found {
		return
	}
	if err := h.service.DeleteShift(r.Context(), event.ID, shiftID); err != nil {
		h.render.Fail(w, r, translateTeamplanError(err, "", h.formatShortPeriod))
		return
	}
	h.respondWithShifts(w, r, event, plan, shiftTypeTab, messages.Text("teamplan.shift_deleted"))
}
