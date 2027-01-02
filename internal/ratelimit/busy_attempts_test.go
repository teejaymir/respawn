package ratelimit

import (
	"errors"
	"slices"
	"testing"
	"time"
)

// attemptTimes makes count attempts with the outcome and fails if one of them is refused.
func attemptTimes(t *testing.T, limiter *AttemptLimiter, keys AttemptKeys, outcome AttemptOutcome, count int) {
	t.Helper()
	for number := range count {
		if err := attemptWith(limiter, keys, outcome); err != nil {
			t.Fatalf("attempt %d of %d refused: %v", number+1, count, err)
		}
	}
}

// TestBusyLimit checks the limit for attempts without a result: exactly as many as allowed, per account, for the window, and never for the network.
func TestBusyLimit(t *testing.T) {
	currentTime := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	limiter := NewAttemptLimiter(5, time.Hour).LimitNetworks(3, 200).LimitBusy(15)
	limiter.busy.now = func() time.Time { return currentTime }
	lisa := AttemptKeys{Account: "lisa", Network: "192.0.2.1"}
	attemptTimes(t, limiter, lisa, AttemptBusy, 15)
	checkAttempt(t, "after 15 without a result", limiter, lisa, ErrTooManyBusy)
	checkAttempt(t, "another account in the same network", limiter, AttemptKeys{Account: "tom", Network: "192.0.2.1"}, nil)
	if ofAccount, ofNetwork := limiter.accounts.count("lisa"), limiter.networks.count("192.0.2.1"); ofAccount != 0 || ofNetwork != 0 {
		t.Errorf("%d failures of the account and %d of the network, want none", ofAccount, ofNetwork)
	}
	currentTime = currentTime.Add(time.Hour + time.Second)
	checkAttempt(t, "after the window", limiter, lisa, nil)
	checkNothingRunning(t, limiter)
}

// TestBusyWithoutLimit checks that AttemptBusy counts nothing without LimitBusy.
func TestBusyWithoutLimit(t *testing.T) {
	limiter, lisa := NewAttemptLimiter(2, time.Hour), AttemptKeys{Account: "lisa"}
	attemptTimes(t, limiter, lisa, AttemptBusy, 50)
	checkAttempt(t, "after 50 without a result", limiter, lisa, nil)
}

// TestBusyRunning checks that running attempts count as well: a burst must not get past the limit.
func TestBusyRunning(t *testing.T) {
	limiter, lisa := NewAttemptLimiter(5, time.Hour).LimitBusy(15), AttemptKeys{Account: "lisa"}
	attemptTimes(t, limiter, lisa, AttemptBusy, 12)
	whileRunning(t, limiter, lisa, 2, func() {
		checkAttempt(t, "12 without a result, 2 running", limiter, lisa, nil)
	})
	whileRunning(t, limiter, lisa, 3, func() {
		checkAttempt(t, "12 without a result, 3 running", limiter, lisa, ErrTooManyRunning)
	})
	attemptTimes(t, limiter, lisa, AttemptBusy, 3)
	checkAttempt(t, "15 without a result", limiter, lisa, ErrTooManyBusy)
	checkNothingRunning(t, limiter)
}

// TestBusyAndFailures checks that the two limits are not added up, that a success clears both, and which one is the reason if both are reached.
func TestBusyAndFailures(t *testing.T) {
	if !errors.Is(ErrTooManyBusy, ErrTooManyAttempts) || errors.Is(ErrTooManyBusy, ErrTooManyRunning) || errors.Is(ErrTooManyRunning, ErrTooManyBusy) {
		t.Error("ErrTooManyBusy must be an ErrTooManyAttempts and nothing else")
	}
	limiter, lisa := NewAttemptLimiter(5, time.Hour).LimitBusy(15), AttemptKeys{Account: "lisa"}
	for range 2 { // the second time only works if the success has cleared both
		attemptTimes(t, limiter, lisa, AttemptFailed, 4)
		attemptTimes(t, limiter, lisa, AttemptBusy, 14)
		checkAttempt(t, "4 failures and 14 without a result", limiter, lisa, nil)
		attemptTimes(t, limiter, lisa, AttemptSucceeded, 1)
	}
	// Failures come before the attempts without a result, those before the running ones
	whileRunning(t, limiter, lisa, 4, func() {
		for range 15 {
			limiter.busy.Record("lisa")
		}
		checkAttempt(t, "15 without a result, 4 running", limiter, lisa, ErrTooManyBusy)
		for range 5 {
			limiter.accounts.Record("lisa")
		}
		checkAttempt(t, "5 failures as well", limiter, lisa, ErrTooManyAttempts)
	})
}

// TestBusyBlock checks that the block is reported once and shown with its own name, and that lifting it leaves the failures, and the other way round.
func TestBusyBlock(t *testing.T) {
	registry := NewRegistry()
	var reports []LimiterName
	registry.SetBlockListener(func(limiter LimiterName, _ Subject, _ time.Time) { reports = append(reports, limiter) })
	limiter := NewAttemptLimiter(2, time.Hour).LimitBusy(3)
	registry.Register(limiter.AccountLimiter(LimiterAccountPassword, DescribeUser), limiter.BusyLimiter(LimiterAccountPasswordBusy, DescribeUser))
	lisa := AttemptKeys{Account: UserKey(7)}
	unblock := func(name LimiterName) {
		t.Helper()
		blocks := registry.Blocks()
		position := slices.IndexFunc(blocks, func(block Block) bool { return block.Limiter == name })
		if position < 0 || blocks[position].Subject != (Subject{UserID: 7}) {
			t.Fatalf("blocks = %+v, want one of %s", blocks, name)
		}
		registry.Unblock(blocks[position].ID)
	}

	attemptTimes(t, limiter, lisa, AttemptFailed, 1)
	attemptTimes(t, limiter, lisa, AttemptBusy, 2)
	if len(reports) != 0 {
		t.Errorf("reports %q below the limit", reports)
	}
	attemptTimes(t, limiter, lisa, AttemptBusy, 1)
	checkAttempt(t, "3 without a result", limiter, lisa, ErrTooManyBusy)
	if !slices.Equal(reports, []LimiterName{LimiterAccountPasswordBusy}) {
		t.Errorf("reports %q, want one", reports)
	}
	unblock(LimiterAccountPasswordBusy)
	checkAttempt(t, "lifted", limiter, lisa, nil)

	attemptTimes(t, limiter, lisa, AttemptBusy, 2)
	attemptTimes(t, limiter, lisa, AttemptFailed, 1) // the second one: the first still counts
	checkAttempt(t, "2 failures", limiter, lisa, ErrTooManyAttempts)
	unblock(LimiterAccountPassword)
	attemptTimes(t, limiter, lisa, AttemptBusy, 1)
	checkAttempt(t, "the attempts without a result still counted", limiter, lisa, ErrTooManyBusy)
}
