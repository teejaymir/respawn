// Database access for the recipient sources of a circular mail and the accounts they stand for. Events,
// attendees and roles are read by SQL, so the package does not import internal/events.

package circulars

import (
	"context"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
)

// ---------- Reading ----------

// sourceQuery selects the sources of a circular mail with the current names of what they refer to.
const sourceQuery = `
	SELECT source.id, source.kind, source.statuses, source.matched_count, source.recipient_count,
	       COALESCE(event.name, member_group.name, role.name,
	                NULLIF(source.event_name, ''), NULLIF(source.group_name, ''), source.role_name) AS name,
	       CASE source.kind
	           WHEN 'event' THEN source.event_id IS NULL
	           WHEN 'group' THEN source.group_id IS NULL
	           WHEN 'role'  THEN source.role_id IS NULL
	           ELSE false
	       END AS is_deleted
	FROM circular_mail_sources source
	LEFT JOIN events event ON event.id = source.event_id
	LEFT JOIN circular_groups member_group ON member_group.id = source.group_id
	LEFT JOIN roles role ON role.id = source.role_id
	WHERE source.circular_mail_id = $1
	ORDER BY array_position(ARRAY['event', 'group', 'team', 'role'], source.kind), source.id`

// ListSources returns the recipient sources of a circular mail in the order of their priority.
func (s *Store) ListSources(ctx context.Context, circularID int64) ([]Source, error) {
	rows, err := s.db.Query(ctx, sourceQuery, circularID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Source])
}

// ListEventChoices returns the events a source can be made of, newest first.
func (s *Store) ListEventChoices(ctx context.Context) ([]EventChoice, error) {
	rows, err := s.db.Query(ctx, `SELECT id, name, starts_at FROM events ORDER BY starts_at DESC, id DESC LIMIT $1`, maxEventChoices)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[EventChoice])
}

// ListRoleChoices returns the roles a source can be made of.
func (s *Store) ListRoleChoices(ctx context.Context) ([]Choice, error) {
	rows, err := s.db.Query(ctx, `SELECT id, name FROM roles ORDER BY lower(name), id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Choice])
}

// ---------- Writing ----------

// AddSource adds a recipient source to a draft; adding an event again replaces its statuses,
// other sources are added once. input is normalized and valid (Service.AddSource). Errors: ErrNotFound,
// ErrNotEditable, ErrReferenceNotFound, ErrTooManySources.
func (s *Store) AddSource(ctx context.Context, circularID int64, input SourceInput) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Only drafts change; the lock keeps the limit exact
		if _, err := lockDraftInTx(ctx, tx, circularID); err != nil {
			return err
		}
		if err := checkSourceLimitInTx(ctx, tx, circularID, input); err != nil {
			return err
		}
		// 2. Insert with a copy of the name
		if err := insertSourceInTx(ctx, tx, circularID, input); err != nil {
			return err
		}
		return touchDraftInTx(ctx, tx, circularID)
	})
}

// checkSourceLimitInTx refuses one source more than maxSourcesPerCircular; changing the statuses
// of an event that is a source already adds nothing.
func checkSourceLimitInTx(ctx context.Context, tx pgx.Tx, circularID int64, input SourceInput) error {
	var count int
	var isEventPresent bool
	if err := tx.QueryRow(ctx, `
		SELECT count(*), COALESCE(bool_or(kind = 'event' AND event_id = $2), false)
		FROM circular_mail_sources WHERE circular_mail_id = $1`, circularID, input.EventID).Scan(&count, &isEventPresent); err != nil {
		return err
	}
	if count >= maxSourcesPerCircular && !(input.Kind == SourceEvent && isEventPresent) {
		return ErrTooManySources
	}
	return nil
}

// insertSourceInTx writes one source; the SELECT copies the name and finds nothing when the
// referenced event, group or role is missing (ErrReferenceNotFound).
func insertSourceInTx(ctx context.Context, tx pgx.Tx, circularID int64, input SourceInput) error {
	var statement string
	var arguments []any
	switch input.Kind {
	case SourceEvent:
		statement = `INSERT INTO circular_mail_sources (circular_mail_id, kind, event_id, statuses, event_name)
			SELECT $1, 'event', id, $3, name FROM events WHERE id = $2
			ON CONFLICT (circular_mail_id, event_id) WHERE kind = 'event' DO UPDATE SET statuses = EXCLUDED.statuses`
		arguments = []any{circularID, input.EventID, input.Statuses}
	case SourceGroup:
		statement = `INSERT INTO circular_mail_sources (circular_mail_id, kind, group_id, group_name)
			SELECT $1, 'group', id, name FROM circular_groups WHERE id = $2
			ON CONFLICT (circular_mail_id, group_id) WHERE kind = 'group' DO UPDATE SET group_name = EXCLUDED.group_name`
		arguments = []any{circularID, input.GroupID}
	case SourceRole:
		statement = `INSERT INTO circular_mail_sources (circular_mail_id, kind, role_id, role_name)
			SELECT $1, 'role', id, name FROM roles WHERE id = $2
			ON CONFLICT (circular_mail_id, role_id) WHERE kind = 'role' DO UPDATE SET role_name = EXCLUDED.role_name`
		arguments = []any{circularID, input.RoleID}
	case SourceTeam:
		statement = `INSERT INTO circular_mail_sources (circular_mail_id, kind) VALUES ($1, 'team')
			ON CONFLICT (circular_mail_id) WHERE kind = 'team' DO UPDATE SET kind = EXCLUDED.kind`
		arguments = []any{circularID}
	default:
		return ErrSourceInvalid
	}
	// "DO UPDATE" instead of "DO NOTHING": an existing source then counts as affected too, so
	// zero rows always means that the reference does not exist
	result, err := tx.Exec(ctx, statement, arguments...)
	if database.IsForeignKeyViolation(err) {
		return ErrReferenceNotFound // deleted while the statement ran
	}
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return ErrReferenceNotFound
	}
	return nil
}

// RemoveSource removes a recipient source from a draft.
func (s *Store) RemoveSource(ctx context.Context, circularID, sourceID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := lockDraftInTx(ctx, tx, circularID); err != nil {
			return err
		}
		result, err := tx.Exec(ctx, `DELETE FROM circular_mail_sources WHERE id = $1 AND circular_mail_id = $2`, sourceID, circularID)
		if err != nil {
			return err
		}
		if result.RowsAffected() == 0 {
			return ErrSourceNotFound
		}
		return touchDraftInTx(ctx, tx, circularID)
	})
}

// touchDraftInTx counts a change of the recipients, see CircularMail.EditCount. updated_at stays: it is the
// state of the editor on the same page, which would otherwise be outdated after every new source.
func touchDraftInTx(ctx context.Context, tx pgx.Tx, circularID int64) error {
	_, err := tx.Exec(ctx, `UPDATE circular_mails SET edit_count = edit_count + 1 WHERE id = $1`, circularID)
	return err
}

// ---------- Accounts of the sources ----------

// matchQuery lists every (source, account) pair of a circular mail. Sources whose event, group
// or role is gone match nobody.
const matchQuery = `
	SELECT source.id, source.kind, attendee.user_id
	FROM circular_mail_sources source
	JOIN event_attendees attendee ON attendee.event_id = source.event_id AND attendee.status = ANY (source.statuses)
	WHERE source.circular_mail_id = $1 AND source.kind = 'event'
	UNION ALL
	SELECT source.id, source.kind, member.user_id
	FROM circular_mail_sources source
	JOIN circular_group_members member ON member.group_id = source.group_id
	WHERE source.circular_mail_id = $1 AND source.kind = 'group'
	UNION ALL
	SELECT source.id, source.kind, users.id
	FROM circular_mail_sources source CROSS JOIN users
	WHERE source.circular_mail_id = $1 AND source.kind = 'team'
	  AND EXISTS (SELECT 1 FROM user_roles JOIN roles ON roles.id = user_roles.role_id
	              WHERE user_roles.user_id = users.id AND roles.is_team)
	UNION ALL
	SELECT source.id, source.kind, member.user_id
	FROM circular_mail_sources source
	JOIN user_roles member ON member.role_id = source.role_id
	WHERE source.circular_mail_id = $1 AND source.kind = 'role'`

// listMatches returns every (source, account) pair of a circular mail (matchQuery), read with db.
func listMatches(ctx context.Context, db database.Querier, circularID int64) ([]sourceMatch, error) {
	rows, err := db.Query(ctx, matchQuery, circularID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (sourceMatch, error) {
		var match sourceMatch
		err := row.Scan(&match.SourceID, &match.Kind, &match.UserID)
		return match, err
	})
}
