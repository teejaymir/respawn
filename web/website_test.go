package web

import (
	"strings"
	"testing"
)

// TestIsValidWebsiteURL: only http(s) addresses with a host, without whitespace and within the
// length limit are links; every other scheme is refused because the address becomes a link.
func TestIsValidWebsiteURL(t *testing.T) {
	longPath := strings.Repeat("a", MaxWebsiteURLLength-len("https://example.org/"))
	testCases := []struct {
		name    string
		address string
		want    bool
	}{
		{"https", "https://example.org", true},
		{"http with path and query", "http://example.org/anfahrt?stadt=osnabrueck#parken", true},
		{"with port", "https://example.org:8443/", true},
		{"exactly the limit", "https://example.org/" + longPath, true},
		{"one character too long", "https://example.org/" + longPath + "a", false},
		{"empty", "", false},
		{"no scheme", "example.org", false},
		{"javascript", "javascript:alert(1)", false},
		{"data", "data:text/html,<script>alert(1)</script>", false},
		{"ftp", "ftp://example.org", false},
		{"mailto", "mailto:orga@example.org", false},
		{"scheme without host", "https://", false},
		{"protocol relative", "//example.org", false},
		{"space inside", "https://example.org/a b", false},
		{"space at the edge", " https://example.org", false},
		{"line break", "https://example.org/\nx", false},
		{"upper case scheme is still http", "HTTPS://example.org", true},
		{"broken escape", "https://example.org/%zz", false},
	}
	for _, testCase := range testCases {
		if got := IsValidWebsiteURL(testCase.address); got != testCase.want {
			t.Errorf("%s: IsValidWebsiteURL(%q) = %v, want %v", testCase.name, testCase.address, got, testCase.want)
		}
	}
}
