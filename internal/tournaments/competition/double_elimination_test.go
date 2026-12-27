// Tests for double elimination: the generator BuildDoubleEliminationPlan and
// the engine in the winners' and losers' bracket – dead slots and automatic
// byes, bracket reset in the grand final, corrections, disqualification and
// swapping. Helpers such as expectMatch are in bracket_engine_test.go,
// NewStateFromPlan in bracket_engine.go.

package competition

import (
	"slices"
	"testing"
)

// ---------- Helpers ----------

// buildDoubleEliminationState builds the state like Store.Start: teams
// 1…teamCount without shuffling via BuildDoubleEliminationPlan, IDs = index + 1,
// then the automatic byes are resolved and all marks are cleared.
//
// 8 teams: winners' bracket 1–4 (1:2, 3:4, 5:6, 7:8), 5–6, final 7;
// losers' bracket round 1 = 8–9, round 2 = 10–11, round 3 = 12, final 13;
// grand final 14, rematch 15.
// 5 teams: winners' bracket 1 = 1:2, 2–4 byes (3, 4, 5); losers' bracket as
// with 8 teams, match 9 is a bye without teams (both feeders are byes).
// 3 teams: winners' bracket 1 = 1:2, 2 = bye 3, final 3; losers' bracket 4
// (loser of 1 against a dead slot), final 5; grand final 6, rematch 7.
func buildDoubleEliminationState(t *testing.T, teamCount int) *State {
	t.Helper()
	teamIDs := make([]int64, teamCount)
	for i := range teamIDs {
		teamIDs[i] = int64(i + 1)
	}
	state := NewStateFromPlan(BuildDoubleEliminationPlan(teamIDs, nil))
	state.ResolveAutomaticByes()
	markAllUnchanged(state)
	return state
}

// teamOneWins always lets team 1 win (2:1).
func teamOneWins(*Match) (int, int) { return 2, 1 }

// loserBracketTeamWinsGrandFinal lets team 2 (from the losers' bracket) win in the
// grand final – this forces the rematch – otherwise team 1.
func loserBracketTeamWinsGrandFinal(match *Match) (int, int) {
	if match.Stage == StageGrandFinal && match.Round == 1 {
		return 0, 1
	}
	return 2, 1
}

// playToEnd enters results (scoreOf determines the points) as long as there is
// an open match with two teams left – always the earliest by time slot, as the
// orga would do. Fixed upper limit, so that a bug in the engine does not let the
// test run forever.
func playToEnd(t *testing.T, state *State, scoreOf func(*Match) (int, int)) {
	t.Helper()
	for range 200 {
		var next *Match
		for _, match := range state.matches {
			if match.Status == MatchPending && match.Team1ID != nil && match.Team2ID != nil {
				next = match
				break
			}
		}
		if next == nil {
			return
		}
		score1, score2 := scoreOf(next)
		playMatch(t, state, next.ID, score1, score2)
	}
	t.Fatal("tournament does not end")
}

// expectFinished checks the end: champion as expected and no match hangs –
// every one is decided (confirmed, walkover, bye or skipped).
func expectFinished(t *testing.T, state *State, wantChampionID int64) {
	t.Helper()
	if got := teamIDValue(state.ChampionID()); got != wantChampionID {
		t.Errorf("champion %d, want %d", got, wantChampionID)
	}
	for _, match := range state.matches {
		if !match.IsDecided() {
			t.Errorf("match %d (%s round %d) stuck: status %s, teams %d:%d", match.ID, match.Stage, match.Round,
				match.Status, teamIDValue(match.Team1ID), teamIDValue(match.Team2ID))
		}
	}
}

// ---------- Generator ----------

// TestBuildDoubleEliminationPlan checks the number of matches per stage, the
// references (every match except the rematch sends its winner on, every
// slot has at most one feeder) and the time slots (a feeder always lies in an
// earlier time slot than its target).
func TestBuildDoubleEliminationPlan(t *testing.T) {
	cases := []struct {
		teamCount                                         int
		wantWinners, wantLosers, wantGrandFinal, wantSlot int // wantSlot = time slot of the rematch
	}{
		{teamCount: 2, wantWinners: 1, wantLosers: 0, wantGrandFinal: 2, wantSlot: 3},
		{teamCount: 3, wantWinners: 3, wantLosers: 2, wantGrandFinal: 2, wantSlot: 5},
		{teamCount: 5, wantWinners: 7, wantLosers: 6, wantGrandFinal: 2, wantSlot: 7},
		{teamCount: 8, wantWinners: 7, wantLosers: 6, wantGrandFinal: 2, wantSlot: 7},
		{teamCount: 16, wantWinners: 15, wantLosers: 14, wantGrandFinal: 2, wantSlot: 9},
	}
	for _, testCase := range cases {
		teamIDs := make([]int64, testCase.teamCount)
		for i := range teamIDs {
			teamIDs[i] = int64(i + 1)
		}
		plannedMatches := BuildDoubleEliminationPlan(teamIDs, nil)

		// Number of matches per stage
		matchCountOfStage := map[string]int{}
		for _, match := range plannedMatches {
			matchCountOfStage[match.Stage]++
		}
		if matchCountOfStage[StageWinners] != testCase.wantWinners || matchCountOfStage[StageLosers] != testCase.wantLosers ||
			matchCountOfStage[StageGrandFinal] != testCase.wantGrandFinal || len(matchCountOfStage) != 3-boolToInt(testCase.wantLosers == 0) {
			t.Errorf("%d teams: matches per stage %v", testCase.teamCount, matchCountOfStage)
		}

		// References and time slots
		usedSlots := map[PlannedSlotRef]bool{}
		for i, match := range plannedMatches {
			isRematch := match.Stage == StageGrandFinal && match.Round == 2
			if isRematch {
				if match.WinnerNext != nil || match.LoserNext != nil || match.TimeSlot != testCase.wantSlot {
					t.Errorf("%d teams: rematch with reference or time slot %d", testCase.teamCount, match.TimeSlot)
				}
				continue
			}
			if match.WinnerNext == nil {
				t.Errorf("%d teams: match %d (%s round %d) without winner reference", testCase.teamCount, i, match.Stage, match.Round)
			}
			for _, reference := range []*PlannedSlotRef{match.WinnerNext, match.LoserNext} {
				if reference == nil {
					continue
				}
				if usedSlots[*reference] {
					t.Errorf("%d teams: seat %v has two feeders", testCase.teamCount, *reference)
				}
				usedSlots[*reference] = true
				if target := plannedMatches[reference.MatchIndex]; target.TimeSlot <= match.TimeSlot {
					t.Errorf("%d teams: match %d (time slot %d) refers to match %d (time slot %d)",
						testCase.teamCount, i, match.TimeSlot, reference.MatchIndex, target.TimeSlot)
				}
			}
		}
	}
}

// boolToInt returns 1 for true, otherwise 0.
func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

// ---------- Engine ----------

// TestDoubleEliminationRuns plays whole tournaments through and checks the champion
// and that no match gets stuck – also with dead slots in the losers' bracket.
func TestDoubleEliminationRuns(t *testing.T) {
	cases := []struct {
		name           string
		teamCount      int
		scoreOf        func(*Match) (int, int)
		wantChampionID int64
		wantRematch    string // status of the rematch at the end
	}{
		{"8 Teams ohne Reset", 8, teamOneWins, 1, MatchSkipped},
		// Losers' bracket: 2:4 → 2, 6:8 → 6; 2:7 → 2, 6:3 → 6; 2:6 → 2; 2:5 → 2;
		// grand final 1:2 → 2, rematch 2:1 → 2
		{"8 Teams mit Reset", 8, loserBracketTeamWinsGrandFinal, 2, MatchConfirmed},
		{"5 Teams ohne Reset", 5, teamOneWins, 1, MatchSkipped},
		{"5 Teams mit Reset", 5, loserBracketTeamWinsGrandFinal, 2, MatchConfirmed},
		{"3 Teams ohne Reset", 3, teamOneWins, 1, MatchSkipped},
		// 3 teams: 1:2 → 1, 1:3 → 1; losers' bracket 2 (bye), 2:3 → 2; grand final 1:2 → 2, rematch 2:1
		{"3 Teams mit Reset", 3, loserBracketTeamWinsGrandFinal, 2, MatchConfirmed},
		{"2 Teams ohne Reset", 2, teamOneWins, 1, MatchSkipped},
		{"2 Teams mit Reset", 2, loserBracketTeamWinsGrandFinal, 2, MatchConfirmed},
		{"16 Teams mit Reset", 16, loserBracketTeamWinsGrandFinal, 2, MatchConfirmed},
		{"13 Teams ohne Reset", 13, teamOneWins, 1, MatchSkipped},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			state := buildDoubleEliminationState(t, testCase.teamCount)
			if state.ChampionID() != nil {
				t.Fatal("champion before the first match")
			}
			playToEnd(t, state, testCase.scoreOf)
			expectFinished(t, state, testCase.wantChampionID)
			rematch := state.matches[len(state.matches)-1]
			if rematch.Stage != StageGrandFinal || rematch.Round != 2 || rematch.Status != testCase.wantRematch {
				t.Errorf("rematch: %s round %d, status %s – want %s", rematch.Stage, rematch.Round, rematch.Status, testCase.wantRematch)
			}
		})
	}
}

// TestDoubleEliminationEngine checks single operations table-driven
// (setup as in TestBracketEngine: prepare, operate, check).
func TestDoubleEliminationEngine(t *testing.T) {
	cases := []struct {
		name      string
		teamCount int
		prepare   func(t *testing.T, state *State)
		operate   func(state *State) error
		wantErr   error
		check     func(t *testing.T, state *State)
	}{
		// ---------- Dead slots and automatic byes ----------
		{
			name: "5 Teams: Freilose nach dem Start", teamCount: 5,
			operate: func(state *State) error { return nil },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 8, 0, 0, 0, MatchPending) // waits for the loser of 1:2
				expectMatch(t, state, 9, 0, 0, 0, MatchBye)     // both feeders are byes
				expectMatch(t, state, 11, 0, 0, 0, MatchPending)
			},
		},
		{
			name: "5 Teams: Verlierer trifft auf toten Platz → automatisches Freilos", teamCount: 5,
			operate: func(state *State) error { return state.SetResult(state.MatchByID(1), 2, 1) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 8, 2, 0, 2, MatchBye)
				expectMatch(t, state, 10, 2, 0, 0, MatchPending)
				expectIDs(t, "zurückgesetzt", matchIDs(state.resetMatches), []int64{})
			},
		},
		{
			name: "5 Teams: Korrektur tauscht den Sieger des automatischen Freiloses ohne Rückfrage", teamCount: 5,
			prepare: func(t *testing.T, state *State) { playMatch(t, state, 1, 2, 1); markAllUnchanged(state) },
			operate: func(state *State) error { return state.SetResult(state.MatchByID(1), 1, 2) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 5, 2, 3, 0, MatchPending)
				expectMatch(t, state, 8, 1, 0, 1, MatchBye)
				expectMatch(t, state, 10, 1, 0, 0, MatchPending)
				expectIDs(t, "zurückgesetzt", matchIDs(state.resetMatches), []int64{})
			},
		},
		{
			name: "5 Teams: Zurücksetzen macht das automatische Freilos wieder offen", teamCount: 5,
			prepare: func(t *testing.T, state *State) { playMatch(t, state, 1, 2, 1); markAllUnchanged(state) },
			operate: func(state *State) error { return state.ResetResult(state.MatchByID(1)) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 8, 0, 0, 0, MatchPending)
				expectMatch(t, state, 10, 0, 0, 0, MatchPending)
			},
		},
		{
			name: "Automatisches Freilos lässt sich nicht zurücksetzen", teamCount: 5,
			prepare: func(t *testing.T, state *State) { playMatch(t, state, 1, 2, 1) },
			operate: func(state *State) error { return state.ResetResult(state.MatchByID(8)) },
			wantErr: ErrMatchClosed,
		},
		{
			name: "3 Teams: Verliererbaum Runde 1 wird Freilos, Finale Verliererbaum wartet", teamCount: 3,
			operate: func(state *State) error { return state.SetResult(state.MatchByID(1), 2, 1) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 3, 1, 3, 0, MatchPending)
				expectMatch(t, state, 4, 2, 0, 2, MatchBye)
				expectMatch(t, state, 5, 2, 0, 0, MatchPending)
			},
		},

		// ---------- Corrections ----------
		{
			name: "Korrektur im Gewinnerbaum tauscht den Verlierer im Verliererbaum und setzt Folgespiele zurück", teamCount: 8,
			prepare: func(t *testing.T, state *State) { playToEnd(t, state, teamOneWins); markAllUnchanged(state) },
			operate: func(state *State) error { return state.SetResult(state.MatchByID(1), 1, 2) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 1, 1, 2, 2, MatchConfirmed)
				expectMatch(t, state, 5, 2, 3, 0, MatchPending)  // winners' bracket round 2
				expectMatch(t, state, 8, 1, 4, 0, MatchPending)  // losers' bracket round 1: 1 instead of 2
				expectMatch(t, state, 10, 0, 7, 0, MatchPending) // losers' bracket round 2: winner open
				if state.MatchByID(8).Score1 != nil {
					t.Error("losers bracket round 1 keeps points")
				}
				resetIDs := matchIDs(state.resetMatches)
				for _, wantID := range []int64{5, 7, 8, 10, 12, 13, 14} {
					if !slices.Contains(resetIDs, wantID) {
						t.Errorf("match %d missing in resetMatches %v", wantID, resetIDs)
					}
				}
				if state.ChampionID() != nil {
					t.Error("champion after the correction")
				}
				// Rematch: no longer skipped, but open without teams
				expectMatch(t, state, 15, 0, 0, 0, MatchPending)
			},
		},
		{
			name: "Großes Finale gegen Platz 1 korrigiert → Rückspiel wird nötig", teamCount: 8,
			prepare: func(t *testing.T, state *State) { playToEnd(t, state, teamOneWins); markAllUnchanged(state) },
			operate: func(state *State) error { return state.SetResult(state.MatchByID(14), 0, 1) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 14, 1, 2, 2, MatchConfirmed)
				expectMatch(t, state, 15, 2, 1, 0, MatchPending)
				if state.ChampionID() != nil {
					t.Error("champion although the rematch is open")
				}
				expectIDs(t, "zurückgesetzt", matchIDs(state.resetMatches), []int64{})
			},
		},
		{
			name: "Großes Finale für Platz 1 korrigiert → gespieltes Rückspiel zurückgesetzt und entfallen", teamCount: 8,
			prepare: func(t *testing.T, state *State) {
				playToEnd(t, state, loserBracketTeamWinsGrandFinal)
				markAllUnchanged(state)
			},
			operate: func(state *State) error { return state.SetResult(state.MatchByID(14), 3, 0) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 14, 1, 2, 1, MatchConfirmed)
				expectMatch(t, state, 15, 0, 0, 0, MatchSkipped)
				expectIDs(t, "zurückgesetzt", matchIDs(state.resetMatches), []int64{15})
				expectFinished(t, state, 1)
			},
		},
		{
			name: "Großes Finale zurückgesetzt → Rückspiel offen", teamCount: 8,
			prepare: func(t *testing.T, state *State) { playToEnd(t, state, teamOneWins); markAllUnchanged(state) },
			operate: func(state *State) error { return state.ResetResult(state.MatchByID(14)) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 15, 0, 0, 0, MatchPending)
				expectIDs(t, "geändert", matchIDs(state.ChangedMatches()), []int64{14, 15})
			},
		},
		{
			name: "Entfallenes Rückspiel lässt sich nicht zurücksetzen", teamCount: 8,
			prepare: func(t *testing.T, state *State) { playToEnd(t, state, teamOneWins) },
			operate: func(state *State) error { return state.ResetResult(state.MatchByID(15)) },
			wantErr: ErrMatchClosed,
		},

		// ---------- Disqualification ----------
		{
			name: "Disqualifikation im Verliererbaum → Gegner kampflos weiter", teamCount: 8,
			prepare: func(t *testing.T, state *State) {
				for matchID := int64(1); matchID <= 4; matchID++ {
					playMatch(t, state, matchID, 2, 1)
				}
				markAllUnchanged(state)
			},
			operate: func(state *State) error { return state.Disqualify(4) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 8, 2, 4, 2, MatchWalkover)
				expectMatch(t, state, 10, 2, 0, 0, MatchPending)
			},
		},
		{
			name: "Disqualifikation im Gewinnerbaum → Verlierer im Verliererbaum verliert erneut kampflos", teamCount: 8,
			operate: func(state *State) error {
				if err := state.Disqualify(2); err != nil {
					return err
				}
				return state.SetResult(state.MatchByID(2), 2, 1)
			},
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 1, 1, 2, 1, MatchWalkover)
				expectMatch(t, state, 8, 2, 4, 4, MatchWalkover)
				expectMatch(t, state, 10, 4, 0, 0, MatchPending)
			},
		},
		{
			name: "Disqualifikation des Siegers des großen Finales → Gegner wird Champion", teamCount: 8,
			prepare: func(t *testing.T, state *State) { playToEnd(t, state, teamOneWins); markAllUnchanged(state) },
			operate: func(state *State) error { return state.Disqualify(1) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 14, 1, 2, 2, MatchWalkover)
				expectMatch(t, state, 15, 2, 1, 2, MatchWalkover)
				expectFinished(t, state, 2)
			},
		},

		// ---------- Swapping ----------
		{
			name: "Tausch in Gewinnerrunde 1", teamCount: 8,
			operate: func(state *State) error { return state.SwapTeams(1, 3) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 1, 3, 2, 0, MatchPending)
				expectMatch(t, state, 2, 1, 4, 0, MatchPending)
			},
		},
		{
			name: "Tausch mit Freilos in Gewinnerrunde 1: neuer Freilos-Sieger rückt vor", teamCount: 5,
			operate: func(state *State) error { return state.SwapTeams(1, 3) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 1, 3, 2, 0, MatchPending)
				expectMatch(t, state, 2, 1, 0, 1, MatchBye)
				expectMatch(t, state, 5, 0, 1, 0, MatchPending)
				expectMatch(t, state, 9, 0, 0, 0, MatchBye)
			},
		},
		{
			name: "Kein Tausch im Verliererbaum", teamCount: 8,
			prepare: func(t *testing.T, state *State) {
				for matchID := int64(1); matchID <= 4; matchID++ {
					playMatch(t, state, matchID, 2, 1)
				}
			},
			operate: func(state *State) error { return state.SwapTeams(2, 6) },
			wantErr: ErrSwapNotAllowed,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			state := buildDoubleEliminationState(t, testCase.teamCount)
			if testCase.prepare != nil {
				testCase.prepare(t, state)
			}
			err := testCase.operate(state)
			if testCase.wantErr != nil {
				if err != testCase.wantErr {
					t.Fatalf("error %v, want %v", err, testCase.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			testCase.check(t, state)
		})
	}
}

// ---------- Placements ----------

// TestDoubleEliminationPlacements checks the placements with 4 teams: rank 2
// is the opponent in the deciding match (grand final without reset, rematch
// with reset), rank 3 the loser of the losers' bracket final. Before the end there
// is no placement.
func TestDoubleEliminationPlacements(t *testing.T) {
	t.Run("without rematch", func(t *testing.T) {
		state := buildDoubleEliminationState(t, 4)
		if state.Placements() != nil {
			t.Fatal("placements before the end")
		}
		// 1 beats 2, 3 beats 4, 1 beats 3; losers' bracket: 2 beats 4, 2 beats 3
		playToEnd(t, state, teamOneWins)
		expectPlacements(t, state, []Placement{{1, 1}, {2, 2}, {3, 3}})
	})

	t.Run("with rematch", func(t *testing.T) {
		state := buildDoubleEliminationState(t, 4)
		playToEnd(t, state, loserBracketTeamWinsGrandFinal)
		expectPlacements(t, state, []Placement{{1, 2}, {2, 1}, {3, 3}})
	})
}
