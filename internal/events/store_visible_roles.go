// The roles that see a restricted event.

package events

import (
	"context"

	"github.com/jackc/pgx/v5"

	"respawn/internal/auth"
)

// saveVisibleRoles replaces the roles that see the event with those of input – none unless the
// event is restricted. A role deleted meanwhile is left out instead of failing the save; the roles are
// locked before their entries at the event (auth.LockRolesInTx).
func saveVisibleRoles(ctx context.Context, tx pgx.Tx, eventID int64, input Input) error {
	var roleIDs []int64
	if input.IsRestricted {
		var err error
		if roleIDs, err = auth.LockRolesInTx(ctx, tx, input.VisibleRoleIDs); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM event_visible_roles WHERE event_id = $1`, eventID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO event_visible_roles (event_id, role_id) SELECT $1, unnest($2::bigint[])`, eventID, roleIDs)
	return err
}

// ListVisibleRoles returns the roles that see a restricted event, in the order of the role
// lists (administrator roles first, then by name); empty for an unrestricted event.
func (s *Store) ListVisibleRoles(ctx context.Context, eventID int64) ([]VisibleRole, error) {
	rows, err := s.db.Query(ctx, `
		SELECT roles.id, roles.name, roles.color
		FROM event_visible_roles
		JOIN roles ON roles.id = event_visible_roles.role_id
		WHERE event_visible_roles.event_id = $1
		ORDER BY roles.is_superuser DESC, lower(roles.name)`, eventID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[VisibleRole])
}
