// Swiss system as pure functions without database: number of rounds
// (SwissRoundCount), pairings of the first round (PairSwissFirstRound, random)
// and of every further round based on the standings (PairSwissRound) as well as the plan of the
// matches of a round (BuildSwissRoundPlan).
//
// Interplay: Store.Start creates round 1, Store.DrawNextSwissRound
// (tournaments/store_swiss.go) computes the standings with ComputeStandings (standings.go, mode swiss:
// points, Buchholz, difference, lot) and draws the next
// round with them. Swiss matches have no references – results only fill the
// standings. After the last round the orga starts the knockout stage if needed
// (Store.StartPlayoff with the best of the standings).

package competition

import "math/bits"

// ---------- Number of rounds ----------

// SwissRoundCount returns the number of Swiss rounds for teamCount teams:
// the configured value from the template; if 0, automatically ⌈log₂ n⌉ (this many rounds
// are needed until only one team can still be unbeaten). At most n − 1 –
// more rounds would not work without repetition –, at least 1.
func SwissRoundCount(teamCount, configured int) int {
	roundCount := configured
	if roundCount <= 0 && teamCount > 1 {
		roundCount = bits.Len(uint(teamCount - 1)) // ⌈log₂ n⌉
	}
	roundCount = min(roundCount, teamCount-1)
	return max(roundCount, 1)
}

// ---------- Pairings ----------

// maxSwissPairingSteps limits the backtracking of PairSwissRound. If there is
// no pairing without repetition, the search would otherwise try all
// combinations – with many teams that would be too many. After that, the
// simple fallback with repetitions takes over.
const maxSwissPairingSteps = 200000

// PairSwissFirstRound pairs the first round: the teams are already shuffled
// (random order), pairing is done in order (1–2, 3–4, …); with an
// odd number the last team gets a bye.
func PairSwissFirstRound(shuffledTeamIDs []int64) (pairs [][2]int64, byeTeamID *int64) {
	for i := 0; i+1 < len(shuffledTeamIDs); i += 2 {
		pairs = append(pairs, [2]int64{shuffledTeamIDs[i], shuffledTeamIDs[i+1]})
	}
	if len(shuffledTeamIDs)%2 == 1 {
		lastTeamID := shuffledTeamIDs[len(shuffledTeamIDs)-1]
		byeTeamID = &lastTeamID
	}
	return pairs, byeTeamID
}

// PairSwissRound pairs a further Swiss round based on the standings
// (in ranking order, as ComputeStandings returns them):
//  1. Disqualified teams are no longer paired.
//  2. With an odd number, the worst team without a previous bye
//     (hadBye) gets the bye; if all already had one, the worst team.
//  3. Pairing goes from the top: the best still unpaired team against the next best
//     opponent it has not yet played (previousOpponents, entered in
//     both directions). If this leads to a dead end further down,
//     the search goes back and takes the next opponent (backtracking).
//     If no pairing without repetition can be found with the first bye candidate,
//     the next candidate (from the bottom) is tried.
//  4. If there is no pairing without repetition at all (e.g. 4 teams in round
//     4), the fallback from the top pairs each with the next best
//     opponent without a previous game, otherwise with the next best overall – so
//     there are only a few repetitions.
//
// Team 1 of each pair is the better placed team.
func PairSwissRound(standings []StandingRow, previousOpponents map[int64]map[int64]bool,
	hadBye map[int64]bool) (pairs [][2]int64, byeTeamID *int64) {
	// 1. Eligible teams in standings order
	var rankedTeamIDs []int64
	for _, row := range standings {
		if !row.IsDisqualified {
			rankedTeamIDs = append(rankedTeamIDs, row.TeamID)
		}
	}
	havePlayed := func(first, second int64) bool { return previousOpponents[first][second] }

	// 2. Even number: pair directly
	if len(rankedTeamIDs)%2 == 0 {
		remainingSteps := maxSwissPairingSteps
		if pairs, isFound := pairWithoutRepeats(rankedTeamIDs, havePlayed, &remainingSteps); isFound {
			return pairs, nil
		}
		return pairWithFewRepeats(rankedTeamIDs, havePlayed), nil
	}

	// 3. Odd number: bye candidates from the bottom, first those without a bye
	var byeCandidates []int64
	for i := len(rankedTeamIDs) - 1; i >= 0; i-- {
		if !hadBye[rankedTeamIDs[i]] {
			byeCandidates = append(byeCandidates, rankedTeamIDs[i])
		}
	}
	if len(byeCandidates) == 0 {
		byeCandidates = []int64{rankedTeamIDs[len(rankedTeamIDs)-1]}
	}
	remainingSteps := maxSwissPairingSteps
	for _, candidateID := range byeCandidates {
		if pairs, isFound := pairWithoutRepeats(withoutTeam(rankedTeamIDs, candidateID), havePlayed, &remainingSteps); isFound {
			return pairs, &candidateID
		}
	}
	firstCandidateID := byeCandidates[0]
	return pairWithFewRepeats(withoutTeam(rankedTeamIDs, firstCandidateID), havePlayed), &firstCandidateID
}

// withoutTeam returns the list without the team teamID (order is kept).
func withoutTeam(teamIDs []int64, teamID int64) []int64 {
	remainingTeamIDs := make([]int64, 0, len(teamIDs))
	for _, otherID := range teamIDs {
		if otherID != teamID {
			remainingTeamIDs = append(remainingTeamIDs, otherID)
		}
	}
	return remainingTeamIDs
}

// pairWithoutRepeats searches for a pairing of the (even) list without
// repetition by backtracking: the first team against the first possible opponent,
// the rest recursively; if the rest fails, the next opponent. remainingSteps counts
// the attempts down across all calls – once it is used up, the
// search counts as failed.
func pairWithoutRepeats(rankedTeamIDs []int64, havePlayed func(first, second int64) bool,
	remainingSteps *int) ([][2]int64, bool) {
	if len(rankedTeamIDs) == 0 {
		return nil, true
	}
	topTeamID := rankedTeamIDs[0]
	for i := 1; i < len(rankedTeamIDs); i++ {
		if *remainingSteps <= 0 {
			return nil, false
		}
		*remainingSteps--
		opponentID := rankedTeamIDs[i]
		if havePlayed(topTeamID, opponentID) {
			continue
		}
		rest := make([]int64, 0, len(rankedTeamIDs)-2)
		rest = append(rest, rankedTeamIDs[1:i]...)
		rest = append(rest, rankedTeamIDs[i+1:]...)
		if restPairs, isFound := pairWithoutRepeats(rest, havePlayed, remainingSteps); isFound {
			return append([][2]int64{{topTeamID, opponentID}}, restPairs...), true
		}
	}
	return nil, false
}

// pairWithFewRepeats is the fallback without backtracking: from the top, each time the
// next best opponent without a previous game; if there is none left, the
// next best overall (repetition).
func pairWithFewRepeats(rankedTeamIDs []int64, havePlayed func(first, second int64) bool) [][2]int64 {
	remainingTeamIDs := append([]int64(nil), rankedTeamIDs...)
	var pairs [][2]int64
	for len(remainingTeamIDs) >= 2 {
		topTeamID := remainingTeamIDs[0]
		opponentIndex := 1
		for i := 1; i < len(remainingTeamIDs); i++ {
			if !havePlayed(topTeamID, remainingTeamIDs[i]) {
				opponentIndex = i
				break
			}
		}
		pairs = append(pairs, [2]int64{topTeamID, remainingTeamIDs[opponentIndex]})
		remainingTeamIDs = append(remainingTeamIDs[1:opponentIndex], remainingTeamIDs[opponentIndex+1:]...)
	}
	return pairs
}

// ---------- Plan of a round ----------

// BuildSwissRoundPlan plans the matches of the Swiss round round (stage
// swiss, time slot = round, no references): first the pairings in their
// order, last the bye – a match with only team 1, status bye and
// the team as winner (counts as a win in the standings).
func BuildSwissRoundPlan(pairs [][2]int64, byeTeamID *int64, round int) []PlannedMatch {
	var plannedMatches []PlannedMatch
	for position, pair := range pairs {
		team1ID, team2ID := pair[0], pair[1]
		plannedMatches = append(plannedMatches, PlannedMatch{Stage: StageSwiss, Round: round, Position: position,
			TimeSlot: round, Team1ID: &team1ID, Team2ID: &team2ID, Status: MatchPending})
	}
	if byeTeamID != nil {
		byeID := *byeTeamID
		plannedMatches = append(plannedMatches, PlannedMatch{Stage: StageSwiss, Round: round, Position: len(pairs),
			TimeSlot: round, Team1ID: &byeID, WinnerTeamID: &byeID, Status: MatchBye})
	}
	return plannedMatches
}

// SwissHistory derives from the Swiss matches so far who has played whom
// (in both directions) and who already had a bye – the inputs of
// PairSwissRound. Matches that are still open also count as played.
func SwissHistory(matches []StandingsMatch) (previousOpponents map[int64]map[int64]bool, hadBye map[int64]bool) {
	previousOpponents, hadBye = map[int64]map[int64]bool{}, map[int64]bool{}
	for _, match := range matches {
		switch {
		case match.Status == MatchBye && match.Team1ID != nil:
			hadBye[*match.Team1ID] = true
		case match.Team1ID != nil && match.Team2ID != nil:
			team1ID, team2ID := *match.Team1ID, *match.Team2ID
			if previousOpponents[team1ID] == nil {
				previousOpponents[team1ID] = map[int64]bool{}
			}
			if previousOpponents[team2ID] == nil {
				previousOpponents[team2ID] = map[int64]bool{}
			}
			previousOpponents[team1ID][team2ID] = true
			previousOpponents[team2ID][team1ID] = true
		}
	}
	return previousOpponents, hadBye
}
