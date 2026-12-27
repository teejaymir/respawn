// Sending the queue: per active channel (in parallel) claim the due rows, drop what is expired
// or switched off, let the channel's deliverer check, build and send the rest, record the
// outcome. The rows themselves are read and written by the Store (store_queue.go).

package notifications

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"respawn/internal/detach"
)

// deliveryOutcome is what happened to one message: sent, dropped with a reason, to be tried
// again later, or rate limited (which ends the run of its channel and leaves the row and all
// further rows of that channel as they were). IsChannelUnavailable goes with IsRetry: the
// failure is the channel's, not the message's (mail server unreachable, Discord down) – the
// row is retried and the rest of the channel waits for the next run instead of failing one
// by one with the same timeout.
type deliveryOutcome struct {
	IsSent               bool
	DropReason           string
	IsRetry              bool
	IsRateLimited        bool
	IsChannelUnavailable bool
}

// retryDelays are the waits before the next attempt after the first, second … failure;
// the last one repeats until the message expires.
var retryDelays = []time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute}

// retryDelay returns the wait after failedAttemptCount failed attempts (from 1).
func retryDelay(failedAttemptCount int) time.Duration {
	index := min(max(failedAttemptCount, 1), len(retryDelays)) - 1
	return retryDelays[index]
}

// ---------- Run ----------

// Time limits of sending (besides claimDuration in kinds.go).
const (
	// attemptTimeout limits one delivery – checks, building and sending (e-mail: one SMTP
	// conversation, Discord: up to three requests for a direct message).
	attemptTimeout = 45 * time.Second
	// claimSafetyMargin is kept free at the end of a claim for recording the last outcome, so
	// no other process claims a row while its attempt is still being recorded.
	claimSafetyMargin = 30 * time.Second
	// recordTimeout limits a write after an attempt (outcome, release). Those writes ignore the
	// cancellation of the run (see sendChannelQueue) and only stop at this limit.
	recordTimeout = 10 * time.Second
)

// queueBookkeeping is the database side of sending one channel's queue: claim, record, release.
// Store implements it; the unit tests replace it to check the run without a database.
type queueBookkeeping interface {
	claimQueuedMessages(ctx context.Context, channel string, now time.Time) ([]queuedMessage, error)
	recordOutcome(ctx context.Context, message queuedMessage, outcome deliveryOutcome, now time.Time) error
	releaseQueuedMessages(ctx context.Context, queuedMessages []queuedMessage) error
}

// queueSender sends the queue of one or more channels: the bookkeeping, the wall clock that measures the claims
// (time.Now) and the log. The unit tests build it with their own bookkeeping and clock.
type queueSender struct {
	bookkeeping queueBookkeeping
	clock       func() time.Time
	log         *slog.Logger
}

// sendQueuedMessages sends the due messages of every active channel – each channel in its own
// goroutine, so a mail server that hangs or a Discord rate limit never holds up the other
// channel – and adds the outcomes to report. The error joins the database errors of all
// channels; a channel with an error stops, the others carry on.
func (s *Service) sendQueuedMessages(ctx context.Context, activeDeliverers []deliverer, now time.Time, report *RunReport) error {
	sender := queueSender{bookkeeping: s.store, clock: time.Now, log: s.log}
	return sender.sendQueues(ctx, activeDeliverers, now, report)
}

// sendQueues runs sendChannelQueue for every channel in parallel and merges the reports.
func (sender queueSender) sendQueues(ctx context.Context, activeDeliverers []deliverer, now time.Time, report *RunReport) error {
	channelReports := make([]RunReport, len(activeDeliverers))
	channelErrors := make([]error, len(activeDeliverers))
	var waitGroup sync.WaitGroup
	for index, channelDeliverer := range activeDeliverers {
		waitGroup.Go(func() {
			channelErrors[index] = sender.sendChannelQueue(ctx, channelDeliverer, now, &channelReports[index])
		})
	}
	waitGroup.Wait()
	for _, channelReport := range channelReports {
		report.addChannelReport(channelReport)
	}
	return errors.Join(channelErrors...)
}

// sendChannelQueue claims at most maxMessagesPerRun due rows of one channel and sends them one
// after another.
//
// The channel's run stops early – the rows not attempted get their old due time back – when
//   - the channel is rate limited (the current row waits as well) or unavailable (the current
//     row is retried with the backoff): one timeout per run instead of one per row;
//   - the claim would run out during the next attempt: otherwise another process could claim
//     and send a row a second time;
//   - the run is cancelled (shutdown) or the database fails.
//
// Outcomes are recorded with a context that ignores the cancellation of the run: a message
// the channel has already accepted must be marked as sent, or it goes out again after the
// restart.
func (sender queueSender) sendChannelQueue(ctx context.Context, channelDeliverer deliverer, now time.Time, report *RunReport) error {
	// 1. Claim the due rows of the channel
	claimEndsAt := sender.clock().Add(claimDuration)
	queuedMessages, err := sender.bookkeeping.claimQueuedMessages(ctx, channelDeliverer.channel(), now)
	if err != nil || len(queuedMessages) == 0 {
		return err
	}
	release := func(unattempted []queuedMessage) {
		releaseContext, cancel := recordContext(ctx)
		defer cancel()
		// Best effort: a row that is not released waits until its claim runs out
		if err := sender.bookkeeping.releaseQueuedMessages(releaseContext, unattempted); err != nil {
			sender.log.Warn("releasing a queued notification failed", "channel", channelDeliverer.channel(), "error", err)
		}
	}

	// 2. One after another
	for index, message := range queuedMessages {
		if ctx.Err() != nil || claimEndsAt.Sub(sender.clock()) < attemptTimeout+claimSafetyMargin {
			release(queuedMessages[index:])
			return ctx.Err()
		}
		attemptContext, cancelAttempt := context.WithTimeout(ctx, attemptTimeout)
		outcome, err := deliverQueuedMessage(attemptContext, channelDeliverer, message, now)
		cancelAttempt()
		if err != nil {
			release(queuedMessages[index:])
			return err
		}
		if outcome.IsRateLimited {
			report.IsRateLimited = true
			release(queuedMessages[index:])
			return nil
		}
		saveContext, cancelSave := recordContext(ctx)
		err = sender.bookkeeping.recordOutcome(saveContext, message, outcome, now)
		cancelSave()
		if err != nil {
			release(queuedMessages[index+1:])
			return err
		}
		switch {
		case outcome.IsSent:
			report.Sent++
		case outcome.IsRetry:
			report.Retried++
		default:
			report.addDropped(outcome.DropReason)
		}
		if outcome.IsChannelUnavailable {
			report.UnavailableChannels = append(report.UnavailableChannels, channelDeliverer.channel())
			release(queuedMessages[index+1:])
			return nil
		}
	}
	return nil
}

// recordContext is the context for a write after an attempt: not cancelled with the run
// (shutdown), but limited to recordTimeout.
func recordContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return detach.FromRequest(ctx, recordTimeout)
}

// deliverQueuedMessage drops what the core decides alone (expired, the kind switched off for
// the channel) and hands everything else to the channel's deliverer.
func deliverQueuedMessage(ctx context.Context, channelDeliverer deliverer, message queuedMessage, now time.Time) (deliveryOutcome, error) {
	if reason := queueDropReason(message, channelDeliverer.isKindSwitchedOn(message.Kind), now); reason != "" {
		return deliveryOutcome{DropReason: reason}, nil
	}
	return channelDeliverer.deliver(ctx, message, now)
}

// queueDropReason decides what can be decided from the row alone: expired, or the kind
// switched off for its channel. "" = go on.
func queueDropReason(message queuedMessage, isKindSwitchedOn bool, now time.Time) string {
	switch {
	case !now.Before(message.ExpiresAt):
		return DropReasonExpired
	case !isKindSwitchedOn:
		return DropReasonSwitchedOff
	}
	return ""
}
