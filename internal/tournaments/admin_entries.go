// HTTP: entries by the orga – for someone at the orga desk without a device, with a forgotten
// password or as a team that forms on site. On the tournament page the orga enters a participant
// (team size 1) or creates a team with a captain (team size > 1), on the team page it adds a
// member without the team password. The persons come from a search by nickname with the same
// rules as "Tauschen gegen …" (Store.SearchEntryCandidates). All routes require
// management.access + tournaments.manage (requireManage from Register).

package tournaments

import (
	"errors"
	"net/http"
	"strings"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// registerEntryAdmin registers the routes of the entries by the orga. The patterns do not
// collide with "DELETE …/teams/{teamID}", "DELETE …/entries/{userID}" (registerTournamentAdmin)
// and "POST …/members/{userID}/replacement" (registerTeamAdmin).
func (h *Handler) registerEntryAdmin(mux web.Router, requireManage func(http.HandlerFunc) http.HandlerFunc) {
	const tournamentPath = "/management/events/{id}/tournaments/{tid}"
	mux.HandleFunc("GET "+tournamentPath+"/candidates", requireManage(h.showTournamentCandidates))
	mux.HandleFunc("POST "+tournamentPath+"/entries", requireManage(h.enterParticipant))
	mux.HandleFunc("POST "+tournamentPath+"/teams", requireManage(h.createTeam))
	mux.HandleFunc("GET "+tournamentPath+"/teams/{teamID}/candidates", requireManage(h.showTeamCandidates))
	mux.HandleFunc("POST "+tournamentPath+"/teams/{teamID}/members", requireManage(h.addMember))
}

// ---------- Search ----------

// Purposes of the search for persons (candidatesData.Purpose): the template chooses the button,
// the form field and the section the response replaces.
const (
	candidatePurposeParticipant = "participant" // tournament page, team size 1: "Teilnehmer eintragen"
	candidatePurposeCaptain     = "captain"     // tournament page, team size > 1: captain of a new team
	candidatePurposeMember      = "member"      // team page: "Mitglied hinzufügen"
)

// maxCandidatesShown: this many hits are shown by the search for persons to enter.
const maxCandidatesShown = 10

// candidatesData feeds the hit list of the search for persons to enter (fragment
// admin_tournament_candidates).
type candidatesData struct {
	Query      string
	Candidates []EntryCandidate
	HasMore    bool   // more hits than shown: the orga should search more precisely
	Purpose    string // candidatePurpose…
	ActionURL  string // where the button of a hit posts
}

// searchCandidates searches the persons whose nickname contains query (at most
// maxCandidatesShown) for the hit list; empty query = no hits.
func (h *Handler) searchCandidates(r *http.Request, tournamentID int64, purpose, actionURL, query string) (candidatesData, error) {
	data := candidatesData{Query: strings.TrimSpace(query), Purpose: purpose, ActionURL: actionURL}
	var err error
	data.Candidates, data.HasMore, err = h.service.SearchEntryCandidates(r.Context(), tournamentID, data.Query, maxCandidatesShown)
	return data, err
}

// tournamentEntrySearch returns the purpose and the target of the search on the tournament page:
// with team size 1 a hit is entered as participant (…/entries), otherwise it becomes the captain
// of a new team (…/teams).
func tournamentEntrySearch(tournament Tournament) (purpose, actionURL string) {
	tournamentURL := managementTournamentURL(tournament.EventID, tournament.ID)
	if tournament.Version.TeamSize == 1 {
		return candidatePurposeParticipant, tournamentURL + "/entries"
	}
	return candidatePurposeCaptain, tournamentURL + "/teams"
}

// showTournamentCandidates (GET /management/events/{id}/tournaments/{tid}/candidates?q=…)
// searches the persons the orga can enter, for "Teilnehmer eintragen" (team size 1) or the
// captain of "Team anlegen". The response is the fragment admin_tournament_candidates (HTMX only).
func (h *Handler) showTournamentCandidates(w http.ResponseWriter, r *http.Request) {
	_, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	purpose, actionURL := tournamentEntrySearch(tournament)
	data, err := h.searchCandidates(r, tournament.ID, purpose, actionURL, r.FormValue("q"))
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	h.render.Partial(w, http.StatusOK, "admin_tournament_candidates", data)
}

// showTeamCandidates (GET …/teams/{teamID}/candidates?q=…) searches the persons the orga can add
// to the team ("Mitglied hinzufügen"). Team of another tournament → 404. The response is the
// fragment admin_tournament_candidates (HTMX only).
func (h *Handler) showTeamCandidates(w http.ResponseWriter, r *http.Request) {
	event, tournament, team, found := h.loadTeamPath(w, r)
	if !found {
		return
	}
	data, err := h.searchCandidates(r, tournament.ID, candidatePurposeMember,
		managementTeamURL(event.ID, tournament.ID, team.ID)+"/members", r.FormValue("q"))
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	h.render.Partial(w, http.StatusOK, "admin_tournament_candidates", data)
}

// ---------- Errors about the chosen person ----------

// candidateErrorMessage returns the message for errors about the person the orga chose (enter,
// create a team, add or swap a member); "" for other errors. The messages in storeErrorMessages
// address the person themselves ("Du bist … schon angemeldet") – right on the tournament page,
// wrong for the orga.
func candidateErrorMessage(err error) string {
	switch {
	case errors.Is(err, ErrNotEligible):
		return messages.Text("tournaments.candidate_not_eligible")
	case errors.Is(err, ErrAlreadyEntered):
		return messages.Text("tournaments.candidate_already_entered")
	case errors.Is(err, ErrNotEnoughTokens):
		return messages.Text("tournaments.candidate_not_enough_tokens")
	}
	return ""
}

// translateCandidateError is translateError for the actions on a chosen person: errors about the
// person as 409 with candidateErrorMessage, everything else as translateError.
func translateCandidateError(err error) error {
	if message := candidateErrorMessage(err); message != "" {
		return conflictError(message)
	}
	return translateError(err)
}

// ---------- Tournament page: enter a participant, create a team ----------

// teamAddData feeds the block "Team anlegen" in the section "Teams" (fragment
// admin_tournament_team_add): name of the new team and the search for its captain. After an error
// on the name the block comes back with the input and the hits of the search.
type teamAddData struct {
	Tournament Tournament
	Name       string // name of the new team as entered
	NameError  string
	Search     candidatesData // hits of the captain search; empty until the orga searches
}

// newTeamAddData returns the empty block "Team anlegen" of the tournament.
func newTeamAddData(tournament Tournament) teamAddData {
	purpose, actionURL := tournamentEntrySearch(tournament)
	return teamAddData{Tournament: tournament, Search: candidatesData{Purpose: purpose, ActionURL: actionURL}}
}

// enterParticipant (POST /management/events/{id}/tournaments/{tid}/entries, field user_id)
// enters the chosen person in a tournament with team size 1 and books their tokens – in the
// registration phase, also after the start time. Person not eligible, already in the tournament
// or without enough tokens, tournament full, team size > 1 or started → 409. Response like
// respondWithTeams.
func (h *Handler) enterParticipant(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	userID := parsePositiveID(r.PostFormValue("user_id"))
	if err := h.service.EnterParticipant(r.Context(), tournament.ID, userID, auth.CurrentUserFrom(r.Context()).ID); err != nil {
		h.render.Fail(w, r, translateCandidateError(err))
		return
	}
	h.respondWithTeams(w, r, event, tournament, messages.Text("tournaments.participant_entered"))
}

// createTeam (POST /management/events/{id}/tournaments/{tid}/teams, fields name and
// captain_user_id) creates a team (team size > 1) with the chosen captain, books the captain's
// tokens and opens the new team page, where the orga adds the further members (flash; with HTMX
// via HX-Redirect). Invalid or taken name → error in the block "Team anlegen"
// (respondWithTeamAddError); captain not eligible, already in the tournament or without enough
// tokens, tournament full, team size 1 or started → 409.
func (h *Handler) createTeam(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	name := r.PostFormValue("name")
	captainUserID := parsePositiveID(r.PostFormValue("captain_user_id"))
	teamID, err := h.service.CreateTeam(r.Context(), tournament.ID, captainUserID, name, auth.CurrentUserFrom(r.Context()).ID)
	if fieldErrors := teamNameFieldErrors(err); fieldErrors != nil {
		h.respondWithTeamAddError(w, r, event, tournament, name, fieldErrors["name"])
		return
	}
	if err != nil {
		h.render.Fail(w, r, translateCandidateError(err))
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.TextWith("tournaments.team_created", strings.TrimSpace(name)))
	web.Redirect(w, r, managementTeamURL(event.ID, tournament.ID, teamID))
}

// respondWithTeamAddError shows the block "Team anlegen" again with the error on the team name,
// the input and the hits of the captain search (q, which the button sends along with the name):
// with HTMX only the fragment admin_tournament_team_add (200, since HTMX does not swap 4xx),
// otherwise the whole page with 422.
func (h *Handler) respondWithTeamAddError(w http.ResponseWriter, r *http.Request, event EventInfo, tournament Tournament,
	name, nameError string) {
	teamAdd := newTeamAddData(tournament)
	teamAdd.Name, teamAdd.NameError = name, nameError
	var err error
	if teamAdd.Search, err = h.searchCandidates(r, tournament.ID, teamAdd.Search.Purpose, teamAdd.Search.ActionURL, r.PostFormValue("q")); err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	if web.IsHTMX(r) {
		h.render.Partial(w, http.StatusOK, "admin_tournament_team_add", teamAdd)
		return
	}
	h.renderTournamentPage(w, r, http.StatusUnprocessableEntity, event, tournament, func(data *tournamentPageData) {
		data.Teams.TeamAdd = teamAdd
	})
}

// ---------- Team page: add a member ----------

// addMember (POST …/teams/{teamID}/members, field user_id) adds the chosen person to the team
// without the team password and books their tokens – in every phase except "abgebrochen".
// Person not eligible, already in the tournament or without enough tokens, team full, team size 1
// or cancelled → 409; team of another tournament → 404. Response like respondWithTeamTools.
func (h *Handler) addMember(w http.ResponseWriter, r *http.Request) {
	event, tournament, team, found := h.loadTeamPath(w, r)
	if !found {
		return
	}
	userID := parsePositiveID(r.PostFormValue("user_id"))
	if err := h.service.AddMember(r.Context(), tournament.ID, team.ID, userID, auth.CurrentUserFrom(r.Context()).ID); err != nil {
		h.render.Fail(w, r, translateCandidateError(err))
		return
	}
	h.respondWithTeamTools(w, r, event, tournament, team.ID, messages.Text("tournaments.member_added"))
}
