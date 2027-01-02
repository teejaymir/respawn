// Mails and push messages about the entry fee paid through PayPal. One payment pays the entry
// fee of one or more people (internal/payments: a payment with one share per participant), so
// who hears what depends on the role of the recipient:
//
//   - event_payment_completed: the payer – one message per payment (event_payment_id), with the
//     people it paid for and the sum
//   - event_payment_received: every other participant of the payment (event_payment_share_id) –
//     "<payer> paid your entry fee"
//   - event_payment_refunded: the participant whose share the orga refunded (event_payment_share_id)
//   - event_payment_refunded_to_payer: the payer, when the refunded participant is somebody else
//
// internal/payments reports completed and refunded payments through the hook PaymentChanged (wired
// in internal/app to QueueEventPayment). Queueing only stores the IDs; the texts are built when
// the message is sent from the payment as it is then (buildEventPaymentEmail), so a message about
// a payment that was refunded in the meantime is outdated instead of wrong.

package notifications

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"respawn/internal/events"
	"respawn/internal/payments"
	"respawn/web"
)

// EventPaymentEmailData feeds the four payment kinds; which fields are set depends on the kind.
// Nicknames are read when the message is built and only ever name people the recipient may know:
// the payer sees the people they paid for, a participant sees only the payer.
type EventPaymentEmailData struct {
	Event  string
	Period string // like EventEmailData
	// Amount ("25,00 €") is the sum of the payment (completed), the amount of the share (received) or what
	// went back for it (both refunded kinds).
	Amount string
	// PaidAmount (both refunded kinds) is what was paid, if less than that went back; "" if all of it did.
	PaidAmount string
	Link       string // the public event page
	// IsEventFree (refunded): the event has no entry fee any more, so being registered is enough and the refund
	// takes nothing away.
	IsEventFree bool
	// IsOnlyPayer (completed): the payment is for the payer alone – the text then speaks of "your payment".
	IsOnlyPayer bool
	// People (completed): the nicknames of everyone the payment paid for, ordered by nickname.
	People []string
	// IsPaidByOther (received, refunded): somebody else paid the entry fee of the recipient;
	// Payer is their nickname, "" for a deleted account (the texts then name nobody).
	IsPaidByOther bool
	Payer         string
	// Participant (refunded_to_payer): the nickname of the participant whose share was refunded.
	Participant string
}

// ---------- Queueing ----------

// QueueEventPayment queues the mails about a payment of the entry fee (payments.ChangeCompleted
// or ChangeRefunded) for everyone who hears about it, on the channels that deliver them (e-mail
// and push, preference "Events"); see the file comment for who gets which kind. Other kinds of
// change and deleted accounts (ID 0) are ignored. It runs in the request or the payment ticker
// and must not fail them: errors are logged as warnings.
func (s *Service) QueueEventPayment(ctx context.Context, change payments.PaymentChange) {
	switch change.Kind {
	case payments.ChangeCompleted:
		s.queueCompletedPayment(ctx, change)
	case payments.ChangeRefunded:
		s.queueRefundedShare(ctx, change)
	}
}

// plannedPaymentMessage is one payment mail to queue: its kind, who gets it and the payment
// (completed) or share (the other kinds) it reports.
type plannedPaymentMessage struct {
	Kind            string
	RecipientUserID int64
	PaymentID       int64 // set for event_payment_completed
	ShareID         int64 // set for the other kinds
}

// planCompletedPaymentMessages decides who hears about a completed payment: the payer gets
// "paid" (one message for the whole payment), every other participant gets "received" for their
// own share. The payer who pays for themselves too hears about it in their own message only.
// Deleted accounts (ID 0) get nothing.
func planCompletedPaymentMessages(paymentView payments.MailPayment) []plannedPaymentMessage {
	var plannedMessages []plannedPaymentMessage
	payerUserID := paymentView.Payment.PayerUserID
	if payerUserID != 0 {
		plannedMessages = append(plannedMessages, plannedPaymentMessage{Kind: kindEventPaymentCompleted,
			RecipientUserID: payerUserID, PaymentID: paymentView.Payment.ID})
	}
	for _, mailShare := range paymentView.Shares {
		participantUserID := mailShare.Share.UserID
		if participantUserID == 0 || participantUserID == payerUserID {
			continue
		}
		plannedMessages = append(plannedMessages, plannedPaymentMessage{Kind: kindEventPaymentReceived,
			RecipientUserID: participantUserID, ShareID: mailShare.Share.ID})
	}
	return plannedMessages
}

// planRefundedShareMessages decides who hears about a refunded share (paymentView holds just
// that share): its participant gets "refunded", and the payer, when somebody else was paid for,
// gets "refunded to payer". Deleted accounts (ID 0) get nothing, and nobody hears of a refund over 0 euros
// (PayPal had taken less than the payment asked for, and nothing was left for this person).
func planRefundedShareMessages(paymentView payments.MailPayment) []plannedPaymentMessage {
	var plannedMessages []plannedPaymentMessage
	if len(paymentView.Shares) != 1 {
		return nil
	}
	share := paymentView.Shares[0].Share
	if share.RefundedCents == 0 {
		return nil
	}
	payerUserID := paymentView.Payment.PayerUserID
	if share.UserID != 0 {
		plannedMessages = append(plannedMessages, plannedPaymentMessage{Kind: kindEventPaymentRefunded,
			RecipientUserID: share.UserID, ShareID: share.ID})
	}
	if payerUserID != 0 && payerUserID != share.UserID {
		plannedMessages = append(plannedMessages, plannedPaymentMessage{Kind: kindEventPaymentRefundedToPayer,
			RecipientUserID: payerUserID, ShareID: share.ID})
	}
	return plannedMessages
}

// queueCompletedPayment queues the messages of planCompletedPaymentMessages.
func (s *Service) queueCompletedPayment(ctx context.Context, change payments.PaymentChange) {
	paymentView, err := s.payments.LoadMailPayment(ctx, change.PaymentID)
	if err != nil {
		s.log.Warn("queueing the payment mails failed", "payment_id", change.PaymentID, "error", err)
		return
	}
	s.queuePlannedPaymentMessages(ctx, change.EventID, planCompletedPaymentMessages(paymentView))
}

// queueRefundedShare queues the messages of planRefundedShareMessages.
func (s *Service) queueRefundedShare(ctx context.Context, change payments.PaymentChange) {
	if change.ShareID == 0 {
		return
	}
	paymentView, err := s.payments.LoadMailShare(ctx, change.ShareID)
	if err != nil {
		s.log.Warn("queueing the refund mails failed", "share_id", change.ShareID, "error", err)
		return
	}
	s.queuePlannedPaymentMessages(ctx, change.EventID, planRefundedShareMessages(paymentView))
}

// queuePlannedPaymentMessages queues the planned messages together, each with its payment or share reference.
func (s *Service) queuePlannedPaymentMessages(ctx context.Context, eventID int64, plannedMessages []plannedPaymentMessage) {
	if len(plannedMessages) == 0 {
		return
	}
	eventMessages := make([]plannedEventMessage, 0, len(plannedMessages))
	for _, planned := range plannedMessages {
		eventMessages = append(eventMessages, plannedEventMessage{Kind: planned.Kind, RecipientUserID: planned.RecipientUserID, AddReferences: func(message *newMessage) {
			if planned.PaymentID != 0 {
				message.EventPaymentID = &planned.PaymentID
			}
			if planned.ShareID != 0 {
				message.EventPaymentShareID = &planned.ShareID
			}
		}})
	}
	s.queueEventMessages(ctx, eventID, eventMessages...)
}

// ---------- Building ----------

// buildEventPaymentEmail builds one of the four payment kinds from the payment or share the
// message carries. The message is outdated (false) when that payment or share is gone or no
// longer has the status the kind is about – e.g. "paid" for a payment refunded before the mail
// went out – when the recipient is not the one the kind is for (a mistake that must never leak
// names), when the event is gone, or when the message has no reference (a row from before the
// shares existed). The registration is not checked: a refund may follow removing the person.
func (s *Service) buildEventPaymentEmail(ctx context.Context, message queuedMessage, publicURL string) (emailContent, bool, error) {
	if message.EventID == nil || message.RecipientUserID == nil {
		return emailContent{}, false, nil
	}

	// 1. What the kind is about, and whether it is still true
	paymentView, isFound, err := s.loadReportedPayment(ctx, message)
	if err != nil || !isFound {
		return emailContent{}, false, err
	}
	data, isCurrent := newEventPaymentData(message.Kind, paymentView, *message.RecipientUserID)
	if !isCurrent {
		return emailContent{}, false, nil
	}

	// 2. The event
	event, err := s.events.Get(ctx, *message.EventID, *message.RecipientUserID)
	if errors.Is(err, events.ErrNotFound) {
		return emailContent{}, false, nil
	}
	if err != nil {
		return emailContent{}, false, err
	}
	data.Event = event.Name
	data.Period = web.FormatPeriod(event.StartsAt, event.EndsAt, s.location)
	data.Link = publicURL + "/events/" + strconv.FormatInt(event.ID, 10)
	data.IsEventFree = event.IsFree()
	return emailContent{templateName: message.Kind, data: data}, true, nil
}

// loadReportedPayment loads the payment (event_payment_completed) or the payment with the one share (the other kinds)
// that the message reports; false when the message names none, it is gone or it belongs to another event.
func (s *Service) loadReportedPayment(ctx context.Context, message queuedMessage) (payments.MailPayment, bool, error) {
	var paymentView payments.MailPayment
	var err error
	switch {
	case message.Kind == kindEventPaymentCompleted && message.EventPaymentID != nil:
		paymentView, err = s.payments.LoadMailPayment(ctx, *message.EventPaymentID)
	case message.Kind != kindEventPaymentCompleted && message.EventPaymentShareID != nil:
		paymentView, err = s.payments.LoadMailShare(ctx, *message.EventPaymentShareID)
	default:
		return payments.MailPayment{}, false, nil
	}
	if errors.Is(err, payments.ErrNotFound) {
		return payments.MailPayment{}, false, nil
	}
	if err != nil {
		return payments.MailPayment{}, false, err
	}
	return paymentView, paymentView.Payment.EventID == *message.EventID, nil
}

// newEventPaymentData fills the fields of the kind from the payment; false when the payment no longer has the status
// the kind is about or the recipient is not the one it is for. The event is still missing.
func newEventPaymentData(kind string, paymentView payments.MailPayment, recipientUserID int64) (EventPaymentEmailData, bool) {
	payment := paymentView.Payment
	data := EventPaymentEmailData{}
	switch kind {
	case kindEventPaymentCompleted:
		if payment.Status != payments.StatusCompleted || payment.PayerUserID != recipientUserID {
			return EventPaymentEmailData{}, false
		}
		data.Amount = web.FormatEuroCents(payment.AmountCents)
		data.IsOnlyPayer = len(paymentView.Shares) == 1 && paymentView.Shares[0].Share.UserID == recipientUserID
		for _, mailShare := range paymentView.Shares {
			if mailShare.Nickname != "" {
				data.People = append(data.People, mailShare.Nickname)
			}
		}
		slices.SortFunc(data.People, func(first, second string) int {
			return strings.Compare(strings.ToLower(first), strings.ToLower(second))
		})
	case kindEventPaymentReceived, kindEventPaymentRefunded:
		share := paymentView.Shares[0].Share
		expectedStatus := payments.StatusCompleted
		data.Amount = web.FormatEuroCents(share.AmountCents)
		if kind == kindEventPaymentRefunded {
			expectedStatus = payments.StatusRefunded
			data.Amount, data.PaidAmount = formatRefund(share)
		}
		if share.Status != expectedStatus || share.UserID != recipientUserID {
			return EventPaymentEmailData{}, false
		}
		data.IsPaidByOther = payment.PayerUserID != recipientUserID
		if data.IsPaidByOther {
			data.Payer = paymentView.PayerNickname
		}
	case kindEventPaymentRefundedToPayer:
		share := paymentView.Shares[0].Share
		if share.Status != payments.StatusRefunded || payment.PayerUserID != recipientUserID || share.UserID == recipientUserID {
			return EventPaymentEmailData{}, false
		}
		data.Amount, data.PaidAmount = formatRefund(share)
		data.Participant = paymentView.Shares[0].Nickname
	}
	return data, true
}

// formatRefund returns what went back for a share and, if that is less, what was paid ("" otherwise).
func formatRefund(share payments.Share) (refundedAmount, paidAmount string) {
	if share.RefundedCents < share.AmountCents {
		paidAmount = web.FormatEuroCents(share.AmountCents)
	}
	return web.FormatEuroCents(share.RefundedCents), paidAmount
}
