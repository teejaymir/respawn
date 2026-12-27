package ratelimit

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// ---------- Window: blocked keys and reports ----------

// TestWindowBlocked checks count and end of a block, also when more events than the limit were
// recorded (parallel failures): then the oldest event leaving the window frees no slot yet.
func TestWindowBlocked(t *testing.T) {
	limiter, currentTime := newTestWindow(2, time.Hour)
	startedAt := *currentTime
	limiter.Record("below")
	for range 3 {
		limiter.Record("over")
		*currentTime = currentTime.Add(time.Minute)
	}

	blockedKeys := limiter.Blocked()
	if len(blockedKeys) != 1 || blockedKeys[0].Key != "over" || blockedKeys[0].Count != 3 {
		t.Fatalf("Blocked = %+v, want only the key over the limit with 3 events", blockedKeys)
	}
	blockedUntil := blockedKeys[0].BlockedUntil
	if want := startedAt.Add(time.Minute + time.Hour); !blockedUntil.Equal(want) {
		t.Errorf("blocked until %v, want %v (end of the second event)", blockedUntil, want)
	}
	*currentTime = blockedUntil
	if limiter.Allows("over") {
		t.Error("allowed before the block ended")
	}
	*currentTime = blockedUntil.Add(time.Second)
	if !limiter.Allows("over") || len(limiter.Blocked()) != 0 {
		t.Error("still blocked after BlockedUntil")
	}
}

// TestWindowReportsBlockOnce checks when the listener hears of a block: Record at the limit, Allow
// at the first refusal, then not again until the key is reset or the window is over.
func TestWindowReportsBlockOnce(t *testing.T) {
	newReportingWindow := func() (*Window, *time.Time, *int) {
		limiter, currentTime := newTestWindow(2, time.Hour)
		reportCount := 0
		limiter.SetBlockListener(func(string, time.Time) { reportCount++ })
		return limiter, currentTime, &reportCount
	}

	t.Run("record", func(t *testing.T) {
		limiter, currentTime, reportCount := newReportingWindow()
		limiter.Record("key")
		if *reportCount != 0 {
			t.Fatal("reported below the limit")
		}
		for range 4 {
			limiter.Record("key")
		}
		if *reportCount != 1 {
			t.Fatalf("%d reports at the limit, want 1", *reportCount)
		}
		if reportedAt := limiter.Blocked()[0].ReportedAt; !reportedAt.Equal(*currentTime) {
			t.Errorf("ReportedAt = %v, want %v", reportedAt, *currentTime)
		}
		limiter.Reset("key")
		limiter.Record("key")
		limiter.Record("key")
		if *reportCount != 2 {
			t.Errorf("%d reports after Reset and a new block, want 2", *reportCount)
		}
		*currentTime = currentTime.Add(2 * time.Hour)
		limiter.Record("key")
		limiter.Record("key")
		if *reportCount != 3 {
			t.Errorf("%d reports after the window, want 3", *reportCount)
		}
	})

	t.Run("allow", func(t *testing.T) {
		limiter, _, reportCount := newReportingWindow()
		limiter.Allow("key")
		limiter.Allow("key")
		blockedKeys := limiter.Blocked()
		if *reportCount != 0 || len(blockedKeys) != 1 || !blockedKeys[0].ReportedAt.IsZero() {
			t.Fatalf("limit used up: %d reports, blocked %+v; want no report but one blocked key", *reportCount, blockedKeys)
		}
		for range 5 {
			limiter.Allow("key")
		}
		if *reportCount != 1 {
			t.Errorf("%d reports after 5 refusals, want 1", *reportCount)
		}
		limiter.Release("key")
		limiter.Allow("key")
		limiter.Allow("key")
		if *reportCount != 1 {
			t.Errorf("%d reports after Release within the same block, want 1", *reportCount)
		}
	})

	t.Run("sliding", func(t *testing.T) {
		// A client that never stops trying is reported once per window, not once per freed slot.
		limiter, currentTime, reportCount := newReportingWindow()
		for range 4 * 60 {
			limiter.Allow("key")
			*currentTime = currentTime.Add(time.Minute)
		}
		if *reportCount < 2 || *reportCount > 4 {
			t.Errorf("%d reports in four hours of trying, want about one per hour", *reportCount)
		}
	})
}

// TestWindowReportsParallelBlockOnce checks that parallel refusals report one block once.
func TestWindowReportsParallelBlockOnce(t *testing.T) {
	limiter := NewWindow(1, time.Hour)
	var reportCount atomic.Int64
	limiter.SetBlockListener(func(string, time.Time) { reportCount.Add(1) })
	var attempts sync.WaitGroup
	for range 50 {
		attempts.Go(func() { limiter.Allow("key") })
	}
	attempts.Wait()
	if count := reportCount.Load(); count != 1 {
		t.Errorf("%d reports, want 1", count)
	}
}

// TestWindowForgetsReports checks that no report outlives the events of its key (memory).
func TestWindowForgetsReports(t *testing.T) {
	limiter, currentTime := newTestWindow(1, time.Minute)
	limiter.SetBlockListener(func(string, time.Time) {})
	limiter.Record("first")
	limiter.Record("second")
	limiter.Release("first")
	*currentTime = currentTime.Add(time.Hour)
	limiter.Blocked()
	if count := len(limiter.reportedAt); count != 0 {
		t.Errorf("%d reports left, want 0", count)
	}
}

// ---------- Registry ----------

// TestRegistry checks listing, finding and lifting blocks of several limiters and the listener.
func TestRegistry(t *testing.T) {
	registry := NewRegistry()
	type report struct {
		limiter LimiterName
		subject Subject
	}
	var reports []report
	registry.SetBlockListener(func(limiter LimiterName, subject Subject, _ time.Time) {
		reports = append(reports, report{limiter, subject})
	})
	registrations, resets := NewWindow(1, time.Hour), NewWindow(1, time.Hour)
	registry.Register(
		Limiter{Name: LimiterRegistration, Window: registrations, Describe: DescribeClientNetwork},
		Limiter{Name: LimiterPasswordReset, Window: resets, Describe: DescribeClientNetwork})

	// 1. The same key in two limiters gives two blocks with different opaque IDs
	const network = "192.0.2.1"
	for range 2 {
		registrations.Allow(network)
		resets.Allow(network)
	}
	blocks := registry.Blocks()
	if len(blocks) != 2 || blocks[0].ID == blocks[1].ID {
		t.Fatalf("Blocks = %+v, want two with different IDs", blocks)
	}
	if want := []report{{LimiterRegistration, Subject{ClientNetwork: network}}, {LimiterPasswordReset, Subject{ClientNetwork: network}}}; len(reports) != 2 || reports[0] != want[0] || reports[1] != want[1] {
		t.Errorf("reports = %+v, want %+v", reports, want)
	}
	for _, block := range blocks {
		if len(block.ID) != 32 || strings.Contains(block.ID, network) {
			t.Errorf("ID %q is not opaque", block.ID)
		}
		if found, isFound := registry.Find(block.ID); !isFound || found.Limiter != block.Limiter {
			t.Errorf("Find(%q) = %+v, %v", block.ID, found, isFound)
		}
	}

	// 2. Lifting one leaves the other; the ID is worth nothing afterwards
	if !registry.Unblock(blocks[0].ID) {
		t.Fatal("Unblock found no block")
	}
	if !registrations.Allows(network) || resets.Allows(network) {
		t.Error("Unblock must clear exactly the counter of its block")
	}
	if _, isFound := registry.Find(blocks[0].ID); isFound || registry.Unblock(blocks[0].ID) || registry.Unblock("unknown") {
		t.Error("a lifted or unknown ID still finds a block")
	}

	// 3. Another process has other IDs, so they say nothing about the key
	otherRegistry := NewRegistry()
	if otherRegistry.blockID(Limiter{number: 1}, network) == blocks[1].ID {
		t.Error("IDs of two registries are equal")
	}
}

// TestRegistrySameName checks two windows under one name: each has blocks of its own, which are lifted
// one by one, and a window that is not in force shows none.
func TestRegistrySameName(t *testing.T) {
	const network = "192.0.2.1"
	registry := NewRegistry()
	failures, outages := NewWindow(1, time.Hour), NewWindow(1, time.Hour)
	isInForce := true
	registry.Register(
		Limiter{Name: LimiterLoginPerNetwork, Window: failures, Describe: DescribeClientNetwork},
		Limiter{Name: LimiterLoginPerNetwork, Window: outages, Describe: DescribeClientNetwork, IsInForce: func() bool { return isInForce }})
	failures.Record(network)
	outages.Record(network)

	blocks := registry.Blocks()
	if len(blocks) != 2 || blocks[0].ID == blocks[1].ID {
		t.Fatalf("Blocks = %+v, want two with different IDs", blocks)
	}
	isInForce = false
	if _, isFound := registry.Find(blocks[1].ID); isFound || len(registry.Blocks()) != 1 {
		t.Errorf("Blocks = %+v, want only the one in force", registry.Blocks())
	}
	isInForce = true
	if !registry.Unblock(blocks[1].ID) || failures.Allows(network) || !outages.Allows(network) {
		t.Error("Unblock must clear exactly the window of its block")
	}
}
