// Tests of the names for the UI (labels.go): rounds, matches and
// time slots of all modes – without database.

package tournaments

import (
	"testing"

	"respawn/internal/tournaments/competition"
)

// TestRoundLabel checks the round names.
func TestRoundLabel(t *testing.T) {
	cases := []struct {
		round, roundCount int
		want              string
	}{
		{1, 1, "Finale"}, {2, 3, "Halbfinale"}, {3, 3, "Finale"}, {1, 3, "Viertelfinale"}, {1, 5, "Runde 1"}, {3, 5, "Viertelfinale"}, {2, 5, "Runde 2"},
	}
	for _, testCase := range cases {
		if got := RoundLabel(testCase.round, testCase.roundCount); got != testCase.want {
			t.Errorf("RoundLabel(%d, %d) = %q, want %q", testCase.round, testCase.roundCount, got, testCase.want)
		}
	}
}

// TestMatchLabel checks the names of the matches per stage: in the knockout bracket as
// before ("Halbfinale · Spiel 2", "Finale"), in groups with letters.
func TestMatchLabel(t *testing.T) {
	cases := []struct {
		stage                                    string
		groupNumber, round, position, roundCount int
		want                                     string
	}{
		{competition.StageBracket, 0, 2, 1, 3, "Halbfinale · Spiel 2"},
		{competition.StageBracket, 0, 3, 0, 3, "Finale"},
		{competition.StagePlayoff, 0, 1, 0, 3, "Viertelfinale · Spiel 1"},
		{competition.StageGroup, 2, 3, 0, 3, "Gruppe B · Runde 3 · Spiel 1"},
		{competition.StageSwiss, 0, 2, 4, 5, "Schweizer Runde 2 · Spiel 5"},
	}
	for _, testCase := range cases {
		got := matchLabel(testCase.stage, testCase.groupNumber, testCase.round, testCase.position, testCase.roundCount)
		if got != testCase.want {
			t.Errorf("matchLabel(%s, %d, %d, %d, %d) = %q, want %q", testCase.stage, testCase.groupNumber,
				testCase.round, testCase.position, testCase.roundCount, got, testCase.want)
		}
	}
}

// TestSwappableTeamLabel checks the names in the selection "Paarungen tauschen": team with group or with match.
func TestSwappableTeamLabel(t *testing.T) {
	cases := []struct {
		team SwappableTeam
		want string
	}{
		{SwappableTeam{TeamID: 1, TeamLabel: "Alpha", GroupNumber: 2}, "Alpha (Gruppe B)"},
		{SwappableTeam{TeamID: 1, TeamLabel: "Alpha", Match: matchLabelParts(competition.StageBracket, 0, 1, 1, 3)}, "Alpha (Viertelfinale · Spiel 2)"},
		{SwappableTeam{TeamID: 1, TeamLabel: "Alpha", Match: matchLabelParts(competition.StageSwiss, 0, 3, 1, 5)}, "Alpha (Schweizer Runde 3 · Spiel 2)"},
	}
	for _, testCase := range cases {
		if got := testCase.team.Label(); got != testCase.want {
			t.Errorf("Label() = %q, want %q", got, testCase.want)
		}
	}
}

// TestDoubleEliminationLabels checks match names and time slot names of the new stages.
func TestDoubleEliminationLabels(t *testing.T) {
	labelCases := []struct {
		stage                   string
		round, position, rounds int
		want                    string
	}{
		{competition.StageWinners, 1, 1, 3, "Gewinnerbaum Runde 1 · Spiel 2"},
		{competition.StageWinners, 3, 0, 3, "Finale Gewinnerbaum"},
		{competition.StageLosers, 2, 0, 4, "Verliererbaum Runde 2 · Spiel 1"},
		{competition.StageLosers, 4, 0, 4, "Finale Verliererbaum"},
		{competition.StageGrandFinal, 1, 0, 2, "Großes Finale"},
		{competition.StageGrandFinal, 2, 0, 2, "Großes Finale – Rückspiel"},
	}
	for _, testCase := range labelCases {
		if got := matchLabel(testCase.stage, 0, testCase.round, testCase.position, testCase.rounds); got != testCase.want {
			t.Errorf("matchLabel(%s, %d, %d): %q, want %q", testCase.stage, testCase.round, testCase.position, got, testCase.want)
		}
	}
	// 8 teams: 3 winners' rounds, 7 time slots
	wantTimeSlotLabels := []string{"Gewinnerbaum Runde 1", "Gewinnerbaum Runde 2 · Verliererbaum Runde 1",
		"Verliererbaum Runde 2", "Finale Gewinnerbaum · Verliererbaum Runde 3", "Finale Verliererbaum",
		"Großes Finale", "Großes Finale – Rückspiel"}
	for i, want := range wantTimeSlotLabels {
		if got := timeSlotLabel(competition.FormatDoubleElimination, i+1, 7, 0, 0); got != want {
			t.Errorf("time slot %d: %q, want %q", i+1, got, want)
		}
	}
}

// TestGroupTimeSlotLabels checks the names of the time slots in group mode.
func TestGroupTimeSlotLabels(t *testing.T) {
	want := []string{"Gruppenrunde 1", "Gruppenrunde 2", "Gruppenrunde 3", "Halbfinale", "Finale"}
	for i, wantLabel := range want {
		if got := timeSlotLabel(competition.FormatGroups, i+1, 5, 3, 0); got != wantLabel {
			t.Errorf("time slot %d: %q, want %q", i+1, got, wantLabel)
		}
	}
	if got := matchLabel(competition.StageGroup, 2, 3, 0, 3); got != "Gruppe B · Runde 3 · Spiel 1" {
		t.Errorf("match name %q", got)
	}
}

// TestSwissLabels checks the names: matches, rounds and time slots in the
// Swiss system ("Schweizer Runde 2"), then the knockout stage.
func TestSwissLabels(t *testing.T) {
	if got := matchLabel(competition.StageSwiss, 0, 2, 0, 3); got != "Schweizer Runde 2 · Spiel 1" {
		t.Errorf("matchLabel: %q", got)
	}
	// 3 Swiss rounds, then semifinal and final (5 time slots)
	for timeSlot, want := range map[int]string{1: "Schweizer Runde 1", 3: "Schweizer Runde 3", 4: "Halbfinale", 5: "Finale"} {
		if got := timeSlotLabel(competition.FormatSwiss, timeSlot, 5, 3, 0); got != want {
			t.Errorf("time slot %d: %q, want %q", timeSlot, got, want)
		}
	}
}

// TestTimeSlotLabelThirdPlace checks the time slot names with a third-place match:
// at the same time as the final and before it (own time slot).
func TestTimeSlotLabelThirdPlace(t *testing.T) {
	tests := []struct {
		name                              string
		format                            string
		timeSlotCount, preliminary, third int
		want                              []string
	}{
		{"gleichzeitig", competition.FormatSingleElimination, 2, 0, 2, []string{"Halbfinale", "Finale · Spiel um Platz 3"}},
		{"davor", competition.FormatSingleElimination, 3, 0, 2, []string{"Halbfinale", "Spiel um Platz 3", "Finale"}},
		{"davor 8 Teams", competition.FormatSingleElimination, 4, 0, 3, []string{"Viertelfinale", "Halbfinale", "Spiel um Platz 3", "Finale"}},
		{"Gruppen davor", competition.FormatGroups, 5, 2, 4, []string{"Gruppenrunde 1", "Gruppenrunde 2", "Halbfinale", "Spiel um Platz 3", "Finale"}},
		{"ohne", competition.FormatSingleElimination, 2, 0, 0, []string{"Halbfinale", "Finale"}},
	}
	for _, testCase := range tests {
		for i, want := range testCase.want {
			got := timeSlotLabel(testCase.format, i+1, testCase.timeSlotCount, testCase.preliminary, testCase.third)
			if got != want {
				t.Errorf("%s: time slot %d: %q, want %q", testCase.name, i+1, got, want)
			}
		}
	}
	if got := matchLabel(competition.StageThirdPlace, 0, 1, 0, 1); got != "Spiel um Platz 3" {
		t.Errorf("matchLabel = %q", got)
	}
}

// TestTeamLabels checks the list of team names in messages.
func TestTeamLabels(t *testing.T) {
	teamsNamed := func(names ...string) []Team {
		var teams []Team
		for _, name := range names {
			teams = append(teams, Team{Name: name})
		}
		return teams
	}
	testCases := []struct {
		teams []Team
		want  string
	}{
		{nil, ""},
		{teamsNamed("Rot"), "„Rot“"},
		{teamsNamed("Rot", "Blau"), "„Rot“ und „Blau“"},
		{teamsNamed("Rot", "Blau", "Grün"), "„Rot“, „Blau“ und „Grün“"},
	}
	for _, testCase := range testCases {
		if got := teamLabels(testCase.teams); got != testCase.want {
			t.Errorf("teamLabels(%d teams) = %q, want %q", len(testCase.teams), got, testCase.want)
		}
	}
}

// TestReportChangedMessage checks the log sentence about an overwritten report: 0 is a result, before as well as after.
func TestReportChangedMessage(t *testing.T) {
	previousScore1, previousScore2 := 2, 0
	match := matchLabelParts(competition.StageBracket, 0, 1, 1, 2)
	entry := LogEntry{Action: logActionReportChanged, Details: LogDetails{Match: &match, Team1: "Nord", Team2: "Süd",
		Score1: 0, Score2: 3, PreviousScore1: &previousScore1, PreviousScore2: &previousScore2}}
	want := "Halbfinale · Spiel 2: Meldung geändert – Nord 0:3 Süd (vorher 2:0)."
	if got := entry.Message(); got != want {
		t.Errorf("message = %q, want %q", got, want)
	}
}

// TestEntryRemovedMessage checks the log sentence about a removed person: it names a reason only if they may no longer
// take part. Older rows do not have the field and read as before.
func TestEntryRemovedMessage(t *testing.T) {
	cases := []struct {
		details LogDetails
		want    string
	}{
		{LogDetails{Nickname: "Kim", IsSinglePlayer: true}, "Teilnehmer Kim entfernt (Tokens erstattet)."},
		{LogDetails{Nickname: "Kim", Team: "Nord", IsCaptain: true}, "Kapitän Kim entfernt – Team „Nord“ aufgelöst (Tokens erstattet)."},
		{LogDetails{Nickname: "Kim", Team: "Nord"}, "Kim aus Team „Nord“ entfernt (Tokens erstattet)."},
		{LogDetails{Nickname: "Kim", IsSinglePlayer: true, IsNotEligible: true}, "Teilnehmer Kim entfernt (nicht mehr teilnahmeberechtigt, Tokens erstattet)."},
		{LogDetails{Nickname: "Kim", Team: "Nord", IsCaptain: true, IsNotEligible: true},
			"Kapitän Kim entfernt – Team „Nord“ aufgelöst (nicht mehr teilnahmeberechtigt, Tokens erstattet)."},
		{LogDetails{Nickname: "Kim", Team: "Nord", IsNotEligible: true}, "Kim aus Team „Nord“ entfernt (nicht mehr teilnahmeberechtigt, Tokens erstattet)."},
	}
	for _, testCase := range cases {
		if got := (LogEntry{Action: logActionEntryRemoved, Details: testCase.details}).Message(); got != testCase.want {
			t.Errorf("Message() = %q, want %q", got, testCase.want)
		}
	}
}
