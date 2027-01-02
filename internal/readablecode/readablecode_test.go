package readablecode

import (
	"regexp"
	"strings"
	"testing"
)

// TestNew checks the form the wiki shows and that every call gives another code.
func TestNew(t *testing.T) {
	form := regexp.MustCompile(`^[A-Z2-7]{4}-[A-Z2-7]{4}-[A-Z2-7]{4}-[A-Z2-7]{4}$`)
	seen := map[string]bool{}
	for range 100 {
		code := New()
		if !form.MatchString(code) || !HasForm(code) {
			t.Fatalf("New() = %q, want four groups of four characters", code)
		}
		if seen[code] {
			t.Fatalf("New() = %q twice", code)
		}
		seen[code] = true
	}
}

// TestGroup checks texts whose length is no multiple of four, and the empty one.
func TestGroup(t *testing.T) {
	for characters, want := range map[string]string{"": "", "ABC": "ABC", "ABCD": "ABCD", "ABCDE": "ABCD-E", "ABCDEFGH": "ABCD-EFGH"} {
		if got := Group(characters); got != want {
			t.Errorf("Group(%q) = %q, want %q", characters, got, want)
		}
	}
}

// TestHasForm checks which spellings still count as a code, and that the normalized text is the same for all of them.
func TestHasForm(t *testing.T) {
	const code = "K7OF-M2XI-6RTB-4WNC"
	for _, testCase := range []struct {
		name, typed string
		want        bool
	}{
		{"as created", code, true},
		{"lower case", strings.ToLower(code), true},
		{"without hyphens", "K7OFM2XI6RTB4WNC", true},
		{"spaces around and between", " K7OF M2XI 6RTB 4WNC\t", true},
		{"digits 0 and 1 for O and I", "K70F-M2X1-6RTB-4WNC", true},
		{"empty", "", false},
		{"six digits", "123456", false},
		{"one character missing", "K7OF-M2XI-6RTB-4WN", false},
		{"one character more", code + "A", false},
		{"a digit outside the alphabet", "K7OF-M2XI-6RTB-4WN9", false},
		{"line break at the end", code + "\n", false},
		{"invalid bytes", "K7OF-M2XI-6RTB-4WN\xff", false},
	} {
		got := HasForm(testCase.typed)
		if got != testCase.want {
			t.Errorf("%s: HasForm(%q) = %t, want %t", testCase.name, testCase.typed, got, testCase.want)
		}
		if got && Normalize(testCase.typed) != "K7OFM2XI6RTB4WNC" {
			t.Errorf("%s: Normalize(%q) = %q", testCase.name, testCase.typed, Normalize(testCase.typed))
		}
	}
}
