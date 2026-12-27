// Tests for the limit on bcrypt work.

package auth

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"respawn/internal/database"
)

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

// TestSetLocalPasswordRefusesEmptyHash checks that an empty hash never reaches the database: stored as ” it
// would count as a password nobody can enter.
func TestSetLocalPasswordRefusesEmptyHash(t *testing.T) {
	if err := setLocalPassword(context.Background(), refusingQuerier{t: t}, 1, PasswordHash{}, WaivedPasswordProof()); err == nil {
		t.Error("an empty hash was accepted")
	}
}

// refusingQuerier is a database that must not be asked.
type refusingQuerier struct {
	database.Querier
	t *testing.T
}

// Exec reports the forbidden statement.
func (querier refusingQuerier) Exec(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
	querier.t.Errorf("statement sent: %s", sql)
	return pgconn.NewCommandTag("UPDATE 1"), nil
}

// TestPasswordChecksShareTheLimit checks that hashing, comparing and the simulated check of an unknown
// address all wait for the same places, and that the server has one place per processor.
func TestPasswordChecksShareTheLimit(t *testing.T) {
	if got := cap(passwordChecks.places); got != runtime.GOMAXPROCS(0) {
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
