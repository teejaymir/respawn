// Database access of the circular mails in the queue (service_circulars.go): who can be reached, one row per recipient and
// what became of the rows.

package notifications

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/auth"
)

// listMailRecipientsInTx returns the accounts with what decides whether a mail reaches them (only ID, IsActive, Email and
// EmailConfirmedAt are set). An account that does not exist is missing.
func listMailRecipientsInTx(ctx context.Context, tx pgx.Tx, userIDs []int64) ([]auth.User, error) {
	rows, err := tx.Query(ctx, `SELECT id, is_active, email, email_confirmed_at FROM users WHERE id = ANY($1)`, userIDs)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (auth.User, error) {
		var recipient auth.User
		err := row.Scan(&recipient.ID, &recipient.IsActive, &recipient.Email, &recipient.EmailConfirmedAt)
		return recipient, err
	})
}

// insertCircularMessagesInTx queues the mail to every recipient, due at once. internal/circulars holds the circular
// mail and the accounts already, so this keeps the order of store_queue.go.
func insertCircularMessagesInTx(ctx context.Context, tx pgx.Tx, circularMailID int64, userIDs []int64, createdAt, expiresAt time.Time) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO notification_messages (channel, kind, recipient_user_id, circular_mail_id, created_at, expires_at, next_attempt_at)
		SELECT $1::text, $2::text, recipient.user_id, $3::bigint, $4::timestamptz, $5::timestamptz, $4::timestamptz
		FROM unnest($6::bigint[]) AS recipient (user_id)`,
		ChannelEmail, kindCircularMail, circularMailID, createdAt, expiresAt, userIDs)
	return err
}

// circularMessage is what became of the mail to one recipient of a circular mail.
type circularMessage struct {
	RecipientUserID int64
	SentAt          *time.Time
	DroppedReason   string // "" = not dropped
	ExpiresAt       time.Time
}

// listCircularMessages returns the rows of a circular mail.
func (s *Store) listCircularMessages(ctx context.Context, circularMailID int64) ([]circularMessage, error) {
	rows, err := s.db.Query(ctx, `
		SELECT recipient_user_id, sent_at, dropped_reason, expires_at
		FROM notification_messages WHERE circular_mail_id = $1`, circularMailID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[circularMessage])
}
