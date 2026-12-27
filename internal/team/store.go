// Database access: team members (derived from roles), their details and
// the shared team photo.

package team

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/site"
)

// Store encapsulates all SQL queries for the team.
type Store struct {
	db *pgxpool.Pool
}

// NewStore creates a store on the shared connection pool.
func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// ---------- Team members ----------

// memberQuery returns team members with their details (if any) and
// all roles as two parallel arrays (name, color) in the same order
// as in the role list (columns as scanMember).
const memberQuery = `
	SELECT u.id, u.nickname, u.first_name || ' ' || u.last_name, u.email, u.last_login_at,
	       COALESCE(tp.motto, ''), COALESCE(tp.photo_media_id::text, ''),
	       ARRAY(SELECT r.name FROM user_roles ur JOIN roles r ON r.id = ur.role_id
	             WHERE ur.user_id = u.id ORDER BY r.is_superuser DESC, lower(r.name)),
	       ARRAY(SELECT r.color FROM user_roles ur JOIN roles r ON r.id = ur.role_id
	             WHERE ur.user_id = u.id ORDER BY r.is_superuser DESC, lower(r.name))` + memberSource

// memberSource restricts to team members: active users with at least
// one team role (also for the plain ID list in LockMemberIDsInTx).
const memberSource = `
	FROM users u
	LEFT JOIN team_profiles tp ON tp.user_id = u.id
	WHERE u.is_active
	  AND EXISTS (SELECT 1 FROM user_roles ur JOIN roles r ON r.id = ur.role_id
	              WHERE ur.user_id = u.id AND r.is_team)`

// memberOrder: fixed position; members without a position go to the end (alphabetically).
const memberOrder = ` ORDER BY tp.position NULLS LAST, lower(u.nickname), u.id`

// scanMember reads a row from memberQuery.
func scanMember(row pgx.Row) (Member, error) {
	var (
		member                Member
		roleNames, roleColors []string
	)
	err := row.Scan(&member.UserID, &member.Nickname, &member.FullName, &member.Email, &member.LastLoginAt,
		&member.Motto, &member.PhotoMediaID, &roleNames, &roleColors)
	for i := range roleNames {
		member.Roles = append(member.Roles, RoleBadge{Name: roleNames[i], Color: roleColors[i]})
	}
	return member, err
}

// ListMembers returns all team members in the fixed order, with contact details
// and roles for the internal overview (the public page uses ListPublicMembers).
func (s *Store) ListMembers(ctx context.Context) ([]Member, error) {
	rows, err := s.db.Query(ctx, memberQuery+memberOrder)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var members []Member
	for rows.Next() {
		member, err := scanMember(rows)
		if err != nil {
			return nil, err
		}
		members = append(members, member)
	}
	return members, rows.Err()
}

// publicMemberQuery returns team members with only what the public team page
// shows: nickname, motto and photo. Contact details (name, e-mail, last login)
// and roles are deliberately not loaded, so that a later template change
// cannot publish them by accident.
const publicMemberQuery = `
	SELECT u.id, u.nickname, COALESCE(tp.motto, ''), COALESCE(tp.photo_media_id::text, '')` + memberSource

// ListPublicMembers returns all team members in the fixed order for the
// public team page – without contact details and roles (see publicMemberQuery).
func (s *Store) ListPublicMembers(ctx context.Context) ([]Member, error) {
	rows, err := s.db.Query(ctx, publicMemberQuery+memberOrder)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Member, error) {
		var member Member
		err := row.Scan(&member.UserID, &member.Nickname, &member.Motto, &member.PhotoMediaID)
		return member, err
	})
}

// GetMember loads a team member; ErrNotFound if the user no longer belongs to the team.
func (s *Store) GetMember(ctx context.Context, userID int64) (Member, error) {
	member, err := scanMember(s.db.QueryRow(ctx, memberQuery+` AND u.id = $1`, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Member{}, ErrNotFound
	}
	return member, err
}

// GetFormerMember loads somebody who no longer belongs to the team but still has a photo (see FormerMember);
// ErrNotFound for everybody else, also for current members.
func (s *Store) GetFormerMember(ctx context.Context, userID int64) (FormerMember, error) {
	var member FormerMember
	err := s.db.QueryRow(ctx, `
		SELECT u.id, u.nickname, photo.photo_media_id::text
		FROM users u JOIN team_profiles photo ON photo.user_id = u.id AND photo.photo_media_id IS NOT NULL
		WHERE u.id = $1 AND u.id NOT IN (SELECT u.id`+memberSource+`)`, userID).
		Scan(&member.UserID, &member.Nickname, &member.PhotoMediaID)
	if errors.Is(err, pgx.ErrNoRows) {
		return FormerMember{}, ErrNotFound
	}
	return member, err
}

// LockMemberInTx keeps the account of a team member from being deleted until the end of the transaction and
// returns the nickname; ErrNotFound if the user does not (any more) belong to the team. Without the lock, the
// row in team_profiles would fail at its foreign key.
func (s *Store) LockMemberInTx(ctx context.Context, tx pgx.Tx, userID int64) (nickname string, err error) {
	err = tx.QueryRow(ctx, `SELECT u.nickname`+memberSource+` AND u.id = $1 FOR KEY SHARE OF u`, userID).Scan(&nickname)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return nickname, err
}

// SetMottoInTx saves the motto (creates the details if needed).
func (s *Store) SetMottoInTx(ctx context.Context, tx pgx.Tx, userID int64, motto string) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO team_profiles (user_id, motto) VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET motto = EXCLUDED.motto, updated_at = now()`,
		userID, motto)
	return err
}

// SetPhotoInTx sets the photo of a member (creates the details if needed).
func (s *Store) SetPhotoInTx(ctx context.Context, tx pgx.Tx, userID int64, photoMediaID string) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO team_profiles (user_id, photo_media_id) VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET photo_media_id = EXCLUDED.photo_media_id, updated_at = now()`,
		userID, photoMediaID)
	return err
}

// RemovePhotoInTx removes the photo of a current or former member and reports whether there was one.
func (s *Store) RemovePhotoInTx(ctx context.Context, tx pgx.Tx, userID int64) (wasRemoved bool, err error) {
	result, err := tx.Exec(ctx, `
		UPDATE team_profiles SET photo_media_id = NULL, updated_at = now()
		WHERE user_id = $1 AND photo_media_id IS NOT NULL`, userID)
	return result.RowsAffected() > 0, err
}

// LockMemberIDsInTx returns the IDs of all current team members in their current order (members without a
// position at the end, alphabetically) for writing new positions. Only one transaction at a time gets them, so
// of two simultaneous moves the second one builds on the first. It also keeps their accounts from being deleted
// until the end of the transaction: otherwise the row of a member who disappears meanwhile would fail at its
// foreign key. The order is read in a statement of its own, after the locks.
func (s *Store) LockMemberIDsInTx(ctx context.Context, tx pgx.Tx) ([]int64, error) {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('team_order'))`); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `SELECT 1`+memberSource+` ORDER BY u.id FOR KEY SHARE OF u`); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT u.id`+memberSource+memberOrder)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// SavePositionsInTx gives the members the positions 1…n in the order of
// memberIDs. The upsert also creates the row for members who had none yet. It writes the rows by
// ID and not in the order of the list, the same order as everywhere (.claude/rules/database.md).
func (s *Store) SavePositionsInTx(ctx context.Context, tx pgx.Tx, memberIDs []int64) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO team_profiles (user_id, position)
		SELECT ordered.user_id, ordered.ordinality::int
		FROM unnest($1::bigint[]) WITH ORDINALITY AS ordered(user_id, ordinality)
		ORDER BY ordered.user_id
		ON CONFLICT (user_id) DO UPDATE SET position = EXCLUDED.position`, memberIDs)
	return err
}

// ---------- Team photo ----------

// The team photo is in site_settings (key/value), because there is exactly one.
// A foreign key to media is missing there; the service holds the image while it saves
// (media.LockInTx), and the media library does not delete used images. Written through
// site.SaveSettingInTx: an empty value deletes the key, GetGroupPhoto reads a
// missing key as empty.
const (
	keyGroupPhotoMediaID = "team.photo_media_id"
	keyGroupPhotoCaption = "team.photo_caption"
)

// GetGroupPhoto loads the team photo. If the image is missing from the media library, it counts as not set.
func (s *Store) GetGroupPhoto(ctx context.Context) (GroupPhoto, error) {
	var groupPhoto GroupPhoto
	err := s.db.QueryRow(ctx, `
		SELECT COALESCE(max(value) FILTER (WHERE key = $1), ''),
		       COALESCE(max(value) FILTER (WHERE key = $2), '')
		FROM site_settings WHERE key IN ($1, $2)`, keyGroupPhotoMediaID, keyGroupPhotoCaption).
		Scan(&groupPhoto.MediaID, &groupPhoto.Caption)
	if err != nil || groupPhoto.MediaID == "" {
		return groupPhoto, err
	}
	var exists bool
	err = s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM media WHERE id::text = $1)`, groupPhoto.MediaID).Scan(&exists)
	if !exists {
		groupPhoto.MediaID = ""
	}
	return groupPhoto, err
}

// LockGroupPhotoInTx makes changes to the team photo run one after another. As long as there is no team photo,
// there is no row a second one could wait for: it would remove the usage in the media library that belongs
// to the photo somebody else is setting.
func (s *Store) LockGroupPhotoInTx(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('team_group_photo'))`)
	return err
}

// SetGroupPhotoInTx sets the team photo; an empty ID removes it.
func (s *Store) SetGroupPhotoInTx(ctx context.Context, tx pgx.Tx, mediaID string) error {
	return site.SaveSettingInTx(ctx, tx, keyGroupPhotoMediaID, mediaID)
}

// SetGroupPhotoCaptionInTx saves the caption of the team photo; an empty caption removes it.
func (s *Store) SetGroupPhotoCaptionInTx(ctx context.Context, tx pgx.Tx, caption string) error {
	return site.SaveSettingInTx(ctx, tx, keyGroupPhotoCaption, caption)
}
