// Database access for the seats of people: taking one, freeing it, and freeing the seat of someone who may
// no longer have one.

package seats

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/attendance"
	"respawn/internal/database"
)

// ---------- Reserving ----------

// reserveRequest describes a seat reservation: who sits where, and whether the orga places them
// (then the window does not matter and orga members may be placed as well).
type reserveRequest struct {
	EventID  int64
	UserID   int64
	Seat     Seat
	IsByOrga bool
}

// Reserve puts a person on a seat of the event's seating plan; a seat they had before is freed
// (one seat per person). Everything is checked in one transaction, so a concurrent request
// cannot slip in between check and write:
//
//  1. The event is locked FOR KEY SHARE (eventLockForSeats): unknown or just deleted →
//     ErrEventNotFound, no seating plan → ErrNoSeatingPlan.
//  2. The registration is locked FOR SHARE: a refund or a status change that sets the person
//     back to "registered" (and releases their seat in the same transaction) waits for the
//     reservation or makes it fail. Not registered → ErrNotRegistered; a status that may not
//     hold a seat (or, choosing oneself, may not choose one) → ErrNotEligible. Choosing oneself
//     outside the window → ErrSelectionNotOpen.
//  3. The seating plan is locked FOR SHARE and must contain the seat → ErrSeatNotInPlan. The
//     seating plan editor locks the same row before it checks the reserved seats, so it never
//     removes a seat that is being reserved (locations.Store.UpdateSeatingPlan) – and a seat it
//     blocks is read as blocked here.
//  4. A person who already sits on the seat changes nothing.
//  5. A block on the seat – of the seating plan (lifted for this event by the orga only) or of
//     the orga for this event: a participant never gets the seat → ErrSeatTaken; the orga does,
//     and its reservation lifts the block for this event (ReserveResult.HasLiftedBlock). A block
//     lifted that way does not come back when the seat is freed later.
//  6. The row is written: a seat someone else holds breaks the primary key → ErrSeatTaken. The
//     seating plan of the event is still the one of step 1: changing it waits for this
//     transaction and fails itself.
func (s *Store) Reserve(ctx context.Context, request reserveRequest) (ReserveResult, error) {
	var result ReserveResult
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. The event and its seating plan
		event, err := loadEvent(ctx, tx, request.EventID, eventLockForSeats)
		if err != nil {
			return err
		}
		if !event.HasSeatingPlan() {
			return ErrNoSeatingPlan
		}

		// 2. The registration, its status and the window
		status, err := lockAttendeeStatus(ctx, tx, request.EventID, request.UserID)
		if err != nil {
			return err
		}
		if !attendance.CanHoldSeat(status) || (!request.IsByOrga && !attendance.CanChooseOwnSeat(status)) {
			return ErrNotEligible
		}
		if !request.IsByOrga && !event.Window.IsOpen(time.Now()) {
			return ErrSelectionNotOpen
		}

		// 3. The seat must exist in the plan (locked against the editor)
		seatCell, err := lockSeatInPlan(ctx, tx, *event.SeatingPlanID, request.Seat)
		if err != nil {
			return err
		}

		// 4. The seat the person has so far; sitting there already changes nothing
		var previousSeat Seat
		err = tx.QueryRow(ctx, `
			SELECT seat_group, seat_number FROM event_seats WHERE event_id = $1 AND user_id = $2 FOR UPDATE`,
			request.EventID, request.UserID).Scan(&previousSeat.Group, &previousSeat.Number)
		switch {
		case err == nil && previousSeat == request.Seat:
			result.IsUnchanged = true
			return nil
		case err == nil:
			result.PreviousSeat = &previousSeat
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}

		// 5. Blocks on the seat
		result.HasLiftedBlock, err = liftBlocksForOrga(ctx, tx, event, seatCell, request)
		if err != nil {
			return err
		}

		// 6. Write
		_, err = tx.Exec(ctx, `
			INSERT INTO event_seats (event_id, seating_plan_id, seat_group, seat_number, user_id)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT ON CONSTRAINT event_seats_user_key DO UPDATE
			SET seating_plan_id = EXCLUDED.seating_plan_id, seat_group = EXCLUDED.seat_group,
			    seat_number = EXCLUDED.seat_number, updated_at = now()`,
			request.EventID, *event.SeatingPlanID, request.Seat.Group, request.Seat.Number, request.UserID)
		return mapWriteError(err)
	})
	return result, err
}

// mapWriteError translates the constraints of event_seats and event_lifted_plan_blocks into the
// errors of the package: the primary key (seat occupied or blocked) into ErrSeatTaken, the foreign
// keys to the event's seating plan into ErrSeatingPlanChanged, the one to the registration into
// ErrNotRegistered. ErrSeatingPlanChanged cannot occur at the moment: every caller locks the event
// before it reads the seating plan (eventLockForSeats), and changing the plan waits for that lock.
// The branch stays as a safeguard for a caller that forgets it.
func mapWriteError(err error) error {
	switch {
	case err == nil:
		return nil
	case database.IsUniqueViolation(err, "event_seats_pkey"):
		return ErrSeatTaken
	case database.IsForeignKeyViolation(err) && (database.ViolatedConstraintName(err) == "event_seats_event_plan_fkey" ||
		database.ViolatedConstraintName(err) == "event_lifted_plan_blocks_event_plan_fkey"):
		return ErrSeatingPlanChanged
	case database.IsForeignKeyViolation(err) && database.ViolatedConstraintName(err) == "event_seats_attendee_fkey":
		return ErrNotRegistered
	}
	return err
}

// ---------- Releasing ----------

// ReleaseOwn frees the seat of a person who chooses themselves: only while the window is open
// (ErrSelectionNotOpen) and only with a status that chooses its own seat (ErrNotEligible – the
// orga's members are placed by the orga). Returns the freed seat; nil if they had none.
func (s *Store) ReleaseOwn(ctx context.Context, eventID, userID int64) (*Seat, error) {
	var releasedSeat *Seat
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Event, status (locked like in Reserve) and window
		event, err := loadEvent(ctx, tx, eventID, "")
		if err != nil {
			return err
		}
		status, err := lockAttendeeStatus(ctx, tx, eventID, userID)
		if err != nil {
			return err
		}
		if !attendance.CanChooseOwnSeat(status) {
			return ErrNotEligible
		}
		if !event.Window.IsOpen(time.Now()) {
			return ErrSelectionNotOpen
		}

		// 2. Release
		releasedSeat, err = deleteSeatOf(ctx, tx, eventID, userID)
		return err
	})
	return releasedSeat, err
}

// deleteSeatOf deletes the seat of a person and returns it; nil if they had none.
func deleteSeatOf(ctx context.Context, q database.Querier, eventID, userID int64) (*Seat, error) {
	var seat Seat
	err := q.QueryRow(ctx, `
		DELETE FROM event_seats WHERE event_id = $1 AND user_id = $2 RETURNING seat_group, seat_number`,
		eventID, userID).Scan(&seat.Group, &seat.Number)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &seat, nil
}

// ReleaseIfIneligible frees the seat of a person whose registration no longer allows one
// (attendance.SeatHoldingStatuses) – inside the transaction that changed the status (refund in
// internal/payments, status change by the orga in internal/events), so no reservation can
// slip in between. Returns the freed seat; nil if nothing was freed.
func ReleaseIfIneligible(ctx context.Context, tx pgx.Tx, eventID, userID int64) (*Seat, error) {
	var seat Seat
	err := tx.QueryRow(ctx, `
		DELETE FROM event_seats
		WHERE event_id = $1 AND user_id = $2
		  AND NOT EXISTS (SELECT 1 FROM event_attendees
		                  WHERE event_id = $1 AND user_id = $2 AND status = ANY ($3))
		RETURNING seat_group, seat_number`, eventID, userID, attendance.SeatHoldingStatuses).
		Scan(&seat.Group, &seat.Number)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &seat, nil
}

// ReleaseByOrga frees the seat of a person – for the orga, at any time. Returns the freed seat;
// nil if they had none.
func (s *Store) ReleaseByOrga(ctx context.Context, eventID, userID int64) (*Seat, error) {
	return deleteSeatOf(ctx, s.db, eventID, userID)
}
