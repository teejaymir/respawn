// Standings and group mode as pure functions without database: distributing teams
// into groups (AssignGroups), round-robin schedule
// (buildRoundRobin, BuildGroupStagePlan), standings with tie-breakers
// (ComputeStandings) and the knockout stage after that (PlayoffSeeding,
// buildSeededFirstRound, BuildPlayoffPlan).
//
// Interplay: Store.Start creates the group matches with BuildGroupStagePlan,
// Store.StartPlayoff computes the standings with ComputeStandings, sets the seeding
// with PlayoffSeeding and builds the knockout bracket (stage playoff) with BuildPlayoffPlan,
// which the engine (bracket_engine.go) then plays like any bracket via its references.
// The display (tournaments/stage_view.go) uses the same ComputeStandings – so
// the page shows exactly the standings the seeding is based on.

package competition

import "sort"

// ---------- Groups and schedule ----------

// AssignGroups shuffles the teams with shuffle (nil = do not shuffle) and distributes
// them in turn across ⌈n / groupSize⌉ groups – so the groups differ in size by
// at most one team (7 teams with 4 → 4 + 3). Group i of the list is
// group i+1 (A, B, …).
func AssignGroups(teamIDs []int64, groupSize int, shuffle func([]int64)) [][]int64 {
	if len(teamIDs) == 0 || groupSize < 1 {
		return nil
	}
	shuffledTeamIDs := append([]int64(nil), teamIDs...)
	if shuffle != nil {
		shuffle(shuffledTeamIDs)
	}
	groupCount := (len(shuffledTeamIDs) + groupSize - 1) / groupSize
	groups := make([][]int64, groupCount)
	for i, teamID := range shuffledTeamIDs {
		groups[i%groupCount] = append(groups[i%groupCount], teamID)
	}
	return groups
}

// CanFormGroups reports whether teamCount teams are enough for the group mode (see
// the plan "Mindestzahl"): at least 2 teams advance in total (groups ×
// advancing teams ≥ 2), and even the smallest group has more teams than
// advance – otherwise there would be groups without elimination.
func CanFormGroups(teamCount, groupSize, advancingPerGroup int) bool {
	if teamCount < 2 || groupSize < 1 {
		return false
	}
	groupCount := (teamCount + groupSize - 1) / groupSize
	smallestGroupSize := teamCount / groupCount
	return groupCount*advancingPerGroup >= 2 && smallestGroupSize > advancingPerGroup
}

// buildRoundRobin plans "everyone against everyone" using the circle method: the
// first team stays fixed, the others move one place further around the circle each round;
// slot i is paired with slot n−1−i. With an odd number a placeholder is added –
// whoever meets it has a free round (no match).
// Result: n−1 rounds (n even) or n rounds (n odd), each pairing
// exactly once. The fixed team alternates between team 1 and team 2 each round,
// so that it is not always named first.
func buildRoundRobin(teamIDs []int64) [][][2]int64 {
	if len(teamIDs) < 2 {
		return nil
	}
	// Placeholder for "free": -1 is never a team ID (IDs are positive)
	const restingPlaceholder = int64(-1)
	circle := append([]int64(nil), teamIDs...)
	if len(circle)%2 == 1 {
		circle = append(circle, restingPlaceholder)
	}
	circleSize := len(circle)
	rounds := make([][][2]int64, circleSize-1)
	for round := range rounds {
		for i := range circleSize / 2 {
			first, second := circle[i], circle[circleSize-1-i]
			if first == restingPlaceholder || second == restingPlaceholder {
				continue
			}
			if i == 0 && round%2 == 1 {
				first, second = second, first
			}
			rounds[round] = append(rounds[round], [2]int64{first, second})
		}
		// Rotate on: slot 0 stays, the last one moves to slot 1
		last := circle[circleSize-1]
		copy(circle[2:], circle[1:circleSize-1])
		circle[1] = last
	}
	return rounds
}

// BuildGroupStagePlan plans the group matches (stage group): for each group
// (number = index + 1) the schedule from buildRoundRobin, round = circle round,
// time slot = round – all groups play their round r at the same time.
// Group matches have no references: winners do not advance, only the
// standings count. Order of the list: by group, round, position.
func BuildGroupStagePlan(groups [][]int64) []PlannedMatch {
	var plannedMatches []PlannedMatch
	for groupIndex, groupTeamIDs := range groups {
		for roundIndex, pairs := range buildRoundRobin(groupTeamIDs) {
			for position, pair := range pairs {
				team1ID, team2ID := pair[0], pair[1]
				plannedMatches = append(plannedMatches, PlannedMatch{Stage: StageGroup, GroupNumber: groupIndex + 1,
					Round: roundIndex + 1, Position: position, TimeSlot: roundIndex + 1,
					Team1ID: &team1ID, Team2ID: &team2ID, Status: MatchPending})
			}
		}
	}
	return plannedMatches
}

// ---------- Standings ----------

// Modes of ComputeStandings: they differ in the tie-breakers and
// in how byes count.
const (
	StandingsGroup = "group" // groups: points, head-to-head, difference, scored points, lot
	StandingsSwiss = "swiss" // Swiss system: points, Buchholz, difference, lot (section 5)
)

// Points in standings per match.
const (
	pointsForWin  = 3
	pointsForDraw = 1
)

// StandingsMatch is a match, as ComputeStandings needs it – built the same way
// from the engine (Match.AsStandingsMatch) and from the display in tournaments.
type StandingsMatch struct {
	Team1ID, Team2ID *int64
	Score1, Score2   *int
	WinnerTeamID     *int64
	Status           string
}

// StandingRow is a row of a standings table.
type StandingRow struct {
	TeamID          int64
	Rank            int // 1 = first place
	Seed            int // seed from the start (last tie-breaker)
	Played          int // counted matches
	Wins            int
	Draws           int
	Losses          int
	Points          int // win 3, draw 1, loss 0
	ScoredPoints    int // points scored from the results (walkover counts 0)
	ConcededPoints  int
	PointDifference int
	Buchholz        int // Swiss system: sum of the points of the opponents
	IsDisqualified  bool
}

// ComputeStandings computes the standings of the teams teamIDs from matches. Counted are
// decided matches with two teams: confirmed (result or draw without a winner)
// and walkover (win without points in the result).
// Byes do not count in group mode (there are none there), in the Swiss
// system as a win without points in the result. Order per mode:
//   - group: points, head-to-head (points only from the matches among the teams
//     on equal points), point difference, scored points, lot;
//   - swiss: points, Buchholz (byes do not count for it), point difference, lot.
//
// Disqualified teams are at the end (among themselves by the same rules).
// If a team is missing from seeds → seed 0 (before all others; only occurs without a start).
func ComputeStandings(matches []StandingsMatch, teamIDs []int64, seeds map[int64]int,
	disqualifiedTeamIDs map[int64]bool, mode string) []StandingRow {
	// 1. Create the rows and evaluate each match once
	rowOf := map[int64]*StandingRow{}
	rows := make([]*StandingRow, 0, len(teamIDs))
	for _, teamID := range teamIDs {
		row := &StandingRow{TeamID: teamID, Seed: seeds[teamID], IsDisqualified: disqualifiedTeamIDs[teamID]}
		rowOf[teamID] = row
		rows = append(rows, row)
	}
	opponentsOf := map[int64][]int64{} // for Buchholz
	for _, match := range matches {
		if match.Status == MatchBye && mode == StandingsSwiss && match.WinnerTeamID != nil {
			if row := rowOf[*match.WinnerTeamID]; row != nil {
				row.Played++
				row.Wins++
				row.Points += pointsForWin
			}
			continue
		}
		team1, team2, isCounted := countedTeams(match, rowOf)
		if !isCounted {
			continue
		}
		addMatchToRows(match, team1, team2)
		opponentsOf[team1.TeamID] = append(opponentsOf[team1.TeamID], team2.TeamID)
		opponentsOf[team2.TeamID] = append(opponentsOf[team2.TeamID], team1.TeamID)
	}
	for _, row := range rows {
		row.PointDifference = row.ScoredPoints - row.ConcededPoints
		for _, opponentID := range opponentsOf[row.TeamID] {
			row.Buchholz += rowOf[opponentID].Points
		}
	}

	// 2. Head-to-head: points only from matches among teams with equal points
	headToHeadPoints := map[int64]int{}
	if mode == StandingsGroup {
		headToHeadPoints = computeHeadToHeadPoints(matches, rowOf)
	}

	// 3. Sort: disqualified to the end, then the tie-breakers of the mode
	sort.SliceStable(rows, func(i, j int) bool {
		first, second := rows[i], rows[j]
		if first.IsDisqualified != second.IsDisqualified {
			return !first.IsDisqualified
		}
		if first.Points != second.Points {
			return first.Points > second.Points
		}
		switch mode {
		case StandingsSwiss:
			if first.Buchholz != second.Buchholz {
				return first.Buchholz > second.Buchholz
			}
			if first.PointDifference != second.PointDifference {
				return first.PointDifference > second.PointDifference
			}
		default:
			if headToHeadPoints[first.TeamID] != headToHeadPoints[second.TeamID] {
				return headToHeadPoints[first.TeamID] > headToHeadPoints[second.TeamID]
			}
			if first.PointDifference != second.PointDifference {
				return first.PointDifference > second.PointDifference
			}
			if first.ScoredPoints != second.ScoredPoints {
				return first.ScoredPoints > second.ScoredPoints
			}
		}
		return first.Seed < second.Seed
	})

	// 4. Assign ranks – each place individually, the lot separates every tie
	standings := make([]StandingRow, len(rows))
	for i, row := range rows {
		row.Rank = i + 1
		standings[i] = *row
	}
	return standings
}

// countedTeams returns the rows of both teams if the match counts in the standings:
// confirmed or walkover, both teams in this table. Reported
// matches do not count (the orga has not confirmed them yet).
func countedTeams(match StandingsMatch, rowOf map[int64]*StandingRow) (team1, team2 *StandingRow, isCounted bool) {
	if match.Status != MatchConfirmed && match.Status != MatchWalkover {
		return nil, nil, false
	}
	if match.Team1ID == nil || match.Team2ID == nil {
		return nil, nil, false
	}
	team1, team2 = rowOf[*match.Team1ID], rowOf[*match.Team2ID]
	return team1, team2, team1 != nil && team2 != nil
}

// addMatchToRows enters a counted match into the two rows: win,
// loss or draw (no winner) and – if it has a result – scored and conceded
// points. A walkover has no result.
func addMatchToRows(match StandingsMatch, team1, team2 *StandingRow) {
	team1.Played++
	team2.Played++
	switch {
	case match.WinnerTeamID == nil:
		team1.Draws++
		team2.Draws++
		team1.Points += pointsForDraw
		team2.Points += pointsForDraw
	case *match.WinnerTeamID == team1.TeamID:
		team1.Wins++
		team2.Losses++
		team1.Points += pointsForWin
	default:
		team2.Wins++
		team1.Losses++
		team2.Points += pointsForWin
	}
	if match.Score1 != nil && match.Score2 != nil {
		team1.ScoredPoints += *match.Score1
		team1.ConcededPoints += *match.Score2
		team2.ScoredPoints += *match.Score2
		team2.ConcededPoints += *match.Score1
	}
}

// computeHeadToHeadPoints returns per team the points from the matches against
// teams with the same number of points (the "head-to-head", points only). With
// more than two teams on equal points, this is the small table among them.
func computeHeadToHeadPoints(matches []StandingsMatch, rowOf map[int64]*StandingRow) map[int64]int {
	headToHeadPoints := map[int64]int{}
	for _, match := range matches {
		team1, team2, isCounted := countedTeams(match, rowOf)
		if !isCounted || team1.Points != team2.Points {
			continue
		}
		switch {
		case match.WinnerTeamID == nil:
			headToHeadPoints[team1.TeamID] += pointsForDraw
			headToHeadPoints[team2.TeamID] += pointsForDraw
		case *match.WinnerTeamID == team1.TeamID:
			headToHeadPoints[team1.TeamID] += pointsForWin
		default:
			headToHeadPoints[team2.TeamID] += pointsForWin
		}
	}
	return headToHeadPoints
}

// ---------- Knockout stage ----------

// PlayoffSeeding returns the ranking for the knockout stage from the standings
// of the groups (index = group − 1): first all group winners in group
// order (A1, B1, C1, …), then all second places (A2, B2, …) and so on up to
// advancingPerGroup. Disqualified teams are skipped – nobody moves up for them;
// they are at the end of the standings anyway.
func PlayoffSeeding(groupStandings [][]StandingRow, advancingPerGroup int) []int64 {
	qualifiedPerGroup := make([][]int64, len(groupStandings))
	for groupIndex, standings := range groupStandings {
		for _, row := range standings {
			if !row.IsDisqualified && len(qualifiedPerGroup[groupIndex]) < advancingPerGroup {
				qualifiedPerGroup[groupIndex] = append(qualifiedPerGroup[groupIndex], row.TeamID)
			}
		}
	}
	var rankedTeamIDs []int64
	for rank := range advancingPerGroup {
		for _, qualified := range qualifiedPerGroup {
			if rank < len(qualified) {
				rankedTeamIDs = append(rankedTeamIDs, qualified[rank])
			}
		}
	}
	return rankedTeamIDs
}

// seedingOrder returns the standard seeding order of a bracket of size
// bracketSize (power of two): each two consecutive entries form a
// match of the first round; for 8: 1–8, 4–5, 2–7, 3–6. Recursive: the order for
// 2k is derived from that for k by giving each seed s the opponent 2k+1−s.
// This way the best teams meet late (1 and 2 at the earliest in the final).
func seedingOrder(bracketSize int) []int {
	order := []int{1}
	for size := 2; size <= bracketSize; size *= 2 {
		next := make([]int, 0, size)
		for _, seed := range order {
			next = append(next, seed, size+1-seed)
		}
		order = next
	}
	return order
}

// buildSeededFirstRound builds the first round of a bracket from the ranking
// rankedTeamIDs (index 0 = seed 1) according to seedingOrder. Seeds above the
// number of teams are byes (team 2 empty) – they always meet the best teams,
// because the opponent of seed s is P+1−s. Team 1 is always the better
// seed and therefore never empty.
func buildSeededFirstRound(rankedTeamIDs []int64) [][2]*int64 {
	teamCount := len(rankedTeamIDs)
	if teamCount < 2 {
		return nil
	}
	order := seedingOrder(bracketSize(teamCount))
	pairs := make([][2]*int64, len(order)/2)
	for i := range pairs {
		for slot, seed := range order[2*i : 2*i+2] {
			if seed <= teamCount {
				pairs[i][slot] = &rankedTeamIDs[seed-1]
			}
		}
	}
	return pairs
}

// BuildPlayoffPlan plans the knockout stage (stage playoff) from the ranking:
// single-elimination bracket with references, first round via
// buildSeededFirstRound (byes to the best teams, with the winner already in the
// follow-up match), time slots from firstTimeSlot following the preliminary round.
// groupOfTeam (team ID → group; nil without groups, e.g. after Swiss
// rounds) separates teams of the same group in the first round
// (separateSameGroupPairs). As in single elimination there is a third-place match
// at the end of the list (addThirdPlaceMatch; isThirdPlaceBeforeFinal decides
// whether it takes place before the final or at the same time as it).
func BuildPlayoffPlan(rankedTeamIDs []int64, groupOfTeam map[int64]int, firstTimeSlot int, isThirdPlaceBeforeFinal bool) []PlannedMatch {
	firstRound := buildSeededFirstRound(rankedTeamIDs)
	separateSameGroupPairs(firstRound, groupOfTeam)
	plannedMatches := buildEliminationPlan(firstRound, len(rankedTeamIDs), StagePlayoff, firstTimeSlot)
	return addThirdPlaceMatch(plannedMatches, isThirdPlaceBeforeFinal)
}

// separateSameGroupPairs ensures that in the first knockout round no
// two teams of the same group meet. The ranking A1, B1, …,
// A2, B2, … achieves this alone only with 2 and 4 groups; with 3 groups with 2
// advancing teams each, the standard order would otherwise put C1 against C2. For such
// a match the worse seeded team (slot 2) is swapped with the slot 2 of the nearest
// match where both matches are then mixed – so the best teams stay in their
// places and the seeding changes only
// slightly. If there is no such swap (e.g. only one group), the
// match stays as it is. Bye matches (slot 2 empty) do not swap.
func separateSameGroupPairs(pairs [][2]*int64, groupOfTeam map[int64]int) {
	if len(groupOfTeam) == 0 {
		return
	}
	isSameGroupPair := func(pair [2]*int64) bool {
		return pair[0] != nil && pair[1] != nil && groupOfTeam[*pair[0]] == groupOfTeam[*pair[1]]
	}
	for i := range pairs {
		if !isSameGroupPair(pairs[i]) {
			continue
		}
		// Candidates by distance from match i: first the neighbours, then further away
		for distance := 1; distance < len(pairs); distance++ {
			isSwapped := false
			for _, j := range []int{i - distance, i + distance} {
				if j < 0 || j >= len(pairs) || pairs[j][1] == nil {
					continue
				}
				pairs[i][1], pairs[j][1] = pairs[j][1], pairs[i][1]
				if !isSameGroupPair(pairs[i]) && !isSameGroupPair(pairs[j]) {
					isSwapped = true
					break
				}
				pairs[i][1], pairs[j][1] = pairs[j][1], pairs[i][1] // swap back
			}
			if isSwapped {
				break
			}
		}
	}
}
