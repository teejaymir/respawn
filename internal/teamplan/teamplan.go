// Package teamplan implements the team planning per event: an attendance
// plan (grid of blocks of fixed length that team members tick off) and a
// shift plan (shift types with individual shifts, for which team members
// sign up).
//
// A team member of an event is someone who has the registration status
// "orga" for this event (table event_attendees from internal/events).
//
// The package deliberately does not import internal/events: event data (name,
// period) and the orga status are read directly via SQL. That lets events
// import this package: it includes the card in the admin (LoadSummary)
// and the team section of the event page (LoadEventTeam) via the handler, and
// clears attendance and shifts when it takes the status orga away (RemoveMemberInTx).
//
//   - teamplan.go: data model, errors and rule functions; inputs.go: form inputs with their checks
//   - store.go (event, planning, members), store_presence.go, store_shifts.go,
//     store_assignments.go, store_locks.go: database access; the object checks are in the SQL
//   - service.go: everything the pages and other packages do with the team planning
//   - handler.go (routes and shared parts), admin.go, admin_shifts.go and admin_members.go
//     (/management/events/{id}/team…, permission events.manage), event_page.go (team section
//     on /events/{id}, only for team members)
package teamplan

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"respawn/internal/database"
)

// ---------- Errors ----------

// ErrPlanNotFound: no team planning has been created for the event (yet).
var ErrPlanNotFound = fmt.Errorf("team plan: %w", database.ErrNotFound)

// ErrEventNotFound: the event does not exist (anymore).
var ErrEventNotFound = fmt.Errorf("event of the team planning: %w", database.ErrNotFound)

// ErrShiftTypeNotFound: the shift type does not exist (anymore).
var ErrShiftTypeNotFound = fmt.Errorf("shift type: %w", database.ErrNotFound)

// ErrShiftNotFound: the shift does not exist (anymore).
var ErrShiftNotFound = fmt.Errorf("shift: %w", database.ErrNotFound)

// ErrNameTaken: the event already has a shift type with this name (ignoring case).
var ErrNameTaken = errors.New("shift type name already taken")

// ErrBlockSizeLocked: the block length can no longer be changed, because someone
// has already ticked off attendance (otherwise the blocks would no longer fit).
var ErrBlockSizeLocked = errors.New("block length locked")

// ErrWindowTooSmall: the new attendance window lacks ticked blocks
// or shifts (or the blocks would no longer lie on the grid).
var ErrWindowTooSmall = errors.New("attendance window too small")

// ErrShiftOutsideWindow: a shift would lie (partly) outside the
// attendance window – then nobody could cover it.
var ErrShiftOutsideWindow = errors.New("shift outside the attendance window")

// ErrTooManyShiftTypes: the event already has maxShiftTypesPerEvent shift types.
var ErrTooManyShiftTypes = errors.New("too many shift types for the event")

// ErrTooManyShifts: the new shifts would take the event beyond maxShiftsPerEvent shifts.
var ErrTooManyShifts = errors.New("too many shifts for the event")

// ErrInvalidBlock: the given point in time is not the start of a block of the grid.
var ErrInvalidBlock = errors.New("not a block start")

// ErrInvalidDay: no block of the grid starts on the given calendar day.
var ErrInvalidDay = errors.New("not a day of the attendance window")

// ErrNotTeamMember: the user does not have the status orga for this event.
var ErrNotTeamMember = errors.New("not a team member")

// ErrShiftFull: the shift is already filled with as many people as its capacity allows
// (the capacity of each shift, not the suggestion of the shift type).
var ErrShiftFull = errors.New("shift full")

// ErrNotPresent: the user has not ticked all blocks that the shift touches.
var ErrNotPresent = errors.New("not present")

// ErrShiftOverlap: the user is already in another shift that overlaps
// in time. The store returns *OverlapError for it (errors.Is still matches).
var ErrShiftOverlap = errors.New("overlap with own shift")

// ErrShiftStarted: the shift has already started – signing up or off is no longer possible.
var ErrShiftStarted = errors.New("shift already started")

// ErrCapacityTooSmall: the new number of people is below the filling of a
// shift. The store returns *CapacityError for it (errors.Is still matches).
var ErrCapacityTooSmall = errors.New("capacity below current filling")

// CapacityError reports which shift already has more signed-up people than the
// new number of people allows – so that the message can name it.
type CapacityError struct {
	Shift     Shift
	Occupancy int // number of signed-up people
}

// Error returns a log message with shift and filling.
func (capacityError *CapacityError) Error() string {
	return fmt.Sprintf("headcount below occupancy (%d) of shift %d", capacityError.Occupancy, capacityError.Shift.ID)
}

// Is makes errors.Is(err, ErrCapacityTooSmall) hold for *CapacityError.
func (capacityError *CapacityError) Is(target error) bool {
	return target == ErrCapacityTooSmall
}

// ErrShiftNotCovered: after moving, signed-up people would no longer be present in
// all touched blocks.
var ErrShiftNotCovered = errors.New("shift no longer covered")

// OverlapError reports with which other shift of the same person a registration or
// a moved shift overlaps – so that the message can name it ("Überschneidung mit
// deiner Schicht "Theke" (Fr 13.11., 18:00–22:00).").
type OverlapError struct {
	Shift Shift
	// Nickname names the person when a shift is moved: several can be signed up for it. Empty when
	// somebody signs up, there the caller knows who it is – and the message for themselves says "du".
	Nickname string
}

// Error returns a log message with the name of the shift type.
func (overlapError *OverlapError) Error() string {
	return "overlap with own shift " + overlapError.Shift.TypeName
}

// Is makes errors.Is(err, ErrShiftOverlap) hold for *OverlapError.
func (overlapError *OverlapError) Is(target error) bool {
	return target == ErrShiftOverlap
}

// ConflictError reports, when deselecting a block, the own shifts that
// fall into this block ("Erst aus diesen Schichten austragen: …").
type ConflictError struct {
	Shifts []Shift
}

// Error returns a log message with the names of the shift types.
func (conflictError *ConflictError) Error() string {
	typeNames := make([]string, len(conflictError.Shifts))
	for i, shift := range conflictError.Shifts {
		typeNames[i] = shift.TypeName
	}
	return "block with own shifts: " + strings.Join(typeNames, ", ")
}

// ---------- Data model ----------

// allowedBlockHours are the selectable block lengths in hours (like the
// check in migration 0011_team_planning).
var allowedBlockHours = []int{1, 2, 3, 4, 6, 12}

// DefaultBlockHours is the preselected block length.
const DefaultBlockHours = 2

// maxPresenceWindow limits the length of the attendance window (otherwise the grid would become huge).
const maxPresenceWindow = 14 * 24 * time.Hour

// Limits of the shift types (like the checks in migration 0011_team_planning).
const (
	maxShiftTypeNameLength = 60
	minShiftMinutes        = 15
	maxShiftMinutes        = 24 * 60
	shiftMinutesStep       = 15
	minShiftCapacity       = 1
	maxShiftCapacity       = 50
	minShiftCount          = 1
	maxShiftCount          = 100 // per request (create or add)
)

// Limits per event: maxShiftCount only limits one request, repeated requests
// could otherwise create any number of shifts – and every page of the team
// planning loads all shifts with their signed-up people. The store checks
// both in the transaction that creates the shifts (with the plan locked).
const (
	maxShiftTypesPerEvent = 50
	maxShiftsPerEvent     = 2000
)

// Plan is the team planning of an event: the attendance window and the block length of the grid.
type Plan struct {
	EventID          int64     `db:"event_id"`
	PresenceStartsAt time.Time `db:"presence_starts_at"`
	PresenceEndsAt   time.Time `db:"presence_ends_at"`
	BlockHours       int       `db:"block_hours"`
}

// Block is a block of the attendance grid.
type Block struct {
	StartsAt time.Time
	EndsAt   time.Time
}

// ShiftType is a shift type (bar, entrance …) with its shifts.
type ShiftType struct {
	ID              int64
	EventID         int64
	Name            string
	DurationMinutes int
	Capacity        int // suggested number of people for new shifts
	Shifts          []Shift
}

// Shift is a single shift. TypeName comes from the shift type,
// Capacity is the shift's own number of people; Members are the signed-up people, sorted by nickname.
type Shift struct {
	ID          int64
	ShiftTypeID int64
	TypeName    string
	StartsAt    time.Time
	EndsAt      time.Time
	Capacity    int
	Members     []Member
}

// Member is a team member (public only with nickname).
type Member struct {
	UserID   int64  `db:"user_id"`
	Nickname string `db:"nickname"`
}

// TimeRange is a contiguous period (e.g. attendance of a member).
type TimeRange struct {
	StartsAt time.Time
	EndsAt   time.Time
}

// DayBlocks are the blocks that start on a calendar day (one row in the grid).
type DayBlocks struct {
	Day    time.Time // midnight of the day in the time zone of the display
	Blocks []Block
}

// ---------- Rule functions ----------

// blockLength returns the length of a block as a duration.
func (plan Plan) blockLength() time.Duration {
	return time.Duration(plan.BlockHours) * time.Hour
}

// Blocks divides the attendance window from its start into blocks of the
// block length. The last block ends at the latest at the window end and is then
// shorter – so the grid covers the whole window.
func (plan Plan) Blocks() []Block {
	length := plan.blockLength()
	if length <= 0 {
		return nil
	}
	var blocks []Block
	for blockStart := plan.PresenceStartsAt; blockStart.Before(plan.PresenceEndsAt); blockStart = blockStart.Add(length) {
		blockEnd := blockStart.Add(length)
		if blockEnd.After(plan.PresenceEndsAt) {
			blockEnd = plan.PresenceEndsAt
		}
		blocks = append(blocks, Block{StartsAt: blockStart, EndsAt: blockEnd})
	}
	return blocks
}

// IsBlockStart reports whether moment is the start of a block in the window
// (on the grid and before the window end).
func (plan Plan) IsBlockStart(moment time.Time) bool {
	length := plan.blockLength()
	if length <= 0 || moment.Before(plan.PresenceStartsAt) || !moment.Before(plan.PresenceEndsAt) {
		return false
	}
	return moment.Sub(plan.PresenceStartsAt)%length == 0
}

// BlockStartingAt returns the block of the grid that begins at moment (the
// last block of the window ends at the window end); false if no block starts
// there.
func (plan Plan) BlockStartingAt(moment time.Time) (Block, bool) {
	if !plan.IsBlockStart(moment) {
		return Block{}, false
	}
	blockEnd := moment.Add(plan.blockLength())
	if blockEnd.After(plan.PresenceEndsAt) {
		blockEnd = plan.PresenceEndsAt
	}
	return Block{StartsAt: moment, EndsAt: blockEnd}, true
}

// BlocksOfDay returns the blocks of one row of the grid: those that start on
// the calendar day whose midnight is day, in the time zone of day. It picks the
// row from GroupBlocksByDay, so the result is always exactly what the grid
// shows (shortened blocks at the window edges, 23 or 25 hours at a time
// change). Empty if no block starts on that day.
func (plan Plan) BlocksOfDay(day time.Time) []Block {
	for _, dayBlocks := range GroupBlocksByDay(plan.Blocks(), day.Location()) {
		if dayBlocks.Day.Equal(day) {
			return dayBlocks.Blocks
		}
	}
	return nil
}

// BlocksOverlapping returns the blocks that the period startsAt–endsAt
// touches. A block that ends exactly when the period begins does not count.
func BlocksOverlapping(blocks []Block, startsAt, endsAt time.Time) []Block {
	var overlapping []Block
	for _, block := range blocks {
		if block.StartsAt.Before(endsAt) && block.EndsAt.After(startsAt) {
			overlapping = append(overlapping, block)
		}
	}
	return overlapping
}

// IsCovered reports whether all blocks that the shift touches are ticked off.
// presentBlockStarts contains the ticked block starts, keyed by
// UTC (time.Time as map key also compares the time zone). A
// shift that touches no block (outside the window) is never covered.
func IsCovered(presentBlockStarts map[time.Time]bool, blocks []Block, shift Shift) bool {
	touchedBlocks := BlocksOverlapping(blocks, shift.StartsAt, shift.EndsAt)
	if len(touchedBlocks) == 0 {
		return false
	}
	// If the grid does not extend over the whole shift, it does not cover it.
	if touchedBlocks[0].StartsAt.After(shift.StartsAt) || touchedBlocks[len(touchedBlocks)-1].EndsAt.Before(shift.EndsAt) {
		return false
	}
	for _, block := range touchedBlocks {
		if !presentBlockStarts[block.StartsAt.UTC()] {
			return false
		}
	}
	return true
}

// ConsecutiveShiftTimes creates start and end of count shifts of length
// duration that directly follow each other from startsAt (end of one = start
// of the next).
func ConsecutiveShiftTimes(startsAt time.Time, duration time.Duration, count int) [][2]time.Time {
	if duration <= 0 || count <= 0 {
		return nil
	}
	shiftTimes := make([][2]time.Time, 0, count)
	shiftStart := startsAt
	for i := 0; i < count; i++ {
		shiftTimes = append(shiftTimes, [2]time.Time{shiftStart, shiftStart.Add(duration)})
		shiftStart = shiftStart.Add(duration)
	}
	return shiftTimes
}

// Overlaps reports whether two shifts overlap in time (shifts that
// directly adjoin each other do not).
func Overlaps(first, second Shift) bool {
	return first.StartsAt.Before(second.EndsAt) && first.EndsAt.After(second.StartsAt)
}

// SummarizePresence combines the ticked blocks of a member into
// contiguous periods (for the admin overview).
// Block starts that do not lie on the grid are skipped.
func SummarizePresence(blockStarts []time.Time, plan Plan) []TimeRange {
	isPresent := make(map[time.Time]bool, len(blockStarts))
	for _, blockStart := range blockStarts {
		isPresent[blockStart.UTC()] = true
	}
	var ranges []TimeRange
	isInRange := false
	for _, block := range plan.Blocks() {
		switch {
		case !isPresent[block.StartsAt.UTC()]:
			isInRange = false
		case isInRange:
			ranges[len(ranges)-1].EndsAt = block.EndsAt
		default:
			ranges = append(ranges, TimeRange(block))
			isInRange = true
		}
	}
	return ranges
}

// GroupBlocksByDay sorts the blocks by the calendar day of their start in
// location (time zone of the display) – one group per day, in the order of the blocks.
func GroupBlocksByDay(blocks []Block, location *time.Location) []DayBlocks {
	var days []DayBlocks
	for _, block := range blocks {
		localStart := block.StartsAt.In(location)
		day := time.Date(localStart.Year(), localStart.Month(), localStart.Day(), 0, 0, 0, 0, location)
		if len(days) == 0 || !days[len(days)-1].Day.Equal(day) {
			days = append(days, DayBlocks{Day: day})
		}
		days[len(days)-1].Blocks = append(days[len(days)-1].Blocks, block)
	}
	return days
}

// isWithinWindow reports whether the period lies entirely within the attendance window.
func (plan Plan) isWithinWindow(startsAt, endsAt time.Time) bool {
	return !startsAt.Before(plan.PresenceStartsAt) && !endsAt.After(plan.PresenceEndsAt)
}
