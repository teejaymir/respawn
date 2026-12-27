// One failed account, or Keycloak as a whole? Whoever works through many accounts asks this after every failure.

package keycloak

import (
	"context"
	"errors"
)

// maxTimeoutsPerRun is how many requests of one run may time out before Keycloak counts as failed. Each of them takes ten
// seconds, and as long as a synchronisation lasts, deleting an account waits and new locks are only queued.
const maxTimeoutsPerRun = 3

// UserCounter is the request that tells whether Keycloak answers at all; *Client has it.
type UserCounter interface {
	CountUsers(ctx context.Context) (int, error)
}

// OutageCheck decides during a run over many accounts whether a failure concerns one account or all. The zero value is ready
// for one run; it is not safe for concurrent use.
type OutageCheck struct {
	timeoutCount int
}

// IsOutage reports whether Keycloak as a whole has failed, given the error of one request: it does not answer a simple
// question either, or this was the third request without an answer in time (that alone would go on for hours). An error that does not
// come from Keycloak is no outage as long as Keycloak answers. The caller has to ask ctx.Err() as well: a run that was cancelled
// or ran out of its own time says nothing about Keycloak.
func (check *OutageCheck) IsOutage(ctx context.Context, client UserCounter, err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		check.timeoutCount++
	}
	if check.timeoutCount >= maxTimeoutsPerRun {
		return true
	}
	_, probeError := client.CountUsers(ctx)
	return probeError != nil
}
