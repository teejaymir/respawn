// The ticker for open payments: payers who never came back and captures PayPal still holds. What is left of a
// round goes to payments that were not captured (service_late_captures.go).

package payments

import (
	"context"
	"errors"
	"fmt"
	"time"

	"respawn/internal/paypal"
)

// Limits of the ticker.
const (
	// openPaymentBatchSize is how many payments one ticker round looks at at most, the open ones first.
	openPaymentBatchSize = 20
	// openPaymentCheckInterval: an open payment is looked at again after this long.
	openPaymentCheckInterval = time.Minute
	// maxOpenPaymentAge: payments waiting for the payer ("created") older than this are given up with the
	// next answer of PayPal, unless PayPal has captured them (PayPal lets unapproved orders expire after three
	// days anyway). Pending payments are never given up by age: PayPal holds money for them, and a given-up
	// payment would let the person pay a second time.
	maxOpenPaymentAge = 72 * time.Hour
	// rareCheckInterval: an open payment older than maxOpenPaymentAge, one whose capture PayPal does not
	// know, or one of the other PayPal mode (it cannot be checked until the mode is switched back), is looked
	// at only this often, so it neither floods the log nor takes the place of fresher payments.
	rareCheckInterval = time.Hour
	// orderCreationGracePeriod: a payment without an order ID this old never got its order
	// (the process stopped between the row and the PayPal answer) and is given up.
	orderCreationGracePeriod = 10 * time.Minute
	// maxOutagesPerRound: after this many outages (payPalOutage) a round looks at no further open payment. One
	// is not enough, because PayPal may fail for a single order only, and that one must not hold up the others.
	// Counted per round and not in a row: if PayPal shows orders but its captures hang, there are answers between
	// the outages, and each hanging capture keeps the event locked until its timeout (paypalCallTimeout).
	maxOutagesPerRound = 2
)

// openPaymentStep is what the ticker does with an open payment before asking PayPal.
type openPaymentStep int

const (
	stepCheckAtPayPal openPaymentStep = iota // look at order or capture at PayPal
	stepExpire                               // give the payment up
	stepWait                                 // only mark it as checked, look again later
)

// decideOpenPaymentStep decides for an open payment whether PayPal is asked, or whether it is given up or
// waits without that (isSandbox is the mode of the client that would ask):
//
//   - "created" without an order ID → expire after orderCreationGracePeriod, wait before that
//   - "created" of the sandbox in live mode → expire: no real money is behind it
//   - "created" of the live mode in the sandbox → wait, however long: PayPal may have captured it without Respawn
//     noticing, and only the live system knows
//   - "pending" of the other mode → wait: PayPal holds the money, and the capture can only be
//     looked at in its own mode. Giving it up would allow a second payment of the registration
//   - everything else → ask PayPal, whatever its age
func decideOpenPaymentStep(payment Payment, now time.Time, isSandbox bool) openPaymentStep {
	isOtherMode := payment.IsSandbox != isSandbox
	if payment.Status == StatusPending {
		if isOtherMode {
			return stepWait
		}
		return stepCheckAtPayPal
	}
	switch {
	case payment.OrderID == "" && now.Sub(payment.CreatedAt) > orderCreationGracePeriod:
		return stepExpire
	case payment.OrderID == "":
		return stepWait
	case isOtherMode && payment.IsSandbox:
		return stepExpire
	case isOtherMode:
		return stepWait
	}
	return stepCheckAtPayPal
}

// CheckReport counts what one round of RunOpenPaymentChecks did.
type CheckReport struct {
	Checked   int // open payments looked at
	Completed int // now completed (paid)
	Expired   int // given up
}

// HasActivity reports whether the round changed something worth a log line.
func (report CheckReport) HasActivity() bool {
	return report.Completed > 0 || report.Expired > 0
}

// checkFindings is what the payments of one ticker round showed, for the last error under Admin → PayPal.
type checkFindings struct {
	lastFailure error // the last failure of a single payment, whatever its cause
	// lastPayPalFailure is the last one that PayPal caused. Kept apart, so a database error of a later
	// payment does not hide it.
	lastPayPalFailure error
	hasPayPalAnswer   bool // PayPal was asked for at least one payment and answered, even if it refused
	outageCount       int  // open payments that failed with payPalOutage
}

// noteFailure notes the failure of a single payment.
func (findings *checkFindings) noteFailure(err error) {
	findings.lastFailure = err
	kind := classifyPayPalError(err)
	if kind.isRecordedAsLastError() {
		findings.lastPayPalFailure = err
	}
	switch kind {
	case payPalOutage:
		findings.outageCount++
	case payPalAnswer, payPalRefusal:
		findings.hasPayPalAnswer = true
	}
}

// isPayPalDown reports whether PayPal seems to be down as a whole: a payment of this round failed with an
// outage, and PayPal has not answered for any other. An outage alone does not tell, because PayPal may
// also fail for one order or capture only.
func (findings checkFindings) isPayPalDown() bool {
	return findings.outageCount > 0 && !findings.hasPayPalAnswer
}

// connectionOutcome returns what the round says about the connection to PayPal (nil = it works);
// isKnown false means that the last error stays as it is. Only an answer shows that the connection
// works: a round that skipped busy payments or waited must not clear the last error.
func (findings checkFindings) connectionOutcome() (callError error, isKnown bool) {
	switch {
	case findings.lastPayPalFailure != nil:
		return findings.lastPayPalFailure, true
	case findings.lastFailure != nil:
		return nil, false
	}
	return nil, findings.hasPayPalAnswer
}

// RunOpenPaymentChecks looks at up to openPaymentBatchSize open payments ("created" or
// "pending") that were not checked within the last minute – for payers who never came back
// (window closed, PayPal app opened another browser) and for pending captures:
//
//   - "created" without an order ID and older than 10 minutes, or of the sandbox in live mode → expired
//   - "created" of the live mode in the sandbox → only checked, hourly, until the mode is switched back
//   - "created" otherwise: order COMPLETED → take the capture over; VOIDED or unknown → expired; APPROVED →
//     completeBehindGate; still waiting for the payer → only checked. Older than 72 hours it is looked at hourly,
//     and every answer but COMPLETED gives it up (followOrder). Without an answer it stays open (handleMissingOrder)
//   - "pending": capture COMPLETED → completed and "paid" (even if that overbooks), DECLINED/
//     FAILED → declined, refunded at PayPal → see applyCapture; still pending → only checked. Never
//     given up: older than 72 hours it is only looked at hourly; of the other PayPal mode it is only checked (logged) –
//     hourly, until the mode is switched back. If PayPal does not know the capture, the payment is
//     logged, marked for the orga (MarkCaptureUnknown) and looked at hourly, too
//
// Does nothing while PayPal is not ready. A failure is logged, and the payment is marked as checked – so it
// moves to the end of the queue instead of blocking the front every minute – and the round goes on with the
// next one. That includes an outage (payPalOutage): PayPal may fail for this order or capture only. After
// maxOutagesPerRound of them, the other open payments wait for the next round. The round returns the last
// failure. What goes into the last error under Admin → PayPal is in checkFindings. If ctx ends (the shutdown
// gave up waiting for the round, see BackgroundTasks.Stop in internal/app), the round ends without noting
// anything about the payment it was looking at.
//
// cmd/server calls it every minute. Room that the open payments leave goes to payments that were not captured
// (watchNotCaptured), which the report does not count.
func (s *Service) RunOpenPaymentChecks(ctx context.Context) (CheckReport, error) {
	var report CheckReport
	if !s.paypal.IsReady() {
		return report, nil
	}
	client, err := s.paypal.Client()
	if err != nil {
		return report, nil
	}
	now := s.now()
	openPayments, err := s.store.ListOpen(ctx, OpenPaymentQuery{Limit: openPaymentBatchSize,
		CheckedBefore: now.Add(-openPaymentCheckInterval), RarelyCheckedBefore: now.Add(-rareCheckInterval),
		OldCreatedBefore: now.Add(-maxOpenPaymentAge), IsSandbox: client.IsSandbox()})
	if err != nil {
		return report, err
	}
	var findings checkFindings
	for _, payment := range openPayments {
		if ctx.Err() != nil {
			return report, ctx.Err()
		}
		report.Checked++
		status, isAsked, err := s.checkOpenPayment(ctx, client, payment.ID)
		if err != nil && ctx.Err() != nil {
			return report, ctx.Err() // aborted by the shutdown: that says nothing about PayPal or the payment
		}
		if err != nil {
			s.log.Warn("checking an open payment failed", "payment", payment.ID, "error", err)
			s.markFailedCheck(ctx, payment.ID)
			findings.noteFailure(fmt.Errorf("checking payment %d: %w", payment.ID, err))
			if findings.outageCount >= maxOutagesPerRound {
				break
			}
			continue
		}
		findings.hasPayPalAnswer = findings.hasPayPalAnswer || isAsked
		switch status {
		case StatusCompleted:
			report.Completed++
		case StatusExpired:
			report.Expired++
		}
	}
	if err := s.watchNotCaptured(ctx, client, openPaymentBatchSize-len(openPayments), &findings); err != nil {
		return report, err
	}
	if callError, isKnown := findings.connectionOutcome(); isKnown {
		s.recordPayPalOutcome(ctx, callError)
	}
	return report, findings.lastFailure
}

// markFailedCheck counts a failed look at a payment as a look, so the payment moves to the end of the queue. If
// even that fails, it is only logged.
func (s *Service) markFailedCheck(ctx context.Context, paymentID int64) {
	if err := s.store.MarkChecked(ctx, paymentID); err != nil {
		s.log.Warn("marking a failed payment as checked failed", "payment", paymentID, "error", err)
	}
}

// completedByTickerMessage is the log line for a payment whose capture the ticker took over.
const completedByTickerMessage = "event payment completed by the ticker"

// checkOpenPayment looks at one open payment (see RunOpenPaymentChecks) and returns its status
// afterwards ("" = unchanged) and whether PayPal was asked for it. If a return or a refund works on
// the payment right now, it is left for the next round, so a busy payment never holds up the others.
func (s *Service) checkOpenPayment(ctx context.Context, client *paypal.Client, paymentID int64) (status string, isAsked bool, err error) {
	// 1. The payment as it is now: the round listed it earlier, and until its turn came a return may have
	//    decided it, or it went with its event. Behind the gate no return changes it any more
	pass, isFree := s.paymentGates.tryEnter(paymentID)
	if !isFree {
		return "", false, nil
	}
	defer pass.leave()
	payment, err := s.store.LoadByID(ctx, paymentID)
	if errors.Is(err, ErrNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if payment.Status != StatusCreated && payment.Status != StatusPending {
		return "", false, nil
	}

	// 2. Give up what can no longer be completed from here, wait for what cannot be checked yet
	switch decideOpenPaymentStep(payment, s.now(), client.IsSandbox()) {
	case stepExpire:
		return StatusExpired, false, s.store.MarkExpired(ctx, payment.ID)
	case stepWait:
		if payment.Status == StatusPending {
			s.log.Warn("a pending paypal payment of the other mode cannot be checked – switch the mode back or check it at PayPal",
				"payment", payment.ID, "capture", payment.CaptureID, "is_sandbox", payment.IsSandbox)
		}
		return "", false, s.store.MarkChecked(ctx, payment.ID)
	}

	// 3. Everything else depends on PayPal
	status, err = s.checkAtPayPal(ctx, client, payment)
	return status, true, err
}

// checkAtPayPal asks PayPal for the capture of a pending payment or the order of one that waits for
// the payer, does what follows from the answer and returns the status afterwards ("" = unchanged).
// The caller holds the gate of the payment.
func (s *Service) checkAtPayPal(ctx context.Context, client *paypal.Client, payment Payment) (string, error) {
	callContext, cancel := context.WithTimeout(ctx, paypalCallTimeout)
	defer cancel()

	// 1. A pending capture: has PayPal decided?
	if payment.Status == StatusPending {
		capture, err := client.GetCapture(callContext, payment.CaptureID)
		if errors.Is(err, paypal.ErrNotFound) {
			s.log.Warn("paypal does not know the capture of a pending payment – check it at PayPal",
				"payment", payment.ID, "event", payment.EventID, "capture", payment.CaptureID)
			return "", s.store.MarkCaptureUnknown(ctx, payment.ID)
		}
		if err != nil {
			return "", err
		}
		if capture.Status == paypal.CaptureStatusPending {
			return "", s.store.MarkStillPending(ctx, payment.ID)
		}
		return s.adoptCapture(ctx, payment.ID, capture, completedByTickerMessage)
	}

	// 2. An order waiting for the payer
	order, err := s.lookUpOrder(callContext, client, payment)
	if err != nil {
		return s.handleMissingOrder(ctx, client, payment, err)
	}
	return s.followOrder(ctx, client, payment, order)
}

// followOrder does what follows from PayPal's answer about the order of a payment that waits for the payer, and
// returns the status afterwards ("" = unchanged). A captured order is taken over whatever its age: the payer was
// told that the payment is checked again, so the money counts. Older than maxOpenPaymentAge, any other order is
// given up, also an approved one: after such a long time nobody expects the money to be taken without coming back (the
// return from PayPal does not look at the age).
func (s *Service) followOrder(ctx context.Context, client *paypal.Client, payment Payment, order paypal.Order) (string, error) {
	isTooOld := s.now().Sub(payment.CreatedAt) > maxOpenPaymentAge
	switch {
	case order.Status == paypal.OrderStatusCompleted && order.Capture.ID == "":
		return "", fmt.Errorf("%w: completed order without a capture", errUnexpectedAnswer)
	case order.Status == paypal.OrderStatusCompleted:
		s.log.Warn("taking over a paypal capture that was not recorded", "payment", payment.ID, "capture", order.Capture.ID)
		return s.adoptCapture(ctx, payment.ID, order.Capture, completedByTickerMessage)
	case order.Status == paypal.OrderStatusVoided || isTooOld:
		return StatusExpired, s.store.MarkExpired(ctx, payment.ID)
	case order.Status != paypal.OrderStatusApproved:
		return "", s.store.MarkChecked(ctx, payment.ID)
	}
	completedPayment, err := s.completeBehindGate(ctx, client, payment.ID)
	if err != nil {
		return "", err
	}
	if completedPayment.Status == StatusCreated {
		// Approved a moment ago, but not any more when capturing: look again later, behind the others
		return "", s.store.MarkChecked(ctx, payment.ID)
	}
	return completedPayment.Status, nil
}
