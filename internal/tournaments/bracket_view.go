// The data of the tournament bracket (fragment tournament_bracket in partials/tournaments.html):
// sections, rounds and matches. The bracket is drawn from the same data in the management (with
// confirm and "Verwalten" per match) and on the public tournament page (without). Groups, the Swiss
// system and the placement are in stage_view.go, the texts for status and costs in display_labels.go.

package tournaments

import (
	"time"

	"respawn/internal/messages"
	"respawn/internal/tournaments/competition"
)

// ---------- Tournament bracket ----------

// Bracket feeds the fragment tournament_bracket: in group mode first the
// groups (GroupStage), in the Swiss system the table and rounds (SwissStage),
// then a section per stage of the bracket (single elimination: only the
// knockout bracket; double elimination: winners' bracket, losers' bracket, grand final;
// group mode and Swiss system: the knockout stage, once started), each with
// a column per round. IsAdmin switches on the organizers' actions (confirm
// report, link "Verwalten" to the match page, "K.-o.-Runde starten",
// "Nächste Runde auslosen"); the public bracket has none of them.
type Bracket struct {
	EventID      int64
	TournamentID int64
	CardTitle    string      // card heading: "Turnierbaum", "Gruppen und K.-o.-Runde", "Schweizer System" …
	GroupStage   *GroupStage // nil outside group mode
	SwissStage   *SwissStage // nil outside the Swiss system
	IsHighscore  bool        // highscore mode: no matches, the highscore list instead of the bracket
	// Highscore: highscore list (the handlers set it after newBracket, because it
	// needs the submissions – loadHighscoreStage); otherwise nil
	Highscore *HighscoreStage
	// placement (rank 1 to 3) of a finished tournament; empty while it
	// is running, and in highscore (there in HighscoreStage.Placements)
	Placements []PlacementView
	Sections   []BracketSection
	IsAdmin    bool
}

// playoffStartForm feeds the form "K.-o.-Runde starten" under the groups or the
// Swiss table (fragment admin_tournament_playoff_start).
type playoffStartForm struct {
	URL, ConfirmText, Hint string
}

// PlayoffStartForm returns the form "K.-o.-Runde starten" with the confirmation
// text and the hint of the stage.
func (bracket Bracket) PlayoffStartForm(confirmText, hint string) playoffStartForm {
	return playoffStartForm{URL: managementTournamentURL(bracket.EventID, bracket.TournamentID) + "/playoff",
		ConfirmText: confirmText, Hint: hint}
}

// RoundMatchList is a round as a list (fragment tournament_round_matches)
// with what the list needs from the bracket: addresses and IsAdmin.
type RoundMatchList struct {
	Round        BracketRound
	EventID      int64
	TournamentID int64
	IsAdmin      bool
}

// RoundMatchList wraps a round for the fragment tournament_round_matches
// – Go templates can only pass one value to a fragment.
func (bracket Bracket) RoundMatchList(round BracketRound) RoundMatchList {
	return RoundMatchList{Round: round, EventID: bracket.EventID, TournamentID: bracket.TournamentID, IsAdmin: bracket.IsAdmin}
}

// MatchActions feeds the fragment admin_tournament_match_actions: "Bestätigen" and "Verwalten"
// of the orga below a match. It is a fragment of its own in tournaments_admin.html, so that the
// bracket is a public fragment a theme may restyle while the orga's form stays locked
// (web/template_sets.go).
type MatchActions struct {
	EventID      int64
	TournamentID int64
	Match        BracketMatch
}

// MatchActions returns the orga's actions of a match of the bracket.
func (bracket Bracket) MatchActions(match BracketMatch) MatchActions {
	return MatchActions{EventID: bracket.EventID, TournamentID: bracket.TournamentID, Match: match}
}

// MatchActions returns the orga's actions of a match of the round.
func (list RoundMatchList) MatchActions(match BracketMatch) MatchActions {
	return MatchActions{EventID: list.EventID, TournamentID: list.TournamentID, Match: match}
}

// BracketSection is a stage of the bracket with heading (empty if there is only
// one stage) and its rounds.
type BracketSection struct {
	Stage      string
	Title      string
	RoundCount int
	Rounds     []BracketRound
}

// BracketRound is a column of the bracket with heading ("Halbfinale") and
// round start ("Sa 21.11., 14:45").
type BracketRound struct {
	Number        int
	Label         string
	StartsAtLabel string
	Matches       []BracketMatch
}

// BracketMatch is a match in the bracket with precomputed display values.
type BracketMatch struct {
	Match
	IsTeam1Winner bool
	IsTeam2Winner bool
	HasReport     bool // a team's report waits for the organizers
	CanEnterScore bool // two teams, no bye: result can be entered or corrected
}

// bracketStages are the stages that are drawn as a bracket, in the
// order of the sections, with heading. Groups and Swiss rounds
// show their own sections (tables).
var bracketStages = []string{
	competition.StageBracket,
	competition.StageWinners,
	competition.StageLosers,
	competition.StageGrandFinal,
	competition.StagePlayoff,
	// After the bracket, because the match counts in the ranking after the final
	competition.StageThirdPlace,
}

// stageTitle is the heading of a bracket section.
func stageTitle(stage string) string {
	switch stage {
	case competition.StageWinners:
		return messages.Text("tournaments.stage_winners")
	case competition.StageLosers:
		return messages.Text("tournaments.stage_losers")
	case competition.StageGrandFinal:
		return messages.Text("tournaments.stage_grand_final")
	case competition.StagePlayoff:
		return messages.Text("tournaments.stage_playoff")
	case competition.StageThirdPlace:
		return messages.Text("tournaments.stage_third_place")
	}
	return messages.Text("tournaments.stage_bracket")
}

// newBracket sorts the matches (by round and position, as ListMatches
// returns them) into columns per stage and computes headings, round start and
// placement. The start of a round comes from timeSlotStarts (from
// tournament_time_slots) via the time slot of its matches. Stages without
// matches are left out; if there is only one and no groups, its heading stays
// empty (the card is already called "Turnierbaum"). Without matches (before the start) the
// bracket is empty. teams (with group and draw number) is only needed by group mode for
// the tables; without teams the tables stay empty.
func newBracket(tournament Tournament, matches []Match, teams []Team, timeSlotStarts map[int]time.Time,
	location *time.Location) Bracket {
	bracket := Bracket{EventID: tournament.EventID, TournamentID: tournament.ID, CardTitle: messages.Text("tournaments.card_bracket")}
	switch tournament.Version.Format {
	case competition.FormatGroups:
		bracket.CardTitle = messages.Text("tournaments.card_groups")
		bracket.GroupStage = newGroupStage(tournament, matches, teams, timeSlotStarts, location)
	case competition.FormatSwiss:
		bracket.CardTitle = messages.Text("tournaments.card_swiss")
		if tournament.Version.PlayoffTeamCount > 0 {
			bracket.CardTitle = messages.Text("tournaments.card_swiss_playoff")
		}
		bracket.SwissStage = newSwissStage(tournament, matches, teams, timeSlotStarts, location)
	case competition.FormatHighscore:
		bracket.CardTitle, bracket.IsHighscore = messages.Text("tournaments.card_highscore"), true
	}
	for _, bracketStage := range bracketStages {
		section := newBracketSection(tournament, matches, bracketStage, timeSlotStarts, location)
		if len(section.Rounds) == 0 {
			continue
		}
		section.Title = stageTitle(bracketStage)
		bracket.Sections = append(bracket.Sections, section)
	}
	// With the third-place match there are two sections; the bracket then keeps its heading
	if len(bracket.Sections) == 1 && bracket.GroupStage == nil && bracket.SwissStage == nil {
		bracket.Sections[0].Title = ""
	}
	bracket.Placements = newPlacements(tournament, matches, bracket.SwissStage)
	return bracket
}

// newBracketMatch computes the display values of a match (winner, report, entry possible).
func newBracketMatch(match Match) BracketMatch {
	bracketMatch := BracketMatch{
		Match:         match,
		HasReport:     match.Status == competition.MatchReported,
		CanEnterScore: match.Status != competition.MatchBye && match.Team1 != nil && match.Team2 != nil,
	}
	if match.WinnerTeamID != nil {
		bracketMatch.IsTeam1Winner = match.Team1 != nil && match.Team1.ID == *match.WinnerTeamID
		bracketMatch.IsTeam2Winner = match.Team2 != nil && match.Team2.ID == *match.WinnerTeamID
	}
	return bracketMatch
}

// newBracketSection builds the section of a stage (see newBracket).
func newBracketSection(tournament Tournament, matches []Match, stage string, timeSlotStarts map[int]time.Time,
	location *time.Location) BracketSection {
	section := BracketSection{Stage: stage}
	var stageMatches []Match
	timeSlotOfRound := map[int]int{}
	for _, match := range matches {
		if match.Stage != stage {
			continue
		}
		stageMatches = append(stageMatches, match)
		section.RoundCount = max(section.RoundCount, match.Round)
		timeSlotOfRound[match.Round] = match.TimeSlot
	}
	section.Rounds = make([]BracketRound, section.RoundCount)
	for i := range section.Rounds {
		roundNumber := i + 1
		timeSlot := timeSlotOfRound[roundNumber]
		section.Rounds[i] = BracketRound{
			Number:        roundNumber,
			Label:         stageRoundLabel(stage, roundNumber, section.RoundCount),
			StartsAtLabel: formatTimeSlotStart(timeSlotStarts, timeSlot, location),
		}
	}
	for _, match := range stageMatches {
		round := &section.Rounds[match.Round-1]
		round.Matches = append(round.Matches, newBracketMatch(match))
	}
	return section
}
