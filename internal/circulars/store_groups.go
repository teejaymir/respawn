// Database access for the own recipient groups and their members.

package circulars

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
)

// groupNameIndex is the unique index on the lower-case group name (migration 0034_circulars).
const groupNameIndex = "circular_groups_name_key"

// ---------- Groups ----------

// groupQuery selects groups with their member counts; the caller adds WHERE and ORDER BY.
const groupQuery = `
	SELECT member_group.id, member_group.name, member_group.updated_at,
	       (SELECT count(*) FROM circular_group_members WHERE group_id = member_group.id) AS member_count
	FROM circular_groups member_group`

// ListGroups returns all groups by name.
func (s *Store) ListGroups(ctx context.Context) ([]Group, error) {
	rows, err := s.db.Query(ctx, groupQuery+` ORDER BY lower(member_group.name), member_group.id LIMIT $1`, maxGroups)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Group])
}

// GetGroup returns one group or ErrGroupNotFound.
func (s *Store) GetGroup(ctx context.Context, groupID int64) (Group, error) {
	rows, err := s.db.Query(ctx, groupQuery+` WHERE member_group.id = $1`, groupID)
	if err != nil {
		return Group{}, err
	}
	group, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Group])
	if errors.Is(err, pgx.ErrNoRows) {
		return Group{}, ErrGroupNotFound
	}
	return group, err
}

// CreateGroup creates a group and returns its ID; ErrGroupNameTaken or ErrTooManyGroups.
func (s *Store) CreateGroup(ctx context.Context, input GroupInput) (int64, error) {
	var groupID int64
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// One group at a time, so that two simultaneous requests cannot pass the limit
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('circular_groups'))`); err != nil {
			return err
		}
		var count int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM circular_groups`).Scan(&count); err != nil {
			return err
		}
		if count >= maxGroups {
			return ErrTooManyGroups
		}
		return tx.QueryRow(ctx, `INSERT INTO circular_groups (name) VALUES ($1) RETURNING id`, input.Name).Scan(&groupID)
	})
	return groupID, groupError(err)
}

// RenameGroup changes the name of a group and returns its new updated_at. loadedAt is the updated_at the
// caller loaded: ErrOutdated if somebody renamed the group since then. Errors: also ErrGroupNotFound and
// ErrGroupNameTaken.
func (s *Store) RenameGroup(ctx context.Context, groupID int64, loadedAt time.Time, input GroupInput) (updatedAt time.Time, err error) {
	err = s.db.QueryRow(ctx, `UPDATE circular_groups SET name = $2, updated_at = now() WHERE id = $1 AND updated_at = $3 RETURNING updated_at`,
		groupID, input.Name, loadedAt).Scan(&updatedAt)
	if !errors.Is(err, pgx.ErrNoRows) {
		return updatedAt, groupError(err)
	}
	// Nothing was changed: is the group gone or its name newer?
	if _, err := s.GetGroup(ctx, groupID); err != nil {
		return time.Time{}, err
	}
	return time.Time{}, ErrOutdated
}

// DeleteGroup deletes a group with its members. Sources of circular mails keep its name and then
// match nobody.
func (s *Store) DeleteGroup(ctx context.Context, groupID int64) error {
	result, err := s.db.Exec(ctx, `DELETE FROM circular_groups WHERE id = $1`, groupID)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return ErrGroupNotFound
	}
	return nil
}

// groupError turns the violation of the unique name into ErrGroupNameTaken.
func groupError(err error) error {
	if database.IsUniqueViolation(err, groupNameIndex) {
		return ErrGroupNameTaken
	}
	return err
}

// ---------- Members ----------

// ListMembers returns the members of a group by nickname.
func (s *Store) ListMembers(ctx context.Context, groupID int64) ([]GroupMember, error) {
	rows, err := s.db.Query(ctx, `
		SELECT users.id AS user_id, users.nickname,
		       trim(users.first_name || ' ' || users.last_name) AS full_name, users.is_active
		FROM circular_group_members member JOIN users ON users.id = member.user_id
		WHERE member.group_id = $1
		ORDER BY lower(users.nickname), users.id
		LIMIT $2`, groupID, maxGroupMembers)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[GroupMember])
}

// SearchMemberCandidates returns up to maxCandidatesShown active accounts that are not in the
// group yet and whose nickname, email, first name, last name or full name ("Vorname Nachname")
// matches query – the same fields as the registration by the orga (events.candidateCondition),
// without clan and LAN card. hasMore says there are further hits. An empty query finds nothing.
func (s *Store) SearchMemberCandidates(ctx context.Context, groupID int64, query string) (candidates []MemberCandidate, hasMore bool, err error) {
	searchPattern := database.SearchPattern(query)
	if searchPattern == "" {
		return nil, false, nil
	}
	rows, err := s.db.Query(ctx, `
		SELECT users.id, users.nickname, trim(users.first_name || ' ' || users.last_name) AS full_name, users.email
		FROM users
		WHERE users.is_active
		  AND (users.nickname ILIKE $2 OR users.email ILIKE $2
		       OR users.first_name || ' ' || users.last_name ILIKE $2)
		  AND NOT EXISTS (SELECT 1 FROM circular_group_members WHERE group_id = $1 AND user_id = users.id)
		ORDER BY lower(users.nickname), users.id
		LIMIT $3`, groupID, searchPattern, maxCandidatesShown+1)
	if err != nil {
		return nil, false, err
	}
	candidates, err = pgx.CollectRows(rows, pgx.RowToStructByName[MemberCandidate])
	if err != nil {
		return nil, false, err
	}
	if len(candidates) > maxCandidatesShown {
		return candidates[:maxCandidatesShown], true, nil
	}
	return candidates, false, nil
}

// AddMember puts an active account into a group; adding a member again changes nothing.
// Errors: ErrGroupNotFound, ErrMemberNotFound (no such active account), ErrGroupFull.
func (s *Store) AddMember(ctx context.Context, groupID, userID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock the group, so that the member limit holds with simultaneous requests
		var lockedID int64
		err := tx.QueryRow(ctx, `SELECT id FROM circular_groups WHERE id = $1 FOR UPDATE`, groupID).Scan(&lockedID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrGroupNotFound
		}
		if err != nil {
			return err
		}

		// 2. The account must exist and be active
		var isMember bool
		err = tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM circular_group_members WHERE group_id = $1 AND user_id = users.id)
			FROM users WHERE id = $2 AND is_active`, groupID, userID).Scan(&isMember)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrMemberNotFound
		}
		if err != nil || isMember {
			return err
		}

		// 3. Count and add
		var count int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM circular_group_members WHERE group_id = $1`, groupID).Scan(&count); err != nil {
			return err
		}
		if count >= maxGroupMembers {
			return ErrGroupFull
		}
		_, err = tx.Exec(ctx, `INSERT INTO circular_group_members (group_id, user_id) VALUES ($1, $2)`, groupID, userID)
		if database.IsForeignKeyViolation(err) {
			return ErrMemberNotFound // the group is locked, so the account was deleted since step 2
		}
		return err
	})
}

// RemoveMember takes an account out of a group; ErrMemberNotFound if it is not in it.
func (s *Store) RemoveMember(ctx context.Context, groupID, userID int64) error {
	result, err := s.db.Exec(ctx, `DELETE FROM circular_group_members WHERE group_id = $1 AND user_id = $2`, groupID, userID)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return ErrMemberNotFound
	}
	return nil
}
