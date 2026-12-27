package ratelimit

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// ---------- Helpers ----------

// errWrongPassword and errUnavailable stand for the errors of a check.
var (
	errWrongPassword = errors.New("wrong password")
	errUnavailable   = errors.New("other system unreachable")
)

// attemptWith makes an attempt whose check ends at once with the outcome.
func attemptWith(limiter *AttemptLimiter, keys AttemptKeys, outcome AttemptOutcome) error {
	return limiter.Attempt(keys, func() (AttemptOutcome, error) { return outcome, nil })
}

// whileRunning calls action while count attempts with the keys are running. All of them end uncounted.
func whileRunning(t *testing.T, limiter *AttemptLimiter, keys AttemptKeys, count int, action func()) {
	t.Helper()
	if count == 0 {
		action()
		return
	}
	err := limiter.Attempt(keys, func() (AttemptOutcome, error) {
		whileRunning(t, limiter, keys, count-1, action)
		return AttemptNotCounted, nil
	})
	if err != nil {
		t.Fatalf("%d attempts missing: %v", count, err)
	}
}

// checkAttempt makes an uncounted attempt and compares its error exactly, because ErrTooManyRunning is an
// ErrTooManyAttempts as well; it also checks that a refused one was not checked.
func checkAttempt(t *testing.T, name string, limiter *AttemptLimiter, keys AttemptKeys, want error) {
	t.Helper()
	isChecked := false
	err := limiter.Attempt(keys, func() (AttemptOutcome, error) {
		isChecked = true
		return AttemptNotCounted, nil
	})
	if err != want || isChecked != (want == nil) {
		t.Errorf("%s: error %v (password checked: %v), want %v", name, err, isChecked, want)
	}
}

// checkNothingRunning checks that no counter of running attempts keeps anything.
func checkNothingRunning(t *testing.T, limiter *AttemptLimiter) {
	t.Helper()
	if len(limiter.runningPerAccount) != 0 || len(limiter.runningPerNetwork) != 0 {
		t.Errorf("running attempts left: %v per account, %v per network", limiter.runningPerAccount, limiter.runningPerNetwork)
	}
}

// ---------- Limits ----------

// TestAttemptFailuresAndRunning checks that failures and running attempts of an account add up to the
// limit, that a refused attempt takes no place, and that the place of an ended one is free again.
func TestAttemptFailuresAndRunning(t *testing.T) {
	limiter := NewAttemptLimiter(5, time.Hour)
	lisa, other := AttemptKeys{Account: "lisa"}, AttemptKeys{Account: "other"}
	for range 3 {
		attemptWith(limiter, lisa, AttemptFailed)
	}
	whileRunning(t, limiter, lisa, 1, func() {
		checkAttempt(t, "3 failures, 1 running", limiter, lisa, nil)
	})
	whileRunning(t, limiter, lisa, 2, func() {
		for range 3 {
			checkAttempt(t, "3 failures, 2 running", limiter, lisa, ErrTooManyRunning)
		}
		checkAttempt(t, "another account", limiter, other, nil)
	})
	checkAttempt(t, "3 failures, none running any more", limiter, lisa, nil)
	attemptWith(limiter, lisa, AttemptFailed)
	attemptWith(limiter, lisa, AttemptFailed)
	checkAttempt(t, "5 failures", limiter, lisa, ErrTooManyAttempts)
	checkNothingRunning(t, limiter)
}

// TestAttemptNetworkLimits checks that failures and running attempts of a network have separate limits,
// and that the network counts over all accounts.
func TestAttemptNetworkLimits(t *testing.T) {
	keysOf := func(account int) AttemptKeys {
		return AttemptKeys{Account: fmt.Sprint(account), Network: "192.0.2.1"}
	}
	limiter := NewAttemptLimiter(5, time.Hour).LimitNetworks(3, 4)

	// 1. Two failures and three running attempts together exceed neither limit; the fifth running does
	attemptWith(limiter, keysOf(1), AttemptFailed)
	attemptWith(limiter, keysOf(2), AttemptFailed)
	whileRunning(t, limiter, keysOf(3), 3, func() {
		checkAttempt(t, "2 failures, 3 running", limiter, keysOf(4), nil)
		whileRunning(t, limiter, keysOf(4), 1, func() {
			checkAttempt(t, "4 running", limiter, keysOf(5), ErrTooManyRunning)
			checkAttempt(t, "4 running elsewhere", limiter, AttemptKeys{Account: "5", Network: "192.0.2.2"}, nil)
		})
	})

	// 2. The third failure blocks the network for every account
	attemptWith(limiter, keysOf(6), AttemptFailed)
	checkAttempt(t, "3 failures", limiter, keysOf(7), ErrTooManyAttempts)
	checkAttempt(t, "3 failures elsewhere", limiter, AttemptKeys{Account: "7", Network: "192.0.2.2"}, nil)
	checkNothingRunning(t, limiter)
}

// TestAttemptRefusedOccupiesNothing checks that an attempt one counter refuses leaves the other as it was.
func TestAttemptRefusedOccupiesNothing(t *testing.T) {
	// 1. The network refuses: the account keeps all its places
	limiter := NewAttemptLimiter(2, time.Hour).LimitNetworks(50, 1)
	full, free := AttemptKeys{Account: "lisa", Network: "full"}, AttemptKeys{Account: "lisa", Network: "free"}
	whileRunning(t, limiter, AttemptKeys{Account: "other", Network: "full"}, 1, func() {
		for range 5 {
			checkAttempt(t, "network full", limiter, full, ErrTooManyRunning)
		}
		if running := limiter.runningPerAccount["lisa"]; running != 0 {
			t.Errorf("%d places of the account taken by refused attempts", running)
		}
		whileRunning(t, limiter, free, 1, func() {})
	})

	// 2. The account refuses: the network keeps all its places
	limiter = NewAttemptLimiter(1, time.Hour).LimitNetworks(50, 2)
	attemptWith(limiter, full, AttemptFailedForAccountOnly)
	for range 5 {
		checkAttempt(t, "account blocked", limiter, full, ErrTooManyAttempts)
	}
	checkNothingRunning(t, limiter)
}

// TestAttemptRefusalReason checks that failures are the reason as soon as they suffice alone, on
// whichever side, and that a refusal because of running attempts counts as too many attempts as well.
func TestAttemptRefusalReason(t *testing.T) {
	if !errors.Is(ErrTooManyRunning, ErrTooManyAttempts) || errors.Is(ErrTooManyAttempts, ErrTooManyRunning) {
		t.Error("ErrTooManyRunning must be an ErrTooManyAttempts, not the other way round")
	}

	// 1. The account has too many failures, the network too many running attempts
	limiter := NewAttemptLimiter(2, time.Hour).LimitNetworks(3, 1)
	lisa := AttemptKeys{Account: "lisa", Network: "192.0.2.1"}
	attemptWith(limiter, lisa, AttemptFailed)
	attemptWith(limiter, lisa, AttemptFailed)
	whileRunning(t, limiter, AttemptKeys{Account: "other", Network: "192.0.2.1"}, 1, func() {
		checkAttempt(t, "account failed, network running", limiter, lisa, ErrTooManyAttempts)
		checkAttempt(t, "network running only", limiter, AttemptKeys{Account: "third", Network: "192.0.2.1"}, ErrTooManyRunning)
	})

	// 2. The network has too many failures, the account too many running attempts
	limiter = NewAttemptLimiter(2, time.Hour).LimitNetworks(1, 200)
	guest := AttemptKeys{Account: "guest", Network: "192.0.2.2"}
	attemptWith(limiter, AttemptKeys{Account: "other", Network: "192.0.2.1"}, AttemptFailed)
	whileRunning(t, limiter, guest, 2, func() {
		checkAttempt(t, "account running, network failed", limiter, AttemptKeys{Account: "guest", Network: "192.0.2.1"}, ErrTooManyAttempts)
		checkAttempt(t, "account running only", limiter, guest, ErrTooManyRunning)
	})
}

// TestAttemptClock checks that a failure counts from the end of its attempt, that failures run out while
// an attempt is running, and that a running attempt never does.
func TestAttemptClock(t *testing.T) {
	currentTime := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	newLimiter := func() *AttemptLimiter {
		limiter := NewAttemptLimiter(2, time.Hour).LimitNetworks(1, 200)
		limiter.accounts.now = func() time.Time { return currentTime }
		limiter.networks.now = limiter.accounts.now
		return limiter
	}
	lisa := AttemptKeys{Account: "lisa", Network: "192.0.2.1"}

	// 1. The check takes ten minutes: the hour begins after them, for account and network
	limiter := newLimiter()
	_ = limiter.Attempt(lisa, func() (AttemptOutcome, error) {
		currentTime = currentTime.Add(10 * time.Minute)
		return AttemptFailed, errWrongPassword
	})
	currentTime = currentTime.Add(time.Hour)
	if ofAccount := limiter.accounts.count("lisa"); ofAccount != 1 {
		t.Errorf("%d failures of the account an hour after the end of the check, want 1", ofAccount)
	}
	checkAttempt(t, "an hour after the end", limiter, lisa, ErrTooManyAttempts)
	currentTime = currentTime.Add(time.Second)
	if ofAccount := limiter.accounts.count("lisa"); ofAccount != 0 {
		t.Errorf("%d failures of the account after the window, want 0", ofAccount)
	}
	checkAttempt(t, "after the window", limiter, lisa, nil)

	// 2. The failure runs out while another attempt is running, the running one stays
	limiter = newLimiter()
	attemptWith(limiter, lisa, AttemptFailedForAccountOnly)
	whileRunning(t, limiter, lisa, 1, func() {
		checkAttempt(t, "1 failure, 1 running", limiter, lisa, ErrTooManyRunning)
		currentTime = currentTime.Add(time.Hour + time.Second)
		whileRunning(t, limiter, lisa, 1, func() {
			currentTime = currentTime.Add(24 * time.Hour)
			checkAttempt(t, "2 running for a day", limiter, lisa, ErrTooManyRunning)
		})
	})
	checkNothingRunning(t, limiter)
}

// ---------- Outcomes ----------

// TestAttemptOutcomes checks what each outcome does to the failures of account and network, whatever
// error the check returns, and that the caller gets that error.
func TestAttemptOutcomes(t *testing.T) {
	cases := []struct {
		name                          string
		outcome                       AttemptOutcome
		err                           error
		wantOfAccount, wantOfNetworks int // failures afterwards, 2 each before
	}{
		{"wrong password", AttemptFailed, errWrongPassword, 3, 3},
		{"unknown address while Keycloak is down", AttemptFailedForAccountOnly, errWrongPassword, 3, 2},
		{"not checked", AttemptNotCounted, errUnavailable, 2, 2},
		{"right password", AttemptSucceeded, nil, 0, 2},
		{"right password, but the change failed", AttemptSucceeded, errUnavailable, 0, 2},
	}
	for _, testCase := range cases {
		limiter := NewAttemptLimiter(5, time.Hour).LimitNetworks(50, 200)
		keys := AttemptKeys{Account: "lisa", Network: "192.0.2.1"}
		attemptWith(limiter, keys, AttemptFailed)
		attemptWith(limiter, keys, AttemptFailed)
		err := limiter.Attempt(keys, func() (AttemptOutcome, error) { return testCase.outcome, testCase.err })
		if err != testCase.err {
			t.Errorf("%s: error %v, want %v", testCase.name, err, testCase.err)
		}
		if ofAccount, ofNetwork := limiter.accounts.count("lisa"), limiter.networks.count("192.0.2.1"); ofAccount != testCase.wantOfAccount || ofNetwork != testCase.wantOfNetworks {
			t.Errorf("%s: %d failures of the account, %d of the network, want %d and %d",
				testCase.name, ofAccount, ofNetwork, testCase.wantOfAccount, testCase.wantOfNetworks)
		}
		checkNothingRunning(t, limiter)
	}
}

// TestAttemptSuccessKeepsRunning checks that a success clears the failures of the account but not the
// attempts of others that are still running: with them an attacker could otherwise start over.
func TestAttemptSuccessKeepsRunning(t *testing.T) {
	limiter := NewAttemptLimiter(5, time.Hour)
	lisa := AttemptKeys{Account: "lisa"}
	attemptWith(limiter, lisa, AttemptFailed)
	whileRunning(t, limiter, lisa, 3, func() {
		attemptWith(limiter, lisa, AttemptSucceeded)
		whileRunning(t, limiter, lisa, 2, func() {
			checkAttempt(t, "5 running after a success", limiter, lisa, ErrTooManyRunning)
		})
	})
	checkNothingRunning(t, limiter)
}

// TestAttemptPanic checks that a check that panics frees its places, counts nothing, and that the panic
// goes on to the caller.
func TestAttemptPanic(t *testing.T) {
	limiter := NewAttemptLimiter(1, time.Hour).LimitNetworks(1, 1)
	keys := AttemptKeys{Account: "lisa", Network: "192.0.2.1"}
	func() {
		defer func() {
			if recovered := recover(); recovered != "broken" {
				t.Errorf("recovered %v, want the panic of the check", recovered)
			}
		}()
		_ = limiter.Attempt(keys, func() (AttemptOutcome, error) { panic("broken") })
	}()
	checkNothingRunning(t, limiter)
	checkAttempt(t, "after a panic", limiter, keys, nil)
}

// ---------- Blocks ----------

// TestAttemptBlocks checks that exactly the failure that reaches a limit is reported, that a refusal
// because of running attempts is not, and that a block can be lifted through the registry.
func TestAttemptBlocks(t *testing.T) {
	registry := NewRegistry()
	var reports []string
	registry.SetBlockListener(func(limiter LimiterName, subject Subject, _ time.Time) {
		reports = append(reports, fmt.Sprintf("%s user=%d network=%s", limiter, subject.UserID, subject.ClientNetwork))
	})
	limiter := NewAttemptLimiter(2, time.Hour).LimitNetworks(3, 200)
	registry.Register(limiter.AccountLimiter(LimiterAccountPassword, DescribeUser), limiter.NetworkLimiter(LimiterLoginPerNetwork))
	lisa := AttemptKeys{Account: UserKey(7), Network: "192.0.2.1"}
	checkReports := func(name string, want ...string) {
		t.Helper()
		if !slices.Equal(reports, want) {
			t.Errorf("%s: reports %q, want %q", name, reports, want)
		}
	}

	// 1. Refused because of running attempts: neither a report nor a block on the page
	whileRunning(t, limiter, lisa, 2, func() {
		checkAttempt(t, "2 running", limiter, lisa, ErrTooManyRunning)
		if blocks := registry.Blocks(); len(blocks) != 0 {
			t.Errorf("running attempts show as blocks: %+v", blocks)
		}
	})
	checkReports("running attempts")

	// 2. The failure that reaches the limit is reported once, refusals afterwards are not
	attemptWith(limiter, lisa, AttemptFailed)
	checkReports("below the limit")
	attemptWith(limiter, lisa, AttemptFailed)
	attemptWith(limiter, lisa, AttemptFailed)
	checkReports("account blocked", "account_password user=7 network=")
	attemptWith(limiter, AttemptKeys{Account: UserKey(8), Network: "192.0.2.1"}, AttemptFailed)
	checkReports("network blocked", "account_password user=7 network=", "login_per_network user=0 network=192.0.2.1")

	// 3. Lifting the block of the account leaves the one of the network
	blocks := registry.Blocks()
	position := slices.IndexFunc(blocks, func(block Block) bool { return block.Limiter == LimiterAccountPassword })
	if len(blocks) != 2 || position < 0 || blocks[position].Subject != (Subject{UserID: 7}) || blocks[position].Count != 2 {
		t.Fatalf("blocks = %+v, want one of account 7 with 2 failures and one of the network", blocks)
	}
	registry.Unblock(blocks[position].ID)
	checkAttempt(t, "account lifted, network still blocked", limiter, lisa, ErrTooManyAttempts)
	checkAttempt(t, "account lifted, another network", limiter, AttemptKeys{Account: UserKey(7), Network: "192.0.2.2"}, nil)
}

// TestAttemptListenerHoldsNobodyUp checks that the limiter is free while the listener stores the
// incident, and that the attempt it is about has already ended.
func TestAttemptListenerHoldsNobodyUp(t *testing.T) {
	limiter := NewAttemptLimiter(1, time.Hour).LimitNetworks(50, 1)
	reportCount := 0
	limiter.accounts.SetBlockListener(func(string, time.Time) {
		reportCount++
		// Would wait forever for the lock, or be refused by the network, if the attempt had not ended
		checkAttempt(t, "another account during the report", limiter, AttemptKeys{Account: "other", Network: "192.0.2.1"}, nil)
	})
	attemptWith(limiter, AttemptKeys{Account: "lisa", Network: "192.0.2.1"}, AttemptFailed)
	if reportCount != 1 {
		t.Errorf("%d reports, want 1", reportCount)
	}
}

// ---------- Parallel ----------

// TestAttemptParallelGuesses checks that no burst of wrong passwords gets more than the limit checked,
// and that it is one block. The checks end only when every guess is either being checked or refused, so
// they all overlap.
func TestAttemptParallelGuesses(t *testing.T) {
	limiter := NewAttemptLimiter(5, time.Hour).LimitNetworks(50, 200)
	var checkedCount, refusedCount, reportCount atomic.Int64
	limiter.accounts.SetBlockListener(func(string, time.Time) { reportCount.Add(1) })
	var decided, guesses sync.WaitGroup
	decided.Add(500)
	allDecided := make(chan struct{})
	for range 500 {
		guesses.Go(func() {
			err := limiter.Attempt(AttemptKeys{Account: "lisa", Network: "192.0.2.1"}, func() (AttemptOutcome, error) {
				checkedCount.Add(1)
				decided.Done()
				<-allDecided
				return AttemptFailed, errWrongPassword
			})
			if errors.Is(err, ErrTooManyAttempts) {
				decided.Done()
			}
			if errors.Is(err, ErrTooManyRunning) {
				refusedCount.Add(1)
			}
		})
	}
	decided.Wait()
	close(allDecided)
	guesses.Wait()
	if checkedCount.Load() != 5 || refusedCount.Load() != 495 || reportCount.Load() != 1 {
		t.Errorf("%d checked, %d refused, %d blocks, want 5, 495 and 1", checkedCount.Load(), refusedCount.Load(), reportCount.Load())
	}
	checkNothingRunning(t, limiter)
}

// TestAttemptParallelHall checks that 200 people behind one connection can log in at the same moment, and
// that the next one is refused only as long as all of them are being checked.
func TestAttemptParallelHall(t *testing.T) {
	const people = 200
	limiter := NewAttemptLimiter(5, time.Hour).LimitNetworks(50, people)
	keysOf := func(person int) AttemptKeys {
		return AttemptKeys{Account: fmt.Sprint(person), Network: "192.0.2.1"}
	}
	var arrived, logins sync.WaitGroup
	arrived.Add(people)
	letThrough := make(chan struct{})
	var refusedCount atomic.Int64
	for person := range people {
		logins.Go(func() {
			err := limiter.Attempt(keysOf(person), func() (AttemptOutcome, error) {
				arrived.Done()
				<-letThrough
				return AttemptSucceeded, nil
			})
			if err != nil {
				refusedCount.Add(1)
				arrived.Done()
			}
		})
	}
	arrived.Wait()
	checkAttempt(t, "one more while all are being checked", limiter, keysOf(people), ErrTooManyRunning)
	close(letThrough)
	logins.Wait()
	if refusedCount.Load() != 0 {
		t.Errorf("%d of %d people refused", refusedCount.Load(), people)
	}
	checkAttempt(t, "one more afterwards", limiter, keysOf(people), nil)
	checkNothingRunning(t, limiter)
}

// ---------- Keys ----------

// TestUserKey checks that the key of an account leads back to it and a foreign key to nobody.
func TestUserKey(t *testing.T) {
	if subject := DescribeUser(UserKey(42)); subject != (Subject{UserID: 42}) {
		t.Errorf("DescribeUser(UserKey(42)) = %+v", subject)
	}
	if subject := DescribeUser("192.0.2.1"); subject != (Subject{}) {
		t.Errorf("DescribeUser of a foreign key = %+v, want nobody", subject)
	}
}
