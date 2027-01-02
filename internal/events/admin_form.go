// Form of an event in the management area: reading and showing it. Checks and saving are in service_form.go.

package events

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"respawn/internal/locations"
	"respawn/internal/messages"
	"respawn/web"
)

// ---------- Form ----------

// formData feeds the form (fragment admin_event_form).
type formData struct {
	IsNew bool
	Event Event  // saved event (empty when IsNew)
	Name  string // name as entered
	// FormVersion is the state the form was loaded with (web.FormatFormVersion); empty when IsNew. After a field
	// error it stays the submitted one, so that saving over somebody else's change is still refused.
	FormVersion string
	Errors      map[string]string

	// Fields for start and end (<input type="datetime-local">) in local time –
	// shown unchanged again on errors
	StartsAtValue string
	EndsAtValue   string
	TimeZoneName  string

	// Registration rules as raw values of the form fields (unchanged on errors)
	MaxParticipantsValue     string
	MinAgeValue              string
	RegistrationOpensAtValue string // empty = registration open immediately
	HasEntryFee              bool   // the choice "Kostet Eintritt" / "Eintritt frei"
	EntryFeeValue            string // entry fee in euros as entered ("25,00"); counts only with HasEntryFee

	// Tournament settings (token budget as raw value, orga permission as checkbox)
	MaxTournamentTokensValue string
	CanOrgaJoinTournaments   bool

	// Choice of location and seating plan: options (only ID + name) and the
	// selected IDs (0 = none). SeatingPlanOptions belong to the selected location.
	LocationOptions       []locations.Location
	SeatingPlanOptions    []locations.SeatingPlan
	SelectedLocationID    int64
	SelectedSeatingPlanID int64

	// Seat selection window as raw values (empty = off resp. until the end of the event)
	SeatReservationOpensAtValue  string
	SeatReservationClosesAtValue string

	// Visibility: the checkbox, the selected role IDs as entered and all roles as checkboxes
	// (ticked from them by loadFormOptions)
	IsRestricted    bool
	SelectedRoleIDs []int64
	RoleOptions     []visibleRoleOption
}

// visibleRoleOption is a role checkbox of the choice who sees a restricted event.
type visibleRoleOption struct {
	VisibleRole
	IsChecked bool
}

// SeatingPlanChoice returns the data for the seating plan choice in the form –
// the same fragment that the route /management/events/seating-plan-options returns.
func (form formData) SeatingPlanChoice() seatingPlanOptionsData {
	return seatingPlanOptionsData{Options: form.SeatingPlanOptions, SelectedID: form.SelectedSeatingPlanID}
}

// seatingPlanOptionsData feeds the options of the seating plan choice (fragment
// admin_event_seating_plan_options): seating plans of a location and the selected one (0 = none).
type seatingPlanOptionsData struct {
	Options    []locations.SeatingPlan
	SelectedID int64
}

// editPageData feeds the page management_event_edit (only the form).
type editPageData struct {
	Form formData
}

// newFormDataFromEvent fills the form with the saved values of an event.
func (h *Handler) newFormDataFromEvent(event Event) formData {
	form := formData{
		Event: event, Name: event.Name, FormVersion: web.FormatFormVersion(event.UpdatedAt),
		StartsAtValue:        web.FormatDateTimeLocal(event.StartsAt, h.location),
		EndsAtValue:          web.FormatDateTimeLocal(event.EndsAt, h.location),
		TimeZoneName:         h.location.String(),
		MaxParticipantsValue: strconv.Itoa(event.MaxParticipants),
		MinAgeValue:          strconv.Itoa(event.MinAge),
		HasEntryFee:          !event.IsFree(),
		EntryFeeValue:        formatEntryFeeValue(event.EntryFeeCents),

		MaxTournamentTokensValue: strconv.Itoa(event.MaxTournamentTokens),
		CanOrgaJoinTournaments:   event.CanOrgaJoinTournaments,
		IsRestricted:             event.IsRestricted,
	}
	if event.LocationID != nil {
		form.SelectedLocationID = *event.LocationID
	}
	if event.SeatingPlanID != nil {
		form.SelectedSeatingPlanID = *event.SeatingPlanID
	}
	if event.RegistrationOpensAt != nil {
		form.RegistrationOpensAtValue = web.FormatDateTimeLocal(*event.RegistrationOpensAt, h.location)
	}
	if event.SeatReservationOpensAt != nil {
		form.SeatReservationOpensAtValue = web.FormatDateTimeLocal(*event.SeatReservationOpensAt, h.location)
	}
	if event.SeatReservationClosesAt != nil {
		form.SeatReservationClosesAtValue = web.FormatDateTimeLocal(*event.SeatReservationClosesAt, h.location)
	}
	return form
}

// Values of the choice whether an event costs an entry fee (form field has_entry_fee).
const (
	entryFeeChoiceCosts = "1"
	entryFeeChoiceFree  = "0"
)

// parseEntryFee reads the choice and the amount into cents: 0 if the event is free, whatever stands in the field of the
// amount. nil (Validate reports it) for an event with an entry fee without an amount above 0, and if nothing was
// chosen – a missing choice must not make an event free.
func parseEntryFee(choice, value string) *int {
	if choice == entryFeeChoiceFree {
		return new(int)
	}
	cents, isValid := web.ParseEuroCents(value)
	if choice != entryFeeChoiceCosts || !isValid || cents == 0 {
		return nil
	}
	return &cents
}

// formatEntryFeeValue writes the saved entry fee back into the form field: without the
// currency sign, with the current decimal separator; empty for a free event.
func formatEntryFeeValue(cents int) string {
	if cents == 0 {
		return ""
	}
	return strconv.Itoa(cents/100) + web.DecimalSeparator() + fmt.Sprintf("%02d", cents%100)
}

// parseFormID reads the ID from a choice field; nil if empty
// ("none"). An invalid value becomes 0 – this ID never exists, so
// the service reports it as unknown.
func parseFormID(value string) *int64 {
	if value == "" {
		return nil
	}
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil || id < 1 {
		id = 0
	}
	return &id
}

// parseRoleIDs reads the ticked role checkboxes, each role once. An invalid value becomes 0 –
// this ID never exists, so the service reports it as unknown.
func parseRoleIDs(values []string) []int64 {
	var roleIDs []int64
	isRead := map[int64]bool{}
	for _, value := range values {
		roleID, err := strconv.ParseInt(value, 10, 64)
		if err != nil || roleID < 1 {
			roleID = 0
		}
		if !isRead[roleID] {
			isRead[roleID] = true
			roleIDs = append(roleIDs, roleID)
		}
	}
	return roleIDs
}

// readEventForm reads the form. It returns the checked values and the
// form with the raw input (to show again on errors).
func (h *Handler) readEventForm(r *http.Request) (Input, formData) {
	form := formData{
		Name:          strings.TrimSpace(r.PostFormValue("name")),
		StartsAtValue: strings.TrimSpace(r.PostFormValue("starts_at")),
		EndsAtValue:   strings.TrimSpace(r.PostFormValue("ends_at")),
		TimeZoneName:  h.location.String(),

		MaxParticipantsValue:     strings.TrimSpace(r.PostFormValue("max_participants")),
		MinAgeValue:              strings.TrimSpace(r.PostFormValue("min_age")),
		RegistrationOpensAtValue: strings.TrimSpace(r.PostFormValue("registration_opens_at")),
		// Without a choice the form comes back with "Kostet Eintritt", as a new one starts
		HasEntryFee:   r.PostFormValue("has_entry_fee") != entryFeeChoiceFree,
		EntryFeeValue: strings.TrimSpace(r.PostFormValue("entry_fee")),

		MaxTournamentTokensValue: strings.TrimSpace(r.PostFormValue("max_tournament_tokens")),
		// Checkbox: if the field is missing, it is not checked
		CanOrgaJoinTournaments: r.PostFormValue("can_orga_join_tournaments") != "",

		SeatReservationOpensAtValue:  strings.TrimSpace(r.PostFormValue("seat_reservation_opens_at")),
		SeatReservationClosesAtValue: strings.TrimSpace(r.PostFormValue("seat_reservation_closes_at")),

		IsRestricted: r.PostFormValue("is_restricted") != "",
		// r.PostForm is filled by the PostFormValue calls above
		SelectedRoleIDs: parseRoleIDs(r.PostForm["visible_role_ids"]),
	}
	input := Input{
		Name:            form.Name,
		StartsAt:        web.ParseDateTimeLocal(form.StartsAtValue, h.location),
		EndsAt:          web.ParseDateTimeLocal(form.EndsAtValue, h.location),
		MaxParticipants: web.ParseFormNumber(form.MaxParticipantsValue),
		MinAge:          web.ParseFormNumber(form.MinAgeValue),
		LocationID:      parseFormID(strings.TrimSpace(r.PostFormValue("location_id"))),
		SeatingPlanID:   parseFormID(strings.TrimSpace(r.PostFormValue("seating_plan_id"))),

		MaxTournamentTokens:    web.ParseFormNumber(form.MaxTournamentTokensValue),
		CanOrgaJoinTournaments: form.CanOrgaJoinTournaments,
		EntryFeeCents:          parseEntryFee(r.PostFormValue("has_entry_fee"), form.EntryFeeValue),
		IsRestricted:           form.IsRestricted,
		VisibleRoleIDs:         form.SelectedRoleIDs,
	}
	if input.LocationID != nil {
		form.SelectedLocationID = *input.LocationID
	}
	if input.SeatingPlanID != nil {
		form.SelectedSeatingPlanID = *input.SeatingPlanID
	}
	// Registration start is optional: empty = open immediately, if filled in it must be valid
	if form.RegistrationOpensAtValue != "" {
		input.RegistrationOpensAt = web.ParseDateTimeLocal(form.RegistrationOpensAtValue, h.location)
		input.HasInvalidRegistrationOpensAt = input.RegistrationOpensAt == nil
	}
	// Seat selection window, both optional in the same way: empty = off resp. until the end
	if form.SeatReservationOpensAtValue != "" {
		input.SeatReservationOpensAt = web.ParseDateTimeLocal(form.SeatReservationOpensAtValue, h.location)
		input.HasInvalidSeatReservationOpensAt = input.SeatReservationOpensAt == nil
	}
	if form.SeatReservationClosesAtValue != "" {
		input.SeatReservationClosesAt = web.ParseDateTimeLocal(form.SeatReservationClosesAtValue, h.location)
		input.HasInvalidSeatReservationClosesAt = input.SeatReservationClosesAt == nil
	}
	return input, form
}

// loadFormOptions fills the choices of the form: all locations, the seating plans of the selected location, and
// the roles, ticked as in form.SelectedRoleIDs.
func (h *Handler) loadFormOptions(ctx context.Context, form *formData) error {
	options, err := h.service.LoadFormOptions(ctx, form.SelectedLocationID)
	if err != nil {
		return err
	}
	form.LocationOptions, form.SeatingPlanOptions = options.Locations, options.SeatingPlans
	form.RoleOptions = make([]visibleRoleOption, len(options.Roles))
	for i, role := range options.Roles {
		form.RoleOptions[i] = visibleRoleOption{VisibleRole: role, IsChecked: slices.Contains(form.SelectedRoleIDs, role.ID)}
	}
	return nil
}

// showForm renders the page with the form, its choices filled.
func (h *Handler) showForm(w http.ResponseWriter, r *http.Request, status int, form formData) {
	title := messages.Text("events.new_title")
	if !form.IsNew {
		title = form.Event.Name
	}
	h.render.ManagementPage(w, r, status, "management_event_edit", title, "events", editPageData{Form: form})
}

// answerFormError answers a refused save: field errors show the form again (HTMX the fragment with 200,
// otherwise the page with 422), everything else is a message (goneError).
func (h *Handler) answerFormError(w http.ResponseWriter, r *http.Request, form formData, err error) {
	var fieldErrors web.FieldErrors
	if !errors.As(err, &fieldErrors) {
		h.render.Fail(w, r, goneError(err))
		return
	}
	form.Errors = fieldErrors
	if err := h.loadFormOptions(r.Context(), &form); err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.InvalidForm(w, r, "admin_event_form", form, func(status int) { h.showForm(w, r, status, form) })
}

// showNewForm (GET /management/events/new) shows the empty form; the
// minimum age is prefilled with 18 and the token budget with 10 (default of the
// column), the participant count deliberately stays empty. It starts with "Kostet Eintritt"
// without an amount, so no event becomes free by accident.
func (h *Handler) showNewForm(w http.ResponseWriter, r *http.Request) {
	form := formData{IsNew: true, TimeZoneName: h.location.String(), MinAgeValue: "18", HasEntryFee: true, MaxTournamentTokensValue: "10"}
	if err := h.loadFormOptions(r.Context(), &form); err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.showForm(w, r, http.StatusOK, form)
}

// createEvent (POST /management/events) creates an event and opens its page. Errors show the form again.
func (h *Handler) createEvent(w http.ResponseWriter, r *http.Request) {
	input, form := h.readEventForm(r)
	form.IsNew = true
	event, err := h.service.Create(r.Context(), input)
	if err != nil {
		h.answerFormError(w, r, form, err)
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.TextWith("events.created", event.Name))
	web.Redirect(w, r, managementEventURL(event.ID))
}

// showEditForm (GET /management/events/{id}/edit) shows the form for name,
// period, registration rules, location and seating plan.
func (h *Handler) showEditForm(w http.ResponseWriter, r *http.Request) {
	event, found := h.loadAdminEvent(w, r)
	if !found {
		return
	}
	form := h.newFormDataFromEvent(event)
	visibleRoles, err := h.service.ListVisibleRoles(r.Context(), event.ID)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	for _, role := range visibleRoles {
		form.SelectedRoleIDs = append(form.SelectedRoleIDs, role.ID)
	}
	if err := h.loadFormOptions(r.Context(), &form); err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.showForm(w, r, http.StatusOK, form)
}

// showSeatingPlanOptions (GET /management/events/seating-plan-options?location_id=…)
// returns the options of the seating plan choice for a location (fragment
// admin_event_seating_plan_options, only <option> elements). The form calls
// this via HTMX as soon as the location changes. Without or with an unknown
// location only "– keiner –" remains.
func (h *Handler) showSeatingPlanOptions(w http.ResponseWriter, r *http.Request) {
	var data seatingPlanOptionsData
	locationID, err := strconv.ParseInt(r.URL.Query().Get("location_id"), 10, 64)
	if err == nil {
		data.Options, err = h.service.ListSeatingPlanOptions(r.Context(), locationID)
		if err != nil {
			h.render.Fail(w, r, err)
			return
		}
	}
	h.render.Partial(w, http.StatusOK, "admin_event_seating_plan_options", data)
}

// updateEvent (POST /management/events/{id}) saves changes (Service.Update) and redirects back
// to the page of the event (flash; with HTMX via HX-Redirect). Errors show the
// form again; 409 if somebody else has saved the event since the form was loaded, 404 if it is gone.
// The flash also says what the change took away (updateNotes).
func (h *Handler) updateEvent(w http.ResponseWriter, r *http.Request) {
	event, found := h.loadAdminEvent(w, r)
	if !found {
		return
	}
	input, form := h.readEventForm(r)
	loadedUpdatedAt := web.ReadFormVersion(r)
	form.Event, form.FormVersion = event, web.FormatFormVersion(loadedUpdatedAt)
	result, err := h.service.Update(r.Context(), event.ID, loadedUpdatedAt, input)
	if err != nil {
		h.answerFormError(w, r, form, err)
		return
	}
	kind := web.KindSuccess
	if result.IsOverbookedNow {
		kind = web.KindInfo
	}
	web.SetFlash(w, kind, messages.Text("common.changes_saved")+updateNotes(result))
	web.Redirect(w, r, managementEventURL(event.ID))
}

// updateNotes says what saving an event took away and whether it is overbooked now; "" = nothing to add.
func updateNotes(result UpdateResult) string {
	notes := ""
	if result.ReleasedSeatCount > 0 || result.RemovedEntryCount > 0 {
		notes += " " + messages.TextWith("events.ineligible_removed_note",
			map[string]int{"Seats": result.ReleasedSeatCount, "Entries": result.RemovedEntryCount})
	}
	if result.IsOverbookedNow {
		notes += " " + messages.TextWith("events.overbooked_note", result.Event)
	}
	return notes
}
