// Completing a payment: the way back from PayPal, the capture and taking over a capture that Respawn
// did not record.

package payments

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"

	"respawn/internal/attendance"
	"respawn/internal/paypal"
)

// ReturnResult is the outcome of CompleteReturn: the payment as it is now and what the message
// for the payer needs to know about its shares.
type ReturnResult struct {
	Payment Payment
	Summary ReturnSummary
}

// CompleteReturn completes the payment of PayPal's order orderID after the payer came back
// to /events/{eventID}/payment/return. ErrNotFound if the ID is no order ID of PayPal, the order
// is unknown or belongs to another event. Otherwise see completeReturnedPayment; the result also
// tells how many people the payment is for and who blocked it (ReturnSummary).
func (s *Service) CompleteReturn(ctx context.Context, eventID int64, orderID string) (ReturnResult, error) {
	if !paypal.IsValidID(orderID) {
		return ReturnResult{}, ErrNotFound
	}
	payment, err := s.store.LoadByOrderID(ctx, orderID)
	if err != nil {
		return ReturnResult{}, err
	}
	if payment.EventID != eventID {
		return ReturnResult{}, ErrNotFound
	}
	completedPayment, err := s.completeReturnedPayment(ctx, payment)
	if err != nil {
		return ReturnResult{}, err
	}
	summary, err := s.store.LoadReturnSummary(ctx, completedPayment)
	if err != nil {
		return ReturnResult{}, err
	}
	return ReturnResult{Payment: completedPayment, Summary: summary}, nil
}

// completeReturnedPayment looks at the order at PayPal and completes the payment if the payer
// approved it (completeBehindGate). Anybody who knows the order can call this any number of times,
// so PayPal is asked before a slot, a connection or a lock is taken, one return at a time per
// payment (paymentGates), and not again within unapprovedAnswerLifetime after "not approved".
//
// An order that PayPal captured although the payment is still open here (the commit after the
// capture failed) is taken over like by the ticker (adoptCapture): the money is there already, so
// the seat limit must not turn it into "nothing was charged".
//
// A payment that is already decided comes back as it is, without waiting at the gate and also while PayPal is
// switched off: the payer reads the outcome and not that the payment is checked again.
//
// Errors: ErrUnavailable while PayPal is not set up; ErrPayPalFailed when PayPal cannot be asked, or
// the payment or the slots stay busy – nothing changed then, and the ticker tries again.
func (s *Service) completeReturnedPayment(ctx context.Context, payment Payment) (Payment, error) {
	if payment.Status != StatusCreated {
		return payment, nil
	}
	client, err := s.paypal.Client()
	if err != nil {
		return Payment{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}

	// 1. One at a time; whoever was inside before may have decided the payment
	pass, err := s.paymentGates.enter(ctx, payment.ID, transactionSlotWait)
	if err != nil {
		return Payment{}, fmt.Errorf("%w: %w", ErrPayPalFailed, err)
	}
	defer pass.leave()
	payment, err = s.store.LoadByOrderID(ctx, payment.OrderID)
	if err != nil {
		return Payment{}, err
	}
	switch {
	case payment.Status != StatusCreated:
		return payment, nil
	case payment.IsSandbox != client.IsSandbox():
		return s.completeBehindGate(ctx, client, payment.ID) // expires there or stays open, PayPal is not asked
	case pass.isKnownUnapproved():
		return payment, nil
	}

	// 2. What does PayPal say about the order?
	callContext, cancel := context.WithTimeout(ctx, paypalCallTimeout)
	defer cancel()
	order, err := client.GetOrder(callContext, payment.OrderID)
	if err == nil && order.Status == paypal.OrderStatusCompleted && order.Capture.ID == "" {
		err = fmt.Errorf("%w: completed order without a capture", errUnexpectedAnswer)
	}
	switch {
	case errors.Is(err, paypal.ErrNotFound) || (err == nil && order.Status == paypal.OrderStatusApproved):
		completedPayment, err := s.completeBehindGate(ctx, client, payment.ID)
		if err == nil && completedPayment.Status == StatusCreated {
			pass.rememberUnapproved()
		}
		return completedPayment, err
	case err != nil:
		s.recordPayPalOutcome(ctx, err)
		return Payment{}, fmt.Errorf("%w: %w", ErrPayPalFailed, err)
	case order.Status == paypal.OrderStatusCompleted:
		return s.adoptReturnedCapture(ctx, payment, order.Capture)
	}

	// 3. Not approved. Nothing is recorded: this says nothing about the connection, and an anonymous
	//    request must not clear the last error under Admin → PayPal
	pass.rememberUnapproved()
	return payment, nil
}

// adoptReturnedCapture takes over a capture that PayPal reported on the way back and returns the
// payment as it is afterwards.
func (s *Service) adoptReturnedCapture(ctx context.Context, payment Payment, capture paypal.Capture) (Payment, error) {
	releaseSlot, err := s.transactionSlots.acquire(ctx, transactionSlotWait)
	if err != nil {
		return Payment{}, fmt.Errorf("%w: %w", ErrPayPalFailed, err)
	}
	defer releaseSlot()
	s.log.Warn("taking over a paypal capture that was not recorded", "payment", payment.ID, "capture", capture.ID)
	if _, err := s.adoptCapture(ctx, payment.ID, capture, "event payment completed"); err != nil {
		return Payment{}, err
	}
	return s.store.LoadByOrderID(ctx, payment.OrderID)
}

// completeBehindGate captures an approved payment – shared by the return route and the ticker,
// which both hold the gate of the payment (paymentGates) – and returns the payment with its new
// status:
//
//   - completed: captured, the registrations of all people are "paid" now (reported as ChangeCompleted)
//   - pending: captured, PayPal still holds the money; the ticker looks again
//   - declined: PayPal refused the payment
//   - refunded: captured before without Respawn noticing, and refunded at PayPal since
//   - not_captured (with reason): Respawn did not capture – a person is not registered any more
//     or already paid, the event is over or there are not enough seats for all; no money moved
//     for anybody
//   - created: the payer has not approved the order yet
//   - expired: PayPal does not know the order, or a sandbox payment while the live mode is set
//
// A payment that is no longer "created" comes back unchanged, so a second return (reload,
// ticker at the same time) captures nothing twice. If PayPal cannot be reached, too many
// completions and refunds run at once (transactionSlots) or a live payment meets the sandbox mode,
// nothing changes and an error wrapping ErrPayPalFailed comes back; the ticker tries again.
func (s *Service) completeBehindGate(ctx context.Context, client *paypal.Client, paymentID int64) (Payment, error) {
	releaseSlot, err := s.transactionSlots.acquire(ctx, transactionSlotWait)
	if err != nil {
		return Payment{}, fmt.Errorf("%w: %w", ErrPayPalFailed, err)
	}
	defer releaseSlot()

	var outcome completion
	err = pgx.BeginFunc(ctx, s.store.db, func(tx pgx.Tx) error {
		return s.completeInTx(ctx, tx, client, paymentID, &outcome)
	})
	if outcome.hasPayPalAnswer {
		s.recordPayPalOutcome(ctx, outcome.paypalError)
	}
	if outcome.paypalError != nil {
		return Payment{}, fmt.Errorf("%w: %w", ErrPayPalFailed, err)
	}
	if err != nil {
		// A failed commit after a successful capture leaves the row "created"; the ticker then
		// sees the completed order at PayPal and takes the capture over (adoptCapture)
		return Payment{}, err
	}

	// After the commit: tell the others
	payment := outcome.payment
	if outcome.isNewlyCompleted {
		s.log.Info("event payment completed", "payment", payment.ID, "event", payment.EventID,
			"payer", payment.PayerUserID, "people", len(outcome.shares))
		s.PaymentChanged.Fire(ctx, PaymentChange{Kind: ChangeCompleted, EventID: payment.EventID,
			PaymentID: payment.ID, PayerUserID: payment.PayerUserID,
			AttendeeUserIDs: reportedAttendeeUserIDs(outcome.shares)})
	}
	return payment, nil
}

// completion is what the transaction of completeBehindGate did.
type completion struct {
	payment          Payment // with its new status
	shares           []Share // the shares of the payment, read once the event is locked
	isNewlyCompleted bool
	// hasPayPalAnswer: PayPal was asked, and its answer is recorded: paypalError as the last error,
	// nil clears the last error. Not set while the payer has not approved the order.
	hasPayPalAnswer bool
	paypalError     error // failure of the PayPal call
}

// completeInTx locks everything the decision needs and decides an open payment: give it up, do not
// capture it, or capture it (captureInTx). The result goes into outcome, which also stays valid
// when the transaction fails – completeBehindGate then still knows what PayPal answered.
func (s *Service) completeInTx(ctx context.Context, tx pgx.Tx, client *paypal.Client, paymentID int64, outcome *completion) error {
	// 1. Lock the payment; anything but an open order is already decided
	payment, err := lockPayment(ctx, tx, paymentID)
	if err != nil {
		return err
	}
	outcome.payment = payment
	if payment.Status != StatusCreated || payment.OrderID == "" {
		return nil
	}
	if payment.IsSandbox != client.IsSandbox() {
		// The order lives in the other PayPal system and cannot be captured from here
		if decideOpenPaymentStep(payment, s.now(), client.IsSandbox()) != stepExpire {
			return fmt.Errorf("%w: %w", ErrPayPalFailed, errOtherMode) // stays open, the ticker looks again
		}
		outcome.payment.Status = StatusExpired
		return expirePayment(ctx, tx, payment.ID, "")
	}

	// 2. Lock event and registrations: payments of the same event wait for each other here.
	//    The order is always payment → event → registrations ascending by user ID → (shares:
	//    they are read without a lock of their own, every change of them runs under the lock
	//    of the payment, which this transaction holds)
	facts, err := loadEventFacts(ctx, tx, payment.EventID, true)
	if err != nil {
		return err
	}
	outcome.shares, err = loadSharesOfPayment(ctx, tx, payment.ID)
	if err != nil {
		return err
	}
	attendeeUserIDs := attendeeUserIDsOf(outcome.shares)
	attendeeStatuses, err := lockAttendeeStatuses(ctx, tx, payment.EventID, attendeeUserIDs)
	if err != nil {
		return err
	}
	// Another payment of a registration may already hold the money – e.g. two payments
	// approved at PayPal, the first completed, then the orga set the status back to
	// "registered" by hand without a refund. The status alone would allow a capture; the
	// unique index event_payment_shares_one_successful_idx would then refuse to record it
	// after PayPal took the money, and the rollback would leave a second charge nobody knows
	// of. So the other shares are checked before the capture (the registration locks above
	// keep a parallel completion of the same registrations out).
	hasOtherShare, err := listUsersWithOtherSuccessfulShare(ctx, tx, payment.EventID, payment.ID, attendeeUserIDs)
	if err != nil {
		return err
	}

	// 3. Does everything still fit? If not, nothing is captured – the order expires at PayPal
	if paymentReason, shareReasons := s.notCapturedReasons(facts, outcome.shares, attendeeStatuses, hasOtherShare); paymentReason != "" {
		outcome.payment.Status, outcome.payment.NotCapturedReason = StatusNotCaptured, paymentReason
		return setNotCaptured(ctx, tx, payment.ID, paymentReason, outcome.shares, shareReasons)
	}

	// 4. Take the money
	return s.captureInTx(ctx, tx, client, payment, outcome)
}

// captureInTx captures the order of a payment that completeInTx locked and checked, and stores what
// PayPal answered. A failure of PayPal is kept in outcome.paypalError and rolls everything back.
func (s *Service) captureInTx(ctx context.Context, tx pgx.Tx, client *paypal.Client, payment Payment, outcome *completion) error {
	// 1. Capture inside the transaction: the seat limit and the charge are decided together.
	//    Only completions of the same event wait meanwhile (at most paypalCallTimeout);
	//    registrations go on (FOR NO KEY UPDATE, see loadEventFacts).
	captureContext, cancel := context.WithTimeout(ctx, paypalCallTimeout)
	defer cancel()
	capture, err := client.CaptureOrder(captureContext, payment.OrderID, payment.RequestKey)
	outcome.hasPayPalAnswer = !errors.Is(err, paypal.ErrOrderNotApproved)
	switch {
	case errors.Is(err, paypal.ErrOrderNotApproved):
		return nil // stays "created"
	case errors.Is(err, paypal.ErrNotFound):
		// PayPal no longer knows the order (expired there): give the payment up
		outcome.payment.Status = StatusExpired
		return expirePayment(ctx, tx, payment.ID, "")
	case errors.Is(err, paypal.ErrDeclined):
		outcome.payment.Status = StatusDeclined
		return setCaptureOutcome(ctx, tx, payment.ID, StatusDeclined, "", false)
	case errors.Is(err, paypal.ErrAlreadyCaptured):
		// Captured before (a repeated request whose answer got lost): take PayPal's capture
		order, getError := client.GetOrder(captureContext, payment.OrderID)
		if getError == nil && order.Capture.ID == "" {
			getError = fmt.Errorf("%w: captured order without a capture", errUnexpectedAnswer)
		}
		if getError != nil {
			outcome.paypalError = getError
			return getError
		}
		capture = order.Capture
	case err != nil:
		outcome.paypalError = err
		return err
	}

	// 2. Store the outcome of the capture
	status, err := s.applyCapture(ctx, tx, payment, outcome.shares, capture)
	if err != nil {
		return err
	}
	outcome.payment.Status, outcome.payment.CaptureID = status, capture.ID
	outcome.isNewlyCompleted = status == StatusCompleted
	return nil
}

// attendeeUserIDsOf returns the participants of the shares that still have an account,
// ascending (the lock order) and without repeats.
func attendeeUserIDsOf(shares []Share) []int64 {
	var userIDs []int64
	for _, share := range shares {
		if share.UserID != 0 {
			userIDs = append(userIDs, share.UserID)
		}
	}
	slices.Sort(userIDs)
	return slices.Compact(userIDs)
}

// sortedByUserID returns the shares ascending by participant, the order of every lock on registrations and seats.
func sortedByUserID(shares []Share) []Share {
	return slices.SortedFunc(slices.Values(shares), func(first, second Share) int { return cmp.Compare(first.UserID, second.UserID) })
}

// reportedAttendeeUserIDs returns the participants of the shares in the order of the shares for a
// PaymentChange; 0 stands for a deleted account.
func reportedAttendeeUserIDs(shares []Share) []int64 {
	userIDs := make([]int64, len(shares))
	for i, share := range shares {
		userIDs[i] = share.UserID
	}
	return userIDs
}

// personalNotCapturedReason returns why the registration of one person stops the capture ("" =
// does not): it is gone (attendeeStatus ""), already paid, orga, or another share of it is
// pending or completed (hasOtherShare).
func personalNotCapturedReason(attendeeStatus string, hasOtherShare bool) string {
	switch {
	case attendeeStatus == "":
		return ReasonNotRegistered
	case attendeeStatus != attendance.StatusRegistered || hasOtherShare:
		return ReasonAlreadyPaid
	}
	return ""
}

// notCapturedReasons decides whether an approved payment must not be captured now. It returns
// the reason of the payment ("" = capture) and one reason per share (aligned with shares):
//
//  1. A person's registration is gone or already paid (personalNotCapturedReason): the payment
//     gets the weightiest of these (not_registered before already_paid); each blocking share
//     gets its own, the others ”.
//  2. Otherwise the event is over: every share gets event_ended.
//  3. Otherwise all the seats must be free (PaidCount + all people): else every share gets
//     event_full – one person more than there is room for stops everybody's payment.
//
// A share whose account was deleted (user ID 0) counts as not registered.
func (s *Service) notCapturedReasons(facts eventFacts, shares []Share, attendeeStatuses map[int64]string, hasOtherShare map[int64]bool) (string, []string) {
	shareReasons := make([]string, len(shares))
	paymentReason := ""
	for i, share := range shares {
		shareReasons[i] = personalNotCapturedReason(attendeeStatuses[share.UserID], hasOtherShare[share.UserID])
		if shareReasons[i] == ReasonNotRegistered || (shareReasons[i] != "" && paymentReason == "") {
			paymentReason = shareReasons[i]
		}
	}
	if paymentReason != "" {
		return paymentReason, shareReasons
	}
	switch {
	case facts.hasEnded(s.now()):
		paymentReason = ReasonEventEnded
	case !facts.hasRoomFor(len(shares)):
		paymentReason = ReasonEventFull
	default:
		return "", shareReasons
	}
	for i := range shareReasons {
		shareReasons[i] = paymentReason
	}
	return paymentReason, shareReasons
}

// applyCapture stores a capture of PayPal on a locked payment and its shares and returns the new
// status – the one place that decides what a status of a capture means:
//
//   - COMPLETED → completed, and the registrations of all shares "paid"
//   - PARTIALLY_REFUNDED → the same: the rest of the money is there, and PayPal does not say for whom a part went back
//   - PENDING → pending, DECLINED/FAILED → declined; the registrations stay as they are
//   - REFUNDED → refunded: the money came and went before Respawn knew of it; the registrations stay as they are
//
// Another amount than the payment asked for (also after a partial refund) is accepted, or the person would pay
// twice, but logged and marked for the orga. Any other status is unexpected and fails (errUnexpectedAnswer), so
// the transaction rolls back and the ticker looks again later.
func (s *Service) applyCapture(ctx context.Context, tx pgx.Tx, payment Payment, shares []Share, capture paypal.Capture) (string, error) {
	isPartlyRefunded := capture.Status == paypal.CaptureStatusPartiallyRefunded
	hasOtherAmount := (capture.Status == paypal.CaptureStatusCompleted || isPartlyRefunded) &&
		(capture.AmountCents != payment.AmountCents || capture.Currency != paypal.Currency)
	if isPartlyRefunded {
		s.log.Warn("a payment was partly refunded at paypal before respawn recorded its capture – check it at PayPal",
			"payment", payment.ID, "event", payment.EventID, "capture", capture.ID)
	}
	if hasOtherAmount {
		s.log.Warn("paypal captured another amount than the payment", "payment", payment.ID,
			"expected_cents", payment.AmountCents, "captured_cents", capture.AmountCents, "currency", capture.Currency)
	}
	switch capture.Status {
	case paypal.CaptureStatusCompleted, paypal.CaptureStatusPartiallyRefunded:
		if err := setCaptureOutcome(ctx, tx, payment.ID, StatusCompleted, capture.ID, hasOtherAmount || isPartlyRefunded); err != nil {
			return "", err
		}
		for _, share := range sortedByUserID(shares) {
			isSetPaid, err := setAttendeePaid(ctx, tx, payment.EventID, share.UserID)
			if err != nil {
				return "", err
			}
			if !isSetPaid {
				s.log.Warn("payment completed, but the registration is not 'registered' anymore",
					"payment", payment.ID, "event", payment.EventID, "user", share.UserID)
			}
		}
		return StatusCompleted, nil
	case paypal.CaptureStatusPending:
		return StatusPending, setCaptureOutcome(ctx, tx, payment.ID, StatusPending, capture.ID, false)
	case paypal.CaptureStatusDeclined, paypal.CaptureStatusFailed:
		return StatusDeclined, setCaptureOutcome(ctx, tx, payment.ID, StatusDeclined, capture.ID, false)
	case paypal.CaptureStatusRefunded:
		surplusCents, err := setRefundedAtPayPal(ctx, tx, payment.ID, shares, capture.ID, capture.AmountCents)
		s.log.Warn("a payment was refunded at paypal before respawn recorded its capture", "payment", payment.ID,
			"event", payment.EventID, "capture", capture.ID, "unassigned_cents", surplusCents)
		return StatusRefunded, err
	}
	return "", fmt.Errorf("%w: unexpected capture status %q", errUnexpectedAnswer, capture.Status)
}

// adoptCapture takes over a capture that the ticker or the way back found at PayPal: an order captured without
// Respawn noticing (the commit after the capture failed) or a pending capture that PayPal
// decided. The money is there already, so the seat limit is not checked – an overbooked event
// is only logged. Payments that are no longer open stay as they are. Returns the new status
// ("" = unchanged); completedMessage is the log line of a completed payment.
//
// If another share of the same registration (of any person of the payment) is already pending or
// completed, the unique index refuses this one: the money was taken twice, and the whole payment
// is given up. That is logged as an error with payment,
// event, user and capture ID (the orga refunds it at PayPal), and the row is given up with
// its capture ID kept (expired), so the ticker does not try again every minute.
func (s *Service) adoptCapture(ctx context.Context, paymentID int64, capture paypal.Capture, completedMessage string) (string, error) {
	var (
		adoptedPayment   Payment
		adoptedShares    []Share
		adoptedStatus    string
		isNewlyCompleted bool
	)
	err := pgx.BeginFunc(ctx, s.store.db, func(tx pgx.Tx) error {
		payment, err := lockPayment(ctx, tx, paymentID)
		if err != nil {
			return err
		}
		if payment.Status != StatusCreated && payment.Status != StatusPending {
			return nil
		}
		facts, err := loadEventFacts(ctx, tx, payment.EventID, true)
		if err != nil {
			return err
		}
		shares, err := loadSharesOfPayment(ctx, tx, payment.ID)
		if err != nil {
			return err
		}
		adoptedPayment, adoptedShares = payment, shares
		status, err := s.applyCapture(ctx, tx, payment, shares, capture)
		adoptedStatus, isNewlyCompleted = status, status == StatusCompleted
		if isNewlyCompleted && !facts.hasRoomFor(len(shares)) {
			s.log.Warn("payment completed on a fully booked event – the event is overbooked now",
				"payment", payment.ID, "event", payment.EventID)
		}
		return err
	})
	if errors.Is(err, ErrAlreadyPaid) {
		s.log.Error("paypal took the money of a second payment of one registration – refund it at PayPal",
			"payment", adoptedPayment.ID, "event", adoptedPayment.EventID, "payer", adoptedPayment.PayerUserID,
			"people", len(adoptedShares), "capture", capture.ID)
		return StatusExpired, s.store.markExpiredWithCapture(ctx, paymentID, capture.ID)
	}
	if err != nil {
		return "", err
	}
	if isNewlyCompleted {
		s.log.Info(completedMessage, "payment", adoptedPayment.ID, "event", adoptedPayment.EventID,
			"payer", adoptedPayment.PayerUserID, "people", len(adoptedShares))
		s.PaymentChanged.Fire(ctx, PaymentChange{Kind: ChangeCompleted, EventID: adoptedPayment.EventID,
			PaymentID: adoptedPayment.ID, PayerUserID: adoptedPayment.PayerUserID,
			AttendeeUserIDs: reportedAttendeeUserIDs(adoptedShares)})
	}
	return adoptedStatus, nil
}
