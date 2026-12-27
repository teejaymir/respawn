// HTTP: submit a value in a highscore tournament (route in public.go).

package tournaments

import (
	"errors"
	"net/http"
	"strings"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// submitHighscore (POST /events/{id}/tournaments/{tid}/highscores, fields
// score and note, login required) submits a value as captain (for team size 1 as
// participant); the orga confirms it. Other mode, cancelled, before the
// start, after the end time, not in the tournament, no captain or
// disqualified → 409 with the first reason (highscoreSubmitError). Value does not fit the scoring or note too long →
// form with error (HTMX 200 with the leaderboard, otherwise page with 422).
// Success: with HTMX the leaderboard anew (fragment tournament_public_bracket) +
// toast, without HTMX flash and redirect. A team with maxOpenHighscoreEntriesPerTeam
// submissions the orga has not decided on gets the form with an error (HTMX 200, otherwise
// the page with 429) and keeps the value it typed.
func (h *Handler) submitHighscore(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	values := highscoreFormValues{Score: strings.TrimSpace(r.PostFormValue("score")), Note: r.PostFormValue("note")}
	err := h.service.SubmitHighscore(r.Context(), tournament.ID, auth.CurrentUserFrom(r.Context()).ID,
		HighscoreInput{Score: values.Score, Note: values.Note})
	var fieldErrors web.FieldErrors
	switch {
	case errors.As(err, &fieldErrors):
		h.renderSubmitErrors(w, r, http.StatusUnprocessableEntity, event, tournament, values, fieldErrors)
	case errors.Is(err, ErrTooManyOpenHighscoreEntries):
		limitError := map[string]string{"score": messages.TextWith("tournaments.highscore_too_many_open", maxOpenHighscoreEntriesPerTeam)}
		h.renderSubmitErrors(w, r, http.StatusTooManyRequests, event, tournament, values, limitError)
	case errors.Is(err, ErrNotEntered):
		// translateError means by ErrNotEntered a person from the address (404) –
		// here it is the viewer themselves, who does not take part
		h.render.Fail(w, r, conflictError(messages.Text("tournaments.highscore_submit_not_entered")))
	case errors.Is(err, ErrNotCaptain):
		h.render.Fail(w, r, conflictError(messages.Text("tournaments.highscore_submit_captain_only")))
	case err != nil:
		h.render.Fail(w, r, translateError(err))
	default:
		h.respondWithPublicBracket(w, r, event, tournament, messages.Text("tournaments.highscore_submitted"))
	}
}

// renderSubmitErrors shows the form "Wert einreichen" with errors and input: HTMX 200 with the leaderboard, otherwise the
// page with pageStatus. If submitting has become impossible by now, the form is missing and the response is 409.
func (h *Handler) renderSubmitErrors(w http.ResponseWriter, r *http.Request, pageStatus int, event EventInfo, tournament Tournament,
	values highscoreFormValues, fieldErrors map[string]string) {
	h.renderPublicBracketErrors(w, r, pageStatus, event, tournament, translateError(ErrSubmissionsClosed), func(bracket *publicBracketData) bool {
		if bracket == nil || bracket.OwnHighscore == nil || !bracket.OwnHighscore.CanSubmit {
			return false
		}
		bracket.OwnHighscore.Values, bracket.OwnHighscore.Errors = values, fieldErrors
		return true
	})
}
