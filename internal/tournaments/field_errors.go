// Errors of the store that belong to a text field – team name, note, reason – translated into messages at
// that field. Several forms share each of these fields, so the translation is here and not in one of them.

package tournaments

import (
	"errors"

	"respawn/internal/messages"
)

// Messages for a text that is too long or cannot be stored (also in translateError and the Validate methods).
var (
	noteTooLongMessage       = messages.Text("tournaments.note_too_long")
	reasonTooLongMessage     = messages.Text("tournaments.reason_too_long")
	invalidCharactersMessage = messages.Text("common.invalid_characters")
)

// teamNameFieldErrors translates errors about the team name into field errors (field
// name); nil if the error does not belong to the name. The one translation of
// these errors – founding (foundTeam) and renaming (renameTeam) use it.
func teamNameFieldErrors(err error) map[string]string {
	switch {
	case errors.Is(err, ErrInvalidTeamName):
		return map[string]string{"name": messages.Text("tournaments.team_name_invalid")}
	case errors.Is(err, ErrTeamNameCharacters):
		return map[string]string{"name": invalidCharactersMessage}
	case errors.Is(err, ErrTeamNameTaken):
		return map[string]string{"name": messages.Text("tournaments.team_name_taken")}
	}
	return nil
}

// textFieldErrors translates errors about the note of a match or the reason of an action into field errors
// (fields note and reason); nil if the error belongs to neither.
func textFieldErrors(err error) map[string]string {
	switch {
	case errors.Is(err, ErrReasonTooLong):
		return map[string]string{"reason": reasonTooLongMessage}
	case errors.Is(err, ErrReasonCharacters):
		return map[string]string{"reason": invalidCharactersMessage}
	case errors.Is(err, ErrNoteTooLong):
		return map[string]string{"note": noteTooLongMessage}
	case errors.Is(err, ErrNoteCharacters):
		return map[string]string{"note": invalidCharactersMessage}
	}
	return nil
}
