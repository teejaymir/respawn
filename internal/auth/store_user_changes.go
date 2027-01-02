// Database access: creating and changing accounts.
//
// users.updated_at is the version of the form in the user administration. Only what that form shows moves it:
// UpdateUser, UpdateProfile, UpdateEmail, ChangeOwnEmail, SetConfirmedEmail and UpdateIdentityDetails. Password hash, Keycloak link, confirmation,
// colour mode, note and login change beside it and leave it alone, or they would outdate a form somebody has open.

package auth

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
)

// nullableDate returns nil for the zero date, so that a missing birth date is stored as NULL.
func nullableDate(date time.Time) *time.Time {
	if date.IsZero() {
		return nil
	}
	return &date
}

// insertUser inserts the row into users (without roles); an empty LAN card, an empty
// password hash, an empty Keycloak subject and a zero birth date become NULL. The address
// counts as confirmed right away only with input.IsEmailConfirmed. isFirstAdmin marks the account as the
// protected emergency door of the system (CreateFirstAdmin).
func insertUser(ctx context.Context, db database.Querier, input UserInput, passwordHash PasswordHash, isFirstAdmin bool) (int64, error) {
	var id int64
	profile := input.Profile
	err := db.QueryRow(ctx, `
		INSERT INTO users (nickname, email, first_name, last_name, street, postal_code, city,
		                   birth_date, clan, lan_card_id, password_hash, is_active, keycloak_subject,
		                   requires_email_confirmation, email_confirmed_at, is_first_admin)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, NULLIF($10, ''), NULLIF($11, ''), $12, NULLIF($13, ''),
		        $14, CASE WHEN $15::boolean THEN now() END, $16)
		RETURNING id`,
		profile.Nickname, profile.Email, profile.FirstName, profile.LastName, profile.Street,
		profile.PostalCode, profile.City, nullableDate(profile.BirthDate), profile.Clan, input.LANCardID,
		passwordHash.hash, input.IsActive, input.KeycloakSubject, input.RequiresEmailConfirmation,
		input.IsEmailConfirmed, isFirstAdmin).Scan(&id)
	return id, mapUniqueViolation(err)
}

// setUserRoles replaces the roles of a user; a role that does not exist (any more) is left out. The roles
// are locked before the entries of the account, see LockRolesInTx.
func setUserRoles(ctx context.Context, tx pgx.Tx, userID int64, roleIDs []int64) error {
	existingRoleIDs, err := LockRolesInTx(ctx, tx, roleIDs)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM user_roles WHERE user_id = $1`, userID); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO user_roles (user_id, role_id) SELECT $1, unnest($2::bigint[])`, userID, existingRoleIDs)
	return err
}

// listSuperuserRoleIDs returns the roles the first administrator always has.
func listSuperuserRoleIDs(ctx context.Context, db database.Querier) ([]int64, error) {
	rows, err := db.Query(ctx, `SELECT id FROM roles WHERE is_superuser`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// CreateUser creates account and roles in one transaction; an empty passwordHash creates an account
// without a local password. input.Password is not looked at.
func (s *Store) CreateUser(ctx context.Context, input UserInput, passwordHash PasswordHash) (int64, error) {
	var (
		id  int64
		err error
	)
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if id, err = insertUser(ctx, tx, input, passwordHash, false); err != nil {
			return err
		}
		return setUserRoles(ctx, tx, id, input.RoleIDs)
	})
	return id, err
}

// RegisterUser creates an active user with the default roles.
func (s *Store) RegisterUser(ctx context.Context, input UserInput, passwordHash PasswordHash) (int64, error) {
	roleIDs, err := s.DefaultRoleIDs(ctx)
	if err != nil {
		return 0, err
	}
	input.IsActive = true
	input.RoleIDs = roleIDs
	return s.CreateUser(ctx, input, passwordHash)
}

// CreateLinkedUser creates the account for the first login of an unknown Keycloak user:
// default roles, no local password, KeycloakSubject set. input.IsActive is kept (a login
// sets it; the import of Keycloak users passes the enabled flag of the Keycloak account).
// The profile may be incomplete (the user fills it in afterwards). Never used for the first
// administrator.
func (s *Store) CreateLinkedUser(ctx context.Context, input UserInput) (int64, error) {
	roleIDs, err := s.DefaultRoleIDs(ctx)
	if err != nil {
		return 0, err
	}
	input.RoleIDs = roleIDs
	return s.CreateUser(ctx, input, PasswordHash{})
}

// CreateFirstAdmin creates the first user with all superuser roles.
// Fails with ErrSetupDone as soon as a user already exists. The
// table is locked for this so that two concurrent calls cannot both
// create an administrator.
func (s *Store) CreateFirstAdmin(ctx context.Context, input UserInput, passwordHash PasswordHash) (int64, error) {
	input.IsActive = true
	var id int64
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `LOCK TABLE users IN EXCLUSIVE MODE`); err != nil {
			return err
		}
		var userCount int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&userCount); err != nil {
			return err
		}
		if userCount > 0 {
			return ErrSetupDone
		}
		roleIDs, err := listSuperuserRoleIDs(ctx, tx)
		if err != nil {
			return err
		}
		if id, err = insertUser(ctx, tx, input, passwordHash, true); err != nil {
			return err
		}
		return setUserRoles(ctx, tx, id, roleIDs)
	})
	return id, err
}

// UpdateUser saves account data and returns the account as saved. loadedUpdatedAt is updated_at of the account as
// the form was loaded: ErrChanged if somebody has saved it since then. The same if the account has another Keycloak link than
// loadedUser: the caller has decided by it where password and address belong, and linking leaves updated_at alone. Of two simultaneous saves the second one
// waits for the row and then gets ErrChanged. An empty passwordHash leaves the password unchanged; input.Password
// is not looked at. On a new password or a block, the user's sessions are ended, except keepSession (the session of
// the person editing). The first administrator cannot be locked and keeps its superuser roles, whatever the input
// says. ErrNotFound if the account is gone, ErrLastSuperuser if no active administrator would be left,
// ErrNicknameTaken, ErrEmailTaken or ErrLANCardTaken.
func (s *Store) UpdateUser(ctx context.Context, loadedUser User, loadedUpdatedAt time.Time, input UserInput, passwordHash PasswordHash,
	shouldUpdateRoles bool, keepSession string) (User, error) {
	id := loadedUser.ID
	var user User
	err := s.withSuperuserCheck(ctx, func(tx pgx.Tx) error {
		// 1. Lock the account, before the roles, and read its version, its link and the protection flag. The stored flag wins
		// over the submitted form (which may have been tampered with), like mergeRoles does for roles.
		var (
			isFirstAdmin    bool
			updatedAt       time.Time
			keycloakSubject string
		)
		err := tx.QueryRow(ctx, `SELECT is_first_admin, updated_at, COALESCE(keycloak_subject, '')
			FROM users WHERE id = $1 FOR NO KEY UPDATE`, id).Scan(&isFirstAdmin, &updatedAt, &keycloakSubject)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !updatedAt.Equal(loadedUpdatedAt) || keycloakSubject != loadedUser.KeycloakSubject {
			return ErrChanged
		}
		if isFirstAdmin {
			input.IsActive = true
		}

		// 2. Save the account data, all in one statement: a row written twice in a transaction can lead to deadlocks
		if err := requireRow(tx.Exec(ctx, `
			UPDATE users SET `+profileAssignments+`,
				is_active     = $11,
				password_hash = COALESCE(NULLIF($12, ''), password_hash),
				lan_card_id   = NULLIF($13, '')
			WHERE id = $1`,
			append(profileArguments(id, input.Profile), input.IsActive, passwordHash.hash, input.LANCardID)...)); err != nil {
			return err
		}
		if !passwordHash.IsEmpty() || !input.IsActive {
			if err := deleteUserSessions(ctx, tx, id, keepSession); err != nil {
				return err
			}
		}

		// 3. Save the roles and read the result
		if shouldUpdateRoles {
			roleIDs := input.RoleIDs
			if isFirstAdmin {
				// Together with the chosen ones, so that all roles are locked in one ascending order
				superuserRoleIDs, err := listSuperuserRoleIDs(ctx, tx)
				if err != nil {
					return err
				}
				roleIDs = slices.Concat(roleIDs, superuserRoleIDs)
			}
			if err := setUserRoles(ctx, tx, id, roleIDs); err != nil {
				return err
			}
		}
		user, err = findUser(ctx, tx, `u.id = $1`, id)
		return err
	})
	if err != nil {
		return User{}, err
	}
	return user, nil
}

// emailConfirmedAfterChange returns the SET expression that keeps users.email_confirmed_at
// only while the address stays the same (apart from case): a confirmation belongs to one
// address, so a new one has to be confirmed again. Inside an UPDATE, "email" still names the
// stored value. newEmailParameter is the placeholder of the new address ("$3") – always a
// constant of this file, never input.
// This is IsSameEmail in SQL. The lower case alone takes the Kelvin sign (U+212A) for a k, but the upper case of the Kelvin sign is
// itself and that of k is K; the long s is the other way round. The capital sharp s (U+1E9E) and four digraphs in title case (U+01C5,
// U+01C8, U+01CB, U+01F2) have both cases in common with their small letter (measured with PostgreSQL 18.7). ValidateEmail
// refuses them, so they are only in an old address, and any change to that one makes it another.
func emailConfirmedAfterChange(newEmailParameter string) string {
	return `email_confirmed_at = CASE WHEN email = ` + newEmailParameter + ` OR lower(email) = lower(` + newEmailParameter +
		`) AND upper(email) = upper(` + newEmailParameter + `) AND email !~ '[\u1E9E\u01C5\u01C8\u01CB\u01F2]' THEN email_confirmed_at END`
}

// emailAssignments are the SET expressions of a new address, with the parameter that holds it.
func emailAssignments(newEmailParameter string) string {
	return emailConfirmedAfterChange(newEmailParameter) + `, email = ` + newEmailParameter + `, updated_at = now()`
}

// UpdateEmail changes only the email address of user, as loaded (a login that follows the address in Keycloak). A changed address is no
// longer confirmed. Errors: ErrEmailTaken if another account has it, ErrEmailChanged if this one has another address or another
// Keycloak link by now or is gone; then nothing has changed.
func (s *Store) UpdateEmail(ctx context.Context, user User, email string) error {
	err := requireRow(s.db.Exec(ctx, `UPDATE users SET `+emailAssignments("$2")+`
		WHERE id = $1 AND email = $3 AND keycloak_subject IS NOT DISTINCT FROM NULLIF($4, '')`, user.ID, email, user.Email, user.KeycloakSubject))
	if errors.Is(err, ErrNotFound) {
		return ErrEmailChanged
	}
	return err
}

// ChangeOwnEmail is UpdateEmail for the owner of the account, user as loaded: all sessions except keepSession end in the
// same transaction. proof is that of the current password. It returns the address that was replaced, as it was when the row was
// locked, so that its reader can be told. ErrLinkChanged if the account has another Keycloak link by now (the address may
// belong there too), ErrPasswordChanged if the proof does not hold any more.
func (s *Store) ChangeOwnEmail(ctx context.Context, user User, email string, proof PasswordProof, keepSession string) (oldEmail string, err error) {
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `UPDATE users SET `+emailAssignments("$4")+`
			WHERE id = $1 AND keycloak_subject IS NOT DISTINCT FROM NULLIF($5, '') AND `+passwordUnchanged+` RETURNING old.email`,
			proof.arguments(user.ID, email, user.KeycloakSubject)...).Scan(&oldEmail)
		if errors.Is(err, pgx.ErrNoRows) {
			return explainChangedLink(ctx, tx, user, explainMissingRow(ctx, tx, user.ID))
		}
		if err != nil {
			return mapUniqueViolation(err)
		}
		return deleteUserSessions(ctx, tx, user.ID, keepSession)
	})
	return oldEmail, err
}

// SetConfirmedEmail gives the account user, as loaded, an address that was proven with a link: it counts as confirmed right away, and
// all sessions except keepSession end in the same transaction. Nothing changes if the account is not the one that was loaded any
// more: ErrEmailChanged (it has another address), ErrLinkChanged (another Keycloak link, the address may belong there too),
// ErrUserInactive (locked), ErrNotFound (gone). ErrEmailTaken if another account has the address.
func (s *Store) SetConfirmedEmail(ctx context.Context, user User, email, keepSession string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		err := requireRow(tx.Exec(ctx, `
			UPDATE users SET email = $2, email_confirmed_at = now(), requires_email_confirmation = false, updated_at = now()
			WHERE id = $1 AND is_active AND email = $3 AND keycloak_subject IS NOT DISTINCT FROM NULLIF($4, '')`,
			user.ID, email, user.Email, user.KeycloakSubject))
		if errors.Is(err, ErrNotFound) {
			return explainKeptEmail(ctx, tx, user)
		}
		if err != nil {
			return err
		}
		return deleteUserSessions(ctx, tx, user.ID, keepSession)
	})
}

// explainKeptEmail tells why SetConfirmedEmail found no row for user.
func explainKeptEmail(ctx context.Context, db database.Querier, user User) error {
	var hasSameEmail, isActive bool
	err := db.QueryRow(ctx, `SELECT email = $2, is_active FROM users WHERE id = $1`, user.ID, user.Email).Scan(&hasSameEmail, &isActive)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrNotFound
	case err != nil:
		return err
	case !hasSameEmail:
		return ErrEmailChanged
	case !isActive:
		return ErrUserInactive
	}
	return ErrLinkChanged
}

// MarkEmailConfirmed marks the address of the account as confirmed – but only if email is
// still its address (case-insensitive) – and unlocks a login that waited for it. Used when
// Keycloak vouches for the address (email_verified). Reports whether the row changed.
// Confirmation links have their own transaction in internal/emailconfirm.
func (s *Store) MarkEmailConfirmed(ctx context.Context, id int64, email string) (bool, error) {
	result, err := s.db.Exec(ctx, `
		UPDATE users SET email_confirmed_at = COALESCE(email_confirmed_at, now()),
		                 requires_email_confirmation = false
		WHERE id = $1 AND lower(email) = lower($2)`, id, email)
	if err != nil {
		return false, err
	}
	return result.RowsAffected() > 0, nil
}

// UpdateProfile changes the personal details of an account ("Mein Konto"). profile.Email is not looked at: the
// caller only knows the address from before, and writing it back would undo a change at the same moment.
// ErrNicknameTaken if another account has the nickname, ErrNotFound if the account is gone.
func (s *Store) UpdateProfile(ctx context.Context, id int64, profile Profile) error {
	return requireRow(s.db.Exec(ctx, `UPDATE users SET `+detailAssignments+` WHERE id = $1`, detailArguments(id, profile)...))
}

// detailAssignments are the SET expressions of the personal details without the e-mail address, with the
// parameters of detailArguments ($1 is the account), shared by UpdateProfile and UpdateUser.
const detailAssignments = `
	nickname    = $2,
	first_name  = $3,
	last_name   = $4,
	street      = $5,
	postal_code = $6,
	city        = $7,
	birth_date  = $8,
	clan        = $9,
	updated_at  = now()`

// detailArguments returns the parameters $1 to $9 of detailAssignments.
func detailArguments(id int64, profile Profile) []any {
	return []any{id, profile.Nickname, profile.FirstName, profile.LastName, profile.Street,
		profile.PostalCode, profile.City, nullableDate(profile.BirthDate), profile.Clan}
}

// profileAssignments are detailAssignments with the e-mail address, for UpdateUser.
var profileAssignments = emailConfirmedAfterChange("$10") + `, email = $10,` + detailAssignments

// profileArguments returns the parameters $1 to $10 of profileAssignments.
func profileArguments(id int64, profile Profile) []any {
	return append(detailArguments(id, profile), profile.Email)
}
