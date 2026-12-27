package layoutcache

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"
)

// TestReloadSurvivesCancelledRequest checks that a browser that is gone does not leave the old value, and
// that the reload still has an end.
func TestReloadSurvivesCancelledRequest(t *testing.T) {
	cache := New("test", func(ctx context.Context) (string, error) {
		if _, hasDeadline := ctx.Deadline(); !hasDeadline {
			t.Error("the reload has no time limit")
		}
		return "new", ctx.Err()
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := cache.Reload(ctx); err != nil || cache.Get() != "new" {
		t.Errorf("Reload = %v, value %q, want the new value", err, cache.Get())
	}
}

// TestSlowReloadDoesNotOverwriteNewerValue lets the first reload read the old state and hang while the
// state changes and a second reload starts: the newer state must win.
func TestSlowReloadDoesNotOverwriteNewerValue(t *testing.T) {
	var state atomic.Value
	state.Store("published")
	var loadCount atomic.Int32
	firstHasRead, release := make(chan struct{}), make(chan struct{})
	cache := New("test", func(context.Context) (string, error) {
		value := state.Load().(string)
		if loadCount.Add(1) == 1 {
			close(firstHasRead)
			<-release
		}
		return value, nil
	})
	reload := func() chan struct{} {
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = cache.Reload(context.Background())
		}()
		return done
	}

	first := reload()
	<-firstHasRead
	state.Store("withdrawn")
	second := reload()
	// Without the lock the second reload would be through now, and the first would overwrite it afterwards
	select {
	case <-second:
		t.Error("the second reload did not wait for the first")
	case <-time.After(50 * time.Millisecond):
	}
	// Pages read on while the reload hangs
	hasRead := make(chan struct{})
	go func() { cache.Get(); close(hasRead) }()
	select {
	case <-hasRead:
	case <-time.After(5 * time.Second):
		t.Error("Get waits for the running reload")
	}
	close(release)
	<-first
	<-second
	if cache.Get() != "withdrawn" {
		t.Errorf("value = %q, want the newer state", cache.Get())
	}
}

// TestReloadKeepsValueOnError checks that an error is returned and the old value stays.
func TestReloadKeepsValueOnError(t *testing.T) {
	failure := errors.New("database down")
	var err error
	cache := New("test", func(context.Context) (string, error) { return "loaded", err })
	if cache.Reload(t.Context()) != nil {
		t.Fatal("first reload failed")
	}
	err = failure
	if got := cache.Reload(t.Context()); !errors.Is(got, failure) || cache.Get() != "loaded" {
		t.Errorf("Reload = %v, value %q", got, cache.Get())
	}
}

// TestReloadAfterChange checks when a change loads the value anew: also if the request was aborted, because then
// nobody knows whether the change was saved.
func TestReloadAfterChange(t *testing.T) {
	aborted, abort := context.WithCancel(t.Context())
	abort()
	refused := errors.New("refused")
	for _, test := range []struct {
		name        string
		ctx         context.Context
		changeError error
		wantsNew    bool
	}{
		{"saved", t.Context(), nil, true},
		{"refused", t.Context(), refused, false},
		{"aborted", aborted, context.Canceled, true},
	} {
		cache := New("test", func(context.Context) (string, error) { return "new", nil })
		if err := cache.ReloadAfter(test.ctx, slog.New(slog.DiscardHandler), test.changeError); err != test.changeError {
			t.Errorf("%s: err = %v, want %v", test.name, err, test.changeError)
		}
		if isNew := cache.Get() == "new"; isNew != test.wantsNew {
			t.Errorf("%s: reloaded = %v, want %v", test.name, isNew, test.wantsNew)
		}
	}
}
