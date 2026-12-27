// What the tournament notifications (internal/notifications) work with: tournaments that have started and
// matches that can be played right now, with the teams and their members. notifications writes no SQL
// against the tournament tables – it asks the service, both when it looks for something to announce and
// again right before sending, so a message always describes the current state (queries in
// store_announcements.go).

package tournaments

import "time"

// ---------- Types ----------

// StartedTournament is a running tournament whose first time slot has begun.
// StartLogEntryID is the newest log entry "started": after a reset and a new start there is
// a new one, so the new start counts as a new announcement. TeamCount and Teams leave out
// disqualified teams. IsEventRestricted: the event is only for selected roles
// (internal/eventaccess), so nothing about it may go to a channel others read.
type StartedTournament struct {
	TournamentID          int64
	EventID               int64
	StartLogEntryID       int64
	Name                  string
	EventName             string
	IsEventRestricted     bool
	Format                string // competition.Format… constant
	IsSinglePlayer        bool   // team size 1: participants instead of teams
	TeamCount             int
	FirstTimeSlotStartsAt time.Time
	SubmissionsEndAt      *time.Time // highscore: end of submitting, otherwise nil
	Teams                 []AnnouncedTeam
}

// AnnouncedTeam is a team as a message names it. Label is the team name or, with team
// size 1, the nickname of the participant (the same rule as TeamRef.Label).
type AnnouncedTeam struct {
	TeamID        int64
	Label         string
	MemberUserIDs []int64
}

// PlayableMatch is a match that can be played right now: pending, both teams set and not
// disqualified, the tournament running and the time slot of the match begun. Label names
// the match like the bracket does ("Halbfinale · Spiel 1"); Note is the orga's note.
type PlayableMatch struct {
	MatchID          int64
	TournamentID     int64
	EventID          int64
	TournamentName   string
	Label            string
	TimeSlotStartsAt time.Time
	Note             string
	Team1, Team2     AnnouncedTeam
}

// HasTeam reports whether the team plays in the match.
func (match PlayableMatch) HasTeam(teamID int64) bool {
	return match.Team1.TeamID == teamID || match.Team2.TeamID == teamID
}

// TeamAndOpponent returns the team and its opponent in the match; false if the team does not
// play in it.
func (match PlayableMatch) TeamAndOpponent(teamID int64) (team, opponent AnnouncedTeam, isPlaying bool) {
	switch teamID {
	case match.Team1.TeamID:
		return match.Team1, match.Team2, true
	case match.Team2.TeamID:
		return match.Team2, match.Team1, true
	}
	return AnnouncedTeam{}, AnnouncedTeam{}, false
}

// TeamByID returns a (not disqualified) team of the tournament; false if it is not there.
func (tournament StartedTournament) TeamByID(teamID int64) (AnnouncedTeam, bool) {
	for _, team := range tournament.Teams {
		if team.TeamID == teamID {
			return team, true
		}
	}
	return AnnouncedTeam{}, false
}

// ---------- Teams ----------

// groupAnnouncedTeams turns one row per member (ordered by tournament and team) into teams
// per tournament. An empty label (deleted account) becomes the text for a deleted account.
func groupAnnouncedTeams(teamRows []announcedTeamRow) map[int64][]AnnouncedTeam {
	teamsByTournament := map[int64][]AnnouncedTeam{}
	for _, teamRow := range teamRows {
		teams := teamsByTournament[teamRow.TournamentID]
		if len(teams) == 0 || teams[len(teams)-1].TeamID != teamRow.TeamID {
			teams = append(teams, AnnouncedTeam{TeamID: teamRow.TeamID, Label: labelOrDeletedAccount(teamRow.Label)})
		}
		if teamRow.MemberUserID != nil {
			current := &teams[len(teams)-1]
			current.MemberUserIDs = append(current.MemberUserIDs, *teamRow.MemberUserID)
		}
		teamsByTournament[teamRow.TournamentID] = teams
	}
	return teamsByTournament
}

// findAnnouncedTeam returns the team with the ID from teams (an empty team with only the ID
// if it is missing – cannot happen for the teams of a playable match, which are not
// disqualified).
func findAnnouncedTeam(teams []AnnouncedTeam, teamID int64) AnnouncedTeam {
	for _, team := range teams {
		if team.TeamID == teamID {
			return team
		}
	}
	return AnnouncedTeam{TeamID: teamID}
}
