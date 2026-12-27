// Database access: which accounts have a permission, for whoever does not make a request themself.

package auth

import (
	"context"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
)

// activeUserHasPermissionsCondition is the SQL condition "account u is active and holds
// every permission in $1 (text array)" – through a superuser role or through role
// permissions. Shared by ListActiveUsersWithPermissions, HasActiveUserPermissions and
// HasActivePermissionsInTx, so that a list of choices and the check when saving can never disagree.
const activeUserHasPermissionsCondition = `u.is_active AND (
	EXISTS (SELECT 1 FROM user_roles ur JOIN roles r ON r.id = ur.role_id
	        WHERE ur.user_id = u.id AND r.is_superuser)
	OR (SELECT count(DISTINCT rp.permission) FROM user_roles ur JOIN role_permissions rp ON rp.role_id = ur.role_id
	    WHERE ur.user_id = u.id AND rp.permission = ANY($1::text[])) = cardinality($1::text[]))`

// permissionKeys turns permissions into a text array (activeUserHasPermissionsCondition,
// setRolePermissions).
func permissionKeys(permissions []Permission) []string {
	keys := make([]string, len(permissions))
	for i, permission := range permissions {
		keys[i] = string(permission)
	}
	return keys
}

// ListActiveUsersWithPermissions returns the active accounts that hold all given
// permissions (through their roles or a superuser role), sorted by nickname, without
// roles – e.g. the orga members a support ticket can be assigned to.
func (s *Store) ListActiveUsersWithPermissions(ctx context.Context, permissions ...Permission) ([]User, error) {
	rows, err := s.db.Query(ctx, `SELECT `+userColumns+` FROM users u
		WHERE `+activeUserHasPermissionsCondition+` ORDER BY lower(u.nickname), u.id`, permissionKeys(permissions))
	if err != nil {
		return nil, err
	}
	return collectUsers(rows)
}

// HasActiveUserPermissions reports whether the account exists, is active and holds all
// given permissions – the server-side check behind ListActiveUsersWithPermissions.
func (s *Store) HasActiveUserPermissions(ctx context.Context, userID int64, permissions ...Permission) (bool, error) {
	return hasActivePermissions(ctx, s.db, userID, permissions)
}

// HasActivePermissionsInTx is HasActiveUserPermissions inside the caller's transaction, for actions
// that lock their record first and then depend on the rights of an account as they are now. It locks
// nothing itself: whoever writes the account into a row holds it before (FOR KEY SHARE).
func HasActivePermissionsInTx(ctx context.Context, tx pgx.Tx, userID int64, permissions ...Permission) (bool, error) {
	return hasActivePermissions(ctx, tx, userID, permissions)
}

// hasActivePermissions is the common query of HasActiveUserPermissions and HasActivePermissionsInTx.
func hasActivePermissions(ctx context.Context, db database.Querier, userID int64, permissions []Permission) (bool, error) {
	var hasPermissions bool
	err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users u WHERE u.id = $2 AND `+activeUserHasPermissionsCondition+`)`,
		permissionKeys(permissions), userID).Scan(&hasPermissions)
	return hasPermissions, err
}
