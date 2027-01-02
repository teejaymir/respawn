// Database access for reading the seats of an event: table event_seats (0024_event_seats) plus what the seat
// reservation needs from events, event_attendees and seating_plans – read via SQL, without the packages
// events and payments (they import seats). Writing is in store_reserve.go and store_blocks.go.

package seats

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/attendance"
	"respawn/internal/database"
	"respawn/internal/locations"
)

// Store encapsulates all SQL queries of the seat reservation.
type Store struct {
	db *pgxpool.Pool
}

// NewStore creates a store on the shared connection pool.
func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// ---------- Event, seating plan and occupied seats ----------

// GetEvent returns what the seat reservation needs from an event; ErrEventNotFound if it does
// not exist.
func (s *Store) GetEvent(ctx context.Context, eventID int64) (Event, error) {
	return loadEvent(ctx, s.db, eventID, "")
}

// loadEvent reads the event with q (pool or transaction), with an optional row lock (lockClause
// like eventLockForSeats).
func loadEvent(ctx context.Context, q database.Querier, eventID int64, lockClause string) (Event, error) {
	event := Event{ID: eventID}
	err := q.QueryRow(ctx, `
		SELECT name, starts_at, ends_at, location_id, seating_plan_id, entry_fee_cents, seat_reservation_opens_at, seat_reservation_closes_at
		FROM events WHERE id = $1 `+lockClause, eventID).
		Scan(&event.Name, &event.StartsAt, &event.EndsAt, &event.LocationID, &event.SeatingPlanID, &event.EntryFeeCents,
			&event.Window.OpensAt, &event.Window.ClosesAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Event{}, ErrEventNotFound
	}
	event.Window.EndsAt = event.EndsAt
	return event, err
}

// loadSeatingPlan reads the seating plan of the event with its cells and groups using q (pool or
// transaction); ErrNoSeatingPlan if the event has none.
func loadSeatingPlan(ctx context.Context, q database.Querier, event Event) (locations.SeatingPlan, error) {
	if !event.HasSeatingPlan() {
		return locations.SeatingPlan{}, ErrNoSeatingPlan
	}
	var plan locations.SeatingPlan
	err := q.QueryRow(ctx, `
		SELECT id, location_id, name, width, height, cells, seat_groups FROM seating_plans WHERE id = $1`,
		*event.SeatingPlanID).
		Scan(&plan.ID, &plan.LocationID, &plan.Name, &plan.Width, &plan.Height, &plan.Cells, &plan.SeatGroups)
	if errors.Is(err, pgx.ErrNoRows) {
		return locations.SeatingPlan{}, ErrNoSeatingPlan // deleted in between – the foreign key prevents it, but be safe
	}
	return plan, err
}

// listReservations returns the rows of event_seats of an event – reservations with the nickname
// and the blocks of the orga for this event – in the order of group and number, read with q.
func listReservations(ctx context.Context, q database.Querier, eventID int64) ([]Reservation, error) {
	rows, err := q.Query(ctx, `
		SELECT event_seats.seat_group, event_seats.seat_number, event_seats.user_id,
		       COALESCE(users.nickname, ''), event_seats.block_note
		FROM event_seats
		LEFT JOIN users ON users.id = event_seats.user_id
		WHERE event_seats.event_id = $1
		ORDER BY event_seats.seat_group, event_seats.seat_number`, eventID)
	if err != nil {
		return nil, err
	}
	var reservations []Reservation
	var reservation Reservation
	_, err = pgx.ForEachRow(rows, []any{&reservation.Group, &reservation.Number, &reservation.UserID,
		&reservation.Nickname, &reservation.BlockNote}, func() error {
		reservation.BlockOrigin = ""
		if reservation.IsBlock() {
			reservation.BlockOrigin = BlockOriginEvent
		}
		reservations = append(reservations, reservation)
		return nil
	})
	return reservations, err
}

// listLiftedPlanBlocks returns the seats whose block of the seating plan the orga lifted for the
// event, read with q.
func listLiftedPlanBlocks(ctx context.Context, q database.Querier, eventID int64) (map[Seat]bool, error) {
	rows, err := q.Query(ctx, `SELECT seat_group, seat_number FROM event_lifted_plan_blocks WHERE event_id = $1`, eventID)
	if err != nil {
		return nil, err
	}
	liftedSeats := map[Seat]bool{}
	var seat Seat
	_, err = pgx.ForEachRow(rows, []any{&seat.Group, &seat.Number}, func() error {
		liftedSeats[seat] = true
		return nil
	})
	return liftedSeats, err
}

// LoadOccupancy returns the seating plan of the event and every seat that is not free – people,
// blocks of the orga for this event and blocks of the plan (addPlanBlocks). Everything that shows
// or counts seats reads them here. The three reads run in one read-only transaction on one
// snapshot, so the map never shows a seat both free and blocked. ErrNoSeatingPlan if the event has none.
func (s *Store) LoadOccupancy(ctx context.Context, event Event) (Occupancy, error) {
	var occupancy Occupancy
	err := pgx.BeginTxFunc(ctx, s.db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		plan, err := loadSeatingPlan(ctx, tx, event)
		if err != nil {
			return err
		}
		reservations, err := listReservations(ctx, tx, event.ID)
		if err != nil {
			return err
		}
		liftedSeats, err := listLiftedPlanBlocks(ctx, tx, event.ID)
		if err != nil {
			return err
		}
		occupancy = Occupancy{Plan: plan, Reservations: addPlanBlocks(plan, event, reservations, liftedSeats, time.Now())}
		for seat := range liftedSeats {
			if cell, hasSeat := locations.FindSeat(plan.Cells, seat.Group, seat.Number); hasSeat && isPlanBlockActive(cell, event, time.Now()) {
				occupancy.LiftedPlanBlockCount++
			}
		}
		return nil
	})
	return occupancy, err
}

// GetAttendeeStatus returns the registration status of a person for the event; "" if they are
// not registered.
func (s *Store) GetAttendeeStatus(ctx context.Context, eventID, userID int64) (string, error) {
	var status string
	err := s.db.QueryRow(ctx, `SELECT status FROM event_attendees WHERE event_id = $1 AND user_id = $2`,
		eventID, userID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return status, err
}

// GetNickname returns the nickname of an account (for the messages of the seat assignment);
// empty if the account is gone.
func (s *Store) GetNickname(ctx context.Context, userID int64) (string, error) {
	var nickname string
	err := s.db.QueryRow(ctx, `SELECT nickname FROM users WHERE id = $1`, userID).Scan(&nickname)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return nickname, err
}

// ---------- People who may hold a seat ----------

// seatHolderCondition selects the registrations that may hold a seat; the query joins event_attendees with events.
var seatHolderCondition = attendance.HoldsSeatCondition("event_attendees.status", "events.entry_fee_cents")

// ListSeatHolders returns the registrations of the event that may hold a seat with
// their seat, filtered by filter, by nickname – and the total count. Status and seat in SQL, so
// a page loads only the rows it shows.
func (s *Store) ListSeatHolders(ctx context.Context, eventID int64, filter SeatHolderFilter) ([]SeatHolder, int, error) {
	rows, err := s.db.Query(ctx, `
		SELECT users.id AS user_id, users.nickname, trim(users.first_name || ' ' || users.last_name) AS full_name,
		       event_attendees.status, COALESCE(event_seats.seat_group, '') AS seat_group,
		       COALESCE(event_seats.seat_number, 0) AS seat_number, count(*) OVER () AS total
		FROM event_attendees
		JOIN events ON events.id = event_attendees.event_id
		JOIN users ON users.id = event_attendees.user_id
		LEFT JOIN event_seats ON event_seats.event_id = event_attendees.event_id AND event_seats.user_id = event_attendees.user_id
		WHERE event_attendees.event_id = $1 AND `+seatHolderCondition+`
		  AND ($2 = '' OR users.nickname ILIKE $2 OR users.first_name || ' ' || users.last_name ILIKE $2
		       OR users.clan ILIKE $2)
		  AND ($3 = '' OR ($3 = 'with') = (event_seats.user_id IS NOT NULL))
		ORDER BY lower(users.nickname), users.id
		LIMIT NULLIF($4, 0) OFFSET $5`,
		eventID, database.SearchPattern(filter.Query), filter.Seat, filter.Limit, filter.Offset)
	if err != nil {
		return nil, 0, err
	}
	return database.CollectRowsWithTotal[SeatHolder](rows)
}

// GetSeatHolder returns one registration of the event that may hold a seat, with its seat – the
// person the orga picks a seat for on the map. ErrNotRegistered if they are not registered,
// ErrNotEligible if their status does not allow a seat in this event.
func (s *Store) GetSeatHolder(ctx context.Context, event Event, userID int64) (SeatHolder, error) {
	rows, err := s.db.Query(ctx, `
		SELECT users.id AS user_id, users.nickname, trim(users.first_name || ' ' || users.last_name) AS full_name,
		       event_attendees.status, COALESCE(event_seats.seat_group, '') AS seat_group,
		       COALESCE(event_seats.seat_number, 0) AS seat_number
		FROM event_attendees
		JOIN users ON users.id = event_attendees.user_id
		LEFT JOIN event_seats ON event_seats.event_id = event_attendees.event_id AND event_seats.user_id = event_attendees.user_id
		WHERE event_attendees.event_id = $1 AND event_attendees.user_id = $2`, event.ID, userID)
	if err != nil {
		return SeatHolder{}, err
	}
	holder, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[SeatHolder])
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return SeatHolder{}, ErrNotRegistered
	case err != nil:
		return SeatHolder{}, err
	case !event.Rules().CanHoldSeat(holder.Status):
		return SeatHolder{}, ErrNotEligible
	}
	return holder, nil
}

// CountSeatHolders counts the registrations of the event that may hold a seat.
func (s *Store) CountSeatHolders(ctx context.Context, eventID int64) (int, error) {
	var holderCount int
	err := s.db.QueryRow(ctx, `
		SELECT count(*)::int FROM event_attendees
		JOIN events ON events.id = event_attendees.event_id
		WHERE event_attendees.event_id = $1 AND `+seatHolderCondition, eventID).Scan(&holderCount)
	return holderCount, err
}
