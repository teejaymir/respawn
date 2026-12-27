// Tests for the read-only view of a seating plan: wall shapes like in the editor, seat labels
// and group colours, and reading seat labels from forms.

package locations

import (
	"errors"
	"testing"
)

// TestNewPlanViewWalls checks the lines of walls, windows and doors against the rules of
// seating-editor.js: straight walls, corners, the lone wall, diagonals only without an orthogonal
// neighbour, and windows/doors aligned with their wall.
func TestNewPlanViewWalls(t *testing.T) {
	// Grid (x →, y ↓):
	//   W W W .      W = wall, F = window, D = door
	//   . . W .
	//   . . D .
	//   W . . W      lone wall at (0,3); (3,3) diagonal to nothing
	//   . W . .      (1,4) diagonal to (0,3)
	plan := SeatingPlan{Width: 5, Height: 5, Cells: []Cell{
		{X: 0, Y: 0, Type: "wall"}, {X: 1, Y: 0, Type: "wall"}, {X: 2, Y: 0, Type: "wall"},
		{X: 2, Y: 1, Type: "wall"}, {X: 2, Y: 2, Type: "door"},
		{X: 0, Y: 3, Type: "wall"}, {X: 3, Y: 3, Type: "wall"},
		{X: 1, Y: 4, Type: "wall"},
		{X: 4, Y: 0, Type: "window"},
	}}
	cellsByPosition := map[[2]int]ViewCell{}
	for _, cell := range NewPlanView(plan).Cells {
		cellsByPosition[[2]int{cell.Column - 1, cell.Row - 1}] = cell
	}
	testCases := []struct {
		description  string
		x, y         int
		expectedPath string
		isLoneWall   bool
	}{
		{"end of a horizontal wall", 0, 0, "M6 6H12", false},
		{"middle of a horizontal wall", 1, 0, "M6 6H12M6 6H0", false},
		{"corner (segments in the order up, right, down, left)", 2, 0, "M6 6V12M6 6H0", false},
		{"wall above a door", 2, 1, "M6 6V0M6 6V12", false},
		{"door below a wall is vertical", 2, 2, verticalOpeningPath, false},
		{"diagonal neighbour", 0, 3, "M6 6L12 12", false},
		{"diagonal back", 1, 4, "M6 6L0 0", false},
		{"lone wall", 3, 3, loneWallPath, true},
		{"window without neighbours is horizontal", 4, 0, horizontalOpeningPath, false},
	}
	for _, testCase := range testCases {
		cell, exists := cellsByPosition[[2]int{testCase.x, testCase.y}]
		if !exists {
			t.Errorf("%s: cell missing", testCase.description)
			continue
		}
		if cell.LinePath != testCase.expectedPath || cell.IsLoneWall != testCase.isLoneWall {
			t.Errorf("%s: path %q (lone %v), want %q (lone %v)", testCase.description, cell.LinePath, cell.IsLoneWall,
				testCase.expectedPath, testCase.isLoneWall)
		}
	}
}

// TestNewPlanViewSeats checks grid positions, labels and group colours (position of the group,
// repeating after eight) and the icon flag.
func TestNewPlanViewSeats(t *testing.T) {
	seatGroups := make([]SeatGroup, 9)
	for i := range seatGroups {
		seatGroups[i] = SeatGroup{Name: string(rune('A' + i)), Numbering: NumberingRows}
	}
	plan := SeatingPlan{Width: 6, Height: 6, SeatGroups: seatGroups, Cells: []Cell{
		{X: 0, Y: 0, Type: "seat", Group: "B", Number: 7},
		{X: 1, Y: 0, Type: "seat", Group: "I", Number: 120},
		{X: 2, Y: 0, Type: "seat"},
		{X: 3, Y: 5, Type: "info"},
	}}
	view := NewPlanView(plan)
	if view.Width != 6 || view.Height != 6 || len(view.Cells) != 4 {
		t.Fatalf("view %+v", view)
	}
	seat, highNumberSeat, seatWithoutGroup, info := view.Cells[0], view.Cells[1], view.Cells[2], view.Cells[3]
	if seat.Column != 1 || seat.Row != 1 || seat.SeatLabel != "B-07" || seat.GroupColor != 2 || !seat.IsReservable() {
		t.Errorf("seat %+v", seat)
	}
	if highNumberSeat.SeatLabel != "I-120" || highNumberSeat.GroupColor != 1 {
		t.Errorf("ninth group must use colour 1 again: %+v", highNumberSeat)
	}
	if !seatWithoutGroup.IsSeat() || seatWithoutGroup.IsReservable() || seatWithoutGroup.SeatLabel != "" || seatWithoutGroup.GroupColor != 0 {
		t.Errorf("seat without group %+v", seatWithoutGroup)
	}
	if info.IsSeat() || !info.HasIcon || info.Column != 4 || info.Row != 6 {
		t.Errorf("info %+v", info)
	}
}

// TestParseSeatLabel checks that only labels SeatLabel builds are read back.
func TestParseSeatLabel(t *testing.T) {
	validCases := []struct {
		label          string
		expectedGroup  string
		expectedNumber int
	}{
		{"A-07", "A", 7}, {"A-12", "A", 12}, {"VIP-120", "VIP", 120}, {"Ü2-01", "Ü2", 1},
	}
	for _, testCase := range validCases {
		group, number, err := ParseSeatLabel(testCase.label)
		if err != nil || group != testCase.expectedGroup || number != testCase.expectedNumber {
			t.Errorf("%q: %q %d %v", testCase.label, group, number, err)
		}
		if SeatLabel(group, number) != testCase.label {
			t.Errorf("%q does not round-trip", testCase.label)
		}
	}
	for _, label := range []string{"", "A", "A-7", "A-007", "A-00", "A-1000", "-07", "ABCDEF-07", "A 07", "A-07 ", "A--07", "A-+7", "<b>-07"} {
		if _, _, err := ParseSeatLabel(label); !errors.Is(err, ErrInvalidSeatLabel) {
			t.Errorf("%q accepted", label)
		}
	}
}

// TestHasSeat checks the lookup of a seat by group and number (exact spelling).
func TestHasSeat(t *testing.T) {
	cells := []Cell{{X: 0, Y: 0, Type: "seat", Group: "A", Number: 1}, {X: 1, Y: 0, Type: "table"}}
	if !HasSeat(cells, "A", 1) || HasSeat(cells, "a", 1) || HasSeat(cells, "A", 2) || HasSeat(cells, "", 0) {
		t.Error("HasSeat wrong")
	}
}
