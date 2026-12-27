// Database access for sending a circular mail: freezing its sources and recipients, marking it as sent,
// and what the report reads of it.

package circulars

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// ---------- Freezing ----------

// freezeSourcesInTx writes the counts of the sources and refreshes the copies of their names, which
// the mail and the report show from now on.
func freezeSourcesInTx(ctx context.Context, tx pgx.Tx, circularID int64, resolution Resolution) error {
	rows, err := tx.Query(ctx, `SELECT id FROM circular_mail_sources WHERE circular_mail_id = $1`, circularID)
	if err != nil {
		return err
	}
	sourceIDs, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	for _, sourceID := range sourceIDs {
		if _, err := tx.Exec(ctx, `
			UPDATE circular_mail_sources source
			SET matched_count = $2, recipient_count = $3,
			    event_name = COALESCE((SELECT name FROM events WHERE id = source.event_id), source.event_name),
			    group_name = COALESCE((SELECT name FROM circular_groups WHERE id = source.group_id), source.group_name),
			    role_name  = COALESCE((SELECT name FROM roles WHERE id = source.role_id), source.role_name)
			WHERE source.id = $1`,
			sourceID, resolution.MatchedCounts[sourceID], resolution.AssignedCounts[sourceID]); err != nil {
			return err
		}
	}
	return nil
}

// freezeRecipientsInTx records who the mail was meant for and why somebody gets nothing.
func freezeRecipientsInTx(ctx context.Context, tx pgx.Tx, circularID int64, current distribution) error {
	count := len(current.resolution.Recipients)
	sourceIDs, skipReasons := make([]int64, count), make([]string, count)
	for i, recipient := range current.resolution.Recipients {
		sourceIDs[i], skipReasons[i] = recipient.SourceID, current.skipReasons[recipient.UserID]
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO circular_mail_recipients (circular_mail_id, user_id, source_id, skip_reason)
		SELECT $1::bigint, recipient.user_id, recipient.source_id, recipient.skip_reason
		FROM unnest($2::bigint[], $3::bigint[], $4::text[]) AS recipient (user_id, source_id, skip_reason)`,
		circularID, current.resolution.userIDs(), sourceIDs, skipReasons)
	return err
}

// markSentInTx marks a circular mail the caller has locked as sent by sender; ErrNotEditable if it is sent
// already. This is the only write to the row in the transaction, so the sender belongs here: on a second
// UPDATE PostgreSQL checks all foreign keys of the row again, also unchanged ones, and would wait for the
// news post while holding the circular mail. Deleting the post takes them the other way round.
func markSentInTx(ctx context.Context, tx pgx.Tx, circularID int64, sender mailSender) error {
	result, err := tx.Exec(ctx, `
		UPDATE circular_mails SET status = 'sent', sent_at = now(), is_scheduled_with_news = false, updated_at = now(),
		       sender_user_id = $2, sender_name = $3
		WHERE id = $1 AND status IN ('draft', 'scheduled')`, circularID, sender.UserID, sender.Name)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrNotEditable
	}
	return nil
}

// ---------- Report ----------

// listRecipientStates returns the frozen recipients of a sent circular mail by nickname.
func (s *Store) listRecipientStates(ctx context.Context, circularID int64) ([]recipientState, error) {
	rows, err := s.db.Query(ctx, `
		SELECT recipient.user_id, users.nickname, recipient.skip_reason
		FROM circular_mail_recipients recipient JOIN users ON users.id = recipient.user_id
		WHERE recipient.circular_mail_id = $1
		ORDER BY lower(users.nickname), users.id`, circularID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[recipientState])
}
