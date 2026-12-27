// Passwords: validation rules and bcrypt hashing with its limit.

package auth

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"

	"respawn/internal/messages"
)

// maxPasswordBytes is the limit of bcrypt: longer passwords cannot be hashed.
const maxPasswordBytes = 72

// bcryptCost: computational cost per hash (~250 ms). Slows down brute force, noticeable only at login.
const bcryptCost = 12

// ValidatePassword checks the password rules (8 characters up to 72 bytes).
func ValidatePassword(password string) error {
	if utf8.RuneCountInString(password) < 8 {
		return errors.New(messages.Text("auth.password_too_short"))
	}
	if len(password) > maxPasswordBytes {
		return errors.New(messages.Text("auth.password_too_long"))
	}
	return nil
}

// CanHashPassword reports whether a password can be stored as a local hash at all. It is for
// passwords Keycloak accepted already (internal/credentials takes them over), where the rules
// of ValidatePassword for new passwords do not apply.
func CanHashPassword(password string) bool {
	return password != "" && len(password) <= maxPasswordBytes
}

// ---------- Limit ----------

// ErrPasswordCheckBusy: all places for hashing were taken for passwordCheckMaxWait. Nothing was checked and
// nothing changed, the same request works a little later. internal/credentials turns it into a 503.
var ErrPasswordCheckBusy = errors.New("auth: too many passwords are being checked")

// passwordCheckMaxWait is how long a password check waits for a place. Long enough for the rush when the
// doors of an event open, short enough that nobody gives up on a page that seems to hang.
const passwordCheckMaxWait = 15 * time.Second

// passwordChecks limits all bcrypt work of the process to one hash per processor. Without it a rush of
// logins shares the processors among hundreds of hashes: every login takes ages, and every other page too.
var passwordChecks = newPasswordLimiter(runtime.GOMAXPROCS(0), passwordCheckMaxWait)

// passwordLimiter hands out places for bcrypt work. A place is only held while bcrypt computes, never
// during a request to Keycloak or a transaction.
type passwordLimiter struct {
	places  chan struct{} // holds an element per taken place
	maxWait time.Duration
}

// newPasswordLimiter creates a limiter with placeCount places on which a caller waits at most maxWait.
func newPasswordLimiter(placeCount int, maxWait time.Duration) *passwordLimiter {
	return &passwordLimiter{places: make(chan struct{}, placeCount), maxWait: maxWait}
}

// run calls compute as soon as a place is free. ErrPasswordCheckBusy if that takes too long, the error of the
// context if it ends before (the browser is gone); compute did not run then.
func (limiter *passwordLimiter) run(ctx context.Context, compute func()) error {
	timer := time.NewTimer(limiter.maxWait)
	defer timer.Stop()
	select {
	case limiter.places <- struct{}{}:
	case <-timer.C:
		return ErrPasswordCheckBusy
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-limiter.places }()
	compute()
	return nil
}

// ---------- Hashing ----------

// PasswordHash is a finished bcrypt hash. The store takes only this type, never a plain password: hashing can
// fail with ErrPasswordCheckBusy, and the caller must know that before it changes anything elsewhere. The
// zero value means "no password".
type PasswordHash struct{ hash string }

// IsEmpty reports whether there is no password.
func (passwordHash PasswordHash) IsEmpty() bool { return passwordHash.hash == "" }

// HashPassword creates a bcrypt hash including a random salt. ErrPasswordCheckBusy if no place gets free.
func HashPassword(ctx context.Context, password string) (PasswordHash, error) {
	var hash string
	var hashError error
	if err := passwordChecks.run(ctx, func() { hash, hashError = hashPassword(password) }); err != nil {
		return PasswordHash{}, err
	}
	return PasswordHash{hash: hash}, hashError
}

// hashPassword is the bcrypt work of HashPassword, without the limit.
func hashPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
	return string(hash), err
}

// passwordMatches compares a password with the stored hash in constant time. ErrPasswordCheckBusy if no
// place gets free.
func passwordMatches(ctx context.Context, hash, password string) (bool, error) {
	isMatch := false
	err := passwordChecks.run(ctx, func() {
		isMatch = bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
	})
	return isMatch, err
}

// dummyPasswordHash is checked for unknown users so that the response time does not reveal whether an email
// address is registered. NewStore computes it at the start, without the limit: the first unknown address
// would otherwise wait for two hashes instead of one.
var dummyPasswordHash = sync.OnceValue(func() string {
	hash, _ := hashPassword("dummy-password-for-timing")
	return hash
})

// SimulatePasswordCheck compares password with the dummy hash and throws the result away.
// The login calls it for an unknown e-mail address, so that the answer takes as long as for
// a wrong password and does not reveal whether the address is registered. That is also why it waits for a
// place like a real check and answers ErrPasswordCheckBusy like one.
func SimulatePasswordCheck(ctx context.Context, password string) error {
	_, err := passwordMatches(ctx, dummyPasswordHash(), password)
	return err
}
