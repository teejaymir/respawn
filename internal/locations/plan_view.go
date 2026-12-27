// Read-only view of a seating plan: what a page needs to draw the plan without the editor –
// the seat map on the event page and the seat assignment of the orga (internal/seats).
//
// The editor (web/static/js/seating-editor.js) draws walls, windows and doors in the browser
// from their neighbours. The view needs the same shapes without JavaScript, so the rules are
// repeated here (wallConnections, isHorizontalOpening, the SVG paths) – a change to one of the
// two copies must be made in the other as well.

package locations

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
)

// ViewCell is a field of the plan that is not floor, ready for the template. Column and Row
// are the 1-based grid position (CSS grid-column/grid-row); floor cells are not listed.
type ViewCell struct {
	Column    int
	Row       int
	Type      string // TileType.Code; also the CSS modifier seating-cell--<type>
	Direction string // only arrows
	Text      string // only "label"
	HasIcon   bool   // symbol from seating-icons.svg (id = Type)
	// Seats: group and number (empty and 0 for seats without a group, which cannot be
	// reserved), the label (A-07) and the colour number of the group (1–8, 0 = none).
	SeatGroup  string
	SeatNumber int
	SeatLabel  string
	GroupColor int
	// Walls, windows and doors: the line through the cell (SVG path in a 12×12 view box)
	// and whether it is the filled square of a wall without neighbours.
	LinePath   string
	IsLoneWall bool
}

// IsSeat reports whether the cell is a seat.
func (cell ViewCell) IsSeat() bool { return cell.Type == seatTileType }

// IsReservable reports whether the seat can be reserved: only seats with a group and number.
func (cell ViewCell) IsReservable() bool { return cell.IsSeat() && cell.SeatGroup != "" }

// PlanView is a seating plan prepared for drawing: size and the cells that are not floor, in
// the order of the plan (row by row).
type PlanView struct {
	Width  int
	Height int
	Cells  []ViewCell
}

// groupColorCount is the number of group colours (--color-seating-group-1 … -8 in tokens.css,
// GROUP_COLOR_COUNT in seating-editor.js); after eight groups the colours repeat.
const groupColorCount = 8

// Tile types that connect as walls (wallConnectingTypes in seating-editor.js).
const (
	wallTileType   = "wall"
	windowTileType = "window"
	doorTileType   = "door"
)

// Segments of the wall line from the cell centre to an edge or corner (WALL_SEGMENT_PATHS in
// seating-editor.js), the lone wall and the lines of windows and doors.
const (
	loneWallPath          = "M4.5 4.5h3v3h-3z"
	horizontalOpeningPath = "M0 6H12"
	verticalOpeningPath   = "M6 0V12"
)

// wallSegment is one side or corner a wall can connect to, in the order of the editor.
type wallSegment struct {
	path        string
	isConnected func(connections wallConnections) bool
}

// wallSegments lists the segments in the order of WALL_SEGMENT_PATHS, so that the path text is
// the same as in the editor.
var wallSegments = []wallSegment{
	{"M6 6V0", func(connections wallConnections) bool { return connections.up }},
	{"M6 6H12", func(connections wallConnections) bool { return connections.right }},
	{"M6 6V12", func(connections wallConnections) bool { return connections.down }},
	{"M6 6H0", func(connections wallConnections) bool { return connections.left }},
	{"M6 6L12 0", func(connections wallConnections) bool { return connections.upRight }},
	{"M6 6L12 12", func(connections wallConnections) bool { return connections.downRight }},
	{"M6 6L0 12", func(connections wallConnections) bool { return connections.downLeft }},
	{"M6 6L0 0", func(connections wallConnections) bool { return connections.upLeft }},
}

// wallConnections says to which sides and corners a cell borders a wall neighbour.
type wallConnections struct {
	up, right, down, left                bool
	upRight, downRight, downLeft, upLeft bool
}

// NewPlanView prepares a seating plan for drawing: grid positions, group colours, seat labels
// and the lines of walls, windows and doors.
func NewPlanView(plan SeatingPlan) PlanView {
	// 1. Index the cells by position and the groups by name (colour = position in the editor)
	cellsByPosition := make(map[[2]int]Cell, len(plan.Cells))
	for _, cell := range plan.Cells {
		cellsByPosition[[2]int{cell.X, cell.Y}] = cell
	}
	colorByGroup := make(map[string]int, len(plan.SeatGroups))
	for index, seatGroup := range plan.SeatGroups {
		colorByGroup[seatGroup.Name] = index%groupColorCount + 1
	}

	// 2. One view cell per stored cell
	view := PlanView{Width: plan.Width, Height: plan.Height, Cells: make([]ViewCell, 0, len(plan.Cells))}
	for _, cell := range plan.Cells {
		viewCell := ViewCell{Column: cell.X + 1, Row: cell.Y + 1, Type: cell.Type, Direction: cell.Direction, Text: cell.Text}
		if tileType, isKnown := findTileType(cell.Type); isKnown {
			viewCell.HasIcon = tileType.HasIcon
		}
		switch cell.Type {
		case seatTileType:
			if cell.Group != "" {
				viewCell.SeatGroup, viewCell.SeatNumber = cell.Group, cell.Number
				viewCell.SeatLabel = SeatLabel(cell.Group, cell.Number)
				viewCell.GroupColor = colorByGroup[cell.Group]
			}
		case wallTileType:
			viewCell.LinePath, viewCell.IsLoneWall = wallLinePath(findWallConnections(cellsByPosition, cell.X, cell.Y))
		case windowTileType, doorTileType:
			viewCell.LinePath = verticalOpeningPath
			if isHorizontalOpening(findWallConnections(cellsByPosition, cell.X, cell.Y)) {
				viewCell.LinePath = horizontalOpeningPath
			}
		}
		view.Cells = append(view.Cells, viewCell)
	}
	return view
}

// findWallConnections returns the wall neighbours of the cell at (x, y), like wallConnections in
// seating-editor.js: walls, windows and doors connect to the four sides; a corner only counts if a
// wall (not a window or door) lies there and neither of the two neighbouring sides connects –
// otherwise a small triangle would appear next to the corner. Cells outside the grid are not in
// the map and so never connect.
func findWallConnections(cellsByPosition map[[2]int]Cell, x, y int) wallConnections {
	isConnecting := func(x, y int) bool {
		cell, exists := cellsByPosition[[2]int{x, y}]
		return exists && (cell.Type == wallTileType || cell.Type == windowTileType || cell.Type == doorTileType)
	}
	isWall := func(x, y int) bool {
		cell, exists := cellsByPosition[[2]int{x, y}]
		return exists && cell.Type == wallTileType
	}
	connections := wallConnections{
		up:    isConnecting(x, y-1),
		right: isConnecting(x+1, y),
		down:  isConnecting(x, y+1),
		left:  isConnecting(x-1, y),
	}
	connections.upRight = !connections.up && !connections.right && isWall(x+1, y-1)
	connections.downRight = !connections.down && !connections.right && isWall(x+1, y+1)
	connections.downLeft = !connections.down && !connections.left && isWall(x-1, y+1)
	connections.upLeft = !connections.up && !connections.left && isWall(x-1, y-1)
	return connections
}

// wallLinePath joins the segments of the connected sides and corners into one path (createWallLine
// in seating-editor.js); without any connection it returns the small square and true.
func wallLinePath(connections wallConnections) (path string, isLoneWall bool) {
	var segmentPaths strings.Builder
	for _, segment := range wallSegments {
		if segment.isConnected(connections) {
			segmentPaths.WriteString(segment.path)
		}
	}
	if segmentPaths.Len() == 0 {
		return loneWallPath, true
	}
	return segmentPaths.String(), false
}

// isHorizontalOpening decides the direction of a window or door (isHorizontalOpening in
// seating-editor.js): horizontal if a wall connects on the left or right, vertical if one lies
// above or below, without any neighbour horizontal.
func isHorizontalOpening(connections wallConnections) bool {
	if connections.left || connections.right {
		return true
	}
	return !(connections.up || connections.down)
}

// ---------- Seat labels ----------

// ErrInvalidSeatLabel: the text is not a seat label like A-07.
var ErrInvalidSeatLabel = errors.New("invalid seat label")

// maxSeatLabelLength limits a seat label from a form: a group of at most five characters
// (letters may take several bytes), the hyphen and three digits.
const maxSeatLabelLength = 40

// seatLabelPattern is the label SeatLabel builds: group name, hyphen, number with at least two
// digits (no sign, at most three digits).
var seatLabelPattern = regexp.MustCompile(`^([\p{L}\p{N}]{1,5})-([0-9]{2,3})$`)

// ParseSeatLabel reads a seat label like "A-07" (from a form) back into group and number – the
// counterpart of SeatLabel. Only labels SeatLabel can produce are accepted: "A-7" or "A-007" are
// not the label of seat A 7. Whether the seat exists is up to the plan (FindSeat).
func ParseSeatLabel(label string) (group string, number int, err error) {
	if len(label) > maxSeatLabelLength {
		return "", 0, ErrInvalidSeatLabel
	}
	parts := seatLabelPattern.FindStringSubmatch(label)
	if parts == nil {
		return "", 0, ErrInvalidSeatLabel
	}
	number, err = strconv.Atoi(parts[2])
	if err != nil || number < 1 || number > maxSeatNumber || SeatLabel(parts[1], number) != label {
		return "", 0, ErrInvalidSeatLabel
	}
	return parts[1], number, nil
}

// FindSeat returns the seat with this group and number (exact spelling, like the groups in the
// editor) – with its block, if the plan blocks it; false if the cells have no such seat.
func FindSeat(cells []Cell, group string, number int) (Cell, bool) {
	for _, cell := range cells {
		if cell.Type == seatTileType && cell.Group == group && cell.Number == number {
			return cell, true
		}
	}
	return Cell{}, false
}

// HasSeat reports whether the cells contain a seat with this group and number.
func HasSeat(cells []Cell, group string, number int) bool {
	_, hasSeat := FindSeat(cells, group, number)
	return hasSeat
}
