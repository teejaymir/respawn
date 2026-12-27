// HTTP: matches of a tournament (/management/events/{id}/tournaments/{tid}/matches/…):
// the match page with its tools – enter or correct the result,
// award a walkover, reset, note – and "Bestätigen" of a report from
// the tournament bracket. All routes require management.access + tournaments.manage.
//
// The forms of the match page return the section
// #tournament-match-admin (fragment admin_tournament_match_tools) anew with HTMX;
// without HTMX they redirect to the match page. If a change would reset follow-up
// matches, the section first asks (FollowUpResetError). The data of the section and
// how it is loaded are in match_tools.go.

package tournaments

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// registerMatchAdmin registers the routes of the matches (requireManage from Register).
func (h *Handler) registerMatchAdmin(mux web.Router, requireManage func(http.HandlerFunc) http.HandlerFunc) {
	const matchPath = "/management/events/{id}/tournaments/{tid}/matches/{matchID}"
	mux.HandleFunc("GET "+matchPath, requireManage(h.showMatch))
	mux.HandleFunc("POST "+matchPath+"/confirm", requireManage(h.confirmScore))
	mux.HandleFunc("POST "+matchPath+"/score", requireManage(h.saveScore))
	mux.HandleFunc("POST "+matchPath+"/walkover", requireManage(h.setWalkover))
	mux.HandleFunc("POST "+matchPath+"/reset", requireManage(h.resetMatch))
	mux.HandleFunc("POST "+matchPath+"/note", requireManage(h.saveMatchNote))
}

// ---------- Loading and rendering ----------

// loadMatchPath loads event, tournament and match ID from the path. Whether the
// match belongs to the tournament is checked where it is used: the store
// (tournament_id in the query → ErrMatchNotFound) and loadMatchTools for the page –
// otherwise it could be changed via the address of another tournament. On errors
// the response is already written.
func (h *Handler) loadMatchPath(w http.ResponseWriter, r *http.Request) (EventInfo, Tournament, int64, bool) {
	return h.loadTournamentWithPathID(w, r, "matchID", errMatchNotFound)
}

// renderMatchTools shows the section of the match page: with HTMX only the
// fragment (always 200, since HTMX does not swap 4xx), otherwise the whole page with
// status. prepare may change the data beforehand (errors, prompt); nil = nothing.
func (h *Handler) renderMatchTools(w http.ResponseWriter, r *http.Request, status int, event EventInfo, tournament Tournament,
	matchID int64, prepare func(*matchToolsData)) {
	data, err := h.loadMatchTools(r, event, tournament.ID, matchID)
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	if prepare != nil {
		prepare(&data)
	}
	if web.IsPartial(r) {
		h.render.Partial(w, http.StatusOK, "admin_tournament_match_tools", data)
		return
	}
	page := matchPageData{BackURL: managementTournamentURL(event.ID, tournament.ID), Tournament: data.Tournament,
		MatchLabel: data.MatchLabel, Tools: data}
	h.renderEventManagementPage(w, r, status, "management_tournament_match", messages.TextWith("tournaments.page_title_with_tournament", map[string]any{"Name": data.MatchLabel, "Tournament": tournament.Name}), page)
}

// ---------- Page ----------

// showMatch (GET /management/events/{id}/tournaments/{tid}/matches/{matchID}) shows
// the match page: round, round start, teams (disqualified marked),
// status, result, report, the organizer's tools and the log of the
// match. Match of another tournament → 404.
func (h *Handler) showMatch(w http.ResponseWriter, r *http.Request) {
	event, tournament, matchID, found := h.loadMatchPath(w, r)
	if !found {
		return
	}
	h.renderMatchTools(w, r, http.StatusOK, event, tournament, matchID, nil)
}

// ---------- Responses of the tools ----------

// respondWithMatchTools responds after a successful action: with HTMX the
// reloaded section + toast, without HTMX flash and redirect to the match page.
func (h *Handler) respondWithMatchTools(w http.ResponseWriter, r *http.Request, event EventInfo, tournament Tournament,
	matchID int64, message string) {
	respondWithSection(h, w, r, managementMatchURL(event.ID, tournament.ID, matchID), message, "admin_tournament_match_tools",
		func() (matchToolsData, error) {
			return h.loadMatchTools(r, event, tournament.ID, matchID)
		})
}

// respondWithMatchFieldErrors shows the form form with errors and the
// input (HTMX 200, otherwise whole page with 422).
func (h *Handler) respondWithMatchFieldErrors(w http.ResponseWriter, r *http.Request, event EventInfo, tournament Tournament,
	matchID int64, form string, values matchFormValues, fieldErrors map[string]string) {
	h.renderMatchTools(w, r, http.StatusUnprocessableEntity, event, tournament, matchID, func(data *matchToolsData) {
		data.ErrorForm, data.Errors = form, fieldErrors
		applyFormValues(data, form, values)
	})
}

// applyFormValues takes the input of the form form into the pre-fill.
func applyFormValues(data *matchToolsData, form string, values matchFormValues) {
	switch form {
	case "score":
		data.Values.Score1, data.Values.Score2 = values.Score1, values.Score2
	case "walkover":
		data.Values.WinnerTeamID = values.WinnerTeamID
	case "note":
		data.Values.Note = values.Note
	}
	data.Values.Reason, data.Values.ShownTeams = values.Reason, values.ShownTeams
}

// respondWithMatchError handles the error of an action: prompt for
// *FollowUpResetError (HTMX 200, without HTMX whole page with 200, since
// it is no input error), field errors for invalid points, reason or note (textFieldErrors),
// otherwise the translated message (409/404).
func (h *Handler) respondWithMatchError(w http.ResponseWriter, r *http.Request, event EventInfo, tournament Tournament,
	matchID int64, form string, values matchFormValues, err error) {
	var followUpResetError *FollowUpResetError
	var scoreErrors web.FieldErrors
	fieldErrors := textFieldErrors(err)
	switch {
	case errors.As(err, &scoreErrors):
		h.respondWithMatchFieldErrors(w, r, event, tournament, matchID, form, values, scoreErrors)
	case errors.As(err, &followUpResetError):
		h.renderMatchTools(w, r, http.StatusOK, event, tournament, matchID, func(data *matchToolsData) {
			data.FollowUpReset = newFollowUpResetPrompt(data.MatchURL, form, values, followUpResetError.Matches)
		})
	case fieldErrors != nil:
		h.respondWithMatchFieldErrors(w, r, event, tournament, matchID, form, values, fieldErrors)
	default:
		h.render.Fail(w, r, translateError(err))
	}
}

// readExpectedTeams reads the pairing the page of a match form showed (team1_id, team2_id; empty = slot free), for the
// orga's forms and for the report of a captain. A missing or invalid team leaves IsGiven false, so the store treats the
// form as outdated.
func readExpectedTeams(r *http.Request) ExpectedTeams {
	readTeamID := func(field string) (teamID *int64, isGiven bool) {
		value := r.PostFormValue(field)
		if value == "" {
			return nil, r.PostForm.Has(field)
		}
		id, err := strconv.ParseInt(value, 10, 64)
		return &id, err == nil
	}
	team1ID, isTeam1Given := readTeamID("team1_id")
	team2ID, isTeam2Given := readTeamID("team2_id")
	return ExpectedTeams{Team1ID: team1ID, Team2ID: team2ID, IsGiven: isTeam1Given && isTeam2Given}
}

// readMatchIntervention reads what every form of the orga for a match sends along: the pairing its page showed
// (readExpectedTeams), the reason and the follow-up matches the prompt named (reset_match_id, repeated); an invalid match
// ID confirms nothing.
func readMatchIntervention(r *http.Request, tournamentID, matchID int64) MatchIntervention {
	intervention := MatchIntervention{TournamentID: tournamentID, MatchID: matchID, ActorUserID: auth.CurrentUserFrom(r.Context()).ID,
		ExpectedTeams: readExpectedTeams(r), Reason: r.PostFormValue("reason")}
	for _, value := range r.PostForm["reset_match_id"] {
		if resetMatchID, err := strconv.ParseInt(value, 10, 64); err == nil {
			intervention.ConfirmedResetMatchIDs = append(intervention.ConfirmedResetMatchIDs, resetMatchID)
		}
	}
	return intervention
}

// readMatchFormValues reads the fields of the forms score, walkover and reset as entered, to show them again; a form has
// only some of them.
func readMatchFormValues(r *http.Request) matchFormValues {
	values := matchFormValues{Score1: strings.TrimSpace(r.PostFormValue("score1")), Score2: strings.TrimSpace(r.PostFormValue("score2")),
		WinnerTeamID: strings.TrimSpace(r.PostFormValue("winner_team_id")), Reason: r.PostFormValue("reason")}
	for _, field := range []string{"team1_id", "team2_id"} {
		if r.PostForm.Has(field) {
			values.ShownTeams = append(values.ShownTeams, hiddenField{field, r.PostFormValue(field)})
		}
	}
	return values
}

// ---------- Tools ----------

// confirmScore (POST …/matches/{matchID}/confirm, from the admin bracket, fields score1,
// score2, team1_id and team2_id as the page showed them) confirms
// a team's report; the winner advances. No report, a report changed since then, match
// closed or tournament cancelled → 409. With HTMX the bracket comes anew
// (fragment admin_tournament_bracket) with a toast; if this decides the final,
// the page reloads, because the status changes. Without HTMX flash
// and redirect to the tournament page.
func (h *Handler) confirmScore(w http.ResponseWriter, r *http.Request) {
	event, tournament, matchID, found := h.loadMatchPath(w, r)
	if !found {
		return
	}
	shownScore := ScoreInput{Score1: web.ParseFormNumber(r.PostFormValue("score1")), Score2: web.ParseFormNumber(r.PostFormValue("score2"))}
	intervention := readMatchIntervention(r, tournament.ID, matchID)
	intervention.Reason = "" // the form has no such field; a value sent anyway must not reach the log
	isFinished, err := h.service.ConfirmScore(r.Context(), intervention, shownScore)
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}

	message := messages.TextWith("tournaments.score_confirmed", isFinished)
	if isFinished {
		// The status changed: the whole page reloads, also with HTMX
		web.SetFlash(w, web.KindSuccess, message)
		web.Redirect(w, r, managementTournamentURL(event.ID, tournament.ID))
		return
	}
	respondWithSection(h, w, r, managementTournamentURL(event.ID, tournament.ID), message, "admin_tournament_bracket",
		func() (*Bracket, error) { return h.loadBracket(r, tournament) })
}

// saveScore (POST …/matches/{matchID}/score, fields score1, score2, reason, team1_id,
// team2_id and per confirmed follow-up match reset_match_id) enters the result or corrects it –
// also in a finished tournament. Other teams than the page showed → 409. Invalid points or a reason too long →
// form with errors; if the winner changes and that has consequences, first the
// prompt, which names the matches. Responses like respondWithMatchTools or respondWithMatchError.
func (h *Handler) saveScore(w http.ResponseWriter, r *http.Request) {
	event, tournament, matchID, found := h.loadMatchPath(w, r)
	if !found {
		return
	}
	// 1. Read the input
	values := readMatchFormValues(r)
	score := ScoreInput{Score1: web.ParseFormNumber(values.Score1), Score2: web.ParseFormNumber(values.Score2)}

	// 2. Save; the store validates the points (the stage decides whether a draw counts), prompt and reason
	isFinished, err := h.service.SaveScore(r.Context(), readMatchIntervention(r, tournament.ID, matchID), score)
	if err != nil {
		h.respondWithMatchError(w, r, event, tournament, matchID, "score", values, err)
		return
	}
	h.respondWithMatchTools(w, r, event, tournament, matchID, messages.TextWith("tournaments.score_saved", isFinished))
}

// setWalkover (POST …/matches/{matchID}/walkover, fields winner_team_id,
// reason, team1_id, team2_id, reset_match_id) awards the match as a walkover for the
// chosen team. No winner chosen → field error; team not in the match or
// disqualified → 409. Prompt and responses as in saveScore.
func (h *Handler) setWalkover(w http.ResponseWriter, r *http.Request) {
	event, tournament, matchID, found := h.loadMatchPath(w, r)
	if !found {
		return
	}
	values := readMatchFormValues(r)
	winnerTeamID, err := strconv.ParseInt(values.WinnerTeamID, 10, 64)
	if err != nil || winnerTeamID <= 0 {
		h.respondWithMatchFieldErrors(w, r, event, tournament, matchID, "walkover", values,
			map[string]string{"winner_team_id": messages.Text("tournaments.winner_required")})
		return
	}
	isFinished, err := h.service.SetWalkover(r.Context(), readMatchIntervention(r, tournament.ID, matchID), winnerTeamID)
	if err != nil {
		h.respondWithMatchError(w, r, event, tournament, matchID, "walkover", values, err)
		return
	}
	h.respondWithMatchTools(w, r, event, tournament, matchID, messages.TextWith("tournaments.walkover_saved", isFinished))
}

// resetMatch (POST …/matches/{matchID}/reset, fields reason, team1_id,
// team2_id, reset_match_id) resets a decided or reported match
// to open; if it was the final, the tournament is running again. Open match
// or bye → 409. Prompt and responses as in saveScore.
func (h *Handler) resetMatch(w http.ResponseWriter, r *http.Request) {
	event, tournament, matchID, found := h.loadMatchPath(w, r)
	if !found {
		return
	}
	if err := h.service.ResetMatch(r.Context(), readMatchIntervention(r, tournament.ID, matchID)); err != nil {
		h.respondWithMatchError(w, r, event, tournament, matchID, "reset", readMatchFormValues(r), err)
		return
	}
	h.respondWithMatchTools(w, r, event, tournament, matchID, messages.Text("tournaments.score_reset"))
}

// saveMatchNote (POST …/matches/{matchID}/note, field note) saves the note
// that everyone sees under the match (empty = delete) – also for byes.
// Too long → field error; cancelled tournament → 409.
func (h *Handler) saveMatchNote(w http.ResponseWriter, r *http.Request) {
	event, tournament, matchID, found := h.loadMatchPath(w, r)
	if !found {
		return
	}
	values := matchFormValues{Note: r.PostFormValue("note")}
	if err := h.service.SaveMatchNote(r.Context(), tournament.ID, matchID, values.Note, auth.CurrentUserFrom(r.Context()).ID); err != nil {
		h.respondWithMatchError(w, r, event, tournament, matchID, "note", values, err)
		return
	}
	message := messages.Text("tournaments.note_saved")
	if strings.TrimSpace(values.Note) == "" {
		message = messages.Text("tournaments.note_deleted")
	}
	h.respondWithMatchTools(w, r, event, tournament, matchID, message)
}
