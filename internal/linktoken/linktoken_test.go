package linktoken

import (
	"regexp"
	"testing"
)

// TestNewToken checks length, alphabet, randomness and the stored hash of new tokens.
func TestNewToken(t *testing.T) {
	hashPattern := regexp.MustCompile(`^[0-9a-f]{64}$`)
	seenTokens := map[string]bool{}
	for range 50 {
		token, tokenHash, err := New()
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if !IsWellFormed(token) {
			t.Errorf("token %q is not well-formed", token)
		}
		if !hashPattern.MatchString(tokenHash) {
			t.Errorf("hash %q does not fit the column check", tokenHash)
		}
		if tokenHash != Hash(token) {
			t.Errorf("hash does not belong to the token")
		}
		if tokenHash == token {
			t.Errorf("the token itself must never be the stored value")
		}
		if seenTokens[token] {
			t.Errorf("token repeated: %q", token)
		}
		seenTokens[token] = true
	}
}

// TestHashToken checks a known SHA-256 value, so the stored format never changes by accident.
func TestHashToken(t *testing.T) {
	const want = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824" // sha256("hello")
	if got := Hash("hello"); got != want {
		t.Errorf("Hash = %q, want %q", got, want)
	}
}

// TestIsWellFormedToken refuses everything that New cannot produce.
func TestIsWellFormedToken(t *testing.T) {
	validToken, _, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	testCases := map[string]bool{
		validToken:             true,
		"":                     false,
		validToken[:42]:        false,
		validToken + "A":       false,
		validToken[:42] + "=":  false, // padding is not part of the raw encoding
		validToken[:42] + "+":  false, // standard alphabet, not URL-safe
		validToken[:42] + "/":  false,
		validToken[:42] + "\n": false,
	}
	for token, want := range testCases {
		if got := IsWellFormed(token); got != want {
			t.Errorf("IsWellFormed(%q) = %v, want %v", token, got, want)
		}
	}
}
