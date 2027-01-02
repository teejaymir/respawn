// Database access for people who may no longer have a seat: after a change of their status, or because the event
// costs an entry fee now.

package seats

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// ineligibleCondition selects the seats of people whose registration does not allow one. Blocks (no person) never match.
var ineligibleCondition = `event_seats.user_id IS NOT NULL
	  AND NOT EXISTS (SELECT 1 FROM event_attendees
	                  JOIN events ON events.id = event_attendees.event_id
	                  WHERE event_attendees.event_id = event_seats.event_id
	                    AND event_attendees.user_id = event_seats.user_id
	                    AND ` + seatHolderCondition + `)`

// ReleaseIfIneligible frees the seat of a person whose registration no longer allows one (attendance.Rules) – inside
// the transaction that changed the status (refund in internal/payments, status change by the orga in
// internal/events), so no reservation can slip in between. Returns the freed seat; nil if nothing was freed.
//
// The transaction must hold the event (at least FOR KEY SHARE) since before it locked the registration: whether the
// status allows a seat depends on the entry fee. Without the lock this would still read the old fee while the event
// is being saved with a new one, and the seat would stay.
func ReleaseIfIneligible(ctx context.Context, tx pgx.Tx, eventID, userID int64) (*Seat, error) {
	var seat Seat
	err := tx.QueryRow(ctx, `
		DELETE FROM event_seats
		WHERE event_id = $1 AND user_id = $2 AND `+ineligibleCondition+`
		RETURNING seat_group, seat_number`, eventID, userID).
		Scan(&seat.Group, &seat.Number)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &seat, nil
}

// ReleaseAllIneligible frees the seats of everybody in the event whose registration does not allow one and returns
// them – inside the transaction that saved the event, which holds it FOR UPDATE: reservations and status changes
// wait for it or came before and are seen here.
func ReleaseAllIneligible(ctx context.Context, tx pgx.Tx, eventID int64) ([]ReleasedSeat, error) {
	rows, err := tx.Query(ctx, `
		DELETE FROM event_seats
		WHERE event_id = $1 AND `+ineligibleCondition+`
		RETURNING user_id, seat_group, seat_number`, eventID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ReleasedSeat, error) {
		var released ReleasedSeat
		err := row.Scan(&released.UserID, &released.Seat.Group, &released.Seat.Number)
		return released, err
	})
}
