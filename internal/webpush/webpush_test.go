package webpush

import (
	"context"
	"crypto/ecdh"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"respawn/internal/database"
	"respawn/internal/webpush/webpushtest"
)

// decodeBase64URL decodes a test value; a mistake in the test data stops the test.
func decodeBase64URL(t *testing.T, text string) []byte {
	t.Helper()
	decoded, err := base64url.DecodeString(text)
	if err != nil {
		t.Fatalf("decoding %q: %v", text, err)
	}
	return decoded
}

// TestEncryptRFC8291Example encrypts the example of RFC 8291, appendix A, with its fixed keys and salt and
// compares with the body printed there byte for byte – proof that the encryption is the
// standard one and not just reversible by our own decryption.
func TestEncryptRFC8291Example(t *testing.T) {
	senderPrivateKey, err := ecdh.P256().NewPrivateKey(decodeBase64URL(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	browserPrivateKeyBytes := decodeBase64URL(t, "q1dXpw3UpT5VOmu_cf_v6ih07Aems3njxI-JWgLcM94")
	browserPublicKey := decodeBase64URL(t, "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4")
	authSecret := decodeBase64URL(t, "BTBZMqHH6r4Tts7J_aSIgg")
	salt := decodeBase64URL(t, "DGv6ra1nlYgDCS1FRnbzlw")
	const wantBody = "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"

	body, err := encryptWithKeys([]byte("When I grow up, I want to be a watermelon"), browserPublicKey, authSecret, senderPrivateKey, salt)
	if err != nil {
		t.Fatal(err)
	}
	if got := base64url.EncodeToString(body); got != wantBody {
		t.Errorf("body differs from the RFC example:\n got %s\nwant %s", got, wantBody)
	}

	// The independent decryption of the fake push service reads it back
	plaintext, err := webpushtest.Decrypt(body, browserPrivateKeyBytes, authSecret)
	if err != nil || string(plaintext) != "When I grow up, I want to be a watermelon" {
		t.Errorf("decrypting the example: %q, %v", plaintext, err)
	}
}

// TestEncryptRoundTrip checks random keys: the body is readable by the device, differs every time
// (fresh key and salt), keeps its size predictable and refuses bad input.
func TestEncryptRoundTrip(t *testing.T) {
	devicePrivateKey, err := ecdh.P256().GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	authSecret := []byte("0123456789abcdef")
	publicKey := devicePrivateKey.PublicKey().Bytes()

	first, err := encrypt([]byte("Hallo"), publicKey, authSecret)
	if err != nil {
		t.Fatal(err)
	}
	second, err := encrypt([]byte("Hallo"), publicKey, authSecret)
	if err != nil {
		t.Fatal(err)
	}
	if string(first) == string(second) {
		t.Error("two messages must never be the same bytes")
	}
	plaintext, err := webpushtest.Decrypt(first, devicePrivateKey.Bytes(), authSecret)
	if err != nil || string(plaintext) != "Hallo" {
		t.Errorf("decrypting: %q, %v", plaintext, err)
	}
	if want := headerLength + len("Hallo") + recordOverhead; len(first) != want {
		t.Errorf("body is %d bytes, want %d", len(first), want)
	}

	// Another device cannot read it
	otherKey, _ := ecdh.P256().GenerateKey(nil)
	if _, err := webpushtest.Decrypt(first, otherKey.Bytes(), authSecret); err == nil {
		t.Error("another device must not be able to decrypt")
	}

	// Too long, keys of the wrong size or no point on the curve
	if _, err := encrypt(make([]byte, maxPlaintextLength+1), publicKey, authSecret); !errors.Is(err, ErrPayloadTooLarge) {
		t.Errorf("too long: %v", err)
	}
	if _, err := encrypt(make([]byte, maxPlaintextLength), publicKey, authSecret); err != nil {
		t.Errorf("the longest message must fit: %v", err)
	}
	if _, err := encrypt([]byte("x"), publicKey[:64], authSecret); err == nil {
		t.Error("a short public key must fail")
	}
	if _, err := encrypt([]byte("x"), publicKey, authSecret[:8]); err == nil {
		t.Error("a short auth secret must fail")
	}
	notAPoint := make([]byte, publicKeyLength)
	notAPoint[0] = 4
	if _, err := encrypt([]byte("x"), notAPoint, authSecret); err == nil {
		t.Error("bytes that are no point must fail")
	}
}

// TestEndpointPolicy checks which endpoints are accepted: only the push services of the browser
// vendors over https on port 443, nothing that could point somewhere else.
func TestEndpointPolicy(t *testing.T) {
	policy := newEndpointPolicy(Options{})
	allowed := []string{
		"https://fcm.googleapis.com/fcm/send/abc",
		"https://updates.push.services.mozilla.com/wpush/v2/abc",
		"https://web.push.apple.com/abc",
		"https://wns2-par02p.notify.windows.com/w/?token=abc",
		"https://fcm.googleapis.com:443/fcm/send/abc",
		"https://FCM.GoogleAPIs.com/fcm/send/abc",
		"https://fcm.googleapis.com/fcm/send/a%FFb:c_d-e~f", // an escape stays text, nothing decodes it
	}
	for _, endpoint := range allowed {
		if _, err := policy.check(endpoint); err != nil {
			t.Errorf("%s must be allowed: %v", endpoint, err)
		}
	}
	refused := []string{
		"",
		"http://fcm.googleapis.com/fcm/send/abc", // no TLS
		"https://fcm.googleapis.com:8443/fcm/send/abc",   // another port
		"https://evil.example/fcm.googleapis.com",        // host elsewhere
		"https://fcm.googleapis.com.evil.example/x",      // suffix trick
		"https://evilfcm.googleapis.com/x",               // a host below the allowed one
		"https://evilpush.apple.com/x",                   // no dot before the pattern
		"https://push.apple.com/x",                       // the pattern itself is not a push host
		"https://user:pass@fcm.googleapis.com/x",         // user info
		"https://fcm.googleapis.com@evil.example/x",      // user info trick
		"https://fcm.googleapis.com./x",                  // trailing dot is another name
		"https://127.0.0.1/x",                            // local address
		"https://[::1]/x",                                // local address
		"https://localhost/x",                            // local name
		"ftp://fcm.googleapis.com/x",                     // scheme
		"//fcm.googleapis.com/x",                         // no scheme
		"/fcm/send/abc",                                  // path only
		"https://fcm.googleapis.com/x#fragment",          // fragment
		"https://[::1%25x.push.apple.com]/x",             // an address whose zone ends like a push host
		"https://[::ffff:10.0.0.5%25x.push.apple.com]/x", // the same for an address of the own network
		"https://*.push.apple.com/x",                     // the pattern itself
		"https://web.push.apple.com./x",                  // trailing dot below a pattern
		"https://a_b.push.apple.com/x",                   // no character of a push host
		"https://ä.push.apple.com/x",                     // no ASCII
		// Letters outside ASCII that lower case turns into ASCII ones: İ into i, the Kelvin sign into k
		"https://fcm.googleap%C4%B0s.com/x",
		"https://x.notify.w%C4%B0ndows.com/x",
		"https://x%E2%84%AA.push.apple.com/x",
		"https://%C3%A4.push.apple.com/x",
		"https://fcm.googleapis.com/x?token=a b",                  // space in the query
		"https://fcm.googleapis.com/x\xff",                        // no valid text
		"https://fcm.googleapis.com/x\x7f",                        // control character
		"javascript:alert(1)",                                     // script address
		"https://fcm.googleapis.com/" + strings.Repeat("a", 2100), // too long
	}
	for _, endpoint := range refused {
		if _, err := policy.check(endpoint); !errors.Is(err, ErrEndpointNotAllowed) {
			t.Errorf("%q must be refused, got %v", endpoint, err)
		}
	}

	// The test options replace the list and allow plain http on any port
	testPolicy := newEndpointPolicy(Options{AllowedHosts: []string{"127.0.0.1"}, AreInsecureEndpointsAllowed: true})
	if _, err := testPolicy.check("http://127.0.0.1:45678/push/x"); err != nil {
		t.Errorf("test endpoint: %v", err)
	}
	if _, err := testPolicy.check("https://fcm.googleapis.com/x"); err == nil {
		t.Error("the test list replaces the real one")
	}
}

// TestIsKnownHost checks which hosts are certainly push services: those the list names in full and the two
// the browsers use behind a pattern. Everything else below a pattern was chosen by whoever added the device.
func TestIsKnownHost(t *testing.T) {
	policy := newEndpointPolicy(Options{})
	cases := map[string]bool{
		"https://fcm.googleapis.com/fcm/send/abc":                true,
		"https://FCM.GoogleAPIs.com:443/fcm/send/abc":            true,
		"https://updates.push.services.mozilla.com/wpush/v2/abc": true,
		"https://web.push.apple.com/abc":                         true,
		"https://courier.push.apple.com/abc":                     false, // resolves, but its certificate does not fit
		"https://invented.push.apple.com/abc":                    false,
		"https://invented.push.services.mozilla.com/abc":         false,
		"https://wns2-par02p.notify.windows.com/w/?token=abc":    false,
		"https://x.web.push.apple.com/abc":                       false,
	}
	for endpoint, want := range cases {
		host, err := policy.check(endpoint)
		if err != nil {
			t.Errorf("%s must be allowed: %v", endpoint, err)
		}
		if got := policy.isKnownHost(host); got != want {
			t.Errorf("isKnownHost(%s) = %v, want %v", endpoint, got, want)
		}
	}
	testPolicy := newEndpointPolicy(Options{AllowedHosts: []string{"127.0.0.1", "*.push.invalid"}, AreInsecureEndpointsAllowed: true})
	for endpoint, want := range map[string]bool{"http://127.0.0.1:45678/push/x": true, "https://device.push.invalid/x": false} {
		host, err := testPolicy.check(endpoint)
		if got := testPolicy.isKnownHost(host); err != nil || got != want {
			t.Errorf("test options, %s: known %v, %v, want %v", endpoint, got, err, want)
		}
	}
}

// TestContact checks the VAPID contact: mailto: with an address or an https address.
func TestContact(t *testing.T) {
	for _, contact := range []string{"mailto:orga@example.org", "https://example.org", "https://example.org/kontakt"} {
		if fieldErrors := (SettingsInput{IsEnabled: true, Contact: contact}).Validate(); len(fieldErrors) > 0 {
			t.Errorf("%q must be valid: %v", contact, fieldErrors)
		}
	}
	for _, contact := range []string{"orga@example.org", "mailto:", "mailto:kein-at", "mailto:A <a@example.org>", "http://example.org",
		"https://", "https://user@example.org", "https://exa mple.org", "javascript:alert(1)", "mailto:a@example.org\r\nBcc: b@example.org",
		strings.Repeat("a", 300)} {
		if fieldErrors := (SettingsInput{Contact: contact}).Validate(); fieldErrors["contact"] == "" {
			t.Errorf("%q must be invalid", contact)
		}
	}
	// Switched on needs a contact; switched off may be empty
	if fieldErrors := (SettingsInput{IsEnabled: true}).Validate(); fieldErrors["contact"] == "" {
		t.Error("an empty contact must be refused while push is on")
	}
	if fieldErrors := (SettingsInput{}).Validate(); len(fieldErrors) > 0 {
		t.Errorf("an empty contact is fine while push is off: %v", fieldErrors)
	}
}

// TestChangedFields checks the names for the log line: only what differs, never a value.
func TestChangedFields(t *testing.T) {
	before := Settings{IsEnabled: true, Contact: "mailto:orga@example.org", PublicKey: "public", PrivateKey: "private"}
	cases := []struct {
		name  string
		after Settings
		want  []string
	}{
		{"nothing", before, nil},
		{"contact", Settings{IsEnabled: true, Contact: "https://example.org", PublicKey: "public", PrivateKey: "private"}, []string{"contact"}},
		{"unreadable private key", Settings{IsEnabled: true, Contact: before.Contact, PublicKey: "public"}, []string{"keys"}},
		{"everything", Settings{}, []string{"is_enabled", "contact", "keys"}},
	}
	for _, testCase := range cases {
		if got := changedFields(before, testCase.after); !slices.Equal(got, testCase.want) {
			t.Errorf("%s: changedFields = %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

// TestEncodePayload checks the JSON the worker shows: a path of the site as link, texts cut to
// size, no address the worker could be sent elsewhere with.
func TestEncodePayload(t *testing.T) {
	payload, err := EncodePayload(strings.Repeat("T", 200), strings.Repeat("ä", 500), "/events/1#event-seats")
	if err != nil {
		t.Fatal(err)
	}
	var message struct{ Title, Body, URL string }
	if err := json.Unmarshal(payload, &message); err != nil {
		t.Fatal(err)
	}
	if utf8.RuneCountInString(message.Title) != maxTitleRunes || utf8.RuneCountInString(message.Body) != maxBodyRunes || message.URL != "/events/1#event-seats" {
		t.Errorf("got %d/%d characters, link %q", utf8.RuneCountInString(message.Title), utf8.RuneCountInString(message.Body), message.URL)
	}
	for _, link := range []string{"", "events/1", "https://evil.example/", "//evil.example/", `/\evil.example`, "javascript:alert(1)", "/" + strings.Repeat("a", 600)} {
		if _, err := EncodePayload("Titel", "Text", link); !errors.Is(err, ErrInvalidPayload) {
			t.Errorf("the link %q must be refused, got %v", link, err)
		}
	}
}

// TestNotFoundIsTheSharedError checks that a missing device is the shared "not found" of the stores, so
// web.TranslateStoreError turns it into a 404, and that no other error of the package is one.
func TestNotFoundIsTheSharedError(t *testing.T) {
	if !errors.Is(ErrNotFound, database.ErrNotFound) {
		t.Error("ErrNotFound must wrap database.ErrNotFound")
	}
	for _, other := range []error{ErrNotConfigured, ErrSubscriptionGone, ErrTooManyDevices, ErrDeviceHostUnreachable} {
		if errors.Is(other, database.ErrNotFound) {
			t.Errorf("%v must not count as not found", other)
		}
	}
}

// TestDeviceLabel checks the names of browsers and systems made from User-Agent strings.
func TestDeviceLabel(t *testing.T) {
	cases := map[string]string{
		"Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Mobile Safari/537.36":                   "Chrome (Android)",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36 Edg/126.0.0.0":           "Edge (Windows)",
		"Mozilla/5.0 (X11; Linux x86_64; rv:127.0) Gecko/20100101 Firefox/127.0":                                                                  "Firefox (Linux)",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1": "Safari (iOS)",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Safari/605.1.15":                   "Safari (macOS)",
		"": "Browser",
	}
	for userAgent, want := range cases {
		if got := deviceLabelOf(userAgent); got != want {
			t.Errorf("%q: got %q, want %q", userAgent, got, want)
		}
	}
}

// ---------- Sending against the fake push service ----------

// newTestService builds a service without a database that can sign and send: the key pair is
// made here, the fake push service is the only allowed host.
func newTestService(t *testing.T, fake *webpushtest.Server) *Service {
	t.Helper()
	pair, err := newKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	return &Service{now: time.Now, httpClient: newHTTPClient(), deviceHostTimeout: deviceHostTimeout,
		policy:   newEndpointPolicy(Options{AllowedHosts: []string{fake.Host()}, AreInsecureEndpointsAllowed: true}),
		settings: Settings{IsEnabled: true, Contact: "mailto:orga@example.org", PublicKey: pair.PublicKey, PrivateKey: pair.PrivateKey}}
}

// subscriptionOf is the stored form of a device of the fake push service.
func subscriptionOf(device webpushtest.Device) Subscription {
	return Subscription{ID: 1, UserID: 1, Endpoint: device.Endpoint, PublicKey: device.PublicKey, AuthSecret: device.AuthSecret}
}

// TestSendToDevice checks the whole way of a message: the fake push service verifies the VAPID
// proof, decrypts the body and sees the delivery hints.
func TestSendToDevice(t *testing.T) {
	fake := webpushtest.NewServer()
	defer fake.Close()
	service := newTestService(t, fake)
	device := fake.NewDevice()

	payload, err := EncodePayload("Dein nächstes Spiel", "Team A gegen Team B", "/events/1/tournaments/2")
	if err != nil {
		t.Fatal(err)
	}
	err = service.sendToDevice(context.Background(), subscriptionOf(device), payload,
		SendOptions{TimeToLive: 90 * time.Minute, Urgency: UrgencyHigh})
	if err != nil {
		t.Fatalf("sending: %v", err)
	}
	messages := fake.MessagesFor(device.ID)
	if len(messages) != 1 {
		t.Fatalf("%d messages arrived, want 1", len(messages))
	}
	got := messages[0]
	if got.Title != "Dein nächstes Spiel" || got.Body != "Team A gegen Team B" || got.URL != "/events/1/tournaments/2" {
		t.Errorf("message: %+v", got)
	}
	if got.TimeToLive != 5400 || got.Urgency != "high" || got.Contact != "mailto:orga@example.org" || got.PublicKey != service.Current().PublicKey {
		t.Errorf("hints: %+v", got)
	}
}

// TestSendToDeviceAnswers checks how the answers of a push service become results, that a
// push service that is not there is a connection error without the secret address in its text,
// and that nothing is sent to a host outside the list or after a redirect.
func TestSendToDeviceAnswers(t *testing.T) {
	fake := webpushtest.NewServer()
	service := newTestService(t, fake)
	device := fake.NewDevice()
	payload, _ := EncodePayload("Titel", "Text", "/dashboard")
	send := func() error {
		return service.sendToDevice(context.Background(), subscriptionOf(device), payload, SendOptions{TimeToLive: time.Minute})
	}

	for status, want := range map[int]error{410: ErrSubscriptionGone, 404: ErrSubscriptionGone, 429: ErrTemporary, 500: ErrTemporary,
		503: ErrTemporary, 413: ErrRejected, 400: ErrRejected, 403: ErrRejected} {
		fake.SetStatus(device.ID, status)
		if err := send(); !errors.Is(err, want) {
			t.Errorf("status %d: got %v, want %v", status, err, want)
		}
	}
	fake.SetStatus(device.ID, 0)

	// The key the subscription was made with is another one: refused like a real push service does
	fake.ExpectPublicKey("BAAA")
	if err := send(); !errors.Is(err, ErrRejected) {
		t.Errorf("another VAPID key: %v", err)
	}
	fake.ExpectPublicKey("")

	// Not configured: nothing is sent
	unconfigured := newTestService(t, fake)
	unconfigured.settings = Settings{}
	requestsBefore := fake.RequestCount()
	if err := unconfigured.sendToDevice(context.Background(), subscriptionOf(device), payload, SendOptions{}); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("not configured: %v", err)
	}

	// A host that is not allowed gets no request, even though the row is in the database
	foreign := subscriptionOf(device)
	foreign.Endpoint = "http://localhost" + strings.TrimPrefix(device.Endpoint, "http://"+fake.Host())
	if err := service.sendToDevice(context.Background(), foreign, payload, SendOptions{}); !errors.Is(err, ErrEndpointNotAllowed) {
		t.Errorf("foreign host: %v", err)
	}

	// A redirect is not followed
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, device.Endpoint, http.StatusTemporaryRedirect)
	}))
	defer redirector.Close()
	redirected := subscriptionOf(device)
	redirected.Endpoint = redirector.URL + "/push/x"
	if err := service.sendToDevice(context.Background(), redirected, payload, SendOptions{}); !errors.Is(err, ErrRejected) {
		t.Errorf("redirect: %v", err)
	}
	if fake.RequestCount() != requestsBefore {
		t.Errorf("%d requests reached the fake although none should have", fake.RequestCount()-requestsBefore)
	}

	// The server is gone: a connection error that does not name the secret address
	fake.Close()
	err := send()
	if !errors.Is(err, ErrConnection) || errors.Is(err, ErrDeviceHostUnreachable) {
		t.Fatalf("closed server: %v", err)
	}
	if strings.Contains(err.Error(), "/push/") || strings.Contains(err.Error(), device.ID) {
		t.Errorf("the error names the endpoint: %v", err)
	}
}

// TestSendToUnreachableHost checks what a failed connection means: for a host the list names it is a failure of
// the push service (ErrConnection), for one only the device names it is a failure of this device alone
// (ErrDeviceHostUnreachable) – whatever the reason, because a host can resolve and still fail at its certificate.
func TestSendToUnreachableHost(t *testing.T) {
	fake := webpushtest.NewServer()
	defer fake.Close()

	// 1. A certificate nobody trusts, a refused connection, a host that never answers
	untrusted := httptest.NewUnstartedServer(http.NotFoundHandler())
	untrusted.Config.ErrorLog = log.New(io.Discard, "", 0) // it reports every refused handshake
	untrusted.StartTLS()
	defer untrusted.Close()
	hanging := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	defer hanging.Close()
	// Nobody listens on the port of an outgoing connection, and while it is open no other server can get that
	// port – the one of a server just closed could be taken by the next that starts
	portHolder, err := net.Dial("tcp", hanging.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer portHolder.Close()

	// 2. The same servers once named by the list and once only covered by a pattern. Only the hanging host needs a
	//    short limit; the others answer at once, and a busy machine must not turn their answer into a timeout.
	for _, testCase := range []struct {
		name, serverURL, wantCause string
	}{
		{"certificate", untrusted.URL, "certificate"},
		{"refused", "http://" + portHolder.LocalAddr().String(), "refused"},
		{"hanging", hanging.URL, "context deadline exceeded"},
	} {
		for _, isKnown := range []bool{true, false} {
			service := newTestService(t, fake)
			callerTimeout := 10 * time.Second
			service.deviceHostTimeout = 10 * time.Second
			if testCase.name == "hanging" {
				service.deviceHostTimeout = 200 * time.Millisecond
				if isKnown {
					callerTimeout = 600 * time.Millisecond // the shorter limit is not for this host
				}
			}
			if !isKnown {
				service.policy.allowedHosts = []string{"*.0.0.1"}
			}
			subscription := subscriptionOf(fake.NewDevice())
			subscription.Endpoint = testCase.serverURL + "/push/secret"
			startedAt := time.Now()
			ctx, cancel := context.WithTimeout(context.Background(), callerTimeout)
			err := service.sendToDevice(ctx, subscription, []byte("{}"), SendOptions{})
			elapsed := time.Since(startedAt)
			cancel()
			if !errors.Is(err, ErrConnection) || errors.Is(err, ErrDeviceHostUnreachable) == isKnown || !strings.Contains(err.Error(), testCase.wantCause) {
				t.Errorf("%s, known host %v: got %v", testCase.name, isKnown, err)
				continue
			}
			if strings.Contains(err.Error(), "secret") {
				t.Errorf("%s: the error names the endpoint: %v", testCase.name, err)
			}
			if testCase.name == "hanging" && isKnown && elapsed < callerTimeout {
				t.Errorf("hanging, known host: gave up after %v, before the limit of the caller", elapsed)
			}
			if testCase.name == "hanging" && !isKnown && elapsed >= callerTimeout {
				t.Errorf("hanging, host only the device names: gave up after %v, want the shorter limit", elapsed)
			}
		}
	}
}

// TestStoredForeignAddressGetsNoConnection sends to a row from before the check became stricter: an IPv6 address
// whose zone ends like an allowed pattern. net/http would ignore the zone and connect to the address.
func TestStoredForeignAddressGetsNoConnection(t *testing.T) {
	fake := webpushtest.NewServer()
	defer fake.Close()
	var requestCount atomic.Int32
	inside := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requestCount.Add(1) }))
	defer inside.Close()
	insideURL, err := url.Parse(inside.URL)
	if err != nil {
		t.Fatal(err)
	}
	service := newTestService(t, fake)
	service.policy.allowedHosts = []string{"*.push.invalid"}
	subscription := subscriptionOf(fake.NewDevice())
	subscription.Endpoint = "http://[::ffff:127.0.0.1%25x.push.invalid]:" + insideURL.Port() + "/push/x"
	if err := service.sendToDevice(context.Background(), subscription, []byte("{}"), SendOptions{}); !errors.Is(err, ErrEndpointNotAllowed) || !isDeviceGone(err) {
		t.Errorf("got %v, want ErrEndpointNotAllowed (the device is deleted)", err)
	}
	if got := requestCount.Load(); got != 0 {
		t.Errorf("%d requests reached the address inside the network", got)
	}
}

// TestDeliveryReportOfFailures checks how failed devices are counted (the notification core decides from
// the numbers whether the channel goes on) and which failure reaches the admin page.
func TestDeliveryReportOfFailures(t *testing.T) {
	wrap := func(sentinel error) error { return fmt.Errorf("%w: cause", sentinel) }
	invented, unreachable, busy, refused, gone := wrap(ErrDeviceHostUnreachable), wrap(ErrConnection), wrap(ErrTemporary), wrap(ErrRejected), wrap(ErrSubscriptionGone)
	cases := []struct {
		name               string
		sendErrors         []error
		callerError        error
		wantReport         DeliveryReport // only the counters
		wantFailure        error
		wantServiceFailure error
	}{
		{"invented host", []error{invented}, nil, DeliveryReport{Temporary: 1}, invented, nil},
		{"invented and reached", []error{invented, nil}, nil, DeliveryReport{Temporary: 1}, invented, nil},
		{"invented, then refused", []error{invented, refused}, nil, DeliveryReport{Temporary: 1, Rejected: 1}, invented, refused},
		{"push service down", []error{unreachable}, nil, DeliveryReport{Unreachable: 1}, unreachable, unreachable},
		{"push service busy", []error{gone, busy}, nil, DeliveryReport{Temporary: 1}, busy, busy},
		{"caller gave up", []error{unreachable}, context.Canceled, DeliveryReport{Unreachable: 1}, unreachable, nil},
		{"caller gave up after an answer", []error{unreachable, refused}, context.Canceled, DeliveryReport{Unreachable: 1, Rejected: 1}, unreachable, refused},
		{"deadline of the caller", []error{unreachable}, context.DeadlineExceeded, DeliveryReport{Unreachable: 1}, unreachable, unreachable},
		{"only gone", []error{gone}, nil, DeliveryReport{}, nil, nil},
	}
	for _, testCase := range cases {
		var report DeliveryReport
		for _, sendError := range testCase.sendErrors {
			if sendError != nil && !isDeviceGone(sendError) {
				report.addFailure(sendError)
			}
		}
		if report.Failure != testCase.wantFailure {
			t.Errorf("%s: failure %v, want %v", testCase.name, report.Failure, testCase.wantFailure)
		}
		report.Failure = nil
		if report != testCase.wantReport {
			t.Errorf("%s: counted %+v, want %+v", testCase.name, report, testCase.wantReport)
		}
		if got := findServiceFailure(testCase.sendErrors, testCase.callerError); got != testCase.wantServiceFailure {
			t.Errorf("%s: failure for the admin page %v, want %v", testCase.name, got, testCase.wantServiceFailure)
		}
	}
	// The answer to a test message is the one of a push service that cannot be reached
	if got, want := DescribeError(invented), DescribeError(unreachable); got != want {
		t.Errorf("text for an invented host: %q, want %q", got, want)
	}
}

// TestAddDeviceValidation checks what AddDevice refuses before it touches the database: push off,
// a foreign endpoint, keys of the wrong size or no valid point.
func TestAddDeviceValidation(t *testing.T) {
	fake := webpushtest.NewServer()
	defer fake.Close()
	service := newTestService(t, fake)
	device := fake.NewDevice()
	valid := NewSubscription{Endpoint: device.Endpoint, PublicKey: device.PublicKey, AuthSecret: device.AuthSecret}

	cases := []struct {
		name   string
		change func(*NewSubscription)
	}{
		{"foreign host", func(device *NewSubscription) { device.Endpoint = "https://evil.example/x" }},
		{"short public key", func(device *NewSubscription) { device.PublicKey = device.PublicKey[:40] }},
		{"public key is no point", func(device *NewSubscription) {
			device.PublicKey = base64url.EncodeToString(append([]byte{4}, make([]byte, 64)...))
		}},
		{"no base64", func(device *NewSubscription) { device.PublicKey = "***" }},
		{"short auth", func(device *NewSubscription) { device.AuthSecret = "abc" }},
		{"empty", func(device *NewSubscription) { *device = NewSubscription{} }},
	}
	for _, testCase := range cases {
		subscription := valid
		testCase.change(&subscription)
		if _, err := service.AddDevice(context.Background(), 1, "hash", subscription, "agent"); !errors.Is(err, ErrInvalidSubscription) {
			t.Errorf("%s: got %v, want ErrInvalidSubscription", testCase.name, err)
		}
	}

	service.settings.IsEnabled = false
	if _, err := service.AddDevice(context.Background(), 1, "hash", valid, "agent"); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("push off: %v", err)
	}
}
