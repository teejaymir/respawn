// Tests for checking the seating plan data and the form input.

package locations

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"respawn/internal/messages"
	"respawn/web"
)

// TestParseCells checks valid and invalid seating plan data against a grid of 10 × 8.
func TestParseCells(t *testing.T) {
	testCases := []struct {
		description string
		cellsJSON   string
		expectedErr error // nil = valid
	}{
		{"empty list", `[]`, nil},
		{"valid with all extras", `[{"x":0,"y":0,"type":"seat"},{"x":1,"y":0,"type":"arrow","direction":"left"},
			{"x":2,"y":0,"type":"label","text":"Ä"},{"x":9,"y":7,"type":"wall"}]`, nil},
		{"broken JSON", `[{"x":0,`, errInvalidCells},
		{"null", `null`, errInvalidCells},
		{"empty", ``, errInvalidCells},
		{"unknown type", `[{"x":0,"y":0,"type":"sofa"}]`, errUnknownTileType},
		{"diagonal wall (type removed)", `[{"x":0,"y":0,"type":"wall_diagonal","direction":"rising"}]`, errUnknownTileType},
		{"outside on the right", `[{"x":10,"y":0,"type":"seat"}]`, errCellOutsideGrid},
		{"outside at the bottom", `[{"x":0,"y":8,"type":"seat"}]`, errCellOutsideGrid},
		{"negative", `[{"x":-1,"y":0,"type":"seat"}]`, errCellOutsideGrid},
		{"duplicate", `[{"x":1,"y":1,"type":"seat"},{"x":1,"y":1,"type":"table"}]`, errDuplicateCell},
		{"arrow without direction", `[{"x":0,"y":0,"type":"arrow"}]`, errInvalidDirection},
		{"arrow with direction of the diagonal", `[{"x":0,"y":0,"type":"arrow","direction":"rising"}]`, errInvalidDirection},
		{"wall with direction", `[{"x":0,"y":0,"type":"wall","direction":"up"}]`, errInvalidDirection},
		{"text with 2 characters", `[{"x":0,"y":0,"type":"label","text":"AB"}]`, errInvalidText},
		{"text empty", `[{"x":0,"y":0,"type":"label"}]`, errInvalidText},
		{"text space", `[{"x":0,"y":0,"type":"label","text":" "}]`, errInvalidText},
		{"zero width joiner", `[{"x":0,"y":0,"type":"label","text":"\u200d"}]`, errInvalidText},
		{"zero width space", `[{"x":0,"y":0,"type":"label","text":"\u200b"}]`, errInvalidText},
		{"variation selector", `[{"x":0,"y":0,"type":"label","text":"\ufe0f"}]`, errInvalidText},
		{"no-break space", `[{"x":0,"y":0,"type":"label","text":"\u00a0"}]`, errInvalidText},
		{"emoji", `[{"x":0,"y":0,"type":"label","text":"👨"}]`, nil},
		{"symbol", `[{"x":0,"y":0,"type":"label","text":"→"}]`, nil},
		{"text on a seat", `[{"x":0,"y":0,"type":"seat","text":"A"}]`, errInvalidText},
		{"blocked seat", `[{"x":0,"y":0,"type":"seat","blocked":true}]`, nil},
		{"blocked seat with reason", `[{"x":0,"y":0,"type":"seat","blocked":true,"blockNote":"Orga-Tisch"}]`, nil},
		{"blocked seat with the longest reason", `[{"x":0,"y":0,"type":"seat","blocked":true,"blockNote":"` + strings.Repeat("ä", MaxBlockNoteLength) + `"}]`, nil},
		{"reason too long", `[{"x":0,"y":0,"type":"seat","blocked":true,"blockNote":"` + strings.Repeat("ä", MaxBlockNoteLength+1) + `"}]`, errInvalidBlock},
		{"reason without block", `[{"x":0,"y":0,"type":"seat","blockNote":"Orga-Tisch"}]`, errInvalidBlock},
		{"reason with space at the start", `[{"x":0,"y":0,"type":"seat","blocked":true,"blockNote":" Orga"}]`, errInvalidBlock},
		{"reason with space at the end", `[{"x":0,"y":0,"type":"seat","blocked":true,"blockNote":"Orga "}]`, errInvalidBlock},
		{"reason with line break", `[{"x":0,"y":0,"type":"seat","blocked":true,"blockNote":"Orga\nTisch"}]`, errInvalidBlock},
		{"reason with line separator", `[{"x":0,"y":0,"type":"seat","blocked":true,"blockNote":"Orga\u2028Tisch"}]`, errInvalidBlock},
		{"reason with paragraph separator", `[{"x":0,"y":0,"type":"seat","blocked":true,"blockNote":"Orga\u2029Tisch"}]`, errInvalidBlock},
		{"reason with NUL", `[{"x":0,"y":0,"type":"seat","blocked":true,"blockNote":"Orga\u0000Tisch"}]`, errInvalidBlock},
		{"blocked wall", `[{"x":0,"y":0,"type":"wall","blocked":true}]`, errInvalidBlock},
		{"blocked label", `[{"x":0,"y":0,"type":"label","text":"A","blocked":true}]`, errInvalidBlock},
		{"reason on a table", `[{"x":0,"y":0,"type":"table","blockNote":"x"}]`, errInvalidBlock},
	}
	for _, testCase := range testCases {
		_, err := ParseCells(testCase.cellsJSON, 10, 8, nil)
		if !errors.Is(err, testCase.expectedErr) {
			t.Errorf("%s: error %v, want %v", testCase.description, err, testCase.expectedErr)
		}
		// Every error must reach the user as a message (422)
		var userError *web.UserError
		if err != nil && !errors.As(err, &userError) {
			t.Errorf("%s: error is not *web.UserError", testCase.description)
		}
	}
}

// TestParseCellsSortsByRowThenColumn checks that the fields come back sorted row by row.
func TestParseCellsSortsByRowThenColumn(t *testing.T) {
	cells, err := ParseCells(`[{"x":3,"y":1,"type":"seat"},{"x":5,"y":0,"type":"wall"},{"x":1,"y":1,"type":"table"},{"x":0,"y":2,"type":"seat"}]`, 10, 8, nil)
	if err != nil {
		t.Fatal(err)
	}
	var positions []string
	for _, cell := range cells {
		positions = append(positions, fmt.Sprintf("%d,%d", cell.X, cell.Y))
	}
	expectedPositions := []string{"5,0", "1,1", "3,1", "0,2"}
	if !slices.Equal(positions, expectedPositions) {
		t.Errorf("order %v, want %v", positions, expectedPositions)
	}
}

// TestParseCellsLimitsCount checks that a list with more fields than the grid has is refused before any field
// is looked at: the first one has an unknown type, which would be reported otherwise. A full grid is fine.
func TestParseCellsLimitsCount(t *testing.T) {
	const width, height = 6, 5
	fullGrid := make([]string, 0, width*height+1)
	for i := range width * height {
		fullGrid = append(fullGrid, fmt.Sprintf(`{"x":%d,"y":%d,"type":"wall"}`, i%width, i/width))
	}
	cells, err := ParseCells("["+strings.Join(fullGrid, ",")+"]", width, height, nil)
	if err != nil || len(cells) != width*height {
		t.Errorf("full grid: %d fields, error %v", len(cells), err)
	}
	tooManyCells := append([]string{`{"x":0,"y":0,"type":"sofa"}`}, fullGrid...)
	if _, err := ParseCells("["+strings.Join(tooManyCells, ",")+"]", width, height, nil); !errors.Is(err, errInvalidCells) {
		t.Errorf("one field more than the grid: error %v, want %v", err, errInvalidCells)
	}
}

// testSeatGroups are the groups of the group tests: A row by row, VIP column by column.
var testSeatGroups = []SeatGroup{{Name: "A", Numbering: NumberingRows}, {Name: "VIP", Numbering: NumberingColumns}}

// TestParseCellsSeatGroups checks group and number of the seats against the
// groups A and VIP – valid plans and every error case with its message.
func TestParseCellsSeatGroups(t *testing.T) {
	testCases := []struct {
		description     string
		cellsJSON       string
		expectedMessage string // "" = valid
	}{
		{"two groups and a seat without group", `[{"x":0,"y":0,"type":"seat","group":"A","number":1},
			{"x":1,"y":0,"type":"seat","group":"A","number":2},{"x":2,"y":0,"type":"seat","group":"VIP","number":1},
			{"x":3,"y":0,"type":"seat"}]`, ""},
		{"numbers with a gap and 999", `[{"x":0,"y":0,"type":"seat","group":"A","number":3},
			{"x":1,"y":0,"type":"seat","group":"A","number":999}]`, ""},
		{"group on a table", `[{"x":0,"y":0,"type":"table","group":"A","number":1}]`, errInvalidCells.Message},
		{"number on a wall", `[{"x":0,"y":0,"type":"wall","number":1}]`, errInvalidCells.Message},
		{"number without group", `[{"x":0,"y":0,"type":"seat","number":4}]`, errInvalidCells.Message},
		{"unknown group", `[{"x":0,"y":0,"type":"seat","group":"B","number":1}]`, messages.TextWith("locations.seat_group_unknown", "B")},
		{"group spelled differently", `[{"x":0,"y":0,"type":"seat","group":"vip","number":1}]`, messages.TextWith("locations.seat_group_unknown", "vip")},
		{"group without number", `[{"x":0,"y":0,"type":"seat","group":"A"}]`, errSeatNumberRange.Message},
		{"number 1000", `[{"x":0,"y":0,"type":"seat","group":"A","number":1000}]`, errSeatNumberRange.Message},
		{"number negative", `[{"x":0,"y":0,"type":"seat","group":"A","number":-3}]`, errSeatNumberRange.Message},
		{"number twice", `[{"x":0,"y":0,"type":"seat","group":"A","number":7},
			{"x":5,"y":5,"type":"seat","group":"A","number":7}]`, messages.TextWith("locations.seat_number_taken", "A-07")},
	}
	for _, testCase := range testCases {
		_, err := ParseCells(testCase.cellsJSON, 10, 8, testSeatGroups)
		checkUserErrorMessage(t, testCase.description, err, testCase.expectedMessage)
	}

	// The same number in different groups is allowed
	cells, err := ParseCells(`[{"x":0,"y":0,"type":"seat","group":"A","number":7},{"x":1,"y":0,"type":"seat","group":"VIP","number":7}]`,
		10, 8, testSeatGroups)
	if err != nil || len(cells) != 2 || cells[1].Group != "VIP" || cells[1].Number != 7 {
		t.Errorf("same number in two groups: %v, %+v", err, cells)
	}
}

// TestParseSeatGroups checks valid group lists and every error case with its message.
func TestParseSeatGroups(t *testing.T) {
	tooManyGroups := make([]string, maxGroupCount+1)
	for i := range tooManyGroups {
		tooManyGroups[i] = fmt.Sprintf(`{"name":"G%d","numbering":"rows"}`, i)
	}
	testCases := []struct {
		description     string
		groupsJSON      string
		expectedMessage string // "" = valid
	}{
		{"empty = no groups", ``, ""},
		{"empty list", `[]`, ""},
		{"two groups", `[{"name":"A","numbering":"rows"},{"name":"VIP","numbering":"columns"}]`, ""},
		{"umlaut and digit", `[{"name":"Ä1","numbering":"rows"}]`, ""},
		{"broken JSON", `[{"name":`, errInvalidSeatGroups.Message},
		{"null", `null`, errInvalidSeatGroups.Message},
		{"unknown numbering", `[{"name":"A","numbering":"diagonal"}]`, errInvalidSeatGroups.Message},
		{"numbering missing", `[{"name":"A"}]`, errInvalidSeatGroups.Message},
		{"name empty", `[{"name":"","numbering":"rows"}]`, messages.TextWith("locations.group_name_invalid", "")},
		{"name too long", `[{"name":"ABCDEF","numbering":"rows"}]`, messages.TextWith("locations.group_name_invalid", "ABCDEF")},
		{"name with hyphen", `[{"name":"A-B","numbering":"rows"}]`, messages.TextWith("locations.group_name_invalid", "A-B")},
		{"duplicate ignoring case", `[{"name":"A","numbering":"rows"},{"name":"a","numbering":"columns"}]`, messages.TextWith("locations.group_duplicate", "a")},
		{"53 groups", "[" + strings.Join(tooManyGroups, ",") + "]", errTooManySeatGroups.Message},
		{"52 groups", "[" + strings.Join(tooManyGroups[:maxGroupCount], ",") + "]", ""},
	}
	for _, testCase := range testCases {
		seatGroups, err := ParseSeatGroups(testCase.groupsJSON)
		checkUserErrorMessage(t, testCase.description, err, testCase.expectedMessage)
		// Valid always means a list (never nil) – the column requires a list
		if err == nil && seatGroups == nil {
			t.Errorf("%s: nil instead of empty list", testCase.description)
		}
	}
}

// checkUserErrorMessage checks that err carries the expected message as a
// *web.UserError (422) – or is nil if no message is expected.
func checkUserErrorMessage(t *testing.T, description string, err error, expectedMessage string) {
	t.Helper()
	if expectedMessage == "" {
		if err != nil {
			t.Errorf("%s: unexpected error %v", description, err)
		}
		return
	}
	var userError *web.UserError
	if !errors.As(err, &userError) {
		t.Errorf("%s: error %v is not *web.UserError", description, err)
		return
	}
	if userError.Message != expectedMessage || userError.Status != 0 {
		t.Errorf("%s: message %q (status %d), want %q (status 0 = 422)", description, userError.Message, userError.Status, expectedMessage)
	}
}

// TestSeatLabel checks the seat label: two digits, three digits from 100 on.
func TestSeatLabel(t *testing.T) {
	testCases := []struct {
		group         string
		number        int
		expectedLabel string
	}{
		{"A", 7, "A-07"},
		{"B", 12, "B-12"},
		{"VIP", 120, "VIP-120"},
	}
	for _, testCase := range testCases {
		if label := SeatLabel(testCase.group, testCase.number); label != testCase.expectedLabel {
			t.Errorf("SeatLabel(%q, %d) = %q, want %q", testCase.group, testCase.number, label, testCase.expectedLabel)
		}
	}
}

// TestCountSeats checks that only fields of type "seat" are counted.
func TestCountSeats(t *testing.T) {
	cells := []Cell{{Type: "seat"}, {Type: "table"}, {Type: "seat"}, {Type: "label", Text: "S"}, {Type: "seat"}}
	if seatCount := countSeats(cells); seatCount != 3 {
		t.Errorf("countSeats = %d, want 3", seatCount)
	}
	if seatCount := countSeats(nil); seatCount != 0 {
		t.Errorf("countSeats(nil) = %d, want 0", seatCount)
	}
}

// TestLocationInputValidate checks required fields, maximum lengths, the postal code and the optional website.
func TestLocationInputValidate(t *testing.T) {
	// valid returns a valid input, which change modifies for the test case.
	valid := func(change func(input *LocationInput)) LocationInput {
		input := LocationInput{Name: "Bürgerhaus", Street: "Hauptstraße 12", PostalCode: "49074", City: "Osnabrück"}
		change(&input)
		return input
	}
	testCases := []struct {
		description    string
		input          LocationInput
		expectedFields []string
	}{
		{"valid", valid(func(input *LocationInput) {}), nil},
		{"all empty", LocationInput{}, []string{"city", "name", "postal_code", "street"}},
		{"name too long", valid(func(input *LocationInput) { input.Name = strings.Repeat("ä", 101) }), []string{"name"}},
		{"street too long", valid(func(input *LocationInput) { input.Street = strings.Repeat("a", 201) }), []string{"street"}},
		{"postal code invalid", valid(func(input *LocationInput) { input.PostalCode = "49<74" }), []string{"postal_code"}},
		{"postal code too long", valid(func(input *LocationInput) { input.PostalCode = "12345678901" }), []string{"postal_code"}},
		{"postal code of the Netherlands", valid(func(input *LocationInput) { input.PostalCode = "1234 AB" }), nil},
		{"website is optional", valid(func(input *LocationInput) { input.WebsiteURL = "" }), nil},
		{"website https", valid(func(input *LocationInput) { input.WebsiteURL = "https://buergerhaus.example/anfahrt" }), nil},
		{"website without scheme", valid(func(input *LocationInput) { input.WebsiteURL = "buergerhaus.example" }), []string{"website_url"}},
		{"website javascript", valid(func(input *LocationInput) { input.WebsiteURL = "javascript:alert(1)" }), []string{"website_url"}},
		{"website ftp", valid(func(input *LocationInput) { input.WebsiteURL = "ftp://buergerhaus.example" }), []string{"website_url"}},
		{"website with a space", valid(func(input *LocationInput) { input.WebsiteURL = "https://buergerhaus.example/a b" }), []string{"website_url"}},
		{"website too long", valid(func(input *LocationInput) {
			input.WebsiteURL = "https://buergerhaus.example/" + strings.Repeat("a", web.MaxWebsiteURLLength)
		}), []string{"website_url"}},
	}
	for _, testCase := range testCases {
		var fields []string
		for field := range testCase.input.Validate() {
			fields = append(fields, field)
		}
		slices.Sort(fields)
		if !slices.Equal(fields, testCase.expectedFields) {
			t.Errorf("%s: error for %v, want %v", testCase.description, fields, testCase.expectedFields)
		}
	}
}

// TestInputsReportInvalidCharacters checks that characters the database refuses, and control characters, are
// reported at their field, and that a more precise message at the same field wins.
func TestInputsReportInvalidCharacters(t *testing.T) {
	invalidCharacters := messages.Text("common.invalid_characters")
	size := 10
	valid := LocationInput{Name: "Halle", Street: "Weg 1", PostalCode: "49074", City: "Ort", WebsiteURL: "https://halle.example"}
	testCases := []struct {
		description     string
		change          func(input *LocationInput)
		field           string
		expectedMessage string
	}{
		{"name", func(input *LocationInput) { input.Name = "Hal\x00le" }, "name", invalidCharacters},
		{"street", func(input *LocationInput) { input.Street = "Weg\xff 1" }, "street", invalidCharacters},
		{"city", func(input *LocationInput) { input.City = "Or\x1bt" }, "city", invalidCharacters},
		{"website with broken UTF-8", func(input *LocationInput) { input.WebsiteURL = "https://halle.example/\xff" }, "website_url", invalidCharacters},
		{"postal code has its own message", func(input *LocationInput) { input.PostalCode = "49\x00074" }, "postal_code", messages.Text("common.postal_code_invalid")},
		{"too long comes first", func(input *LocationInput) { input.Name = strings.Repeat("\x00", maxNameLength+1) }, "name",
			messages.TextWith("locations.too_long", maxNameLength)},
	}
	for _, testCase := range testCases {
		input := valid
		testCase.change(&input)
		if fieldErrors := input.Validate(); len(fieldErrors) != 1 || fieldErrors[testCase.field] != testCase.expectedMessage {
			t.Errorf("%s: %v, want only %s: %q", testCase.description, fieldErrors, testCase.field, testCase.expectedMessage)
		}
	}
	plan := SeatingPlanInput{Name: "Hal\x00le", Width: &size, Height: &size}
	if fieldErrors := plan.Validate(); len(fieldErrors) != 1 || fieldErrors["name"] != invalidCharacters {
		t.Errorf("seating plan: %v, want only name: %q", fieldErrors, invalidCharacters)
	}
}

// TestLocationInputNormalize checks that spaces at the edges disappear.
func TestLocationInputNormalize(t *testing.T) {
	input := LocationInput{Name: " Halle ", Street: "\tWeg 1 ", PostalCode: " 49074", City: "Ort ", WebsiteURL: "  https://halle.example "}
	input.Normalize()
	if input != (LocationInput{Name: "Halle", Street: "Weg 1", PostalCode: "49074", City: "Ort", WebsiteURL: "https://halle.example"}) {
		t.Errorf("Normalize = %+v", input)
	}
}

// TestSeatingPlanInputValidate checks name and grid size (5–120).
func TestSeatingPlanInputValidate(t *testing.T) {
	size := func(value int) *int { return &value }
	testCases := []struct {
		description    string
		input          SeatingPlanInput
		expectedFields []string
	}{
		{"valid", SeatingPlanInput{Name: "Halle", Width: size(40), Height: size(30)}, nil},
		{"limits", SeatingPlanInput{Name: "Halle", Width: size(5), Height: size(120)}, nil},
		{"all empty", SeatingPlanInput{}, []string{"height", "name", "width"}},
		{"too small", SeatingPlanInput{Name: "Halle", Width: size(4), Height: size(30)}, []string{"width"}},
		{"too large", SeatingPlanInput{Name: "Halle", Width: size(40), Height: size(121)}, []string{"height"}},
		{"name too long", SeatingPlanInput{Name: strings.Repeat("x", 101), Width: size(40), Height: size(30)}, []string{"name"}},
	}
	for _, testCase := range testCases {
		var fields []string
		for field := range testCase.input.Validate() {
			fields = append(fields, field)
		}
		slices.Sort(fields)
		if !slices.Equal(fields, testCase.expectedFields) {
			t.Errorf("%s: error for %v, want %v", testCase.description, fields, testCase.expectedFields)
		}
	}
}

// TestAddress checks the single-line address.
func TestAddress(t *testing.T) {
	location := Location{Street: "Hauptstraße 12", PostalCode: "49074", City: "Osnabrück"}
	if address := location.Address(); address != "Hauptstraße 12, 49074 Osnabrück" {
		t.Errorf("Address = %q", address)
	}
}

// TestParseCellsKeepsBlock checks that a block and its reason survive ParseCells and the JSON round
// trip through the database column (the plan is saved as the parsed cells), and that plans without
// a block do not get the keys.
func TestParseCellsKeepsBlock(t *testing.T) {
	cells, err := ParseCells(`[{"x":0,"y":0,"type":"seat","group":"A","number":1,"blocked":true,"blockNote":"Orga-Tisch"},
		{"x":1,"y":0,"type":"seat","group":"A","number":2}]`, 10, 8, testSeatGroups)
	if err != nil {
		t.Fatalf("valid plan: %v", err)
	}
	if !cells[0].Blocked || cells[0].BlockNote != "Orga-Tisch" || cells[1].Blocked || cells[1].BlockNote != "" {
		t.Errorf("block lost or spread: %+v", cells)
	}
	savedJSON, err := json.Marshal(cells)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Count(string(savedJSON), `"blocked"`) != 1 || strings.Count(string(savedJSON), `"blockNote"`) != 1 {
		t.Errorf("only the blocked seat carries the keys: %s", savedJSON)
	}
}

// TestFindSeat checks that FindSeat returns the seat with its block and only finds seats with the
// exact group and number.
func TestFindSeat(t *testing.T) {
	cells := []Cell{
		{X: 0, Y: 0, Type: "seat", Group: "A", Number: 1, Blocked: true, BlockNote: "Orga-Tisch"},
		{X: 1, Y: 0, Type: "seat", Group: "A", Number: 2},
		{X: 2, Y: 0, Type: "table", Group: "A", Number: 3}, // not a seat
	}
	seat, hasSeat := FindSeat(cells, "A", 1)
	if !hasSeat || !seat.Blocked || seat.BlockNote != "Orga-Tisch" {
		t.Errorf("A-01: %+v, %v", seat, hasSeat)
	}
	if _, hasSeat := FindSeat(cells, "A", 3); hasSeat {
		t.Error("a table is no seat")
	}
	if _, hasSeat := FindSeat(cells, "a", 1); hasSeat {
		t.Error("the group spelling must match exactly")
	}
	if !HasSeat(cells, "A", 2) || HasSeat(cells, "B", 1) {
		t.Error("HasSeat disagrees with FindSeat")
	}
}
