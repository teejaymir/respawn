package app

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// TestSynchronizeIfUsable checks what the log gets to see of a failed synchronisation: a shutdown is
// no failure, a run that took longer than its time limit is one, and without a usable connection
// nothing runs at all.
func TestSynchronizeIfUsable(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()
	testCases := []struct {
		name       string
		ctx        context.Context
		isUsable   bool
		err        error
		wantsRun   bool
		wantsEntry bool
	}{
		{"success", context.Background(), true, nil, true, false},
		{"failure", context.Background(), true, errors.New("discord is down"), true, true},
		{"shutdown", cancelled, true, context.Canceled, true, false},
		{"time limit", expired, true, context.DeadlineExceeded, true, true},
		{"connection off", context.Background(), false, errors.New("not called"), false, false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			var logged bytes.Buffer
			hasRun := false
			synchronizeIfUsable(testCase.ctx, func() bool { return testCase.isUsable }, func(context.Context) (int, error) {
				hasRun = true
				return 0, testCase.err
			}, slog.New(slog.NewTextHandler(&logged, nil)), "sync failed")
			if hasRun != testCase.wantsRun {
				t.Errorf("run = %v, want %v", hasRun, testCase.wantsRun)
			}
			if hasEntry := strings.Contains(logged.String(), "sync failed"); hasEntry != testCase.wantsEntry {
				t.Errorf("log entry = %v, want %v: %s", hasEntry, testCase.wantsEntry, logged.String())
			}
		})
	}
}
