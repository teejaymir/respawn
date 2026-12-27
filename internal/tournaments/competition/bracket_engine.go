// Bracket engine: the orga's interventions in the matches of a running tournament as
// pure logic in memory, without database – entering and
// correcting results, walkovers, resetting, disqualifying and swapping the pairings
// of the entry matches.
//
// The engine does not calculate paths from round and position: every match carries
// references to where its winner (WinnerNext) and its loser (LoserNext) go.
// The plan generators (plans.go) set them up (single elimination: (r, p) →
// (r+1, p/2); the losers of the semi-finals go to the third-place match, stage
// third_place). This way the same logic applies to every mode – knockout bracket,
// losers' bracket, groups – without a special rule for the third-place match.
// There are two special rules for double elimination:
// automatic byes for slots that never receive a team
// (refreshAutomaticBye) and the bracket reset in the grand final
// (advanceGrandFinal). Group matches and Swiss rounds have no references –
// there only the standings count (standings.go); they have their own rules for
// disqualifying (all open matches by walkover) and for swapping (teams
// between groups or in the running Swiss round).
//
// Interplay with the store (package tournaments): it loads all matches of a
// tournament under the tournament lock into a State (NewState), applies exactly
// one operation and then saves only ChangedMatches. If the operation would reset
// follow-up matches with a result (ResetMatches) and the orga has not yet confirmed
// that, the store rolls back the transaction and asks. This way the whole rule logic
// (passing teams on, emptying follow-up matches, automatic walkover)
// sits in one place and can be tested without a database.

package competition

import (
	"sort"
	"time"
)

// ---------- Data model ----------

// SlotRef points to a slot in a follow-up match: match ID and slot
// (1 = team 1, 2 = team 2) – in the store the columns winner_next_… and loser_next_….
type SlotRef struct {
	MatchID int64
	Slot    int
}

// Match is a match in the memory of the engine – the same fields as the row
// in tournament_matches (without the note). Stage, round, time slot and
// references are not changed by any operation. Which matches an operation has
// changed is remembered by the State (ChangedMatches), not by the match.
type Match struct {
	ID                         int64
	Stage                      string // Stage… constant
	GroupNumber                int    // group (1 = A) or 0
	Round, Position            int    // round from 1 per stage, position 0-based
	TimeSlot                   int    // time slot from 1
	WinnerNext, LoserNext      *SlotRef
	Team1ID, Team2ID, WinnerID *int64
	Score1, Score2             *int
	Status                     string // Match… constant
	ReportedByUserID           *int64
	ReportedAt                 *time.Time
}

// State is all matches of a tournament including the disqualifications. The matches
// belong to the State: it copied them when created, and only its
// operations change them – the caller only reads them.
type State struct {
	allowsDraws     bool           // template allows draws (only group and Swiss matches)
	matches         []*Match       // sorted by time slot, stage, group, round, position
	disqualified    map[int64]bool // team ID → disqualified
	changedMatchIDs map[int64]bool // matches changed by the operation → to be saved
	resetMatches    []*Match       // follow-up matches reset by the operation (query, log)
}

// stageOrder sets the order of the stages within a time slot (for lists and the log;
// the logic does not depend on it).
var stageOrder = map[string]int{StageGroup: 1, StageSwiss: 2, StageBracket: 3, StageWinners: 4,
	StageLosers: 5, StageGrandFinal: 6, StagePlayoff: 7, StageThirdPlace: 8}

// NewState builds the state from the loaded matches, the IDs of the
// disqualified teams and the permission for draws. The matches
// are copied and sorted (time slot, stage, group, round, position).
func NewState(matches []Match, disqualifiedTeamIDs []int64, allowsDraws bool) *State {
	state := &State{allowsDraws: allowsDraws, disqualified: map[int64]bool{}, changedMatchIDs: map[int64]bool{}}
	for i := range matches {
		state.matches = append(state.matches, copyMatch(&matches[i]))
	}
	sort.Slice(state.matches, func(i, j int) bool {
		first, second := state.matches[i], state.matches[j]
		switch {
		case first.TimeSlot != second.TimeSlot:
			return first.TimeSlot < second.TimeSlot
		case first.Stage != second.Stage:
			return stageOrder[first.Stage] < stageOrder[second.Stage]
		case first.GroupNumber != second.GroupNumber:
			return first.GroupNumber < second.GroupNumber
		case first.Round != second.Round:
			return first.Round < second.Round
		}
		return first.Position < second.Position
	})
	for _, teamID := range disqualifiedTeamIDs {
		state.disqualified[teamID] = true
	}
	return state
}

// NewStateFromPlan turns planned matches into a state of the engine, as
// Store.Start does after the insert: IDs consecutive in the order of the plan
// from 1, the references (indices) become these IDs. Used by the preview of the
// start (tournaments/admin_seeding.go) – there the automatic byes of double
// elimination are resolved in memory exactly as after the real start – and by the
// tests. Without disqualified teams and without draws: a fresh plan has no results.
func NewStateFromPlan(plannedMatches []PlannedMatch) *State {
	matches := make([]Match, len(plannedMatches))
	toSlotRef := func(planned *PlannedSlotRef) *SlotRef {
		if planned == nil {
			return nil
		}
		return &SlotRef{MatchID: int64(planned.MatchIndex + 1), Slot: planned.Slot}
	}
	for i, planned := range plannedMatches {
		matches[i] = Match{ID: int64(i + 1), Stage: planned.Stage, GroupNumber: planned.GroupNumber,
			Round: planned.Round, Position: planned.Position, TimeSlot: planned.TimeSlot,
			WinnerNext: toSlotRef(planned.WinnerNext), LoserNext: toSlotRef(planned.LoserNext),
			Team1ID: copyPointer(planned.Team1ID), Team2ID: copyPointer(planned.Team2ID),
			WinnerID: copyPointer(planned.WinnerTeamID), Status: planned.Status}
	}
	return NewState(matches, nil, false)
}

// ---------- Queries ----------

// Matches returns all matches in the order of the state (time slot,
// stage, group, round, position) – for reading; only the operations change them.
func (state *State) Matches() []*Match {
	return state.matches
}

// MatchByID returns the match with the ID or nil. A linear search is enough: a
// tournament has at most a few hundred matches.
func (state *State) MatchByID(id int64) *Match {
	for _, match := range state.matches {
		if match.ID == id {
			return match
		}
	}
	return nil
}

// IsDisqualified reports whether the team is disqualified.
func (state *State) IsDisqualified(teamID int64) bool {
	return state.disqualified[teamID]
}

// ChangedMatches returns the matches the store must save: all that
// an operation has changed since NewState (in the order of the state).
func (state *State) ChangedMatches() []*Match {
	var changed []*Match
	for _, match := range state.matches {
		if state.changedMatchIDs[match.ID] {
			changed = append(changed, match)
		}
	}
	return changed
}

// ResetMatches returns the follow-up matches whose entry or result the
// operation discarded – for the query to the orga and the log.
// The match the operation itself targeted is not included.
func (state *State) ResetMatches() []*Match {
	return state.resetMatches
}

// RoundCountOf returns the number of rounds in the stage (and in the group) of the
// match – the highest round there. The engine's logic does not need it; the
// store uses it to name matches ("final" instead of "round 3").
func (state *State) RoundCountOf(match *Match) int {
	roundCount := 0
	for _, other := range state.matches {
		if other.Stage == match.Stage && other.GroupNumber == match.GroupNumber {
			roundCount = max(roundCount, other.Round)
		}
	}
	return roundCount
}

// IsDecided reports whether the match is concluded: confirmed, walkover,
// bye or skipped (rematch of the grand final that is not needed –
// counts only for the end of the tournament, a team has no result in it). A mere
// report (reported) does not count.
func (match *Match) IsDecided() bool {
	switch match.Status {
	case MatchConfirmed, MatchWalkover, MatchBye, MatchSkipped:
		return true
	}
	return false
}

// OpponentOf returns the opponent of the team in the match (nil if the slot is empty).
func (match *Match) OpponentOf(teamID int64) *int64 {
	if isSameTeamID(match.Team1ID, &teamID) {
		return match.Team2ID
	}
	return match.Team1ID
}

// AsStandingsMatch returns the match as input for ComputeStandings.
func (match *Match) AsStandingsMatch() StandingsMatch {
	return StandingsMatch{Team1ID: match.Team1ID, Team2ID: match.Team2ID,
		Score1: match.Score1, Score2: match.Score2, WinnerTeamID: match.WinnerID, Status: match.Status}
}

// ChampionID returns the tournament winner, otherwise nil: the winner of the
// decided final of a knockout stage (bracket, playoff) – the match there
// without WinnerNext. The third-place match (stage third_place) also has no
// WinnerNext, but is never the final: the selection by stage skips it.
// Whether the tournament is over is said by IsFinished (it also waits
// for the third-place match) – the store uses IsFinished for running ↔ finished.
// In double elimination the final is the rematch of the grand final:
// played → its winner, skipped → the winner of the grand final.
func (state *State) ChampionID() *int64 {
	for _, match := range state.matches {
		if match.WinnerNext != nil {
			continue
		}
		switch match.Stage {
		case StageBracket, StagePlayoff:
			if !match.IsDecided() {
				return nil
			}
			return match.WinnerID
		case StageGrandFinal:
			if match.Status == MatchSkipped {
				if grandFinal := state.grandFinalBefore(match); grandFinal != nil {
					return grandFinal.WinnerID
				}
				return nil
			}
			if !match.IsDecided() {
				return nil
			}
			return match.WinnerID
		}
	}
	return nil
}

// IsFinished reports whether the tournament is over: there is a tournament winner
// (ChampionID) and every third-place match is decided. Both are needed,
// because the third-place match can take place at the same time as the final or before it
// and can finish in any order. Only then are the placements (Placements) fixed.
func (state *State) IsFinished() bool {
	if state.ChampionID() == nil {
		return false
	}
	for _, match := range state.matches {
		if match.Stage == StageThirdPlace && !match.IsDecided() {
			return false
		}
	}
	return true
}

// Placement is a rank in the final result of a tournament: rank 1 is the winner.
type Placement struct {
	Rank   int
	TeamID int64
}

// Placements returns the placements of the bracket sorted by rank, as soon as
// the tournament is over (IsFinished) – before that nil. Ranks that do not
// exist are missing (with 2 teams there is no rank 3).
//   - Knockout bracket (bracket, playoff): rank 1 wins the final, rank 2 is the
//     opponent there, rank 3 wins the third-place match. Without this match
//     (3 teams: the other semi-final is a bye) the losers of the decided semi-finals
//     get rank 3; a bye has no loser.
//   - Double elimination: rank 1 is ChampionID, rank 2 the opponent in the
//     deciding match (rematch, otherwise the grand final), rank 3 the
//     loser of the losers' bracket final (the match in losers whose winner
//     goes into the grand final).
//   - Groups and the Swiss system without a knockout stage have no final: nil.
//     tournaments builds these placements from the standings or the leaderboard.
//
// Disqualified teams are not filtered out: the engine scores their
// matches by walkover for the opponents anyway, so they end up at the back.
func (state *State) Placements() []Placement {
	if !state.IsFinished() {
		return nil
	}
	championID := state.ChampionID()
	for _, match := range state.matches {
		if match.WinnerNext != nil {
			continue
		}
		switch match.Stage {
		case StageBracket, StagePlayoff:
			return state.knockoutPlacements(match)
		case StageGrandFinal:
			return state.doubleEliminationPlacements(match, *championID)
		}
	}
	return nil
}

// knockoutPlacements builds the placements of a simple knockout bracket
// (see Placements) from the decided final.
func (state *State) knockoutPlacements(finalMatch *Match) []Placement {
	// 1. Final: winner and loser
	if finalMatch.WinnerID == nil {
		return nil
	}
	placements := []Placement{{Rank: 1, TeamID: *finalMatch.WinnerID}}
	if runnerUpID := finalMatch.OpponentOf(*finalMatch.WinnerID); runnerUpID != nil {
		placements = append(placements, Placement{Rank: 2, TeamID: *runnerUpID})
	}

	// 2. Rank 3: third-place match of the same bracket, otherwise the semi-final losers
	hasThirdPlaceMatch := false
	for _, match := range state.matches {
		if match.Stage != StageThirdPlace {
			continue
		}
		hasThirdPlaceMatch = true
		if match.WinnerID != nil {
			placements = append(placements, Placement{Rank: 3, TeamID: *match.WinnerID})
		}
	}
	if hasThirdPlaceMatch {
		return placements
	}
	semiFinalRound := state.RoundCountOf(finalMatch) - 1
	for _, match := range state.matches {
		if match.Stage != finalMatch.Stage || match.Round != semiFinalRound || match.WinnerID == nil {
			continue
		}
		if loserID := match.OpponentOf(*match.WinnerID); loserID != nil {
			placements = append(placements, Placement{Rank: 3, TeamID: *loserID})
		}
	}
	return placements
}

// doubleEliminationPlacements builds the placements in double elimination
// (see Placements). endMatch is the match without a follow-up match in the stage
// grand_final, i.e. the rematch.
func (state *State) doubleEliminationPlacements(endMatch *Match, championID int64) []Placement {
	// 1. Rank 2: opponent in the deciding match – the rematch if it
	// was played, otherwise the grand final
	decidingMatch := endMatch
	if endMatch.Status == MatchSkipped {
		decidingMatch = state.grandFinalBefore(endMatch)
	}
	placements := []Placement{{Rank: 1, TeamID: championID}}
	if decidingMatch == nil {
		return placements
	}
	if runnerUpID := decidingMatch.OpponentOf(championID); runnerUpID != nil {
		placements = append(placements, Placement{Rank: 2, TeamID: *runnerUpID})
	}

	// 2. Rank 3: loser of the losers' bracket final (the winner goes into the
	// grand final, round 1); with a bye there is no loser
	grandFinal := state.grandFinalBefore(endMatch)
	if grandFinal == nil {
		return placements
	}
	for _, match := range state.matches {
		isLosersFinal := match.Stage == StageLosers && match.WinnerNext != nil && match.WinnerNext.MatchID == grandFinal.ID
		if !isLosersFinal || match.WinnerID == nil {
			continue
		}
		if loserID := match.OpponentOf(*match.WinnerID); loserID != nil {
			placements = append(placements, Placement{Rank: 3, TeamID: *loserID})
		}
	}
	return placements
}

// grandFinalBefore returns for the rematch the grand final (the match whose
// winner points there), otherwise nil.
func (state *State) grandFinalBefore(rematch *Match) *Match {
	for _, match := range state.matches {
		if match.Stage == StageGrandFinal && match.WinnerNext != nil && match.WinnerNext.MatchID == rematch.ID {
			return match
		}
	}
	return nil
}

// currentMatchOf returns the "current match" of a team: the match with the
// highest time slot (on a tie the highest round) in which it stands as
// team 1 or team 2; nil if it occurs in no match.
func (state *State) currentMatchOf(teamID int64) *Match {
	return state.latestMatchOf(teamID, func(*Match) bool { return true })
}

// currentKnockoutMatchOf is currentMatchOf, only over the matches of the brackets:
// the knockout match of the team with the highest time slot; nil if it
// stands in no bracket (e.g. eliminated in the group).
func (state *State) currentKnockoutMatchOf(teamID int64) *Match {
	return state.latestMatchOf(teamID, func(match *Match) bool { return isKnockoutStage(match.Stage) })
}

// latestMatchOf returns, among the matches isIncluded accepts, the one of the
// team with the highest time slot (on a tie the highest round); nil if there is none.
func (state *State) latestMatchOf(teamID int64, isIncluded func(*Match) bool) *Match {
	var current *Match
	for _, match := range state.matches {
		if !isIncluded(match) || !isTeamInMatch(match, teamID) {
			continue
		}
		if current == nil || match.TimeSlot > current.TimeSlot ||
			(match.TimeSlot == current.TimeSlot && match.Round > current.Round) {
			current = match
		}
	}
	return current
}

// hasFeeder reports whether another match sends a winner or loser into this
// match by reference. Matches without feeders are entry matches.
func (state *State) hasFeeder(match *Match) bool {
	for _, other := range state.matches {
		if (other.WinnerNext != nil && other.WinnerNext.MatchID == match.ID) ||
			(other.LoserNext != nil && other.LoserNext.MatchID == match.ID) {
			return true
		}
	}
	return false
}

// CanDraw reports whether a draw counts in this match (CanEndInDraw with the
// draw rule of the template).
func (state *State) CanDraw(match *Match) bool {
	return CanEndInDraw(match.Stage, state.allowsDraws)
}

// ---------- Results ----------

// SetResult enters a result or corrects it: winner by points,
// status confirmed. An existing report (who, when) stays saved, so that
// one sees what the confirmation is based on. If the winner changes,
// advanceResult resets the affected follow-up matches. Equal points are a
// draw (confirmed without a winner) – only where CanDraw allows it.
func (state *State) SetResult(match *Match, score1, score2 int) error {
	// 1. Only matches with two teams; a bye has no result. The form check
	// (ScoreInput.Validate in package tournaments) mostly catches draws already –
	// reject them here as well, so that a knockout match never produces a winner
	// without a majority.
	if match.Team1ID == nil || match.Team2ID == nil || match.Status == MatchBye {
		return ErrMatchClosed
	}
	var winnerID *int64
	switch {
	case score1 == score2 && !state.CanDraw(match):
		return ErrMatchClosed
	case score1 > score2:
		winnerID = copyPointer(match.Team1ID)
	case score2 > score1:
		winnerID = copyPointer(match.Team2ID)
	}
	if winnerID != nil && state.disqualified[*winnerID] {
		return ErrTeamDisqualified
	}

	// 2. Enter and pass the winner and loser on
	match.Score1, match.Score2 = &score1, &score2
	match.WinnerID = winnerID
	match.Status = MatchConfirmed
	state.markChanged(match)
	state.advanceResult(match)
	return nil
}

// SetWalkover scores a match by walkover for winnerTeamID (e.g. the opponent
// did not show up): no points, status walkover, a report is discarded.
// A disqualified team cannot win – except against another disqualified team:
// otherwise a match of two disqualified teams (after a reset by the orga) could
// never be decided, and the group stage or Swiss round would never finish.
func (state *State) SetWalkover(match *Match, winnerTeamID int64) error {
	if match.Team1ID == nil || match.Team2ID == nil || match.Status == MatchBye {
		return ErrMatchClosed
	}
	if !isTeamInMatch(match, winnerTeamID) {
		return ErrTeamNotInMatch
	}
	if state.disqualified[winnerTeamID] && !state.disqualified[*match.OpponentOf(winnerTeamID)] {
		return ErrTeamDisqualified
	}
	clearResult(match)
	match.WinnerID = &winnerTeamID
	match.Status = MatchWalkover
	state.markChanged(match)
	state.advanceResult(match)
	return nil
}

// ResetResult sets a match back to open: points, winner and report empty.
// The empty winner (and loser) is passed on, follow-up matches with a result are
// reset as well as a result. The match itself does not go into resetMatches – there
// only the consequences are listed. Deliberately no automatic walkover afterwards: the
// orga resets in order to decide again itself (e.g. after lifting
// a disqualification).
func (state *State) ResetResult(match *Match) error {
	// Byes and a skipped rematch follow from the bracket – there is
	// nothing to reset.
	if match.Status == MatchBye || match.Status == MatchSkipped {
		return ErrMatchClosed
	}
	clearResult(match)
	match.Status = MatchPending
	state.markChanged(match)
	state.advanceResult(match)
	return nil
}

// advanceResult passes the result of a match on via its references:
// the winner (also nil) to WinnerNext and the loser to LoserNext – the
// loser is the other team, but only if there is a winner (open,
// draw or bye without an opponent → nil). Without a reference (final,
// loser in the final, in the third-place match and in the losers' bracket)
// nothing happens. The semi-finals of single elimination send their loser
// to the third-place match – this goes via LoserNext as in double elimination. The
// grand final has a special rule (advanceGrandFinal).
func (state *State) advanceResult(match *Match) {
	if match.Stage == StageGrandFinal && match.WinnerNext != nil {
		state.advanceGrandFinal(match)
		return
	}
	state.placeTeam(match.WinnerNext, match.WinnerID)
	state.placeTeam(match.LoserNext, loserOf(match))
}

// loserOf returns (as a copy) the team that lost the match: the opponent of the
// winner; nil without a winner (open, draw, or a bye without an opponent).
func loserOf(match *Match) *int64 {
	if match.WinnerID == nil {
		return nil
	}
	return copyPointer(match.OpponentOf(*match.WinnerID))
}

// advanceGrandFinal passes the result of the grand final on
// (bracket reset): if the team on slot 1 wins (unbeaten from the winners'
// bracket), the rematch is not needed – its slots are emptied
// (an already entered rematch is reset like any follow-up match
// and ends up in resetMatches) and it gets the status skipped.
// Otherwise (open, or a win for the team from the losers' bracket, which thereby
// inflicts its first defeat) the rematch becomes open again and the normal
// references fill it: winner → slot 1, loser → slot 2.
func (state *State) advanceGrandFinal(grandFinal *Match) {
	rematch := state.MatchByID(grandFinal.WinnerNext.MatchID)
	if rematch == nil {
		return
	}
	isRematchUnneeded := grandFinal.IsDecided() && grandFinal.WinnerID != nil &&
		isSameTeamID(grandFinal.WinnerID, grandFinal.Team1ID)
	if isRematchUnneeded {
		state.placeTeam(grandFinal.WinnerNext, nil)
		state.placeTeam(grandFinal.LoserNext, nil)
		if rematch.Status != MatchSkipped {
			clearResult(rematch)
			rematch.Status = MatchSkipped
			state.markChanged(rematch)
		}
		return
	}

	if rematch.Status == MatchSkipped {
		rematch.Status = MatchPending
		state.markChanged(rematch)
	}
	state.placeTeam(grandFinal.WinnerNext, grandFinal.WinnerID)
	state.placeTeam(grandFinal.LoserNext, loserOf(grandFinal))
}

// placeTeam writes teamID (also nil) into the slot target of a follow-up match.
// Only if the slot changes as a result does anything more happen: if the follow-up match
// had a report or a result, that no longer applies (it was against another
// team) – it is emptied, added to resetMatches and its (now empty)
// result is passed on recursively. Finally the automatic walkover applies if
// a disqualified team now meets an opponent in the follow-up match, and the automatic bye
// is re-evaluated (refreshAutomaticBye) – if the follow-up match already was one, it
// gets the new winner or becomes open again. An automatic bye does not go
// into resetMatches: it was not a played result the orga would have to be asked about
// (its follow-up matches with a result do end up there, though).
func (state *State) placeTeam(target *SlotRef, teamID *int64) {
	if target == nil {
		return
	}
	next := state.MatchByID(target.MatchID)
	if next == nil {
		return
	}
	nextSlotTeamID := &next.Team1ID
	if target.Slot == 2 {
		nextSlotTeamID = &next.Team2ID
	}
	if isSameTeamID(*nextSlotTeamID, teamID) {
		return
	}

	*nextSlotTeamID = copyPointer(teamID)
	state.markChanged(next)
	switch next.Status {
	case MatchReported, MatchConfirmed, MatchWalkover:
		clearResult(next)
		next.Status = MatchPending
		state.addResetMatch(next)
		state.advanceResult(next)
	}
	state.applyAutoWalkover(next)
	state.refreshAutomaticBye(next)
}

// ---------- Dead slots and automatic byes ----------

// In the losers' bracket there are slots that never receive a team: the loser
// of a bye does not exist, and a match without teams has no winner either.
// Without a special rule the matches there would wait forever. So a match with a feeder,
// in which one team stands and the other slot is dead, automatically
// becomes a bye (winner = that team); if both slots are dead, it is
// a bye without teams and without a winner. Which slots are dead depends
// only on the byes of the entry matches – these never change after the start
// (the swap also moves only teams, not the byes).

// slotFeeder is the match that fills a slot, and whether it sends
// its loser (instead of its winner).
type slotFeeder struct {
	match      *Match
	sendsLoser bool
}

// deadSlotCheck answers isSlotDead for an unchanged state: it remembers the
// feeders of each slot and answers already calculated, because the recursion
// over winners' and losers' bracket reaches the same matches often.
// Create anew after a change to the state.
type deadSlotCheck struct {
	feederOf    map[SlotRef]slotFeeder
	knownAnswer map[SlotRef]bool
}

// newDeadSlotCheck collects the feeders of all slots (via winnerNext and loserNext).
func (state *State) newDeadSlotCheck() *deadSlotCheck {
	check := &deadSlotCheck{feederOf: map[SlotRef]slotFeeder{}, knownAnswer: map[SlotRef]bool{}}
	for _, match := range state.matches {
		if match.WinnerNext != nil {
			check.feederOf[*match.WinnerNext] = slotFeeder{match: match}
		}
		if match.LoserNext != nil {
			check.feederOf[*match.LoserNext] = slotFeeder{match: match, sendsLoser: true}
		}
	}
	return check
}

// isSlotDead reports whether the slot slot (1 or 2) of the match is empty and
// never receives a team: no feeder, a loser feeder with a dead slot
// (then it becomes a bye without a loser), or a winner feeder whose
// two slots are both dead (bye without a winner). An occupied slot lives.
func (check *deadSlotCheck) isSlotDead(match *Match, slot int) bool {
	teamID := match.Team1ID
	if slot == 2 {
		teamID = match.Team2ID
	}
	if teamID != nil {
		return false
	}
	key := SlotRef{MatchID: match.ID, Slot: slot}
	if isDead, known := check.knownAnswer[key]; known {
		return isDead
	}
	isDead := true
	if feeder, found := check.feederOf[key]; found {
		isFeederSlot1Dead := check.isSlotDead(feeder.match, 1)
		isFeederSlot2Dead := check.isSlotDead(feeder.match, 2)
		if feeder.sendsLoser {
			isDead = isFeederSlot1Dead || isFeederSlot2Dead
		} else {
			isDead = isFeederSlot1Dead && isFeederSlot2Dead
		}
	}
	check.knownAnswer[key] = isDead
	return isDead
}

// refreshAutomaticBye re-evaluates an open match or automatic bye with a feeder:
// if a slot is dead (see above), it becomes a bye with the team of the other
// slot as winner (or without a winner, if both are dead), which is passed on
// at once; if that no longer applies, such a bye becomes open again. Byes without
// feeders (winners' round 1) are fixed and stay untouched, as do reported and
// decided matches.
func (state *State) refreshAutomaticBye(match *Match) {
	if (match.Status != MatchPending && match.Status != MatchBye) || !state.hasFeeder(match) {
		return
	}
	// 1. Should the match be a bye, and for whom?
	check := state.newDeadSlotCheck()
	isSlot1Dead, isSlot2Dead := check.isSlotDead(match, 1), check.isSlotDead(match, 2)
	isBye := isSlot1Dead || isSlot2Dead
	var byeWinnerID *int64
	switch {
	case isSlot2Dead && !isSlot1Dead:
		byeWinnerID = match.Team1ID
	case isSlot1Dead && !isSlot2Dead:
		byeWinnerID = match.Team2ID
	}
	// A slot is dead, but the team of the other slot is still missing: wait.
	if isBye && !(isSlot1Dead && isSlot2Dead) && byeWinnerID == nil {
		isBye = false
	}

	// 2. Align the state and pass on
	switch {
	case !isBye && match.Status == MatchBye:
		clearResult(match)
		match.Status = MatchPending
	case isBye && (match.Status != MatchBye || !isSameTeamID(match.WinnerID, byeWinnerID)):
		clearResult(match)
		match.Status = MatchBye
		match.WinnerID = copyPointer(byeWinnerID)
	default:
		return
	}
	state.markChanged(match)
	state.advanceResult(match)
}

// ResolveAutomaticByes evaluates all matches once in the order of the time slots
// (feeders first) – Store.Start calls it after creating the bracket,
// so that matches without possible opponents stand as byes from the start, or a
// team advances at once.
func (state *State) ResolveAutomaticByes() {
	for _, match := range state.matches {
		state.refreshAutomaticBye(match)
	}
}

// applyAutoWalkover scores an open match by walkover for the opponent if exactly
// one of the two teams is disqualified – so the opponent of a disqualified team
// advances automatically as soon as it arrives in the match. If both are disqualified,
// nothing happens: in the normal course this does not arise
// (the team disqualified first would already have lost its match by walkover),
// at most after a reset by the orga, who then decides for themselves
// (SetWalkover allows either team as the winner then).
func (state *State) applyAutoWalkover(match *Match) {
	if match.Team1ID == nil || match.Team2ID == nil || match.IsDecided() {
		return
	}
	isTeam1Disqualified := state.disqualified[*match.Team1ID]
	isTeam2Disqualified := state.disqualified[*match.Team2ID]
	switch {
	case isTeam1Disqualified && !isTeam2Disqualified:
		_ = state.SetWalkover(match, *match.Team2ID) // cannot fail: two teams, winner in the match, not disqualified
	case isTeam2Disqualified && !isTeam1Disqualified:
		_ = state.SetWalkover(match, *match.Team1ID)
	}
}

// ---------- Disqualification ----------

// Disqualify marks a team as disqualified. In group and Swiss matches all open
// matches of the team are scored by walkover for the opponents
// (forfeitOpenRoundMatches). In the knockout bracket (also the knockout stage after
// the groups) its current match there counts (highest time slot, see
// currentKnockoutMatchOf):
//   - open with an opponent → immediately walkover for the opponent;
//   - open without an opponent → nothing further, applyAutoWalkover applies as soon as the opponent arrives;
//   - won by the team → walkover for the opponent (only possible in the final, in the
//     third-place match or in the grand final with a skipped rematch, otherwise
//     the team would already stand in the follow-up match);
//   - lost → only the mark.
//
// Decided group matches stay as they are – they belong to the standings;
// the team is still not seeded (PlayoffSeeding skips it).
func (state *State) Disqualify(teamID int64) error {
	if state.disqualified[teamID] {
		return ErrAlreadyDisqualified
	}
	if state.currentMatchOf(teamID) == nil {
		return ErrTeamNotInBracket
	}
	state.disqualified[teamID] = true
	state.forfeitOpenRoundMatches(teamID)

	current := state.currentKnockoutMatchOf(teamID)
	if current == nil {
		return nil
	}
	if !current.IsDecided() {
		// Cases "open with/without an opponent" – exactly the rule of the automatic scoring.
		state.applyAutoWalkover(current)
		return nil
	}
	if isSameTeamID(current.WinnerID, &teamID) {
		opponentID := current.OpponentOf(teamID)
		// A bye win has no opponent; it is never the current match,
		// because with a bye there is always a second round.
		if opponentID != nil && !state.disqualified[*opponentID] {
			_ = state.SetWalkover(current, *opponentID) // cannot fail (two teams, opponent not disqualified)
		}
	}
	return nil
}

// forfeitOpenRoundMatches scores all open (also reported) group and Swiss
// matches of the disqualified team by walkover for the respective opponent –
// unlike in the bracket, a team there has several open matches at the same time,
// and without scoring they would stay open forever (the preliminary round
// would never finish). The rule is in applyAutoWalkover.
func (state *State) forfeitOpenRoundMatches(teamID int64) {
	for _, match := range state.matches {
		if (match.Stage == StageGroup || match.Stage == StageSwiss) && isTeamInMatch(match, teamID) {
			state.applyAutoWalkover(match)
		}
	}
}

// isKnockoutStage reports whether winners advance in the stage (a bracket) –
// unlike group and Swiss matches, which only fill the standings.
func isKnockoutStage(stage string) bool {
	switch stage {
	case StageBracket, StageWinners, StageLosers, StageGrandFinal, StagePlayoff, StageThirdPlace:
		return true
	}
	return false
}

// LiftDisqualification only removes the mark. Matches scored by walkover
// stay as they are – the orga can reset them if needed.
func (state *State) LiftDisqualification(teamID int64) error {
	if !state.disqualified[teamID] {
		return ErrNotDisqualified
	}
	delete(state.disqualified, teamID)
	return nil
}

// ---------- Swapping pairings ----------

// SwapTeams swaps two teams between entry matches (IsEntryMatch, in single
// elimination the first round) that have not been played yet (open
// or only reported) or byes whose follow-up match is not yet decided.
// Reports of both matches are discarded (they applied to the old pairing).
// With a bye, the new team 1 is the winner and advances into the follow-up
// match at once – a report there is discarded as a result.
//
// In group mode before the knockout stage, swapGroupTeams instead swaps two
// teams between groups, in the Swiss system swapSwissTeams swaps two teams in the
// running round.
func (state *State) SwapTeams(firstTeamID, secondTeamID int64) error {
	// 1. Find and check the matches
	if state.currentMatchOf(firstTeamID) == nil || state.currentMatchOf(secondTeamID) == nil {
		return ErrTeamNotInBracket
	}
	if state.IsGroupSwapPhase() {
		return state.swapGroupTeams(firstTeamID, secondTeamID)
	}
	if state.IsSwissSwapPhase() {
		return state.swapSwissTeams(firstTeamID, secondTeamID)
	}
	// Every team of a bracket stands in an entry match (Store.Start creates all
	// of them there); if it is missing there anyway, the swap is not possible.
	firstMatch := state.entryMatchOf(firstTeamID)
	secondMatch := state.entryMatchOf(secondTeamID)
	if firstMatch == nil || secondMatch == nil || firstMatch == secondMatch {
		return ErrSwapNotAllowed
	}
	if !state.IsSwappable(firstMatch) || !state.IsSwappable(secondMatch) {
		return ErrSwapNotAllowed
	}

	// 2. Swap: slots by pointer, so it does not matter whether the team is team 1 or team 2
	firstSlot := teamSlotOf(firstMatch, firstTeamID)
	secondSlot := teamSlotOf(secondMatch, secondTeamID)
	*firstSlot, *secondSlot = *secondSlot, *firstSlot

	// 3. Clean up both matches: report away, or pass the bye winner on again
	for _, match := range []*Match{firstMatch, secondMatch} {
		state.markChanged(match)
		if match.Status == MatchBye {
			match.WinnerID = copyPointer(match.Team1ID)
			state.advanceResult(match)
			continue
		}
		clearResult(match)
		match.Status = MatchPending
		// A disqualified team in the new pairing loses by walkover at once.
		state.applyAutoWalkover(match)
	}
	return nil
}

// IsEntryMatch reports whether a match is an entry match of a knockout bracket:
// in stage bracket, winners or playoff and without a feeder (no other
// match sends a team into it). Only there can pairings be swapped.
func (state *State) IsEntryMatch(match *Match) bool {
	switch match.Stage {
	case StageBracket, StageWinners, StagePlayoff:
		return !state.hasFeeder(match)
	}
	return false
}

// entryMatchOf returns the entry match in which the team stands, or nil.
func (state *State) entryMatchOf(teamID int64) *Match {
	for _, match := range state.matches {
		if isTeamInMatch(match, teamID) && state.IsEntryMatch(match) {
			return match
		}
	}
	return nil
}

// IsSwappable reports whether an entry match may still be re-paired:
// open or reported, or a bye whose follow-up match is not yet decided.
func (state *State) IsSwappable(match *Match) bool {
	switch match.Status {
	case MatchPending, MatchReported:
		return true
	case MatchBye:
		if match.WinnerNext == nil {
			return true
		}
		next := state.MatchByID(match.WinnerNext.MatchID)
		return next == nil || (next.Status != MatchConfirmed && next.Status != MatchWalkover)
	}
	return false
}

// ---------- Swapping between groups ----------

// IsGroupSwapPhase reports whether swapping works as in group mode: there are
// group matches, but no knockout stage yet. Afterwards one swaps, as in a bracket,
// the entry matches of the knockout stage.
func (state *State) IsGroupSwapPhase() bool {
	return state.hasStage(StageGroup) && !state.hasStage(StagePlayoff)
}

// hasStage reports whether at least one match belongs to the stage.
func (state *State) hasStage(stage string) bool {
	for _, match := range state.matches {
		if match.Stage == stage {
			return true
		}
	}
	return false
}

// groupNumberOf returns the group of the team from its group matches (0 = none).
func (state *State) groupNumberOf(teamID int64) int {
	for _, match := range state.matches {
		if match.Stage == StageGroup && isTeamInMatch(match, teamID) {
			return match.GroupNumber
		}
	}
	return 0
}

// CanSwapGroupTeam reports whether the team may still move to another group:
// none of its group matches is decided (confirmed or walkover) –
// a mere report lapses on the swap.
func (state *State) CanSwapGroupTeam(teamID int64) bool {
	for _, match := range state.matches {
		if match.Stage == StageGroup && isTeamInMatch(match, teamID) && match.IsDecided() {
			return false
		}
	}
	return state.groupNumberOf(teamID) != 0
}

// swapGroupTeams swaps two teams of different groups: afterwards in all
// group matches the one team stands where the other stood. Neither may have a
// decided group match yet (CanSwapGroupTeam). Reports of the affected matches
// are discarded (they applied to the old pairing); if a disqualified team stands in a
// new pairing, it loses by walkover at once.
// The store swaps the group on the team (tournament_teams.group_number).
func (state *State) swapGroupTeams(firstTeamID, secondTeamID int64) error {
	firstGroup, secondGroup := state.groupNumberOf(firstTeamID), state.groupNumberOf(secondTeamID)
	if firstGroup == 0 || secondGroup == 0 || firstGroup == secondGroup {
		return ErrSwapNotAllowed
	}
	if !state.CanSwapGroupTeam(firstTeamID) || !state.CanSwapGroupTeam(secondTeamID) {
		return ErrSwapNotAllowed
	}
	swapped := func(teamID *int64) *int64 {
		switch {
		case isSameTeamID(teamID, &firstTeamID):
			return copyPointer(&secondTeamID)
		case isSameTeamID(teamID, &secondTeamID):
			return copyPointer(&firstTeamID)
		}
		return teamID
	}
	for _, match := range state.matches {
		if match.Stage != StageGroup || (!isTeamInMatch(match, firstTeamID) && !isTeamInMatch(match, secondTeamID)) {
			continue
		}
		match.Team1ID, match.Team2ID = swapped(match.Team1ID), swapped(match.Team2ID)
		clearResult(match)
		match.Status = MatchPending
		state.markChanged(match)
		state.applyAutoWalkover(match)
	}
	return nil
}

// ---------- Swiss rounds ----------

// CurrentSwissRound returns the highest drawn Swiss round (0 = no Swiss matches).
func (state *State) CurrentSwissRound() int {
	currentRound := 0
	for _, match := range state.matches {
		if match.Stage == StageSwiss {
			currentRound = max(currentRound, match.Round)
		}
	}
	return currentRound
}

// AreSwissMatchesDecided reports whether all drawn Swiss matches are decided
// (IsDecided; byes count as well) – of every round, not only the current one:
// the orga can reset a match of an earlier round at any time, and drawing the
// next round, the end of the tournament or the knockout stage must then wait
// until it is decided again (otherwise the standings would miss it).
func (state *State) AreSwissMatchesDecided() bool {
	for _, match := range state.matches {
		if match.Stage == StageSwiss && !match.IsDecided() {
			return false
		}
	}
	return true
}

// IsSwissStageComplete reports whether all roundCount Swiss rounds are drawn
// and all their matches decided – then the final standings stand (without a
// knockout stage the tournament is over) or the knockout stage can start.
func (state *State) IsSwissStageComplete(roundCount int) bool {
	currentRound := state.CurrentSwissRound()
	return currentRound > 0 && currentRound >= roundCount && state.AreSwissMatchesDecided()
}

// SwissStandingsMatches returns the Swiss matches as input for
// ComputeStandings and SwissHistory.
func (state *State) SwissStandingsMatches() []StandingsMatch {
	var swissMatches []StandingsMatch
	for _, match := range state.matches {
		if match.Stage == StageSwiss {
			swissMatches = append(swissMatches, match.AsStandingsMatch())
		}
	}
	return swissMatches
}

// IsSwissSwapPhase reports whether swapping works as in the Swiss system: there are
// Swiss matches, but no knockout stage yet. Afterwards one swaps, as in a
// bracket, the entry matches of the knockout stage.
func (state *State) IsSwissSwapPhase() bool {
	return state.hasStage(StageSwiss) && !state.hasStage(StagePlayoff)
}

// OpenSwissMatchOf returns the team's match in the running Swiss round that is
// not yet decided (open or reported), otherwise nil. Only these
// matches can be re-paired – earlier rounds are in the standings, and a bye
// is already decided.
func (state *State) OpenSwissMatchOf(teamID int64) *Match {
	currentRound := state.CurrentSwissRound()
	for _, match := range state.matches {
		if match.Stage == StageSwiss && match.Round == currentRound && isTeamInMatch(match, teamID) &&
			(match.Status == MatchPending || match.Status == MatchReported) {
			return match
		}
	}
	return nil
}

// swapSwissTeams swaps two teams between two not yet decided
// matches of the running Swiss round (OpenSwissMatchOf). Reports of both
// matches are discarded; if a disqualified team stands in a new
// pairing, it loses by walkover at once. That this repeats a pairing
// the orga accepts deliberately – it sees the standings.
func (state *State) swapSwissTeams(firstTeamID, secondTeamID int64) error {
	firstMatch, secondMatch := state.OpenSwissMatchOf(firstTeamID), state.OpenSwissMatchOf(secondTeamID)
	if firstMatch == nil || secondMatch == nil || firstMatch == secondMatch {
		return ErrSwapNotAllowed
	}
	firstSlot := teamSlotOf(firstMatch, firstTeamID)
	secondSlot := teamSlotOf(secondMatch, secondTeamID)
	*firstSlot, *secondSlot = *secondSlot, *firstSlot
	for _, match := range []*Match{firstMatch, secondMatch} {
		clearResult(match)
		match.Status = MatchPending
		state.markChanged(match)
		state.applyAutoWalkover(match)
	}
	return nil
}

// ---------- Helpers ----------

// markChanged records that the operation changed the match (ChangedMatches).
func (state *State) markChanged(match *Match) {
	state.changedMatchIDs[match.ID] = true
}

// addResetMatch adds a follow-up match to resetMatches (each one only once).
func (state *State) addResetMatch(match *Match) {
	for _, alreadyReset := range state.resetMatches {
		if alreadyReset == match {
			return
		}
	}
	state.resetMatches = append(state.resetMatches, match)
}

// clearResult empties the points, winner and report of a match; the status is set
// by the caller.
func clearResult(match *Match) {
	match.Score1, match.Score2 = nil, nil
	match.WinnerID = nil
	match.ReportedByUserID = nil
	match.ReportedAt = nil
}

// isTeamInMatch reports whether the team stands in the match as team 1 or team 2.
func isTeamInMatch(match *Match, teamID int64) bool {
	return isSameTeamID(match.Team1ID, &teamID) || isSameTeamID(match.Team2ID, &teamID)
}

// teamSlotOf returns the slot (team 1 or team 2) of the team as a pointer for changing it.
func teamSlotOf(match *Match, teamID int64) **int64 {
	if isSameTeamID(match.Team1ID, &teamID) {
		return &match.Team1ID
	}
	return &match.Team2ID
}

// isSameTeamID compares two optional team IDs by value (nil == nil).
func isSameTeamID(first, second *int64) bool {
	if first == nil || second == nil {
		return first == second
	}
	return *first == *second
}

// copyMatch copies a match including all pointer fields.
func copyMatch(match *Match) *Match {
	copied := *match
	copied.Team1ID = copyPointer(match.Team1ID)
	copied.Team2ID = copyPointer(match.Team2ID)
	copied.WinnerID = copyPointer(match.WinnerID)
	copied.WinnerNext = copyPointer(match.WinnerNext)
	copied.LoserNext = copyPointer(match.LoserNext)
	copied.Score1 = copyPointer(match.Score1)
	copied.Score2 = copyPointer(match.Score2)
	copied.ReportedByUserID = copyPointer(match.ReportedByUserID)
	copied.ReportedAt = copyPointer(match.ReportedAt)
	return &copied
}

// copyPointer returns a new pointer to the same value (nil stays nil).
// The engine never shares pointers between fields: otherwise, for example, swapping
// Team1ID via a shared pointer would also change WinnerID.
func copyPointer[T any](value *T) *T {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}
