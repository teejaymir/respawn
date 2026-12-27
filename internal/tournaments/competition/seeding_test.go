// Tests for the seeding before the start (seeding.go): ranking from the seeding list
// plus draw, seeded knockout brackets (single and double elimination), snake
// distribution over groups and the seeded first Swiss round – without database.

package competition

import (
	"fmt"
	"slices"
	"testing"
)

// ---------- Ranking ----------

// TestDrawRanking checks: seeded teams first in their order, unknown and repeated
// seeded IDs are dropped, the rest follows in shuffled order and the input stays
// unchanged.
func TestDrawRanking(t *testing.T) {
	cases := []struct {
		name            string
		seededTeamIDs   []int64
		shuffle         func([]int64)
		wantRanking     []int64
		wantSeededCount int
	}{
		{"ohne Setzliste, gemischt", nil, reverse, []int64{6, 5, 4, 3, 2, 1}, 0},
		{"ohne Setzliste, ohne Mischen", nil, nil, []int64{1, 2, 3, 4, 5, 6}, 0},
		{"zwei Gesetzte, Rest gemischt", []int64{5, 3}, reverse, []int64{5, 3, 6, 4, 2, 1}, 2},
		{"unbekannte und doppelte fallen weg", []int64{5, 3, 9, 5}, reverse, []int64{5, 3, 6, 4, 2, 1}, 2},
		{"alle gesetzt", []int64{2, 1, 4, 3, 6, 5}, reverse, []int64{2, 1, 4, 3, 6, 5}, 6},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			teamIDs := teamIDsUpTo(6)
			ranking, seededCount := DrawRanking(teamIDs, testCase.seededTeamIDs, testCase.shuffle)
			if !slices.Equal(ranking, testCase.wantRanking) || seededCount != testCase.wantSeededCount {
				t.Errorf("ranking %v (%d seeded), want %v (%d)", ranking, seededCount, testCase.wantRanking, testCase.wantSeededCount)
			}
			if !slices.Equal(teamIDs, teamIDsUpTo(6)) {
				t.Errorf("input changed: %v", teamIDs)
			}
		})
	}
}

// ---------- Knockout brackets ----------

// TestBuildSeededSingleEliminationPlan checks 5 teams (byes to ranks 1–3 at positions
// 0, 2, 3, bye winners already in round 2, third-place match) and 8 teams (standard
// order 1–8, 4–5, 2–7, 3–6).
func TestBuildSeededSingleEliminationPlan(t *testing.T) {
	t.Run("5 Teams", func(t *testing.T) {
		plannedMatches := BuildSeededSingleEliminationPlan([]int64{4, 2, 1, 3, 5}, false)
		if len(plannedMatches) != 8 {
			t.Fatalf("%d matches, want 8 (4 + 2 + final + third place)", len(plannedMatches))
		}
		// Standard order 1–8, 4–5, 2–7, 3–6: ranks 6–8 are empty, so ranks 1–3 get the byes
		wantFirstRound := [][3]any{{int64(4), int64(0), MatchBye}, {int64(3), int64(5), MatchPending},
			{int64(2), int64(0), MatchBye}, {int64(1), int64(0), MatchBye}}
		for position, want := range wantFirstRound {
			match, _ := findPlannedMatch(t, plannedMatches, StageBracket, 1, position)
			got := [3]any{teamIDValue(match.Team1ID), teamIDValue(match.Team2ID), match.Status}
			if got != want {
				t.Errorf("round 1 position %d: %v, want %v", position, got, want)
			}
		}
		secondRound := [][2]int64{{4, 0}, {2, 1}}
		for position, want := range secondRound {
			match, _ := findPlannedMatch(t, plannedMatches, StageBracket, 2, position)
			if got := [2]int64{teamIDValue(match.Team1ID), teamIDValue(match.Team2ID)}; got != want {
				t.Errorf("round 2 position %d: %v, want %v", position, got, want)
			}
		}
		if _, index := findPlannedMatch(t, plannedMatches, StageThirdPlace, 1, 0); index < 0 {
			t.Error("third-place match missing")
		}
	})
	t.Run("8 Teams", func(t *testing.T) {
		plannedMatches := BuildSeededSingleEliminationPlan(teamIDsUpTo(8), false)
		want := [][2]int64{{1, 8}, {4, 5}, {2, 7}, {3, 6}}
		for position, pair := range want {
			match, _ := findPlannedMatch(t, plannedMatches, StageBracket, 1, position)
			if got := [2]int64{teamIDValue(match.Team1ID), teamIDValue(match.Team2ID)}; got != pair {
				t.Errorf("round 1 position %d: %v, want %v", position, got, pair)
			}
		}
	})
	t.Run("3 Teams ohne Spiel um Platz 3", func(t *testing.T) {
		plannedMatches := BuildSeededSingleEliminationPlan([]int64{1, 2, 3}, false)
		for _, match := range plannedMatches {
			if match.Stage == StageThirdPlace {
				t.Error("third-place match with only 3 teams")
			}
		}
	})
}

// TestSeededSingleEliminationKeepsTopSeedsApart checks for 2 to 32 teams: ranks 1 and 2
// meet at the earliest in the final, ranks 1–4 at the earliest in the semi-finals –
// played through with "the better rank always wins".
func TestSeededSingleEliminationKeepsTopSeedsApart(t *testing.T) {
	for teamCount := 2; teamCount <= 32; teamCount++ {
		t.Run(fmt.Sprintf("%d Teams", teamCount), func(t *testing.T) {
			state := NewStateFromPlan(BuildSeededSingleEliminationPlan(teamIDsUpTo(teamCount), false))
			roundCount := RoundCount(teamCount)
			playToEnd(t, state, betterRankWins)
			for _, match := range state.Matches() {
				if match.Stage != StageBracket || match.Team1ID == nil || match.Team2ID == nil {
					continue
				}
				worseRank := max(*match.Team1ID, *match.Team2ID)
				if (worseRank <= 2 && match.Round < roundCount) || (worseRank <= 4 && match.Round < roundCount-1) {
					t.Errorf("ranks %d and %d meet in round %d of %d", *match.Team1ID, *match.Team2ID, match.Round, roundCount)
				}
			}
			if got := teamIDValue(state.ChampionID()); got != 1 {
				t.Errorf("champion %d, want rank 1", got)
			}
		})
	}
}

// betterRankWins lets the team with the lower ID (= better rank in these tests) win 2:1.
func betterRankWins(match *Match) (int, int) {
	if *match.Team1ID < *match.Team2ID {
		return 2, 1
	}
	return 1, 2
}

// TestBuildSeededDoubleEliminationPlan checks 5 teams after the automatic byes (byes
// in the winners' bracket at positions 0, 2, 3; losers' round 1 position 1 is a bye
// without teams), equal match counts per stage as the drawn plan, and that whole
// tournaments from 2 to 16 teams end with rank 1 as champion.
func TestBuildSeededDoubleEliminationPlan(t *testing.T) {
	t.Run("5 Teams", func(t *testing.T) {
		plannedMatches := BuildSeededDoubleEliminationPlan(teamIDsUpTo(5))
		var byePositions []int
		for _, match := range plannedMatches {
			if match.Stage == StageWinners && match.Round == 1 && match.Status == MatchBye {
				byePositions = append(byePositions, match.Position)
			}
		}
		if !slices.Equal(byePositions, []int{0, 2, 3}) {
			t.Errorf("byes at %v, want [0 2 3]", byePositions)
		}
		_, deadIndex := findPlannedMatch(t, plannedMatches, StageLosers, 1, 1)
		_, waitingIndex := findPlannedMatch(t, plannedMatches, StageLosers, 1, 0)
		state := NewStateFromPlan(plannedMatches)
		state.ResolveAutomaticByes()
		if got := state.MatchByID(int64(deadIndex + 1)).Status; got != MatchBye {
			t.Errorf("losers' round 1 position 1: %s, want bye", got)
		}
		if got := state.MatchByID(int64(waitingIndex + 1)).Status; got != MatchPending {
			t.Errorf("losers' round 1 position 0: %s, want pending (loser of 4:5)", got)
		}
	})
	for teamCount := 2; teamCount <= 16; teamCount++ {
		t.Run(fmt.Sprintf("%d Teams bis zum Ende", teamCount), func(t *testing.T) {
			seededPlan := BuildSeededDoubleEliminationPlan(teamIDsUpTo(teamCount))
			if got, want := countMatchesPerStage(seededPlan), countMatchesPerStage(BuildDoubleEliminationPlan(teamIDsUpTo(teamCount), nil)); got != want {
				t.Errorf("matches per stage %v, want %v as in the drawn plan", got, want)
			}
			state := NewStateFromPlan(seededPlan)
			state.ResolveAutomaticByes()
			playToEnd(t, state, betterRankWins)
			expectFinished(t, state, 1)
		})
	}
}

// countMatchesPerStage counts the planned matches of the winners' bracket, the losers'
// bracket and the grand final.
func countMatchesPerStage(plannedMatches []PlannedMatch) [3]int {
	var counts [3]int
	for _, match := range plannedMatches {
		switch match.Stage {
		case StageWinners:
			counts[0]++
		case StageLosers:
			counts[1]++
		case StageGrandFinal:
			counts[2]++
		}
	}
	return counts
}

// ---------- Groups ----------

// TestAssignSeededGroups checks the snake order with examples, including more seeded
// teams than groups and groups of different sizes.
func TestAssignSeededGroups(t *testing.T) {
	cases := []struct {
		name       string
		ranking    []int64
		groupSize  int
		wantGroups [][]int64
	}{
		{"7 Teams, Größe 4", []int64{7, 6, 5, 1, 2, 3, 4}, 4, [][]int64{{7, 1, 2, 4}, {6, 5, 3}}},
		{"10 Teams, Größe 4", teamIDsUpTo(10), 4, [][]int64{{1, 6, 7, 10}, {2, 5, 8}, {3, 4, 9}}},
		{"9 Teams, Größe 3", teamIDsUpTo(9), 3, [][]int64{{1, 6, 7}, {2, 5, 8}, {3, 4, 9}}},
		{"4 Teams, eine Gruppe", teamIDsUpTo(4), 4, [][]int64{{1, 2, 3, 4}}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			groups := AssignSeededGroups(testCase.ranking, testCase.groupSize)
			if !slices.EqualFunc(groups, testCase.wantGroups, slices.Equal[[]int64]) {
				t.Errorf("groups %v, want %v", groups, testCase.wantGroups)
			}
		})
	}
	if groups := AssignSeededGroups(nil, 4); groups != nil {
		t.Errorf("no teams: %v, want nil", groups)
	}
}

// TestAssignSeededGroupsMatchesGroupSizes checks for 2 to 40 teams and group sizes 3 to
// 8: the same group sizes as AssignGroups, every team exactly once, and ranks 1…G
// in G different groups.
func TestAssignSeededGroupsMatchesGroupSizes(t *testing.T) {
	for teamCount := 2; teamCount <= 40; teamCount++ {
		for groupSize := 3; groupSize <= 8; groupSize++ {
			ranking := teamIDsUpTo(teamCount)
			seededGroups := AssignSeededGroups(ranking, groupSize)
			drawnGroups := AssignGroups(ranking, groupSize, nil)
			if len(seededGroups) != len(drawnGroups) {
				t.Fatalf("%d teams, size %d: %d groups, want %d", teamCount, groupSize, len(seededGroups), len(drawnGroups))
			}
			groupOfTeam := map[int64]int{}
			for groupIndex := range seededGroups {
				if len(seededGroups[groupIndex]) != len(drawnGroups[groupIndex]) {
					t.Errorf("%d teams, size %d: group %d has %d teams, want %d", teamCount, groupSize,
						groupIndex+1, len(seededGroups[groupIndex]), len(drawnGroups[groupIndex]))
				}
				for _, teamID := range seededGroups[groupIndex] {
					if _, isTwice := groupOfTeam[teamID]; isTwice {
						t.Errorf("%d teams, size %d: team %d twice", teamCount, groupSize, teamID)
					}
					groupOfTeam[teamID] = groupIndex
				}
			}
			if len(groupOfTeam) != teamCount {
				t.Errorf("%d teams, size %d: %d placed", teamCount, groupSize, len(groupOfTeam))
			}
			usedGroups := map[int]bool{}
			for rank := int64(1); rank <= int64(len(seededGroups)); rank++ {
				usedGroups[groupOfTeam[rank]] = true
			}
			if len(usedGroups) != len(seededGroups) {
				t.Errorf("%d teams, size %d: ranks 1…%d share groups", teamCount, groupSize, len(seededGroups))
			}
		}
	}
}

// ---------- Swiss system ----------

// TestPairSwissSeededFirstRound checks top half against bottom half and the bye for
// the last-ranked team with an odd number.
func TestPairSwissSeededFirstRound(t *testing.T) {
	cases := []struct {
		name      string
		ranking   []int64
		wantPairs [][2]int64
		wantBye   int64
	}{
		{"6 Teams, zwei Gesetzte", []int64{5, 3, 1, 2, 4, 6}, [][2]int64{{5, 2}, {3, 4}, {1, 6}}, 0},
		{"7 Teams", teamIDsUpTo(7), [][2]int64{{1, 4}, {2, 5}, {3, 6}}, 7},
		{"4 Teams", teamIDsUpTo(4), [][2]int64{{1, 3}, {2, 4}}, 0},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			pairs, byeTeamID := PairSwissSeededFirstRound(testCase.ranking)
			if !slices.Equal(pairs, testCase.wantPairs) || teamIDValue(byeTeamID) != testCase.wantBye {
				t.Errorf("pairs %v, bye %d – want %v, bye %d", pairs, teamIDValue(byeTeamID), testCase.wantPairs, testCase.wantBye)
			}
		})
	}
}
