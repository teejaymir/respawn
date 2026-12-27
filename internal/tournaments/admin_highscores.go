// HTTP: manage submissions of a highscore tournament
// (/management/events/{id}/tournaments/{tid}/highscores/…): enter a value for a team,
// confirm and reject submissions (also take back confirmed
// ones). All routes require management.access + tournaments.manage.
//
// The tools are on the tournament page in the card "Bestenliste"
// (#tournament-bracket, fragment admin_tournament_bracket). With HTMX each
// action returns this card anew (with a toast), without HTMX flash and redirect to the
// tournament page. The store checks the rules (store_highscores.go).

package tournaments

import (
	"errors"
	"net/http"
	"strings"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// registerHighscoreAdmin registers the routes of the submissions (requireManage from Register).
func (h *Handler) registerHighscoreAdmin(mux web.Router, requireManage func(http.HandlerFunc) http.HandlerFunc) {
	const highscorePath = "/management/events/{id}/tournaments/{tid}/highscores"
	mux.HandleFunc("POST "+highscorePath, requireManage(h.enterHighscore))
	mux.HandleFunc("POST "+highscorePath+"/{entryID}/confirmation", requireManage(h.confirmHighscore))
	mux.HandleFunc("POST "+highscorePath+"/{entryID}/rejection", requireManage(h.rejectHighscore))
}

// ---------- Responses ----------

// respondWithHighscoreAdmin reports the success of an action: with HTMX the card
// "Bestenliste" anew (freshly loaded) and a toast, without HTMX flash and
// redirect to the tournament page.
func (h *Handler) respondWithHighscoreAdmin(w http.ResponseWriter, r *http.Request, event EventInfo, tournament Tournament, message string) {
	respondWithSection(h, w, r, managementTournamentURL(event.ID, tournament.ID), message, "admin_tournament_bracket",
		func() (*Bracket, error) { return h.loadBracket(r, tournament) })
}

// renderHighscoreAdminErrors shows the card "Bestenliste" with the errors and
// input that prepare enters ("Wert eintragen" or the reason of one submission):
// with HTMX only the card (200, since HTMX does not swap 4xx), otherwise the
// whole tournament page with 422.
func (h *Handler) renderHighscoreAdminErrors(w http.ResponseWriter, r *http.Request, event EventInfo, tournament Tournament,
	prepare func(*HighscoreStage)) {
	markErrors := func(bracket *Bracket) {
		if bracket != nil && bracket.Highscore != nil {
			prepare(bracket.Highscore)
		}
	}
	if !web.IsHTMX(r) {
		h.renderTournamentPage(w, r, http.StatusUnprocessableEntity, event, tournament, func(data *tournamentPageData) {
			markErrors(data.Bracket)
		})
		return
	}
	bracket, err := h.loadBracket(r, tournament)
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	markErrors(bracket)
	h.render.Partial(w, http.StatusOK, "admin_tournament_bracket", bracket)
}

// highscoreEntryIDFromPath returns the ID of the submission {entryID} from the path;
// whether it belongs to the tournament the store checks (tournament_id in the
// query), so that it cannot be changed via the address of another tournament.
// Invalid → ErrHighscoreEntryNotFound.
func highscoreEntryIDFromPath(r *http.Request) (int64, error) {
	entryID, found := web.PathID(r, "entryID")
	if !found {
		return 0, ErrHighscoreEntryNotFound
	}
	return entryID, nil
}

// ---------- Tools ----------

// enterHighscore (POST …/{tid}/highscores, fields team_id, score, note) enters
// a value for a team, confirmed right away – also after the end time.
// Other mode, cancelled or registration phase → 409; then no team chosen, value does not fit the
// scoring or note too long → field error; then team of another tournament → 404, team disqualified → 409.
func (h *Handler) enterHighscore(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	values := highscoreFormValues{TeamID: r.PostFormValue("team_id"), Score: strings.TrimSpace(r.PostFormValue("score")),
		Note: r.PostFormValue("note")}
	err := h.service.EnterHighscore(r.Context(), tournament.ID, parsePositiveID(values.TeamID),
		HighscoreInput{Score: values.Score, Note: values.Note}, auth.CurrentUserFrom(r.Context()).ID)
	var fieldErrors web.FieldErrors
	switch {
	case errors.As(err, &fieldErrors):
		h.renderHighscoreAdminErrors(w, r, event, tournament, func(stage *HighscoreStage) {
			stage.EnterForm.Values, stage.EnterForm.Errors = values, fieldErrors
		})
	case err != nil:
		h.render.Fail(w, r, translateError(err))
	default:
		h.respondWithHighscoreAdmin(w, r, event, tournament, messages.Text("tournaments.highscore_entered"))
	}
}

// confirmHighscore (POST …/highscores/{entryID}/confirmation) confirms a
// submission; the value counts for the highscore list from then on. Submission of
// another tournament → 404; already checked, registration phase or cancelled → 409.
func (h *Handler) confirmHighscore(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	entryID, err := highscoreEntryIDFromPath(r)
	if err == nil {
		err = h.service.ConfirmHighscore(r.Context(), tournament.ID, entryID, auth.CurrentUserFrom(r.Context()).ID)
	}
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	h.respondWithHighscoreAdmin(w, r, event, tournament, messages.Text("tournaments.highscore_confirmed"))
}

// rejectHighscore (POST …/highscores/{entryID}/rejection, field reason) rejects
// a submission or takes back a confirmed value; the reason
// is visible to the team. Submission of another tournament → 404; already rejected,
// registration phase or cancelled → 409; then reason too long → field error on the
// form of this submission.
func (h *Handler) rejectHighscore(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	reason := r.PostFormValue("reason")
	isWithdrawal := false
	entryID, err := highscoreEntryIDFromPath(r)
	if err == nil {
		isWithdrawal, err = h.service.RejectHighscore(r.Context(), tournament.ID, entryID, reason, auth.CurrentUserFrom(r.Context()).ID)
	}
	if fieldErrors := textFieldErrors(err); fieldErrors != nil {
		h.renderHighscoreAdminErrors(w, r, event, tournament, func(stage *HighscoreStage) {
			stage.RejectForm = highscoreRejectForm{EntryID: entryID, Reason: reason, Error: fieldErrors["reason"]}
		})
		return
	}
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	message := messages.Text("tournaments.highscore_rejected")
	if isWithdrawal {
		message = messages.Text("tournaments.highscore_withdrawn")
	}
	h.respondWithHighscoreAdmin(w, r, event, tournament, message)
}
