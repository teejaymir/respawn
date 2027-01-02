// Known devices: a browser that has logged in to an account before may do so even while others behind the same address have locked the
// login (see loginGuard).

package account

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"slices"
	"strings"
	"time"

	"respawn/internal/auth"
)

const (
	knownDevicesCookieName = "respawn_known_devices"
	// knownDevicesLifetime is the longest time browsers keep a cookie. Every login starts it anew.
	knownDevicesLifetime = 400 * 24 * time.Hour
	// maxKnownAccountsPerDevice is enough for the shared computer of an orga team.
	maxKnownAccountsPerDevice = 5
	// deviceMarkBytes is how much of the HMAC a mark keeps: 128 bits cannot be guessed, and five marks stay a short cookie.
	deviceMarkBytes = 16
	// deviceMarkSeparator is no character of a mark. Those are hex digits: other encodings contain signs in which a web application
	// firewall in front of the app can see an attack ("--" is a comment in SQL), and a mark never changes.
	deviceMarkSeparator = "."
)

// deviceMarkLength is the length of a mark in the cookie.
var deviceMarkLength = hex.EncodedLen(deviceMarkBytes)

// deviceMark returns the mark that a device gets for the account with this address. It depends on the address alone, so the server
// stores nothing per device; it does not tell the address, and nobody can make one without the key. The server cannot tell its age
// either: a mark stays valid as long as the key, also for an address that no account has any more.
func deviceMark(key []byte, email string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(auth.LoginEmailKey(email)))
	return hex.EncodeToString(mac.Sum(nil)[:deviceMarkBytes])
}

// readDeviceMarks takes the value of the cookie apart. It is whatever the browser sends: only the first maxKnownAccountsPerDevice
// parts are looked at, and of those only the ones that can be a mark.
func readDeviceMarks(cookieValue string) []string {
	var marks []string
	parts := strings.SplitN(cookieValue, deviceMarkSeparator, maxKnownAccountsPerDevice+1)
	for _, part := range parts[:min(len(parts), maxKnownAccountsPerDevice)] {
		if len(part) != deviceMarkLength {
			continue
		}
		if _, err := hex.DecodeString(part); err == nil {
			marks = append(marks, part)
		}
	}
	return marks
}

// isKnownDevice reports whether the cookie of a visitor holds the mark for the typed address.
func (s *Service) isKnownDevice(cookieValue, email string) bool {
	wanted := []byte(deviceMark(s.knownDeviceKey, email))
	return slices.ContainsFunc(readDeviceMarks(cookieValue), func(mark string) bool { return hmac.Equal([]byte(mark), wanted) })
}

// AddKnownAccount returns the cookie value of a device on which the account with this address has just logged in. The newest mark
// comes first; with too many accounts the one that has not logged in for the longest time is dropped.
func (s *Service) AddKnownAccount(cookieValue, email string) string {
	newest := deviceMark(s.knownDeviceKey, email)
	others := slices.DeleteFunc(readDeviceMarks(cookieValue), func(mark string) bool { return mark == newest })
	marks := append([]string{newest}, others...)
	return strings.Join(marks[:min(len(marks), maxKnownAccountsPerDevice)], deviceMarkSeparator)
}

// readKnownDevicesCookie returns the value of the cookie, "" without one.
func readKnownDevicesCookie(r *http.Request) string {
	cookie, err := r.Cookie(knownDevicesCookieName)
	if err != nil {
		return ""
	}
	return cookie.Value
}

// rememberDevice notes in the browser that the account with this address has logged in there. Call it wherever a login was
// successful, before the answer is written. Logging out keeps the cookie: the next login is when it is needed.
func (h *Handler) rememberDevice(w http.ResponseWriter, r *http.Request, email string) {
	http.SetCookie(w, &http.Cookie{
		Name: knownDevicesCookieName, Value: h.service.AddKnownAccount(readKnownDevicesCookie(r), email), Path: "/",
		MaxAge: int(knownDevicesLifetime.Seconds()), HttpOnly: true, Secure: h.useSecureCookies, SameSite: http.SameSiteLaxMode,
	})
}
