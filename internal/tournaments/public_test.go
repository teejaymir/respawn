// Tests of the view logic of the public tournament page: which matches a
// captain may report and how the own match is presented.

package tournaments

import (
	"testing"

	"respawn/internal/tournaments/competition"
)

// TestCanReportMatch checks that only open matches with an opponent can be
// reported, and never by a disqualified team (the public bracket and
// reportScore use the same rule).
func TestCanReportMatch(t *testing.T) {
	const ownTeamID, opponentTeamID = 1, 2
	openMatch := func(status string, isOwnTeamDisqualified bool) Match {
		return Match{Status: status,
			Team1: &TeamRef{ID: ownTeamID, IsDisqualified: isOwnTeamDisqualified}, Team2: &TeamRef{ID: opponentTeamID}}
	}
	testCases := []struct {
		name  string
		match Match
		want  bool
	}{
		{"pending", openMatch(competition.MatchPending, false), true},
		{"reported", openMatch(competition.MatchReported, false), true},
		{"confirmed", openMatch(competition.MatchConfirmed, false), false},
		{"walkover", openMatch(competition.MatchWalkover, false), false},
		{"own team disqualified", openMatch(competition.MatchPending, true), false},
		{"without opponent", Match{Status: competition.MatchPending, Team1: &TeamRef{ID: ownTeamID}}, false},
		{"other teams", Match{Status: competition.MatchPending, Team1: &TeamRef{ID: 3}, Team2: &TeamRef{ID: 4}}, false},
	}
	for _, testCase := range testCases {
		if got := canReportMatch(testCase.match, ownTeamID); got != testCase.want {
			t.Errorf("%s: canReportMatch = %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

// TestNewOwnMatchView checks that the match is presented from the reporter's
// point of view: as team 2 the labels and reported points are turned around.
func TestNewOwnMatchView(t *testing.T) {
	three, one := 3, 1
	match := Match{ID: 7, Stage: competition.StageBracket, Round: 1, Status: competition.MatchReported,
		Team1: &TeamRef{ID: 1, Label: "Alpha"}, Team2: &TeamRef{ID: 2, Label: "Beta"},
		Score1: &three, Score2: &one, ReportedByNickname: "Kapitän"}

	asTeam1 := newOwnMatchView(match, 1, 2)
	if asTeam1.OwnLabel != "Alpha" || asTeam1.OpponentLabel != "Beta" || *asTeam1.ReportedOwnScore != 3 || *asTeam1.ReportedOpponentScore != 1 {
		t.Errorf("as team 1: %+v", asTeam1)
	}
	asTeam2 := newOwnMatchView(match, 2, 2)
	if asTeam2.OwnLabel != "Beta" || asTeam2.OpponentLabel != "Alpha" || *asTeam2.ReportedOwnScore != 1 || *asTeam2.ReportedOpponentScore != 3 {
		t.Errorf("as team 2: %+v", asTeam2)
	}
	if !asTeam1.ExpectedTeams.isPairingOf(&match.Team1.ID, &match.Team2.ID) || !asTeam2.ExpectedTeams.isPairingOf(&match.Team1.ID, &match.Team2.ID) {
		t.Errorf("the form must send the pairing in the order of the match: %+v, %+v", asTeam1.ExpectedTeams, asTeam2.ExpectedTeams)
	}
	if !asTeam2.IsReported || asTeam2.ReportedByNickname != "Kapitän" || asTeam2.RoundLabel != stageRoundLabel(competition.StageBracket, 1, 2) {
		t.Errorf("report and round: %+v", asTeam2)
	}

	// Group matches name group, round and match – a team has several open ones there
	groupMatch := match
	groupMatch.Stage, groupMatch.GroupNumber, groupMatch.Position = competition.StageGroup, 1, 0
	if got, want := newOwnMatchView(groupMatch, 1, 3).RoundLabel, matchLabel(competition.StageGroup, 1, 1, 0, 3); got != want {
		t.Errorf("group match label %q, want %q", got, want)
	}
}

// TestRoundCountOfStage checks that only the rounds of the same stage and group count.
func TestRoundCountOfStage(t *testing.T) {
	matches := []Match{
		{Stage: competition.StageGroup, GroupNumber: 1, Round: 1},
		{Stage: competition.StageGroup, GroupNumber: 1, Round: 3},
		{Stage: competition.StageGroup, GroupNumber: 2, Round: 5},
		{Stage: competition.StagePlayoff, Round: 2},
	}
	testCases := []struct {
		match Match
		want  int
	}{
		{matches[0], 3},
		{matches[2], 5},
		{matches[3], 2},
	}
	for _, testCase := range testCases {
		if got := roundCountOfStage(matches, testCase.match); got != testCase.want {
			t.Errorf("roundCountOfStage(%s, group %d) = %d, want %d", testCase.match.Stage, testCase.match.GroupNumber, got, testCase.want)
		}
	}
}

// TestCaptainTeamID checks that the team is found by its captain, not by a member.
func TestCaptainTeamID(t *testing.T) {
	teams := []Team{
		{ID: 1, CaptainUserID: 10, Members: []Member{{UserID: 10}, {UserID: 11}}},
		{ID: 2, CaptainUserID: 20, Members: []Member{{UserID: 20}}},
	}
	for userID, want := range map[int64]int64{10: 1, 20: 2, 11: 0, 99: 0} {
		if got := captainTeamID(teams, userID); got != want {
			t.Errorf("captainTeamID(user %d) = %d, want %d", userID, got, want)
		}
	}
	if !teams[0].HasMember(11) || teams[1].HasMember(11) {
		t.Error("HasMember: user 11 is only in team 1")
	}
}
