// Deleting an event or an account: the locks on the tournaments that come before it, and what
// happens to the teams of a deleted account (auth.OnUserDeletion).

package tournaments

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"respawn/internal/auth"
)

// ---------- Locks before a deletion ----------

// LockForEventDeletionInTx locks all tournaments of an event (ascending by ID) before
// events.Store.Delete locks the event: every registration and every action of the orga holds its
// tournament while it waits for a registration of the event, which the deletion removes. Teams,
// entries and matches only change under the lock of their tournament.
func LockForEventDeletionInTx(ctx context.Context, tx pgx.Tx, eventID int64) error {
	_, err := tx.Exec(ctx, `SELECT 1 FROM tournaments WHERE event_id = $1 ORDER BY id FOR UPDATE`, eventID)
	return err
}

// LockForUserDeletionInTx locks all tournaments (ascending by ID) an account appears in – as
// participant or captain, in a result, a highscore or the log – before the account is deleted:
// every action of a team or the orga holds its tournament while it waits for the account that
// carries it out (the log names it). With the tournaments locked, the clean-up below also sees
// every captain handed over just before, so no team keeps a deleted captain.
func LockForUserDeletionInTx(ctx context.Context, tx pgx.Tx, userID int64) error {
	_, err := tx.Exec(ctx, `
		SELECT 1 FROM tournaments
		WHERE id IN (
			SELECT tournament_id FROM tournament_entries WHERE user_id = $1
			UNION ALL SELECT tournament_id FROM tournament_teams WHERE captain_user_id = $1
			UNION ALL SELECT tournament_id FROM tournament_matches WHERE reported_by_user_id = $1
			UNION ALL SELECT tournament_id FROM tournament_highscore_entries
			          WHERE submitted_by_user_id = $1 OR reviewed_by_user_id = $1
			UNION ALL SELECT tournament_id FROM tournament_log_entries WHERE actor_user_id = $1)
		ORDER BY id
		FOR UPDATE`, userID)
	return err
}

// ---------- Teams of a deleted account ----------

// init registers the clean-up for deleted accounts: the entries of the account
// disappear by ON DELETE CASCADE, but captain_user_id has no foreign key – the
// team would keep a captain nobody can act for (report results, renew the
// password, remove members).
func init() {
	auth.OnUserDeletion(handOverTeamsOfDeletedCaptainInTx)
}

// captainTeam is a team whose captain was deleted, with its tournament.
type captainTeam struct {
	teamID, tournamentID int64
}

// handOverTeamsOfDeletedCaptainInTx cleans up the teams of a deleted captain,
// inside the transaction of the deletion (the account row is already gone):
//   - registration phase: the team is dissolved as if the captain had left
//     (Leave) – all entries go via CASCADE, so all members get their tokens back
//     and the place is free again;
//   - started, finished or cancelled: the longest-serving remaining member becomes
//     captain (log entry without a person). Without members the team stays as it
//     is ("gelöschtes Konto") – it belongs to the bracket and the standings.
func handOverTeamsOfDeletedCaptainInTx(ctx context.Context, tx pgx.Tx, userID int64) error {
	// 1. Teams of the account. The deletion has locked their tournaments already, the last time while it
	// held the account (LockForUserDeletionInTx), so none is missing and locking them again below never
	// waits. It reads the status; the captain condition in the changes is only a safeguard.
	rows, err := tx.Query(ctx, `SELECT id, tournament_id FROM tournament_teams WHERE captain_user_id = $1
		ORDER BY tournament_id, id`, userID)
	if err != nil {
		return err
	}
	teams, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (captainTeam, error) {
		var team captainTeam
		err := row.Scan(&team.teamID, &team.tournamentID)
		return team, err
	})
	if err != nil {
		return err
	}

	// 2. Dissolve or hand over
	for _, team := range teams {
		tournament, err := lockTournament(ctx, tx, team.tournamentID)
		if err != nil {
			return err
		}
		if tournament.IsInRegistration() {
			if _, err := tx.Exec(ctx, `DELETE FROM tournament_teams WHERE id = $1 AND captain_user_id = $2`,
				team.teamID, userID); err != nil {
				return err
			}
			continue
		}
		var newCaptainUserID int64
		var nickname string
		err = tx.QueryRow(ctx, `SELECT e.user_id, COALESCE(u.nickname, '') FROM tournament_entries e
			LEFT JOIN users u ON u.id = e.user_id WHERE e.team_id = $1
			ORDER BY e.joined_at, e.user_id LIMIT 1`, team.teamID).Scan(&newCaptainUserID, &nickname)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		result, err := tx.Exec(ctx, `UPDATE tournament_teams SET captain_user_id = $2 WHERE id = $1 AND captain_user_id = $3`,
			team.teamID, newCaptainUserID, userID)
		if err != nil {
			return err
		}
		if result.RowsAffected() == 0 {
			continue
		}
		var teamLabel string
		if err := tx.QueryRow(ctx, `SELECT `+teamLabelSQL("$1::bigint"), team.teamID).Scan(&teamLabel); err != nil {
			return err
		}
		if err := insertLogEntry(ctx, tx, serverActor, logEntryInput{TournamentID: team.tournamentID, TeamID: &team.teamID,
			Action: logActionCaptainChanged, Details: LogDetails{Nickname: nickname, Team: labelOrDeletedAccount(teamLabel)}}); err != nil {
			return err
		}
	}
	return nil
}
