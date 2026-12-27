// HTTP: report the result of one's own match (route in public.go).

package tournaments

import (
	"errors"
	"net/http"
	"strings"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/internal/tournaments/competition"
	"respawn/web"
)

// reportScore (POST /events/{id}/tournaments/{tid}/matches/{matchID}/report,
// fields own_score and opponent_score, team1_id and team2_id as the page showed them,
// login required) reports the result as captain of
// one of the two teams (for team size 1 the participant); the server
// assigns the points from the reporter's view to score1/score2. An earlier
// report is overwritten; the orga confirms. Match of another tournament
// → 404; not in the match, match without opponent, already confirmed or walkover,
// tournament cancelled, own team disqualified or other teams in the match than the page showed → 409;
// invalid points or draw → form with error (HTMX 200 with the
// bracket, otherwise page with 422); report changed too often → the same with 429. Success: with HTMX the bracket anew (fragment
// tournament_public_bracket) + toast, without HTMX flash and redirect.
func (h *Handler) reportScore(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	matchID, found := web.PathID(r, "matchID")
	if !found {
		h.render.Fail(w, r, errMatchNotFound)
		return
	}

	// 1. Report; the store finds the team of the reporter, assigns the points and validates them
	values := reportFormValues{OwnScore: strings.TrimSpace(r.PostFormValue("own_score")), OpponentScore: strings.TrimSpace(r.PostFormValue("opponent_score"))}
	values.ExpectedTeams = readExpectedTeams(r)
	err := h.service.ReportScore(r.Context(), tournament.ID, matchID, auth.CurrentUserFrom(r.Context()).ID, values.ExpectedTeams,
		ReportInput{OwnScore: web.ParseFormNumber(values.OwnScore), OpponentScore: web.ParseFormNumber(values.OpponentScore)})

	// 2. Respond
	var fieldErrors web.FieldErrors
	switch {
	case errors.As(err, &fieldErrors):
		h.renderReportErrors(w, r, http.StatusUnprocessableEntity, event, tournament, matchID, values, fieldErrors)
	case errors.Is(err, ErrTooManyReportChanges):
		limitError := map[string]string{"own_score": messages.TextWith("tournaments.too_many_report_changes", maxReportChanges)}
		h.renderReportErrors(w, r, http.StatusTooManyRequests, event, tournament, matchID, values, limitError)
	case err != nil:
		h.render.Fail(w, r, translateError(err))
	default:
		h.respondWithPublicBracket(w, r, event, tournament, messages.Text("tournaments.score_reported"))
	}
}

// reportFormValues are the points of the form "Ergebnis melden" as entered and the pairing it sent along.
type reportFormValues struct {
	OwnScore, OpponentScore string
	ExpectedTeams           ExpectedTeams
}

// renderReportErrors shows the form "Ergebnis melden" of the match with errors and input: HTMX 200 with the bracket,
// otherwise the page with pageStatus. The form keeps the pairing it sent: a fresh one would let points for the old
// opponent through on the next try. If the match can no longer be reported by now, the form is missing and the
// response is 409.
func (h *Handler) renderReportErrors(w http.ResponseWriter, r *http.Request, pageStatus int, event EventInfo, tournament Tournament,
	matchID int64, values reportFormValues, fieldErrors map[string]string) {
	h.renderPublicBracketErrors(w, r, pageStatus, event, tournament, translateError(competition.ErrMatchClosed), func(bracket *publicBracketData) bool {
		if bracket == nil {
			return false
		}
		for _, ownMatch := range bracket.OwnMatches {
			if ownMatch.MatchID == matchID {
				ownMatch.Errors, ownMatch.OwnScoreValue, ownMatch.OpponentScoreValue = fieldErrors, values.OwnScore, values.OpponentScore
				ownMatch.ExpectedTeams = values.ExpectedTeams
				return true
			}
		}
		return false
	})
}
