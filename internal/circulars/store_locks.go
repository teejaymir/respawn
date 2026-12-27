// Row locks of the circular mails. The order is the same everywhere: the news post a mail is made from, the
// circular mail, the accounts ascending by ID, the images.

package circulars

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// lockedCircular is what the checks need of a circular mail whose row is locked.
type lockedCircular struct {
	Status    string
	EditCount int
	UpdatedAt time.Time
}

// lockInTx locks the row of a circular mail until the end of tx; ErrNotFound. Whoever changes, plans, sends
// or deletes it starts here, so two of them at the same time cannot interleave.
func lockInTx(ctx context.Context, tx pgx.Tx, circularID int64) (lockedCircular, error) {
	var circular lockedCircular
	err := tx.QueryRow(ctx, `SELECT status, edit_count, updated_at FROM circular_mails WHERE id = $1 FOR UPDATE`, circularID).
		Scan(&circular.Status, &circular.EditCount, &circular.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return lockedCircular{}, ErrNotFound
	}
	return circular, err
}

// lockDraftInTx is lockInTx for what only a draft allows; ErrNotEditable if it is scheduled or sent.
func lockDraftInTx(ctx context.Context, tx pgx.Tx, circularID int64) (lockedCircular, error) {
	circular, err := lockInTx(ctx, tx, circularID)
	if err != nil {
		return lockedCircular{}, err
	}
	if circular.Status != StatusDraft {
		return lockedCircular{}, ErrNotEditable
	}
	return circular, nil
}

// DetachForUserDeletionInTx locks all circular mails (ascending by ID) an account wrote, planned or sent and
// clears their references to it, before the account is deleted in the same transaction. The locks come first
// because sending and planning hold their circular mail while they wait for accounts: that of the person who
// does it, and when sending also those of the recipients.
//
// Both references go in one statement. The deletion of the account would clear author and sender one after
// the other and write the same row twice: on the second UPDATE PostgreSQL checks all foreign keys of the row
// again and would wait for the news post it was made from – while whoever deletes that post holds it and waits
// for the circular mail.
func DetachForUserDeletionInTx(ctx context.Context, tx pgx.Tx, userID int64) error {
	if _, err := tx.Exec(ctx, `
		SELECT 1 FROM circular_mails WHERE author_user_id = $1 OR sender_user_id = $1
		ORDER BY id
		FOR UPDATE`, userID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
		UPDATE circular_mails SET author_user_id = NULLIF(author_user_id, $1), sender_user_id = NULLIF(sender_user_id, $1)
		WHERE author_user_id = $1 OR sender_user_id = $1`, userID)
	return err
}
