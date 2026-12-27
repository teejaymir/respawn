// Fuzz test for the seating plan editor input. ParseCells receives the JSON
// that the browser sends for a whole grid; the fuzzer varies that JSON and
// the grid size. Only panics fail – errors are the expected answer to broken
// input. Run with `go test -fuzz` (see docs/entwicklung/tests.md).

package locations

import (
	"testing"
)

// clampGridSize maps any fuzzed integer into [minGridSize, maxGridSize].
// ParseCells is only ever called with validated sizes (isValidGridSize), so
// the fuzzer must not feed it sizes outside that range.
func clampGridSize(size int) int {
	span := maxGridSize - minGridSize + 1
	offset := size % span
	if offset < 0 {
		offset += span // Go's % keeps the sign of the dividend
	}
	return minGridSize + offset
}

// FuzzParseCells feeds arbitrary cell JSON and grid sizes into ParseCells.
// The seat groups are fixed (one group "A"), so seat numbers and group
// references in the seeds are meaningful.
func FuzzParseCells(f *testing.F) {
	// Valid seeds: empty list, one cell per tile type (from TileTypes).
	f.Add(`[]`, 10, 8)
	for _, tileType := range TileTypes {
		switch {
		case tileType.Code == seatTileType:
			f.Add(`[{"x":0,"y":0,"type":"seat","group":"A","number":1}]`, 10, 8)
		case tileType.Code == "label":
			f.Add(`[{"x":0,"y":0,"type":"label","text":"Ä"}]`, 10, 8)
		case tileType.DirectionKind != "":
			f.Add(`[{"x":0,"y":0,"type":"arrow","direction":"left"}]`, 10, 8)
		default:
			f.Add(`[{"x":0,"y":0,"type":"`+tileType.Code+`"}]`, 10, 8)
		}
	}
	// Invalid seeds: cell outside the grid, duplicate seat number, garbage.
	f.Add(`[{"x":10,"y":0,"type":"seat"}]`, 10, 8)
	f.Add(`[{"x":-1,"y":-1,"type":"wall"}]`, 10, 8)
	f.Add(`[{"x":0,"y":0,"type":"seat","group":"A","number":3},{"x":1,"y":0,"type":"seat","group":"A","number":3}]`, 10, 8)
	f.Add(`[{"x":0,"y":0,"type":"seat","group":"Z","number":1}]`, 10, 8)
	f.Add(`[{"x":0,"y":0,"type":"seat","group":"A","number":1,"blocked":true,"blockNote":"Orga-Tisch"}]`, 10, 8)
	f.Add(`[{"x":0,"y":0,"type":"wall","blocked":true,"blockNote":" \n"}]`, 10, 8)
	f.Add(`null`, 10, 8)
	f.Add(`[{"x":0,`, 10, 8)
	f.Add(``, 0, 0)
	f.Add(`[{"x":1e308,"y":"x","type":[]}]`, -5, 9999)

	seatGroups := []SeatGroup{{Name: "A", Numbering: NumberingRows}}
	f.Fuzz(func(t *testing.T, cellsJSON string, width, height int) {
		ParseCells(cellsJSON, clampGridSize(width), clampGridSize(height), seatGroups)
	})
}
