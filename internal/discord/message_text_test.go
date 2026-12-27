package discord

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// TestEscapeMarkdown checks that every special character gets its backslash and other text
// stays as it is.
func TestEscapeMarkdown(t *testing.T) {
	cases := map[string]string{
		"Team Red":                 "Team Red",
		"**bold**":                 `\*\*bold\*\*`,
		"[Click](https://x.de)":    `\[Click\]\(https\://x.de\)`,
		"<@123> :smile: @everyone": `\<@123\> \:smile\: @everyone`,
		"a_b~c`d|e>f#g-h\\i":       "a\\_b\\~c\\`d\\|e\\>f\\#g\\-h\\\\i",
		"Ümlaut ä":                 "Ümlaut ä",
	}
	for input, want := range cases {
		if got := EscapeMarkdown(input); got != want {
			t.Errorf("EscapeMarkdown(%q) = %q, want %q", input, got, want)
		}
	}
}

// TestCutMessage checks the limit of 2000 characters (not bytes) and the ellipsis.
func TestCutMessage(t *testing.T) {
	exact := strings.Repeat("ä", MaxMessageLength)
	if got := CutMessage(exact); got != exact {
		t.Errorf("a message of exactly 2000 characters was cut")
	}
	cut := CutMessage(exact + "b")
	if utf8.RuneCountInString(cut) != MaxMessageLength || !strings.HasSuffix(cut, "…") {
		t.Errorf("cut message: %d characters, ends with %q", utf8.RuneCountInString(cut), cut[len(cut)-3:])
	}
}
