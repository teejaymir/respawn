// Database access for the role mapping (table discord_role_mappings).

package discord

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	"respawn/internal/auth"
	"respawn/internal/database"
)

// ListRoleMappings returns all mappings, ordered by Respawn role ID.
func (s *Store) ListRoleMappings(ctx context.Context) ([]RoleMapping, error) {
	return listRoleMappings(ctx, s.db)
}

// listRoleMappings reads all mappings through the pool or inside a transaction.
func listRoleMappings(ctx context.Context, db database.Querier) ([]RoleMapping, error) {
	rows, err := db.Query(ctx, `SELECT role_id, discord_role_id FROM discord_role_mappings ORDER BY role_id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (RoleMapping, error) {
		var mapping RoleMapping
		err := row.Scan(&mapping.RoleID, &mapping.DiscordRoleID)
		return mapping, err
	})
}

// DiscordRoleIDForRole returns the Discord role a Respawn role is mapped to ("" = none).
// internal/discordsync asks before a role is deleted: the cascade removes the row, and the
// Discord role must still be taken from the members.
func (s *Store) DiscordRoleIDForRole(ctx context.Context, roleID int64) (string, error) {
	var discordRoleID string
	err := s.db.QueryRow(ctx, `SELECT discord_role_id FROM discord_role_mappings WHERE role_id = $1`, roleID).
		Scan(&discordRoleID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return discordRoleID, err
}

// SaveRoleMappings replaces all mappings in one transaction and returns the Discord role
// IDs that were mapped before and are mapped by no role afterwards. The mapping of a Respawn
// role deleted meanwhile is left out.
func (s *Store) SaveRoleMappings(ctx context.Context, mappings []RoleMapping) ([]string, error) {
	roleIDs := make([]int64, len(mappings))
	for i, mapping := range mappings {
		roleIDs[i] = mapping.RoleID
	}
	return s.changeRoleMappings(ctx, roleIDs, func(tx pgx.Tx, existingRoleIDs []int64) error {
		if _, err := tx.Exec(ctx, `DELETE FROM discord_role_mappings`); err != nil {
			return err
		}
		for _, mapping := range mappings {
			if !slices.Contains(existingRoleIDs, mapping.RoleID) {
				continue
			}
			if _, err := tx.Exec(ctx, `INSERT INTO discord_role_mappings (role_id, discord_role_id) VALUES ($1, $2)`,
				mapping.RoleID, mapping.DiscordRoleID); err != nil {
				return err
			}
		}
		return nil
	})
}

// SetRoleMapping maps one Respawn role (an empty discordRoleID removes its mapping) and
// returns the Discord role IDs no role is mapped to any more, like SaveRoleMappings.
// auth.ErrNotFound if the Respawn role does not exist (any more).
func (s *Store) SetRoleMapping(ctx context.Context, roleID int64, discordRoleID string) ([]string, error) {
	return s.changeRoleMappings(ctx, []int64{roleID}, func(tx pgx.Tx, existingRoleIDs []int64) error {
		if len(existingRoleIDs) == 0 {
			return auth.ErrNotFound
		}
		if discordRoleID == "" {
			_, err := tx.Exec(ctx, `DELETE FROM discord_role_mappings WHERE role_id = $1`, roleID)
			return err
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO discord_role_mappings (role_id, discord_role_id) VALUES ($1, $2)
			ON CONFLICT (role_id) DO UPDATE SET discord_role_id = EXCLUDED.discord_role_id`, roleID, discordRoleID)
		return err
	})
}

// changeRoleMappings runs change in a transaction between reading the mappings before and
// after, and returns the Discord role IDs that dropped out. roleIDs are the Respawn roles change
// maps; it gets those that still exist and must not map any other.
func (s *Store) changeRoleMappings(ctx context.Context, roleIDs []int64, change func(tx pgx.Tx, existingRoleIDs []int64) error) ([]string, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// 1. Lock the roles, then the table against concurrent changes (reading stays possible): deleting a
	//    role holds the role while it waits for the table. The table lock keeps a concurrent save from
	//    slipping between reading the old rows and writing the new ones
	existingRoleIDs, err := auth.LockRolesInTx(ctx, tx, roleIDs)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `LOCK TABLE discord_role_mappings IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return nil, err
	}
	before, err := listRoleMappings(ctx, tx)
	if err != nil {
		return nil, err
	}

	// 2. Change and read the new state
	if err := change(tx, existingRoleIDs); err != nil {
		return nil, err
	}
	after, err := listRoleMappings(ctx, tx)
	if err != nil {
		return nil, err
	}
	return removedDiscordRoleIDs(before, after), tx.Commit(ctx)
}
