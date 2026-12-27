package database

// Tests for detecting PostgreSQL errors with constructed *pgconn.PgError.

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// TestIsUniqueViolation checks code and index names, also behind fmt.Errorf(%w).
func TestIsUniqueViolation(t *testing.T) {
	duplicateName := fmt.Errorf("speichern: %w", &pgconn.PgError{Code: "23505", ConstraintName: "locations_name_key"})
	cases := []struct {
		name           string
		err            error
		constraintName string
		want           bool
	}{
		{"passender Index", duplicateName, "locations_name_key", true},
		{"anderer Index", duplicateName, "roles_name_key", false},
		{"beliebiger Index", duplicateName, "", true},
		{"anderer Code", &pgconn.PgError{Code: "23503", ConstraintName: "locations_name_key"}, "locations_name_key", false},
		{"kein PostgreSQL-Fehler", errors.New("kaputt"), "", false},
		{"nil", nil, "", false},
	}
	for _, testCase := range cases {
		if got := IsUniqueViolation(testCase.err, testCase.constraintName); got != testCase.want {
			t.Errorf("%s: IsUniqueViolation = %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

// TestIsForeignKeyViolation checks that 23503 and 23001 count, and others do not.
func TestIsForeignKeyViolation(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"23503", &pgconn.PgError{Code: "23503"}, true},
		{"23001 (RESTRICT)", fmt.Errorf("löschen: %w", &pgconn.PgError{Code: "23001"}), true},
		{"23505", &pgconn.PgError{Code: "23505"}, false},
		{"kein PostgreSQL-Fehler", errors.New("kaputt"), false},
	}
	for _, testCase := range cases {
		if got := IsForeignKeyViolation(testCase.err); got != testCase.want {
			t.Errorf("%s: IsForeignKeyViolation = %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

// TestViolatedConstraintName checks the name and the empty value without a PostgreSQL error.
func TestViolatedConstraintName(t *testing.T) {
	if got := ViolatedConstraintName(&pgconn.PgError{Code: "23505", ConstraintName: "users_email_key"}); got != "users_email_key" {
		t.Errorf("Name = %q", got)
	}
	if got := ViolatedConstraintName(errors.New("kaputt")); got != "" {
		t.Errorf("Name without PostgreSQL error = %q", got)
	}
}
