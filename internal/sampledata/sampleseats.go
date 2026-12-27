// Sample seats of the test party (internal/seats): the seat selection is open, some paid
// participants and one orga member sit already – the other paid accounts can try choosing.

package sampledata

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/seats"
)

// sampleSeat is a reserved seat of the test party: who (e-mail) sits where.
type sampleSeat struct {
	Email string
	Seat  seats.Seat
}

// sampleSeatsOfTestParty lists the reserved seats: teilnehmer01 sits on A-12 (the seat of their
// sample support ticket), teilnehmer02–06 next to them and in the other rows, orga01 on D-01.
// teilnehmer07 and 08 have paid but no seat yet.
func sampleSeatsOfTestParty() []sampleSeat {
	return []sampleSeat{
		{sampleEmail("teilnehmer01"), seats.Seat{Group: "A", Number: 12}},
		{sampleEmail("teilnehmer02"), seats.Seat{Group: "A", Number: 13}},
		{sampleEmail("teilnehmer03"), seats.Seat{Group: "A", Number: 2}},
		{sampleEmail("teilnehmer04"), seats.Seat{Group: "B", Number: 5}},
		{sampleEmail("teilnehmer05"), seats.Seat{Group: "B", Number: 6}},
		{sampleEmail("teilnehmer06"), seats.Seat{Group: "C", Number: 1}},
		{sampleEmail("orga01"), seats.Seat{Group: "D", Number: 1}},
	}
}

// createSampleSeats reserves the seats of sampleSeatsOfTestParty through the service – as the orga
// does it, so the same checks run as in the management. Its hook has no receivers: nobody is told.
func createSampleSeats(ctx context.Context, db *pgxpool.Pool, eventID int64, userIDsByEmail map[string]int64, log *slog.Logger) error {
	seatService := seats.NewService(db, log)
	for _, sample := range sampleSeatsOfTestParty() {
		if _, err := seatService.Assign(ctx, eventID, userIDsByEmail[sample.Email], sample.Seat, ""); err != nil {
			return fmt.Errorf("beispiel-platz %s für %s: %w", sample.Seat.Label(), sample.Email, err)
		}
	}
	return nil
}
