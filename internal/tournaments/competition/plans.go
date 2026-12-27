// Plan generators: bracket size, number of rounds, first round, references to
// follow-up matches, time slots, third-place match and the plans for single and double elimination.
// The store (tournaments/store_start.go) saves the generated plans, the
// bracket engine (bracket_engine.go) then works on the saved matches.

package competition

import (
	"math/bits"
)

// ---------- Tournament bracket ----------

// bracketSize returns the size P of the bracket: smallest power of two ≥ teamCount
// (at least 1).
func bracketSize(teamCount int) int {
	if teamCount <= 1 {
		return 1
	}
	return 1 << bits.Len(uint(teamCount-1))
}

// RoundCount returns the number of rounds (log2 of the bracket size; 0 for at most one team).
func RoundCount(teamCount int) int {
	return bits.TrailingZeros(uint(bracketSize(teamCount)))
}

// buildFirstRound shuffles the teams with shuffle and forms the P/2 matches of the
// first round: n − P/2 matches with two teams and P − n bye matches (only
// slot 1 filled). The byes are distributed evenly across the round
// (Bresenham distribution) instead of all at the end – otherwise bye winners
// would cluster in round 2. Since the teams are shuffled, it is random who
// gets a bye. shuffle is a parameter so that tests are deterministic.
func buildFirstRound(teamIDs []int64, shuffle func([]int64)) [][2]*int64 {
	shuffledTeamIDs := append([]int64(nil), teamIDs...)
	if shuffle != nil {
		shuffle(shuffledTeamIDs)
	}
	teamCount := len(shuffledTeamIDs)
	if teamCount < 2 {
		return nil
	}
	matchCount := bracketSize(teamCount) / 2
	byeCount := bracketSize(teamCount) - teamCount

	pairs := make([][2]*int64, matchCount)
	nextTeam := 0
	for i := range pairs {
		// Match i gets a bye if the share (i+1)·byes/matches reaches a new
		// whole number here – this distributes the byes evenly.
		isBye := (i+1)*byeCount/matchCount > i*byeCount/matchCount
		pairs[i][0] = &shuffledTeamIDs[nextTeam]
		nextTeam++
		if !isBye {
			pairs[i][1] = &shuffledTeamIDs[nextTeam]
			nextTeam++
		}
	}
	return pairs
}

// PlannedMatch is a match, as a generator (BuildSingleEliminationPlan)
// plans it before saving. The references point by index into the same list,
// because there are no IDs yet; Store.Start turns them into IDs after the insert.
type PlannedMatch struct {
	Stage                          string
	GroupNumber, Round, Position   int
	TimeSlot                       int
	Team1ID, Team2ID, WinnerTeamID *int64
	Status                         string
	WinnerNext, LoserNext          *PlannedSlotRef
}

// PlannedSlotRef points to a slot (1 or 2) of a planned match.
type PlannedSlotRef struct {
	MatchIndex int
	Slot       int
}

// BuildSingleEliminationPlan plans a knockout bracket (stage bracket): all
// rounds, round 1 via buildFirstRound with shuffle, time slot = round.
// Byes are simply "bye" with team 1 as the winner, who already
// stands in the follow-up match. Order of the list: by round, then position, last
// the third-place match (addThirdPlaceMatch; isThirdPlaceBeforeFinal decides whether it
// takes place before the final or at the same time as it). Every match except the final
// refers with its winner to (round+1, position/2) – nextSlot.
func BuildSingleEliminationPlan(teamIDs []int64, shuffle func([]int64), isThirdPlaceBeforeFinal bool) []PlannedMatch {
	plannedMatches := buildEliminationPlan(buildFirstRound(teamIDs, shuffle), len(teamIDs), StageBracket, 1)
	return addThirdPlaceMatch(plannedMatches, isThirdPlaceBeforeFinal)
}

// addThirdPlaceMatch appends the third-place match to a knockout plan (from
// buildEliminationPlan): it brings together the losers of the two semi-finals (of the
// second-to-last round) – the semi-final at position 0 sends its loser to slot 1,
// the one at position 1 to slot 2. It is only created if
// there is a semi-final (at least 2 rounds) and none of them
// is a bye; that only happens with 3 teams, because only the first round has byes. There
// the match would have no opponent, and the loser of the real semi-final
// is already third (State.Placements).
//
// Time slot: with isThirdPlaceBeforeFinal=false it plays at the same time as
// the final; with true it gets the slot of the final and the final moves
// back by one – the plan then has one more time slot. The match
// is at the end of the list (round 1, position 0 in the third_place stage).
func addThirdPlaceMatch(plannedMatches []PlannedMatch, isThirdPlaceBeforeFinal bool) []PlannedMatch {
	// 1. Find the final and the semi-finals in the plan
	finalRound := 0
	for _, match := range plannedMatches {
		finalRound = max(finalRound, match.Round)
	}
	if finalRound < 2 {
		return plannedMatches
	}
	finalIndex := -1
	semiFinalIndexByPosition := map[int]int{}
	for i, match := range plannedMatches {
		switch match.Round {
		case finalRound:
			finalIndex = i
		case finalRound - 1:
			if match.Status == MatchBye {
				return plannedMatches // no opponent for third place
			}
			semiFinalIndexByPosition[match.Position] = i
		}
	}

	// 2. Create the match and point the losers of the semi-finals to it
	thirdPlaceIndex := len(plannedMatches)
	thirdPlaceMatch := PlannedMatch{Stage: StageThirdPlace, Round: 1, Position: 0,
		TimeSlot: plannedMatches[finalIndex].TimeSlot, Status: MatchPending}
	if isThirdPlaceBeforeFinal {
		plannedMatches[finalIndex].TimeSlot++
	}
	for position, semiFinalIndex := range semiFinalIndexByPosition {
		plannedMatches[semiFinalIndex].LoserNext = &PlannedSlotRef{MatchIndex: thirdPlaceIndex, Slot: position + 1}
	}
	return append(plannedMatches, thirdPlaceMatch)
}

// buildEliminationPlan plans a knockout bracket in the stage stage from the finished
// first round firstRound (buildFirstRound or buildSeededFirstRound) for
// teamCount teams; round r lies in the time slot firstTimeSlot + r − 1. Shared
// by single elimination and the knockout stage after groups or Swiss rounds.
func buildEliminationPlan(firstRound [][2]*int64, teamCount int, stage string, firstTimeSlot int) []PlannedMatch {
	// 1. Create all rounds empty and remember the index of each match
	roundCount := RoundCount(teamCount)
	firstIndexOfRound := make([]int, roundCount+2) // index = round
	var plannedMatches []PlannedMatch
	for round := 1; round <= roundCount; round++ {
		firstIndexOfRound[round] = len(plannedMatches)
		for position := range bracketSize(teamCount) >> round {
			plannedMatches = append(plannedMatches, PlannedMatch{Stage: stage, Round: round, Position: position,
				TimeSlot: firstTimeSlot + round - 1, Status: MatchPending})
		}
	}

	// 2. References: the winner advances to (round+1, position/2)
	for i := range plannedMatches {
		match := &plannedMatches[i]
		if match.Round == roundCount {
			continue // final
		}
		nextRound, nextPosition, slot := nextSlot(match.Round, match.Position)
		match.WinnerNext = &PlannedSlotRef{MatchIndex: firstIndexOfRound[nextRound] + nextPosition, Slot: slot}
	}

	// 3. Fill round 1; bye winners advance right away
	for position, pair := range firstRound {
		match := &plannedMatches[firstIndexOfRound[1]+position]
		match.Team1ID, match.Team2ID = pair[0], pair[1]
		if match.Team2ID != nil {
			continue
		}
		match.Status = MatchBye
		match.WinnerTeamID = match.Team1ID
		if match.WinnerNext != nil {
			next := &plannedMatches[match.WinnerNext.MatchIndex]
			if match.WinnerNext.Slot == 1 {
				next.Team1ID = match.WinnerTeamID
			} else {
				next.Team2ID = match.WinnerTeamID
			}
		}
	}
	return plannedMatches
}

// BuildDoubleEliminationPlan plans double elimination with k winners' rounds
// (bracket size P = 2^k as in single elimination):
//   - Winners' bracket (winners) = single-elimination bracket from
//     buildEliminationPlan (byes in round 1 included, but without the third-place match –
//     here the losers' bracket takes its place); winner of the
//     winners' final → grand final, place 1.
//   - Losers' bracket (losers) with 2(k−1) rounds: round 1 pairs the losers of
//     winners' round 1 (match p: losers of matches 2p and 2p+1). Even round
//     2j: slot 1 = winner of round 2j−1 match p, slot 2 = loser of
//     winners' round j+1 in reverse order (match q → match n−1−q) –
//     so two teams do not meet again right away. Odd round 2j+1:
//     winners of matches 2p and 2p+1 of the previous round. Winner of the losers' final →
//     grand final, place 2.
//   - Grand final (grand_final, round 1) and rematch (round 2): winner →
//     rematch slot 1, loser → slot 2. Whether the rematch is needed
//     (bracket reset) is decided by the engine.
//
// For k = 1 (2 teams) there is no losers' bracket: the loser of the only
// winners' match goes directly into the grand final (place 2). Store.Start only allows
// double elimination from 3 teams; the generator can do it anyway.
//
// Time slots: winners' round 1 → 1, winners' round r ≥ 2 → 2(r−1),
// losers' round l → l+1, grand final → 2k, rematch → 2k+1. This way each round
// is played only once its feeder matches are done, and winners' and losers' brackets
// run in parallel. Dead slots in the losers' bracket (losers of a bye)
// are only resolved by the engine (ResolveAutomaticByes). Order of the list:
// winners' bracket, losers' bracket, grand final – depending on round and position.
//
// Round 1 is drawn with shuffle (buildFirstRound); BuildSeededDoubleEliminationPlan
// (seeding.go) builds the same plan from a seeded first round.
func BuildDoubleEliminationPlan(teamIDs []int64, shuffle func([]int64)) []PlannedMatch {
	return buildDoubleEliminationPlan(buildFirstRound(teamIDs, shuffle), len(teamIDs))
}

// buildDoubleEliminationPlan plans double elimination (see BuildDoubleEliminationPlan)
// from a finished first round of the winners' bracket for teamCount teams – drawn
// (buildFirstRound) or seeded (buildSeededFirstRound). The losers' bracket does not
// depend on where the byes lie: dead slots are resolved later by the engine
// (ResolveAutomaticByes) along the references.
func buildDoubleEliminationPlan(firstRound [][2]*int64, teamCount int) []PlannedMatch {
	// 1. Winners' bracket: the knockout bracket, only with another stage and time slot
	plannedMatches := buildEliminationPlan(firstRound, teamCount, StageBracket, 1)
	winnerRoundCount := RoundCount(teamCount)
	if winnerRoundCount == 0 {
		return nil
	}
	bracketSlotCount := bracketSize(teamCount)
	for i := range plannedMatches {
		plannedMatches[i].Stage = StageWinners
		plannedMatches[i].TimeSlot = winnersTimeSlot(plannedMatches[i].Round)
	}
	// First match of winners' round r: before it lie P/2 + P/4 + … = P − P/2^(r−1) matches
	winnersIndex := func(round, position int) int { return bracketSlotCount - bracketSlotCount>>(round-1) + position }

	// 2. Create the losers' bracket empty; round l has P / 2^(⌊(l+1)/2⌋+1) matches
	loserRoundCount := 2 * (winnerRoundCount - 1)
	firstIndexOfLoserRound := make([]int, loserRoundCount+2) // index = round
	for round := 1; round <= loserRoundCount; round++ {
		firstIndexOfLoserRound[round] = len(plannedMatches)
		for position := range bracketSlotCount >> ((round+1)/2 + 1) {
			plannedMatches = append(plannedMatches, PlannedMatch{Stage: StageLosers, Round: round, Position: position,
				TimeSlot: round + 1, Status: MatchPending})
		}
	}
	losersIndex := func(round, position int) int { return firstIndexOfLoserRound[round] + position }

	// 3. Grand final and rematch
	grandFinalIndex := len(plannedMatches)
	plannedMatches = append(plannedMatches,
		PlannedMatch{Stage: StageGrandFinal, Round: 1, TimeSlot: 2 * winnerRoundCount, Status: MatchPending},
		PlannedMatch{Stage: StageGrandFinal, Round: 2, TimeSlot: 2*winnerRoundCount + 1, Status: MatchPending})
	plannedMatches[grandFinalIndex].WinnerNext = &PlannedSlotRef{MatchIndex: grandFinalIndex + 1, Slot: 1}
	plannedMatches[grandFinalIndex].LoserNext = &PlannedSlotRef{MatchIndex: grandFinalIndex + 1, Slot: 2}

	// 4. References from the winners' bracket: the winner of the final goes into the grand final,
	// the loser of each round goes into the losers' bracket
	for round := 1; round <= winnerRoundCount; round++ {
		matchCount := bracketSlotCount >> round
		for position := range matchCount {
			match := &plannedMatches[winnersIndex(round, position)]
			if round == winnerRoundCount {
				match.WinnerNext = &PlannedSlotRef{MatchIndex: grandFinalIndex, Slot: 1}
			}
			switch {
			case winnerRoundCount == 1:
				match.LoserNext = &PlannedSlotRef{MatchIndex: grandFinalIndex, Slot: 2}
			case round == 1:
				match.LoserNext = &PlannedSlotRef{MatchIndex: losersIndex(1, position/2), Slot: position%2 + 1}
			default:
				// winners' round j+1 → losers' round 2j, reverse order
				match.LoserNext = &PlannedSlotRef{MatchIndex: losersIndex(2*(round-1), matchCount-1-position), Slot: 2}
			}
		}
	}

	// 5. References in the losers' bracket: odd round → same position in the next
	// (slot 1), even round → pairwise together, final → grand final
	for round := 1; round <= loserRoundCount; round++ {
		for position := range bracketSlotCount >> ((round+1)/2 + 1) {
			match := &plannedMatches[losersIndex(round, position)]
			switch {
			case round == loserRoundCount:
				match.WinnerNext = &PlannedSlotRef{MatchIndex: grandFinalIndex, Slot: 2}
			case round%2 == 1:
				match.WinnerNext = &PlannedSlotRef{MatchIndex: losersIndex(round+1, position), Slot: 1}
			default:
				match.WinnerNext = &PlannedSlotRef{MatchIndex: losersIndex(round+1, position/2), Slot: position%2 + 1}
			}
		}
	}
	return plannedMatches
}

// winnersTimeSlot returns the time slot of winners' round round in double
// elimination: round 1 → 1, then 2(r−1) – in between lies each time one
// round of the losers' bracket, which only plays losers against winners.
func winnersTimeSlot(round int) int {
	if round == 1 {
		return 1
	}
	return 2 * (round - 1)
}

// nextSlot returns where the winner of the match (round, position) advances to in a
// simple knockout bracket: match (round+1, position/2), slot 1 for an
// even position, slot 2 for an odd one. Only Start uses this to create the
// references (BuildSingleEliminationPlan) – afterwards the engine follows the
// saved references.
func nextSlot(round, position int) (nextRound, nextPosition, slot int) {
	return round + 1, position / 2, position%2 + 1
}
