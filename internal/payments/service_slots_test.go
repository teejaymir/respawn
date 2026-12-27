package payments

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

// mustEnter enters the gate of a payment that nobody uses.
func mustEnter(t *testing.T, gates *paymentGates, paymentID int64) gatePass {
	t.Helper()
	pass, isFree := gates.tryEnter(paymentID)
	if !isFree {
		t.Fatalf("gate of payment %d is busy", paymentID)
	}
	return pass
}

// TestPaymentGatesOnePerPayment checks that a second caller waits for the first one of the same
// payment, that the ticker does not wait, and that another payment is not held up.
func TestPaymentGatesOnePerPayment(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gates := newPaymentGates(time.Now)
		firstPass := mustEnter(t, gates, 1)
		if _, isFree := gates.tryEnter(1); isFree {
			t.Error("the ticker entered a busy gate")
		}
		mustEnter(t, gates, 2).leave()

		hasEntered := false
		go func() {
			secondPass, err := gates.enter(t.Context(), 1, time.Minute)
			if err != nil {
				t.Errorf("second caller: %v", err)
				return
			}
			hasEntered = true
			secondPass.leave()
		}()
		synctest.Wait()
		if hasEntered {
			t.Error("two callers inside the gate of one payment")
		}
		firstPass.leave()
		synctest.Wait()
		if !hasEntered {
			t.Error("the waiting caller did not enter after the first one left")
		}
	})
}

// TestPaymentGatesWaitEnds checks that waiting ends with errPaymentBusy after exactly the given time
// and with the context when the request ends first, and that neither keeps the gate in use.
func TestPaymentGatesWaitEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gates := newPaymentGates(time.Now)
		pass := mustEnter(t, gates, 1)

		startedAt := time.Now()
		if _, err := gates.enter(t.Context(), 1, transactionSlotWait); !errors.Is(err, errPaymentBusy) {
			t.Errorf("busy gate: error %v, want errPaymentBusy", err)
		}
		if waited := time.Since(startedAt); waited != transactionSlotWait {
			t.Errorf("waited %s, want %s", waited, transactionSlotWait)
		}

		requestContext, cancel := context.WithCancel(t.Context())
		time.AfterFunc(time.Second, cancel)
		startedAt = time.Now()
		if _, err := gates.enter(requestContext, 1, transactionSlotWait); !errors.Is(err, context.Canceled) {
			t.Errorf("cancelled request: error %v, want context.Canceled", err)
		}
		if waited := time.Since(startedAt); waited != time.Second {
			t.Errorf("cancelled request waited %s, want 1s", waited)
		}

		if userCount := gates.gates[1].userCount; userCount != 1 {
			t.Errorf("%d users of the gate, want only the one inside", userCount)
		}
		pass.leave()
		mustEnter(t, gates, 1).leave()
	})
}

// TestPaymentGatesRememberUnapproved checks that "not approved" counts for unapprovedAnswerLifetime,
// also for the next caller, and only for this payment.
func TestPaymentGatesRememberUnapproved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gates := newPaymentGates(time.Now)
		pass := mustEnter(t, gates, 1)
		if pass.isKnownUnapproved() {
			t.Error("a new gate already knows an answer")
		}
		pass.rememberUnapproved()
		pass.leave()

		time.Sleep(unapprovedAnswerLifetime - time.Millisecond)
		pass = mustEnter(t, gates, 1)
		if !pass.isKnownUnapproved() {
			t.Error("the answer is forgotten too early")
		}
		pass.leave()
		otherPass := mustEnter(t, gates, 2)
		if otherPass.isKnownUnapproved() {
			t.Error("the answer counts for another payment")
		}
		otherPass.leave()

		time.Sleep(time.Millisecond)
		pass = mustEnter(t, gates, 1)
		if pass.isKnownUnapproved() {
			t.Error("the answer still counts after its lifetime")
		}
		pass.leave()
	})
}

// TestPaymentGatesRemoveUnused checks that the map does not grow: entering any gate removes those
// that nobody uses and that remember nothing, and only those.
func TestPaymentGatesRemoveUnused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gates := newPaymentGates(time.Now)
		for paymentID := range int64(100) {
			mustEnter(t, gates, paymentID).leave()
		}
		if len(gates.gates) != 1 {
			t.Errorf("%d gates after 100 payments one after the other, want 1", len(gates.gates))
		}

		unapprovedPass := mustEnter(t, gates, 1)
		unapprovedPass.rememberUnapproved()
		unapprovedPass.leave()
		busyPass := mustEnter(t, gates, 2)
		mustEnter(t, gates, 3).leave()
		if gates.gates[1] == nil || gates.gates[2] == nil || len(gates.gates) != 3 {
			t.Errorf("%d gates, want the remembering, the busy and the new one", len(gates.gates))
		}

		time.Sleep(unapprovedAnswerLifetime)
		mustEnter(t, gates, 4).leave()
		if gates.gates[1] != nil || gates.gates[2] == nil || len(gates.gates) != 2 {
			t.Errorf("%d gates after the lifetime, want the busy and the new one", len(gates.gates))
		}
		busyPass.leave()
	})
}
