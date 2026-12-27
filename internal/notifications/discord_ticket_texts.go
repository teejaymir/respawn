// The texts of the Discord messages about support tickets, built right before sending from the
// current ticket (discordDeliverer in discord_delivery.go). The words are in
// web/templates/messages/notifications.tmpl; subject, names and the excerpt are masked with
// discord.EscapeMarkdown before they go into the template.

package notifications

import (
	"context"
	"strconv"
	"strings"
	"unicode/utf8"

	"respawn/internal/discord"
	"respawn/internal/messages"
	"respawn/internal/support"
)

// maxExcerptLength is the longest excerpt of a ticket text in a direct message
// (characters, before masking – the backslashes are invisible in Discord).
const maxExcerptLength = 300

// ---------- Texts ----------

// ticketChannelPostText is the data of a post in the ticket channel – deliberately without
// the ticket text. Mention is the role mention ("<@&id>", built from a checked snowflake) or "".
type ticketChannelPostText struct {
	Mention  string
	Number   int64
	Subject  string
	Category string // "" = none
	Event    string // "" = none
	Author   string
	Link     string
}

// ticketDirectMessageText is the data of a direct message about a ticket. Author is who
// wrote the post ("" = deleted account); Excerpt at most maxExcerptLength characters.
type ticketDirectMessageText struct {
	Number  int64
	Subject string
	Author  string
	Excerpt string
	Link    string
}

// buildTicketChannelPost builds the text of a post in the ticket channel; false when the
// ticket is gone.
func (s *Service) buildTicketChannelPost(ctx context.Context, settings discord.Settings, message queuedMessage) (string, bool, error) {
	ticket, isFound, err := s.loadTicket(ctx, message)
	if err != nil || !isFound {
		return "", false, err
	}
	return composeTicketChannelPost(message.Kind, ticket, settings, s.sitePublicURL()), true, nil
}

// buildTicketDirectMessage builds the text of a direct message about a ticket; false when
// the message is outdated (loadTicketSubject: ticket or post gone, an internal note).
func (s *Service) buildTicketDirectMessage(ctx context.Context, message queuedMessage) (string, bool, error) {
	ticket, post, isCurrent, err := s.loadTicketSubject(ctx, message)
	if err != nil || !isCurrent {
		return "", false, err
	}
	return composeTicketDirectMessage(message.Kind, ticket, post, s.sitePublicURL()), true, nil
}

// composeTicketChannelPost writes the post in the ticket channel (new ticket or answer of
// the author), mentioning the chosen role when there is one. publicURL is Respawn's address.
func composeTicketChannelPost(kind string, ticket support.Ticket, settings discord.Settings, publicURL string) string {
	text := ticketChannelPostText{
		Number:   ticket.ID,
		Subject:  discord.EscapeMarkdown(ticket.Subject),
		Category: discord.EscapeMarkdown(ticket.CategoryName),
		Event:    discord.EscapeMarkdown(ticket.EventName),
		Author:   discord.EscapeMarkdown(ticket.AuthorNickname),
		Link:     staffTicketLink(publicURL, ticket.ID),
	}
	if settings.TicketMentionRoleID != "" {
		text.Mention = "<@&" + settings.TicketMentionRoleID + ">"
	}
	if kind == kindChannelTicketUserReply {
		return discord.CutMessage(messages.TextWith("notifications.discord_channel_ticket_user_reply", text))
	}
	return discord.CutMessage(messages.TextWith("notifications.discord_channel_ticket_created", text))
}

// composeTicketDirectMessage writes a direct message about a ticket: to the assignee
// (assignment, answer of the author; link to the orga page) or to the author (answer of the
// orga; link to the member page).
func composeTicketDirectMessage(kind string, ticket support.Ticket, post support.Post, publicURL string) string {
	text := ticketDirectMessageText{
		Number:  ticket.ID,
		Subject: discord.EscapeMarkdown(ticket.Subject),
		Author:  discord.EscapeMarkdown(post.AuthorNickname),
		Excerpt: excerptOf(post.Body),
		Link:    staffTicketLink(publicURL, ticket.ID),
	}
	switch kind {
	case kindTicketAssigned:
		return discord.CutMessage(messages.TextWith("notifications.discord_ticket_assigned", text))
	case kindTicketUserReply:
		return discord.CutMessage(messages.TextWith("notifications.discord_ticket_user_reply", text))
	}
	text.Link = memberTicketLink(publicURL, ticket.ID)
	return discord.CutMessage(messages.TextWith("notifications.discord_ticket_staff_reply", text))
}

// excerptOf shortens a ticket text for a Discord direct message (shortenTicketText), then masked.
func excerptOf(body string) string {
	return discord.EscapeMarkdown(shortenTicketText(body))
}

// shortenTicketText shortens a ticket text for a message: whitespace and line breaks become
// single spaces, at most maxExcerptLength characters (a cut one ends with "…"). Unmasked – the
// caller masks it for its channel (Discord markdown; mail templates escape HTML themselves).
func shortenTicketText(body string) string {
	excerpt := strings.Join(strings.Fields(body), " ")
	if utf8.RuneCountInString(excerpt) > maxExcerptLength {
		excerpt = string([]rune(excerpt)[:maxExcerptLength-1]) + "…"
	}
	return excerpt
}

// staffTicketLink is the orga page of a ticket; publicURL is Respawn's checked address.
func staffTicketLink(publicURL string, ticketID int64) string {
	return publicURL + "/management/support/" + strconv.FormatInt(ticketID, 10)
}

// memberTicketLink is the member page of a ticket.
func memberTicketLink(publicURL string, ticketID int64) string {
	return publicURL + "/support/" + strconv.FormatInt(ticketID, 10)
}
