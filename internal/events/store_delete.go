// Deleting an event with everything that belongs to it, and the registrations of a deleted account.

package events

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
	"respawn/internal/payments"
	"respawn/internal/support"
	"respawn/internal/teamplan"
	"respawn/internal/tournaments"
)

// Delete deletes an event including all registrations (ON DELETE CASCADE) – but
// never one with paid participants (ErrHasPaidAttendees) or with PayPal payments that were not
// refunded (ErrHasPayments: pending or completed; the payments would go with the event, and
// nobody could refund them from Respawn anymore). ErrNotFound if it does not exist.
//
// One transaction first takes the locks of everything that works below the event
// (lockBeforeEventInTx), then the event row, and checks afterwards in statements of their own. So a
// capture that is running right now is waited for and then seen by the checks. A single DELETE with
// the conditions would not do: it checks with the snapshot from before it waited for the lock, and
// the cascade would delete the payment that was just completed. Payments started between both locks
// cannot be captured yet (the payer still has to approve at PayPal); the cascade deletes them like
// other unapproved ones.
//
// Until the event is locked, further rows can appear (a new tournament, a new shift). So the first locks are taken
// a second time after it, now without waiting. If somebody already holds one of these rows, the transaction gives
// everything back and starts again, and then finds the row in time. It only works in the database, so
// repeating it has no effect outside.
func (s *Store) Delete(ctx context.Context, id int64) error {
	return database.RetryOnLockConflict(ctx, func() error { return s.deleteOnce(ctx, id) })
}

// deleteOnce is one attempt of Delete.
func (s *Store) deleteOnce(ctx context.Context, id int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock what belongs to the event, then the event itself
		if err := lockBeforeEventInTx(ctx, tx, id); err != nil {
			return err
		}
		var lockedID int64
		err := tx.QueryRow(ctx, `SELECT id FROM events WHERE id = $1 FOR UPDATE`, id).Scan(&lockedID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}

		// 2. The same once more for what appeared before the event was locked, then its registrations
		if err := database.WithoutWaiting(ctx, tx, func() error { return lockBeforeEventInTx(ctx, tx, id) }); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `SELECT 1 FROM event_attendees WHERE event_id = $1 ORDER BY user_id FOR UPDATE`, id); err != nil {
			return err
		}

		// 3. What keeps the event – read after the locks, so completions that ran meanwhile count
		var hasPaidAttendees, hasHeldPayments bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM event_attendees WHERE event_id = $1 AND status = 'paid'),
			       EXISTS (SELECT 1 FROM event_payments WHERE event_id = $1 AND status IN ('pending', 'completed'))`, id).
			Scan(&hasPaidAttendees, &hasHeldPayments); err != nil {
			return err
		}
		switch {
		case hasPaidAttendees:
			return ErrHasPaidAttendees
		case hasHeldPayments:
			return ErrHasPayments
		}

		// 4. Delete (registrations, payments … go with it)
		_, err = tx.Exec(ctx, `DELETE FROM events WHERE id = $1`, id)
		return err
	})
}

// lockBeforeEventInTx locks what other areas hold while they wait for the event or its
// registrations, in the order of the whole application: payments, team planning, tournaments,
// tickets. The cascade of the deletion would reach these rows only after the event and the
// registrations – against a payment completion, an attendance change or a tournament registration
// that is running at the same time, each would wait for the other.
func lockBeforeEventInTx(ctx context.Context, tx pgx.Tx, eventID int64) error {
	if err := payments.LockForEventDeletionInTx(ctx, tx, eventID); err != nil {
		return err
	}
	if err := teamplan.LockForEventDeletionInTx(ctx, tx, eventID); err != nil {
		return err
	}
	if err := tournaments.LockForEventDeletionInTx(ctx, tx, eventID); err != nil {
		return err
	}
	return support.LockForEventDeletionInTx(ctx, tx, eventID)
}

// LockAttendeesForUserDeletionInTx locks all registrations (ascending by event and user ID) of an
// account and those it checked in, before the account is deleted: starting a payment or entering a
// tournament holds a registration while it waits for the account. The events themselves stay
// unlocked, the deletion does not change them.
func LockAttendeesForUserDeletionInTx(ctx context.Context, tx pgx.Tx, userID int64) error {
	_, err := tx.Exec(ctx, `
		SELECT 1 FROM event_attendees WHERE user_id = $1 OR checked_in_by_user_id = $1
		ORDER BY event_id, user_id
		FOR UPDATE`, userID)
	return err
}
