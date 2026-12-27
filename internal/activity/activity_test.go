package activity

import (
	"testing"
	"time"
)

// newTestTracker returns a tracker with a window of five minutes and a clock the test moves by hand.
func newTestTracker(maxEntries int) (*Tracker, *time.Time) {
	currentTime := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	tracker := NewTracker(5*time.Minute, maxEntries)
	tracker.now = func() time.Time { return currentTime }
	return tracker, &currentTime
}

// TestCountsDistinctMembersAndGuests: the same account or guest counts once, accounts and guests
// are counted apart, and different User-Agents behind one address are different guests.
func TestCountsDistinctMembersAndGuests(t *testing.T) {
	tracker, _ := newTestTracker(100)
	tracker.RecordMember(1)
	tracker.RecordMember(1)
	tracker.RecordMember(2)
	tracker.RecordGuest("203.0.113.5", "Firefox")
	tracker.RecordGuest("203.0.113.5", "Firefox")
	tracker.RecordGuest("203.0.113.5", "Chrome")
	tracker.RecordGuest("203.0.113.6", "Firefox")
	if got := tracker.Counts(); got != (Counts{Members: 2, Guests: 3}) {
		t.Errorf("counts = %+v, want 2 members and 3 guests", got)
	}
}

// TestCountsForgetVisitsAfterTheWindow: a visit counts for the window and not a second longer, and
// a new visit renews it.
func TestCountsForgetVisitsAfterTheWindow(t *testing.T) {
	tracker, currentTime := newTestTracker(100)
	tracker.RecordMember(1)
	tracker.RecordGuest("203.0.113.5", "Firefox")
	*currentTime = currentTime.Add(4*time.Minute + 59*time.Second)
	if got := tracker.Counts(); got != (Counts{Members: 1, Guests: 1}) {
		t.Errorf("shortly before the end of the window: %+v, want 1 and 1", got)
	}
	tracker.RecordMember(1) // renewed
	*currentTime = currentTime.Add(2 * time.Minute)
	if got := tracker.Counts(); got != (Counts{Members: 1, Guests: 0}) {
		t.Errorf("after the window: %+v, want the renewed member only", got)
	}
	*currentTime = currentTime.Add(10 * time.Minute)
	if got := tracker.Counts(); got != (Counts{}) {
		t.Errorf("long after: %+v, want nothing", got)
	}
}

// TestGuestsAreNotStoredAsAddresses: the tracker's keys are hashes, they contain neither the
// address nor the User-Agent, and two trackers (two process starts) hash differently.
func TestGuestsAreNotStoredAsAddresses(t *testing.T) {
	first, _ := newTestTracker(100)
	second, _ := newTestTracker(100)
	first.RecordGuest("203.0.113.5", "Firefox")
	for guestHash := range first.guests {
		if len(guestHash) != 32 {
			t.Errorf("key length = %d, want a SHA-256 hash of 32 bytes", len(guestHash))
		}
		if guestHash == "203.0.113.5" || guestHash == "Firefox" {
			t.Errorf("the key is the plain value")
		}
	}
	if first.hashGuest("203.0.113.5", "Firefox") == second.hashGuest("203.0.113.5", "Firefox") {
		t.Errorf("two trackers hash the same guest equally, the key is not random")
	}
	if first.hashGuest("ab", "c") == first.hashGuest("a", "bc") {
		t.Errorf("address and User-Agent run together")
	}
}

// TestCapStopsTheCountButKnownVisitorsStayAndExpiredOnesMakeRoom: a full set takes no new entries,
// still renews known ones, and takes new ones again once old entries have expired.
func TestCapStopsTheCountButKnownVisitorsStayAndExpiredOnesMakeRoom(t *testing.T) {
	tracker, currentTime := newTestTracker(3)
	for userID := int64(1); userID <= 5; userID++ {
		tracker.RecordMember(userID)
	}
	for _, address := range []string{"a", "b", "c", "d", "e"} {
		tracker.RecordGuest(address, "Firefox")
	}
	if got := tracker.Counts(); got != (Counts{Members: 3, Guests: 3}) {
		t.Fatalf("full tracker: %+v, want both stopped at the cap of 3", got)
	}
	tracker.RecordMember(1) // known: allowed
	*currentTime = currentTime.Add(6 * time.Minute)
	tracker.RecordMember(9)
	tracker.RecordGuest("z", "Firefox")
	if got := tracker.Counts(); got != (Counts{Members: 1, Guests: 1}) {
		t.Errorf("after the window: %+v, want only the new visitors", got)
	}
}
