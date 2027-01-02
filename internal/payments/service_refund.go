// Refunding a completed share of a payment: the button "Erstatten" in the participant list of
// internal/events (permissions events.manage and payments.refund) calls Service.Refund, the one in
// the payment list Service.RefundShare.

package payments

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"

	"respawn/internal/attendance"
	"respawn/internal/auth"
	"respawn/internal/paypal"
)

// RefundResult is what Service.Refund did.
type RefundResult struct {
	Payment Payment // the payment of the share; "refunded" once none of its shares holds money any more
	Share   Share   // the share, now "refunded"
	RegistrationReset
	// IsRepeated: PayPal answered with a refund it had made before (its answer got lost then), so no new money went back.
	// If the orga recorded that money for somebody else meanwhile, one of the two did not get theirs.
	IsRepeated bool
}

// Refund refunds the newest completed share of a registration in full at PayPal and records
// it: the share becomes "refunded" (refund ID, time, actor) and its payment too, when no
// other share of it holds money any more; a registration with status "paid" goes back to
// "registered" and, if the event costs an entry fee, loses its seat (seats.ReleaseIfIneligible). After the commit PaymentChanged
// fires with ChangeRefunded. During an impersonation actor is the account taken over: it is stored with the
// share, the log names the real user as well.
//
// Before anything is sent, Respawn asks PayPal what went back of the payment already. Money that went back there and that
// nobody accounts for stops the refund: it might be the money of this very person, refunded at PayPal itself or by a
// click whose answer got lost. The orga records it first (RecordPayPalRefund).
//
// For the locks and the call to PayPal see refundInTx; the share is only looked up here to
// know its payment.
//
// Errors: ErrNothingToRefund without a completed share; ErrRefundOtherMode when the payment
// was made in the other PayPal mode (sandbox or live) – PayPal is not asked then, because the
// capture only exists in that mode; ErrRefundRefused when PayPal does not show the payment, refuses
// the refund (declined, already refunded) or answers with a failed one; *UnassignedRefundError and
// ErrRefundAmountUnknown when money went back already (see above); ErrPayPalFailed
// when PayPal cannot be reached or refuses the credentials, or too many completions and refunds
// run at once (transactionSlots); ErrUnavailable while PayPal is not set up; ErrNotFound when the
// payment went with its event while this waited for it. In every error case nothing changed in Respawn.
func (s *Service) Refund(ctx context.Context, actor *auth.CurrentUser, eventID, userID int64) (RefundResult, error) {
	client, err := s.paypal.Client()
	if err != nil {
		return RefundResult{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	foundShare, err := findNewestCompletedShare(ctx, s.store.db, eventID, userID)
	if err != nil {
		return RefundResult{}, err
	}
	result, err := s.refundAtPayPal(ctx, client, refundRequest{Share: foundShare, AttendeeUserID: userID, Actor: actor})
	if err != nil {
		return RefundResult{}, err
	}

	// After the commit: log and tell the others
	s.log.Info("event payment refunded", append(actor.LogAttributes(), "payment", result.Payment.ID,
		"share", result.Share.ID, "event", eventID, "user", userID, "refund", result.Share.RefundID)...)
	s.PaymentChanged.Fire(ctx, PaymentChange{Kind: ChangeRefunded, EventID: eventID, PaymentID: result.Payment.ID,
		PayerUserID: result.Payment.PayerUserID, ShareID: result.Share.ID, AttendeeUserIDs: []int64{userID}})
	return result, nil
}

// ---------- Without an account ----------

// RefundShare refunds a completed share whose participant deleted their account (user_id is
// NULL), at the request of the orga (permission payments.refund) from the payment list. A share
// with a living account is refunded from the participant list instead (Service.Refund), which
// also sets the registration back – here there is no registration to reset and no seat to
// release, so IsRegistrationReset is false and ReleasedSeat nil. After the commit PaymentChanged
// fires with ChangeRefunded with the share and no attendees (the payer is told without a name).
//
// Errors as in Refund; ErrNotFound when the share does not exist or belongs to another event;
// ErrNothingToRefund for a share that is not completed or still has an account.
func (s *Service) RefundShare(ctx context.Context, actor *auth.CurrentUser, eventID, shareID int64) (RefundResult, error) {
	client, err := s.paypal.Client()
	if err != nil {
		return RefundResult{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	foundShare, err := loadShareByID(ctx, s.store.db, shareID)
	if err != nil {
		return RefundResult{}, err
	}
	if foundShare.EventID != eventID {
		return RefundResult{}, ErrNotFound
	}
	result, err := s.refundAtPayPal(ctx, client, refundRequest{Share: foundShare, Actor: actor})
	if err != nil {
		return RefundResult{}, err
	}

	// After the commit: log and tell the others
	s.log.Info("event payment share refunded", append(actor.LogAttributes(), "payment", result.Payment.ID,
		"share", result.Share.ID, "event", eventID, "refund", result.Share.RefundID)...)
	s.PaymentChanged.Fire(ctx, PaymentChange{Kind: ChangeRefunded, EventID: eventID, PaymentID: result.Payment.ID,
		PayerUserID: result.Payment.PayerUserID, ShareID: result.Share.ID})
	return result, nil
}

// ---------- Shared parts ----------

// refundRequest is what refundAtPayPal refunds.
type refundRequest struct {
	// Share as it was found before the gate; it is read again behind the locks.
	Share Share
	// AttendeeUserID is the participant whose registration goes back to "registered"; 0 for a share
	// whose account was deleted – then the share must not have an account.
	AttendeeUserID int64
	Actor          *auth.CurrentUser // who refunds
	// Refunds is what PayPal said about the payment before; filled by refundAtPayPal.
	Refunds paypal.CaptureRefunds
}

// logAttributes name the refund in the log: who refunds, and the participant, or the share without one.
func (request refundRequest) logAttributes() []any {
	attributes := append(request.Actor.LogAttributes(), "event", request.Share.EventID)
	if request.AttendeeUserID != 0 {
		return append(attributes, "user", request.AttendeeUserID)
	}
	return append(attributes, "share", request.Share.ID)
}

// refundAtPayPal refunds a share – shared by Refund and RefundShare. One at a time per payment, it asks PayPal what went
// back already and then refunds in one transaction, which takes a slot; a slow answer to the question keeps no payer
// waiting. For the errors see Refund.
func (s *Service) refundAtPayPal(ctx context.Context, client *paypal.Client, request refundRequest) (RefundResult, error) {
	// 1. The gate; the payment is read only for its IDs, refundInTx reads it again behind the lock
	pass, err := s.enterGate(ctx, request.Share.PaymentID)
	if err != nil {
		return RefundResult{}, err
	}
	defer pass.leave()
	payment, err := s.store.LoadByEventAndID(ctx, request.Share.EventID, request.Share.PaymentID)
	if err != nil {
		return RefundResult{}, err
	}

	// 2. What went back already? Without an answer about this payment nothing is sent
	request.Refunds, err = s.lookUpRefundsToChange(ctx, client, payment)
	if errors.Is(err, ErrCaptureNotShown) {
		return RefundResult{}, fmt.Errorf("%w: %w", ErrRefundRefused, err)
	}
	if err != nil {
		return RefundResult{}, err
	}

	// 3. Refund it
	releaseSlot, err := s.takeTransactionSlot(ctx)
	if err != nil {
		return RefundResult{}, err
	}
	defer releaseSlot()
	var (
		result  RefundResult
		attempt refundAttempt
	)
	err = pgx.BeginFunc(ctx, s.store.db, func(tx pgx.Tx) (err error) {
		result, err = s.refundInTx(ctx, tx, client, request, &attempt)
		return err
	})
	if err := s.settleRefund(ctx, attempt, err, request.logAttributes()...); err != nil {
		return RefundResult{}, err
	}
	if result.IsRepeated {
		s.log.Warn("paypal named a refund that it had made before, no new money went back",
			append(request.logAttributes(), "payment", result.Payment.ID, "refund", result.Share.RefundID)...)
	}
	return result, nil
}

// checkUnassignedMoney refuses a refund while money of the payment went back that nobody accounts for, however little:
// PayPal does not say for whom it was. shares are those behind the lock, so what somebody recorded meanwhile counts.
// If PayPal says "partly refunded" without naming amounts, only a refund by Respawn itself explains that.
func (s *Service) checkUnassignedMoney(request refundRequest, shares []Share) error {
	picture := newRefundPicture(request.Refunds, shares)
	hasRefundByRespawn := slices.ContainsFunc(shares, func(share Share) bool { return share.RefundID != "" })
	switch {
	case picture.isAmountUnknown && !hasRefundByRespawn:
		return ErrRefundAmountUnknown
	case picture.isAmountUnknown:
		s.log.Warn("refunding although paypal does not say how much went back", append(request.logAttributes(), "payment", request.Share.PaymentID)...)
	case picture.unassignedCents+picture.pendingCents > 0:
		return &UnassignedRefundError{AmountCents: picture.unassignedCents + picture.pendingCents}
	}
	return nil
}

// refundInTx locks the payment (two clicks never refund twice), the event (its entry fee decides whether the person
// keeps the seat, see seats.ReleaseIfIneligible) and the registration (the orga does not change the status
// meanwhile), sends the money back at PayPal and records it. PayPal is called
// inside the transaction, like the capture; the PayPal-Request-Id comes from the share's
// refund_request_key, so a repeated request after a lost answer returns the same refund instead of a
// second one. What PayPal did goes into attempt, which stays valid when the transaction fails.
func (s *Service) refundInTx(ctx context.Context, tx pgx.Tx, client *paypal.Client, request refundRequest, attempt *refundAttempt) (RefundResult, error) {
	// 1. Lock the payment, then event and registration (the same order as a completion), and read the
	//    shares again: a click that waited sees the other one's outcome
	payment, err := lockPayment(ctx, tx, request.Share.PaymentID)
	if err != nil {
		return RefundResult{}, err
	}
	if payment.IsSandbox != client.IsSandbox() {
		return RefundResult{}, ErrRefundOtherMode
	}
	attendeeStatus := ""
	if request.AttendeeUserID != 0 {
		if err := lockEventForPayment(ctx, tx, request.Share.EventID); err != nil {
			return RefundResult{}, err
		}
		if attendeeStatus, err = lockAttendeeStatus(ctx, tx, request.Share.EventID, request.AttendeeUserID); err != nil {
			return RefundResult{}, err
		}
	}
	shares, err := loadSharesOfPayment(ctx, tx, payment.ID)
	if err != nil {
		return RefundResult{}, err
	}
	index := slices.IndexFunc(shares, func(share Share) bool { return share.ID == request.Share.ID })
	if index < 0 {
		return RefundResult{}, ErrNotFound
	}
	share := shares[index]
	if share.Status != StatusCompleted || (request.AttendeeUserID == 0 && share.UserID != 0) {
		return RefundResult{}, ErrNothingToRefund
	}
	if err := s.checkUnassignedMoney(request, shares); err != nil {
		return RefundResult{}, err
	}

	// 2. The full amount of the share back at PayPal
	refundID, err := attempt.callPayPal(ctx, client, payment, share)
	if err != nil {
		return RefundResult{}, err
	}

	// 3. Record it; a pending refund counts as refunded – PayPal finishes it on its own
	isPaymentRefunded, err := setRefunded(ctx, tx, share, refundID, request.Actor.ID, payment.HasUnexpectedAmount)
	if err != nil {
		return RefundResult{}, err
	}
	share.Status, share.RefundID, share.RefundedCents, share.RefundedByUserID = StatusRefunded, refundID, share.AmountCents, request.Actor.ID
	if isPaymentRefunded {
		payment.Status = StatusRefunded
	}
	result := RefundResult{Payment: payment, Share: share, IsRepeated: request.Refunds.Contains(refundID)}
	if attendeeStatus != attendance.StatusPaid {
		return result, nil
	}

	// 4. The registration and the seat
	result.RegistrationReset, err = resetRegistration(ctx, tx, request.Share.EventID, request.AttendeeUserID)
	return result, err
}

// refundAttempt remembers what the PayPal call of one refund did, for settleRefund.
type refundAttempt struct {
	hasCalledPayPal bool
	paypalError     error // the PayPal call failed: nothing is written
}

// callPayPal refunds the amount of a share at PayPal inside the transaction and returns PayPal's
// refund ID. A refund that is neither completed nor pending (failed, cancelled) is an error.
// The request key of the share makes a repeated request after a lost answer return the same refund.
func (attempt *refundAttempt) callPayPal(ctx context.Context, client *paypal.Client, payment Payment, share Share) (string, error) {
	refundContext, cancel := context.WithTimeout(ctx, paypalCallTimeout)
	defer cancel()
	attempt.hasCalledPayPal = true
	refund, err := client.RefundCapture(refundContext, payment.CaptureID, share.RefundRequestKey, share.AmountCents)
	if err == nil && refund.Status != paypal.RefundStatusCompleted && refund.Status != paypal.RefundStatusPending {
		// FAILED or CANCELLED: PayPal did not send the money back
		err = fmt.Errorf("%w: refund status %q", paypal.ErrDeclined, refund.Status)
	}
	if err != nil {
		attempt.paypalError = err
		return "", err
	}
	return refund.ID, nil
}

// settleRefund turns the outcome of a refund transaction into the error the caller returns:
// failures of the connection are the last error under Admin → PayPal and a success clears it; a
// refused refund is an answer, not a failure. logAttributes name the refund in the log.
func (s *Service) settleRefund(ctx context.Context, attempt refundAttempt, transactionError error, logAttributes ...any) error {
	isUnreachable := classifyPayPalError(attempt.paypalError) == payPalOutage
	if attempt.hasCalledPayPal && (attempt.paypalError == nil || isUnreachable) {
		s.recordPayPalOutcome(ctx, attempt.paypalError)
	}
	switch {
	case attempt.paypalError != nil:
		s.log.Warn("refunding a payment failed", append(logAttributes, "error", attempt.paypalError)...)
		if isUnreachable {
			return fmt.Errorf("%w: %w", ErrPayPalFailed, attempt.paypalError)
		}
		return fmt.Errorf("%w: %w", ErrRefundRefused, attempt.paypalError)
	case transactionError != nil:
		// A failed commit after PayPal refunded leaves the share "completed"; a second click
		// sends the same PayPal-Request-Id and gets the same refund back
		return transactionError
	}
	return nil
}
