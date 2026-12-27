// Database access: reset tokens (password_reset_tokens) and the count of sent reset mails
// (password_reset_sends). The tables are created by migration 0020_password_reset.sql.

package passwordreset

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/auth"
)

// Store reads and writes reset tokens.
type Store struct {
	db *pgxpool.Pool
}

// NewStore creates the store.
func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// ---------- Sending ----------

// resetTarget is whose password a reset mail is for: a Respawn account (userID) or a Keycloak
// user without Respawn account (keycloakSubject and the address Keycloak has for it).
type resetTarget struct {
	userID          int64  // 0 = Keycloak user without Respawn account
	keycloakSubject string // only without userID
	email           string // only without userID; for an account the store reads the address
}

// reservation is a reset mail that may go out: the address it goes to (for an account read in
// the same transaction as the limits) and the rows to remove again if sending fails.
type reservation struct {
	email     string
	sendID    int64
	tokenHash string
}

// reserveSend checks the limits and, if they allow it, records the mail and stores the token –
// all in one transaction. For an account its row is locked (FOR UPDATE) and the address, the
// lock and the first administrator are read there, so a change in between is noticed. An
// advisory lock on the address keeps two requests at the same time from both slipping under a
// limit. Errors: errTooSoon, errDailyLimit, ErrAccountNotEligible (account gone, locked or the
// first administrator).
func (s *Store) reserveSend(ctx context.Context, target resetTarget, tokenHash string) (reservation, error) {
	booked := reservation{email: target.email, tokenHash: tokenHash}
	var (
		userID          *int64  // NULL for a Keycloak user
		keycloakSubject *string // NULL for an account
	)
	if target.userID != 0 {
		userID = &target.userID
	} else {
		keycloakSubject = &target.keycloakSubject
	}
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. For an account: lock it, read its address and check it may reset
		if userID != nil {
			var isActive, isFirstAdmin bool
			err := tx.QueryRow(ctx, `SELECT email, is_active, is_first_admin FROM users WHERE id = $1 FOR UPDATE`, *userID).
				Scan(&booked.email, &isActive, &isFirstAdmin)
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrAccountNotEligible
			}
			if err != nil {
				return err
			}
			if !isActive || isFirstAdmin {
				return ErrAccountNotEligible
			}
		}
		// hashtext gives a 32-bit key; a collision of two addresses only makes them wait for each other
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('password_reset:' || lower($1)))`, booked.email); err != nil {
			return err
		}

		// 2. Limits over the last 24 hours (older rows are deleted by deleteOldRows)
		var (
			history              sendHistory
			secondsSinceLastSend *float64
		)
		err := tx.QueryRow(ctx, `
			SELECT count(*), EXTRACT(EPOCH FROM now() - max(sent_at))::float8
			FROM password_reset_sends
			WHERE sent_at > now() - interval '1 day' AND lower(email) = lower($1)`,
			booked.email).Scan(&history.addressSendCount, &secondsSinceLastSend)
		if err != nil {
			return err
		}
		history.sinceLastAddressSend = -1
		if secondsSinceLastSend != nil {
			history.sinceLastAddressSend = time.Duration(*secondsSinceLastSend * float64(time.Second))
		}
		if err := checkSendLimits(history); err != nil {
			return err
		}

		// 3. Record the mail and store the token
		if err := tx.QueryRow(ctx, `INSERT INTO password_reset_sends (user_id, email) VALUES ($1, $2) RETURNING id`,
			userID, booked.email).Scan(&booked.sendID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO password_reset_tokens (token_hash, user_id, keycloak_subject, email, expires_at)
			VALUES ($1, $2, $3, $4, now() + make_interval(secs => $5))`,
			tokenHash, userID, keycloakSubject, booked.email, tokenLifetime.Seconds())
		return err
	})
	return booked, err
}

// cancelSend removes a reservation whose mail could not be delivered: the mail does not count
// against the limits and its token can never be used. The token goes first, as in the cascade when
// the account is deleted, so that the two cannot wait for each other.
func (s *Store) cancelSend(ctx context.Context, booked reservation) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM password_reset_tokens WHERE token_hash = $1`, booked.tokenHash); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM password_reset_sends WHERE id = $1`, booked.sendID)
		return err
	})
}

// ---------- Tokens ----------

// Link describes the link of a token: whose password it resets and where it was sent to.
type Link struct {
	// UserID is the account; 0 for a Keycloak user without Respawn account.
	UserID int64
	// KeycloakSubject is the Keycloak user when UserID is 0.
	KeycloakSubject string
	// Email is the address the mail went to.
	Email string
}

// tokenState is a token row together with the current address of its account.
type tokenState struct {
	link      Link
	isUsed    bool
	isExpired bool
	// currentEmail is the address of the account now; nil for a Keycloak user (Keycloak checks
	// the address when the link is redeemed, see credentials.ResetPasswordOfKeycloakUser).
	currentEmail *string
}

// validate returns the error that makes the token useless, or nil.
func (state tokenState) validate() error {
	switch {
	case state.isUsed:
		return ErrTokenUsed
	case state.isExpired:
		return ErrTokenExpired
	case state.currentEmail != nil && !auth.IsSameEmail(state.link.Email, *state.currentEmail):
		return ErrAddressChanged
	}
	return nil
}

// tokenStateQuery reads a token with the current address of its account (LEFT JOIN: Keycloak
// users have none); claim appends a fixed locking clause.
const tokenStateQuery = `
	SELECT COALESCE(t.user_id, 0), COALESCE(t.keycloak_subject, ''), t.email,
	       t.used_at IS NOT NULL, t.expires_at <= now(), u.email
	FROM password_reset_tokens t
	LEFT JOIN users u ON u.id = t.user_id
	WHERE t.token_hash = $1`

// scanTokenState reads the row of tokenStateQuery; ErrTokenUnknown without a row.
func scanTokenState(row pgx.Row) (tokenState, error) {
	var state tokenState
	err := row.Scan(&state.link.UserID, &state.link.KeycloakSubject, &state.link.Email,
		&state.isUsed, &state.isExpired, &state.currentEmail)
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

// claim marks a valid token as used before the password is set, so a link submitted twice at
// the same moment resets only once (the token row is locked with FOR UPDATE; the account row
// cannot be locked through the outer join and does not need to be). If setting the password is
// refused, release gives the token back. Errors as lookUp.
func (s *Store) claim(ctx context.Context, tokenHash string) (Link, error) {
	var link Link
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		state, err := scanTokenState(tx.QueryRow(ctx, tokenStateQuery+` FOR UPDATE OF t`, tokenHash))
		if err != nil {
			return err
		}
		if err := state.validate(); err != nil {
			return err
		}
		link = state.link
		_, err = tx.Exec(ctx, `UPDATE password_reset_tokens SET used_at = now() WHERE token_hash = $1`, tokenHash)
		return err
	})
	return link, err
}

// release takes a claim back, so the link works again until it expires. Only when certainly nothing was set:
// the password policy refused the new password, or it was never hashed because no place got free
// (credentials.ErrBusy).
func (s *Store) release(ctx context.Context, tokenHash string) error {
	_, err := s.db.Exec(ctx, `UPDATE password_reset_tokens SET used_at = NULL WHERE token_hash = $1`, tokenHash)
	return err
}

// invalidateLinks ends every link that could still set a password for the account: its own ones and those
// from before it existed, which only name the Keycloak user or the address (keycloakSubject, email; "" = none).
// A link somebody is redeeming right now is claimed already; it expires, so that release cannot open it again.
//
// The account is locked before its links, like when it is deleted, and the links in ascending order: one
// account can have several, and two changes at the same moment could otherwise wait for each other. No test
// covers the order: without it both read the table in the same sequence, unless a third transaction moves a row
// between their snapshots, which a test cannot time.
func (s *Store) invalidateLinks(ctx context.Context, userID int64, keycloakSubject, email string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR KEY SHARE`, userID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			SELECT token_hash FROM password_reset_tokens
			WHERE expires_at > now()
			  AND (user_id = $1 OR ($2 <> '' AND keycloak_subject = $2) OR ($3 <> '' AND lower(email) = lower($3)))
			ORDER BY token_hash FOR UPDATE`, userID, keycloakSubject, email)
		if err != nil {
			return err
		}
		tokenHashes, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE password_reset_tokens SET used_at = COALESCE(used_at, now()), expires_at = now()
			WHERE token_hash = ANY($1)`, tokenHashes)
		return err
	})
}

// ---------- Cleanup ----------

// deleteOldRows deletes what no reset needs any more: sends older than a day (the limits only
// count the last 24 hours) and tokens expired for more than a day – until then the page behind
// an old link still says "abgelaufen" instead of "ungültig". Used tokens stay until then as
// well. The ticker of the notifications calls it once a minute (internal/app); the indexes on
// sent_at and expires_at (migration 0020_password_reset.sql) keep that from scanning both
// tables each time.
func (s *Store) deleteOldRows(ctx context.Context) error {
	if _, err := s.db.Exec(ctx, `DELETE FROM password_reset_sends WHERE sent_at < now() - interval '1 day'`); err != nil {
		return err
	}
	_, err := s.db.Exec(ctx, `DELETE FROM password_reset_tokens WHERE expires_at < now() - interval '1 day'`)
	return err
}
