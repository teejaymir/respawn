// Helpers for the texts Respawn posts to Discord (internal/notifications builds them):
// masking Discord's Markdown in user-provided values and keeping a message within
// Discord's length limit.

package discord

import (
	"strings"
	"unicode/utf8"
)

// MaxMessageLength is the longest message content Discord accepts (characters).
const MaxMessageLength = 2000

// markdownSpecialCharacters are the characters Discord reads as formatting or structure:
// emphasis (* _ ~), code (`), spoilers (|), quotes (>), headings (#), lists (-), links
// ([ ] ( )), mentions and custom emojis (< :) and the backslash itself.
const markdownSpecialCharacters = "\\*_~`|>#-[]()<:"

// EscapeMarkdown puts a backslash before every character Discord reads as Markdown, so a
// team or tournament name like "**Red**" or "[Click](https://…)" shows up literally
// instead of formatting the message, faking a link or looking like a mention. Only for
// values from users – the fixed parts of a message may format on purpose.
func EscapeMarkdown(text string) string {
	var builder strings.Builder
	builder.Grow(len(text))
	for _, character := range text {
		if strings.ContainsRune(markdownSpecialCharacters, character) {
			builder.WriteByte('\\')
		}
		builder.WriteRune(character)
	}
	return builder.String()
}

// CutMessage shortens a message to MaxMessageLength characters; a cut message ends with
// "…" so the reader sees that something is missing.
func CutMessage(text string) string {
	if utf8.RuneCountInString(text) <= MaxMessageLength {
		return text
	}
	return string([]rune(text)[:MaxMessageLength-1]) + "…"
}
