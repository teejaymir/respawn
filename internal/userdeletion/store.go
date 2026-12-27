// Database access of the clean-up. Deleting the account itself is up to auth.Store.

package userdeletion

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// unconfirmedAccountLifetimeDays is how long an account may wait for the confirmation of its e-mail
// address before the ticker deletes it.
const unconfirmedAccountLifetimeDays = 7

// Store encapsulates the SQL queries of the package.
type Store struct {
	db *pgxpool.Pool
}

// newStore creates a store on the shared connection pool.
func newStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// ---------- Accounts that never confirmed their address ----------

// expiredUnconfirmedCondition is true for an account (alias u) that has been waiting for the
// confirmation of its e-mail address for more than $1 days and may be deleted. Selecting the accounts
// and the check right before the deletion share it.
//
// The condition does not look at the current "confirmation required" setting: the mark
// (requires_email_confirmation) exists only on accounts registered under the obligation, and
// switching the obligation off later must not leave them hanging. Accounts that matter for
// someone else are kept: the first administrator, accounts registered for an event by the
// organisers and accounts holding any role besides the default ones (team roles included).
const expiredUnconfirmedCondition = `
	u.requires_email_confirmation
	AND u.email_confirmed_at IS NULL
	AND u.created_at < now() - make_interval(days => $1)
	AND NOT u.is_first_admin
	AND NOT EXISTS (SELECT 1 FROM event_attendees ea WHERE ea.user_id = u.id)
	AND NOT EXISTS (
	    SELECT 1 FROM user_roles ur JOIN roles r ON r.id = ur.role_id
	    WHERE ur.user_id = u.id AND (r.is_team OR NOT r.is_default))`

// listExpiredUnconfirmedAccountIDs returns up to limit accounts to which expiredUnconfirmedCondition
// applies, the oldest first.
func (s *Store) listExpiredUnconfirmedAccountIDs(ctx context.Context, limit int) ([]int64, error) {
	rows, err := s.db.Query(ctx, `
		SELECT u.id FROM users u WHERE `+expiredUnconfirmedCondition+`
		ORDER BY u.created_at, u.id
		LIMIT $2`, unconfirmedAccountLifetimeDays, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// lockExpiredUnconfirmedInTx comes after locksBeforeAccount when the clean-up deletes an account: it holds the
// account and checks again that expiredUnconfirmedCondition applies, otherwise errNoLongerExpired.
// Somebody may have confirmed the address or joined an event since the account was selected. Like all
// locks of a deletion it runs twice (auth.Store.DeleteUser), and either check may keep the account.
//
// The check is a statement of its own: one that waited for the lock would still see the registrations
// and roles from before the wait. Whoever adds one afterwards waits for the account (foreign key).
func lockExpiredUnconfirmedInTx(ctx context.Context, tx pgx.Tx, userID int64) error {
	if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, userID); err != nil {
		return err
	}
	var isStillExpired bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users u WHERE u.id = $2 AND `+expiredUnconfirmedCondition+`)`,
		unconfirmedAccountLifetimeDays, userID).Scan(&isStillExpired); err != nil {
		return err
	}
	if !isStillExpired {
		return errNoLongerExpired
	}
	return nil
}
