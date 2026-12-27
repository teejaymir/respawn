// Data model of the seating plans: size, fields, seat groups and field types.

package locations

import (
	"fmt"
	"regexp"
	"time"
	"unicode/utf8"

	"respawn/internal/messages"
	"respawn/internal/textcheck"
)

// ---------- Limits ----------

// Limits of a seating plan (like the checks in migration 0009_locations).
const (
	minGridSize   = 5   // fields per direction, at least
	maxGridSize   = 120 // fields per direction, at most
	maxGroupCount = 52  // groups per seating plan, at most
	maxSeatNumber = 999 // highest seat number within a group
)

// MaxBlockNoteLength limits the reason of a blocked seat, in the editor (Cell.BlockNote) and in the
// seat assignment of an event (like the check on event_seats.block_note, migration 0024_event_seats).
// internal/seats uses this constant too, so the limit exists only once.
const MaxBlockNoteLength = 100

// seatingPlanLimits are the limits of a seating plan that the forms and the
// editor need as well: input attributes (min, max, maxlength) via the template
// data, checks and messages in seating-editor.js via data-plan. So they are
// defined only here – changing maxGridSize changes the editor too.
type seatingPlanLimits struct {
	MinGridSize   int `json:"minGridSize"`
	MaxGridSize   int `json:"maxGridSize"`
	MaxNameLength int `json:"maxNameLength"`
	MaxGroupCount int `json:"maxGroupCount"`
	MaxSeatNumber int `json:"maxSeatNumber"`
	// MaxBlockNoteLength: the reason of a blocked seat
	MaxBlockNoteLength int `json:"maxBlockNoteLength"`
}

// planLimits holds the limits from the constants above for templates and editor.
var planLimits = seatingPlanLimits{
	MinGridSize:        minGridSize,
	MaxGridSize:        maxGridSize,
	MaxNameLength:      maxNameLength,
	MaxGroupCount:      maxGroupCount,
	MaxSeatNumber:      maxSeatNumber,
	MaxBlockNoteLength: MaxBlockNoteLength,
}

// ---------- Seating plans ----------

// Cell is a field of the seating plan that is not floor. Direction exists only
// for types with a direction (arrow only), Text only for the type "label",
// Group and Number only for seats ("seat") – a seat without a group has no
// number either. Blocked and BlockNote are only for seats too: the seat is never meant for
// guests (orga table, emergency exit, broken chair). Both are omitted when empty, so plans saved
// before they existed stay valid as they are.
type Cell struct {
	X         int    `json:"x"`
	Y         int    `json:"y"`
	Type      string `json:"type"`
	Direction string `json:"direction,omitempty"`
	Text      string `json:"text,omitempty"`
	Group     string `json:"group,omitempty"`  // name of a SeatGroup of the plan
	Number    int    `json:"number,omitempty"` // 1–999, unique within the group
	// Blocked: events that use the plan block this seat for participants (internal/seats); the
	// orga can still assign it in the seat assignment.
	Blocked bool `json:"blocked,omitempty"`
	// BlockNote says why the seat is blocked ("Orga-Tisch"); only together with Blocked.
	BlockNote string `json:"blockNote,omitempty"`
}

// IsReservableSeat reports whether the field is a seat with a group and number – only those can be
// reserved (a seat without a group is drawn but has no label).
func (cell Cell) IsReservableSeat() bool { return cell.Type == seatTileType && cell.Group != "" }

// SeatGroup is a group of seats; its name is the part before the
// hyphen in the seat label (A-01).
type SeatGroup struct {
	Name      string `json:"name"`
	Numbering string `json:"numbering"` // NumberingRows or NumberingColumns
}

// Order in which "Nummerieren" in the editor numbers the seats of a group.
const (
	NumberingRows    = "rows"    // row by row: left → right, then the next row
	NumberingColumns = "columns" // column by column: top → bottom, then the next column
)

// seatGroupNamePattern: 1–5 letters or digits (umlauts too), e.g. A, B2, VIP.
var seatGroupNamePattern = regexp.MustCompile(`^[\p{L}\p{N}]{1,5}$`)

// SeatLabel builds the seat label from group and number: "A-07",
// from 100 on three digits ("VIP-120").
func SeatLabel(group string, number int) string {
	return fmt.Sprintf("%s-%02d", group, number)
}

// SeatingPlan is a seating plan of a location: a grid of Width × Height
// fields. Cells and SeatGroups come from JSONB columns (only loaded for the
// single plan).
type SeatingPlan struct {
	ID         int64       `db:"id"`
	LocationID int64       `db:"location_id"`
	Name       string      `db:"name"`
	Width      int         `db:"width"`
	Height     int         `db:"height"`
	Cells      []Cell      `db:"cells"`
	SeatGroups []SeatGroup `db:"seat_groups"` // in the order of the editor
	SeatCount  int         `db:"seat_count"`
	EventCount int         `db:"event_count"` // events that use the plan (only for "may delete")
	CreatedAt  time.Time   `db:"created_at"`
	UpdatedAt  time.Time   `db:"updated_at"`
}

// CanDelete reports whether the seating plan may be deleted: only if no event uses it.
func (plan SeatingPlan) CanDelete() bool {
	return plan.EventCount == 0
}

// countSeats counts the seats of a seating plan (column seat_count).
func countSeats(cells []Cell) int {
	seatCount := 0
	for _, cell := range cells {
		if cell.Type == seatTileType {
			seatCount++
		}
	}
	return seatCount
}

// ---------- Input ----------

// SeatingPlanInput holds name and size of a seating plan from the form.
// Width and Height are nil if the value is missing or not a number.
type SeatingPlanInput struct {
	Name   string
	Width  *int
	Height *int
}

// Validate returns error messages per form field (name, width, height); empty
// means valid.
func (input SeatingPlanInput) Validate() map[string]string {
	fieldErrors := map[string]string{}
	switch {
	case input.Name == "":
		fieldErrors["name"] = messages.Text("locations.name_required")
	case utf8.RuneCountInString(input.Name) > maxNameLength:
		fieldErrors["name"] = messages.TextWith("locations.too_long", maxNameLength)
	case !textcheck.IsLine(input.Name):
		fieldErrors["name"] = messages.Text("common.invalid_characters")
	}
	sizeMessage := messages.TextWith("locations.grid_size_invalid", planLimits)
	if !isValidGridSize(input.Width) {
		fieldErrors["width"] = sizeMessage
	}
	if !isValidGridSize(input.Height) {
		fieldErrors["height"] = sizeMessage
	}
	return fieldErrors
}

// isValidGridSize reports whether a grid size is given and lies between
// minGridSize and maxGridSize.
func isValidGridSize(size *int) bool {
	return size != nil && *size >= minGridSize && *size <= maxGridSize
}

// SeatingPlanContent is everything the editor of a seating plan saves at once. Cells and seat groups are
// already checked (ParseCells, ParseSeatGroups).
type SeatingPlanContent struct {
	Name       string
	Width      int
	Height     int
	Cells      []Cell
	SeatGroups []SeatGroup
}

// ---------- Field types ----------

// Kinds of direction of a field type (TileType.DirectionKind).
const (
	directionKindArrow = "arrow" // arrow: up, right, down, left
)

// directionsByKind lists the allowed directions per kind.
var directionsByKind = map[string][]string{
	directionKindArrow: {"up", "right", "down", "left"},
}

// TileType describes a field type of the seating plan.
type TileType struct {
	Code          string // value of Cell.Type, also CSS modifier (seating-cell--<code>)
	Label         string // label in the toolbar
	DirectionKind string // "" = no direction, "arrow" = up/right/down/left
	HasText       bool   // only "label": one character
	HasIcon       bool   // symbol from web/static/img/seating-icons.svg (id = Code) instead of color only
}

// TileTypes is the catalog of all field types; the order is that of the
// toolbar in the editor. Floor is not a type – empty fields are not
// stored.
var TileTypes = []TileType{
	{Code: "wall", Label: messages.Text("locations.tile_wall")},
	{Code: "window", Label: messages.Text("locations.tile_window")},
	{Code: "door", Label: messages.Text("locations.tile_door")},
	{Code: "table", Label: messages.Text("locations.tile_table")},
	{Code: "seat", Label: messages.Text("locations.tile_seat")},
	{Code: "label", Label: messages.Text("locations.tile_text"), HasText: true},
	{Code: "arrow", Label: messages.Text("locations.tile_arrow"), DirectionKind: directionKindArrow, HasIcon: true},
	{Code: "emergency_exit", Label: messages.Text("locations.tile_emergency_exit"), HasIcon: true},
	{Code: "info", Label: messages.Text("locations.tile_info"), HasIcon: true},
	{Code: "toilet", Label: messages.Text("locations.tile_toilet"), HasIcon: true},
	{Code: "catering", Label: messages.Text("locations.tile_catering"), HasIcon: true},
	{Code: "device", Label: messages.Text("locations.tile_device"), HasIcon: true},
}

// seatTileType is the code of the field type "Platz" (counted in seat_count).
const seatTileType = "seat"

// findTileType looks up a field type in the catalog.
func findTileType(code string) (TileType, bool) {
	for _, tileType := range TileTypes {
		if tileType.Code == code {
			return tileType, true
		}
	}
	return TileType{}, false
}
