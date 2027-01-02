// Tests for the limit on bcrypt work and for whose turn it is.

package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"respawn/internal/clientip"
)

// ---------- Places ----------

// TestPasswordLimiterPlaces checks that never more than the given number of computations run at once and
// that all of them get their turn, also on a machine with a single processor.
func TestPasswordLimiterPlaces(t *testing.T) {
	for _, placeCount := range []int{1, 3} {
		limiter := newPasswordLimiter(placeCount, time.Minute)
		var running, highest, finished atomic.Int32
		var callers sync.WaitGroup
		for range 20 {
			callers.Go(func() {
				err := limiter.run(context.Background(), func() {
					now := running.Add(1)
					for previous := highest.Load(); now > previous && !highest.CompareAndSwap(previous, now); previous = highest.Load() {
					}
					time.Sleep(time.Millisecond)
					running.Add(-1)
					finished.Add(1)
				})
				if err != nil {
					t.Errorf("%d places: %v", placeCount, err)
				}
			})
		}
		callers.Wait()
		if got := highest.Load(); got != int32(placeCount) {
			t.Errorf("%d places: %d computations ran at once", placeCount, got)
		}
		if got := finished.Load(); got != 20 {
			t.Errorf("%d places: %d of 20 computations finished", placeCount, got)
		}
	}
}

// TestPasswordLimiterRefusals checks both ways to leave the queue without a place: the maximum wait and the
// end of the request. The computation must not run then, and the place is free again afterwards.
func TestPasswordLimiterRefusals(t *testing.T) {
	limiter := newPasswordLimiter(1, 20*time.Millisecond)
	refuse := func() { t.Error("computed without a place") }
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	err := limiter.run(context.Background(), func() {
		if err := limiter.run(context.Background(), refuse); !errors.Is(err, ErrPasswordCheckBusy) {
			t.Errorf("all places taken: %v, want ErrPasswordCheckBusy", err)
		}
		if err := limiter.run(cancelled, refuse); !errors.Is(err, context.Canceled) {
			t.Errorf("request ended: %v, want context.Canceled", err)
		}
	})
	if err != nil {
		t.Errorf("free place: %v", err)
	}
	hasRun := false
	if err := limiter.run(context.Background(), func() { hasRun = true }); err != nil || !hasRun {
		t.Errorf("place not given back: %v", err)
	}
}

// TestPasswordLimiterPanic checks that a computation that panics gives its place back: net/http catches the
// panic of a request, and the server would otherwise run on with one place less.
func TestPasswordLimiterPanic(t *testing.T) {
	limiter := newPasswordLimiter(1, 20*time.Millisecond)
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the panic was swallowed")
			}
		}()
		_ = limiter.run(context.Background(), func() { panic("broken") })
	}()
	if err := limiter.run(context.Background(), func() {}); err != nil {
		t.Errorf("place not given back: %v", err)
	}
}

// TestPasswordChecksShareTheLimit checks that hashing, comparing and the simulated check of an unknown
// address all wait for the same places, and that the server has one place per processor.
func TestPasswordChecksShareTheLimit(t *testing.T) {
	if got := passwordChecks.placeCount; got != runtime.GOMAXPROCS(0) {
		t.Errorf("%d places, want one per processor (%d)", got, runtime.GOMAXPROCS(0))
	}
	if passwordChecks.maxWait != 15*time.Second {
		t.Errorf("maximum wait %v, want 15s", passwordChecks.maxWait)
	}
	previous := passwordChecks
	defer func() { passwordChecks = previous }()
	passwordChecks = newPasswordLimiter(0, time.Millisecond)

	ctx := context.Background()
	if hash, err := HashPassword(ctx, "passwort123"); !hash.IsEmpty() || !errors.Is(err, ErrPasswordCheckBusy) {
		t.Errorf("HashPassword: %v, want ErrPasswordCheckBusy", err)
	}
	if isMatch, err := passwordMatches(ctx, dummyPasswordHash(), "passwort123"); isMatch || !errors.Is(err, ErrPasswordCheckBusy) {
		t.Errorf("passwordMatches: %v, %v, want ErrPasswordCheckBusy", isMatch, err)
	}
	if err := SimulatePasswordCheck(ctx, "passwort123"); !errors.Is(err, ErrPasswordCheckBusy) {
		t.Errorf("SimulatePasswordCheck: %v, want ErrPasswordCheckBusy", err)
	}
}

// ---------- Turns ----------

// requestFrom returns the context of a request from clientIP, as clientip.Middleware leaves it.
func requestFrom(t *testing.T, clientIP string) context.Context {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/login", nil)
	request.RemoteAddr = "[" + clientIP + "]:4000"
	var ctx context.Context
	clientip.Middleware(nil)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { ctx = r.Context() })).
		ServeHTTP(httptest.NewRecorder(), request)
	return ctx
}

// heldLimiter is a limiter whose only place the test holds. Checks arrive one after the other with arrive; callAll gives the place
// away and returns the names in the order in which they got it.
type heldLimiter struct {
	*passwordLimiter
	callers sync.WaitGroup
	called  []string // no lock: a single place, handed from one check to the next
}

// newHeldLimiter creates the limiter and takes its place.
func newHeldLimiter() *heldLimiter {
	limiter := &heldLimiter{passwordLimiter: newPasswordLimiter(1, time.Minute)}
	limiter.occupyOrWait(context.Background())
	return limiter
}

// waitForCount waits until exactly count checks are waiting.
func (limiter *heldLimiter) waitForCount(t *testing.T, count int) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Microsecond) {
		limiter.mutex.Lock()
		waitingCount := len(limiter.waiting)
		limiter.mutex.Unlock()
		if waitingCount == count {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d checks wait, want %d", waitingCount, count)
		}
	}
}

// arrive starts a check for ctx and returns as soon as it waits.
func (limiter *heldLimiter) arrive(t *testing.T, name string, ctx context.Context) {
	t.Helper()
	limiter.mutex.Lock()
	before := len(limiter.waiting)
	limiter.mutex.Unlock()
	limiter.callers.Go(func() {
		err := limiter.run(ctx, func() { limiter.called = append(limiter.called, name) })
		if err != nil && ctx.Err() == nil {
			t.Errorf("%s: %v", name, err)
		}
	})
	limiter.waitForCount(t, before+1)
}

// callAll releases the place of the test, waits for all checks and returns the order. Afterwards nothing may be left behind.
func (limiter *heldLimiter) callAll(t *testing.T) string {
	t.Helper()
	limiter.release()
	limiter.callers.Wait()
	requireIdle(t, limiter.passwordLimiter)
	return strings.Join(limiter.called, " ")
}

// requireIdle checks that all places are free and no line is remembered.
func requireIdle(t *testing.T, limiter *passwordLimiter) {
	t.Helper()
	limiter.mutex.Lock()
	defer limiter.mutex.Unlock()
	if limiter.freePlaces != limiter.placeCount || len(limiter.waiting) != 0 || len(limiter.lines) != 0 {
		t.Errorf("%d of %d places free, %d checks and %d lines left", limiter.freePlaces, limiter.placeCount, len(limiter.waiting), len(limiter.lines))
	}
}

// TestPasswordChecksTakeTurns checks who gets the next place at each level. The names of the checks say who they belong to.
func TestPasswordChecksTakeTurns(t *testing.T) {
	typed := func(clientIP, email string) context.Context {
		return WithPasswordCheckAccount(requestFrom(t, clientIP), email, false)
	}
	known := func(clientIP, email string) context.Context {
		return WithPasswordCheckAccount(requestFrom(t, clientIP), email, true)
	}
	loggedIn := func(clientIP, email string) context.Context {
		return context.WithValue(requestFrom(t, clientIP), currentUserKey{}, NewCurrentUser(User{Profile: Profile{Email: email}}, nil, ""))
	}
	type arrival struct {
		name string
		ctx  context.Context
	}
	tests := []struct {
		name     string
		arrivals []arrival
		want     string
	}{
		{"connections: whoever asks for many waits for themselves", []arrival{
			{"a1", typed("192.0.2.1", "a@example.org")}, {"a2", typed("192.0.2.1", "a@example.org")}, {"a3", typed("192.0.2.1", "b@example.org")},
			{"a4", typed("192.0.2.1", "c@example.org")}, {"home", typed("192.0.2.2", "lisa@example.org")},
		}, "a1 home a3 a4 a2"},
		{"connections: many IPv6 networks of one /48 have one turn", []arrival{
			{"a1", typed("2001:db8:1:1::1", "a@example.org")}, {"a2", typed("2001:db8:1:2::1", "b@example.org")},
			{"a3", typed("2001:db8:1:3::1", "c@example.org")}, {"home", typed("192.0.2.2", "lisa@example.org")},
			{"other48", typed("2001:db8:2:1::1", "tom@example.org")},
		}, "a1 home other48 a2 a3"},
		{"networks: neighbours in one /48 take turns", []arrival{
			{"a1", typed("2001:db8:1:1::1", "a@example.org")}, {"a2", typed("2001:db8:1:1::2", "b@example.org")},
			{"a3", typed("2001:db8:1:1::3", "c@example.org")}, {"neighbour", typed("2001:db8:1:2::1", "lisa@example.org")},
		}, "a1 neighbour a2 a3"},
		{"accounts: a hall behind one address takes turns", []arrival{
			{"a1", typed("192.0.2.1", "a@example.org")}, {"a2", typed("192.0.2.1", "A@Example.org")}, {"a3", typed("192.0.2.1", "a@example.org")},
			{"lisa", typed("192.0.2.1", "lisa@example.org")}, {"tom", typed("192.0.2.1", "tom@example.org")},
		}, "a1 lisa tom a2 a3"},
		{"accounts: strangers cannot get in front of a known device by typing its address", []arrival{
			{"x1", typed("192.0.2.1", "lisa@example.org")}, {"x2", typed("192.0.2.1", "lisa@example.org")},
			{"x3", typed("192.0.2.1", "lisa@example.org")}, {"lisa", known("192.0.2.1", "lisa@example.org")},
		}, "x1 lisa x2 x3"},
		{"accounts: a login on a known device and a new password share a line", []arrival{
			{"login1", known("192.0.2.1", "a@example.org")}, {"password", loggedIn("192.0.2.1", "a@example.org")},
			{"login2", known("192.0.2.1", "a@example.org")}, {"lisa", typed("192.0.2.1", "lisa@example.org")},
		}, "login1 lisa password login2"},
		{"no account and no request: one line each", []arrival{
			{"n1", requestFrom(t, "192.0.2.1")}, {"n2", requestFrom(t, "192.0.2.1")}, {"server", context.Background()},
		}, "n1 server n2"},
		{"rush: one check per account, first come, first served", []arrival{
			{"1", typed("192.0.2.1", "a@example.org")}, {"2", typed("192.0.2.1", "b@example.org")}, {"3", typed("192.0.2.1", "c@example.org")},
			{"4", typed("192.0.2.1", "d@example.org")},
		}, "1 2 3 4"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			limiter := newHeldLimiter()
			for _, arrival := range test.arrivals {
				limiter.arrive(t, arrival.name, arrival.ctx)
			}
			if got := limiter.callAll(t); got != test.want {
				t.Errorf("order %q, want %q", got, test.want)
			}
		})
	}
}

// TestPasswordCheckLeavesAndComesBack checks that leaving is no way to the front: whoever hangs up and asks again is last.
func TestPasswordCheckLeavesAndComesBack(t *testing.T) {
	limiter := newHeldLimiter()
	impatient, hangUp := context.WithCancel(requestFrom(t, "192.0.2.1"))
	limiter.arrive(t, "impatient", impatient)
	limiter.arrive(t, "patient", requestFrom(t, "192.0.2.2"))
	hangUp()
	limiter.waitForCount(t, 1)
	limiter.arrive(t, "back", requestFrom(t, "192.0.2.1"))
	if got := limiter.callAll(t); got != "patient back" {
		t.Errorf("order %q, want %q", got, "patient back")
	}
}

// TestNewcomersDoNotOvertake checks that a line that had its turn is not overtaken by one that opens later. Otherwise a steady stream of
// newcomers would keep everybody waiting who shares a line.
func TestNewcomersDoNotOvertake(t *testing.T) {
	limiter := newPasswordLimiter(1, time.Minute)
	limiter.occupyOrWait(context.Background())
	hall, newcomer := requestFrom(t, "192.0.2.1"), requestFrom(t, "192.0.2.2")
	limiter.occupyOrWait(hall)
	secondOfHall := limiter.occupyOrWait(hall)
	limiter.release() // the first one of the hall computes
	late := limiter.occupyOrWait(newcomer)

	for _, next := range []struct {
		name  string
		check *waitingCheck
	}{{"second of the hall", secondOfHall}, {"newcomer", late}} {
		limiter.release()
		select {
		case <-next.check.called:
		default:
			t.Fatalf("%s: not called, although it is their turn", next.name)
		}
	}
	limiter.release()
	requireIdle(t, limiter)
}

// TestPasswordCheckCalledWhileGivingUp checks the moment in which a check is called and gives up at once: if the time is over it
// computes, if the browser is gone it passes the place on. In both cases the place must not get lost.
func TestPasswordCheckCalledWhileGivingUp(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()

	// 1. Whoever was called cannot give up any more, they hold a place
	called := newPasswordLimiter(1, time.Minute)
	called.occupyOrWait(context.Background())
	calledCheck := called.occupyOrWait(context.Background())
	called.release()
	if called.giveUp(calledCheck) {
		t.Error("a called check gave up, its place is lost")
	}
	called.release()
	requireIdle(t, called)

	// 2. The same through waitForCall. select picks any case that is ready, so only repeating it shows both
	for range 200 {
		limiter := newPasswordLimiter(1, time.Minute)
		limiter.occupyOrWait(context.Background())
		check := limiter.occupyOrWait(context.Background())
		limiter.release()
		if err := limiter.waitForCall(cancelled, check); err == nil {
			limiter.release()
		} else if !errors.Is(err, context.Canceled) {
			t.Fatalf("browser gone: %v, want context.Canceled", err)
		}
		requireIdle(t, limiter)
	}
	for range 200 {
		limiter := newPasswordLimiter(1, 0)
		limiter.occupyOrWait(context.Background())
		check := limiter.occupyOrWait(context.Background())
		limiter.release()
		if err := limiter.waitForCall(context.Background(), check); err != nil {
			t.Fatalf("time over, but called: %v", err)
		}
		limiter.release()
		requireIdle(t, limiter)
	}
}

// TestPasswordLimiterStaysWhole lets checks of many networks come, time out and hang up at the same time and checks that afterwards
// every place is free and no line is left. The order is not looked at.
func TestPasswordLimiterStaysWhole(t *testing.T) {
	limiter := newPasswordLimiter(3, 2*time.Millisecond)
	contexts := make([]context.Context, 8)
	for number := range contexts {
		contexts[number] = requestFrom(t, "192.0.2."+strconv.Itoa(number))
	}
	var callers sync.WaitGroup
	var outcomes [3]atomic.Int32 // computed, timed out, hung up
	for number := range 600 {
		callers.Go(func() {
			ctx, cancel := context.WithTimeout(contexts[number%len(contexts)], time.Duration(number%5)*time.Millisecond+500*time.Microsecond)
			defer cancel()
			err := limiter.run(ctx, func() { time.Sleep(50 * time.Microsecond) })
			switch {
			case err == nil:
				outcomes[0].Add(1)
			case errors.Is(err, ErrPasswordCheckBusy):
				outcomes[1].Add(1)
			case errors.Is(err, context.DeadlineExceeded):
				outcomes[2].Add(1)
			default:
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
	callers.Wait()
	requireIdle(t, limiter)
	counts := []int32{outcomes[0].Load(), outcomes[1].Load(), outcomes[2].Load()}
	if slices.Contains(counts, 0) {
		t.Errorf("computed, timed out, hung up: %v, want some of each, otherwise this shows nothing", counts)
	}
}

// TestLoginEmailKey checks that the same address always gives the same key and that a huge one stays short.
func TestLoginEmailKey(t *testing.T) {
	if got := LoginEmailKey("Lisa.MÜLLER@Example.org"); got != "lisa.müller@example.org" {
		t.Errorf("key %q", got)
	}
	if got := len(LoginEmailKey(strings.Repeat("a", 1<<20))); got != 254 {
		t.Errorf("key of %d characters, want 254", got)
	}
}
