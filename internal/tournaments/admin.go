// HTTP: the handler of the tournaments with its routes in the management area, the messages for the errors of the
// store, and what several pages of the management share (loading event and tournament, answers, addresses). The pages:
//   - admin_templates.go         tournament templates and their versions
//   - admin_tournaments.go       page and form of a tournament
//   - admin_tournament_teams.go  its section "Teams": remove, draw, start; admin_entries.go enters people
//   - admin_teams.go, admin_matches.go, admin_seeding.go, admin_schedule.go, admin_control.go, admin_highscores.go
//
// All routes require management.access + tournaments.manage – events.manage is not needed, the store reads the event
// itself via SQL. The public tournament page is in public.go.

package tournaments

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"respawn/internal/auth"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/internal/tournaments/competition"
	"respawn/web"
)

// PermManage allows managing templates and tournaments (assigned to the organizers by migration 0012_tournaments).
var PermManage = auth.Define("tournaments.manage", messages.Text("tournaments.admin_title"), messages.Text("tournaments.admin_menu_title"),
	messages.Text("tournaments.admin_description"))

// permEventsManage is the permission events.manage from internal/events – here only
// via its name, because tournaments may not import events (events
// imports tournaments). Whoever lacks it gets 403 on /management/events/{id}.
const permEventsManage = auth.Permission("events.manage")

// ---------- Handler and routes ----------

// Handler serves the tournament management in the admin (permission tournaments.manage)
// and the public tournament page.
type Handler struct {
	service      *Service
	editorUpload http.HandlerFunc // image upload of the rules editor (media.EditorUpload)
	render       *web.Renderer
	guard        auth.Guard
	location     *time.Location // time zone for entering and displaying start times
}

// NewHandler creates the handler; editorUpload takes the images of the rules editor,
// location is the time zone from the configuration.
func NewHandler(service *Service, editorUpload http.HandlerFunc, render *web.Renderer, guard auth.Guard, location *time.Location) *Handler {
	return &Handler{service: service, editorUpload: editorUpload, render: render, guard: guard, location: location}
}

// Register registers the routes: templates and tournaments in the event (all with
// management.access + tournaments.manage), the public tournament page with the participants'
// actions in public.go.
func (h *Handler) Register(mux web.Router) {
	requireManage := func(next http.HandlerFunc) http.HandlerFunc { return h.guard.RequireManagement(next, PermManage) }
	mux.HandleFunc("GET /management/tournament-templates", requireManage(h.listTemplates))
	mux.HandleFunc("GET /management/tournament-templates/new", requireManage(h.showNewTemplateForm))
	mux.HandleFunc("POST /management/tournament-templates", requireManage(h.createTemplate))
	mux.HandleFunc("POST "+rulesPreviewURL, requireManage(web.MarkdownPreview("rules")))
	mux.HandleFunc("POST "+rulesUploadURL, h.guard.RequireManagement(h.editorUpload, PermManage, media.PermUpload))
	mux.HandleFunc("GET /management/tournament-templates/{id}", requireManage(h.showTemplate))
	mux.HandleFunc("GET /management/tournament-templates/{id}/edit", requireManage(h.showEditTemplateForm))
	mux.HandleFunc("POST /management/tournament-templates/{id}", requireManage(h.updateTemplate))
	mux.HandleFunc("GET /management/tournament-templates/{id}/versions/{version}", requireManage(h.showTemplateVersion))
	mux.HandleFunc("DELETE /management/tournament-templates/{id}", requireManage(h.deleteTemplate))
	h.registerTournamentAdmin(mux, requireManage)
	h.registerPublic(mux)
}

// registerTournamentAdmin registers the routes of the tournaments in the event (requireManage from Register).
func (h *Handler) registerTournamentAdmin(mux web.Router, requireManage func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /management/events/{id}/tournaments/new", requireManage(h.showNewTournamentForm))
	mux.HandleFunc("POST /management/events/{id}/tournaments", requireManage(h.createTournament))
	mux.HandleFunc("GET /management/events/{id}/tournaments/{tid}", requireManage(h.showTournament))
	mux.HandleFunc("GET /management/events/{id}/tournaments/{tid}/edit", requireManage(h.showEditTournamentForm))
	mux.HandleFunc("POST /management/events/{id}/tournaments/{tid}", requireManage(h.updateTournament))
	mux.HandleFunc("POST /management/events/{id}/tournaments/{tid}/upgrade", requireManage(h.upgradeTournament))
	mux.HandleFunc("DELETE /management/events/{id}/tournaments/{tid}", requireManage(h.deleteTournament))
	mux.HandleFunc("DELETE /management/events/{id}/tournaments/{tid}/teams/{teamID}", requireManage(h.removeTeam))
	mux.HandleFunc("DELETE /management/events/{id}/tournaments/{tid}/entries/{userID}", requireManage(h.removeEntry))
	mux.HandleFunc("POST /management/events/{id}/tournaments/{tid}/draw", requireManage(h.drawTournament))
	mux.HandleFunc("POST /management/events/{id}/tournaments/{tid}/start", requireManage(h.startTournament))
	h.registerMatchAdmin(mux, requireManage)
	h.registerTeamAdmin(mux, requireManage)
	h.registerControlAdmin(mux, requireManage)
	h.registerHighscoreAdmin(mux, requireManage)
	h.registerEntryAdmin(mux, requireManage)
	h.registerSeedingAdmin(mux, requireManage)
	h.registerScheduleAdmin(mux, requireManage)
}

// ---------- Errors ----------

// Messages of the tournament management (not tied to a specific tournament).
var (
	errTournamentNotFound = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("tournaments.tournament_not_found")}
	errTeamNotFound       = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("tournaments.team_not_found")}
	errEntryNotFound      = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("tournaments.entry_not_found")}
	errMatchNotFound      = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("tournaments.match_not_found")}
)

// Field errors in the tournament form that only the store detects.
var (
	startOutsideEventMessage = messages.Text("tournaments.start_outside_event")
	teamSizeLockedMessage    = messages.Text("tournaments.team_size_locked")
	formatLockedMessage      = messages.Text("tournaments.format_locked")
)

// storeErrorMessages assigns the errors of the store and of the tournament logic
// their message for the UI: status 404 for not found, 409 for rule violations,
// 0 (= 422) for invalid input. translateError takes the first entry that matches.
var storeErrorMessages = []struct {
	storeError error
	userError  *web.UserError
}{
	// What is missing beside the tournament; the tournament itself is left to web.TranslateStoreError
	{ErrEventNotFound, web.ErrEventNotFound},
	{ErrTemplateNotFound, errTemplateNotFound},
	{ErrTemplateVersionNotFound, errVersionNotFound},
	// The engine reports a team without a match separately (competition.ErrTeamNotInBracket);
	// for the organizers this is like an unknown team.
	{ErrTeamNotFound, errTeamNotFound},
	{competition.ErrTeamNotInBracket, errTeamNotFound},
	{ErrNotEntered, errEntryNotFound},
	{ErrMatchNotFound, errMatchNotFound},
	{ErrBreakNotFound, notFoundError(messages.Text("tournaments.break_not_found"))},
	{ErrTooManyTeamChanges, &web.UserError{Status: http.StatusTooManyRequests, Message: messages.Text("tournaments.too_many_team_changes")}},
	{ErrNoNewerVersion, conflictError(messages.Text("tournaments.no_newer_version"))},
	{ErrAlreadyStarted, conflictError(messages.Text("tournaments.already_started"))},
	{ErrDrawNotAvailable, conflictError(messages.Text("tournaments.draw_not_available"))},
	{ErrNotEnoughTeams, conflictError(messages.Text("tournaments.not_enough_teams"))},
	{ErrNotEnoughTeamsForDoubleElimination, conflictError(messages.Text("tournaments.not_enough_teams_double_elimination"))},
	{ErrNotEnoughTeamsForGroups, conflictError(messages.Text("tournaments.not_enough_teams_groups"))},
	{ErrNotEnoughTeamsForSwiss, conflictError(messages.Text("tournaments.not_enough_teams_swiss"))},
	{ErrNotEnoughTeamsForPlayoff, conflictError(messages.Text("tournaments.not_enough_teams_playoff"))},
	{ErrSeedingNotAvailable, conflictError(messages.Text("tournaments.seeding_not_available"))},
	{ErrNoMoreRounds, conflictError(messages.Text("tournaments.no_more_rounds"))},
	{ErrNoSwissRounds, conflictError(messages.Text("tournaments.no_swiss_rounds"))},
	{ErrStageNotFinished, conflictError(messages.Text("tournaments.group_stage_not_finished"))},
	{ErrPlayoffAlreadyStarted, conflictError(messages.Text("tournaments.playoff_already_started"))},
	{ErrNoPlayoffStage, conflictError(messages.Text("tournaments.no_playoff_stage"))},
	{ErrTeamSizeLocked, conflictError(teamSizeLockedMessage)},
	{ErrFormatLocked, conflictError(formatLockedMessage)},
	{ErrMaxTeamsBelowTeamCount, conflictError(messages.Text("tournaments.max_teams_below_team_count"))},
	{ErrTokenCostLocked, conflictError(messages.Text("tournaments.token_cost_locked"))},
	{ErrStartOutsideEvent, conflictError(messages.Text("tournaments.start_outside_event_stored"))},
	{ErrSubmissionsEndOutsideEvent, conflictError(messages.Text("tournaments.submissions_end_outside_event_stored"))},
	{competition.ErrMatchClosed, conflictError(messages.Text("tournaments.match_closed"))},
	{ErrNoReport, conflictError(messages.Text("tournaments.no_report"))},
	{ErrReportChanged, conflictError(messages.Text("tournaments.report_changed"))},

	// Organizer interventions in matches and teams
	{ErrTournamentCancelled, conflictError(messages.Text("tournaments.tournament_cancelled"))},
	{competition.ErrTeamDisqualified, conflictError(messages.Text("tournaments.team_disqualified_cannot_win"))},
	{competition.ErrTeamNotInMatch, conflictError(messages.Text("tournaments.team_not_in_match"))},
	{competition.ErrSwapNotAllowed, conflictError(messages.Text("tournaments.swap_not_allowed"))},
	{competition.ErrAlreadyDisqualified, conflictError(messages.Text("tournaments.already_disqualified"))},
	{competition.ErrNotDisqualified, conflictError(messages.Text("tournaments.not_disqualified"))},
	{ErrNotStarted, conflictError(messages.Text("tournaments.not_started"))},
	{ErrTimeSlotNotFound, conflictError(messages.Text("tournaments.time_slot_not_found"))},
	{ErrNoteTooLong, inputError(noteTooLongMessage)},
	{ErrReasonTooLong, inputError(reasonTooLongMessage)},
	{ErrNoteCharacters, inputError(invalidCharactersMessage)},
	{ErrReasonCharacters, inputError(invalidCharactersMessage)},

	// Registration and reports on the public tournament page (public.go)
	{ErrRegistrationClosed, conflictError(messages.Text("tournaments.registration_closed"))},
	{ErrWrongTeamSize, conflictError(messages.Text("tournaments.wrong_team_size"))},
	{ErrNotEligible, conflictError(messages.Text("tournaments.not_eligible"))},
	{ErrAlreadyEntered, conflictError(messages.Text("tournaments.already_entered"))},
	{ErrNotEnoughTokens, conflictError(messages.Text("tournaments.not_enough_tokens"))},
	{ErrTournamentFull, conflictError(messages.Text("tournaments.tournament_full"))},
	{ErrTeamFull, conflictError(messages.Text("tournaments.team_full"))},
	{ErrNotCaptain, conflictError(messages.Text("tournaments.not_captain"))},
	{ErrCaptainMeanwhile, conflictError(messages.Text("tournaments.captain_meanwhile"))},
	{ErrWrongTeamPassword, inputError(messages.Text("tournaments.wrong_team_password"))},
	{ErrCannotRemoveSelf, conflictError(messages.Text("tournaments.cannot_remove_self"))},
	{ErrNotInMatch, conflictError(messages.Text("tournaments.not_in_match"))},

	// Highscore (submit, confirm, enter)
	{ErrNotHighscore, conflictError(messages.Text("tournaments.not_highscore"))},
	{ErrSubmissionsClosed, conflictError(messages.Text("tournaments.submissions_closed"))},
	{ErrSubmissionsEndInPast, conflictError(messages.Text("tournaments.submissions_end_in_past_stored"))},
	{ErrHighscoreEntryNotFound, notFoundError(messages.Text("tournaments.highscore_entry_not_found"))},
	{ErrHighscoreNotSubmitted, conflictError(messages.Text("tournaments.highscore_not_submitted"))},
	{ErrHighscoreAlreadyRejected, conflictError(messages.Text("tournaments.highscore_already_rejected"))},
}

// conflictError is a message for a rule violation (409).
func conflictError(message string) *web.UserError {
	return &web.UserError{Status: http.StatusConflict, Message: message}
}

// inputError is a message for invalid input (422).
func inputError(message string) *web.UserError {
	return &web.UserError{Message: message}
}

// notFoundError is a message for an object that does not exist (404).
func notFoundError(message string) *web.UserError {
	return &web.UserError{Status: http.StatusNotFound, Message: message}
}

// translateError translates errors of the store into messages (storeErrorMessages, a missing tournament
// and an outdated form with web.TranslateStoreError); other errors stay unchanged (→ 500 with log).
func translateError(err error) error {
	for _, translation := range storeErrorMessages {
		if errors.Is(err, translation.storeError) {
			return translation.userError
		}
	}
	return web.TranslateStoreError(err, errTournamentNotFound)
}

// ---------- Loading ----------

// loadEvent loads the event from the path ({id}); on errors the response is
// already written.
func (h *Handler) loadEvent(w http.ResponseWriter, r *http.Request) (EventInfo, bool) {
	return web.LoadByPathID(h.render, w, r, "id", web.ErrEventNotFound, h.service.GetEventInfo)
}

// loadTournament loads event ({id}) and tournament ({tid}) from the path. If the
// tournament belongs to another event, it counts as not found – otherwise it could be
// edited via the address of a foreign event. On errors the
// response is already written.
func (h *Handler) loadTournament(w http.ResponseWriter, r *http.Request) (EventInfo, Tournament, bool) {
	event, found := h.loadEvent(w, r)
	if !found {
		return EventInfo{}, Tournament{}, false
	}
	tournament, found := web.LoadByPathID(h.render, w, r, "tid", errTournamentNotFound, func(ctx context.Context, tournamentID int64) (Tournament, error) {
		return h.service.GetTournamentOfEvent(ctx, event.ID, tournamentID)
	})
	return event, tournament, found
}

// loadTournamentWithPathID loads event and tournament like loadTournament and
// reads the ID {name} from the path (match, team); an invalid ID is answered
// with notFoundError. Whether the object belongs to the tournament the caller
// checks (or the store). On errors the response is already written.
func (h *Handler) loadTournamentWithPathID(w http.ResponseWriter, r *http.Request, name string, notFoundError error) (EventInfo, Tournament, int64, bool) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return EventInfo{}, Tournament{}, 0, false
	}
	id, found := web.PathID(r, name)
	if !found {
		h.render.Fail(w, r, notFoundError)
		return EventInfo{}, Tournament{}, 0, false
	}
	return event, tournament, id, true
}

// renderEventManagementPage renders a tournament page for the event (active menu item "Events").
func (h *Handler) renderEventManagementPage(w http.ResponseWriter, r *http.Request, status int, pageName, title string, data any) {
	h.render.Page(w, r, status, pageName, web.PageData{Title: title, MenuItem: "management", AreaMenuItem: "events", Data: data})
}

// ---------- Responses ----------

// respondWithSection answers a successful action on a section of a page
// (participation, bracket, teams …): without HTMX a flash and a redirect to
// pageURL, with HTMX a toast and the section freshly loaded by load as fragment
// (200). Errors of load are translated like those of the action: the tournament may have been
// deleted right after saving (404).
func respondWithSection[SectionData any](h *Handler, w http.ResponseWriter, r *http.Request, pageURL, message, fragment string,
	load func() (SectionData, error)) {
	if !web.IsHTMX(r) {
		web.SetFlash(w, web.KindSuccess, message)
		web.Redirect(w, r, pageURL)
		return
	}
	data, err := load()
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	web.Toast(w, web.KindSuccess, message)
	h.render.Partial(w, http.StatusOK, fragment, data)
}

// ---------- Helper functions ----------

// adminBackLink returns target and text of the back link and of the redirect after
// deleting: the admin page of the event if the user may see it
// (events.manage), otherwise the tournament templates (tournaments.manage is enough for those).
func adminBackLink(r *http.Request, event EventInfo) (url, label string) {
	if auth.CurrentUserFrom(r.Context()).Can(permEventsManage) {
		return fmt.Sprintf("/management/events/%d", event.ID), event.Name
	}
	return "/management/tournament-templates", messages.Text("tournaments.templates_title")
}

// managementTournamentURL is the address of a tournament in the admin.
func managementTournamentURL(eventID, tournamentID int64) string {
	return fmt.Sprintf("/management/events/%d/tournaments/%d", eventID, tournamentID)
}
