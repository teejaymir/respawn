package notifications

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"respawn/internal/mail"
)

// ---------- Fakes ----------

// fakeBookkeeping is an in-memory queue for sendChannelQueue: the claimed rows per channel,
// the recorded outcomes and the released rows.
type fakeBookkeeping struct {
	mutex       sync.Mutex
	queued      map[string][]queuedMessage
	recorded    map[int64]deliveryOutcome
	released    []int64
	recordError error
	// releaseError makes every release fail
	releaseError error
	// recordContextErrors notes the context error seen while recording (nil = not cancelled)
	recordContextErrors []error
}

// newFakeBookkeeping returns a fake with count rows per channel (IDs channel-wise from 1, 101 …).
func newFakeBookkeeping(rowsByChannel map[string]int) *fakeBookkeeping {
	bookkeeping := &fakeBookkeeping{queued: map[string][]queuedMessage{}, recorded: map[int64]deliveryOutcome{}}
	firstID := int64(1)
	for _, channel := range []string{ChannelDiscord, ChannelEmail} {
		for i := range rowsByChannel[channel] {
			bookkeeping.queued[channel] = append(bookkeeping.queued[channel], queuedMessage{
				ID: firstID + int64(i), Channel: channel, Kind: kindTicketStaffReply,
				ExpiresAt: time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)})
		}
		firstID += 100
	}
	return bookkeeping
}

// claimQueuedMessages hands out the rows of the channel once.
func (bookkeeping *fakeBookkeeping) claimQueuedMessages(_ context.Context, channel string, _ time.Time) ([]queuedMessage, error) {
	bookkeeping.mutex.Lock()
	defer bookkeeping.mutex.Unlock()
	claimed := bookkeeping.queued[channel]
	delete(bookkeeping.queued, channel)
	return claimed, nil
}

// recordOutcome remembers the outcome (or fails with recordError).
func (bookkeeping *fakeBookkeeping) recordOutcome(ctx context.Context, message queuedMessage, outcome deliveryOutcome, _ time.Time) error {
	bookkeeping.mutex.Lock()
	defer bookkeeping.mutex.Unlock()
	bookkeeping.recordContextErrors = append(bookkeeping.recordContextErrors, ctx.Err())
	if bookkeeping.recordError != nil {
		return bookkeeping.recordError
	}
	bookkeeping.recorded[message.ID] = outcome
	return nil
}

// releaseQueuedMessages remembers the released IDs and answers with releaseError.
func (bookkeeping *fakeBookkeeping) releaseQueuedMessages(_ context.Context, queuedMessages []queuedMessage) error {
	bookkeeping.mutex.Lock()
	defer bookkeeping.mutex.Unlock()
	for _, message := range queuedMessages {
		bookkeeping.released = append(bookkeeping.released, message.ID)
	}
	return bookkeeping.releaseError
}

// newTestSender returns the sender of the core with the fake bookkeeping and a clock of the test.
func newTestSender(bookkeeping *fakeBookkeeping, clock func() time.Time) queueSender {
	return queueSender{bookkeeping: bookkeeping, clock: clock, log: slog.New(slog.DiscardHandler)}
}

// fakeDeliverer is a channel whose deliver answers with outcomeFor and counts the attempts;
// beforeDeliver (optional) runs first, e.g. to block like a hanging mail server.
type fakeDeliverer struct {
	name          string
	outcomeFor    func(message queuedMessage) deliveryOutcome
	beforeDeliver func(ctx context.Context)
	mutex         sync.Mutex
	attempted     []int64
}

// channel, isActive, isKindSwitchedOn and hasPostChannel: an active channel that wants every kind.
func (d *fakeDeliverer) channel() string                   { return d.name }
func (d *fakeDeliverer) isActive() bool                    { return true }
func (d *fakeDeliverer) isKindSwitchedOn(kind string) bool { return true }
func (d *fakeDeliverer) hasPostChannel(string) bool        { return false }

// queueableRecipients is not used by the send loop.
func (d *fakeDeliverer) queueableRecipients(context.Context, string, []int64) (map[int64]bool, error) {
	return nil, nil
}

// deliver counts the attempt and answers with outcomeFor.
func (d *fakeDeliverer) deliver(ctx context.Context, message queuedMessage, _ time.Time) (deliveryOutcome, error) {
	if d.beforeDeliver != nil {
		d.beforeDeliver(ctx)
	}
	d.mutex.Lock()
	d.attempted = append(d.attempted, message.ID)
	d.mutex.Unlock()
	return d.outcomeFor(message), nil
}

// alwaysSent is the outcome of a working channel.
func alwaysSent(queuedMessage) deliveryOutcome { return deliveryOutcome{IsSent: true} }

// fixedClock is a wall clock that does not move.
func fixedClock() time.Time { return time.Date(2026, 11, 20, 18, 0, 0, 0, time.UTC) }

// ---------- Tests ----------

// TestSendChannelQueueStopsWhenUnavailable checks NS-02: the first failure of the server
// retries that row and releases the rest of the channel untouched – one timeout per run,
// not one per row.
func TestSendChannelQueueStopsWhenUnavailable(t *testing.T) {
	bookkeeping := newFakeBookkeeping(map[string]int{ChannelEmail: 5})
	mailChannel := &fakeDeliverer{name: ChannelEmail, outcomeFor: func(queuedMessage) deliveryOutcome {
		return classifyMailError(fmt.Errorf("%w: no route to host", mail.ErrConnection))
	}}
	var report RunReport
	if err := newTestSender(bookkeeping, fixedClock).sendChannelQueue(context.Background(), mailChannel, fixedClock(), &report); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(mailChannel.attempted, []int64{101}) {
		t.Errorf("attempted %v, want only the first row", mailChannel.attempted)
	}
	if outcome := bookkeeping.recorded[101]; !outcome.IsRetry {
		t.Errorf("first row recorded as %+v, want a retry", outcome)
	}
	if !slices.Equal(bookkeeping.released, []int64{102, 103, 104, 105}) {
		t.Errorf("released %v, want the four rows not attempted", bookkeeping.released)
	}
	if report.Retried != 1 || !slices.Equal(report.UnavailableChannels, []string{ChannelEmail}) {
		t.Errorf("report %+v", report)
	}
}

// TestSendChannelQueueRateLimited checks that a rate limit leaves the current row and the rest
// unrecorded and released.
func TestSendChannelQueueRateLimited(t *testing.T) {
	bookkeeping := newFakeBookkeeping(map[string]int{ChannelDiscord: 3})
	discordChannel := &fakeDeliverer{name: ChannelDiscord, outcomeFor: func(message queuedMessage) deliveryOutcome {
		if message.ID == 2 {
			return deliveryOutcome{IsRateLimited: true}
		}
		return deliveryOutcome{IsSent: true}
	}}
	var report RunReport
	if err := newTestSender(bookkeeping, fixedClock).sendChannelQueue(context.Background(), discordChannel, fixedClock(), &report); err != nil {
		t.Fatal(err)
	}
	if len(bookkeeping.recorded) != 1 || !bookkeeping.recorded[1].IsSent || !slices.Equal(bookkeeping.released, []int64{2, 3}) {
		t.Errorf("recorded %v, released %v", bookkeeping.recorded, bookkeeping.released)
	}
	if !report.IsRateLimited || report.Sent != 1 {
		t.Errorf("report %+v", report)
	}
}

// TestSendChannelQueueStopsBeforeClaimRunsOut checks that no attempt starts that could outlast
// the claim: another process could claim and send the row a second time.
func TestSendChannelQueueStopsBeforeClaimRunsOut(t *testing.T) {
	bookkeeping := newFakeBookkeeping(map[string]int{ChannelEmail: 3})
	moment := fixedClock()
	clock := func() time.Time { return moment }
	slowChannel := &fakeDeliverer{name: ChannelEmail, outcomeFor: alwaysSent, beforeDeliver: func(context.Context) {
		// every attempt takes as long as the claim minus what the next attempt needs
		moment = moment.Add(claimDuration - attemptTimeout - claimSafetyMargin + time.Second)
	}}
	var report RunReport
	if err := newTestSender(bookkeeping, clock).sendChannelQueue(context.Background(), slowChannel, fixedClock(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Sent != 1 || !slices.Equal(bookkeeping.released, []int64{102, 103}) {
		t.Errorf("sent %d, released %v – want one sent, two released", report.Sent, bookkeeping.released)
	}
}

// TestSendChannelQueueRecordsAfterCancel checks NS-03: a message sent while the run is
// cancelled (shutdown) is still recorded as sent, and nothing is attempted afterwards.
func TestSendChannelQueueRecordsAfterCancel(t *testing.T) {
	bookkeeping := newFakeBookkeeping(map[string]int{ChannelDiscord: 3})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	discordChannel := &fakeDeliverer{name: ChannelDiscord, outcomeFor: alwaysSent, beforeDeliver: func(context.Context) { cancel() }}
	var report RunReport
	err := newTestSender(bookkeeping, fixedClock).sendChannelQueue(ctx, discordChannel, fixedClock(), &report)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if !bookkeeping.recorded[1].IsSent || bookkeeping.recordContextErrors[0] != nil {
		t.Errorf("sent row not recorded with a live context: %v, %v", bookkeeping.recorded, bookkeeping.recordContextErrors)
	}
	if !slices.Equal(discordChannel.attempted, []int64{1}) || !slices.Equal(bookkeeping.released, []int64{2, 3}) {
		t.Errorf("attempted %v, released %v", discordChannel.attempted, bookkeeping.released)
	}
}

// TestSendChannelQueueRecordError checks that a failed record ends the channel and releases
// only the rows after the attempted one.
func TestSendChannelQueueRecordError(t *testing.T) {
	bookkeeping := newFakeBookkeeping(map[string]int{ChannelDiscord: 3})
	bookkeeping.recordError = errors.New("database down")
	discordChannel := &fakeDeliverer{name: ChannelDiscord, outcomeFor: alwaysSent}
	var report RunReport
	if err := newTestSender(bookkeeping, fixedClock).sendChannelQueue(context.Background(), discordChannel, fixedClock(), &report); err == nil {
		t.Fatal("want the database error")
	}
	if !slices.Equal(bookkeeping.released, []int64{2, 3}) {
		t.Errorf("released %v", bookkeeping.released)
	}
}

// TestSendChannelQueueReleaseError checks that a failed release only leaves a log line: the rows wait until their claim
// runs out, and neither the run nor the state of the channel changes.
func TestSendChannelQueueReleaseError(t *testing.T) {
	bookkeeping := newFakeBookkeeping(map[string]int{ChannelEmail: 3})
	bookkeeping.releaseError = errors.New("message 102: database down")
	mailChannel := &fakeDeliverer{name: ChannelEmail, outcomeFor: func(queuedMessage) deliveryOutcome {
		return deliveryOutcome{IsRetry: true, IsChannelUnavailable: true}
	}}
	var logged strings.Builder
	sender := newTestSender(bookkeeping, fixedClock)
	sender.log = slog.New(slog.NewTextHandler(&logged, nil))
	var report RunReport
	if err := sender.sendChannelQueue(context.Background(), mailChannel, fixedClock(), &report); err != nil {
		t.Fatalf("err = %v, want none", err)
	}
	if !slices.Equal(bookkeeping.released, []int64{102, 103}) || !slices.Equal(report.UnavailableChannels, []string{ChannelEmail}) {
		t.Errorf("released %v, unavailable %v", bookkeeping.released, report.UnavailableChannels)
	}
	if line := logged.String(); !strings.Contains(line, "releasing a queued notification failed") || !strings.Contains(line, "channel=email") ||
		!strings.Contains(line, "message 102: database down") {
		t.Errorf("log = %q", line)
	}
}

// TestSendQueuedMessagesChannelsIndependent checks NS-02: while the mail server hangs,
// Discord sends all its rows – the channels run side by side.
func TestSendQueuedMessagesChannelsIndependent(t *testing.T) {
	bookkeeping := newFakeBookkeeping(map[string]int{ChannelDiscord: 3, ChannelEmail: 2})
	discordDone := make(chan struct{})
	discordChannel := &fakeDeliverer{name: ChannelDiscord, outcomeFor: func(message queuedMessage) deliveryOutcome {
		if message.ID == 3 {
			close(discordDone)
		}
		return deliveryOutcome{IsSent: true}
	}}
	hangingMailChannel := &fakeDeliverer{name: ChannelEmail, beforeDeliver: func(context.Context) {
		select {
		case <-discordDone: // the mail server "answers" only once Discord is through
		case <-time.After(5 * time.Second):
			t.Error("discord waited for the hanging mail server")
		}
	}, outcomeFor: func(queuedMessage) deliveryOutcome { return deliveryOutcome{IsRetry: true, IsChannelUnavailable: true} }}

	var report RunReport
	err := newTestSender(bookkeeping, fixedClock).sendQueues(context.Background(), []deliverer{hangingMailChannel, discordChannel}, fixedClock(), &report)
	if err != nil {
		t.Fatal(err)
	}
	if report.Sent != 3 || report.Retried != 1 || !slices.Equal(report.UnavailableChannels, []string{ChannelEmail}) {
		t.Errorf("report %+v", report)
	}
	if !slices.Equal(bookkeeping.released, []int64{102}) {
		t.Errorf("released %v, want the second mail", bookkeeping.released)
	}
}

// TestRunReportAddChannelReport checks that the reports of the channels add up.
func TestRunReportAddChannelReport(t *testing.T) {
	var report RunReport
	report.addChannelReport(RunReport{Sent: 2, DroppedByReason: map[string]int{DropReasonExpired: 1}})
	report.addChannelReport(RunReport{Retried: 1, IsRateLimited: true, UnavailableChannels: []string{ChannelEmail},
		DroppedByReason: map[string]int{DropReasonExpired: 2, DropReasonRejected: 1}})
	if report.Sent != 2 || report.Retried != 1 || report.DroppedCount() != 4 || report.DroppedByReason[DropReasonExpired] != 3 ||
		!report.IsRateLimited || !slices.Equal(report.UnavailableChannels, []string{ChannelEmail}) || !report.HasActivity() {
		t.Errorf("report %+v", report)
	}
}
