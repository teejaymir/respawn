// Database access: the one-time codes that Respawn checks itself (user_second_factors, user_recovery_codes). The rules are in
// internal/secondfactor. The rows are written here because a code is used up in the transaction of what it permits.
//
// Every change locks the account first (FOR NO KEY UPDATE), then the app and its recovery codes, then the sessions. So two changes to one
// account run one after the other, and the statements after the lock see what the other one has left. A login does the same with a weaker lock
// (FOR SHARE, Store.CreateSession): it waits for a change, but not for another login; two with the same code meet at the row that uses it up.

package auth

import (
	"context"
	"crypto/sha256"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
)

// SecondFactor is the app somebody has set up for the own account. It must not reach a template as it is.
type SecondFactor struct {
	ID int64
	// SecretCiphertext is the secret shared with the app, encrypted with APP_SECRET_KEY.
	SecretCiphertext string
	// LastUsedStep is the 30-second step of the last accepted code; only later ones are valid.
	LastUsedStep int64
	CreatedAt    time.Time
	// RecoveryCodeCount is how many recovery codes are left.
	RecoveryCodeCount int
}

// NewSecondFactor is what an account gets when it sets up an app.
type NewSecondFactor struct {
	SecretCiphertext string
	// UsedStep is the step of the code that has proven the setup; it is used up with it.
	UsedStep           int64
	RecoveryCodeHashes [][sha256.Size]byte
}

// LoadSecondFactor returns the app of an account, nil if none is set up or the account is gone.
func (s *Store) LoadSecondFactor(ctx context.Context, userID int64) (*SecondFactor, error) {
	var factor SecondFactor
	err := s.db.QueryRow(ctx, `SELECT id, secret_ciphertext, last_used_step, created_at,
			(SELECT count(*) FROM user_recovery_codes WHERE factor_id = user_second_factors.id)
		FROM user_second_factors WHERE user_id = $1`, userID).
		Scan(&factor.ID, &factor.SecretCiphertext, &factor.LastUsedStep, &factor.CreatedAt, &factor.RecoveryCodeCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &factor, nil
}

// HasRecoveryCode reports whether a recovery code of the app is still valid.
func (s *Store) HasRecoveryCode(ctx context.Context, factorID int64, codeHash [sha256.Size]byte) (bool, error) {
	var exists bool
	err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM user_recovery_codes WHERE factor_id = $1 AND code_hash = $2)`,
		factorID, codeHash[:]).Scan(&exists)
	return exists, err
}

// SetUpSecondFactor stores an app with its recovery codes for user, as loaded. All other sessions end, because they have proven less than
// is asked from now on; the session ownSession has just proven a code and remembers it. proof is that of the current password.
// Errors: ErrSecondFactorExists, ErrLinkChanged, ErrPasswordChanged, ErrNotFound; nothing is written then.
func (s *Store) SetUpSecondFactor(ctx context.Context, user User, proof PasswordProof, factor NewSecondFactor, ownSession string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockForSecondFactorInTx(ctx, tx, user, proof); err != nil {
			return err
		}
		var factorID int64
		err := tx.QueryRow(ctx, `INSERT INTO user_second_factors (user_id, secret_ciphertext, last_used_step) VALUES ($1, $2, $3)
			ON CONFLICT (user_id) DO NOTHING RETURNING id`, user.ID, factor.SecretCiphertext, factor.UsedStep).Scan(&factorID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrSecondFactorExists
		}
		if err != nil {
			return err
		}
		if err := insertRecoveryCodes(ctx, tx, factorID, factor.RecoveryCodeHashes); err != nil {
			return err
		}
		if err := deleteUserSessions(ctx, tx, user.ID, ownSession); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE sessions SET second_factor = $3 WHERE token_hash = $1 AND user_id = $2 AND second_factor IS NULL`,
			ownSession, user.ID, factorKindAppCode)
		return err
	})
}

// RemoveSecondFactor removes the app of user, as loaded, with its recovery codes. It takes the proof of the current password and of a code.
// All other sessions end; ownSession goes on without a proven code, unless Keycloak has checked it. Errors: ErrNoSecondFactor,
// ErrSecondFactorChanged, ErrLinkChanged, ErrPasswordChanged, ErrNotFound; nothing is written then.
func (s *Store) RemoveSecondFactor(ctx context.Context, user User, proof PasswordProof, code SecondFactorProof, ownSession string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockForSecondFactorInTx(ctx, tx, user, proof); err != nil {
			return err
		}
		// The code is compared in the DELETE itself: using it up first would write the row twice
		result, err := tx.Exec(ctx, `DELETE FROM user_second_factors WHERE user_id = $1 AND id = $2 AND CASE $3
				WHEN 'app_code' THEN last_used_step < $4
				WHEN 'recovery_code' THEN EXISTS (SELECT 1 FROM user_recovery_codes WHERE factor_id = $2 AND code_hash = $5)
				ELSE false END`,
			user.ID, code.factorID, code.kind, code.step, code.codeHash[:])
		if err != nil {
			return err
		}
		if result.RowsAffected() == 0 {
			return explainMissingFactor(ctx, tx, user.ID)
		}
		if err := deleteUserSessions(ctx, tx, user.ID, ownSession); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE sessions SET second_factor = NULL WHERE token_hash = $1 AND user_id = $2 AND second_factor <> $3`,
			ownSession, user.ID, factorKindKeycloak)
		return err
	})
}

// ReplaceRecoveryCodes gives user, as loaded, new recovery codes; the old ones are void. The code is used up. Errors as with
// RemoveSecondFactor.
func (s *Store) ReplaceRecoveryCodes(ctx context.Context, user User, proof PasswordProof, code SecondFactorProof, codeHashes [][sha256.Size]byte) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockForSecondFactorInTx(ctx, tx, user, proof); err != nil {
			return err
		}
		if err := consumeSecondFactorInTx(ctx, tx, user.ID, code); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM user_recovery_codes WHERE factor_id = $1`, code.factorID); err != nil {
			return err
		}
		return insertRecoveryCodes(ctx, tx, code.factorID, codeHashes)
	})
}

// RemoveSecondFactorForAccount removes the app of somebody else, for the user administration, and ends all sessions of the account: whoever
// has lost the phone may have lost a logged-in browser with it. Errors: ErrNoSecondFactor, ErrNotFound.
func (s *Store) RemoveSecondFactorForAccount(ctx context.Context, userID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := requireRow(tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE`, userID)); err != nil {
			return err
		}
		result, err := tx.Exec(ctx, `DELETE FROM user_second_factors WHERE user_id = $1`, userID)
		if err != nil {
			return err
		}
		if result.RowsAffected() == 0 {
			return ErrNoSecondFactor
		}
		return deleteUserSessions(ctx, tx, userID, "")
	})
}

// ---------- Steps of the transactions ----------

// lockForSecondFactorInTx locks the account of user if its password is still the one of proof and its Keycloak link the one user was loaded
// with. What the transaction reads afterwards is up to date. Errors: ErrLinkChanged, ErrPasswordChanged, ErrNotFound.
func lockForSecondFactorInTx(ctx context.Context, tx pgx.Tx, user User, proof PasswordProof) error {
	result, err := tx.Exec(ctx, `SELECT 1 FROM users
		WHERE id = $1 AND keycloak_subject IS NOT DISTINCT FROM NULLIF($4, '') AND `+passwordUnchanged+` FOR NO KEY UPDATE`,
		proof.arguments(user.ID, user.KeycloakSubject)...)
	return explainChangedLink(ctx, tx, user, requireProvenRow(ctx, tx, user.ID, result, err))
}

// requireSecondFactorInTx decides whether a login has proven the second factor that the account has now, and uses its code up. The caller has locked the
// account. Whoever comes from Keycloak with a checked code needs none of Respawn. Otherwise an app that is set up asks for a code that was checked
// against this very app, and a login that has checked one needs that app. ErrSecondFactorChanged if it does not fit any more: checked once more, the
// login may be right all the same.
func requireSecondFactorInTx(ctx context.Context, tx pgx.Tx, userID int64, secondFactor SecondFactorProof) error {
	switch secondFactor.kind {
	case factorKindKeycloak:
		return nil
	case "":
		if err := explainMissingFactor(ctx, tx, userID); !errors.Is(err, ErrNoSecondFactor) {
			return err // set up since the login has looked
		}
		return nil
	}
	err := consumeSecondFactorInTx(ctx, tx, userID, secondFactor)
	if errors.Is(err, ErrNoSecondFactor) {
		return ErrSecondFactorChanged // removed since the code was checked
	}
	return err
}

// consumeSecondFactorInTx uses up a code that was checked: the step of the app moves on, a recovery code is deleted. If another request was
// faster, nothing matches any more. Errors: ErrSecondFactorChanged, ErrNoSecondFactor.
func consumeSecondFactorInTx(ctx context.Context, tx pgx.Tx, userID int64, code SecondFactorProof) error {
	statement, value := `UPDATE user_second_factors SET last_used_step = $3 WHERE user_id = $1 AND id = $2 AND last_used_step < $3`, any(code.step)
	if code.kind == factorKindRecoveryCode {
		statement, value = `DELETE FROM user_recovery_codes WHERE code_hash = $3 AND factor_id =
			(SELECT id FROM user_second_factors WHERE user_id = $1 AND id = $2)`, any(code.codeHash[:])
	}
	result, err := tx.Exec(ctx, statement, userID, code.factorID, value)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return explainMissingFactor(ctx, tx, userID)
	}
	return nil
}

// explainMissingFactor tells why a checked code did not match any more: ErrNoSecondFactor or ErrSecondFactorChanged.
func explainMissingFactor(ctx context.Context, db database.Querier, userID int64) error {
	var exists bool
	if err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM user_second_factors WHERE user_id = $1)`, userID).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return ErrSecondFactorChanged
	}
	return ErrNoSecondFactor
}

// insertRecoveryCodes stores the hashes of new recovery codes in one statement.
func insertRecoveryCodes(ctx context.Context, tx pgx.Tx, factorID int64, codeHashes [][sha256.Size]byte) error {
	hashes := make([][]byte, len(codeHashes))
	for i := range codeHashes {
		hashes[i] = codeHashes[i][:]
	}
	_, err := tx.Exec(ctx, `INSERT INTO user_recovery_codes (factor_id, code_hash) SELECT $1, unnest($2::bytea[])`, factorID, hashes)
	return err
}
