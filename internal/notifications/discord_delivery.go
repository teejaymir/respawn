// The Discord channel of the core: which kinds its switches want (Admin → Discord), who gets a
// row queued (linked accounts), and delivering one row – channel posts in the announcement or
// ticket channel, news posts in the news channel, direct messages to linked members (texts in
// discord_texts.go, discord_ticket_texts.go and discord_news_texts.go).

package notifications

import (
	"context"
	"errors"
	"time"

	"respawn/internal/discord"
)

// discordDeliverer delivers the rows of the channel discord through the bot.
type discordDeliverer struct {
	core    *Service // the preferences, the current recipient and the texts
	discord *discord.Service
}

// UseDiscord registers Discord as a channel of the core. Called once while the app is wired,
// before the first run.
func (s *Service) UseDiscord(discordService *discord.Service) {
	s.deliverers = append(s.deliverers, &discordDeliverer{core: s, discord: discordService})
}

// channel is ChannelDiscord.
func (d *discordDeliverer) channel() string {
	return ChannelDiscord
}

// isActive reports whether the Discord connection is switched on.
func (d *discordDeliverer) isActive() bool {
	return d.discord.IsEnabled()
}

// isKindSwitchedOn reports whether the switch under Admin → Discord for the kind is on.
func (d *discordDeliverer) isKindSwitchedOn(kind string) bool {
	return isDiscordKindSwitchedOn(kind, d.discord.Current())
}

// hasPostChannel reports whether the channel for the kind is set: the announcement channel
// (tournaments), the ticket channel (tickets) or the news channel (news).
func (d *discordDeliverer) hasPostChannel(kind string) bool {
	return channelOf(kind, d.discord.Current()) != ""
}

// queueableRecipients returns the accounts that get a Discord message of the kind queued:
// for tournaments linked, active and with the preference "Turniere / Discord" on; for tickets
// every linked account – whether the member wants it is checked when sending (dropped as
// notifications_off, so the orga sees it on the admin page). Whether the member is on the
// server is always checked when sending (not_in_guild).
func (d *discordDeliverer) queueableRecipients(ctx context.Context, kind string, userIDs []int64) (map[int64]bool, error) {
	recipients, err := d.discord.ListNotificationRecipients(ctx, userIDs)
	if err != nil {
		return nil, err
	}
	queueable := make(map[int64]bool, len(recipients))
	if isTicketKind(kind) {
		for userID := range recipients {
			queueable[userID] = true
		}
		return queueable, nil
	}
	wantsMessage, err := d.core.store.listEnabledUsers(ctx, topicOf(kind), ChannelDiscord, userIDs)
	if err != nil {
		return nil, err
	}
	for _, userID := range userIDs {
		recipient, isLinked := recipients[userID]
		queueable[userID] = isWantedRecipient(recipient, isLinked, wantsMessage[userID])
	}
	return queueable, nil
}

// isWantedRecipient reports whether a member gets a tournament message queued: linked, the
// account active and the notification preference on.
func isWantedRecipient(recipient discord.NotificationRecipient, isLinked, isNotificationEnabled bool) bool {
	return isLinked && recipient.IsAccountActive && isNotificationEnabled
}

// isDiscordKindSwitchedOn reports whether the switch under Admin → Discord for the kind is on.
func isDiscordKindSwitchedOn(kind string, settings discord.Settings) bool {
	switch kind {
	case kindNextMatch:
		return settings.NotifiesNextMatch
	case kindTournamentStarted, kindChannelTournamentStarted:
		return settings.NotifiesTournamentStart
	case kindChannelNewsPublished:
		return settings.NotifiesNewsPublished
	case kindChannelTicketCreated:
		return settings.NotifiesTicketCreated
	case kindChannelTicketUserReply:
		return settings.NotifiesTicketUserReply
	case kindTicketAssigned, kindTicketUserReply, kindTicketStaffReply:
		return settings.NotifiesTicketDirectMessages
	case kindTournamentTeamDissolved, kindTournamentMemberRemoved, kindTournamentCaptainAssigned:
		// Told to the one affected member, no switch of its own under Admin → Discord: the
		// member's preference "Turniere / Discord" decides
		return true
	}
	return false
}

// channelOf is the server channel a channel post of the kind goes to ("" = none set): the news
// channel for news, the ticket channel for tickets, otherwise the announcement channel.
func channelOf(kind string, settings discord.Settings) string {
	if kind == kindChannelNewsPublished {
		return settings.NewsChannelID
	}
	if isTicketKind(kind) {
		return settings.TicketChannelID
	}
	return settings.AnnouncementChannelID
}

// ---------- One message ----------

// deliver checks, builds and sends one message on Discord (the core has already dropped what
// is expired or switched off). The error is only for the database or a missing bot token (it
// ends the run); everything Discord answers is an outcome.
func (d *discordDeliverer) deliver(ctx context.Context, message queuedMessage, now time.Time) (deliveryOutcome, error) {
	settings := d.discord.Current()
	if reason := discordDropReason(message, settings); reason != "" {
		return deliveryOutcome{DropReason: reason}, nil
	}
	client, err := d.discord.Client()
	if err != nil {
		return deliveryOutcome{}, err
	}
	if message.RecipientUserID == nil {
		return d.deliverChannelPost(ctx, client, settings, message)
	}
	return d.deliverDirectMessage(ctx, client, message, now)
}

// deliverChannelPost builds and sends a post in a server channel. Ticket and news posts may mention the chosen role (and
// only that one).
func (d *discordDeliverer) deliverChannelPost(ctx context.Context, client *discord.Client, settings discord.Settings,
	message queuedMessage) (deliveryOutcome, error) {
	// A news post carries an absolute link: without the public address (Admin → Darstellung)
	// it waits – the administrator can still set it before the message expires
	if message.Kind == kindChannelNewsPublished && d.core.sitePublicURL() == "" {
		d.core.log.Warn("discord news post waits for the public address (Admin → Darstellung)", "message_id", message.ID)
		return deliveryOutcome{IsRetry: true}, nil
	}
	content, isCurrent, err := d.core.buildChannelPost(ctx, settings, message)
	if err != nil || !isCurrent {
		return deliveryOutcome{DropReason: DropReasonOutdated}, err
	}
	channelID := channelOf(message.Kind, settings)
	var sendError error
	if mentionRoleID := mentionRoleOf(message.Kind, settings); mentionRoleID != "" {
		sendError = client.SendMessageMentioningRole(ctx, channelID, content, mentionRoleID)
	} else {
		sendError = client.SendMessage(ctx, channelID, content)
	}
	outcome := classifySendError(sendError, true)
	d.logRejection(message, outcome, sendError)
	return outcome, nil
}

// deliverDirectMessage checks the recipient, builds the message from the current state and sends it.
func (d *discordDeliverer) deliverDirectMessage(ctx context.Context, client *discord.Client, message queuedMessage,
	now time.Time) (deliveryOutcome, error) {
	// 1. The recipient as it is now (for messages to the assignee: whoever is assigned now), linked, active, wanting
	//    the topic and on the server
	userID, isCurrent, err := d.core.currentRecipient(ctx, message)
	if err != nil || !isCurrent {
		return deliveryOutcome{DropReason: DropReasonOutdated}, err
	}
	recipients, err := d.discord.ListNotificationRecipients(ctx, []int64{userID})
	if err != nil {
		return deliveryOutcome{}, err
	}
	recipient, isLinked := recipients[userID]
	isNotificationEnabled, err := d.core.store.isEnabled(ctx, userID, topicOf(message.Kind), ChannelDiscord)
	if err != nil {
		return deliveryOutcome{}, err
	}
	if reason := recipientDropReason(recipient, isLinked, isNotificationEnabled); reason != "" {
		return deliveryOutcome{DropReason: reason}, nil
	}

	// 2. Build and send
	content, isCurrent, err := d.core.buildDirectMessage(ctx, message, now)
	if err != nil || !isCurrent {
		return deliveryOutcome{DropReason: DropReasonOutdated}, err
	}
	channelID, sendError := sendDirectMessage(ctx, client, recipient.DiscordUserID, recipient.DirectMessageChannelID, content)
	outcome := classifySendError(sendError, false)
	d.rememberDirectMessage(ctx, userID, recipient, channelID, outcome)
	d.logRejection(message, outcome, sendError)
	return outcome, nil
}

// rememberDirectMessage notes at the link of the member the channel that was used ("" = none could be opened) and
// whether Discord said that the member blocks direct messages. The notes are written even when the run is being
// cancelled (recordContext), and failing to write them is only logged: the outcome must still be recorded, or a sent
// message would go out a second time. ErrNotLinked: the member has another Discord account by now, the note does not
// apply to it.
func (d *discordDeliverer) rememberDirectMessage(ctx context.Context, userID int64, recipient discord.NotificationRecipient, channelID string,
	outcome deliveryOutcome) {
	noteContext, cancelNote := recordContext(ctx)
	defer cancelNote()
	if channelID != "" && channelID != recipient.DirectMessageChannelID {
		if err := d.discord.SetDirectMessageChannel(noteContext, userID, recipient.DiscordUserID, channelID); err != nil && !errors.Is(err, discord.ErrNotLinked) {
			d.core.log.Warn("remembering the direct message channel failed", "user_id", userID, "error", err)
		}
	}
	isBlocked := outcome.DropReason == DropReasonDirectMessagesBlocked
	if isBlocked || (outcome.IsSent && recipient.HasBlockedDirectMessages) {
		if err := d.discord.SetBlockedDirectMessages(noteContext, userID, recipient.DiscordUserID, isBlocked); err != nil && !errors.Is(err, discord.ErrNotLinked) {
			d.core.log.Warn("remembering blocked direct messages failed", "user_id", userID, "error", err)
		}
	}
}

// logRejection writes a warning with Discord's status and code when a message was dropped
// as rejected (the admin page only shows the reason).
func (d *discordDeliverer) logRejection(message queuedMessage, outcome deliveryOutcome, sendError error) {
	if outcome.DropReason != DropReasonRejected {
		return
	}
	var apiError *discord.APIError
	if errors.As(sendError, &apiError) {
		d.core.log.Warn("discord rejected a message", "message_id", message.ID, "kind", message.Kind,
			"status", apiError.Status, "code", apiError.Code)
		return
	}
	d.core.log.Warn("discord rejected a message", "message_id", message.ID, "kind", message.Kind, "error", sendError)
}

// discordDropReason decides what can be decided from the row and the Discord settings alone:
// a channel post without its channel. "" = go on.
func discordDropReason(message queuedMessage, settings discord.Settings) string {
	if isChannelPostKind(message.Kind) && channelOf(message.Kind, settings) == "" {
		return DropReasonChannelMissing
	}
	return ""
}

// mentionRoleOf is the role a channel post of the kind mentions: the chosen role for ticket
// and news posts, none for tournament posts ("").
func mentionRoleOf(kind string, settings discord.Settings) string {
	if kind == kindChannelNewsPublished {
		return settings.NewsMentionRoleID
	}
	if isTicketKind(kind) {
		return settings.TicketMentionRoleID
	}
	return ""
}

// recipientDropReason decides whether a direct message may go to the member right now:
// linked with an active account, the topic switched on in the member's notification
// preferences, on the server. "" = yes.
func recipientDropReason(recipient discord.NotificationRecipient, isLinked, isNotificationEnabled bool) string {
	switch {
	case !isLinked || !recipient.IsAccountActive:
		return DropReasonNotLinked
	case !isNotificationEnabled:
		return DropReasonNotificationsOff
	case !recipient.IsGuildMember:
		return DropReasonNotInGuild
	}
	return ""
}

// sendDirectMessage sends content to a Discord user. A remembered channel is used as it is;
// if Discord does not know it any more, it is opened once again. Without one it is opened
// first. Returns the channel that was used (also when sending failed after opening it) so
// the caller can remember it.
func sendDirectMessage(ctx context.Context, client *discord.Client, discordUserID, rememberedChannelID, content string) (string, error) {
	channelID := rememberedChannelID
	if channelID != "" {
		err := client.SendMessage(ctx, channelID, content)
		if !errors.Is(err, discord.ErrNotFound) {
			return channelID, err
		}
	}
	channelID, err := client.CreateDirectMessageChannel(ctx, discordUserID)
	if err != nil {
		return "", err
	}
	return channelID, client.SendMessage(ctx, channelID, content)
}

// classifySendError turns Discord's answer into an outcome: nil = sent; rate limited =
// stop the Discord run; Discord down (5xx), no network or a rejected bot token = try again
// later (the admin may fix the token before the message expires). No answer at all (network,
// timeout) and a rejected token also stop the Discord run, since the next message would fail
// – and wait – the same way; a 5xx may concern one request only. 50007 = direct messages blocked;
// an unknown channel = channel_missing for channel posts; any other refusal = rejected.
// The client reports every status it has no own sentinel for (400 included) as
// ErrUnavailable, so the 4xx check looks at the status of the *discord.APIError.
func classifySendError(err error, isChannelPost bool) deliveryOutcome {
	var apiError *discord.APIError
	isClientError := errors.As(err, &apiError) && apiError.Status >= 400 && apiError.Status < 500
	switch {
	case err == nil:
		return deliveryOutcome{IsSent: true}
	case errors.Is(err, discord.ErrRateLimited):
		return deliveryOutcome{IsRateLimited: true}
	case errors.Is(err, discord.ErrInvalidToken):
		return deliveryOutcome{IsRetry: true, IsChannelUnavailable: true}
	case errors.Is(err, discord.ErrCannotMessageUser):
		return deliveryOutcome{DropReason: DropReasonDirectMessagesBlocked}
	case isChannelPost && errors.Is(err, discord.ErrNotFound):
		return deliveryOutcome{DropReason: DropReasonChannelMissing}
	case isClientError:
		return deliveryOutcome{DropReason: DropReasonRejected}
	case errors.Is(err, discord.ErrUnavailable):
		// without an *APIError Discord did not answer at all
		return deliveryOutcome{IsRetry: true, IsChannelUnavailable: !errors.As(err, &apiError)}
	}
	return deliveryOutcome{DropReason: DropReasonRejected}
}
