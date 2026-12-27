// Database access for the registrations of an event: registering, withdrawing and status changes with
// what goes along with them, the participant list and the search for people to register. The check-in
// desk has its own queries in store_check_in.go.

package events

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"respawn/internal/attendance"
	"respawn/internal/database"
	"respawn/internal/seats"
	"respawn/internal/teamplan"
)

// ---------- Writing ----------

// AddAttendee registers a user for an event and reports whether the registration is new. If
// they are already registered, nothing happens (double click, second tab) and it reports false.
// ErrNotFound or ErrAccountNotFound if the event or the account is gone.
func (s *Store) AddAttendee(ctx context.Context, eventID, userID int64) (bool, error) {
	result, err := s.db.Exec(ctx, `
		INSERT INTO event_attendees (event_id, user_id) VALUES ($1, $2)
		ON CONFLICT DO NOTHING`, eventID, userID)
	if err != nil {
		return false, referenceError(err)
	}
	return result.RowsAffected() == 1, nil
}

// AttendeeSaveResult tells what a change of a registration by the orga changed besides the status.
type AttendeeSaveResult struct {
	IsNew bool // the registration is new (false = only the status of an existing one was set)
	// HasLeftTeam: the person was orga and is not any more; their attendance and shifts are gone.
	HasLeftTeam bool
	// ReleasedSeat is the seat the person lost because the new status may not hold one
	// (seats.ReleaseIfIneligible); nil = none.
	ReleasedSeat *seats.Seat
}

// AddAttendeeWithStatus registers a user with the given status –
// for the orga in the admin. If they are already registered, only the status is set.
// Nobody checks age, participant limit and registration start here: the orga may
// deliberately skip them (only Service.Register checks the rules). What the new status
// no longer allows goes in the same transaction (see removeWhatStatusForbids). ErrNotFound or
// ErrAccountNotFound if the event or the account is gone.
func (s *Store) AddAttendeeWithStatus(ctx context.Context, eventID, userID int64, status string) (AttendeeSaveResult, error) {
	var result AttendeeSaveResult
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		oldStatus, err := lockAttendeeStatus(ctx, tx, eventID, userID)
		if err != nil && !errors.Is(err, ErrAttendeeNotFound) {
			return err
		}
		// xmax = 0 only for a row the INSERT created; a row updated by ON CONFLICT carries the
		// updating transaction in xmax – PostgreSQL's usual way to tell the two apart in one statement
		err = tx.QueryRow(ctx, `
			INSERT INTO event_attendees (event_id, user_id, status) VALUES ($1, $2, $3)
			ON CONFLICT (event_id, user_id) DO UPDATE SET status = EXCLUDED.status
			RETURNING xmax = 0`, eventID, userID, status).Scan(&result.IsNew)
		if err != nil {
			return referenceError(err)
		}
		return removeWhatStatusForbids(ctx, tx, eventID, userID, oldStatus, status, &result)
	})
	return result, err
}

// UpdateAttendeeStatus changes the status of an existing registration;
// ErrAttendeeNotFound if the user is not (anymore) registered. What the new status no longer
// allows goes in the same transaction (see removeWhatStatusForbids).
func (s *Store) UpdateAttendeeStatus(ctx context.Context, eventID, userID int64, status string) (AttendeeSaveResult, error) {
	var result AttendeeSaveResult
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		oldStatus, err := lockAttendeeStatus(ctx, tx, eventID, userID)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE event_attendees SET status = $3 WHERE event_id = $1 AND user_id = $2`, eventID, userID, status); err != nil {
			return err
		}
		return removeWhatStatusForbids(ctx, tx, eventID, userID, oldStatus, status, &result)
	})
	return result, err
}

// lockAttendeeStatus locks a registration until the end of the transaction and returns its status;
// ErrAttendeeNotFound if there is none. The lock is the one an UPDATE of the status takes anyway.
func lockAttendeeStatus(ctx context.Context, tx pgx.Tx, eventID, userID int64) (string, error) {
	var status string
	err := tx.QueryRow(ctx, `
		SELECT status FROM event_attendees WHERE event_id = $1 AND user_id = $2 FOR NO KEY UPDATE`,
		eventID, userID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrAttendeeNotFound
	}
	return status, err
}

// removeWhatStatusForbids takes away what the new status of a registration no longer allows and notes it
// in result: the seat, and for everybody who is not orga the attendance and the shifts. It runs in the
// transaction that changed the status and holds the registration, so neither a reservation (seats.Store.Reserve
// locks the registration) nor an entry in the team planning slips in between. The clean-up does not ask for
// the old status, so entries left over from earlier go as well.
func removeWhatStatusForbids(ctx context.Context, tx pgx.Tx, eventID, userID int64, oldStatus, newStatus string, result *AttendeeSaveResult) error {
	var err error
	if result.ReleasedSeat, err = seats.ReleaseIfIneligible(ctx, tx, eventID, userID); err != nil {
		return err
	}
	if newStatus == attendance.StatusOrga {
		return nil
	}
	result.HasLeftTeam = oldStatus == attendance.StatusOrga
	return teamplan.RemoveMemberInTx(ctx, tx, eventID, userID)
}

// RemoveAttendee removes a user from an event – for the orga, whatever the status and the
// payments (the service tells about money PayPal holds). Their seat goes with the registration
// (foreign key of event_seats). If they were not registered, nothing happens. Withdrawing on one's own request goes through WithdrawAttendee.
func (s *Store) RemoveAttendee(ctx context.Context, eventID, userID int64) error {
	_, err := s.db.Exec(ctx, `DELETE FROM event_attendees WHERE event_id = $1 AND user_id = $2`, eventID, userID)
	return err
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

// ---------- Reading ----------

// AttendeeFilter controls search, status filter and paging in the participant list.
type AttendeeFilter struct {
	Query  string // searches nickname, name, email and clan
	Status string // empty = all, otherwise one of the AttendeeStatus values
	Limit  int    // 0 = all
	Offset int
}

// ListAttendees returns the registered users of an event in the order of
// registration with their seat, filtered by filter, and the total count.
func (s *Store) ListAttendees(ctx context.Context, eventID int64, filter AttendeeFilter) ([]Attendee, int, error) {
	rows, err := s.db.Query(ctx, `
		SELECT users.id AS user_id, users.nickname,
		       users.first_name || ' ' || users.last_name AS full_name, users.clan, users.email, users.is_active,
		       event_attendees.status, COALESCE(users.birth_date, '0001-01-01') AS birth_date,
		       event_attendees.created_at,
		       COALESCE(event_seats.seat_group, '') AS seat_group, COALESCE(event_seats.seat_number, 0) AS seat_number,
		       count(*) OVER () AS total
		FROM event_attendees
		JOIN users ON users.id = event_attendees.user_id
		LEFT JOIN event_seats ON event_seats.event_id = event_attendees.event_id AND event_seats.user_id = event_attendees.user_id
		WHERE event_attendees.event_id = $1
		  AND ($2 = '' OR users.nickname ILIKE $2 OR users.email ILIKE $2
		       OR users.first_name || ' ' || users.last_name ILIKE $2 OR users.clan ILIKE $2)
		  AND ($3 = '' OR event_attendees.status = $3)
		ORDER BY event_attendees.created_at, users.id
		LIMIT NULLIF($4, 0) OFFSET $5`,
		eventID, database.SearchPattern(filter.Query), filter.Status, filter.Limit, filter.Offset)
	if err != nil {
		return nil, 0, err
	}
	// The total count is in every row via a window function – so one query is enough.
	return database.CollectRowsWithTotal[Attendee](rows)
}

// Candidate is an account the orga can register for an event (search "Teilnehmer anmelden").
type Candidate struct {
	ID       int64  `db:"id"`
	Nickname string `db:"nickname"`
	FullName string `db:"full_name"` // "Vorname Nachname", like auth.Profile.FullName
	Email    string `db:"email"`
}

// candidateCondition selects the active accounts that are not registered for the event $1 and
// match the search pattern $2 – in nickname, email, name, clan or LAN card like the user list.
// Shared by the search "Teilnehmer anmelden" and the check-in desk, so both find the same people.
const candidateCondition = `users.is_active
	  AND (users.nickname ILIKE $2 OR users.email ILIKE $2
	       OR users.first_name || ' ' || users.last_name ILIKE $2 OR users.clan ILIKE $2
	       OR users.lan_card_id ILIKE $2)
	  AND NOT EXISTS (SELECT 1 FROM event_attendees
	                  WHERE event_attendees.event_id = $1 AND event_attendees.user_id = users.id)`

// SearchCandidates returns up to limit active accounts that are not registered for the event
// and match query – in nickname, email, name, clan or LAN card like the user list
// (auth.Store.ListUsers), ordered the same way. Empty query = no hits. The rules sit in SQL, so
// a search loads only the rows it shows, however many people are registered.
func (s *Store) SearchCandidates(ctx context.Context, eventID int64, query string, limit int) ([]Candidate, error) {
	searchPattern := database.SearchPattern(query)
	if searchPattern == "" {
		return nil, nil
	}
	rows, err := s.db.Query(ctx, `
		SELECT users.id, users.nickname, trim(users.first_name || ' ' || users.last_name) AS full_name, users.email
		FROM users
		WHERE `+candidateCondition+`
		ORDER BY lower(users.nickname), users.id
		LIMIT $3`, eventID, searchPattern, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Candidate])
}

// CountAttendeesByStatus counts the registrations of an event per status
// (unfiltered – for the summary above the list).
func (s *Store) CountAttendeesByStatus(ctx context.Context, eventID int64) (map[string]int, error) {
	rows, err := s.db.Query(ctx, `
		SELECT status, count(*)::int FROM event_attendees WHERE event_id = $1 GROUP BY status`, eventID)
	if err != nil {
		return nil, err
	}
	countsByStatus := map[string]int{}
	var (
		status string
		count  int
	)
	_, err = pgx.ForEachRow(rows, []any{&status, &count}, func() error {
		countsByStatus[status] = count
		return nil
	})
	return countsByStatus, err
}
