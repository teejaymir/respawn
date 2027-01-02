// Database access: the local password and the link to Keycloak. Only internal/credentials changes them.

package auth

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
	"respawn/internal/detach"
)

// ErrEmailChanged: the account has another address than the one somebody has proven to read, or its Keycloak user was found for.
var ErrEmailChanged = errors.New("e-mail address changed since it was checked")

// ErrLinkChanged: the account was linked to Keycloak, or released from it, since it was loaded. Nothing was written: whoever
// saves a password or an address here has decided by the link whether it belongs in Keycloak too.
var ErrLinkChanged = errors.New("keycloak link changed since the account was loaded")

// ChangePassword stores a new local password for user, as loaded, and ends all sessions of the account except keepSession, in
// one transaction. proof is that of the current password, or waived. ErrLinkChanged if the account has another Keycloak
// link by now, ErrPasswordChanged if the proof does not hold any more, ErrNotFound if the account is gone.
func (s *Store) ChangePassword(ctx context.Context, user User, passwordHash PasswordHash, proof PasswordProof, keepSession string) error {
	if passwordHash.IsEmpty() {
		return errEmptyPasswordHash
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		result, err := tx.Exec(ctx, `UPDATE users SET password_hash = $4
			WHERE id = $1 AND keycloak_subject IS NOT DISTINCT FROM NULLIF($5, '') AND `+passwordUnchanged,
			proof.arguments(user.ID, passwordHash.hash, user.KeycloakSubject)...)
		if err := requireProvenRow(ctx, tx, user.ID, result, err); err != nil {
			return explainChangedLink(ctx, tx, user, err)
		}
		return deleteUserSessions(ctx, tx, user.ID, keepSession)
	})
}

// explainChangedLink returns ErrLinkChanged instead of refusal, an ErrPasswordChanged, if the account has another link than user.
// It comes first because the move to Keycloak removes the local password as well.
func explainChangedLink(ctx context.Context, db database.Querier, user User, refusal error) error {
	if !errors.Is(refusal, ErrPasswordChanged) {
		return refusal
	}
	var isSameLink bool
	err := db.QueryRow(ctx, `SELECT keycloak_subject IS NOT DISTINCT FROM NULLIF($2, '') FROM users WHERE id = $1`,
		user.ID, user.KeycloakSubject).Scan(&isSameLink)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrNotFound
	case err != nil:
		return err
	case !isSameLink:
		return ErrLinkChanged
	}
	return refusal
}

// ResetPassword is ChangePassword for somebody who has only proven the address email, with a link sent there: it
// ends all sessions and writes nothing if the account has another address by now (ErrEmailChanged) or another Keycloak
// link than user (ErrLinkChanged). ErrNotFound if the account is gone.
func (s *Store) ResetPassword(ctx context.Context, user User, passwordHash PasswordHash, email string) error {
	if passwordHash.IsEmpty() {
		return errEmptyPasswordHash
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// The CASE instead of a condition: without a row the statement would not tell what is missing
		var isSameAddress, isSameLink bool
		err := tx.QueryRow(ctx, `UPDATE users SET password_hash = CASE
				WHEN lower(email) = lower($3) AND keycloak_subject IS NOT DISTINCT FROM NULLIF($4, '') THEN $2 ELSE password_hash END
			WHERE id = $1 RETURNING lower(email) = lower($3), keycloak_subject IS NOT DISTINCT FROM NULLIF($4, '')`,
			user.ID, passwordHash.hash, email, user.KeycloakSubject).Scan(&isSameAddress, &isSameLink)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return ErrNotFound
		case err != nil:
			return err
		case !isSameAddress:
			return ErrEmailChanged
		case !isSameLink:
			return ErrLinkChanged
		}
		return deleteUserSessions(ctx, tx, user.ID, "")
	})
}

// proofLoadTimeout is how long VerifyLocalPassword may take to load the hash; it is one row that no save holds back from a reader.
const proofLoadTimeout = 10 * time.Second

// VerifyLocalPassword compares a password with the local bcrypt hash of the account. If it is correct, proof
// stands for it; the caller passes it to everything the password permits.
// Without a local hash it compares against a dummy hash and reports false, so the
// response time does not reveal whether a local password exists.
//
// With a free place the password is checked to the end even if the visitor is gone, and so the hash is loaded to the end as well: whoever
// hangs up must not get out of the attempt being counted. Only waiting for a place ends with the request.
func (s *Store) VerifyLocalPassword(ctx context.Context, id int64, password string) (proof PasswordProof, isCorrect bool, err error) {
	loadContext, cancel := detach.FromRequest(ctx, proofLoadTimeout)
	defer cancel()
	proof, err = s.LoadPasswordProof(loadContext, id)
	if errors.Is(err, ErrNotFound) {
		if err := SimulatePasswordCheck(ctx, password); err != nil {
			return PasswordProof{}, false, err
		}
		return PasswordProof{}, false, ErrNotFound
	}
	if err != nil {
		return PasswordProof{}, false, err
	}
	if proof.hash == nil {
		return PasswordProof{}, false, SimulatePasswordCheck(ctx, password)
	}
	isCorrect, err = proof.MatchesPassword(ctx, password)
	return proof, isCorrect, err
}

// errEmptyPasswordHash: somebody passed on "no password" where a password has to be set. Stored as an empty text the account would
// count as having a password that nobody can enter. Removing it is ClearLocalPassword.
var errEmptyPasswordHash = errors.New("auth: empty password hash")

// SetLocalPassword stores a local password and leaves the sessions alone: it refreshes the copy of a
// password that has just been checked. For a new password see ChangePassword. It returns the proof for the new hash,
// which replaces the given one. Errors: ErrPasswordChanged, ErrNotFound.
func (s *Store) SetLocalPassword(ctx context.Context, id int64, passwordHash PasswordHash, proof PasswordProof) (PasswordProof, error) {
	if err := setLocalPassword(ctx, s.db, id, passwordHash, proof); err != nil {
		return proof, err
	}
	return passwordHash.proof(), nil
}

// setLocalPassword is the statement of SetLocalPassword. It refuses an empty hash.
func setLocalPassword(ctx context.Context, db database.Querier, id int64, passwordHash PasswordHash, proof PasswordProof) error {
	if passwordHash.IsEmpty() {
		return errEmptyPasswordHash
	}
	result, err := db.Exec(ctx, `UPDATE users SET password_hash = $4 WHERE id = $1 AND `+passwordUnchanged,
		proof.arguments(id, passwordHash.hash)...)
	return requireProvenRow(ctx, db, id, result, err)
}

// FollowKeycloakPassword brings the local password in line with a new one that Keycloak has for user, as loaded; passwordHash is that of
// the new one, and no proof is needed, because it is valid already. With keepsCopy it is stored. Otherwise the copy of the old one is
// removed, but only as long as the account has the Keycloak link of user: released or linked to another Keycloak account meanwhile, it
// would keep the old password or none at all, so it gets the new one. The sessions stay. ErrNotFound if the account is gone.
func (s *Store) FollowKeycloakPassword(ctx context.Context, user User, passwordHash PasswordHash, keepsCopy bool) error {
	if passwordHash.IsEmpty() {
		return errEmptyPasswordHash
	}
	return requireRow(s.db.Exec(ctx, `UPDATE users SET password_hash = CASE WHEN keycloak_subject = $4 AND NOT $3 THEN NULL ELSE $2 END WHERE id = $1`,
		user.ID, passwordHash.hash, keepsCopy, user.KeycloakSubject))
}

// ClearLocalPassword removes the local password of user, as loaded; the account then lives in Keycloak only. An
// account with another Keycloak link by now keeps it (ErrLinkChanged): it may have been released, or linked to a Keycloak account
// without a password, while the caller was busy, and without the hash nobody could log in to it any more. It returns the proof that
// holds afterwards. ErrPasswordChanged if the given one does not hold any more; an account that is gone has nothing left to remove.
func (s *Store) ClearLocalPassword(ctx context.Context, user User, proof PasswordProof) (PasswordProof, error) {
	// The CASE instead of a condition: without a row the statement would not tell which one failed
	var isSameLink bool
	err := s.db.QueryRow(ctx, `UPDATE users SET password_hash = CASE WHEN keycloak_subject = $4 THEN NULL ELSE password_hash END
		WHERE id = $1 AND `+passwordUnchanged+` RETURNING COALESCE(keycloak_subject = $4, false)`,
		proof.arguments(user.ID, user.KeycloakSubject)...).Scan(&isSameLink)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if err := explainMissingRow(ctx, s.db, user.ID); !errors.Is(err, ErrNotFound) {
			return proof, err
		}
		return PasswordProof{}, nil
	case err != nil:
		return proof, err
	case !isSameLink:
		return proof, ErrLinkChanged
	}
	return PasswordProof{}, nil
}

// LinkKeycloakSubject links user, as loaded, to the Keycloak user that was found for its address; the local password stays. The
// first administrator is never linked: the statement then leaves the account as it is, without an error. proof is that of the
// password the caller has checked. Errors: ErrEmailChanged if the account has another address by now, ErrLinkChanged if it is linked
// to another Keycloak user, ErrPasswordChanged, ErrNotFound; ErrKeycloakSubjectTaken if another account already uses the subject.
func (s *Store) LinkKeycloakSubject(ctx context.Context, user User, subject string, proof PasswordProof) error {
	result, err := s.db.Exec(ctx, `UPDATE users SET keycloak_subject = CASE WHEN is_first_admin THEN keycloak_subject ELSE $4 END
		WHERE id = $1 AND lower(email) = lower($5) AND (keycloak_subject IS NULL OR keycloak_subject = $4) AND `+passwordUnchanged,
		proof.arguments(user.ID, subject, user.Email)...)
	return explainRefusedLink(ctx, s.db, user, subject, requireProvenRow(ctx, s.db, user.ID, result, err))
}

// explainRefusedLink returns instead of refusal, an ErrPasswordChanged of LinkKeycloakSubject, what else keeps user from being
// linked to subject: ErrEmailChanged or ErrLinkChanged.
func explainRefusedLink(ctx context.Context, db database.Querier, user User, subject string, refusal error) error {
	if !errors.Is(refusal, ErrPasswordChanged) {
		return refusal
	}
	var isSameAddress, isLinkable bool
	err := db.QueryRow(ctx, `SELECT lower(email) = lower($2), keycloak_subject IS NULL OR keycloak_subject = $3 FROM users WHERE id = $1`,
		user.ID, user.Email, subject).Scan(&isSameAddress, &isLinkable)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrNotFound
	case err != nil:
		return err
	case !isSameAddress:
		return ErrEmailChanged
	case !isLinkable:
		return ErrLinkChanged
	}
	return refusal
}
