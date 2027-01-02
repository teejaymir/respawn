// The registry of the windows that turn visitors away: it lists the active blocks of all of them
// and lifts single ones.

package ratelimit

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"time"
)

// ---------- Limiters ----------

// LimiterName names a limiter in the registry. The names are stored with security incidents and
// pick the words on the page, so an existing one never changes.
type LimiterName string

// The limiters of Respawn. They are defined here because the packages that own them and
// internal/security, which shows them, do not import each other.
const (
	LimiterLoginPerAccount   LimiterName = "login_per_account"  // failed logins per e-mail and network
	LimiterLoginPerNetwork   LimiterName = "login_per_network"  // failed logins per network
	LimiterLoginBusy         LimiterName = "login_busy"         // logins without a result per e-mail and network
	LimiterRegistration      LimiterName = "registration"       // new accounts per network
	LimiterAddressLookup     LimiterName = "address_lookup"     // answers whether an address has an account, per network
	LimiterEmailConfirmation LimiterName = "email_confirmation" // requests for a confirmation mail per network
	LimiterPasswordReset     LimiterName = "password_reset"     // requests for a reset mail per network
	LimiterPaymentLookup     LimiterName = "payment_lookup"     // nicknames looked up per paying account
	LimiterAccountPassword   LimiterName = "account_password"   // wrong current passwords per logged-in account
	LimiterTeamChanges       LimiterName = "team_changes"       // changes of tournament teams per account
	LimiterSecondFactor      LimiterName = "second_factor"      // wrong one-time codes per account

	// LimiterSecondFactorKnownDevice is the same for the devices on which the account has logged in before; they have attempts of their own.
	LimiterSecondFactorKnownDevice LimiterName = "second_factor_known_device"
	// LimiterAccountPasswordBusy: changes under "Mein Konto" that ended without a result, because the server was busy; per account.
	LimiterAccountPasswordBusy LimiterName = "account_password_busy"
)

// Subject is whom a key stands for; parts a limiter does not know are empty.
type Subject struct {
	ClientNetwork string // ClientNetworkKey
	// Email is the address somebody typed. It is untrusted text and need not belong to an account.
	Email  string
	UserID int64
}

// DescribeClientNetwork is the Describe function of limiters whose key is the client network.
func DescribeClientNetwork(key string) Subject {
	return Subject{ClientNetwork: key}
}

// Limiter is one window with what the registry needs to show its keys.
type Limiter struct {
	Name   LimiterName
	Window *Window
	// Describe turns a key of the window into its parts.
	Describe func(key string) Subject
	// IsInForce says whether a used-up window turns anybody away at the moment; nil = always. For a window
	// that only counts under a condition: without it nobody is blocked, so there is nothing to show.
	IsInForce func() bool
	// number is the place in the registry. It keeps the blocks of two windows with the same name apart.
	number int
}

// ---------- Registry ----------

// Block is an active block: the next attempt of Subject is refused.
type Block struct {
	// ID names the block in addresses. It is opaque, because a key contains e-mail addresses and
	// addresses end up in the request log.
	ID           string
	Limiter      LimiterName
	Subject      Subject
	Count        int
	BlockedUntil time.Time
	ReportedAt   time.Time // see BlockedKey.ReportedAt
}

// BlockListener hears about a new block, once per block (see Window.SetBlockListener).
type BlockListener func(limiter LimiterName, subject Subject, blockedAt time.Time)

// Registry knows the limiters of this instance. Register and SetBlockListener belong to the start
// of the app; everything else is safe for concurrent use.
type Registry struct {
	limiters []Limiter
	listener BlockListener
	// idKey makes the IDs of blocks unguessable: a plain hash could be reversed by trying
	// addresses. Random per process, like the counters it dies with a restart.
	idKey []byte
}

// NewRegistry creates an empty registry.
func NewRegistry() *Registry {
	idKey := make([]byte, 32)
	if _, err := rand.Read(idKey); err != nil {
		panic("ratelimit: no randomness available: " + err.Error())
	}
	return &Registry{idKey: idKey}
}

// SetBlockListener sets the function that hears about new blocks of all limiters.
func (registry *Registry) SetBlockListener(listener BlockListener) {
	registry.listener = listener
}

// Register adds limiters.
func (registry *Registry) Register(limiters ...Limiter) {
	for _, limiter := range limiters {
		limiter.number = len(registry.limiters)
		registry.limiters = append(registry.limiters, limiter)
		limiter.Window.SetBlockListener(func(key string, blockedAt time.Time) {
			if registry.listener != nil {
				registry.listener(limiter.Name, limiter.Describe(key), blockedAt)
			}
		})
	}
}

// Blocks returns the active blocks of all limiters, in no particular order.
func (registry *Registry) Blocks() []Block {
	var blocks []Block
	registry.visitBlocks(func(limiter Limiter, blockedKey BlockedKey) bool {
		blocks = append(blocks, registry.newBlock(limiter, blockedKey))
		return true
	})
	return blocks
}

// Find returns the active block with the ID; false when there is none (any more).
func (registry *Registry) Find(id string) (Block, bool) {
	var found Block
	isFound := false
	registry.visitBlocks(func(limiter Limiter, blockedKey BlockedKey) bool {
		if registry.blockID(limiter, blockedKey.Key) == id {
			found, isFound = registry.newBlock(limiter, blockedKey), true
		}
		return !isFound
	})
	return found, isFound
}

// Unblock lifts the active block with the ID by clearing its counter; other counters of the same
// person stay. It reports whether there was such a block.
func (registry *Registry) Unblock(id string) bool {
	isFound := false
	registry.visitBlocks(func(limiter Limiter, blockedKey BlockedKey) bool {
		if registry.blockID(limiter, blockedKey.Key) == id {
			limiter.Window.Reset(blockedKey.Key)
			isFound = true
		}
		return !isFound
	})
	return isFound
}

// visitBlocks calls visit for every blocked key until it returns false.
func (registry *Registry) visitBlocks(visit func(limiter Limiter, blockedKey BlockedKey) bool) {
	for _, limiter := range registry.limiters {
		if limiter.IsInForce != nil && !limiter.IsInForce() {
			continue
		}
		for _, blockedKey := range limiter.Window.Blocked() {
			if !visit(limiter, blockedKey) {
				return
			}
		}
	}
}

// newBlock describes a blocked key of a limiter.
func (registry *Registry) newBlock(limiter Limiter, blockedKey BlockedKey) Block {
	return Block{ID: registry.blockID(limiter, blockedKey.Key), Limiter: limiter.Name, Subject: limiter.Describe(blockedKey.Key),
		Count: blockedKey.Count, BlockedUntil: blockedKey.BlockedUntil, ReportedAt: blockedKey.ReportedAt}
}

// blockID is the opaque ID of a key: a keyed hash of the limiter's number and the key, shortened to 128 bits.
func (registry *Registry) blockID(limiter Limiter, key string) string {
	mac := hmac.New(sha256.New, registry.idKey)
	mac.Write([]byte(strconv.Itoa(limiter.number)))
	mac.Write([]byte{0}) // keeps number and key apart
	mac.Write([]byte(key))
	return hex.EncodeToString(mac.Sum(nil)[:16])
}
