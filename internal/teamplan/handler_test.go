// Tests for the display of the team planning: short period specifications and the reasons
// why someone cannot sign up for a shift on the event page.

package teamplan

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"respawn/internal/messages"
	"respawn/web"
)

// TestFormatShortPeriod checks that short period specifications contain the date –
// on the same day only once, across midnight at both ends.
func TestFormatShortPeriod(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("time zone data missing:", err)
	}
	handler := &Handler{location: berlin}
	friday := time.Date(2026, 11, 13, 18, 0, 0, 0, berlin)
	testCases := []struct {
		description      string
		startsAt, endsAt time.Time
		expected         string
	}{
		{"same day", friday, friday.Add(4 * time.Hour), "Fr 13.11., 18:00–22:00"},
		{"across midnight", friday.Add(4 * time.Hour), friday.Add(8 * time.Hour), "Fr 13.11., 22:00 – Sa 14.11., 02:00"},
		{"across several days", friday.Add(-32 * time.Hour), friday.Add(28 * time.Hour), "Do 12.11., 10:00 – Sa 14.11., 22:00"},
		{"UTC input in local time", friday.UTC(), friday.Add(time.Hour).UTC(), "Fr 13.11., 18:00–19:00"},
	}
	for _, testCase := range testCases {
		if formatted := handler.formatShortPeriod(testCase.startsAt, testCase.endsAt); formatted != testCase.expected {
			t.Errorf("%s: formatShortPeriod = %q, want %q", testCase.description, formatted, testCase.expected)
		}
	}
}

// TestNewTeamShiftRow checks the reasons in the shift plan of the event page and
// their order ("started" before all others).
func TestNewTeamShiftRow(t *testing.T) {
	handler := &Handler{location: time.UTC}
	windowStart := time.Date(2030, 8, 10, 0, 0, 0, 0, time.UTC)
	plan := Plan{PresenceStartsAt: windowStart, PresenceEndsAt: windowStart.Add(24 * time.Hour), BlockHours: 2}
	blocks := plan.Blocks()
	now := windowStart.Add(8 * time.Hour)
	const viewerID, otherID = 1, 2
	// shiftAt builds a shift from hour o'clock with length hours and the given signed-up people.
	shiftAt := func(id int64, hour, hours, capacity int, memberIDs ...int64) Shift {
		shift := Shift{ID: id, StartsAt: windowStart.Add(time.Duration(hour) * time.Hour),
			EndsAt: windowStart.Add(time.Duration(hour+hours) * time.Hour), Capacity: capacity}
		for _, memberID := range memberIDs {
			shift.Members = append(shift.Members, Member{UserID: memberID})
		}
		return shift
	}
	// Present from 10:00 to 18:00
	isSelfPresent := map[time.Time]bool{}
	for hour := 10; hour < 18; hour += 2 {
		isSelfPresent[windowStart.Add(time.Duration(hour)*time.Hour)] = true
	}
	myShift := shiftAt(9, 14, 2, 2, viewerID)
	testCases := []struct {
		description    string
		shift          Shift
		expectedReason string
		isAssigned     bool
	}{
		{"possible", shiftAt(1, 10, 4, 2), "", false},
		{"started (even if full)", shiftAt(2, 6, 2, 1, otherID), messages.Text("teamplan.reason_started"), false},
		{"full", shiftAt(3, 10, 2, 1, otherID), messages.Text("teamplan.reason_full"), false},
		{"not present", shiftAt(4, 16, 4, 2), messages.Text("teamplan.reason_not_present"), false},
		{"overlap", shiftAt(5, 12, 4, 2), messages.Text("teamplan.reason_overlap"), false},
		{"signed up oneself", myShift, "", true},
	}
	for _, testCase := range testCases {
		row := handler.newTeamShiftRow(testCase.shift, viewerID, []Shift{myShift}, isSelfPresent, blocks, now)
		if row.BlockedReason != testCase.expectedReason || row.IsAssigned != testCase.isAssigned {
			t.Errorf("%s: reason %q, recorded %v; want %q, %v", testCase.description,
				row.BlockedReason, row.IsAssigned, testCase.expectedReason, testCase.isAssigned)
		}
	}
}

// TestActiveShiftTab checks the choice of the active tab in the section
// "Schichten": a known ID or "new" stays, otherwise the first shift type,
// without shift types the form for creating one.
func TestActiveShiftTab(t *testing.T) {
	shiftTypes := []ShiftType{{ID: 7, Name: "Aufbau"}, {ID: 3, Name: "Theke"}}
	testCases := []struct {
		description string
		shiftTypes  []ShiftType
		requested   string
		expected    string
	}{
		{"nothing requested: first shift type", shiftTypes, "", "7"},
		{"known shift type", shiftTypes, "3", "3"},
		{"form for creating", shiftTypes, "new", "new"},
		{"unknown ID: first shift type", shiftTypes, "999999", "7"},
		{"not a number: first shift type", shiftTypes, "abc", "7"},
		{"no shift type", nil, "", "new"},
		{"no shift type, unknown ID", nil, "3", "new"},
	}
	for _, testCase := range testCases {
		if active := activeShiftTab(testCase.shiftTypes, testCase.requested); active != testCase.expected {
			t.Errorf("%s: activeShiftTab = %q, want %q", testCase.description, active, testCase.expected)
		}
	}
}

// TestActiveTeamShiftTab checks the choice of the open tab in the shift plan of the
// event page: like in the admin, but "new" counts as unknown and without
// shift types the result is empty.
func TestActiveTeamShiftTab(t *testing.T) {
	shiftTypes := []ShiftType{{ID: 7, Name: "Aufbau"}, {ID: 3, Name: "Theke"}}
	testCases := []struct {
		description string
		shiftTypes  []ShiftType
		requested   string
		expected    string
	}{
		{"nothing requested: first shift type", shiftTypes, "", "7"},
		{"known shift type", shiftTypes, "3", "3"},
		{"new: first shift type", shiftTypes, "new", "7"},
		{"unknown ID: first shift type", shiftTypes, "999999", "7"},
		{"no shift type", nil, "", ""},
		{"no shift type, new", nil, "new", ""},
	}
	for _, testCase := range testCases {
		if active := activeTeamShiftTab(testCase.shiftTypes, testCase.requested); active != testCase.expected {
			t.Errorf("%s: activeTeamShiftTab = %q, want %q", testCase.description, active, testCase.expected)
		}
	}
}

// TestCountOpenSeats checks the number in the tab: only free seats in shifts
// that have not started yet; full shifts count 0.
func TestCountOpenSeats(t *testing.T) {
	now := time.Date(2030, 8, 10, 12, 0, 0, 0, time.UTC)
	shifts := []Shift{
		{StartsAt: now.Add(-time.Hour), Capacity: 3},                           // already started
		{StartsAt: now.Add(time.Hour), Capacity: 2, Members: []Member{{}}},     // 1 free
		{StartsAt: now.Add(2 * time.Hour), Capacity: 1, Members: []Member{{}}}, // full
		{StartsAt: now.Add(3 * time.Hour), Capacity: 4},                        // 4 free
	}
	if openSeatCount := countOpenSeats(shifts, now); openSeatCount != 5 {
		t.Errorf("countOpenSeats = %d, want 5", openSeatCount)
	}
}

// TestFormatShiftDurations checks the length specification in the header of a shift type:
// shifts of equal length, mixed lengths and a shift type without shifts.
func TestFormatShiftDurations(t *testing.T) {
	start := time.Date(2030, time.August, 10, 18, 0, 0, 0, time.UTC)
	shiftOf := func(hours float64) Shift {
		return Shift{StartsAt: start, EndsAt: start.Add(time.Duration(hours * float64(time.Hour)))}
	}
	cases := []struct {
		name   string
		shifts []Shift
		want   string
	}{
		{"all equal", []Shift{shiftOf(4), shiftOf(4)}, web.FormatDurationHours(240)},
		{"mixed", []Shift{shiftOf(4), shiftOf(6), shiftOf(2)}, durationRange(120, 360)},
		{"half hours", []Shift{shiftOf(1.5), shiftOf(4)}, durationRange(90, 240)},
		{"without shifts", nil, web.FormatDurationHours(180)},
	}
	for _, testCase := range cases {
		if got := formatShiftDurations(testCase.shifts, 180); got != testCase.want {
			t.Errorf("%s: %q, want %q", testCase.name, got, testCase.want)
		}
	}
}

// TestFormatShiftCapacities checks the number of people in the header of a shift type:
// all equal, mixed (smallest–largest), singular and without shifts (suggestion).
func TestFormatShiftCapacities(t *testing.T) {
	shiftOf := func(capacity int) Shift { return Shift{Capacity: capacity} }
	cases := []struct {
		name             string
		shifts           []Shift
		fallbackCapacity int
		want             string
	}{
		{"all equal", []Shift{shiftOf(2), shiftOf(2)}, 5, capacityRange(2, 2)},
		{"mixed", []Shift{shiftOf(3), shiftOf(4), shiftOf(2)}, 5, capacityRange(2, 4)},
		{"one person", []Shift{shiftOf(1)}, 5, capacityRange(1, 1)},
		{"without shifts", nil, 5, capacityRange(5, 5)},
		{"without shifts, suggestion 1", nil, 1, capacityRange(1, 1)},
	}
	for _, testCase := range cases {
		if got := formatShiftCapacities(testCase.shifts, testCase.fallbackCapacity); got != testCase.want {
			t.Errorf("%s: %q, want %q", testCase.name, got, testCase.want)
		}
	}
}

// TestBuildTeamPresenceTimeChange checks the grid on the days of the time
// change in Europe/Berlin: within a day every block gets its own, rising column
// (in autumn the day has one block more and the grid one column more), and
// no column is used twice.
func TestBuildTeamPresenceTimeChange(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("time zone data missing:", err)
	}
	handler := &Handler{location: berlin}
	testCases := []struct {
		description            string
		plan                   Plan
		changeDay              time.Time
		expectedChangeDayTimes []string
		expectedColumns        int
	}{
		{
			description: "autumn (25 hours)",
			plan: Plan{PresenceStartsAt: time.Date(2026, 10, 24, 18, 0, 0, 0, berlin),
				PresenceEndsAt: time.Date(2026, 10, 26, 6, 0, 0, 0, berlin), BlockHours: 2},
			changeDay: time.Date(2026, 10, 25, 0, 0, 0, 0, berlin),
			expectedChangeDayTimes: []string{"00:00", "02:00", "03:00", "05:00", "07:00", "09:00", "11:00",
				"13:00", "15:00", "17:00", "19:00", "21:00", "23:00"},
			expectedColumns: 13,
		},
		{
			description: "spring (23 hours)",
			plan: Plan{PresenceStartsAt: time.Date(2026, 3, 28, 18, 0, 0, 0, berlin),
				PresenceEndsAt: time.Date(2026, 3, 30, 6, 0, 0, 0, berlin), BlockHours: 2},
			changeDay: time.Date(2026, 3, 29, 0, 0, 0, 0, berlin),
			expectedChangeDayTimes: []string{"00:00", "03:00", "05:00", "07:00", "09:00", "11:00",
				"13:00", "15:00", "17:00", "19:00", "21:00", "23:00"},
			expectedColumns: 12,
		},
	}
	for _, testCase := range testCases {
		presence := handler.buildTeamPresence(testCase.plan, nil, nil, 0)
		if presence.ColumnsPerDay != testCase.expectedColumns {
			t.Errorf("%s: %d columns, want %d", testCase.description, presence.ColumnsPerDay, testCase.expectedColumns)
		}
		for _, day := range presence.Days {
			previousColumn := 0
			for _, cell := range day.Cells {
				if cell.Column <= previousColumn || cell.Column > presence.ColumnsPerDay {
					t.Errorf("%s, %s: cell %s in column %d after column %d (of %d)", testCase.description,
						day.Label, cell.TimeLabel, cell.Column, previousColumn, presence.ColumnsPerDay)
				}
				previousColumn = cell.Column
			}
		}
		changeDayLabel := web.FormatWeekdayDate(testCase.changeDay)
		var changeDayTimes []string
		for _, day := range presence.Days {
			if day.Label != changeDayLabel {
				continue
			}
			for _, cell := range day.Cells {
				changeDayTimes = append(changeDayTimes, cell.TimeLabel)
			}
		}
		if !slices.Equal(changeDayTimes, testCase.expectedChangeDayTimes) {
			t.Errorf("%s: blocks on %s = %v, want %v", testCase.description, changeDayLabel, changeDayTimes, testCase.expectedChangeDayTimes)
		}
	}
}

// TestBuildTeamPresence checks the grid on normal days: columns by time of
// day (also for a window that starts at 17:30), the count of present members
// per block, the viewer's own ticks and the summary per member.
func TestBuildTeamPresence(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("time zone data missing:", err)
	}
	handler := &Handler{location: berlin}
	friday := func(hour, minute int) time.Time { return time.Date(2026, 11, 13, hour, minute, 0, 0, berlin) }
	// Window Fr 13.11. 17:30 to Sa 14.11. 03:30, blocks of 2 hours
	plan := Plan{PresenceStartsAt: friday(17, 30), PresenceEndsAt: friday(27, 30), BlockHours: 2}
	const viewerID, otherID, absentID = 1, 2, 3
	members := []Member{{UserID: viewerID, Nickname: "Lisa"}, {UserID: otherID, Nickname: "Chef"}, {UserID: absentID, Nickname: "Gast"}}
	presenceByUser := map[int64][]time.Time{
		viewerID: {friday(17, 30), friday(19, 30)},
		otherID:  {friday(19, 30).UTC()}, // the store returns UTC, the key must still match
	}
	presence := handler.buildTeamPresence(plan, members, presenceByUser, viewerID)

	// 1. Grid
	if presence.ColumnsPerDay != 12 || presence.MemberCount != 3 || len(presence.Days) != 2 {
		t.Fatalf("columns %d, members %d, days %d; want 12, 3, 2", presence.ColumnsPerDay, presence.MemberCount, len(presence.Days))
	}
	type cellSummary struct {
		time          string
		column        int
		presentCount  int
		isSelfPresent bool
	}
	expectedCells := [][]cellSummary{
		{{"17:30", 9, 1, true}, {"19:30", 10, 2, true}, {"21:30", 11, 0, false}, {"23:30", 12, 0, false}},
		{{"01:30", 1, 0, false}},
	}
	for dayIndex, day := range presence.Days {
		var cells []cellSummary
		for _, cell := range day.Cells {
			cells = append(cells, cellSummary{cell.TimeLabel, cell.Column, cell.PresentCount, cell.IsSelfPresent})
		}
		if !slices.Equal(cells, expectedCells[dayIndex]) {
			t.Errorf("day %s: cells %v, want %v", day.Label, cells, expectedCells[dayIndex])
		}
	}
	if label := presence.Days[0].Label; label != "Fr 13.11." {
		t.Errorf("first day label %q, want %q", label, "Fr 13.11.")
	}
	if first, second := presence.Days[0].DayValue, presence.Days[1].DayValue; first != "2026-11-13" || second != "2026-11-14" {
		t.Errorf("day values %q, %q, want 2026-11-13, 2026-11-14", first, second)
	}
	// Two of four blocks of the first day ticked: the day is not complete.
	if presence.Days[0].IsSelfPresentWholeDay || presence.Days[1].IsSelfPresentWholeDay {
		t.Error("no day is ticked completely")
	}
	wholeSaturday := map[int64][]time.Time{viewerID: {friday(25, 30).UTC()}} // the only block of Saturday
	if days := handler.buildTeamPresence(plan, members, wholeSaturday, viewerID).Days; days[0].IsSelfPresentWholeDay || !days[1].IsSelfPresentWholeDay {
		t.Errorf("only Saturday is ticked completely: %v %v", days[0].IsSelfPresentWholeDay, days[1].IsSelfPresentWholeDay)
	}
	if value := presence.Days[0].Cells[0].StartsAtValue; value != "2026-11-13T16:30:00Z" {
		t.Errorf("block_start value %q, want UTC in RFC3339", value)
	}

	// 2. Members: contiguous period, single block, nothing ticked
	expectedSummaries := []string{
		messages.TextWith("teamplan.period_across_days", map[string]any{"Start": "Fr 13.11., 17:30", "End": "Fr 13.11., 21:30"}),
		messages.TextWith("teamplan.period_across_days", map[string]any{"Start": "Fr 13.11., 19:30", "End": "Fr 13.11., 21:30"}),
		messages.Text("teamplan.no_presence"),
	}
	for i, member := range presence.Members {
		if member.Nickname != members[i].Nickname || member.Summary != expectedSummaries[i] {
			t.Errorf("member %d: %q %q, want %q %q", i, member.Nickname, member.Summary, members[i].Nickname, expectedSummaries[i])
		}
	}

	// 3. In the admin (viewer 0) nothing counts as ticked by oneself
	for _, day := range handler.buildTeamPresence(plan, members, presenceByUser, 0).Days {
		if day.IsSelfPresentWholeDay {
			t.Errorf("admin view: day %s marked as own", day.Label)
		}
		for _, cell := range day.Cells {
			if cell.IsSelfPresent {
				t.Errorf("admin view: %s marked as own", cell.TimeLabel)
			}
		}
	}
}

// TestTranslateTeamplanError checks the translation of the store errors into
// status and message – including the variants with "du" (memberNickname empty)
// and with the nickname, the errors with details and unknown errors (unchanged → 500).
func TestTranslateTeamplanError(t *testing.T) {
	friday := time.Date(2026, 11, 13, 18, 0, 0, 0, time.UTC)
	shift := Shift{ID: 7, TypeName: "Theke", StartsAt: friday, EndsAt: friday.Add(4 * time.Hour)}
	// formatPeriod is a simple stand-in for Handler.formatShortPeriod.
	formatPeriod := func(startsAt, endsAt time.Time) string {
		return startsAt.Format("15:04") + "-" + endsAt.Format("15:04")
	}
	testCases := []struct {
		description     string
		err             error
		memberNickname  string
		expectedStatus  int
		expectedMessage string
	}{
		{"event not found", ErrEventNotFound, "", http.StatusNotFound, web.ErrEventNotFound.Message},
		{"plan not found", ErrPlanNotFound, "", http.StatusNotFound, messages.Text("teamplan.plan_not_found")},
		{"shift type not found", ErrShiftTypeNotFound, "", http.StatusNotFound, messages.Text("teamplan.shift_type_not_found")},
		{"shift not found", ErrShiftNotFound, "", http.StatusNotFound, messages.Text("teamplan.shift_not_found")},
		{"invalid block", ErrInvalidBlock, "", http.StatusNotFound, messages.Text("teamplan.block_not_found")},
		{"invalid day", ErrInvalidDay, "", http.StatusNotFound, messages.Text("teamplan.day_not_found")},
		{"name taken", ErrNameTaken, "", http.StatusConflict, messages.Text("teamplan.shift_type_name_taken")},
		{"block size locked", ErrBlockSizeLocked, "", http.StatusConflict, messages.Text("teamplan.block_size_locked")},
		{"window too small", ErrWindowTooSmall, "", http.StatusConflict, messages.Text("teamplan.window_too_small")},
		{"shift outside window", ErrShiftOutsideWindow, "", http.StatusConflict, messages.Text("teamplan.shift_outside_window")},
		{"too many shift types", ErrTooManyShiftTypes, "", http.StatusConflict, messages.TextWith("teamplan.too_many_shift_types", maxShiftTypesPerEvent)},
		{"too many shifts", ErrTooManyShifts, "", http.StatusConflict, messages.TextWith("teamplan.too_many_shifts", maxShiftsPerEvent)},
		{"shift full", ErrShiftFull, "", http.StatusConflict, messages.Text("teamplan.shift_full")},
		{"shift started", ErrShiftStarted, "", http.StatusConflict, messages.Text("teamplan.shift_started")},
		{"capacity too small (sentinel)", ErrCapacityTooSmall, "", http.StatusConflict, messages.Text("teamplan.capacity_too_small")},
		{"shift not covered", ErrShiftNotCovered, "", http.StatusConflict, messages.Text("teamplan.shift_not_covered")},
		{"not present, self", ErrNotPresent, "", http.StatusConflict, messages.Text("teamplan.self_not_present")},
		{"not present, member", ErrNotPresent, "Chef", http.StatusConflict, messages.TextWith("teamplan.member_not_present", "Chef")},
		{"not team member, self", ErrNotTeamMember, "", http.StatusConflict, messages.Text("teamplan.self_not_team_member")},
		{"not team member, member", ErrNotTeamMember, "Chef", http.StatusConflict, messages.TextWith("teamplan.member_not_team_member", "Chef")},
		{"wrapped sentinel", fmt.Errorf("assign: %w", ErrShiftFull), "", http.StatusConflict, messages.Text("teamplan.shift_full")},
		{"overlap, self", &OverlapError{Shift: shift}, "", http.StatusConflict,
			messages.TextWith("teamplan.overlap", map[string]any{"TypeName": "Theke", "Period": "18:00-22:00", "Nickname": ""})},
		{"overlap, member", &OverlapError{Shift: shift}, "Chef", http.StatusConflict,
			messages.TextWith("teamplan.overlap", map[string]any{"TypeName": "Theke", "Period": "18:00-22:00", "Nickname": "Chef"})},
		{"overlap when a shift is moved", &OverlapError{Shift: shift, Nickname: "Lisa"}, "", http.StatusConflict,
			messages.TextWith("teamplan.overlap", map[string]any{"TypeName": "Theke", "Period": "18:00-22:00", "Nickname": "Lisa"})},
		{"conflict with two shifts", &ConflictError{Shifts: []Shift{shift, {TypeName: "Kasse", StartsAt: friday, EndsAt: friday.Add(time.Hour)}}}, "",
			http.StatusConflict, messages.TextWith("teamplan.unassign_first",
				shiftLabel("Theke", "18:00-22:00")+", "+shiftLabel("Kasse", "18:00-19:00"))},
		{"capacity with shift", &CapacityError{Shift: shift, Occupancy: 3}, "", http.StatusConflict,
			messages.TextWith("teamplan.shift_capacity_exceeded", map[string]any{"TypeName": "Theke", "Period": "18:00-22:00", "Occupancy": 3})},
	}
	for _, testCase := range testCases {
		translated := translateTeamplanError(testCase.err, testCase.memberNickname, formatPeriod)
		var userError *web.UserError
		if !errors.As(translated, &userError) {
			t.Errorf("%s: %v is no UserError", testCase.description, translated)
			continue
		}
		if userError.Status != testCase.expectedStatus || userError.Message != testCase.expectedMessage {
			t.Errorf("%s: %d %q, want %d %q", testCase.description, userError.Status, userError.Message,
				testCase.expectedStatus, testCase.expectedMessage)
		}
	}
	// The messages with "du" and with a nickname must differ, otherwise the variants are pointless.
	if messages.Text("teamplan.self_not_present") == messages.TextWith("teamplan.member_not_present", "Chef") {
		t.Error("self and member variant of not present are equal")
	}

	// Unknown errors stay unchanged (→ 500 with log).
	unknownError := errors.New("connection lost")
	if translated := translateTeamplanError(unknownError, "", formatPeriod); translated != unknownError {
		t.Errorf("unknown error translated to %v", translated)
	}
}

// durationRange is the expected label for shifts from shortestMinutes to
// longestMinutes (message teamplan.duration_range, like formatShiftDurations).
func durationRange(shortestMinutes, longestMinutes int) string {
	return messages.TextWith("teamplan.duration_range", map[string]any{
		"Shortest": web.FormatHours(shortestMinutes), "Longest": web.FormatDurationHours(longestMinutes)})
}

// capacityRange is the expected label for shifts with smallest to largest people
// (message teamplan.capacity_per_shift, which also picks singular or plural).
func capacityRange(smallest, largest int) string {
	return messages.TextWith("teamplan.capacity_per_shift", map[string]any{"Smallest": smallest, "Largest": largest})
}

// shiftLabel is the expected reference to a shift in a message (teamplan.shift_label).
func shiftLabel(typeName, period string) string {
	return messages.TextWith("teamplan.shift_label", map[string]any{"TypeName": typeName, "Period": period})
}
