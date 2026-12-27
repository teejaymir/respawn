// Database access for the results the teams report themselves; the orga's
// interventions in matches are in store_matches.go.

package tournaments

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"respawn/internal/tournaments/competition"
	"respawn/web"
)

// ReportScore: the captain of one of the two teams (for size 1 the participant)
// reports the result of a match of the tournament; an earlier
// report is overwritten, and if the points differ, the log names the old and the
// new result. Errors: ErrTournamentNotFound, ErrMatchNotFound (also a
// match of another tournament), ErrTournamentCancelled, those of reportError,
// ErrMatchChanged (expectedTeams, the pairing the page showed, no longer play the match), then
// invalid points or a draw where none is allowed (web.FieldErrors with own_score and
// opponent_score), ErrTooManyReportChanges.
func (s *Store) ReportScore(ctx context.Context, tournamentID, matchID, userID int64, expectedTeams ExpectedTeams, input ReportInput) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock the tournament and the reporter. An account deleted just now is no captain any more, so the team is
		// looked up with the ID of the locked account (0 = gone)
		tournament, match, err := lockTournamentOfMatchOrDrawn(ctx, tx, tournamentID, matchID, true)
		if err != nil {
			return err
		}
		reporter, err := lockActor(ctx, tx, userID)
		if err != nil {
			return err
		}
		ownTeamID, isDisqualified, err := captainTeamInMatch(ctx, tx, match, reporter.userID)
		if err != nil {
			return err
		}

		// 2. The rules first, then the pairing, then the points: an error at a field only makes sense where the page shows
		// the form, and only for the opponent it named. An earlier report is not compared: overwriting it is allowed
		if err := reportError(match, ownTeamID, isDisqualified, tournament.Status == StatusRunning); err != nil {
			return err
		}
		if !expectedTeams.isPairingOf(match.team1ID, match.team2ID) {
			return ErrMatchChanged
		}
		if fieldErrors := input.Validate(competition.CanEndInDraw(match.stage, tournament.Version.AllowsDraws)); len(fieldErrors) > 0 {
			return web.FieldErrors(fieldErrors)
		}

		// 3. Save
		score := input.scoreOfMatch(ownTeamID == *match.team1ID)
		if isReportChanged(match, score) {
			if err := logReportChange(ctx, tx, tournamentID, matchID, match, score, reporter); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `
			UPDATE tournament_matches SET score1 = $2, score2 = $3, status = $4, reported_by_user_id = $5, reported_at = now()
			WHERE id = $1`, matchID, *score.Score1, *score.Score2, competition.MatchReported, reporter.nullableID())
		return err
	})
}

// logReportChange writes the log entry for a report that replaces another result. At most maxReportChanges per account
// and match, otherwise ErrTooManyReportChanges; the tournament is locked, so simultaneous reports count one after another.
func logReportChange(ctx context.Context, tx pgx.Tx, tournamentID, matchID int64, match storedMatch, score ScoreInput, reporter lockedActor) error {
	var changeCount int
	err := tx.QueryRow(ctx, `SELECT count(*) FROM tournament_log_entries WHERE match_id = $1 AND action = $2 AND actor_user_id = $3`,
		matchID, logActionReportChanged, reporter.userID).Scan(&changeCount)
	if err != nil {
		return err
	}
	if changeCount >= maxReportChanges {
		return ErrTooManyReportChanges
	}
	label, err := loadMatchLabelParts(ctx, tx, matchID)
	if err != nil {
		return err
	}
	teamLabels, err := loadTeamLabels(ctx, tx, tournamentID)
	if err != nil {
		return err
	}
	return insertLogEntry(ctx, tx, reporter, logEntryInput{TournamentID: tournamentID, MatchID: &matchID, Action: logActionReportChanged,
		Details: LogDetails{Match: &label, Team1: teamLabels[*match.team1ID], Team2: teamLabels[*match.team2ID],
			Score1: *score.Score1, Score2: *score.Score2, PreviousScore1: match.score1, PreviousScore2: match.score2}})
}

// captainTeamInMatch returns the team of the match whose captain the account is, and whether it is disqualified; 0 if
// it is captain of neither.
func captainTeamInMatch(ctx context.Context, tx pgx.Tx, match storedMatch, userID int64) (teamID int64, isDisqualified bool, err error) {
	err = tx.QueryRow(ctx, `SELECT id, is_disqualified FROM tournament_teams
		WHERE id IN ($1, $2) AND captain_user_id = $3`, match.team1ID, match.team2ID, userID).Scan(&teamID, &isDisqualified)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	return teamID, isDisqualified, err
}
