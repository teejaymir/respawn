package hooks

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestFireCallsAllReceivers checks the order of the receivers and that an error is logged without
// stopping the others.
func TestFireCallsAllReceivers(t *testing.T) {
	var logged bytes.Buffer
	hook := New[int]("post saved", slog.New(slog.NewTextHandler(&logged, nil)))
	var calls []string
	hook.Add(func(_ context.Context, number int) error {
		calls = append(calls, "first")
		if number != 7 {
			t.Errorf("event = %d, want 7", number)
		}
		return errors.New("receiver is down")
	})
	hook.Add(func(context.Context, int) error { calls = append(calls, "second"); return nil })

	hook.Fire(context.Background(), 7)
	if want := []string{"first", "second"}; !slices.Equal(calls, want) {
		t.Errorf("calls = %v, want %v", calls, want)
	}
	if line := logged.String(); strings.Count(line, "\n") != 1 || !strings.Contains(line, "post saved") || !strings.Contains(line, "receiver is down") {
		t.Errorf("log = %q, want one line with the hook and the error", line)
	}
}

// TestFireOutlivesTheRequest checks that the receivers go on after the request has ended, keep its values
// and have a time limit of their own.
func TestFireOutlivesTheRequest(t *testing.T) {
	type contextKey struct{}
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), contextKey{}, "value"))
	cancel()
	hook := New[struct{}]("settings saved", slog.New(slog.DiscardHandler))
	isCalled := false
	hook.Add(func(ctx context.Context, _ struct{}) error {
		isCalled = true
		if err := ctx.Err(); err != nil {
			t.Errorf("the context ended with the request: %v", err)
		}
		if ctx.Value(contextKey{}) != "value" {
			t.Error("the context lost the values of the request")
		}
		deadline, hasDeadline := ctx.Deadline()
		if remaining := time.Until(deadline); !hasDeadline || remaining <= 0 || remaining > fireTimeout {
			t.Errorf("time limit: %v, %v remaining, want at most %v", hasDeadline, remaining, fireTimeout)
		}
		return nil
	})
	hook.Fire(ctx, struct{}{})
	if !isCalled {
		t.Error("the receiver was not called")
	}
}

// TestFireWithoutReceivers checks that a hook nobody listens to, and one that was never created, do nothing.
func TestFireWithoutReceivers(t *testing.T) {
	New[int]("unused", nil).Fire(context.Background(), 1)
	var missing *Hook[int]
	missing.Fire(context.Background(), 1)
}
