// Tests for standings and group mode: group distribution, circle method,
// standings with all tie-breakers, seeding of the knockout stage (crosswise,
// byes to the best teams) and the engine in group mode (disqualification,
// swap between groups). Helpers such as expectMatch are in
// bracket_engine_test.go, NewStateFromPlan in bracket_engine.go.

package competition

import (
	"fmt"
	"slices"
	"testing"
)

// ---------- Helpers ----------

// teamIDsUpTo returns the team IDs 1…count.
func teamIDsUpTo(count int) []int64 {
	teamIDs := make([]int64, count)
	for i := range teamIDs {
		teamIDs[i] = int64(i + 1)
	}
	return teamIDs
}

// confirmedMatch builds a confirmed match team1:team2 with a result (winner
// by points, none on a draw).
func confirmedMatch(team1, team2 int64, score1, score2 int) StandingsMatch {
	match := StandingsMatch{Team1ID: &team1, Team2ID: &team2, Score1: &score1, Score2: &score2, Status: MatchConfirmed}
	switch {
	case score1 > score2:
		match.WinnerTeamID = &team1
	case score2 > score1:
		match.WinnerTeamID = &team2
	}
	return match
}

// standingsOrder returns the team IDs of the standings in ranking order.
func standingsOrder(standings []StandingRow) []int64 {
	order := []int64{}
	for _, row := range standings {
		order = append(order, row.TeamID)
	}
	return order
}

// buildSevenTeamGroupState builds group mode like Store.Start with 7 teams
// with 4 per group, without shuffling: group A = 1, 3, 5, 7 (6 matches), group B = 2, 4, 6
// (3 matches, one team is free each round).
func buildSevenTeamGroupState() *State {
	return NewStateFromPlan(BuildGroupStagePlan(AssignGroups(teamIDsUpTo(7), 4, nil)))
}

// groupMatchesOf returns the group matches in which the team takes part.
func groupMatchesOf(state *State, teamID int64) []*Match {
	var teamMatches []*Match
	for _, match := range state.matches {
		if match.Stage == StageGroup && isTeamInMatch(match, teamID) {
			teamMatches = append(teamMatches, match)
		}
	}
	return teamMatches
}

// ---------- Groups and schedule ----------

// TestAssignGroups checks the number and size of the groups (distributed in turn).
func TestAssignGroups(t *testing.T) {
	tests := []struct {
		teamCount, groupSize int
		wantSizes            []int
	}{
		{7, 4, []int{4, 3}},
		{8, 4, []int{4, 4}},
		{9, 4, []int{3, 3, 3}},
		{8, 3, []int{3, 3, 2}},
		{3, 8, []int{3}},
	}
	for _, test := range tests {
		groups := AssignGroups(teamIDsUpTo(test.teamCount), test.groupSize, nil)
		sizes := []int{}
		for _, group := range groups {
			sizes = append(sizes, len(group))
		}
		if !slices.Equal(sizes, test.wantSizes) {
			t.Errorf("%d teams à %d: groups %v, want %v", test.teamCount, test.groupSize, sizes, test.wantSizes)
		}
	}
	if groups := AssignGroups(teamIDsUpTo(7), 4, nil); !slices.Equal(groups[0], []int64{1, 3, 5, 7}) || !slices.Equal(groups[1], []int64{2, 4, 6}) {
		t.Errorf("distributed round-robin: %v", groups)
	}
	reversed := func(teamIDs []int64) { slices.Reverse(teamIDs) }
	if groups := AssignGroups(teamIDsUpTo(4), 2, reversed); !slices.Equal(groups[0], []int64{4, 2}) {
		t.Errorf("with shuffle: %v", groups)
	}
}

// TestCanFormGroups checks the minimum number of teams for group mode.
func TestCanFormGroups(t *testing.T) {
	tests := []struct {
		teamCount, groupSize, advancing int
		want                            bool
	}{
		{7, 4, 2, true},  // 4 + 3, 2 advance from each
		{3, 4, 2, true},  // one group with 3, 2 advance
		{2, 4, 2, false}, // one group with 2 – nobody is eliminated
		{3, 3, 1, false}, // one group, only 1 advances – no knockout stage
		{4, 3, 1, true},  // 2 + 2, 1 advances from each
		{5, 4, 3, false}, // 3 + 2, smallest group not larger than 3
		{1, 4, 1, false}, // too few teams
		{16, 4, 2, true}, // 4 groups
		{10, 8, 4, true}, // 5 + 5, 4 advance from each
	}
	for _, test := range tests {
		if got := CanFormGroups(test.teamCount, test.groupSize, test.advancing); got != test.want {
			t.Errorf("%d teams à %d, %d advancing: %v, want %v", test.teamCount, test.groupSize, test.advancing, got, test.want)
		}
	}
}

// TestBuildRoundRobin checks the circle method for 2–9 teams: each pairing
// exactly once, no team twice in a round, number of rounds, and with an
// odd number every team has exactly one free round.
func TestBuildRoundRobin(t *testing.T) {
	for teamCount := 2; teamCount <= 9; teamCount++ {
		teamIDs := teamIDsUpTo(teamCount)
		rounds := buildRoundRobin(teamIDs)
		wantRounds := teamCount - 1
		if teamCount%2 == 1 {
			wantRounds = teamCount
		}
		if len(rounds) != wantRounds {
			t.Errorf("%d teams: %d rounds, want %d", teamCount, len(rounds), wantRounds)
		}
		seenPairs := map[[2]int64]int{}
		restCount := map[int64]int{}
		for roundIndex, pairs := range rounds {
			inRound := map[int64]bool{}
			for _, pair := range pairs {
				for _, teamID := range pair {
					if inRound[teamID] {
						t.Errorf("%d teams, round %d: team %d twice", teamCount, roundIndex+1, teamID)
					}
					inRound[teamID] = true
				}
				seenPairs[[2]int64{min(pair[0], pair[1]), max(pair[0], pair[1])}]++
			}
			for _, teamID := range teamIDs {
				if !inRound[teamID] {
					restCount[teamID]++
				}
			}
		}
		if len(seenPairs) != teamCount*(teamCount-1)/2 {
			t.Errorf("%d teams: %d different pairings, want %d", teamCount, len(seenPairs), teamCount*(teamCount-1)/2)
		}
		for pair, count := range seenPairs {
			if count != 1 {
				t.Errorf("%d teams: pairing %v %d times", teamCount, pair, count)
			}
		}
		for _, teamID := range teamIDs {
			wantRests := teamCount % 2 // odd: exactly one free round, even: never
			if restCount[teamID] != wantRests {
				t.Errorf("%d teams: team %d rests %d times, want %d", teamCount, teamID, restCount[teamID], wantRests)
			}
		}
	}
	if buildRoundRobin(teamIDsUpTo(1)) != nil {
		t.Error("one team: no schedule expected")
	}
}

// TestBuildGroupStagePlan checks 7 teams with 4 per group: 6 + 3 matches, stage group,
// time slot = round, no references.
func TestBuildGroupStagePlan(t *testing.T) {
	plannedMatches := BuildGroupStagePlan(AssignGroups(teamIDsUpTo(7), 4, nil))
	matchCountOfGroup := map[int]int{}
	for _, match := range plannedMatches {
		matchCountOfGroup[match.GroupNumber]++
		if match.Stage != StageGroup || match.TimeSlot != match.Round || match.Status != MatchPending ||
			match.WinnerNext != nil || match.LoserNext != nil || match.Team1ID == nil || match.Team2ID == nil {
			t.Errorf("match scheduled wrongly: %+v", match)
		}
	}
	if matchCountOfGroup[1] != 6 || matchCountOfGroup[2] != 3 {
		t.Errorf("matches per group %v, want A = 6, B = 3", matchCountOfGroup)
	}
}

// ---------- Standings ----------

// TestComputeStandings checks the tie-breakers of the groups at every level,
// draws, walkovers, reported matches and disqualified teams.
func TestComputeStandings(t *testing.T) {
	seeds := map[int64]int{1: 4, 2: 3, 3: 2, 4: 1} // seed: team 4 is the "best" seed
	walkover := func(team1, team2, winner int64) StandingsMatch {
		return StandingsMatch{Team1ID: &team1, Team2ID: &team2, WinnerTeamID: &winner, Status: MatchWalkover}
	}
	tests := []struct {
		name         string
		matches      []StandingsMatch
		disqualified map[int64]bool
		wantOrder    []int64
	}{
		{"Punkte", []StandingsMatch{confirmedMatch(1, 2, 3, 0), confirmedMatch(3, 4, 0, 1), confirmedMatch(1, 4, 2, 1)},
			nil, []int64{1, 4, 3, 2}}, // 1: 6 pts, 4: 3 pts, 2 and 3: 0 pts – difference −1 before −3
		{"direkter Vergleich vor Differenz", []StandingsMatch{
			confirmedMatch(1, 3, 9, 0), // 1: +9
			confirmedMatch(2, 1, 1, 0), // 2 beats 1
			confirmedMatch(2, 4, 0, 1), // 2 loses
			confirmedMatch(1, 4, 5, 0),
		}, nil, []int64{1, 4, 2, 3}}, // 2 and 4 with 3 pts each: 4 beat 2, although 2 has the better difference
		{"direkter Vergleich bei Gleichstand", []StandingsMatch{
			confirmedMatch(1, 3, 9, 0), // 1: 3 pts, +9
			confirmedMatch(2, 1, 1, 0), // 2: 3 pts – beats 1
			confirmedMatch(4, 2, 1, 0), // 4: 3 pts
			confirmedMatch(1, 4, 0, 0), // draw: 1 and 4 with 1 pt each
			confirmedMatch(2, 3, 0, 5), // 3: 3 pts
		}, nil, []int64{1, 4, 3, 2}}, // 1 and 4 (4 pts): draw in the comparison → difference +8 before +1; 2 and 3: 3 beat 2
		{"Differenz", []StandingsMatch{
			confirmedMatch(1, 2, 1, 1), // draw among the teams on equal points
			confirmedMatch(1, 3, 5, 0), // 1: +5
			confirmedMatch(2, 3, 2, 0), // 2: +2
		}, nil, []int64{1, 2, 4, 3}}, // 3 and 4 without a comparison: difference 0 before −7
		{"erzielte Punkte", []StandingsMatch{
			confirmedMatch(1, 2, 2, 2), // draw, both difference 0 afterwards equal
			confirmedMatch(1, 3, 3, 1), // 1: +2, 5 scored
			confirmedMatch(2, 3, 6, 4), // 2: +2, 8 scored
		}, nil, []int64{2, 1, 4, 3}},
		{"Los", []StandingsMatch{confirmedMatch(1, 2, 1, 1), confirmedMatch(3, 4, 1, 1)},
			nil, []int64{4, 3, 2, 1}}, // everything equal: lot 1 (team 4) first
		{"kampflos zählt als Sieg ohne Punkte", []StandingsMatch{walkover(1, 2, 2), confirmedMatch(3, 4, 1, 0)},
			nil, []int64{3, 2, 1, 4}}, // 2 and 3 with 3 pts each: 3 has +1, 2 only 0; 1 (±0) before 4 (−1)
		{"gemeldet zählt nicht", []StandingsMatch{{Team1ID: pointer(int64(1)), Team2ID: pointer(int64(2)),
			Score1: pointer(5), Score2: pointer(0), Status: MatchReported}}, nil, []int64{4, 3, 2, 1}},
		{"disqualifiziert ans Ende", []StandingsMatch{confirmedMatch(1, 2, 3, 0), confirmedMatch(1, 3, 3, 0)},
			map[int64]bool{1: true}, []int64{4, 3, 2, 1}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			standings := ComputeStandings(test.matches, teamIDsUpTo(4), seeds, test.disqualified, StandingsGroup)
			for i, row := range standings {
				if row.Rank != i+1 {
					t.Errorf("rank %d at position %d", row.Rank, i+1)
				}
			}
			if test.wantOrder != nil && !slices.Equal(standingsOrder(standings), test.wantOrder) {
				t.Errorf("order %v, want %v", standingsOrder(standings), test.wantOrder)
			}
		})
	}

	// Counting of one row: matches, W/D/L, points, scored/conceded, walkover without points
	rows := ComputeStandings([]StandingsMatch{confirmedMatch(1, 2, 3, 1), confirmedMatch(1, 3, 2, 2), walkover(4, 1, 4)},
		teamIDsUpTo(4), seeds, nil, StandingsGroup)
	rowOf := map[int64]StandingRow{}
	for _, row := range rows {
		rowOf[row.TeamID] = row
	}
	got := rowOf[1]
	want := StandingRow{TeamID: 1, Rank: got.Rank, Seed: 4, Played: 3, Wins: 1, Draws: 1, Losses: 1, Points: 4,
		ScoredPoints: 5, ConcededPoints: 3, PointDifference: 2, Buchholz: got.Buchholz}
	if got != want {
		t.Errorf("row team 1: %+v, want %+v", got, want)
	}
	if rowOf[4].Points != 3 || rowOf[4].ScoredPoints != 0 || rowOf[4].Wins != 1 {
		t.Errorf("forfeit: %+v", rowOf[4])
	}
}

// TestComputeStandingsSwiss checks the swiss mode: Buchholz before difference,
// bye as a win without a Buchholz opponent.
func TestComputeStandingsSwiss(t *testing.T) {
	bye := StandingsMatch{Team1ID: pointer(int64(4)), WinnerTeamID: pointer(int64(4)), Status: MatchBye}
	matches := []StandingsMatch{confirmedMatch(1, 2, 1, 0), confirmedMatch(3, 1, 9, 0), bye}
	standings := ComputeStandings(matches, teamIDsUpTo(4), map[int64]int{1: 1, 2: 2, 3: 3, 4: 4}, nil, StandingsSwiss)
	// 1: 3 pts (opponents 2 and 3 → Buchholz 0 + 3 = 3), 3: 3 pts (opponent 1 → 3),
	// 4: 3 pts (bye, Buchholz 0) → 1 and 3 equal on Buchholz, 3 has the better difference
	if got := standingsOrder(standings); !slices.Equal(got, []int64{3, 1, 4, 2}) {
		t.Errorf("Swiss table %v, want [3 1 4 2]", got)
	}
}

// ---------- Knockout stage ----------

// TestSeedingOrder checks the standard seeding order.
func TestSeedingOrder(t *testing.T) {
	if got := seedingOrder(8); !slices.Equal(got, []int{1, 8, 4, 5, 2, 7, 3, 6}) {
		t.Errorf("seeding order 8: %v", got)
	}
	if got := seedingOrder(4); !slices.Equal(got, []int{1, 4, 2, 3}) {
		t.Errorf("seeding order 4: %v", got)
	}
}

// TestBuildSeededFirstRound checks 6 teams: byes to seeds 1 and 2.
func TestBuildSeededFirstRound(t *testing.T) {
	ranked := []int64{11, 12, 13, 14, 15, 16} // seed 1 = team 11 …
	pairs := buildSeededFirstRound(ranked)
	want := [][2]int64{{11, 0}, {14, 15}, {12, 0}, {13, 16}}
	for i, pair := range pairs {
		got := [2]int64{teamIDValue(pair[0]), teamIDValue(pair[1])}
		if got != want[i] {
			t.Errorf("match %d: %v, want %v", i, got, want[i])
		}
	}
}

// TestPlayoffSeeding checks the ranking A1, B1, A2, B2 and skipping
// disqualified teams.
func TestPlayoffSeeding(t *testing.T) {
	groupStandings := [][]StandingRow{
		{{TeamID: 1}, {TeamID: 3}, {TeamID: 5}},
		{{TeamID: 2}, {TeamID: 4, IsDisqualified: true}, {TeamID: 6}},
	}
	if got := PlayoffSeeding(groupStandings, 2); !slices.Equal(got, []int64{1, 2, 3, 6}) {
		t.Errorf("ranking %v, want [1 2 3 6]", got)
	}
	if got := PlayoffSeeding(groupStandings, 1); !slices.Equal(got, []int64{1, 2}) {
		t.Errorf("only group winners: %v", got)
	}
}

// TestPlayoffCrossSeeding checks: with 2 to 6 groups with 1 to 3
// advancing teams, two teams of the same group never meet in the first knockout
// round – with 3 groups only thanks to separateSameGroupPairs.
func TestPlayoffCrossSeeding(t *testing.T) {
	for _, groupCount := range []int{2, 3, 4, 5, 6} {
		for _, advancing := range []int{1, 2, 3} {
			if groupCount*advancing < 2 {
				continue
			}
			// Standings: team ID = 10 × group + place
			groupStandings := make([][]StandingRow, groupCount)
			groupOf := map[int64]int{}
			for group := range groupStandings {
				for place := 1; place <= 4; place++ {
					teamID := int64(10*(group+1) + place)
					groupStandings[group] = append(groupStandings[group], StandingRow{TeamID: teamID, Rank: place})
					groupOf[teamID] = group
				}
			}
			rankedTeamIDs := PlayoffSeeding(groupStandings, advancing)
			seededTeamCount := 0
			for _, match := range BuildPlayoffPlan(rankedTeamIDs, groupOf, 1, false) {
				if match.Round != 1 {
					continue
				}
				for _, teamID := range []*int64{match.Team1ID, match.Team2ID} {
					if teamID != nil {
						seededTeamCount++
					}
				}
				if match.Team1ID != nil && match.Team2ID != nil && groupOf[*match.Team1ID] == groupOf[*match.Team2ID] {
					t.Errorf("%d groups, %d advancing: %d against %d from the same group", groupCount, advancing, *match.Team1ID, *match.Team2ID)
				}
			}
			// The swap must not lose or duplicate a team
			if seededTeamCount != len(rankedTeamIDs) {
				t.Errorf("%d groups, %d advancing: %d teams in round 1, want %d", groupCount, advancing, seededTeamCount, len(rankedTeamIDs))
			}
		}
	}
}

// TestBuildPlayoffPlan checks the knockout bracket after the groups: stage playoff,
// time slots following on, references, bye winners already in the follow-up match.
func TestBuildPlayoffPlan(t *testing.T) {
	plannedMatches := BuildPlayoffPlan([]int64{1, 2, 3}, nil, 4, false)
	if len(plannedMatches) != 3 {
		t.Fatalf("%d matches, want 3", len(plannedMatches))
	}
	for _, match := range plannedMatches {
		if match.Stage != StagePlayoff || match.TimeSlot != 3+match.Round {
			t.Errorf("match wrong: %+v", match)
		}
	}
	// Semi-final 1: seed 1 with a bye, semi-final 2: 2 against 3
	if plannedMatches[0].Status != MatchBye || teamIDValue(plannedMatches[0].WinnerTeamID) != 1 ||
		teamIDValue(plannedMatches[2].Team1ID) != 1 || teamIDValue(plannedMatches[1].Team1ID) != 2 ||
		teamIDValue(plannedMatches[1].Team2ID) != 3 || plannedMatches[1].WinnerNext.Slot != 2 {
		t.Errorf("seeding wrong: %+v", plannedMatches)
	}
}

// ---------- Engine in group mode ----------

// TestGroupEngineDisqualify checks: all open group matches of the team are
// walkovers for the opponents, decided ones stay; no champion without a knockout stage.
func TestGroupEngineDisqualify(t *testing.T) {
	state := buildSevenTeamGroupState()
	teamMatches := groupMatchesOf(state, 1)
	if len(teamMatches) != 3 {
		t.Fatalf("team 1 has %d group matches, want 3", len(teamMatches))
	}
	decided := teamMatches[0]
	playMatch(t, state, decided.ID, 0, 5) // team 1 loses or wins – stays that way
	reportMatch(state, teamMatches[1].ID)
	markAllUnchanged(state)

	if err := state.Disqualify(1); err != nil {
		t.Fatalf("disqualify: %v", err)
	}
	if decided.Status != MatchConfirmed || state.changedMatchIDs[decided.ID] {
		t.Errorf("decided match changed: %s", decided.Status)
	}
	for _, match := range teamMatches[1:] {
		opponentID := match.OpponentOf(1)
		if match.Status != MatchWalkover || !isSameTeamID(match.WinnerID, opponentID) || match.ReportedByUserID != nil {
			t.Errorf("match %d: status %s, winner %d – want forfeit for %d", match.ID, match.Status,
				teamIDValue(match.WinnerID), teamIDValue(opponentID))
		}
	}
	if len(state.ChangedMatches()) != 2 {
		t.Errorf("%d changed matches, want 2", len(state.ChangedMatches()))
	}
	if state.ChampionID() != nil {
		t.Error("groups without knockout round have no champion")
	}
}

// TestGroupEngineDisqualifyInPlayoff checks: if the team is already in the
// knockout stage, it loses there by walkover – as in a bracket.
func TestGroupEngineDisqualifyInPlayoff(t *testing.T) {
	plannedMatches := BuildGroupStagePlan([][]int64{{1, 2, 3}, {4, 5, 6}})
	plannedMatches = append(plannedMatches, BuildPlayoffPlan([]int64{1, 4, 2, 5}, nil, 4, false)...)
	// The references of the knockout bracket point to indices within its plan – shift them
	for i := 6; i < len(plannedMatches); i++ {
		if next := plannedMatches[i].WinnerNext; next != nil {
			next.MatchIndex += 6
		}
		if next := plannedMatches[i].LoserNext; next != nil {
			next.MatchIndex += 6
		}
	}
	state := NewStateFromPlan(plannedMatches)
	for _, match := range state.matches {
		if match.Stage == StageGroup {
			playMatch(t, state, match.ID, 2, 1)
		}
	}
	markAllUnchanged(state)
	if err := state.Disqualify(5); err != nil {
		t.Fatalf("disqualify: %v", err)
	}
	// Semi-final 1 (ID 7): 1 against 5 → walkover for 1
	expectMatch(t, state, 7, 1, 5, 1, MatchWalkover)
	expectMatch(t, state, 9, 1, 0, 0, MatchPending)
	if len(state.ChangedMatches()) != 3 {
		t.Errorf("%d changed matches, want 3 (semi-finals, final and third-place match)", len(state.ChangedMatches()))
	}
}

// TestGroupEngineSwap checks the swap between groups: all matches of both
// teams rewritten, reports discarded; not in the same group and not
// after a decided match; after the start of the knockout stage as in the bracket.
func TestGroupEngineSwap(t *testing.T) {
	t.Run("between groups", func(t *testing.T) {
		state := buildSevenTeamGroupState()
		matchesOfOne := groupMatchesOf(state, 1)
		matchesOfTwo := groupMatchesOf(state, 2)
		reportMatch(state, matchesOfOne[0].ID)
		markAllUnchanged(state)
		if err := state.SwapTeams(1, 2); err != nil {
			t.Fatalf("SwapTeams: %v", err)
		}
		for _, match := range matchesOfOne {
			if !isTeamInMatch(match, 2) || isTeamInMatch(match, 1) || match.GroupNumber != 1 {
				t.Errorf("match %d (group %d): teams %d:%d – want team 2 instead of 1", match.ID, match.GroupNumber,
					teamIDValue(match.Team1ID), teamIDValue(match.Team2ID))
			}
		}
		for _, match := range matchesOfTwo {
			if !isTeamInMatch(match, 1) || isTeamInMatch(match, 2) {
				t.Errorf("match %d: teams %d:%d – want team 1 instead of 2", match.ID, teamIDValue(match.Team1ID), teamIDValue(match.Team2ID))
			}
		}
		if matchesOfOne[0].Status != MatchPending || matchesOfOne[0].ReportedByUserID != nil {
			t.Errorf("report not discarded: %s", matchesOfOne[0].Status)
		}
		if len(state.ChangedMatches()) != len(matchesOfOne)+len(matchesOfTwo) {
			t.Errorf("%d changed matches, want %d", len(state.ChangedMatches()), len(matchesOfOne)+len(matchesOfTwo))
		}
		if state.groupNumberOf(1) != 2 || state.groupNumberOf(2) != 1 {
			t.Errorf("groups after the swap: 1 → %d, 2 → %d", state.groupNumberOf(1), state.groupNumberOf(2))
		}
	})
	t.Run("same group", func(t *testing.T) {
		state := buildSevenTeamGroupState()
		if err := state.SwapTeams(1, 3); err != ErrSwapNotAllowed {
			t.Errorf("error %v, want ErrSwapNotAllowed", err)
		}
	})
	t.Run("after a decided match", func(t *testing.T) {
		state := buildSevenTeamGroupState()
		playMatch(t, state, groupMatchesOf(state, 2)[0].ID, 1, 0)
		if err := state.SwapTeams(1, 2); err != ErrSwapNotAllowed {
			t.Errorf("error %v, want ErrSwapNotAllowed", err)
		}
		if state.CanSwapGroupTeam(2) || !state.CanSwapGroupTeam(1) {
			t.Error("CanSwapGroupTeam wrong")
		}
	})
	t.Run("disqualified team in new pairing", func(t *testing.T) {
		state := buildSevenTeamGroupState()
		state.disqualified[2] = true // marking without matches (as after lifting/resetting)
		if err := state.SwapTeams(1, 2); err != nil {
			t.Fatalf("SwapTeams: %v", err)
		}
		for _, match := range groupMatchesOf(state, 2) {
			if match.Status != MatchWalkover || isSameTeamID(match.WinnerID, pointer(int64(2))) {
				t.Errorf("match %d: %s, winner %d", match.ID, match.Status, teamIDValue(match.WinnerID))
			}
		}
	})
	t.Run("after the knockout round starts", func(t *testing.T) {
		state := buildSevenTeamGroupState()
		if !state.IsGroupSwapPhase() {
			t.Fatal("before the knockout round: swap between groups expected")
		}
		state.matches = append(state.matches, &Match{ID: 100, Stage: StagePlayoff, Round: 1, TimeSlot: 8,
			Team1ID: pointer(int64(1)), Team2ID: pointer(int64(2)), Status: MatchPending})
		if state.IsGroupSwapPhase() {
			t.Error("after the knockout round starts no swap between groups")
		}
	})
}

// TestGroupEngineDraw checks that in group mode a draw counts when draws are
// allowed and is rejected without permission.
func TestGroupEngineDraw(t *testing.T) {
	for _, allowsDraws := range []bool{true, false} {
		t.Run(fmt.Sprint(allowsDraws), func(t *testing.T) {
			state := buildSevenTeamGroupState()
			state.allowsDraws = allowsDraws
			err := state.SetResult(state.matches[0], 1, 1)
			if allowsDraws && (err != nil || state.matches[0].Status != MatchConfirmed || state.matches[0].WinnerID != nil) {
				t.Errorf("draw allowed: %v, status %s", err, state.matches[0].Status)
			}
			if !allowsDraws && err != ErrMatchClosed {
				t.Errorf("draw forbidden: %v", err)
			}
		})
	}
}
