// HTTP: control a whole tournament (/management/events/{id}/tournaments/{tid}/…):
// reschedule time slots, swap the pairings of the opening matches, draw the next
// Swiss round, start the knockout stage after the groups or Swiss rounds, reset and
// cancel (start and draw: admin_tournament_teams.go). All routes require management.access + tournaments.manage.
//
// The tools are on the tournament page in the section #tournament-control
// (fragment admin_tournament_control: card "Turnierablauf" and danger zone).
// Success: flash and redirect to the tournament page (with HTMX via HX-Redirect),
// because bracket, status and log change at the same time. Field errors: the
// section with the error on the failed form (HTMX 200, otherwise the whole
// page with 422).

package tournaments

import (
	"errors"
	"net/http"
	"strings"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/internal/tournaments/competition"
	"respawn/web"
)

// registerControlAdmin registers the routes of the tournament control (requireManage from Register).
func (h *Handler) registerControlAdmin(mux web.Router, requireManage func(http.HandlerFunc) http.HandlerFunc) {
	const tournamentPath = "/management/events/{id}/tournaments/{tid}"
	mux.HandleFunc("POST "+tournamentPath+"/schedule", requireManage(h.shiftSchedule))
	mux.HandleFunc("POST "+tournamentPath+"/swap", requireManage(h.swapTeams))
	mux.HandleFunc("POST "+tournamentPath+"/swiss-rounds", requireManage(h.drawNextSwissRound))
	mux.HandleFunc("POST "+tournamentPath+"/playoff", requireManage(h.startPlayoff))
	mux.HandleFunc("POST "+tournamentPath+"/reset", requireManage(h.resetTournament))
	mux.HandleFunc("POST "+tournamentPath+"/cancellation", requireManage(h.cancelTournament))
}

// ---------- Data for the templates ----------

// controlData feeds the section #tournament-control (fragment admin_tournament_control).
type controlData struct {
	Event          EventInfo
	Tournament     Tournament
	TournamentURL  string           // the forms post to TournamentURL + "/…"
	TimeSlots      []timeSlotOption // choice "ab Runde" (time slot) with the current start
	SwappableTeams []SwappableTeam  // choice "Paarungen tauschen"

	Values    controlFormValues
	Errors    map[string]string
	ErrorForm string // schedule, swap, reset, cancellation (empty = none)

	SubmissionsEndLabel string // highscore only: current end of submissions ("So 11.08., 14:00")
}

// timeSlotOption is a time slot in the choice of "Zeitplan verschieben".
type timeSlotOption struct {
	TimeSlot int
	Label    string // "Halbfinale – Sa 21.11., 14:00"
}

// controlFormValues are the form values of the section as entered.
type controlFormValues struct {
	FromTimeSlot, ShiftMinutes string
	FirstTeamID, SecondTeamID  string
	Reason                     string
	AreTokensRefunded          bool
}

// IsStarted reports whether the tournament is running or over (reset and cancel in the
// danger zone).
func (data controlData) IsStarted() bool {
	return data.Tournament.HasStarted()
}

// IsDrawn reports whether the bracket is drawn but the tournament not started: the danger
// zone then offers "Auslosung zurücknehmen" instead of reset and cancel.
func (data controlData) IsDrawn() bool {
	return data.Tournament.IsDrawn()
}

// HasBracket reports whether there is a bracket to work on (drawn, running or over):
// the card "Turnierablauf" with "Zeitplan verschieben" and "Paarungen tauschen".
func (data controlData) HasBracket() bool {
	return data.IsDrawn() || data.IsStarted()
}

// IsHighscore reports whether the tournament runs in highscore mode: then there is
// only "Endzeit verschieben", and the danger zone speaks of submissions.
func (data controlData) IsHighscore() bool {
	return data.Tournament.Version.Format == competition.FormatHighscore
}

// CanSwap reports whether "Paarungen tauschen" has anything to choose: the tournament is drawn
// or running and at least two teams are in swappable matches.
func (data controlData) CanSwap() bool {
	return (data.Tournament.Status == StatusRunning || data.IsDrawn()) && len(data.SwappableTeams) >= 2
}

// ReasonField returns the field "Begründung" of the form form (reset,
// cancellation; newReasonField).
func (data controlData) ReasonField(form string) reasonFieldData {
	return newReasonField(form, data.ErrorForm, data.Values.Reason, data.Errors)
}

// shiftMinutesField feeds the field "Minuten" of "Zeitplan verschieben" resp.
// "Endzeit verschieben" (fragment admin_tournament_shift_minutes).
type shiftMinutesField struct {
	Value, Error, Hint string
}

// ShiftMinutesField returns the field "Minuten" with the hint of the form –
// input and error only if "schedule" has just failed.
func (data controlData) ShiftMinutesField(hint string) shiftMinutesField {
	field := shiftMinutesField{Hint: hint}
	if data.ErrorForm == "schedule" {
		field.Value, field.Error = data.Values.ShiftMinutes, data.Errors["shift_minutes"]
	}
	return field
}

// ---------- Loading and responding ----------

// loadControl loads the time slots and swappable teams for the section.
func (h *Handler) loadControl(r *http.Request, event EventInfo, tournament Tournament) (controlData, error) {
	data := controlData{Event: event, Tournament: tournament, TournamentURL: managementTournamentURL(event.ID, tournament.ID)}
	if !data.HasBracket() {
		return data, nil
	}
	// Highscore has neither rounds nor pairings – only the end counts
	if data.IsHighscore() {
		data.SubmissionsEndLabel = submissionsEndLabel(tournament, h.location)
		return data, nil
	}
	timeSlots, err := h.service.GetTimeSlots(r.Context(), tournament.ID)
	if err != nil {
		return controlData{}, err
	}
	for timeSlot := 1; timeSlot <= len(timeSlots.Starts); timeSlot++ {
		data.TimeSlots = append(data.TimeSlots, timeSlotOption{TimeSlot: timeSlot,
			Label: messages.TextWith("tournaments.time_slot_option", map[string]any{
				"Name":   timeSlots.nameOf(tournament.Version.Format, timeSlot).String(),
				"Starts": web.FormatWeekdayTime(timeSlots.Starts[timeSlot], h.location)})})
	}
	if data.SwappableTeams, err = h.service.ListSwappableTeams(r.Context(), tournament.ID); err != nil {
		return controlData{}, err
	}
	return data, nil
}

// respondWithControlFieldError shows the section with the error on field field
// of the form form and the input: with HTMX only the fragment (200), otherwise
// the whole tournament page with 422.
func (h *Handler) respondWithControlFieldError(w http.ResponseWriter, r *http.Request, event EventInfo, tournament Tournament,
	form string, values controlFormValues, field, message string) {
	prepare := func(data *controlData) {
		data.ErrorForm, data.Values, data.Errors = form, values, map[string]string{field: message}
	}
	if web.IsHTMX(r) {
		data, err := h.loadControl(r, event, tournament)
		if err != nil {
			h.render.Fail(w, r, translateError(err))
			return
		}
		prepare(&data)
		h.render.Partial(w, http.StatusOK, "admin_tournament_control", data)
		return
	}
	h.renderTournamentPage(w, r, http.StatusUnprocessableEntity, event, tournament, func(data *tournamentPageData) {
		prepare(&data.Control)
	})
}

// respondWithControlSuccess reports success via a flash and reloads the tournament page.
func respondWithControlSuccess(w http.ResponseWriter, r *http.Request, event EventInfo, tournament Tournament, message string) {
	web.SetFlash(w, web.KindSuccess, message)
	web.Redirect(w, r, managementTournamentURL(event.ID, tournament.ID))
}

// ---------- Tools ----------

// shiftSchedule (POST …/{tid}/schedule, fields from_time_slot, shift_minutes)
// moves the starts of the time slots from the chosen one on (in the UI
// "Runde"); for highscore the end of submissions (from_time_slot does not count
// there). Invalid input, unknown time slot, times outside the
// event or an end in the past → field error; registration phase or
// cancelled → 409 (a drawn tournament may be shifted).
func (h *Handler) shiftSchedule(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	// 1. Read and validate input
	values := controlFormValues{FromTimeSlot: strings.TrimSpace(r.PostFormValue("from_time_slot")),
		ShiftMinutes: strings.TrimSpace(r.PostFormValue("shift_minutes"))}
	// Highscore has no rounds – what is moved is the end of submissions,
	// the choice "ab Runde" does not exist there
	isHighscore := tournament.Version.Format == competition.FormatHighscore
	if isHighscore {
		values.FromTimeSlot = "1"
	}
	input := ScheduleShiftInput{FromTimeSlot: web.ParseFormNumber(values.FromTimeSlot), ShiftMinutes: web.ParseFormNumber(values.ShiftMinutes)}
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		field := "from_time_slot"
		if _, isShiftWrong := fieldErrors["shift_minutes"]; isShiftWrong {
			field = "shift_minutes"
		}
		h.respondWithControlFieldError(w, r, event, tournament, "schedule", values, field, fieldErrors[field])
		return
	}

	// 2. Move; the store checks time slot and period
	err := h.service.ShiftSchedule(r.Context(), tournament.ID, *input.FromTimeSlot, *input.ShiftMinutes, auth.CurrentUserFrom(r.Context()).ID)
	switch {
	case errors.Is(err, ErrTimeSlotNotFound):
		h.respondWithControlFieldError(w, r, event, tournament, "schedule", values, "from_time_slot", messages.Text("tournaments.schedule_time_slot_not_found"))
	case errors.Is(err, ErrStartOutsideEvent):
		h.respondWithControlFieldError(w, r, event, tournament, "schedule", values, "shift_minutes", messages.Text("tournaments.schedule_outside_event"))
	case errors.Is(err, ErrScheduleOrderReversed):
		h.respondWithControlFieldError(w, r, event, tournament, "schedule", values, "shift_minutes", messages.Text("tournaments.schedule_order_reversed"))
	case errors.Is(err, ErrSubmissionsEndOutsideEvent):
		h.respondWithControlFieldError(w, r, event, tournament, "schedule", values, "shift_minutes", messages.Text("tournaments.submissions_end_outside_event"))
	case errors.Is(err, ErrSubmissionsEndInPast):
		h.respondWithControlFieldError(w, r, event, tournament, "schedule", values, "shift_minutes", messages.Text("tournaments.submissions_end_in_past"))
	case err != nil:
		h.render.Fail(w, r, translateError(err))
	case isHighscore:
		respondWithControlSuccess(w, r, event, tournament, messages.Text("tournaments.submissions_end_shifted"))
	default:
		respondWithControlSuccess(w, r, event, tournament, messages.Text("tournaments.schedule_shifted"))
	}
}

// swapTeams (POST …/{tid}/swap, fields first_team_id, second_team_id) swaps
// two teams between opening matches (in single elimination the first round), also in the drawn
// phase. Missing or identical choice → field error; not swappable, not drawn or running, or
// cancelled → 409; team
// not in the bracket → 404.
func (h *Handler) swapTeams(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	values := controlFormValues{FirstTeamID: r.PostFormValue("first_team_id"), SecondTeamID: r.PostFormValue("second_team_id")}
	firstTeamID, secondTeamID := parsePositiveID(values.FirstTeamID), parsePositiveID(values.SecondTeamID)
	switch {
	case firstTeamID == 0:
		h.respondWithControlFieldError(w, r, event, tournament, "swap", values, "first_team_id", messages.Text("tournaments.team_required"))
		return
	case secondTeamID == 0:
		h.respondWithControlFieldError(w, r, event, tournament, "swap", values, "second_team_id", messages.Text("tournaments.team_required"))
		return
	case firstTeamID == secondTeamID:
		h.respondWithControlFieldError(w, r, event, tournament, "swap", values, "second_team_id", messages.Text("tournaments.teams_must_differ"))
		return
	}
	if err := h.service.SwapTeams(r.Context(), tournament.ID, firstTeamID, secondTeamID, auth.CurrentUserFrom(r.Context()).ID); err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	respondWithControlSuccess(w, r, event, tournament, messages.Text("tournaments.pairings_swapped"))
}

// drawNextSwissRound (POST …/{tid}/swiss-rounds, button "Nächste Runde
// auslosen" under the Swiss table) draws the next Swiss round according to
// the table. Current round not yet decided, all rounds
// drawn, other mode, registration phase or cancelled → 409. Success: flash
// and redirect to the tournament page (rounds, schedule and log change).
func (h *Handler) drawNextSwissRound(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	err := h.service.DrawNextSwissRound(r.Context(), tournament.ID, auth.CurrentUserFrom(r.Context()).ID)
	switch {
	case errors.Is(err, ErrStageNotFinished):
		// translateError speaks of the knockout stage – here it is about the current round
		h.render.Fail(w, r, &web.UserError{Status: http.StatusConflict,
			Message: messages.Text("tournaments.swiss_round_not_finished")})
	case err != nil:
		h.render.Fail(w, r, translateError(err))
	default:
		respondWithControlSuccess(w, r, event, tournament, messages.Text("tournaments.swiss_round_drawn"))
	}
}

// startPlayoff (POST …/{tid}/playoff, button "K.-o.-Runde starten" under the
// groups or the Swiss table) starts the knockout stage: evaluate the tables,
// seed, create the bracket. Group stage not yet decided, already
// started, mode without its own knockout stage, registration phase or cancelled →
// 409. Success: flash and redirect to the tournament page (bracket, schedule and
// log change).
func (h *Handler) startPlayoff(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	err := h.service.StartPlayoff(r.Context(), tournament.ID, auth.CurrentUserFrom(r.Context()).ID)
	if errors.Is(err, ErrStageNotFinished) && tournament.Version.Format == competition.FormatSwiss {
		// translateError names the group matches – in the Swiss system the rounds
		h.render.Fail(w, r, &web.UserError{Status: http.StatusConflict,
			Message: messages.Text("tournaments.playoff_needs_swiss_rounds")})
		return
	}
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	respondWithControlSuccess(w, r, event, tournament, messages.Text("tournaments.playoff_started"))
}

// resetTournament (POST …/{tid}/reset, field reason) discards the bracket; the
// tournament is back in the registration phase (teams stay). In the drawn phase this is
// "Auslosung zurücknehmen" (own message and log entry). Reason too long →
// field error; registration phase or cancelled → 409.
func (h *Handler) resetTournament(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	values := controlFormValues{Reason: r.PostFormValue("reason")}
	err := h.service.ResetTournament(r.Context(), tournament.ID, values.Reason, auth.CurrentUserFrom(r.Context()).ID)
	fieldErrors := textFieldErrors(err)
	switch {
	case fieldErrors != nil:
		h.respondWithControlFieldError(w, r, event, tournament, "reset", values, "reason", fieldErrors["reason"])
	case err != nil:
		h.render.Fail(w, r, translateError(err))
	case tournament.IsDrawn():
		respondWithControlSuccess(w, r, event, tournament, messages.Text("tournaments.draw_withdrawn"))
	default:
		respondWithControlSuccess(w, r, event, tournament, messages.Text("tournaments.reset_done"))
	}
}

// cancelTournament (POST …/{tid}/cancellation, fields are_tokens_refunded,
// reason) cancels the tournament, on request with a refund of all tokens. Reason too
// long → field error; registration phase or already cancelled → 409.
func (h *Handler) cancelTournament(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	values := controlFormValues{Reason: r.PostFormValue("reason"), AreTokensRefunded: r.PostFormValue("are_tokens_refunded") == "true"}
	err := h.service.CancelTournament(r.Context(), tournament.ID, values.AreTokensRefunded, values.Reason, auth.CurrentUserFrom(r.Context()).ID)
	fieldErrors := textFieldErrors(err)
	switch {
	case fieldErrors != nil:
		h.respondWithControlFieldError(w, r, event, tournament, "cancellation", values, "reason", fieldErrors["reason"])
	case err != nil:
		h.render.Fail(w, r, translateError(err))
	default:
		message := messages.Text("tournaments.cancelled")
		if values.AreTokensRefunded {
			message = messages.Text("tournaments.cancelled_refunded")
		}
		respondWithControlSuccess(w, r, event, tournament, message)
	}
}
