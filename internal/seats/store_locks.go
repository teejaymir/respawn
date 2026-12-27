// Row locks of the seat reservation. The order is the same everywhere: the event, then the
// registration, the seating plan and the seats.

package seats

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"respawn/internal/locations"
)

// eventLockForSeats is the lock on the event (loadEvent) before seats and blocks are written: the
// mode of the foreign key that a new row of event_seats takes anyway. Taken first, a deletion of the
// event or a change of its seating plan that already holds the event is waited for here, and not
// while this transaction holds seats that the other one has to check. Reservations of the same
// event do not block each other.
const eventLockForSeats = "FOR KEY SHARE"

// lockAttendeeStatus locks the registration FOR SHARE and returns its status;
// ErrNotRegistered if there is none. FOR SHARE lets several reservations of the same person read
// at once, but waits for (and blocks) a status change of the registration.
func lockAttendeeStatus(ctx context.Context, tx pgx.Tx, eventID, userID int64) (string, error) {
	var status string
	err := tx.QueryRow(ctx, `SELECT status FROM event_attendees WHERE event_id = $1 AND user_id = $2 FOR SHARE`,
		eventID, userID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotRegistered
	}
	return status, err
}

// lockSeatInPlan locks the seating plan FOR SHARE and returns the seat with its block;
// ErrSeatNotInPlan if the plan has no such seat. Reading the cells under the lock gives the newest
// version, also after waiting for a save of the editor.
func lockSeatInPlan(ctx context.Context, tx pgx.Tx, planID int64, seat Seat) (locations.Cell, error) {
	var cells []locations.Cell
	err := tx.QueryRow(ctx, `SELECT cells FROM seating_plans WHERE id = $1 FOR SHARE`, planID).Scan(&cells)
	if errors.Is(err, pgx.ErrNoRows) {
		return locations.Cell{}, ErrNoSeatingPlan
	}
	if err != nil {
		return locations.Cell{}, err
	}
	seatCell, hasSeat := locations.FindSeat(cells, seat.Group, seat.Number)
	if !hasSeat {
		return locations.Cell{}, ErrSeatNotInPlan
	}
	return seatCell, nil
}
