package account

import (
	"context"
	"log/slog"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"respawn/internal/credentials"
	"respawn/internal/messages"
	"respawn/internal/ratelimit"
)

// Attempts for which no place for hashing was free (credentials.ErrBusy), see busyOutcome.

// TestBusyOutcome checks both conditions under which such an attempt counts.
func TestBusyOutcome(t *testing.T) {
	cutOff, cancel := context.WithCancel(t.Context())
	cancel()
	for _, testCase := range []struct {
		name           string
		ctx            context.Context
		mayAskKeycloak bool
		want           ratelimit.AttemptOutcome
	}{
		{"Keycloak on, visitor waits", t.Context(), true, ratelimit.AttemptBusy},
		{"Keycloak on, visitor gone", cutOff, true, ratelimit.AttemptNotCounted},
		{"only checked here, visitor waits", t.Context(), false, ratelimit.AttemptNotCounted},
		{"only checked here, visitor gone", cutOff, false, ratelimit.AttemptNotCounted},
	} {
		if got := busyOutcome(testCase.ctx, testCase.mayAskKeycloak); got != testCase.want {
			t.Errorf("%s: counts as %d, want %d", testCase.name, got, testCase.want)
		}
	}
}

// TestLoginGuardBusy checks the limit on a new and on a known device: a known one has attempts of its own and after them those of the network.
func TestLoginGuardBusy(t *testing.T) {
	const email, network = "lisa@example.org", "192.0.2.1"
	guard, _ := newTestLoginGuard()
	failBusy := func(name string, logIn func(*loginGuard, string, string, error) error, count int) {
		t.Helper()
		for number := range count {
			if err := logIn(guard, email, network, credentials.ErrBusy); err != credentials.ErrBusy {
				t.Fatalf("%s, attempt %d: %v, want %v", name, number+1, err, credentials.ErrBusy)
			}
		}
	}
	failBusy("new device", logInWith, maxBusyAnswers)
	checkLogin(t, "new device after the last one", guard, email, network, ratelimit.ErrTooManyBusy)
	checkLogin(t, "other network", guard, email, "192.0.2.2", nil)
	checkLogin(t, "other account", guard, "tom@example.org", network, nil)

	failBusy("known device in the blocked network", logInKnown, maxBusyAnswers)
	if err := logInKnown(guard, email, network, nil); err != ratelimit.ErrTooManyBusy {
		t.Errorf("known device after its own attempts, network blocked: %v, want %v", err, ratelimit.ErrTooManyBusy)
	}

	guard, _ = newTestLoginGuard()
	failBusy("known device, its own and those of the network", logInKnown, 2*maxBusyAnswers)
	if err := logInKnown(guard, email, network, nil); err != ratelimit.ErrTooManyBusy {
		t.Errorf("known device after both: %v, want %v", err, ratelimit.ErrTooManyBusy)
	}
}

// TestLoginGuardBusyWithoutKeycloak checks that nobody is locked out where a busy server gives nothing away.
func TestLoginGuardBusyWithoutKeycloak(t *testing.T) {
	guard, _ := newTestLoginGuard()
	for number := range maxBusyAnswers + 1 {
		err := guard.attempt(t.Context(), guardedLogin{email: "lisa@example.org", clientIP: "192.0.2.1"}, func() error { return credentials.ErrBusy })
		if err != credentials.ErrBusy {
			t.Fatalf("attempt %d: %v, want %v", number+1, err, credentials.ErrBusy)
		}
	}
}

// TestLoginGuardBusyHangUp checks that hanging up while the answer waits for the full second does not save the attempt.
func TestLoginGuardBusyHangUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		guard := newLoginGuard(loginAnswerStep, slog.New(slog.DiscardHandler))
		for range maxBusyAnswers {
			ctx, hangUp := context.WithTimeout(t.Context(), loginAnswerStep/2)
			_ = guard.attempt(ctx, loginOn("lisa@example.org", "192.0.2.1", false), func() error {
				time.Sleep(loginAnswerStep / 4)
				return credentials.ErrBusy
			})
			if ctx.Err() == nil {
				t.Fatal("answered before the visitor hung up")
			}
			hangUp()
		}
		checkLogin(t, "after the last one", guard, "lisa@example.org", "192.0.2.1", ratelimit.ErrTooManyBusy)
	})
}

// TestOwnPasswordBusy checks the same limit under "Mein Konto", for accounts whose password Keycloak checks, for others, and for somebody who does not wait for the answer.
func TestOwnPasswordBusy(t *testing.T) {
	attempts := newOwnPasswordAttempts()
	change := func(userID int64, asksKeycloak bool, result error) error {
		return countOwnPassword(t.Context(), attempts, userID, asksKeycloak, func() error { return result })
	}
	for number := range maxBusyAnswers {
		if err := change(1, true, credentials.ErrBusy); err != credentials.ErrBusy {
			t.Fatalf("attempt %d: %v, want %v", number+1, err, credentials.ErrBusy)
		}
	}
	if err := change(1, true, nil); err != ratelimit.ErrTooManyBusy {
		t.Errorf("after the last one: %v, want %v", err, ratelimit.ErrTooManyBusy)
	}
	for number := range maxBusyAnswers + 1 {
		if err := change(2, false, credentials.ErrBusy); err != credentials.ErrBusy {
			t.Fatalf("only checked here, attempt %d: %v, want %v", number+1, err, credentials.ErrBusy)
		}
	}
	cutOff, cancel := context.WithCancel(t.Context())
	cancel()
	for number := range maxBusyAnswers + 1 {
		if err := countOwnPassword(cutOff, attempts, 3, true, func() error { return credentials.ErrBusy }); err != credentials.ErrBusy {
			t.Fatalf("visitor gone, attempt %d: %v, want %v", number+1, err, credentials.ErrBusy)
		}
	}
}

// TestDescribeBusyBlock checks that this block has words of its own: nobody was told that they have mistyped something.
func TestDescribeBusyBlock(t *testing.T) {
	want := messages.Text("account.too_many_busy_attempts")
	if refusal := describeLoginError(ratelimit.ErrTooManyBusy, true); refusal.status != http.StatusTooManyRequests || refusal.message != want {
		t.Errorf("login: status %d, %q", refusal.status, refusal.message)
	}
	if message, status := describeOwnPasswordError(ratelimit.ErrTooManyBusy, false); status != http.StatusTooManyRequests || message != want {
		t.Errorf("current password: status %d, %q", status, message)
	}
}
