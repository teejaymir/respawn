// VAPID (RFC 8292): Respawn proves to the push service that it is the server the browser
// subscribed for. The key pair is made once (Admin → Web-Push); every request carries a short
// JWT signed with the private key, and the public key is part of every subscription.

package webpush

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"time"
)

// tokenLifetime is how long a signed token is valid; push services accept at most 24 hours.
const tokenLifetime = 12 * time.Hour

// base64url is the encoding of everything on the wire and in the database: URL-safe alphabet,
// no padding.
var base64url = base64.RawURLEncoding

// keyPair is the VAPID key pair as it is stored: both parts base64url, the public one as the
// uncompressed point (65 bytes), the private one as the 32-byte scalar.
type keyPair struct {
	PublicKey  string
	PrivateKey string
}

// newKeyPair generates a P-256 key pair for VAPID.
func newKeyPair() (keyPair, error) {
	privateKey, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return keyPair{}, fmt.Errorf("webpush: generating the VAPID key pair: %w", err)
	}
	return keyPair{
		PublicKey:  base64url.EncodeToString(privateKey.PublicKey().Bytes()),
		PrivateKey: base64url.EncodeToString(privateKey.Bytes()),
	}, nil
}

// signingKey reads the pair back into a key that can sign; an error means the stored values
// are damaged or do not belong together.
func (pair keyPair) signingKey() (*ecdsa.PrivateKey, error) {
	privateBytes, err := base64url.DecodeString(pair.PrivateKey)
	if err != nil {
		return nil, errors.New("webpush: the private VAPID key is not valid base64url")
	}
	signing, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), privateBytes)
	if err != nil {
		return nil, fmt.Errorf("webpush: the private VAPID key is not a P-256 key: %w", err)
	}
	publicBytes, err := signing.PublicKey.Bytes()
	if err != nil {
		return nil, err
	}
	if base64url.EncodeToString(publicBytes) != pair.PublicKey {
		return nil, errors.New("webpush: the VAPID keys do not belong together")
	}
	return signing, nil
}

// authorizationHeader returns the value of the Authorization header for a push to endpoint:
// "vapid t=<JWT>, k=<public key>" (RFC 8292). audience is the origin of the push service
// (scheme and host of the endpoint), contact the "sub" claim (mailto: or https: address),
// now the clock.
func (pair keyPair) authorizationHeader(endpoint, contact string, now time.Time) (string, error) {
	signing, err := pair.signingKey()
	if err != nil {
		return "", err
	}
	endpointURL, err := url.Parse(endpoint)
	if err != nil || endpointURL.Scheme == "" || endpointURL.Host == "" {
		return "", errors.New("webpush: the endpoint is not a valid address")
	}
	claims, err := json.Marshal(map[string]any{
		"aud": endpointURL.Scheme + "://" + endpointURL.Host,
		"exp": now.Add(tokenLifetime).Unix(),
		"sub": contact,
	})
	if err != nil {
		return "", err
	}
	header := base64url.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`))
	signingInput := header + "." + base64url.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signingInput))
	r, s, err := ecdsa.Sign(rand.Reader, signing, digest[:])
	if err != nil {
		return "", fmt.Errorf("webpush: signing the VAPID token: %w", err)
	}
	// ES256 signatures are the two numbers side by side, 32 bytes each (not ASN.1)
	signature := make([]byte, 64)
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])
	return "vapid t=" + signingInput + "." + base64url.EncodeToString(signature) + ", k=" + pair.PublicKey, nil
}
