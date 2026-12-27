// Background tasks and serving: the tickers and the Discord gateway that run next to the web
// server, and the common way of starting and stopping both (used by cmd/server and the
// screenshot server under scripts/docs-screenshots/server).

package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"
)

// ---------- Background tasks ----------

// BackgroundTasks runs goroutines next to the web server and stops them in an orderly way.
//
// It has two contexts on purpose: stopping ends with Stop – the loops of RunPeriodically do
// not start another run and long-running tasks (the Discord gateway) close their connection.
// A run that is already in progress, however, gets the running context, which only ends when
// Stop's wait is over. So a payment capture or a sent notification is still written to the
// database instead of failing with "context canceled" halfway (and being sent again after
// the restart); only a run that hangs is aborted. What a run tells other areas through a hook
// (internal/hooks) has a time limit of its own and is not aborted with it.
type BackgroundTasks struct {
	stopping       context.Context
	cancelStopping context.CancelFunc
	running        context.Context
	cancelRunning  context.CancelFunc
	waitGroup      sync.WaitGroup
}

// NewBackgroundTasks returns an empty set of tasks; start them with Go or RunPeriodically
// and end them with Stop.
func NewBackgroundTasks() *BackgroundTasks {
	tasks := &BackgroundTasks{}
	tasks.stopping, tasks.cancelStopping = context.WithCancel(context.Background())
	tasks.running, tasks.cancelRunning = context.WithCancel(context.Background())
	return tasks
}

// Go runs task in its own goroutine. Its ctx ends when Stop is called; the task must then
// return soon (Stop waits for it).
func (tasks *BackgroundTasks) Go(task func(ctx context.Context)) {
	tasks.waitGroup.Go(func() { task(tasks.stopping) })
}

// RunPeriodically calls task after firstDelay (0 = immediately), then every interval after
// the previous run has finished and additionally whenever wakeups delivers (nil = never),
// until Stop is called. Runs never overlap. The ctx of a run ends only when Stop gives up
// waiting (see BackgroundTasks), so a run in progress may finish its writes.
func (tasks *BackgroundTasks) RunPeriodically(firstDelay, interval time.Duration, wakeups <-chan struct{},
	task func(ctx context.Context)) {
	tasks.waitGroup.Go(func() {
		timer := time.NewTimer(firstDelay)
		defer timer.Stop()
		for {
			select {
			case <-tasks.stopping.Done():
				return
			case <-timer.C:
			case <-wakeups: // a nil channel never delivers
			}
			// select picks at random when several cases are ready: no new run after Stop
			if tasks.stopping.Err() != nil {
				return
			}
			task(tasks.running)
			timer.Reset(interval)
		}
	})
}

// Stop ends all tasks: it cancels their ctx and waits up to timeout for them to return.
// Runs still in progress after that are aborted (their ctx is cancelled too). It reports
// whether everything ended in time. Calling it again is harmless.
func (tasks *BackgroundTasks) Stop(timeout time.Duration) bool {
	tasks.cancelStopping()
	defer tasks.cancelRunning()
	allDone := make(chan struct{})
	go func() {
		tasks.waitGroup.Wait()
		close(allDone)
	}()
	select {
	case <-allDone:
		return true
	case <-time.After(timeout):
		return false
	}
}

// ---------- Serving ----------

// httpShutdownTimeout is how long running requests may still finish after the stop signal.
const httpShutdownTimeout = 10 * time.Second

// taskShutdownTimeout is how long the shutdown waits for the background tasks afterwards
// (a ticker run in progress, the gateway saying goodbye to Discord).
const taskShutdownTimeout = 5 * time.Second

// Serve runs httpServer until ctx ends (Ctrl+C, SIGTERM) or the server fails (port in use)
// and then shuts down in order, in both cases the same way:
//
//  1. the HTTP server takes no new connections, running requests may finish
//     (httpShutdownTimeout);
//  2. the background tasks stop (taskShutdownTimeout): no new ticker runs, the gateway closes
//     the connection to Discord (close 1000, so the bot goes offline at once).
//
// Only when Serve has returned may the caller close the database pool – nothing uses it any
// more. The error is the one of the server or of the shutdown; a normal stop returns nil.
func Serve(ctx context.Context, httpServer *http.Server, tasks *BackgroundTasks, log *slog.Logger) error {
	serverErrors := make(chan error, 1)
	go func() {
		serverErrors <- httpServer.ListenAndServe()
	}()

	var serveError error
	select {
	case serveError = <-serverErrors:
	case <-ctx.Done():
		log.Info("shutting down …")
	}

	shutdownContext, cancelShutdown := context.WithTimeout(context.Background(), httpShutdownTimeout)
	defer cancelShutdown()
	shutdownError := httpServer.Shutdown(shutdownContext)
	if !tasks.Stop(taskShutdownTimeout) {
		log.Warn("background tasks did not stop in time")
	}

	if errors.Is(serveError, http.ErrServerClosed) {
		serveError = nil
	}
	return errors.Join(serveError, shutdownError)
}
