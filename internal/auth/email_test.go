package auth

import (
	"strings"
	"testing"
	"unicode"

	"respawn/internal/messages"
)

// refusedLetters are the letters no address may have: the first ten become another letter in lower case, whose upper case is
// not them (Kelvin, Angstrom and Ohm sign, I with dot, capital sharp s, theta symbol, four digraphs in title case), and the
// long s counts as s for strings.EqualFold.
var refusedLetters = []rune{'\u212A', '\u212B', '\u2126', '\u0130', '\u1E9E', '\u03F4', '\u01C5', '\u01C8', '\u01CB', '\u01F2', '\u017F'}

// TestValidateEmailLetters checks that an address with a letter that is only alike to another one is refused, and names it,
// while every other letter stays allowed.
func TestValidateEmailLetters(t *testing.T) {
	for _, letter := range refusedLetters {
		for _, email := range []string{"mar" + string(letter) + "o@example.org", "marko@" + string(letter) + "example.org"} {
			want := messages.TextWith("auth.email_letter_refused", string(letter))
			if err := ValidateEmail(email); err == nil || err.Error() != want {
				t.Errorf("%+q: error %v, want %q", email, err, want)
			}
		}
	}
	for _, email := range []string{"marko@example.org", "MARKO@EXAMPLE.ORG", "Ümlaut@example.org", "ümlaut@example.org", "straße@example.org",
		"\u0131\u03C2\u00B5@example.org", "\u01C4\u01C6@example.org"} {
		if err := ValidateEmail(email); err != nil {
			t.Errorf("%+q: unexpected error %v", email, err)
		}
	}
}

// TestRefusedLetters walks through all of Unicode: exactly refusedLetters are refused, and two letters that are left have the
// same lower case only as the upper and lower case of one letter. That is what keeps two mailboxes apart in the database
// and in Keycloak, which both compare in lower case.
func TestRefusedLetters(t *testing.T) {
	var refused []rune
	allowedByLowerCase := map[rune][]rune{}
	for character := rune(0); character <= unicode.MaxRune; character++ {
		if isLookalike(character) {
			refused = append(refused, character)
			continue
		}
		lower := unicode.ToLower(character)
		allowedByLowerCase[lower] = append(allowedByLowerCase[lower], character)
	}
	if len(refused) != len(refusedLetters) {
		t.Errorf("%d letters are refused, want %d: %+q", len(refused), len(refusedLetters), string(refused))
	}
	for _, letter := range refusedLetters {
		if !strings.ContainsRune(string(refused), letter) {
			t.Errorf("%+q is not refused", letter)
		}
	}
	for lower, characters := range allowedByLowerCase {
		for _, character := range characters {
			if character != lower && character != unicode.ToUpper(lower) {
				t.Errorf("%+q and %+q have the same lower case", character, lower)
			}
		}
	}
}

// TestIsSameEmail checks that only upper and lower case make no difference: letters that are merely alike are two mailboxes.
func TestIsSameEmail(t *testing.T) {
	testCases := []struct {
		first, second string
		want          bool
	}{
		{"marko@example.org", "marko@example.org", true},
		{"Marko@Example.org", "mARKO@example.ORG", true},
		{"Ümlaut@example.org", "ümlaut@example.org", true},
		{"mar\u212Ao@example.org", "mar\u212Ao@example.org", true},
		{"mar\u212Ao@example.org", "marko@example.org", false},
		{"mar\u212Ao@example.org", "marKo@example.org", false},
		{"\u212B@example.org", "å@example.org", false},
		{"mu\u017Fter@example.org", "muster@example.org", false},
		{"\u0131@example.org", "i@example.org", false},
		{"\u00B5@example.org", "\u03BC@example.org", false},
		{"marko@example.org", "marko@example.com", false},
	}
	for _, testCase := range testCases {
		if IsSameEmail(testCase.first, testCase.second) != testCase.want || IsSameEmail(testCase.second, testCase.first) != testCase.want {
			t.Errorf("IsSameEmail(%+q, %+q) != %t", testCase.first, testCase.second, testCase.want)
		}
	}
}
