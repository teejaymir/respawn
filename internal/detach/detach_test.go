package detach

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestFromRequest checks that the context outlives the request, keeps its values and ends after its own time limit.
func TestFromRequest(t *testing.T) {
	type contextKey struct{}
	request, abort := context.WithCancel(context.WithValue(context.Background(), contextKey{}, "value"))
	abort()

	detached, cancel := FromRequest(request, time.Hour)
	if err := detached.Err(); err != nil {
		t.Errorf("the context ended with the request: %v", err)
	}
	if detached.Value(contextKey{}) != "value" {
		t.Error("the context lost the values of the request")
	}
	if deadline, hasDeadline := detached.Deadline(); !hasDeadline || time.Until(deadline) > time.Hour {
		t.Errorf("deadline = %v, %v, want one within an hour", deadline, hasDeadline)
	}
	cancel()
	if err := detached.Err(); !errors.Is(err, context.Canceled) {
		t.Errorf("after cancel: %v, want context.Canceled", err)
	}

	expired, cancelExpired := FromRequest(context.Background(), 0)
	defer cancelExpired()
	if err := expired.Err(); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("after the time limit: %v, want context.DeadlineExceeded", err)
	}
}
