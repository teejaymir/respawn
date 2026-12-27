// Encryption of push messages (RFC 8291, "aes128gcm" content coding of RFC 8188): the push
// service sees only the encrypted body, so only the subscribed browser can read the message.
// Standard library only (crypto/ecdh, crypto/hkdf, crypto/aes).

package webpush

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
)

// Sizes of the encrypted message (RFC 8188 header, RFC 8291 key sizes).
const (
	publicKeyLength = 65   // an uncompressed P-256 point: 0x04 || X || Y
	authSecretSize  = 16   // the "auth" secret of a subscription
	saltLength      = 16   // random salt in the header
	recordSize      = 4096 // the single record: the largest size every push service must accept
	headerLength    = saltLength + 4 + 1 + publicKeyLength
	// recordOverhead is the AES-GCM tag (16) plus the delimiter byte (1) of the record.
	recordOverhead = 16 + 1
	// maxPlaintextLength is the longest message that fits one record of recordSize bytes
	// including the header (a push service accepts bodies up to 4096 bytes).
	maxPlaintextLength = recordSize - headerLength - recordOverhead
)

// ErrPayloadTooLarge: the message does not fit one encrypted record.
var ErrPayloadTooLarge = errors.New("webpush: message too large")

// encrypt encrypts plaintext for the subscription with the keys p256dh (the browser's public
// key, 65 bytes) and auth (its 16-byte secret). A fresh key pair and salt are made for every
// message, so two messages never share a key.
func encrypt(plaintext, subscriptionPublicKey, subscriptionAuthSecret []byte) ([]byte, error) {
	senderKey, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("webpush: generating the message key: %w", err)
	}
	salt := make([]byte, saltLength)
	if _, err := rand.Read(salt); err != nil {
		return nil, fmt.Errorf("webpush: generating the salt: %w", err)
	}
	return encryptWithKeys(plaintext, subscriptionPublicKey, subscriptionAuthSecret, senderKey, salt)
}

// encryptWithKeys is encrypt with the sender key pair and the salt passed in – the unit test
// feeds in the values of the example in RFC 8291, appendix A.
//
// Steps (RFC 8291 section 3.3 and 3.4, RFC 8188 section 2):
//  1. ECDH of the sender key and the browser's public key gives the shared secret.
//  2. HKDF with the auth secret turns it into the input keying material (IKM), bound to both
//     public keys, so a message cannot be replayed to another browser.
//  3. HKDF with the random salt derives the content key (16 bytes) and the nonce (12 bytes).
//  4. AES-128-GCM seals plaintext || 0x02 (the delimiter of the last record).
//  5. The body is the header (salt, record size, sender public key) followed by the record.
func encryptWithKeys(plaintext, subscriptionPublicKey, subscriptionAuthSecret []byte, senderKey *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	if len(plaintext) > maxPlaintextLength {
		return nil, ErrPayloadTooLarge
	}
	if len(subscriptionPublicKey) != publicKeyLength || len(subscriptionAuthSecret) != authSecretSize {
		return nil, errors.New("webpush: subscription keys have the wrong length")
	}

	// 1. Shared secret
	browserKey, err := ecdh.P256().NewPublicKey(subscriptionPublicKey)
	if err != nil {
		return nil, fmt.Errorf("webpush: browser public key: %w", err)
	}
	sharedSecret, err := senderKey.ECDH(browserKey)
	if err != nil {
		return nil, fmt.Errorf("webpush: key agreement: %w", err)
	}
	senderPublicKey := senderKey.PublicKey().Bytes()

	// 2. Input keying material
	keyInfo := append([]byte("WebPush: info\x00"), subscriptionPublicKey...)
	keyInfo = append(keyInfo, senderPublicKey...)
	pseudoRandomKeyForIKM, err := hkdf.Extract(sha256.New, sharedSecret, subscriptionAuthSecret)
	if err != nil {
		return nil, err
	}
	inputKeyingMaterial, err := hkdf.Expand(sha256.New, pseudoRandomKeyForIKM, string(keyInfo), 32)
	if err != nil {
		return nil, err
	}

	// 3. Content key and nonce
	pseudoRandomKey, err := hkdf.Extract(sha256.New, inputKeyingMaterial, salt)
	if err != nil {
		return nil, err
	}
	contentKey, err := hkdf.Expand(sha256.New, pseudoRandomKey, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Expand(sha256.New, pseudoRandomKey, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}

	// 4. Seal the record
	block, err := aes.NewCipher(contentKey)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	record := append(append([]byte{}, plaintext...), 0x02)
	sealedRecord := aead.Seal(nil, nonce, record, nil)

	// 5. Header + record
	body := make([]byte, 0, headerLength+len(sealedRecord))
	body = append(body, salt...)
	body = binary.BigEndian.AppendUint32(body, recordSize)
	body = append(body, byte(len(senderPublicKey)))
	body = append(body, senderPublicKey...)
	return append(body, sealedRecord...), nil
}
