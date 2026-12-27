// Package syncgate serialises the talk of one synchronisation (keycloaksync, discordsync)
// with the other system without letting a request wait for a full run.
//
// A full run holds the gate for minutes when the other system is slow; single updates come
// from HTTP requests (profile saved, role changed, account linked). Instead of waiting for
// the run, a single update is queued (Submit): if the gate is free it is applied at once,
// before Submit returns; if a run holds it, Submit returns at once and the holder applies
// the queued updates when it is done – under the same gate, so nothing interleaves with the
// run and no update is lost (the run itself may have read the account before the change).
//
// Why no update is lost: whoever holds the gate applies the queue before releasing it and
// checks the queue again after releasing it; Submit queues first and only then tries the
// gate. An update queued while the holder is between "queue empty" and "released" is seen by
// that second check, or Submit itself gets the gate.
//
// Imports only the standard library; the packages pass their own update type and apply
// function.
package syncgate

import (
	"context"
	"sync"
	"time"
)

// Gate serialises Run calls and queued updates of type Update. Equal updates queued while the
// gate is held are applied once. The zero value is not usable – create it with New.
type Gate[Update comparable] struct {
	apply         func(ctx context.Context, update Update)
	updateTimeout time.Duration

	// running is held while one caller talks to the other system (a Run or the queue)
	running sync.Mutex

	// queueMutex guards queuedUpdates; it is only held for a moment, never during a call
	queueMutex    sync.Mutex
	queuedUpdates []Update // in submit order, without duplicates
}

// New creates a gate. apply carries out one update; it is called with the gate held and a
// context that is not cancelled with the request that submitted the update (the browser may
// be gone long before a run ends), limited to updateTimeout.
func New[Update comparable](apply func(ctx context.Context, update Update), updateTimeout time.Duration) *Gate[Update] {
	return &Gate[Update]{apply: apply, updateTimeout: updateTimeout}
}

// Submit queues an update and never waits for a running Run: with the gate free the update
// (and anything queued before) is applied before Submit returns, otherwise the current
// holder applies it when done. ctx only passes its values on (logging); its cancellation and
// deadline are dropped on purpose.
func (gate *Gate[Update]) Submit(ctx context.Context, update Update) {
	gate.queue(update)
	if gate.running.TryLock() {
		gate.release(ctx)
	}
}

// Run holds the gate for run – a full run or a single step that must have happened before the
// caller goes on (and therefore waits) – and afterwards applies what was queued meanwhile.
// The queue is applied even if run failed: the queued updates do not depend on the run.
func (gate *Gate[Update]) Run(ctx context.Context, run func()) {
	gate.running.Lock()
	defer gate.release(ctx)
	run()
}

// queue appends update unless an equal one is already waiting.
func (gate *Gate[Update]) queue(update Update) {
	gate.queueMutex.Lock()
	defer gate.queueMutex.Unlock()
	for _, queuedUpdate := range gate.queuedUpdates {
		if queuedUpdate == update {
			return
		}
	}
	gate.queuedUpdates = append(gate.queuedUpdates, update)
}

// takeQueue removes and returns everything queued.
func (gate *Gate[Update]) takeQueue() []Update {
	gate.queueMutex.Lock()
	defer gate.queueMutex.Unlock()
	queuedUpdates := gate.queuedUpdates
	gate.queuedUpdates = nil
	return queuedUpdates
}

// hasQueue reports whether updates are waiting.
func (gate *Gate[Update]) hasQueue() bool {
	gate.queueMutex.Lock()
	defer gate.queueMutex.Unlock()
	return len(gate.queuedUpdates) > 0
}

// release applies the queue and releases the gate; the gate is held on entry. An update
// queued after the last look but before the unlock found the gate taken, so the queue is
// checked once more after the unlock (see the package comment).
func (gate *Gate[Update]) release(ctx context.Context) {
	detached := context.WithoutCancel(ctx)
	for {
		gate.applyQueueAndUnlock(detached)
		if !gate.hasQueue() || !gate.running.TryLock() {
			return // empty, or the new holder applies it
		}
	}
}

// applyQueueAndUnlock applies everything queued until the queue is empty, then releases the
// gate – deferred, so that a panic in an update cannot leave the gate taken for good.
func (gate *Gate[Update]) applyQueueAndUnlock(ctx context.Context) {
	defer gate.running.Unlock()
	for queuedUpdates := gate.takeQueue(); len(queuedUpdates) > 0; queuedUpdates = gate.takeQueue() {
		for _, update := range queuedUpdates {
			gate.applyOne(ctx, update)
		}
	}
}

// applyOne applies one update within its own time limit.
func (gate *Gate[Update]) applyOne(ctx context.Context, update Update) {
	ctx, cancel := context.WithTimeout(ctx, gate.updateTimeout)
	defer cancel()
	gate.apply(ctx, update)
}
