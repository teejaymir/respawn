// Circular mails (package internal/circulars): the core is their mail queue. circulars decides who
// a mail is for and freezes it; here planned mails are sent when their time has come, it is
// checked who can be reached, one row per recipient is queued, the mail is built when sending and
// the rows are summed up for the report.

package notifications

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	"respawn/internal/circulars"
)

// *Service is the queue circular mails are sent through.
var _ circulars.MailQueue = (*Service)(nil)

// ---------- Queueing ----------

// CheckCircularRecipients returns for every account why it cannot get a circular mail right now
// ("" = it can): the rule of every notification mail (emailRecipientDropReason) with the
// preference "Rundmails / E-Mail". Accounts that do not exist count as inactive. It reads inside
// tx, so sending never needs a second connection while it holds its lock.
func (s *Service) CheckCircularRecipients(ctx context.Context, tx pgx.Tx, userIDs []int64) (map[int64]string, error) {
	// 1. The preferences of all accounts (missing = the default of the cell)
	wantsMessage, err := listEnabledUsers(ctx, tx, TopicCirculars, ChannelEmail, userIDs)
	if err != nil {
		return nil, err
	}
	reasons := make(map[int64]string, len(userIDs))
	for _, userID := range userIDs {
		reasons[userID] = DropReasonAccountInactive
	}

	// 2. The accounts as they are now
	recipients, err := listMailRecipientsInTx(ctx, tx, userIDs)
	if err != nil {
		return nil, err
	}
	for _, recipient := range recipients {
		reasons[recipient.ID] = emailRecipientDropReason(recipient, wantsMessage[recipient.ID])
	}
	return reasons, nil
}

// QueueCircularMail queues one e-mail per recipient inside the transaction that marks the circular
// mail as sent, so it goes out exactly once or not at all. The caller wakes the sender after the
// commit (WakeSender).
func (s *Service) QueueCircularMail(ctx context.Context, tx pgx.Tx, circularMailID int64, userIDs []int64) error {
	now := s.now()
	return insertCircularMessagesInTx(ctx, tx, circularMailID, userIDs, now, now.Add(circularMessageLifetime))
}

// WakeSender lets the loop of cmd/server send queued messages at once.
func (s *Service) WakeSender() {
	s.signalQueued()
}

// ---------- Planned mails ----------

// Why a planned circular mail whose time has come keeps waiting (for the log).
const (
	waitingForMailServer = "mail server off"
	waitingForPublicURL  = "public address missing"
	waitingForFewer      = "too many recipients"
	waitingForSender     = "sender not permitted"
)

// sendDueCircularMails sends the planned circular mails whose time has come, so their messages go
// out in the same run, and returns the number of queued messages. While no mail can be delivered
// (mail server off, public address missing) or whoever planned it may not send any more they stay
// planned. A mail that fails is logged and tried again next time; it never stops the rest of the run.
// The caller holds runMutex.
func (s *Service) sendDueCircularMails(ctx context.Context, activeDeliverers []deliverer) (int, error) {
	dueIDs, err := s.circulars.ListDue(ctx)
	if err != nil {
		return 0, err
	}
	waiting := map[int64]string{}
	queuedCount := 0
	for _, circularID := range dueIDs {
		switch {
		case !isChannelActive(activeDeliverers, ChannelEmail):
			waiting[circularID] = waitingForMailServer
			continue
		case s.sitePublicURL() == "":
			waiting[circularID] = waitingForPublicURL
			continue
		}
		count, err := s.circulars.SendDue(ctx, circularID)
		switch {
		case errors.Is(err, circulars.ErrNotDue):
		case errors.Is(err, circulars.ErrSenderNotPermitted):
			waiting[circularID] = waitingForSender
		case errors.Is(err, circulars.ErrTooManyRecipients):
			waiting[circularID] = waitingForFewer
		case err != nil:
			s.log.Error("sending a planned circular mail failed", "circular_id", circularID, "error", err)
		case count == 0:
			s.log.Warn("planned circular mail sent, but nobody could be reached", "circular_id", circularID)
		default:
			s.log.Info("planned circular mail sent", "circular_id", circularID, "mails", count)
			queuedCount += count
		}
	}
	s.logWaitingCirculars(waiting)
	return queuedCount, nil
}

// logWaitingCirculars logs each waiting circular mail once, not on every run, and remembers what
// it logged.
func (s *Service) logWaitingCirculars(waiting map[int64]string) {
	for circularID, reason := range waiting {
		if s.waitingCirculars[circularID] != reason {
			s.log.Warn("planned circular mail is waiting", "circular_id", circularID, "reason", reason)
		}
	}
	s.waitingCirculars = waiting
}

// isChannelActive reports whether the channel is among the active ones.
func isChannelActive(activeDeliverers []deliverer, channel string) bool {
	return slices.ContainsFunc(activeDeliverers, func(channelDeliverer deliverer) bool { return channelDeliverer.channel() == channel })
}

// ---------- Sending ----------

// buildCircularEmail builds the mail of a sent circular mail for the recipient. Its content is
// frozen with the circular mail; only the links follow the current public address.
func (s *Service) buildCircularEmail(ctx context.Context, message queuedMessage, publicURL string) (emailContent, bool, error) {
	if message.CircularMailID == nil || message.RecipientUserID == nil {
		return emailContent{}, false, nil
	}
	data, err := s.circulars.LoadDelivery(ctx, *message.CircularMailID, *message.RecipientUserID, publicURL)
	if errors.Is(err, circulars.ErrNotFound) {
		return emailContent{}, false, nil
	}
	if err != nil {
		return emailContent{}, false, err
	}
	return emailContent{templateName: circulars.MailTemplateName, data: data}, true, nil
}

// ---------- Report ----------

// SummarizeCircularDeliveries says what became of the queued messages of a circular mail. A row
// past its lifetime that no run has dropped yet (mail server off) counts as expired already.
func (s *Service) SummarizeCircularDeliveries(ctx context.Context, circularMailID int64) (circulars.Deliveries, error) {
	deliveries := circulars.Deliveries{DroppedReasons: map[int64]string{}}
	circularMessages, err := s.store.listCircularMessages(ctx, circularMailID)
	if err != nil {
		return deliveries, err
	}
	now := s.now()
	for _, message := range circularMessages {
		switch {
		case message.SentAt != nil:
			deliveries.Sent++
		case message.DroppedReason != "":
			deliveries.DroppedReasons[message.RecipientUserID] = message.DroppedReason
		case !now.Before(message.ExpiresAt):
			deliveries.DroppedReasons[message.RecipientUserID] = DropReasonExpired
		default:
			deliveries.Waiting++
		}
	}
	return deliveries, nil
}
