// How the calls to PayPal wait for each other in the process, before they take a database connection.
// The order is always the gate of the payment, then a slot, then the transaction. Every path enters
// the gate once; entering it again while inside would mean waiting for itself.

package payments

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Limits of the waiting.
const (
	// maxConcurrentPayPalTransactions: completions and refunds that may hold a database
	// connection at the same time. Each one keeps its connection while it waits for the lock on
	// the event and then for PayPal (up to paypalCallTimeout); without a limit, many payers of one
	// event coming back at once would take every connection of the pool, and every other page
	// would wait. It stays well below the smallest pool (4 connections).
	maxConcurrentPayPalTransactions = 2
	// transactionSlotWait: how long a completion or refund waits for a free slot before it gives
	// up with ErrPayPalFailed (the payer is told that the ticker tries again, the orga to try again).
	// Waiting at the gate of a payment (paymentGates) ends after the same time.
	transactionSlotWait = paypalCallTimeout
	// unapprovedAnswerLifetime: how long the way back from PayPal does not ask again after PayPal
	// said that the payer has not approved the order.
	unapprovedAnswerLifetime = 3 * time.Second
)

// errTooManyTransactions: no slot for a completion or refund became free in time
// (transactionSlotWait). Wrapped in ErrPayPalFailed – nothing happened, trying again later works.
var errTooManyTransactions = errors.New("too many payment transactions at once")

// transactionSlots is a counting semaphore for the transactions that call PayPal while holding
// a database connection (completeBehindGate, Refund). They wait here, in the process, before they take a
// connection – so waiting payers do not empty the pool. The database locks stay the real
// protection; the slots only keep the waiting out of the pool.
type transactionSlots chan struct{}

// newTransactionSlots creates slots for count transactions at once.
func newTransactionSlots(count int) transactionSlots {
	return make(transactionSlots, count)
}

// acquire waits for a free slot for at most wait and returns the function that frees it again.
// errTooManyTransactions after wait, ctx.Err() when the request or the ticker ends first. Nil
// slots (a Service built in a unit test) do not limit anything.
func (slots transactionSlots) acquire(ctx context.Context, wait time.Duration) (func(), error) {
	if slots == nil {
		return func() {}, nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case slots <- struct{}{}:
		return func() { <-slots }, nil
	case <-timer.C:
		return nil, errTooManyTransactions
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// ---------- One at a time per payment ----------

// errPaymentBusy: something else worked on the payment for longer than the caller waits
// (transactionSlotWait). Wrapped in ErrPayPalFailed – nothing happened, trying again later works.
var errPaymentBusy = errors.New("the payment is busy")

// paymentGates let only one return, ticker or refund at a time work on a payment. The way back from
// PayPal needs no login and an unapproved order stays open, so without them anybody who knows one
// order could take every transaction slot with it, and no other payment would come through. Who
// waits here holds neither a slot nor a database connection. The row locks stay the real protection.
type paymentGates struct {
	now   func() time.Time
	mutex sync.Mutex
	gates map[int64]*paymentGate // by payment ID; see removeUnused
}

// paymentGate is the gate of one payment. userCount and unapprovedUntil are guarded by the mutex of
// paymentGates.
type paymentGate struct {
	occupied        chan struct{} // one place
	userCount       int           // who is inside or waits
	unapprovedUntil time.Time     // until then the answer "not approved" counts without asking again
}

// newPaymentGates creates the gates; now is the clock (time.Now outside of tests).
func newPaymentGates(now func() time.Time) *paymentGates {
	return &paymentGates{now: now, gates: map[int64]*paymentGate{}}
}

// gatePass is the place of a caller inside the gate of a payment, until leave.
type gatePass struct {
	gates *paymentGates
	gate  *paymentGate
}

// enter waits until nobody else works on the payment, for at most wait. errPaymentBusy after wait,
// ctx.Err() when the request ends first.
func (gates *paymentGates) enter(ctx context.Context, paymentID int64, wait time.Duration) (gatePass, error) {
	gate := gates.join(paymentID)
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case gate.occupied <- struct{}{}:
		return gatePass{gates: gates, gate: gate}, nil
	case <-timer.C:
		gates.part(gate)
		return gatePass{}, errPaymentBusy
	case <-ctx.Done():
		gates.part(gate)
		return gatePass{}, ctx.Err()
	}
}

// tryEnter enters without waiting; false if somebody works on the payment right now.
func (gates *paymentGates) tryEnter(paymentID int64) (gatePass, bool) {
	gate := gates.join(paymentID)
	select {
	case gate.occupied <- struct{}{}:
		return gatePass{gates: gates, gate: gate}, true
	default:
		gates.part(gate)
		return gatePass{}, false
	}
}

// join returns the gate of a payment and counts the caller as one of its users.
func (gates *paymentGates) join(paymentID int64) *paymentGate {
	gates.mutex.Lock()
	defer gates.mutex.Unlock()
	gates.removeUnused()
	gate := gates.gates[paymentID]
	if gate == nil {
		gate = &paymentGate{occupied: make(chan struct{}, 1)}
		gates.gates[paymentID] = gate
	}
	gate.userCount++
	return gate
}

// removeUnused forgets the gates that nobody uses and that remember nothing any more, so the map
// holds no more than the payments of the last seconds. The caller holds the mutex.
func (gates *paymentGates) removeUnused() {
	now := gates.now()
	for paymentID, gate := range gates.gates {
		if gate.userCount == 0 && !now.Before(gate.unapprovedUntil) {
			delete(gates.gates, paymentID)
		}
	}
}

// part ends the use of a gate that join counted.
func (gates *paymentGates) part(gate *paymentGate) {
	gates.mutex.Lock()
	defer gates.mutex.Unlock()
	gate.userCount--
}

// leave lets the next one in.
func (pass gatePass) leave() {
	<-pass.gate.occupied
	pass.gates.part(pass.gate)
}

// rememberUnapproved notes that PayPal just said the payer has not approved the order.
func (pass gatePass) rememberUnapproved() {
	pass.gates.mutex.Lock()
	defer pass.gates.mutex.Unlock()
	pass.gate.unapprovedUntil = pass.gates.now().Add(unapprovedAnswerLifetime)
}

// isKnownUnapproved reports whether PayPal said so within the last unapprovedAnswerLifetime.
func (pass gatePass) isKnownUnapproved() bool {
	pass.gates.mutex.Lock()
	defer pass.gates.mutex.Unlock()
	return pass.gates.now().Before(pass.gate.unapprovedUntil)
}

// enterGate waits at the gate of a payment (paymentGates) for whoever works on it; ErrPayPalFailed if that takes too long.
func (s *Service) enterGate(ctx context.Context, paymentID int64) (gatePass, error) {
	pass, err := s.paymentGates.enter(ctx, paymentID, transactionSlotWait)
	if err != nil {
		return gatePass{}, fmt.Errorf("%w: %w", ErrPayPalFailed, err)
	}
	return pass, nil
}

// takeTransactionSlot waits for a transaction slot (transactionSlots) and returns the function that frees it;
// ErrPayPalFailed if none becomes free in time. Whoever has to ask PayPal something first does that before.
func (s *Service) takeTransactionSlot(ctx context.Context) (release func(), err error) {
	release, err = s.transactionSlots.acquire(ctx, transactionSlotWait)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrPayPalFailed, err)
	}
	return release, nil
}
