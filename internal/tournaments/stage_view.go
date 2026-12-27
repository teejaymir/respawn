// The parts of the bracket display that are more than rounds of matches (Bracket in bracket_view.go):
// the groups with table and matches, the table and rounds of the Swiss system, and the placement of a
// finished tournament. The tables use the same calculation as the draw (competition.ComputeStandings).

package tournaments

import (
	"time"

	"respawn/internal/messages"
	"respawn/internal/tournaments/competition"
)

// ---------- Groups and Swiss system ----------

// SwissStage holds the table and rounds of a tournament in the Swiss system.
type SwissStage struct {
	Rows             []SwissStandingRow
	Rounds           []BracketRound
	RoundCount       int // number of rounds fixed at the start
	PlayoffTeamCount int // teams of the knockout stage after that, 0 = final table only
	IsPlayoffStarted bool

	CanDrawNextRound bool   // running, current round decided, rounds still left
	NextRoundNumber  int    // number of the next round (for the button)
	DrawConfirmText  string // text for hx-confirm when drawing
	CanStartPlayoff  bool   // running, all rounds decided, knockout stage configured and not yet started
	// text for hx-confirm when starting the knockout stage
	PlayoffConfirmText string
}

// SwissStandingRow is a row of the Swiss table with name and marker.
type SwissStandingRow struct {
	competition.StandingRow
	Label       string
	IsAdvancing bool // knockout place (at this standing)
}

// GroupStage holds the groups of a tournament in group mode.
type GroupStage struct {
	Groups             []GroupView
	AdvancingPerGroup  int
	IsPlayoffStarted   bool
	CanStartPlayoff    bool   // running, all group matches decided, knockout stage not yet started
	PlayoffConfirmText string // text for hx-confirm when starting the knockout stage
}

// GroupView is a group: table and matches per round (like the columns of the
// bracket, only shown as a list).
type GroupView struct {
	Number int
	Letter string // "A"
	Rows   []GroupStandingRow
	Rounds []BracketRound
}

// GroupStandingRow is a row of the group table with name and marker.
type GroupStandingRow struct {
	competition.StandingRow
	Label       string
	IsAdvancing bool // advances to the knockout stage (at this standing)
}

// newGroupStage builds the groups: per group the table (competition.ComputeStandings as
// in the draw, qualifiers marked) and the matches per round. Groups
// follow from the matches; the teams of a group from team.GroupNumber.
func newGroupStage(tournament Tournament, matches []Match, teams []Team, timeSlotStarts map[int]time.Time,
	location *time.Location) *GroupStage {
	stage := &GroupStage{AdvancingPerGroup: tournament.Version.AdvancingPerGroup}
	isEveryGroupMatchDecided := true
	for _, match := range matches {
		switch {
		case match.Stage == competition.StagePlayoff:
			stage.IsPlayoffStarted = true
		case match.Stage == competition.StageGroup:
			if match.Status != competition.MatchConfirmed && match.Status != competition.MatchWalkover {
				isEveryGroupMatchDecided = false
			}
			for len(stage.Groups) < match.GroupNumber {
				groupNumber := len(stage.Groups) + 1
				stage.Groups = append(stage.Groups, GroupView{Number: groupNumber, Letter: GroupLetter(groupNumber)})
			}
		}
	}
	stage.CanStartPlayoff = tournament.Status == StatusRunning && len(stage.Groups) > 0 &&
		isEveryGroupMatchDecided && !stage.IsPlayoffStarted
	stage.PlayoffConfirmText = messages.Text("tournaments.confirm_playoff_groups")

	for i := range stage.Groups {
		group := &stage.Groups[i]
		// 1. Matches per round (list, no links)
		var groupMatches []competition.StandingsMatch
		for _, match := range matches {
			if match.Stage != competition.StageGroup || match.GroupNumber != group.Number {
				continue
			}
			for len(group.Rounds) < match.Round {
				roundNumber := len(group.Rounds) + 1
				group.Rounds = append(group.Rounds, BracketRound{Number: roundNumber, Label: messages.TextWith("tournaments.round_number", roundNumber),
					StartsAtLabel: formatTimeSlotStart(timeSlotStarts, match.TimeSlot, location)})
			}
			round := &group.Rounds[match.Round-1]
			round.Matches = append(round.Matches, newBracketMatch(match))
			groupMatches = append(groupMatches, competition.StandingsMatch{Team1ID: teamIDOf(match.Team1), Team2ID: teamIDOf(match.Team2),
				Score1: match.Score1, Score2: match.Score2, WinnerTeamID: match.WinnerTeamID, Status: match.Status})
		}

		// 2. Table
		var teamIDs []int64
		seeds, disqualifiedTeamIDs, labels := map[int64]int{}, map[int64]bool{}, map[int64]string{}
		for _, team := range teams {
			if team.GroupNumber == group.Number {
				teamIDs = append(teamIDs, team.ID)
				seeds[team.ID], disqualifiedTeamIDs[team.ID], labels[team.ID] = team.Seed, team.IsDisqualified, team.Label()
			}
		}
		advancingCount := 0
		for _, row := range competition.ComputeStandings(groupMatches, teamIDs, seeds, disqualifiedTeamIDs, competition.StandingsGroup) {
			isAdvancing := !row.IsDisqualified && advancingCount < stage.AdvancingPerGroup
			if isAdvancing {
				advancingCount++
			}
			group.Rows = append(group.Rows, GroupStandingRow{StandingRow: row, Label: labels[row.TeamID], IsAdvancing: isAdvancing})
		}
	}
	return stage
}

// newSwissStage builds the table and rounds of the Swiss system: the table as
// in the draw and seeding (competition.ComputeStandings, mode swiss) over all teams with
// a draw number, the matches per round as a list. Marked are the knockout places (the
// best PlayoffTeamCount, not disqualified) (without a knockout stage, the placement
// of the card shows the first three of the final table). What the buttons may do matches the
// checks of DrawNextSwissRound and StartPlayoff (the server checks again).
func newSwissStage(tournament Tournament, matches []Match, teams []Team, timeSlotStarts map[int]time.Time,
	location *time.Location) *SwissStage {
	stage := &SwissStage{RoundCount: tournament.SwissRoundCount, PlayoffTeamCount: tournament.Version.PlayoffTeamCount}

	// 1. Matches per round (list, no links) and status of the rounds
	var swissMatches []competition.StandingsMatch
	isRoundDecided := map[int]bool{}
	for _, match := range matches {
		if match.Stage == competition.StagePlayoff {
			stage.IsPlayoffStarted = true
		}
		if match.Stage != competition.StageSwiss {
			continue
		}
		for len(stage.Rounds) < match.Round {
			roundNumber := len(stage.Rounds) + 1
			stage.Rounds = append(stage.Rounds, BracketRound{Number: roundNumber,
				Label: stageRoundLabel(competition.StageSwiss, roundNumber, stage.RoundCount), StartsAtLabel: formatTimeSlotStart(timeSlotStarts, match.TimeSlot, location)})
			isRoundDecided[roundNumber] = true
		}
		round := &stage.Rounds[match.Round-1]
		round.Matches = append(round.Matches, newBracketMatch(match))
		switch match.Status {
		case competition.MatchConfirmed, competition.MatchWalkover, competition.MatchBye:
		default:
			isRoundDecided[match.Round] = false
		}
		swissMatches = append(swissMatches, competition.StandingsMatch{Team1ID: teamIDOf(match.Team1), Team2ID: teamIDOf(match.Team2),
			Score1: match.Score1, Score2: match.Score2, WinnerTeamID: match.WinnerTeamID, Status: match.Status})
	}
	currentRound := len(stage.Rounds)
	isCurrentRoundDecided := currentRound > 0 && isRoundDecided[currentRound]
	isRunning := tournament.Status == StatusRunning
	stage.CanDrawNextRound = isRunning && isCurrentRoundDecided && currentRound < stage.RoundCount
	stage.NextRoundNumber = currentRound + 1
	stage.DrawConfirmText = messages.TextWith("tournaments.confirm_draw_swiss_round", stage.NextRoundNumber)
	isFinalTable := isCurrentRoundDecided && currentRound >= stage.RoundCount
	stage.CanStartPlayoff = isRunning && isFinalTable && stage.PlayoffTeamCount > 0 && !stage.IsPlayoffStarted
	stage.PlayoffConfirmText = messages.TextWith("tournaments.confirm_playoff_swiss", stage.PlayoffTeamCount)

	// 2. Table over all teams with a draw number (present at the start)
	var teamIDs []int64
	seeds, disqualifiedTeamIDs, labels := map[int64]int{}, map[int64]bool{}, map[int64]string{}
	for _, team := range teams {
		if team.Seed > 0 {
			teamIDs = append(teamIDs, team.ID)
			seeds[team.ID], disqualifiedTeamIDs[team.ID], labels[team.ID] = team.Seed, team.IsDisqualified, team.Label()
		}
	}
	advancingCount := 0
	for _, row := range competition.ComputeStandings(swissMatches, teamIDs, seeds, disqualifiedTeamIDs, competition.StandingsSwiss) {
		isAdvancing := false
		switch {
		case stage.PlayoffTeamCount > 0:
			isAdvancing = !row.IsDisqualified && advancingCount < stage.PlayoffTeamCount
			if isAdvancing {
				advancingCount++
			}
		}
		stage.Rows = append(stage.Rows, SwissStandingRow{StandingRow: row, Label: labels[row.TeamID], IsAdvancing: isAdvancing})
	}
	return stage
}

// teamIDOf returns the ID of a team in the match (nil for an empty slot).
func teamIDOf(team *TeamRef) *int64 {
	if team == nil {
		return nil
	}
	return &team.ID
}

// ---------- Placement ----------

// maxPlacementRank is the last rank that is shown (the podium).
const maxPlacementRank = 3

// PlacementView is a rank in the final result with the team's name.
type PlacementView struct {
	Rank           int
	Label          string
	IsDisqualified bool
}

// newPlacements returns the placement of a finished tournament, otherwise nil.
// Knockout brackets (also the knockout stage after groups and the Swiss system) and
// double elimination are evaluated by the bracket engine; the Swiss system without a
// knockout stage takes the first three of the final table. Highscore sets its
// placement itself (newHighscoreStage).
func newPlacements(tournament Tournament, matches []Match, swissStage *SwissStage) []PlacementView {
	if tournament.Status != StatusFinished {
		return nil
	}
	if swissStage != nil && swissStage.PlayoffTeamCount == 0 {
		var placements []PlacementView
		for _, row := range swissStage.Rows {
			if row.Rank > maxPlacementRank {
				break
			}
			placements = append(placements, PlacementView{Rank: row.Rank, Label: row.Label, IsDisqualified: row.IsDisqualified})
		}
		return placements
	}
	if len(matches) == 0 {
		return nil
	}
	// The engine only returns team IDs; names and disqualification are on the teams of the matches
	teamRefs := map[int64]*TeamRef{}
	var disqualifiedTeamIDs []int64
	engineMatches := make([]competition.Match, 0, len(matches))
	for _, match := range matches {
		for _, team := range []*TeamRef{match.Team1, match.Team2} {
			if team != nil {
				teamRefs[team.ID] = team
				if team.IsDisqualified {
					disqualifiedTeamIDs = append(disqualifiedTeamIDs, team.ID)
				}
			}
		}
		engineMatches = append(engineMatches, competition.Match{ID: match.ID, Stage: match.Stage, GroupNumber: match.GroupNumber,
			Round: match.Round, Position: match.Position, TimeSlot: match.TimeSlot,
			WinnerNext: match.WinnerNext, LoserNext: match.LoserNext,
			Team1ID: teamIDOf(match.Team1), Team2ID: teamIDOf(match.Team2), WinnerID: match.WinnerTeamID,
			Score1: match.Score1, Score2: match.Score2, Status: match.Status})
	}
	state := competition.NewState(engineMatches, disqualifiedTeamIDs, tournament.Version.AllowsDraws)
	var placements []PlacementView
	for _, placement := range state.Placements() {
		if team, found := teamRefs[placement.TeamID]; found {
			placements = append(placements, PlacementView{Rank: placement.Rank, Label: team.Label, IsDisqualified: team.IsDisqualified})
		}
	}
	return placements
}
