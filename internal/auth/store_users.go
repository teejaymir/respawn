// Database access: reading accounts.

package auth

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
	"respawn/internal/textcheck"
)

// userColumns are the columns that scanUser expects (mind the order!).
const userColumns = `u.id, u.nickname, u.email, u.first_name, u.last_name,
	u.street, u.postal_code, u.city, u.birth_date, u.clan, COALESCE(u.lan_card_id, ''), u.is_active,
	u.last_login_at, u.created_at, u.updated_at, u.is_first_admin,
	u.password_hash IS NOT NULL, COALESCE(u.keycloak_subject, ''),
	u.email_confirmed_at, u.requires_email_confirmation, u.color_mode`

// scanUser reads a row into a User; extraColumns takes additional
// columns at the end (e.g. count(*) OVER ()).
func scanUser(row pgx.Row, extraColumns ...any) (User, error) {
	var (
		user      User
		birthDate *time.Time // NULL = not provided yet, stays the zero value in the profile
	)
	destinations := append([]any{&user.ID, &user.Nickname, &user.Email,
		&user.FirstName, &user.LastName, &user.Street, &user.PostalCode, &user.City, &birthDate, &user.Clan,
		&user.LANCardID, &user.IsActive, &user.LastLoginAt, &user.CreatedAt, &user.UpdatedAt, &user.IsFirstAdmin,
		&user.HasLocalPassword, &user.KeycloakSubject, &user.EmailConfirmedAt, &user.RequiresEmailConfirmation,
		&user.ColorMode}, extraColumns...)
	err := row.Scan(destinations...)
	if birthDate != nil {
		user.BirthDate = *birthDate
	}
	return user, err
}

// CountUsers counts all accounts (0 = initial setup still open).
func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var count int
	err := s.db.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&count)
	return count, err
}

// AccountFigures are the numbers of the card "Nutzer" on Admin → Übersicht.
type AccountFigures struct {
	CreatedRecently  int // accounts created within the last 7 days
	UnconfirmedEmail int // accounts whose address has to be confirmed and is not yet
	Deactivated      int // accounts that cannot log in (is_active = false)
}

// recentAccountDays is how far back "CreatedRecently" looks.
const recentAccountDays = 7

// CountAccountFigures counts the accounts for the overview.
func (s *Store) CountAccountFigures(ctx context.Context, now time.Time) (AccountFigures, error) {
	var figures AccountFigures
	err := s.db.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE created_at >= $1),
		       count(*) FILTER (WHERE requires_email_confirmation AND email_confirmed_at IS NULL),
		       count(*) FILTER (WHERE NOT is_active)
		FROM users`, now.AddDate(0, 0, -recentAccountDays)).
		Scan(&figures.CreatedRecently, &figures.UnconfirmedEmail, &figures.Deactivated)
	return figures, err
}

// GetUser loads an account including roles and their permissions.
func (s *Store) GetUser(ctx context.Context, id int64) (User, error) {
	return findUser(ctx, s.db, `u.id = $1`, id)
}

// findUser loads the one account matching a fixed SQL condition (never user input) with
// the parameter $1, including roles; ErrNotFound if there is none.
func findUser(ctx context.Context, db database.Querier, condition string, argument any) (User, error) {
	user, err := scanUser(db.QueryRow(ctx, `SELECT `+userColumns+` FROM users u WHERE `+condition, argument))
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, err
	}
	rolesByUser, err := loadUserRoles(ctx, db, []int64{user.ID})
	if err != nil {
		return User{}, err
	}
	user.Roles = rolesByUser[user.ID]
	return user, nil
}

// collectUsers reads all rows of a query over userColumns (without extra columns) and
// closes them; the users come without roles.
func collectUsers(rows pgx.Rows) ([]User, error) {
	defer rows.Close()
	var users []User
	for rows.Next() {
		user, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		users = append(users, user)
	}
	return users, rows.Err()
}

// UserFilter controls search, role filter and paged display of the user list.
type UserFilter struct {
	Query  string
	RoleID int64
	// Source narrows the list by where the password lives or by the state of the profile;
	// one of the SourceFilter constants, anything else counts as "no filter".
	Source string
	Limit  int
	Offset int
}

// Values of UserFilter.Source (also the values of the filter in the admin user list).
const (
	SourceFilterLocal      = "local"       // not linked, has a local password
	SourceFilterKeycloak   = "keycloak"    // linked, with or without a local copy
	SourceFilterNoPassword = "no_password" // no local password (linked accounts included)
	SourceFilterIncomplete = "incomplete"  // profile details missing
)

// sourceFilterCondition returns the SQL condition for a source filter. The conditions are
// fixed strings chosen by a switch, never built from the parameter itself.
func sourceFilterCondition(source string) string {
	switch source {
	case SourceFilterLocal:
		return `u.keycloak_subject IS NULL AND u.password_hash IS NOT NULL`
	case SourceFilterKeycloak:
		return `u.keycloak_subject IS NOT NULL`
	case SourceFilterNoPassword:
		return `u.password_hash IS NULL`
	case SourceFilterIncomplete:
		return `(u.birth_date IS NULL OR u.first_name = '' OR u.last_name = '' OR u.street = '' OR u.postal_code = '' OR u.city = '')`
	}
	return `TRUE`
}

// ListUsers returns a page of users with roles and the total number of matches.
func (s *Store) ListUsers(ctx context.Context, filter UserFilter) ([]User, int, error) {
	rows, err := s.db.Query(ctx, `
		SELECT `+userColumns+`, count(*) OVER ()
		FROM users u
		WHERE ($1 = '' OR u.nickname ILIKE $1 OR u.email ILIKE $1
		       OR u.first_name || ' ' || u.last_name ILIKE $1 OR u.clan ILIKE $1 OR u.lan_card_id ILIKE $1)
		  AND ($2::bigint = 0 OR EXISTS (
		        SELECT 1 FROM user_roles ur WHERE ur.user_id = u.id AND ur.role_id = $2))
		  AND `+sourceFilterCondition(filter.Source)+`
		ORDER BY lower(u.nickname), u.id
		LIMIT $3 OFFSET $4`,
		database.SearchPattern(filter.Query), filter.RoleID, filter.Limit, filter.Offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var (
		users []User
		ids   []int64
		total int
	)
	for rows.Next() {
		user, err := scanUser(rows, &total)
		if err != nil {
			return nil, 0, err
		}
		users = append(users, user)
		ids = append(ids, user.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	rolesByUser, err := loadUserRoles(ctx, s.db, ids)
	if err != nil {
		return nil, 0, err
	}
	for index := range users {
		users[index].Roles = rolesByUser[users[index].ID]
	}
	return users, total, nil
}

// FindUserByEmail loads an account by its e-mail address (case-insensitive) including
// roles; ErrNotFound if there is none. The address is whatever somebody typed at the login or for a
// mail: PostgreSQL would answer NUL or broken UTF-8 with an error, but no account has such an address.
func (s *Store) FindUserByEmail(ctx context.Context, email string) (User, error) {
	if !textcheck.IsStorable(email) {
		return User{}, ErrNotFound
	}
	return findUser(ctx, s.db, `lower(u.email) = lower($1)`, email)
}

// FindUserByKeycloakSubject loads the account linked to a Keycloak user, including
// roles; ErrNotFound if no account has this subject.
func (s *Store) FindUserByKeycloakSubject(ctx context.Context, subject string) (User, error) {
	return findUser(ctx, s.db, `u.keycloak_subject = $1`, subject)
}

// ListLinkedUsersWithLocalPassword returns the linked accounts that still hold a local
// password hash (first administrator excluded), ordered by ID, without roles and without paging.
func (s *Store) ListLinkedUsersWithLocalPassword(ctx context.Context) ([]User, error) {
	return s.listUsersWhere(ctx, `u.keycloak_subject IS NOT NULL AND u.password_hash IS NOT NULL AND NOT u.is_first_admin`)
}

// CountLinkedUsersWithLocalPassword counts the accounts ListLinkedUsersWithLocalPassword would return.
func (s *Store) CountLinkedUsersWithLocalPassword(ctx context.Context) (int, error) {
	var count int
	err := s.db.QueryRow(ctx, `SELECT count(*) FROM users
		WHERE keycloak_subject IS NOT NULL AND password_hash IS NOT NULL AND NOT is_first_admin`).Scan(&count)
	return count, err
}

// listUsersWhere loads all accounts matching a fixed SQL condition (never user input).
func (s *Store) listUsersWhere(ctx context.Context, condition string) ([]User, error) {
	rows, err := s.db.Query(ctx, `SELECT `+userColumns+` FROM users u WHERE `+condition+` ORDER BY u.id`)
	if err != nil {
		return nil, err
	}
	return collectUsers(rows)
}

// ListUsersByIDs returns the accounts with the given IDs (unknown IDs are missing), ordered by
// ID, without roles – e.g. the recipients of notification mails in one query.
func (s *Store) ListUsersByIDs(ctx context.Context, ids []int64) ([]User, error) {
	rows, err := s.db.Query(ctx, `SELECT `+userColumns+` FROM users u WHERE u.id = ANY($1) ORDER BY u.id`, ids)
	if err != nil {
		return nil, err
	}
	return collectUsers(rows)
}

// ListActiveUserIDs returns the IDs of all active accounts (users.is_active), oldest first. The
// notification core uses it to find the recipients of a message for everyone (news).
func (s *Store) ListActiveUserIDs(ctx context.Context) ([]int64, error) {
	rows, err := s.db.Query(ctx, `SELECT id FROM users WHERE is_active ORDER BY id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// CheckNicknameAndLANCardFree reports ErrNicknameTaken or ErrLANCardTaken if another account
// than exceptUserID already uses the nickname (case-insensitive) or the LAN card (an empty
// LAN card is never taken); nil if both are free. Used by internal/credentials before it
// creates an account (exceptUserID 0) or changes a linked one in Keycloak, so a taken value is
// refused before anything changes.
// The unique indexes stay the real guard: a parallel save can still win in between.
func (s *Store) CheckNicknameAndLANCardFree(ctx context.Context, exceptUserID int64, nickname, lanCardID string) error {
	var isNicknameTaken, isLANCardTaken bool
	err := s.db.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM users WHERE lower(nickname) = lower($2) AND id <> $1),
		       EXISTS (SELECT 1 FROM users WHERE lan_card_id = NULLIF($3, '') AND id <> $1)`,
		exceptUserID, nickname, lanCardID).Scan(&isNicknameTaken, &isLANCardTaken)
	switch {
	case err != nil:
		return err
	case isNicknameTaken:
		return ErrNicknameTaken
	case isLANCardTaken:
		return ErrLANCardTaken
	}
	return nil
}
