package account

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// newKnownDeviceService returns a service that can only sign and check marks.
func newKnownDeviceService(keyByte byte) *Service {
	return &Service{knownDeviceKey: bytes.Repeat([]byte{keyByte}, 32)}
}

// TestKnownDeviceMark checks for whom a mark counts: only for the same address, in any case, and only with the same key. It does not
// contain the address.
func TestKnownDeviceMark(t *testing.T) {
	service := newKnownDeviceService(1)
	cookieValue := service.AddKnownAccount("", "Lisa.Müller@example.org")
	if len(cookieValue) != deviceMarkLength || strings.Contains(strings.ToLower(cookieValue), "lisa") {
		t.Errorf("mark %q, want %d characters without the address", cookieValue, deviceMarkLength)
	}
	for _, testCase := range []struct {
		name        string
		service     *Service
		cookieValue string
		email       string
		want        bool
	}{
		{"same address", service, cookieValue, "Lisa.Müller@example.org", true},
		{"other case", service, cookieValue, "LISA.MÜLLER@EXAMPLE.ORG", true},
		{"after a restart", newKnownDeviceService(1), cookieValue, "lisa.müller@example.org", true},
		{"other address", service, cookieValue, "tom@example.org", false},
		{"other key", newKnownDeviceService(2), cookieValue, "lisa.müller@example.org", false},
		{"no cookie", service, "", "lisa.müller@example.org", false},
		{"no address", service, "", "", false},
		{"cut off", service, cookieValue[:deviceMarkLength-1], "lisa.müller@example.org", false},
		{"something appended", service, cookieValue + "A", "lisa.müller@example.org", false},
		{"among garbage", service, "\x00.<script>." + cookieValue, "lisa.müller@example.org", true},
		{"in the fifth place", service, strings.Repeat("x.", maxKnownAccountsPerDevice-1) + cookieValue, "lisa.müller@example.org", true},
		{"in the sixth place", service, strings.Repeat("x.", maxKnownAccountsPerDevice) + cookieValue, "lisa.müller@example.org", false},
	} {
		if got := testCase.service.isKnownDevice(testCase.cookieValue, testCase.email); got != testCase.want {
			t.Errorf("%s: known = %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

// TestAddKnownAccount checks the cookie of a shared computer: five accounts, the one that has not logged in for the longest time goes
// first, nobody is listed twice, and nothing that is no mark comes back to the browser.
func TestAddKnownAccount(t *testing.T) {
	service := newKnownDeviceService(1)
	emailOf := func(number int) string { return fmt.Sprintf("orga%d@example.org", number) }
	cookieValue := "<script>.not-a-mark"
	for number := 1; number <= maxKnownAccountsPerDevice; number++ {
		cookieValue = service.AddKnownAccount(cookieValue, emailOf(number))
		cookieValue = service.AddKnownAccount(cookieValue, emailOf(number))
		if want := number*(deviceMarkLength+1) - 1; len(cookieValue) != want {
			t.Errorf("cookie %q with %d accounts has %d characters, want %d", cookieValue, number, len(cookieValue), want)
		}
	}
	cookieValue = service.AddKnownAccount(cookieValue, emailOf(1)) // logs in again, so the second one is the oldest now
	cookieValue = service.AddKnownAccount(cookieValue, emailOf(6))
	for number, want := range map[int]bool{1: true, 2: false, 3: true, 4: true, 5: true, 6: true} {
		if got := service.isKnownDevice(cookieValue, emailOf(number)); got != want {
			t.Errorf("account %d: known = %v, want %v", number, got, want)
		}
	}
	if want := maxKnownAccountsPerDevice*(deviceMarkLength+1) - 1; len(cookieValue) != want {
		t.Errorf("cookie %q has %d characters, want %d", cookieValue, len(cookieValue), want)
	}
}

// TestRememberDevice checks the cookie: it keeps the other accounts of the device, and is sent over HTTPS only if the app is set up so.
func TestRememberDevice(t *testing.T) {
	service := newKnownDeviceService(1)
	for _, useSecureCookies := range []bool{false, true} {
		handler := &Handler{service: service, useSecureCookies: useSecureCookies}
		request := httptest.NewRequest(http.MethodPost, "/login", nil)
		request.AddCookie(&http.Cookie{Name: knownDevicesCookieName, Value: service.AddKnownAccount("", "tom@example.org")})
		recorder := httptest.NewRecorder()
		handler.rememberDevice(recorder, request, "lisa@example.org")
		cookies := recorder.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatalf("%d cookies, want 1", len(cookies))
		}
		cookie := cookies[0]
		if cookie.Secure != useSecureCookies || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" {
			t.Errorf("secure cookies %v: %+v", useSecureCookies, cookie)
		}
		if !service.isKnownDevice(cookie.Value, "tom@example.org") || !service.isKnownDevice(cookie.Value, "lisa@example.org") {
			t.Errorf("cookie %q does not hold both accounts", cookie.Value)
		}
	}
}
