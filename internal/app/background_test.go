// Tests for the background tasks and Serve (no database needed).

package app

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// waitFor polls condition until it holds or the deadline passes.
func waitFor(t *testing.T, description string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", description)
		}
		time.Sleep(time.Millisecond)
	}
}

// TestRunPeriodicallySchedule checks the first run right away, the repetition per interval and
// that no run starts after Stop.
func TestRunPeriodicallySchedule(t *testing.T) {
	tasks := NewBackgroundTasks()
	var runCount atomic.Int32
	tasks.RunPeriodically(0, 5*time.Millisecond, nil, func(ctx context.Context) { runCount.Add(1) })
	waitFor(t, "three runs", func() bool { return runCount.Load() >= 3 })
	if !tasks.Stop(time.Second) {
		t.Fatal("Stop timed out")
	}
	countAtStop := runCount.Load()
	time.Sleep(20 * time.Millisecond)
	if runCount.Load() != countAtStop {
		t.Errorf("runs after Stop: %d → %d", countAtStop, runCount.Load())
	}
}

// TestRunPeriodicallyFirstDelayAndWakeups checks that nothing runs before the first delay
// except on a wakeup, and that every wakeup leads to a run.
func TestRunPeriodicallyFirstDelayAndWakeups(t *testing.T) {
	tasks := NewBackgroundTasks()
	defer tasks.Stop(time.Second)
	wakeups := make(chan struct{})
	var runCount atomic.Int32
	tasks.RunPeriodically(time.Hour, time.Hour, wakeups, func(ctx context.Context) { runCount.Add(1) })

	time.Sleep(10 * time.Millisecond)
	if runCount.Load() != 0 {
		t.Fatalf("%d runs before the first delay", runCount.Load())
	}
	wakeups <- struct{}{}
	waitFor(t, "run after the first wakeup", func() bool { return runCount.Load() == 1 })
	wakeups <- struct{}{}
	waitFor(t, "run after the second wakeup", func() bool { return runCount.Load() == 2 })
}

// TestStopWaitsForRunningTask checks that Stop lets a run in progress finish with a ctx that
// is still alive (its writes must not fail with "context canceled").
func TestStopWaitsForRunningTask(t *testing.T) {
	tasks := NewBackgroundTasks()
	runStarted := make(chan struct{})
	var finishedWithLiveContext atomic.Bool
	tasks.RunPeriodically(0, time.Hour, nil, func(ctx context.Context) {
		close(runStarted)
		time.Sleep(30 * time.Millisecond) // the run is busy while Stop is called
		finishedWithLiveContext.Store(ctx.Err() == nil)
	})
	<-runStarted
	if !tasks.Stop(time.Second) {
		t.Fatal("Stop timed out")
	}
	if !finishedWithLiveContext.Load() {
		t.Error("the run in progress lost its ctx before it finished")
	}
}

// TestStopAbortsHangingTask checks that Stop gives up after the timeout and then cancels the
// ctx of the run, and that Go tasks see the end of their ctx at once.
func TestStopAbortsHangingTask(t *testing.T) {
	tasks := NewBackgroundTasks()
	runStarted := make(chan struct{})
	runAborted := make(chan struct{})
	tasks.RunPeriodically(0, time.Hour, nil, func(ctx context.Context) {
		close(runStarted)
		<-ctx.Done()
		close(runAborted)
	})
	var gatewayStopped atomic.Bool
	tasks.Go(func(ctx context.Context) {
		<-ctx.Done()
		gatewayStopped.Store(true)
	})
	<-runStarted

	if tasks.Stop(20 * time.Millisecond) {
		t.Error("Stop reported success although a run hangs")
	}
	select {
	case <-runAborted:
	case <-time.After(time.Second):
		t.Fatal("the hanging run was not aborted after the timeout")
	}
	waitFor(t, "end of the Go task", gatewayStopped.Load)
}

// TestServeStopsOnContextEnd checks the normal stop: Serve returns nil after ctx ends and has
// stopped the background tasks by then.
func TestServeStopsOnContextEnd(t *testing.T) {
	logOutput := &bytes.Buffer{}
	log := slog.New(slog.NewTextHandler(logOutput, nil))
	tasks := NewBackgroundTasks()
	var taskStopped atomic.Bool
	tasks.Go(func(ctx context.Context) {
		<-ctx.Done()
		taskStopped.Store(true)
	})
	httpServer := &http.Server{Addr: "127.0.0.1:0", Handler: http.NotFoundHandler(), ReadHeaderTimeout: time.Second}

	ctx, cancel := context.WithCancel(context.Background())
	serveResult := make(chan error, 1)
	go func() { serveResult <- Serve(ctx, httpServer, tasks, log) }()
	time.Sleep(20 * time.Millisecond)
	cancel()

	select {
	case err := <-serveResult:
		if err != nil {
			t.Errorf("Serve returned %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return after the stop signal")
	}
	if !taskStopped.Load() {
		t.Error("Serve returned before the background tasks stopped")
	}
	if !strings.Contains(logOutput.String(), "shutting down") {
		t.Errorf("no shutdown line in the log: %s", logOutput.String())
	}
}

// TestServeStopsTasksOnServerError checks that a server that cannot start (port in use) takes
// the same shutdown path: the error comes back and the tasks are stopped.
func TestServeStopsTasksOnServerError(t *testing.T) {
	occupiedPort, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupiedPort.Close()

	tasks := NewBackgroundTasks()
	var taskStopped atomic.Bool
	tasks.Go(func(ctx context.Context) {
		<-ctx.Done()
		taskStopped.Store(true)
	})
	httpServer := &http.Server{Addr: occupiedPort.Addr().String(), Handler: http.NotFoundHandler(), ReadHeaderTimeout: time.Second}
	log := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))

	if err := Serve(context.Background(), httpServer, tasks, log); err == nil {
		t.Error("Serve on an occupied port returned no error")
	}
	if !taskStopped.Load() {
		t.Error("background tasks still running after a server error")
	}
}
