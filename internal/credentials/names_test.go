// Unit tests for the pure helpers of the login rule that propose a nickname for an account
// created from a Keycloak login.

package credentials

import (
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"respawn/internal/keycloak"
	"respawn/internal/textcheck"
)

// TestDeriveNickname checks that the preferred user name of Keycloak is used unless it is
// empty, an e-mail address or too long; otherwise the part of the address before the "@".
func TestDeriveNickname(t *testing.T) {
	longName := strings.Repeat("ä", maxNicknameLength+1)
	testCases := []struct {
		description string
		preferred   string
		email       string
		want        string
	}{
		{"preferred user name", " Lenox ", "lena@example.org", "Lenox"},
		{"preferred user name at the limit", strings.Repeat("ä", maxNicknameLength), "lena@example.org", strings.Repeat("ä", maxNicknameLength)},
		{"no preferred user name", "", "lena@example.org", "lena"},
		{"preferred user name is the address", "lena@example.org", "lena@example.org", "lena"},
		{"preferred user name too long", longName, "lena@example.org", "lena"},
		{"long local part is shortened by characters", "", longName + "@example.org", strings.Repeat("ä", maxNicknameLength)},
		{"invisible characters are dropped", "Le\u200Bn\u202Eox\x00", "lena@example.org", "Lenox"},
		{"line break and hard space become a space", "Le\n\u00A0nox", "lena@example.org", "Le nox"},
		{"emoji stays", "Lena \U0001F469\u200D\U0001F4BB", "lena@example.org", "Lena \U0001F469\u200D\U0001F4BB"},
		{"nothing visible is left", "\u200B\u3164", "lena@example.org", "lena"},
		{"invisible characters in the local part", "", "le\u200Bna@example.org", "lena"},
		{"empty local part", "", "@example.org", "user"},
		{"blank local part", "", "  @example.org", "user"},
	}
	for _, testCase := range testCases {
		got := deriveNickname(keycloak.Identity{PreferredUsername: testCase.preferred}, testCase.email)
		if got != testCase.want {
			t.Errorf("%s: deriveNickname = %q, want %q", testCase.description, got, testCase.want)
		}
	}
}

// TestCleanLine checks that a name from Keycloak passes the check of the profile afterwards.
func TestCleanLine(t *testing.T) {
	for name, want := range map[string]string{
		" Lena ":            "Lena",
		"Lena\nMaria":       "Lena Maria",
		"Le\x00na\xff":      "Lena",
		"Anne\u2028\tMarie": "Anne Marie",
		"\n":                "",
	} {
		if got := cleanLine(name); got != want || !textcheck.IsLine(got) {
			t.Errorf("cleanLine(%q) = %q, want %q", name, got, want)
		}
	}
}

// TestNumberedNickname checks the order of attempts: the base, then "-2" … up to
// maxNicknameAttempts, then a random suffix; the result never exceeds the nickname limit.
func TestNumberedNickname(t *testing.T) {
	if got := numberedNickname("anna", 1); got != "anna" {
		t.Errorf("attempt 1 = %q, want the base", got)
	}
	if got := numberedNickname("anna", 2); got != "anna-2" {
		t.Errorf("attempt 2 = %q, want anna-2", got)
	}
	if got := numberedNickname("anna", maxNicknameAttempts); got != "anna-20" {
		t.Errorf("attempt %d = %q, want anna-20", maxNicknameAttempts, got)
	}

	randomSuffix := regexp.MustCompile(`^anna-[0-9a-f]{6}$`)
	first, second := numberedNickname("anna", maxNicknameAttempts+1), numberedNickname("anna", maxNicknameAttempts+1)
	if !randomSuffix.MatchString(first) || !randomSuffix.MatchString(second) {
		t.Errorf("random attempts %q and %q do not look like anna-<6 hex digits>", first, second)
	}

	// A base at the limit is shortened by characters so that base and suffix fit
	longBase := strings.Repeat("ä", maxNicknameLength)
	for _, attempt := range []int{2, maxNicknameAttempts, maxNicknameAttempts + 1} {
		got := numberedNickname(longBase, attempt)
		if length := utf8.RuneCountInString(got); length != maxNicknameLength {
			t.Errorf("attempt %d of a long base has %d characters, want %d", attempt, length, maxNicknameLength)
		}
		if !utf8.ValidString(got) {
			t.Errorf("attempt %d of a long base is no valid UTF-8", attempt)
		}
	}
}
