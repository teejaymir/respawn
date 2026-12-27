// The bracket between database and engine: load the matches of a tournament into the
// engine (competition/bracket_engine.go), write the changed ones back and derive from
// them whether the tournament is finished. Everything that draws, plays or changes a
// bracket goes through here. loadTeamLabels names the teams for the log.

package tournaments

import (
	"context"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
	"respawn/internal/tournaments/competition"
)

// loadBracketState loads all matches of a tournament with references and the IDs
// of the disqualified teams into the state of the engine; whether draws are
// allowed comes from the template version of the tournament. Before a change, call
// it only under the tournament lock, so that nobody changes the matches between
// loading and saving; for reading alone the pool is enough (ListSwappableTeams).
func loadBracketState(ctx context.Context, connection database.Querier, tournament Tournament) (*competition.State, error) {
	rows, err := connection.Query(ctx, `
		SELECT id, stage, group_number, round, position, time_slot,
			winner_next_match_id, winner_next_slot, loser_next_match_id, loser_next_slot,
			team1_id, team2_id, winner_team_id, score1, score2, status, reported_by_user_id, reported_at
		FROM tournament_matches WHERE tournament_id = $1`, tournament.ID)
	if err != nil {
		return nil, err
	}
	matches, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (competition.Match, error) {
		var match competition.Match
		var winnerNextMatchID, loserNextMatchID *int64
		var winnerNextSlot, loserNextSlot *int
		err := row.Scan(&match.ID, &match.Stage, &match.GroupNumber, &match.Round, &match.Position, &match.TimeSlot,
			&winnerNextMatchID, &winnerNextSlot, &loserNextMatchID, &loserNextSlot,
			&match.Team1ID, &match.Team2ID, &match.WinnerID,
			&match.Score1, &match.Score2, &match.Status, &match.ReportedByUserID, &match.ReportedAt)
		match.WinnerNext = newSlotRef(winnerNextMatchID, winnerNextSlot)
		match.LoserNext = newSlotRef(loserNextMatchID, loserNextSlot)
		return match, err
	})
	if err != nil {
		return nil, err
	}
	rows, err = connection.Query(ctx, `SELECT id FROM tournament_teams WHERE tournament_id = $1 AND is_disqualified`, tournament.ID)
	if err != nil {
		return nil, err
	}
	disqualifiedTeamIDs, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, err
	}
	return competition.NewState(matches, disqualifiedTeamIDs, tournament.Version.AllowsDraws), nil
}

// newSlotRef builds a reference from the nullable columns …_next_match_id and
// …_next_slot (a check in the migration ensures that both are set together);
// nil = no follow-up match.
func newSlotRef(matchID *int64, slot *int) *competition.SlotRef {
	if matchID == nil || slot == nil {
		return nil
	}
	return &competition.SlotRef{MatchID: *matchID, Slot: *slot}
}

// saveBracketState writes back the matches changed by the operation –
// all mutable columns, because the engine can set any of them.
// Stage, round, time slot and references are not changed by any operation; they stay.
func saveBracketState(ctx context.Context, tx pgx.Tx, state *competition.State) error {
	for _, match := range state.ChangedMatches() {
		_, err := tx.Exec(ctx, `
			UPDATE tournament_matches SET team1_id = $2, team2_id = $3, winner_team_id = $4, score1 = $5, score2 = $6,
				status = $7, reported_by_user_id = $8, reported_at = $9
			WHERE id = $1`, match.ID, match.Team1ID, match.Team2ID, match.WinnerID, match.Score1, match.Score2,
			match.Status, match.ReportedByUserID, match.ReportedAt)
		if err != nil {
			return err
		}
	}
	return nil
}

// syncFinishedStatus saves the status finishedStatusOf derives from the bracket,
// if it changed. isFinished reports whether this change has finished the tournament
// (false if it was finished before).
func syncFinishedStatus(ctx context.Context, tx pgx.Tx, tournament Tournament, state *competition.State) (isFinished bool, err error) {
	newStatus := finishedStatusOf(tournament, state)
	if newStatus == tournament.Status {
		return false, nil
	}
	_, err = tx.Exec(ctx, `UPDATE tournaments SET status = $2 WHERE id = $1`, tournament.ID, newStatus)
	return newStatus == StatusFinished, err
}

// finishedStatusOf derives the tournament status from the bracket
// (competition.State.IsFinished): the winner is fixed and the match for third place
// is decided → finished. Otherwise running (e.g. after resetting the final, or if only
// the match for third place is still open). In the Swiss system without a knockout
// stage there is no bracket: the tournament is finished as soon as all rounds are
// drawn and all their matches decided (IsSwissStageComplete); if a match is reset
// afterwards, it runs again. Cancelled tournaments and those in the registration
// phase keep their status. Highscore tournaments have no bracket: they end with the
// end time (FinishExpiredHighscoreTournaments) and keep their status here too –
// without this exception, every intervention would set an ended one back to "läuft".
func finishedStatusOf(tournament Tournament, state *competition.State) string {
	if tournament.Status != StatusRunning && tournament.Status != StatusFinished {
		return tournament.Status
	}
	if tournament.Version.Format == competition.FormatHighscore {
		return tournament.Status
	}
	isFinished := state.IsFinished()
	if tournament.Version.Format == competition.FormatSwiss && tournament.Version.PlayoffTeamCount == 0 {
		isFinished = state.IsSwissStageComplete(tournament.SwissRoundCount)
	}
	if isFinished {
		return StatusFinished
	}
	return StatusRunning
}

// loadTeamLabels returns the labels of all teams of the tournament (team name or
// nickname for team size 1) for the sentences in the log.
func loadTeamLabels(ctx context.Context, connection database.Querier, tournamentID int64) (map[int64]string, error) {
	rows, err := connection.Query(ctx, `SELECT tt.id, `+teamLabelExpression+`
		FROM tournament_teams tt `+captainJoinSQL+`
		WHERE tt.tournament_id = $1`, tournamentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	teamLabels := map[int64]string{}
	for rows.Next() {
		var teamID int64
		var label string
		if err := rows.Scan(&teamID, &label); err != nil {
			return nil, err
		}
		teamLabels[teamID] = labelOrDeletedAccount(label)
	}
	return teamLabels, rows.Err()
}
