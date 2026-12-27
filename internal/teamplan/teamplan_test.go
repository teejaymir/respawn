// Tests of the rule functions and input checks of the team planning (without database).

package teamplan

import (
	"testing"
	"time"
)

// berlin is the time zone of the tests (like APP_TIMEZONE in operation).
var berlin = mustLoadLocation("Europe/Berlin")

// mustLoadLocation loads a time zone or aborts.
func mustLoadLocation(name string) *time.Location {
	location, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return location
}

// at returns a point in time in October 2026 in Berlin (day, hour, minute).
func at(day, hour, minute int) time.Time {
	return time.Date(2026, time.October, day, hour, minute, 0, 0, berlin)
}

// testPlan is a window from Thu 10:00 to Fri 01:00 with 4-hour blocks
// (the last block 22:00–01:00 is shorter).
var testPlan = Plan{EventID: 1, PresenceStartsAt: at(1, 10, 0), PresenceEndsAt: at(2, 1, 0), BlockHours: 4}

// ---------- Blocks ----------

// TestBlocks checks the grid including the short last block.
func TestBlocks(t *testing.T) {
	blocks := testPlan.Blocks()
	if len(blocks) != 4 {
		t.Fatalf("4 blocks expected, %d received", len(blocks))
	}
	if !blocks[0].StartsAt.Equal(at(1, 10, 0)) || !blocks[0].EndsAt.Equal(at(1, 14, 0)) {
		t.Errorf("first block wrong: %v", blocks[0])
	}
	if !blocks[3].StartsAt.Equal(at(1, 22, 0)) || !blocks[3].EndsAt.Equal(at(2, 1, 0)) {
		t.Errorf("last block must end at the window end: %v", blocks[3])
	}
	if (Plan{PresenceStartsAt: at(1, 0, 0), PresenceEndsAt: at(1, 4, 0), BlockHours: 2}).Blocks()[1].EndsAt != at(1, 4, 0) {
		t.Error("exactly fitting window: last block ends at the window end")
	}
}

// TestIsBlockStart checks grid points, window boundaries and points in time between blocks.
func TestIsBlockStart(t *testing.T) {
	cases := []struct {
		moment time.Time
		want   bool
	}{
		{at(1, 10, 0), true},
		{at(1, 18, 0), true},
		{at(1, 22, 0), true},
		{at(1, 22, 0).UTC(), true},
		{at(1, 12, 0), false},
		{at(1, 6, 0), false},
		{at(2, 1, 0), false},
		{at(2, 2, 0), false},
	}
	for _, testCase := range cases {
		if got := testPlan.IsBlockStart(testCase.moment); got != testCase.want {
			t.Errorf("IsBlockStart(%v) = %v, want %v", testCase.moment, got, testCase.want)
		}
	}
}

// TestBlockStartingAt checks a block on the grid, the shortened last block and
// moments that start no block.
func TestBlockStartingAt(t *testing.T) {
	cases := []struct {
		moment    time.Time
		wantEnd   time.Time
		wantFound bool
	}{
		{at(1, 14, 0), at(1, 18, 0), true},
		{at(1, 22, 0).UTC(), at(2, 1, 0), true}, // the last block ends at the window end
		{at(1, 12, 0), time.Time{}, false},
		{at(2, 1, 0), time.Time{}, false},
		{at(1, 6, 0), time.Time{}, false},
	}
	for _, testCase := range cases {
		block, found := testPlan.BlockStartingAt(testCase.moment)
		if found != testCase.wantFound || !block.EndsAt.Equal(testCase.wantEnd) || (found && !block.StartsAt.Equal(testCase.moment)) {
			t.Errorf("BlockStartingAt(%v) = %v, %v", testCase.moment, block, found)
		}
	}
}

// TestBlocksOfDay checks the blocks of a row of the grid: a normal day, the
// shortened first and last day, the days of a time change and days without blocks.
func TestBlocksOfDay(t *testing.T) {
	// Window Fri 23.10.2026 17:30 to Mon 26.10. 03:30; the clocks go back on Sunday.
	plan := Plan{PresenceStartsAt: at(23, 17, 30), PresenceEndsAt: at(26, 3, 30), BlockHours: 1}
	// Window Sat 28.03.2026 00:00 to Mon 30.03. 00:00; the clocks go forward on Sunday.
	springPlan := Plan{PresenceStartsAt: time.Date(2026, time.March, 28, 0, 0, 0, 0, berlin),
		PresenceEndsAt: time.Date(2026, time.March, 30, 0, 0, 0, 0, berlin), BlockHours: 1}
	cases := []struct {
		name      string
		plan      Plan
		day       time.Time
		wantCount int
		wantFirst time.Time
		wantEnd   time.Time
	}{
		{"shortened first day", plan, at(23, 0, 0), 7, at(23, 17, 30), at(24, 0, 30)},
		{"normal day", plan, at(24, 0, 0), 24, at(24, 0, 30), at(25, 0, 30)},
		{"autumn: 25 hours", plan, at(25, 0, 0), 25, at(25, 0, 30), at(26, 0, 30)},
		{"shortened last day", plan, at(26, 0, 0), 3, at(26, 0, 30), at(26, 3, 30)},
		{"spring: 23 hours", springPlan, time.Date(2026, time.March, 29, 0, 0, 0, 0, berlin), 23,
			time.Date(2026, time.March, 29, 0, 0, 0, 0, berlin), time.Date(2026, time.March, 30, 0, 0, 0, 0, berlin)},
		{"day before the window", plan, at(22, 0, 0), 0, time.Time{}, time.Time{}},
		{"day after the window", plan, at(27, 0, 0), 0, time.Time{}, time.Time{}},
		{"not midnight", plan, at(24, 12, 0), 0, time.Time{}, time.Time{}},
	}
	for _, testCase := range cases {
		blocks := testCase.plan.BlocksOfDay(testCase.day)
		if len(blocks) != testCase.wantCount {
			t.Errorf("%s: %d blocks, want %d", testCase.name, len(blocks), testCase.wantCount)
			continue
		}
		if len(blocks) == 0 {
			continue
		}
		if !blocks[0].StartsAt.Equal(testCase.wantFirst) || !blocks[len(blocks)-1].EndsAt.Equal(testCase.wantEnd) {
			t.Errorf("%s: span %v–%v, want %v–%v", testCase.name, blocks[0].StartsAt, blocks[len(blocks)-1].EndsAt,
				testCase.wantFirst, testCase.wantEnd)
		}
	}
}

// TestBlocksOverlapping checks that only really touched blocks count (not boundaries).
func TestBlocksOverlapping(t *testing.T) {
	blocks := testPlan.Blocks()
	if got := BlocksOverlapping(blocks, at(1, 14, 0), at(1, 18, 0)); len(got) != 1 || !got[0].StartsAt.Equal(at(1, 14, 0)) {
		t.Errorf("exactly one block expected: %v", got)
	}
	if got := BlocksOverlapping(blocks, at(1, 13, 0), at(1, 19, 0)); len(got) != 3 {
		t.Errorf("three blocks expected: %v", got)
	}
	if got := BlocksOverlapping(blocks, at(2, 1, 0), at(2, 3, 0)); len(got) != 0 {
		t.Errorf("no blocks expected after the window: %v", got)
	}
}

// TestIsCovered checks the coverage of a shift by ticked blocks.
func TestIsCovered(t *testing.T) {
	blocks := testPlan.Blocks()
	present := map[time.Time]bool{at(1, 14, 0).UTC(): true, at(1, 18, 0).UTC(): true}
	cases := []struct {
		name  string
		shift Shift
		want  bool
	}{
		{"within one block", Shift{StartsAt: at(1, 15, 0), EndsAt: at(1, 17, 0)}, true},
		{"across two blocks", Shift{StartsAt: at(1, 16, 0), EndsAt: at(1, 20, 0)}, true},
		{"block before missing", Shift{StartsAt: at(1, 13, 0), EndsAt: at(1, 15, 0)}, false},
		{"block after missing", Shift{StartsAt: at(1, 21, 0), EndsAt: at(1, 23, 0)}, false},
		{"outside the window", Shift{StartsAt: at(2, 2, 0), EndsAt: at(2, 3, 0)}, false},
	}
	for _, testCase := range cases {
		if got := IsCovered(present, blocks, testCase.shift); got != testCase.want {
			t.Errorf("%s: IsCovered = %v, want %v", testCase.name, got, testCase.want)
		}
	}
	// If the shift extends beyond the window end, it is not covered.
	allPresent := map[time.Time]bool{}
	for _, block := range blocks {
		allPresent[block.StartsAt.UTC()] = true
	}
	if IsCovered(allPresent, blocks, Shift{StartsAt: at(1, 23, 0), EndsAt: at(2, 2, 0)}) {
		t.Error("shift past the window end must not be covered")
	}
}

// ---------- Shifts ----------

// TestConsecutiveShiftTimes checks directly consecutive shifts across midnight.
func TestConsecutiveShiftTimes(t *testing.T) {
	shiftTimes := ConsecutiveShiftTimes(at(1, 18, 0), 4*time.Hour, 3)
	want := [][2]time.Time{{at(1, 18, 0), at(1, 22, 0)}, {at(1, 22, 0), at(2, 2, 0)}, {at(2, 2, 0), at(2, 6, 0)}}
	if len(shiftTimes) != len(want) {
		t.Fatalf("3 shifts expected, %d received", len(shiftTimes))
	}
	for i := range want {
		if !shiftTimes[i][0].Equal(want[i][0]) || !shiftTimes[i][1].Equal(want[i][1]) {
			t.Errorf("shift %d wrong: %v", i, shiftTimes[i])
		}
	}
	if got := ConsecutiveShiftTimes(at(1, 18, 0), 4*time.Hour, 0); len(got) != 0 {
		t.Errorf("count 0: no shift expected: %v", got)
	}
}

// TestOverlaps checks overlaps; shifts that directly adjoin each other do not overlap.
func TestOverlaps(t *testing.T) {
	evening := Shift{StartsAt: at(1, 18, 0), EndsAt: at(1, 22, 0)}
	if !Overlaps(evening, Shift{StartsAt: at(1, 21, 0), EndsAt: at(1, 23, 0)}) {
		t.Error("partial overlap not detected")
	}
	if !Overlaps(evening, Shift{StartsAt: at(1, 19, 0), EndsAt: at(1, 20, 0)}) {
		t.Error("contained shift not detected")
	}
	if Overlaps(evening, Shift{StartsAt: at(1, 22, 0), EndsAt: at(1, 23, 0)}) {
		t.Error("a following shift must not count as overlap")
	}
}

// ---------- Overviews ----------

// TestSummarizePresence checks combining contiguous blocks.
func TestSummarizePresence(t *testing.T) {
	ranges := SummarizePresence([]time.Time{at(1, 22, 0), at(1, 10, 0), at(1, 14, 0).UTC(), at(1, 12, 0)}, testPlan)
	if len(ranges) != 2 {
		t.Fatalf("2 periods expected: %v", ranges)
	}
	if !ranges[0].StartsAt.Equal(at(1, 10, 0)) || !ranges[0].EndsAt.Equal(at(1, 18, 0)) {
		t.Errorf("first period wrong: %v", ranges[0])
	}
	if !ranges[1].StartsAt.Equal(at(1, 22, 0)) || !ranges[1].EndsAt.Equal(at(2, 1, 0)) {
		t.Errorf("second period wrong: %v", ranges[1])
	}
	if got := SummarizePresence(nil, testPlan); len(got) != 0 {
		t.Errorf("without attendance no periods: %v", got)
	}
}

// TestGroupBlocksByDay checks the assignment by calendar day in the display time zone.
func TestGroupBlocksByDay(t *testing.T) {
	plan := Plan{PresenceStartsAt: at(1, 16, 0), PresenceEndsAt: at(2, 8, 0), BlockHours: 4}
	days := GroupBlocksByDay(plan.Blocks(), berlin)
	if len(days) != 2 {
		t.Fatalf("2 days expected: %v", days)
	}
	if !days[0].Day.Equal(at(1, 0, 0)) || len(days[0].Blocks) != 2 {
		t.Errorf("first day wrong: %v", days[0])
	}
	if !days[1].Day.Equal(at(2, 0, 0)) || len(days[1].Blocks) != 2 {
		t.Errorf("second day wrong: %v", days[1])
	}
	// In UTC the block 00:00 Berlin still starts on the previous day (22:00 UTC).
	if utcDays := GroupBlocksByDay(plan.Blocks(), time.UTC); len(utcDays[0].Blocks) != 3 {
		t.Errorf("in UTC three blocks belong to the first day: %v", utcDays)
	}
}

// ---------- Input ----------

// pointer returns a pointer to value (for the inputs).
func pointer[T any](value T) *T {
	return &value
}

// TestPlanInputValidate checks the cases of the input of the attendance window.
func TestPlanInputValidate(t *testing.T) {
	valid := PlanInput{StartsAt: pointer(at(1, 10, 0)), EndsAt: pointer(at(4, 12, 0)), BlockHours: pointer(2)}
	cases := []struct {
		name      string
		change    func(input *PlanInput)
		wantField string
	}{
		{"valid", func(input *PlanInput) {}, ""},
		{"start missing", func(input *PlanInput) { input.StartsAt = nil }, "presence_starts_at"},
		{"end missing", func(input *PlanInput) { input.EndsAt = nil }, "presence_ends_at"},
		{"end before start", func(input *PlanInput) { input.EndsAt = pointer(at(1, 9, 0)) }, "presence_ends_at"},
		{"end equals start", func(input *PlanInput) { input.EndsAt = pointer(at(1, 10, 0)) }, "presence_ends_at"},
		{"exactly 14 days", func(input *PlanInput) { input.EndsAt = pointer(at(15, 10, 0)) }, ""},
		{"more than 14 days", func(input *PlanInput) { input.EndsAt = pointer(at(15, 11, 0)) }, "presence_ends_at"},
		{"block length missing", func(input *PlanInput) { input.BlockHours = nil }, "block_hours"},
		{"block length 5", func(input *PlanInput) { input.BlockHours = pointer(5) }, "block_hours"},
		{"block length 12", func(input *PlanInput) { input.BlockHours = pointer(12) }, ""},
	}
	for _, testCase := range cases {
		input := valid
		testCase.change(&input)
		checkFieldErrors(t, testCase.name, input.Validate(), testCase.wantField)
	}
}

// TestShiftTypeInputValidate checks the cases of the input of a shift type.
func TestShiftTypeInputValidate(t *testing.T) {
	valid := ShiftTypeInput{Name: "Theke", ShiftBatchInput: ShiftBatchInput{DurationHours: pointer(4.0), Capacity: pointer(2),
		StartsAt: pointer(at(1, 18, 0)), Count: pointer(3)}}
	cases := []struct {
		name      string
		change    func(input *ShiftTypeInput)
		wantField string
	}{
		{"valid", func(input *ShiftTypeInput) {}, ""},
		{"name missing", func(input *ShiftTypeInput) { input.Name = "" }, "name"},
		{"name too long", func(input *ShiftTypeInput) { input.Name = string(make([]rune, 61)) }, "name"},
		{"name with NUL", func(input *ShiftTypeInput) { input.Name = "The\x00ke" }, "name"},
		{"name with line break", func(input *ShiftTypeInput) { input.Name = "The\nke" }, "name"},
		{"length missing", func(input *ShiftTypeInput) { input.DurationHours = nil }, "duration_hours"},
		{"length too short", func(input *ShiftTypeInput) { input.DurationHours = pointer(0.1) }, "duration_hours"},
		{"length 15 minutes", func(input *ShiftTypeInput) { input.DurationHours = pointer(0.25) }, ""},
		{"length 24 hours", func(input *ShiftTypeInput) { input.DurationHours = pointer(24.0) }, ""},
		{"length too long", func(input *ShiftTypeInput) { input.DurationHours = pointer(24.25) }, "duration_hours"},
		{"length huge", func(input *ShiftTypeInput) { input.DurationHours = pointer(1e300) }, "duration_hours"},
		{"people missing", func(input *ShiftTypeInput) { input.Capacity = nil }, "capacity"},
		{"people 0", func(input *ShiftTypeInput) { input.Capacity = pointer(0) }, "capacity"},
		{"people 51", func(input *ShiftTypeInput) { input.Capacity = pointer(51) }, "capacity"},
		{"start missing", func(input *ShiftTypeInput) { input.StartsAt = nil }, "starts_at"},
		{"count missing", func(input *ShiftTypeInput) { input.Count = nil }, "count"},
		{"count 0", func(input *ShiftTypeInput) { input.Count = pointer(0) }, "count"},
		{"count 100", func(input *ShiftTypeInput) { input.Count = pointer(100) }, ""},
		{"count 101", func(input *ShiftTypeInput) { input.Count = pointer(101) }, "count"},
	}
	for _, testCase := range cases {
		input := valid
		testCase.change(&input)
		checkFieldErrors(t, testCase.name, input.Validate(), testCase.wantField)
	}
	// Name and people alone (changing) need neither length nor period.
	if fieldErrors := (ShiftTypeInput{Name: "Theke", ShiftBatchInput: ShiftBatchInput{Capacity: pointer(3)}}).ValidateNameAndCapacity(); len(fieldErrors) != 0 {
		t.Errorf("changing without length/period must be valid: %v", fieldErrors)
	}
}

// TestShiftBatchInputValidate checks the input of a series of shifts ("add shifts").
func TestShiftBatchInputValidate(t *testing.T) {
	valid := ShiftBatchInput{StartsAt: pointer(at(1, 18, 0)), DurationHours: pointer(6.0), Capacity: pointer(2), Count: pointer(2)}
	cases := []struct {
		name      string
		change    func(input *ShiftBatchInput)
		wantField string
	}{
		{"valid", func(input *ShiftBatchInput) {}, ""},
		{"start missing", func(input *ShiftBatchInput) { input.StartsAt = nil }, "starts_at"},
		{"length missing", func(input *ShiftBatchInput) { input.DurationHours = nil }, "duration_hours"},
		{"length too long", func(input *ShiftBatchInput) { input.DurationHours = pointer(25.0) }, "duration_hours"},
		{"people missing", func(input *ShiftBatchInput) { input.Capacity = nil }, "capacity"},
		{"people 51", func(input *ShiftBatchInput) { input.Capacity = pointer(51) }, "capacity"},
		{"count 0", func(input *ShiftBatchInput) { input.Count = pointer(0) }, "count"},
		{"count 101", func(input *ShiftBatchInput) { input.Count = pointer(101) }, "count"},
	}
	for _, testCase := range cases {
		input := valid
		testCase.change(&input)
		checkFieldErrors(t, testCase.name, input.Validate(), testCase.wantField)
	}
	if got := (ShiftBatchInput{DurationHours: pointer(0.38)}).Duration(); got != 30*time.Minute {
		t.Errorf("duration rounded: %v, want 30m", got)
	}
}

// TestShiftBatchInputDurationMinutes checks rounding to 15 minutes.
func TestShiftBatchInputDurationMinutes(t *testing.T) {
	cases := map[float64]int{1.5: 90, 0.3: 15, 0.38: 30, 2.12: 120, 4: 240}
	for hours, wantMinutes := range cases {
		if got := (ShiftBatchInput{DurationHours: pointer(hours)}).DurationMinutes(); got != wantMinutes {
			t.Errorf("DurationMinutes(%v) = %d, want %d", hours, got, wantMinutes)
		}
	}
}

// checkFieldErrors checks that exactly wantField has an error (empty = none).
func checkFieldErrors(t *testing.T, caseName string, fieldErrors map[string]string, wantField string) {
	t.Helper()
	if wantField == "" {
		if len(fieldErrors) != 0 {
			t.Errorf("%s: no errors expected, got %v", caseName, fieldErrors)
		}
		return
	}
	if len(fieldErrors) != 1 || fieldErrors[wantField] == "" {
		t.Errorf("%s: exactly one error for %s expected, got %v", caseName, wantField, fieldErrors)
	}
}
