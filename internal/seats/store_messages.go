// Database access for what the messages of internal/notifications need: open seat selections, who still has
// to choose, and the seat of a person.

package seats

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/attendance"
)

// ListOpenSelections returns the events whose seat selection is open at now (with seating plan,
// opened, not closed, the event not over) – for the notification core, which announces each
// opening once.
func (s *Store) ListOpenSelections(ctx context.Context, now time.Time) ([]OpenSelection, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, seat_reservation_opens_at FROM events
		WHERE seating_plan_id IS NOT NULL AND seat_reservation_opens_at <= $1
		  AND (seat_reservation_closes_at IS NULL OR seat_reservation_closes_at > $1) AND ends_at > $1
		ORDER BY id`, now)
	if err != nil {
		return nil, err
	}
	var (
		openSelections []OpenSelection
		openSelection  OpenSelection
	)
	_, err = pgx.ForEachRow(rows, []any{&openSelection.EventID, &openSelection.OpensAt}, func() error {
		openSelections = append(openSelections, openSelection)
		return nil
	})
	return openSelections, err
}

// ListUnseatedChoosers returns the accounts that pick their seat themselves and have none
// yet – who the opening of the seat selection is told to.
func (s *Store) ListUnseatedChoosers(ctx context.Context, eventID int64) ([]int64, error) {
	rows, err := s.db.Query(ctx, `
		SELECT user_id FROM event_attendees
		JOIN events ON events.id = event_attendees.event_id
		WHERE event_id = $1 AND `+attendance.TakesPlaceCondition("event_attendees.status", "events.entry_fee_cents")+`
		  AND NOT EXISTS (SELECT 1 FROM event_seats
		                  WHERE event_seats.event_id = event_attendees.event_id AND event_seats.user_id = event_attendees.user_id)
		ORDER BY user_id`, eventID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// GetSeatOf returns the seat of a person at the event; nil if they have none.
func (s *Store) GetSeatOf(ctx context.Context, eventID, userID int64) (*Seat, error) {
	var seat Seat
	err := s.db.QueryRow(ctx, `SELECT seat_group, seat_number FROM event_seats WHERE event_id = $1 AND user_id = $2`,
		eventID, userID).Scan(&seat.Group, &seat.Number)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &seat, nil
}
