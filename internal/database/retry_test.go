package database

// Tests for starting a transaction again after a lock conflict. What WithoutWaiting does in PostgreSQL is
// covered by the integration tests (test/e2e/lock_order_late_rows_test.go).

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// TestRetryOnLockConflict checks which errors are repeated and how often.
func TestRetryOnLockConflict(t *testing.T) {
	deadlock := fmt.Errorf("delete: %w", &pgconn.PgError{Code: "40P01"})
	lockTaken := fmt.Errorf("lock: %w", &pgconn.PgError{Code: "55P03"})
	serializationFailure := &pgconn.PgError{Code: "40001"}
	otherError := errors.New("broken")
	cases := []struct {
		name         string
		results      []error // one per attempt
		want         error
		wantAttempts int
	}{
		{"success at once", []error{nil}, nil, 1},
		{"success after a deadlock", []error{deadlock, nil}, nil, 2},
		{"success after a taken lock", []error{lockTaken, nil}, nil, 2},
		{"success at the last attempt", []error{deadlock, lockTaken, nil}, nil, 3},
		{"deadlock every time", []error{deadlock, deadlock, deadlock, nil}, deadlock, 3},
		{"lock taken every time", []error{lockTaken, lockTaken, lockTaken, nil}, lockTaken, 3},
		{"another PostgreSQL error", []error{serializationFailure, nil}, serializationFailure, 1},
		{"another error", []error{otherError, nil}, otherError, 1},
		{"another error after a deadlock", []error{deadlock, otherError, nil}, otherError, 2},
	}
	for _, testCase := range cases {
		attempts := 0
		err := RetryOnLockConflict(context.Background(), func() error {
			attempts++
			return testCase.results[attempts-1]
		})
		if !errors.Is(err, testCase.want) || attempts != testCase.wantAttempts {
			t.Errorf("%s: %v after %d attempts, want %v after %d", testCase.name, err, attempts, testCase.want, testCase.wantAttempts)
		}
	}
}

// TestRetryOnLockConflictEndedContext checks that nothing is repeated once the request has ended.
func TestRetryOnLockConflictEndedContext(t *testing.T) {
	for _, code := range []string{"40P01", "55P03"} {
		ctx, cancel := context.WithCancel(context.Background())
		conflict := &pgconn.PgError{Code: code}
		attempts := 0
		err := RetryOnLockConflict(ctx, func() error {
			attempts++
			cancel()
			return conflict
		})
		if !errors.Is(err, conflict) || attempts != 1 {
			t.Errorf("%s: %v after %d attempts, want the conflict after 1", code, err, attempts)
		}
	}
}
