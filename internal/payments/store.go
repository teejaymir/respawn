// Database access for payments: the tables event_payments (the PayPal payment) and
// event_payment_shares (one share per paid participant) and the SQL on events and
// event_attendees that the payment needs (locks, seat count, status "paid"). The package has
// its own SQL on these tables instead of importing internal/events, which imports payments.
//
// Every change of a share runs under the lock of its payment (lockPayment), so the shares need
// no lock of their own. A payment has one share per person it pays for.

package payments

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/database"
)

// paymentColumns are the columns that pgx reads into Payment by name (db tags). Nullable
// columns become their zero value, the UUID its text.
const paymentColumns = `id, event_id, COALESCE(payer_user_id, 0) AS payer_user_id, amount_cents, currency, is_sandbox,
	request_key::text AS request_key, COALESCE(paypal_order_id, '') AS paypal_order_id,
	COALESCE(paypal_capture_id, '') AS paypal_capture_id, status, not_captured_reason, created_at,
	last_checked_at, completed_at, is_capture_unknown, has_unexpected_amount`

// shareColumns are the columns that pgx reads into Share by name (db tags).
const shareColumns = `id, payment_id, event_id, COALESCE(user_id, 0) AS user_id, amount_cents, status,
	not_captured_reason, refund_request_key::text AS refund_request_key,
	COALESCE(paypal_refund_id, '') AS paypal_refund_id, COALESCE(refunded_cents, 0) AS refunded_cents, refunded_at,
	COALESCE(refunded_by_user_id, 0) AS refunded_by_user_id, created_at`

// Store encapsulates the SQL of the payments.
type Store struct {
	db *pgxpool.Pool
}

// NewStore creates a store on the shared connection pool.
func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// collectPayment reads exactly one payment from rows; ErrNotFound without a row.
func collectPayment(rows pgx.Rows, err error) (Payment, error) {
	if err != nil {
		return Payment{}, err
	}
	payment, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Payment])
	if errors.Is(err, pgx.ErrNoRows) {
		return Payment{}, ErrNotFound
	}
	return payment, err
}

// collectShare reads exactly one share from rows; ErrNotFound without a row.
func collectShare(rows pgx.Rows, err error) (Share, error) {
	if err != nil {
		return Share{}, err
	}
	share, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Share])
	if errors.Is(err, pgx.ErrNoRows) {
		return Share{}, ErrNotFound
	}
	return share, err
}

// ---------- Event and registration ----------

// eventFacts is what a payment needs to know about the event.
type eventFacts struct {
	ID              int64
	Name            string
	EntryFeeCents   int
	StartsAt        time.Time
	EndsAt          time.Time
	MaxParticipants int
	PaidCount       int // registrations with status "paid" – only they take a seat
}

// hasEnded reports whether the event is over at now.
func (facts eventFacts) hasEnded(now time.Time) bool {
	return !now.Before(facts.EndsAt)
}

// hasRoomFor reports whether peopleCount more registrations can be set to "paid" without
// passing the participant limit.
func (facts eventFacts) hasRoomFor(peopleCount int) bool {
	return facts.PaidCount+peopleCount <= facts.MaxParticipants
}

// loadEventFacts reads the event and its paid count; ErrEventNotFound if it does not exist.
// With shouldLock the event row is locked FOR NO KEY UPDATE until the end of the transaction:
// that serialises the completions of payments of the same event (the seat check below stays
// true until the commit), but does not block new registrations – FOR UPDATE would conflict with
// the FOR KEY SHARE lock that the foreign key check takes when someone registers. The paid count
// is read in a second statement on purpose: in READ COMMITTED every statement sees the commits
// that came before it, so after waiting for the lock it sees the payment that held it.
func loadEventFacts(ctx context.Context, q database.Querier, eventID int64, shouldLock bool) (eventFacts, error) {
	query := `SELECT id, name, entry_fee_cents, starts_at, ends_at, max_participants FROM events WHERE id = $1`
	if shouldLock {
		query += ` FOR NO KEY UPDATE`
	}
	var facts eventFacts
	err := q.QueryRow(ctx, query, eventID).Scan(&facts.ID, &facts.Name, &facts.EntryFeeCents, &facts.StartsAt, &facts.EndsAt, &facts.MaxParticipants)
	if errors.Is(err, pgx.ErrNoRows) {
		return eventFacts{}, ErrEventNotFound
	}
	if err != nil {
		return eventFacts{}, err
	}
	err = q.QueryRow(ctx, `SELECT count(*)::int FROM event_attendees WHERE event_id = $1 AND status = 'paid'`,
		eventID).Scan(&facts.PaidCount)
	return facts, err
}

// setAttendeePaid sets a registration from "registered" to "paid" and reports whether it did
// (false: the registration is gone or has another status).
func setAttendeePaid(ctx context.Context, tx pgx.Tx, eventID, userID int64) (bool, error) {
	result, err := tx.Exec(ctx, `
		UPDATE event_attendees SET status = 'paid'
		WHERE event_id = $1 AND user_id = $2 AND status = 'registered'`, eventID, userID)
	if err != nil {
		return false, err
	}
	return result.RowsAffected() == 1, nil
}

// ---------- Reading ----------

// ReturnSummary is what the flash after the return from PayPal needs to know about the shares of
// a payment beside the payment itself.
type ReturnSummary struct {
	PeopleCount int // how many people the payment is for
	// IsOnlyPayer: the payment is for the payer alone – the messages then speak to "you".
	IsOnlyPayer bool
	// BlockedNicknames are the people whose registration stopped the capture (not registered any
	// more, or paid in the meantime), by their nicknames; empty for other outcomes and for
	// deleted accounts. The payer typed them, so naming them tells nothing new.
	BlockedNicknames []string
}

// LoadReturnSummary reads the ReturnSummary of a payment.
func (s *Store) LoadReturnSummary(ctx context.Context, payment Payment) (ReturnSummary, error) {
	summary := ReturnSummary{}
	rows, err := s.db.Query(ctx, `
		SELECT COALESCE(share.user_id, 0), COALESCE(account.nickname, ''), share.not_captured_reason
		FROM event_payment_shares share
		LEFT JOIN users account ON account.id = share.user_id
		WHERE share.payment_id = $1
		ORDER BY lower(account.nickname), share.id`, payment.ID)
	if err != nil {
		return ReturnSummary{}, err
	}
	defer rows.Close()
	var soleUserID int64
	for rows.Next() {
		var userID int64
		var nickname, reason string
		if err := rows.Scan(&userID, &nickname, &reason); err != nil {
			return ReturnSummary{}, err
		}
		summary.PeopleCount++
		soleUserID = userID
		if (reason == ReasonNotRegistered || reason == ReasonAlreadyPaid) && nickname != "" {
			summary.BlockedNicknames = append(summary.BlockedNicknames, nickname)
		}
	}
	summary.IsOnlyPayer = summary.PeopleCount == 1 && soleUserID != 0 && soleUserID == payment.PayerUserID
	return summary, rows.Err()
}

// LoadByOrderID returns the payment of a PayPal order; ErrNotFound if there is none.
func (s *Store) LoadByOrderID(ctx context.Context, orderID string) (Payment, error) {
	return collectPayment(s.db.Query(ctx, `SELECT `+paymentColumns+` FROM event_payments WHERE paypal_order_id = $1`, orderID))
}

// LoadByID returns a payment as it is now, without a lock; ErrNotFound if there is none.
func (s *Store) LoadByID(ctx context.Context, paymentID int64) (Payment, error) {
	return collectPayment(s.db.Query(ctx, `SELECT `+paymentColumns+` FROM event_payments WHERE id = $1`, paymentID))
}

// LoadByEventAndID returns a payment of an event as it is now, without a lock; ErrNotFound if there is none or it belongs
// to another event.
func (s *Store) LoadByEventAndID(ctx context.Context, eventID, paymentID int64) (Payment, error) {
	return collectPayment(s.db.Query(ctx, `SELECT `+paymentColumns+` FROM event_payments WHERE id = $1 AND event_id = $2`, paymentID, eventID))
}

// OpenPaymentQuery picks the open payments for one round of the ticker.
type OpenPaymentQuery struct {
	Limit int // at most this many payments
	// CheckedBefore: payments the ticker looked at since then are left out (or never checked).
	CheckedBefore time.Time
	// RarelyCheckedBefore replaces CheckedBefore for payments that are created before
	// OldCreatedBefore, belong to the other PayPal mode than IsSandbox or whose capture PayPal does not
	// know – they are looked at less often.
	RarelyCheckedBefore time.Time
	OldCreatedBefore    time.Time
	IsSandbox           bool // the mode of the client that asks PayPal in this round
}

// ListOpen returns the payments in status "created" or "pending" that are due for the ticker
// (see OpenPaymentQuery), the longest unchecked first.
func (s *Store) ListOpen(ctx context.Context, query OpenPaymentQuery) ([]Payment, error) {
	rows, err := s.db.Query(ctx, `
		SELECT `+paymentColumns+` FROM event_payments
		WHERE status IN ('created', 'pending')
		  AND (last_checked_at IS NULL OR last_checked_at < CASE
		           WHEN created_at < $4::timestamptz OR is_sandbox <> $5::boolean OR is_capture_unknown
		           THEN $3::timestamptz ELSE $2::timestamptz END)
		ORDER BY last_checked_at NULLS FIRST, id
		LIMIT $1`, query.Limit, query.CheckedBefore, query.RarelyCheckedBefore, query.OldCreatedBefore, query.IsSandbox)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Payment])
}

// LateCaptureQuery picks the payments that were not captured for one round of the ticker.
type LateCaptureQuery struct {
	Limit         int           // at most this many payments
	CheckedBefore time.Time     // payments the ticker looked at since then are left out
	WatchPeriod   time.Duration // the watch ends with the first look this long after the refusal
	IsSandbox     bool          // the mode of the client that asks PayPal; an order only exists in its own
}

// ListNotCapturedToWatch returns the payments in status "not_captured" whose order PayPal may still capture
// (see LateCaptureQuery), the longest unchecked first.
//
// The end of the watch rests on two columns: setNotCaptured sets updated_at and last_checked_at to the same
// moment, and after that MarkChecked only moves last_checked_at. So updated_at stays the time of the refusal, and
// the watch ends with a look and not by the clock: a payment refused before a long downtime still gets one.
func (s *Store) ListNotCapturedToWatch(ctx context.Context, query LateCaptureQuery) ([]Payment, error) {
	rows, err := s.db.Query(ctx, `
		SELECT `+paymentColumns+` FROM event_payments
		WHERE status = 'not_captured' AND paypal_order_id IS NOT NULL AND is_sandbox = $4
		  AND last_checked_at < $2 AND last_checked_at < updated_at + $3::interval
		ORDER BY last_checked_at, id
		LIMIT $1`, query.Limit, query.CheckedBefore, query.WatchPeriod, query.IsSandbox)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Payment])
}
