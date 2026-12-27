// Database access for the mail of a single recipient.

package circulars

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// GetRecipientReason returns why an account gets a sent circular mail: the source it counts under, with the
// name frozen at sending. ErrNotFound if the circular mail is not sent or the account is no recipient.
func (s *Store) GetRecipientReason(ctx context.Context, circularID, recipientUserID int64) (RecipientReason, error) {
	var reason RecipientReason
	err := s.db.QueryRow(ctx, `
		SELECT source.kind,
		       CASE source.kind WHEN 'event' THEN source.event_name WHEN 'group' THEN source.group_name
		                        WHEN 'role' THEN source.role_name ELSE '' END
		FROM circular_mail_recipients recipient
		JOIN circular_mail_sources source ON source.id = recipient.source_id
		JOIN circular_mails circular ON circular.id = recipient.circular_mail_id
		WHERE recipient.circular_mail_id = $1 AND recipient.user_id = $2 AND circular.status = 'sent'`,
		circularID, recipientUserID).Scan(&reason.Kind, &reason.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return RecipientReason{}, ErrNotFound
	}
	return reason, err
}
