// Database access for the Swiss system after the start: draw the next round
// (DrawNextSwissRound), read the teams with their draw numbers and
// compute the Swiss standings.
//
// Round 1 is created by Store.Start (store_start.go, startSwissStage); results go
// through applyMatchChange like any other match (store_matches.go). DrawNextSwissRound
// locks the tournament, computes the standings with competition.ComputeStandings
// (mode swiss), pairs with competition.PairSwissRound (competition/swiss.go)
// and inserts the matches like Start does with insertPlannedMatches – all in one
// transaction with a log entry. The knockout stage after that is started by StartPlayoff
// (store_groups.go).

package tournaments

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"respawn/internal/tournaments/competition"
)

// logActionSwissRoundDrawn is the log entry for "Schweizer Runde ausgelost".
const logActionSwissRoundDrawn = "swiss_round_drawn"

// ---------- Teams and standings ----------

// loadSwissTeams reads the teams that were there at the start (with draw number),
// including disqualification, ordered by draw number. Teams disqualified later stay in the
// standings (at the end); teams disqualified before the start have no draw number and are missing.
func loadSwissTeams(ctx context.Context, tx pgx.Tx, tournamentID int64) ([]standingsTeam, error) {
	rows, err := tx.Query(ctx, `SELECT id, COALESCE(seed, 0), is_disqualified FROM tournament_teams
		WHERE tournament_id = $1 AND seed IS NOT NULL ORDER BY seed, id`, tournamentID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (standingsTeam, error) {
		var team standingsTeam
		err := row.Scan(&team.id, &team.seed, &team.isDisqualified)
		return team, err
	})
}

// computeSwissStandings computes the Swiss standings from the Swiss matches
// of the engine and the teams with their draw numbers.
func computeSwissStandings(state *competition.State, teams []standingsTeam) []competition.StandingRow {
	teamIDs := make([]int64, 0, len(teams))
	seeds, disqualifiedTeamIDs := map[int64]int{}, map[int64]bool{}
	for _, team := range teams {
		teamIDs = append(teamIDs, team.id)
		seeds[team.id] = team.seed
		disqualifiedTeamIDs[team.id] = team.isDisqualified
	}
	return competition.ComputeStandings(state.SwissStandingsMatches(), teamIDs, seeds, disqualifiedTeamIDs, competition.StandingsSwiss)
}

// ---------- Next round ----------

// DrawNextSwissRound draws the next Swiss round: compute the standings
// (points, Buchholz, difference, draw number), then pair by them (competition.PairSwissRound: without
// repetition where possible; bye goes to the lowest-ranked team without a bye;
// disqualified teams are no longer considered), insert the matches (round and time slot + 1)
// and append the time slot (loadNextTimeSlotStart).
// Prerequisite: the tournament is running and all matches of the current round are
// decided. Errors: ErrTournamentNotFound, ErrTournamentCancelled,
// ErrNotStarted, ErrNoSwissRounds (other mode), ErrNoMoreRounds (all
// rounds drawn, also in a finished tournament), ErrStageNotFinished,
// ErrNotEnoughTeams (fewer than 2 teams not disqualified).
// actorUserID goes into the log.
func (s *Store) DrawNextSwissRound(ctx context.Context, tournamentID, actorUserID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock and check
		tournament, err := lockStartedTournament(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		if tournament.Version.Format != competition.FormatSwiss {
			return ErrNoSwissRounds
		}
		actor, err := lockActor(ctx, tx, actorUserID)
		if err != nil {
			return err
		}
		state, err := loadBracketState(ctx, tx, tournament)
		if err != nil {
			return err
		}
		currentRound := state.CurrentSwissRound()
		if currentRound >= tournament.SwissRoundCount || tournament.Status != StatusRunning {
			return ErrNoMoreRounds
		}
		if !state.AreSwissMatchesDecided() {
			return ErrStageNotFinished
		}

		// 2. Standings and pairings
		teams, err := loadSwissTeams(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		standings := computeSwissStandings(state, teams)
		eligibleCount := 0
		for _, row := range standings {
			if !row.IsDisqualified {
				eligibleCount++
			}
		}
		if eligibleCount < 2 {
			return ErrNotEnoughTeams
		}
		previousOpponents, hadBye := competition.SwissHistory(state.SwissStandingsMatches())
		pairs, byeTeamID := competition.PairSwissRound(standings, previousOpponents, hadBye)
		nextRound := currentRound + 1
		plannedMatches := competition.BuildSwissRoundPlan(pairs, byeTeamID, nextRound)

		// 3. Save matches and time slots. Time slot = round: before the
		// last Swiss round there is no knockout stage yet, so the last
		// time slot is always the current round.
		lastTimeSlot, startsAt, err := loadNextTimeSlotStart(ctx, tx, tournament)
		if err != nil {
			return err
		}
		if lastTimeSlot != currentRound {
			return fmt.Errorf("time slot %d does not fit Swiss round %d", lastTimeSlot, currentRound)
		}
		if err := insertPlannedMatches(ctx, tx, tournamentID, plannedMatches); err != nil {
			return err
		}
		if err := insertTimeSlot(ctx, tx, tournamentID, nextRound, startsAt); err != nil {
			return err
		}

		// 4. Log with the pairings
		logPairings, err := loadLogPairings(ctx, tx, tournamentID, plannedMatches)
		if err != nil {
			return err
		}
		roundParts := stageRoundParts(competition.StageSwiss, nextRound, tournament.SwissRoundCount)
		return insertLogEntry(ctx, tx, actor, logEntryInput{TournamentID: tournamentID, Action: logActionSwissRoundDrawn, Details: LogDetails{Round: &roundParts, Pairings: logPairings}})
	})
}
