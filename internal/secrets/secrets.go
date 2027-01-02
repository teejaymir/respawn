// Package secrets encrypts secrets that administrators enter in the interface and that
// must live in the database, e.g. the Keycloak client secret. They are encrypted with
// AES-256-GCM; the key comes from the environment variable APP_SECRET_KEY (see
// internal/config), so the database alone does not reveal them. Passwords of users are
// not handled here – those are only stored as bcrypt hashes (internal/auth).
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
)

// ErrNoKey means that no APP_SECRET_KEY is configured, so nothing can be encrypted or decrypted.
var ErrNoKey = errors.New("secrets: APP_SECRET_KEY is not configured")

// ErrInvalid means that a stored value cannot be decrypted: it was tampered with,
// is malformed, or was encrypted with another key.
var ErrInvalid = errors.New("secrets: value cannot be decrypted")

// keyLengthBytes is the length of the key: AES-256.
const keyLengthBytes = 32

// Box encrypts and decrypts strings with one key. A nil *Box stands for "no key configured".
type Box struct {
	aead cipher.AEAD
}

// New builds a box from a 32-byte key. A nil or empty key returns nil, nil
// ("not configured"); any other length is an error.
func New(key []byte) (*Box, error) {
	if len(key) == 0 {
		return nil, nil
	}
	if len(key) != keyLengthBytes {
		return nil, fmt.Errorf("secrets: key must be %d bytes, got %d", keyLengthBytes, len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// IsAvailable reports whether a key is configured. Safe on a nil box.
func (box *Box) IsAvailable() bool {
	return box != nil
}

// Encrypt returns base64(nonce || ciphertext). A fresh random nonce per call means
// the same text never encrypts to the same output (a nonce reused with GCM would break it).
func (box *Box) Encrypt(plaintext string) (string, error) {
	if box == nil {
		return "", ErrNoKey
	}
	nonce := make([]byte, box.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := box.aead.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.RawStdEncoding.EncodeToString(sealed), nil
}

// Decrypt reverses Encrypt. Tampered data, malformed input and a wrong key all
// return ErrInvalid (GCM authenticates the ciphertext), a nil box returns ErrNoKey.
func (box *Box) Decrypt(encoded string) (string, error) {
	if box == nil {
		return "", ErrNoKey
	}
	sealed, err := base64.RawStdEncoding.DecodeString(encoded)
	if err != nil || len(sealed) < box.aead.NonceSize() {
		return "", ErrInvalid
	}
	nonce, ciphertext := sealed[:box.aead.NonceSize()], sealed[box.aead.NonceSize():]
	plaintext, err := box.aead.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", ErrInvalid
	}
	return string(plaintext), nil
}

// ---------- Secrets of settings forms ----------

// The settings of mail, PayPal, Keycloak and Discord keep one or two secrets each in a
// column of their settings table, where an empty column means "no secret set". The helpers
// below hold the rules that all of them share; the SQL stays in the stores.

// EncryptOptional encrypts secret for such a column. An empty secret stays empty and needs
// no key; any other secret without a key returns ErrNoKey.
func (box *Box) EncryptOptional(secret string) (string, error) {
	if secret == "" {
		return "", nil
	}
	return box.Encrypt(secret)
}

// DecryptOptional reverses EncryptOptional: an empty column is an empty secret. Errors as
// with Decrypt – the stores wrap them in their ErrSecretUnreadable.
func (box *Box) DecryptOptional(ciphertext string) (string, error) {
	if ciphertext == "" {
		return "", nil
	}
	return box.Decrypt(ciphertext)
}

// DecideReplacement decides how a settings form changes a stored secret ("keep, replace or
// remove"). stored is the secret in memory, entered the form field (empty = not touched).
// keepsStored is false when the stored secret must go: the "remove" checkbox is ticked, or
// the connection points somewhere else now, so the old secret would reach a server it was
// never meant for (mail.keepsStoredPassword, keycloak.keepsStoredSecret).
//
//   - entered not empty: it replaces the stored one – ErrNoKey if it cannot be encrypted.
//   - otherwise with keepsStored: the stored one stays, the column is not written.
//   - otherwise: the secret is removed. shouldReplace is true even if stored is empty:
//     a ciphertext that could not be decrypted (APP_SECRET_KEY changed) is in memory as ""
//     but still in the column and must be cleared as well.
func (box *Box) DecideReplacement(stored, entered string, keepsStored bool) (secret string, shouldReplace bool, err error) {
	switch {
	case entered != "":
		if !box.IsAvailable() {
			return "", false, ErrNoKey
		}
		return entered, true, nil
	case keepsStored:
		return stored, false, nil
	default:
		return "", true, nil
	}
}

// DeriveKey derives a purpose-bound key from APP_SECRET_KEY (HKDF-SHA256), so that one
// secret can sign different things (e.g. form stamps) without the results being usable
// for another purpose. An empty secret yields nil: callers must then fall back themselves.
func DeriveKey(appSecretKey []byte, purpose string) []byte {
	if len(appSecretKey) == 0 {
		return nil
	}
	derivedKey, err := hkdf.Key(sha256.New, appSecretKey, nil, purpose, keyLengthBytes)
	if err != nil {
		// Only possible for an absurd output length; the length is a constant.
		return nil
	}
	return derivedKey
}

// KeyOrRandom returns key, a derived one, or a random key if there is none because APP_SECRET_KEY is not configured. For what a browser brings
// back soon: a random key is lost with the next start, and then a form shown before has to be filled in once more.
func KeyOrRandom(key []byte) []byte {
	if len(key) > 0 {
		return key
	}
	randomKey := make([]byte, keyLengthBytes)
	rand.Read(randomKey) // never fails, see crypto/rand
	return randomKey
}
