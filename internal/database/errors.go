package database

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

// Errors the stores of all areas share. An area wraps them in its own value
// (fmt.Errorf("news post: %w", ErrNotFound)), so that its callers can check for that one and
// web.TranslateStoreError answers all of them the same way.
var (
	// ErrNotFound: the record does not exist or is not visible to the caller.
	ErrNotFound = errors.New("not found")
	// ErrChanged: the record was saved by somebody else after the caller loaded it.
	ErrChanged = errors.New("changed since it was loaded")
)

// ---------- Recognizing PostgreSQL errors ----------
//
// The stores translate certain database errors (duplicate name, reference to
// something that does not exist) into their own errors. The check for the codes of
// PostgreSQL is only here, so that not every package needs a copy.

// SQLSTATE error codes of PostgreSQL that the stores evaluate.
const (
	restrictViolationCode   = "23001" // deletion prevented by ON DELETE RESTRICT
	foreignKeyViolationCode = "23503" // reference to something that is (no longer) there or still in use
	uniqueViolationCode     = "23505" // unique index violated
)

// IsUniqueViolation reports whether err is the violation of the unique index
// constraintName. An empty constraintName matches any index.
func IsUniqueViolation(err error, constraintName string) bool {
	var postgresError *pgconn.PgError
	return errors.As(err, &postgresError) && postgresError.Code == uniqueViolationCode &&
		(constraintName == "" || postgresError.ConstraintName == constraintName)
}

// IsForeignKeyViolation reports whether err is the violation of a foreign key.
// Why two codes: on insert and with ON DELETE NO ACTION PostgreSQL reports
// 23503, but on delete with ON DELETE RESTRICT its own code 23001 – for
// the stores both mean the same ("still in use" or "does not exist").
func IsForeignKeyViolation(err error) bool {
	var postgresError *pgconn.PgError
	return errors.As(err, &postgresError) &&
		(postgresError.Code == foreignKeyViolationCode || postgresError.Code == restrictViolationCode)
}

// ViolatedConstraintName returns the name of the violated index or
// foreign key if err is an error from PostgreSQL, otherwise "".
// Needed where a store returns its own error per index.
func ViolatedConstraintName(err error) string {
	var postgresError *pgconn.PgError
	if errors.As(err, &postgresError) {
		return postgresError.ConstraintName
	}
	return ""
}
