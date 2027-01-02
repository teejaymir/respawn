package account

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"respawn/internal/auth"
	"respawn/internal/credentials"
	"respawn/internal/ratelimit"
	"respawn/internal/secondfactor"
)

// newTestLoginGuard returns a guard that answers at once, and the log it writes to.
func newTestLoginGuard() (*loginGuard, *bytes.Buffer) {
	logged := &bytes.Buffer{}
	return newLoginGuard(0, slog.New(slog.NewTextHandler(logged, nil))), logged
}

// loginOn describes a login for loginGuard.attempt while the connection to Keycloak is on.
func loginOn(email, clientIP string, isKnownDevice bool) guardedLogin {
	return guardedLogin{email: email, clientIP: clientIP, isKnownDevice: isKnownDevice, mayAskKeycloak: true}
}

// logInWith attempts a login on a new device that ends with result and returns what the guard answers.
func logInWith(guard *loginGuard, email, clientIP string, result error) error {
	return guard.attempt(context.Background(), loginOn(email, clientIP, false), func() error { return result })
}

// logInKnown is logInWith on a device that the account has logged in on before.
func logInKnown(guard *loginGuard, email, clientIP string, result error) error {
	return guard.attempt(context.Background(), loginOn(email, clientIP, true), func() error { return result })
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

// TestLoginGuardKnownDevice checks the attempts of known devices: whatever others behind the same address have done does not
// matter to them, their failures do not count for the network, and once they are used up the usual limits apply.
func TestLoginGuardKnownDevice(t *testing.T) {
	const hall, elsewhere = "192.0.2.1", "192.0.2.2"
	guard, _ := newTestLoginGuard()
	checkKnown := func(name, email, clientIP string, result, want error) {
		t.Helper()
		if err := logInKnown(guard, email, clientIP, result); err != want {
			t.Errorf("%s: %v, want %v", name, err, want)
		}
	}

	// 1. Failures on known devices, from two networks and in any case: five for the account
	for number, clientIP := range []string{hall, elsewhere, hall, elsewhere, hall} {
		checkKnown(fmt.Sprintf("own failure %d", number+1), "Lisa@example.org", clientIP, credentials.ErrInvalidCredentials, credentials.ErrInvalidCredentials)
	}
	if guard.knownDeviceAttempts.AccountLimiter("", nil).Window.Allows(auth.LoginEmailKey("lisa@example.org")) {
		t.Error("five failures do not use up the attempts of the known devices")
	}

	// 2. Used up: the usual limits, untouched so far. The other networks and accounts have nothing to do with it
	checkKnown("used up, network free", "lisa@example.org", hall, nil, nil)
	failLogins(t, guard, maxLoginFailuresPerAccount, "lisa@example.org", hall)
	checkKnown("used up, account blocked here", "lisa@example.org", hall, nil, ratelimit.ErrTooManyAttempts)
	checkKnown("used up, account free elsewhere", "lisa@example.org", elsewhere, nil, nil)

	// 3. The five on known devices did not count for the network: 45 are left after the five of step 2
	for number := range maxLoginFailuresPerNetwork - maxLoginFailuresPerAccount {
		failLogins(t, guard, 1, fmt.Sprintf("user%d@example.org", number), hall)
	}
	checkLogin(t, "new device in the blocked network", guard, "tom@example.org", hall, ratelimit.ErrTooManyAttempts)
	checkKnown("known device in the blocked network", "tom@example.org", hall, nil, nil)
}

// TestLoginGuardKnownDeviceCrowded checks that more logins at once than a known device may have go the usual way as well.
func TestLoginGuardKnownDeviceCrowded(t *testing.T) {
	const network = "192.0.2.1"
	guard, _ := newTestLoginGuard()
	var runNested func(depth int) error
	runNested = func(depth int) error {
		if depth == 0 {
			return logInKnown(guard, "lisa@example.org", network, nil)
		}
		return guard.attempt(t.Context(), loginOn("lisa@example.org", network, true), func() error { return runNested(depth - 1) })
	}
	if err := runNested(maxLoginFailuresPerAccount); err != nil {
		t.Errorf("one more than allowed at once: %v, want nil", err)
	}
	if err := runNested(2 * maxLoginFailuresPerAccount); err != ratelimit.ErrTooManyRunning {
		t.Errorf("one more than both ways allow: %v, want %v", err, ratelimit.ErrTooManyRunning)
	}
}

// TestFailedLoginAnswerTime checks when a login is answered: a failed one at the next full second, whatever the check found out, so that its
// time does not tell which kind of account it was. A successful one, one that only lacks its one-time code and one that is turned away are
// answered at once.
func TestFailedLoginAnswerTime(t *testing.T) {
	const network = "192.0.2.1"
	synctest.Test(t, func(t *testing.T) {
		guard := newLoginGuard(loginAnswerStep, slog.New(slog.DiscardHandler))
		measure := func(email string, isKnownDevice bool, checkTime time.Duration, result error) (time.Duration, error) {
			started := time.Now()
			err := guard.attempt(t.Context(), loginOn(email, network, isKnownDevice), func() error {
				time.Sleep(checkTime)
				return result
			})
			return time.Since(started), err
		}
		for number, testCase := range []struct {
			name            string
			checkTime, want time.Duration
			result          error
		}{
			{"wrong, only Keycloak asked", 40 * time.Millisecond, time.Second, credentials.ErrInvalidCredentials},
			{"wrong, Keycloak and hash", 320 * time.Millisecond, time.Second, credentials.ErrInvalidCredentials},
			{"wrong, slow", 1200 * time.Millisecond, 2 * time.Second, credentials.ErrInvalidCredentials},
			{"unknown during an outage", 5 * time.Millisecond, time.Second, credentials.ErrUnknownDuringOutage},
			{"no answer from Keycloak", 10 * time.Millisecond, time.Second, credentials.ErrUnavailable},
			{"no place", 15*time.Second + 40*time.Millisecond, 16 * time.Second, credentials.ErrBusy},
			{"locked account", 270 * time.Millisecond, time.Second, credentials.ErrUserInactive},
			{"wrong one-time code", 270 * time.Millisecond, time.Second, secondfactor.ErrWrongCode},
			// The second step tells anyway that the password was right
			{"only the code is missing", 270 * time.Millisecond, 270 * time.Millisecond, secondfactor.ErrCodeMissing},
			{"… after Keycloak has refused", 320 * time.Millisecond, 320 * time.Millisecond, credentials.ErrCodeMissingAfterRefusal},
			{"accepted", 270 * time.Millisecond, 270 * time.Millisecond, nil},
		} {
			for _, isKnownDevice := range []bool{false, true} {
				email := fmt.Sprintf("%d-%t@example.org", number, isKnownDevice)
				if took, err := measure(email, isKnownDevice, testCase.checkTime, testCase.result); took != testCase.want || err != testCase.result {
					t.Errorf("%s, known device %t: %v after %v, want %v after %v", testCase.name, isKnownDevice, err, took, testCase.result, testCase.want)
				}
			}
		}

		for range maxLoginFailuresPerAccount {
			_, _ = measure("lisa@example.org", false, 0, credentials.ErrInvalidCredentials)
		}
		if took, err := measure("lisa@example.org", false, 0, nil); took != 0 || err != ratelimit.ErrTooManyAttempts {
			t.Errorf("blocked: %v after %v, want %v at once", err, took, ratelimit.ErrTooManyAttempts)
		}
	})
}

// TestFailedLoginRunsUntilAnswered checks that logins count as running until they are answered. Somebody who hangs up and tries again
// could otherwise see when the check was over, and by that which kind of account it was.
func TestFailedLoginRunsUntilAnswered(t *testing.T) {
	for _, testCase := range []struct {
		name      string
		result    error
		wantLater error
	}{
		{"wrong password", credentials.ErrInvalidCredentials, ratelimit.ErrTooManyAttempts},
		{"cut off without a place", credentials.ErrBusy, nil},
	} {
		synctest.Test(t, func(t *testing.T) {
			guard := newLoginGuard(loginAnswerStep, slog.New(slog.DiscardHandler))
			for range maxLoginFailuresPerAccount {
				go func() { _ = logInWith(guard, "lisa@example.org", "192.0.2.1", testCase.result) }()
			}
			time.Sleep(loginAnswerStep - time.Millisecond)
			checkLogin(t, testCase.name+", the others are not answered yet", guard, "lisa@example.org", "192.0.2.1", ratelimit.ErrTooManyRunning)
			time.Sleep(2 * time.Millisecond)
			checkLogin(t, testCase.name+", the others are answered", guard, "lisa@example.org", "192.0.2.1", testCase.wantLater)
		})
	}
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

// TestLoginOutcome checks how every error of a login counts, except credentials.ErrBusy (TestBusyOutcome). During an outage of Keycloak an unknown
// address counts for itself, but never for the network.
func TestLoginOutcome(t *testing.T) {
	for _, testCase := range []struct {
		err  error
		want ratelimit.AttemptOutcome
	}{
		{nil, ratelimit.AttemptSucceeded},
		{credentials.ErrInvalidCredentials, ratelimit.AttemptFailed},
		{auth.ErrNotFound, ratelimit.AttemptFailed},
		{auth.ErrSecondFactorChanged, ratelimit.AttemptFailed},
		{credentials.ErrUnknownDuringOutage, ratelimit.AttemptFailedForAccountOnly},
		{credentials.ErrChangedAfterCode, ratelimit.AttemptFailed},
		{secondfactor.ErrWrongCode, ratelimit.AttemptFailed},
		{secondfactor.ErrCodeMissing, ratelimit.AttemptNotCounted},
		{credentials.ErrCodeMissingAfterRefusal, ratelimit.AttemptFailed},
		{credentials.ErrUserInactive, ratelimit.AttemptNotCounted},
		{credentials.ErrAccountNotReady, ratelimit.AttemptNotCounted},
		{credentials.ErrEmailNotConfirmed, ratelimit.AttemptNotCounted},
		{credentials.ErrUnavailable, ratelimit.AttemptNotCounted},
		{errors.New("database gone"), ratelimit.AttemptNotCounted},
	} {
		if got := loginOutcome(testCase.err); got != testCase.want {
			t.Errorf("%v counts as %d, want %d", testCase.err, got, testCase.want)
		}
	}
}

// TestMissingCodeClearsNothing checks that the first step of a login with a one-time code does not count, however often it is sent, but does not
// clear the failures either: whoever knows the password could otherwise guess codes for ever.
func TestMissingCodeClearsNothing(t *testing.T) {
	guard, _ := newTestLoginGuard()
	firstStep := func() {
		t.Helper()
		for range maxLoginFailuresPerAccount + 1 {
			if err := logInWith(guard, "lisa@example.org", "192.0.2.1", secondfactor.ErrCodeMissing); err != secondfactor.ErrCodeMissing {
				t.Fatalf("first step: %v, want %v", err, secondfactor.ErrCodeMissing)
			}
		}
	}
	for range maxLoginFailuresPerAccount {
		firstStep()
		if err := logInWith(guard, "lisa@example.org", "192.0.2.1", secondfactor.ErrWrongCode); err != secondfactor.ErrWrongCode {
			t.Fatalf("wrong code: %v, want %v", err, secondfactor.ErrWrongCode)
		}
	}
	checkLogin(t, "after five wrong codes", guard, "lisa@example.org", "192.0.2.1", ratelimit.ErrTooManyAttempts)
}

// TestLoginGuardCrowded checks the refusal while too many logins are being checked: it is no block, and the
// log names the network once, never the typed address.
func TestLoginGuardCrowded(t *testing.T) {
	guard, logged := newTestLoginGuard()
	failLogins(t, guard, maxLoginFailuresPerAccount-1, "lisa@example.org", "192.0.2.1")
	err := guard.attempt(t.Context(), loginOn("lisa@example.org", "192.0.2.1", false), func() error {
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

// TestLoginGuardKnownDeviceOutage checks known devices during an outage of Keycloak: the limit for unknown addresses does not concern
// them and they do not count for it, but they are a sign of the outage like everybody else.
func TestLoginGuardKnownDeviceOutage(t *testing.T) {
	const network = "192.0.2.1"
	guard, _ := newTestLoginGuard()
	currentTime := time.Now()
	guard.now = func() time.Time { return currentTime }
	failKnown := func(name string) {
		t.Helper()
		if err := logInKnown(guard, "tom@example.org", network, credentials.ErrUnknownDuringOutage); err != credentials.ErrUnknownDuringOutage {
			t.Errorf("%s: %v, want it to be checked", name, err)
		}
	}
	for number := range maxOutageLoginsPerNetwork - 1 {
		_ = logInWith(guard, fmt.Sprintf("unknown%d@example.org", number), network, credentials.ErrUnknownDuringOutage)
	}
	failKnown("known device, one place left")
	if !guard.outageLogins.Allows(network) {
		t.Error("the known device has taken the last place")
	}
	_ = logInWith(guard, "unknown@example.org", network, credentials.ErrUnknownDuringOutage)

	currentTime = currentTime.Add(outageMemory - time.Second)
	failKnown("known device, no place left")
	currentTime = currentTime.Add(outageMemory - time.Second)
	checkLogin(t, "the known device has shown that the outage goes on", guard, "lisa@example.org", network, ratelimit.ErrTooManyAttempts)
}

// TestLoginGuardCancelledLogins checks that logins that were broken off while waiting for a place (credentials.ErrBusy) neither look like an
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
	cutOff, cancel := context.WithCancel(t.Context())
	cancel()
	for number := range maxLoginFailuresPerNetwork + 1 {
		email := fmt.Sprintf("cancelled%d@example.org", number)
		if err := guard.attempt(cutOff, loginOn(email, network, false), func() error { return credentials.ErrBusy }); !errors.Is(err, credentials.ErrBusy) {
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
	if length := len(accountKey(strings.Repeat("a", 1<<20), network)); length > 2*254 {
		t.Errorf("key has %d bytes, want the address cut", length)
	}
}

// TestAttemptOwnPassword checks what counts against the limit of the current password (credentials.ErrBusy: TestBusyOutcome), and that every account has its own.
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
		{credentials.ErrAccountNotReady, ratelimit.AttemptNotCounted},
		{credentials.ErrUnavailable, ratelimit.AttemptNotCounted},
		{errTooManyAddressLookups, ratelimit.AttemptNotCounted},
		{auth.ErrNotFound, ratelimit.AttemptNotCounted},
	} {
		if got := ownPasswordOutcome(testCase.err); got != testCase.want {
			t.Errorf("%v counts as %d, want %d", testCase.err, got, testCase.want)
		}
	}

	attempts := ratelimit.NewAttemptLimiter(1, ownPasswordFailureWindow)
	attempt := func(userID int64, result error) error {
		return countOwnPassword(t.Context(), attempts, userID, true, func() error { return result })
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

// ---------- Address lookups ----------

// TestTellsAboutAddress checks which answers give away whether an address has an account, and that every request that was cut off counts.
func TestTellsAboutAddress(t *testing.T) {
	cutOff, cancel := context.WithCancel(t.Context())
	cancel()
	for _, testCase := range []struct {
		err  error
		want bool
	}{
		{credentials.ErrEmailTaken, true},
		{auth.ErrNicknameTaken, true},
		{credentials.ErrPasswordRejected, true},
		{credentials.ErrAccountRefused, true},
		{&credentials.NameRefusedError{IsFirstNameRefused: true}, true},
		{credentials.ErrBusy, false},
		{credentials.ErrUnavailable, false},
		{credentials.ErrInvalidCredentials, false},
		{errors.New("database is gone"), false},
	} {
		if got := tellsAboutAddress(t.Context(), testCase.err); got != testCase.want {
			t.Errorf("%v tells about the address: %v, want %v", testCase.err, got, testCase.want)
		}
		if !tellsAboutAddress(cutOff, testCase.err) {
			t.Errorf("%v of a request that was cut off does not count", testCase.err)
		}
	}
	if tellsAboutAddress(t.Context(), nil) || tellsAboutAddress(cutOff, nil) {
		t.Error("no error counts as an answer")
	}
}

// TestAttemptAddressLookup checks that running attempts count, so a burst does not get past the limit, that nothing is looked up beyond
// it, and that only an attempt without an answer gives its place back.
func TestAttemptAddressLookup(t *testing.T) {
	const network, otherNetwork = "192.0.2.1", "192.0.2.2"
	lookups := ratelimit.NewWindow(maxAddressLookupsPerNetwork, addressLookupWindow)
	lookUp := func(clientNetwork string, isAnswered bool, result error) error {
		return attemptAddressLookup(lookups, clientNetwork, func() (bool, error) { return isAnswered, result })
	}

	// 1. As many as allowed at the same time: the next one is refused without a look
	var runNested func(depth int)
	runNested = func(depth int) {
		if depth == 0 {
			err := attemptAddressLookup(lookups, network, func() (bool, error) {
				t.Error("looked up beyond the limit")
				return true, nil
			})
			if err != errTooManyAddressLookups {
				t.Errorf("beyond the limit: %v, want %v", err, errTooManyAddressLookups)
			}
			return
		}
		err := attemptAddressLookup(lookups, network, func() (bool, error) {
			runNested(depth - 1)
			return false, credentials.ErrBusy
		})
		if err != credentials.ErrBusy {
			t.Errorf("attempt %d: %v, want %v", depth, err, credentials.ErrBusy)
		}
	}
	runNested(maxAddressLookupsPerNetwork)

	// 2. None of them was answered, so all places are free again; answers keep theirs
	for number := range maxAddressLookupsPerNetwork {
		if err := lookUp(network, true, credentials.ErrEmailTaken); err != credentials.ErrEmailTaken {
			t.Errorf("answer %d: %v, want %v", number+1, err, credentials.ErrEmailTaken)
		}
	}
	if err := lookUp(network, true, nil); err != errTooManyAddressLookups {
		t.Errorf("after the last answer: %v, want %v", err, errTooManyAddressLookups)
	}
	if err := lookUp(otherNetwork, true, nil); err != nil {
		t.Errorf("other network: %v, want nil", err)
	}
}
