// HTTP: manage teams of a tournament (/management/events/{id}/tournaments/{tid}/teams/{teamID}/…):
// the team page with its tools – add a member (route in admin_entries.go), rename, change
// captain, swap a member, disqualify or lift the disqualification. All routes
// require management.access + tournaments.manage.
//
// Structure as on the match page (admin_matches.go): the forms return the section
// #tournament-team-admin (fragment admin_tournament_team_tools) anew with HTMX;
// without HTMX they redirect to the team page. Field errors appear on the
// form that failed (HTMX 200, otherwise whole page with 422).

package tournaments

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/internal/tournaments/competition"
	"respawn/web"
)

// registerTeamAdmin registers the routes of the team page (requireManage from Register).
// "DELETE …/teams/{teamID}" (remove team) is in registerTournamentAdmin;
// the patterns here are longer and do not collide with it.
func (h *Handler) registerTeamAdmin(mux web.Router, requireManage func(http.HandlerFunc) http.HandlerFunc) {
	const teamPath = "/management/events/{id}/tournaments/{tid}/teams/{teamID}"
	mux.HandleFunc("GET "+teamPath, requireManage(h.showTeam))
	mux.HandleFunc("POST "+teamPath+"/name", requireManage(h.renameTeam))
	mux.HandleFunc("POST "+teamPath+"/captain", requireManage(h.changeCaptain))
	mux.HandleFunc("POST "+teamPath+"/members/{userID}/replacement", requireManage(h.replaceMember))
	mux.HandleFunc("POST "+teamPath+"/disqualification", requireManage(h.disqualifyTeam))
	mux.HandleFunc("DELETE "+teamPath+"/disqualification", requireManage(h.liftDisqualification))
}

// ---------- Data for the templates ----------

// teamPageData feeds the page management_tournament_team.
type teamPageData struct {
	BackURL    string // tournament page in the admin
	Tournament Tournament
	TeamLabel  string
	Tools      teamToolsData
}

// teamToolsData feeds the section of the team page that the forms reload
// (fragment admin_tournament_team_tools): header with key facts, the tools and the
// log of the team.
type teamToolsData struct {
	Tournament Tournament
	Team       Team
	TeamURL    string // address of the team page; the forms post to TeamURL + "/…"

	Candidates     []EntryCandidate // possible replacements for "Tauschen gegen …" and new members
	CanChange      bool             // not cancelled: show the tools
	CanAddMember   bool             // team size > 1 and not complete: show "Mitglied hinzufügen"
	CanDisqualify  bool             // running or over and not yet disqualified
	IsSinglePlayer bool             // team size 1: no name, no captain, no password

	Values      teamFormValues
	Errors      map[string]string
	ErrorForm   string // name, captain, replacement, disqualification (empty = none)
	ErrorUserID int64  // for replacement: the member on whose form the error is
	Log         logData

	// Highscore only: all submissions of this team, newest first
	IsHighscore      bool
	HighscoreEntries []HighscoreEntryView
	// > 0: the team has more submissions, only this many (the newest) are shown
	HighscoreEntriesShownLimit int
}

// teamFormValues are the form values of the team page as entered.
type teamFormValues struct {
	Name, CaptainUserID, ReplacementUserID, Reason string
	AreTokensRefunded                              bool
}

// ReasonField returns the field "Begründung" of the disqualification (fragment
// admin_tournament_match_reason, newReasonField).
func (data teamToolsData) ReasonField() reasonFieldData {
	return newReasonField("disqualification", data.ErrorForm, data.Values.Reason, data.Errors)
}

// HighscoreEntryList returns the submissions of the team for the fragment
// tournament_highscore_entry_list (with the check of the orga).
func (data teamToolsData) HighscoreEntryList() highscoreEntryList {
	return highscoreEntryList{Entries: data.HighscoreEntries, IsReviewShown: true}
}

// ReplacementError returns the error on the swap form of the member userID (empty = none).
func (data teamToolsData) ReplacementError(userID int64) string {
	if data.ErrorForm == "replacement" && data.ErrorUserID == userID {
		return data.Errors["replacement_user_id"]
	}
	return ""
}

// ---------- Loading ----------

// managementTeamURL is the address of the team page in the admin.
func managementTeamURL(eventID, tournamentID, teamID int64) string {
	return fmt.Sprintf("%s/teams/%d", managementTournamentURL(eventID, tournamentID), teamID)
}

// loadTeamPath loads event, tournament and team from the path; a team
// of another tournament is not found. On errors the response is already written.
func (h *Handler) loadTeamPath(w http.ResponseWriter, r *http.Request) (EventInfo, Tournament, Team, bool) {
	event, tournament, teamID, found := h.loadTournamentWithPathID(w, r, "teamID", errTeamNotFound)
	if !found {
		return EventInfo{}, Tournament{}, Team{}, false
	}
	team, err := h.findTeam(r, tournament.ID, teamID)
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return EventInfo{}, Tournament{}, Team{}, false
	}
	return event, tournament, team, true
}

// findTeam looks up the team with its members in the teams of the tournament; ErrTeamNotFound.
func (h *Handler) findTeam(r *http.Request, tournamentID, teamID int64) (Team, error) {
	teams, err := h.service.ListTeams(r.Context(), tournamentID)
	if err != nil {
		return Team{}, err
	}
	for _, team := range teams {
		if team.ID == teamID {
			return team, nil
		}
	}
	return Team{}, ErrTeamNotFound
}

// loadTeamTools loads everything for the section of the team page afresh – tournament,
// team, persons the orga can enter (replacements, new members), for highscore the submissions and log of the team – and pre-fills the forms.
func (h *Handler) loadTeamTools(r *http.Request, event EventInfo, tournamentID, teamID int64) (teamToolsData, error) {
	// 1. Tournament and team
	tournament, err := h.service.GetTournament(r.Context(), tournamentID)
	if err != nil {
		return teamToolsData{}, err
	}
	team, err := h.findTeam(r, tournament.ID, teamID)
	if err != nil {
		return teamToolsData{}, err
	}
	data := teamToolsData{Tournament: tournament, Team: team, TeamURL: managementTeamURL(event.ID, tournament.ID, teamID),
		IsSinglePlayer: tournament.Version.TeamSize == 1}

	// 2. What is possible – cancelled tournaments only show a notice
	data.CanChange = !tournament.IsCancelled()
	data.CanAddMember = data.CanChange && !data.IsSinglePlayer && len(team.Members) < tournament.Version.TeamSize
	data.CanDisqualify = data.CanChange && tournament.HasStarted() && !team.IsDisqualified
	if data.CanChange {
		if data.Candidates, err = h.service.ListEntryCandidates(r.Context(), tournament.ID); err != nil {
			return teamToolsData{}, err
		}
	}
	data.Values.Name = team.Name
	data.Values.CaptainUserID = strconv.FormatInt(team.CaptainUserID, 10)

	// 3. For highscore: the submissions of the team
	if tournament.Version.Format == competition.FormatHighscore {
		data.IsHighscore = true
		entries, hasMoreEntries, err := h.service.ListHighscoreEntriesOfTeam(r.Context(), tournament.ID, teamID)
		if err != nil {
			return teamToolsData{}, err
		}
		data.HighscoreEntries = newHighscoreEntryViews(entries, []Team{team}, tournament.Version.ScoreKind, h.location)
		data.HighscoreEntriesShownLimit = shownLimitOf(hasMoreEntries)
	}

	// 4. Log of this team
	logEntries, hasMoreLogEntries, err := h.service.ListLogEntriesOfTeam(r.Context(), tournament.ID, teamID)
	if err != nil {
		return teamToolsData{}, err
	}
	data.Log = newLogData(logEntries, hasMoreLogEntries, h.location)
	return data, nil
}

// renderTeamTools shows the section of the team page: with HTMX only the fragment
// (always 200, since HTMX does not swap 4xx), otherwise the whole page with status.
// prepare may change the data beforehand (errors); nil = nothing.
func (h *Handler) renderTeamTools(w http.ResponseWriter, r *http.Request, status int, event EventInfo, tournament Tournament,
	teamID int64, prepare func(*teamToolsData)) {
	data, err := h.loadTeamTools(r, event, tournament.ID, teamID)
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	if prepare != nil {
		prepare(&data)
	}
	if web.IsPartial(r) {
		h.render.Partial(w, http.StatusOK, "admin_tournament_team_tools", data)
		return
	}
	page := teamPageData{BackURL: managementTournamentURL(event.ID, tournament.ID), Tournament: data.Tournament,
		TeamLabel: data.Team.Label(), Tools: data}
	h.renderEventManagementPage(w, r, status, "management_tournament_team", messages.TextWith("tournaments.page_title_with_tournament", map[string]any{"Name": data.Team.Label(), "Tournament": tournament.Name}), page)
}

// ---------- Page ----------

// showTeam (GET /management/events/{id}/tournaments/{tid}/teams/{teamID}) shows the
// team page: name, status, members with tokens, team password, the organizers'
// tools and the log of the team. Team of another tournament → 404.
func (h *Handler) showTeam(w http.ResponseWriter, r *http.Request) {
	event, tournament, team, found := h.loadTeamPath(w, r)
	if !found {
		return
	}
	h.renderTeamTools(w, r, http.StatusOK, event, tournament, team.ID, nil)
}

// ---------- Responses of the tools ----------

// respondWithTeamTools responds after a successful action: with HTMX the
// reloaded section + toast, without HTMX flash and redirect to the team page.
func (h *Handler) respondWithTeamTools(w http.ResponseWriter, r *http.Request, event EventInfo, tournament Tournament,
	teamID int64, message string) {
	respondWithSection(h, w, r, managementTeamURL(event.ID, tournament.ID, teamID), message, "admin_tournament_team_tools",
		func() (teamToolsData, error) {
			return h.loadTeamTools(r, event, tournament.ID, teamID)
		})
}

// respondWithTeamFieldErrors shows the form form with the errors per field and
// the input (HTMX 200, otherwise whole page with 422). userID names the member
// for "replacement", otherwise 0.
func (h *Handler) respondWithTeamFieldErrors(w http.ResponseWriter, r *http.Request, event EventInfo, tournament Tournament,
	teamID int64, form string, userID int64, values teamFormValues, fieldErrors map[string]string) {
	h.renderTeamTools(w, r, http.StatusUnprocessableEntity, event, tournament, teamID, func(data *teamToolsData) {
		data.ErrorForm, data.ErrorUserID, data.Errors = form, userID, fieldErrors
		switch form {
		case "name":
			data.Values.Name = values.Name
		case "captain":
			data.Values.CaptainUserID = values.CaptainUserID
		case "replacement":
			data.Values.ReplacementUserID = values.ReplacementUserID
		case "disqualification":
			data.Values.Reason, data.Values.AreTokensRefunded = values.Reason, values.AreTokensRefunded
		}
	})
}

// parsePositiveID reads an ID from a form field; 0 if empty or invalid.
func parsePositiveID(value string) int64 {
	id, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

// ---------- Tools ----------

// renameTeam (POST …/teams/{teamID}/name, field name) renames the team.
// Invalid or already taken name → field error; team size 1 or
// cancelled → 409.
func (h *Handler) renameTeam(w http.ResponseWriter, r *http.Request) {
	event, tournament, team, found := h.loadTeamPath(w, r)
	if !found {
		return
	}
	values := teamFormValues{Name: r.PostFormValue("name")}
	err := h.service.RenameTeam(r.Context(), tournament.ID, team.ID, values.Name, auth.CurrentUserFrom(r.Context()).ID)
	fieldErrors := teamNameFieldErrors(err)
	switch {
	case fieldErrors != nil:
		h.respondWithTeamFieldErrors(w, r, event, tournament, team.ID, "name", 0, values, fieldErrors)
	case err != nil:
		h.render.Fail(w, r, translateError(err))
	default:
		h.respondWithTeamTools(w, r, event, tournament, team.ID, messages.Text("tournaments.team_name_saved"))
	}
}

// changeCaptain (POST …/teams/{teamID}/captain, field captain_user_id) makes a
// member the captain. No member chosen → field error; team size 1 or
// cancelled → 409.
func (h *Handler) changeCaptain(w http.ResponseWriter, r *http.Request) {
	event, tournament, team, found := h.loadTeamPath(w, r)
	if !found {
		return
	}
	values := teamFormValues{CaptainUserID: r.PostFormValue("captain_user_id")}
	err := h.service.ChangeCaptain(r.Context(), tournament.ID, team.ID, parsePositiveID(values.CaptainUserID), auth.CurrentUserFrom(r.Context()).ID)
	switch {
	case errors.Is(err, ErrNotEntered):
		h.respondWithTeamFieldErrors(w, r, event, tournament, team.ID, "captain", 0, values,
			map[string]string{"captain_user_id": messages.Text("tournaments.captain_required")})
	case err != nil:
		h.render.Fail(w, r, translateError(err))
	default:
		h.respondWithTeamTools(w, r, event, tournament, team.ID, messages.Text("tournaments.captain_saved"))
	}
}

// replaceMember (POST …/teams/{teamID}/members/{userID}/replacement, field
// replacement_user_id) swaps the member for the chosen person (old
// tokens refunded, new ones booked). Replacement missing, not eligible, already in a
// tournament or without enough tokens → field error on the member's form;
// member not in the team → 404; cancelled → 409.
func (h *Handler) replaceMember(w http.ResponseWriter, r *http.Request) {
	event, tournament, team, found := h.loadTeamPath(w, r)
	if !found {
		return
	}
	userID, found := web.PathID(r, "userID")
	if !found {
		h.render.Fail(w, r, errEntryNotFound)
		return
	}
	values := teamFormValues{ReplacementUserID: r.PostFormValue("replacement_user_id")}
	replacementUserID := parsePositiveID(values.ReplacementUserID)
	fieldError := func(message string) {
		h.respondWithTeamFieldErrors(w, r, event, tournament, team.ID, "replacement", userID, values,
			map[string]string{"replacement_user_id": message})
	}
	if replacementUserID == 0 {
		fieldError(messages.Text("tournaments.replacement_required"))
		return
	}
	err := h.service.ReplaceMember(r.Context(), tournament.ID, team.ID, userID, replacementUserID, auth.CurrentUserFrom(r.Context()).ID)
	switch candidateMessage := candidateErrorMessage(err); {
	case candidateMessage != "":
		fieldError(candidateMessage)
	case err != nil:
		h.render.Fail(w, r, translateError(err))
	default:
		h.respondWithTeamTools(w, r, event, tournament, team.ID, messages.Text("tournaments.member_replaced"))
	}
}

// disqualifyTeam (POST …/teams/{teamID}/disqualification, fields
// are_tokens_refunded, reason) disqualifies the team; its current match
// is awarded as a walkover to the opponent. Reason too long → field error;
// registration phase, already disqualified or cancelled → 409.
func (h *Handler) disqualifyTeam(w http.ResponseWriter, r *http.Request) {
	event, tournament, team, found := h.loadTeamPath(w, r)
	if !found {
		return
	}
	values := teamFormValues{Reason: r.PostFormValue("reason"), AreTokensRefunded: r.PostFormValue("are_tokens_refunded") == "true"}
	isFinished, err := h.service.DisqualifyTeam(r.Context(), tournament.ID, team.ID, values.AreTokensRefunded, values.Reason, auth.CurrentUserFrom(r.Context()).ID)
	fieldErrors := textFieldErrors(err)
	switch {
	case fieldErrors != nil:
		h.respondWithTeamFieldErrors(w, r, event, tournament, team.ID, "disqualification", 0, values, fieldErrors)
	case err != nil:
		h.render.Fail(w, r, translateError(err))
	default:
		h.respondWithTeamTools(w, r, event, tournament, team.ID, messages.TextWith("tournaments.team_disqualified", map[string]any{
			"AreTokensRefunded": values.AreTokensRefunded, "IsTournamentFinished": isFinished}))
	}
}

// liftDisqualification (DELETE …/teams/{teamID}/disqualification) lifts the
// disqualification; matches awarded as walkovers remain. Not
// disqualified or cancelled → 409.
func (h *Handler) liftDisqualification(w http.ResponseWriter, r *http.Request) {
	event, tournament, team, found := h.loadTeamPath(w, r)
	if !found {
		return
	}
	if err := h.service.LiftDisqualification(r.Context(), tournament.ID, team.ID, auth.CurrentUserFrom(r.Context()).ID); err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	h.respondWithTeamTools(w, r, event, tournament, team.ID, messages.Text("tournaments.disqualification_lifted"))
}
