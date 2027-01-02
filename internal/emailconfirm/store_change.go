// Database access: new addresses that are only noted until their link was clicked. A noted address is a token with the purpose
// PurposeChange, there is no other record of it (migration 0056_confirmed_address_change.sql).

package emailconfirm

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/auth"
	"respawn/internal/database"
)

// errAccountChanged: the account has another address than the one that was loaded with it.
var errAccountChanged = fmt.Errorf("emailconfirm: account: %w", database.ErrChanged)

// AddressChange is a new address that waits for its confirmation.
type AddressChange struct {
	Email     string
	ExpiresAt time.Time // when the link in the newest mail stops working
}

// loadAddressChange returns the noted address of an account, ErrNoAddressChange without one. Noted is what a click would still put
// in place: the link is neither used nor expired, and the account has the address it had when the link was sent. All open links
// carry the same address (reserveChange), so the one that lives longest tells how long it is noted.
func loadAddressChange(ctx context.Context, db database.Querier, userID int64) (AddressChange, error) {
	var change AddressChange
	err := db.QueryRow(ctx, `
		SELECT t.email, t.expires_at
		FROM email_confirmation_tokens t
		JOIN users u ON u.id = t.user_id
		WHERE t.user_id = $1 AND t.purpose = 'change' AND t.used_at IS NULL AND t.expires_at > now() AND t.old_email = u.email
		ORDER BY t.expires_at DESC LIMIT 1`, userID).Scan(&change.Email, &change.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return AddressChange{}, ErrNoAddressChange
	}
	return change, err
}

// loadChange is loadAddressChange outside a transaction.
func (s *Store) loadChange(ctx context.Context, userID int64) (AddressChange, error) {
	return loadAddressChange(ctx, s.db, userID)
}

// reserveChange notes email as the new address of user, as loaded, and books the mail with the link. Another address noted before is
// dropped; links for the same one stay valid, so it does not matter which of two mails arrives. proof is that of the current
// password: a new one ends what was noted (closeChangesOf), so nothing may be noted with the old one after that. Errors:
// auth.ErrPasswordChanged, ErrTooSoon, ErrDailyLimit, errAccountChanged (another address by now), auth.ErrNotFound.
func (s *Store) reserveChange(ctx context.Context, user auth.User, email string, proof auth.PasswordProof, tokenHash string) (reservation, error) {
	var booked reservation
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		currentEmail, err := auth.LockProvenInTx(ctx, tx, user.ID, proof)
		if err != nil {
			return err
		}
		if currentEmail != user.Email {
			return errAccountChanged
		}
		if err := closeChangesInTx(ctx, tx, user.ID, exceptAddress, email); err != nil {
			return err
		}
		booked, err = bookSendInTx(ctx, tx, tokenHash, Link{UserID: user.ID, Email: email, Purpose: PurposeChange, oldEmail: currentEmail})
		return err
	})
	return booked, err
}

// reserveChangeAgain books another mail for the address that is noted already. It needs no password: the address was chosen with it.
// Errors: ErrNoAddressChange, ErrTooSoon, ErrDailyLimit, auth.ErrNotFound.
func (s *Store) reserveChangeAgain(ctx context.Context, userID int64, tokenHash string) (reservation, error) {
	var booked reservation
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		currentEmail, err := auth.LockProvenInTx(ctx, tx, userID, auth.WaivedPasswordProof())
		if err != nil {
			return err
		}
		change, err := loadAddressChange(ctx, tx, userID)
		if err != nil {
			return err
		}
		booked, err = bookSendInTx(ctx, tx, tokenHash, Link{UserID: userID, Email: change.Email, Purpose: PurposeChange, oldEmail: currentEmail})
		return err
	})
	return booked, err
}

// discardChange drops the noted address of an account; ErrNoAddressChange if there was none, but then a link that somebody is
// clicking right now is closed all the same: should the click fail, it does not come back.
func (s *Store) discardChange(ctx context.Context, userID int64) error {
	hasChange := false
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockAccountOfLinks(ctx, tx, &userID, ""); err != nil {
			return err
		}
		_, err := loadAddressChange(ctx, tx, userID)
		if err != nil && !errors.Is(err, ErrNoAddressChange) {
			return err
		}
		hasChange = err == nil
		return closeChangesInTx(ctx, tx, userID, exceptAddress, "")
	})
	if err == nil && !hasChange {
		return ErrNoAddressChange
	}
	return err
}

// closeChangesOf drops what is noted for an account whose password is new. Without a userID (0) the account is the one linked to the
// Keycloak user keycloakSubject; there may be none, then there is nothing to do.
func (s *Store) closeChangesOf(ctx context.Context, userID int64, keycloakSubject string) error {
	return s.closeChanges(ctx, userID, keycloakSubject, exceptAddress, "")
}

// closeChangesTo ends the links of an account for the new address email, once one of them was used. An address noted since then stays.
func (s *Store) closeChangesTo(ctx context.Context, userID int64, email string) error {
	return s.closeChanges(ctx, userID, "", onlyAddress, email)
}

// closeChanges is closeChangesInTx in a transaction of its own, for the account closeChangesOf describes.
func (s *Store) closeChanges(ctx context.Context, userID int64, keycloakSubject string, choice linkChoice, email string) error {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockAccountOfLinks(ctx, tx, &userID, keycloakSubject); err != nil {
			return err
		}
		return closeChangesInTx(ctx, tx, userID, choice, email)
	})
	if errors.Is(err, errAccountNotFound) {
		return nil
	}
	return err
}

// lockAccountOfLinks locks an account before its links, like when it is deleted. With *userID 0 it is looked up by keycloakSubject and
// its ID put there. errAccountNotFound without one.
func lockAccountOfLinks(ctx context.Context, tx pgx.Tx, userID *int64, keycloakSubject string) error {
	err := tx.QueryRow(ctx, `SELECT id FROM users WHERE id = $1 OR ($1 = 0 AND $2 <> '' AND keycloak_subject = $2) FOR KEY SHARE`,
		*userID, keycloakSubject).Scan(userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return errAccountNotFound
	}
	return err
}

// linkChoice says which links closeChangesInTx ends: a condition on their address, $2.
type linkChoice string

const (
	exceptAddress linkChoice = `email <> $2` // with "" every link
	onlyAddress   linkChoice = `email = $2`
)

// closeChangesInTx ends the links of an account, locked by the caller, that could still put a new address in place, as far as choice
// takes them. A link somebody is clicking right now is used already; it expires as well, so that release cannot open it
// again. In ascending order: an account can have several, and two changes at the same moment must not wait for each other.
func closeChangesInTx(ctx context.Context, tx pgx.Tx, userID int64, choice linkChoice, email string) error {
	rows, err := tx.Query(ctx, `
		SELECT token_hash FROM email_confirmation_tokens
		WHERE user_id = $1 AND purpose = 'change' AND expires_at > now() AND `+string(choice)+`
		ORDER BY token_hash FOR UPDATE`, userID, email)
	if err != nil {
		return err
	}
	tokenHashes, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(tokenHashes) == 0 {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE email_confirmation_tokens SET used_at = COALESCE(used_at, now()), expires_at = now()
		WHERE token_hash = ANY($1)`, tokenHashes)
	return err
}

// release takes the claim of a new address back (confirm), so the link works again until it expires. Only when the address certainly
// was not saved here. What was closed meanwhile stays closed, because it has expired.
func (s *Store) release(ctx context.Context, tokenHash string) error {
	_, err := s.db.Exec(ctx, `UPDATE email_confirmation_tokens SET used_at = NULL WHERE token_hash = $1`, tokenHash)
	return err
}
