// The payments of an event for the orga: held shares for the participant list, the summary and the
// list "PayPal-Zahlungen".

package payments

import (
	"context"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
)

// ---------- Participant list and notifications ----------

// HeldShare is a pending or completed share together with who paid it, for the participant list
// of the orga: the share's UserID is the participant, PayerUserID the account that paid.
type HeldShare struct {
	Share
	// PayerUserID is the account that paid the whole payment; 0 = that account was deleted.
	PayerUserID int64 `db:"payer_user_id"`
	// PayerNickname is the payer's nickname; empty if the account was deleted.
	PayerNickname string `db:"payer_nickname"`
	// HasUnexpectedAmount is the mark of the payment (Payment.HasUnexpectedAmount): the dialog of
	// "Erstatten" then warns that a part may have been refunded at PayPal already.
	HasUnexpectedAmount bool `db:"has_unexpected_amount"`
}

// ListSuccessfulByEvent returns the pending and completed shares of an event by user ID – at
// most one per registration (unique index event_payment_shares_one_successful_idx) – each with
// its payer. The participant list shows a badge and the button "Erstatten" with it.
func (s *Store) ListSuccessfulByEvent(ctx context.Context, eventID int64) (map[int64]HeldShare, error) {
	rows, err := s.db.Query(ctx, `
		SELECT share.id, share.payment_id, share.event_id, COALESCE(share.user_id, 0) AS user_id, share.amount_cents,
		       share.status, share.not_captured_reason, share.refund_request_key::text AS refund_request_key,
		       COALESCE(share.paypal_refund_id, '') AS paypal_refund_id,
		       COALESCE(share.refunded_cents, 0) AS refunded_cents, share.refunded_at,
		       COALESCE(share.refunded_by_user_id, 0) AS refunded_by_user_id, share.created_at,
		       COALESCE(payment.payer_user_id, 0) AS payer_user_id, COALESCE(payer.nickname, '') AS payer_nickname,
		       payment.has_unexpected_amount
		FROM event_payment_shares share
		JOIN event_payments payment ON payment.id = share.payment_id
		LEFT JOIN users payer ON payer.id = payment.payer_user_id
		WHERE share.event_id = $1 AND share.user_id IS NOT NULL AND share.status IN ('pending', 'completed')`, eventID)
	if err != nil {
		return nil, err
	}
	heldShares, err := pgx.CollectRows(rows, pgx.RowToStructByName[HeldShare])
	if err != nil {
		return nil, err
	}
	heldSharesByUserID := make(map[int64]HeldShare, len(heldShares))
	for _, heldShare := range heldShares {
		heldSharesByUserID[heldShare.UserID] = heldShare
	}
	return heldSharesByUserID, nil
}

// HasSuccessfulPayment reports whether a registration has a pending or completed share –
// money that was not refunded (warning when the orga removes or downgrades the person).
func (s *Store) HasSuccessfulPayment(ctx context.Context, eventID, userID int64) (bool, error) {
	var hasShare bool
	err := s.db.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM event_payment_shares
		               WHERE event_id = $1 AND user_id = $2 AND status IN ('pending', 'completed'))`,
		eventID, userID).Scan(&hasShare)
	return hasShare, err
}

// ---------- Admin list ----------

// Summary counts the payments of an event for the card "PayPal-Zahlungen" on its admin page.
// Paid and refunded are counted per share (per person), the rest per payment.
type Summary struct {
	EventID        int64
	CompletedCount int // paid shares
	CompletedCents int
	RefundedCount  int // refunded shares
	RefundedCents  int // what went back, without what the orga kept
	OpenCount      int // waiting for the payer or for PayPal (created, pending)
	PendingCount   int // the part of OpenCount that PayPal captured but still holds (pending)
	StrandedCount  int // given up although PayPal took the money (expired with a capture ID)
	TotalCount     int // every payment, failed ones included
	// UnknownCaptureCount: pending payments whose capture PayPal does not know (Payment.IsCaptureUnknown)
	UnknownCaptureCount int
	// UnexpectedAmountCount: paid payments whose amount at PayPal differs (Payment.IsAmountToCheck)
	UnexpectedAmountCount int
}

// LoadSummary counts the payments of an event (see Summary). Pending payments count as open,
// although PayPal took the money already (PendingCount tells them apart).
func (s *Store) LoadSummary(ctx context.Context, eventID int64) (Summary, error) {
	summary := Summary{EventID: eventID}
	// 1. Paid and refunded money, per share
	err := s.db.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE status = 'completed')::int,
		       COALESCE(sum(amount_cents) FILTER (WHERE status = 'completed'), 0)::int,
		       count(*) FILTER (WHERE status = 'refunded')::int,
		       COALESCE(sum(refunded_cents) FILTER (WHERE status = 'refunded'), 0)::int
		FROM event_payment_shares WHERE event_id = $1`, eventID).
		Scan(&summary.CompletedCount, &summary.CompletedCents, &summary.RefundedCount, &summary.RefundedCents)
	if err != nil {
		return Summary{}, err
	}
	// 2. Open, stranded, marked and all payments, per payment
	err = s.db.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE status IN ('created', 'pending'))::int,
		       count(*) FILTER (WHERE status = 'pending')::int,
		       count(*) FILTER (WHERE status = 'expired' AND paypal_capture_id IS NOT NULL)::int,
		       count(*) FILTER (WHERE status = 'pending' AND is_capture_unknown)::int,
		       count(*) FILTER (WHERE status = 'completed' AND has_unexpected_amount)::int,
		       count(*)::int
		FROM event_payments WHERE event_id = $1`, eventID).
		Scan(&summary.OpenCount, &summary.PendingCount, &summary.StrandedCount, &summary.UnknownCaptureCount,
			&summary.UnexpectedAmountCount, &summary.TotalCount)
	return summary, err
}

// ShareRow is one person of a payment in the admin list: the share with the nicknames it shows.
type ShareRow struct {
	Share
	Nickname           string `db:"nickname"`             // the participant; "" after the account was deleted
	RefundedByNickname string `db:"refunded_by_nickname"` // "" = not refunded or the account was deleted
}

// IsAccountDeleted reports whether the participant's account is gone (the list says "gelöschtes
// Konto"); such a share is refunded from the payment list, not from the participant list.
func (row ShareRow) IsAccountDeleted() bool {
	return row.UserID == 0
}

// IsRefundableHere reports whether the payment list offers the button "Erstatten": paid, and
// the account is gone (a living account is refunded from the participant list).
func (row ShareRow) IsRefundableHere() bool {
	return row.IsCompleted() && row.IsAccountDeleted()
}

// IsRefundRecorded reports whether the orga refunded the share at PayPal itself and recorded that here: there is a time,
// but no refund of Respawn. Without a time the money was already back when the payment was recorded for the first time.
func (row ShareRow) IsRefundRecorded() bool {
	return row.Status == StatusRefunded && row.RefundID == "" && row.RefundedAt != nil
}

// IsPartOnlyRefunded reports whether less went back for this person than they paid.
func (row ShareRow) IsPartOnlyRefunded() bool {
	return row.Status == StatusRefunded && row.RefundedCents < row.AmountCents
}

// PaymentRow is one line of the admin list: the payment with the payer's nickname and its
// people (shares).
type PaymentRow struct {
	Payment
	Nickname string     `db:"nickname"` // the payer; "" after the account was deleted
	Shares   []ShareRow `db:"-"`        // filled by ListByEvent
}

// HasOnlyPayer reports whether the payer is the only person: one share, for their own account.
// The list then shows no second line for the person.
func (row PaymentRow) HasOnlyPayer() bool {
	return len(row.Shares) == 1 && row.Shares[0].UserID != 0 && row.Shares[0].UserID == row.PayerUserID
}

// IsPartlyRefunded reports whether a paid payment has some shares refunded, but not all: it is
// still "completed", because other shares hold money.
func (row PaymentRow) IsPartlyRefunded() bool {
	if !row.IsCompleted() {
		return false
	}
	refundedCount := 0
	for _, share := range row.Shares {
		if share.Status == StatusRefunded {
			refundedCount++
		}
	}
	return refundedCount > 0 && refundedCount < len(row.Shares)
}

// ListByEvent returns one page of the payments of an event, the newest first, optionally only
// those with status (a Status… value; "" = all), with their people, and the number of all
// matching rows.
func (s *Store) ListByEvent(ctx context.Context, eventID int64, status string, limit, offset int) ([]PaymentRow, int, error) {
	var total int
	if err := s.db.QueryRow(ctx, `
		SELECT count(*)::int FROM event_payments WHERE event_id = $1 AND ($2 = '' OR status = $2)`,
		eventID, status).Scan(&total); err != nil {
		return nil, 0, err
	}
	// 1. The page of payments. It is picked in a subquery with the plain column list, so the
	//    join cannot make a column name ambiguous (users has id and created_at, too)
	rows, err := s.db.Query(ctx, `
		SELECT payment.*, COALESCE(payer.nickname, '') AS nickname
		FROM (SELECT `+paymentColumns+` FROM event_payments
		      WHERE event_id = $1 AND ($2 = '' OR status = $2)
		      ORDER BY created_at DESC, id DESC
		      LIMIT $3 OFFSET $4) payment
		LEFT JOIN users payer ON payer.id = payment.payer_user_id
		ORDER BY payment.created_at DESC, payment.id DESC`, eventID, status, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	paymentRows, err := pgx.CollectRows(rows, pgx.RowToStructByName[PaymentRow])
	if err != nil || len(paymentRows) == 0 {
		return paymentRows, total, err
	}

	// 2. The people of all payments of the page in one query (no query per payment)
	paymentIDs := make([]int64, len(paymentRows))
	for i, paymentRow := range paymentRows {
		paymentIDs[i] = paymentRow.ID
	}
	shares, err := listShareRows(ctx, s.db, paymentIDs)
	if err != nil {
		return nil, 0, err
	}
	rowIndexByPaymentID := make(map[int64]int, len(paymentRows))
	for i, paymentRow := range paymentRows {
		rowIndexByPaymentID[paymentRow.ID] = i
	}
	for _, share := range shares {
		index := rowIndexByPaymentID[share.PaymentID]
		paymentRows[index].Shares = append(paymentRows[index].Shares, share)
	}
	return paymentRows, total, nil
}

// listShareRows returns the people of payments with their nicknames: payment by payment, the participants by nickname,
// deleted accounts last.
func listShareRows(ctx context.Context, q database.Querier, paymentIDs []int64) ([]ShareRow, error) {
	rows, err := q.Query(ctx, `
		SELECT share.*, COALESCE(participant.nickname, '') AS nickname,
		       COALESCE(refunder.nickname, '') AS refunded_by_nickname
		FROM (SELECT `+shareColumns+` FROM event_payment_shares WHERE payment_id = ANY($1)) share
		LEFT JOIN users participant ON participant.id = share.user_id
		LEFT JOIN users refunder ON refunder.id = share.refunded_by_user_id
		ORDER BY share.payment_id, participant.nickname NULLS LAST, share.id`, paymentIDs)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[ShareRow])
}
