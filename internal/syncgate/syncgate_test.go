package syncgate

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"
)

// recorder collects the applied updates and the context they were applied with.
type recorder struct {
	mutex          sync.Mutex
	appliedUpdates []int
	wasCancelled   []bool
}

// apply records one update; it reports whether the context was already done.
func (recorder *recorder) apply(ctx context.Context, update int) {
	recorder.mutex.Lock()
	defer recorder.mutex.Unlock()
	recorder.appliedUpdates = append(recorder.appliedUpdates, update)
	recorder.wasCancelled = append(recorder.wasCancelled, ctx.Err() != nil)
}

// applied returns a copy of the applied updates.
func (recorder *recorder) applied() []int {
	recorder.mutex.Lock()
	defer recorder.mutex.Unlock()
	return slices.Clone(recorder.appliedUpdates)
}

// TestSubmitWithFreeGate checks that an update is applied before Submit returns when no run
// holds the gate – and with a context that survives the cancelled request.
func TestSubmitWithFreeGate(t *testing.T) {
	recorder := &recorder{}
	gate := New(recorder.apply, time.Minute)
	requestContext, cancel := context.WithCancel(context.Background())
	cancel()

	gate.Submit(requestContext, 7)
	if got := recorder.applied(); !slices.Equal(got, []int{7}) {
		t.Fatalf("applied %v, want [7]", got)
	}
	if recorder.wasCancelled[0] {
		t.Fatal("update was applied with the cancelled request context")
	}
}

// TestSubmitDuringRun checks that Submit returns at once while a run holds the gate, and that
// the run applies the queued updates (each once, in order) before Run returns.
func TestSubmitDuringRun(t *testing.T) {
	recorder := &recorder{}
	gate := New(recorder.apply, time.Minute)
	runStarted := make(chan struct{})
	releaseRun := make(chan struct{})
	runDone := make(chan struct{})
	go func() {
		defer close(runDone)
		gate.Run(context.Background(), func() {
			close(runStarted)
			<-releaseRun
		})
	}()
	<-runStarted

	submitted := make(chan struct{})
	go func() {
		defer close(submitted)
		gate.Submit(context.Background(), 1)
		gate.Submit(context.Background(), 2)
		gate.Submit(context.Background(), 1) // already queued
	}()
	select {
	case <-submitted:
	case <-time.After(5 * time.Second):
		t.Fatal("Submit waited for the running run")
	}
	if got := recorder.applied(); len(got) != 0 {
		t.Fatalf("applied %v during the run", got)
	}

	close(releaseRun)
	<-runDone
	if got := recorder.applied(); !slices.Equal(got, []int{1, 2}) {
		t.Fatalf("applied %v after the run, want [1 2]", got)
	}
}

// TestRunAppliesQueueAfterPanic checks that the gate is released when the run panics, so later
// updates still get through.
func TestRunAppliesQueueAfterPanic(t *testing.T) {
	recorder := &recorder{}
	gate := New(recorder.apply, time.Minute)
	func() {
		defer func() { _ = recover() }()
		gate.Run(context.Background(), func() { panic("run failed") })
	}()
	gate.Submit(context.Background(), 3)
	if got := recorder.applied(); !slices.Equal(got, []int{3}) {
		t.Fatalf("applied %v, want [3]", got)
	}
}

// TestConcurrentSubmits checks under load (run with -race) that every submitted update is
// applied once the gate is quiet, however Submit and Run interleave.
func TestConcurrentSubmits(t *testing.T) {
	recorder := &recorder{}
	gate := New(recorder.apply, time.Minute)
	const submitterCount, updatesPerSubmitter = 8, 200
	var waitGroup sync.WaitGroup
	for submitter := range submitterCount {
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			for i := range updatesPerSubmitter {
				gate.Submit(context.Background(), submitter*updatesPerSubmitter+i)
				if i%50 == 0 {
					gate.Run(context.Background(), func() {})
				}
			}
		}()
	}
	waitGroup.Wait()

	got := recorder.applied()
	slices.Sort(got)
	got = slices.Compact(got)
	if len(got) != submitterCount*updatesPerSubmitter {
		t.Fatalf("applied %d distinct updates, want %d", len(got), submitterCount*updatesPerSubmitter)
	}
}
