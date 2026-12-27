// Database access for the group mode and the knockout stage after a
// preliminary stage: start the knockout stage (StartPlayoff – after groups as after
// Swiss rounds), read the groups of the teams and find the start of the next time slot.
//
// The group matches themselves are created by Store.Start (store_start.go); results go
// through applyMatchChange like any match (store_matches.go). StartPlayoff locks
// the tournament, computes the tables with competition.ComputeStandings
// (competition/standings.go) and inserts the knockout bracket like Start does with
// insertPlannedMatches – all in one transaction with a log entry.
// The Swiss system has its own part in store_swiss.go.

package tournaments

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/tournaments/competition"
)

// logActionPlayoffStarted is the log entry for "K.-o.-Runde gestartet".
const logActionPlayoffStarted = "playoff_started"

// ---------- Teams of the groups ----------

// standingsTeam is a team with group (0 in the Swiss system), draw number and
// disqualification, as the tables need them.
type standingsTeam struct {
	id             int64
	groupNumber    int
	seed           int
	isDisqualified bool
}

// loadGroupTeams reads all teams of the tournament with group (> 0), draw number and
// disqualification, ordered by group and draw number.
func loadGroupTeams(ctx context.Context, tx pgx.Tx, tournamentID int64) ([]standingsTeam, error) {
	rows, err := tx.Query(ctx, `SELECT id, group_number, COALESCE(seed, 0), is_disqualified FROM tournament_teams
		WHERE tournament_id = $1 AND group_number > 0 ORDER BY group_number, seed, id`, tournamentID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (standingsTeam, error) {
		var team standingsTeam
		err := row.Scan(&team.id, &team.groupNumber, &team.seed, &team.isDisqualified)
		return team, err
	})
}

// computeGroupStandings computes the table of each group (index = group − 1)
// from the group matches of the engine and the teams with their draw numbers.
func computeGroupStandings(state *competition.State, teams []standingsTeam) [][]competition.StandingRow {
	groupCount := 0
	for _, team := range teams {
		groupCount = max(groupCount, team.groupNumber)
	}
	groupStandings := make([][]competition.StandingRow, groupCount)
	for groupNumber := 1; groupNumber <= groupCount; groupNumber++ {
		var teamIDs []int64
		seeds, disqualifiedTeamIDs := map[int64]int{}, map[int64]bool{}
		for _, team := range teams {
			if team.groupNumber == groupNumber {
				teamIDs = append(teamIDs, team.id)
				seeds[team.id] = team.seed
				disqualifiedTeamIDs[team.id] = team.isDisqualified
			}
		}
		var groupMatches []competition.StandingsMatch
		for _, match := range state.Matches() {
			if match.Stage == competition.StageGroup && match.GroupNumber == groupNumber {
				groupMatches = append(groupMatches, match.AsStandingsMatch())
			}
		}
		groupStandings[groupNumber-1] = competition.ComputeStandings(groupMatches, teamIDs, seeds, disqualifiedTeamIDs, competition.StandingsGroup)
	}
	return groupStandings
}

// ---------- Start knockout stage ----------

// StartPlayoff starts the knockout stage after the preliminary stage: compute the tables,
// seed them, insert the bracket (stage playoff, competition.BuildPlayoffPlan) including its
// references and append its time slots.
//   - Group mode: the best advancing_per_group per group crosswise
//     (competition.PlayoffSeeding: A1, B1, …, A2, B2, …; not disqualified).
//   - Swiss system (only with playoff_team_count > 0): the best
//     playoff_team_count of the table, not disqualified, seeded by rank.
//
// Prerequisite: the tournament is running and all matches of the preliminary stage are
// decided (in the Swiss system also all rounds drawn) – so the orga can
// still correct beforehand. Errors: ErrTournamentNotFound,
// ErrTournamentCancelled, ErrNotStarted, ErrNoPlayoffStage (other mode
// or Swiss system without knockout stage), ErrPlayoffAlreadyStarted (also in a
// finished tournament), ErrStageNotFinished, ErrNotEnoughTeams (fewer than 2
// not disqualified advancing teams). actorUserID goes into the log.
func (s *Store) StartPlayoff(ctx context.Context, tournamentID, actorUserID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock and check
		tournament, err := lockStartedTournament(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		isSwiss := tournament.Version.Format == competition.FormatSwiss
		if tournament.Version.Format != competition.FormatGroups && (!isSwiss || tournament.Version.PlayoffTeamCount == 0) {
			return ErrNoPlayoffStage
		}
		actor, err := lockActor(ctx, tx, actorUserID)
		if err != nil {
			return err
		}
		state, err := loadBracketState(ctx, tx, tournament)
		if err != nil {
			return err
		}
		if err := checkPlayoffStart(tournament, state); err != nil {
			return err
		}

		// 2. Tables and seeding
		rankedTeamIDs, groupOfTeam, err := seedPlayoff(ctx, tx, tournament, state)
		if err != nil {
			return err
		}
		if len(rankedTeamIDs) < 2 {
			return ErrNotEnoughTeams
		}

		// 3. Plan the bracket after the last time slot, save it and append its time slots
		plannedMatches, err := insertPlayoff(ctx, tx, tournament, rankedTeamIDs, groupOfTeam)
		if err != nil {
			return err
		}

		// 4. Log with the pairings of the first knockout round. The third-place
		// match is also in round 1, but has no teams yet.
		var firstRoundMatches []competition.PlannedMatch
		for _, match := range plannedMatches {
			if match.Stage != competition.StageThirdPlace && match.Round == 1 {
				firstRoundMatches = append(firstRoundMatches, match)
			}
		}
		logPairings, err := loadLogPairings(ctx, tx, tournamentID, firstRoundMatches)
		if err != nil {
			return err
		}
		return insertLogEntry(ctx, tx, actor, logEntryInput{TournamentID: tournamentID, Action: logActionPlayoffStarted, Details: LogDetails{TeamCount: len(rankedTeamIDs), Pairings: logPairings}})
	})
}

// checkPlayoffStart checks whether the knockout stage of a started tournament that has one can begin: it has not begun
// yet (ErrPlayoffAlreadyStarted), and the preliminary stage is decided (ErrStageNotFinished).
func checkPlayoffStart(tournament Tournament, state *competition.State) error {
	for _, match := range state.Matches() {
		if match.Stage == competition.StagePlayoff {
			return ErrPlayoffAlreadyStarted
		}
	}
	if tournament.Status != StatusRunning {
		return ErrPlayoffAlreadyStarted // finished only works with a knockout stage
	}
	if tournament.Version.Format == competition.FormatSwiss && !state.IsSwissStageComplete(tournament.SwissRoundCount) {
		return ErrStageNotFinished
	}
	for _, match := range state.Matches() {
		if match.Stage == competition.StageGroup && !match.IsDecided() {
			return ErrStageNotFinished
		}
	}
	return nil
}

// seedPlayoff computes the tables of the preliminary stage and returns the advancing teams in the order of their seeding.
// groupOfTeam separates teams of the same group in the first round in group mode; in the Swiss system it stays empty.
func seedPlayoff(ctx context.Context, tx pgx.Tx, tournament Tournament, state *competition.State) (rankedTeamIDs []int64, groupOfTeam map[int64]int, err error) {
	if tournament.Version.Format == competition.FormatSwiss {
		teams, err := loadSwissTeams(ctx, tx, tournament.ID)
		if err != nil {
			return nil, nil, err
		}
		for _, row := range computeSwissStandings(state, teams) {
			if !row.IsDisqualified && len(rankedTeamIDs) < tournament.Version.PlayoffTeamCount {
				rankedTeamIDs = append(rankedTeamIDs, row.TeamID)
			}
		}
		return rankedTeamIDs, nil, nil
	}
	teams, err := loadGroupTeams(ctx, tx, tournament.ID)
	if err != nil {
		return nil, nil, err
	}
	groupOfTeam = make(map[int64]int, len(teams))
	for _, team := range teams {
		groupOfTeam[team.id] = team.groupNumber
	}
	return competition.PlayoffSeeding(computeGroupStandings(state, teams), tournament.Version.AdvancingPerGroup), groupOfTeam, nil
}

// insertPlayoff plans the knockout bracket after the last time slot, saves its matches and appends its time slots (start
// of the first round: loadNextTimeSlotStart). Returns the planned matches.
func insertPlayoff(ctx context.Context, tx pgx.Tx, tournament Tournament, rankedTeamIDs []int64, groupOfTeam map[int64]int) ([]competition.PlannedMatch, error) {
	lastTimeSlot, firstStartsAt, err := loadNextTimeSlotStart(ctx, tx, tournament)
	if err != nil {
		return nil, err
	}
	plannedMatches := competition.BuildPlayoffPlan(rankedTeamIDs, groupOfTeam, lastTimeSlot+1, tournament.Version.IsThirdPlaceBeforeFinal)
	if err := insertPlannedMatches(ctx, tx, tournament.ID, plannedMatches); err != nil {
		return nil, err
	}
	// As in Start: let the engine load the new matches and resolve the
	// byes. In a simple bracket they are already fixed (the plan sets
	// the bye winners in), but a place remains for all brackets.
	state, err := loadBracketState(ctx, tx, tournament)
	if err != nil {
		return nil, err
	}
	state.ResolveAutomaticByes()
	if err := saveBracketState(ctx, tx, state); err != nil {
		return nil, err
	}
	return plannedMatches, insertTimeSlotsOfPlan(ctx, tx, tournament, lastTimeSlot+1, firstStartsAt, plannedMatches)
}

// ---------- Time slots ----------

// loadNextTimeSlotStart returns the so far last time slot of the tournament and
// the start of the next: one round time (plus changeover time) after the start of
// the last (as planned) – or now, if that is later – moved behind any break it
// would reach into. The preliminary stage may have taken longer, and a round
// starting in the past helps nobody. For the knockout stage and every further
// Swiss round.
func loadNextTimeSlotStart(ctx context.Context, tx pgx.Tx, tournament Tournament) (lastTimeSlot int, nextStartsAt time.Time, err error) {
	var lastTimeSlotStartsAt time.Time
	err = tx.QueryRow(ctx, `SELECT time_slot, starts_at FROM tournament_time_slots WHERE tournament_id = $1
		ORDER BY time_slot DESC LIMIT 1`, tournament.ID).Scan(&lastTimeSlot, &lastTimeSlotStartsAt)
	if err != nil {
		return 0, time.Time{}, err
	}
	breaks, err := listBreaks(ctx, tx, tournament.ID)
	if err != nil {
		return 0, time.Time{}, err
	}
	nextStartsAt = tournament.Schedule(breaks).NextTimeSlotStart(lastTimeSlotStartsAt, time.Now().Truncate(time.Minute))
	return lastTimeSlot, nextStartsAt, nil
}
