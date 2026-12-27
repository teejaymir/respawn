package events

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"respawn/internal/auth"
	"respawn/internal/database"
	"respawn/internal/payments"
	"respawn/internal/seats"
	"respawn/internal/teamplan"
	"respawn/internal/tournaments"
	"respawn/web"
)

// TestReferenceError checks which foreign key stands for what; the save itself is covered by test/e2e.
func TestReferenceError(t *testing.T) {
	const foreignKey = "23503"
	for constraintName, want := range map[string]error{
		"events_location_id_fkey":                    ErrLocationNotFound,
		"events_seating_plan_id_location_id_fkey":    ErrSeatingPlanNotFound,
		"event_seats_event_plan_fkey":                ErrSeatsReserved,
		"event_attendees_event_id_fkey":              ErrNotFound,
		"event_attendees_user_id_fkey":               ErrAccountNotFound,
		"event_attendees_checked_in_by_user_id_fkey": ErrAccountNotFound,
	} {
		violation := fmt.Errorf("saving: %w", &pgconn.PgError{Code: foreignKey, ConstraintName: constraintName})
		if got := referenceError(violation); !errors.Is(got, want) {
			t.Errorf("%s: referenceError = %v, want %v", constraintName, got, want)
		}
	}

	for name, err := range map[string]error{
		"unknown foreign key":               &pgconn.PgError{Code: foreignKey, ConstraintName: "event_payments_event_id_fkey"},
		"other violation of the constraint": &pgconn.PgError{Code: "40P01", ConstraintName: "events_location_id_fkey"},
		"no postgresql error":               errors.New("broken"),
		"no error":                          nil,
	} {
		if got := referenceError(err); got != err {
			t.Errorf("%s: referenceError = %v, want it unchanged", name, got)
		}
	}
}

// TestGoneError checks that every error for a missing event, account or registration becomes its 404, whichever area
// reports it, and that something else that is missing is not mistaken for one of them.
func TestGoneError(t *testing.T) {
	broken := errors.New("broken")
	for _, testCase := range []struct {
		name string
		err  error
		want error
	}{
		{"event", ErrNotFound, web.ErrEventNotFound},
		{"event of the seats", seats.ErrEventNotFound, web.ErrEventNotFound},
		{"event of the tournaments", tournaments.ErrEventNotFound, web.ErrEventNotFound},
		{"payment that went with its event", payments.ErrNotFound, web.ErrEventNotFound},
		{"account of a foreign key", ErrAccountNotFound, web.ErrAccountNotFound},
		{"account", auth.ErrNotFound, web.ErrAccountNotFound},
		{"registration", ErrAttendeeNotFound, errAttendeeNotFound},
		{"event saved by somebody else", ErrChanged, web.ErrFormOutdated},
		{"team plan", teamplan.ErrPlanNotFound, teamplan.ErrPlanNotFound},
		{"other error", broken, broken},
		{"no error", nil, nil},
	} {
		if got := goneError(testCase.err); got != testCase.want {
			t.Errorf("%s: goneError = %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

// TestMissingErrors checks that everything that can be missing here is a database.ErrNotFound for whoever
// only wants to know that, and that the errors still tell the things apart.
func TestMissingErrors(t *testing.T) {
	missing := []error{ErrNotFound, ErrAttendeeNotFound, ErrAccountNotFound, ErrLocationNotFound, ErrSeatingPlanNotFound}
	for i, err := range missing {
		if !errors.Is(err, database.ErrNotFound) {
			t.Errorf("%v does not wrap database.ErrNotFound", err)
		}
		for j, other := range missing {
			if i != j && errors.Is(err, other) {
				t.Errorf("%v counts as %v", err, other)
			}
		}
	}
}

// TestLocationFieldError checks that a location or seating plan refused at the save becomes an error of its field.
// Above all it must not pass as a missing record: the page would then say that the event is gone.
func TestLocationFieldError(t *testing.T) {
	for want, err := range map[string]error{"location_id": ErrLocationNotFound, "seating_plan_id": ErrSeatingPlanNotFound} {
		var fieldErrors web.FieldErrors
		if got := locationFieldError(err); !errors.As(got, &fieldErrors) || len(fieldErrors) != 1 || fieldErrors[want] == "" || errors.Is(got, database.ErrNotFound) {
			t.Errorf("%v: got %v, want a message at %s", err, got, want)
		}
	}
	reserved, ok := locationFieldError(ErrSeatsReserved).(web.FieldErrors)
	if !ok || reserved["seating_plan_id"] == "" {
		t.Errorf("reserved seats: got %v, want a message at seating_plan_id", reserved)
	}
	for _, err := range []error{nil, ErrNotFound, errors.New("broken")} {
		if got := locationFieldError(err); got != err {
			t.Errorf("%v: got %v, want it unchanged", err, got)
		}
	}
}
