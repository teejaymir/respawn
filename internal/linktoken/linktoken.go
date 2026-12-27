// Package linktoken creates and checks the secret tokens of single-use links in mails
// (confirming an address in internal/emailconfirm, resetting a password). A token is 32
// bytes from crypto/rand in URL-safe base64 (43 characters); the database only ever stores
// its SHA-256 hash, so a copy of the database alone opens no link.
//
// The package has no dependencies inside Respawn; the packages that send such links import it.
package linktoken

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
)

// tokenByteCount is the amount of randomness in a token (256 bit).
const tokenByteCount = 32

// New returns a fresh token for a link and the hash that is stored. The token itself
// is only ever in the mail and in the browser of its owner – never in the database or a log.
func New() (token, tokenHash string, err error) {
	randomBytes := make([]byte, tokenByteCount)
	if _, err := rand.Read(randomBytes); err != nil {
		return "", "", err
	}
	token = base64.RawURLEncoding.EncodeToString(randomBytes)
	return token, Hash(token), nil
}

// Hash returns the hex SHA-256 hash of a token, as stored in the token_hash columns. The
// database is searched by the hash, so no token is ever compared character by character
// (no timing leak), and a copy of the database alone opens no link.
func Hash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// IsWellFormed reports whether text looks like a token of New: 43 characters of
// URL-safe base64. Anything else is refused before the database is asked. The characters are
// checked one by one because the base64 decoder silently skips line breaks.
func IsWellFormed(text string) bool {
	if len(text) != base64.RawURLEncoding.EncodedLen(tokenByteCount) {
		return false
	}
	for _, character := range text {
		isAllowed := character == '-' || character == '_' || (character >= 'a' && character <= 'z') ||
			(character >= 'A' && character <= 'Z') || (character >= '0' && character <= '9')
		if !isAllowed {
			return false
		}
	}
	_, err := base64.RawURLEncoding.Strict().DecodeString(text)
	return err == nil
}
