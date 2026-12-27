// Database access: sessions, impersonations and the moment of the last login.

package auth

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
)

// CreateSession stores a new session (only the hash of the token) for an active account whose password is still the
// one of proof. ErrNotFound if there is no such account any more: deleted, locked or with a new password.
//
// FOR SHARE makes it wait for whoever changes the account right now, and that change wait for the session: a new
// password or a lock either is seen here or finds the session and ends it. The lock the foreign key takes (FOR KEY SHARE)
// gets along with a new password, so a login begun before it would get a session after all others have ended.
func (s *Store) CreateSession(ctx context.Context, tokenHash string, userID int64, proof PasswordProof, expiresAt time.Time, userAgent, ipAddress string) error {
	return requireRow(s.db.Exec(ctx, `
		INSERT INTO sessions (token_hash, user_id, expires_at, user_agent, ip)
		SELECT $4, id, $5, $6, $7 FROM users WHERE id = $1 AND is_active AND `+passwordUnchanged+` FOR SHARE`,
		proof.arguments(userID, tokenHash, expiresAt, userAgent, ipAddress)...))
}

// UserForSession loads the user of a valid session including roles and permissions.
// If the session points to an impersonated user, each call re-checks
// whether the impersonation is still allowed (target active, real user has
// users.impersonate and all permissions of the target). Then the result is the
// impersonated user with Impersonator = real user; otherwise the impersonation
// is ended in the database and the real user is returned.
func (s *Store) UserForSession(ctx context.Context, tokenHash string) (*CurrentUser, error) {
	// 1. Real user of the session and, if needed, the ID of the impersonated account
	var impersonatedUserID *int64
	realUser, err := scanUser(s.db.QueryRow(ctx, `
		SELECT `+userColumns+`, s.impersonated_user_id
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1 AND s.expires_at > now() AND u.is_active`, tokenHash), &impersonatedUserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rolesByUser, err := loadUserRoles(ctx, s.db, []int64{realUser.ID})
	if err != nil {
		return nil, err
	}
	realUser.Roles = rolesByUser[realUser.ID]
	realCurrentUser := NewCurrentUser(realUser, nil, tokenHash)
	if impersonatedUserID == nil {
		return realCurrentUser, nil
	}

	// 2. Check the impersonation – the conditions may have changed since the start
	// (target blocked, real user's permissions revoked).
	target, err := s.GetUser(ctx, *impersonatedUserID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	if err == nil && target.IsActive && realCurrentUser.Can(PermUsersImpersonate) && realCurrentUser.CanManage(target) {
		return NewCurrentUser(target, &realCurrentUser.User, tokenHash), nil
	}

	// 3. No longer allowed: end the impersonation, the session continues as the real user
	if err := s.EndImpersonation(ctx, tokenHash); err != nil {
		return nil, err
	}
	return realCurrentUser, nil
}

// StartImpersonation lets the session run as targetUserID from now on. The
// checks (permission, active, not self, CanManage) are done by the caller;
// last_login_at and the target's sessions remain untouched. ErrNotFound if the account is gone.
func (s *Store) StartImpersonation(ctx context.Context, sessionHash string, targetUserID int64) error {
	_, err := s.db.Exec(ctx, `
		UPDATE sessions SET impersonated_user_id = $2, impersonation_started_at = now()
		WHERE token_hash = $1`, sessionHash, targetUserID)
	if database.IsForeignKeyViolation(err) {
		return ErrNotFound
	}
	return err
}

// EndImpersonation ends the impersonation of the session; it continues as the real user.
func (s *Store) EndImpersonation(ctx context.Context, sessionHash string) error {
	_, err := s.db.Exec(ctx, `
		UPDATE sessions SET impersonated_user_id = NULL, impersonation_started_at = NULL
		WHERE token_hash = $1`, sessionHash)
	return err
}

// DeleteSession ends a single session (logout).
func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, tokenHash)
	return err
}

// DeleteUserSessions ends all sessions of a user except keepSession.
func (s *Store) DeleteUserSessions(ctx context.Context, userID int64, keepSession string) error {
	return deleteUserSessions(ctx, s.db, userID, keepSession)
}

// deleteUserSessions is the variant for running transactions.
func deleteUserSessions(ctx context.Context, db database.Querier, userID int64, keepSession string) error {
	_, err := db.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1 AND token_hash <> $2`, userID, keepSession)
	return err
}

// DeleteExpiredSessions removes expired sessions (called on every login).
func (s *Store) DeleteExpiredSessions(ctx context.Context) error {
	_, err := s.db.Exec(ctx, `DELETE FROM sessions WHERE expires_at <= now()`)
	return err
}

// RecordLogin stores the moment of a successful login (last_login_at). ErrNotFound if the account was
// deleted since the password was checked, ErrPasswordChanged if it has another password now.
func (s *Store) RecordLogin(ctx context.Context, id int64, proof PasswordProof) error {
	result, err := s.db.Exec(ctx, `UPDATE users SET last_login_at = now() WHERE id = $1 AND `+passwordUnchanged, proof.arguments(id)...)
	return requireProvenRow(ctx, s.db, id, result, err)
}
