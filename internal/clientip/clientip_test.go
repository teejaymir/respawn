package clientip

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

// clientFor runs the middleware for one request and returns what From reports.
func clientFor(t *testing.T, remoteAddress string, forwardedFor []string, trusted ...string) string {
	t.Helper()
	var prefixes []netip.Prefix
	for _, text := range trusted {
		prefixes = append(prefixes, netip.MustParsePrefix(text))
	}
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.RemoteAddr = remoteAddress
	for _, value := range forwardedFor {
		request.Header.Add("X-Forwarded-For", value)
	}
	var found string
	Middleware(prefixes)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		found = From(r)
	})).ServeHTTP(httptest.NewRecorder(), request)
	return found
}

// TestClientAddress checks the trusted-proxy rules.
func TestClientAddress(t *testing.T) {
	tests := []struct {
		name          string
		remoteAddress string
		forwardedFor  []string
		trusted       []string
		want          string
	}{
		{"direct connection", "192.0.2.10:5000", nil, nil, "192.0.2.10"},
		{"trusted proxy with one entry", "10.0.0.1:5000", []string{"203.0.113.5"}, []string{"10.0.0.0/8"}, "203.0.113.5"},
		{"chain with two trusted proxies", "10.0.0.1:5000", []string{"203.0.113.5, 10.0.0.2"}, []string{"10.0.0.0/8"}, "203.0.113.5"},
		{"forged left entry is ignored", "10.0.0.1:5000", []string{"1.1.1.1, 203.0.113.5"}, []string{"10.0.0.0/8"}, "203.0.113.5"},
		{"several header lines", "10.0.0.1:5000", []string{"1.1.1.1", "203.0.113.5"}, []string{"10.0.0.0/8"}, "203.0.113.5"},
		{"untrusted remote ignores header", "192.0.2.10:5000", []string{"203.0.113.5"}, []string{"10.0.0.0/8"}, "192.0.2.10"},
		{"invalid entry", "10.0.0.1:5000", []string{"203.0.113.5, garbage"}, []string{"10.0.0.0/8"}, "10.0.0.1"},
		{"missing header", "10.0.0.1:5000", nil, []string{"10.0.0.0/8"}, "10.0.0.1"},
		{"IPv6", "[::1]:1234", []string{"2001:db8::7"}, []string{"::1/128"}, "2001:db8::7"},
		{"IPv6 direct", "[::1]:1234", nil, nil, "::1"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := clientFor(t, test.remoteAddress, test.forwardedFor, test.trusted...); got != test.want {
				t.Errorf("client = %q, want %q", got, test.want)
			}
		})
	}
}

// TestFromContext checks that the context of a request carries the same address as the request, and any other context none.
func TestFromContext(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.RemoteAddr = "192.0.2.10:5000"
	Middleware(nil)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if got := FromContext(r.Context()); got != "192.0.2.10" || got != From(r) {
			t.Errorf("from the context %q, from the request %q, want 192.0.2.10", got, From(r))
		}
	})).ServeHTTP(httptest.NewRecorder(), request)
	if got := FromContext(request.Context()); got != "" {
		t.Errorf("without middleware %q, want none", got)
	}
}

// TestFromWithoutMiddleware checks the fallback to RemoteAddr.
func TestFromWithoutMiddleware(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.RemoteAddr = "192.0.2.10:5000"
	request.Header.Set("X-Forwarded-For", "203.0.113.5")
	if got := From(request); got != "192.0.2.10" {
		t.Errorf("From = %q, want 192.0.2.10", got)
	}
}
