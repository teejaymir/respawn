// Tests of the stages in the bracket display: placement, groups and Swiss table with their buttons.

package tournaments

import (
	"fmt"
	"testing"
	"time"

	"respawn/internal/tournaments/competition"
)

// TestNewPlacementsSingleElimination checks the placement of a finished
// 4-team bracket with a third-place match, and that it is missing before the end.
func TestNewPlacementsSingleElimination(t *testing.T) {
	teamOf := func(id int64, label string) *TeamRef { return &TeamRef{ID: id, Label: label} }
	winnerOf := func(team *TeamRef) *int64 { return &team.ID }
	alpha, beta, gamma, delta := teamOf(1, "Alpha"), teamOf(2, "Beta"), teamOf(3, "Gamma"), teamOf(4, "Delta")
	// References as in the plan: semifinal winner → final (3), loser → third-place match (4)
	toFinal := func(slot int) *competition.SlotRef { return &competition.SlotRef{MatchID: 3, Slot: slot} }
	toThirdPlace := func(slot int) *competition.SlotRef { return &competition.SlotRef{MatchID: 4, Slot: slot} }
	matches := []Match{
		{ID: 1, Stage: competition.StageBracket, Round: 1, TimeSlot: 1, WinnerNext: toFinal(1), LoserNext: toThirdPlace(1),
			Team1: alpha, Team2: beta, WinnerTeamID: winnerOf(alpha), Status: competition.MatchConfirmed},
		{ID: 2, Stage: competition.StageBracket, Round: 1, Position: 1, TimeSlot: 1, WinnerNext: toFinal(2), LoserNext: toThirdPlace(2),
			Team1: gamma, Team2: delta, WinnerTeamID: winnerOf(delta), Status: competition.MatchConfirmed},
		{ID: 3, Stage: competition.StageBracket, Round: 2, TimeSlot: 2, Team1: alpha, Team2: delta, WinnerTeamID: winnerOf(delta), Status: competition.MatchConfirmed},
		{ID: 4, Stage: competition.StageThirdPlace, Round: 1, TimeSlot: 2, Team1: beta, Team2: gamma, WinnerTeamID: winnerOf(gamma), Status: competition.MatchConfirmed},
	}
	tournament := Tournament{Status: StatusFinished}
	got := newPlacements(tournament, matches, nil)
	want := []PlacementView{{Rank: 1, Label: "Delta"}, {Rank: 2, Label: "Alpha"}, {Rank: 3, Label: "Gamma"}}
	if len(got) != len(want) {
		t.Fatalf("placement %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("rank %d: %v, want %v", i+1, got[i], want[i])
		}
	}
	tournament.Status = StatusRunning
	if placements := newPlacements(tournament, matches, nil); placements != nil {
		t.Errorf("running tournament has no placement, is %v", placements)
	}
}

// ---------- Helpers for bracket tests ----------

// testTeamRef is a team in a match of the bracket tests.
func testTeamRef(id int64, isDisqualified bool) *TeamRef {
	return &TeamRef{ID: id, Label: fmt.Sprintf("Team %d", id), IsDisqualified: isDisqualified}
}

// decidedMatch is a confirmed match that team1 won 1:0.
func decidedMatch(id int64, stage string, groupNumber, round int, team1, team2 *TeamRef) Match {
	one, zero := 1, 0
	return Match{ID: id, Stage: stage, GroupNumber: groupNumber, Round: round, TimeSlot: round, Team1: team1, Team2: team2,
		Score1: &one, Score2: &zero, WinnerTeamID: &team1.ID, Status: competition.MatchConfirmed}
}

// ---------- Groups ----------

// TestNewGroupStage checks the advancing marks (a disqualified team never
// advances) and when "K.-o.-Runde starten" is offered.
func TestNewGroupStage(t *testing.T) {
	alpha, beta, gamma := testTeamRef(1, false), testTeamRef(2, true), testTeamRef(3, false)
	teams := []Team{{ID: 1, Name: "Alpha", GroupNumber: 1, Seed: 1}, {ID: 2, Name: "Beta", GroupNumber: 1, Seed: 2, IsDisqualified: true},
		{ID: 3, Name: "Gamma", GroupNumber: 1, Seed: 3}}
	tournament := Tournament{Status: StatusRunning, Version: TemplateVersion{FormatSettings: FormatSettings{
		Format: competition.FormatGroups, AdvancingPerGroup: 3}}}
	matches := []Match{
		decidedMatch(1, competition.StageGroup, 1, 1, alpha, beta),
		decidedMatch(2, competition.StageGroup, 1, 2, beta, gamma),
		decidedMatch(3, competition.StageGroup, 1, 3, gamma, alpha),
	}

	stage := newGroupStage(tournament, matches, teams, nil, time.UTC)
	if len(stage.Groups) != 1 || len(stage.Groups[0].Rows) != 3 || len(stage.Groups[0].Rounds) != 3 {
		t.Fatalf("groups %+v, want one group with 3 rows and 3 rounds", stage.Groups)
	}
	for _, row := range stage.Groups[0].Rows {
		if wantAdvancing := row.TeamID != beta.ID; row.IsAdvancing != wantAdvancing {
			t.Errorf("team %d: IsAdvancing = %v, want %v", row.TeamID, row.IsAdvancing, wantAdvancing)
		}
	}
	if !stage.CanStartPlayoff {
		t.Error("all group matches decided: CanStartPlayoff should be true")
	}

	// An open group match, a started knockout stage or a finished tournament: no button
	openMatches := append([]Match{}, matches...)
	openMatches[2].Status = competition.MatchPending
	if newGroupStage(tournament, openMatches, teams, nil, time.UTC).CanStartPlayoff {
		t.Error("open group match: CanStartPlayoff should be false")
	}
	playoffMatches := append(append([]Match{}, matches...), Match{ID: 4, Stage: competition.StagePlayoff, Round: 1, Status: competition.MatchPending})
	if stage := newGroupStage(tournament, playoffMatches, teams, nil, time.UTC); stage.CanStartPlayoff || !stage.IsPlayoffStarted {
		t.Error("knockout stage started: CanStartPlayoff should be false, IsPlayoffStarted true")
	}
	tournament.Status = StatusFinished
	if newGroupStage(tournament, matches, teams, nil, time.UTC).CanStartPlayoff {
		t.Error("finished tournament: CanStartPlayoff should be false")
	}
}

// ---------- Swiss system ----------

// TestNewSwissStage checks "Nächste Runde auslosen" and "K.-o.-Runde starten"
// across the rounds and that a disqualified team takes no knockout place.
func TestNewSwissStage(t *testing.T) {
	alpha, beta, gamma, delta := testTeamRef(1, false), testTeamRef(2, false), testTeamRef(3, true), testTeamRef(4, false)
	teams := []Team{{ID: 1, Name: "Alpha", Seed: 1}, {ID: 2, Name: "Beta", Seed: 2},
		{ID: 3, Name: "Gamma", Seed: 3, IsDisqualified: true}, {ID: 4, Name: "Delta", Seed: 4}}
	tournament := Tournament{Status: StatusRunning, SwissRoundCount: 2, Version: TemplateVersion{FormatSettings: FormatSettings{
		Format: competition.FormatSwiss, PlayoffTeamCount: 2}}}
	firstRound := []Match{
		decidedMatch(1, competition.StageSwiss, 0, 1, alpha, beta),
		decidedMatch(2, competition.StageSwiss, 0, 1, gamma, delta),
	}
	secondRound := []Match{
		decidedMatch(3, competition.StageSwiss, 0, 2, alpha, gamma),
		decidedMatch(4, competition.StageSwiss, 0, 2, beta, delta),
	}

	// After round 1 of 2: draw the next round, no knockout stage yet
	stage := newSwissStage(tournament, firstRound, teams, nil, time.UTC)
	if !stage.CanDrawNextRound || stage.NextRoundNumber != 2 || stage.CanStartPlayoff {
		t.Errorf("after round 1: CanDrawNextRound %v, NextRoundNumber %d, CanStartPlayoff %v; want true, 2, false",
			stage.CanDrawNextRound, stage.NextRoundNumber, stage.CanStartPlayoff)
	}

	// Round 2 still open: neither
	openSecondRound := append(append([]Match{}, firstRound...), secondRound...)
	openSecondRound[3].Status = competition.MatchPending
	if stage := newSwissStage(tournament, openSecondRound, teams, nil, time.UTC); stage.CanDrawNextRound || stage.CanStartPlayoff {
		t.Error("round 2 open: no button expected")
	}

	// All rounds decided: start the knockout stage; two places, never the disqualified team
	allRounds := append(append([]Match{}, firstRound...), secondRound...)
	stage = newSwissStage(tournament, allRounds, teams, nil, time.UTC)
	if stage.CanDrawNextRound || !stage.CanStartPlayoff {
		t.Errorf("all rounds decided: CanDrawNextRound %v, CanStartPlayoff %v; want false, true", stage.CanDrawNextRound, stage.CanStartPlayoff)
	}
	advancingCount := 0
	for _, row := range stage.Rows {
		if row.IsAdvancing {
			advancingCount++
			if row.TeamID == gamma.ID {
				t.Error("the disqualified team takes a knockout place")
			}
		}
	}
	if advancingCount != 2 {
		t.Errorf("%d knockout places marked, want 2", advancingCount)
	}

	// Without knockout teams in the template the final table ends the tournament
	tournament.Version.PlayoffTeamCount = 0
	if stage := newSwissStage(tournament, allRounds, teams, nil, time.UTC); stage.CanStartPlayoff {
		t.Error("without knockout teams: CanStartPlayoff should be false")
	}
}

// ---------- Sections and finding matches ----------
