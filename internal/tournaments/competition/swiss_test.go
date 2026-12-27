// Tests for the Swiss system: number of rounds, pairings across several rounds
// (no repetition, bye at most once per team, disqualified teams
// excluded, fallback with repetition), Buchholz in interplay and the
// engine (rounds decided, reset of an earlier round, swap in the running round, disqualification).
// Helpers such as teamIDsUpTo and confirmedMatch are in standings_test.go,
// NewStateFromPlan in bracket_engine.go.

package competition

import (
	"slices"
	"testing"
)

// ---------- Helpers ----------

// swissSimulation plays Swiss rounds in memory: round 1 via
// PairSwissFirstRound (teams in ID order, i.e. without shuffling), every further one via
// PairSwissRound with the standings from ComputeStandings. Result of
// each match: the team with the smaller ID wins 2:1 – fixed, so that
// a standings table with differences results.
type swissSimulation struct {
	teamIDs      []int64
	seeds        map[int64]int
	disqualified map[int64]bool
	matches      []StandingsMatch
	rounds       [][][2]int64 // pairings per round
	byes         []*int64     // bye per round (nil = none)
}

// newSwissSimulation creates teamCount teams (IDs and seeds 1…n).
func newSwissSimulation(teamCount int) *swissSimulation {
	simulation := &swissSimulation{teamIDs: teamIDsUpTo(teamCount), seeds: map[int64]int{}, disqualified: map[int64]bool{}}
	for _, teamID := range simulation.teamIDs {
		simulation.seeds[teamID] = int(teamID)
	}
	return simulation
}

// playRound draws the next round and enters the results.
func (simulation *swissSimulation) playRound() {
	var pairs [][2]int64
	var byeTeamID *int64
	if len(simulation.rounds) == 0 {
		pairs, byeTeamID = PairSwissFirstRound(simulation.teamIDs)
	} else {
		standings := ComputeStandings(simulation.matches, simulation.teamIDs, simulation.seeds, simulation.disqualified, StandingsSwiss)
		previousOpponents, hadBye := SwissHistory(simulation.matches)
		pairs, byeTeamID = PairSwissRound(standings, previousOpponents, hadBye)
	}
	for _, pair := range pairs {
		if pair[0] < pair[1] {
			simulation.matches = append(simulation.matches, confirmedMatch(pair[0], pair[1], 2, 1))
		} else {
			simulation.matches = append(simulation.matches, confirmedMatch(pair[0], pair[1], 1, 2))
		}
	}
	if byeTeamID != nil {
		byeID := *byeTeamID
		simulation.matches = append(simulation.matches, StandingsMatch{Team1ID: &byeID, WinnerTeamID: &byeID, Status: MatchBye})
	}
	simulation.rounds = append(simulation.rounds, pairs)
	simulation.byes = append(simulation.byes, byeTeamID)
}

// repeatedPairingCount counts the pairings that already occurred in an earlier round.
func (simulation *swissSimulation) repeatedPairingCount() int {
	seen := map[[2]int64]bool{}
	repeats := 0
	for _, pairs := range simulation.rounds {
		for _, pair := range pairs {
			key := [2]int64{min(pair[0], pair[1]), max(pair[0], pair[1])}
			if seen[key] {
				repeats++
			}
			seen[key] = true
		}
	}
	return repeats
}

// expectEveryTeamOnce checks that in every round each non-disqualified
// team appears exactly once (paired or bye), and no disqualified team does.
func (simulation *swissSimulation) expectEveryTeamOnce(t *testing.T) {
	t.Helper()
	for roundIndex, pairs := range simulation.rounds {
		count := map[int64]int{}
		for _, pair := range pairs {
			count[pair[0]]++
			count[pair[1]]++
		}
		if bye := simulation.byes[roundIndex]; bye != nil {
			count[*bye]++
		}
		for _, teamID := range simulation.teamIDs {
			want := 1
			if simulation.disqualified[teamID] {
				want = 0
			}
			if count[teamID] != want {
				t.Errorf("round %d: team %d appears %d times, want %d", roundIndex+1, teamID, count[teamID], want)
			}
		}
	}
}

// ---------- Number of rounds ----------

// TestSwissRoundCount checks automatic ⌈log₂ n⌉, the upper limit n − 1 and the lower limit 1.
func TestSwissRoundCount(t *testing.T) {
	tests := []struct{ teamCount, configured, want int }{
		{4, 0, 2}, {5, 0, 3}, {6, 0, 3}, {8, 0, 3}, {9, 0, 4}, {16, 0, 4}, {17, 0, 5}, {256, 0, 8},
		{4, 5, 3},  // at most n − 1
		{6, 3, 3},  // fixed from the template
		{10, 7, 7}, // fixed, below the limit
		{2, 0, 1},  // at least 1
		{1, 0, 1},
	}
	for _, test := range tests {
		if got := SwissRoundCount(test.teamCount, test.configured); got != test.want {
			t.Errorf("SwissRoundCount(%d, %d) = %d, want %d", test.teamCount, test.configured, got, test.want)
		}
	}
}

// ---------- Pairings ----------

// TestPairSwissFirstRound checks: paired in order, bye to the last team.
func TestPairSwissFirstRound(t *testing.T) {
	pairs, byeTeamID := PairSwissFirstRound([]int64{5, 3, 1, 4, 2})
	if !slices.Equal(pairs, [][2]int64{{5, 3}, {1, 4}}) || byeTeamID == nil || *byeTeamID != 2 {
		t.Errorf("first round %v, bye %v", pairs, byeTeamID)
	}
	pairs, byeTeamID = PairSwissFirstRound([]int64{1, 2, 3, 4})
	if len(pairs) != 2 || byeTeamID != nil {
		t.Errorf("even number: %v, bye %v", pairs, byeTeamID)
	}
}

// TestPairSwissRoundNoRepeats plays with 6 and 8 teams for 3 rounds each (for 8
// also 5) and checks: no pairing repeats, every team plays every round.
func TestPairSwissRoundNoRepeats(t *testing.T) {
	for _, test := range []struct{ teamCount, roundCount int }{{6, 3}, {8, 3}, {8, 5}, {6, 5}} {
		simulation := newSwissSimulation(test.teamCount)
		for range test.roundCount {
			simulation.playRound()
		}
		if repeats := simulation.repeatedPairingCount(); repeats != 0 {
			t.Errorf("%d teams, %d rounds: %d repeats, rounds %v", test.teamCount, test.roundCount, repeats, simulation.rounds)
		}
		simulation.expectEveryTeamOnce(t)
	}
}

// TestPairSwissRoundByTable checks the pairing by the standings: after round 1
// (1–2, 3–4, 5–6, winners 1, 3, 5) the winners play each other – 1 against
// 3, not 1 against 2 (already played).
func TestPairSwissRoundByTable(t *testing.T) {
	simulation := newSwissSimulation(6)
	simulation.playRound()
	simulation.playRound()
	if got := simulation.rounds[1][0]; got != [2]int64{1, 3} {
		t.Errorf("top match round 2: %v, want [1 3]", got)
	}
}

// TestPairSwissRoundByes checks with 5 teams over 3 rounds (and 4): a bye in
// every round, never twice to the same team, no repetition.
func TestPairSwissRoundByes(t *testing.T) {
	simulation := newSwissSimulation(5)
	for range 4 {
		simulation.playRound()
	}
	hadBye := map[int64]bool{}
	for roundIndex, bye := range simulation.byes {
		if bye == nil {
			t.Fatalf("round %d without bye", roundIndex+1)
		}
		if hadBye[*bye] {
			t.Errorf("round %d: team %d already had a bye", roundIndex+1, *bye)
		}
		hadBye[*bye] = true
	}
	if repeats := simulation.repeatedPairingCount(); repeats != 0 {
		t.Errorf("%d repeats: %v", repeats, simulation.rounds)
	}
	simulation.expectEveryTeamOnce(t)
}

// TestPairSwissRoundByeToWeakest checks: the bye goes to the worst
// team without a previous bye – if the last one already had one, the second-to-last.
func TestPairSwissRoundByeToWeakest(t *testing.T) {
	standings := []StandingRow{{TeamID: 1}, {TeamID: 2}, {TeamID: 3}, {TeamID: 4}, {TeamID: 5}}
	_, byeTeamID := PairSwissRound(standings, nil, nil)
	if byeTeamID == nil || *byeTeamID != 5 {
		t.Errorf("bye at %v, want 5", byeTeamID)
	}
	_, byeTeamID = PairSwissRound(standings, nil, map[int64]bool{5: true})
	if byeTeamID == nil || *byeTeamID != 4 {
		t.Errorf("bye at %v, want 4", byeTeamID)
	}
}

// TestPairSwissRoundDisqualified checks: disqualified teams are not paired
// and get no bye – from 5 teams with one disqualified, two pairs
// without a bye remain.
func TestPairSwissRoundDisqualified(t *testing.T) {
	simulation := newSwissSimulation(5)
	simulation.playRound()
	simulation.disqualified[2] = true
	simulation.playRound()
	simulation.playRound()
	for roundIndex := 1; roundIndex < 3; roundIndex++ {
		if len(simulation.rounds[roundIndex]) != 2 || simulation.byes[roundIndex] != nil {
			t.Errorf("round %d: %v, bye %v", roundIndex+1, simulation.rounds[roundIndex], simulation.byes[roundIndex])
		}
	}
	simulation.rounds, simulation.byes = simulation.rounds[1:], simulation.byes[1:]
	simulation.expectEveryTeamOnce(t)
}

// TestPairSwissRoundFallback checks 4 teams in 4 rounds: after 3 rounds everyone has
// played everyone, round 4 necessarily repeats – still a
// complete pairing, and exactly 2 repetitions (the whole round).
func TestPairSwissRoundFallback(t *testing.T) {
	simulation := newSwissSimulation(4)
	for range 3 {
		simulation.playRound()
	}
	if repeats := simulation.repeatedPairingCount(); repeats != 0 {
		t.Fatalf("rounds 1–3 with repeat: %v", simulation.rounds)
	}
	simulation.playRound()
	if repeats := simulation.repeatedPairingCount(); repeats != 2 {
		t.Errorf("round 4: %d repeats, want 2", repeats)
	}
	simulation.expectEveryTeamOnce(t)
}

// TestPairSwissRoundBacktracking checks a situation in which "the best free
// opponent from the top" leads into a dead end: 2–4 and 3–4 were already played.
// A greedy approach would give 1–2 and then only 3–4 (repetition); 1–3 also
// leaves 2–4 over – only 1–4 and 2–3 works without repetition.
func TestPairSwissRoundBacktracking(t *testing.T) {
	standings := []StandingRow{{TeamID: 1}, {TeamID: 2}, {TeamID: 3}, {TeamID: 4}}
	previousOpponents := map[int64]map[int64]bool{
		2: {4: true}, 4: {2: true, 3: true}, 3: {4: true},
	}
	pairs, byeTeamID := PairSwissRound(standings, previousOpponents, nil)
	if byeTeamID != nil || !slices.Equal(pairs, [][2]int64{{1, 4}, {2, 3}}) {
		t.Errorf("pairing %v, want [[1 4] [2 3]]", pairs)
	}
}

// TestPairSwissRoundStepBudget checks the odd case in which the step budget is used
// up with the first bye candidate: 25 teams, the bye candidate from the bottom is
// team 25; without it, teams 1–13 and 14–24 have each played everyone of the other
// group, so the two odd groups cannot be paired without repetition – the
// backtracking needs more than maxSwissPairingSteps to find that out. The budget
// is shared, so the next candidates are not tried any more (with team 24 as bye a
// pairing without repetition would exist): the fallback pairs with the first
// candidate and accepts a repetition.
func TestPairSwissRoundStepBudget(t *testing.T) {
	var standings []StandingRow
	for _, teamID := range teamIDsUpTo(25) {
		standings = append(standings, StandingRow{TeamID: teamID})
	}
	previousOpponents := map[int64]map[int64]bool{}
	markPlayed := func(first, second int64) {
		for _, pair := range [][2]int64{{first, second}, {second, first}} {
			if previousOpponents[pair[0]] == nil {
				previousOpponents[pair[0]] = map[int64]bool{}
			}
			previousOpponents[pair[0]][pair[1]] = true
		}
	}
	for first := int64(1); first <= 13; first++ {
		for second := int64(14); second <= 24; second++ {
			markPlayed(first, second)
		}
	}

	pairs, byeTeamID := PairSwissRound(standings, previousOpponents, nil)
	if byeTeamID == nil || *byeTeamID != 25 {
		t.Fatalf("bye %v, want the first candidate 25", byeTeamID)
	}
	if len(pairs) != 12 {
		t.Fatalf("%d pairs, want 12", len(pairs))
	}
	repeats := 0
	for _, pair := range pairs {
		if previousOpponents[pair[0]][pair[1]] {
			repeats++
		}
	}
	if repeats == 0 {
		t.Errorf("pairing %v without repetition – the budget was expected to run out", pairs)
	}
}

// ---------- Standings ----------

// TestSwissBuchholzTieBreak checks Buchholz in interplay with the pairing:
// two teams with equal points – the one with the stronger opponents ranks higher,
// even if its difference is worse.
func TestSwissBuchholzTieBreak(t *testing.T) {
	// Round 1: 1–2 (1 wins), 3–4 (3 wins). Round 2: 1–3 (3 wins 9:0), 2–4 (2 wins 1:0).
	matches := []StandingsMatch{confirmedMatch(1, 2, 1, 0), confirmedMatch(3, 4, 1, 0),
		confirmedMatch(1, 3, 0, 9), confirmedMatch(2, 4, 1, 0)}
	standings := ComputeStandings(matches, teamIDsUpTo(4), map[int64]int{1: 1, 2: 2, 3: 3, 4: 4}, nil, StandingsSwiss)
	// 3: 6 pts; 1: 3 pts (opponents 2 and 3 → Buchholz 3 + 6 = 9, difference −8);
	// 2: 3 pts (opponents 1 and 4 → Buchholz 3 + 0 = 3, difference 0); 4: 0 pts
	if got := standingsOrder(standings); !slices.Equal(got, []int64{3, 1, 2, 4}) {
		t.Errorf("table %v, want [3 1 2 4]", got)
	}
	if standings[1].Buchholz != 9 || standings[2].Buchholz != 3 {
		t.Errorf("Buchholz %d and %d, want 9 and 3", standings[1].Buchholz, standings[2].Buchholz)
	}
	previousOpponents, _ := SwissHistory(matches)
	pairs, _ := PairSwissRound(standings, previousOpponents, nil)
	// 3 has played 1 and 4 → 3–2; then 1–4
	if !slices.Equal(pairs, [][2]int64{{3, 2}, {1, 4}}) {
		t.Errorf("round 3: %v, want [[3 2] [1 4]]", pairs)
	}
}

// ---------- Engine ----------

// buildSwissState builds the first Swiss round with 5 teams (1–2, 3–4,
// bye 5) like Store.Start, without shuffling.
func buildSwissState() *State {
	pairs, byeTeamID := PairSwissFirstRound(teamIDsUpTo(5))
	return NewStateFromPlan(BuildSwissRoundPlan(pairs, byeTeamID, 1))
}

// TestBuildSwissRoundPlan checks the plan: pairings, then the bye with the winner.
func TestBuildSwissRoundPlan(t *testing.T) {
	plan := BuildSwissRoundPlan([][2]int64{{1, 2}, {3, 4}}, pointer(int64(5)), 2)
	if len(plan) != 3 {
		t.Fatalf("%d matches, want 3", len(plan))
	}
	bye := plan[2]
	if bye.Stage != StageSwiss || bye.Round != 2 || bye.TimeSlot != 2 || bye.Position != 2 || bye.Status != MatchBye ||
		teamIDValue(bye.Team1ID) != 5 || bye.Team2ID != nil || teamIDValue(bye.WinnerTeamID) != 5 {
		t.Errorf("bye %+v", bye)
	}
	for _, match := range plan {
		if match.WinnerNext != nil || match.LoserNext != nil {
			t.Errorf("Swiss match with reference: %+v", match)
		}
	}
}

// TestSwissEngineRounds checks CurrentSwissRound, AreSwissMatchesDecided and
// IsSwissStageComplete: a bye counts as decided, a reported match does not.
func TestSwissEngineRounds(t *testing.T) {
	state := buildSwissState()
	if state.CurrentSwissRound() != 1 || state.AreSwissMatchesDecided() || state.IsSwissStageComplete(1) {
		t.Fatal("round 1 expected to be open")
	}
	playMatch(t, state, 1, 2, 0)
	reportMatch(state, 2)
	if state.AreSwissMatchesDecided() {
		t.Error("reported match counts as decided")
	}
	playMatch(t, state, 2, 1, 2)
	if !state.AreSwissMatchesDecided() || !state.IsSwissStageComplete(1) || state.IsSwissStageComplete(2) {
		t.Error("round 1 expected to be decided, final table only with 1 round")
	}
}

// TestSwissEngineResetEarlierRound is the scenario of a reset in an older round:
// 4 teams, 2 rounds, both decided → complete. Resetting a match of round 1
// makes the stage incomplete again, although the current round 2 is still decided –
// so the tournament runs again, and neither the next round nor the knockout stage
// can start.
func TestSwissEngineResetEarlierRound(t *testing.T) {
	pairs, byeTeamID := PairSwissFirstRound(teamIDsUpTo(4))
	roundOne := BuildSwissRoundPlan(pairs, byeTeamID, 1)
	roundTwo := BuildSwissRoundPlan([][2]int64{{1, 3}, {2, 4}}, nil, 2)
	state := NewStateFromPlan(append(roundOne, roundTwo...))
	for matchID := int64(1); matchID <= 4; matchID++ {
		playMatch(t, state, matchID, 2, 1)
	}
	if !state.IsSwissStageComplete(2) {
		t.Fatal("two decided rounds expected to be complete")
	}
	if err := state.ResetResult(state.MatchByID(1)); err != nil {
		t.Fatal(err)
	}
	if state.AreSwissMatchesDecided() || state.IsSwissStageComplete(2) {
		t.Error("open match of round 1 overlooked")
	}
	playMatch(t, state, 1, 0, 2)
	if !state.IsSwissStageComplete(2) {
		t.Error("stage expected to be complete again after the new result")
	}
}

// TestSwissEngineSwap checks the swap in the running round: between two
// open matches yes, with the bye team or within the same match no, after
// a result no.
func TestSwissEngineSwap(t *testing.T) {
	state := buildSwissState()
	if !state.IsSwissSwapPhase() {
		t.Fatal("Swiss swap phase expected")
	}
	if err := state.SwapTeams(1, 5); err != ErrSwapNotAllowed {
		t.Errorf("swap with bye team: %v", err)
	}
	if err := state.SwapTeams(1, 2); err != ErrSwapNotAllowed {
		t.Errorf("swap in the same match: %v", err)
	}
	reportMatch(state, 2)
	if err := state.SwapTeams(2, 3); err != nil {
		t.Fatalf("swap 2 ↔ 3: %v", err)
	}
	expectMatch(t, state, 1, 1, 3, 0, MatchPending)
	expectMatch(t, state, 2, 2, 4, 0, MatchPending) // report discarded
	playMatch(t, state, 1, 2, 0)
	if err := state.SwapTeams(1, 4); err != ErrSwapNotAllowed {
		t.Errorf("swap after result: %v", err)
	}
}

// TestSwissEngineDisqualify checks: the open Swiss match of the
// disqualified team goes to the opponent by walkover.
func TestSwissEngineDisqualify(t *testing.T) {
	state := buildSwissState()
	if err := state.Disqualify(3); err != nil {
		t.Fatalf("disqualify: %v", err)
	}
	expectMatch(t, state, 2, 3, 4, 4, MatchWalkover)
	expectMatch(t, state, 1, 1, 2, 0, MatchPending)
}
