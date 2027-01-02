//go:build e2e

// Hook of the integration tests; the build tag keeps it out of the server.

package auth

import (
	"context"
	"runtime"
	"time"
)

// OccupyPasswordChecks takes all places for hashing until release is called, and meanwhile lets everybody
// else wait at most maxWait. The integration tests (test/e2e) see with it what happens under full load,
// without computing hundreds of hashes. Not for parallel use.
func OccupyPasswordChecks(maxWait time.Duration) (release func()) {
	previous := passwordChecks
	passwordChecks = newPasswordLimiter(0, maxWait)
	return func() { passwordChecks = previous }
}

// HoldPasswordChecks takes all places for hashing until release is called. Unlike with OccupyPasswordChecks everybody else waits as long as
// in the server and gets a place afterwards, so a test can change something while a request waits. Not for parallel use.
//
// Called again before release, it also holds back whoever comes from then on, while those who wait already go on with the first release. So a
// test sees whether a request needs a second place. The releases then run in the order of the calls.
func HoldPasswordChecks() (release func()) {
	previous, held := passwordChecks, newPasswordLimiter(runtime.GOMAXPROCS(0), passwordCheckMaxWait)
	for range held.placeCount {
		held.occupyOrWait(context.Background())
	}
	passwordChecks = held
	return func() {
		if passwordChecks == held { // otherwise it is held again
			passwordChecks = previous
		}
		for range held.placeCount {
			held.release()
		}
	}
}

// WaitingPasswordChecks names the lines of every check that waits for a place right now, as "connection|network|account", in the order
// of their arrival. The integration tests see with it that a request waits, and that every way to a password names its account.
func WaitingPasswordChecks() []string {
	limiter := passwordChecks
	limiter.mutex.Lock()
	defer limiter.mutex.Unlock()
	names := make([]string, 0, len(limiter.waiting))
	for _, check := range limiter.waiting {
		innermost := check.keys[passwordLineLevels-1]
		names = append(names, innermost.site+"|"+innermost.network+"|"+innermost.account)
	}
	return names
}
