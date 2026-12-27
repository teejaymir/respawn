// Package webpushtest is a fake push service for tests: an httptest server in the process that
// does what a real one does with a message – it checks the VAPID proof of identity (RFC 8292),
// decrypts the body with the keys of the device the message is for (RFC 8291) and records the
// readable message with the delivery hints – and that answers with the status a test chooses
// (a gone device, a busy service).
//
// A test creates devices (NewDevice), hands their endpoint and keys to the code under test as a
// browser would, and afterwards reads what arrived (Messages). The decryption here is written
// independently of internal/webpush, so a mistake in one cannot hide a mistake in the other. The
// package does not import internal/webpush, so the unit tests of webpush can use it.
//
// Devices on this server have http endpoints on a local port – webpush accepts them only when the
// test options allow them (webpush.Options, config.WebPushTestHosts).
package webpushtest

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// base64url is the encoding of keys and token parts: URL-safe, no padding.
var base64url = base64.RawURLEncoding

// Device is a browser's subscription as the browser would report it.
type Device struct {
	ID         string // the last part of the endpoint
	Endpoint   string
	PublicKey  string // p256dh, base64url
	AuthSecret string // auth, base64url
}

// Message is one message the server accepted, readable.
type Message struct {
	DeviceID   string
	Title      string
	Body       string
	URL        string
	TimeToLive int    // header TTL in seconds
	Urgency    string // header Urgency; "" = none sent
	Contact    string // the "sub" claim of the VAPID token
	PublicKey  string // the VAPID key the message was signed for (base64url)
}

// Server is the fake push service.
type Server struct {
	httpServer *httptest.Server

	mutex             sync.Mutex
	devices           map[string]*deviceKeys
	statuses          map[string]int // status per device; missing = 201
	messages          []Message
	requestCount      int
	expectedPublicKey string
	deviceCounter     int
}

// deviceKeys are the secrets of a device, kept to decrypt what is sent to it.
type deviceKeys struct {
	privateKey *ecdh.PrivateKey
	authSecret []byte
}

// NewServer starts the server; Close stops it.
func NewServer() *Server {
	server := &Server{devices: map[string]*deviceKeys{}, statuses: map[string]int{}}
	server.httpServer = httptest.NewServer(http.HandlerFunc(server.handle))
	return server
}

// Close stops the server.
func (server *Server) Close() {
	server.httpServer.Close()
}

// Host returns the host name of the server without the port ("127.0.0.1") – the value for
// config.WebPushTestHosts.
func (server *Server) Host() string {
	parsed, _ := url.Parse(server.httpServer.URL)
	return parsed.Hostname()
}

// NewDevice creates a device with fresh keys, like a browser does when it subscribes.
func (server *Server) NewDevice() Device {
	privateKey, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	authSecret := make([]byte, 16)
	if _, err := rand.Read(authSecret); err != nil {
		panic(err)
	}
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.deviceCounter++
	deviceID := "device" + strconv.Itoa(server.deviceCounter) + "-" + base64url.EncodeToString(authSecret[:6])
	server.devices[deviceID] = &deviceKeys{privateKey: privateKey, authSecret: authSecret}
	return Device{ID: deviceID, Endpoint: server.httpServer.URL + "/push/" + deviceID,
		PublicKey: base64url.EncodeToString(privateKey.PublicKey().Bytes()), AuthSecret: base64url.EncodeToString(authSecret)}
}

// SetStatus makes the server answer messages for a device with this status from now on (410 =
// the subscription is gone, 429 and 5xx = try later, 403 = refused); 0 goes back to 201.
func (server *Server) SetStatus(deviceID string, status int) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	if status == 0 {
		delete(server.statuses, deviceID)
		return
	}
	server.statuses[deviceID] = status
}

// ExpectPublicKey makes the server refuse (403) every message whose VAPID key is another one,
// like a push service that remembers the key a subscription was made with. "" = accept any key.
func (server *Server) ExpectPublicKey(publicKey string) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.expectedPublicKey = publicKey
}

// Messages returns the accepted messages, oldest first.
func (server *Server) Messages() []Message {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	return append([]Message(nil), server.messages...)
}

// MessagesFor returns the accepted messages of one device.
func (server *Server) MessagesFor(deviceID string) []Message {
	var deviceMessages []Message
	for _, message := range server.Messages() {
		if message.DeviceID == deviceID {
			deviceMessages = append(deviceMessages, message)
		}
	}
	return deviceMessages
}

// RequestCount returns how many requests arrived, accepted or not.
func (server *Server) RequestCount() int {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	return server.requestCount
}

// ---------- Requests ----------

// handle answers POST /push/{device}: checks, decrypts, records and answers with the chosen status.
func (server *Server) handle(w http.ResponseWriter, r *http.Request) {
	server.mutex.Lock()
	server.requestCount++
	server.mutex.Unlock()
	deviceID, isPush := strings.CutPrefix(r.URL.Path, "/push/")
	if r.Method != http.MethodPost || !isPush {
		http.NotFound(w, r)
		return
	}
	server.mutex.Lock()
	keys := server.devices[deviceID]
	status := server.statuses[deviceID]
	expectedPublicKey := server.expectedPublicKey
	server.mutex.Unlock()
	if keys == nil {
		http.Error(w, "unknown subscription", http.StatusGone) // like a push service: gone
		return
	}

	// 1. The proof of identity
	contact, publicKey, err := verifyVAPID(r.Header.Get("Authorization"), "http://"+r.Host, time.Now())
	if err != nil || (expectedPublicKey != "" && publicKey != expectedPublicKey) {
		http.Error(w, fmt.Sprint("vapid: ", err), http.StatusForbidden)
		return
	}

	// 2. A chosen failure
	if status != 0 {
		http.Error(w, "chosen status", status)
		return
	}

	// 3. The message
	if r.Header.Get("Content-Encoding") != "aes128gcm" {
		http.Error(w, "content coding", http.StatusBadRequest)
		return
	}
	body := make([]byte, 0, 4200)
	buffer := make([]byte, 1024)
	for {
		count, readErr := r.Body.Read(buffer)
		body = append(body, buffer[:count]...)
		if readErr != nil {
			break
		}
	}
	if len(body) > 4096 {
		http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
		return
	}
	plaintext, err := decrypt(body, keys.privateKey, keys.authSecret)
	if err != nil {
		http.Error(w, fmt.Sprint("decrypt: ", err), http.StatusBadRequest)
		return
	}
	var payload struct{ Title, Body, URL string }
	if err := json.Unmarshal(plaintext, &payload); err != nil {
		http.Error(w, "payload is no JSON", http.StatusBadRequest)
		return
	}
	timeToLive, err := strconv.Atoi(r.Header.Get("TTL"))
	if err != nil {
		http.Error(w, "TTL missing", http.StatusBadRequest)
		return
	}
	server.mutex.Lock()
	server.messages = append(server.messages, Message{DeviceID: deviceID, Title: payload.Title, Body: payload.Body,
		URL: payload.URL, TimeToLive: timeToLive, Urgency: r.Header.Get("Urgency"), Contact: contact, PublicKey: publicKey})
	server.mutex.Unlock()
	w.Header().Set("Location", server.httpServer.URL+"/message/"+deviceID)
	w.WriteHeader(http.StatusCreated)
}

// ---------- VAPID (RFC 8292) ----------

// verifyVAPID checks "vapid t=<JWT>, k=<public key>": the signature of the token with the key
// k, the audience (the origin of the push service), the expiry and a contact. It returns the
// contact and the key.
func verifyVAPID(header, audience string, now time.Time) (contact, publicKey string, err error) {
	scheme, parameters, found := strings.Cut(header, " ")
	if !found || scheme != "vapid" {
		return "", "", errors.New("no vapid authorization")
	}
	var token string
	for _, parameter := range strings.Split(parameters, ",") {
		name, value, _ := strings.Cut(strings.TrimSpace(parameter), "=")
		switch name {
		case "t":
			token = value
		case "k":
			publicKey = value
		}
	}
	tokenParts := strings.Split(token, ".")
	if len(tokenParts) != 3 || publicKey == "" {
		return "", "", errors.New("token or key missing")
	}

	// 1. Signature (ES256: r and s side by side, 32 bytes each)
	keyBytes, err := base64url.DecodeString(publicKey)
	if err != nil {
		return "", "", errors.New("key is no base64url")
	}
	parsedKey, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), keyBytes)
	if err != nil {
		return "", "", fmt.Errorf("key: %w", err)
	}
	signature, err := base64url.DecodeString(tokenParts[2])
	if err != nil || len(signature) != 64 {
		return "", "", errors.New("signature has the wrong form")
	}
	digest := sha256.Sum256([]byte(tokenParts[0] + "." + tokenParts[1]))
	if !ecdsa.Verify(parsedKey, digest[:], new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:])) {
		return "", "", errors.New("signature does not match")
	}

	// 2. Claims
	claimBytes, err := base64url.DecodeString(tokenParts[1])
	if err != nil {
		return "", "", errors.New("claims are no base64url")
	}
	var claims struct {
		Audience string `json:"aud"`
		Expires  int64  `json:"exp"`
		Subject  string `json:"sub"`
	}
	if err := json.Unmarshal(claimBytes, &claims); err != nil {
		return "", "", errors.New("claims are no JSON")
	}
	switch {
	case claims.Audience != audience:
		return "", "", fmt.Errorf("audience %q, want %q", claims.Audience, audience)
	case claims.Expires <= now.Unix() || claims.Expires > now.Add(24*time.Hour).Unix():
		return "", "", errors.New("expiry out of range")
	case claims.Subject == "":
		return "", "", errors.New("contact missing")
	}
	return claims.Subject, publicKey, nil
}

// ---------- Decryption (RFC 8291) ----------

// decrypt reads an aes128gcm body with the keys of the device it was sent to and returns the
// message without the padding.
func decrypt(body []byte, devicePrivateKey *ecdh.PrivateKey, authSecret []byte) ([]byte, error) {
	// 1. Header: salt (16), record size (4), key ID length (1), key ID = the sender's public key
	if len(body) < 21 {
		return nil, errors.New("body too short")
	}
	salt := body[:16]
	recordSize := binary.BigEndian.Uint32(body[16:20])
	keyIDLength := int(body[20])
	if len(body) < 21+keyIDLength || recordSize < 18 || int(recordSize) < len(body)-21-keyIDLength {
		return nil, errors.New("header does not fit the body")
	}
	senderPublicKeyBytes := body[21 : 21+keyIDLength]
	sealedRecord := body[21+keyIDLength:]
	senderPublicKey, err := ecdh.P256().NewPublicKey(senderPublicKeyBytes)
	if err != nil {
		return nil, fmt.Errorf("sender key: %w", err)
	}

	// 2. Keys
	sharedSecret, err := devicePrivateKey.ECDH(senderPublicKey)
	if err != nil {
		return nil, err
	}
	keyInfo := "WebPush: info\x00" + string(devicePrivateKey.PublicKey().Bytes()) + string(senderPublicKeyBytes)
	pseudoRandomKeyForIKM, err := hkdf.Extract(sha256.New, sharedSecret, authSecret)
	if err != nil {
		return nil, err
	}
	inputKeyingMaterial, err := hkdf.Expand(sha256.New, pseudoRandomKeyForIKM, keyInfo, 32)
	if err != nil {
		return nil, err
	}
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

	// 3. Open the single record and remove the padding (zeros) and the delimiter 0x02
	block, err := aes.NewCipher(contentKey)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	record, err := aead.Open(nil, nonce, sealedRecord, nil)
	if err != nil {
		return nil, errors.New("the record cannot be decrypted")
	}
	end := len(record)
	for end > 0 && record[end-1] == 0 {
		end--
	}
	if end == 0 || record[end-1] != 0x02 {
		return nil, errors.New("the record has no final delimiter")
	}
	return record[:end-1], nil
}

// Decrypt decrypts a body for tests of the encryption itself: body, the device's private key
// (32 bytes) and its auth secret.
func Decrypt(body, devicePrivateKey, authSecret []byte) ([]byte, error) {
	privateKey, err := ecdh.P256().NewPrivateKey(devicePrivateKey)
	if err != nil {
		return nil, err
	}
	return decrypt(body, privateKey, authSecret)
}
