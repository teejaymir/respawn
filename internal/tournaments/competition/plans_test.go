// Tests of the plan helpers (plans.go) and the rule for draws – without database.

package competition

import (
	"testing"
)

// pointer returns a pointer to value (for optional fields in test data).
func pointer[T any](value T) *T {
	return &value
}

// TestBracketSizeAndRoundCount checks bracket size and number of rounds.
func TestBracketSizeAndRoundCount(t *testing.T) {
	cases := []struct{ teamCount, wantSize, wantRounds int }{
		{0, 1, 0}, {1, 1, 0}, {2, 2, 1}, {3, 4, 2}, {4, 4, 2}, {5, 8, 3}, {8, 8, 3}, {9, 16, 4}, {256, 256, 8},
	}
	for _, testCase := range cases {
		if got := bracketSize(testCase.teamCount); got != testCase.wantSize {
			t.Errorf("bracketSize(%d) = %d, want %d", testCase.teamCount, got, testCase.wantSize)
		}
		if got := RoundCount(testCase.teamCount); got != testCase.wantRounds {
			t.Errorf("RoundCount(%d) = %d, want %d", testCase.teamCount, got, testCase.wantRounds)
		}
	}
}

// reverse is a deterministic "shuffle" for tests.
func reverse(teamIDs []int64) {
	for i, j := 0, len(teamIDs)-1; i < j; i, j = i+1, j-1 {
		teamIDs[i], teamIDs[j] = teamIDs[j], teamIDs[i]
	}
}

// TestBuildFirstRound checks for various team counts: P/2 matches, each team
// exactly once, no match with two byes, P − n byes, which do not all stand at the end.
func TestBuildFirstRound(t *testing.T) {
	for _, teamCount := range []int{2, 3, 5, 6, 7, 8, 9} {
		teamIDs := make([]int64, teamCount)
		for i := range teamIDs {
			teamIDs[i] = int64(i + 1)
		}
		pairs := buildFirstRound(teamIDs, reverse)
		bracketSlotCount := bracketSize(teamCount)
		if len(pairs) != bracketSlotCount/2 {
			t.Fatalf("%d teams: %d matches, want %d", teamCount, len(pairs), bracketSlotCount/2)
		}
		seenTeams := map[int64]int{}
		byeCount := 0
		byePositions := []int{}
		for position, pair := range pairs {
			if pair[0] == nil {
				t.Errorf("%d teams: match %d without team 1", teamCount, position)
				continue
			}
			seenTeams[*pair[0]]++
			if pair[1] == nil {
				byeCount++
				byePositions = append(byePositions, position)
			} else {
				seenTeams[*pair[1]]++
			}
		}
		if len(seenTeams) != teamCount {
			t.Errorf("%d teams: %d different teams in the bracket", teamCount, len(seenTeams))
		}
		for teamID, count := range seenTeams {
			if count != 1 {
				t.Errorf("%d teams: team %d appears %d times", teamCount, teamID, count)
			}
		}
		if byeCount != bracketSlotCount-teamCount {
			t.Errorf("%d teams: %d byes, want %d", teamCount, byeCount, bracketSlotCount-teamCount)
		}
		// Evenly distributed: with 3 teams (1 bye in 2 matches) and 6
		// teams (2 in 4) not everything is bunched at the back or alternating.
		if teamCount == 6 && (byePositions[0] != 1 || byePositions[1] != 3) {
			t.Errorf("6 teams: byes at %v, want [1 3]", byePositions)
		}
	}
	// The shuffle takes effect: with reverse, match 0 starts with the last team.
	if pairs := buildFirstRound([]int64{1, 2, 3, 4}, reverse); *pairs[0][0] != 4 {
		t.Errorf("shuffle not applied: match 0 starts with %d", *pairs[0][0])
	}
	if pairs := buildFirstRound([]int64{1}, nil); pairs != nil {
		t.Errorf("1 team: no matches expected, got %v", pairs)
	}
}

// TestNextSlot checks where winners advance to.
func TestNextSlot(t *testing.T) {
	cases := []struct{ round, position, wantRound, wantPosition, wantSlot int }{
		{1, 0, 2, 0, 1}, {1, 1, 2, 0, 2}, {1, 2, 2, 1, 1}, {1, 7, 2, 3, 2}, {3, 1, 4, 0, 2},
	}
	for _, testCase := range cases {
		round, position, slot := nextSlot(testCase.round, testCase.position)
		if round != testCase.wantRound || position != testCase.wantPosition || slot != testCase.wantSlot {
			t.Errorf("nextSlot(%d, %d) = (%d, %d, %d)", testCase.round, testCase.position, round, position, slot)
		}
	}
}

// TestCanEndInDraw checks that only group and Swiss matches may end in a draw.
func TestCanEndInDraw(t *testing.T) {
	for _, stage := range []string{StageBracket, StageWinners, StageLosers, StageGrandFinal, StagePlayoff} {
		if CanEndInDraw(stage, true) {
			t.Errorf("%s must not end in a draw", stage)
		}
	}
	for _, stage := range []string{StageGroup, StageSwiss} {
		if !CanEndInDraw(stage, true) || CanEndInDraw(stage, false) {
			t.Errorf("%s: draw only with template permission", stage)
		}
	}
}
