package database

import "testing"

// TestSearchPattern checks the escaping and which searches count as empty.
func TestSearchPattern(t *testing.T) {
	tests := []struct{ name, query, want string }{
		{"empty", "", ""},
		{"only spaces", "  ", ""},
		{"trimmed", " lisa ", "%lisa%"},
		{"special characters of LIKE", `50%_\`, `%50\%\_\\%`},
		{"only NUL", "\x00", ""},
		{"only an invalid byte", "\xff", ""},
		{"spaces around an invalid character", " \x00 ", ""},
		{"NUL inside", "a\x00b", "%ab%"},
	}
	for _, test := range tests {
		if got := SearchPattern(test.query); got != test.want {
			t.Errorf("%s: SearchPattern(%q) = %q, want %q", test.name, test.query, got, test.want)
		}
	}
}
