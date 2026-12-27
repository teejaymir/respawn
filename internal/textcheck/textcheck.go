// Package textcheck tells whether a text from a form can be stored and shown as it is. PostgreSQL
// refuses NUL and broken UTF-8, so without this check such an input ends in a 500 instead of a
// message at the field.
//
// The Validate methods of the areas use it and report common.invalid_characters. A search has no field to
// report at; it drops such characters with MakeStorable. The package imports only the standard library, so
// that every package (also auth and database) can use it.
package textcheck

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// IsStorable reports whether PostgreSQL accepts the text: valid UTF-8 without NUL. For texts of
// several lines, where line breaks and tabs are fine.
func IsStorable(text string) bool {
	return utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

// IsLine reports whether the text is storable and fits on one line: no line break, tab or other
// control character. For titles, names and everything that goes into a mail header.
func IsLine(text string) bool {
	return IsStorable(text) && !strings.ContainsFunc(text, func(character rune) bool {
		// the line and paragraph separators of Unicode are no control characters, but break the line
		return unicode.IsControl(character) || character == '\u2028' || character == '\u2029'
	})
}

// IsName reports whether the text is fit for a nickname, clan or role name: a line without characters
// nobody can see. "Anna" with a zero-width space would otherwise pass as a second "Anna". Emoji stay
// allowed: the joiner and the variation selectors that build them count only where they do that.
func IsName(text string) bool {
	if !IsLine(text) {
		return false
	}
	characters := []rune(text)
	for index, character := range characters {
		if isInvisible(character) && !isPartOfEmoji(characters, index) {
			return false
		}
	}
	return true
}

// MakeName drops the characters IsName refuses. For names from outside that nobody can correct in a field, or
// a name after cutting it, which can leave half an emoji.
func MakeName(text string) string {
	text = MakeStorable(text)
	for !IsName(text) {
		// Dropping one character can leave another without its neighbour, hence the loop
		characters := []rune(text)
		var kept []rune
		for index, character := range characters {
			if IsLine(string(character)) && (!isInvisible(character) || isPartOfEmoji(characters, index)) {
				kept = append(kept, character)
			}
		}
		text = string(kept)
	}
	return text
}

// Characters that build emoji out of others, and a symbol that shows nothing.
const (
	emptyBraillePattern = '\u2800'
	zeroWidthJoiner     = '\u200D'
	textPresentation    = '\uFE0E'
	emojiPresentation   = '\uFE0F'
	keycap              = '\u20E3' // the box around a digit
)

// isInvisible reports whether a character shows nothing or looks like an ordinary space without being one.
func isInvisible(character rune) bool {
	return unicode.In(character, unicode.Cf, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point) ||
		character != ' ' && unicode.Is(unicode.Zs, character) || character == emptyBraillePattern
}

// isPartOfEmoji reports whether the invisible character at index belongs to an emoji: a variation selector
// right after a symbol or before the box around a digit, or the joiner between two symbols (skin tones are
// symbols, too). A joiner at the end joins nothing and would make a second name that looks the same.
func isPartOfEmoji(characters []rune, index int) bool {
	if index == 0 || index+1 == len(characters) && characters[index] == zeroWidthJoiner {
		return false
	}
	previous := characters[index-1]
	switch characters[index] {
	case textPresentation:
		return isSymbol(previous)
	case emojiPresentation:
		return isSymbol(previous) || index+1 < len(characters) && characters[index+1] == keycap
	case zeroWidthJoiner:
		return (isSymbol(previous) || previous == emojiPresentation) && isSymbol(characters[index+1])
	}
	return false
}

// isSymbol reports whether a character is a visible symbol, as emoji and skin tones are.
func isSymbol(character rune) bool {
	return character != emptyBraillePattern && unicode.In(character, unicode.So, unicode.Sk, unicode.Sm)
}

// Truncate cuts text to at most maxCharacters characters, not bytes, so that it is still valid UTF-8.
func Truncate(text string, maxCharacters int) string {
	if utf8.RuneCountInString(text) <= maxCharacters {
		return text
	}
	return string([]rune(text)[:maxCharacters])
}

// MakeStorable drops what PostgreSQL refuses, NUL and broken UTF-8, and keeps the rest. For texts
// without a field to report at, like a search or the user agent of a browser: a form reports such input with
// IsStorable instead of changing it silently. NUL goes last, because removing it first could join two broken
// pieces to a character nobody entered.
func MakeStorable(text string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(text, ""), "\x00", "")
}
