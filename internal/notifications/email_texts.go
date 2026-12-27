// The data of the notification mails, built right before sending from the current state
// (emailDeliverer in email_delivery.go). The words are in web/templates/mail/<kind>.txt (subject
// and text) and .html; each mail template is named like its kind. Values typed by users stay
// unchanged here: the HTML part is rendered with html/template, which escapes them, and the
// text part is plain text where markup has no effect.

package notifications

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"respawn/internal/attendance"
	"respawn/internal/events"
	"respawn/internal/support"
	"respawn/web"
)

// emailContent is what the deliverer hands to mail.Service.SendTemplateWithin: the template (= the kind) and
// its data (.Data in the template).
type emailContent struct {
	templateName string
	data         any
}

// TournamentEmailData feeds tournament_started and next_match. Match is nil when the team has
// no playable match yet (tournament start); SubmissionsEndAt is set for highscore.
type TournamentEmailData struct {
	Tournament       string
	Event            string // "" when unknown (next match)
	Link             string // the public tournament page
	IsHighscore      bool
	SubmissionsEndAt string
	Match            *MatchData
}

// TicketEmailData feeds the ticket mails. Author is who wrote the post the mail is about
// ("" = deleted account); Excerpt at most maxExcerptLength characters; Link the orga page
// (/management/support/{id}) or, for the author, the member page (/support/{id}).
type TicketEmailData struct {
	Number   int64
	Subject  string
	Author   string
	Excerpt  string
	Category string // "" = none
	Event    string // "" = none; always "" for the author
	Link     string
}

// EventEmailData feeds event_registered. Location and Address are "" without a location.
type EventEmailData struct {
	Event    string
	Period   string // "Sa., 14.11.2026, 10:00 – So., 15.11.2026, 18:00 Uhr"
	Location string
	Address  string // "Hauptstraße 1, 12345 Musterstadt"
	Status   string // attendance.StatusLabel: angemeldet, bezahlt, Orga
	Link     string // the public event page
}

// buildEmail builds the content of a mail from the current state; false when the message is
// outdated (match played or paired differently, tournament stopped, team disqualified, ticket
// or post gone, an internal note, the recipient no longer registered for the event, the
// payment refunded or paid again in the meantime, the seat selection closed or a newer seat mail
// waiting – see service_seats.go, the news post no longer public or its switch off – see
// service_news.go; news only go by push). A circular mail is never outdated, its text is frozen.
// publicURL is Respawn's checked address (absolute links).
func (s *Service) buildEmail(ctx context.Context, message queuedMessage, publicURL string, now time.Time) (emailContent, bool, error) {
	switch {
	case isTeamChangeKind(message.Kind):
		return s.buildTeamChangeEmail(ctx, message, publicURL)
	case isCircularKind(message.Kind):
		return s.buildCircularEmail(ctx, message, publicURL)
	case isNewsKind(message.Kind):
		return s.buildNewsContent(ctx, message, publicURL)
	case isEventSeatKind(message.Kind):
		return s.buildSeatEmail(ctx, message, publicURL, now)
	case isEventPaymentKind(message.Kind):
		return s.buildEventPaymentEmail(ctx, message, publicURL)
	case isEventKind(message.Kind):
		return s.buildEventEmail(ctx, message, publicURL)
	case isTicketKind(message.Kind):
		return s.buildTicketEmail(ctx, message, publicURL)
	}
	return s.buildTournamentEmail(ctx, message, publicURL, now)
}

// ---------- Tournaments ----------

// buildTournamentEmail builds tournament_started or next_match for the recipient's team
// (loadTournamentSubject decides whether it is still current).
func (s *Service) buildTournamentEmail(ctx context.Context, message queuedMessage, publicURL string, now time.Time) (emailContent, bool, error) {
	subject, isCurrent, err := s.loadTournamentSubject(ctx, message, now)
	if err != nil || !isCurrent {
		return emailContent{}, false, err
	}
	data := TournamentEmailData{
		Tournament:       subject.TournamentName,
		Event:            subject.EventName,
		Link:             tournamentLink(publicURL, subject.EventID, subject.TournamentID),
		IsHighscore:      subject.IsHighscore,
		SubmissionsEndAt: subject.SubmissionsEndAt,
		Match:            subject.Match,
	}
	return emailContent{templateName: message.Kind, data: data}, true, nil
}

// ---------- Tickets ----------

// buildTicketEmail builds a ticket mail: to the assignee (assignment, answer of the author),
// to the support team (new ticket) – both with the orga link – or to the author (answer of the
// orga, member link). Ticket and post come from loadTicketSubject (no internal notes).
func (s *Service) buildTicketEmail(ctx context.Context, message queuedMessage, publicURL string) (emailContent, bool, error) {
	ticket, post, isCurrent, err := s.loadTicketSubject(ctx, message)
	if err != nil || !isCurrent {
		return emailContent{}, false, err
	}
	return composeTicketEmail(message.Kind, ticket, post, publicURL), true, nil
}

// composeTicketEmail puts ticket and post into the data of the mail (see buildTicketEmail).
func composeTicketEmail(kind string, ticket support.Ticket, post support.Post, publicURL string) emailContent {
	data := TicketEmailData{
		Number:   ticket.ID,
		Subject:  ticket.Subject,
		Author:   post.AuthorNickname,
		Excerpt:  shortenTicketText(post.Body),
		Category: ticket.CategoryName,
		Event:    ticket.EventName,
		Link:     staffTicketLink(publicURL, ticket.ID),
	}
	if kind == kindTicketStaffReply {
		data.Link = memberTicketLink(publicURL, ticket.ID)
		data.Event = "" // the orga can set a restricted event the author may not see
	}
	return emailContent{templateName: kind, data: data}
}

// ---------- Events ----------

// buildEventEmail builds event_registered from the event and the recipient's registration as
// they are now (the status may have changed since; a withdrawn registration is outdated).
func (s *Service) buildEventEmail(ctx context.Context, message queuedMessage, publicURL string) (emailContent, bool, error) {
	if message.EventID == nil || message.RecipientUserID == nil {
		return emailContent{}, false, nil
	}
	event, err := s.events.Get(ctx, *message.EventID, *message.RecipientUserID)
	if errors.Is(err, events.ErrNotFound) {
		return emailContent{}, false, nil
	}
	if err != nil || !event.IsAttending() {
		return emailContent{}, false, err
	}
	data := EventEmailData{
		Event:  event.Name,
		Period: web.FormatPeriod(event.StartsAt, event.EndsAt, s.location),
		Status: attendance.StatusLabel(event.ViewerStatus),
		Link:   publicURL + "/events/" + strconv.FormatInt(event.ID, 10),
	}
	if event.HasLocation() {
		data.Location = event.LocationName
		data.Address = joinAddress(event.LocationStreet, strings.TrimSpace(event.LocationPostalCode+" "+event.LocationCity))
	}
	return emailContent{templateName: kindEventRegistered, data: data}, true, nil
}

// joinAddress joins the non-empty parts of an address with ", ".
func joinAddress(parts ...string) string {
	var nonEmpty []string
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			nonEmpty = append(nonEmpty, part)
		}
	}
	return strings.Join(nonEmpty, ", ")
}
