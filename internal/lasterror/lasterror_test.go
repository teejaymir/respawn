package lasterror

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// TestColumns checks the conversion from and to the columns last_error/last_error_at.
func TestColumns(t *testing.T) {
	moment := time.Date(2026, 11, 13, 18, 0, 0, 0, time.UTC)
	if lastError := FromColumns("", nil); lastError.IsSet() || lastError.OccurredAtColumn() != nil {
		t.Errorf("empty columns: got %+v", lastError)
	}
	lastError := FromColumns("boom", &moment)
	if !lastError.IsSet() || !lastError.OccurredAt.Equal(moment) || !lastError.OccurredAtColumn().Equal(moment) {
		t.Errorf("filled columns: got %+v", lastError)
	}
}

// TestTrackerRecord checks recording, cutting, clearing and that unchanged successes do not save.
func TestTrackerRecord(t *testing.T) {
	ctx := context.Background()
	moment := time.Date(2026, 11, 13, 18, 0, 0, 0, time.UTC)
	var saved []LastError
	tracker := NewTracker(LastError{}, func(_ context.Context, lastError LastError) error {
		saved = append(saved, lastError)
		return nil
	})

	// 1. Success without a recorded error: nothing is saved
	if err := tracker.Record(ctx, nil, moment); err != nil || len(saved) != 0 {
		t.Fatalf("success: %v, saved %d", err, len(saved))
	}

	// 2. A long error is cut to MaxMessageLength characters (not bytes)
	if err := tracker.Record(ctx, errors.New(strings.Repeat("ü", MaxMessageLength+10)), moment); err != nil {
		t.Fatal(err)
	}
	current := tracker.Current()
	if len([]rune(current.Message)) != MaxMessageLength || !current.OccurredAt.Equal(moment) || len(saved) != 1 {
		t.Fatalf("error: got %d characters at %v, saved %d", len([]rune(current.Message)), current.OccurredAt, len(saved))
	}

	// 3. Success clears it
	if err := tracker.Record(ctx, nil, moment); err != nil || tracker.Current().IsSet() || len(saved) != 2 {
		t.Fatalf("clear: %v, %+v, saved %d", err, tracker.Current(), len(saved))
	}
}

// TestTrackerSaveFails checks that memory keeps the old value when saving fails.
func TestTrackerSaveFails(t *testing.T) {
	saveError := errors.New("database down")
	tracker := NewTracker(LastError{}, func(context.Context, LastError) error { return saveError })
	if err := tracker.Record(context.Background(), errors.New("boom"), time.Now()); !errors.Is(err, saveError) {
		t.Fatalf("expected the save error, got %v", err)
	}
	if tracker.Current().IsSet() {
		t.Fatalf("memory must not change when saving fails")
	}
	var nilTracker *Tracker
	if nilTracker.Current().IsSet() {
		t.Fatalf("nil tracker must report no error")
	}
}

// TestRecordedMessageIsStorable checks that whatever the other side answered can be saved: PostgreSQL refuses NUL and
// broken UTF-8, for example the Latin-1 umlauts of a mail server.
func TestRecordedMessageIsStorable(t *testing.T) {
	var saved LastError
	tracker := NewTracker(LastError{}, func(_ context.Context, lastError LastError) error {
		saved = lastError
		return nil
	})
	if err := tracker.Record(t.Context(), errors.New("refused: 550 Empf\xe4nger bad\x00 für ä"), time.Now()); err != nil {
		t.Fatal(err)
	}
	if want := "refused: 550 Empfnger bad für ä"; saved.Message != want || tracker.Current().Message != want {
		t.Errorf("saved %q, in memory %q, want %q", saved.Message, tracker.Current().Message, want)
	}
}
