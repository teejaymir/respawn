// The kinds of messages with what follows from a kind alone – subject, topic, lifetime –, the reasons why a message
// is not sent and the limits of the queue.

package notifications

import (
	"slices"
	"time"

	"respawn/internal/circulars"
)

// ---------- Kinds ----------

// Kinds of queued messages (column notification_messages.kind). Channel posts exist on Discord
// only; support_team_ticket_created and the event kinds on e-mail and push only, circular_mail
// on e-mail only, news_published on push only.
const (
	kindTournamentStarted           = "tournament_started"              // personal message: the tournament has begun
	kindNextMatch                   = "next_match"                      // personal message: the next match begins
	kindTournamentTeamDissolved     = "tournament_team_dissolved"       // personal message: the captain dissolved the recipient's team
	kindTournamentMemberRemoved     = "tournament_member_removed"       // personal message: the captain removed the recipient from the team
	kindTournamentCaptainAssigned   = "tournament_captain_assigned"     // personal message: the recipient became captain of the team
	kindChannelTournamentStarted    = "channel_tournament_started"      // post in the Discord announcement channel
	kindChannelTicketCreated        = "channel_ticket_created"          // post in the Discord ticket channel: new ticket
	kindChannelTicketUserReply      = "channel_ticket_user_reply"       // post in the Discord ticket channel: the author answered
	kindTicketAssigned              = "ticket_assigned"                 // personal message to the new assignee
	kindTicketUserReply             = "ticket_user_reply"               // personal message to the assignee: the author answered
	kindTicketStaffReply            = "ticket_staff_reply"              // personal message to the author: the orga answered
	kindSupportTeamTicketCreated    = "support_team_ticket_created"     // personal message to the support team: new ticket
	kindEventRegistered             = "event_registered"                // personal message: registered for an event
	kindEventPaymentCompleted       = "event_payment_completed"         // personal message: the entry fee arrived (PayPal)
	kindEventPaymentRefunded        = "event_payment_refunded"          // personal message: the orga refunded the entry fee
	kindEventPaymentReceived        = "event_payment_received"          // personal message: someone else paid the recipient's entry fee
	kindEventPaymentRefundedToPayer = "event_payment_refunded_to_payer" // personal message to the payer: the entry fee of someone they paid for was refunded
	kindEventSeatSelectionOpened    = "event_seat_selection_opened"     // personal message: the seat selection has opened
	kindEventSeatChanged            = "event_seat_changed"              // personal message: the orga changed the recipient's seat
	kindCircularMail                = circulars.MailTemplateName        // a circular mail of the orga
	kindNewsPublished               = "news_published"                  // personal message (push only): a news post was published
	kindChannelNewsPublished        = "channel_news_published"          // post in the Discord news channel: a news post was published
)

// isChannelPostKind reports whether a kind is a post in a Discord server channel (no recipient).
func isChannelPostKind(kind string) bool {
	return kind == kindChannelTournamentStarted || kind == kindChannelTicketCreated || kind == kindChannelTicketUserReply ||
		kind == kindChannelNewsPublished
}

// teamChangeKinds are the kinds that tell a member about a change of a tournament team that its
// captain made (team_name for a dissolved team, team_id for a new captain, both for a removed member: the team may be
// dissolved before the message goes out). A newer message of any of them replaces a waiting one (service_team_changes.go).
var teamChangeKinds = []string{kindTournamentTeamDissolved, kindTournamentMemberRemoved, kindTournamentCaptainAssigned}

// isTeamChangeKind reports whether a kind is one of teamChangeKinds.
func isTeamChangeKind(kind string) bool {
	return slices.Contains(teamChangeKinds, kind)
}

// isTicketKind reports whether a kind is about a support ticket (column ticket_id).
func isTicketKind(kind string) bool {
	switch kind {
	case kindChannelTicketCreated, kindChannelTicketUserReply, kindTicketAssigned, kindTicketUserReply, kindTicketStaffReply,
		kindSupportTeamTicketCreated:
		return true
	}
	return false
}

// isEventKind reports whether a kind is about an event registration, its payment or its seat
// (column event_id).
func isEventKind(kind string) bool {
	return kind == kindEventRegistered || isEventPaymentKind(kind) || isEventSeatKind(kind)
}

// isEventSeatKind reports whether a kind is about the seat selection of an event.
func isEventSeatKind(kind string) bool {
	return kind == kindEventSeatSelectionOpened || kind == kindEventSeatChanged
}

// isEventPaymentKind reports whether a kind is about the payment of an entry fee.
func isEventPaymentKind(kind string) bool {
	switch kind {
	case kindEventPaymentCompleted, kindEventPaymentRefunded, kindEventPaymentReceived, kindEventPaymentRefundedToPayer:
		return true
	}
	return false
}

// isCircularKind reports whether a kind is a circular mail (column circular_mail_id).
func isCircularKind(kind string) bool {
	return kind == kindCircularMail
}

// isNewsKind reports whether a kind is about a news post (column news_id): the personal push
// message and the post in the Discord news channel.
func isNewsKind(kind string) bool {
	return kind == kindNewsPublished || kind == kindChannelNewsPublished
}

// isBulkKind reports whether a kind goes to many recipients at once (a circular mail, a news
// push): the queue sends the personal notifications (next match, tickets) before these.
func isBulkKind(kind string) bool {
	return isCircularKind(kind) || kind == kindNewsPublished
}

// lifetimeOf is how long a message of the kind waits at most before it is dropped as expired.
func lifetimeOf(kind string) time.Duration {
	switch {
	case isCircularKind(kind):
		return circularMessageLifetime
	case isTicketKind(kind):
		return ticketMessageLifetime
	case isNewsKind(kind):
		return newsMessageLifetime
	case isEventKind(kind), isTeamChangeKind(kind):
		return eventMessageLifetime
	}
	return messageLifetime
}

// topicOf is the notification topic whose preference decides about a personal message of the kind.
func topicOf(kind string) string {
	switch {
	case isCircularKind(kind):
		return TopicCirculars
	case isNewsKind(kind):
		return TopicNews
	case kind == kindSupportTeamTicketCreated:
		return TopicSupportTeam
	case isEventKind(kind):
		return TopicEvents
	case isTicketKind(kind):
		return TopicSupport
	}
	return TopicTournaments
}

// ---------- Reasons and limits ----------

// Reasons why a message was not sent (column notification_messages.dropped_reason); the admin
// page turns them into text.
const (
	DropReasonExpired               = "expired"                 // not sent within the lifetime of its kind
	DropReasonOutdated              = "outdated"                // match played or paired differently, tournament stopped, team disqualified or changed again, ticket reassigned
	DropReasonNotLinked             = "not_linked"              // link gone or account locked
	DropReasonNotificationsOff      = "notifications_off"       // the member switched the topic off for the channel (preference)
	DropReasonNotInGuild            = "not_in_guild"            // the member is not on the Discord server
	DropReasonDirectMessagesBlocked = "direct_messages_blocked" // Discord refused the direct message (50007)
	DropReasonChannelMissing        = "channel_missing"         // no announcement, ticket or news channel set, or Discord does not know it
	DropReasonSwitchedOff           = "switched_off"            // the kind of message was switched off for the channel (Admin → Discord)
	DropReasonRejected              = "rejected"                // the channel refused the message otherwise (Discord 4xx, SMTP 5xx; details in the log)
	DropReasonAccountInactive       = "account_inactive"        // e-mail: the account is locked or gone
	DropReasonEmailUnconfirmed      = "email_unconfirmed"       // e-mail: the address is not (or no longer) confirmed
	DropReasonNotSubscribed         = "not_subscribed"          // push: the account has no device any more (all were gone)
)

// Limits of the queue.
const (
	messageLifetime         = 2 * time.Hour      // a tournament message not sent by then is dropped
	ticketMessageLifetime   = 24 * time.Hour     // a ticket message not sent by then is dropped (answers stay relevant longer)
	eventMessageLifetime    = 24 * time.Hour     // an event mail (registration, payment) not sent by then is dropped
	circularMessageLifetime = 48 * time.Hour     // a circular mail not sent by then is dropped (a large one takes a while)
	newsMessageLifetime     = 24 * time.Hour     // a news push or post not sent by then is dropped (news stays interesting for a day)
	maxMessagesPerRun       = 50                 // at most this many sending attempts per channel and run
	claimDuration           = 5 * time.Minute    // a claimed row is hidden from other runs this long
	finishedRowsMaxAge      = 7 * 24 * time.Hour // sent and dropped rows are deleted after that
)
