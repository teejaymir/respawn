// HTTP: registering and withdrawing (team size 1) as well as founding teams, joining,
// leaving and managing them as captain (routes in public.go, rules in the store,
// store_registration.go and store_leaving.go).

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

// ---------- Registration (team size 1) ----------

// registerSelf (POST /events/{id}/tournaments/{tid}/registration, login required)
// registers the user for a tournament with team size 1 and books the tokens.
// 409 if registration is closed, wrong team size, missing permission,
// duplicate registration, too few tokens or the tournament is full. Response like
// respondWithParticipation.
func (h *Handler) registerSelf(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	if err := h.service.Register(r.Context(), tournament.ID, auth.CurrentUserFrom(r.Context()).ID); err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	h.respondWithParticipation(w, r, event, tournament, messages.TextWith("tournaments.participation_registered", tournament.Name))
}

// cancelRegistration (DELETE /events/{id}/tournaments/{tid}/registration,
// login required) withdraws the user for team size 1 before the start and
// refunds the tokens. 409 after the start (or from the start time on) and for
// teams (use "Verlassen" there instead), 404 if the user is not registered. Response like
// respondWithParticipation.
func (h *Handler) cancelRegistration(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	if tournament.Version.TeamSize != 1 {
		h.render.Fail(w, r, translateError(ErrWrongTeamSize))
		return
	}
	if err := h.service.Leave(r.Context(), tournament.ID, auth.CurrentUserFrom(r.Context()).ID); err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	h.respondWithParticipation(w, r, event, tournament, messages.Text("tournaments.participation_left"))
}

// ---------- Teams ----------

// foundTeam (POST /events/{id}/tournaments/{tid}/teams, field name, login
// required) founds a team with the user as captain and books their tokens.
// Invalid or taken name: form with error (HTMX 200 with the
// section, otherwise page with 422); other rule violations 409. Response like
// respondWithParticipation.
func (h *Handler) foundTeam(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	teamName := strings.TrimSpace(r.PostFormValue("name"))
	_, _, err := h.service.FoundTeam(r.Context(), tournament.ID, auth.CurrentUserFrom(r.Context()).ID, teamName)
	if fieldErrors := teamNameFieldErrors(err); fieldErrors != nil {
		// Form "Team gründen" with the error (HTMX 200, otherwise page with 422)
		h.renderParticipationErrors(w, r, event, tournament, func(data *participationData) {
			data.TeamName, data.Errors = teamName, fieldErrors
		})
		return
	}
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	h.respondWithParticipation(w, r, event, tournament, messages.TextWith("tournaments.team_founded", teamName))
}

// joinTeam (POST /events/{id}/tournaments/{tid}/teams/{teamID}/members, field
// team_password, login required) adds the user with the team password to an
// open team and books their tokens – even if the maximum number of
// teams is reached. Missing or wrong password: field error at the
// password field of this team (HTMX 200 with the section, otherwise page with 422).
// 404 for unknown team, 409
// for full team, closed registration, missing permission, duplicate
// registration or too few tokens. Response like respondWithParticipation.
func (h *Handler) joinTeam(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	teamID, found := web.PathID(r, "teamID")
	if !found {
		h.render.Fail(w, r, errTeamNotFound)
		return
	}
	err := h.service.JoinTeam(r.Context(), tournament.ID, teamID, auth.CurrentUserFrom(r.Context()).ID, r.PostFormValue("team_password"))
	if errors.Is(err, ErrWrongTeamPassword) {
		// Error at the password field of this team; the input is deliberately
		// not written back into the field
		h.renderParticipationErrors(w, r, event, tournament, func(data *participationData) {
			data.JoinTeamID, data.Errors = teamID, map[string]string{"team_password": messages.Text("tournaments.wrong_team_password")}
		})
		return
	}
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	h.respondWithParticipation(w, r, event, tournament, messages.Text("tournaments.team_joined"))
}

// regenerateTeamPassword (POST /events/{id}/tournaments/{tid}/teams/{teamID}/password,
// login required) creates a new team password for the captain; the old one no longer
// applies, joined members stay. Team size 1 or unknown team 404; no captain or closed
// registration 409. Response like respondWithParticipation.
func (h *Handler) regenerateTeamPassword(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	teamID, found := web.PathID(r, "teamID")
	if !found || tournament.Version.TeamSize == 1 {
		h.render.Fail(w, r, errTeamNotFound)
		return
	}
	_, err := h.service.RegenerateTeamPassword(r.Context(), tournament.ID, teamID, auth.CurrentUserFrom(r.Context()).ID)
	if errors.Is(err, ErrWrongTeamSize) {
		err = errTeamNotFound
	}
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	h.respondWithParticipation(w, r, event, tournament, messages.Text("tournaments.team_password_renewed"))
}

// handOverCaptain (POST /events/{id}/tournaments/{tid}/teams/{teamID}/captain, field
// user_id, login required) lets the captain make another member of the team the
// captain – the team password then belongs to the new captain. Only before the start
// (409), not captain 409, team size 1 409, unknown team 404, the person is not in this
// team 404. Handing over to oneself does nothing (no log, no message). Response like
// respondWithParticipation; the service tells the new captain.
func (h *Handler) handOverCaptain(w http.ResponseWriter, r *http.Request) {
	// 1. Read the path and the form
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	teamID, found := web.PathID(r, "teamID")
	if !found {
		h.render.Fail(w, r, errTeamNotFound)
		return
	}
	newCaptainUserID, err := strconv.ParseInt(r.PostFormValue("user_id"), 10, 64)
	if err != nil || newCaptainUserID <= 0 {
		h.render.Fail(w, r, errEntryNotFound)
		return
	}

	// 2. Hand over (the store checks captain, team and membership)
	err = h.service.HandOverCaptain(r.Context(), tournament.ID, teamID, auth.CurrentUserFrom(r.Context()).ID, newCaptainUserID)
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	h.respondWithParticipation(w, r, event, tournament, messages.Text("tournaments.captain_handed_over"))
}

// removeTeamMember (DELETE /events/{id}/tournaments/{tid}/teams/{teamID}/members/{userID},
// login required) – with the own userID: leave the team (as captain this
// dissolves the team and everyone is refunded); with another: as captain remove a
// member (refunded). Only before the start (otherwise 409); not in
// this team 404; no captain 409. "Team verlassen" sends expected_role=member in the address: whoever
// is captain by now gets 409 instead of dissolving the team. Response like respondWithParticipation.
func (h *Handler) removeTeamMember(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	teamID, found := web.PathID(r, "teamID")
	if !found {
		h.render.Fail(w, r, errTeamNotFound)
		return
	}
	userID, found := web.PathID(r, "userID")
	if !found {
		h.render.Fail(w, r, errEntryNotFound)
		return
	}
	currentUserID := auth.CurrentUserFrom(r.Context()).ID

	// Remove a member: the store checks captain and team
	if userID != currentUserID {
		if err := h.service.RemoveMember(r.Context(), tournament.ID, teamID, currentUserID, userID); err != nil {
			h.render.Fail(w, r, translateError(err))
			return
		}
		h.respondWithParticipation(w, r, event, tournament, messages.Text("tournaments.member_removed_refunded"))
		return
	}

	// Leaving oneself; an old page must not dissolve the team of someone who became captain meanwhile
	isMemberExpected := r.URL.Query().Get("expected_role") == "member"
	isDissolved, err := h.service.LeaveTeam(r.Context(), tournament.ID, teamID, currentUserID, isMemberExpected)
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	message := messages.Text("tournaments.team_left")
	if isDissolved {
		message = messages.Text("tournaments.team_left_dissolved")
	}
	h.respondWithParticipation(w, r, event, tournament, message)
}
