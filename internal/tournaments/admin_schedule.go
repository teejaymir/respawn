// HTTP: the card "Zeitplan" of a tournament in Verwaltung → Turnier (fragment
// admin_tournament_schedule): round time, changeover time and breaks, with a preview of
// the rounds and their start times. The orga edits them in the registration phase and, once
// the bracket is drawn, also sets the start of every round by hand (a table with one field per
// round; changing round time, changeover time or breaks recomputes all rounds then). From the
// start on the card only shows them. Highscore tournaments have no rounds and no card.
//
// The start times in the preview of the seeding list (block "Setzliste" in the section
// "Teams") depend on the same values, so every action answers with the card and, out of
// band, the section "Teams" (see scheduleResponse). The other way round, removing or
// entering a team changes the number of rounds, so respondWithTeams (admin_tournament_teams.go)
// returns the card out of band as well (teamsResponse). All routes require
// management.access + tournaments.manage (requireManage from Register); the store checks
// the status and that the break belongs to the tournament.

package tournaments

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/internal/tournaments/competition"
	"respawn/web"
)

// registerScheduleAdmin registers the routes of the schedule card.
func (h *Handler) registerScheduleAdmin(mux web.Router, requireManage func(http.HandlerFunc) http.HandlerFunc) {
	const schedulePath = "/management/events/{id}/tournaments/{tid}/schedule"
	mux.HandleFunc("POST "+schedulePath+"/settings", requireManage(h.saveScheduleSettings))
	mux.HandleFunc("POST "+schedulePath+"/breaks", requireManage(h.addBreak))
	mux.HandleFunc("DELETE "+schedulePath+"/breaks/{breakID}", requireManage(h.removeBreak))
	mux.HandleFunc("POST "+schedulePath+"/time-slots", requireManage(h.saveTimeSlotStarts))
}

// ---------- Data of the card ----------

// scheduleData feeds the card "Zeitplan" (fragment admin_tournament_schedule).
type scheduleData struct {
	Event         EventInfo
	Tournament    Tournament
	TournamentURL string // the forms post to TournamentURL + "/schedule/…"
	// IsEditable: the registration phase and the drawn state – otherwise the card only shows the values
	IsEditable bool
	// IsDrawn: the bracket is drawn – the table of the rounds (one start field each) replaces
	// the preview, and changes to the settings recompute all rounds
	IsDrawn bool
	// TemplateRoundMinutes is the round time of the template version (placeholder of the
	// field: empty field = this value)
	TemplateRoundMinutes int
	Breaks               []scheduleBreakView
	Timeline             []scheduleTimelineItem // planned rounds and breaks in time order
	PreviewError         string                 // why there is no preview (the error text of the start)
	HasLateRound         bool                   // a planned round starts after the end of the event
	EventEndsAtLabel     string

	// TimeSlotsError is the message of a field error that belongs to no row of the table
	// (a round number that does not exist)
	TimeSlotsError string

	Values      scheduleFormValues
	Errors      map[string]string
	ErrorForm   string // settings or break (empty = none)
	IsOutOfBand bool   // rendered next to another response: hx-swap-oob replaces the card in the page
}

// scheduleFormValues are the form values of the card as entered, so that invalid input
// reappears unchanged.
type scheduleFormValues struct {
	RoundMinutes, ChangeoverMinutes       string
	BreakName, BreakStartsAt, BreakEndsAt string
	// TimeSlotStarts are the entered starts of the rounds per time slot (form "Rundenzeiten")
	TimeSlotStarts map[int]string
}

// scheduleBreakView is a break with its period as text.
type scheduleBreakView struct {
	ID          int64
	Name        string
	PeriodLabel string
}

// scheduleTimelineItem is a planned round or a break in the preview.
type scheduleTimelineItem struct {
	IsBreak    bool
	Label      string // round name, or the name of the break
	TimeLabel  string // start of the round, or period of the break
	IsAfterEnd bool   // round starts after the end of the event
	// TimeSlot, InputValue and InputError belong to a round of a drawn tournament, whose start
	// is a field (starts_at_<TimeSlot>) of the table; TimeSlot 0 = break or preview row
	TimeSlot    int
	InputValue  string
	InputError  string
	startsAtKey time.Time
}

// scheduleResponse is the answer to a schedule action: the card and, out of band, the
// section "Teams" whose preview of the seeding list shows the same start times.
type scheduleResponse struct {
	Schedule *scheduleData
	Teams    teamsData
}

// teamsResponse is the answer to an action on the section "Teams": the section and, out
// of band, the card "Zeitplan" (nil for highscore, which has no card).
type teamsResponse struct {
	Teams    teamsData
	Schedule *scheduleData
}

// OutOfBandSchedule returns the card marked for hx-swap-oob (nil without a card).
func (response teamsResponse) OutOfBandSchedule() *scheduleData {
	if response.Schedule == nil {
		return nil
	}
	outOfBand := *response.Schedule
	outOfBand.IsOutOfBand = true
	return &outOfBand
}

// newScheduleData builds the card: the current values, the breaks and – in the registration
// phase – the preview of the rounds, in the drawn state the table of the saved rounds
// (timeSlots; unused otherwise). nil for highscore (no rounds, no card). The preview plans
// the start without a draw, like the preview of the seeding list, from the teams that
// would take part.
func newScheduleData(event EventInfo, tournament Tournament, teams []Team, scheduledBreaks []ScheduledBreak,
	timeSlots TimeSlots, location *time.Location) *scheduleData {
	if tournament.Version.Format == competition.FormatHighscore {
		return nil
	}
	data := &scheduleData{Event: event, Tournament: tournament, TournamentURL: managementTournamentURL(event.ID, tournament.ID),
		IsEditable: tournament.IsInRegistration() || tournament.IsDrawn(), IsDrawn: tournament.IsDrawn(), TemplateRoundMinutes: tournament.Version.RoundMinutes,
		EventEndsAtLabel: web.FormatWeekdayTime(event.EndsAt, location),
		Values:           scheduleFormValues{ChangeoverMinutes: strconv.Itoa(tournament.ChangeoverMinutes)}}
	if tournament.RoundMinutesOverride != nil {
		data.Values.RoundMinutes = strconv.Itoa(*tournament.RoundMinutesOverride)
	}
	var breaks []competition.Break
	for _, scheduledBreak := range scheduledBreaks {
		breaks = append(breaks, competition.Break{StartsAt: scheduledBreak.StartsAt, EndsAt: scheduledBreak.EndsAt})
		name := scheduledBreak.Name
		if name == "" {
			name = messages.Text("tournaments.break_default_name")
		}
		periodLabel := web.FormatPeriod(scheduledBreak.StartsAt, scheduledBreak.EndsAt, location)
		data.Breaks = append(data.Breaks, scheduleBreakView{ID: scheduledBreak.ID, Name: name, PeriodLabel: periodLabel})
		data.Timeline = append(data.Timeline, scheduleTimelineItem{IsBreak: true, Label: name, TimeLabel: periodLabel,
			startsAtKey: scheduledBreak.StartsAt})
	}
	switch {
	case tournament.IsInRegistration():
		data.addRoundPreview(teams, breaks, location)
	case tournament.IsDrawn():
		data.addSavedRounds(timeSlots, location)
	default:
		data.Timeline = nil
	}
	return data
}

// addSavedRounds adds the saved rounds of a drawn tournament to the timeline, each with the
// value of its start field, next to the breaks.
func (data *scheduleData) addSavedRounds(timeSlots TimeSlots, location *time.Location) {
	lastTimeSlot := len(timeSlots.Starts)
	for timeSlot := 1; timeSlot <= lastTimeSlot; timeSlot++ {
		startsAt := timeSlots.Starts[timeSlot]
		isAfterEnd := startsAt.After(data.Event.EndsAt)
		data.HasLateRound = data.HasLateRound || isAfterEnd
		data.Timeline = append(data.Timeline, scheduleTimelineItem{
			Label:      timeSlots.nameOf(data.Tournament.Version.Format, timeSlot).String(),
			IsAfterEnd: isAfterEnd, TimeSlot: timeSlot, InputValue: web.FormatDateTimeLocal(startsAt, location), startsAtKey: startsAt})
	}
	slices.SortStableFunc(data.Timeline, func(first, second scheduleTimelineItem) int {
		return first.startsAtKey.Compare(second.startsAtKey)
	})
}

// applyEnteredTimeSlotStarts shows the starts as entered in the form (and the field errors
// next to them) instead of the saved ones.
func (data *scheduleData) applyEnteredTimeSlotStarts(entered map[int]string, fieldErrors map[string]string) {
	for timeSlot := range entered {
		isShown := false
		for _, item := range data.Timeline {
			isShown = isShown || item.TimeSlot == timeSlot
		}
		if message := fieldErrors[timeSlotStartField(timeSlot)]; !isShown && message != "" {
			data.TimeSlotsError = message
		}
	}
	for i := range data.Timeline {
		item := &data.Timeline[i]
		if item.TimeSlot == 0 {
			continue
		}
		if value, isEntered := entered[item.TimeSlot]; isEntered {
			item.InputValue = value
		}
		item.InputError = fieldErrors[timeSlotStartField(item.TimeSlot)]
	}
}

// addRoundPreview plans the start for the teams that would take part (complete, not
// disqualified – as Store.Start) and adds the rounds with their start times to the
// timeline. With too few teams the text of the start error is shown instead.
func (data *scheduleData) addRoundPreview(teams []Team, breaks []competition.Break, location *time.Location) {
	// 1. Teams that would take part, and whether that is enough
	var takingPartTeamIDs []int64
	for _, team := range teams {
		if team.IsComplete && !team.IsDisqualified {
			takingPartTeamIDs = append(takingPartTeamIDs, team.ID)
		}
	}
	slices.Sort(takingPartTeamIDs)
	version := data.Tournament.Version
	if err := checkStartTeamCount(version, len(takingPartTeamIDs)); err != nil {
		var userError *web.UserError
		if errors.As(translateError(err), &userError) {
			data.PreviewError = userError.Message
		}
		data.Timeline = nil
		return
	}

	// 2. Time slots of the plan: last one, end of the preliminary stage, third-place match
	plan := planStart(version, takingPartTeamIDs, nil, nil)
	lastTimeSlot, preliminaryTimeSlotCount, thirdPlaceTimeSlot := 0, 0, 0
	for _, match := range plan.Matches {
		lastTimeSlot = max(lastTimeSlot, match.TimeSlot)
		switch match.Stage {
		case competition.StageGroup, competition.StageSwiss:
			preliminaryTimeSlotCount = max(preliminaryTimeSlotCount, match.TimeSlot)
		case competition.StageThirdPlace:
			thirdPlaceTimeSlot = match.TimeSlot
		}
	}
	// The Swiss rounds after the first are drawn later; the names still count all of them
	if version.Format == competition.FormatSwiss {
		preliminaryTimeSlotCount = max(preliminaryTimeSlotCount, plan.SwissRoundCount)
	}

	// 3. Start times with the schedule of the tournament (the first round starts exactly at the
	//    start time, later ones follow round time, changeover time and breaks)
	for i, startsAt := range data.Tournament.Schedule(breaks).TimeSlotStarts(data.Tournament.StartsAt, lastTimeSlot) {
		isAfterEnd := startsAt.After(data.Event.EndsAt)
		data.HasLateRound = data.HasLateRound || isAfterEnd
		data.Timeline = append(data.Timeline, scheduleTimelineItem{
			Label:      timeSlotLabel(version.Format, i+1, lastTimeSlot, preliminaryTimeSlotCount, thirdPlaceTimeSlot),
			TimeLabel:  web.FormatWeekdayTime(startsAt, location),
			IsAfterEnd: isAfterEnd, startsAtKey: startsAt})
	}
	slices.SortStableFunc(data.Timeline, func(first, second scheduleTimelineItem) int {
		return first.startsAtKey.Compare(second.startsAtKey)
	})
}

// loadSchedule loads the card of the tournament from the database (nil for highscore).
func (h *Handler) loadSchedule(r *http.Request, event EventInfo, tournament Tournament) (*scheduleData, error) {
	if tournament.Version.Format == competition.FormatHighscore {
		return nil, nil
	}
	teams, err := h.service.ListTeams(r.Context(), tournament.ID)
	if err != nil {
		return nil, err
	}
	scheduledBreaks, err := h.service.ListScheduledBreaks(r.Context(), tournament.ID)
	if err != nil {
		return nil, err
	}
	var timeSlots TimeSlots
	if tournament.IsDrawn() {
		if timeSlots, err = h.service.GetTimeSlots(r.Context(), tournament.ID); err != nil {
			return nil, err
		}
	}
	return newScheduleData(event, tournament, teams, scheduledBreaks, timeSlots, h.location), nil
}

// ---------- Responses ----------

// translateScheduleError translates the errors of the schedule editor into messages and
// leaves the others to translateError.
func translateScheduleError(err error) error {
	if errors.Is(err, ErrScheduleNotAvailable) {
		return conflictError(messages.Text("tournaments.schedule_not_available"))
	}
	return translateError(err)
}

// respondWithSchedule answers a schedule action: after success (err nil) flash and redirect
// without HTMX and for a drawn tournament (the bracket, the round starts in the section
// "Turnierablauf" and the card all show the changed times, so the page reloads; with HTMX
// via HX-Redirect), otherwise toast, the card and – out of band – the section "Teams". Field
// errors (web.FieldErrors from the store) show the card with the input and the messages
// next to the fields: with HTMX as fragment with status 200 (HTMX does not swap 4xx),
// without the whole page with 422. All other errors go to render.Fail.
func (h *Handler) respondWithSchedule(w http.ResponseWriter, r *http.Request, event EventInfo, tournament Tournament,
	actionErr error, successMessage, errorForm string, values scheduleFormValues) {
	var fieldErrors web.FieldErrors
	isFieldError := errors.As(actionErr, &fieldErrors)
	if actionErr != nil && !isFieldError {
		h.render.Fail(w, r, translateScheduleError(actionErr))
		return
	}
	if actionErr == nil && (!web.IsHTMX(r) || tournament.IsDrawn()) {
		web.SetFlash(w, web.KindSuccess, successMessage)
		web.Redirect(w, r, managementTournamentURL(event.ID, tournament.ID))
		return
	}

	// Reload tournament and card, so that the response shows what is saved
	freshTournament, err := h.service.GetTournament(r.Context(), tournament.ID)
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	schedule, err := h.loadSchedule(r, event, freshTournament)
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	if isFieldError {
		schedule.Values, schedule.Errors, schedule.ErrorForm = mergeFormValues(schedule.Values, values, errorForm), fieldErrors, errorForm
		if errorForm == "time_slots" {
			schedule.applyEnteredTimeSlotStarts(values.TimeSlotStarts, fieldErrors)
		}
		if !web.IsHTMX(r) {
			h.renderEventManagementPageWithSchedule(w, r, http.StatusUnprocessableEntity, event, freshTournament, schedule)
			return
		}
		h.render.Partial(w, http.StatusOK, "admin_tournament_schedule", schedule)
		return
	}
	teams, err := h.loadTeams(r, freshTournament)
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	teams.IsOutOfBand = true
	web.Toast(w, web.KindSuccess, successMessage)
	h.render.Partial(w, http.StatusOK, "admin_tournament_schedule_response", scheduleResponse{Schedule: schedule, Teams: teams})
}

// mergeFormValues keeps the saved values of the form that was not submitted and takes the
// entered ones of the form errorForm ("settings", "break" or "time_slots", whose values
// the card shows from its rows).
func mergeFormValues(saved, entered scheduleFormValues, errorForm string) scheduleFormValues {
	switch errorForm {
	case "settings":
		saved.RoundMinutes, saved.ChangeoverMinutes = entered.RoundMinutes, entered.ChangeoverMinutes
	case "break":
		saved.BreakName, saved.BreakStartsAt, saved.BreakEndsAt = entered.BreakName, entered.BreakStartsAt, entered.BreakEndsAt
	}
	return saved
}

// renderEventManagementPageWithSchedule renders the whole tournament page (without HTMX) with
// the card as prepared by the caller (errors and input in it).
func (h *Handler) renderEventManagementPageWithSchedule(w http.ResponseWriter, r *http.Request, status int, event EventInfo,
	tournament Tournament, schedule *scheduleData) {
	h.renderTournamentPage(w, r, status, event, tournament, func(data *tournamentPageData) { data.Schedule = schedule })
}

// ---------- Handlers ----------

// saveScheduleSettings (POST /management/events/{id}/tournaments/{tid}/schedule/settings,
// fields round_minutes – empty = use the template's – and changeover_minutes) saves round
// time and changeover time. Invalid values: field errors (HTMX 200 with the card, otherwise
// the page with 422); tournament not found or of another event: 404; after the start,
// cancelled or highscore: 409. Success: toast and the card with the section "Teams"
// (HTMX) or flash and redirect.
func (h *Handler) saveScheduleSettings(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	values := scheduleFormValues{
		RoundMinutes:      strings.TrimSpace(r.PostFormValue("round_minutes")),
		ChangeoverMinutes: strings.TrimSpace(r.PostFormValue("changeover_minutes")),
	}
	input := ScheduleSettingsInput{IsRoundMinutesEntered: values.RoundMinutes != "", ChangeoverMinutes: web.ParseFormNumber(values.ChangeoverMinutes)}
	if input.IsRoundMinutesEntered {
		input.RoundMinutes = web.ParseFormNumber(values.RoundMinutes)
	}
	err := h.service.SaveScheduleSettings(r.Context(), tournament.ID, input, auth.CurrentUserFrom(r.Context()).ID)
	h.respondWithSchedule(w, r, event, tournament, err, messages.Text("tournaments.schedule_saved"), "settings", values)
}

// addBreak (POST /management/events/{id}/tournaments/{tid}/schedule/breaks, fields
// break_name, break_starts_at, break_ends_at) adds a break. Errors as saveScheduleSettings;
// field errors also for an overlap with another break and for the 11th break.
func (h *Handler) addBreak(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	values := scheduleFormValues{
		BreakName:     strings.TrimSpace(r.PostFormValue("break_name")),
		BreakStartsAt: strings.TrimSpace(r.PostFormValue("break_starts_at")),
		BreakEndsAt:   strings.TrimSpace(r.PostFormValue("break_ends_at")),
	}
	input := BreakInput{Name: values.BreakName, StartsAt: web.ParseDateTimeLocal(values.BreakStartsAt, h.location),
		EndsAt: web.ParseDateTimeLocal(values.BreakEndsAt, h.location)}
	err := h.service.AddBreak(r.Context(), tournament.ID, input, auth.CurrentUserFrom(r.Context()).ID)
	h.respondWithSchedule(w, r, event, tournament, err, messages.Text("tournaments.break_added"), "break", values)
}

// removeBreak (DELETE /management/events/{id}/tournaments/{tid}/schedule/breaks/{breakID})
// removes a break. A break of another tournament: 404; after the start, cancelled or
// highscore: 409. Response like saveScheduleSettings.
func (h *Handler) removeBreak(w http.ResponseWriter, r *http.Request) {
	event, tournament, breakID, found := h.loadTournamentWithPathID(w, r, "breakID", notFoundError(messages.Text("tournaments.break_not_found")))
	if !found {
		return
	}
	err := h.service.RemoveBreak(r.Context(), tournament.ID, breakID, auth.CurrentUserFrom(r.Context()).ID)
	h.respondWithSchedule(w, r, event, tournament, err, messages.Text("tournaments.break_removed"), "", scheduleFormValues{})
}

// saveTimeSlotStarts (POST /management/events/{id}/tournaments/{tid}/schedule/time-slots,
// fields starts_at_<timeSlot>, one per round) sets the start of every round of a drawn
// tournament. Unreadable, missing or unknown starts, a wrong order and starts outside the
// event: field errors in the card (HTMX 200, otherwise the page with 422, times unchanged);
// tournament not found or of another event: 404; registration phase, running, finished,
// cancelled or highscore: 409. Success: flash and reload of the page, because the bracket
// shows the new times (HX-Redirect with HTMX).
func (h *Handler) saveTimeSlotStarts(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	// 1. Read the fields; a form that cannot be parsed counts as empty and fails the check
	// of the store (every round needs a start)
	_ = r.ParseForm()
	input := ReadTimeSlotStartsInput(r.PostForm, h.location)

	// 2. Unreadable values stop a drawn tournament here; for any other status the store
	// answers with its status error first (409)
	var err error
	if tournament.IsDrawn() && len(input.FieldErrors) > 0 {
		err = web.FieldErrors(input.FieldErrors)
	} else {
		err = h.service.SaveTimeSlotStarts(r.Context(), tournament.ID, input.Starts, auth.CurrentUserFrom(r.Context()).ID)
	}
	h.respondWithSchedule(w, r, event, tournament, err, messages.Text("tournaments.time_slots_saved"), "time_slots",
		scheduleFormValues{TimeSlotStarts: input.Entered})
}
