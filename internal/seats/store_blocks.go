// Database access for blocked seats: blocking a seat for one event, lifting a block (of the event or of its
// seating plan) and freeing everything.

package seats

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
	"respawn/internal/locations"
)

// ---------- Lifted blocks of the seating plan ----------

// hasLiftedPlanBlock reports whether the orga lifted the block of the seating plan on the seat for
// the event.
func hasLiftedPlanBlock(ctx context.Context, q database.Querier, eventID int64, seat Seat) (bool, error) {
	var isLifted bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM event_lifted_plan_blocks
		               WHERE event_id = $1 AND seat_group = $2 AND seat_number = $3)`,
		eventID, seat.Group, seat.Number).Scan(&isLifted)
	return isLifted, err
}

// insertLiftedPlanBlock records that the orga lifted the block of the seating plan on the seat for
// the event. Lifting twice changes nothing. The caller has locked the event (eventLockForSeats), so
// its seating plan is still the one that was read; ErrSeatingPlanChanged is only a safeguard (see
// mapWriteError).
func insertLiftedPlanBlock(ctx context.Context, tx pgx.Tx, event Event, seat Seat) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO event_lifted_plan_blocks (event_id, seating_plan_id, seat_group, seat_number)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT DO NOTHING`, event.ID, *event.SeatingPlanID, seat.Group, seat.Number)
	return mapWriteError(err)
}

// liftBlocksForOrga deals with the blocks on a seat that Reserve is about to give away: a
// participant who meets one gets ErrSeatTaken; for the orga (request.IsByOrga) the blocks are
// lifted in the same transaction – a block of the seating plan by a row in event_lifted_plan_blocks,
// a block of the orga for this event by deleting its row in event_seats. Returns whether a block was
// lifted. The caller holds the seating plan locked FOR SHARE (lockSeatInPlan), so a block the editor
// saves meanwhile waits for this transaction.
func liftBlocksForOrga(ctx context.Context, tx pgx.Tx, event Event, seatCell locations.Cell, request reserveRequest) (bool, error) {
	hasLiftedBlock := false

	// 1. A block of the seating plan, unless the orga lifted it for this event already
	if isPlanBlockActive(seatCell, event, time.Now()) {
		isLifted, err := hasLiftedPlanBlock(ctx, tx, event.ID, request.Seat)
		if err != nil {
			return false, err
		}
		if !isLifted {
			if !request.IsByOrga {
				return false, ErrSeatTaken
			}
			if err := insertLiftedPlanBlock(ctx, tx, event, request.Seat); err != nil {
				return false, err
			}
			hasLiftedBlock = true
		}
	}

	// 2. A block of the orga for this event: the participant breaks the primary key (ErrSeatTaken
	//    when the row is written), the orga's reservation replaces it
	if request.IsByOrga {
		result, err := tx.Exec(ctx, `
			DELETE FROM event_seats
			WHERE event_id = $1 AND seat_group = $2 AND seat_number = $3 AND user_id IS NULL`,
			event.ID, request.Seat.Group, request.Seat.Number)
		if err != nil {
			return false, err
		}
		hasLiftedBlock = hasLiftedBlock || result.RowsAffected() > 0
	}
	return hasLiftedBlock, nil
}

// DeleteLiftedPlanBlocksOfOtherPlans deletes the lifted blocks of the event that belong to another
// seating plan than newPlanID (nil = the event gets no plan) – called inside the transaction that
// changes the plan of the event (internal/events), because the foreign key of
// event_lifted_plan_blocks would refuse the change otherwise. The row of the event is locked first,
// so an orga who lifts a block at the same moment waits for the change and then sees the new
// seating plan instead of leaving a row behind.
func DeleteLiftedPlanBlocksOfOtherPlans(ctx context.Context, tx pgx.Tx, eventID int64, newPlanID *int64) error {
	if _, err := tx.Exec(ctx, `SELECT 1 FROM events WHERE id = $1 FOR UPDATE`, eventID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
		DELETE FROM event_lifted_plan_blocks WHERE event_id = $1 AND seating_plan_id IS DISTINCT FROM $2::bigint`,
		eventID, newPlanID)
	return err
}

// ---------- Blocking and unblocking ----------

// Block blocks a free seat of the event's seating plan for this event (e.g. for the orga tables),
// note says why (checked by Service.Block). Checked like Reserve in one
// transaction: ErrEventNotFound, ErrNoSeatingPlan, ErrSeatNotInPlan, ErrSeatTaken (someone sits
// there, it is blocked already – by the orga or by the seating plan, unless the orga lifted that
// block for this event). The event is locked from the start, so its seating plan cannot change
// meanwhile; ErrSeatingPlanChanged is only a safeguard (see mapWriteError).
func (s *Store) Block(ctx context.Context, eventID int64, seat Seat, note string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		event, err := loadEvent(ctx, tx, eventID, eventLockForSeats)
		if err != nil {
			return err
		}
		if !event.HasSeatingPlan() {
			return ErrNoSeatingPlan
		}
		seatCell, err := lockSeatInPlan(ctx, tx, *event.SeatingPlanID, seat)
		if err != nil {
			return err
		}
		if isPlanBlockActive(seatCell, event, time.Now()) {
			isLifted, err := hasLiftedPlanBlock(ctx, tx, eventID, seat)
			if err != nil {
				return err
			}
			if !isLifted {
				return ErrSeatTaken
			}
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO event_seats (event_id, seating_plan_id, seat_group, seat_number, block_note)
			VALUES ($1, $2, $3, $4, $5)`, eventID, *event.SeatingPlanID, seat.Group, seat.Number, note)
		return mapWriteError(err)
	})
}

// Unblock frees a blocked seat and returns where the block came from: a block of the orga for this
// event is deleted (BlockOriginEvent); a block of the seating plan is lifted for this event only
// (BlockOriginPlan) – the plan and all other events keep it. ErrBlockNotFound if the seat is not
// blocked (free, someone sits there – that is not removed here –, or the block was lifted already).
// The event is locked from the start like in Block, so ErrSeatingPlanChanged is only a safeguard.
func (s *Store) Unblock(ctx context.Context, eventID int64, seat Seat) (string, error) {
	var origin string
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. The event first (eventLockForSeats), then a block of the orga for this event
		event, err := loadEvent(ctx, tx, eventID, eventLockForSeats)
		if err != nil {
			return err
		}
		result, err := tx.Exec(ctx, `
			DELETE FROM event_seats WHERE event_id = $1 AND seat_group = $2 AND seat_number = $3 AND user_id IS NULL`,
			eventID, seat.Group, seat.Number)
		if err != nil {
			return err
		}
		if result.RowsAffected() > 0 {
			origin = BlockOriginEvent
			return nil
		}

		// 2. A block of the seating plan: only if nobody sits there and it is not lifted yet
		if !event.HasSeatingPlan() {
			return ErrBlockNotFound
		}
		seatCell, err := lockSeatInPlan(ctx, tx, *event.SeatingPlanID, seat)
		if errors.Is(err, ErrSeatNotInPlan) {
			return ErrBlockNotFound
		}
		if err != nil {
			return err
		}
		if !isPlanBlockActive(seatCell, event, time.Now()) {
			return ErrBlockNotFound
		}
		var isOccupied bool
		err = tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM event_seats WHERE event_id = $1 AND seat_group = $2 AND seat_number = $3)`,
			eventID, seat.Group, seat.Number).Scan(&isOccupied)
		if err != nil {
			return err
		}
		isLifted, err := hasLiftedPlanBlock(ctx, tx, eventID, seat)
		if err != nil {
			return err
		}
		if isOccupied || isLifted {
			return ErrBlockNotFound
		}
		if err := insertLiftedPlanBlock(ctx, tx, event, seat); err != nil {
			return err
		}
		origin = BlockOriginPlan
		return nil
	})
	return origin, err
}

// ---------- Freeing everything ----------

// ClearAll frees every seat of the event – reservations and blocks of the orga – and brings back
// the blocks of the seating plan that were lifted for the event, e.g. before the seating plan of
// the event changes. Returns the freed reservations (not the blocks) and the number of blocks of
// the orga.
//
// The event is locked first (FOR UPDATE): reserving, blocking and unblocking a seat hold it too
// (eventLockForSeats), so nobody holds one of the seats and waits for another one while all of them
// are deleted in no particular order.
func (s *Store) ClearAll(ctx context.Context, eventID int64) ([]ReleasedSeat, int, error) {
	var (
		releasedSeats []ReleasedSeat
		blockCount    int
	)
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM events WHERE id = $1 FOR UPDATE`, eventID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM event_lifted_plan_blocks WHERE event_id = $1`, eventID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			DELETE FROM event_seats WHERE event_id = $1 RETURNING user_id, seat_group, seat_number`, eventID)
		if err != nil {
			return err
		}
		var (
			userID *int64
			seat   Seat
		)
		_, err = pgx.ForEachRow(rows, []any{&userID, &seat.Group, &seat.Number}, func() error {
			if userID == nil {
				blockCount++
			} else {
				releasedSeats = append(releasedSeats, ReleasedSeat{UserID: *userID, Seat: seat})
			}
			return nil
		})
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	return releasedSeats, blockCount, nil
}
