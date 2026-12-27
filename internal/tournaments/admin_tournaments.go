// HTTP: the page of a tournament in the management area (/management/events/{id}/tournaments/…) and its form:
// create, edit, switch to the newest template version, delete (routes in admin.go). The section "Teams" of the page is
// in admin_tournament_teams.go.

package tournaments

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// ---------- Page of a tournament ----------

// tournamentPageData feeds the page management_tournament.
type tournamentPageData struct {
	Event         EventInfo
	Tournament    Tournament
	StartsAtLabel string
	// Highscore: end of submissions ("So 11.08., 14:00"), empty before the start
	SubmissionsEndLabel string
	BackURL             string // back link: event in the admin or tournament templates (see adminBackLink)
	BackLabel           string
	NewerVersion        *NewerVersion // newest version of the template if newer than the one used; otherwise nil
	Teams               teamsData
	Schedule            *scheduleData // card "Zeitplan" (admin_schedule.go); nil for highscore
	Bracket             *Bracket      // nil before the start
	Log                 logData
	Control             controlData // tournament control and danger zone (admin_control.go)
	// IsStartTimeOverdue: drawn, but the start time has passed – the orga still has to press
	// "Turnier starten" (the draw alone starts nothing, so nobody is waiting in vain unnoticed)
	IsStartTimeOverdue bool
}

// logData feeds the card "Protokoll" (fragment admin_tournament_log).
type logData struct {
	Entries    []logEntryView
	ShownLimit int // > 0: there are older entries, only this many (the newest) are shown
}

// newLogData presents log entries with their time; hasMore comes from the store
// (more than maxListedEntries).
func newLogData(logEntries []LogEntry, hasMore bool, location *time.Location) logData {
	data := logData{ShownLimit: shownLimitOf(hasMore)}
	for _, entry := range logEntries {
		data.Entries = append(data.Entries, logEntryView{LogEntry: entry, CreatedAtLabel: web.FormatWeekdayTime(entry.CreatedAt, location)})
	}
	return data
}

// shownLimitOf returns maxListedEntries if a list was cut (the template then says
// that only the newest are shown), otherwise 0.
func shownLimitOf(hasMore bool) int {
	if hasMore {
		return maxListedEntries
	}
	return 0
}

// logEntryView is a log entry with precomputed time information.
type logEntryView struct {
	LogEntry
	CreatedAtLabel string
}

// buildBracket loads matches and time slots of a started tournament and builds
// the bracket – the one place for the admin page (loadBracket), the public page
// (loadPublicBracket) and the match page (loadMatchTools). teams feed the tables
// of groups and Swiss system and the highscore list (nil = without, as on the
// match page); isAdmin marks the organizers' view and loads for highscore
// additionally all submissions and the choice for "Wert eintragen". The matches
// are returned as well, for the viewer's own matches on the public page.
func (h *Handler) buildBracket(r *http.Request, tournament Tournament, teams []Team, isAdmin bool) (Bracket, []Match, error) {
	matches, err := h.service.ListMatches(r.Context(), tournament.ID)
	if err != nil {
		return Bracket{}, nil, err
	}
	timeSlotStarts, err := h.service.ListTimeSlotStarts(r.Context(), tournament.ID)
	if err != nil {
		return Bracket{}, nil, err
	}
	bracket := newBracket(tournament, matches, teams, timeSlotStarts, h.location)
	bracket.IsAdmin = isAdmin
	if bracket.Highscore, err = h.loadHighscoreStage(r, tournament, teams, isAdmin); err != nil {
		return Bracket{}, nil, err
	}
	return bracket, matches, nil
}

// loadBracket loads the teams and the bracket of the admin page (newAdminBracket)
// – after an action on the card "Turnierbaum"/"Bestenliste".
func (h *Handler) loadBracket(r *http.Request, tournament Tournament) (*Bracket, error) {
	teams, err := h.service.ListTeams(r.Context(), tournament.ID)
	if err != nil {
		return nil, err
	}
	return h.newAdminBracket(r, tournament, teams)
}

// newAdminBracket loads the matches of a started tournament as a bracket (in
// group mode and Swiss system with tables of the teams) with the
// organizers' actions (confirm, manage, start knockout stage, draw next
// round; for highscore the highscore list with open submissions and
// "Wert eintragen"); nil before the start.
func (h *Handler) newAdminBracket(r *http.Request, tournament Tournament, teams []Team) (*Bracket, error) {
	if tournament.IsInRegistration() {
		return nil, nil
	}
	// A drawn tournament shows its bracket to the orga only (the public page gets none);
	// the match actions of the bracket lead to pages that keep results closed until the start
	bracket, _, err := h.buildBracket(r, tournament, teams, true)
	if err != nil {
		return nil, err
	}
	return &bracket, nil
}

// showTournament (GET /management/events/{id}/tournaments/{tid}) shows a tournament:
// key facts, "Bearbeiten" and "Auf Version N aktualisieren" (registration phase),
// teams with members and paid tokens, "Turnier starten", after the
// start the bracket with confirm and "Verwalten" per match, delete and log.
func (h *Handler) showTournament(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	h.renderTournamentPage(w, r, http.StatusOK, event, tournament, nil)
}

// renderTournamentPage loads teams, bracket, log, control and newer
// version and renders the page. prepare (optional) sets beforehand field errors
// and input (in the section control or in the form "Wert eintragen").
func (h *Handler) renderTournamentPage(w http.ResponseWriter, r *http.Request, status int, event EventInfo, tournament Tournament,
	prepare func(*tournamentPageData)) {
	data := tournamentPageData{Event: event, Tournament: tournament, StartsAtLabel: web.FormatWeekdayTime(tournament.StartsAt, h.location)}
	data.BackURL, data.BackLabel = adminBackLink(r, event)
	data.SubmissionsEndLabel = submissionsEndLabel(tournament, h.location)
	data.IsStartTimeOverdue = tournament.IsDrawn() && !time.Now().Before(tournament.StartsAt)
	// The tournament is from this request; teams and bracket share the teams
	teams, err := h.service.ListTeams(r.Context(), tournament.ID)
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	breaks, err := h.service.ListBreaks(r.Context(), tournament.ID)
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	data.Teams = newTeamsData(tournament, teams, breaks, h.location)
	if data.Schedule, err = h.loadSchedule(r, event, tournament); err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	if data.Bracket, err = h.newAdminBracket(r, tournament, teams); err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	if data.Control, err = h.loadControl(r, event, tournament); err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}

	logEntries, hasMoreLogEntries, err := h.service.ListLogEntries(r.Context(), tournament.ID)
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	data.Log = newLogData(logEntries, hasMoreLogEntries, h.location)
	if tournament.IsInRegistration() {
		if data.NewerVersion, err = h.service.FindNewerVersion(r.Context(), tournament.Version); err != nil {
			h.render.Fail(w, r, translateError(err))
			return
		}
	}
	if prepare != nil {
		prepare(&data)
	}
	h.renderEventManagementPage(w, r, status, "management_tournament", tournament.Name, data)
}

// ---------- Form ----------

// tournamentFormData feeds the form (fragment admin_tournament_form).
type tournamentFormData struct {
	IsNew          bool
	Event          EventInfo
	Tournament     Tournament        // saved tournament (empty when IsNew)
	VersionOptions []TemplateVersion // newest version of each template (+ the one used, if older)
	Values         tournamentFormValues
	Errors         map[string]string
	TimeZoneName   string
	BackURL        string // back/cancel when IsNew: event in the admin or tournament templates (see adminBackLink)
	BackLabel      string
}

// tournamentFormValues are the fields as entered (numbers and time as
// text, so that invalid input reappears unchanged on errors).
type tournamentFormValues struct {
	TemplateVersionID                   int64
	Name, StartsAt, MaxTeams, TokenCost string
}

// tournamentEditPageData feeds the page management_tournament_edit.
type tournamentEditPageData struct {
	Form tournamentFormData
}

// newTournamentFormData builds the form data with the choice of templates:
// the newest version of each template, and when editing additionally the version
// used, if it is older (otherwise saving would silently change it).
func (h *Handler) newTournamentFormData(r *http.Request, event EventInfo, tournament *Tournament, values tournamentFormValues,
	fieldErrors map[string]string) (tournamentFormData, error) {
	form := tournamentFormData{IsNew: tournament == nil, Event: event, Values: values, Errors: fieldErrors,
		TimeZoneName: h.location.String()}
	form.BackURL, form.BackLabel = adminBackLink(r, event)
	latestVersions, err := h.service.ListLatestVersions(r.Context())
	if err != nil {
		return tournamentFormData{}, err
	}
	if tournament != nil {
		form.Tournament = *tournament
		isCurrentLatest := false
		for _, version := range latestVersions {
			isCurrentLatest = isCurrentLatest || version.ID == tournament.Version.ID
		}
		if !isCurrentLatest {
			form.VersionOptions = append(form.VersionOptions, tournament.Version)
		}
	}
	form.VersionOptions = append(form.VersionOptions, latestVersions...)
	return form, nil
}

// readTournamentForm reads template_version_id, name, starts_at, max_teams and
// token_cost; returns the raw values for the form and the input (nil = invalid).
// An empty name becomes the name of the chosen template (pre-filled).
func (h *Handler) readTournamentForm(r *http.Request) (tournamentFormValues, TournamentInput, error) {
	values := tournamentFormValues{
		Name:      strings.TrimSpace(r.PostFormValue("name")),
		StartsAt:  strings.TrimSpace(r.PostFormValue("starts_at")),
		MaxTeams:  strings.TrimSpace(r.PostFormValue("max_teams")),
		TokenCost: strings.TrimSpace(r.PostFormValue("token_cost")),
	}
	values.TemplateVersionID, _ = strconv.ParseInt(r.PostFormValue("template_version_id"), 10, 64)
	if values.Name == "" && values.TemplateVersionID > 0 {
		version, err := h.service.GetTemplateVersion(r.Context(), values.TemplateVersionID)
		if err != nil && !errors.Is(err, ErrTemplateVersionNotFound) {
			return tournamentFormValues{}, TournamentInput{}, err
		}
		values.Name = version.Name
	}
	return values, TournamentInput{
		TemplateVersionID: values.TemplateVersionID,
		Name:              values.Name,
		StartsAt:          web.ParseDateTimeLocal(values.StartsAt, h.location),
		MaxTeams:          web.ParseFormNumber(values.MaxTeams),
		TokenCost:         web.ParseFormNumber(values.TokenCost),
	}, nil
}

// storeFieldErrors translates store errors that belong to a field into
// field errors; nil if the error is not a field error.
func storeFieldErrors(err error) map[string]string {
	switch {
	case errors.Is(err, ErrStartOutsideEvent):
		return map[string]string{"starts_at": startOutsideEventMessage}
	case errors.Is(err, ErrSubmissionsEndOutsideEvent):
		return map[string]string{"starts_at": messages.Text("tournaments.submissions_end_outside_event_form")}
	case errors.Is(err, ErrTemplateVersionNotFound):
		return map[string]string{"template_version_id": messages.Text("tournaments.template_version_not_found_anymore")}
	case errors.Is(err, ErrTeamSizeLocked):
		return map[string]string{"template_version_id": teamSizeLockedMessage}
	case errors.Is(err, ErrFormatLocked):
		return map[string]string{"template_version_id": formatLockedMessage}
	case errors.Is(err, ErrMaxTeamsBelowTeamCount):
		return map[string]string{"max_teams": messages.Text("tournaments.max_teams_below_team_count")}
	case errors.Is(err, ErrTokenCostLocked):
		return map[string]string{"token_cost": messages.Text("tournaments.token_cost_locked")}
	}
	return nil
}

// renderTournamentFormWithErrors shows the form with errors: with HTMX only
// the fragment (always 200, since HTMX does not swap 4xx), otherwise the whole page with 422.
func (h *Handler) renderTournamentFormWithErrors(w http.ResponseWriter, r *http.Request, event EventInfo, tournament *Tournament,
	values tournamentFormValues, fieldErrors map[string]string) {
	form, err := h.newTournamentFormData(r, event, tournament, values, fieldErrors)
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	if web.IsHTMX(r) {
		h.render.Partial(w, http.StatusOK, "admin_tournament_form", form)
		return
	}
	title := messages.Text("tournaments.tournament_create_title")
	if tournament != nil {
		title = tournament.Name
	}
	h.renderEventManagementPage(w, r, http.StatusUnprocessableEntity, "management_tournament_edit", title, tournamentEditPageData{Form: form})
}

// showNewTournamentForm (GET /management/events/{id}/tournaments/new) shows the
// empty form: start at the beginning of the event, 16 teams, free.
func (h *Handler) showNewTournamentForm(w http.ResponseWriter, r *http.Request) {
	event, found := h.loadEvent(w, r)
	if !found {
		return
	}
	values := tournamentFormValues{StartsAt: web.FormatDateTimeLocal(event.StartsAt, h.location), MaxTeams: "16", TokenCost: "0"}
	form, err := h.newTournamentFormData(r, event, nil, values, nil)
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	h.renderEventManagementPage(w, r, http.StatusOK, "management_tournament_edit", messages.Text("tournaments.tournament_create_title"), tournamentEditPageData{Form: form})
}

// createTournament (POST /management/events/{id}/tournaments) creates a tournament
// and opens its page (flash; with HTMX via HX-Redirect). Errors – also a
// start time outside the event – show the form again.
func (h *Handler) createTournament(w http.ResponseWriter, r *http.Request) {
	event, found := h.loadEvent(w, r)
	if !found {
		return
	}
	// 1. Read and validate input
	values, input, err := h.readTournamentForm(r)
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		h.renderTournamentFormWithErrors(w, r, event, nil, values, fieldErrors)
		return
	}

	// 2. Save; the store checks the period and version with the database
	tournamentID, err := h.service.CreateTournament(r.Context(), event.ID, input)
	if fieldErrors := storeFieldErrors(err); fieldErrors != nil {
		h.renderTournamentFormWithErrors(w, r, event, nil, values, fieldErrors)
		return
	}
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}

	// 3. To the page of the tournament
	web.SetFlash(w, web.KindSuccess, messages.TextWith("tournaments.tournament_created", input.Name))
	web.Redirect(w, r, managementTournamentURL(event.ID, tournamentID))
}

// showEditTournamentForm (GET /management/events/{id}/tournaments/{tid}/edit) shows
// the form with the saved values; after the start 409.
func (h *Handler) showEditTournamentForm(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	if !tournament.IsInRegistration() {
		h.render.Fail(w, r, translateError(ErrAlreadyStarted))
		return
	}
	values := tournamentFormValues{
		TemplateVersionID: tournament.Version.ID,
		Name:              tournament.Name,
		StartsAt:          web.FormatDateTimeLocal(tournament.StartsAt, h.location),
		MaxTeams:          strconv.Itoa(tournament.MaxTeams),
		TokenCost:         strconv.Itoa(tournament.TokenCost),
	}
	form, err := h.newTournamentFormData(r, event, &tournament, values, nil)
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	h.renderEventManagementPage(w, r, http.StatusOK, "management_tournament_edit", tournament.Name, tournamentEditPageData{Form: form})
}

// updateTournament (POST /management/events/{id}/tournaments/{tid}) saves
// changes (only in the registration phase, otherwise 409) and returns to the page
// (flash; with HTMX via HX-Redirect). Errors show the form again. The
// paid tokens remain, even if the costs change.
func (h *Handler) updateTournament(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	// 1. Read and validate input
	values, input, err := h.readTournamentForm(r)
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		h.renderTournamentFormWithErrors(w, r, event, &tournament, values, fieldErrors)
		return
	}

	// 2. Save
	err = h.service.UpdateTournament(r.Context(), tournament.ID, input, auth.CurrentUserFrom(r.Context()).ID)
	if fieldErrors := storeFieldErrors(err); fieldErrors != nil {
		h.renderTournamentFormWithErrors(w, r, event, &tournament, values, fieldErrors)
		return
	}
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}

	// 3. Back to the page of the tournament
	web.SetFlash(w, web.KindSuccess, messages.Text("common.changes_saved"))
	web.Redirect(w, r, managementTournamentURL(event.ID, tournament.ID))
}

// upgradeTournament (POST /management/events/{id}/tournaments/{tid}/upgrade) switches
// the tournament to the newest version of its template; all other values
// stay. 409 if there is no newer version, the tournament has started, or
// the team size would change with existing registrations. Afterwards
// back to the page (flash; with HTMX via HX-Redirect).
func (h *Handler) upgradeTournament(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	version, err := h.service.UpgradeTournament(r.Context(), tournament.ID, auth.CurrentUserFrom(r.Context()).ID)
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.TextWith("tournaments.version_upgraded", version))
	web.Redirect(w, r, managementTournamentURL(event.ID, tournament.ID))
}

// ---------- Deleting ----------

// deleteTournament (DELETE /management/events/{id}/tournaments/{tid}) deletes a
// tournament in the registration phase or a cancelled one (all tokens not yet
// refunded are freed; running or over → 409) and
// leads with flash to the admin page of the event – without events.manage (there 403)
// instead to the tournament templates.
func (h *Handler) deleteTournament(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	err := h.service.DeleteTournament(r.Context(), tournament.ID)
	// Already deleted (e.g. second tab): the goal is reached, so no error
	if err != nil && !errors.Is(err, ErrTournamentNotFound) {
		h.render.Fail(w, r, translateError(err))
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.TextWith("tournaments.tournament_deleted", tournament.Name))
	backURL, _ := adminBackLink(r, event)
	web.Redirect(w, r, backURL)
}
