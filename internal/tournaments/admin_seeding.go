// HTTP: seeding list of a tournament in the registration phase (block "Setzliste" in the
// section "Teams" of Verwaltung → Turnier) with a preview of the start. The orga seeds
// teams via a selection, sorts them via drag & drop (app.js, plain fetch) or ↑/↓ and
// removes them again; the start then places them by fixed rules (planStart,
// start_plan.go). The preview runs the same planStart without a draw: seeded teams on
// their places, all others shown as "gelost".
//
// Every change answers with the whole section "Teams" (fragment admin_tournament_teams):
// list, preview and the confirmation text of the start depend on the teams and on each
// other, so they are always rendered together. All routes require management.access +
// tournaments.manage (requireManage from Register); the store checks status, mode and
// that the team belongs to the tournament.

package tournaments

import (
	"errors"
	"net/http"
	"slices"
	"time"

	"respawn/internal/messages"
	"respawn/internal/tournaments/competition"
	"respawn/web"
)

// registerSeedingAdmin registers the routes of the seeding list. "…/seeding/order" and
// "…/seeding/{teamID}/move" do not collide: the first has no further segment.
func (h *Handler) registerSeedingAdmin(mux web.Router, requireManage func(http.HandlerFunc) http.HandlerFunc) {
	const seedingPath = "/management/events/{id}/tournaments/{tid}/seeding"
	mux.HandleFunc("POST "+seedingPath, requireManage(h.addSeededTeam))
	mux.HandleFunc("POST "+seedingPath+"/order", requireManage(h.saveSeedingOrder))
	mux.HandleFunc("POST "+seedingPath+"/{teamID}/move", requireManage(h.moveSeededTeam))
	mux.HandleFunc("DELETE "+seedingPath+"/{teamID}", requireManage(h.removeSeededTeam))
}

// ---------- Handlers ----------

// addSeededTeam (POST /management/events/{id}/tournaments/{tid}/seeding, field team_id)
// puts a team at the end of the seeding list. No team chosen: 422; unknown team or one of
// another tournament: 404; after the start or in highscore mode: 409. Response like
// respondWithTeams.
func (h *Handler) addSeededTeam(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	teamID := parsePositiveID(r.PostFormValue("team_id"))
	if teamID == 0 {
		h.render.Fail(w, r, inputError(messages.Text("tournaments.team_required")))
		return
	}
	if err := h.service.AddSeededTeam(r.Context(), tournament.ID, teamID); err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	h.respondWithTeams(w, r, event, tournament, messages.Text("tournaments.seeding_saved"))
}

// maxSeedingOrderCount caps the IDs a reorder request may name: a tournament has at most
// maxMaxTeams teams, so a longer list can only be forged.
const maxSeedingOrderCount = maxMaxTeams

// saveSeedingOrder (POST /management/events/{id}/tournaments/{tid}/seeding/order, field
// "order" repeated = team IDs in the new order) saves the order after drag & drop. The
// request is a plain fetch from app.js (no HTMX): it always gets the section "Teams" as
// HTML, which app.js inserts, and shows the toast itself. Errors (after the start 409)
// are answered with render.Fail – app.js then restores the previous order.
func (h *Handler) saveSeedingOrder(w http.ResponseWriter, r *http.Request) {
	_, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	_ = r.ParseForm()
	if err := h.service.ReorderSeeding(r.Context(), tournament.ID, web.UniqueIDs(r.PostForm["order"], maxSeedingOrderCount)); err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	data, err := h.loadTeams(r, tournament)
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	h.render.Partial(w, http.StatusOK, "admin_tournament_teams", data)
}

// moveSeededTeam (POST /management/events/{id}/tournaments/{tid}/seeding/{teamID}/move?direction=up|down)
// moves a seeded team one place – the alternative to drag & drop, usable via keyboard and
// without JavaScript. Any other direction than "up" moves down. Errors as addSeededTeam;
// response like respondWithTeams.
func (h *Handler) moveSeededTeam(w http.ResponseWriter, r *http.Request) {
	event, tournament, teamID, found := h.loadTournamentWithPathID(w, r, "teamID", errTeamNotFound)
	if !found {
		return
	}
	isUp := r.URL.Query().Get("direction") == "up"
	if err := h.service.MoveSeededTeam(r.Context(), tournament.ID, teamID, isUp); err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	h.respondWithTeams(w, r, event, tournament, messages.Text("tournaments.seeding_saved"))
}

// removeSeededTeam (DELETE /management/events/{id}/tournaments/{tid}/seeding/{teamID})
// takes a team off the seeding list (it stays in the tournament and is drawn at the start).
// Errors as addSeededTeam; response like respondWithTeams.
func (h *Handler) removeSeededTeam(w http.ResponseWriter, r *http.Request) {
	event, tournament, teamID, found := h.loadTournamentWithPathID(w, r, "teamID", errTeamNotFound)
	if !found {
		return
	}
	if err := h.service.RemoveSeededTeam(r.Context(), tournament.ID, teamID); err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	h.respondWithTeams(w, r, event, tournament, messages.Text("tournaments.seeding_saved"))
}

// ---------- Data of the block "Setzliste" ----------

// seedingData feeds the block "Setzliste" (fragment admin_tournament_seeding).
type seedingData struct {
	Tournament Tournament
	Entries    []seedingEntry // all seeded teams in the order of the list
	Candidates []Team         // teams that can still be seeded (not seeded, not disqualified)
	// SeededCount counts the seeded teams that take part at the start (complete, not
	// disqualified) – the confirmation text of the start mentions them
	SeededCount  int
	Preview      *seedingPreview // nil without seeded teams or with too few teams
	PreviewError string          // why there is no preview (the error text of the start)
}

// IsSinglePlayer reports whether the tournament runs without teams (team size 1).
func (data seedingData) IsSinglePlayer() bool { return data.Tournament.Version.TeamSize == 1 }

// seedingEntry is a team in the seeding list.
type seedingEntry struct {
	Team Team
	// Rank is the place at the start (1, 2 …); 0 = the team does not take part as it
	// stands (incomplete – removed at the start – or disqualified) and the teams behind
	// it move up
	Rank int
}

// seedingPreview is the preview of the start: the bracket (single and double
// elimination, first Swiss round) or the groups (group mode).
type seedingPreview struct {
	Bracket *Bracket
	Groups  []seedingGroupView
}

// seedingGroupView is a group of the preview with its teams.
type seedingGroupView struct {
	Letter string
	Teams  []seedingPreviewTeam
}

// seedingPreviewTeam is a place in a group of the preview: a seeded team with its rank or a
// drawn place.
type seedingPreviewTeam struct {
	Label   string
	IsDrawn bool
}

// newSeedingData builds the block "Setzliste" from the teams: the list with the ranks at the
// start, the teams that can still be seeded and – with at least one seeded team that takes
// part – the preview. nil after the start and in highscore mode (no seeding list there).
func newSeedingData(tournament Tournament, teams []Team, breaks []competition.Break, location *time.Location) *seedingData {
	if !tournament.IsInRegistration() || tournament.Version.Format == competition.FormatHighscore {
		return nil
	}
	data := &seedingData{Tournament: tournament}

	// 1. Teams that take part at the start (as Store.Start: complete, not disqualified,
	//    by ID) and the seeding list (by position, then ID)
	var takingPartTeamIDs []int64
	var seededTeams []Team
	for _, team := range teams {
		if team.IsComplete && !team.IsDisqualified {
			takingPartTeamIDs = append(takingPartTeamIDs, team.ID)
		}
		switch {
		case team.SeedingPosition > 0:
			seededTeams = append(seededTeams, team)
		case !team.IsDisqualified:
			data.Candidates = append(data.Candidates, team)
		}
	}
	slices.Sort(takingPartTeamIDs)
	slices.SortStableFunc(seededTeams, func(first, second Team) int {
		if first.SeedingPosition != second.SeedingPosition {
			return first.SeedingPosition - second.SeedingPosition
		}
		return int(first.ID - second.ID)
	})

	// 2. Ranks: the same rule as at the start (DrawRanking skips teams that do not take part)
	seededTeamIDs := make([]int64, 0, len(seededTeams))
	for _, team := range seededTeams {
		seededTeamIDs = append(seededTeamIDs, team.ID)
	}
	rankedTeamIDs, seededCount := competition.DrawRanking(takingPartTeamIDs, seededTeamIDs, nil)
	rankOfTeam := map[int64]int{}
	for i, teamID := range rankedTeamIDs[:seededCount] {
		rankOfTeam[teamID] = i + 1
	}
	for _, team := range seededTeams {
		data.Entries = append(data.Entries, seedingEntry{Team: team, Rank: rankOfTeam[team.ID]})
	}
	data.SeededCount = seededCount

	// 3. Preview – only with seeded teams; with too few teams the text of the start error
	if seededCount == 0 {
		return data
	}
	if err := checkStartTeamCount(tournament.Version, len(takingPartTeamIDs)); err != nil {
		var userError *web.UserError
		if errors.As(translateError(err), &userError) {
			data.PreviewError = userError.Message
		}
		return data
	}
	plan := planStart(tournament.Version, takingPartTeamIDs, seededTeamIDs, nil)
	labelOfTeam := newPreviewLabels(teams, rankOfTeam)
	if tournament.Version.Format == competition.FormatGroups {
		data.Preview = &seedingPreview{Groups: newPreviewGroups(plan.Groups, labelOfTeam, rankOfTeam)}
		return data
	}
	data.Preview = &seedingPreview{Bracket: newPreviewBracket(tournament, plan, labelOfTeam, breaks, location)}
	return data
}

// newPreviewLabels returns the labels of the preview: "#1 Name" for seeded teams that take
// part, "gelost" for all other teams – who lands where among them only the draw at the
// start decides.
func newPreviewLabels(teams []Team, rankOfTeam map[int64]int) map[int64]string {
	drawnLabel := messages.Text("tournaments.preview_drawn_team")
	labelOfTeam := map[int64]string{}
	for _, team := range teams {
		labelOfTeam[team.ID] = drawnLabel
		if rank := rankOfTeam[team.ID]; rank > 0 {
			labelOfTeam[team.ID] = messages.TextWith("tournaments.preview_seeded_team", map[string]any{"Rank": rank, "Label": team.Label()})
		}
	}
	return labelOfTeam
}

// newPreviewGroups returns the groups of the planned start with seeded teams by name and the
// drawn places as "gelost".
func newPreviewGroups(groups [][]int64, labelOfTeam map[int64]string, rankOfTeam map[int64]int) []seedingGroupView {
	previewGroups := make([]seedingGroupView, 0, len(groups))
	for groupIndex, groupTeamIDs := range groups {
		group := seedingGroupView{Letter: GroupLetter(groupIndex + 1)}
		for _, teamID := range groupTeamIDs {
			group.Teams = append(group.Teams, seedingPreviewTeam{Label: labelOfTeam[teamID], IsDrawn: rankOfTeam[teamID] == 0})
		}
		previewGroups = append(previewGroups, group)
	}
	return previewGroups
}

// newPreviewBracket turns the planned matches into a bracket for the fragment
// tournament_bracket – as after the real start: in double elimination the engine
// resolves the automatic byes of the losers' bracket (as Store.Start does), the round
// starts come from the start time and the schedule of the tournament (round time,
// changeover time, breaks). The matches
// carry the IDs of the plan (index + 1); they never reach the page, because the preview is
// rendered without the organizers' actions (IsAdmin false).
func newPreviewBracket(tournament Tournament, plan startPlan, labelOfTeam map[int64]string, breaks []competition.Break, location *time.Location) *Bracket {
	state := competition.NewStateFromPlan(plan.Matches)
	if tournament.Version.Format == competition.FormatDoubleElimination {
		state.ResolveAutomaticByes()
	}
	teamRefOf := func(teamID *int64) *TeamRef {
		if teamID == nil {
			return nil
		}
		return &TeamRef{ID: *teamID, Label: labelOfTeam[*teamID]}
	}
	matches := make([]Match, 0, len(state.Matches()))
	timeSlotStarts := map[int]time.Time{}
	lastTimeSlot := 0
	for _, engineMatch := range state.Matches() {
		matches = append(matches, Match{ID: engineMatch.ID, Stage: engineMatch.Stage, GroupNumber: engineMatch.GroupNumber,
			Round: engineMatch.Round, Position: engineMatch.Position, TimeSlot: engineMatch.TimeSlot,
			WinnerNext: engineMatch.WinnerNext, LoserNext: engineMatch.LoserNext,
			Team1: teamRefOf(engineMatch.Team1ID), Team2: teamRefOf(engineMatch.Team2ID),
			WinnerTeamID: engineMatch.WinnerID, Status: engineMatch.Status})
		lastTimeSlot = max(lastTimeSlot, engineMatch.TimeSlot)
	}
	for i, startsAt := range tournament.Schedule(breaks).TimeSlotStarts(tournament.StartsAt, lastTimeSlot) {
		timeSlotStarts[i+1] = startsAt
	}
	// The Swiss rounds are labelled "Runde 1 von N" – N is only fixed at the start
	plannedTournament := tournament
	plannedTournament.SwissRoundCount = plan.SwissRoundCount
	bracket := newBracket(plannedTournament, matches, nil, timeSlotStarts, location)
	return &bracket
}
