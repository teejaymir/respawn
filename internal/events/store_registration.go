// Database access for registering and withdrawing on one's own request. What the orga changes is in store_attendees.go.

package events

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"respawn/internal/attendance"
)

// AddAttendee registers a user for an event with the status "registered" and reports whether the registration is new.
// If they are already registered, nothing happens (double click, second tab) and it reports false, also in a full
// event. ErrEventFull if the event is free and all its places are taken: there every registration takes one. With an
// entry fee only paying does, so registering always works. ErrNotFound or ErrAccountNotFound if the event or the
// account is gone.
func (s *Store) AddAttendee(ctx context.Context, eventID, userID int64) (bool, error) {
	isNew := false
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. The event. FOR KEY SHARE is the lock the new row takes anyway; it keeps the entry fee from changing
		var entryFeeCents int
		err := tx.QueryRow(ctx, `SELECT entry_fee_cents FROM events WHERE id = $1 FOR KEY SHARE`, eventID).Scan(&entryFeeCents)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}

		// 2. In a free event one registration after the other, or two could take the last place. Not for events
		// with an entry fee: there this would wait for a payment that is being captured at PayPal
		isFree := attendance.IsFree(entryFeeCents)
		maxParticipants := 0
		if isFree {
			err := tx.QueryRow(ctx, `SELECT max_participants FROM events WHERE id = $1 FOR NO KEY UPDATE`, eventID).Scan(&maxParticipants)
			if err != nil {
				return err
			}
		}

		// 3. Register
		result, err := tx.Exec(ctx, `
			INSERT INTO event_attendees (event_id, user_id) VALUES ($1, $2)
			ON CONFLICT DO NOTHING`, eventID, userID)
		if err != nil {
			return referenceError(err)
		}
		isNew = result.RowsAffected() == 1
		if !isFree || !isNew {
			return nil
		}

		// 4. Count – a statement of its own, so it sees who registered while this one waited
		var takenPlaces int
		err = tx.QueryRow(ctx, `
			SELECT count(*)::int FROM event_attendees JOIN events ON events.id = event_id
			WHERE event_id = $1 AND `+attendance.TakesPlaceCondition("status", "entry_fee_cents"), eventID).Scan(&takenPlaces)
		if err == nil && takenPlaces > maxParticipants {
			return ErrEventFull
		}
		return err
	})
	if err != nil {
		return false, err
	}
	return isNew, nil
}

// WithdrawAttendee withdraws a user from an event on their own request. Refused with
// ErrAttendeePaid while the registration is paid and with ErrAttendeePaymentHeld while PayPal
// holds money of it (a pending or completed share of a payment). If they were not registered, nothing happens.
//
// The checks and the deletion run in one transaction behind the lock of the registration: a
// payment that is being completed (internal/payments, completeInTx) holds that lock while PayPal
// captures, so the withdrawal waits for it and then sees its outcome – a single DELETE with the
// conditions would check the payments with the snapshot from before the wait and lose a payment
// that just became pending.
func (s *Store) WithdrawAttendee(ctx context.Context, eventID, userID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock the registration (waits for a completion that holds it)
		var status string
		err := tx.QueryRow(ctx, `SELECT status FROM event_attendees WHERE event_id = $1 AND user_id = $2 FOR UPDATE`,
			eventID, userID).Scan(&status)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if status == attendance.StatusPaid {
			return ErrAttendeePaid
		}

		// 2. Money at PayPal – a statement of its own, so it sees what was committed while waiting
		var hasHeldPayment bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM event_payment_shares
			               WHERE event_id = $1 AND user_id = $2 AND status IN ('pending', 'completed'))`,
			eventID, userID).Scan(&hasHeldPayment); err != nil {
			return err
		}
		if hasHeldPayment {
			return ErrAttendeePaymentHeld
		}

		// 3. Withdraw
		_, err = tx.Exec(ctx, `DELETE FROM event_attendees WHERE event_id = $1 AND user_id = $2`, eventID, userID)
		return err
	})
}
