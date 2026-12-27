// Sample team planning of the test party: attendance window from Thursday
// 10:00 (setup) to Monday 12:00 (teardown), three shift types, the
// attendance of all orga accounts and a few shift entries. The content
// is created in sampleTeamPlanFor (without database, so that the test can check it against the
// rules from internal/teamplan); createSampleTeamPlan saves it.

package sampledata

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/auth"
	"respawn/internal/teamplan"
)

// Attendance window relative to the event: 32 hours before start (Friday
// 18:00 → Thursday 10:00) until 22 hours after end (Sunday 14:00 → Monday 12:00).
const (
	sampleTeamWindowBeforeStart = 32 * time.Hour
	sampleTeamWindowAfterEnd    = 22 * time.Hour
	sampleTeamBlockHours        = 2
)

// How many orga accounts are there for the whole window (orga01 … orga06);
// the others (orga07 … orga10) only come on Friday 16:00 and leave on Sunday 14:00.
const sampleTeamFullPresenceMembers = 6

// sampleShiftType is a shift type of the sample team planning: from StartsAt
// Count shifts of length Duration arise with Capacity people each,
// directly one after another. FirstShiftCapacity (≠ 0) gives the first shift its
// own number of people – so the interface shows mixed numbers ("2–3").
type sampleShiftType struct {
	Name               string
	Duration           time.Duration
	Capacity           int
	FirstShiftCapacity int
	StartsAt           time.Time
	Count              int
}

// shiftTimes returns the start and end of the shifts of this shift type.
func (shiftType sampleShiftType) shiftTimes() [][2]time.Time {
	return teamplan.ConsecutiveShiftTimes(shiftType.StartsAt, shiftType.Duration, shiftType.Count)
}

// sampleShiftAssignment enters an account into the shift with the index
// ShiftIndex (0 = first) of the shift type TypeName.
type sampleShiftAssignment struct {
	TypeName   string
	ShiftIndex int
	Email      string
}

// sampleTeamPlan is the complete content of the sample team planning.
type sampleTeamPlan struct {
	Plan             teamplan.Plan
	ShiftTypes       []sampleShiftType
	PresenceByEmail  map[string]teamplan.TimeRange // present in all blocks of this period
	ShiftAssignments []sampleShiftAssignment
}

// sampleTeamPlanFor builds the team planning for a test party from eventStart
// to eventEnd (Friday 18:00 to Sunday 14:00 local time):
//   - setup: from Thursday 10:00 8 shifts of 4 h, 4 people
//   - entry: from Friday 16:00 4 shifts of 2 h, 2 people
//   - bar: from Friday 18:00 11 shifts of 4 h, 2 people (until Sunday 14:00),
//     the first of them with 3 people
//
// orga01 … orga04 are in the first two setup shifts, orga05/06 in
// the first bar shift, orga07/08 in the first entry shift.
func sampleTeamPlanFor(eventStart, eventEnd time.Time) sampleTeamPlan {
	// 1. Window and shift types
	windowStart := eventStart.Add(-sampleTeamWindowBeforeStart)
	windowEnd := eventEnd.Add(sampleTeamWindowAfterEnd)
	entryStart := eventStart.Add(-2 * time.Hour) // Friday 16:00
	teamPlan := sampleTeamPlan{
		Plan: teamplan.Plan{PresenceStartsAt: windowStart, PresenceEndsAt: windowEnd, BlockHours: sampleTeamBlockHours},
		ShiftTypes: []sampleShiftType{
			{Name: "Aufbau", Duration: 4 * time.Hour, Capacity: 4, StartsAt: windowStart, Count: 8},
			{Name: "Einlass", Duration: 2 * time.Hour, Capacity: 2, StartsAt: entryStart, Count: 4},
			{Name: "Theke", Duration: 4 * time.Hour, Capacity: 2, FirstShiftCapacity: 3, StartsAt: eventStart, Count: 11},
		},
		PresenceByEmail: map[string]teamplan.TimeRange{},
	}

	// 2. Attendance: the first six orga accounts for the whole time, the rest for the party
	for i := range orgaPeople {
		presence := teamplan.TimeRange{StartsAt: windowStart, EndsAt: windowEnd}
		if i >= sampleTeamFullPresenceMembers {
			presence = teamplan.TimeRange{StartsAt: entryStart, EndsAt: eventEnd}
		}
		teamPlan.PresenceByEmail[sampleEmail(fmt.Sprintf("orga%02d", i+1))] = presence
	}

	// 3. A few entries
	for _, mailbox := range []string{"orga01", "orga02", "orga03", "orga04"} {
		for shiftIndex := range 2 {
			teamPlan.ShiftAssignments = append(teamPlan.ShiftAssignments,
				sampleShiftAssignment{TypeName: "Aufbau", ShiftIndex: shiftIndex, Email: sampleEmail(mailbox)})
		}
	}
	for _, mailbox := range []string{"orga05", "orga06"} {
		teamPlan.ShiftAssignments = append(teamPlan.ShiftAssignments,
			sampleShiftAssignment{TypeName: "Theke", ShiftIndex: 0, Email: sampleEmail(mailbox)})
	}
	for _, mailbox := range []string{"orga07", "orga08"} {
		teamPlan.ShiftAssignments = append(teamPlan.ShiftAssignments,
			sampleShiftAssignment{TypeName: "Einlass", ShiftIndex: 0, Email: sampleEmail(mailbox)})
	}
	return teamPlan
}

// presentBlockStarts returns the block starts (UTC) in which an account with
// the attendance period presence is ticked: all blocks that lie entirely within the period.
func (teamPlan sampleTeamPlan) presentBlockStarts(presence teamplan.TimeRange) []time.Time {
	var blockStarts []time.Time
	for _, block := range teamPlan.Plan.Blocks() {
		if !block.StartsAt.Before(presence.StartsAt) && !block.EndsAt.After(presence.EndsAt) {
			blockStarts = append(blockStarts, block.StartsAt.UTC())
		}
	}
	return blockStarts
}

// createSampleTeamPlan saves the team planning of the test party via the
// service – thus with the same checks as in the interface (window,
// attendance, place, overlap). The orga accounts must already be registered with
// status Orga.
func createSampleTeamPlan(ctx context.Context, db *pgxpool.Pool, eventID int64, eventStart, eventEnd time.Time,
	userIDsByEmail map[string]int64) error {
	teamplanService := teamplan.NewService(db, auth.NewStore(db))
	teamPlan := sampleTeamPlanFor(eventStart, eventEnd)

	// 1. Attendance window
	blockHours := teamPlan.Plan.BlockHours
	if err := teamplanService.SavePlan(ctx, eventID, teamplan.PlanInput{StartsAt: &teamPlan.Plan.PresenceStartsAt,
		EndsAt: &teamPlan.Plan.PresenceEndsAt, BlockHours: &blockHours}); err != nil {
		return fmt.Errorf("beispiel-teamplanung: %w", err)
	}

	// 2. Shift types including shifts
	for _, shiftType := range teamPlan.ShiftTypes {
		durationHours, capacity, count := shiftType.Duration.Hours(), shiftType.Capacity, shiftType.Count
		input := teamplan.ShiftTypeInput{Name: shiftType.Name, ShiftBatchInput: teamplan.ShiftBatchInput{
			DurationHours: &durationHours, Capacity: &capacity, StartsAt: &shiftType.StartsAt, Count: &count}}
		typeID, err := teamplanService.CreateShiftType(ctx, eventID, input, shiftType.shiftTimes())
		if err != nil {
			return fmt.Errorf("beispiel-schichtart %s: %w", shiftType.Name, err)
		}
		if err := setSampleFirstShiftCapacity(ctx, teamplanService, eventID, typeID, shiftType); err != nil {
			return fmt.Errorf("beispiel-schichtart %s: %w", shiftType.Name, err)
		}
	}

	// 3. Tick attendance block by block
	for email, presence := range teamPlan.PresenceByEmail {
		for _, blockStart := range teamPlan.presentBlockStarts(presence) {
			if err := teamplanService.SetPresence(ctx, eventID, userIDsByEmail[email], blockStart, true); err != nil {
				return fmt.Errorf("beispiel-anwesenheit %s: %w", email, err)
			}
		}
	}

	// 4. Enter – as orga, as under Verwaltung → Events → Teamplanung
	savedShiftTypes, err := teamplanService.ListShiftTypes(ctx, eventID)
	if err != nil {
		return err
	}
	shiftsByTypeName := map[string][]teamplan.Shift{}
	for _, savedShiftType := range savedShiftTypes {
		shiftsByTypeName[savedShiftType.Name] = savedShiftType.Shifts
	}
	for _, assignment := range teamPlan.ShiftAssignments {
		shift := shiftsByTypeName[assignment.TypeName][assignment.ShiftIndex]
		if err := teamplanService.AssignMember(ctx, eventID, shift.ID, userIDsByEmail[assignment.Email]); err != nil {
			return fmt.Errorf("sample shift %s for %s: %w", assignment.TypeName, assignment.Email, err)
		}
	}
	return nil
}

// setSampleFirstShiftCapacity gives the first shift of the just created
// shift type typeID its own number of people (FirstShiftCapacity) – via
// UpdateShift like the "Ändern" in the table row. Without a value nothing happens.
func setSampleFirstShiftCapacity(ctx context.Context, teamplanService *teamplan.Service, eventID, typeID int64,
	shiftType sampleShiftType) error {
	if shiftType.FirstShiftCapacity == 0 {
		return nil
	}
	savedShiftTypes, err := teamplanService.ListShiftTypes(ctx, eventID)
	if err != nil {
		return err
	}
	for _, savedShiftType := range savedShiftTypes {
		if savedShiftType.ID == typeID && len(savedShiftType.Shifts) > 0 {
			firstShift := savedShiftType.Shifts[0]
			return teamplanService.UpdateShift(ctx, eventID, firstShift.ID, firstShift.StartsAt, shiftType.FirstShiftCapacity)
		}
	}
	return nil
}
