// Creating and editing an event: the choices of the form, the checks that need the database, and saving.

package events

import (
	"context"
	"errors"
	"slices"
	"time"

	"respawn/internal/auth"
	"respawn/internal/detach"
	"respawn/internal/locations"
	"respawn/internal/messages"
	"respawn/web"
)

// ---------- Choices of the form ----------

// FormOptions are the choices of the event form.
type FormOptions struct {
	Locations    []locations.Location    // all, only ID and name
	SeatingPlans []locations.SeatingPlan // those of the selected location, only ID and name
	Roles        []VisibleRole           // all roles an event can be restricted to
}

// LoadFormOptions loads the choices of the form; locationID is the selected location (0 = none).
func (s *Service) LoadFormOptions(ctx context.Context, locationID int64) (FormOptions, error) {
	var options FormOptions
	var err error
	if options.Locations, err = s.locations.ListLocationOptions(ctx); err != nil {
		return FormOptions{}, err
	}
	if locationID != 0 {
		if options.SeatingPlans, err = s.ListSeatingPlanOptions(ctx, locationID); err != nil {
			return FormOptions{}, err
		}
	}
	roles, err := s.accounts.ListRoles(ctx)
	if err != nil {
		return FormOptions{}, err
	}
	options.Roles = make([]VisibleRole, len(roles))
	for i, role := range roles {
		options.Roles[i] = VisibleRole{ID: role.ID, Name: role.Name, Color: role.Color}
	}
	return options, nil
}

// ListSeatingPlanOptions returns the seating plans of a location for the choice in the form; empty for an
// unknown location.
func (s *Service) ListSeatingPlanOptions(ctx context.Context, locationID int64) ([]locations.SeatingPlan, error) {
	return s.locations.ListSeatingPlanOptions(ctx, locationID)
}

// ---------- Saving ----------

// Create creates an event. Invalid input comes back as web.FieldErrors.
func (s *Service) Create(ctx context.Context, input Input) (Event, error) {
	if err := s.validate(ctx, input); err != nil {
		return Event{}, err
	}
	event, err := s.store.Create(ctx, input)
	return event, locationFieldError(err)
}

// UpdateResult is a saved event and what the change took away.
type UpdateResult struct {
	Event Event
	// ReleasedSeatCount and RemovedEntryCount are the seats and the entries in tournaments in the registration phase
	// that went, because their people may not have them any more (attendance.Rules). The entries of everybody in a
	// dissolved team count.
	ReleasedSeatCount int
	RemovedEntryCount int
	// IsOverbookedNow: this save left a free event with more people registered than it has places, because it became
	// free or because its limit was lowered. Nobody loses anything.
	IsOverbookedNow bool
}

// Update saves the changes of an event. Invalid input comes back as web.FieldErrors – also a changed seating plan
// while seats are reserved or blocked –, ErrNotFound if the event does not exist (anymore). loadedUpdatedAt is the
// state the form was opened with: ErrChanged if the event was saved since.
//
// Every save of an event that is not over takes away what people may not have any more: after the event started to
// cost an entry fee the seats and tournament entries of those who are only registered, after switching off "Orga darf
// an Turnieren teilnehmen" the entries of the orga (only tournaments in the registration phase, tokens refunded).
// Usually that is nothing. It does not ask what changed: if removing the entries fails, the next save catches up. The
// result is filled as far as it got then, although err is set.
func (s *Service) Update(ctx context.Context, eventID int64, loadedUpdatedAt time.Time, input Input) (UpdateResult, error) {
	// 1. Check the input
	if err := s.validate(ctx, input); err != nil {
		return UpdateResult{}, err
	}
	// The state before the change; exact, because the save only succeeds if nobody else saved since then
	previousEvent, err := s.store.Get(ctx, eventID, 0)
	if err != nil {
		return UpdateResult{}, err
	}

	// 2. Save
	event, releasedSeats, err := s.store.Update(ctx, eventID, loadedUpdatedAt, input)
	if err != nil {
		return UpdateResult{}, locationFieldError(err)
	}
	result := UpdateResult{Event: event, ReleasedSeatCount: len(releasedSeats),
		IsOverbookedNow: event.IsFree() && event.IsOverbooked() &&
			(!previousEvent.IsFree() || event.MaxParticipants < previousEvent.MaxParticipants)}

	// 3. Tell who lost their seat – right after the save, so a failure below does not swallow it
	s.seats.ReportReleased(ctx, eventID, releasedSeats, messages.Text("events.seat_released_reason"))

	// 4. Tournaments. Only after saving, because their store reads the event from the database; and even if the
	//    request ends meanwhile
	if event.HasEnded() {
		return result, nil
	}
	cleanUpContext, cancel := detach.FromRequest(ctx, tournamentCleanUpTimeout)
	defer cancel()
	result.RemovedEntryCount, err = s.tournaments.RemoveIneligible(cleanUpContext, eventID)
	return result, err
}

// validate checks the input with everything that needs the database; web.FieldErrors lists all refused fields.
func (s *Service) validate(ctx context.Context, input Input) error {
	fieldErrors := input.Validate()
	if err := s.validateLocationChoice(ctx, input, fieldErrors); err != nil {
		return err
	}
	if err := s.validateVisibleRoles(ctx, input, fieldErrors); err != nil {
		return err
	}
	if len(fieldErrors) > 0 {
		return web.FieldErrors(fieldErrors)
	}
	return nil
}

// validateLocationChoice checks with the database whether the selected location
// exists and the seating plan belongs to it, and adds errors to fieldErrors.
// The rule "seating plan only with location" is already checked by Input.Validate.
func (s *Service) validateLocationChoice(ctx context.Context, input Input, fieldErrors map[string]string) error {
	if input.LocationID == nil {
		return nil
	}
	// 1. The location must exist
	_, err := s.locations.GetLocation(ctx, *input.LocationID)
	if errors.Is(err, locations.ErrNotFound) {
		fieldErrors["location_id"] = messages.Text("common.location_not_found")
		return nil
	}
	if err != nil {
		return err
	}
	// 2. The seating plan must belong to it (GetSeatingPlan only searches under the location)
	if input.SeatingPlanID == nil {
		return nil
	}
	_, err = s.locations.GetSeatingPlan(ctx, *input.LocationID, *input.SeatingPlanID)
	if errors.Is(err, locations.ErrSeatingPlanNotFound) {
		fieldErrors["seating_plan_id"] = messages.Text("events.seating_plan_wrong_location")
		return nil
	}
	return err
}

// validateVisibleRoles checks with the database that every selected role exists and adds an
// error to fieldErrors otherwise. Without restriction the roles are not saved, so nothing is
// checked.
func (s *Service) validateVisibleRoles(ctx context.Context, input Input, fieldErrors map[string]string) error {
	if !input.IsRestricted || len(input.VisibleRoleIDs) == 0 || fieldErrors["visible_role_ids"] != "" {
		return nil
	}
	roles, err := s.accounts.ListRoles(ctx)
	if err != nil {
		return err
	}
	for _, roleID := range input.VisibleRoleIDs {
		if !slices.ContainsFunc(roles, func(role auth.Role) bool { return role.ID == roleID }) {
			fieldErrors["visible_role_ids"] = messages.Text("events.visible_role_not_found")
			return nil
		}
	}
	return nil
}

// locationFieldError turns the refusal of a location or seating plan at the save into web.FieldErrors at its field
// of the form; other errors, also nil, pass. The messages are those of the check before the save
// (validateLocationChoice).
func locationFieldError(err error) error {
	switch {
	case errors.Is(err, ErrLocationNotFound):
		return web.FieldErrors{"location_id": messages.Text("common.location_not_found")}
	case errors.Is(err, ErrSeatingPlanNotFound):
		return web.FieldErrors{"seating_plan_id": messages.Text("events.seating_plan_wrong_location")}
	case errors.Is(err, ErrSeatsReserved):
		return web.FieldErrors{"seating_plan_id": messages.Text("events.seating_plan_has_reserved_seats")}
	}
	return err
}
