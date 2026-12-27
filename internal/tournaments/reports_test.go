// Tests of the rules for reporting a result as a team.

package tournaments

import (
	"maps"
	"testing"

	"respawn/internal/tournaments/competition"
)

// TestReportError checks who may report which match and which error comes first if several apply.
func TestReportError(t *testing.T) {
	ownTeamID, opponentTeamID, otherTeamID := int64(1), int64(2), int64(3)
	match := func(status string, team1ID, team2ID *int64) storedMatch {
		return storedMatch{team1ID: team1ID, team2ID: team2ID, status: status}
	}
	open := match(competition.MatchPending, &ownTeamID, &opponentTeamID)
	testCases := []struct {
		name                      string
		match                     storedMatch
		teamID                    int64
		isDisqualified, isRunning bool
		want                      error
	}{
		{"team 1", open, ownTeamID, false, true, nil},
		{"team 2", open, opponentTeamID, false, true, nil},
		{"reported again", match(competition.MatchReported, &ownTeamID, &opponentTeamID), ownTeamID, false, true, nil},
		{"no captain", open, 0, false, true, ErrNotInMatch},
		{"no captain, empty slots", match(competition.MatchPending, nil, nil), 0, false, true, ErrNotInMatch},
		{"another team", open, otherTeamID, false, true, ErrNotInMatch},
		{"another team in a closed match", match(competition.MatchConfirmed, &ownTeamID, &opponentTeamID), otherTeamID, true, false, ErrNotInMatch},
		{"without opponent", match(competition.MatchPending, &ownTeamID, nil), ownTeamID, false, true, competition.ErrMatchClosed},
		{"confirmed", match(competition.MatchConfirmed, &ownTeamID, &opponentTeamID), ownTeamID, false, true, competition.ErrMatchClosed},
		{"walkover before disqualified", match(competition.MatchWalkover, &ownTeamID, &opponentTeamID), ownTeamID, true, true, competition.ErrMatchClosed},
		{"tournament not running", open, ownTeamID, false, false, competition.ErrMatchClosed},
		{"disqualified", open, ownTeamID, true, true, competition.ErrTeamDisqualified},
	}
	for _, testCase := range testCases {
		if got := reportError(testCase.match, testCase.teamID, testCase.isDisqualified, testCase.isRunning); got != testCase.want {
			t.Errorf("%s: reportError = %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

// TestReportInput checks the field names of the errors and that the points of team 2 are turned around.
func TestReportInput(t *testing.T) {
	three, one, tooMany := 3, 1, 1000
	scoreRange, noDraw := ScoreInput{}.Validate(true)["score1"], ScoreInput{Score1: &one, Score2: &one}.Validate(false)["score2"]
	testCases := []struct {
		name       string
		input      ReportInput
		allowsDraw bool
		want       map[string]string
	}{
		{"valid", ReportInput{&three, &one}, false, map[string]string{}},
		{"own score missing", ReportInput{nil, &one}, false, map[string]string{"own_score": scoreRange}},
		{"opponent score too high", ReportInput{&one, &tooMany}, false, map[string]string{"opponent_score": scoreRange}},
		{"draw", ReportInput{&one, &one}, false, map[string]string{"opponent_score": noDraw}},
		{"draw allowed", ReportInput{&one, &one}, true, map[string]string{}},
	}
	for _, testCase := range testCases {
		if got := testCase.input.Validate(testCase.allowsDraw); !maps.Equal(got, testCase.want) {
			t.Errorf("%s: %v, want %v", testCase.name, got, testCase.want)
		}
	}
	if asTeam1 := (ReportInput{&three, &one}).scoreOfMatch(true); *asTeam1.Score1 != 3 || *asTeam1.Score2 != 1 {
		t.Errorf("as team 1: %d:%d", *asTeam1.Score1, *asTeam1.Score2)
	}
	if asTeam2 := (ReportInput{&three, &one}).scoreOfMatch(false); *asTeam2.Score1 != 1 || *asTeam2.Score2 != 3 {
		t.Errorf("as team 2: %d:%d", *asTeam2.Score1, *asTeam2.Score2)
	}
}

// TestIsReportChanged checks when a report replaces another result: not the first one and not one with the same points.
func TestIsReportChanged(t *testing.T) {
	zero, three := 0, 3
	reported := storedMatch{status: competition.MatchReported, score1: &three, score2: &zero}
	testCases := []struct {
		name  string
		match storedMatch
		score ScoreInput
		want  bool
	}{
		{"first report", storedMatch{status: competition.MatchPending}, ScoreInput{&three, &zero}, false},
		{"same points", reported, ScoreInput{&three, &zero}, false},
		{"turned around", reported, ScoreInput{&zero, &three}, true},
		{"one side differs", reported, ScoreInput{&three, &three}, true},
	}
	for _, testCase := range testCases {
		if got := isReportChanged(testCase.match, testCase.score); got != testCase.want {
			t.Errorf("%s: isReportChanged = %v, want %v", testCase.name, got, testCase.want)
		}
	}
}
