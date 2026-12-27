// Database access for users, roles and sessions: what all parts of the store share. The queries are in the
// files store_….go, one per topic.

package auth

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/database"
)

// Errors that handlers specifically translate into messages for the user.
var (
	// ErrNotFound: there is no such account, role or session (any more).
	ErrNotFound = fmt.Errorf("account or role: %w", database.ErrNotFound)
	// ErrChanged: somebody else has saved the account or role since the form was loaded.
	ErrChanged            = fmt.Errorf("account or role: %w", database.ErrChanged)
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrUserInactive       = errors.New("auth: user inactive")
	ErrEmailTaken         = errors.New("auth: email taken")
	ErrNicknameTaken      = errors.New("auth: nickname taken")
	ErrLANCardTaken       = errors.New("auth: lan card taken")
	ErrRoleNameTaken      = errors.New("auth: role name taken")
	// ErrKeycloakGroupTaken: another role already uses this Keycloak group.
	ErrKeycloakGroupTaken = errors.New("keycloak group already used by another role")
	ErrLastSuperuser      = errors.New("auth: last active administrator")
	ErrFirstAdmin         = errors.New("first administrator is protected")
	ErrSystemRole         = errors.New("auth: system role")
	ErrSetupDone          = errors.New("auth: setup already done")
	// ErrKeycloakSubjectTaken: another account is already linked to this Keycloak user.
	ErrKeycloakSubjectTaken = errors.New("keycloak subject already linked")
)

// Store encapsulates all SQL queries of the package.
type Store struct {
	db *pgxpool.Pool
}

// NewStore creates a store on the shared connection pool. It also computes the hash that unknown addresses
// are checked against (see dummyPasswordHash).
func NewStore(db *pgxpool.Pool) *Store {
	dummyPasswordHash()
	return &Store{db: db}
}

// requireRow turns the result of an UPDATE that hit no row into ErrNotFound: the account or role is gone,
// possibly deleted while the statement waited for it.
func requireRow(result pgconn.CommandTag, err error) error {
	if err != nil {
		return mapUniqueViolation(err)
	}
	if result.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// mapUniqueViolation translates violations of UNIQUE indexes (code 23505) into
// our own errors. The index names come from migration 0001_accounts.
func mapUniqueViolation(err error) error {
	if database.IsUniqueViolation(err, "") {
		switch database.ViolatedConstraintName(err) {
		case "users_email_key":
			return ErrEmailTaken
		case "users_nickname_key":
			return ErrNicknameTaken
		case "users_lan_card_id_key":
			return ErrLANCardTaken
		case "users_keycloak_subject_key":
			return ErrKeycloakSubjectTaken
		case "roles_name_key":
			return ErrRoleNameTaken
		case "roles_keycloak_group_id_key":
			return ErrKeycloakGroupTaken
		}
	}
	return err
}

// superuserLockID serializes all changes that could remove the last admin
// (advisory lock; the number is arbitrary but unique within the project).
const superuserLockID = 7164201

// withSuperuserCheck runs change in a transaction and aborts if afterwards no
// active user with the superuser role exists anymore.
func (s *Store) withSuperuserCheck(ctx context.Context, change func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, int64(superuserLockID)); err != nil {
			return err
		}
		if err := change(tx); err != nil {
			return err
		}
		var superuserRemains bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM users u
				JOIN user_roles ur ON ur.user_id = u.id
				JOIN roles r ON r.id = ur.role_id
				WHERE u.is_active AND r.is_superuser
			)`).Scan(&superuserRemains); err != nil {
			return err
		}
		if !superuserRemains {
			return ErrLastSuperuser
		}
		return nil
	})
}
