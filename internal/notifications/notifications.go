// Package notifications is the notification core: it finds out once what members have to be
// told (tournament starts, next matches, support tickets, event registrations and payments) or takes
// it from the orga (circular mails), decides per
// member and channel whether a message goes out, queues it and hands it to the deliverer of
// its channel. Channels are Discord (bot, internal/discord), e-mail (internal/mail) and Web Push
// (messages on the members' devices, internal/webpush); a further channel only needs a
// deliverer, the rest stays as it is.
//
// The layers: only Store has SQL (store.go, one store_*.go per task). Service has the use cases, one service_*.go per
// subject – service.go is the run and the baseline –, and opens the transactions that queue messages. The admin pages
// (messages_admin.go) only read, through Service. kinds.go lists the kinds of messages with their lifetimes, topics
// and the reasons for dropping one.
//
// The parts:
//   - Topics and channels (this file): what a notification is about (tournaments, support,
//     support_team, events, circulars, news) and how it arrives (discord, email, push). Not every pair
//     exists (HasCell): Discord has tournaments and support only – new tickets go to its ticket
//     channel instead of support_team, events have no Discord message, and the post in the
//     news channel has no switch per account; e-mail carries every topic but news (it never
//     mails news – a circular mail is the orga's way to do that), push every topic but circulars.
//     support_team is only offered to accounts with support.manage (IsCellOffered).
//   - Preferences (service_preferences.go): one switch per member, topic and channel in
//     notification_preferences. A missing row means the default of the cell
//     (IsEnabledByDefault): Discord and push all on (whoever links the bot or adds a device
//     wants its messages); e-mail support, events and circulars on, tournaments and
//     support_team off.
//     Whether a channel can be used at all (Discord linked, e-mail address confirmed, a device
//     added) is the business of its deliverer.
//   - Detection (service_tournaments.go, service_tickets.go, service_events.go …): the tournament scan (rules 1–2
//     below) with the baseline (rule 3, service.go), changed tickets (rule 4), registrations, payments and seats
//     (rule 5), team changes (rule 12) and news (rule 13). What a scan finds is recorded as announced
//     (store_announcements.go), so it is recognised once. Then it is fanned
//     out: one row in notification_messages per recipient and per active channel whose
//     switches want the kind (the deliverer decides which accounts get a row queued).
//   - Queueing (store_queue.go, store_subjects.go): lock the subject, leave out what was deleted meanwhile, write the
//     rows – always in this order and through queueMessagesInTx.
//   - Delivery (service_sending.go, delivery.go): the queue is shared, every row carries its channel and
//     is delivered by that channel's deliverer: Discord (discord_delivery.go, texts in
//     discord_*texts.go), e-mail (email_delivery.go, data in email_texts.go, words in
//     web/templates/mail/<kind>.*) and push (push_delivery.go; it builds the same data as the
//     mail – with relative links – and push_texts.go turns it into a short title and text, words
//     in web/templates/messages/push.tmpl). What a tournament or ticket message is about is loaded once for all channels
//     (subjects.go). Rows of a channel without an active deliverer are never claimed.
//   - Admin → Discord → Nachrichten, Admin → E-Mail → Nachrichten and Admin → Web-Push →
//     Nachrichten (messages_admin.go, data in service_messages.go) show the rows of their channel, and name the subject
//     of a row only to who may open its page.
//
// The rules (they apply while at least one channel is active – discord.Service.IsEnabled(), mail.Service.IsEnabled()
// or webpush.Service.IsEnabled(); with none active nothing happens at all):
//
//  1. Tournament start: running, time slot 1 has begun and the log entry "started" is not in
//     notification_tournament_announcements yet → on Discord a channel post (when a channel is
//     set) and a direct message to every member of every team that is not disqualified
//     (linked, account active, preference "Turniere / Discord" on); by e-mail a mail to every
//     such member with a confirmed address and "Turniere / E-Mail" on (off by default). If the team's first match
//     can be played already, the message names it and that pairing counts as announced.
//     Highscore: the message names the end of submitting.
//
//  2. Next match: pending, both teams set and not disqualified, tournament running, the time
//     slot of the match has begun and the pairing (match, team 1, team 2) is not in
//     notification_match_announcements yet → a message to the members of both teams. Byes,
//     walkovers and skipped matches are never pending, so they get nothing.
//
//  3. Baseline: whenever a channel or a kind of tournament message is switched on, the channel
//     moves notification_settings.enabled_at to now (MoveBaseline; Discord through the hook
//     discord.Service.SetNotificationsSwitchedOnListener, e-mail and push through
//     SetSwitchedOnListener of their services). MoveBaseline records everything that runs at that
//     moment as announced – no flood in the middle of an event. Before, it queues what is due for
//     the channels that are active already, so the shared baseline never swallows their
//     announcements. What begins afterwards is announced on every channel by the next run.
//
//  4. Support tickets (service_tickets.go): internal/support reports committed changes to
//     QueueTicketMessages (wired in internal/app); each switch under Admin → Discord gates
//     its kind when queueing and again when sending.
//     - new ticket → post in the ticket channel ("Neue Tickets im Kanal");
//     - answer of the author → post in the ticket channel ("Antworten der User im Kanal")
//     and a direct message to the current assignee;
//     - assignment → a direct message to the new assignee, never when assigning oneself;
//     - public answer of the orga → a direct message to the author. Internal notes never
//     reach anyone (support does not even report them).
//     Nobody gets a message about their own action. Channel posts carry no ticket text
//     (the channel may be visible to many): number, subject, category, event, author and the
//     link /management/support/{id}; they mention the chosen role, and only that one. Direct
//     messages carry an excerpt of at most 300 characters and the link /management/support/{id}
//     (orga) or /support/{id} (author). The message about an answer of the author goes
//     to whoever is assigned when it is sent; a changed assignment drops the assignment
//     message as outdated (the new one has its own), and so does an assignee who may not handle
//     tickets any more (support.Service.CanHandleTickets). Preference "Support / Discord" off →
//     dropped as notifications_off. By e-mail the same personal messages go out (no posts),
//     and a new ticket also goes to every active member of the support team (management.access and
//     support.manage) except its author – topic support_team, off by default. After queueing,
//     a signal (Wakeups) lets cmd/server send at once instead of waiting for the next minute.
//
//  5. Event registrations, payments and seats (service_events.go, service_payments.go, service_seats.go):
//     internal/events reports a new registration – the member's own or one by the orga, never a
//     status change – to QueueEventRegistration (wired in internal/app); internal/payments
//     reports a completed or refunded payment of the entry fee to QueueEventPayment (wired in
//     internal/app); internal/seats reports a seat the orga changed to QueueEventSeatChange (wired
//     in internal/app); the scan announces each opening of a seat selection once (to the
//     participants without a seat who may pick one; the baseline records open windows). E-mail needs a confirmed
//     address and "Events / E-Mail" on, push a device and "Events / Push" on (both on by default);
//     Discord has none. A payment message is outdated when the payment or share its row points to
//     (event_payment_id, event_payment_share_id) no longer has the status it reports (e.g. refunded
//     before "Zahlung eingegangen" went out) or belongs to somebody else; a seat message when the window
//     closed, the recipient has a seat already or a newer seat message waits.
//
//  6. E-mail only goes to active accounts with a confirmed address (users.email_confirmed_at;
//     changing the address empties it), checked when queueing and when sending (dropped as
//     account_inactive, email_unconfirmed, notifications_off). Texts are built from the
//     current state with absolute links from the public address (Admin → Darstellung; without
//     it the mail waits); ticket excerpts have at most 300 characters, internal notes never
//     go out. SMTP 4xx, no connection, timeouts → next attempt with the backoff below; 5xx for
//     the recipient or the message → dropped as rejected. Every attempt is recorded as the
//     last mail result (Admin → E-Mail), except a failure because the run itself was cancelled (shutdown).
//
//  7. The queue (notification_messages) stores channel, kind and references, never a finished
//     text. The deliverer builds the text from the current state right before sending and
//     drops the message when it is outdated (match played or paired differently, team
//     disqualified, ticket assigned to someone else); a deleted ticket or post deletes its
//     rows (CASCADE).
//
//  8. Sending: every channel on its own and side by side, at most 50 messages per channel and
//     run, personal notifications before circular mails and news pushes; a row older than 2 hours (tournament
//     start, next match), 24 hours (team changes, tickets, events, news) or 48 hours (circular mails) or of a kind its channel switched
//     off is dropped by the core. A failure of the channel itself (Discord 429,
//     no answer, bot token refused; mail server unreachable, timeout, TLS, login) ends the
//     run of that channel only, the rest of its rows wait untouched. Discord: 5xx or no network
//     → next attempt after 1, 2, 5, 10, 10 … minutes; 50007 (direct messages blocked) → dropped and
//     discord_links.has_blocked_direct_messages set; not on the server, link gone,
//     preference off → dropped. Every Discord message goes out with allowed_mentions
//     {"parse": []} (ticket posts with a role: plus exactly that role), user values masked
//     (discord.EscapeMarkdown), at most 2000 characters (discord.CutMessage).
//
//  9. Sent and dropped rows are deleted after 7 days; those of circular mails stay, their
//     report reads them.
//
//  10. Push (push_delivery.go): the same personal kinds as e-mail, to every device of an active
//     account that has at least one and the topic switched on ("<topic> / Push", on by default).
//     The message is built like the mail (so it is outdated in the same cases), but short and
//     without ticket excerpts – it shows on a lock screen – and with a path of the site as
//     link, so the public address is not needed. The device list is read when sending: a push
//     service that says "gone" deletes that device, a message that reached at least one device is
//     sent; if every device was gone it is dropped as not_subscribed; 429, 5xx or no connection →
//     next attempt with the backoff (no connection stops the push channel for this run); any
//     other refusal → rejected. A host that only the device names and that cannot be reached counts like "try again
//     later" and stops nothing. The time to live follows the message's own expiry.
//
//  11. Circular mails (service_circulars.go): internal/circulars decides who a mail is for and
//     freezes it; the core is its queue (circulars.MailQueue): it says who can be reached (rule 6,
//     topic circulars), queues one row per recipient in the transaction of the sending and sums
//     the rows up for the report. E-mail only; the text is the stored circular mail. Every run
//     starts by sending the planned circular mails that are due; while the mail server is off
//     or the public address missing they stay planned (nothing at all runs with no channel).
//
//  12. Team changes (service_team_changes.go): internal/tournaments reports a team the captain dissolved,
//     a member the captain removed and a captaincy handed over (hook TeamChanged, wired in
//     internal/app) to QueueTournamentTeamChange: one personal message to each affected member
//     (never the acting captain) on every channel, topic "tournaments", queued in one transaction.
//     Per recipient, tournament and channel at most one of these messages waits: a newer change
//     drops the waiting message as outdated and takes its place, an older change that arrives
//     late is not queued. created_at is the moment of the change. If the replaced message is
//     claimed for sending already, both go out. A recipient or tournament that is gone by then is left
//     out without an error; a missing team only leaves out the message to a new captain.
//     The messages about a dissolved team and about a removal outlive the team: the row carries its
//     name (team_name). A dissolved team has no team_id, a removal has one while the team exists.
//     A removal is outdated once the member is back in the team, a captaincy once the person is
//     no longer captain.
//
//  13. News (service_news.go): every run looks for posts that became public within the last
//     24 hours, have the switch "notifies_on_publish" on and are not in
//     notification_news_announcements yet. Each such post is recorded once and queued in one
//     transaction: a post in the Discord news channel (kind channel_news_published, part of the
//     Discord channel; no switch per account) and one push message (news_published, topic news,
//     "News / Push" on by default) to every active account with a device. News never go by
//     e-mail. A message is outdated when the post is no longer public (back to draft, deleted) or
//     its switch was turned off. Editing, pinning or publishing again never announces a post a
//     second time. The baseline records the posts of the last day as announced, so switching a
//     channel on never catches up. Sending puts news pushes after the personal messages (bulk).
//
// Queueing is safe against concurrent runs: the INSERT … ON CONFLICT DO NOTHING of the
// announcement decides, and only the transaction that inserted it queues the messages.
// Sending claims its rows (FOR UPDATE SKIP LOCKED) for claimDuration and starts no attempt
// that could outlast the claim, so two runs never send the same row; outcomes are recorded even
// while the run is being cancelled (shutdown), so an accepted message is not sent again.
//
// Who calls it: internal/app builds the Service, registers the deliverers (UseDiscord,
// UseEmail, UseWebPush) and adds it to the hooks of the services (internal/hooks): QueueTicketMessages
// to support.Service.TicketChanged, QueueEventPayment to payments.Service.PaymentChanged, QueueEventSeatChange to
// seats.Service.SeatChanged, RequestRun to news.Service.Published. It also hands NewsAnnouncedAt to internal/news, MoveBaseline to
// internal/discord, internal/mail and internal/webpush, which call it before a channel is switched on,
// and the Service itself to circulars.Service.UseQueue as the queue of the circular mails.
// internal/app adds QueueEventRegistration to the hook Registered of internal/events.
// internal/app offers
// RunNotificationTasks, which the ticker in cmd/server runs every minute and whenever Wakeups signals
// (the integration tests call it directly). The block "Benachrichtigungen" under Mein Konto
// (internal/account) reads and sets the preferences.
//
// Import directions: notifications imports discord, mail, webpush, support, tournaments, events, payments, seats,
// circulars, news, auth (accounts, guard of the admin pages), messages and web. Nothing it imports may import it:
// internal/discord, internal/mail and internal/webpush take a function instead (they must not know the topics),
// internal/support, internal/events, internal/payments, internal/seats, internal/tournaments and internal/news have a
// hook, internal/circulars an interface (MailQueue). Only internal/app,
// internal/server and internal/account import notifications. It reads the tournament tables
// only through tournaments.Service, the tickets through support.Service, events through events.Service,
// news through news.Service, payments through payments.Service, seats through seats.Service, circular mails through circulars.Service,
// accounts through auth.Store and the links through discord.Service (the admin pages only join names
// for display); its own tables are
// notification_preferences, notification_settings, notification_tournament_announcements,
// notification_match_announcements, notification_seat_selection_announcements,
// notification_news_announcements and notification_messages.
package notifications

import (
	"errors"
	"slices"
)

// ---------- Topics and channels ----------

// Topics: what a notification is about (column notification_preferences.topic).
const (
	TopicTournaments = "tournaments"  // tournament start, next match
	TopicSupport     = "support"      // answers on own tickets; for the orga assignments and answers of the author
	TopicSupportTeam = "support_team" // new tickets to everyone with support.manage (e-mail and push)
	TopicEvents      = "events"       // event registration, payment, seat (e-mail and push)
	TopicCirculars   = "circulars"    // circular mails of the orga (e-mail only)
	TopicNews        = "news"         // a news post was published (push only)
)

// Channels: how a notification arrives (column notification_preferences.channel and
// notification_messages.channel).
const (
	ChannelDiscord = "discord" // direct message from the Discord bot (or a post in a server channel)
	ChannelEmail   = "email"   // e-mail to the confirmed address of the account
	ChannelPush    = "push"    // push message on the devices the member added (internal/webpush)
)

// Topics lists every topic in the order the account page shows them.
var Topics = []string{TopicTournaments, TopicSupport, TopicSupportTeam, TopicEvents, TopicCirculars, TopicNews}

// Channels lists every channel in the order the account page shows them.
var Channels = []string{ChannelDiscord, ChannelEmail, ChannelPush}

// HasCell reports whether notifications of topic exist on channel at all: Discord carries
// tournaments and support (new tickets go to its ticket channel, events have no Discord
// message), e-mail carries every topic but news (news has "Als Rundmail senden" for mails), push
// every topic but circulars (a circular mail is a text of any length, written for a mail). News
// exist on push only; the post in the Discord news channel has no switch per account.
func HasCell(topic, channel string) bool {
	switch channel {
	case ChannelDiscord:
		return topic == TopicTournaments || topic == TopicSupport
	case ChannelEmail:
		return topic != TopicNews && slices.Contains(Topics, topic)
	case ChannelPush:
		return topic != TopicCirculars && slices.Contains(Topics, topic)
	}
	return false
}

// IsCellOffered reports whether an account may switch topic on channel: the cell exists, and
// support_team only for accounts that handle tickets (canManageSupport = permission
// support.manage) – nobody else gets those messages.
func IsCellOffered(topic, channel string, canManageSupport bool) bool {
	if !HasCell(topic, channel) {
		return false
	}
	return topic != TopicSupportTeam || canManageSupport
}

// IsEnabledByDefault is the switch of a cell while the member has not chosen: Discord and push
// all on (whoever links the bot or adds a device wants its messages – a device is added on
// purpose, per device); e-mail only what concerns the member directly – support and events on,
// circulars on (the orga writes them for these accounts), tournaments and support_team off (they
// can be many mails).
func IsEnabledByDefault(topic, channel string) bool {
	if channel == ChannelEmail {
		return topic == TopicSupport || topic == TopicEvents || topic == TopicCirculars
	}
	return true
}

// ---------- Preferences ----------

// ErrUnknownPreference: the topic or the channel is not one of the known values, or the pair
// has no cell (HasCell).
var ErrUnknownPreference = errors.New("unknown notification topic or channel")

// Preference names one switch: a topic on a channel.
type Preference struct {
	Topic   string
	Channel string
}

// Preferences are the stored switches of one member; a missing entry means the default.
type Preferences map[Preference]bool

// IsEnabled reports whether the member wants notifications of topic on channel.
func (preferences Preferences) IsEnabled(topic, channel string) bool {
	isEnabled, isStored := preferences[Preference{Topic: topic, Channel: channel}]
	if !isStored {
		return IsEnabledByDefault(topic, channel)
	}
	return isEnabled
}
