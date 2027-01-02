// Row locks of the payments. The order is the same everywhere: the payment, then the event, then
// the registrations ascending by user ID, then an account; a payment that is just being created has
// no row yet and starts with the event. The shares need no lock of their own: every change of them runs under the lock of their
// payment.

package payments

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// lockPayment loads a payment and locks it FOR UPDATE until the end of the transaction, so
// return route and ticker never complete the same payment at the same time.
func lockPayment(ctx context.Context, tx pgx.Tx, paymentID int64) (Payment, error) {
	return collectPayment(tx.Query(ctx, `SELECT `+paymentColumns+` FROM event_payments WHERE id = $1 FOR UPDATE`, paymentID))
}

// lockEventForPayment locks the event in the mode of a foreign key (FOR KEY SHARE) until the end of
// the transaction; ErrEventNotFound if it does not exist. The new payment needs that lock anyway.
// Taken before the registrations, a deletion of the event that already holds the event is waited
// for here and not while the payment holds registrations the deletion needs. Registrations,
// completions and other payments of the event are not blocked. Saving the event waits, so the entry fee stays
// as it is, too: a refund decides with it whether the person keeps the seat.
func lockEventForPayment(ctx context.Context, tx pgx.Tx, eventID int64) error {
	var lockedID int64
	err := tx.QueryRow(ctx, `SELECT id FROM events WHERE id = $1 FOR KEY SHARE`, eventID).Scan(&lockedID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrEventNotFound
	}
	return err
}

// lockAttendeeStatus locks the registration FOR UPDATE and returns its status; "" if the user
// is not registered. The lock keeps the orga from changing the status while a payment decides.
func lockAttendeeStatus(ctx context.Context, tx pgx.Tx, eventID, userID int64) (string, error) {
	var status string
	err := tx.QueryRow(ctx, `SELECT status FROM event_attendees WHERE event_id = $1 AND user_id = $2 FOR UPDATE`,
		eventID, userID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return status, err
}

// lockAttendeeStatuses locks the registrations of userIDs FOR UPDATE, always in ascending user
// order (two payments that share people must lock them in the same order, or they could deadlock),
// and returns the status per user ID; a person without a registration is missing from the map.
func lockAttendeeStatuses(ctx context.Context, tx pgx.Tx, eventID int64, userIDs []int64) (map[int64]string, error) {
	rows, err := tx.Query(ctx, `
		SELECT user_id, status FROM event_attendees
		WHERE event_id = $1 AND user_id = ANY($2)
		ORDER BY user_id
		FOR UPDATE`, eventID, userIDs)
	if err != nil {
		return nil, err
	}
	statusesByUserID := make(map[int64]string, len(userIDs))
	for rows.Next() {
		var userID int64
		var status string
		if err := rows.Scan(&userID, &status); err != nil {
			rows.Close()
			return nil, err
		}
		statusesByUserID[userID] = status
	}
	return statusesByUserID, rows.Err()
}

// lockPayer locks the account of the payer (FOR NO KEY UPDATE) until the end of the transaction, so the
// attempts of one payer are counted one after the other; ErrPayerNotFound if it was deleted. Starts
// for different people share no registration, only the payer. Count in a statement of its own after
// this one – this one still sees the state from before the waiting.
func lockPayer(ctx context.Context, tx pgx.Tx, payerUserID int64) error {
	var lockedID int64
	err := tx.QueryRow(ctx, `SELECT id FROM users WHERE id = $1 FOR NO KEY UPDATE`, payerUserID).Scan(&lockedID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrPayerNotFound
	}
	return err
}

// LockForEventDeletionInTx locks all payments of an event (ascending by ID) before
// events.Store.Delete locks the event itself – the order of a completion (completeInTx), which
// holds its payment while it waits for the event.
func LockForEventDeletionInTx(ctx context.Context, tx pgx.Tx, eventID int64) error {
	_, err := tx.Exec(ctx, `SELECT 1 FROM event_payments WHERE event_id = $1 ORDER BY id FOR UPDATE`, eventID)
	return err
}

// DetachForUserDeletionInTx locks all payments (ascending by ID) that name an account – as payer,
// in a share or as the person who refunded a share – before the account is deleted: a completion
// or a refund holds its payment while it waits for an account, and the deletion clears these names.
//
// Shares somebody of the orga refunded to themselves name the account twice, and both names are cleared here in one
// statement. The deletion would clear one after the other and write the same row twice: on the second UPDATE
// PostgreSQL checks all foreign keys of the row again and would wait for the event – while whoever frees all its
// seats (seats.Store.ClearAll) holds it and waits for the seat the deletion has already removed.
func DetachForUserDeletionInTx(ctx context.Context, tx pgx.Tx, userID int64) error {
	if _, err := tx.Exec(ctx, `
		SELECT 1 FROM event_payments
		WHERE payer_user_id = $1
		   OR id IN (SELECT payment_id FROM event_payment_shares WHERE user_id = $1 OR refunded_by_user_id = $1)
		ORDER BY id
		FOR UPDATE`, userID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
		UPDATE event_payment_shares SET user_id = NULL, refunded_by_user_id = NULL
		WHERE user_id = $1 AND refunded_by_user_id = $1`, userID)
	return err
}
