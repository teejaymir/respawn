// Sample location of the dev system: a community hall with a finished
// designed seating plan "Halle" (80 seats in groups A–D) and an empty
// plan "Halle klein"
// for trying out the editor. The test party uses the location and "Halle",
// the winter LAN only the location (sampleevent.go).

package sampledata

import (
	"context"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/locations"
)

// Details of the sample location and its seating plans.
const (
	sampleLocationName       = "Bürgerhaus Musterstadt"
	sampleLocationStreet     = "Hauptstraße 12"
	sampleLocationPostalCode = "49074"
	sampleLocationCity       = "Osnabrück"
	sampleLocationWebsiteURL = "https://www.example.org/buergerhaus"

	sampleHallName        = "Halle"
	sampleHallWidth       = 40
	sampleHallHeight      = 28
	sampleSmallHallName   = "Halle klein"
	sampleSmallHallWidth  = 24
	sampleSmallHallHeight = 16
)

// Layout of the table rows in the hall: four vertical table rows with
// sampleHallTablesPerRow tables each, with one seat per table on each side
// – together 4 × 2 × 10 = 80 seats.
const (
	sampleHallTablesPerRow = 10
	sampleHallFirstTableY  = 8
	sampleHallSeatCount    = 80 // stated in the welcome news; the test checks the count
)

// sampleHallTableColumns are the columns of the four table rows; the seats
// are in the column to the left and right of them.
var sampleHallTableColumns = []int{8, 16, 23, 31}

// sampleHallGroupNames are the seat groups of the hall, one per table row
// (same order as sampleHallTableColumns): the seats of the first
// table row are called A-01 … A-20 etc.
var sampleHallGroupNames = []string{"A", "B", "C", "D"}

// buildSampleHallSeatGroups returns the groups of the hall in editor order,
// all numbered column by column – matching the numbers in buildSampleHallCells.
func buildSampleHallSeatGroups() []locations.SeatGroup {
	seatGroups := make([]locations.SeatGroup, 0, len(sampleHallGroupNames))
	for _, groupName := range sampleHallGroupNames {
		seatGroups = append(seatGroups, locations.SeatGroup{Name: groupName, Numbering: locations.NumberingColumns})
	}
	return seatGroups
}

// sampleLocationIDs are the IDs that the sample events need.
type sampleLocationIDs struct {
	LocationID int64
	HallPlanID int64 // seating plan "Halle"
}

// sampleHallBlockedSeats are the seats the sample plan "Halle" blocks, with the reason shown to
// the participants. None of them is used by sampleSeatsOfTestParty.
var sampleHallBlockedSeats = []struct {
	group  string
	number int
	note   string
}{
	{"A", 1, "Orga-Tisch"},
	{"D", 20, "Kaputter Stuhl"},
}

// buildSampleHallCells builds the cells of the seating plan "Halle" (40 × 28),
// always the same: outer wall all round with windows left and right, door at the bottom in
// the middle with arrow in front of it, WC, info and drinks next to the door,
// emergency exits in the upper corners, orga table with label "ORGA" at the top
// and four table rows with 80 seats in total (groups A–D, 20 seats each
// with numbers 1–20), two of them blocked (sampleHallBlockedSeats). Fields set later
// replace earlier ones (e.g. door and windows in the wall). The list is, as
// with ParseCells, sorted by Y, then X.
func buildSampleHallCells() []locations.Cell {
	grid := sampleHallGrid{}
	grid.addWallsAndFixtures()
	grid.addTableRows()
	grid.blockSeats()
	return grid.listCells()
}

// sampleHallGrid holds the cells of the hall while it is built, by their position (x, y).
type sampleHallGrid map[[2]int]locations.Cell

// setCell sets a cell; direction and text only for types that have them.
func (grid sampleHallGrid) setCell(x, y int, tileType, direction, text string) {
	grid[[2]int{x, y}] = locations.Cell{X: x, Y: y, Type: tileType, Direction: direction, Text: text}
}

// addWallsAndFixtures sets everything around the table rows: walls, windows, door, signs and the orga table.
func (grid sampleHallGrid) addWallsAndFixtures() {
	lastX, lastY := sampleHallWidth-1, sampleHallHeight-1
	middleX := sampleHallWidth / 2 // the door occupies middleX-1 and middleX

	// 1. Outer wall all round
	for x := 0; x <= lastX; x++ {
		grid.setCell(x, 0, "wall", "", "")
		grid.setCell(x, lastY, "wall", "", "")
	}
	for y := 0; y <= lastY; y++ {
		grid.setCell(0, y, "wall", "", "")
		grid.setCell(lastX, y, "wall", "", "")
	}

	// 2. Windows: three cells each in the left and right wall
	for y := 12; y < 15; y++ {
		grid.setCell(0, y, "window", "", "")
		grid.setCell(lastX, y, "window", "", "")
	}

	// 3. Door at the bottom in the middle (2 cells), arrows in front of it pointing up into the hall;
	//    WC and info left, drinks right next to the door
	for _, x := range []int{middleX - 1, middleX} {
		grid.setCell(x, lastY, "door", "", "")
		grid.setCell(x, lastY-1, "arrow", "up", "")
	}
	grid.setCell(middleX-4, lastY-1, "toilet", "", "")
	grid.setCell(middleX-3, lastY-1, "info", "", "")
	grid.setCell(middleX+2, lastY-1, "catering", "", "")

	// 4. Emergency exits in the upper corners
	grid.setCell(1, 1, "emergency_exit", "", "")
	grid.setCell(lastX-1, 1, "emergency_exit", "", "")

	// 5. Orga table at the top (8 tables horizontally), above it "ORGA" (one letter per cell)
	for x := middleX - 4; x < middleX+4; x++ {
		grid.setCell(x, 4, "table", "", "")
	}
	for i, letter := range []string{"O", "R", "G", "A"} {
		grid.setCell(middleX-2+i, 3, "label", "", letter)
	}
}

// addTableRows sets the four table rows: tables vertical, seats left and right. Each
// table row is a group, numbered column by column (like "Nummerieren"
// in the editor): left seat column top to bottom 1–10, right 11–20.
func (grid sampleHallGrid) addTableRows() {
	for groupIndex, tableX := range sampleHallTableColumns {
		groupName := sampleHallGroupNames[groupIndex]
		for row := 0; row < sampleHallTablesPerRow; row++ {
			y := sampleHallFirstTableY + row
			grid[[2]int{tableX - 1, y}] = locations.Cell{X: tableX - 1, Y: y, Type: "seat",
				Group: groupName, Number: row + 1}
			grid.setCell(tableX, y, "table", "", "")
			grid[[2]int{tableX + 1, y}] = locations.Cell{X: tableX + 1, Y: y, Type: "seat",
				Group: groupName, Number: sampleHallTablesPerRow + row + 1}
		}
	}
}

// blockSeats blocks two seats for every event (issue #173, sampleHallBlockedSeats), so the blocked look
// and the orga's way around it are visible in the sample system without any setup.
func (grid sampleHallGrid) blockSeats() {
	for _, blockedSeat := range sampleHallBlockedSeats {
		for position, cell := range grid {
			if cell.Type == "seat" && cell.Group == blockedSeat.group && cell.Number == blockedSeat.number {
				cell.Blocked, cell.BlockNote = true, blockedSeat.note
				grid[position] = cell
			}
		}
	}
}

// listCells returns the cells as a list, sorted as with ParseCells.
func (grid sampleHallGrid) listCells() []locations.Cell {
	cells := make([]locations.Cell, 0, len(grid))
	for _, cell := range grid {
		cells = append(cells, cell)
	}
	slices.SortFunc(cells, func(first, second locations.Cell) int {
		if first.Y != second.Y {
			return first.Y - second.Y
		}
		return first.X - second.X
	})
	return cells
}

// createSampleLocation creates the sample location with the seating plans "Halle"
// (designed) and "Halle klein" (empty).
func createSampleLocation(ctx context.Context, db *pgxpool.Pool) (sampleLocationIDs, error) {
	locationService := locations.NewService(db)

	// 1. Location
	location, err := locationService.CreateLocation(ctx, locations.LocationInput{Name: sampleLocationName,
		Street: sampleLocationStreet, PostalCode: sampleLocationPostalCode, City: sampleLocationCity,
		WebsiteURL: sampleLocationWebsiteURL})
	if err != nil {
		return sampleLocationIDs{}, fmt.Errorf("beispiel-location: %w", err)
	}

	// 2. Seating plan "Halle": first create it empty (as in the admin), then save the cells
	hallWidth, hallHeight := sampleHallWidth, sampleHallHeight
	hall, err := locationService.CreateSeatingPlan(ctx, location.ID,
		locations.SeatingPlanInput{Name: sampleHallName, Width: &hallWidth, Height: &hallHeight})
	if err != nil {
		return sampleLocationIDs{}, fmt.Errorf("beispiel-sitzplan: %w", err)
	}
	_, err = locationService.UpdateSeatingPlan(ctx, location.ID, hall.ID, hall.UpdatedAt, locations.SeatingPlanContent{Name: sampleHallName,
		Width: sampleHallWidth, Height: sampleHallHeight, Cells: buildSampleHallCells(), SeatGroups: buildSampleHallSeatGroups()})
	if err != nil {
		return sampleLocationIDs{}, fmt.Errorf("beispiel-sitzplan: %w", err)
	}

	// 3. Seating plan "Halle klein" stays empty – for trying out the editor
	smallWidth, smallHeight := sampleSmallHallWidth, sampleSmallHallHeight
	_, err = locationService.CreateSeatingPlan(ctx, location.ID,
		locations.SeatingPlanInput{Name: sampleSmallHallName, Width: &smallWidth, Height: &smallHeight})
	if err != nil {
		return sampleLocationIDs{}, fmt.Errorf("beispiel-sitzplan: %w", err)
	}
	return sampleLocationIDs{LocationID: location.ID, HallPlanID: hall.ID}, nil
}
