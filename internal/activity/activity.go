// Package activity counts who has used the site in the last few minutes: logged-in accounts and
// guests. Admin → Übersicht shows the two numbers ("Gerade aktiv"), nothing else – no nicknames, no
// pages, no addresses.
//
// The counts are an approximation by design. They live in memory, per instance (like the
// blocks of internal/ratelimit): after a restart they start from zero, and with several
// instances each counts its own visitors. Guests have no session, so they are told apart by a hash of
// client address and User-Agent – two people behind the same address with the same browser count
// once, one person who changes network counts twice. The hash is an HMAC with a random key
// that is created at every start and kept only in memory: what the tracker holds cannot be turned
// back into an address, not even by the operator, and nothing is written to the database or the log.
//
// Both sets are capped (Tracker.maxEntries): a scanner that sends requests from thousands of
// addresses cannot make the tracker grow without bound – the number then stops at the cap until
// older visits expire. internal/server feeds the tracker from a middleware (activity.go there),
// internal/admin shows the counts.
package activity

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"sync"
	"time"
)

// DefaultWindow is how long a visit counts as "active": the last five minutes.
const DefaultWindow = 5 * time.Minute

// DefaultMaxEntries caps each of the two sets (accounts, guests).
const DefaultMaxEntries = 10000

// sweepInterval is how often a full tracker looks for expired entries when a new visitor arrives;
// without it every request of a scanner would walk the whole set.
const sweepInterval = time.Second

// Counts is what the overview shows.
type Counts struct {
	Members int // distinct logged-in accounts seen within the window
	Guests  int // distinct visitors without an account seen within the window (approximate)
}

// Tracker remembers when each account and each guest was last seen. It is safe for concurrent use.
type Tracker struct {
	window     time.Duration
	maxEntries int
	// now is time.Now; tests replace it to move through time
	now func() time.Time
	// guestKey is the random HMAC key of this process (see the package comment)
	guestKey []byte

	mutex         sync.Mutex
	members       map[int64]time.Time
	guests        map[string]time.Time
	lastSweepTime time.Time
}

// NewTracker creates a tracker with the given window and cap per set. Both must be positive; the
// defaults are DefaultWindow and DefaultMaxEntries.
func NewTracker(window time.Duration, maxEntries int) *Tracker {
	guestKey := make([]byte, 32)
	// crypto/rand.Read does not return an error (it stops the program if the system has no randomness)
	_, _ = rand.Read(guestKey)
	return &Tracker{window: window, maxEntries: maxEntries, now: time.Now, guestKey: guestKey,
		members: map[int64]time.Time{}, guests: map[string]time.Time{}}
}

// RecordMember notes that the account was seen now. When somebody has taken over an account
// (impersonation), the caller passes the ID of the real person.
func (tracker *Tracker) RecordMember(userID int64) {
	tracker.mutex.Lock()
	defer tracker.mutex.Unlock()
	now := tracker.now()
	if _, isKnown := tracker.members[userID]; !isKnown && len(tracker.members) >= tracker.maxEntries {
		tracker.sweepIfDue(now)
		if len(tracker.members) >= tracker.maxEntries {
			return // full: the count stops at the cap
		}
	}
	tracker.members[userID] = now
}

// RecordGuest notes that a visitor without an account was seen now. Only a hash of the two values
// is kept (see the package comment).
func (tracker *Tracker) RecordGuest(clientAddress, userAgent string) {
	guestHash := tracker.hashGuest(clientAddress, userAgent)
	tracker.mutex.Lock()
	defer tracker.mutex.Unlock()
	now := tracker.now()
	if _, isKnown := tracker.guests[guestHash]; !isKnown && len(tracker.guests) >= tracker.maxEntries {
		tracker.sweepIfDue(now)
		if len(tracker.guests) >= tracker.maxEntries {
			return // full: the count stops at the cap
		}
	}
	tracker.guests[guestHash] = now
}

// Counts returns how many accounts and guests were seen within the window.
func (tracker *Tracker) Counts() Counts {
	tracker.mutex.Lock()
	defer tracker.mutex.Unlock()
	tracker.sweep(tracker.now())
	return Counts{Members: len(tracker.members), Guests: len(tracker.guests)}
}

// hashGuest returns the HMAC of address and User-Agent. The 0 byte between them keeps ("ab", "c")
// and ("a", "bc") apart.
func (tracker *Tracker) hashGuest(clientAddress, userAgent string) string {
	mac := hmac.New(sha256.New, tracker.guestKey)
	mac.Write([]byte(clientAddress))
	mac.Write([]byte{0})
	mac.Write([]byte(userAgent))
	return string(mac.Sum(nil))
}

// sweepIfDue removes expired entries, but at most once per sweepInterval. The caller holds the mutex.
func (tracker *Tracker) sweepIfDue(now time.Time) {
	if now.Sub(tracker.lastSweepTime) < sweepInterval {
		return
	}
	tracker.sweep(now)
}

// sweep removes every entry that is older than the window. The caller holds the mutex.
func (tracker *Tracker) sweep(now time.Time) {
	tracker.lastSweepTime = now
	oldestAllowed := now.Add(-tracker.window)
	for userID, seenAt := range tracker.members {
		if seenAt.Before(oldestAllowed) {
			delete(tracker.members, userID)
		}
	}
	for guestHash, seenAt := range tracker.guests {
		if seenAt.Before(oldestAllowed) {
			delete(tracker.guests, guestHash)
		}
	}
}
