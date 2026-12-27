// The service: everything the pages and other packages do with locations and their seating plans. The
// events choose a location and one of its plans here. Every change is one transaction of the store, so
// the service holds the rules for the input and turns a taken name into a field error.

package locations

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/messages"
	"respawn/web"
)

// Service reads and changes locations and seating plans.
type Service struct {
	store *Store
}

// NewService creates the service on the shared connection pool.
func NewService(db *pgxpool.Pool) *Service {
	return &Service{store: NewStore(db)}
}

// ---------- Locations ----------

// ListLocations returns all locations alphabetically with the number of seating plans and events.
func (s *Service) ListLocations(ctx context.Context) ([]Location, error) {
	return s.store.ListLocations(ctx)
}

// ListLocationOptions returns all locations alphabetically, only ID and name, for the event form.
func (s *Service) ListLocationOptions(ctx context.Context) ([]Location, error) {
	return s.store.ListLocationOptions(ctx)
}

// GetLocation returns a location; ErrNotFound if it does not exist.
func (s *Service) GetLocation(ctx context.Context, locationID int64) (Location, error) {
	return s.store.GetLocation(ctx, locationID)
}

// ListEventsAtLocation returns the events that refer to a location, latest start first.
func (s *Service) ListEventsAtLocation(ctx context.Context, locationID int64) ([]EventReference, error) {
	return s.store.ListEventsAtLocation(ctx, locationID)
}

// CreateLocation creates a location. input is normalized (LocationInput.Normalize); what is invalid comes
// back as web.FieldErrors, also a name that is taken.
func (s *Service) CreateLocation(ctx context.Context, input LocationInput) (Location, error) {
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		return Location{}, web.FieldErrors(fieldErrors)
	}
	location, err := s.store.CreateLocation(ctx, input)
	return location, nameFieldError(err, messages.Text("locations.name_taken"))
}

// UpdateLocation saves the details of a location. loadedUpdatedAt is the state the form was opened with:
// ErrChanged if the location was saved since. Invalid input as in CreateLocation, ErrNotFound if the
// location does not exist (anymore).
func (s *Service) UpdateLocation(ctx context.Context, locationID int64, loadedUpdatedAt time.Time, input LocationInput) (Location, error) {
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		return Location{}, web.FieldErrors(fieldErrors)
	}
	location, err := s.store.UpdateLocation(ctx, locationID, loadedUpdatedAt, input)
	return location, nameFieldError(err, messages.Text("locations.name_taken"))
}

// DeleteLocation deletes a location with its seating plans; ErrInUse if an event refers to it, ErrNotFound if
// it does not exist (anymore).
func (s *Service) DeleteLocation(ctx context.Context, locationID int64) error {
	return s.store.DeleteLocation(ctx, locationID)
}

// ---------- Seating plans ----------

// ListSeatingPlans returns the seating plans of a location alphabetically, without their fields.
func (s *Service) ListSeatingPlans(ctx context.Context, locationID int64) ([]SeatingPlan, error) {
	return s.store.ListSeatingPlans(ctx, locationID)
}

// ListSeatingPlanOptions returns the seating plans of a location alphabetically, only ID and name, for the
// event form.
func (s *Service) ListSeatingPlanOptions(ctx context.Context, locationID int64) ([]SeatingPlan, error) {
	return s.store.ListSeatingPlanOptions(ctx, locationID)
}

// GetSeatingPlan returns a seating plan of the location with all its cells; ErrSeatingPlanNotFound also for
// a plan of another location.
func (s *Service) GetSeatingPlan(ctx context.Context, locationID, planID int64) (SeatingPlan, error) {
	return s.store.GetSeatingPlan(ctx, locationID, planID)
}

// CreateSeatingPlan creates an empty seating plan for the location. What is invalid comes back as
// web.FieldErrors, also a name another plan of the location has; ErrNotFound if the location is gone.
func (s *Service) CreateSeatingPlan(ctx context.Context, locationID int64, input SeatingPlanInput) (SeatingPlan, error) {
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		return SeatingPlan{}, web.FieldErrors(fieldErrors)
	}
	plan, err := s.store.CreateSeatingPlan(ctx, locationID, input)
	return plan, nameFieldError(err, messages.Text("locations.seating_plan_name_taken"))
}

// UpdateSeatingPlan saves what the editor sent; content is checked already, because the check of the fields
// needs the size (SeatingPlanInput.Validate, ParseSeatGroups, ParseCells). loadedUpdatedAt is the state the
// editor was opened with: if the plan was saved since, ErrSeatingPlanChanged. Returns the new version and the
// held seats the save newly blocked. For the other errors see Store.UpdateSeatingPlan.
func (s *Service) UpdateSeatingPlan(ctx context.Context, locationID, planID int64, loadedUpdatedAt time.Time,
	content SeatingPlanContent) (SavedSeatingPlan, error) {
	return s.store.UpdateSeatingPlan(ctx, locationID, planID, loadedUpdatedAt, content)
}

// DeleteSeatingPlan deletes a seating plan of the location; ErrInUse if an event uses it,
// ErrSeatingPlanNotFound if the location has no such plan (anymore).
func (s *Service) DeleteSeatingPlan(ctx context.Context, locationID, planID int64) error {
	return s.store.DeleteSeatingPlan(ctx, locationID, planID)
}

// nameFieldError turns a taken name, which only shows up when saving, into the field error message; every
// other error, also nil, stays as it is.
func nameFieldError(err error, message string) error {
	if errors.Is(err, ErrNameTaken) {
		return web.FieldErrors{"name": message}
	}
	return err
}
