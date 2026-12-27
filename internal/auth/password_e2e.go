//go:build e2e

// Hook of the integration tests; the build tag keeps it out of the server.

package auth

import (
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
func HoldPasswordChecks() (release func()) {
	previous, held := passwordChecks, newPasswordLimiter(runtime.GOMAXPROCS(0), passwordCheckMaxWait)
	for range cap(held.places) {
		held.places <- struct{}{}
	}
	passwordChecks = held
	return func() {
		passwordChecks = previous
		for range cap(held.places) {
			<-held.places
		}
	}
}
