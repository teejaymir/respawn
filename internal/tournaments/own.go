// A participant's own tournaments and their next match, for the personal page "Meine LAN"
// (internal/dashboard). The bracket pages show the same facts from the point of view of one
// tournament; this file answers "where do I play and when do I have to be there" across all
// tournaments of an event, without the forms of the tournament page. Service.ListOwnTournaments
// (service.go) reads what is needed and puts it together with the functions here.

package tournaments

import (
	"time"

	"respawn/internal/tournaments/competition"
)

// ---------- Types ----------

// OwnTournament is a tournament of an event the user takes part in, with their team and – while
// the tournament is running – the match they play next. The embedded Tournament carries name,
// start, status and the highscore end.
type OwnTournament struct {
	Tournament
	TeamLabel      string        // team name, or the own nickname for team size 1
	IsCaptain      bool          // the user is the captain of the team
	IsDisqualified bool          // the orga disqualified the team
	IsTeamComplete bool          // the team has as many members as the team size
	NextMatch      *OwnNextMatch // nil = no match planned or open (not started, finished, highscore …)
}

// OwnNextMatch is the match a team plays next, from the point of view of that team.
type OwnNextMatch struct {
	MatchID          int64
	Label            string     // round or group match name ("Halbfinale", "Gruppe A · Runde 2 · Spiel 1")
	OpponentLabel    string     // empty = the opponent is not decided yet (their match is still running)
	StartsAt         *time.Time // start of the match's time slot; nil = no time known yet
	Note             string     // note of the orga for the match (server, table …)
	IsResultReported bool       // a result was reported and waits for the orga's confirmation
	CanReportResult  bool       // the user is the captain and may report a result now
}

// newOwnTournament describes the tournament from the point of view of the member userID of team; NextMatch stays empty.
func newOwnTournament(tournament Tournament, team Team, userID int64) OwnTournament {
	return OwnTournament{Tournament: tournament, TeamLabel: team.Label(), IsCaptain: team.CaptainUserID == userID,
		IsDisqualified: team.IsDisqualified, IsTeamComplete: team.IsComplete}
}

// teamOfUser returns the team the user is a member of among the teams of one tournament.
func teamOfUser(teams []Team, userID int64) (Team, bool) {
	for _, team := range teams {
		if team.HasMember(userID) {
			return team, true
		}
	}
	return Team{}, false
}

// ---------- Choosing the next match ----------

// nextOwnMatch picks the match that team plays next: the earliest not yet played match by the
// start of its time slot (matches without a known time come last, ties keep the bracket order).
// A match whose result is reported but not confirmed only counts when no match is left to
// play – otherwise it would hide the real next one. A disqualified team plays nothing. The
// opponent may still be open (the feeding match is running): the team still has to expect
// that match. userID decides whether the user may report the result (captain).
func nextOwnMatch(matches []Match, timeSlotStarts map[int]time.Time, team Team, userID int64) *OwnNextMatch {
	if team.IsDisqualified {
		return nil
	}

	// 1. The earliest match to play, and the earliest reported one as a fallback
	var nextToPlay, nextReported *Match
	for i := range matches {
		match := &matches[i]
		if !isMatchOfTeam(*match, team.ID) {
			continue
		}
		switch match.Status {
		case competition.MatchPending:
			if nextToPlay == nil || isStartedEarlier(*match, *nextToPlay, timeSlotStarts) {
				nextToPlay = match
			}
		case competition.MatchReported:
			if nextReported == nil || isStartedEarlier(*match, *nextReported, timeSlotStarts) {
				nextReported = match
			}
		}
	}
	chosen := nextToPlay
	if chosen == nil {
		chosen = nextReported
	}
	if chosen == nil {
		return nil
	}

	// 2. The view from the team's side
	next := &OwnNextMatch{MatchID: chosen.ID, Note: chosen.Note, IsResultReported: chosen.Status == competition.MatchReported,
		Label:           ownRoundLabel(*chosen, roundCountOfStage(matches, *chosen)),
		CanReportResult: team.CaptainUserID == userID && canReportMatch(*chosen, team.ID)}
	if opponent := opponentOf(*chosen, team.ID); opponent != nil {
		next.OpponentLabel = opponent.Label
	}
	if startsAt, found := timeSlotStarts[chosen.TimeSlot]; found {
		next.StartsAt = &startsAt
	}
	return next
}

// isMatchOfTeam reports whether the team occupies one of the two slots of the match.
func isMatchOfTeam(match Match, teamID int64) bool {
	return (match.Team1 != nil && match.Team1.ID == teamID) || (match.Team2 != nil && match.Team2.ID == teamID)
}

// opponentOf returns the other team of the match; nil while that slot is still empty.
func opponentOf(match Match, teamID int64) *TeamRef {
	if match.Team1 != nil && match.Team1.ID == teamID {
		return match.Team2
	}
	return match.Team1
}

// isStartedEarlier reports whether match starts strictly before other. A match without a known
// start comes after every match with one; two unknown starts are not ordered (the caller keeps
// the earlier one of the bracket order).
func isStartedEarlier(match, other Match, timeSlotStarts map[int]time.Time) bool {
	matchStart, hasMatchStart := timeSlotStarts[match.TimeSlot]
	otherStart, hasOtherStart := timeSlotStarts[other.TimeSlot]
	switch {
	case hasMatchStart && hasOtherStart:
		return matchStart.Before(otherStart)
	case hasMatchStart:
		return true
	}
	return false
}
