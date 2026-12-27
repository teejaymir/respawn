// Seeding before the start: the orga ranks the strongest teams (seeding list), the
// start places them by fixed rules and draws only the rest.
//
//   - DrawRanking puts the seeded teams first and shuffles the others behind them –
//     the only place where the start draws.
//   - Knockout brackets (single and double elimination) use the standard seeding
//     (buildSeededFirstRound, standings.go): 1 and 2 meet at the earliest in the final,
//     1–4 at the earliest in the semi-finals, byes go to the best ranks first.
//   - Group mode spreads the ranking in snake order over the groups
//     (AssignSeededGroups): the first G ranks land in G different groups.
//   - The Swiss system pairs round 1 top half against bottom half
//     (PairSwissSeededFirstRound), so seeded teams do not meet each other early.
//
// Without seeded teams the store keeps using the random generators (BuildSingleEliminationPlan,
// AssignGroups, PairSwissFirstRound); see tournaments/start_plan.go.

package competition

// DrawRanking returns the order in which the start places the teams: first the
// seeded teams in the order of seededTeamIDs, then all other teams of teamIDs
// in the order after shuffle (nil = keep the order of teamIDs). Seeded IDs that
// are not in teamIDs (removed, incomplete or disqualified teams) and repeated IDs
// are dropped, so the remaining seeded teams move up. seededCount is the number of
// seeded teams at the front of the ranking. teamIDs stays unchanged.
func DrawRanking(teamIDs, seededTeamIDs []int64, shuffle func([]int64)) (rankedTeamIDs []int64, seededCount int) {
	isTakingPart := make(map[int64]bool, len(teamIDs))
	for _, teamID := range teamIDs {
		isTakingPart[teamID] = true
	}
	rankedTeamIDs = make([]int64, 0, len(teamIDs))
	isSeeded := map[int64]bool{}
	for _, teamID := range seededTeamIDs {
		if isTakingPart[teamID] && !isSeeded[teamID] {
			isSeeded[teamID] = true
			rankedTeamIDs = append(rankedTeamIDs, teamID)
		}
	}
	seededCount = len(rankedTeamIDs)

	// The rest is shuffled in its own slice: shuffle must not move the seeded teams
	drawnTeamIDs := make([]int64, 0, len(teamIDs)-seededCount)
	for _, teamID := range teamIDs {
		if !isSeeded[teamID] {
			drawnTeamIDs = append(drawnTeamIDs, teamID)
		}
	}
	if shuffle != nil {
		shuffle(drawnTeamIDs)
	}
	return append(rankedTeamIDs, drawnTeamIDs...), seededCount
}

// BuildSeededSingleEliminationPlan plans a knockout bracket like
// BuildSingleEliminationPlan, but round 1 follows the ranking (index 0 = rank 1)
// in standard seeding order instead of a draw: rank s meets rank P+1−s, byes go to
// ranks 1, 2, … – see buildSeededFirstRound.
func BuildSeededSingleEliminationPlan(rankedTeamIDs []int64, isThirdPlaceBeforeFinal bool) []PlannedMatch {
	plannedMatches := buildEliminationPlan(buildSeededFirstRound(rankedTeamIDs), len(rankedTeamIDs), StageBracket, 1)
	return addThirdPlaceMatch(plannedMatches, isThirdPlaceBeforeFinal)
}

// BuildSeededDoubleEliminationPlan plans double elimination like
// BuildDoubleEliminationPlan, but the first round of the winners' bracket follows the
// ranking in standard seeding order (buildSeededFirstRound). 1 and 2 meet at the
// earliest in the winners' final; via the losers' bracket they can meet earlier – that is
// the nature of the mode.
func BuildSeededDoubleEliminationPlan(rankedTeamIDs []int64) []PlannedMatch {
	return buildDoubleEliminationPlan(buildSeededFirstRound(rankedTeamIDs), len(rankedTeamIDs))
}

// AssignSeededGroups distributes the ranking (index 0 = rank 1) over ⌈n / groupSize⌉
// groups in snake order: rank 1 → A, 2 → B, …, G → last group, G+1 → last group again
// and back to A, and so on. The group sizes are exactly those of AssignGroups (the
// first n mod G groups get one team more); a group that is already full is skipped.
// This way ranks 1…G land in G different groups and the strength of the groups evens
// out. The drawn rest of the ranking follows the same path – it is random anyway.
// Group i of the list is group i+1 (A, B, …).
func AssignSeededGroups(rankedTeamIDs []int64, groupSize int) [][]int64 {
	teamCount := len(rankedTeamIDs)
	if teamCount == 0 || groupSize < 1 {
		return nil
	}
	groupCount := (teamCount + groupSize - 1) / groupSize
	groups := make([][]int64, groupCount)
	capacities := make([]int, groupCount)
	for i := range capacities {
		capacities[i] = teamCount / groupCount
		if i < teamCount%groupCount {
			capacities[i]++
		}
	}

	// Walk the snake A…Z, Z…A, A…Z …; the capacities add up to teamCount, so a
	// group with room always follows within one lap there and back.
	step := 0
	for _, teamID := range rankedTeamIDs {
		for {
			groupIndex := snakeGroupIndex(step, groupCount)
			step++
			if len(groups[groupIndex]) < capacities[groupIndex] {
				groups[groupIndex] = append(groups[groupIndex], teamID)
				break
			}
		}
	}
	return groups
}

// snakeGroupIndex returns the group (0-based) of the step-th place in snake order
// over groupCount groups: forwards on even laps, backwards on odd ones.
func snakeGroupIndex(step, groupCount int) int {
	lap, offset := step/groupCount, step%groupCount
	if lap%2 == 1 {
		return groupCount - 1 - offset
	}
	return offset
}

// PairSwissSeededFirstRound pairs the first Swiss round from the ranking (index 0 =
// rank 1): top half against bottom half, rank i against rank i + n/2 – so the seeded
// teams at the front do not meet each other in round 1. With an odd number the
// last-ranked team gets the bye. Same return values as PairSwissFirstRound.
func PairSwissSeededFirstRound(rankedTeamIDs []int64) (pairs [][2]int64, byeTeamID *int64) {
	half := len(rankedTeamIDs) / 2
	for i := range half {
		pairs = append(pairs, [2]int64{rankedTeamIDs[i], rankedTeamIDs[i+half]})
	}
	if len(rankedTeamIDs)%2 == 1 {
		lastTeamID := rankedTeamIDs[len(rankedTeamIDs)-1]
		byeTeamID = &lastTeamID
	}
	return pairs, byeTeamID
}
