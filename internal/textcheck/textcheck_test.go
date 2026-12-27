package textcheck

import "testing"

// TestTextChecks checks both rules with the characters that matter: what the database refuses, what
// breaks a line and what must stay allowed.
func TestTextChecks(t *testing.T) {
	tests := []struct {
		name         string
		text         string
		wantStorable bool
		wantLine     bool
	}{
		{"empty", "", true, true},
		{"umlauts and emoji", "Größe 🎮 „Zitat“", true, true},
		{"replacement character typed by the user", "a\uFFFDb", true, true},
		{"line break", "a\nb", true, false},
		{"carriage return", "a\rb", true, false},
		{"tab", "a\tb", true, false},
		{"escape", "a\x1bb", true, false},
		{"C1 control character", "a\u0085b", true, false},
		{"line separator", "a\u2028b", true, false},
		{"paragraph separator", "a\u2029b", true, false},
		{"NUL", "a\x00b", false, false},
		{"invalid byte", "a\xffb", false, false},
		{"cut off character", "a\xc3", false, false},
	}
	for _, test := range tests {
		if got := IsStorable(test.text); got != test.wantStorable {
			t.Errorf("%s: IsStorable() = %v, want %v", test.name, got, test.wantStorable)
		}
		if got := IsLine(test.text); got != test.wantLine {
			t.Errorf("%s: IsLine() = %v, want %v", test.name, got, test.wantLine)
		}
	}
}

// TestMakeStorable checks that only the characters the database refuses disappear and that the result is
// always storable.
func TestMakeStorable(t *testing.T) {
	tests := []struct{ name, text, want string }{
		{"empty", "", ""},
		{"umlauts, emoji and line break stay", "Größe 🎮\n%_", "Größe 🎮\n%_"},
		{"replacement character typed by the user stays", "a\uFFFDb", "a\uFFFDb"},
		{"NUL", "a\x00b", "ab"},
		{"only NUL", "\x00\x00", ""},
		{"invalid byte", "a\xffb", "ab"},
		{"cut off character", "a\xc3", "a"},
		{"NUL inside a character does not join its halves", "a\xc3\x00\xa4b", "ab"},
	}
	for _, test := range tests {
		got := MakeStorable(test.text)
		if got != test.want {
			t.Errorf("%s: MakeStorable() = %q, want %q", test.name, got, test.want)
		}
		if !IsStorable(got) {
			t.Errorf("%s: %q is not storable", test.name, got)
		}
	}
}

// TestIsName checks that a name has no invisible characters while emoji built from several still work.
func TestIsName(t *testing.T) {
	tests := []struct {
		name string
		text string
		want bool
	}{
		{"empty", "", true},
		{"umlauts, space and sharp s", "Jürgen Groß", true},
		{"combining accent", "Zoe\u0308", true},
		{"emoji", "Anna 🎮", true},
		{"emoji of several joined by ZWJ", "👨‍💻", true},
		{"emoji with skin tone and ZWJ", "👩🏽‍🚀", true},
		{"emoji with variation selector", "❤️", true},
		{"emoji with variation selector and ZWJ", "🏳️‍🌈", true},
		{"keycap", "1️⃣", true},
		{"line break", "a\nb", false},
		{"NUL", "a\x00b", false},
		{"zero-width space", "An\u200bna", false},
		{"joiner between letters", "An\u200dna", false},
		{"joiner at the start", "\u200dAnna", false},
		{"two joiners after an emoji", "🎮\u200d\u200dA", false},
		{"joiner at the end after an emoji", "👩\u200d", false},
		{"joiner between an emoji and a letter", "👩\u200dA", false},
		{"variation selector after a letter", "Anna\ufe0f", false},
		{"two variation selectors after an emoji", "❤\ufe0f\ufe0f", false},
		{"right-to-left override", "\u202eannA", false},
		{"byte order mark", "\ufeffAnna", false},
		{"soft hyphen", "An\u00adna", false},
		{"Hangul filler", "\u3164", false},
		{"empty Braille pattern", "\u2800", false},
		{"combining grapheme joiner", "An\u034fna", false},
		{"no-break space", "Anna\u00a0B", false},
	}
	for _, test := range tests {
		if got := IsName(test.text); got != test.want {
			t.Errorf("%s: IsName(%q) = %v, want %v", test.name, test.text, got, test.want)
		}
	}
}

// TestMakeName checks that a cleaned name passes IsName and keeps its emoji.
func TestMakeName(t *testing.T) {
	tests := []struct{ name, text, want string }{
		{"nothing to do", "Jürgen 👨\u200d💻 ❤\ufe0f", "Jürgen 👨\u200d💻 ❤\ufe0f"},
		{"zero-width space", "An\u200bna", "Anna"},
		{"emoji cut at its joiner", "👨\u200d", "👨"},
		{"joiner behind a dropped variation selector", "A\ufe0f\u200d💻", "A💻"},
		{"NUL, line break and broken UTF-8", "A\x00n\nn\xffa", "Anna"},
		{"nothing visible", "\u200b\u3164", ""},
	}
	for _, test := range tests {
		got := MakeName(test.text)
		if got != test.want || !IsName(got) {
			t.Errorf("%s: MakeName(%q) = %q, want %q", test.name, test.text, got, test.want)
		}
	}
}
