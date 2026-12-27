// Tests of the personal page "Meine LAN": what it says about the own team, and the choice of the next match: earliest
// time slot first, reported matches only as a fallback, nothing for disqualified teams.

package tournaments

import (
	"testing"
	"time"

	"respawn/internal/tournaments/competition"
)

// ownTestMatch builds a match of the team ownTeamID (id 1) against the opponent in time slot timeSlot.
func ownTestMatch(matchID int64, timeSlot int, status string, opponent *TeamRef) Match {
	return Match{ID: matchID, Stage: competition.StageBracket, Round: timeSlot, TimeSlot: timeSlot, Status: status,
		Team1: &TeamRef{ID: 1, Label: "Alpha"}, Team2: opponent}
}

// TestNextOwnMatch checks which match a team plays next and how it is presented.
func TestNextOwnMatch(t *testing.T) {
	const captainUserID, otherMemberUserID = 10, 11
	team := Team{ID: 1, CaptainUserID: captainUserID}
	beta := &TeamRef{ID: 2, Label: "Beta"}
	gamma := &TeamRef{ID: 3, Label: "Gamma"}
	firstStart := time.Date(2026, 11, 13, 18, 0, 0, 0, time.UTC)
	secondStart := firstStart.Add(2 * time.Hour)
	timeSlotStarts := map[int]time.Time{1: firstStart, 2: secondStart}

	testCases := []struct {
		name         string
		matches      []Match
		team         Team
		userID       int64
		wantNone     bool
		wantMatchID  int64
		wantOpponent string
		wantReported bool
		wantCanSend  bool
	}{
		{name: "earliest time slot wins even if listed later",
			matches: []Match{ownTestMatch(2, 2, competition.MatchPending, gamma), ownTestMatch(1, 1, competition.MatchPending, beta)},
			team:    team, userID: captainUserID, wantMatchID: 1, wantOpponent: "Beta", wantCanSend: true},
		{name: "played matches are skipped",
			matches: []Match{ownTestMatch(1, 1, competition.MatchConfirmed, beta), ownTestMatch(2, 2, competition.MatchPending, gamma)},
			team:    team, userID: captainUserID, wantMatchID: 2, wantOpponent: "Gamma", wantCanSend: true},
		{name: "a reported match does not hide the one still to play",
			matches: []Match{ownTestMatch(1, 1, competition.MatchReported, beta), ownTestMatch(2, 2, competition.MatchPending, gamma)},
			team:    team, userID: captainUserID, wantMatchID: 2, wantOpponent: "Gamma", wantCanSend: true},
		{name: "only a reported match is left",
			matches: []Match{ownTestMatch(1, 1, competition.MatchReported, beta)},
			team:    team, userID: captainUserID, wantMatchID: 1, wantOpponent: "Beta", wantReported: true, wantCanSend: true},
		{name: "opponent not decided yet",
			matches: []Match{ownTestMatch(1, 2, competition.MatchPending, nil)},
			team:    team, userID: captainUserID, wantMatchID: 1, wantOpponent: "", wantCanSend: false},
		{name: "other members may not report",
			matches: []Match{ownTestMatch(1, 1, competition.MatchPending, beta)},
			team:    team, userID: otherMemberUserID, wantMatchID: 1, wantOpponent: "Beta", wantCanSend: false},
		{name: "own team in the second slot",
			matches: []Match{{ID: 5, Stage: competition.StageBracket, Round: 1, TimeSlot: 1, Status: competition.MatchPending,
				Team1: beta, Team2: &TeamRef{ID: 1, Label: "Alpha"}}},
			team: team, userID: captainUserID, wantMatchID: 5, wantOpponent: "Beta", wantCanSend: true},
		{name: "matches of other teams are ignored",
			matches: []Match{{ID: 6, Stage: competition.StageBracket, Round: 1, TimeSlot: 1, Status: competition.MatchPending, Team1: beta, Team2: gamma}},
			team:    team, userID: captainUserID, wantNone: true},
		{name: "byes are not played",
			matches: []Match{ownTestMatch(1, 1, competition.MatchBye, nil)},
			team:    team, userID: captainUserID, wantNone: true},
		{name: "disqualified team plays nothing",
			matches: []Match{ownTestMatch(1, 1, competition.MatchPending, beta)},
			team:    Team{ID: 1, CaptainUserID: captainUserID, IsDisqualified: true}, userID: captainUserID, wantNone: true},
	}
	for _, testCase := range testCases {
		next := nextOwnMatch(testCase.matches, timeSlotStarts, testCase.team, testCase.userID)
		if testCase.wantNone {
			if next != nil {
				t.Errorf("%s: got match %d, want none", testCase.name, next.MatchID)
			}
			continue
		}
		if next == nil {
			t.Errorf("%s: got none, want match %d", testCase.name, testCase.wantMatchID)
			continue
		}
		if next.MatchID != testCase.wantMatchID || next.OpponentLabel != testCase.wantOpponent ||
			next.IsResultReported != testCase.wantReported || next.CanReportResult != testCase.wantCanSend {
			t.Errorf("%s: got match %d against %q (reported %v, can report %v), want %d against %q (reported %v, can report %v)",
				testCase.name, next.MatchID, next.OpponentLabel, next.IsResultReported, next.CanReportResult,
				testCase.wantMatchID, testCase.wantOpponent, testCase.wantReported, testCase.wantCanSend)
		}
	}
}

// TestNextOwnMatchStart checks the start time: taken from the time slot, nil while the slot has
// no time, and matches with a known time come before those without.
func TestNextOwnMatchStart(t *testing.T) {
	team := Team{ID: 1, CaptainUserID: 10}
	beta := &TeamRef{ID: 2, Label: "Beta"}
	start := time.Date(2026, 11, 13, 18, 0, 0, 0, time.UTC)

	withTime := nextOwnMatch([]Match{ownTestMatch(1, 1, competition.MatchPending, beta)}, map[int]time.Time{1: start}, team, 10)
	if withTime == nil || withTime.StartsAt == nil || !withTime.StartsAt.Equal(start) {
		t.Fatalf("start with time slot: %+v", withTime)
	}
	withoutTime := nextOwnMatch([]Match{ownTestMatch(1, 1, competition.MatchPending, beta)}, map[int]time.Time{}, team, 10)
	if withoutTime == nil || withoutTime.StartsAt != nil {
		t.Fatalf("start without time slot: %+v", withoutTime)
	}
	mixed := nextOwnMatch([]Match{ownTestMatch(1, 1, competition.MatchPending, beta), ownTestMatch(2, 2, competition.MatchPending, beta)},
		map[int]time.Time{2: start}, team, 10)
	if mixed == nil || mixed.MatchID != 2 {
		t.Fatalf("a match with a known time must come first: %+v", mixed)
	}
}

// TestNewOwnTournament checks what the personal page says about the team of the viewer: its name, whether the
// viewer is the captain, whether the team is complete and whether it is disqualified.
func TestNewOwnTournament(t *testing.T) {
	const captainUserID, otherMemberUserID = 10, 11
	tournament := Tournament{ID: 7, Name: "Cup", Status: StatusRegistration}
	pair := []Member{{UserID: captainUserID, Nickname: "Ada"}, {UserID: otherMemberUserID, Nickname: "Bob"}}
	testCases := []struct {
		name   string
		team   Team
		userID int64
		want   OwnTournament
	}{
		{"captain of a complete team", Team{Name: "Alpha", CaptainUserID: captainUserID, Members: pair, IsComplete: true}, captainUserID,
			OwnTournament{TeamLabel: "Alpha", IsCaptain: true, IsTeamComplete: true}},
		{"other member of a complete team", Team{Name: "Alpha", CaptainUserID: captainUserID, Members: pair, IsComplete: true}, otherMemberUserID,
			OwnTournament{TeamLabel: "Alpha", IsTeamComplete: true}},
		{"captain of an incomplete team", Team{Name: "Alpha", CaptainUserID: captainUserID, Members: pair[:1]}, captainUserID,
			OwnTournament{TeamLabel: "Alpha", IsCaptain: true}},
		{"member of a disqualified team", Team{Name: "Alpha", CaptainUserID: captainUserID, Members: pair, IsComplete: true, IsDisqualified: true},
			otherMemberUserID, OwnTournament{TeamLabel: "Alpha", IsTeamComplete: true, IsDisqualified: true}},
		{"team size 1: own nickname", Team{CaptainUserID: captainUserID, Members: pair[:1], IsComplete: true}, captainUserID,
			OwnTournament{TeamLabel: "Ada", IsCaptain: true, IsTeamComplete: true}},
	}
	for _, testCase := range testCases {
		testCase.want.Tournament = tournament
		if got := newOwnTournament(tournament, testCase.team, testCase.userID); got != testCase.want {
			t.Errorf("%s: got %+v, want %+v", testCase.name, got, testCase.want)
		}
	}
}
