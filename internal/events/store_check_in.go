// Database access of the check-in desk (admin_check_in.go): the list of the registrations with their
// check-in, the LAN card lookup, registering on site, marking a registration paid and checking in
// and out – one write per step, none of them triggers the next one.

package events

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/attendance"
	"respawn/internal/auth"
	"respawn/internal/database"
	"respawn/internal/locations"
	"respawn/internal/textcheck"
)

// ---------- Reading ----------

// Presence filter of the desk list (URL parameter filter).
const (
	presenceAll       = ""           // everybody
	presenceMissing   = "missing"    // not checked in yet
	presenceCheckedIn = "checked-in" // checked in
)

// CheckInFilter controls search, presence filter and paging of the desk list.
type CheckInFilter struct {
	// Query searches nickname, first and last name and clan; a registration also matches when its
	// LAN card has exactly this number. Empty = everybody.
	Query    string
	Presence string // one of the presence… values
	Limit    int
	Offset   int
}

// CheckInAttendee is a registration as the desk needs it.
type CheckInAttendee struct {
	UserID    int64     `db:"user_id"`
	Nickname  string    `db:"nickname"`
	FirstName string    `db:"first_name"`
	LastName  string    `db:"last_name"`
	IsActive  bool      `db:"is_active"`
	BirthDate time.Time `db:"birth_date"` // zero date = missing
	Status    string    `db:"status"`
	// CheckedInAt is when the person arrived (nil = not checked in), CheckedInByNickname who sat
	// at the desk (empty if not checked in or that account was deleted).
	CheckedInAt         *time.Time `db:"checked_in_at"`
	CheckedInByNickname string     `db:"checked_in_by_nickname"`
	// Seat in the seating plan (internal/seats); empty group = none
	SeatGroup  string `db:"seat_group"`
	SeatNumber int    `db:"seat_number"`
	// HasPendingPayment: PayPal holds a captured payment of the person that it still checks.
	HasPendingPayment bool `db:"has_pending_payment"`
}

// SeatLabel returns the seat of the registration ("A-07"); empty without seat.
func (attendee CheckInAttendee) SeatLabel() string {
	if attendee.SeatGroup == "" {
		return ""
	}
	return locations.SeatLabel(attendee.SeatGroup, attendee.SeatNumber)
}

// StatusLabel returns the status for the user interface ("angemeldet", "bezahlt", "Orga").
func (attendee CheckInAttendee) StatusLabel() string {
	return attendance.StatusLabel(attendee.Status)
}

// checkInColumns and checkInTables select a CheckInAttendee; the event is event_attendees.event_id.
const (
	checkInColumns = `users.id AS user_id, users.nickname, users.first_name, users.last_name, users.is_active,
		COALESCE(users.birth_date, '0001-01-01') AS birth_date,
		event_attendees.status, event_attendees.checked_in_at,
		COALESCE((SELECT nickname FROM users AS desk_user
		          WHERE desk_user.id = event_attendees.checked_in_by_user_id), '') AS checked_in_by_nickname,
		COALESCE(event_seats.seat_group, '') AS seat_group, COALESCE(event_seats.seat_number, 0) AS seat_number,
		EXISTS (SELECT 1 FROM event_payment_shares AS share
		        WHERE share.event_id = event_attendees.event_id AND share.user_id = event_attendees.user_id
		          AND share.status = 'pending') AS has_pending_payment`
	checkInTables = `event_attendees
		JOIN users ON users.id = event_attendees.user_id
		LEFT JOIN event_seats ON event_seats.event_id = event_attendees.event_id
		     AND event_seats.user_id = event_attendees.user_id`
)

// searchedLANCardID turns a search text into the LAN card number to compare with. Like
// database.SearchPattern it drops what PostgreSQL refuses first, so both are empty for the same searches.
func searchedLANCardID(query string) string {
	return auth.NormalizeLANCardID(textcheck.MakeStorable(query))
}

// ListCheckInAttendees returns one page of the desk list, sorted by nickname, and the total
// number of hits.
func (s *Store) ListCheckInAttendees(ctx context.Context, eventID int64, filter CheckInFilter) ([]CheckInAttendee, int, error) {
	// A text search finds parts of names; the LAN card only counts as a whole number, or a few
	// digits would pull up strangers
	rows, err := s.db.Query(ctx, `
		SELECT `+checkInColumns+`, count(*) OVER () AS total
		FROM `+checkInTables+`
		WHERE event_attendees.event_id = $1
		  AND ($2 = '' OR users.nickname ILIKE $2 OR users.first_name ILIKE $2 OR users.last_name ILIKE $2
		       OR users.first_name || ' ' || users.last_name ILIKE $2 OR users.clan ILIKE $2
		       OR users.lan_card_id = $3)
		  AND ($4 = '' OR (event_attendees.checked_in_at IS NOT NULL) = ($4 = '`+presenceCheckedIn+`'))
		ORDER BY lower(users.nickname), users.id
		LIMIT $5 OFFSET $6`,
		eventID, database.SearchPattern(filter.Query), searchedLANCardID(filter.Query), filter.Presence, filter.Limit, filter.Offset)
	if err != nil {
		return nil, 0, err
	}
	return database.CollectRowsWithTotal[CheckInAttendee](rows)
}

// GetCheckInAttendee returns one registration of the event; ErrAttendeeNotFound if the account
// is not registered for it – the object check of the person panel and its form.
func (s *Store) GetCheckInAttendee(ctx context.Context, eventID, userID int64) (CheckInAttendee, error) {
	rows, err := s.db.Query(ctx, `
		SELECT `+checkInColumns+` FROM `+checkInTables+`
		WHERE event_attendees.event_id = $1 AND event_attendees.user_id = $2`, eventID, userID)
	if err != nil {
		return CheckInAttendee{}, err
	}
	attendee, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[CheckInAttendee])
	if errors.Is(err, pgx.ErrNoRows) {
		return CheckInAttendee{}, ErrAttendeeNotFound
	}
	return attendee, err
}

// FindAttendeeByLANCard returns the registration of the event whose LAN card has exactly the
// number query (a scan at the desk); 0 = none. The presence filter does not apply: a card finds
// its person wherever the list stands.
func (s *Store) FindAttendeeByLANCard(ctx context.Context, eventID int64, query string) (int64, error) {
	cardNumber := searchedLANCardID(query)
	if cardNumber == "" {
		return 0, nil
	}
	var userID int64
	err := s.db.QueryRow(ctx, `
		SELECT users.id FROM event_attendees
		JOIN users ON users.id = event_attendees.user_id
		WHERE event_attendees.event_id = $1 AND users.lan_card_id = $2`, eventID, cardNumber).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return userID, err
}

// CheckInCounts are the numbers of the top bar: CheckedIn of Expected people.
type CheckInCounts struct {
	CheckedIn int
	Expected  int
}

// CountCheckIns counts who is in and who is expected: paid participants and the orga – with
// isUnpaidExpected (event without entry fee) every registration – and in any case everybody who
// is checked in already, so the first number never exceeds the second.
func (s *Store) CountCheckIns(ctx context.Context, eventID int64, isUnpaidExpected bool) (CheckInCounts, error) {
	var counts CheckInCounts
	err := s.db.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE checked_in_at IS NOT NULL)::int,
		       count(*) FILTER (WHERE status IN ('paid', 'orga') OR checked_in_at IS NOT NULL OR $2)::int
		FROM event_attendees WHERE event_id = $1`, eventID, isUnpaidExpected).
		Scan(&counts.CheckedIn, &counts.Expected)
	return counts, err
}

// CheckInCandidate is an account the desk can register on site.
type CheckInCandidate struct {
	ID        int64     `db:"id"`
	Nickname  string    `db:"nickname"`
	FirstName string    `db:"first_name"`
	LastName  string    `db:"last_name"`
	BirthDate time.Time `db:"birth_date"` // zero date = missing
}

// SearchCheckInCandidates returns up to limit active accounts that are not registered for the
// event and match query – the same people as SearchCandidates. Empty query = no hits.
func (s *Store) SearchCheckInCandidates(ctx context.Context, eventID int64, query string, limit int) ([]CheckInCandidate, error) {
	searchPattern := database.SearchPattern(query)
	if searchPattern == "" {
		return nil, nil
	}
	rows, err := s.db.Query(ctx, `
		SELECT users.id, users.nickname, users.first_name, users.last_name,
		       COALESCE(users.birth_date, '0001-01-01') AS birth_date
		FROM users
		WHERE `+candidateCondition+`
		ORDER BY lower(users.nickname), users.id
		LIMIT $3`, eventID, searchPattern, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[CheckInCandidate])
}

// ---------- Writing ----------

// CheckIn records that a registered person has arrived. Without allowsUnpaid (event with an
// entry fee) only paid participants and the orga get in (ErrCheckInUnpaid). A person who is
// checked in already stays as they are: the earlier time comes back, nil = checked in now.
// The condition sits in the UPDATE itself, so two desks cannot check the same person in twice.
// ErrAccountNotFound if the account at the desk is gone.
func (s *Store) CheckIn(ctx context.Context, eventID, userID, deskUserID int64, allowsUnpaid bool) (*time.Time, error) {
	result, err := s.db.Exec(ctx, `
		UPDATE event_attendees SET checked_in_at = now(), checked_in_by_user_id = $3
		WHERE event_id = $1 AND user_id = $2 AND checked_in_at IS NULL AND (status <> 'registered' OR $4)`,
		eventID, userID, deskUserID, allowsUnpaid)
	if err != nil || result.RowsAffected() == 1 {
		return nil, referenceError(err)
	}

	// Nothing changed: not registered, checked in already or not paid
	var checkedInAt *time.Time
	err = s.db.QueryRow(ctx, `SELECT checked_in_at FROM event_attendees WHERE event_id = $1 AND user_id = $2`,
		eventID, userID).Scan(&checkedInAt)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, ErrAttendeeNotFound
	case err != nil:
		return nil, err
	case checkedInAt == nil:
		return nil, ErrCheckInUnpaid
	}
	return checkedInAt, nil
}

// UndoCheckIn takes a check-in back (a wrong click, the wrong person). A person who is not
// checked in stays that way; ErrAttendeeNotFound if they are not registered.
func (s *Store) UndoCheckIn(ctx context.Context, eventID, userID int64) error {
	result, err := s.db.Exec(ctx, `
		UPDATE event_attendees SET checked_in_at = NULL, checked_in_by_user_id = NULL
		WHERE event_id = $1 AND user_id = $2`, eventID, userID)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return ErrAttendeeNotFound
	}
	return nil
}

// MarkPaid turns "registered" into "paid" (the person paid at the desk) without checking them in.
// Any other status is left alone (ErrNotAwaitingPayment), so a crafted request cannot turn an
// orga registration into a paid one; ErrPaymentPending while PayPal checks a payment.
//
// The registration is locked first: a payment that is being completed (internal/payments, completeInTx)
// holds that lock while PayPal captures, so this waits for it and then sees its outcome.
func (s *Store) MarkPaid(ctx context.Context, eventID, userID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock the registration
		var status string
		err := tx.QueryRow(ctx, `SELECT status FROM event_attendees WHERE event_id = $1 AND user_id = $2 FOR UPDATE`,
			eventID, userID).Scan(&status)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAttendeeNotFound
		}
		if err != nil {
			return err
		}
		if status != attendance.StatusRegistered {
			return ErrNotAwaitingPayment
		}

		// 2. Money on its way through PayPal
		if err := refusePendingPayment(ctx, tx, eventID, userID); err != nil {
			return err
		}

		// 3. Paid
		_, err = tx.Exec(ctx, `UPDATE event_attendees SET status = 'paid' WHERE event_id = $1 AND user_id = $2`,
			eventID, userID)
		return err
	})
}

// RegisterAttendee registers an account on site with status "registered", not checked in. An
// existing registration is never touched (ErrAlreadyRegistered) – AddAttendeeWithStatus would
// overwrite its status. ErrNotFound or ErrAccountNotFound if the event or the account is gone.
func (s *Store) RegisterAttendee(ctx context.Context, eventID, userID int64) error {
	result, err := s.db.Exec(ctx, `
		INSERT INTO event_attendees (event_id, user_id, status)
		VALUES ($1, $2, 'registered')
		ON CONFLICT (event_id, user_id) DO NOTHING`, eventID, userID)
	if err != nil {
		return referenceError(err)
	}
	if result.RowsAffected() == 0 {
		return ErrAlreadyRegistered
	}
	return nil
}

// refusePendingPayment returns ErrPaymentPending if PayPal still checks a payment of the person.
// A statement of its own, so it sees what was committed while the transaction waited for a lock.
func refusePendingPayment(ctx context.Context, tx pgx.Tx, eventID, userID int64) error {
	var hasPendingPayment bool
	err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM event_payment_shares
		               WHERE event_id = $1 AND user_id = $2 AND status = 'pending')`,
		eventID, userID).Scan(&hasPendingPayment)
	if err == nil && hasPendingPayment {
		return ErrPaymentPending
	}
	return err
}
