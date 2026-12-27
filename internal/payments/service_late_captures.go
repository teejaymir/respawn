// Late captures: PayPal carries out a capture after Respawn has refused the payment (not_captured).
//
// A capture that runs into the timeout leaves the payment open. If the payment does not fit any more at the next
// look (the event is full, the person is gone), it becomes not_captured – and PayPal may still finish the first
// capture after that. So the ticker keeps looking at such payments for a day. Respawn does not remember that it
// tried to capture: looking at every payment it did not capture also covers a crash in the middle of the capture.
//
// The refusal stays valid. Nobody is set to "paid", because the seat may be gone; the payment is only marked, and
// the orga refunds it at PayPal.

package payments

import (
	"context"
	"errors"
	"fmt"
	"time"

	"respawn/internal/paypal"
)

// Limits of looking for late captures.
const (
	// lateCaptureCheckInterval: a payment that was not captured is looked at again after this long.
	lateCaptureCheckInterval = 10 * time.Minute
	// lateCaptureWatchPeriod: the look that ends the watch is the first one this long after the refusal.
	// PayPal lets an approved order be captured for three hours by default; a day leaves room for a server
	// or a PayPal that was down.
	lateCaptureWatchPeriod = 24 * time.Hour
)

// errCaptureNotSaved: PayPal has the money of a late capture, but marking the payment failed.
var errCaptureNotSaved = errors.New("late capture not saved")

// watchNotCaptured looks for late captures of payments that were not captured (Store.ListNotCapturedToWatch), at
// most limit of them: the room that the open payments left in this round.
//
// Every look counts, also a failed one (markFailedCheck). Otherwise an order that PayPal never answers would be the
// first in every round and would be watched forever. There are two exceptions, because nobody would ever learn of the
// money if that was the last look:
//   - errCaptureNotSaved: the payment is due again in the next round, and once it is saved, the watch is over
//   - an outage after the open payments have shown that PayPal is down (checkFindings.isPayPalDown): it says nothing
//     about this order
//
// An outage (payPalOutage) ends the watch for this round, and the error is recorded and returned like the one of an
// open payment. Any other failure concerns one refused payment and is only logged: it is not worth the last error
// under Admin → PayPal.
func (s *Service) watchNotCaptured(ctx context.Context, client *paypal.Client, limit int, findings *checkFindings) error {
	if limit <= 0 {
		return nil
	}
	notCapturedPayments, err := s.store.ListNotCapturedToWatch(ctx, LateCaptureQuery{Limit: limit,
		CheckedBefore: s.now().Add(-lateCaptureCheckInterval), WatchPeriod: lateCaptureWatchPeriod, IsSandbox: client.IsSandbox()})
	if err != nil {
		return err
	}
	for _, payment := range notCapturedPayments {
		isAnswered, err := s.checkForLateCapture(ctx, client, payment.ID)
		if ctx.Err() != nil {
			return ctx.Err() // aborted by the shutdown: that says nothing about PayPal
		}
		if err == nil {
			findings.hasPayPalAnswer = findings.hasPayPalAnswer || isAnswered
			continue
		}
		isOutage := classifyPayPalError(err) == payPalOutage
		isGeneralOutage := isOutage && findings.isPayPalDown()
		if !isGeneralOutage && !errors.Is(err, errCaptureNotSaved) {
			s.markFailedCheck(ctx, payment.ID)
		}
		if isOutage {
			outage := fmt.Errorf("looking for a late capture of payment %d: %w", payment.ID, err)
			s.recordPayPalOutcome(ctx, outage)
			return outage
		}
		s.log.Warn("looking for a late capture failed – trying the others", "payment", payment.ID, "error", err)
	}
	return nil
}

// checkForLateCapture asks PayPal whether it has money for a payment that was not captured, and gives the payment
// up with its capture ID if so (Payment.HasStrandedCapture). If that fails, the error is errCaptureNotSaved and names
// the capture. Without money, or if PayPal does not know the order, the payment only counts as checked. isAnswered tells
// whether PayPal answered. No lock is held during the call; the gate of the payment keeps other work on it out, and a
// busy payment is left for a later round.
func (s *Service) checkForLateCapture(ctx context.Context, client *paypal.Client, paymentID int64) (isAnswered bool, err error) {
	// 1. The payment as it is now: it was listed earlier, and it may be gone with its event
	pass, isFree := s.paymentGates.tryEnter(paymentID)
	if !isFree {
		return false, nil
	}
	defer pass.leave()
	payment, err := s.store.LoadByID(ctx, paymentID)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if payment.Status != StatusNotCaptured {
		return false, nil
	}

	// 2. What does PayPal say about the order?
	callContext, cancel := context.WithTimeout(ctx, paypalCallTimeout)
	defer cancel()
	order, err := client.GetOrder(callContext, payment.OrderID)
	if err != nil && !errors.Is(err, paypal.ErrNotFound) {
		return false, err
	}
	if err != nil || !order.Capture.HoldsMoney() {
		return true, s.store.MarkChecked(ctx, payment.ID)
	}

	// 3. PayPal has the money. If saving fails, the next round tries again (watchNotCaptured). If the event was deleted meanwhile,
	//    no row is left to mark, and the log line is the only trace of the money
	if err := s.store.markExpiredWithCapture(ctx, payment.ID, order.Capture.ID); err != nil {
		return true, fmt.Errorf("%w: capture %s: %w", errCaptureNotSaved, order.Capture.ID, err)
	}
	s.log.Error("paypal captured a payment that respawn had already given up – refund it at PayPal",
		"payment", payment.ID, "event", payment.EventID, "payer", payment.PayerUserID,
		"reason", payment.NotCapturedReason, "capture", order.Capture.ID)
	return true, nil
}
