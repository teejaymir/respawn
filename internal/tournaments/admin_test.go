// Tests of the messages for the errors of the store (admin.go) – without database.

package tournaments

import (
	"errors"
	"testing"

	"respawn/internal/database"
	"respawn/web"
)

// TestMissingObjectsHaveTheirOwnMessage checks that every "not found" wraps the shared error and that only a missing
// tournament is reported as one: web.TranslateStoreError would call every other missing object a tournament, too.
func TestMissingObjectsHaveTheirOwnMessage(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{ErrTournamentNotFound, "Dieses Turnier gibt es nicht (mehr)."},
		{ErrEventNotFound, "Dieses Event gibt es nicht (mehr)."},
		{ErrTemplateNotFound, "Diese Turniervorlage gibt es nicht (mehr)."},
		{ErrTemplateVersionNotFound, "Diese Version der Vorlage gibt es nicht."},
		{ErrTeamNotFound, "Dieses Team gibt es nicht (mehr)."},
		{ErrNotEntered, "Diese Person ist in diesem Turnier nicht (mehr) eingetragen."},
		{ErrMatchNotFound, "Dieses Spiel gibt es nicht."},
		{ErrBreakNotFound, "Diese Pause gibt es nicht (mehr)."},
		{ErrHighscoreEntryNotFound, "Diese Einreichung gibt es nicht (mehr)."},
	}
	for _, testCase := range cases {
		if !errors.Is(testCase.err, database.ErrNotFound) {
			t.Errorf("%v does not wrap database.ErrNotFound", testCase.err)
		}
		var userError *web.UserError
		if !errors.As(translateError(testCase.err), &userError) || userError.Message != testCase.want {
			t.Errorf("translateError(%v) = %v, want %q", testCase.err, translateError(testCase.err), testCase.want)
		}
	}
}
