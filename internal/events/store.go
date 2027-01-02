// Database access for the events. The registrations are in store_attendees.go, deleting in store_delete.go.

package events

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/database"
	"respawn/internal/eventaccess"
	"respawn/internal/seats"
)

// Store encapsulates all SQL queries for events.
type Store struct {
	db *pgxpool.Pool
}

// NewStore creates a store on the shared connection pool.
func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// eventColumns are the columns that pgx reads into Event by name (db tags).
// The counts (registered + paid without orga, paid only), the status
// of the caller, who paid the caller's entry fee (only when somebody else did, only ever for $1
// itself) and whether PayPal holds money of the event are added by subqueries; $1 is always the ID of the
// calling user (0 = nobody). Name, address and website of the location, the
// name of the seating plan and the seat of the caller are also added by subqueries (empty if none is
// assigned) – so "FROM events" stays the same in all queries.
const eventColumns = `id, name, starts_at, ends_at, max_participants, min_age, registration_opens_at, entry_fee_cents,
	created_at, updated_at, location_id, seating_plan_id, max_tournament_tokens, can_orga_join_tournaments, is_restricted,
	COALESCE((SELECT name FROM locations WHERE id = events.location_id), '') AS location_name,
	COALESCE((SELECT street FROM locations WHERE id = events.location_id), '') AS location_street,
	COALESCE((SELECT postal_code FROM locations WHERE id = events.location_id), '') AS location_postal_code,
	COALESCE((SELECT city FROM locations WHERE id = events.location_id), '') AS location_city,
	COALESCE((SELECT website_url FROM locations WHERE id = events.location_id), '') AS location_website_url,
	COALESCE((SELECT name FROM seating_plans WHERE id = events.seating_plan_id), '') AS seating_plan_name,
	seat_reservation_opens_at, seat_reservation_closes_at,
	COALESCE((SELECT seat_group FROM event_seats WHERE event_id = events.id AND user_id = $1), '') AS viewer_seat_group,
	COALESCE((SELECT seat_number FROM event_seats WHERE event_id = events.id AND user_id = $1), 0) AS viewer_seat_number,
	(SELECT count(*) FROM event_attendees WHERE event_id = events.id AND status IN ('registered', 'paid'))::int AS participant_count,
	(SELECT count(*) FROM event_attendees WHERE event_id = events.id AND status = 'paid')::int AS paid_count,
	COALESCE((SELECT status FROM event_attendees WHERE event_id = events.id AND user_id = $1), '') AS viewer_status,
	EXISTS (SELECT 1 FROM event_payment_shares WHERE event_id = events.id AND user_id = $1 AND status = 'pending') AS has_viewer_pending_payment,
	COALESCE((SELECT payer.nickname FROM event_payment_shares share
		JOIN event_payments payment ON payment.id = share.payment_id
		JOIN users payer ON payer.id = payment.payer_user_id
		WHERE share.event_id = events.id AND share.user_id = $1 AND share.status = 'completed'
		  AND payment.payer_user_id <> $1
		ORDER BY share.created_at DESC, share.id DESC LIMIT 1), '') AS paid_by_nickname,
	EXISTS (SELECT 1 FROM event_payments WHERE event_id = events.id AND status IN ('pending', 'completed')) AS has_held_payments`

// ---------- Reading ----------

// maxUpcomingEvents caps ListUpcoming: far more than anyone plans ahead, but the home page shows all
// of them to every visitor, so the list must not grow without limit.
const maxUpcomingEvents = 100

// ListUpcoming returns the events that are not over yet (running and upcoming) and that the
// viewer may see (internal/eventaccess), the next one first, at most maxUpcomingEvents.
func (s *Store) ListUpcoming(ctx context.Context, viewer eventaccess.Viewer) ([]Event, error) {
	rows, err := s.db.Query(ctx, `
		SELECT `+eventColumns+` FROM events
		WHERE ends_at > now() AND `+eventaccess.Condition("events", "$1", "$2")+`
		ORDER BY starts_at, id
		LIMIT $3`, viewer.UserID, viewer.SeesAll, maxUpcomingEvents)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Event])
}

// ListPast returns the last past events the viewer may see, the most recent first.
func (s *Store) ListPast(ctx context.Context, viewer eventaccess.Viewer, limit int) ([]Event, error) {
	rows, err := s.db.Query(ctx, `
		SELECT `+eventColumns+` FROM events
		WHERE ends_at <= now() AND `+eventaccess.Condition("events", "$1", "$3")+`
		ORDER BY starts_at DESC, id DESC
		LIMIT $2`, viewer.UserID, limit, viewer.SeesAll)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Event])
}

// List returns all events for the management (latest start first) and the total count.
func (s *Store) List(ctx context.Context, limit, offset int) ([]Event, int, error) {
	rows, err := s.db.Query(ctx, `
		SELECT `+eventColumns+`, count(*) OVER () AS total FROM events
		ORDER BY starts_at DESC, id DESC
		LIMIT $2 OFFSET $3`, 0, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	// The total count is in every row via a window function – so one query is enough.
	return database.CollectRowsWithTotal[Event](rows)
}

// Get returns an event; IsAttending refers to viewerID. It does not ask whether the viewer may
// see a restricted event: the gate in internal/server has done that for every address below
// /events/{id}, and the management sees all.
func (s *Store) Get(ctx context.Context, id, viewerID int64) (Event, error) {
	return getEvent(ctx, s.db, id, viewerID)
}

// getEvent is Get for the pool and for a transaction: Create and Update return what they saved, also if
// somebody deletes the event right after the commit.
func getEvent(ctx context.Context, q database.Querier, id, viewerID int64) (Event, error) {
	rows, err := q.Query(ctx, `SELECT `+eventColumns+` FROM events WHERE id = $2`, viewerID, id)
	if err != nil {
		return Event{}, err
	}
	event, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Event])
	if errors.Is(err, pgx.ErrNoRows) {
		return Event{}, ErrNotFound
	}
	return event, err
}

// ---------- Writing ----------

// Create creates an event with the roles that see it. Check location, seating plan and roles
// beforehand (validate in the service); the
// foreign keys refuse what is gone since then (ErrLocationNotFound, ErrSeatingPlanNotFound – also for
// a seating plan of another location).
func (s *Store) Create(ctx context.Context, input Input) (Event, error) {
	var event Event
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var eventID int64
		err := tx.QueryRow(ctx, `
			INSERT INTO events (name, starts_at, ends_at, max_participants, min_age, registration_opens_at,
				location_id, seating_plan_id, max_tournament_tokens, can_orga_join_tournaments, entry_fee_cents,
				seat_reservation_opens_at, seat_reservation_closes_at, is_restricted)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
			RETURNING id`, input.Name, input.StartsAt, input.EndsAt, input.MaxParticipants, input.MinAge,
			input.RegistrationOpensAt, input.LocationID, input.SeatingPlanID, input.MaxTournamentTokens,
			input.CanOrgaJoinTournaments, input.EntryFeeCents, input.SeatReservationOpensAt,
			input.SeatReservationClosesAt, input.IsRestricted).Scan(&eventID)
		if err != nil {
			return referenceError(err)
		}
		if err := saveVisibleRoles(ctx, tx, eventID, input); err != nil {
			return err
		}
		event, err = getEvent(ctx, tx, eventID, 0)
		return err
	})
	if err != nil {
		return Event{}, err
	}
	return event, nil
}

// Update saves name, period, registration rules, entry fee, location, seating plan, seat
// selection window, the tournament settings and the visibility of an event. A changed entry fee does not touch
// payments made before (they keep their own amount). If the event is not over, the seats of everybody who may not have
// one (any more) are freed and returned: people who have not paid, once a free event costs an entry fee.
//
// ErrSeatsReserved if the seating plan changes while seats of the event are reserved or blocked – the foreign key of
// event_seats refuses it (see 0024_event_seats). ErrLocationNotFound and ErrSeatingPlanNotFound as in Create.
//
// loadedUpdatedAt is updated_at of the event as the form was loaded: if somebody has saved it since then, nothing is
// saved and ErrChanged comes back; ErrNotFound if the event is gone. Only this function writes updated_at, so nothing
// else (registrations, seats, payments) makes an open form outdated.
func (s *Store) Update(ctx context.Context, id int64, loadedUpdatedAt time.Time, input Input) (Event, []seats.ReleasedSeat, error) {
	var event Event
	var releasedSeats []seats.ReleasedSeat
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock the event. Blocks of the old seating plan that the orga lifted for this event go with the plan; they
		// would stop the change (see seats.DeleteLiftedPlanBlocksOfOtherPlans)
		if err := seats.DeleteLiftedPlanBlocksOfOtherPlans(ctx, tx, id, input.SeatingPlanID); err != nil {
			return err
		}

		// 2. Compare the state behind the lock, in a statement of its own (it sees what was saved while waiting)
		var updatedAt time.Time
		err := tx.QueryRow(ctx, `SELECT updated_at FROM events WHERE id = $1`, id).Scan(&updatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !updatedAt.Equal(loadedUpdatedAt) {
			return ErrChanged
		}

		// 3. Save the event – once, see "one row per transaction" in .claude/rules/database.md – and its roles
		_, err = tx.Exec(ctx, `
			UPDATE events SET name = $2, starts_at = $3, ends_at = $4, max_participants = $5, min_age = $6,
				registration_opens_at = $7, location_id = $8, seating_plan_id = $9, max_tournament_tokens = $10,
				can_orga_join_tournaments = $11, entry_fee_cents = $12, seat_reservation_opens_at = $13,
				seat_reservation_closes_at = $14, is_restricted = $15, updated_at = now()
			WHERE id = $1`, id, input.Name, input.StartsAt, input.EndsAt, input.MaxParticipants, input.MinAge,
			input.RegistrationOpensAt, input.LocationID, input.SeatingPlanID, input.MaxTournamentTokens,
			input.CanOrgaJoinTournaments, input.EntryFeeCents, input.SeatReservationOpensAt, input.SeatReservationClosesAt,
			input.IsRestricted)
		if err != nil {
			return referenceError(err)
		}
		if err := saveVisibleRoles(ctx, tx, id, input); err != nil {
			return err
		}
		if event, err = getEvent(ctx, tx, id, 0); err != nil || event.HasEnded() {
			return err
		}

		// 4. Seats nobody may have any more; last, because they come after the roles in the lock order
		releasedSeats, err = seats.ReleaseAllIneligible(ctx, tx, id)
		return err
	})
	if err != nil {
		return Event{}, nil, err
	}
	return event, releasedSeats, nil
}
