// Event mails: queueing the confirmation of a new registration when internal/events reports it
// (QueueEventRegistration, added to the hook events.Service.Registered in internal/app), and the way every
// message about an event takes into the queue (queueEventMessages). The payment of the entry fee is in
// service_payments.go, the seats are in service_seats.go. The mails themselves are built when sending
// (email_texts.go).

package notifications

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/events"
)

// QueueEventRegistration queues the confirmation of a new event registration – the member's
// own or one by the orga – on every active channel that delivers it (e-mail and push) and wakes the
// sender. Only accounts the channel can reach get a row (a confirmed address or a device, and the
// switch of the topic for the channel, on by default). It runs inside the request and must not fail it:
// errors are logged as warnings.
func (s *Service) QueueEventRegistration(ctx context.Context, registration events.Registration) {
	// A member who signs up, signs off and signs up again at the same event must not get a mail
	// every time (a mail flood to the own address); the orga signing someone up always mails.
	if registration.ActorUserID == registration.UserID {
		hasRecentMail, err := s.store.hasRecentEventMessage(ctx, kindEventRegistered, registration.UserID, registration.EventID,
			s.now().Add(-eventRegistrationMailInterval))
		if err != nil {
			s.log.Warn("checking recent registration mails failed", "event_id", registration.EventID, "error", err)
			return
		}
		if hasRecentMail {
			return
		}
	}
	s.queueEventMessages(ctx, registration.EventID, plannedEventMessage{Kind: kindEventRegistered, RecipientUserID: registration.UserID})
}

// eventRegistrationMailInterval: a member's own sign-ups for the same event send at most one
// confirmation mail in this time (all channels together).
const eventRegistrationMailInterval = 24 * time.Hour

// plannedEventMessage is one message about an event to queue on every channel that delivers its kind and can reach
// the account. AddReferences, if set, fills the further columns of each row (the payment or share of a payment
// mail, the reason for a changed seat).
type plannedEventMessage struct {
	Kind            string
	RecipientUserID int64
	AddReferences   func(*newMessage)
}

// queueEventMessages queues the planned messages about an event on every active channel, then wakes the sender. All
// rows are written in one transaction; what is gone by then – the event with its payments, an account – is left
// out. Errors are logged.
func (s *Service) queueEventMessages(ctx context.Context, eventID int64, plannedMessages ...plannedEventMessage) {
	messages, err := s.buildEventMessages(ctx, eventID, plannedMessages)
	if err == nil && len(messages) > 0 {
		var queuedCount int
		if queuedCount, err = s.queueBuiltEventMessages(ctx, eventID, messages); queuedCount > 0 {
			s.signalQueued()
		}
	}
	if err != nil {
		kinds := make([]string, len(plannedMessages))
		for i, planned := range plannedMessages {
			kinds[i] = planned.Kind
		}
		s.log.Warn("queueing event mails failed", "kinds", kinds, "event_id", eventID, "error", err)
	}
}

// buildEventMessages returns the rows of the planned messages: one per active channel that wants the kind and can
// reach the account.
func (s *Service) buildEventMessages(ctx context.Context, eventID int64, plannedMessages []plannedEventMessage) ([]newMessage, error) {
	activeDeliverers := s.listActiveDeliverers()
	now := s.now()
	var messages []newMessage
	for _, planned := range plannedMessages {
		if !isKindWanted(activeDeliverers, planned.Kind) {
			continue
		}
		recipientsByChannel, err := loadQueueableRecipients(ctx, activeDeliverers, planned.Kind, []int64{planned.RecipientUserID})
		if err != nil {
			return nil, err
		}
		for _, channelDeliverer := range activeDeliverers {
			if !recipientsByChannel[channelDeliverer.channel()][planned.RecipientUserID] {
				continue
			}
			message := newEventMessage(channelDeliverer.channel(), planned.Kind, planned.RecipientUserID, eventID, now)
			if planned.AddReferences != nil {
				planned.AddReferences(&message)
			}
			messages = append(messages, message)
		}
	}
	return messages, nil
}

// queueBuiltEventMessages queues the messages about an event in one transaction and returns their number, 0 when
// the event is gone. The locks come in the order of the application: payments, event, accounts.
func (s *Service) queueBuiltEventMessages(ctx context.Context, eventID int64, messages []newMessage) (int, error) {
	return s.queueInTransaction(ctx, func(tx pgx.Tx) (int, error) {
		if err := lockEventPaymentsInTx(ctx, tx, messages); err != nil {
			return 0, err
		}
		isExisting, err := lockEventsInTx(ctx, tx, eventID)
		if err != nil || !isExisting[eventID] {
			return 0, err
		}
		return queueMessagesInTx(ctx, tx, messages)
	})
}
