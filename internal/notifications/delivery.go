// The interface between the core and its channels: every channel (Discord in
// discord_delivery.go, e-mail in email_delivery.go, Web Push in push_delivery.go) is a deliverer. The core detects, fans out,
// queues, claims and records; the deliverer says what it wants queued and delivers one row.

package notifications

import (
	"context"
	"time"
)

// deliverer is one channel of the core. All methods may be called concurrently (runs, ticket
// changes); they read the channel's current settings themselves.
type deliverer interface {
	// channel is the name of the channel (ChannelDiscord …), the value of
	// notification_messages.channel for its rows.
	channel() string
	// isActive reports whether the channel is set up and switched on. Rows of an inactive
	// channel wait in the queue; with no channel active the core does nothing at all.
	isActive() bool
	// isKindSwitchedOn reports whether the channel's own switches want messages of the kind
	// (checked when queueing and again when sending: off = dropped as switched_off).
	isKindSwitchedOn(kind string) bool
	// hasPostChannel reports whether a channel post of the kind has somewhere to go (Discord:
	// announcement or ticket channel set). Channels without posts always say false.
	hasPostChannel(kind string) bool
	// queueableRecipients returns which of the accounts get a personal message of the kind
	// queued on this channel (missing = false). What it does not check here, it checks when
	// delivering.
	queueableRecipients(ctx context.Context, kind string, userIDs []int64) (map[int64]bool, error)
	// deliver checks, builds and sends one claimed row that is neither expired nor switched
	// off. The error is only for the database (it ends the run); everything the channel
	// answers is an outcome.
	deliver(ctx context.Context, message queuedMessage, now time.Time) (deliveryOutcome, error)
}

// isKindWanted reports whether at least one of the active channels wants messages of the kind.
func isKindWanted(activeDeliverers []deliverer, kind string) bool {
	for _, channelDeliverer := range activeDeliverers {
		if channelDeliverer.isKindSwitchedOn(kind) {
			return true
		}
	}
	return false
}

// loadQueueableRecipients asks every active channel that wants the kind which of the accounts
// get a message queued; the result is keyed by channel (channels that do not want the kind
// are missing).
func loadQueueableRecipients(ctx context.Context, activeDeliverers []deliverer, kind string,
	userIDs []int64) (map[string]map[int64]bool, error) {
	recipientsByChannel := map[string]map[int64]bool{}
	for _, channelDeliverer := range activeDeliverers {
		if !channelDeliverer.isKindSwitchedOn(kind) {
			continue
		}
		recipients, err := channelDeliverer.queueableRecipients(ctx, kind, userIDs)
		if err != nil {
			return nil, err
		}
		recipientsByChannel[channelDeliverer.channel()] = recipients
	}
	return recipientsByChannel, nil
}

// buildPersonalMessages returns one personal message per account and active channel that recipientsByChannel
// (loadQueueableRecipients) lists as queueable; buildMessage makes the row for a channel and account.
func buildPersonalMessages(activeDeliverers []deliverer, recipientsByChannel map[string]map[int64]bool, userIDs []int64,
	buildMessage func(channel string, recipientUserID int64) newMessage) []newMessage {
	var messages []newMessage
	for _, userID := range userIDs {
		for _, channelDeliverer := range activeDeliverers {
			if recipientsByChannel[channelDeliverer.channel()][userID] {
				messages = append(messages, buildMessage(channelDeliverer.channel(), userID))
			}
		}
	}
	return messages
}
