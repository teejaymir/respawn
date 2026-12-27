// Database access: tokens (email_confirmation_tokens), the count of sent mails
// (email_confirmation_sends) and the confirmation itself (users.email_confirmed_at). The
// tables are created by migration 0018_mail.sql, the columns of users by 0001_accounts.sql.

package emailconfirm

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/auth"
	"respawn/internal/database"
)

// errAccountNotFound: the account vanished between loading and sending (deleted meanwhile).
var errAccountNotFound = fmt.Errorf("emailconfirm: account: %w", database.ErrNotFound)

// Store reads and writes confirmation tokens.
type Store struct {
	db *pgxpool.Pool
}

// NewStore creates the store.
func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// reservation is a confirmation mail that may go out: the address it goes to (read in the
// same transaction as the limits) and the rows to remove again if sending fails.
type reservation struct {
	email     string
	sendID    int64
	tokenHash string
}

// reserveSend checks the limits and, if they allow it, records the mail and stores the token
// for the current address of the account – all in one transaction. The row of the account is
// locked (FOR UPDATE) and an advisory lock is taken on the address, so two requests at the
// same time cannot both slip under a limit. Errors: ErrAlreadyConfirmed, ErrTooSoon,
// ErrDailyLimit, errAccountNotFound.
func (s *Store) reserveSend(ctx context.Context, userID int64, tokenHash, purpose string) (reservation, error) {
	booked := reservation{tokenHash: tokenHash}
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock the account and read its address; a confirmed address needs no mail
		var isConfirmed bool
		err := tx.QueryRow(ctx, `SELECT email, email_confirmed_at IS NOT NULL FROM users WHERE id = $1 FOR UPDATE`, userID).
			Scan(&booked.email, &isConfirmed)
		if errors.Is(err, pgx.ErrNoRows) {
			return errAccountNotFound
		}
		if err != nil {
			return err
		}
		if isConfirmed {
			return ErrAlreadyConfirmed
		}
		// hashtext gives a 32-bit key; a collision of two addresses only makes them wait for each other
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('email_confirmation:' || lower($1)))`, booked.email); err != nil {
			return err
		}

		// 2. Limits over the last 24 hours (older rows are deleted by deleteOldRows)
		var (
			history              sendHistory
			secondsSinceLastSend *float64
		)
		err = tx.QueryRow(ctx, `
			SELECT count(*) FILTER (WHERE user_id = $1),
			       count(*) FILTER (WHERE lower(email) = lower($2)),
			       EXTRACT(EPOCH FROM now() - max(sent_at) FILTER (WHERE user_id = $1))::float8
			FROM email_confirmation_sends
			WHERE sent_at > now() - interval '1 day' AND (user_id = $1 OR lower(email) = lower($2))`,
			userID, booked.email).Scan(&history.accountSendCount, &history.addressSendCount, &secondsSinceLastSend)
		if err != nil {
			return err
		}
		history.sinceLastAccountSend = -1
		if secondsSinceLastSend != nil {
			history.sinceLastAccountSend = time.Duration(*secondsSinceLastSend * float64(time.Second))
		}
		if err := checkSendLimits(history); err != nil {
			return err
		}

		// 3. Record the mail and store the token
		if err := tx.QueryRow(ctx, `INSERT INTO email_confirmation_sends (user_id, email) VALUES ($1, $2) RETURNING id`,
			userID, booked.email).Scan(&booked.sendID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO email_confirmation_tokens (token_hash, user_id, email, purpose, expires_at)
			VALUES ($1, $2, $3, $4, now() + make_interval(secs => $5))`,
			tokenHash, userID, booked.email, purpose, tokenLifetime.Seconds())
		return err
	})
	return booked, err
}

// cancelSend removes a reservation whose mail could not be delivered: the mail does not count
// against the limits and its token can never be used. The token goes first, as in the cascade when
// the account is deleted, so that the two cannot wait for each other.
func (s *Store) cancelSend(ctx context.Context, booked reservation) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM email_confirmation_tokens WHERE token_hash = $1`, booked.tokenHash); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM email_confirmation_sends WHERE id = $1`, booked.sendID)
		return err
	})
}

// Link describes the link of a token: whose it is and where it was sent to.
type Link struct {
	UserID  int64
	Email   string // the address the mail went to
	Purpose string
	// IsLoginUpdatePending: the address is confirmed, but the linked Keycloak account could not
	// be enabled right away (see Service.SetConfirmedListener) – the page says the login may
	// take a few minutes.
	IsLoginUpdatePending bool
}

// tokenState is a token row together with the current address of its account.
type tokenState struct {
	link         Link
	isUsed       bool
	isExpired    bool
	currentEmail string
}

// validate returns the error that makes the token useless, or nil.
func (state tokenState) validate() error {
	switch {
	case state.isUsed:
		return ErrTokenUsed
	case state.isExpired:
		return ErrTokenExpired
	case !auth.IsSameEmail(state.link.Email, state.currentEmail):
		return ErrAddressChanged
	}
	return nil
}

// tokenStateQuery reads a token with the current address of its account; confirm appends a
// fixed locking clause.
const tokenStateQuery = `
	SELECT t.user_id, t.email, t.purpose, t.used_at IS NOT NULL, t.expires_at <= now(), u.email
	FROM email_confirmation_tokens t
	JOIN users u ON u.id = t.user_id
	WHERE t.token_hash = $1`

// scanTokenState reads the row of tokenStateQuery; ErrTokenUnknown without a row.
func scanTokenState(row pgx.Row) (tokenState, error) {
	var state tokenState
	err := row.Scan(&state.link.UserID, &state.link.Email, &state.link.Purpose, &state.isUsed, &state.isExpired, &state.currentEmail)
	if errors.Is(err, pgx.ErrNoRows) {
		return tokenState{}, ErrTokenUnknown
	}
	return state, err
}

// lookUp returns the link of a valid token without changing anything (the page behind the
// link). Errors: ErrTokenUnknown, ErrTokenUsed, ErrTokenExpired, ErrAddressChanged.
func (s *Store) lookUp(ctx context.Context, tokenHash string) (Link, error) {
	state, err := scanTokenState(s.db.QueryRow(ctx, tokenStateQuery, tokenHash))
	if err != nil {
		return Link{}, err
	}
	if err := state.validate(); err != nil {
		return Link{}, err
	}
	return state.link, nil
}

// confirm uses the token: the address of the account counts as confirmed, a locked login is
// unlocked, and every open token of the account (this one included) becomes used, so no
// older link works afterwards. Account and token are locked in one transaction, so a token
// clicked twice at the same moment confirms only once. The account comes first, as everywhere
// (markConfirmed, reserveSend, the deletion of an account); the query only finds it through the
// token and does not lock the token. Errors as lookUp.
func (s *Store) confirm(ctx context.Context, tokenHash string) (Link, error) {
	var link Link
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock the account
		var userID int64
		err := tx.QueryRow(ctx, `
			SELECT id FROM users
			WHERE id = (SELECT user_id FROM email_confirmation_tokens WHERE token_hash = $1)
			FOR UPDATE`, tokenHash).Scan(&userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTokenUnknown
		}
		if err != nil {
			return err
		}

		// 2. Lock the token and check it – a statement of its own, so it sees what the transaction
		//    that held the account has changed
		state, err := scanTokenState(tx.QueryRow(ctx, tokenStateQuery+` FOR UPDATE OF t`, tokenHash))
		if err != nil {
			return err
		}
		if err := state.validate(); err != nil {
			return err
		}

		// 3. Confirm, and use up every open link
		link = state.link
		if _, err := tx.Exec(ctx, `
			UPDATE users SET email_confirmed_at = COALESCE(email_confirmed_at, now()),
			                 requires_email_confirmation = false
			WHERE id = $1`, link.UserID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE email_confirmation_tokens SET used_at = now() WHERE user_id = $1 AND used_at IS NULL`, link.UserID)
		return err
	})
	return link, err
}

// markConfirmed confirms an account whose address is still email and makes its open links useless.
// Errors: errAccountNotFound, ErrAddressChanged.
func (s *Store) markConfirmed(ctx context.Context, userID int64, email string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock the account and compare: only this address has been proven or seen. Not in SQL, where an address that only looks
		// alike would count as well
		var currentEmail string
		err := tx.QueryRow(ctx, `SELECT email FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&currentEmail)
		if errors.Is(err, pgx.ErrNoRows) {
			return errAccountNotFound
		}
		if err != nil {
			return err
		}
		if !auth.IsSameEmail(currentEmail, email) {
			return ErrAddressChanged
		}

		// 2. Confirm, and use up every open link
		if _, err := tx.Exec(ctx, `
			UPDATE users SET email_confirmed_at = COALESCE(email_confirmed_at, now()),
			                 requires_email_confirmation = false
			WHERE id = $1`, userID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE email_confirmation_tokens SET used_at = now() WHERE user_id = $1 AND used_at IS NULL`, userID)
		return err
	})
}

// ---------- Cleanup ----------

// deleteOldRows deletes what no confirmation needs any more, for all accounts: sends older than
// a day (the limits only count the last 24 hours) and tokens expired for more than a day – until
// then the page behind an old link still says "abgelaufen" instead of "ungültig". Used tokens
// stay until then as well. The ticker of the notifications calls it once a minute (internal/app);
// the indexes on sent_at and expires_at (migration 0018_mail.sql) keep that from scanning both
// tables each time.
func (s *Store) deleteOldRows(ctx context.Context) error {
	if _, err := s.db.Exec(ctx, `DELETE FROM email_confirmation_sends WHERE sent_at < now() - interval '1 day'`); err != nil {
		return err
	}
	_, err := s.db.Exec(ctx, `DELETE FROM email_confirmation_tokens WHERE expires_at < now() - interval '1 day'`)
	return err
}
