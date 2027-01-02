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
// same transaction as the limits), when its link expires and the rows to remove again if sending fails.
type reservation struct {
	email     string
	expiresAt time.Time
	sendID    int64
	tokenHash string
}

// reserveSend books a confirmation mail for the current address of the account (bookSendInTx). The row of the account is
// locked (FOR UPDATE), so two requests at the same time cannot both slip under a limit. Errors: ErrAlreadyConfirmed, ErrTooSoon,
// ErrDailyLimit, errAccountNotFound.
func (s *Store) reserveSend(ctx context.Context, userID int64, tokenHash, purpose string) (reservation, error) {
	var booked reservation
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock the account and read its address; a confirmed address needs no mail
		var (
			email       string
			isConfirmed bool
		)
		err := tx.QueryRow(ctx, `SELECT email, email_confirmed_at IS NOT NULL FROM users WHERE id = $1 FOR UPDATE`, userID).
			Scan(&email, &isConfirmed)
		if errors.Is(err, pgx.ErrNoRows) {
			return errAccountNotFound
		}
		if err != nil {
			return err
		}
		if isConfirmed {
			return ErrAlreadyConfirmed
		}

		// 2. Check the limits and store the token
		booked, err = bookSendInTx(ctx, tx, tokenHash, Link{UserID: userID, Email: email, Purpose: purpose})
		return err
	})
	return booked, err
}

// bookSendInTx checks the limits for a mail with link and, if they allow it, records the mail and stores the token. The
// caller has locked the account (FOR UPDATE). An advisory lock on the address keeps two accounts from slipping under its limit
// together. Errors: ErrTooSoon, ErrDailyLimit.
func bookSendInTx(ctx context.Context, tx pgx.Tx, tokenHash string, link Link) (reservation, error) {
	// hashtext gives a 32-bit key; a collision of two addresses only makes them wait for each other
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('email_confirmation:' || lower($1)))`, link.Email); err != nil {
		return reservation{}, err
	}

	// 1. Limits over the last 24 hours (older rows are deleted by deleteOldRows). The pause only counts mails of the account to this
	// address: whoever has just registered, or noted a mistyped address, need not wait to use another one
	var (
		history              sendHistory
		secondsSinceLastSend *float64
	)
	err := tx.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE user_id = $1),
		       count(*) FILTER (WHERE lower(email) = lower($2)),
		       EXTRACT(EPOCH FROM now() - max(sent_at) FILTER (WHERE user_id = $1 AND lower(email) = lower($2)))::float8
		FROM email_confirmation_sends
		WHERE sent_at > now() - interval '1 day' AND (user_id = $1 OR lower(email) = lower($2))`,
		link.UserID, link.Email).Scan(&history.accountSendCount, &history.addressSendCount, &secondsSinceLastSend)
	if err != nil {
		return reservation{}, err
	}
	history.sinceLastSend = -1
	if secondsSinceLastSend != nil {
		history.sinceLastSend = time.Duration(*secondsSinceLastSend * float64(time.Second))
	}
	if err := checkSendLimits(history); err != nil {
		return reservation{}, err
	}

	// 2. Record the mail and store the token
	booked := reservation{email: link.Email, tokenHash: tokenHash}
	if err := tx.QueryRow(ctx, `INSERT INTO email_confirmation_sends (user_id, email) VALUES ($1, $2) RETURNING id`,
		link.UserID, link.Email).Scan(&booked.sendID); err != nil {
		return reservation{}, err
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO email_confirmation_tokens (token_hash, user_id, email, purpose, old_email, expires_at)
		VALUES ($1, $2, $3, $4, NULLIF($5, ''), now() + make_interval(secs => $6)) RETURNING expires_at`,
		tokenHash, link.UserID, link.Email, link.Purpose, link.oldEmail, tokenLifetime.Seconds()).Scan(&booked.expiresAt)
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
	// oldEmail is the address Email is going to replace; "" for the links of the other purposes.
	oldEmail string
	// isReplacementPending: Email still had to replace oldEmail when the link was read. confirm has only claimed it then, the rest
	// is Service.replaceAddress.
	isReplacementPending bool
}

// IsAddressChange reports whether Email is a new address for the account rather than the one it has.
func (link Link) IsAddressChange() bool { return link.Purpose == PurposeChange }

// tokenState is a token row together with the current address of its account.
type tokenState struct {
	link            Link
	isUsed          bool
	isExpired       bool
	currentEmail    string
	isAccountLocked bool
}

// validate returns the error that makes the token useless, or nil.
func (state tokenState) validate() error {
	switch {
	case state.isUsed:
		return ErrTokenUsed
	case state.isExpired:
		return ErrTokenExpired
	case !auth.IsSameEmail(state.link.Email, state.currentEmail) && !state.isReplacementPending():
		return ErrAddressChanged
	case state.link.IsAddressChange() && state.isAccountLocked:
		return errAccountLocked
	}
	return nil
}

// isReplacementPending reports whether the address of the link still has to replace the one the account has. If the account has it
// already, it only needs to be confirmed: after an outage in the middle of a click Keycloak may have had it, and a
// login has brought it here unconfirmed (credentials.adoptKeycloakAddress).
func (state tokenState) isReplacementPending() bool {
	return state.link.IsAddressChange() && state.link.oldEmail == state.currentEmail
}

// tokenStateQuery reads a token with the current address of its account; confirm appends a
// fixed locking clause.
const tokenStateQuery = `
	SELECT t.user_id, t.email, t.purpose, COALESCE(t.old_email, ''), t.used_at IS NOT NULL, t.expires_at <= now(), u.email, NOT u.is_active
	FROM email_confirmation_tokens t
	JOIN users u ON u.id = t.user_id
	WHERE t.token_hash = $1`

// scanTokenState reads the row of tokenStateQuery; ErrTokenUnknown without a row.
func scanTokenState(row pgx.Row) (tokenState, error) {
	var state tokenState
	err := row.Scan(&state.link.UserID, &state.link.Email, &state.link.Purpose, &state.link.oldEmail, &state.isUsed, &state.isExpired,
		&state.currentEmail, &state.isAccountLocked)
	if errors.Is(err, pgx.ErrNoRows) {
		return tokenState{}, ErrTokenUnknown
	}
	state.link.isReplacementPending = state.isReplacementPending()
	return state, err
}

// lookUp returns the link of a token without changing anything (the page behind the
// link). Errors: ErrTokenUnknown, ErrTokenUsed, ErrTokenExpired, ErrAddressChanged, errAccountLocked; after the last four the link is
// still returned, so that the message can fit its purpose.
func (s *Store) lookUp(ctx context.Context, tokenHash string) (Link, error) {
	state, err := scanTokenState(s.db.QueryRow(ctx, tokenStateQuery, tokenHash))
	if err != nil {
		return Link{}, err
	}
	return state.link, state.validate()
}

// confirm uses the token: the address of the account counts as confirmed, a locked login is
// unlocked, and every open token for that address (this one included) becomes used, so no
// older link works afterwards. A noted address that still has to replace the old one is only claimed here
// (Link.isReplacementPending), because Keycloak comes first and nothing outside may be asked in a transaction.
//
// Account and token are locked in one transaction, so a token
// clicked twice at the same moment confirms only once. The account comes first, as everywhere
// (markConfirmed, reserveSend, the deletion of an account); the query only finds it through the
// token and does not lock the token. Link and errors as lookUp.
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
		link = state.link
		if err := state.validate(); err != nil {
			return err
		}

		// 3. Use it up. A new address only follows after that, otherwise confirm the one the account has
		if _, err := tx.Exec(ctx, `UPDATE email_confirmation_tokens SET used_at = now() WHERE token_hash = $1`, tokenHash); err != nil {
			return err
		}
		if link.isReplacementPending {
			return nil
		}
		return confirmCurrentEmailInTx(ctx, tx, userID)
	})
	return link, err
}

// confirmCurrentEmailInTx marks the address of an account, locked by the caller, as confirmed and uses up its open links. Those for
// a new address stay open: they say nothing about the one the account has.
func confirmCurrentEmailInTx(ctx context.Context, tx pgx.Tx, userID int64) error {
	if _, err := tx.Exec(ctx, `
		UPDATE users SET email_confirmed_at = COALESCE(email_confirmed_at, now()),
		                 requires_email_confirmation = false
		WHERE id = $1`, userID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
		UPDATE email_confirmation_tokens SET used_at = now()
		WHERE user_id = $1 AND used_at IS NULL AND purpose <> 'change'`, userID)
	return err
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

		// 2. Confirm, and use up every open link for it
		return confirmCurrentEmailInTx(ctx, tx, userID)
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
