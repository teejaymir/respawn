// HTTP: seating plans of a location in the management area – create (on the page of the
// location), open the editor, save and delete. The drawing itself happens in the
// browser (web/static/js/seating-editor.js); the server checks on saving
// everything the editor sends (ParseSeatGroups, ParseCells).

package locations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"respawn/internal/messages"
	"respawn/web"
)

// Messages of the seating plan management.
var (
	errSeatingPlanNotFound = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("locations.seating_plan_not_found")}
	errSeatingPlanInUse    = &web.UserError{Status: http.StatusConflict,
		Message: messages.Text("locations.seating_plan_in_use")}
	errSeatingPlanNameTaken = &web.UserError{Message: messages.Text("locations.seating_plan_name_taken")}
	errSeatingPlanChanged   = &web.UserError{Status: http.StatusConflict, Message: messages.Text("locations.seating_plan_changed")}
)

// Prefilled size in the form "Sitzplan anlegen" (fields).
const (
	defaultSeatingPlanWidth  = 40
	defaultSeatingPlanHeight = 30
)

// ---------- Creating ----------

// seatingPlanFormData feeds the form "Sitzplan anlegen" (fragment
// admin_seating_plan_form) on the page of the location. Width and height stay
// text, so that an invalid input is shown unchanged again on errors.
type seatingPlanFormData struct {
	LocationID  int64
	Name        string
	WidthValue  string
	HeightValue string
	Errors      map[string]string
	Limits      seatingPlanLimits // min, max and maxlength of the inputs
}

// newSeatingPlanFormData returns the empty form with the prefilled size.
func newSeatingPlanFormData(locationID int64) seatingPlanFormData {
	return seatingPlanFormData{
		LocationID:  locationID,
		WidthValue:  strconv.Itoa(defaultSeatingPlanWidth),
		HeightValue: strconv.Itoa(defaultSeatingPlanHeight),
		Limits:      planLimits,
	}
}

// readSeatingPlanInput reads the fields name, width and height. Width and
// height are nil if they are missing or not a whole number (Validate reports
// that then). The raw values for the form are returned as well.
func readSeatingPlanInput(r *http.Request) (SeatingPlanInput, seatingPlanFormData) {
	form := seatingPlanFormData{
		Name:        strings.TrimSpace(r.PostFormValue("name")),
		WidthValue:  strings.TrimSpace(r.PostFormValue("width")),
		HeightValue: strings.TrimSpace(r.PostFormValue("height")),
		Limits:      planLimits,
	}
	input := SeatingPlanInput{
		Name:   form.Name,
		Width:  parseGridSize(form.WidthValue),
		Height: parseGridSize(form.HeightValue),
	}
	return input, form
}

// parseGridSize reads a grid size; nil if empty or invalid.
func parseGridSize(value string) *int {
	size, err := strconv.Atoi(value)
	if err != nil {
		return nil
	}
	return &size
}

// createSeatingPlan (POST /management/locations/{id}/seating-plans, fields name,
// width, height) creates an empty seating plan and opens the editor directly
// (with HTMX via HX-Redirect). Errors show the form again: with HTMX only
// the fragment with status 200 (HTMX does not swap 4xx), otherwise the whole page
// of the location with 422.
func (h *Handler) createSeatingPlan(w http.ResponseWriter, r *http.Request) {
	location, found := h.loadLocation(w, r)
	if !found {
		return
	}
	input, form := readSeatingPlanInput(r)
	plan, err := h.service.CreateSeatingPlan(r.Context(), location.ID, input)
	var fieldErrors web.FieldErrors
	if errors.As(err, &fieldErrors) {
		form.LocationID, form.Errors = location.ID, fieldErrors
		h.render.InvalidForm(w, r, "admin_seating_plan_form", form, func(status int) { h.renderLocationPage(w, r, status, location, form) })
		return
	}
	if err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errLocationNotFound))
		return
	}
	// Straight into the editor – a new plan is still empty
	web.SetFlash(w, web.KindSuccess, messages.TextWith("locations.seating_plan_created", plan.Name))
	web.Redirect(w, r, managementSeatingPlanURL(location.ID, plan.ID))
}

// ---------- Editor ----------

// seatingPlanEditorData feeds the editor page (management_seating_plan_editor).
// PlanJSON is in the data attribute data-plan and is read by seating-editor.js –
// not in a <script>, because html/template would escape it there as
// JavaScript.
type seatingPlanEditorData struct {
	Location    Location
	Plan        SeatingPlan
	TileTypes   []TileType
	Limits      seatingPlanLimits // min, max and maxlength of the inputs in the bar
	PlanJSON    string            // {"width":…,"height":…,"cells":[…],"groups":[…],"version":…,"limits":{…}}
	SaveURL     string
	LocationURL string
	CanDelete   bool
}

// editorPlan is the plan as the editor receives it as JSON.
type editorPlan struct {
	Width  int         `json:"width"`
	Height int         `json:"height"`
	Cells  []Cell      `json:"cells"`
	Groups []SeatGroup `json:"groups"` // seat groups in the order of the editor
	// Version is updated_at of the loaded plan (see web.FormatFormVersion); the
	// editor sends it back when saving and takes the new one from the response.
	Version string `json:"version"`
	// Limits are checked by the editor before saving (grid size, groups, seat
	// numbers) and fill the placeholders of its messages.
	Limits seatingPlanLimits `json:"limits"`
}

// seatingPlanVersionHeader carries the new version after a successful save, so
// that the editor can save again without reloading.
const seatingPlanVersionHeader = "X-Seating-Plan-Version"

// loadSeatingPlan loads the seating plan from the path ({planID}) – only if it belongs to the
// location. On errors the response is already written.
func (h *Handler) loadSeatingPlan(w http.ResponseWriter, r *http.Request, locationID int64) (SeatingPlan, bool) {
	return web.LoadByPathID(h.render, w, r, "planID", errSeatingPlanNotFound, func(ctx context.Context, planID int64) (SeatingPlan, error) {
		return h.service.GetSeatingPlan(ctx, locationID, planID)
	})
}

// showSeatingPlanEditor (GET /management/locations/{id}/seating-plans/{planID})
// shows the editor of a seating plan. Unknown location or a plan of another
// location → 404.
func (h *Handler) showSeatingPlanEditor(w http.ResponseWriter, r *http.Request) {
	location, found := h.loadLocation(w, r)
	if !found {
		return
	}
	plan, found := h.loadSeatingPlan(w, r, location.ID)
	if !found {
		return
	}
	// Cells and SeatGroups are never nil: the columns are NOT NULL DEFAULT '[]',
	// and "[]" is read as an empty list – so the editor always gets lists.
	planJSON, err := json.Marshal(editorPlan{Width: plan.Width, Height: plan.Height, Cells: plan.Cells, Groups: plan.SeatGroups,
		Version: web.FormatFormVersion(plan.UpdatedAt), Limits: planLimits})
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.ManagementPage(w, r, http.StatusOK, "management_seating_plan_editor", messages.TextWith("locations.seating_plan_editor_title", map[string]any{"Plan": plan.Name, "Location": location.Name}), "locations", seatingPlanEditorData{
		Location:    location,
		Plan:        plan,
		TileTypes:   TileTypes,
		Limits:      planLimits,
		PlanJSON:    string(planJSON),
		SaveURL:     managementSeatingPlanURL(location.ID, plan.ID),
		LocationURL: managementLocationURL(location.ID),
		CanDelete:   plan.CanDelete(),
	})
}

// ---------- Saving ----------

// saveSeatingPlan (POST /management/locations/{id}/seating-plans/{planID}, fields
// name, width, height, version as well as cells and groups as JSON) saves the plan from
// the editor. If groups is missing, the plan has no groups. version is the
// version of the plan the editor loaded (or last saved); if the plan has been
// saved since then, nothing is saved and 409 asks to reload (instead of silently
// overwriting the other changes). A seat that a running or upcoming event has reserved or
// blocked must stay with its group and number – otherwise 409 names the event and the seats.
// A seat the save newly blocks that a person already holds stays theirs; the success message
// names those seats. On success the header X-Seating-Plan-Version carries the new version.
// The editor sends via fetch with "HX-Request: true" – therefore render.Fail
// answers with plain text, which the editor shows as a toast. Success: 200 with
// messages.Text("locations.seating_plan_saved") (also plain text), or the variant that names
// the held blocked seats.
func (h *Handler) saveSeatingPlan(w http.ResponseWriter, r *http.Request) {
	locationID, found := web.PathID(r, "id")
	if !found {
		h.render.Fail(w, r, errLocationNotFound)
		return
	}
	planID, found := web.PathID(r, "planID")
	if !found {
		h.render.Fail(w, r, errSeatingPlanNotFound)
		return
	}

	// 1. Check name and size; the editor only shows one message, so the first one
	input, _ := readSeatingPlanInput(r)
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		h.render.Fail(w, r, firstSeatingPlanError(fieldErrors))
		return
	}

	// 2. Check groups – before the fields, because the seats refer to them
	seatGroups, err := ParseSeatGroups(r.PostFormValue("groups"))
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}

	// 3. Check fields against the new size – fields outside are an error,
	//    the editor removes them itself (after asking) before it saves
	cells, err := ParseCells(r.PostFormValue("cells"), *input.Width, *input.Height, seatGroups)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}

	// 4. Save; an unreadable version matches no plan, the store then answers ErrSeatingPlanChanged
	loadedUpdatedAt := web.ParseFormVersion(r.PostFormValue("version"))
	saved, err := h.service.UpdateSeatingPlan(r.Context(), locationID, planID, loadedUpdatedAt,
		SeatingPlanContent{Name: input.Name, Width: *input.Width, Height: *input.Height, Cells: cells, SeatGroups: seatGroups})
	if err != nil {
		h.render.Fail(w, r, translateSavingError(err))
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set(seatingPlanVersionHeader, web.FormatFormVersion(saved.UpdatedAt))
	w.WriteHeader(http.StatusOK)
	savedMessage := messages.Text("locations.seating_plan_saved")
	if len(saved.HeldBlockedSeats) > 0 {
		savedMessage = messages.TextWith("locations.seating_plan_saved_with_held_blocks", map[string][]string{"SeatLabels": saved.HeldBlockedSeats})
	}
	_, _ = fmt.Fprint(w, savedMessage)
}

// translateSavingError turns the errors of UpdateSeatingPlan into messages for the editor; every other error
// stays as it is. An outdated plan has its own message instead of that of the forms (web.TranslateStoreError).
func translateSavingError(err error) error {
	var removedSeats *ReservedSeatsRemovedError
	switch {
	case errors.As(err, &removedSeats):
		return &web.UserError{Status: http.StatusConflict, Message: messages.TextWith("locations.reserved_seats_removed", removedSeats)}
	case errors.Is(err, ErrNameTaken):
		return errSeatingPlanNameTaken
	case errors.Is(err, ErrSeatingPlanChanged):
		return errSeatingPlanChanged
	}
	return web.TranslateStoreError(err, errSeatingPlanNotFound)
}

// firstSeatingPlanError turns the field errors of SeatingPlanInput.Validate
// into one message – in the order of the bar in the editor (name, width, height).
func firstSeatingPlanError(fieldErrors map[string]string) error {
	for _, field := range []string{"name", "width", "height"} {
		if message, hasError := fieldErrors[field]; hasError {
			return &web.UserError{Message: message}
		}
	}
	return &web.UserError{Message: messages.Text("locations.invalid_input")}
}

// ---------- Deletion ----------

// deleteSeatingPlan (DELETE /management/locations/{id}/seating-plans/{planID})
// deletes a seating plan – not if an event uses it (409). From the
// editor (?from=editor) it goes back to the location with a flash; in the list on
// the page of the location only the row disappears (empty response, toast).
func (h *Handler) deleteSeatingPlan(w http.ResponseWriter, r *http.Request) {
	location, found := h.loadLocation(w, r)
	if !found {
		return
	}
	plan, found := h.loadSeatingPlan(w, r, location.ID)
	if !found {
		return
	}
	err := h.service.DeleteSeatingPlan(r.Context(), location.ID, plan.ID)
	if errors.Is(err, ErrInUse) {
		err = errSeatingPlanInUse
	}
	// Already deleted (e.g. second tab): the goal is reached, so no error
	if err != nil && !errors.Is(err, ErrSeatingPlanNotFound) {
		h.render.Fail(w, r, err)
		return
	}
	message := messages.TextWith("locations.seating_plan_deleted", plan.Name)
	if r.URL.Query().Get("from") == "editor" {
		web.SetFlash(w, web.KindSuccess, message)
		web.Redirect(w, r, managementLocationURL(location.ID))
		return
	}
	web.Toast(w, web.KindSuccess, message)
	w.WriteHeader(http.StatusOK)
}

// managementSeatingPlanURL is the address of the editor of a seating plan (also
// the address for saving and deleting).
func managementSeatingPlanURL(locationID, planID int64) string {
	return fmt.Sprintf("/management/locations/%d/seating-plans/%d", locationID, planID)
}
