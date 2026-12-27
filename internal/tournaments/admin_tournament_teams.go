// HTTP: the section "Teams" on the page of a tournament in the management area: remove teams and persons
// (registration phase), draw and start (routes in admin.go). The entries by the orga are in admin_entries.go.

package tournaments

import (
	"net/http"
	"time"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/internal/tournaments/competition"
	"respawn/web"
)

// ---------- Data of the section ----------

// teamsData feeds the section "Teams" (fragment admin_tournament_teams)
// including the entries by the orga and "Turnier starten". It is delivered anew
// after removing or entering a team or a person, so that the count and the start
// hint are correct.
type teamsData struct {
	Tournament        Tournament
	Teams             []Team
	IncompleteTeams   []Team
	CompleteTeamCount int
	StartConfirmText  string // text for hx-confirm when starting (registration phase; for the draw: DrawConfirmText)
	DrawConfirmText   string // text for hx-confirm when drawing
	// StartDrawnConfirmText is the text for hx-confirm when a drawn tournament is started
	StartDrawnConfirmText string
	// IsFull: as many teams as "Max. Teams" – the orga cannot enter more until it raises the
	// limit under "Bearbeiten" (joining open teams still works)
	IsFull  bool
	TeamAdd teamAddData // block "Team anlegen" (team size > 1)
	// Seeding is the block "Setzliste" with the preview of the start; nil after the start and
	// in highscore mode
	Seeding *seedingData
	// IsOutOfBand: the section comes next to another response (the card "Zeitplan") and
	// replaces its place in the page via hx-swap-oob
	IsOutOfBand bool
}

// IsSinglePlayer reports whether the tournament runs without teams (team size 1).
func (data teamsData) IsSinglePlayer() bool { return data.Tournament.Version.TeamSize == 1 }

// loadTeams reloads tournament (after removing, TeamCount in the passed
// tournament is no longer correct) and teams for the section "Teams".
func (h *Handler) loadTeams(r *http.Request, tournament Tournament) (teamsData, error) {
	freshTournament, err := h.service.GetTournament(r.Context(), tournament.ID)
	if err != nil {
		return teamsData{}, err
	}
	teams, err := h.service.ListTeams(r.Context(), tournament.ID)
	if err != nil {
		return teamsData{}, err
	}
	breaks, err := h.service.ListBreaks(r.Context(), tournament.ID)
	if err != nil {
		return teamsData{}, err
	}
	return newTeamsData(freshTournament, teams, breaks, h.location), nil
}

// newTeamsData sorts the teams for the section "Teams" and computes what the start button and
// the seeding list with its preview need (location: time zone of the round starts in the preview).
func newTeamsData(tournament Tournament, teams []Team, breaks []competition.Break, location *time.Location) teamsData {
	data := teamsData{Tournament: tournament, Teams: teams, IsFull: len(teams) >= tournament.MaxTeams,
		TeamAdd: newTeamAddData(tournament), Seeding: newSeedingData(tournament, teams, breaks, location)}
	for _, team := range teams {
		if team.IsComplete {
			data.CompleteTeamCount++
		} else {
			data.IncompleteTeams = append(data.IncompleteTeams, team)
		}
	}
	seededCount := 0
	if data.Seeding != nil {
		seededCount = data.Seeding.SeededCount
	}
	data.StartConfirmText = messages.TextWith("tournaments.start_confirm", map[string]any{
		"Name": tournament.Name, "Format": tournament.Version.Format, "IncompleteTeams": teamLabels(data.IncompleteTeams),
		"SeededCount": seededCount})
	data.DrawConfirmText = messages.TextWith("tournaments.draw_confirm", map[string]any{
		"Name": tournament.Name, "Format": tournament.Version.Format, "IncompleteTeams": teamLabels(data.IncompleteTeams),
		"SeededCount": seededCount})
	data.StartDrawnConfirmText = messages.TextWith("tournaments.start_drawn_confirm", tournament.Name)
	return data
}

// ---------- Removing ----------

// removeTeam (DELETE /management/events/{id}/tournaments/{tid}/teams/{teamID})
// removes a team in the registration phase (all members refunded; after the
// start 409, unknown team 404). Response like respondWithTeams.
func (h *Handler) removeTeam(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	teamID, found := web.PathID(r, "teamID")
	if !found {
		h.render.Fail(w, r, errTeamNotFound)
		return
	}
	if err := h.service.RemoveTeam(r.Context(), tournament.ID, teamID, auth.CurrentUserFrom(r.Context()).ID); err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	message := messages.Text("tournaments.team_removed_refunded")
	if tournament.Version.TeamSize == 1 {
		message = messages.Text("tournaments.participant_removed_refunded")
	}
	h.respondWithTeams(w, r, event, tournament, message)
}

// removeEntry (DELETE /management/events/{id}/tournaments/{tid}/entries/{userID})
// removes a person in the registration phase (refunded); if they are captain, the
// whole team is dissolved. After the start 409, not registered 404. Response
// like respondWithTeams.
func (h *Handler) removeEntry(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	userID, found := web.PathID(r, "userID")
	if !found {
		h.render.Fail(w, r, errEntryNotFound)
		return
	}
	if err := h.service.RemoveEntry(r.Context(), tournament.ID, userID, auth.CurrentUserFrom(r.Context()).ID); err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	h.respondWithTeams(w, r, event, tournament, messages.Text("tournaments.member_removed_refunded"))
}

// respondWithTeams responds after removing or entering: with HTMX the reloaded
// section "Teams" (fragment admin_tournament_teams), the card "Zeitplan" out of band and a toast, without HTMX
// flash and redirect to the tournament page.
func (h *Handler) respondWithTeams(w http.ResponseWriter, r *http.Request, event EventInfo, tournament Tournament, message string) {
	respondWithSection(h, w, r, managementTournamentURL(event.ID, tournament.ID), message, "admin_tournament_teams_response",
		func() (teamsResponse, error) {
			teams, err := h.loadTeams(r, tournament)
			if err != nil {
				return teamsResponse{}, err
			}
			// The number of teams changes the planned rounds in the card "Zeitplan"
			schedule, err := h.loadSchedule(r, event, teams.Tournament)
			return teamsResponse{Teams: teams, Schedule: schedule}, err
		})
}

// ---------- Draw and start ----------

// drawTournament (POST /management/events/{id}/tournaments/{tid}/draw, permission
// tournaments.manage via requireManage) draws the bracket: incomplete teams are dropped
// (refunded), the bracket is set at random (seeded teams first), the tournament is
// "ausgelost" but not started. 409 with too few complete teams, outside the registration
// phase and for highscore (no pairings). Then the page reloads (flash; with HTMX via
// HX-Redirect), because the bracket now replaces the seeding list.
func (h *Handler) drawTournament(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	if err := h.service.Draw(r.Context(), tournament.ID, auth.CurrentUserFrom(r.Context()).ID); err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.TextWith("tournaments.tournament_drawn", tournament.Name))
	web.Redirect(w, r, managementTournamentURL(event.ID, tournament.ID))
}

// startTournament (POST /management/events/{id}/tournaments/{tid}/start) starts
// the tournament: a drawn tournament goes live as drawn; from the registration phase the
// incomplete teams are dropped (refunded) and the bracket is set at random first (the
// only way for highscore). 409 with fewer than 2 complete teams or if it
// is already running. Then the page reloads (flash; with HTMX via HX-Redirect), because instead of the
// teams the bracket is now the focus.
func (h *Handler) startTournament(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	if err := h.service.Start(r.Context(), tournament.ID, auth.CurrentUserFrom(r.Context()).ID); err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.TextWith("tournaments.tournament_started", tournament.Name))
	web.Redirect(w, r, managementTournamentURL(event.ID, tournament.ID))
}
