// Tests of the bracket engine (bracket_engine.go): corrections, resetting,
// walkover scoring, disqualification, swapping and copying – without database.

package competition

import (
	"errors"
	"slices"
	"testing"
	"time"
)

// clone returns a deep copy – the pointer fields are copied too, so that
// a preview does not change the original. resetMatches in the copy points
// to the copied matches. The tests use it to check that the engine does not
// share pointers between matches.
func (state *State) clone() *State {
	copied := &State{allowsDraws: state.allowsDraws, disqualified: map[int64]bool{}, changedMatchIDs: map[int64]bool{}}
	copiedByID := map[int64]*Match{}
	for _, match := range state.matches {
		copiedMatch := copyMatch(match)
		copied.matches = append(copied.matches, copiedMatch)
		copiedByID[match.ID] = copiedMatch
	}
	for teamID, isDisqualified := range state.disqualified {
		copied.disqualified[teamID] = isDisqualified
	}
	for matchID, isChanged := range state.changedMatchIDs {
		copied.changedMatchIDs[matchID] = isChanged
	}
	for _, match := range state.resetMatches {
		copied.resetMatches = append(copied.resetMatches, copiedByID[match.ID])
	}
	return copied
}

// ---------- Helpers ----------

// buildTestBracket builds a bracket like Store.Start: teams 1…teamCount without
// shuffling via BuildSingleEliminationPlan (byes with winner team 1, entered at once
// in round 2, references to the follow-up matches). The match IDs are consecutive
// in the order of the plan (round, position) from 1 – so the indices of the
// references become IDs, as Start sets them after the insert.
//
// 8 teams: quarter-finals 1–4 (1:2, 3:4, 5:6, 7:8), semi-finals 5–6, final 7.
// 5 teams: round 1 = 1–4 (1:2, 3 bye, 4 bye, 5 bye), semi-finals
// 5 (open : 3) and 6 (4 : 5), final 7.
func buildTestBracket(t *testing.T, teamCount int) *State {
	t.Helper()
	teamIDs := make([]int64, teamCount)
	for i := range teamIDs {
		teamIDs[i] = int64(i + 1)
	}
	return NewStateFromPlan(BuildSingleEliminationPlan(teamIDs, nil, false))
}

// buildGroupState builds a group with two matches without references (group A,
// round 1): match 1 = 1:2, match 2 = 3:4; allowsDraws as in the template.
func buildGroupState(allowsDraws bool) *State {
	matches := []Match{
		{ID: 1, Stage: StageGroup, GroupNumber: 1, Round: 1, Position: 0, TimeSlot: 1,
			Team1ID: pointer(int64(1)), Team2ID: pointer(int64(2)), Status: MatchPending},
		{ID: 2, Stage: StageGroup, GroupNumber: 1, Round: 1, Position: 1, TimeSlot: 1,
			Team1ID: pointer(int64(3)), Team2ID: pointer(int64(4)), Status: MatchPending},
	}
	return NewState(matches, nil, allowsDraws)
}

// buildLoserForwardingState builds two entry matches (1 = 1:2, 2 = 3:4), whose
// winners go to match 3 and whose losers go to match 4 – like winners' and
// losers' bracket, just small. Match 4 has only loser feeders.
func buildLoserForwardingState() *State {
	matches := []Match{
		{ID: 1, Stage: StageWinners, Round: 1, Position: 0, TimeSlot: 1, Status: MatchPending,
			Team1ID: pointer(int64(1)), Team2ID: pointer(int64(2)),
			WinnerNext: &SlotRef{MatchID: 3, Slot: 1}, LoserNext: &SlotRef{MatchID: 4, Slot: 1}},
		{ID: 2, Stage: StageWinners, Round: 1, Position: 1, TimeSlot: 1, Status: MatchPending,
			Team1ID: pointer(int64(3)), Team2ID: pointer(int64(4)),
			WinnerNext: &SlotRef{MatchID: 3, Slot: 2}, LoserNext: &SlotRef{MatchID: 4, Slot: 2}},
		{ID: 3, Stage: StageWinners, Round: 2, Position: 0, TimeSlot: 2, Status: MatchPending},
		{ID: 4, Stage: StageLosers, Round: 1, Position: 0, TimeSlot: 2, Status: MatchPending},
	}
	return NewState(matches, nil, false)
}

// playMatch enters a result and aborts the test on an error.
func playMatch(t *testing.T, state *State, matchID int64, score1, score2 int) {
	t.Helper()
	if err := state.SetResult(state.MatchByID(matchID), score1, score2); err != nil {
		t.Fatalf("result for match %d: %v", matchID, err)
	}
}

// reportMatch sets a match to "reported" (like ReportScore, without winner).
func reportMatch(state *State, matchID int64) {
	match := state.MatchByID(matchID)
	match.Status = MatchReported
	match.Score1, match.Score2 = pointer(2), pointer(1)
	match.ReportedByUserID = pointer(int64(42))
	match.ReportedAt = pointer(time.Date(2026, 11, 7, 14, 0, 0, 0, time.UTC))
}

// playFullBracketOfEight plays all matches of the 8-team bracket, team 1 always
// wins: quarter-finals 1, 3, 5, 7; semi-finals 1, 5; final 1. Afterwards all
// marks are cleared, so that the test only sees the consequences of its operation.
func playFullBracketOfEight(t *testing.T, state *State) {
	t.Helper()
	for matchID := int64(1); matchID <= 7; matchID++ {
		playMatch(t, state, matchID, 2, 1)
	}
	markAllUnchanged(state)
}

// markAllUnchanged clears the marks of the changed matches and
// resetMatches (state "freshly loaded").
func markAllUnchanged(state *State) {
	state.changedMatchIDs = map[int64]bool{}
	state.resetMatches = nil
}

// matchIDs returns the IDs of the matches (for comparisons).
func matchIDs(matches []*Match) []int64 {
	ids := []int64{}
	for _, match := range matches {
		ids = append(ids, match.ID)
	}
	return ids
}

// teamIDValue returns the team ID or 0 for an empty slot (for messages).
func teamIDValue(teamID *int64) int64 {
	if teamID == nil {
		return 0
	}
	return *teamID
}

// expectMatch checks teams, winner and status of a match (0 = empty).
func expectMatch(t *testing.T, state *State, matchID, team1, team2, winner int64, status string) {
	t.Helper()
	match := state.MatchByID(matchID)
	got := [3]int64{teamIDValue(match.Team1ID), teamIDValue(match.Team2ID), teamIDValue(match.WinnerID)}
	if got != [3]int64{team1, team2, winner} || match.Status != status {
		t.Errorf("match %d: teams %d:%d, winner %d, status %s – want %d:%d, winner %d, status %s",
			matchID, got[0], got[1], got[2], match.Status, team1, team2, winner, status)
	}
}

// expectIDs compares two lists of match IDs.
func expectIDs(t *testing.T, label string, got, want []int64) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: %v, want %v", label, got, want)
	}
}

// ---------- Tests ----------

// TestBracketEngine checks the operations of the engine table-driven: each case
// builds a bracket, prepares it, applies an operation and checks
// errors, matches, ChangedMatches and resetMatches.
func TestBracketEngine(t *testing.T) {
	cases := []struct {
		name      string
		teamCount int           // bracket from buildTestBracket …
		build     func() *State // … or its own state (takes precedence)
		prepare   func(t *testing.T, state *State)
		operate   func(state *State) error
		wantErr   error
		check     func(t *testing.T, state *State)
	}{
		// ---------- Corrections ----------
		{
			name: "Korrektur ohne Siegerwechsel ändert nur das Spiel", teamCount: 8,
			prepare: playFullBracketOfEight,
			operate: func(state *State) error { return state.SetResult(state.MatchByID(1), 5, 3) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 1, 1, 2, 1, MatchConfirmed)
				expectMatch(t, state, 5, 1, 3, 1, MatchConfirmed)
				expectIDs(t, "geändert", matchIDs(state.ChangedMatches()), []int64{1})
				expectIDs(t, "zurückgesetzt", matchIDs(state.resetMatches), []int64{})
			},
		},
		{
			name: "Korrektur mit Siegerwechsel setzt Halbfinale und Finale zurück", teamCount: 8,
			prepare: playFullBracketOfEight,
			operate: func(state *State) error { return state.SetResult(state.MatchByID(1), 1, 2) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 1, 1, 2, 2, MatchConfirmed)
				expectMatch(t, state, 5, 2, 3, 0, MatchPending)
				expectMatch(t, state, 7, 0, 5, 0, MatchPending)
				if state.MatchByID(5).Score1 != nil {
					t.Error("semi-final keeps points")
				}
				expectIDs(t, "geändert", matchIDs(state.ChangedMatches()), []int64{1, 5, 7, 8})
				expectIDs(t, "zurückgesetzt", matchIDs(state.resetMatches), []int64{5, 7})
			},
		},
		{
			name: "Meldung bleibt beim Bestätigen gespeichert", teamCount: 8,
			prepare: func(t *testing.T, state *State) { reportMatch(state, 1) },
			operate: func(state *State) error { return state.SetResult(state.MatchByID(1), 2, 1) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 1, 1, 2, 1, MatchConfirmed)
				expectMatch(t, state, 5, 1, 0, 0, MatchPending)
				if state.MatchByID(1).ReportedByUserID == nil {
					t.Error("report discarded")
				}
			},
		},
		{
			name: "Unentschieden geht nicht", teamCount: 8,
			operate: func(state *State) error { return state.SetResult(state.MatchByID(1), 1, 1) },
			wantErr: ErrMatchClosed,
		},
		{
			name: "Unentschieden im K.-o. auch dann nicht, wenn die Vorlage es erlaubt", teamCount: 8,
			prepare: func(t *testing.T, state *State) { state.allowsDraws = true },
			operate: func(state *State) error { return state.SetResult(state.MatchByID(1), 1, 1) },
			wantErr: ErrMatchClosed,
		},
		{
			name: "Unentschieden in der Gruppe, wenn die Vorlage es erlaubt", build: func() *State { return buildGroupState(true) },
			operate: func(state *State) error { return state.SetResult(state.MatchByID(1), 2, 2) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 1, 1, 2, 0, MatchConfirmed)
				match := state.MatchByID(1)
				if match.Score1 == nil || *match.Score1 != 2 || match.Score2 == nil || *match.Score2 != 2 {
					t.Error("draw points not saved")
				}
				expectIDs(t, "geändert", matchIDs(state.ChangedMatches()), []int64{1})
			},
		},
		{
			name: "Unentschieden in der Gruppe verboten, wenn die Vorlage es nicht erlaubt", build: func() *State { return buildGroupState(false) },
			operate: func(state *State) error { return state.SetResult(state.MatchByID(1), 2, 2) },
			wantErr: ErrMatchClosed,
		},
		{
			name: "Sieg nach Unentschieden korrigiert", build: func() *State { return buildGroupState(true) },
			prepare: func(t *testing.T, state *State) { playMatch(t, state, 1, 1, 1) },
			operate: func(state *State) error { return state.SetResult(state.MatchByID(1), 0, 3) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 1, 1, 2, 2, MatchConfirmed)
			},
		},
		{
			name: "Spiel mit nur einem Team hat kein Ergebnis", teamCount: 5,
			operate: func(state *State) error { return state.SetResult(state.MatchByID(5), 2, 1) },
			wantErr: ErrMatchClosed,
		},
		{
			name: "Freilos hat kein Ergebnis", teamCount: 5,
			operate: func(state *State) error { return state.SetResult(state.MatchByID(2), 2, 1) },
			wantErr: ErrMatchClosed,
		},
		{
			name: "Freilos lässt sich nicht zurücksetzen", teamCount: 5,
			operate: func(state *State) error { return state.ResetResult(state.MatchByID(2)) },
			wantErr: ErrMatchClosed,
		},
		{
			name: "Ergebnis in Runde 1 mit Freilos-Gegner im Halbfinale", teamCount: 5,
			operate: func(state *State) error { return state.SetResult(state.MatchByID(1), 0, 3) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 5, 2, 3, 0, MatchPending)
				expectMatch(t, state, 6, 4, 5, 0, MatchPending)
			},
		},

		// ---------- Passing on the loser ----------
		{
			name: "Sieger und Verlierer gehen über ihre Verweise weiter", build: buildLoserForwardingState,
			operate: func(state *State) error { return state.SetResult(state.MatchByID(1), 2, 1) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 3, 1, 0, 0, MatchPending)
				expectMatch(t, state, 4, 2, 0, 0, MatchPending)
				expectIDs(t, "geändert", matchIDs(state.ChangedMatches()), []int64{1, 3, 4})
			},
		},
		{
			name: "Korrektur mit Siegerwechsel tauscht Sieger und Verlierer und setzt beide Folgespiele zurück", build: buildLoserForwardingState,
			prepare: func(t *testing.T, state *State) {
				playMatch(t, state, 1, 2, 1)
				playMatch(t, state, 2, 2, 1)
				playMatch(t, state, 3, 2, 1)
				playMatch(t, state, 4, 2, 1)
			},
			operate: func(state *State) error { return state.SetResult(state.MatchByID(1), 0, 2) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 3, 2, 3, 0, MatchPending)
				expectMatch(t, state, 4, 1, 4, 0, MatchPending)
				expectIDs(t, "zurückgesetzt", matchIDs(state.resetMatches), []int64{3, 4})
			},
		},
		{
			name: "Zurücksetzen leert Sieger- und Verliererplatz", build: buildLoserForwardingState,
			prepare: func(t *testing.T, state *State) { playMatch(t, state, 1, 2, 1) },
			operate: func(state *State) error { return state.ResetResult(state.MatchByID(1)) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 3, 0, 0, 0, MatchPending)
				expectMatch(t, state, 4, 0, 0, 0, MatchPending)
			},
		},

		// ---------- Resetting ----------
		{
			name: "Zurücksetzen eines Viertelfinales leert den Platz im Halbfinale", teamCount: 8,
			prepare: func(t *testing.T, state *State) {
				for matchID := int64(1); matchID <= 4; matchID++ {
					playMatch(t, state, matchID, 2, 1)
				}
				reportMatch(state, 5)
				markAllUnchanged(state)
			},
			operate: func(state *State) error { return state.ResetResult(state.MatchByID(1)) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 1, 1, 2, 0, MatchPending)
				expectMatch(t, state, 5, 0, 3, 0, MatchPending)
				if state.MatchByID(5).ReportedByUserID != nil || state.MatchByID(1).Score1 != nil {
					t.Error("report or points not cleared")
				}
				expectIDs(t, "geändert", matchIDs(state.ChangedMatches()), []int64{1, 5})
				expectIDs(t, "zurückgesetzt", matchIDs(state.resetMatches), []int64{5})
			},
		},

		// ---------- Walkover ----------
		{
			name: "Kampflos rückt den Sieger ohne Punkte vor", teamCount: 8,
			prepare: func(t *testing.T, state *State) { reportMatch(state, 2) },
			operate: func(state *State) error { return state.SetWalkover(state.MatchByID(2), 4) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 2, 3, 4, 4, MatchWalkover)
				expectMatch(t, state, 5, 0, 4, 0, MatchPending)
				match := state.MatchByID(2)
				if match.Score1 != nil || match.ReportedByUserID != nil {
					t.Error("points or report not cleared")
				}
			},
		},
		{
			name: "Kampflos nur für ein Team des Spiels", teamCount: 8,
			operate: func(state *State) error { return state.SetWalkover(state.MatchByID(1), 3) },
			wantErr: ErrTeamNotInMatch,
		},
		{
			name: "Kampflos braucht zwei Teams", teamCount: 5,
			operate: func(state *State) error { return state.SetWalkover(state.MatchByID(5), 3) },
			wantErr: ErrMatchClosed,
		},

		// ---------- Disqualification ----------
		{
			name: "Disqualifikation: offenes Spiel mit Gegner → kampflos für den Gegner", teamCount: 8,
			operate: func(state *State) error { return state.Disqualify(1) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 1, 1, 2, 2, MatchWalkover)
				expectMatch(t, state, 5, 2, 0, 0, MatchPending)
				if !state.disqualified[1] {
					t.Error("no marker")
				}
			},
		},
		{
			name: "Disqualifikation: noch kein Gegner → kampflos, sobald er ankommt", teamCount: 8,
			prepare: func(t *testing.T, state *State) {
				playMatch(t, state, 1, 2, 1)
				markAllUnchanged(state)
			},
			operate: func(state *State) error {
				if err := state.Disqualify(1); err != nil {
					return err
				}
				if len(state.ChangedMatches()) != 0 {
					return errors.New("Disqualify ohne Gegner hat Spiele geändert")
				}
				return state.SetResult(state.MatchByID(2), 3, 0)
			},
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 5, 1, 3, 3, MatchWalkover)
				expectMatch(t, state, 7, 3, 0, 0, MatchPending)
				expectIDs(t, "geändert", matchIDs(state.ChangedMatches()), []int64{2, 5, 7, 8})
			},
		},
		{
			name: "Disqualifikation: gewonnenes Finale → kampflos für den Gegner", teamCount: 8,
			prepare: playFullBracketOfEight,
			operate: func(state *State) error { return state.Disqualify(1) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 7, 1, 5, 5, MatchWalkover)
				if winnerID := state.ChampionID(); winnerID == nil || *winnerID != 5 {
					t.Errorf("tournament winner %d, want 5", teamIDValue(winnerID))
				}
				expectIDs(t, "geändert", matchIDs(state.ChangedMatches()), []int64{7})
				expectIDs(t, "zurückgesetzt", matchIDs(state.resetMatches), []int64{})
			},
		},
		{
			name: "Disqualifikation: verlorenes Spiel → nur Markierung", teamCount: 8,
			prepare: playFullBracketOfEight,
			operate: func(state *State) error { return state.Disqualify(2) },
			check: func(t *testing.T, state *State) {
				expectIDs(t, "geändert", matchIDs(state.ChangedMatches()), []int64{})
				if !state.disqualified[2] {
					t.Error("no marker")
				}
			},
		},
		{
			name: "Disqualifikation des Freilos-Teams wirkt im Halbfinale", teamCount: 5,
			operate: func(state *State) error { return state.Disqualify(4) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 2, 3, 0, 3, MatchBye)
				expectMatch(t, state, 6, 4, 5, 5, MatchWalkover)
				expectMatch(t, state, 7, 0, 5, 0, MatchPending)
			},
		},
		{
			name: "Disqualifikation doppelt", teamCount: 8,
			prepare: func(t *testing.T, state *State) { _ = state.Disqualify(1) },
			operate: func(state *State) error { return state.Disqualify(1) },
			wantErr: ErrAlreadyDisqualified,
		},
		{
			name: "Disqualifikation eines unbekannten Teams", teamCount: 8,
			operate: func(state *State) error { return state.Disqualify(99) },
			wantErr: ErrTeamNotInBracket,
		},
		{
			name: "Disqualifiziertes Team kann nicht nach Punkten gewinnen", teamCount: 8,
			prepare: func(t *testing.T, state *State) { _ = state.Disqualify(1) },
			operate: func(state *State) error { return state.SetResult(state.MatchByID(1), 3, 1) },
			wantErr: ErrTeamDisqualified,
		},
		{
			name: "Disqualifiziertes Team kann nicht kampflos gewinnen", teamCount: 8,
			prepare: func(t *testing.T, state *State) { _ = state.Disqualify(1) },
			operate: func(state *State) error { return state.SetWalkover(state.MatchByID(1), 1) },
			wantErr: ErrTeamDisqualified,
		},
		{
			name:  "match of two disqualified teams after a reset can be decided by walkover",
			build: func() *State { return buildGroupState(false) },
			prepare: func(t *testing.T, state *State) {
				_ = state.Disqualify(1)
				_ = state.Disqualify(2)
				if err := state.ResetResult(state.MatchByID(1)); err != nil {
					t.Fatal(err)
				}
			},
			operate: func(state *State) error { return state.SetWalkover(state.MatchByID(1), 1) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 1, 1, 2, 1, MatchWalkover)
			},
		},
		{
			name:  "match of two disqualified teams: still no win by points",
			build: func() *State { return buildGroupState(false) },
			prepare: func(t *testing.T, state *State) {
				_ = state.Disqualify(1)
				_ = state.Disqualify(2)
				_ = state.ResetResult(state.MatchByID(1))
			},
			operate: func(state *State) error { return state.SetResult(state.MatchByID(1), 3, 1) },
			wantErr: ErrTeamDisqualified,
		},
		{
			name: "Aufheben entfernt nur die Markierung", teamCount: 8,
			prepare: func(t *testing.T, state *State) {
				_ = state.Disqualify(1)
				markAllUnchanged(state)
			},
			operate: func(state *State) error { return state.LiftDisqualification(1) },
			check: func(t *testing.T, state *State) {
				if state.disqualified[1] {
					t.Error("marker still present")
				}
				expectMatch(t, state, 1, 1, 2, 2, MatchWalkover)
				expectIDs(t, "geändert", matchIDs(state.ChangedMatches()), []int64{})
			},
		},
		{
			name: "Aufheben ohne Disqualifikation", teamCount: 8,
			operate: func(state *State) error { return state.LiftDisqualification(1) },
			wantErr: ErrNotDisqualified,
		},

		// ---------- Swapping pairings ----------
		{
			name: "Tausch ohne Freilos verwirft die Meldung", teamCount: 8,
			prepare: func(t *testing.T, state *State) { reportMatch(state, 1) },
			operate: func(state *State) error { return state.SwapTeams(2, 3) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 1, 1, 3, 0, MatchPending)
				expectMatch(t, state, 2, 2, 4, 0, MatchPending)
				if state.MatchByID(1).ReportedByUserID != nil || state.MatchByID(1).Score1 != nil {
					t.Error("report not discarded")
				}
				expectIDs(t, "geändert", matchIDs(state.ChangedMatches()), []int64{1, 2})
			},
		},
		{
			name: "Tausch mit Freilos rückt den neuen Freilos-Sieger vor", teamCount: 5,
			operate: func(state *State) error { return state.SwapTeams(2, 4) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 1, 1, 4, 0, MatchPending)
				expectMatch(t, state, 3, 2, 0, 2, MatchBye)
				expectMatch(t, state, 6, 2, 5, 0, MatchPending)
				expectIDs(t, "geändert", matchIDs(state.ChangedMatches()), []int64{1, 3, 6})
			},
		},
		{
			name: "Tausch zweier Freilose", teamCount: 5,
			operate: func(state *State) error { return state.SwapTeams(3, 5) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 2, 5, 0, 5, MatchBye)
				expectMatch(t, state, 4, 3, 0, 3, MatchBye)
				expectMatch(t, state, 5, 0, 5, 0, MatchPending)
				expectMatch(t, state, 6, 4, 3, 0, MatchPending)
			},
		},
		{
			name: "Tausch: Freilos mit entschiedenem Folgespiel (Runde 2 gespielt)", teamCount: 5,
			prepare: func(t *testing.T, state *State) { playMatch(t, state, 6, 2, 1) },
			operate: func(state *State) error { return state.SwapTeams(4, 2) },
			wantErr: ErrSwapNotAllowed,
		},
		{
			name: "Tausch: entschiedenes Spiel", teamCount: 8,
			prepare: func(t *testing.T, state *State) { playMatch(t, state, 1, 2, 1) },
			operate: func(state *State) error { return state.SwapTeams(1, 3) },
			wantErr: ErrSwapNotAllowed,
		},
		{
			name: "Tausch: selbes Spiel", teamCount: 8,
			operate: func(state *State) error { return state.SwapTeams(1, 2) },
			wantErr: ErrSwapNotAllowed,
		},
		{
			name: "Tausch: unbekanntes Team", teamCount: 8,
			operate: func(state *State) error { return state.SwapTeams(1, 99) },
			wantErr: ErrTeamNotInBracket,
		},
		{
			name: "Tausch: nur Einstiegsspiele – das Freilos-Team im Halbfinale zählt dort nicht", teamCount: 5,
			prepare: func(t *testing.T, state *State) { playMatch(t, state, 1, 2, 1) },
			// Team 1 stands in the semi-final after its win (match 5, has feeders),
			// its entry match 1 is decided → no swap.
			operate: func(state *State) error { return state.SwapTeams(1, 4) },
			wantErr: ErrSwapNotAllowed,
		},
		{
			name: "Tausch: Gruppenspiele sind keine Einstiegsspiele", build: func() *State { return buildGroupState(false) },
			operate: func(state *State) error { return state.SwapTeams(1, 3) },
			wantErr: ErrSwapNotAllowed,
		},
		{
			name: "Tausch im Gewinnerbaum Runde 1", build: buildLoserForwardingState,
			operate: func(state *State) error { return state.SwapTeams(2, 3) },
			check: func(t *testing.T, state *State) {
				expectMatch(t, state, 1, 1, 3, 0, MatchPending)
				expectMatch(t, state, 2, 2, 4, 0, MatchPending)
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var state *State
			if testCase.build != nil {
				state = testCase.build()
			} else {
				state = buildTestBracket(t, testCase.teamCount)
			}
			if testCase.prepare != nil {
				testCase.prepare(t, state)
				markAllUnchanged(state)
			}
			err := testCase.operate(state)
			if testCase.wantErr != nil {
				if !errors.Is(err, testCase.wantErr) {
					t.Fatalf("error %v, want %v", err, testCase.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if testCase.check != nil {
				testCase.check(t, state)
			}
		})
	}
}

// TestBracketEngineClone checks that an operation on the copy does not change the original –
// neither matches nor disqualifications nor resetMatches.
func TestBracketEngineClone(t *testing.T) {
	original := buildTestBracket(t, 8)
	playFullBracketOfEight(t, original)

	preview := original.clone()
	if err := preview.SetResult(preview.MatchByID(1), 1, 2); err != nil {
		t.Fatal(err)
	}
	if err := preview.Disqualify(3); err != nil {
		t.Fatal(err)
	}
	expectIDs(t, "Vorschau zurückgesetzt", matchIDs(preview.resetMatches), []int64{5, 7})

	expectMatch(t, original, 1, 1, 2, 1, MatchConfirmed)
	expectMatch(t, original, 5, 1, 3, 1, MatchConfirmed)
	expectMatch(t, original, 7, 1, 5, 1, MatchConfirmed)
	if *original.MatchByID(1).Score1 != 2 {
		t.Error("points changed in the original")
	}
	if original.disqualified[3] || len(original.resetMatches) != 0 || len(original.ChangedMatches()) != 0 {
		t.Error("original changed")
	}
}

// TestChampionID checks the tournament winner: nil before the final and after
// resetting, otherwise the winner of the final (match without winnerNext); matches
// outside a knockout stage never yield a tournament winner.
func TestChampionID(t *testing.T) {
	state := buildTestBracket(t, 8)
	if state.ChampionID() != nil {
		t.Fatal("winner before the final")
	}
	for matchID := int64(1); matchID <= 6; matchID++ {
		playMatch(t, state, matchID, 2, 1)
	}
	if state.ChampionID() != nil {
		t.Fatal("winner before the final")
	}
	playMatch(t, state, 7, 0, 4)
	if winnerID := state.ChampionID(); winnerID == nil || *winnerID != 5 {
		t.Fatalf("tournament winner %d, want 5", teamIDValue(winnerID))
	}
	if err := state.ResetResult(state.MatchByID(7)); err != nil {
		t.Fatal(err)
	}
	if state.ChampionID() != nil {
		t.Fatal("winner after the reset")
	}

	groupState := buildGroupState(false)
	playMatch(t, groupState, 1, 2, 1)
	playMatch(t, groupState, 2, 2, 1)
	if groupState.ChampionID() != nil {
		t.Fatal("tournament winner from group matches")
	}
}

// TestEntryMatches checks the entry matches: in the 8-team bracket the four
// quarter-finals; a match into which only losers go is not one.
func TestEntryMatches(t *testing.T) {
	state := buildTestBracket(t, 8)
	var entryMatchIDs []int64
	for _, match := range state.matches {
		if state.IsEntryMatch(match) {
			entryMatchIDs = append(entryMatchIDs, match.ID)
		}
	}
	expectIDs(t, "Einstiegsspiele", entryMatchIDs, []int64{1, 2, 3, 4})

	loserState := buildLoserForwardingState()
	if loserState.IsEntryMatch(loserState.MatchByID(4)) {
		t.Error("match with loser feeders counts as an entry match")
	}
}

// TestBuildSingleEliminationPlan checks the references of the plan: every match
// except the final and the third-place match refers with its winner to (round+1,
// position/2), slot position%2+1; losers go into the third-place match only from the
// semi-finals; time slot = round.
func TestBuildSingleEliminationPlan(t *testing.T) {
	plannedMatches := BuildSingleEliminationPlan([]int64{1, 2, 3, 4, 5}, nil, false)
	if len(plannedMatches) != 8 {
		t.Fatalf("%d matches, want 8", len(plannedMatches))
	}
	for _, match := range plannedMatches {
		if match.Stage == StageThirdPlace {
			continue
		}
		isSemiFinal := match.Round == 2
		if match.Stage != StageBracket || match.TimeSlot != match.Round || (match.LoserNext != nil) != isSemiFinal {
			t.Errorf("match (%d, %d): stage %s, time slot %d, loser reference %v",
				match.Round, match.Position, match.Stage, match.TimeSlot, match.LoserNext)
		}
		if match.Round == 3 {
			if match.WinnerNext != nil {
				t.Error("final refers to a following match")
			}
			continue
		}
		next := plannedMatches[match.WinnerNext.MatchIndex]
		if next.Round != match.Round+1 || next.Position != match.Position/2 || match.WinnerNext.Slot != match.Position%2+1 {
			t.Errorf("match (%d, %d) refers to (%d, %d) seat %d", match.Round, match.Position,
				next.Round, next.Position, match.WinnerNext.Slot)
		}
	}
}

// findPlannedMatch returns the planned match (stage, round, position) together with its index.
func findPlannedMatch(t *testing.T, plannedMatches []PlannedMatch, stage string, round, position int) (PlannedMatch, int) {
	t.Helper()
	for i, match := range plannedMatches {
		if match.Stage == stage && match.Round == round && match.Position == position {
			return match, i
		}
	}
	t.Fatalf("match %s (%d, %d) missing in the plan", stage, round, position)
	return PlannedMatch{}, -1
}

// TestThirdPlaceMatchInPlan checks the third-place match in plans with 4 and 8
// teams in both time-slot variants: number of matches, references of the
// semi-finals, time slots of third place and final, other time slots unchanged.
func TestThirdPlaceMatchInPlan(t *testing.T) {
	for _, testCase := range []struct {
		teamCount, wantMatchCount, roundCount int
	}{{4, 4, 2}, {8, 8, 3}} {
		for _, isBeforeFinal := range []bool{false, true} {
			teamIDs := make([]int64, testCase.teamCount)
			for i := range teamIDs {
				teamIDs[i] = int64(i + 1)
			}
			plannedMatches := BuildSingleEliminationPlan(teamIDs, nil, isBeforeFinal)
			if len(plannedMatches) != testCase.wantMatchCount {
				t.Fatalf("%d teams: %d matches, want %d", testCase.teamCount, len(plannedMatches), testCase.wantMatchCount)
			}
			thirdPlace, thirdPlaceIndex := findPlannedMatch(t, plannedMatches, StageThirdPlace, 1, 0)
			final, _ := findPlannedMatch(t, plannedMatches, StageBracket, testCase.roundCount, 0)
			if thirdPlaceIndex != len(plannedMatches)-1 || thirdPlace.Status != MatchPending ||
				thirdPlace.GroupNumber != 0 || thirdPlace.WinnerNext != nil || thirdPlace.LoserNext != nil {
				t.Errorf("third-place match wrong: %+v", thirdPlace)
			}
			wantFinalSlot, wantThirdPlaceSlot := testCase.roundCount, testCase.roundCount
			if isBeforeFinal {
				wantFinalSlot++
			}
			if final.TimeSlot != wantFinalSlot || thirdPlace.TimeSlot != wantThirdPlaceSlot {
				t.Errorf("%d teams, before the final %t: final in window %d, third place in %d; want %d and %d",
					testCase.teamCount, isBeforeFinal, final.TimeSlot, thirdPlace.TimeSlot, wantFinalSlot, wantThirdPlaceSlot)
			}
			for position := range 2 {
				semiFinal, _ := findPlannedMatch(t, plannedMatches, StageBracket, testCase.roundCount-1, position)
				if semiFinal.LoserNext == nil || semiFinal.LoserNext.MatchIndex != thirdPlaceIndex || semiFinal.LoserNext.Slot != position+1 {
					t.Errorf("semi-final %d: loser reference %+v", position, semiFinal.LoserNext)
				}
			}
			for _, match := range plannedMatches {
				if match.Stage == StageBracket && match.Round < testCase.roundCount && match.TimeSlot != match.Round {
					t.Errorf("round %d in time slot %d", match.Round, match.TimeSlot)
				}
			}
		}
	}
}

// TestNoThirdPlaceMatchInSmallPlans checks: with 2 teams there is no
// semi-final, with 3 teams one semi-final is a bye – both without a third-place match.
func TestNoThirdPlaceMatchInSmallPlans(t *testing.T) {
	for _, teamIDs := range [][]int64{{1, 2}, {1, 2, 3}} {
		for _, isBeforeFinal := range []bool{false, true} {
			plannedMatches := BuildSingleEliminationPlan(teamIDs, nil, isBeforeFinal)
			wantMatchCount := len(teamIDs) // 2 teams: 1 match, 3 teams: 3 matches
			if len(teamIDs) == 2 {
				wantMatchCount = 1
			}
			if len(plannedMatches) != wantMatchCount {
				t.Errorf("%d teams: %d matches, want %d", len(teamIDs), len(plannedMatches), wantMatchCount)
			}
			for _, match := range plannedMatches {
				if match.Stage == StageThirdPlace || match.LoserNext != nil || match.TimeSlot != match.Round {
					t.Errorf("%d teams: unexpected match %+v", len(teamIDs), match)
				}
			}
		}
	}
}

// TestPlayoffPlanThirdPlaceMatch checks BuildPlayoffPlan with firstTimeSlot > 1:
// the third-place match belongs to the stage third_place, the time slots count from firstTimeSlot.
func TestPlayoffPlanThirdPlaceMatch(t *testing.T) {
	for _, isBeforeFinal := range []bool{false, true} {
		plannedMatches := BuildPlayoffPlan([]int64{1, 2, 3, 4, 5, 6, 7, 8}, nil, 5, isBeforeFinal)
		if len(plannedMatches) != 8 {
			t.Fatalf("%d matches, want 8", len(plannedMatches))
		}
		thirdPlace, thirdPlaceIndex := findPlannedMatch(t, plannedMatches, StageThirdPlace, 1, 0)
		final, _ := findPlannedMatch(t, plannedMatches, StagePlayoff, 3, 0)
		wantFinalSlot := 7
		if isBeforeFinal {
			wantFinalSlot = 8
		}
		if thirdPlace.TimeSlot != 7 || final.TimeSlot != wantFinalSlot {
			t.Errorf("before the final %t: third place in window %d, final in %d", isBeforeFinal, thirdPlace.TimeSlot, final.TimeSlot)
		}
		for position := range 2 {
			semiFinal, _ := findPlannedMatch(t, plannedMatches, StagePlayoff, 2, position)
			if semiFinal.TimeSlot != 6 || semiFinal.LoserNext == nil || semiFinal.LoserNext.MatchIndex != thirdPlaceIndex {
				t.Errorf("semi-final %d wrong: %+v", position, semiFinal)
			}
		}
	}
}

// TestDoubleEliminationPlanHasNoThirdPlaceMatch checks: the winners' bracket in
// double elimination gets no third-place match and no references there.
func TestDoubleEliminationPlanHasNoThirdPlaceMatch(t *testing.T) {
	plannedMatches := BuildDoubleEliminationPlan([]int64{1, 2, 3, 4}, nil)
	for _, match := range plannedMatches {
		if match.Stage == StageThirdPlace {
			t.Errorf("third-place match in double elimination: %+v", match)
		}
		if match.LoserNext != nil && plannedMatches[match.LoserNext.MatchIndex].Stage == StageThirdPlace {
			t.Errorf("reference to third place: %+v", match)
		}
	}
	// 2 winners' rounds: winners' bracket 3 matches, losers' bracket 2, grand final 2
	if len(plannedMatches) != 7 {
		t.Errorf("%d matches, want 7", len(plannedMatches))
	}
}

// ---------- Third-place match in the engine ----------

// TestThirdPlaceMatchEngine checks the engine with the third-place match (4-team
// bracket: semi-finals 1 = 1:2 and 2 = 3:4, final 3, third place = match 4).
func TestThirdPlaceMatchEngine(t *testing.T) {
	t.Run("semi-final losers are in third place", func(t *testing.T) {
		state := buildTestBracket(t, 4)
		playMatch(t, state, 1, 2, 1)
		playMatch(t, state, 2, 0, 3)
		expectMatch(t, state, 4, 2, 3, 0, MatchPending)
		expectMatch(t, state, 3, 1, 4, 0, MatchPending)
	})

	t.Run("correcting a semi-final resets third place with its result", func(t *testing.T) {
		state := buildTestBracket(t, 4)
		playMatch(t, state, 1, 2, 1)
		playMatch(t, state, 2, 0, 3)
		playMatch(t, state, 4, 5, 1)
		markAllUnchanged(state)
		playMatch(t, state, 1, 1, 2) // winner change: now team 2 no longer loses
		expectMatch(t, state, 4, 1, 3, 0, MatchPending)
		expectIDs(t, "zurückgesetzt", matchIDs(state.ResetMatches()), []int64{4})
		if state.MatchByID(4).Score1 != nil {
			t.Error("third place keeps points")
		}
	})

	t.Run("disqualifying a semi-final loser forfeits third place", func(t *testing.T) {
		state := buildTestBracket(t, 4)
		playMatch(t, state, 1, 2, 1) // team 2 loses
		if err := state.Disqualify(2); err != nil {
			t.Fatal(err)
		}
		// The opponent arrives only later: semi-final 2 decides, loser 4
		playMatch(t, state, 2, 3, 0)
		expectMatch(t, state, 4, 2, 4, 4, MatchWalkover)
	})

	t.Run("disqualification with an opponent already waiting forfeits immediately", func(t *testing.T) {
		state := buildTestBracket(t, 4)
		playMatch(t, state, 1, 2, 1)
		playMatch(t, state, 2, 3, 0)
		if err := state.Disqualify(2); err != nil {
			t.Fatal(err)
		}
		expectMatch(t, state, 4, 2, 4, 4, MatchWalkover)
	})

	t.Run("disqualifying the third-place winner forfeits for the opponent", func(t *testing.T) {
		state := buildTestBracket(t, 4)
		playMatch(t, state, 1, 2, 1)
		playMatch(t, state, 2, 3, 0)
		playMatch(t, state, 4, 2, 1) // team 2 becomes third
		if err := state.Disqualify(2); err != nil {
			t.Fatal(err)
		}
		expectMatch(t, state, 4, 2, 4, 4, MatchWalkover)
	})

	t.Run("third place is not an entry match", func(t *testing.T) {
		state := buildTestBracket(t, 4)
		if state.IsEntryMatch(state.MatchByID(4)) {
			t.Error("third-place match counts as an entry match")
		}
	})

	t.Run("ChampionID never treats third place as the final", func(t *testing.T) {
		state := buildTestBracket(t, 4)
		playMatch(t, state, 1, 2, 1)
		playMatch(t, state, 2, 3, 0)
		playMatch(t, state, 4, 2, 1)
		if state.ChampionID() != nil {
			t.Error("third-place winner counts as tournament winner")
		}
	})
}

// TestThirdPlaceBeforeFinalDisqualification checks the disqualification when the
// third-place match has its own time slot before the final
// (isThirdPlaceBeforeFinal): the current match of a team is the one with the
// highest time slot – the third-place match for the semi-final losers, the final
// for the finalists – and only that one is scored by walkover.
func TestThirdPlaceBeforeFinalDisqualification(t *testing.T) {
	// buildBracket plays both semi-finals (1 beats 2, 3 beats 4) and returns the
	// IDs of final and third-place match, found by stage and reference.
	buildBracket := func(t *testing.T) (*State, int64, int64) {
		t.Helper()
		state := NewStateFromPlan(BuildSingleEliminationPlan(teamIDsUpTo(4), nil, true))
		var finalID, thirdPlaceID int64
		for _, match := range state.Matches() {
			switch {
			case match.Stage == StageThirdPlace:
				thirdPlaceID = match.ID
			case match.WinnerNext == nil:
				finalID = match.ID
			}
		}
		if finalID == 0 || thirdPlaceID == 0 ||
			state.MatchByID(thirdPlaceID).TimeSlot >= state.MatchByID(finalID).TimeSlot {
			t.Fatalf("plan without third place before the final: final %d, third place %d", finalID, thirdPlaceID)
		}
		for _, match := range state.Matches() {
			if match.Round == 1 && match.Stage != StageThirdPlace {
				if err := state.SetResult(match, 2, 1); err != nil {
					t.Fatal(err)
				}
			}
		}
		markAllUnchanged(state)
		return state, finalID, thirdPlaceID
	}

	t.Run("semi-final loser: third place goes to the opponent, the final stays open", func(t *testing.T) {
		state, finalID, thirdPlaceID := buildBracket(t)
		if err := state.Disqualify(2); err != nil {
			t.Fatal(err)
		}
		expectMatch(t, state, thirdPlaceID, 2, 4, 4, MatchWalkover)
		expectMatch(t, state, finalID, 1, 3, 0, MatchPending)
	})

	t.Run("winner of the earlier third place: walkover for the opponent there", func(t *testing.T) {
		state, finalID, thirdPlaceID := buildBracket(t)
		playMatch(t, state, thirdPlaceID, 3, 1) // team 2 becomes third
		if err := state.Disqualify(2); err != nil {
			t.Fatal(err)
		}
		expectMatch(t, state, thirdPlaceID, 2, 4, 4, MatchWalkover)
		expectMatch(t, state, finalID, 1, 3, 0, MatchPending)
	})

	t.Run("finalist after the third place was played: the final goes to the opponent", func(t *testing.T) {
		state, finalID, thirdPlaceID := buildBracket(t)
		playMatch(t, state, thirdPlaceID, 3, 1)
		if err := state.Disqualify(1); err != nil {
			t.Fatal(err)
		}
		expectMatch(t, state, finalID, 1, 3, 3, MatchWalkover)
		expectMatch(t, state, thirdPlaceID, 2, 4, 2, MatchConfirmed)
		if !state.IsFinished() {
			t.Error("tournament expected to be finished")
		}
	})
}

// TestIsFinished checks the end of the tournament: only when the final and the third-place
// match are decided, in both orders.
func TestIsFinished(t *testing.T) {
	for _, isFinalFirst := range []bool{true, false} {
		state := buildTestBracket(t, 4)
		playMatch(t, state, 1, 2, 1)
		playMatch(t, state, 2, 3, 0)
		firstMatchID, secondMatchID := int64(3), int64(4)
		if !isFinalFirst {
			firstMatchID, secondMatchID = 4, 3
		}
		if state.IsFinished() {
			t.Fatal("finished before the final matches")
		}
		playMatch(t, state, firstMatchID, 2, 0)
		if state.IsFinished() || state.Placements() != nil {
			t.Fatalf("finished after only one match (final first: %t)", isFinalFirst)
		}
		playMatch(t, state, secondMatchID, 2, 0)
		if !state.IsFinished() {
			t.Fatalf("not finished after both matches (final first: %t)", isFinalFirst)
		}
	}
}

// expectPlacements checks the placements as a list of rank and team ID.
func expectPlacements(t *testing.T, state *State, want []Placement) {
	t.Helper()
	if got := state.Placements(); !slices.Equal(got, want) {
		t.Errorf("placements %v, want %v", got, want)
	}
}

// TestPlacements checks the placements: 4 teams (with third place), 3 teams (rank 3
// from the semi-final), 2 teams (only rank 1 and 2), groups without a knockout stage (nil).
func TestPlacements(t *testing.T) {
	t.Run("4 teams", func(t *testing.T) {
		state := buildTestBracket(t, 4)
		playMatch(t, state, 1, 2, 1) // 1 beats 2
		playMatch(t, state, 2, 0, 3) // 4 beats 3
		playMatch(t, state, 3, 0, 1) // final: 4 beats 1
		playMatch(t, state, 4, 1, 0) // third place: 2 beats 3
		expectPlacements(t, state, []Placement{{1, 4}, {2, 1}, {3, 2}})
	})

	t.Run("3 teams", func(t *testing.T) {
		state := buildTestBracket(t, 3)
		// Round 1: match 1 = 1 against 2, match 2 = bye for 3; final 3
		for _, match := range state.matches {
			if match.Stage == StageThirdPlace {
				t.Fatal("third-place match with 3 teams")
			}
		}
		playMatch(t, state, 1, 1, 2) // 2 beats 1
		if state.IsFinished() {
			t.Fatal("finished before the final")
		}
		finalMatch := state.matches[len(state.matches)-1]
		playMatch(t, state, finalMatch.ID, 3, 0)
		expectPlacements(t, state, []Placement{{1, teamIDValue(finalMatch.Team1ID)}, {2, teamIDValue(finalMatch.Team2ID)}, {3, 1}})
	})

	t.Run("2 teams", func(t *testing.T) {
		state := buildTestBracket(t, 2)
		playMatch(t, state, 1, 1, 2)
		expectPlacements(t, state, []Placement{{1, 2}, {2, 1}})
	})

	t.Run("groups without knockout round", func(t *testing.T) {
		state := buildGroupState(false)
		playMatch(t, state, 1, 2, 1)
		playMatch(t, state, 2, 2, 1)
		if state.Placements() != nil {
			t.Error("placements without final")
		}
	})
}
