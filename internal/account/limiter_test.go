package account

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"respawn/internal/auth"
	"respawn/internal/credentials"
	"respawn/internal/ratelimit"
)

// newTestLoginGuard returns a guard and the log it writes to.
func newTestLoginGuard() (*loginGuard, *bytes.Buffer) {
	logged := &bytes.Buffer{}
	return newLoginGuard(slog.New(slog.NewTextHandler(logged, nil))), logged
}

// logInWith attempts a login that ends with result and returns what the guard answers.
func logInWith(guard *loginGuard, email, clientIP string, result error) error {
	return guard.attempt(email, clientIP, func() error { return result })
}

// failLogins attempts count logins with a wrong password.
func failLogins(t *testing.T, guard *loginGuard, count int, email, clientIP string) {
	t.Helper()
	for number := range count {
		if err := logInWith(guard, email, clientIP, credentials.ErrInvalidCredentials); !errors.Is(err, credentials.ErrInvalidCredentials) {
			t.Fatalf("failure %d of %s from %s: %v, want it to be checked", number+1, email, clientIP, err)
		}
	}
}

// checkLogin attempts a login with the right password and compares the answer; nil means it went through.
func checkLogin(t *testing.T, name string, guard *loginGuard, email, clientIP string, want error) {
	t.Helper()
	if err := logInWith(guard, email, clientIP, nil); err != want {
		t.Errorf("%s: %v, want %v", name, err, want)
	}
}

// TestLoginGuardPerAccount checks the small limit per e-mail and client address: it locks
// only that combination, ignores the case of the address and is cleared by a successful login.
func TestLoginGuardPerAccount(t *testing.T) {
	guard, _ := newTestLoginGuard()
	failLogins(t, guard, maxLoginFailuresPerAccount-1, "Lisa@example.org", "192.0.2.1")
	checkLogin(t, "below the limit", guard, "lisa@example.org", "192.0.2.1", nil)
	failLogins(t, guard, maxLoginFailuresPerAccount, "Lisa@example.org", "192.0.2.1") // the success cleared the first ones
	checkLogin(t, "at the limit, other case", guard, "lisa@example.org", "192.0.2.1", ratelimit.ErrTooManyAttempts)
	checkLogin(t, "other client address", guard, "lisa@example.org", "192.0.2.2", nil)
	checkLogin(t, "other account", guard, "other@example.org", "192.0.2.1", nil)
}

// TestLoginGuardPerNetwork checks the larger limit per client address alone: many accounts
// with one failure each lock the address, a successful login does not clear it.
func TestLoginGuardPerNetwork(t *testing.T) {
	guard, _ := newTestLoginGuard()
	for number := range maxLoginFailuresPerNetwork {
		if number == maxLoginFailuresPerNetwork-1 {
			checkLogin(t, "below the limit", guard, "fresh@example.org", "198.51.100.7", nil)
		}
		failLogins(t, guard, 1, fmt.Sprintf("user%d@example.org", number), "198.51.100.7")
	}
	checkLogin(t, "at the limit", guard, "fresh@example.org", "198.51.100.7", ratelimit.ErrTooManyAttempts)
	checkLogin(t, "other client address", guard, "fresh@example.org", "198.51.100.8", nil)
}

// TestLoginGuardIPv6Network checks that all addresses of one IPv6 /64 network share their
// counters, while another /64 does not.
func TestLoginGuardIPv6Network(t *testing.T) {
	guard, _ := newTestLoginGuard()
	failLogins(t, guard, 2, "lisa@example.org", "2001:db8:1:2::1")
	failLogins(t, guard, maxLoginFailuresPerAccount-2, "lisa@example.org", "2001:db8:1:2:ffff:ffff:ffff:fffe")
	checkLogin(t, "same /64", guard, "lisa@example.org", "2001:db8:1:2::abcd", ratelimit.ErrTooManyAttempts)
	checkLogin(t, "other /64", guard, "lisa@example.org", "2001:db8:1:3::1", nil)
}

// TestLoginOutcome checks how every error of a login counts. During an outage of Keycloak an unknown
// address counts for itself, but never for the network.
func TestLoginOutcome(t *testing.T) {
	for _, testCase := range []struct {
		err  error
		want ratelimit.AttemptOutcome
	}{
		{nil, ratelimit.AttemptSucceeded},
		{credentials.ErrInvalidCredentials, ratelimit.AttemptFailed},
		{credentials.ErrIncompleteIdentity, ratelimit.AttemptFailed},
		{auth.ErrNotFound, ratelimit.AttemptFailed},
		{credentials.ErrUnknownDuringOutage, ratelimit.AttemptFailedForAccountOnly},
		{credentials.ErrUserInactive, ratelimit.AttemptNotCounted},
		{credentials.ErrEmailNotConfirmed, ratelimit.AttemptNotCounted},
		{credentials.ErrUnavailable, ratelimit.AttemptNotCounted},
		{credentials.ErrBusy, ratelimit.AttemptNotCounted},
		{errors.New("database gone"), ratelimit.AttemptNotCounted},
	} {
		if got := loginOutcome(testCase.err); got != testCase.want {
			t.Errorf("%v counts as %d, want %d", testCase.err, got, testCase.want)
		}
	}
}

// TestLoginGuardCrowded checks the refusal while too many logins are being checked: it is no block, and the
// log names the network once, never the typed address.
func TestLoginGuardCrowded(t *testing.T) {
	guard, logged := newTestLoginGuard()
	failLogins(t, guard, maxLoginFailuresPerAccount-1, "lisa@example.org", "192.0.2.1")
	err := guard.attempt("lisa@example.org", "192.0.2.1", func() error {
		for range 3 {
			checkLogin(t, "while the last allowed one is being checked", guard, "lisa@example.org", "192.0.2.1", ratelimit.ErrTooManyRunning)
		}
		return credentials.ErrUnavailable
	})
	if !errors.Is(err, credentials.ErrUnavailable) {
		t.Errorf("first login: %v, want ErrUnavailable", err)
	}
	checkLogin(t, "afterwards", guard, "lisa@example.org", "192.0.2.1", nil)
	if warnings := strings.Count(logged.String(), `msg="too many logins at the same time" client=192.0.2.1`); warnings != 1 {
		t.Errorf("%d warnings, want 1:\n%s", warnings, logged)
	}
	if strings.Contains(logged.String(), "lisa") {
		t.Errorf("the log names the typed address:\n%s", logged)
	}
}

// TestLoginGuardOutage checks the counter for an outage of Keycloak: with ever new unknown addresses a network
// is refused before anything is checked, others are not, and it ends soon after the outage.
func TestLoginGuardOutage(t *testing.T) {
	const flooding, other = "192.0.2.1", "192.0.2.2"
	guard, _ := newTestLoginGuard()
	currentTime := time.Now()
	guard.now = func() time.Time { return currentTime }
	failUnknown := func(number int) error {
		return logInWith(guard, fmt.Sprintf("unknown%d@example.org", number), flooding, credentials.ErrUnknownDuringOutage)
	}
	for number := range maxOutageLoginsPerNetwork {
		if err := failUnknown(number); !errors.Is(err, credentials.ErrUnknownDuringOutage) {
			t.Fatalf("unknown address %d: %v, want it to be checked", number+1, err)
		}
	}
	checkLogin(t, "after 300 during the outage", guard, "lisa@example.org", flooding, ratelimit.ErrTooManyAttempts)
	checkLogin(t, "other network", guard, "lisa@example.org", other, nil)

	// Somebody else runs into the outage: it goes on
	currentTime = currentTime.Add(outageMemory - time.Second)
	if err := logInWith(guard, "unknown@example.org", other, credentials.ErrUnknownDuringOutage); !errors.Is(err, credentials.ErrUnknownDuringOutage) {
		t.Fatalf("unknown address from another network: %v, want it to be checked", err)
	}
	currentTime = currentTime.Add(outageMemory - time.Second)
	checkLogin(t, "still during the outage", guard, "lisa@example.org", flooding, ratelimit.ErrTooManyAttempts)

	// No sign of an outage for a minute: free, although the window still knows the 300
	currentTime = currentTime.Add(time.Second)
	checkLogin(t, "a minute after the outage", guard, "lisa@example.org", flooding, nil)
	if err := failUnknown(maxOutageLoginsPerNetwork); !errors.Is(err, credentials.ErrUnknownDuringOutage) {
		t.Fatalf("unknown address after the pause: %v, want it to be checked", err)
	}
	checkLogin(t, "it was still down", guard, "lisa@example.org", flooding, ratelimit.ErrTooManyAttempts)
}

// TestLoginGuardCancelledLogins checks that logins that were broken off (credentials.ErrBusy) neither look like an
// outage nor count: a network that used up its unknown addresses would otherwise stay locked out by them.
func TestLoginGuardCancelledLogins(t *testing.T) {
	const network = "192.0.2.1"
	guard, _ := newTestLoginGuard()
	currentTime := time.Now()
	guard.now = func() time.Time { return currentTime }
	for number := range maxOutageLoginsPerNetwork {
		_ = logInWith(guard, fmt.Sprintf("unknown%d@example.org", number), network, credentials.ErrUnknownDuringOutage)
	}
	currentTime = currentTime.Add(outageMemory)
	for number := range maxLoginFailuresPerNetwork + 1 {
		email := fmt.Sprintf("cancelled%d@example.org", number)
		if err := logInWith(guard, email, network, credentials.ErrBusy); !errors.Is(err, credentials.ErrBusy) {
			t.Fatalf("broken off login %d: %v, want it to be checked", number+1, err)
		}
	}
	checkLogin(t, "after the broken off ones", guard, "lisa@example.org", network, nil)
}

// TestDescribeAccountKey checks that a key of the per-account counter is taken apart into the
// typed address and the network, also when the address contains newlines or a fake network, and
// that an endless address does not make an endless key.
func TestDescribeAccountKey(t *testing.T) {
	const network = "192.0.2.1"
	for _, email := range []string{"lisa@example.org", "", "a\nb", "lisa@example.org\n198.51.100.1"} {
		subject := describeAccountKey(accountKey(email, network))
		if subject.Email != email || subject.ClientNetwork != network {
			t.Errorf("key of %q describes %+v", email, subject)
		}
	}
	if subject := describeAccountKey(accountKey("LISA@example.org", network)); subject.Email != "lisa@example.org" {
		t.Errorf("email = %q, want lower case", subject.Email)
	}
	if length := len(accountKey(strings.Repeat("a", 1<<20), network)); length > 2*maxEmailLengthInKey {
		t.Errorf("key has %d bytes, want the address cut", length)
	}
}

// TestAttemptOwnPassword checks what counts against the limit of the current password, and that every account has its own.
func TestAttemptOwnPassword(t *testing.T) {
	for _, testCase := range []struct {
		err  error
		want ratelimit.AttemptOutcome
	}{
		{nil, ratelimit.AttemptSucceeded},
		{credentials.ErrEmailTaken, ratelimit.AttemptSucceeded},
		{credentials.ErrPasswordRejected, ratelimit.AttemptSucceeded},
		{credentials.ErrAccountRefused, ratelimit.AttemptSucceeded},
		{credentials.ErrInvalidCredentials, ratelimit.AttemptFailed},
		{credentials.ErrNoPassword, ratelimit.AttemptNotCounted},
		{credentials.ErrUnavailable, ratelimit.AttemptNotCounted},
		{credentials.ErrBusy, ratelimit.AttemptNotCounted},
		{auth.ErrNotFound, ratelimit.AttemptNotCounted},
	} {
		if got := ownPasswordOutcome(testCase.err); got != testCase.want {
			t.Errorf("%v counts as %d, want %d", testCase.err, got, testCase.want)
		}
	}

	attempts := ratelimit.NewAttemptLimiter(1, ownPasswordFailureWindow)
	attempt := func(userID int64, result error) error {
		return attemptOwnPassword(attempts, userID, func() error { return result })
	}
	for _, result := range []error{credentials.ErrNoPassword, credentials.ErrInvalidCredentials} {
		if err := attempt(1, result); err != result {
			t.Errorf("%v, want %v", err, result)
		}
	}
	if err := attempt(1, nil); err != ratelimit.ErrTooManyAttempts {
		t.Errorf("after the last failure: %v, want ErrTooManyAttempts", err)
	}
	if err := attempt(2, nil); err != nil {
		t.Errorf("other account: %v, want nil", err)
	}
}
