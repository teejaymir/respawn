// The section with the tools of a match (fragment admin_tournament_match_tools): its data and how it is loaded. The
// routes that render and change it are in admin_matches.go.

package tournaments

import (
	"fmt"
	"net/http"
	"strconv"

	"respawn/internal/tournaments/competition"
)

// ---------- Data for the templates ----------

// matchPageData feeds the page management_tournament_match.
type matchPageData struct {
	BackURL    string // tournament page in the admin
	Tournament Tournament
	MatchLabel string // "Halbfinale · Spiel 2"
	Tools      matchToolsData
}

// matchToolsData feeds the section of the match page that the forms reload
// (fragment admin_tournament_match_tools): header with teams, status and
// result, the tools and the log of the match.
type matchToolsData struct {
	Tournament         Tournament
	Match              BracketMatch
	MatchLabel         string
	RoundStartsAtLabel string
	MatchURL           string // address of the match page; the forms post to MatchURL + "/…"

	IsDecided      bool // decided or walkover: "Korrigieren" instead of "Eintragen"
	CanEnterScore  bool // enter/correct the result and award a walkover
	CanResetResult bool // decided or reported (not a bye)
	// Group stage and Swiss system: the knockout stage has already started –
	// corrections to group or Swiss matches then only change the
	// table (note on the match page).
	IsPlayoffStarted bool
	// Swiss system: after this match's round, another round is already drawn –
	// a correction no longer changes its pairings.
	IsNextSwissRoundDrawn bool

	Values    matchFormValues
	Errors    map[string]string
	ErrorForm string // form to which Values/Errors belong: score, walkover, reset, note (empty = none)

	FollowUpReset *followUpResetPrompt // follow-up prompt instead of the tools; nil = none
	Log           logData
}

// matchFormValues are the form values of the match page as entered.
type matchFormValues struct {
	Score1, Score2, WinnerTeamID, Reason, Note string
	ShownTeams                                 []hiddenField // team1_id and team2_id as sent; a missing one stays missing
}

// followUpResetPrompt is the prompt "Dadurch werden zurückgesetzt: …":
// the form repeats the input as hidden fields and sends it again with
// one reset_match_id per named match to ActionURL.
type followUpResetPrompt struct {
	ActionURL    string
	MatchLabels  []string
	HiddenFields []hiddenField
}

// newFollowUpResetPrompt builds the prompt for the form form ("score", "walkover" or "reset"). It repeats the teams that
// were sent, not those of now: the orga decided for the pairing it saw.
func newFollowUpResetPrompt(matchURL, form string, values matchFormValues, followUps []FollowUpMatch) *followUpResetPrompt {
	prompt := &followUpResetPrompt{ActionURL: matchURL + "/" + form}
	switch form {
	case "score":
		prompt.HiddenFields = []hiddenField{{"score1", values.Score1}, {"score2", values.Score2}}
	case "walkover":
		prompt.HiddenFields = []hiddenField{{"winner_team_id", values.WinnerTeamID}}
	}
	prompt.HiddenFields = append(prompt.HiddenFields, hiddenField{"reason", values.Reason})
	prompt.HiddenFields = append(prompt.HiddenFields, values.ShownTeams...)
	for _, followUp := range followUps {
		prompt.MatchLabels = append(prompt.MatchLabels, followUp.Label)
		prompt.HiddenFields = append(prompt.HiddenFields, hiddenField{"reset_match_id", strconv.FormatInt(followUp.ID, 10)})
	}
	return prompt
}

// hiddenField is a hidden form field (fragment admin_tournament_hidden_fields).
type hiddenField struct {
	Name, Value string
}

// teamFields returns the pairing of the match as hidden fields: every form that changes a match sends along which teams
// its page showed.
func teamFields(match BracketMatch) []hiddenField {
	idOf := func(team *TeamRef) string {
		if team == nil {
			return "" // slot still empty
		}
		return strconv.FormatInt(team.ID, 10)
	}
	return []hiddenField{{"team1_id", idOf(match.Team1)}, {"team2_id", idOf(match.Team2)}}
}

// ShownReport returns the hidden fields of "Bestätigen": the report and the pairing as shown, so that only what the orga
// has seen is confirmed.
func (actions MatchActions) ShownReport() []hiddenField {
	fields := teamFields(actions.Match)
	if actions.Match.Score1 != nil && actions.Match.Score2 != nil {
		fields = append(fields, hiddenField{"score1", strconv.Itoa(*actions.Match.Score1)}, hiddenField{"score2", strconv.Itoa(*actions.Match.Score2)})
	}
	return fields
}

// reasonFieldData feeds the field "Begründung" of a tool (fragment
// admin_tournament_match_reason); Form makes the ID of the field unique.
type reasonFieldData struct {
	Form, Value, Error string
}

// newReasonField builds the field "Begründung" of the form form – input and
// error only if this form is errorForm, the one that has just failed. Shared by
// match page, team page and tournament control.
func newReasonField(form, errorForm, reason string, fieldErrors map[string]string) reasonFieldData {
	field := reasonFieldData{Form: form}
	if errorForm == form {
		field.Value, field.Error = reason, fieldErrors["reason"]
	}
	return field
}

// ReasonField returns the field "Begründung" of the form form (newReasonField).
func (data matchToolsData) ReasonField(form string) reasonFieldData {
	return newReasonField(form, data.ErrorForm, data.Values.Reason, data.Errors)
}

// ShownTeams returns the hidden team fields of the form form. The form that has just failed keeps the ones it sent:
// fresh ones would let input for the old pairing through on the next try.
func (data matchToolsData) ShownTeams(form string) []hiddenField {
	if data.ErrorForm == form {
		return data.Values.ShownTeams
	}
	return teamFields(data.Match)
}

// WinnerChoices returns the teams to choose from when awarding a walkover (both
// slots, empty ones left out).
func (data matchToolsData) WinnerChoices() []*TeamRef {
	var choices []*TeamRef
	for _, team := range []*TeamRef{data.Match.Team1, data.Match.Team2} {
		if team != nil {
			choices = append(choices, team)
		}
	}
	return choices
}

// ---------- Loading ----------

// managementMatchURL is the address of the match page in the admin.
func managementMatchURL(eventID, tournamentID, matchID int64) string {
	return fmt.Sprintf("%s/matches/%d", managementTournamentURL(eventID, tournamentID), matchID)
}

// bracketMatchPlace is a match as found in the bracket: with the start of its
// round and the number of rounds of its stage (or group), for "Halbfinale · Spiel 2".
type bracketMatchPlace struct {
	Match              BracketMatch
	RoundStartsAtLabel string
	RoundCount         int
}

// findBracketMatch looks up the match matchID in all sections, groups and Swiss
// rounds of the bracket; false if it is not in it (another tournament).
func findBracketMatch(bracket Bracket, matchID int64) (bracketMatchPlace, bool) {
	var roundLists [][]BracketRound
	for _, section := range bracket.Sections {
		roundLists = append(roundLists, section.Rounds)
	}
	if bracket.GroupStage != nil {
		for _, group := range bracket.GroupStage.Groups {
			roundLists = append(roundLists, group.Rounds)
		}
	}
	if bracket.SwissStage != nil {
		roundLists = append(roundLists, bracket.SwissStage.Rounds)
	}
	for _, rounds := range roundLists {
		for _, round := range rounds {
			for _, match := range round.Matches {
				if match.ID == matchID {
					return bracketMatchPlace{Match: match, RoundStartsAtLabel: round.StartsAtLabel, RoundCount: len(rounds)}, true
				}
			}
		}
	}
	return bracketMatchPlace{}, false
}

// loadMatchTools loads everything for the section of the match page afresh – tournament
// (status may have just changed), match from the bracket, start of the round
// and log of the match – and fills the forms with the current values.
func (h *Handler) loadMatchTools(r *http.Request, event EventInfo, tournamentID, matchID int64) (matchToolsData, error) {
	// 1. Tournament and bracket
	tournament, err := h.service.GetTournament(r.Context(), tournamentID)
	if err != nil {
		return matchToolsData{}, err
	}
	// The match page does not need the tables – so without teams
	bracket, _, err := h.buildBracket(r, tournament, nil, false)
	if err != nil {
		return matchToolsData{}, err
	}
	place, isInBracket := findBracketMatch(bracket, matchID)
	if !isInBracket {
		return matchToolsData{}, ErrMatchNotFound
	}
	data := matchToolsData{Tournament: tournament, MatchURL: managementMatchURL(event.ID, tournament.ID, matchID),
		Match: place.Match, RoundStartsAtLabel: place.RoundStartsAtLabel}
	roundCount := place.RoundCount
	if bracket.GroupStage != nil {
		data.IsPlayoffStarted = bracket.GroupStage.IsPlayoffStarted
	}
	if bracket.SwissStage != nil {
		data.IsPlayoffStarted = bracket.SwissStage.IsPlayoffStarted
		data.IsNextSwissRoundDrawn = data.Match.Stage == competition.StageSwiss && data.Match.Round < len(bracket.SwissStage.Rounds)
	}

	// 2. What is possible – cancelled and drawn tournaments (nothing to play yet) only show a notice
	match := data.Match
	data.MatchLabel = matchLabel(match.Stage, match.GroupNumber, match.Round, match.Position, roundCount)
	data.IsDecided = match.Status == competition.MatchConfirmed || match.Status == competition.MatchWalkover
	data.CanEnterScore = match.CanEnterScore && tournament.HasStarted()
	data.CanResetResult = (data.IsDecided || match.Status == competition.MatchReported) && !tournament.IsCancelled()

	// 3. Pre-fill the forms: points (also reported ones – entering takes them over then) and note
	if match.Score1 != nil && match.Score2 != nil {
		data.Values.Score1, data.Values.Score2 = strconv.Itoa(*match.Score1), strconv.Itoa(*match.Score2)
	}
	data.Values.Note = match.Note

	// 4. Log of this match
	logEntries, hasMoreLogEntries, err := h.service.ListLogEntriesOfMatch(r.Context(), tournament.ID, matchID)
	if err != nil {
		return matchToolsData{}, err
	}
	data.Log = newLogData(logEntries, hasMoreLogEntries, h.location)
	return data, nil
}
