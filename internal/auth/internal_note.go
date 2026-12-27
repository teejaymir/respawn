package auth

import (
	"errors"
	"strings"
	"unicode/utf8"
)

// ---------- Internal note of the orga ----------
//
// A free text of the orga on an account ("allergic to nuts", "pays in cash"). Only Admin -> Nutzer
// (users.view) and the person panel of the check-in desk (events.check_in) show it; the user
// themself never sees it. That is why it is deliberately not a field of User or CurrentUser, which
// are loaded on every request and handed around: a page gets the note only by asking for it here.
// It is no credential either and is not sent to Keycloak or Discord.

// MaxInternalNoteLength is the limit of a note in characters (not bytes); the form fields and the
// CHECK of column users.internal_note use the same number.
const MaxInternalNoteLength = 2000

// ErrInternalNoteTooLong is returned for a note with more than MaxInternalNoteLength characters.
var ErrInternalNoteTooLong = errors.New("internal note too long")

// NormalizeInternalNote brings the text of a form field into the stored form: line breaks as "\n"
// (browsers send "\r\n", which would count twice against the limit), no surrounding blank space
// and nothing PostgreSQL refuses (NUL bytes, invalid UTF-8). An empty result means no note.
func NormalizeInternalNote(note string) string {
	note = strings.ToValidUTF8(note, "")
	note = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\x00", "").Replace(note)
	return strings.TrimSpace(note)
}

// ValidateInternalNote checks the length of a normalized note.
func ValidateInternalNote(note string) error {
	if utf8.RuneCountInString(note) > MaxInternalNoteLength {
		return ErrInternalNoteTooLong
	}
	return nil
}
