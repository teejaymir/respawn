// Tests for the seat selection window, the seat labels and reasons from forms and the seat map.

package seats

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"respawn/internal/locations"
	"respawn/internal/messages"
	"respawn/web"
)

// TestWindowPhase checks the phases of the seat selection: off without an opening time, pending
// before it, open in between, closed after the closing time or the end of the event.
func TestWindowPhase(t *testing.T) {
	now := time.Date(2030, 8, 10, 12, 0, 0, 0, time.UTC)
	earlier, later := now.Add(-time.Hour), now.Add(time.Hour)
	testCases := []struct {
		description   string
		window        Window
		expectedPhase string
	}{
		{"off", Window{EndsAt: later}, PhaseOff},
		{"off stays off after the end", Window{EndsAt: earlier}, PhaseOff},
		{"pending", Window{OpensAt: &later, EndsAt: later.Add(time.Hour)}, PhasePending},
		{"open until the end", Window{OpensAt: &earlier, EndsAt: later}, PhaseOpen},
		{"open at the opening time", Window{OpensAt: &now, EndsAt: later}, PhaseOpen},
		{"open until the closing time", Window{OpensAt: &earlier, ClosesAt: &later, EndsAt: later}, PhaseOpen},
		{"closed at the closing time", Window{OpensAt: &earlier, ClosesAt: &now, EndsAt: later}, PhaseClosed},
		{"closed at the end of the event", Window{OpensAt: &earlier, EndsAt: now}, PhaseClosed},
	}
	for _, testCase := range testCases {
		if phase := testCase.window.Phase(now); phase != testCase.expectedPhase {
			t.Errorf("%s: %q, want %q", testCase.description, phase, testCase.expectedPhase)
		}
		if testCase.window.IsOpen(now) != (testCase.expectedPhase == PhaseOpen) {
			t.Errorf("%s: IsOpen wrong", testCase.description)
		}
	}
}

// TestParseSeat checks that form values become seats and back.
func TestParseSeat(t *testing.T) {
	seat, isValid := ParseSeat("B-07")
	if !isValid || seat != (Seat{Group: "B", Number: 7}) || seat.Label() != "B-07" {
		t.Errorf("B-07: %+v %v", seat, isValid)
	}
	for _, label := range []string{"", "B-7", "B07", "<script>-01"} {
		if _, isValid := ParseSeat(label); isValid {
			t.Errorf("%q accepted", label)
		}
	}
}

// TestValidateReasons checks both reasons of the orga, for a block and for the seat of a person: the longest
// one is fine (counted in characters, not bytes), a longer one and invalid characters get their message.
func TestValidateReasons(t *testing.T) {
	validators := []struct {
		name            string
		validate        func(text string) error
		maxLength       int
		expectedTooLong string
	}{
		{"note of a block", validateBlockNote, maxBlockNoteLength, messages.TextWith("seats.block_note_too_long", maxBlockNoteLength)},
		{"reason for a seat", validateChangeReason, MaxSeatChangeReasonLength, messages.TextWith("seats.seat_change_reason_too_long", MaxSeatChangeReasonLength)},
	}
	invalidCharacters := messages.Text("common.invalid_characters")
	for _, validator := range validators {
		testCases := []struct{ description, text, expectedMessage string }{
			{"empty", "", ""},
			{"longest", strings.Repeat("ä", validator.maxLength), ""},
			{"too long", strings.Repeat("ä", validator.maxLength+1), validator.expectedTooLong},
			{"NUL", "a\x00b", invalidCharacters},
			{"broken UTF-8", "a\xffb", invalidCharacters},
			{"line break", "a\nb", invalidCharacters},
		}
		for _, testCase := range testCases {
			message := ""
			if err := validator.validate(testCase.text); err != nil {
				var userError *web.UserError
				if !errors.As(err, &userError) {
					t.Fatalf("%s, %s: %v is no message for the user", validator.name, testCase.description, err)
				}
				message = userError.Message
			}
			if message != testCase.expectedMessage {
				t.Errorf("%s, %s: %q, want %q", validator.name, testCase.description, message, testCase.expectedMessage)
			}
		}
	}
}

// TestBuildSeatMap checks the states on the map: free (selectable only when allowed), own,
// taken with or without the nickname, blocked with or without the reason, without group – and the order
// of the free seats (groups as in the plan, then number).
func TestBuildSeatMap(t *testing.T) {
	plan := locations.SeatingPlan{Width: 8, Height: 2,
		SeatGroups: []locations.SeatGroup{{Name: "B", Numbering: locations.NumberingRows}, {Name: "A", Numbering: locations.NumberingRows}},
		Cells: []locations.Cell{
			{X: 0, Y: 0, Type: "seat", Group: "A", Number: 2},
			{X: 1, Y: 0, Type: "seat", Group: "A", Number: 1},
			{X: 2, Y: 0, Type: "seat", Group: "B", Number: 1},
			{X: 3, Y: 0, Type: "seat", Group: "B", Number: 2},
			{X: 4, Y: 0, Type: "seat", Group: "B", Number: 3},
			{X: 5, Y: 0, Type: "seat"},
			{X: 6, Y: 0, Type: "table"},
			{X: 7, Y: 1, Type: "seat", Group: "A", Number: 3},
		}}
	viewerID, otherID := int64(10), int64(11)
	reservations := []Reservation{
		{Seat: Seat{Group: "B", Number: 1}, UserID: &viewerID, Nickname: "ich"},
		{Seat: Seat{Group: "B", Number: 2}, UserID: &otherID, Nickname: "<b>anderer</b>"},
		{Seat: Seat{Group: "B", Number: 3}, BlockNote: "Orga"},
	}

	// 1. Logged in, may choose
	seatMap, freeSeats := buildSeatMap(plan, reservations, mapOptions{viewerID: viewerID, showsDetails: true, canSelectFreeSeat: true, chooseURL: "/events/5/seat"})
	if seatMap.ChooseURL != "/events/5/seat" || seatMap.ViewerSeat != "B-01" {
		t.Errorf("the buttons ask with %q and %q, want the address and the viewer's seat B-01", seatMap.ChooseURL, seatMap.ViewerSeat)
	}
	expectedStates := []string{seatStateFree, seatStateFree, seatStateOwn, seatStateTaken, seatStateBlocked, seatStateUnnumbered, "", seatStateFree}
	for i, cell := range seatMap.Cells {
		if cell.State != expectedStates[i] {
			t.Errorf("cell %d: state %q, want %q", i, cell.State, expectedStates[i])
		}
		if cell.IsSelectable != (expectedStates[i] == seatStateFree) {
			t.Errorf("cell %d: selectable %v", i, cell.IsSelectable)
		}
	}
	if seatMap.Cells[3].Nickname != "<b>anderer</b>" || seatMap.Cells[4].BlockNote != "Orga" {
		t.Errorf("taken %+v, blocked %+v", seatMap.Cells[3], seatMap.Cells[4])
	}
	if len(freeSeats) != 3 || freeSeats[0].Label() != "A-01" || freeSeats[1].Label() != "A-02" || freeSeats[2].Label() != "A-03" {
		t.Errorf("free seats %+v", freeSeats)
	}

	// 2. Guest: no nicknames, no reason of a block, nothing selectable, no own seat
	seatMap, _ = buildSeatMap(plan, reservations, mapOptions{})
	if seatMap.Cells[2].State != seatStateTaken || seatMap.Cells[2].Nickname != "" || seatMap.Cells[3].Nickname != "" {
		t.Errorf("guest sees %+v / %+v", seatMap.Cells[2], seatMap.Cells[3])
	}
	if seatMap.Cells[4].State != seatStateBlocked || seatMap.Cells[4].BlockNote != "" {
		t.Errorf("a guest sees the blocked seat without its reason: %+v", seatMap.Cells[4])
	}
	for i, cell := range seatMap.Cells {
		if cell.IsSelectable {
			t.Errorf("cell %d selectable for a guest", i)
		}
	}
	if seatMap.IsAssigning {
		t.Error("a map without an assignee claims to be in assign mode")
	}

	// 3. The orga picks a seat for a person: their seat is "current" (not selectable, not "own"),
	// the other seats keep their states, free seats are buttons
	seatMap, freeSeats = buildSeatMap(plan, reservations, mapOptions{assigneeID: otherID, showsDetails: true, canSelectFreeSeat: true})
	expectedStates = []string{seatStateFree, seatStateFree, seatStateTaken, seatStateCurrent, seatStateBlocked, seatStateUnnumbered, "", seatStateFree}
	for i, cell := range seatMap.Cells {
		if cell.State != expectedStates[i] {
			t.Errorf("assign mode, cell %d: state %q, want %q", i, cell.State, expectedStates[i])
		}
		if cell.IsSelectable != (expectedStates[i] == seatStateFree) {
			t.Errorf("assign mode, cell %d: selectable %v", i, cell.IsSelectable)
		}
	}
	if !seatMap.IsAssigning || len(freeSeats) != 3 {
		t.Errorf("assign mode: IsAssigning %v, free seats %+v", seatMap.IsAssigning, freeSeats)
	}
	if seatMap.ChooseURL != "" || seatMap.ViewerSeat != "" {
		t.Errorf("the orga is asked with %q and %q, want one click without a question", seatMap.ChooseURL, seatMap.ViewerSeat)
	}
}

// TestBuildSeatMapBlockedSeatsSelectableForTheOrga checks that blocked seats – of both origins –
// become buttons only when the orga picks a seat for a person (canSelectBlockedSeat), keep their
// block note and origin, and never count as free seats.
func TestBuildSeatMapBlockedSeatsSelectableForTheOrga(t *testing.T) {
	plan := locations.SeatingPlan{Width: 3, Height: 1,
		SeatGroups: []locations.SeatGroup{{Name: "A", Numbering: locations.NumberingRows}},
		Cells: []locations.Cell{
			{X: 0, Y: 0, Type: "seat", Group: "A", Number: 1},
			{X: 1, Y: 0, Type: "seat", Group: "A", Number: 2, Blocked: true, BlockNote: "Orga-Tisch"},
			{X: 2, Y: 0, Type: "seat", Group: "A", Number: 3},
		}}
	reservations := []Reservation{
		{Seat: Seat{Group: "A", Number: 2}, BlockNote: "Orga-Tisch", BlockOrigin: BlockOriginPlan},
		{Seat: Seat{Group: "A", Number: 3}, BlockNote: "Technik", BlockOrigin: BlockOriginEvent},
	}

	seatMap, freeSeats := buildSeatMap(plan, reservations, mapOptions{assigneeID: 7, showsDetails: true,
		canSelectFreeSeat: true, canSelectBlockedSeat: true})
	if !seatMap.Cells[1].IsSelectable || !seatMap.Cells[2].IsSelectable || seatMap.Cells[1].State != seatStateBlocked {
		t.Errorf("the orga can pick blocked seats: %+v / %+v", seatMap.Cells[1], seatMap.Cells[2])
	}
	if seatMap.Cells[1].BlockOrigin != BlockOriginPlan || seatMap.Cells[2].BlockOrigin != BlockOriginEvent || seatMap.Cells[1].BlockNote != "Orga-Tisch" {
		t.Errorf("origin or note lost: %+v / %+v", seatMap.Cells[1], seatMap.Cells[2])
	}
	if len(freeSeats) != 1 || freeSeats[0].Label() != "A-01" {
		t.Errorf("blocked seats are not free: %+v", freeSeats)
	}

	// Without the option (event page, participants) blocked seats stay plain
	seatMap, _ = buildSeatMap(plan, reservations, mapOptions{canSelectFreeSeat: true})
	if seatMap.Cells[1].IsSelectable || seatMap.Cells[2].IsSelectable {
		t.Error("participants must not be able to pick a blocked seat")
	}
}

// TestAddPlanBlocks checks the one rule for blocks of the seating plan: they apply to free seats of
// events that are not over, not to seats a person holds or the orga blocked, not where the orga
// lifted them, and not to seats without a group; the result is in the order of the plan's groups.
func TestAddPlanBlocks(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	runningEvent := Event{ID: 1, EndsAt: now.Add(time.Hour)}
	pastEvent := Event{ID: 2, EndsAt: now.Add(-time.Hour)}
	plan := locations.SeatingPlan{
		SeatGroups: []locations.SeatGroup{{Name: "VIP", Numbering: locations.NumberingRows}, {Name: "A", Numbering: locations.NumberingRows}},
		Cells: []locations.Cell{
			{X: 0, Y: 0, Type: "seat", Group: "A", Number: 1, Blocked: true, BlockNote: "Orga-Tisch"},
			{X: 1, Y: 0, Type: "seat", Group: "A", Number: 2, Blocked: true}, // held by a person
			{X: 2, Y: 0, Type: "seat", Group: "A", Number: 3, Blocked: true}, // blocked for the event by the orga
			{X: 3, Y: 0, Type: "seat", Group: "A", Number: 4, Blocked: true}, // lifted for this event
			{X: 4, Y: 0, Type: "seat", Blocked: true},                        // no group: cannot be reserved
			{X: 5, Y: 0, Type: "seat", Group: "A", Number: 5},                // not blocked
			{X: 6, Y: 0, Type: "seat", Group: "VIP", Number: 1, Blocked: true},
		}}
	holderID := int64(5)
	reservations := []Reservation{
		{Seat: Seat{Group: "A", Number: 2}, UserID: &holderID, Nickname: "Anna"},
		{Seat: Seat{Group: "A", Number: 3}, BlockNote: "Technik", BlockOrigin: BlockOriginEvent},
	}
	liftedSeats := map[Seat]bool{{Group: "A", Number: 4}: true}

	// 1. A running event: the plan blocks A-01 and VIP-01 only; VIP comes first (group order of the plan)
	merged := addPlanBlocks(plan, runningEvent, reservations, liftedSeats, now)
	var labels []string
	for _, reservation := range merged {
		labels = append(labels, reservation.Label()+":"+reservation.BlockOrigin)
	}
	expectedLabels := []string{"VIP-01:plan", "A-01:plan", "A-02:", "A-03:event"}
	if !slices.Equal(labels, expectedLabels) {
		t.Errorf("running event: %v, want %v", labels, expectedLabels)
	}
	if merged[1].BlockNote != "Orga-Tisch" || !merged[1].IsBlock() || !merged[1].IsPlanBlock() || merged[3].IsPlanBlock() {
		t.Errorf("note or origin wrong: %+v", merged)
	}
	if len(reservations) != 2 {
		t.Error("the rows of the event must not be changed")
	}

	// 2. A past event keeps what it had and gets no block of the plan
	merged = addPlanBlocks(plan, pastEvent, reservations, liftedSeats, now)
	if len(merged) != 2 {
		t.Errorf("past event: %+v", merged)
	}

	// 3. Counting
	reservedCount, eventBlockedCount, planBlockedCount := Occupancy{Reservations: addPlanBlocks(plan, runningEvent, reservations, liftedSeats, now)}.Counts()
	if reservedCount != 1 || eventBlockedCount != 1 || planBlockedCount != 2 {
		t.Errorf("counts %d / %d / %d", reservedCount, eventBlockedCount, planBlockedCount)
	}
}
