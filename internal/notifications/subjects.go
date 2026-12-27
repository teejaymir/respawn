// The channel-neutral first step of building a personal message: load what a tournament or
// ticket message is about from the current state and decide whether it is still current. Every
// channel then shapes these values for itself – Discord masks and cuts them
// (discord_texts.go, discord_ticket_texts.go), e-mail hands them to the mail templates
// (email_texts.go). A new rule for "outdated" therefore belongs here, once for all channels.

package notifications

import (
	"context"
	"time"

	"respawn/internal/support"
	"respawn/internal/tournaments"
	"respawn/internal/tournaments/competition"
	"respawn/web"
)

// ---------- Tournaments ----------

// MatchData is a match from the view of the recipient's team, with the values as typed
// (Discord masks them before formatting, mail templates escape them). The Discord texts and
// the mails tournament_started and next_match use it as .Match.
type MatchData struct {
	Team     string
	Opponent string
	Label    string // "Halbfinale · Spiel 1", built by Respawn from the bracket
	StartsAt string // "Fr 13.11., 18:00"
	Note     string // the orga's note; "" = none
}

// tournamentSubject is what a personal tournament message (tournament_started, next_match) is
// about, as it is now.
type tournamentSubject struct {
	TournamentID     int64
	EventID          int64 // the event of the tournament (for the link)
	TournamentName   string
	EventName        string // "" for next_match
	IsHighscore      bool
	SubmissionsEndAt string     // highscore: end of submitting, formatted; otherwise ""
	Match            *MatchData // nil = the team has no playable match yet (tournament_started)
}

// loadTournamentSubject loads what a tournament message is about from the current state;
// false when the message is outdated (match played or paired differently, tournament no
// longer running, the recipient's team disqualified) or not a tournament message.
func (s *Service) loadTournamentSubject(ctx context.Context, message queuedMessage, now time.Time) (tournamentSubject, bool, error) {
	if message.TeamID == nil || message.TournamentID == nil {
		return tournamentSubject{}, false, nil
	}
	teamID := *message.TeamID
	switch message.Kind {
	case kindNextMatch:
		if message.MatchID == nil {
			return tournamentSubject{}, false, nil
		}
		match, isPlayable, err := s.tournaments.GetPlayableMatch(ctx, *message.MatchID, now)
		if err != nil || !isPlayable || !match.HasTeam(teamID) {
			return tournamentSubject{}, false, err
		}
		return newNextMatchSubject(match, teamID, s.location), true, nil
	case kindTournamentStarted:
		tournament, isRunning, err := s.tournaments.GetStartedTournament(ctx, *message.TournamentID)
		if err != nil || !isRunning {
			return tournamentSubject{}, false, err
		}
		if _, isInTournament := tournament.TeamByID(teamID); !isInTournament {
			return tournamentSubject{}, false, nil
		}
		// The first match named when queueing may have been played or re-paired since; the
		// start message then simply names none.
		var firstMatch *tournaments.PlayableMatch
		if message.MatchID != nil {
			match, isPlayable, err := s.tournaments.GetPlayableMatch(ctx, *message.MatchID, now)
			if err != nil {
				return tournamentSubject{}, false, err
			}
			if isPlayable && match.HasTeam(teamID) {
				firstMatch = &match
			}
		}
		return newTournamentStartedSubject(tournament, firstMatch, teamID, s.location), true, nil
	}
	return tournamentSubject{}, false, nil
}

// newTournamentStartedSubject describes a tournament start for a member of teamID;
// firstMatch nil = no playable match to name.
func newTournamentStartedSubject(tournament tournaments.StartedTournament, firstMatch *tournaments.PlayableMatch, teamID int64,
	location *time.Location) tournamentSubject {
	subject := tournamentSubject{
		TournamentID:   tournament.TournamentID,
		EventID:        tournament.EventID,
		TournamentName: tournament.Name,
		EventName:      tournament.EventName,
		IsHighscore:    tournament.Format == competition.FormatHighscore,
	}
	if tournament.SubmissionsEndAt != nil {
		subject.SubmissionsEndAt = web.FormatWeekdayTime(*tournament.SubmissionsEndAt, location)
	}
	if firstMatch != nil {
		if match, isPlaying := newMatchData(*firstMatch, teamID, location); isPlaying {
			subject.Match = &match
		}
	}
	return subject
}

// newNextMatchSubject describes the next match for a member of teamID (who plays in it).
func newNextMatchSubject(match tournaments.PlayableMatch, teamID int64, location *time.Location) tournamentSubject {
	matchData, _ := newMatchData(match, teamID, location)
	return tournamentSubject{
		TournamentID:   match.TournamentID,
		EventID:        match.EventID,
		TournamentName: match.TournamentName,
		Match:          &matchData,
	}
}

// newMatchData names a match from the view of teamID: own team, opponent, label, start of
// the time slot and the orga's note. false if the team does not play in it.
func newMatchData(match tournaments.PlayableMatch, teamID int64, location *time.Location) (MatchData, bool) {
	team, opponent, isPlaying := match.TeamAndOpponent(teamID)
	if !isPlaying {
		return MatchData{}, false
	}
	return MatchData{
		Team:     team.Label,
		Opponent: opponent.Label,
		Label:    match.Label,
		StartsAt: web.FormatWeekdayTime(match.TimeSlotStartsAt, location),
		Note:     match.Note,
	}, true
}

// ---------- Tickets ----------

// loadTicketSubject loads the ticket and the post a personal ticket message is about (for an
// assignment the first post); false when either is gone or the post is an internal note – an
// internal note never leaves the orga pages, on no channel and for no kind.
func (s *Service) loadTicketSubject(ctx context.Context, message queuedMessage) (support.Ticket, support.Post, bool, error) {
	ticket, isFound, err := s.loadTicket(ctx, message)
	if err != nil || !isFound {
		return support.Ticket{}, support.Post{}, false, err
	}
	post, isFound, err := s.loadPost(ctx, message, ticket.ID)
	if err != nil || !isFound || post.IsInternalNote {
		return support.Ticket{}, support.Post{}, false, err
	}
	return ticket, post, true, nil
}
