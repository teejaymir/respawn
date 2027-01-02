// The limit on bcrypt work: how many passwords are hashed or checked at once, and who gets the next place.

package auth

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"sync"
	"time"
)

// ErrPasswordCheckBusy: no place for hashing got free for passwordCheckMaxWait. Nothing was checked and
// nothing changed, the same request works a little later. internal/credentials turns it into a 503.
var ErrPasswordCheckBusy = errors.New("auth: too many passwords are being checked")

// passwordCheckMaxWait is how long a password check waits for a place. Long enough for the rush when the
// doors of an event open, short enough that nobody gives up on a page that seems to hang.
const passwordCheckMaxWait = 15 * time.Second

// passwordChecks limits all bcrypt work of the process to one hash per processor. Without it a rush of
// logins shares the processors among hundreds of hashes: every login takes ages, and every other page too.
var passwordChecks = newPasswordLimiter(runtime.GOMAXPROCS(0), passwordCheckMaxWait)

// passwordLimiter hands out places for bcrypt work. A place is only held while bcrypt computes, never
// during a request to Keycloak or a transaction. It is safe for concurrent use.
type passwordLimiter struct {
	placeCount int
	maxWait    time.Duration

	// mutex guards everything below. It is never held while bcrypt computes.
	mutex sync.Mutex
	// freePlaces is only above zero while nobody waits: a place that gets free goes to the next check at once.
	freePlaces int
	// waiting are the checks without a place, in the order of their arrival.
	waiting []*waitingCheck
	// lines are those in which somebody waits (password_lines.go), turnCount numbers their turns.
	lines     map[passwordLineKey]*passwordLine
	turnCount uint64
}

// waitingCheck is a password check that waits for a place.
type waitingCheck struct {
	// called is closed when the check gets its place.
	called chan struct{}
	// lines are the lines it stands in, from the outside in, and keys their names.
	lines [passwordLineLevels]*passwordLine
	keys  [passwordLineLevels]passwordLineKey
}

// newPasswordLimiter creates a limiter with placeCount places on which a caller waits at most maxWait.
func newPasswordLimiter(placeCount int, maxWait time.Duration) *passwordLimiter {
	return &passwordLimiter{placeCount: placeCount, maxWait: maxWait, freePlaces: placeCount,
		lines: map[passwordLineKey]*passwordLine{}}
}

// run calls compute as soon as it is this caller's turn. ErrPasswordCheckBusy if that takes too long, the error of
// the context if it ends before (the browser is gone); compute did not run then.
func (limiter *passwordLimiter) run(ctx context.Context, compute func()) error {
	// 1. Wait for a place
	if check := limiter.occupyOrWait(ctx); check != nil {
		if err := limiter.waitForCall(ctx, check); err != nil {
			return err
		}
	}

	// 2. Compute. A panic gives the place back as well: net/http catches it, and the server runs on
	defer limiter.release()
	compute()
	return nil
}

// occupyOrWait takes a free place and returns nil, or puts a check into the lines for ctx and returns it.
func (limiter *passwordLimiter) occupyOrWait(ctx context.Context) *waitingCheck {
	keys := passwordLineKeys(ctx)
	limiter.mutex.Lock()
	defer limiter.mutex.Unlock()
	if limiter.freePlaces > 0 {
		limiter.freePlaces--
		return nil
	}
	check := &waitingCheck{called: make(chan struct{}), keys: keys}
	limiter.turnCount++
	for level, key := range keys {
		line, isOpen := limiter.lines[key]
		if !isOpen {
			line = &passwordLine{lastTurn: limiter.turnCount}
			limiter.lines[key] = line
		}
		line.waitingCount++
		check.lines[level] = line
	}
	limiter.waiting = append(limiter.waiting, check)
	return check
}

// waitForCall returns nil once check has a place, otherwise why it gave up; then it holds none.
func (limiter *passwordLimiter) waitForCall(ctx context.Context, check *waitingCheck) error {
	timer := time.NewTimer(limiter.maxWait)
	defer timer.Stop()
	select {
	case <-check.called:
		return nil
	case <-timer.C:
		if limiter.giveUp(check) {
			return ErrPasswordCheckBusy
		}
		return nil // called in the same moment: the place is there, so the wait was not in vain
	case <-ctx.Done():
		if !limiter.giveUp(check) {
			limiter.release() // called in the same moment, but nobody reads the answer any more
		}
		return ctx.Err()
	}
}

// giveUp removes a check that does not want to wait any longer. false if it was called already: it holds a place.
func (limiter *passwordLimiter) giveUp(check *waitingCheck) bool {
	limiter.mutex.Lock()
	defer limiter.mutex.Unlock()
	return limiter.removeWaiting(check)
}

// removeWaiting takes a check out of its lines and forgets those that are empty now. false if it does not wait any more. The caller
// holds the mutex.
func (limiter *passwordLimiter) removeWaiting(check *waitingCheck) bool {
	position := slices.Index(limiter.waiting, check)
	if position < 0 {
		return false
	}
	limiter.waiting = slices.Delete(limiter.waiting, position, position+1)
	for level, line := range check.lines {
		line.waitingCount--
		if line.waitingCount == 0 {
			delete(limiter.lines, check.keys[level])
		}
	}
	return true
}

// release passes a place on to the check whose turn it is, or frees it if nobody waits.
func (limiter *passwordLimiter) release() {
	limiter.mutex.Lock()
	defer limiter.mutex.Unlock()
	if len(limiter.waiting) == 0 {
		limiter.freePlaces++
		return
	}
	next := slices.MinFunc(limiter.waiting, compareTurns)
	limiter.turnCount++
	for _, line := range next.lines {
		line.lastTurn = limiter.turnCount
	}
	limiter.removeWaiting(next)
	close(next.called)
}
