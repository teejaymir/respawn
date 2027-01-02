// Passwords: validation rules and bcrypt hashing. How many are hashed at once and who is next is in password_limiter.go.

package auth

import (
	"context"
	"errors"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"

	"respawn/internal/messages"
)

// maxPasswordBytes is the limit of bcrypt: longer passwords cannot be hashed.
const maxPasswordBytes = 72

// bcryptCost: computational cost per hash (~250 ms). Slows down brute force, noticeable only at login.
const bcryptCost = 12

// ValidatePassword checks the password rules (8 characters up to 72 bytes, no NUL character).
func ValidatePassword(password string) error {
	if utf8.RuneCountInString(password) < 8 {
		return errors.New(messages.Text("auth.password_too_short"))
	}
	if len(password) > maxPasswordBytes {
		return errors.New(messages.Text("auth.password_too_long"))
	}
	if !CanHashPassword(password) {
		return errors.New(messages.Text("common.invalid_characters"))
	}
	return nil
}

// CanHashPassword reports whether a password can be stored as a local hash at all. It is for
// passwords Keycloak accepted already (internal/credentials takes them over), where the rules
// of ValidatePassword for new passwords do not apply.
//
// bcrypt sees 72 bytes, and repeats a shorter password with a NUL byte in between until they are full. So a longer one, or one with a
// NUL byte, shares its hash with others and is never stored.
func CanHashPassword(password string) bool {
	return password != "" && len(password) <= maxPasswordBytes && !strings.Contains(password, "\x00")
}

// ---------- Hashing ----------

// PasswordHash is a finished bcrypt hash. The store takes only this type, never a plain password: hashing can
// fail with ErrPasswordCheckBusy, and the caller must know that before it changes anything elsewhere. The
// zero value means "no password".
type PasswordHash struct{ hash string }

// IsEmpty reports whether there is no password.
func (passwordHash PasswordHash) IsEmpty() bool { return passwordHash.hash == "" }

// errUnhashablePassword: the caller has not checked the password with ValidatePassword or CanHashPassword.
var errUnhashablePassword = errors.New("password cannot be hashed")

// HashPassword creates a bcrypt hash including a random salt. ErrPasswordCheckBusy if no place gets free.
func HashPassword(ctx context.Context, password string) (PasswordHash, error) {
	if !CanHashPassword(password) {
		return PasswordHash{}, errUnhashablePassword
	}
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
// place gets free. One that cannot have been stored (CanHashPassword) is wrong, although its hash may be the same. It costs the same
// work, otherwise the time would tell it from other wrong ones.
func passwordMatches(ctx context.Context, hash, password string) (bool, error) {
	isMatch := false
	err := passwordChecks.run(ctx, func() {
		isMatch = bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil && CanHashPassword(password)
	})
	return isMatch, err
}

// dummyPasswordHash is checked where a login is refused without a hash of its own, for example for unknown users
// (SimulatePasswordCheck). NewStore computes it at the start, without the limit: the first unknown address
// would otherwise wait for two hashes instead of one.
var dummyPasswordHash = sync.OnceValue(func() string {
	hash, _ := hashPassword("dummy-password-for-timing")
	return hash
})

// SimulatePasswordCheck compares password with the dummy hash and throws the result away.
// The login calls it when it refuses without having checked a hash: the e-mail address is unknown, or Keycloak has decided. So every
// refusal costs the same work, waits for a place like a real check and answers ErrPasswordCheckBusy like one. Otherwise it would tell
// whether the address is registered. The time is not even by that, because a question to Keycloak takes some as well; account.loginGuard sees
// to it.
func SimulatePasswordCheck(ctx context.Context, password string) error {
	_, err := passwordMatches(ctx, dummyPasswordHash(), password)
	return err
}
