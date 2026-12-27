// Database access: roles, their permissions and their holders.

package auth

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
)

// roleColumns returns, besides the role fields, the permissions (as array) and the
// number of users – so one query suffices for lists and forms.
const roleColumns = `r.id, r.name, r.description, r.color, r.is_superuser, r.is_default, r.is_system, r.is_team,
	COALESCE(r.keycloak_group_id, ''),
	COALESCE((SELECT array_agg(rp.permission ORDER BY rp.permission)
	          FROM role_permissions rp WHERE rp.role_id = r.id), '{}'),
	(SELECT count(*) FROM user_roles assigned WHERE assigned.role_id = r.id), r.updated_at`

// roleOrder: administrator first, then alphabetically.
const roleOrder = `ORDER BY r.is_superuser DESC, lower(r.name)`

// scanRole reads a role; leadingColumns takes columns before the role fields
// (e.g. user_id).
func scanRole(row pgx.Row, leadingColumns ...any) (Role, error) {
	var (
		role        Role
		permissions []string
	)
	destinations := append(leadingColumns, &role.ID, &role.Name, &role.Description, &role.Color,
		&role.IsSuperuser, &role.IsDefault, &role.IsSystem, &role.IsTeam, &role.KeycloakGroupID, &permissions, &role.UserCount, &role.UpdatedAt)
	if err := row.Scan(destinations...); err != nil {
		return role, err
	}
	// Permissions that do not (or no longer) exist in code are ignored.
	for _, key := range permissions {
		if IsKnown(Permission(key)) {
			role.Permissions = append(role.Permissions, Permission(key))
		}
	}
	return role, nil
}

// loadUserRoles loads the roles of several users with one query (instead of one per user).
func loadUserRoles(ctx context.Context, db database.Querier, userIDs []int64) (map[int64][]Role, error) {
	rolesByUser := map[int64][]Role{}
	if len(userIDs) == 0 {
		return rolesByUser, nil
	}
	rows, err := db.Query(ctx, `
		SELECT ur.user_id, `+roleColumns+`
		FROM user_roles ur JOIN roles r ON r.id = ur.role_id
		WHERE ur.user_id = ANY($1) `+roleOrder, userIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var userID int64
		role, err := scanRole(rows, &userID)
		if err != nil {
			return nil, err
		}
		rolesByUser[userID] = append(rolesByUser[userID], role)
	}
	return rolesByUser, rows.Err()
}

// ListRoles returns all roles with permissions and user count.
func (s *Store) ListRoles(ctx context.Context) ([]Role, error) {
	rows, err := s.db.Query(ctx, `SELECT `+roleColumns+` FROM roles r `+roleOrder)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var roles []Role
	for rows.Next() {
		role, err := scanRole(rows)
		if err != nil {
			return nil, err
		}
		roles = append(roles, role)
	}
	return roles, rows.Err()
}

// GetRole loads a role with its permissions.
func (s *Store) GetRole(ctx context.Context, id int64) (Role, error) {
	return getRole(ctx, s.db, id)
}

// getRole is GetRole with the pool or in a transaction.
func getRole(ctx context.Context, db database.Querier, id int64) (Role, error) {
	role, err := scanRole(db.QueryRow(ctx, `SELECT `+roleColumns+` FROM roles r WHERE r.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Role{}, ErrNotFound
	}
	return role, err
}

// DefaultRoleIDs returns the roles for new users. Superuser roles are
// excluded – nobody should be able to register as admin.
func (s *Store) DefaultRoleIDs(ctx context.Context) ([]int64, error) {
	rows, err := s.db.Query(ctx, `SELECT id FROM roles WHERE is_default AND NOT is_superuser`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// ListSyncedRoleMembers returns, per role ID, the Keycloak subjects of the accounts that
// belong in the role's Keycloak group: linked, active, a team member (so never the first
// administrator), and holding the role. A linked account without team role is waiting to be
// released and belongs in no group. Roles without such accounts are missing from the map.
func (s *Store) ListSyncedRoleMembers(ctx context.Context) (map[int64][]string, error) {
	rows, err := s.db.Query(ctx, `
		SELECT ur.role_id, u.keycloak_subject
		FROM user_roles ur JOIN users u ON u.id = ur.user_id
		WHERE u.keycloak_subject IS NOT NULL AND u.is_active AND `+belongsInKeycloakCondition+`
		ORDER BY ur.role_id, u.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	subjectsByRole := map[int64][]string{}
	for rows.Next() {
		var (
			roleID  int64
			subject string
		)
		if err := rows.Scan(&roleID, &subject); err != nil {
			return nil, err
		}
		subjectsByRole[roleID] = append(subjectsByRole[roleID], subject)
	}
	return subjectsByRole, rows.Err()
}

// LockRolesInTx holds roles that a record is about to point to and returns those that still exist,
// ascending: what somebody chose may be deleted meanwhile and is left out then. Call it before anything
// else that hangs on a role is touched (user_roles, event_visible_roles, discord_role_mappings): deleting
// a role takes the role first and its entries with it, so the other way round both would wait for each other.
func LockRolesInTx(ctx context.Context, tx pgx.Tx, roleIDs []int64) ([]int64, error) {
	if len(roleIDs) == 0 {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `SELECT id FROM roles WHERE id = ANY($1) ORDER BY id FOR KEY SHARE`, roleIDs)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// LockUsersInTx holds accounts that records are about to point to and reports which of them still exist. It locks
// them ascending by ID until the end of the transaction, in the mode of a foreign key (FOR KEY SHARE: an account
// can be changed, but not deleted). Whoever writes rows for many accounts at once (the recipients of a circular
// mail, queued messages) leaves out the missing ones: without the lock, one account deleted in the meantime would
// fail all of them at a foreign key. Call it before the first row that hangs on an account is locked: deleting an
// account takes the account first and its rows with it, so the other way round both would wait for each other.
func LockUsersInTx(ctx context.Context, tx pgx.Tx, userIDs []int64) (map[int64]bool, error) {
	rows, err := tx.Query(ctx, `SELECT id FROM users WHERE id = ANY($1) ORDER BY id FOR KEY SHARE`, userIDs)
	if err != nil {
		return nil, err
	}
	isExisting := make(map[int64]bool, len(userIDs))
	var userID int64
	_, err = pgx.ForEachRow(rows, []any{&userID}, func() error {
		isExisting[userID] = true
		return nil
	})
	return isExisting, err
}

// setRolePermissions replaces the permissions of a role.
func setRolePermissions(ctx context.Context, db database.Querier, roleID int64, permissions []Permission) error {
	if _, err := db.Exec(ctx, `DELETE FROM role_permissions WHERE role_id = $1`, roleID); err != nil {
		return err
	}
	if len(permissions) == 0 {
		return nil
	}
	_, err := db.Exec(ctx, `
		INSERT INTO role_permissions (role_id, permission)
		SELECT $1, unnest($2::text[])`, roleID, permissionKeys(permissions))
	return err
}

// CreateRole creates a role with its permissions and returns it. ErrRoleNameTaken if another role has the name.
func (s *Store) CreateRole(ctx context.Context, input RoleInput) (Role, error) {
	var role Role
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var id int64
		err := tx.QueryRow(ctx, `
			INSERT INTO roles (name, description, color, is_default, is_team)
			VALUES ($1, $2, $3, $4, $5) RETURNING id`,
			input.Name, input.Description, input.Color, input.IsDefault, input.IsTeam).Scan(&id)
		if err != nil {
			return mapUniqueViolation(err)
		}
		if err := setRolePermissions(ctx, tx, id, input.Permissions); err != nil {
			return err
		}
		role, err = getRole(ctx, tx, id)
		return err
	})
	return role, err
}

// UpdateRole saves name, color, default and team property as well as the
// permissions and returns the role as saved. Superuser roles never become default.
// loadedUpdatedAt is updated_at of the role as the form was loaded: ErrChanged if somebody has saved
// it since then. ErrRoleNameTaken if another role has the name, ErrNotFound if the role is gone.
func (s *Store) UpdateRole(ctx context.Context, id int64, loadedUpdatedAt time.Time, input RoleInput) (Role, error) {
	var role Role
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock the role: the second of two simultaneous saves waits here and then finds the version of the first
		var updatedAt time.Time
		err := tx.QueryRow(ctx, `SELECT updated_at FROM roles WHERE id = $1 FOR NO KEY UPDATE`, id).Scan(&updatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !updatedAt.Equal(loadedUpdatedAt) {
			return ErrChanged
		}

		// 2. Save it and read the result
		err = requireRow(tx.Exec(ctx, `
			UPDATE roles SET name = $2, description = $3, color = $4,
				is_default = $5 AND NOT is_superuser, is_team = $6, updated_at = now()
			WHERE id = $1`,
			id, input.Name, input.Description, input.Color, input.IsDefault, input.IsTeam))
		if err != nil {
			return err
		}
		if err := setRolePermissions(ctx, tx, id, input.Permissions); err != nil {
			return err
		}
		role, err = getRole(ctx, tx, id)
		return err
	})
	return role, err
}

// SetRoleKeycloakGroupID stores the Keycloak group of a role; an empty groupID stores NULL
// (not created yet). ErrKeycloakGroupTaken if another role already uses the group,
// ErrNotFound if the role does not exist.
func (s *Store) SetRoleKeycloakGroupID(ctx context.Context, roleID int64, groupID string) error {
	return requireRow(s.db.Exec(ctx, `UPDATE roles SET keycloak_group_id = NULLIF($2, '') WHERE id = $1`, roleID, groupID))
}

// ClearRoleKeycloakGroupIDs forgets the Keycloak groups of all roles (the account
// synchronisation was switched off and deleted the groups).
func (s *Store) ClearRoleKeycloakGroupIDs(ctx context.Context) error {
	_, err := s.db.Exec(ctx, `UPDATE roles SET keycloak_group_id = NULL WHERE keycloak_group_id IS NOT NULL`)
	return err
}

// DeleteRole deletes a role and returns it with the accounts that held it, ordered by ID: the cascade takes
// their assignment, and whoever held a team role may leave the team with it. System roles are protected
// (ErrSystemRole); ErrNotFound if the role is gone.
func (s *Store) DeleteRole(ctx context.Context, id int64) (deletedRole Role, formerHolderIDs []int64, err error) {
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock the role: from here on nobody gets it any more
		if err := requireRow(tx.Exec(ctx, `SELECT FROM roles WHERE id = $1 FOR UPDATE`, id)); err != nil {
			return err
		}

		// 2. Read what is deleted, in statements of their own: they see what the lock waited for
		if deletedRole, err = getRole(ctx, tx, id); err != nil {
			return err
		}
		if deletedRole.IsSystem {
			return ErrSystemRole
		}
		if formerHolderIDs, err = listUserIDs(ctx, tx, roleHoldersQuery, id); err != nil {
			return err
		}

		// 3. Delete it with everything that hangs on it
		_, err := tx.Exec(ctx, `DELETE FROM roles WHERE id = $1`, id)
		return err
	})
	if err != nil {
		return Role{}, nil, err
	}
	return deletedRole, formerHolderIDs, nil
}
