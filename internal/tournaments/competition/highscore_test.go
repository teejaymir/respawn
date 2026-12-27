// Tests of the highscore mode (highscore.go): reading and displaying values, leaderboard.

package competition

import (
	"testing"
	"time"
)

// TestParseScoreValue checks valid and invalid input for points and times.
func TestParseScoreValue(t *testing.T) {
	testCases := []struct {
		kind, input string
		want        int64
		isValid     bool
	}{
		// Points
		{ScoreKindPoints, "0", 0, true},
		{ScoreKindPoints, "1250", 1250, true},
		{ScoreKindPoints, "1.250", 1250, true},
		{ScoreKindPoints, "1 250 000", 1250000, true},
		{ScoreKindPoints, " 42 ", 42, true},
		{ScoreKindPoints, "999.999.999", 999999999, true},
		{ScoreKindPoints, "1.000.000.000", 0, false},
		{ScoreKindPoints, "1.5", 0, false},
		{ScoreKindPoints, "1,5", 0, false},
		{ScoreKindPoints, "-3", 0, false},
		{ScoreKindPoints, "abc", 0, false},
		{ScoreKindPoints, "", 0, false},
		{ScoreKindPoints, ".250", 0, false},
		{ScoreKindPoints, "1..250", 0, false},
		// Times
		{ScoreKindTime, "45", 45000, true},
		{ScoreKindTime, "45,12", 45120, true},
		{ScoreKindTime, "45.120", 45120, true},
		{ScoreKindTime, "90,5", 90500, true},
		{ScoreKindTime, "1:23,4", 83400, true},
		{ScoreKindTime, "1:23,456", 83456, true},
		{ScoreKindTime, "1:23", 83000, true},
		{ScoreKindTime, "1:23,", 83000, true},
		{ScoreKindTime, "75:00,000", 4500000, true},
		{ScoreKindTime, "1:02:03,400", 3723400, true},
		{ScoreKindTime, "0:45,120", 45120, true},
		{ScoreKindTime, "1:60,000", 0, false},
		{ScoreKindTime, "1:2,000", 0, false},
		{ScoreKindTime, "1:02:60", 0, false},
		{ScoreKindTime, "1:23,4567", 0, false},
		{ScoreKindTime, "1:2:3:4", 0, false},
		{ScoreKindTime, "1:23,4a", 0, false},
		{ScoreKindTime, "abc", 0, false},
		{ScoreKindTime, ":23", 0, false},
		{ScoreKindTime, "", 0, false},
		{ScoreKindTime, "-1", 0, false},
	}
	for _, testCase := range testCases {
		got, err := ParseScoreValue(testCase.kind, testCase.input)
		if testCase.isValid && (err != nil || got != testCase.want) {
			t.Errorf("ParseScoreValue(%q, %q) = %d, %v; want %d", testCase.kind, testCase.input, got, err, testCase.want)
		}
		if !testCase.isValid && err == nil {
			t.Errorf("ParseScoreValue(%q, %q) = %d without error; want error", testCase.kind, testCase.input, got)
		}
	}
}

// TestFormatScoreValue checks the display and that it can be read back.
func TestFormatScoreValue(t *testing.T) {
	testCases := []struct {
		kind  string
		value int64
		want  string
	}{
		{ScoreKindPoints, 0, "0"},
		{ScoreKindPoints, 999, "999"},
		{ScoreKindPoints, 1250, "1.250"},
		{ScoreKindPoints, 1250000, "1.250.000"},
		{ScoreKindTime, 45120, "0:45,120"},
		{ScoreKindTime, 83456, "1:23,456"},
		{ScoreKindTime, 3723400, "1:02:03,400"},
		{ScoreKindTime, 0, "0:00,000"},
	}
	for _, testCase := range testCases {
		got := FormatScoreValue(testCase.kind, testCase.value, ",")
		if got != testCase.want {
			t.Errorf("FormatScoreValue(%q, %d) = %q; want %q", testCase.kind, testCase.value, got, testCase.want)
		}
		if parsed, err := ParseScoreValue(testCase.kind, got); err != nil || parsed != testCase.value {
			t.Errorf("ParseScoreValue(%q) after display = %d, %v; want %d", got, parsed, err, testCase.value)
		}
	}
}

// TestBuildHighscoreRanking checks the best value per team, the direction of scoring,
// a tie broken by time, and unconfirmed and disqualified entries.
func TestBuildHighscoreRanking(t *testing.T) {
	base := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)
	at := func(minutes int) time.Time { return base.Add(time.Duration(minutes) * time.Minute) }
	teams := []HighscoreTeam{
		{ID: 1, Label: "Alpha"},
		{ID: 2, Label: "Beta"},
		{ID: 3, Label: "Gamma"},
		{ID: 4, Label: "Delta", IsDisqualified: true},
		{ID: 5, Label: "solo"},
	}
	entries := []HighscoreAttempt{
		{TeamID: 1, Value: 100, Status: HighscoreConfirmed, SubmittedAt: at(1)},
		{TeamID: 1, Value: 300, Status: HighscoreConfirmed, SubmittedAt: at(5)},
		{TeamID: 1, Value: 900, Status: HighscoreSubmitted, SubmittedAt: at(6)}, // not confirmed
		{TeamID: 2, Value: 300, Status: HighscoreConfirmed, SubmittedAt: at(3)}, // equal, but earlier
		{TeamID: 3, Value: 50, Status: HighscoreConfirmed, SubmittedAt: at(2)},
		{TeamID: 3, Value: 999, Status: HighscoreRejected, SubmittedAt: at(2)},
		{TeamID: 4, Value: 5000, Status: HighscoreConfirmed, SubmittedAt: at(1)}, // disqualified
		{TeamID: 5, Value: 200, Status: HighscoreConfirmed, SubmittedAt: at(4)},
	}

	type wantRow struct {
		teamID         int64
		label          string
		value          int64
		confirmedCount int
	}
	check := func(kind string, want []wantRow) {
		t.Helper()
		rows := BuildHighscoreRanking(entries, teams, kind)
		if len(rows) != len(want) {
			t.Fatalf("%s: %d rows, want %d: %+v", kind, len(rows), len(want), rows)
		}
		for i, row := range rows {
			if row.Rank != i+1 || row.TeamID != want[i].teamID || row.Label != want[i].label ||
				row.BestValue != want[i].value || row.ConfirmedCount != want[i].confirmedCount {
				t.Errorf("%s: row %d = %+v; want %+v", kind, i, row, want[i])
			}
		}
	}
	check(ScoreKindPoints, []wantRow{{2, "Beta", 300, 1}, {1, "Alpha", 300, 2}, {5, "solo", 200, 1}, {3, "Gamma", 50, 1}})
	check(ScoreKindTime, []wantRow{{3, "Gamma", 50, 1}, {1, "Alpha", 100, 2}, {5, "solo", 200, 1}, {2, "Beta", 300, 1}})

	// Same best value several times in the same team: the earlier time counts
	sameValueEntries := []HighscoreAttempt{
		{TeamID: 1, Value: 70, Status: HighscoreConfirmed, SubmittedAt: at(9)},
		{TeamID: 1, Value: 70, Status: HighscoreConfirmed, SubmittedAt: at(2)},
	}
	rows := BuildHighscoreRanking(sameValueEntries, teams, ScoreKindPoints)
	if len(rows) != 1 || !rows[0].BestSubmittedAt.Equal(at(2)) {
		t.Errorf("equal value: %+v; want time %v", rows, at(2))
	}
	if rows := BuildHighscoreRanking(nil, teams, ScoreKindPoints); len(rows) != 0 {
		t.Errorf("without submissions: %+v; want empty", rows)
	}
}

// TestFormatScoreValueWithDecimalPoint checks the display setting "decimal point":
// times with a point, points with a comma as thousands separator.
func TestFormatScoreValueWithDecimalPoint(t *testing.T) {
	if got := FormatScoreValue(ScoreKindTime, 83456, "."); got != "1:23.456" {
		t.Errorf("time = %q, want 1:23.456", got)
	}
	if got := FormatScoreValue(ScoreKindPoints, 1250, "."); got != "1,250" {
		t.Errorf("points = %q, want 1,250", got)
	}
}

// TestParsePointsWithCommaSeparator checks that a comma also works as thousands
// separator, but not as decimal separator.
func TestParsePointsWithCommaSeparator(t *testing.T) {
	if value, err := ParseScoreValue(ScoreKindPoints, "1,250"); err != nil || value != 1250 {
		t.Errorf("1,250 = %d, %v; want 1250", value, err)
	}
	if _, err := ParseScoreValue(ScoreKindPoints, "1,5"); err == nil {
		t.Error("1,5 should be rejected (no decimal points)")
	}
}
