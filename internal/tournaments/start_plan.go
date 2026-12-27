// Planning the start of a tournament in memory – shared by the real start (Store.Start,
// store_start.go) and the preview of the seeding list (admin_seeding.go). Both call
// the same planStart, so the preview shows exactly the structure the start creates:
// the seeded teams are on the same places, only the drawn rest can differ.
//
// Without seeded teams planStart calls the random generators the start has always used
// (BuildSingleEliminationPlan, BuildDoubleEliminationPlan, AssignGroups,
// PairSwissFirstRound) with the ranking that DrawRanking has already shuffled – the
// result is the same as before the seeding list existed.

package tournaments

import "respawn/internal/tournaments/competition"

// startPlan is the start of a tournament planned in memory: the matches and what the
// start stores on the teams and the tournament.
type startPlan struct {
	Matches []competition.PlannedMatch
	// RankedTeamIDs is the order of the draw: the seeded teams first, then the drawn
	// rest. Group mode and Swiss system store index+1 as draw number (seed, last
	// tie-break of the tables).
	RankedTeamIDs []int64
	SeededCount   int       // the first SeededCount of RankedTeamIDs are seeded
	Groups        [][]int64 // group mode: the teams per group (index 0 = group A), otherwise nil
	// SwissRoundCount is the number of Swiss rounds fixed at the start, otherwise 0
	SwissRoundCount int
}

// checkStartTeamCount checks whether teamCount complete teams are enough for the mode
// of the version. Errors: ErrNotEnoughTeams, ErrNotEnoughTeamsForDoubleElimination,
// ErrNotEnoughTeamsForGroups, ErrNotEnoughTeamsForSwiss, ErrNotEnoughTeamsForPlayoff –
// the start reports them, the preview shows the same text instead of a bracket.
func checkStartTeamCount(version TemplateVersion, teamCount int) error {
	switch {
	case teamCount < 2:
		return ErrNotEnoughTeams
	case version.Format == competition.FormatDoubleElimination && teamCount < 3:
		return ErrNotEnoughTeamsForDoubleElimination
	case version.Format == competition.FormatGroups &&
		!competition.CanFormGroups(teamCount, version.GroupSize, version.AdvancingPerGroup):
		return ErrNotEnoughTeamsForGroups
	case version.Format == competition.FormatSwiss && teamCount < 4:
		return ErrNotEnoughTeamsForSwiss
	// More knockout teams than there are would not give a sensible bracket – better
	// report it at the start than only after all Swiss rounds.
	case version.Format == competition.FormatSwiss && version.PlayoffTeamCount > teamCount:
		return ErrNotEnoughTeamsForPlayoff
	}
	return nil
}

// planStart plans the start for the teams teamIDs (complete, not disqualified) and the
// seeding list seededTeamIDs (in order; teams that do not take part are skipped):
// DrawRanking puts the seeded teams first and shuffles the rest with shuffle (nil = keep
// the order, as in the preview). Then per mode:
//   - Single or double elimination: with seeded teams standard seeding
//     (BuildSeededSingleEliminationPlan, BuildSeededDoubleEliminationPlan), otherwise the
//     drawn bracket as before.
//   - Group mode: with seeded teams snake order over the groups (AssignSeededGroups),
//     otherwise dealt in turn (AssignGroups); then the group matches.
//   - Swiss system: number of rounds and round 1 – with seeded teams top half against
//     bottom half (PairSwissSeededFirstRound), otherwise in pairs of the drawn order.
//
// Highscore has no matches; Store.Start handles it before. The caller has checked
// the team count with checkStartTeamCount.
func planStart(version TemplateVersion, teamIDs, seededTeamIDs []int64, shuffle func([]int64)) startPlan {
	rankedTeamIDs, seededCount := competition.DrawRanking(teamIDs, seededTeamIDs, shuffle)
	plan := startPlan{RankedTeamIDs: rankedTeamIDs, SeededCount: seededCount}
	isSeeded := seededCount > 0
	switch version.Format {
	case competition.FormatDoubleElimination:
		if isSeeded {
			plan.Matches = competition.BuildSeededDoubleEliminationPlan(rankedTeamIDs)
		} else {
			plan.Matches = competition.BuildDoubleEliminationPlan(rankedTeamIDs, nil)
		}
	case competition.FormatGroups:
		if isSeeded {
			plan.Groups = competition.AssignSeededGroups(rankedTeamIDs, version.GroupSize)
		} else {
			plan.Groups = competition.AssignGroups(rankedTeamIDs, version.GroupSize, nil)
		}
		plan.Matches = competition.BuildGroupStagePlan(plan.Groups)
	case competition.FormatSwiss:
		plan.SwissRoundCount = competition.SwissRoundCount(len(rankedTeamIDs), version.SwissRoundCount)
		var pairs [][2]int64
		var byeTeamID *int64
		if isSeeded {
			pairs, byeTeamID = competition.PairSwissSeededFirstRound(rankedTeamIDs)
		} else {
			pairs, byeTeamID = competition.PairSwissFirstRound(rankedTeamIDs)
		}
		plan.Matches = competition.BuildSwissRoundPlan(pairs, byeTeamID, 1)
	default:
		if isSeeded {
			plan.Matches = competition.BuildSeededSingleEliminationPlan(rankedTeamIDs, version.IsThirdPlaceBeforeFinal)
		} else {
			plan.Matches = competition.BuildSingleEliminationPlan(rankedTeamIDs, nil, version.IsThirdPlaceBeforeFinal)
		}
	}
	return plan
}

// SeededTeamIDs returns the seeded teams of the plan in their order (for the log).
func (plan startPlan) SeededTeamIDs() []int64 {
	return plan.RankedTeamIDs[:plan.SeededCount]
}
