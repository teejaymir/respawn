// Checking what the editor of a seating plan sends as JSON: first the groups, then the fields, whose seats refer to them.

package locations

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"respawn/internal/messages"
	"respawn/internal/textcheck"
	"respawn/web"
)

// Messages for invalid seating plan data. They only occur if the editor
// is faulty or someone sends data by hand – therefore kept brief.
var (
	errInvalidCells      = &web.UserError{Message: messages.Text("locations.cells_invalid")}
	errUnknownTileType   = &web.UserError{Message: messages.Text("locations.tile_type_unknown")}
	errCellOutsideGrid   = &web.UserError{Message: messages.Text("locations.cell_outside_grid")}
	errDuplicateCell     = &web.UserError{Message: messages.Text("locations.cell_duplicate")}
	errInvalidDirection  = &web.UserError{Message: messages.Text("locations.direction_invalid")}
	errInvalidText       = &web.UserError{Message: messages.Text("locations.text_invalid")}
	errInvalidSeatGroups = &web.UserError{Message: messages.Text("locations.groups_invalid")}
	errTooManySeatGroups = &web.UserError{Message: messages.TextWith("locations.groups_too_many", planLimits)}
	errSeatNumberRange   = &web.UserError{Message: messages.TextWith("locations.seat_number_range", planLimits)}
	errInvalidBlock      = &web.UserError{Message: messages.TextWith("locations.block_invalid", planLimits)}
)

// ---------- Checking the groups ----------

// ParseSeatGroups checks the groups that the editor sends as JSON: known
// order (rows/columns), name of 1–5 letters or digits, no name
// twice (ignoring upper/lower case), at most maxGroupCount groups. An
// empty string means "no groups" (this is how an editor saves that does not
// know any groups yet). Errors are *web.UserError (422). The order
// stays as sent – it determines the colors in the editor.
func ParseSeatGroups(groupsJSON string) ([]SeatGroup, error) {
	// 1. Read JSON; empty = no groups, null or broken = error
	if groupsJSON == "" {
		return []SeatGroup{}, nil
	}
	var seatGroups []SeatGroup
	if err := json.Unmarshal([]byte(groupsJSON), &seatGroups); err != nil || seatGroups == nil {
		return nil, errInvalidSeatGroups
	}
	if len(seatGroups) > maxGroupCount {
		return nil, errTooManySeatGroups
	}

	// 2. Check each group
	isNameTaken := make(map[string]bool, len(seatGroups))
	for _, seatGroup := range seatGroups {
		if seatGroup.Numbering != NumberingRows && seatGroup.Numbering != NumberingColumns {
			return nil, errInvalidSeatGroups
		}
		if !seatGroupNamePattern.MatchString(seatGroup.Name) {
			return nil, &web.UserError{Message: messages.TextWith("locations.group_name_invalid", seatGroup.Name)}
		}
		lowerName := strings.ToLower(seatGroup.Name)
		if isNameTaken[lowerName] {
			return nil, &web.UserError{Message: messages.TextWith("locations.group_duplicate", seatGroup.Name)}
		}
		isNameTaken[lowerName] = true
	}
	return seatGroups, nil
}

// ---------- Checking the fields ----------

// ParseCells checks the fields that the editor sends as JSON against a
// grid of width × height: not more fields than the grid has, known type, position in the grid, no position
// twice, direction exactly for types with a direction, text exactly for the type "label",
// group and number only for seats (group from seatGroups, checked beforehand with
// ParseSeatGroups; number 1–999 and unique within the group), a block (and its reason) only on
// seats, see hasValidBlock.
// Errors are *web.UserError (422). The list comes back sorted by Y,
// then X – so what is saved is independent of the order in the editor.
func ParseCells(cellsJSON string, width, height int, seatGroups []SeatGroup) ([]Cell, error) {
	// 1. Read JSON; null or empty does not count as an empty list, but as an error
	var cells []Cell
	if err := json.Unmarshal([]byte(cellsJSON), &cells); err != nil || cells == nil {
		return nil, errInvalidCells
	}
	if len(cells) > width*height {
		return nil, errInvalidCells // more fields than positions: at least one is there twice or outside, do not check them all
	}

	// 2. Check each field
	isKnownGroup := make(map[string]bool, len(seatGroups))
	for _, seatGroup := range seatGroups {
		isKnownGroup[seatGroup.Name] = true
	}
	isNumberTaken := map[string]bool{} // seat label (A-07) → already used
	isOccupied := make(map[[2]int]bool, len(cells))
	for _, cell := range cells {
		tileType, isKnown := findTileType(cell.Type)
		if !isKnown {
			return nil, errUnknownTileType
		}
		if cell.X < 0 || cell.X >= width || cell.Y < 0 || cell.Y >= height {
			return nil, errCellOutsideGrid
		}
		position := [2]int{cell.X, cell.Y}
		if isOccupied[position] {
			return nil, errDuplicateCell
		}
		isOccupied[position] = true
		if !hasValidDirection(cell, tileType) {
			return nil, errInvalidDirection
		}
		if !hasValidText(cell, tileType) {
			return nil, errInvalidText
		}
		if err := checkSeatGroup(cell, isKnownGroup, isNumberTaken); err != nil {
			return nil, err
		}
		if !hasValidBlock(cell) {
			return nil, errInvalidBlock
		}
	}

	// 3. Sort: row by row from top to bottom, within the row from left to right
	slices.SortFunc(cells, func(first, second Cell) int {
		if first.Y != second.Y {
			return first.Y - second.Y
		}
		return first.X - second.X
	})
	return cells, nil
}

// hasValidDirection reports whether the direction fits the field type: types without
// direction must not have one, types with a direction need an allowed value.
func hasValidDirection(cell Cell, tileType TileType) bool {
	if tileType.DirectionKind == "" {
		return cell.Direction == ""
	}
	return slices.Contains(directionsByKind[tileType.DirectionKind], cell.Direction)
}

// hasValidText reports whether the text fits the field type: only "label" has text,
// and exactly one visible character (rune, so umlauts too).
//
// Visible means letter, digit, punctuation or symbol (emoji included). Spaces,
// control and format characters (zero width joiner U+200D, zero width space
// U+200B …) and lone combining marks (variation selector U+FE0F …) would
// occupy a field that nobody sees: the editor splits text by Unicode
// characters, so "👨‍👩" arrives as three fields with the joiner in the middle.
// seating-editor.js (writeText) turns the same characters into floor.
func hasValidText(cell Cell, tileType TileType) bool {
	if !tileType.HasText {
		return cell.Text == ""
	}
	if utf8.RuneCountInString(cell.Text) != 1 {
		return false
	}
	character, _ := utf8.DecodeRuneInString(cell.Text)
	return isVisibleCharacter(character)
}

// isVisibleCharacter reports whether a character can stand alone as a visible
// text field: letter, digit, punctuation or symbol.
func isVisibleCharacter(character rune) bool {
	return unicode.In(character, unicode.Letter, unicode.Number, unicode.Punct, unicode.Symbol)
}

// hasValidBlock reports whether the block of the field is valid: only a seat can be blocked (also
// one without a group – a property of the chair, it applies once the seat has a number), the reason
// only comes with a block, has at most MaxBlockNoteLength characters (runes, like the database
// check), no space at either end and fits on one line (textcheck.IsLine: a line break would break the
// tooltip and the list of blocked seats). The editor trims the reason the same way, so a
// reason that fails here only comes from hand-made data.
func hasValidBlock(cell Cell) bool {
	if !cell.Blocked {
		return cell.BlockNote == ""
	}
	if cell.Type != seatTileType {
		return false
	}
	if utf8.RuneCountInString(cell.BlockNote) > MaxBlockNoteLength || cell.BlockNote != strings.TrimSpace(cell.BlockNote) {
		return false
	}
	return textcheck.IsLine(cell.BlockNote)
}

// checkSeatGroup checks group and number of a field: only seats may have them,
// a number never without a group, the group must exist in the plan
// (exact spelling – the editor also renames the seats when renaming
// the group), the number is 1–999 and still free in the group. Used
// numbers are tracked by isNumberTaken (across all fields).
func checkSeatGroup(cell Cell, isKnownGroup, isNumberTaken map[string]bool) error {
	if cell.Group == "" && cell.Number == 0 {
		return nil // seat without group or other field type – nothing to check
	}
	if cell.Type != seatTileType || cell.Group == "" {
		return errInvalidCells
	}
	if !isKnownGroup[cell.Group] {
		return &web.UserError{Message: messages.TextWith("locations.seat_group_unknown", cell.Group)}
	}
	if cell.Number < 1 || cell.Number > maxSeatNumber {
		return errSeatNumberRange
	}
	seatLabel := SeatLabel(cell.Group, cell.Number)
	if isNumberTaken[seatLabel] {
		return &web.UserError{Message: messages.TextWith("locations.seat_number_taken", seatLabel)}
	}
	isNumberTaken[seatLabel] = true
	return nil
}
