// Changing payments and their shares: giving up, the outcome of a capture, refunding.

package payments

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
)

// ---------- Simple changes ----------

// MarkChecked notes that the ticker looked at the payment and nothing changed. The mark "capture
// unknown" stays: only an answer of PayPal about the capture clears it (MarkStillPending). updated_at stays,
// too: for a payment that was not captured it is the time of the refusal (ListNotCapturedToWatch).
func (s *Store) MarkChecked(ctx context.Context, paymentID int64) error {
	_, err := s.db.Exec(ctx, `UPDATE event_payments SET last_checked_at = now() WHERE id = $1`, paymentID)
	return err
}

// MarkStillPending notes that PayPal knows the capture of a pending payment and still holds the money.
func (s *Store) MarkStillPending(ctx context.Context, paymentID int64) error {
	_, err := s.db.Exec(ctx, `
		UPDATE event_payments SET last_checked_at = now(), is_capture_unknown = false WHERE id = $1`, paymentID)
	return err
}

// MarkCaptureUnknown marks a pending payment whose capture PayPal does not know. It also counts as
// checked, so the payment moves to the end of the queue of the ticker instead of blocking its front.
func (s *Store) MarkCaptureUnknown(ctx context.Context, paymentID int64) error {
	_, err := s.db.Exec(ctx, `
		UPDATE event_payments SET last_checked_at = now(), is_capture_unknown = true
		WHERE id = $1 AND status = 'pending'`, paymentID)
	return err
}

// MarkExpired gives up a payment that waits for the payer (never approved, no order at PayPal, a sandbox payment in live
// mode, an order that PayPal does not show for good).
// Only a row still in "created" changes: a payment completed in the meantime stays, and so does a pending one –
// PayPal holds money for it, and giving it up would let the person pay a second time.
func (s *Store) MarkExpired(ctx context.Context, paymentID int64) error {
	return expirePayment(ctx, s.db, paymentID, "")
}

// ---------- Inside the completion ----------

// loadSharesOfPayment returns the shares of a payment in the order they were created. Called
// under the lock of the payment (lockPayment), which also covers its shares.
func loadSharesOfPayment(ctx context.Context, q database.Querier, paymentID int64) ([]Share, error) {
	rows, err := q.Query(ctx, `SELECT `+shareColumns+` FROM event_payment_shares WHERE payment_id = $1 ORDER BY id`, paymentID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Share])
}

// expirePayment gives up a payment still in "created" together with its shares, in one statement, and
// notes that the ticker looked at it. With a captureID (PayPal took the money although Respawn could not
// record it, see Service.adoptCapture and Service.checkForLateCapture) it also gives up a "pending" or
// "not_captured" one and keeps the ID, so the money can be found and refunded. The reasons of "not_captured" go,
// because no other status may have one. A payment in any other status stays as it is.
func expirePayment(ctx context.Context, q database.Querier, paymentID int64, captureID string) error {
	_, err := q.Exec(ctx, `
		WITH expired AS (
			UPDATE event_payments
			SET status = 'expired', not_captured_reason = '', paypal_capture_id = COALESCE(NULLIF($2, ''), paypal_capture_id),
			    is_capture_unknown = false, updated_at = now(), last_checked_at = now()
			WHERE id = $1 AND (status = 'created' OR (status IN ('pending', 'not_captured') AND $2 <> ''))
			RETURNING id)
		UPDATE event_payment_shares SET status = 'expired', not_captured_reason = '', updated_at = now()
		WHERE payment_id IN (SELECT id FROM expired)`, paymentID, captureID)
	return err
}

// listUsersWithOtherSuccessfulShare returns the users (of userIDs) whose registration has a share
// of another payment than paymentID that is pending or completed – the money of that one is taken
// already.
func listUsersWithOtherSuccessfulShare(ctx context.Context, q database.Querier, eventID, paymentID int64, userIDs []int64) (map[int64]bool, error) {
	rows, err := q.Query(ctx, `
		SELECT DISTINCT user_id FROM event_payment_shares
		WHERE event_id = $1 AND user_id = ANY($2) AND payment_id <> $3 AND status IN ('pending', 'completed')`,
		eventID, userIDs, paymentID)
	if err != nil {
		return nil, err
	}
	holdingUserIDs, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, err
	}
	hasOtherShare := make(map[int64]bool, len(holdingUserIDs))
	for _, userID := range holdingUserIDs {
		hasOtherShare[userID] = true
	}
	return hasOtherShare, nil
}

// markExpiredWithCapture gives up a payment whose capture could not be recorded (a second successful
// share of the registration, or a capture after the payment was refused) and keeps PayPal's capture ID, so
// the money can be found and refunded.
func (s *Store) markExpiredWithCapture(ctx context.Context, paymentID int64, captureID string) error {
	return expirePayment(ctx, s.db, paymentID, captureID)
}

// setNotCaptured marks a payment and all its shares as not captured: the payment with
// paymentReason, each share with its own entry of shareReasons (aligned with shares; "" for a
// share that did not block the capture). Nothing was charged for anybody, as far as Respawn knows: from now on
// the ticker looks for a late capture, and the equal updated_at and last_checked_at start that watch
// (ListNotCapturedToWatch).
func setNotCaptured(ctx context.Context, tx pgx.Tx, paymentID int64, paymentReason string, shares []Share, shareReasons []string) error {
	if _, err := tx.Exec(ctx, `
		UPDATE event_payments SET status = 'not_captured', not_captured_reason = $2, updated_at = now(), last_checked_at = now()
		WHERE id = $1`, paymentID, paymentReason); err != nil {
		return err
	}
	shareIDs := make([]int64, len(shares))
	for i, share := range shares {
		shareIDs[i] = share.ID
	}
	_, err := tx.Exec(ctx, `
		UPDATE event_payment_shares share
		SET status = 'not_captured', not_captured_reason = reason.not_captured_reason, updated_at = now()
		FROM unnest($1::bigint[], $2::text[]) AS reason(share_id, not_captured_reason)
		WHERE share.id = reason.share_id AND share.payment_id = $3`, shareIDs, shareReasons, paymentID)
	return err
}

// setCaptureOutcome stores the outcome of a capture on the payment and its shares: status
// (completed, pending or declined) and PayPal's capture ID (setPaymentOutcome). A
// second successful share of the same registration is refused by the unique index
// event_payment_shares_one_successful_idx (ErrAlreadyPaid).
func setCaptureOutcome(ctx context.Context, tx pgx.Tx, paymentID int64, status, captureID string, hasUnexpectedAmount bool) error {
	if err := setPaymentOutcome(ctx, tx, paymentID, status, captureID, hasUnexpectedAmount); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
		UPDATE event_payment_shares SET status = $2, updated_at = now() WHERE payment_id = $1`, paymentID, status)
	if database.IsUniqueViolation(err, "event_payment_shares_one_successful_idx") {
		return ErrAlreadyPaid
	}
	return err
}

// setPaymentOutcome stores the outcome of a capture on the payment alone; completed also sets completed_at. PayPal
// knows the capture, so the mark "capture unknown" goes; hasUnexpectedAmount sets the other one.
func setPaymentOutcome(ctx context.Context, tx pgx.Tx, paymentID int64, status, captureID string, hasUnexpectedAmount bool) error {
	_, err := tx.Exec(ctx, `
		UPDATE event_payments
		SET status = $2, paypal_capture_id = NULLIF($3, ''), is_capture_unknown = false, has_unexpected_amount = $4,
		    updated_at = now(), last_checked_at = now(),
		    completed_at = CASE WHEN $2 = 'completed' THEN now() ELSE completed_at END
		WHERE id = $1`, paymentID, status, captureID, hasUnexpectedAmount)
	return err
}

// setRefundedAtPayPal stores a capture that was refunded in full at PayPal before Respawn knew of it: the
// payment and all its shares become "refunded" and keep the capture ID; what PayPal had captured is spread over
// the shares, surplusCents is what was more than they paid. They get no refund ID, time or actor: Respawn did not
// make the refund, and nobody recorded it.
func setRefundedAtPayPal(ctx context.Context, tx pgx.Tx, paymentID int64, shares []Share, captureID string, capturedCents int) (surplusCents int, err error) {
	if err := setPaymentOutcome(ctx, tx, paymentID, StatusRefunded, captureID, false); err != nil {
		return 0, err
	}
	parts, surplusCents := splitRefund(capturedCents, shares)
	shareIDs := make([]int64, len(shares))
	for i, share := range shares {
		shareIDs[i] = share.ID
	}
	_, err = tx.Exec(ctx, `
		UPDATE event_payment_shares share
		SET status = 'refunded', refunded_cents = part.refunded_cents, updated_at = now()
		FROM unnest($1::bigint[], $2::int[]) AS part(share_id, refunded_cents)
		WHERE share.id = part.share_id AND share.payment_id = $3`, shareIDs, parts, paymentID)
	return surplusCents, err
}

// ---------- Refunding ----------

// findNewestCompletedShare returns the newest completed share of a registration, without a lock
// (Service.Refund needs its payment ID to lock the payment first); ErrNothingToRefund if there is none.
func findNewestCompletedShare(ctx context.Context, q database.Querier, eventID, userID int64) (Share, error) {
	share, err := collectShare(q.Query(ctx, `
		SELECT `+shareColumns+` FROM event_payment_shares
		WHERE event_id = $1 AND user_id = $2 AND status = 'completed'
		ORDER BY created_at DESC, id DESC
		LIMIT 1`, eventID, userID))
	if errors.Is(err, ErrNotFound) {
		return Share{}, ErrNothingToRefund
	}
	return share, err
}

// loadShareByID returns a share by its ID; ErrNotFound if there is none. Service.Refund calls
// it under the lock of the payment to see the share as it is now.
func loadShareByID(ctx context.Context, q database.Querier, shareID int64) (Share, error) {
	return collectShare(q.Query(ctx, `SELECT `+shareColumns+` FROM event_payment_shares WHERE id = $1`, shareID))
}

// setRefunded marks a share of a locked payment as refunded in full with PayPal's refund ID and who
// refunded it, and finishes the payment (finishRefund); the result tells whether it is "refunded" now.
//
// PayPal has sent the money back already, so nothing may refuse the row any more: if the account of
// the actor is being deleted at this moment, the column stays empty, as after a later deletion.
func setRefunded(ctx context.Context, tx pgx.Tx, share Share, refundID string, actorUserID int64, hasUnexpectedAmount bool) (bool, error) {
	if _, err := tx.Exec(ctx, `
		UPDATE event_payment_shares
		SET status = 'refunded', paypal_refund_id = $2, refunded_cents = amount_cents, refunded_at = now(), updated_at = now(),
		    refunded_by_user_id = (SELECT id FROM users WHERE id = $3 FOR KEY SHARE)
		WHERE id = $1`, share.ID, refundID, actorUserID); err != nil {
		return false, err
	}
	return finishRefund(ctx, tx, share.PaymentID, hasUnexpectedAmount)
}

// setRefundsRecorded marks shares of a locked payment as refunded at PayPal, each with its RefundedCents, and who
// recorded it. They get no refund ID: one refund at PayPal may be for several people. For the account of the actor see
// setRefunded.
func setRefundsRecorded(ctx context.Context, tx pgx.Tx, paymentID int64, shares []Share, actorUserID int64) error {
	shareIDs, refundedCents := make([]int64, len(shares)), make([]int, len(shares))
	for i, share := range shares {
		shareIDs[i], refundedCents[i] = share.ID, share.RefundedCents
	}
	_, err := tx.Exec(ctx, `
		UPDATE event_payment_shares share
		SET status = 'refunded', refunded_cents = part.refunded_cents, refunded_at = now(), updated_at = now(),
		    refunded_by_user_id = (SELECT id FROM users WHERE id = $4 FOR KEY SHARE)
		FROM unnest($1::bigint[], $2::int[]) AS part(share_id, refunded_cents)
		WHERE share.id = part.share_id AND share.payment_id = $3`, shareIDs, refundedCents, paymentID, actorUserID)
	return err
}

// finishRefund updates a locked payment after shares of it were refunded: it becomes "refunded" once none of its shares
// is pending or completed any more, and the result tells whether it is. hasUnexpectedAmount is the new state of the mark
// "amount differs".
func finishRefund(ctx context.Context, tx pgx.Tx, paymentID int64, hasUnexpectedAmount bool) (isRefunded bool, err error) {
	err = tx.QueryRow(ctx, `
		UPDATE event_payments
		SET has_unexpected_amount = $2, updated_at = now(),
		    status = CASE WHEN EXISTS (SELECT 1 FROM event_payment_shares WHERE payment_id = $1 AND status IN ('pending', 'completed'))
		                  THEN status ELSE 'refunded' END
		WHERE id = $1
		RETURNING status = 'refunded'`, paymentID, hasUnexpectedAmount).Scan(&isRefunded)
	return isRefunded, err
}

// setAttendeeRegistered sets a registration from "paid" back to "registered" and reports
// whether it did (false: the registration is gone or has another status, e.g. orga).
func setAttendeeRegistered(ctx context.Context, tx pgx.Tx, eventID, userID int64) (bool, error) {
	result, err := tx.Exec(ctx, `
		UPDATE event_attendees SET status = 'registered'
		WHERE event_id = $1 AND user_id = $2 AND status = 'paid'`, eventID, userID)
	if err != nil {
		return false, err
	}
	return result.RowsAffected() == 1, nil
}
