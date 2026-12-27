// The service: everything the pages and other packages do with the team planning of an event – the
// attendance window, who is there when, and the shifts. The rules that affect several rows are checked by
// the store behind its locks; here is what differs by who acts: members sign themselves up and off only
// before a shift starts, the orga also afterwards.

package teamplan

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/auth"
)

// Service reads and changes the team planning for the pages, the event page and "Meine LAN".
type Service struct {
	store    *Store
	accounts *auth.Store // the account the orga signs up or off (nickname for the messages)
}

// NewService creates the service on the shared connection pool; accounts provides the people the orga signs
// up for shifts.
func NewService(db *pgxpool.Pool, accounts *auth.Store) *Service {
	return &Service{store: NewStore(db), accounts: accounts}
}

// ---------- Event and planning ----------

// GetEventInfo returns name and period of an event; ErrEventNotFound.
func (s *Service) GetEventInfo(ctx context.Context, eventID int64) (EventInfo, error) {
	return s.store.GetEventInfo(ctx, eventID)
}

// GetPlan returns the team planning of an event; ErrPlanNotFound if it has none.
func (s *Service) GetPlan(ctx context.Context, eventID int64) (Plan, error) {
	return s.store.GetPlan(ctx, eventID)
}

// SavePlan creates the team planning of an event or changes window and block length (check the input
// beforehand with Validate). For the errors see Store.SavePlan.
func (s *Service) SavePlan(ctx context.Context, eventID int64, input PlanInput) error {
	return s.store.SavePlan(ctx, eventID, input)
}

// ---------- Members and attendance ----------

// IsTeamMember reports whether the person takes part in the event as orga.
func (s *Service) IsTeamMember(ctx context.Context, eventID, userID int64) (bool, error) {
	return s.store.IsTeamMember(ctx, eventID, userID)
}

// ListTeamMembers returns everybody who takes part in the event as orga, sorted by nickname.
func (s *Service) ListTeamMembers(ctx context.Context, eventID int64) ([]Member, error) {
	return s.store.ListTeamMembers(ctx, eventID)
}

// GetMemberNickname returns the nickname of the account the orga signs up or off; auth.ErrNotFound if there
// is no such account. Whether the person is in the team is checked by AssignMember.
func (s *Service) GetMemberNickname(ctx context.Context, userID int64) (string, error) {
	user, err := s.accounts.GetUser(ctx, userID)
	return user.Nickname, err
}

// ListPresence returns the ticked block starts of all team members of an event by user ID.
func (s *Service) ListPresence(ctx context.Context, eventID int64) (map[int64][]time.Time, error) {
	return s.store.ListPresence(ctx, eventID)
}

// SetPresence ticks one block of the person (isPresent) or unticks it. For the errors see Store.SetPresence.
func (s *Service) SetPresence(ctx context.Context, eventID, userID int64, blockStart time.Time, isPresent bool) error {
	return s.store.SetPresence(ctx, eventID, userID, blockStart, isPresent)
}

// SetPresenceForDay ticks or unticks all blocks of a day (its midnight in the time zone of the display). For
// the errors see Store.SetPresenceForDay.
func (s *Service) SetPresenceForDay(ctx context.Context, eventID, userID int64, day time.Time, isPresent bool) error {
	return s.store.SetPresenceForDay(ctx, eventID, userID, day, isPresent)
}

// ---------- Shift types and shifts ----------

// ListShiftTypes returns the shift types of an event with their shifts and the people signed up.
func (s *Service) ListShiftTypes(ctx context.Context, eventID int64) ([]ShiftType, error) {
	return s.store.ListShiftTypes(ctx, eventID)
}

// CountShifts returns the number of shifts of an event.
func (s *Service) CountShifts(ctx context.Context, eventID int64) (int, error) {
	return s.store.CountShifts(ctx, eventID)
}

// ListShiftsOfUser returns the shifts a person is signed up for in the event, the earliest first.
func (s *Service) ListShiftsOfUser(ctx context.Context, eventID, userID int64) ([]Shift, error) {
	return s.store.ListShiftsOfUser(ctx, eventID, userID)
}

// ShiftTypeIDOfShift returns the shift type of a shift; ErrShiftNotFound also for a shift of another event.
func (s *Service) ShiftTypeIDOfShift(ctx context.Context, eventID, shiftID int64) (int64, error) {
	return s.store.ShiftTypeIDOfShift(ctx, eventID, shiftID)
}

// CreateShiftType creates a shift type with its first shifts (check the input beforehand with Validate) and
// returns its ID. For the errors see Store.CreateShiftType.
func (s *Service) CreateShiftType(ctx context.Context, eventID int64, input ShiftTypeInput, shiftTimes [][2]time.Time) (int64, error) {
	return s.store.CreateShiftType(ctx, eventID, input, shiftTimes)
}

// UpdateShiftType changes name and suggested number of people of a shift type, with applyToShifts also the
// number of people of its shifts. For the errors see Store.UpdateShiftType.
func (s *Service) UpdateShiftType(ctx context.Context, eventID, typeID int64, name string, capacity int, applyToShifts bool) error {
	return s.store.UpdateShiftType(ctx, eventID, typeID, name, capacity, applyToShifts)
}

// DeleteShiftType deletes a shift type with its shifts and entries; ErrShiftTypeNotFound also for one of
// another event.
func (s *Service) DeleteShiftType(ctx context.Context, eventID, typeID int64) error {
	return s.store.DeleteShiftType(ctx, eventID, typeID)
}

// AddShifts adds shifts to a shift type, all or none. For the errors see Store.AddShifts.
func (s *Service) AddShifts(ctx context.Context, eventID, typeID int64, shiftTimes [][2]time.Time, capacity int) error {
	return s.store.AddShifts(ctx, eventID, typeID, shiftTimes, capacity)
}

// UpdateShift moves a shift to a new start and sets its number of people. For the errors see
// Store.UpdateShift.
func (s *Service) UpdateShift(ctx context.Context, eventID, shiftID int64, startsAt time.Time, capacity int) error {
	return s.store.UpdateShift(ctx, eventID, shiftID, startsAt, capacity)
}

// DeleteShift deletes a shift with its entries; ErrShiftNotFound also for one of another event.
func (s *Service) DeleteShift(ctx context.Context, eventID, shiftID int64) error {
	return s.store.DeleteShift(ctx, eventID, shiftID)
}

// ---------- Signing up and off ----------

// SignUp signs a team member up for a shift at their own request, only before it starts
// (ErrShiftStarted). For the other errors see Store.Assign.
func (s *Service) SignUp(ctx context.Context, eventID, shiftID, userID int64) error {
	return s.store.Assign(ctx, eventID, shiftID, userID, false)
}

// SignOff signs a team member off a shift at their own request, only before it starts (ErrShiftStarted);
// ErrShiftNotFound.
func (s *Service) SignOff(ctx context.Context, eventID, shiftID, userID int64) error {
	return s.store.Unassign(ctx, eventID, shiftID, userID, false)
}

// AssignMember signs a team member up for a shift for the orga, also after it has started. For the errors
// see Store.Assign.
func (s *Service) AssignMember(ctx context.Context, eventID, shiftID, userID int64) error {
	return s.store.Assign(ctx, eventID, shiftID, userID, true)
}

// UnassignMember signs a team member off a shift for the orga, also after it has started; ErrShiftNotFound.
func (s *Service) UnassignMember(ctx context.Context, eventID, shiftID, userID int64) error {
	return s.store.Unassign(ctx, eventID, shiftID, userID, true)
}
