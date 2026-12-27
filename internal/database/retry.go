package database

// ---------- Starting a transaction again after a lock conflict ----------

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	deadlockDetectedCode = "40P01" // PostgreSQL ended this transaction because two waited for each other
	lockNotAvailableCode = "55P03" // a lock was taken and WithoutWaiting does not wait for it
	// maxLockAttempts limits the attempts of RetryOnLockConflict, the first one included.
	maxLockAttempts = 3
)

// isLockConflict reports whether err ended a transaction only because another one held a lock: a deadlock,
// or a lock that WithoutWaiting did not get. Once the other transaction is done, the same work succeeds.
func isLockConflict(err error) bool {
	var postgresError *pgconn.PgError
	return errors.As(err, &postgresError) &&
		(postgresError.Code == deadlockDetectedCode || postgresError.Code == lockNotAvailableCode)
}

// RetryOnLockConflict runs transact and repeats it, at most maxLockAttempts times in total, while
// it fails with a lock conflict. Every other error is returned at once, and so is the conflict when ctx
// has ended.
//
// It is for deletions whose cascade reaches into many areas, never a replacement for the fixed order
// of the locks. transact must be a whole transaction that does nothing outside the database (no
// request, no mail, no file) and that can start again from the beginning.
func RetryOnLockConflict(ctx context.Context, transact func() error) error {
	var err error
	for range maxLockAttempts {
		if err = transact(); !isLockConflict(err) || ctx.Err() != nil {
			return err
		}
	}
	return err
}

// WithoutWaiting runs lock, whose statements in tx take locks outside the fixed order. That is safe only
// because none of them waits: two transactions can block each other only if both wait. If a row is taken,
// lock fails and the whole transaction has to start again, so call this only within RetryOnLockConflict.
// The next attempt then waits for that row in the right order.
//
// PostgreSQL knows "do not wait" only per statement (NOWAIT). A lock timeout of one millisecond, the
// shortest there is, covers every statement of lock instead, foreign keys included.
func WithoutWaiting(ctx context.Context, tx pgx.Tx, lock func() error) error {
	if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '1ms'`); err != nil {
		return err
	}
	// After an error the transaction is over; another statement would only hide the reason
	if err := lock(); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `SET LOCAL lock_timeout TO DEFAULT`)
	return err
}
