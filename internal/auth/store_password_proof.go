// The proof that a password was checked: what ties a change or a session to the password it was asked for.

package auth

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"respawn/internal/database"
)

// ErrPasswordChanged: the local password of the account is not the one that was checked any more, so the check
// is worth nothing and nothing was written. It is an ErrInvalidCredentials: whoever typed the old password a moment too
// late is told the same as with a wrong one.
var ErrPasswordChanged = fmt.Errorf("password changed since it was checked: %w", ErrInvalidCredentials)

// PasswordProof is the local password hash of an account at the moment its password was checked. Checking takes
// time – up to passwordCheckMaxWait for a place and then a request to Keycloak –, and somebody may replace the password
// meanwhile and end all sessions. So whatever the check permits (a session, a new password, a new address) is
// written only while the hash is still this one; the row of the account decides in the same statement. Hashes are
// salted, so even the same password set again counts as another one.
//
// The zero value stands for an account without a local password: Keycloak alone knows it, and a change there does not
// show in the proof.
type PasswordProof struct {
	hash     *string
	isWaived bool
}

// WaivedPasswordProof is for whoever does not need the current password: the user administration, a reset link and the
// first session of an account that was just created.
func WaivedPasswordProof() PasswordProof { return PasswordProof{isWaived: true} }

// proof returns the proof for an account that has just got this hash.
func (passwordHash PasswordHash) proof() PasswordProof {
	if passwordHash.IsEmpty() {
		return PasswordProof{}
	}
	return PasswordProof{hash: &passwordHash.hash}
}

// passwordUnchanged is the condition on users that a proof still holds, for the arguments $2 and $3 of the
// statement (PasswordProof.arguments); $1 is the account.
const passwordUnchanged = `($2::boolean OR password_hash IS NOT DISTINCT FROM $3::text)`

// arguments returns $1 to $3 of a statement with passwordUnchanged, followed by the further ones.
func (proof PasswordProof) arguments(userID int64, further ...any) []any {
	return append([]any{userID, proof.isWaived, proof.hash}, further...)
}

// LoadPasswordProof returns the proof for a password that Keycloak is about to check. It has to be loaded before Keycloak
// is asked: a password replaced after the answer has another copy here. ErrNotFound if the account is gone.
func (s *Store) LoadPasswordProof(ctx context.Context, id int64) (PasswordProof, error) {
	var proof PasswordProof
	err := s.db.QueryRow(ctx, `SELECT password_hash FROM users WHERE id = $1`, id).Scan(&proof.hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return PasswordProof{}, ErrNotFound
	}
	return proof, err
}

// MatchesPassword reports whether password is the one the proof stands for; false without a local password.
// ErrPasswordCheckBusy if no place gets free.
func (proof PasswordProof) MatchesPassword(ctx context.Context, password string) (bool, error) {
	if proof.hash == nil {
		return false, nil
	}
	return passwordMatches(ctx, *proof.hash, password)
}

// HasLocalPassword reports whether the account had a local password at that moment.
func (proof PasswordProof) HasLocalPassword() bool { return proof.hash != nil }

// LockProvenInTx locks an account for a change outside this package that the checked password permits (a noted address in
// internal/emailconfirm) and returns its address as it is now. Compared and locked in one statement: a new password either is seen
// here or waits until the change is saved. ErrPasswordChanged if the proof does not hold any more, ErrNotFound if the account is gone.
func LockProvenInTx(ctx context.Context, tx pgx.Tx, userID int64, proof PasswordProof) (email string, err error) {
	err = tx.QueryRow(ctx, `SELECT email FROM users WHERE id = $1 AND `+passwordUnchanged+` FOR UPDATE`, proof.arguments(userID)...).Scan(&email)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", explainMissingRow(ctx, tx, userID)
	}
	return email, err
}

// requireProvenRow is requireRow for an UPDATE with passwordUnchanged: without a row the password is another one
// (ErrPasswordChanged) or the account is gone (ErrNotFound).
func requireProvenRow(ctx context.Context, db database.Querier, id int64, result pgconn.CommandTag, err error) error {
	if err := requireRow(result, err); !errors.Is(err, ErrNotFound) {
		return err
	}
	return explainMissingRow(ctx, db, id)
}

// explainMissingRow tells why a statement with passwordUnchanged found no row: ErrPasswordChanged or ErrNotFound.
func explainMissingRow(ctx context.Context, db database.Querier, id int64) error {
	var exists bool
	if err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id = $1)`, id).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return ErrPasswordChanged
	}
	return ErrNotFound
}
