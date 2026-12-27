// The push channel of the core: which kinds go out as push messages, who gets a row queued
// (active accounts with at least one device that want the topic) and delivering one row to the
// devices through internal/webpush (texts in push_texts.go, words in
// web/templates/messages/push.tmpl).
//
// Push has no channel posts and no switches of its own besides Admin → Web-Push: while push is
// enabled, every personal kind of the list below goes out, gated only by the member's preference
// (topic × push) and by having a device. The content is the one of the mail (buildEmail) – the
// same checks decide whether a message is still current – shortened to a title and a line.

package notifications

import (
	"context"
	"errors"
	"time"

	"respawn/internal/auth"
	"respawn/internal/webpush"
)

// Time to live of a push message at the push service: it follows the expiry of the queue row,
// within these limits. Below the lower one a push service may drop the message before it
// reaches a phone that has just woken up; above 24 hours no push service keeps it anyway.
const (
	minPushTimeToLive = time.Minute
	maxPushTimeToLive = 24 * time.Hour
)

// pushKinds are the kinds the push channel delivers – personal messages only, the same as e-mail plus the news push.
var pushKinds = map[string]bool{
	kindTournamentStarted:           true,
	kindNextMatch:                   true,
	kindTournamentTeamDissolved:     true,
	kindTournamentMemberRemoved:     true,
	kindTournamentCaptainAssigned:   true,
	kindTicketAssigned:              true,
	kindTicketUserReply:             true,
	kindTicketStaffReply:            true,
	kindSupportTeamTicketCreated:    true,
	kindEventRegistered:             true,
	kindEventPaymentCompleted:       true,
	kindEventPaymentRefunded:        true,
	kindEventPaymentReceived:        true,
	kindEventPaymentRefundedToPayer: true,
	kindEventSeatSelectionOpened:    true,
	kindEventSeatChanged:            true,
	kindNewsPublished:               true,
}

// pushDeliverer delivers the rows of the channel push through the push services.
type pushDeliverer struct {
	core *Service // the accounts, the preferences, the current recipient and the content
	push *webpush.Service
}

// UseWebPush registers push as a channel of the core. Called once while the app is wired,
// before the first run.
func (s *Service) UseWebPush(pushService *webpush.Service) {
	s.deliverers = append(s.deliverers, &pushDeliverer{core: s, push: pushService})
}

// channel is ChannelPush.
func (d *pushDeliverer) channel() string {
	return ChannelPush
}

// isActive reports whether push is switched on and complete (Admin → Web-Push).
func (d *pushDeliverer) isActive() bool {
	return d.push.IsEnabled()
}

// isKindSwitchedOn reports whether the kind goes out as push at all (pushKinds).
func (d *pushDeliverer) isKindSwitchedOn(kind string) bool {
	return pushKinds[kind]
}

// hasPostChannel is always false: push has no channel posts.
func (d *pushDeliverer) hasPostChannel(string) bool {
	return false
}

// queueableRecipients returns the accounts that get a push message of the kind queued: active,
// with at least one device and with the preference "<topic> / Push" on (missing = the default of
// the cell). Everything is checked again when sending.
func (d *pushDeliverer) queueableRecipients(ctx context.Context, kind string, userIDs []int64) (map[int64]bool, error) {
	users, err := d.core.users.ListUsersByIDs(ctx, userIDs)
	if err != nil {
		return nil, err
	}
	wantsMessage, err := d.core.store.listEnabledUsers(ctx, topicOf(kind), ChannelPush, userIDs)
	if err != nil {
		return nil, err
	}
	hasDevice, err := d.push.FilterUsersWithDevice(ctx, userIDs)
	if err != nil {
		return nil, err
	}
	queueable := make(map[int64]bool, len(userIDs))
	for _, user := range users {
		queueable[user.ID] = pushRecipientDropReason(user, wantsMessage[user.ID], hasDevice[user.ID]) == ""
	}
	return queueable, nil
}

// pushRecipientDropReason decides whether a push message may go to the account right now:
// active, the topic switched on and at least one device. "" = yes.
func pushRecipientDropReason(user auth.User, isNotificationEnabled, hasDevice bool) string {
	switch {
	case !user.IsActive:
		return DropReasonAccountInactive
	case !isNotificationEnabled:
		return DropReasonNotificationsOff
	case !hasDevice:
		return DropReasonNotSubscribed
	}
	return ""
}

// ---------- One message ----------

// deliver checks, builds and sends one push message to all devices of the recipient (the core has
// already dropped what is expired). The error is only for the database (it ends the run);
// everything the push services answer is an outcome. The devices that are gone are deleted on
// the way, and the result of the attempt is recorded for Admin → Web-Push (webpush.Service.SendToUser).
func (d *pushDeliverer) deliver(ctx context.Context, message queuedMessage, now time.Time) (deliveryOutcome, error) {
	core := d.core

	// 1. The recipient as it is now (for messages to the assignee: whoever is assigned now)
	userID, isCurrent, err := core.currentRecipient(ctx, message)
	if err != nil || !isCurrent {
		return deliveryOutcome{DropReason: DropReasonOutdated}, err
	}
	user, err := core.users.GetUser(ctx, userID)
	if errors.Is(err, auth.ErrNotFound) {
		return deliveryOutcome{DropReason: DropReasonAccountInactive}, nil
	}
	if err != nil {
		return deliveryOutcome{}, err
	}
	isNotificationEnabled, err := core.store.isEnabled(ctx, userID, topicOf(message.Kind), ChannelPush)
	if err != nil {
		return deliveryOutcome{}, err
	}
	// Devices are not asked here: the send below finds none and reports it
	if reason := pushRecipientDropReason(user, isNotificationEnabled, true); reason != "" {
		return deliveryOutcome{DropReason: reason}, nil
	}

	// 2. Build from the current state; an empty public address makes every link a path of the
	//    site, which is what a notification opens (the worker only follows paths)
	content, isCurrent, err := core.buildEmail(ctx, message, "", now)
	if err != nil || !isCurrent {
		return deliveryOutcome{DropReason: DropReasonOutdated}, err
	}
	payload, err := buildPushPayload(content)
	if err != nil {
		// An unknown kind or a broken text is a programming error (the tests cover every kind)
		core.log.Error("building a push message failed", "message_id", message.ID, "kind", message.Kind, "error", err)
		return deliveryOutcome{DropReason: DropReasonRejected}, nil
	}

	// 3. Send to all devices
	report, err := d.push.SendToUser(ctx, userID, payload, pushSendOptions(message, now))
	if errors.Is(err, webpush.ErrNotConfigured) {
		// switched off or the keys lost meanwhile: wait, the administrator may fix it before expiry
		return deliveryOutcome{IsRetry: true, IsChannelUnavailable: true}, nil
	}
	if err != nil {
		return deliveryOutcome{}, err
	}
	outcome := classifyPushReport(report)
	switch {
	case outcome.DropReason == DropReasonRejected:
		core.log.Warn("push service rejected a notification", "message_id", message.ID, "kind", message.Kind, "error", report.Failure)
	case outcome.IsChannelUnavailable:
		core.log.Warn("push services unreachable, the other push messages wait for the next run", "message_id", message.ID,
			"kind", message.Kind, "error", report.Failure)
	case outcome.IsRetry:
		core.log.Warn("push message not sent, trying again later", "message_id", message.ID, "kind", message.Kind,
			"error", report.Failure)
	}
	return outcome, nil
}

// pushSendOptions gives the push service its hints: keep the message until the queue row would
// expire (nobody wants "your match begins" hours late) and wake a sleeping phone for what is
// time critical – a tournament start or the next match.
func pushSendOptions(message queuedMessage, now time.Time) webpush.SendOptions {
	timeToLive := min(max(message.ExpiresAt.Sub(now), minPushTimeToLive), maxPushTimeToLive)
	urgency := webpush.UrgencyNormal
	if message.Kind == kindTournamentStarted || message.Kind == kindNextMatch {
		urgency = webpush.UrgencyHigh
	}
	return webpush.SendOptions{TimeToLive: timeToLive, Urgency: urgency}
}

// classifyPushReport turns what happened on the devices into an outcome:
//   - at least one device accepted the message → sent (a device that was only temporarily
//     unreachable misses it; the message is not repeated for the others);
//   - the account had no device or all were gone → dropped as not_subscribed;
//   - a push service asked to wait, or none could be reached → retry with the backoff of the
//     core; when nothing could be reached at all (no internet), the push channel also stops for
//     this run instead of waiting for the timeout once per message. A host that only the device names (one the list
//     of push services allows by a wildcard) counts as Temporary when it cannot be reached: the message is tried again,
//     but the channel goes on – otherwise one member with an invented address could stop it for everybody;
//   - everything else (the push service refuses the message or our proof of identity) → rejected.
func classifyPushReport(report webpush.DeliveryReport) deliveryOutcome {
	switch {
	case report.Delivered > 0:
		return deliveryOutcome{IsSent: true}
	case report.DeviceCount == 0 || report.Removed == report.DeviceCount:
		return deliveryOutcome{DropReason: DropReasonNotSubscribed}
	case report.Temporary > 0 || report.Unreachable > 0:
		return deliveryOutcome{IsRetry: true, IsChannelUnavailable: report.Temporary == 0 && report.Rejected == 0}
	}
	return deliveryOutcome{DropReason: DropReasonRejected}
}
