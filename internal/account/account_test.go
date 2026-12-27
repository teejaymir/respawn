// Unit tests for the pure rules of the account pages: where the login may lead back to and
// which requests pass while a profile is incomplete.

package account

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"respawn/internal/credentials"
	"respawn/internal/messages"
	"respawn/web"
)

// TestSafeReturnPath checks that only paths of this site survive as target after the login.
func TestSafeReturnPath(t *testing.T) {
	cases := map[string]string{
		"":                       "/",
		"/":                      "/",
		"/admin?x=1":             "/admin?x=1",
		"/events/3":              "/events/3",
		"//evil.example":         "/",
		"/\\evil.example":        "/",
		"https://evil.example/":  "/",
		"javascript:alert(1)":    "/",
		"evil.example/account":   "/",
		" /account":              "/",
		"/account/../admin/news": "/account/../admin/news",
		// Browsers drop tabs and line breaks from an address, so these are "//evil.example" to them
		"/\t/evil.example":  "/",
		"/\n/evil.example":  "/",
		"/\r/evil.example":  "/",
		"\t//evil.example":  "/",
		"/\t\\evil.example": "/",
		"/events\x00":       "/",
		"/events\x7f":       "/",
		// Browsers read a backslash as a slash, wherever it stands
		"/events/\\evil.example": "/",
		"///evil.example":        "/",
		"https:/evil.example":    "/",
		"https:":                 "/",
		"https:evil.example":     "/",
		"/%zz":                   "/",
		// Percent-encoded they are ordinary characters of the path or the query
		"/news?q=a%09b%5C":          "/news?q=a%09b%5C",
		"/news?q=https://a.example": "/news?q=https://a.example",
		"/articles/über-uns":        "/articles/über-uns",
	}
	for returnTo, want := range cases {
		if got := safeReturnPath(returnTo); got != want {
			t.Errorf("safeReturnPath(%q) = %q, want %q", returnTo, got, want)
		}
	}
}

// TestIsExemptFromProfileCompletion checks which requests pass although the profile is
// incomplete: the completion page, logout and ending an impersonation only as POST, the
// confirmation link and the technical routes.
func TestIsExemptFromProfileCompletion(t *testing.T) {
	testCases := []struct {
		method   string
		path     string
		isExempt bool
	}{
		{http.MethodGet, completeProfilePath, true},
		{http.MethodPost, completeProfilePath, true},
		{http.MethodDelete, completeProfilePath, false},
		{http.MethodPost, "/logout", true},
		{http.MethodGet, "/logout", false},
		{http.MethodPost, "/impersonation/end", true},
		{http.MethodGet, "/impersonation/end", false},
		{http.MethodGet, "/account/confirm-email", true},
		{http.MethodPost, "/account/confirm-email", true},
		{http.MethodGet, "/static/css/main.css", true},
		{http.MethodGet, "/media/ab/abc.web.jpg", true},
		{http.MethodGet, "/healthz", true},
		{http.MethodPost, "/csp-report", true},
		{http.MethodGet, "/favicon.ico", true},
		{http.MethodGet, "/", false},
		{http.MethodGet, "/account", false},
		{http.MethodGet, "/events/1", false},
		{http.MethodGet, "/staticfake", false},
	}
	for _, testCase := range testCases {
		request := httptest.NewRequest(testCase.method, testCase.path, nil)
		if got := isExemptFromProfileCompletion(request); got != testCase.isExempt {
			t.Errorf("%s %s: exempt %v, want %v", testCase.method, testCase.path, got, testCase.isExempt)
		}
	}
}

// TestTranslateKeycloakRefusals checks that a refused name, another refused value and an outage of Keycloak get an answer each,
// at a registration and on the own account page, and that none of them names Keycloak.
func TestTranslateKeycloakRefusals(t *testing.T) {
	unknown := errors.New("database is gone")
	for name, testCase := range map[string]struct{ got, want error }{
		"registration, password": {translateRegistrationError(fmt.Errorf("creating: %w", credentials.ErrPasswordRejected)),
			web.FieldErrors{"password": messages.Text("account.password_rejected")}},
		"registration, both names": {translateRegistrationError(fmt.Errorf("creating: %w", &credentials.NameRefusedError{IsFirstNameRefused: true, IsLastNameRefused: true})),
			web.FieldErrors{"first_name": messages.Text("account.name_refused"), "last_name": messages.Text("account.name_refused")}},
		"registration, another value": {translateRegistrationError(fmt.Errorf("creating: %w", credentials.ErrAccountRefused)),
			&web.UserError{Message: messages.Text("account.register_refused")}},
		"registration, outage": {translateRegistrationError(fmt.Errorf("creating: %w", credentials.ErrUnavailable)),
			&web.UserError{Status: http.StatusServiceUnavailable, Message: messages.Text("account.register_unavailable")}},
		"registration, unknown": {translateRegistrationError(unknown), unknown},
		"own account, a value": {translateChangeError(fmt.Errorf("changing: %w", credentials.ErrAccountRefused)),
			&web.UserError{Message: messages.Text("account.change_refused")}},
		"own account, outage": {translateChangeError(fmt.Errorf("changing: %w", credentials.ErrUnavailable)),
			&web.UserError{Status: http.StatusServiceUnavailable, Message: messages.Text("account.change_unavailable")}},
		"own account, unknown": {translateChangeError(unknown), unknown},
	} {
		if !reflect.DeepEqual(testCase.got, testCase.want) {
			t.Errorf("%s: got %#v, want %#v", name, testCase.got, testCase.want)
		}
		// The messages themselves: as an error, field errors only name their fields
		shown := testCase.got.Error()
		if fieldErrors, isFieldErrors := testCase.got.(web.FieldErrors); isFieldErrors {
			shown = fmt.Sprint(map[string]string(fieldErrors))
		}
		if strings.Contains(strings.ToLower(shown), "keycloak") {
			t.Errorf("%s: the answer names keycloak: %s", name, shown)
		}
	}
}
