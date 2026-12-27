// The texts of the Discord tournament messages: built right before sending from the current
// state of the tournament (discordDeliverer in discord_delivery.go; ticket texts in
// discord_ticket_texts.go). The words are in web/templates/messages/notifications.tmpl; every value a user typed (tournament, event and
// team names, the orga's note) is masked with discord.EscapeMarkdown before it goes into the
// template, so it can neither format the message nor fake a link.

package notifications

import (
	"context"
	"strconv"
	"time"

	"respawn/internal/discord"
	"respawn/internal/messages"
	"respawn/internal/tournaments"
	"respawn/internal/tournaments/competition"
	"respawn/web"
)

// tournamentStartedText is the data of the direct message on a tournament start. Match is
// nil when the team has no playable match yet; SubmissionsEndAt is set for highscore. All
// values are masked.
type tournamentStartedText struct {
	Tournament       string
	Link             string
	IsHighscore      bool
	SubmissionsEndAt string
	Match            *MatchData
}

// nextMatchText is the data of the direct message on the next match (values masked).
type nextMatchText struct {
	Tournament string
	Link       string
	Match      MatchData
}

// channelPostText is the data of the post in the announcement channel.
type channelPostText struct {
	Tournament       string
	Event            string
	TeamCount        int
	IsSinglePlayer   bool
	IsHighscore      bool
	SubmissionsEndAt string
	Link             string
}

// ---------- Building from the current state ----------

// buildDirectMessage builds the text of a direct message from the current state; false when
// the message is outdated (loadTournamentSubject, loadTicketSubject).
func (s *Service) buildDirectMessage(ctx context.Context, message queuedMessage, now time.Time) (string, bool, error) {
	if isTicketKind(message.Kind) {
		return s.buildTicketDirectMessage(ctx, message)
	}
	if isTeamChangeKind(message.Kind) {
		return s.buildTeamChangeDirectMessage(ctx, message)
	}
	subject, isCurrent, err := s.loadTournamentSubject(ctx, message, now)
	if err != nil || !isCurrent {
		return "", false, err
	}
	if message.Kind == kindNextMatch {
		return composeNextMatch(subject, s.sitePublicURL()), true, nil
	}
	return composeTournamentStarted(subject, s.sitePublicURL()), true, nil
}

// buildChannelPost builds the text of a channel post; false when the tournament is no
// longer running or its event has been restricted meanwhile, the ticket is gone or the news
// post is no longer current.
func (s *Service) buildChannelPost(ctx context.Context, settings discord.Settings, message queuedMessage) (string, bool, error) {
	if isTicketKind(message.Kind) {
		return s.buildTicketChannelPost(ctx, settings, message)
	}
	if message.Kind == kindChannelNewsPublished {
		return s.buildNewsChannelPost(ctx, settings, message)
	}
	if message.TournamentID == nil {
		return "", false, nil
	}
	tournament, isRunning, err := s.tournaments.GetStartedTournament(ctx, *message.TournamentID)
	if err != nil || !isRunning || tournament.IsEventRestricted {
		return "", false, err
	}
	return composeChannelPost(tournament, s.sitePublicURL(), s.location), true, nil
}

// ---------- Composing ----------

// composeTournamentStarted writes the direct message on a tournament start.
func composeTournamentStarted(subject tournamentSubject, publicURL string) string {
	text := tournamentStartedText{
		Tournament:       discord.EscapeMarkdown(subject.TournamentName),
		Link:             tournamentLink(publicURL, subject.EventID, subject.TournamentID),
		IsHighscore:      subject.IsHighscore,
		SubmissionsEndAt: subject.SubmissionsEndAt,
	}
	if subject.Match != nil {
		match := escapeMatch(*subject.Match)
		text.Match = &match
	}
	return discord.CutMessage(messages.TextWith("notifications.discord_tournament_started", text))
}

// composeNextMatch writes the direct message on the next match.
func composeNextMatch(subject tournamentSubject, publicURL string) string {
	text := nextMatchText{
		Tournament: discord.EscapeMarkdown(subject.TournamentName),
		Link:       tournamentLink(publicURL, subject.EventID, subject.TournamentID),
	}
	if subject.Match != nil {
		text.Match = escapeMatch(*subject.Match)
	}
	return discord.CutMessage(messages.TextWith("notifications.discord_next_match", text))
}

// composeChannelPost writes the post in the announcement channel.
func composeChannelPost(tournament tournaments.StartedTournament, publicURL string, location *time.Location) string {
	text := channelPostText{
		Tournament:     discord.EscapeMarkdown(tournament.Name),
		Event:          discord.EscapeMarkdown(tournament.EventName),
		TeamCount:      tournament.TeamCount,
		IsSinglePlayer: tournament.IsSinglePlayer,
		IsHighscore:    tournament.Format == competition.FormatHighscore,
		Link:           tournamentLink(publicURL, tournament.EventID, tournament.TournamentID),
	}
	if tournament.SubmissionsEndAt != nil {
		text.SubmissionsEndAt = web.FormatWeekdayTime(*tournament.SubmissionsEndAt, location)
	}
	return discord.CutMessage(messages.TextWith("notifications.discord_channel_tournament_started", text))
}

// escapeMatch masks the values of a match that users typed (team names, the orga's note);
// the label is built by Respawn from the bracket.
func escapeMatch(match MatchData) MatchData {
	match.Team = discord.EscapeMarkdown(match.Team)
	match.Opponent = discord.EscapeMarkdown(match.Opponent)
	match.Note = discord.EscapeMarkdown(match.Note)
	return match
}

// tournamentLink is the public page of a tournament. publicURL is Respawn's address from
// Admin → Darstellung (checked to be http(s):// without a trailing slash), the rest are IDs.
func tournamentLink(publicURL string, eventID, tournamentID int64) string {
	return publicURL + "/events/" + strconv.FormatInt(eventID, 10) + "/tournaments/" + strconv.FormatInt(tournamentID, 10)
}
