// Database access for the messages about team changes that replace each other (service_team_changes.go).

package notifications

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// messageTarget is where a personal message goes: an account on one channel.
type messageTarget struct {
	UserID  int64
	Channel string
}

// listNewerTeamChangesInTx returns the targets among the accounts that already have a message about a later
// team change of the tournament – waiting, sent or dropped. created_at of these messages is the moment of the
// change; the database compares it, because it only keeps microseconds.
func listNewerTeamChangesInTx(ctx context.Context, tx pgx.Tx, tournamentID int64, userIDs []int64, changedAt time.Time) ([]messageTarget, error) {
	rows, err := tx.Query(ctx, `
		SELECT DISTINCT recipient_user_id, channel FROM notification_messages
		WHERE tournament_id = $1 AND kind = ANY($2) AND recipient_user_id = ANY($3) AND created_at > $4`,
		tournamentID, teamChangeKinds, userIDs, changedAt)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[messageTarget])
}

// dropWaitingTeamChangesInTx drops the waiting messages about team changes of the tournament to the targets as
// outdated, because a newer one is about to replace them. The transaction holds the tournament and the accounts:
// deleting an account takes the account first and then, through the cascade, these messages.
//
// A message that is claimed for sending already looks like any other here (the claim only moves next_attempt_at)
// and is dropped as well; recordOutcome says what becomes of it.
func dropWaitingTeamChangesInTx(ctx context.Context, tx pgx.Tx, tournamentID int64, targets []messageTarget) error {
	userIDs, channels := make([]int64, len(targets)), make([]string, len(targets))
	for i, target := range targets {
		userIDs[i], channels[i] = target.UserID, target.Channel
	}
	rows, err := tx.Query(ctx, `
		SELECT message.id FROM notification_messages message
		JOIN unnest($3::bigint[], $4::text[]) AS target (user_id, channel)
		  ON target.user_id = message.recipient_user_id AND target.channel = message.channel
		WHERE message.tournament_id = $1 AND message.kind = ANY($2) AND message.sent_at IS NULL AND message.dropped_reason = ''
		ORDER BY message.id
		FOR UPDATE OF message`, tournamentID, teamChangeKinds, userIDs, channels)
	if err != nil {
		return err
	}
	waitingIDs, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil || len(waitingIDs) == 0 {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE notification_messages SET dropped_reason = $2 WHERE id = ANY($1)`, waitingIDs, DropReasonOutdated)
	return err
}
