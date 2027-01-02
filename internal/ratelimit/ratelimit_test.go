package ratelimit

import (
	"fmt"
	"testing"
	"time"
)

// newTestWindow builds a Window whose clock the test controls through the returned pointer.
func newTestWindow(maxEvents int, window time.Duration) (*Window, *time.Time) {
	currentTime := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	limiter := NewWindow(maxEvents, window)
	limiter.now = func() time.Time { return currentTime }
	return limiter, &currentTime
}

// TestWindowAllowCountsOnlyAllowed checks that Allow counts allowed events only and refuses
// once the limit is reached.
func TestWindowAllowCountsOnlyAllowed(t *testing.T) {
	limiter, _ := newTestWindow(2, time.Hour)
	for i := range 2 {
		if !limiter.Allow("key") {
			t.Fatalf("event %d refused before the limit", i+1)
		}
	}
	for range 5 {
		if limiter.Allow("key") {
			t.Fatal("event allowed beyond the limit")
		}
	}
	if count := len(limiter.events["key"]); count != 2 {
		t.Errorf("%d events stored, want 2 (refused ones must not count)", count)
	}
	if !limiter.Allow("other") {
		t.Error("other key refused, want allowed")
	}
}

// TestWindowReleaseGivesBackOneEvent checks that Release frees exactly one slot of a key and
// leaves other keys and an empty key alone.
func TestWindowReleaseGivesBackOneEvent(t *testing.T) {
	limiter, _ := newTestWindow(2, time.Hour)
	limiter.Release("key") // nothing recorded yet: must not fail
	limiter.Allow("key")
	limiter.Allow("key")
	limiter.Allow("other")
	if limiter.Allow("key") {
		t.Fatal("third event allowed, want refused")
	}
	limiter.Release("key")
	if !limiter.Allow("key") {
		t.Error("event refused after Release, want allowed")
	}
	if limiter.Allow("key") {
		t.Error("Release freed more than one slot")
	}
	// "other" holds one event; with a limit of two exactly one more fits.
	isSecondOtherAllowed := limiter.Allow("other")
	isThirdOtherAllowed := limiter.Allow("other")
	if !isSecondOtherAllowed || isThirdOtherAllowed {
		t.Error("Release of one key changed another key")
	}
}

// TestWindowAllowsDoesNotCount checks that Allows only checks and Record counts.
func TestWindowAllowsDoesNotCount(t *testing.T) {
	limiter, _ := newTestWindow(1, time.Hour)
	for range 3 {
		if !limiter.Allows("key") {
			t.Fatal("Allows refused although nothing was recorded")
		}
	}
	limiter.Record("key")
	if limiter.Allows("key") {
		t.Error("Allows true after the limit was recorded")
	}
}

// TestWindowExpiry checks that events leave the window and expired keys are removed.
func TestWindowExpiry(t *testing.T) {
	limiter, currentTime := newTestWindow(1, time.Minute)
	limiter.Record("key")
	if limiter.Allows("key") {
		t.Fatal("allowed right after the event, want refused")
	}
	*currentTime = currentTime.Add(2 * time.Minute)
	if !limiter.Allows("key") {
		t.Error("still refused after the window")
	}
	if _, isTracked := limiter.events["key"]; isTracked {
		t.Error("expired key was not removed")
	}
}

// TestWindowReset checks that Reset clears one key only.
func TestWindowReset(t *testing.T) {
	limiter, _ := newTestWindow(1, time.Hour)
	limiter.Record("first")
	limiter.Record("second")
	limiter.Reset("first")
	if !limiter.Allows("first") {
		t.Error("first key still refused after Reset")
	}
	if limiter.Allows("second") {
		t.Error("second key cleared by Reset of the first")
	}
}

// TestWindowMemoryBound checks that expired keys are removed once more than 10 000 keys exist.
func TestWindowMemoryBound(t *testing.T) {
	limiter, currentTime := newTestWindow(5, time.Minute)
	longAgo := currentTime.Add(-time.Hour)
	for i := range maxTrackedKeys + 1 {
		limiter.events[fmt.Sprintf("key-%d", i)] = []time.Time{longAgo}
	}
	limiter.Record("fresh")
	if count := len(limiter.events); count != 1 {
		t.Errorf("%d keys left after the cleanup, want 1", count)
	}
}

// TestClientNetworkKey checks the key of client addresses: IPv4 as it is, IPv6 per /64.
func TestClientNetworkKey(t *testing.T) {
	cases := map[string]string{
		"192.0.2.1":            "192.0.2.1",
		"::ffff:192.0.2.1":     "192.0.2.1",
		"2001:db8:1:2:3:4:5:6": "2001:db8:1:2::/64",
		"2001:db8:1:2:bbbb::2": "2001:db8:1:2::/64",
		"fe80::1%eth0":         "fe80::/64",
		"::1":                  "::/64",
		"not an address":       "not an address",
		"":                     "",
	}
	for clientIP, want := range cases {
		if got := ClientNetworkKey(clientIP); got != want {
			t.Errorf("ClientNetworkKey(%q) = %q, want %q", clientIP, got, want)
		}
	}
}

// TestClientSiteKey checks the wider key: IPv4 as it is, IPv6 per /48.
func TestClientSiteKey(t *testing.T) {
	cases := map[string]string{
		"192.0.2.1":            "192.0.2.1",
		"::ffff:192.0.2.1":     "192.0.2.1",
		"2001:db8:1:2:3:4:5:6": "2001:db8:1::/48",
		"2001:db8:1:ffff::2":   "2001:db8:1::/48",
		"2001:db8:2:2::1":      "2001:db8:2::/48",
		"fe80::1%eth0":         "fe80::/48",
		"not an address":       "not an address",
		"":                     "",
	}
	for clientIP, want := range cases {
		if got := ClientSiteKey(clientIP); got != want {
			t.Errorf("ClientSiteKey(%q) = %q, want %q", clientIP, got, want)
		}
	}
}
