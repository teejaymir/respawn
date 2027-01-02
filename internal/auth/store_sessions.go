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
// one of proof, and with it how the second factor was proven (secondFactor). A code that Respawn has checked is used up by it: without a
// session it stays valid, and two logins with the same one get one session. ErrNotFound if there is no such account any more: deleted, locked or
// with a new password. ErrSecondFactorChanged if secondFactor is not what the account asks for by now (requireSecondFactorInTx).
//
// FOR SHARE makes it wait for whoever changes the account right now, and that change wait for the session: a new
// password, a lock or a new app either is seen here or finds the session and ends it. The lock the foreign key takes (FOR KEY SHARE)
// gets along with a new password, so a login begun before it would get a session after all others have ended.
func (s *Store) CreateSession(ctx context.Context, tokenHash string, userID int64, proof PasswordProof, secondFactor SecondFactorProof,
	expiresAt time.Time, userAgent, ipAddress string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. The account, locked
		if err := requireRow(tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 AND is_active AND `+passwordUnchanged+` FOR SHARE`,
			proof.arguments(userID)...)); err != nil {
			return err
		}
		// 2. Its second factor, in statements of their own: one that has waited for the lock would still see the rows from before
		if err := requireSecondFactorInTx(ctx, tx, userID, secondFactor); err != nil {
			return err
		}
		// 3. The session
		_, err := tx.Exec(ctx, `INSERT INTO sessions (token_hash, user_id, expires_at, user_agent, ip, second_factor)
			VALUES ($1, $2, $3, $4, $5, NULLIF($6::text, ''))`, tokenHash, userID, expiresAt, userAgent, ipAddress, secondFactor.kind)
		return err
	})
}

// UserForSession loads the user of a valid session including roles and permissions.
// If the session points to an impersonated user, each call re-checks
// whether the impersonation is still allowed (target active, real user has
// users.impersonate and all permissions of the target). Then the result is the
// impersonated user with Impersonator = real user; otherwise the impersonation
// is ended in the database and the real user is returned.
func (s *Store) UserForSession(ctx context.Context, tokenHash string) (*CurrentUser, error) {
	// 1. Real user of the session, whether it has proven a second factor and, if needed, the ID of the impersonated account
	var impersonatedUserID *int64
	var hasSecondFactor bool
	realUser, err := scanUser(s.db.QueryRow(ctx, `
		SELECT `+userColumns+`, s.impersonated_user_id, s.second_factor IS NOT NULL
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1 AND s.expires_at > now() AND u.is_active`, tokenHash), &impersonatedUserID, &hasSecondFactor)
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
	realCurrentUser.hasSecondFactor = hasSecondFactor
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
		impersonatedUser := NewCurrentUser(target, &realCurrentUser.User, tokenHash)
		impersonatedUser.hasSecondFactor = hasSecondFactor
		return impersonatedUser, nil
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

// DeleteUserSessions ends all sessions of a user except keepSession. It locks the account first, as setting up and removing a one-time code or
// changing the own password do before they end the other sessions: two requests that each keep the session the other one ends would otherwise
// wait for each other. DeleteExpiredSessions locks no account and needs none: nobody keeps an expired session.
func (s *Store) DeleteUserSessions(ctx context.Context, userID int64, keepSession string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE`, userID); err != nil {
			return err
		}
		return deleteUserSessions(ctx, tx, userID, keepSession)
	})
}

// deleteUserSessions is the variant for running transactions that have locked the account.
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
