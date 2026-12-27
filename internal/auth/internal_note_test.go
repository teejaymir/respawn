package auth

import (
	"errors"
	"strings"
	"testing"
)

// TestNormalizeInternalNote checks line breaks, surrounding blank space and characters the
// database would refuse.
func TestNormalizeInternalNote(t *testing.T) {
	cases := []struct {
		name, input, want string
	}{
		{"empty", "", ""},
		{"blank only", " \r\n\t \n", ""},
		{"windows line breaks", "one\r\ntwo\r\n\r\nthree", "one\ntwo\n\nthree"},
		{"old mac line breaks", "one\rtwo", "one\ntwo"},
		{"surrounding space", "  pays in cash \n", "pays in cash"},
		{"indentation inside stays", "list:\n  - nuts", "list:\n  - nuts"},
		{"nul byte", "a\x00b", "ab"},
		{"invalid UTF-8", "a\xffb", "ab"},
	}
	for _, testCase := range cases {
		if got := NormalizeInternalNote(testCase.input); got != testCase.want {
			t.Errorf("%s: NormalizeInternalNote(%q) = %q, want %q", testCase.name, testCase.input, got, testCase.want)
		}
	}
}

// TestValidateInternalNote checks that the limit counts characters, not bytes.
func TestValidateInternalNote(t *testing.T) {
	if err := ValidateInternalNote(""); err != nil {
		t.Errorf("empty note: %v", err)
	}
	// Umlauts take two bytes each
	if err := ValidateInternalNote(strings.Repeat("ä", MaxInternalNoteLength)); err != nil {
		t.Errorf("%d umlauts: %v", MaxInternalNoteLength, err)
	}
	if err := ValidateInternalNote(strings.Repeat("ä", MaxInternalNoteLength+1)); !errors.Is(err, ErrInternalNoteTooLong) {
		t.Errorf("%d umlauts: got %v, want ErrInternalNoteTooLong", MaxInternalNoteLength+1, err)
	}
	// "\r\n" of a browser counts once after normalizing: exactly the limit, one third more as sent
	note := NormalizeInternalNote(strings.Repeat("a\r\n", MaxInternalNoteLength/2-1) + "bb")
	if err := ValidateInternalNote(note); err != nil {
		t.Errorf("%d characters with windows line breaks: %v", len(note), err)
	}
}
