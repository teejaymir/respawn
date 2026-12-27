// Short texts and yes/no questions about tournaments, teams, members and matches for the pages and
// messages: status, costs, team names, start of a time slot. Names of rounds, matches and groups
// are in labels.go.

package tournaments

import (
	"time"

	"respawn/internal/messages"
	"respawn/internal/tournaments/competition"
	"respawn/web"
)

// ---------- Display helpers ----------

// formatTimeSlotStart returns the start of the time slot timeSlot as text
// (web.FormatWeekdayTime). Start, draw and knockout stage each store every time slot
// in tournament_time_slots; if one is still missing, the entry stays empty
// instead of calculating a possibly wrong time.
func formatTimeSlotStart(timeSlotStarts map[int]time.Time, timeSlot int, location *time.Location) string {
	startsAt, found := timeSlotStarts[timeSlot]
	if !found {
		return ""
	}
	return web.FormatWeekdayTime(startsAt, location)
}

// StatusLabel describes the status of a tournament for the orga: "Anmeldung", "ausgelost",
// "läuft", "beendet", "abgebrochen". Public pages show a drawn tournament like one with
// closed registration (PublicStatusLabel) – the draw stays secret until the start.
func (tournament Tournament) StatusLabel() string {
	switch tournament.Status {
	case StatusCancelled:
		return messages.Text("tournaments.status_cancelled")
	case StatusDrawn:
		return messages.Text("tournaments.status_drawn")
	case StatusRunning:
		return messages.Text("tournaments.status_running")
	case StatusFinished:
		return messages.Text("tournaments.status_finished")
	}
	return messages.Text("tournaments.status_registration")
}

// PublicStatusLabel is StatusLabel for pages everyone sees: a drawn tournament looks like
// a tournament whose registration has closed ("Anmeldung geschlossen"), so nobody can
// tell that pairings already exist.
func (tournament Tournament) PublicStatusLabel() string {
	if tournament.IsDrawn() {
		return messages.Text("tournaments.status_registration_closed")
	}
	return tournament.StatusLabel()
}

// IsDrawn reports whether the bracket has been drawn but the tournament has not started
// (the orga may still swap pairings, shift the schedule or withdraw the draw; teams,
// results and the public bracket stay closed).
func (tournament Tournament) IsDrawn() bool {
	return tournament.Status == StatusDrawn
}

// HasStarted reports whether the tournament is running or over, i.e. results exist or may
// be entered (a drawn or cancelled tournament has not started).
func (tournament Tournament) HasStarted() bool {
	return tournament.Status == StatusRunning || tournament.Status == StatusFinished
}

// IsInRegistration reports whether the tournament has not started yet (changing,
// deleting, removing teams is only possible then).
func (tournament Tournament) IsInRegistration() bool {
	return tournament.Status == StatusRegistration
}

// IsCancelled reports whether the organizers have cancelled the tournament (frozen).
func (tournament Tournament) IsCancelled() bool {
	return tournament.Status == StatusCancelled
}

// TokenCostLabel describes the cost per person: "kostenlos", "1 Token", "3 Tokens".
func (tournament Tournament) TokenCostLabel() string {
	return tokenLabel(tournament.TokenCost, true)
}

// TokenCostPerPersonLabel describes the costs in the key facts: "kostenlos"
// or "2 Tokens pro Person" – "kostenlos pro Person" would be wrong.
func (tournament Tournament) TokenCostPerPersonLabel() string {
	if tournament.TokenCost == 0 {
		return tournament.TokenCostLabel()
	}
	return messages.TextWith("tournaments.token_cost_per_person", tournament.TokenCostLabel())
}

// tokenLabel spells out a token number ("1 Token", "3 Tokens"); zero reads
// "kostenlos" for costs (isCost) and "0 Tokens" for amounts paid.
func tokenLabel(tokens int, isCost bool) string {
	return messages.TextWith("tournaments.token_amount", map[string]any{"Tokens": tokens, "IsCost": isCost})
}

// Label names the team: the team name or, for team size 1, the nickname of the
// participant. Without a name and without members, the account of the only
// participant has been deleted (in a running tournament the team stays
// in the bracket) – then deletedAccountLabel instead of an empty line.
func (team Team) Label() string {
	if team.Name != "" {
		return team.Name
	}
	if len(team.Members) == 0 {
		return deletedAccountLabel()
	}
	return team.Members[0].Nickname
}

// deletedAccountLabel stands for a one-person team whose account was
// deleted. SQL returns NULL / an empty label for it; Go fills in the text
// (Team.Label, loadTeamLabels, labelOrDeletedAccount).
func deletedAccountLabel() string {
	return messages.Text("tournaments.deleted_account")
}

// labelOrDeletedAccount returns label, or the text for a deleted account if
// the label is empty (SQL found neither a team name nor a nickname).
func labelOrDeletedAccount(label string) string {
	if label == "" {
		return deletedAccountLabel()
	}
	return label
}

// TokensPaidLabel describes the tokens paid by a member ("2 Tokens", "0 Tokens").
func (member Member) TokensPaidLabel() string {
	return tokenLabel(member.TokensPaid, false)
}

// StatusLabel describes the status of a match: open, reported, confirmed
// (without winner: draw), bye, walkover, not needed.
func (match Match) StatusLabel() string {
	switch match.Status {
	case competition.MatchWalkover:
		return messages.Text("tournaments.match_status_walkover")
	case competition.MatchReported:
		return messages.Text("tournaments.match_status_reported")
	case competition.MatchConfirmed:
		if match.WinnerTeamID == nil {
			return messages.Text("tournaments.match_status_draw")
		}
		return messages.Text("tournaments.match_status_confirmed")
	case competition.MatchBye:
		return messages.Text("tournaments.match_status_bye")
	case competition.MatchSkipped:
		return messages.Text("tournaments.match_status_skipped")
	}
	return messages.Text("tournaments.match_status_open")
}

// teamLabels joins the names of the teams for messages ("A, B und C").
func teamLabels(teams []Team) string {
	if len(teams) == 0 {
		return ""
	}
	var leadingLabels []string
	for _, team := range teams[:len(teams)-1] {
		leadingLabels = append(leadingLabels, team.Label())
	}
	return messages.TextWith("tournaments.team_list", map[string]any{
		"Leading": leadingLabels, "Last": teams[len(teams)-1].Label()})
}
