// Package ratelimit counts events per key within a sliding time window, in memory and per
// instance. A restart resets the counters. That is acceptable: most windows last up to an hour, and the longest,
// 24 hours for the notices about a changed address, only keeps a mailbox from being flooded.
//
// It is shared by the login lockout, the registration protection and the limit for taken addresses (internal/account), the
// requests for confirmation and reset mails and the notices about a changed address
// (internal/emailconfirm, internal/passwordreset), the
// nickname lookup of a payment (internal/payments) and the bounds of the security incidents
// (internal/security).
//
// The AttemptLimiter (attempts.go) is for passwords: it also counts the attempts that are still being
// checked. The Registry (registry.go) collects the windows that turn visitors away, so that
// Admin → Sicherheit can list the active blocks and lift them.
package ratelimit

import (
	"net/netip"
	"strconv"
	"sync"
	"time"
)

// maxTrackedKeys bounds the memory: beyond it, expired entries of all keys are removed.
const maxTrackedKeys = 10_000

// ---------- Window ----------

// Window counts events per key within a sliding time window. It is safe for concurrent use.
type Window struct {
	mutex     sync.Mutex
	maxEvents int
	window    time.Duration
	events    map[string][]time.Time // times of the events per key
	// reportedAt is when the block of a key was passed to onBlocked. An entry lives as long as the
	// key has events, at most one window, so one block is reported once and not per refused request.
	reportedAt map[string]time.Time
	// onBlocked hears about new blocks (SetBlockListener); nil = nobody.
	onBlocked func(key string, blockedAt time.Time)
	// now returns the current time; tests replace it.
	now func() time.Time
}

// NewWindow allows maxEvents (at least 1) events per key within window.
func NewWindow(maxEvents int, window time.Duration) *Window {
	return &Window{maxEvents: maxEvents, window: window, events: map[string][]time.Time{},
		reportedAt: map[string]time.Time{}, now: time.Now}
}

// SetBlockListener sets the function that hears about every new block: Record calls it when a key
// reaches the limit, Allow when it refuses a key for the first time. It is called once per block,
// at most once per key and window, in the goroutine of the caller and without the lock held. Call
// it before the window is used.
func (counter *Window) SetBlockListener(listener func(key string, blockedAt time.Time)) {
	counter.onBlocked = listener
}

// Allows reports whether one more event is allowed for key. It does not count anything.
func (counter *Window) Allows(key string) bool {
	counter.mutex.Lock()
	defer counter.mutex.Unlock()
	return len(counter.removeExpired(key, counter.now())) < counter.maxEvents
}

// Record counts one event for key.
func (counter *Window) Record(key string) {
	reportBlock := counter.recordUnreported(key)
	reportBlock()
}

// Allow reports whether one more event is allowed for key and, if so, counts it. Checking and
// counting happen under one lock, so parallel requests cannot slip past the limit.
func (counter *Window) Allow(key string) bool {
	counter.mutex.Lock()
	now := counter.now()
	isAllowed := len(counter.removeExpired(key, now)) < counter.maxEvents
	if isAllowed {
		counter.record(key, now)
	}
	// Only a refusal is a block: whoever used up the limit exactly has not been turned away yet.
	isNewBlock := !isAllowed && counter.markReported(key, now)
	counter.mutex.Unlock()
	if isNewBlock {
		counter.onBlocked(key, now)
	}
	return isAllowed
}

// Release takes back the most recent event of key. It is the other half of Allow for work that
// is counted before it is done (so parallel requests cannot all slip past the limit while the
// first one is still running) and that then does not happen, e.g. a registration that fails
// because the nickname is taken: such an attempt must not use up the limit of a whole network.
func (counter *Window) Release(key string) {
	counter.mutex.Lock()
	defer counter.mutex.Unlock()
	eventTimes := counter.events[key]
	if len(eventTimes) <= 1 {
		counter.forget(key)
		return
	}
	counter.events[key] = eventTimes[:len(eventTimes)-1]
}

// Reset clears the events of key; a block ends at once.
func (counter *Window) Reset(key string) {
	counter.mutex.Lock()
	defer counter.mutex.Unlock()
	counter.forget(key)
}

// ---------- Blocked keys ----------

// BlockedKey is a key whose next event would be refused.
type BlockedKey struct {
	Key   string
	Count int // events counted in the window
	// BlockedUntil is when enough events have expired for the next one to be allowed.
	BlockedUntil time.Time
	// ReportedAt is when the block listener heard of the block; zero while nobody has been refused
	// yet (Allow) or without a listener.
	ReportedAt time.Time
}

// Blocked returns the keys at or over the limit right now, in no particular order.
func (counter *Window) Blocked() []BlockedKey {
	counter.mutex.Lock()
	defer counter.mutex.Unlock()
	now := counter.now()
	var blockedKeys []BlockedKey
	for key := range counter.events {
		eventTimes := counter.removeExpired(key, now)
		if len(eventTimes) < counter.maxEvents {
			continue
		}
		// Parallel failures can push the count over the limit (Record does not check it), so it is
		// not always the oldest event whose end frees a slot.
		freeingEvent := eventTimes[len(eventTimes)-counter.maxEvents]
		blockedKeys = append(blockedKeys, BlockedKey{Key: key, Count: len(eventTimes),
			BlockedUntil: freeingEvent.Add(counter.window), ReportedAt: counter.reportedAt[key]})
	}
	return blockedKeys
}

// ---------- Internal ----------

// count returns how many events of key are in the window.
func (counter *Window) count(key string) int {
	counter.mutex.Lock()
	defer counter.mutex.Unlock()
	return len(counter.removeExpired(key, counter.now()))
}

// recordUnreported counts one event for key like Record, but leaves telling the block listener to the
// caller: reportBlock does it if the event was a new block. The listener may take a while, so a caller
// that holds a lock of its own releases it first.
func (counter *Window) recordUnreported(key string) (reportBlock func()) {
	counter.mutex.Lock()
	defer counter.mutex.Unlock()
	now := counter.now()
	counter.record(key, now)
	if len(counter.events[key]) >= counter.maxEvents && counter.markReported(key, now) {
		return func() { counter.onBlocked(key, now) }
	}
	return func() {}
}

// markReported reports whether the block of key is new to the listener and remembers it; the mutex
// must be held and the expired entries of key removed.
func (counter *Window) markReported(key string, now time.Time) bool {
	if counter.onBlocked == nil {
		return false
	}
	if _, isReported := counter.reportedAt[key]; isReported {
		return false
	}
	counter.reportedAt[key] = now
	return true
}

// forget removes everything known about key; the mutex must be held.
func (counter *Window) forget(key string) {
	delete(counter.events, key)
	delete(counter.reportedAt, key)
}

// record appends an event at now; the mutex must be held.
func (counter *Window) record(key string, now time.Time) {
	counter.events[key] = append(counter.removeExpired(key, now), now)

	// Limit memory: occasionally remove all expired entries.
	if len(counter.events) > maxTrackedKeys {
		for otherKey := range counter.events {
			counter.removeExpired(otherKey, now)
		}
	}
}

// removeExpired removes the expired events of a key (and its expired report) and returns the
// remaining ones; the mutex must be held.
func (counter *Window) removeExpired(key string, now time.Time) []time.Time {
	eventTimes := counter.events[key]
	firstValid := 0
	for firstValid < len(eventTimes) && now.Sub(eventTimes[firstValid]) > counter.window {
		firstValid++
	}
	eventTimes = eventTimes[firstValid:]
	if len(eventTimes) == 0 {
		counter.forget(key)
		return nil
	}
	if reportedAt, isReported := counter.reportedAt[key]; isReported && now.Sub(reportedAt) > counter.window {
		delete(counter.reportedAt, key)
	}
	counter.events[key] = eventTimes
	return eventTimes
}

// ---------- Keys ----------

// UserKey is the key of an account in limiters that count per account.
func UserKey(userID int64) string {
	return strconv.FormatInt(userID, 10)
}

// DescribeUser is the Describe function of limiters whose key is UserKey.
func DescribeUser(key string) Subject {
	userID, err := strconv.ParseInt(key, 10, 64)
	if err != nil {
		return Subject{}
	}
	return Subject{UserID: userID}
}

// ClientNetworkKey returns the key of a client address: IPv4 addresses (also IPv4-mapped IPv6
// ones) as they are, IPv6 addresses shortened to their /64 network, because one connection
// usually has a whole /64 and single addresses would give a client unlimited keys. Anything
// that is no IP address is used unchanged.
func ClientNetworkKey(clientIP string) string {
	return networkKey(clientIP, 64)
}

// ClientSiteKey is ClientNetworkKey with the /48 network of an IPv6 address: a connection has at least a /64, often a /56 and rarely
// more than a /48. Neighbours of the same provider may share one, so nobody may be turned away for it. It is good for taking turns.
func ClientSiteKey(clientIP string) string {
	return networkKey(clientIP, 48)
}

// networkKey is the key of a client address with IPv6 addresses shortened to prefixLength bits (see ClientNetworkKey).
func networkKey(clientIP string, prefixLength int) string {
	address, err := netip.ParseAddr(clientIP)
	if err != nil {
		return clientIP
	}
	address = address.Unmap()
	if address.Is4() {
		return address.String()
	}
	network, err := address.WithZone("").Prefix(prefixLength)
	if err != nil {
		return clientIP
	}
	return network.String()
}
