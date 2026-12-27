// Inputs from the forms (templates, tournaments, results) and their
// check before the store saves them.

package tournaments

import (
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"respawn/internal/markdown"
	"respawn/internal/messages"
	"respawn/internal/textcheck"
	"respawn/internal/tournaments/competition"
	"respawn/web"
)

// ---------- Inputs ----------

// Limits of the inputs (like the checks in migration 0012_tournaments).
const (
	maxNameLength      = 100
	minTeamSize        = 1
	maxTeamSize        = 10
	minRoundMinutes    = 5
	maxRoundMinutes    = 600
	minMaxTeams        = 2
	maxMaxTeams        = 256
	maxTokenCost       = 100
	maxScore           = 999
	maxTeamNameLength  = 40
	maxMatchTextLength = 300 // note of a match and reason in the log (like migration 0012_tournaments)
	// maxRulesLength limits the rules of a template in characters (message
	// common.text_too_long, like news and articles). Every change stores a new,
	// immutable version and the public tournament page renders them on each call.
	maxRulesLength = 100_000
)

// Limits of the mode parameters (like the checks in migration 0012_tournaments).
const (
	minGroupSize         = 3
	maxGroupSize         = 8
	minAdvancingPerGroup = 1
	maxAdvancingPerGroup = 4
	maxSwissRoundCount   = 10
	minPlayoffTeamCount  = 2
	maxPlayoffTeamCount  = 64
	minSubmissionMinutes = 5    // highscore
	maxSubmissionMinutes = 4320 // 3 days – a whole LAN weekend
)

// TemplateInput are the form values of a template (nil = field missing or
// invalid). The mode parameters only count for the mode that uses them;
// FormatSettings() is saved, with default values for all others.
type TemplateInput struct {
	Name, Rules             string
	TeamSize                *int
	RoundMinutes            *int
	Format                  string
	AllowsDraws             bool
	IsThirdPlaceBeforeFinal bool
	GroupSize               *int
	AdvancingPerGroup       *int
	SwissRoundCount         *int
	PlayoffTeamCount        *int
	ScoreKind               string
	SubmissionMinutes       *int
}

// FormatSettings returns mode and parameters for saving (input checked).
// Parameters that the mode does not use get the default values – the
// form also sends hidden fields, and so versions stay
// comparable (saving without a change creates no new version).
func (input TemplateInput) FormatSettings() FormatSettings {
	settings := DefaultFormatSettings()
	settings.Format = input.Format
	switch input.Format {
	case competition.FormatSingleElimination:
		settings.IsThirdPlaceBeforeFinal = input.IsThirdPlaceBeforeFinal
	case competition.FormatGroups:
		settings.IsThirdPlaceBeforeFinal = input.IsThirdPlaceBeforeFinal
		settings.AllowsDraws = input.AllowsDraws
		settings.GroupSize, settings.AdvancingPerGroup = *input.GroupSize, *input.AdvancingPerGroup
	case competition.FormatSwiss:
		settings.AllowsDraws = input.AllowsDraws
		settings.SwissRoundCount, settings.PlayoffTeamCount = *input.SwissRoundCount, *input.PlayoffTeamCount
		// Without a knockout stage there is no third-place match; false keeps versions comparable
		settings.IsThirdPlaceBeforeFinal = input.IsThirdPlaceBeforeFinal && settings.PlayoffTeamCount > 0
	case competition.FormatHighscore:
		settings.ScoreKind, settings.SubmissionMinutes = input.ScoreKind, *input.SubmissionMinutes
	}
	return settings
}

// Validate returns error messages per form field (name, rules, team_size,
// round_minutes, format and the parameters of the chosen mode: group_size,
// advancing_per_group resp. swiss_round_count, playoff_team_count resp.
// score_kind, submission_minutes); empty
// means valid. Name and rules are expected to be trimmed beforehand.
func (input TemplateInput) Validate() map[string]string {
	fieldErrors := map[string]string{}
	validateName(fieldErrors, input.Name)
	switch {
	case strings.TrimSpace(input.Rules) == "":
		fieldErrors["rules"] = messages.Text("tournaments.rules_required")
	case utf8.RuneCountInString(input.Rules) > maxRulesLength:
		fieldErrors["rules"] = messages.Text("common.text_too_long")
	case !textcheck.IsStorable(input.Rules):
		fieldErrors["rules"] = invalidCharactersMessage
	case markdown.CheckLimits(input.Rules) != nil:
		fieldErrors["rules"] = messages.Text("common.text_too_complex")
	}
	if input.TeamSize == nil || *input.TeamSize < minTeamSize || *input.TeamSize > maxTeamSize {
		fieldErrors["team_size"] = messages.Text("tournaments.team_size_range")
	}
	if input.RoundMinutes == nil || *input.RoundMinutes < minRoundMinutes || *input.RoundMinutes > maxRoundMinutes {
		fieldErrors["round_minutes"] = messages.Text("tournaments.round_minutes_range")
	}
	isBetween := func(value *int, minimum, maximum int) bool {
		return value != nil && *value >= minimum && *value <= maximum
	}
	switch input.Format {
	case competition.FormatSingleElimination, competition.FormatDoubleElimination:
	case competition.FormatGroups:
		if !isBetween(input.GroupSize, minGroupSize, maxGroupSize) {
			fieldErrors["group_size"] = messages.Text("tournaments.group_size_range")
		} else if !isBetween(input.AdvancingPerGroup, minAdvancingPerGroup, maxAdvancingPerGroup) ||
			*input.AdvancingPerGroup >= *input.GroupSize {
			fieldErrors["advancing_per_group"] = messages.Text("tournaments.advancing_per_group_range")
		}
	case competition.FormatSwiss:
		if !isBetween(input.SwissRoundCount, 0, maxSwissRoundCount) {
			fieldErrors["swiss_round_count"] = messages.Text("tournaments.swiss_round_count_range")
		}
		if input.PlayoffTeamCount == nil || (*input.PlayoffTeamCount != 0 &&
			!isBetween(input.PlayoffTeamCount, minPlayoffTeamCount, maxPlayoffTeamCount)) {
			fieldErrors["playoff_team_count"] = messages.Text("tournaments.playoff_team_count_range")
		}
	case competition.FormatHighscore:
		if input.ScoreKind != competition.ScoreKindPoints && input.ScoreKind != competition.ScoreKindTime {
			fieldErrors["score_kind"] = messages.Text("tournaments.score_kind_required")
		}
		if !isBetween(input.SubmissionMinutes, minSubmissionMinutes, maxSubmissionMinutes) {
			fieldErrors["submission_minutes"] = messages.Text("tournaments.submission_minutes_range")
		}
	default:
		fieldErrors["format"] = messages.Text("tournaments.format_required")
	}
	return fieldErrors
}

// TournamentInput are the form values of a tournament. Whether the start time lies in the
// event is checked by the store with the event data.
type TournamentInput struct {
	TemplateVersionID int64
	Name              string
	StartsAt          *time.Time
	MaxTeams          *int
	TokenCost         *int
}

// Validate returns error messages per form field (template_version_id, name,
// starts_at, max_teams, token_cost); empty means valid.
func (input TournamentInput) Validate() map[string]string {
	fieldErrors := map[string]string{}
	if input.TemplateVersionID <= 0 {
		fieldErrors["template_version_id"] = messages.Text("tournaments.template_version_required")
	}
	validateName(fieldErrors, input.Name)
	if input.StartsAt == nil {
		fieldErrors["starts_at"] = messages.Text("tournaments.starts_at_required")
	}
	if input.MaxTeams == nil || *input.MaxTeams < minMaxTeams || *input.MaxTeams > maxMaxTeams {
		fieldErrors["max_teams"] = messages.Text("tournaments.max_teams_range")
	}
	if input.TokenCost == nil || *input.TokenCost < 0 || *input.TokenCost > maxTokenCost {
		fieldErrors["token_cost"] = messages.Text("tournaments.token_cost_range")
	}
	return fieldErrors
}

// validateName checks the name of a template or tournament (one line of 1–100 characters).
func validateName(fieldErrors map[string]string, name string) {
	switch {
	case strings.TrimSpace(name) == "":
		fieldErrors["name"] = messages.Text("tournaments.name_required")
	case utf8.RuneCountInString(name) > maxNameLength:
		fieldErrors["name"] = messages.Text("tournaments.name_too_long")
	case !textcheck.IsLine(name):
		fieldErrors["name"] = invalidCharactersMessage
	}
}

// ScoreInput are the points of a match (Score1 for team 1, Score2 for team 2).
type ScoreInput struct {
	Score1, Score2 *int
}

// Validate returns error messages per form field (score1, score2): whole
// numbers 0–999, draws only with allowsDraw (competition.CanEndInDraw of the match);
// empty means valid.
func (input ScoreInput) Validate(allowsDraw bool) map[string]string {
	fieldErrors := map[string]string{}
	if input.Score1 == nil || *input.Score1 < 0 || *input.Score1 > maxScore {
		fieldErrors["score1"] = messages.Text("tournaments.score_range")
	}
	if input.Score2 == nil || *input.Score2 < 0 || *input.Score2 > maxScore {
		fieldErrors["score2"] = messages.Text("tournaments.score_range")
	}
	if len(fieldErrors) == 0 && *input.Score1 == *input.Score2 && !allowsDraw {
		fieldErrors["score2"] = messages.Text("tournaments.no_draw_allowed")
	}
	return fieldErrors
}

// ScheduleShiftInput are the form values of "Zeitplan verschieben": from
// which time slot and by how many minutes (negative = earlier). Whether the
// time slot exists and whether the times lie in the event is checked by the store.
type ScheduleShiftInput struct {
	FromTimeSlot *int
	ShiftMinutes *int
}

// Limits when moving the schedule (in minutes, in both directions).
const maxShiftMinutes = 600

// Validate returns error messages per form field (from_time_slot,
// shift_minutes); empty means valid.
func (input ScheduleShiftInput) Validate() map[string]string {
	fieldErrors := map[string]string{}
	if input.FromTimeSlot == nil || *input.FromTimeSlot < 1 {
		fieldErrors["from_time_slot"] = messages.Text("tournaments.time_slot_required")
	}
	if input.ShiftMinutes == nil || *input.ShiftMinutes == 0 ||
		*input.ShiftMinutes < -maxShiftMinutes || *input.ShiftMinutes > maxShiftMinutes {
		fieldErrors["shift_minutes"] = messages.Text("tournaments.shift_minutes_range")
	}
	return fieldErrors
}

// ---------- Schedule ----------

// Limits of the schedule inputs (like the checks in migration 0037_tournament_schedule).
const (
	minChangeoverMinutes = 0
	maxChangeoverMinutes = 120
	maxBreakNameLength   = 60
	maxBreakDuration     = 24 * time.Hour
	// maxBreakCount limits the breaks of one tournament; the store checks it under the lock.
	maxBreakCount = 10
	// maxTimeSlotFieldCount limits how many starts_at_<n> fields of the round times form
	// are read, so a forged form cannot make the server parse an unbounded number of them
	// (a tournament has far fewer rounds than this).
	maxTimeSlotFieldCount = 256
)

// ScheduleSettingsInput are the form values of the card "Zeitplan": the round time of the
// tournament and the changeover time between two rounds (nil = missing or invalid).
// An empty round time field means "use the template's value" (IsRoundMinutesEntered
// false); a filled but invalid one is IsRoundMinutesEntered with a nil RoundMinutes.
type ScheduleSettingsInput struct {
	IsRoundMinutesEntered bool
	RoundMinutes          *int
	ChangeoverMinutes     *int
}

// RoundMinutesOverride returns the round time to save: nil when the field was left empty
// (the tournament then follows its template version). Call after Validate.
func (input ScheduleSettingsInput) RoundMinutesOverride() *int {
	if !input.IsRoundMinutesEntered {
		return nil
	}
	return input.RoundMinutes
}

// Validate returns error messages per form field (round_minutes: 5–600 or empty,
// changeover_minutes: 0–120); empty means valid.
func (input ScheduleSettingsInput) Validate() map[string]string {
	fieldErrors := map[string]string{}
	if input.IsRoundMinutesEntered &&
		(input.RoundMinutes == nil || *input.RoundMinutes < minRoundMinutes || *input.RoundMinutes > maxRoundMinutes) {
		fieldErrors["round_minutes"] = messages.Text("tournaments.round_minutes_range")
	}
	if input.ChangeoverMinutes == nil || *input.ChangeoverMinutes < minChangeoverMinutes || *input.ChangeoverMinutes > maxChangeoverMinutes {
		fieldErrors["changeover_minutes"] = messages.Text("tournaments.changeover_minutes_range")
	}
	return fieldErrors
}

// BreakInput are the form values of "Pause hinzufügen": a name (optional) and the period in
// which no round may run (nil = missing or unreadable).
type BreakInput struct {
	Name             string
	StartsAt, EndsAt *time.Time
}

// Validate returns error messages per form field (break_name, break_starts_at,
// break_ends_at); empty means valid. The break must end after it begins, last at most
// 24 hours and lie within the period of the event. Overlap with other breaks and the
// number of breaks are checked by the store.
func (input BreakInput) Validate(event EventInfo) map[string]string {
	fieldErrors := map[string]string{}
	if utf8.RuneCountInString(input.Name) > maxBreakNameLength {
		fieldErrors["break_name"] = messages.TextWith("tournaments.break_name_too_long", maxBreakNameLength)
	} else if !textcheck.IsLine(input.Name) {
		fieldErrors["break_name"] = invalidCharactersMessage
	}
	if input.StartsAt == nil {
		fieldErrors["break_starts_at"] = messages.Text("tournaments.break_starts_at_required")
	}
	if input.EndsAt == nil {
		fieldErrors["break_ends_at"] = messages.Text("tournaments.break_ends_at_required")
	}
	if input.StartsAt == nil || input.EndsAt == nil {
		return fieldErrors
	}
	switch {
	case !input.EndsAt.After(*input.StartsAt):
		fieldErrors["break_ends_at"] = messages.Text("tournaments.break_ends_before_start")
	case input.EndsAt.Sub(*input.StartsAt) > maxBreakDuration:
		fieldErrors["break_ends_at"] = messages.Text("tournaments.break_too_long")
	}
	if input.StartsAt.Before(event.StartsAt) || input.StartsAt.After(event.EndsAt) {
		fieldErrors["break_starts_at"] = messages.Text("tournaments.break_outside_event")
	}
	if _, isEndError := fieldErrors["break_ends_at"]; !isEndError && (input.EndsAt.Before(event.StartsAt) || input.EndsAt.After(event.EndsAt)) {
		fieldErrors["break_ends_at"] = messages.Text("tournaments.break_outside_event")
	}
	return fieldErrors
}

// TimeSlotStartsInput are the form values of "Rundenzeiten speichern": one start per
// round in the fields starts_at_<timeSlot>.
type TimeSlotStartsInput struct {
	// Entered are the values as typed per time slot, so invalid input reappears unchanged.
	Entered map[int]string
	// Starts are the readable starts per time slot.
	Starts map[int]time.Time
	// FieldErrors hold a message per field (starts_at_<timeSlot>) whose value is empty
	// or unreadable; empty means all given fields were readable.
	FieldErrors map[string]string
}

// ReadTimeSlotStartsInput reads the fields starts_at_<timeSlot> of the form (the values
// are datetime-local in the time zone location). At most maxTimeSlotFieldCount fields
// are read; fields with another name or a number that is not a positive whole number
// are ignored. Whether every round has a start and the order are checked by the store.
func ReadTimeSlotStartsInput(form map[string][]string, location *time.Location) TimeSlotStartsInput {
	input := TimeSlotStartsInput{Entered: map[int]string{}, Starts: map[int]time.Time{}, FieldErrors: map[string]string{}}
	for name, values := range form {
		numberText, hasPrefix := strings.CutPrefix(name, "starts_at_")
		timeSlot, err := strconv.Atoi(numberText)
		if !hasPrefix || err != nil || timeSlot < 1 || timeSlot > maxTimeSlotFieldCount || len(values) == 0 {
			continue
		}
		entered := strings.TrimSpace(values[0])
		input.Entered[timeSlot] = entered
		if startsAt := web.ParseDateTimeLocal(entered, location); startsAt != nil {
			input.Starts[timeSlot] = *startsAt
		} else {
			input.FieldErrors[timeSlotStartField(timeSlot)] = messages.Text("tournaments.time_slot_starts_at_invalid")
		}
	}
	return input
}

// HighscoreInput are the form values of "Wert einreichen" resp. "Wert
// eintragen": the value as entered (points or time, see
// competition.ParseScoreValue) and an optional note (e.g. a link to the proof).
type HighscoreInput struct {
	Score string
	Note  string
}

// parse reads value and trimmed note for the scoring kind, with error messages per form field (score, note); value and
// note only count if there are none.
func (input HighscoreInput) parse(kind string) (value int64, note string, fieldErrors web.FieldErrors) {
	fieldErrors = web.FieldErrors{}
	value, err := competition.ParseScoreValue(kind, input.Score)
	if err != nil {
		fieldErrors["score"] = scoreValueErrorMessage(err)
	}
	note = strings.TrimSpace(input.Note)
	if utf8.RuneCountInString(note) > maxMatchTextLength {
		fieldErrors["note"] = noteTooLongMessage
	} else if !textcheck.IsLine(note) {
		fieldErrors["note"] = invalidCharactersMessage
	}
	return value, note, fieldErrors
}

// parseForTeam is parse for "Wert eintragen", where the orga also chooses the team: teamID 0 = none chosen (team_id).
func (input HighscoreInput) parseForTeam(kind string, teamID int64) (value int64, note string, fieldErrors web.FieldErrors) {
	value, note, fieldErrors = input.parse(kind)
	if teamID == 0 {
		fieldErrors["team_id"] = messages.Text("tournaments.team_required")
	}
	return value, note, fieldErrors
}

// scoreValueErrorMessage translates an error of competition.ParseScoreValue
// into the message for the form field.
func scoreValueErrorMessage(err error) string {
	switch {
	case errors.Is(err, competition.ErrValueMissing):
		return messages.Text("tournaments.score_missing")
	case errors.Is(err, competition.ErrTimeColonParts):
		return messages.TextWith("tournaments.score_time_colon_parts", web.CurrentSeparators())
	case errors.Is(err, competition.ErrTimeTooLong):
		return messages.Text("tournaments.score_time_too_long")
	case errors.Is(err, competition.ErrPointsFormat):
		return messages.TextWith("tournaments.score_points_format", web.CurrentSeparators())
	case errors.Is(err, competition.ErrPointsTooHigh):
		return messages.Text("tournaments.score_points_too_high")
	}
	return messages.TextWith("tournaments.score_time_format", web.CurrentSeparators())
}

// normalizeTeamName trims a team name and checks it: 1–40 characters (ErrInvalidTeamName), none of them
// invisible (ErrTeamNameCharacters) – the name would otherwise look like that of another team.
func normalizeTeamName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > maxTeamNameLength {
		return "", ErrInvalidTeamName
	}
	if !textcheck.IsName(name) {
		return "", ErrTeamNameCharacters
	}
	return name, nil
}

// normalizeMatchNote trims the note of a match and checks it (several lines, empty = delete the
// note); ErrNoteTooLong for more than 300 characters, ErrNoteCharacters if it cannot be stored.
func normalizeMatchNote(note string) (string, error) {
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > maxMatchTextLength {
		return "", ErrNoteTooLong
	}
	if !textcheck.IsStorable(note) {
		return "", ErrNoteCharacters
	}
	return note, nil
}

// normalizeReason trims the reason of an action (one line, optional) and checks it;
// ErrReasonTooLong for more than 300 characters, ErrReasonCharacters for control characters.
func normalizeReason(reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if utf8.RuneCountInString(reason) > maxMatchTextLength {
		return "", ErrReasonTooLong
	}
	if !textcheck.IsLine(reason) {
		return "", ErrReasonCharacters
	}
	return reason, nil
}
