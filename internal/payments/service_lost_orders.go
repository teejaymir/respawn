package payments

// When a payment that waits for the payer is given up although PayPal did not show its order.

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"respawn/internal/paypal"
)

// Limits for orders that PayPal does not show although it can be reached.
const (
	// maxUnansweredPaymentAge: a younger payment is never given up because PayPal has no answer for its order.
	maxUnansweredPaymentAge = 30 * 24 * time.Hour
	// minUnshownPeriod: for this long every look must have found PayPal reachable and the order not shown. A single
	// failure says nothing: after a long downtime the first look of an old payment may meet a short disturbance.
	minUnshownPeriod = 24 * time.Hour
	// maxUnshownGap: after this long without such a look the period begins anew. The looks are rareCheckInterval
	// apart; a longer gap means that PayPal was switched off or the mode was another one in between.
	maxUnshownGap = 3 * rareCheckInterval
)

// lookUpOrder asks PayPal for the order of a payment that waits for the payer. If PayPal shows it, earlier looks
// that failed do not count any more (unshownOrders).
func (s *Service) lookUpOrder(ctx context.Context, client *paypal.Client, payment Payment) (paypal.Order, error) {
	order, err := client.GetOrder(ctx, payment.OrderID)
	if err == nil {
		s.unshownOrders.forget(payment.ID)
	}
	return order, err
}

// handleMissingOrder decides about a payment that waits for the payer when PayPal did not show its order (lookupError):
// given up if PayPal does not know the order or it is lost (isOrderLost), otherwise the error comes back and the
// payment stays open. A lost order may have been captured, so the log names it for a look at PayPal.
func (s *Service) handleMissingOrder(ctx context.Context, client *paypal.Client, payment Payment, lookupError error) (string, error) {
	isUnknown := errors.Is(lookupError, paypal.ErrNotFound)
	if !isUnknown && !s.isOrderLost(ctx, client, payment, lookupError) {
		return "", lookupError
	}
	if err := s.store.MarkExpired(ctx, payment.ID); err != nil {
		// The row may be saved although the answer got lost, and then no later look warns: the error names the order.
		// lookupError without %w, or the failure of the database would count as an outage of PayPal
		return "", fmt.Errorf("giving up order %s that paypal does not show (%v): %w", payment.OrderID, lookupError, err)
	}
	s.unshownOrders.forget(payment.ID)
	if !isUnknown {
		s.log.Warn("gave up an open paypal payment that paypal does not show – look it up at PayPal",
			"payment", payment.ID, "event", payment.EventID, "order", payment.OrderID, "error", lookupError)
	}
	return StatusExpired, nil
}

// isOrderLost reports whether waiting for the order of a payment makes no sense any more after lookupError:
//
//   - PayPal refuses to show it (ErrRejected, e.g. an order of another PayPal account) and the payment is older
//     than maxOpenPaymentAge
//   - PayPal gives no answer for it (payPalOutage), the payment is older than maxUnansweredPaymentAge, and that has
//     been so for minUnshownPeriod although PayPal could be reached: every time a new access token came right after
//     the failure. Without that cross-check a server that starts without a network after a long time would give up
//     every old payment
func (s *Service) isOrderLost(ctx context.Context, client *paypal.Client, payment Payment, lookupError error) bool {
	now := s.now()
	age := now.Sub(payment.CreatedAt)
	if errors.Is(lookupError, paypal.ErrRejected) {
		return age > maxOpenPaymentAge
	}
	if classifyPayPalError(lookupError) != payPalOutage || age <= maxUnansweredPaymentAge {
		return false
	}
	tokenContext, cancel := context.WithTimeout(ctx, paypalCallTimeout)
	defer cancel()
	if err := client.FetchToken(tokenContext); err != nil {
		s.unshownOrders.forget(payment.ID)
		return false
	}
	return s.unshownOrders.note(payment.ID, now) >= minUnshownPeriod
}

// unshownOrders remembers since when PayPal has not shown the orders of old payments although it could be reached
// (isOrderLost). Only in memory: after a restart the period begins anew, and the payments just wait longer.
type unshownOrders struct {
	mutex   sync.Mutex
	periods map[int64]unshownPeriod // by payment ID; see note
}

// unshownPeriod is the first and the last look that did not show an order.
type unshownPeriod struct {
	firstLookAt, lastLookAt time.Time
}

// newUnshownOrders creates the empty memory.
func newUnshownOrders() *unshownOrders {
	return &unshownOrders{periods: map[int64]unshownPeriod{}}
}

// note counts a look at now that did not show the order of the payment, and returns for how long that has been so
// without a gap (maxUnshownGap). It forgets every period with such a gap, so the map holds no payment for long that
// was decided in another way or went with its event.
func (orders *unshownOrders) note(paymentID int64, now time.Time) time.Duration {
	orders.mutex.Lock()
	defer orders.mutex.Unlock()
	for otherPaymentID, period := range orders.periods {
		if now.Sub(period.lastLookAt) > maxUnshownGap {
			delete(orders.periods, otherPaymentID)
		}
	}
	period, isKnown := orders.periods[paymentID]
	if !isKnown {
		period.firstLookAt = now
	}
	period.lastLookAt = now
	orders.periods[paymentID] = period
	return now.Sub(period.firstLookAt)
}

// forget ends the period of a payment: PayPal showed its order, could not be reached at all, or the payment is decided.
func (orders *unshownOrders) forget(paymentID int64) {
	orders.mutex.Lock()
	defer orders.mutex.Unlock()
	delete(orders.periods, paymentID)
}
