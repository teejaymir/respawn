// Database access: which accounts belong in Keycloak (see keycloak_membership.go), and linking and
// releasing them.

package auth

import (
	"context"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
)

// belongsInKeycloakCondition is BelongsInKeycloak as a fixed SQL condition on the account u.
const belongsInKeycloakCondition = `NOT u.is_first_admin AND EXISTS (
	SELECT 1 FROM user_roles ur JOIN roles r ON r.id = ur.role_id WHERE ur.user_id = u.id AND r.is_team)`

// HasTeamRole reports whether at least one of the roles is a team role. It answers
// BelongsInKeycloak for an account that does not exist yet: the roles it is about to get.
// Unknown role IDs are ignored, like when the roles are saved.
func (s *Store) HasTeamRole(ctx context.Context, roleIDs []int64) (bool, error) {
	var hasTeamRole bool
	err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM roles WHERE id = ANY($1) AND is_team)`, roleIDs).Scan(&hasTeamRole)
	return hasTeamRole, err
}

// ListUnlinkedTeamMembers returns every account that belongs in Keycloak (BelongsInKeycloak)
// but has no Keycloak link, ordered by ID, without roles. There is no paging on purpose: the
// transfer to Keycloak handles all of them in one go.
func (s *Store) ListUnlinkedTeamMembers(ctx context.Context) ([]User, error) {
	return s.listUsersWhere(ctx, `u.keycloak_subject IS NULL AND `+belongsInKeycloakCondition)
}

// CountUnlinkedTeamMembers counts the accounts ListUnlinkedTeamMembers would return.
func (s *Store) CountUnlinkedTeamMembers(ctx context.Context) (int, error) {
	var count int
	err := s.db.QueryRow(ctx, `SELECT count(*) FROM users u WHERE u.keycloak_subject IS NULL AND `+belongsInKeycloakCondition).Scan(&count)
	return count, err
}

// ---------- Joining and leaving the team (internal/keycloaksync) ----------

// formerTeamMemberCondition is the SQL condition for an account u that is linked to Keycloak
// although it does not belong there (any more). The first administrator is never one: it is
// excluded explicitly, so that nothing ever releases it, whatever the database says.
const formerTeamMemberCondition = `u.keycloak_subject IS NOT NULL AND NOT u.is_first_admin AND NOT EXISTS (
	SELECT 1 FROM user_roles ur JOIN roles r ON r.id = ur.role_id WHERE ur.user_id = u.id AND r.is_team)`

// ListFormerTeamMemberIDs returns the accounts that are linked to Keycloak without holding a
// team role, ordered by ID – the ones to release. One single query: if it fails there is no
// list and nobody is released.
func (s *Store) ListFormerTeamMemberIDs(ctx context.Context) ([]int64, error) {
	return listUserIDs(ctx, s.db, `SELECT u.id FROM users u WHERE `+formerTeamMemberCondition+` ORDER BY u.id`)
}

// roleHoldersQuery selects the accounts that hold the role $1.
const roleHoldersQuery = `SELECT user_id FROM user_roles WHERE role_id = $1 ORDER BY user_id`

// ListUserIDsWithRole returns the accounts that hold the role, ordered by ID: the ones that may
// join or leave the team when the role changes or is deleted.
func (s *Store) ListUserIDsWithRole(ctx context.Context, roleID int64) ([]int64, error) {
	return listUserIDs(ctx, s.db, roleHoldersQuery, roleID)
}

// listUserIDs runs a fixed query (never built from input) that selects one column of account IDs.
func listUserIDs(ctx context.Context, db database.Querier, query string, arguments ...any) ([]int64, error) {
	rows, err := db.Query(ctx, query, arguments...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// ListLinkedTeamMembers returns every account that is linked to Keycloak and belongs there,
// ordered by ID, without roles. There is no paging on purpose: the periodic account
// synchronisation compares all of them with Keycloak in one run, and a LAN party has
// hundreds of accounts, not millions.
func (s *Store) ListLinkedTeamMembers(ctx context.Context) ([]User, error) {
	return s.listUsersWhere(ctx, `u.keycloak_subject IS NOT NULL AND `+belongsInKeycloakCondition)
}

// LinkTeamMember links user, as loaded, to the Keycloak user of its address, but only while it is still unlinked, still
// belongs in Keycloak and still has this address: between loading the account and talking to Keycloak somebody may
// have taken the team role away, changed the address, or another path may have linked it. Reports whether the account
// was linked. ErrEmailChanged if only the address stands in the way, ErrKeycloakSubjectTaken if another account already uses the subject.
func (s *Store) LinkTeamMember(ctx context.Context, user User, subject string) (bool, error) {
	const isDue = `u.id = $1 AND u.keycloak_subject IS NULL AND ` + belongsInKeycloakCondition
	result, err := s.db.Exec(ctx, `UPDATE users u SET keycloak_subject = $2 WHERE `+isDue+` AND lower(u.email) = lower($3)`,
		user.ID, subject, user.Email)
	if err != nil {
		return false, mapUniqueViolation(err)
	}
	if result.RowsAffected() > 0 {
		return true, nil
	}
	var isAddressChanged bool
	err = s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users u WHERE `+isDue+` AND lower(u.email) <> lower($2))`,
		user.ID, user.Email).Scan(&isAddressChanged)
	if err == nil && isAddressChanged {
		err = ErrEmailChanged
	}
	return false, err
}

// UnlinkFormerMember removes the Keycloak link of an account that left the team. The condition
// is checked again in the statement: if the account got a team role (or another link) meanwhile,
// nothing changes and false is returned. The local password and the sessions stay.
func (s *Store) UnlinkFormerMember(ctx context.Context, id int64, subject string) (bool, error) {
	result, err := s.db.Exec(ctx, `UPDATE users u SET keycloak_subject = NULL
		WHERE u.id = $1 AND u.keycloak_subject = $2 AND `+formerTeamMemberCondition, id, subject)
	if err != nil {
		return false, err
	}
	return result.RowsAffected() > 0, nil
}
