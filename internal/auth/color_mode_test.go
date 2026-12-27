package auth

import "testing"

// TestIsKnownColorMode checks that only the three colour modes are accepted – the value ends up in
// an attribute of every page.
func TestIsKnownColorMode(t *testing.T) {
	for colorMode, isKnown := range map[string]bool{
		"system":                 true,
		"light":                  true,
		"dark":                   true,
		"":                       false,
		"Dark":                   false,
		" dark":                  false,
		"auto":                   false,
		`dark" onload="alert(1)`: false,
	} {
		if got := IsKnownColorMode(colorMode); got != isKnown {
			t.Errorf("IsKnownColorMode(%q) = %v, want %v", colorMode, got, isKnown)
		}
	}
}
