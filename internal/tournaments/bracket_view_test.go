// Tests of the bracket display: section headings and finding a match for the match page.

package tournaments

import (
	"testing"
	"time"

	"respawn/internal/tournaments/competition"
)

// TestNewBracketSectionTitles checks that a single knockout bracket has no
// section heading and that the third-place match adds a second, titled section.
func TestNewBracketSectionTitles(t *testing.T) {
	alpha, beta := testTeamRef(1, false), testTeamRef(2, false)
	tournament := Tournament{Status: StatusRunning, Version: TemplateVersion{FormatSettings: FormatSettings{Format: competition.FormatSingleElimination}}}
	finalOnly := []Match{decidedMatch(1, competition.StageBracket, 0, 1, alpha, beta)}
	bracket := newBracket(tournament, finalOnly, nil, nil, time.UTC)
	if len(bracket.Sections) != 1 || bracket.Sections[0].Title != "" {
		t.Errorf("one stage: sections %+v, want one without title", bracket.Sections)
	}
	withThirdPlace := append(finalOnly, Match{ID: 2, Stage: competition.StageThirdPlace, Round: 1, Status: competition.MatchPending})
	bracket = newBracket(tournament, withThirdPlace, nil, nil, time.UTC)
	if len(bracket.Sections) != 2 || bracket.Sections[0].Title != stageTitle(competition.StageBracket) ||
		bracket.Sections[1].Title != stageTitle(competition.StageThirdPlace) {
		t.Errorf("with third-place match: sections %+v, want two with titles", bracket.Sections)
	}
}

// TestFindBracketMatch checks that matches are found in the bracket and in the
// groups (with the number of rounds of their list), and others are not.
func TestFindBracketMatch(t *testing.T) {
	alpha, beta := testTeamRef(1, false), testTeamRef(2, false)
	bracket := Bracket{
		Sections: []BracketSection{{Rounds: []BracketRound{
			{Number: 1, StartsAtLabel: "Sa 14:00", Matches: []BracketMatch{{Match: Match{ID: 5}}}},
			{Number: 2, StartsAtLabel: "Sa 15:00", Matches: []BracketMatch{{Match: Match{ID: 6}}}},
		}}},
		GroupStage: &GroupStage{Groups: []GroupView{{Number: 1, Rounds: []BracketRound{
			{Number: 1, StartsAtLabel: "Sa 12:00", Matches: []BracketMatch{newBracketMatch(decidedMatch(1, competition.StageGroup, 1, 1, alpha, beta))}},
		}}}},
	}
	place, isInBracket := findBracketMatch(bracket, 6)
	if !isInBracket || place.RoundStartsAtLabel != "Sa 15:00" || place.RoundCount != 2 {
		t.Errorf("match 6: %+v, %v; want round start Sa 15:00 of 2 rounds", place, isInBracket)
	}
	place, isInBracket = findBracketMatch(bracket, 1)
	if !isInBracket || place.RoundCount != 1 || !place.Match.IsTeam1Winner {
		t.Errorf("group match 1: %+v, %v; want found in a group with one round", place, isInBracket)
	}
	if _, isInBracket := findBracketMatch(bracket, 99); isInBracket {
		t.Error("match 99 is not in the bracket")
	}
}
