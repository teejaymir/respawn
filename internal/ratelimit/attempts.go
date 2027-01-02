// Limits for attempts that take a while to check, such as passwords: the attempts that are still being
// checked count as well, otherwise a burst of parallel guesses gets past a limit that only knows the
// failures so far.

package ratelimit

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

// Why an attempt was refused without checking anything.
var (
	// ErrTooManyAttempts: the failures alone reach a limit, so this is a block. It ends with the window.
	ErrTooManyAttempts = errors.New("ratelimit: too many attempts")
	// ErrTooManyRunning: too many attempts are being checked right now, which is over in a moment and no
	// block. It wraps ErrTooManyAttempts, so whoever wants to tell them apart asks for this one first.
	ErrTooManyRunning = fmt.Errorf("%w at the same time", ErrTooManyAttempts)
	// ErrTooManyBusy: too many attempts ended without a result because the server was busy (LimitBusy). A block like
	// ErrTooManyAttempts, which it wraps, but nobody was told of a mistake: whoever shows a message asks for this one first.
	ErrTooManyBusy = fmt.Errorf("%w without a result", ErrTooManyAttempts)
)

// AttemptOutcome is what an attempt turned out to be.
type AttemptOutcome int

const (
	// AttemptNotCounted changes no counter: nobody knows whether the password was right (other system
	// unreachable, internal error), or it was right but does not let the person in. It is
	// the zero value, and also what remains of an attempt that panics.
	AttemptNotCounted AttemptOutcome = iota
	// AttemptFailed: the password was wrong. Counts for the account and for the network.
	AttemptFailed
	// AttemptFailedForAccountOnly counts for the account but not for the network. For failures that a
	// whole hall can run into without guessing: an unknown address while Keycloak is down.
	AttemptFailedForAccountOnly
	// AttemptBusy: the server had no place to check the attempt to its end. Counts for the account, apart from its failures
	// (LimitBusy), and never for the network: in a rush a whole hall gets this answer.
	AttemptBusy
	// AttemptSucceeded: the password was right, even if what should follow failed. Clears the failures and the busy
	// attempts of the account. The failures of the network stay, otherwise an attacker could clear them with a login to
	// an own account.
	AttemptSucceeded
)

// AttemptKeys says whose attempt it is.
type AttemptKeys struct {
	// Account is the key of the account, e.g. UserKey or the typed address together with the network.
	Account string
	// Network is ClientNetworkKey; without LimitNetworks nobody looks at it.
	Network string
}

// AttemptLimiter limits attempts per account and, after LimitNetworks, per network as well. For each key
// it keeps the confirmed failures (a Window, which Admin → Sicherheit shows and clears) apart from the
// attempts that are running right now. Only a failure or, after LimitBusy, a busy attempt that reaches its limit is a block and reaches the
// block listener; a refusal because of running attempts is none. It is safe for concurrent use.
type AttemptLimiter struct {
	accounts *Window
	networks *Window // nil: no limit per network
	// maxRunningPerNetwork bounds the running attempts of a network, apart from its failures.
	maxRunningPerNetwork int
	busy                 *Window // attempts per account that ended with AttemptBusy; nil: no limit for them

	// mutex makes checking and occupying all counters one step, and so does it for ending an attempt.
	// The windows have their own locks, which are only ever taken after this one.
	mutex sync.Mutex
	// The running attempts per key; a key without one has no entry.
	runningPerAccount map[string]int
	runningPerNetwork map[string]int
}

// NewAttemptLimiter allows maxFailures (at least 1) failures within window per account. Running attempts
// count like failures, so no more than maxFailures passwords can ever be guessed at once.
func NewAttemptLimiter(maxFailures int, window time.Duration) *AttemptLimiter {
	return &AttemptLimiter{accounts: NewWindow(maxFailures, window),
		runningPerAccount: map[string]int{}, runningPerNetwork: map[string]int{}}
}

// LimitNetworks adds a limit per network: maxFailures failures within the same window and, apart from
// them, maxRunning attempts at the same time. They are not added up, because a hall full of people behind
// one connection logs in at once. The price is that a burst can exceed maxFailures by up to maxRunning,
// once per window. Call it before the limiter is used.
func (limiter *AttemptLimiter) LimitNetworks(maxFailures, maxRunning int) *AttemptLimiter {
	limiter.networks = NewWindow(maxFailures, limiter.accounts.window)
	limiter.maxRunningPerNetwork = maxRunning
	return limiter
}

// LimitBusy adds a limit for attempts without a result: maxBusy per account within the same window. For checks that
// give away something although they end with AttemptBusy: without it, whoever keeps the server busy can guess for ever. Without
// this limit AttemptBusy counts as little as AttemptNotCounted. Call it before the limiter is used.
func (limiter *AttemptLimiter) LimitBusy(maxBusy int) *AttemptLimiter {
	limiter.busy = NewWindow(maxBusy, limiter.accounts.window)
	return limiter
}

// Attempt runs check unless a limit is reached; then it returns ErrTooManyAttempts, ErrTooManyBusy or ErrTooManyRunning
// and check does not run. Otherwise it returns the error of check. The attempt counts as running exactly as long as check
// runs and ends on every way out, also with a panic – there is nothing the caller could forget or do
// twice. check says how the attempt counts, whatever error it returns.
func (limiter *AttemptLimiter) Attempt(keys AttemptKeys, check func() (AttemptOutcome, error)) error {
	if err := limiter.begin(keys); err != nil {
		return err
	}
	outcome := AttemptNotCounted
	defer func() { limiter.end(keys, outcome) }()
	var err error
	outcome, err = check()
	return err
}

// begin occupies a place in all counters, or in none of them if one is full. If several speak against it, the reason is the failures before
// the busy attempts before the running ones: the running ones are over soonest.
func (limiter *AttemptLimiter) begin(keys AttemptKeys) error {
	limiter.mutex.Lock()
	defer limiter.mutex.Unlock()

	// 1. The failures alone
	accountFailures := limiter.accounts.count(keys.Account)
	if accountFailures >= limiter.accounts.maxEvents || limiter.networks != nil && !limiter.networks.Allows(keys.Network) {
		return ErrTooManyAttempts
	}

	// 2. The attempts without a result alone
	busyCount := 0
	if limiter.busy != nil {
		if busyCount = limiter.busy.count(keys.Account); busyCount >= limiter.busy.maxEvents {
			return ErrTooManyBusy
		}
	}

	// 3. The running attempts: each may still turn out to be a failure, or to end without a result
	running := limiter.runningPerAccount[keys.Account]
	if accountFailures+running >= limiter.accounts.maxEvents || limiter.busy != nil && busyCount+running >= limiter.busy.maxEvents ||
		limiter.networks != nil && limiter.runningPerNetwork[keys.Network] >= limiter.maxRunningPerNetwork {
		return ErrTooManyRunning
	}

	// 4. Occupy
	limiter.runningPerAccount[keys.Account]++
	if limiter.networks != nil {
		limiter.runningPerNetwork[keys.Network]++
	}
	return nil
}

// end turns a running attempt into its outcome. Both happen under one lock: in between, the attempt would
// count twice or not at all.
func (limiter *AttemptLimiter) end(keys AttemptKeys, outcome AttemptOutcome) {
	reportAccount, reportNetwork := func() {}, func() {}
	limiter.mutex.Lock()
	releaseRunning(limiter.runningPerAccount, keys.Account)
	switch outcome {
	case AttemptFailed, AttemptFailedForAccountOnly:
		reportAccount = limiter.accounts.recordUnreported(keys.Account)
	case AttemptBusy:
		if limiter.busy != nil {
			reportAccount = limiter.busy.recordUnreported(keys.Account)
		}
	case AttemptSucceeded:
		limiter.accounts.Reset(keys.Account)
		if limiter.busy != nil {
			limiter.busy.Reset(keys.Account)
		}
	}
	if limiter.networks != nil {
		releaseRunning(limiter.runningPerNetwork, keys.Network)
		if outcome == AttemptFailed {
			reportNetwork = limiter.networks.recordUnreported(keys.Network)
		}
	}
	limiter.mutex.Unlock()

	// The listener stores an incident in the database, nobody else may wait for that
	reportAccount()
	reportNetwork()
}

// releaseRunning ends one running attempt of key and forgets a key without any.
func releaseRunning(running map[string]int, key string) {
	running[key]--
	if running[key] <= 0 {
		delete(running, key)
	}
}

// ---------- Registry ----------

// AccountLimiter describes the failures per account for the registry behind Admin → Sicherheit. Lifting a
// block there clears the failures; attempts that are running stay counted until they end.
func (limiter *AttemptLimiter) AccountLimiter(name LimiterName, describe func(key string) Subject) Limiter {
	return Limiter{Name: name, Window: limiter.accounts, Describe: describe}
}

// BusyLimiter describes the attempts without a result per account for the registry; only after LimitBusy. Lifting such a block leaves the
// failures counted, and the other way round.
func (limiter *AttemptLimiter) BusyLimiter(name LimiterName, describe func(key string) Subject) Limiter {
	return Limiter{Name: name, Window: limiter.busy, Describe: describe}
}

// NetworkLimiter describes the failures per network for the registry; only after LimitNetworks.
func (limiter *AttemptLimiter) NetworkLimiter(name LimiterName) Limiter {
	return Limiter{Name: name, Window: limiter.networks, Describe: DescribeClientNetwork}
}
