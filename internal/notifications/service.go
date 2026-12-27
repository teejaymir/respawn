// The Service of the core: what it is built from, the registered deliverers, one run (baseline, scan, send,
// clean up) and the baseline itself. The rules are in the package comment (notifications.go).

package notifications

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/auth"
	"respawn/internal/circulars"
	"respawn/internal/events"
	"respawn/internal/news"
	"respawn/internal/payments"
	"respawn/internal/seats"
	"respawn/internal/support"
	"respawn/internal/tournaments"
)

// ---------- Service ----------

// Service finds what to announce, queues it per channel and has the deliverers send the queue.
type Service struct {
	store       *Store
	tournaments *tournaments.Service
	support     *support.Service
	events      *events.Service    // events of the registration, payment and seat mails
	payments    *payments.Service  // payments of the payment mails
	seats       *seats.Service     // seat selections and seats of the seat mails
	circulars   *circulars.Service // planned circular mails and the texts of the mails
	news        *news.Service      // published posts to announce and their current state
	users       *auth.Store        // accounts: the support team, recipients of e-mails
	location    *time.Location     // time zone of the dates in the messages (APP_TIMEZONE)
	// publicURL returns Respawn's address from the site settings (Admin → Darstellung) for
	// the links in messages; "" = not set.
	publicURL func() string
	log       *slog.Logger
	now       func() time.Time // the clock; tests replace it

	// deliverers are the registered channels in a fixed order (UseDiscord …); registered while
	// the app is wired, before the first run, and never changed afterwards.
	deliverers []deliverer

	// wakeups carries at most one pending "something was queued" signal (see Wakeups);
	// buffered with size 1, so signalling never blocks and many signals merge into one run.
	wakeups chan struct{}

	// runMutex runs one RunOnce at a time in this process; the database protects against
	// runs of other processes (see the package comment).
	runMutex sync.Mutex

	// waitingCirculars are the planned circular mails already logged as waiting, with the
	// reason; guarded by runMutex.
	waitingCirculars map[int64]string
}

// Dependencies are what NewService builds the core from: the areas it reports on and the settings its
// messages need.
type Dependencies struct {
	DB          *pgxpool.Pool
	Tournaments *tournaments.Service
	Support     *support.Service
	Events      *events.Service
	Payments    *payments.Service
	Seats       *seats.Service
	Circulars   *circulars.Service
	News        *news.Service
	Accounts    *auth.Store
	PublicURL   func() string  // Respawn's address for the links; may be nil (no links)
	TimeZone    *time.Location // of the dates in the messages (APP_TIMEZONE)
	Log         *slog.Logger
}

// NewService creates the core on the shared connection pool, still without channels –
// internal/app registers them (UseDiscord, UseEmail, UseWebPush). It is also the queue of the circular
// mails, but they come first: internal/app connects it with circulars.Service.UseQueue.
func NewService(dependencies Dependencies) *Service {
	return &Service{store: newStore(dependencies.DB), tournaments: dependencies.Tournaments, support: dependencies.Support,
		events: dependencies.Events, payments: dependencies.Payments, seats: dependencies.Seats,
		circulars: dependencies.Circulars, news: dependencies.News, users: dependencies.Accounts,
		publicURL: dependencies.PublicURL, location: dependencies.TimeZone, log: dependencies.Log,
		now: time.Now, wakeups: make(chan struct{}, 1)}
}

// sitePublicURL returns Respawn's address for links in messages, "" when it is not set.
func (s *Service) sitePublicURL() string {
	if s.publicURL == nil {
		return ""
	}
	return s.publicURL()
}

// listActiveDeliverers returns the channels that are switched on right now, in their order.
func (s *Service) listActiveDeliverers() []deliverer {
	var activeDeliverers []deliverer
	for _, channelDeliverer := range s.deliverers {
		if channelDeliverer.isActive() {
			activeDeliverers = append(activeDeliverers, channelDeliverer)
		}
	}
	return activeDeliverers
}

// Wakeups signals that messages were queued outside a run (support tickets, events, changed
// teams, news, circulars): the loop in cmd/server waits on it besides its ticker and runs at
// once. Nobody has to read it – the integration tests call RunNotificationTasks themselves and
// leave it alone.
func (s *Service) Wakeups() <-chan struct{} {
	return s.wakeups
}

// signalQueued puts a signal into wakeups without ever blocking: if one is pending
// already, the run it triggers sends this message as well.
func (s *Service) signalQueued() {
	select {
	case s.wakeups <- struct{}{}:
	default:
	}
}

// ---------- Queueing ----------

// queueInTransaction runs queue in a transaction and returns the number of messages it queued, 0 with an error: then
// nothing was written.
func (s *Service) queueInTransaction(ctx context.Context, queue func(tx pgx.Tx) (int, error)) (int, error) {
	queuedCount := 0
	err := pgx.BeginFunc(ctx, s.store.db, func(tx pgx.Tx) (err error) {
		queuedCount, err = queue(tx)
		return err
	})
	if err != nil {
		return 0, err
	}
	return queuedCount, nil
}

// ---------- Runs ----------

// RunReport counts what one run did. DroppedByReason counts the dropped messages per
// DropReason… code; Waiting is the size of the queue after the run (all channels);
// UnavailableChannels names the channels whose run stopped because the mail server or Discord
// could not be reached.
type RunReport struct {
	IsBaselineApplied   bool
	Queued              int
	Sent                int
	Retried             int
	DroppedByReason     map[string]int
	Waiting             int
	IsRateLimited       bool
	UnavailableChannels []string
}

// DroppedCount is the number of dropped messages over all reasons.
func (report RunReport) DroppedCount() int {
	count := 0
	for _, reasonCount := range report.DroppedByReason {
		count += reasonCount
	}
	return count
}

// HasActivity reports whether the run queued, sent, retried or dropped anything (only then
// is it worth a line in the log).
func (report RunReport) HasActivity() bool {
	return report.IsBaselineApplied || report.Queued+report.Sent+report.Retried+report.DroppedCount() > 0 || report.IsRateLimited ||
		len(report.UnavailableChannels) > 0
}

// addChannelReport adds the sending outcomes of one channel (sendChannelQueue) to the report.
func (report *RunReport) addChannelReport(channelReport RunReport) {
	report.Sent += channelReport.Sent
	report.Retried += channelReport.Retried
	for reason, count := range channelReport.DroppedByReason {
		if report.DroppedByReason == nil {
			report.DroppedByReason = map[string]int{}
		}
		report.DroppedByReason[reason] += count
	}
	report.IsRateLimited = report.IsRateLimited || channelReport.IsRateLimited
	report.UnavailableChannels = append(report.UnavailableChannels, channelReport.UnavailableChannels...)
}

// addDropped counts a dropped message.
func (report *RunReport) addDropped(reason string) {
	if report.DroppedByReason == nil {
		report.DroppedByReason = map[string]int{}
	}
	report.DroppedByReason[reason]++
}

// RunOnce does one round: nothing while no channel is switched on; otherwise
// 1. send the planned circular mails that are due (into the queue), 2. baseline, then look for new
// announcements and queue them, 3. send the queue of the active channels (each channel on its
// own, see sendQueuedMessages), 4. delete old rows. An error ends the round; the next one starts
// over (nothing is lost: what was not queued is still unannounced, what was not sent still waits).
func (s *Service) RunOnce(ctx context.Context) (RunReport, error) {
	var report RunReport
	activeDeliverers := s.listActiveDeliverers()
	if len(activeDeliverers) == 0 {
		return report, nil
	}
	s.runMutex.Lock()
	defer s.runMutex.Unlock()

	// 1. Planned circular mails first: their messages must be due at the time of this run
	circularQueuedCount, err := s.sendDueCircularMails(ctx, activeDeliverers)
	report.Queued = circularQueuedCount
	if err != nil {
		return report, err
	}
	now := s.now()

	// 2. Baseline and scan
	result, announcementCount, err := s.announceDue(ctx, activeDeliverers, now)
	report.IsBaselineApplied = result == baselineApplied
	report.Queued += announcementCount
	if err != nil {
		return report, err
	}

	// 3. Send
	if err := s.sendQueuedMessages(ctx, activeDeliverers, now, &report); err != nil {
		return report, err
	}

	// 4. Clean up and count what still waits
	if err := s.store.deleteFinishedMessages(ctx, now.Add(-finishedRowsMaxAge)); err != nil {
		return report, err
	}
	report.Waiting, err = s.store.countWaitingMessages(ctx)
	return report, err
}

// announceDue applies a pending baseline and then queues everything that is due at now and not announced yet:
// tournaments, openings of seat selections, news posts. A run and MoveBaseline share it, so both always look for the
// same announcements. It returns what the baseline did and the number of queued messages (also those before an error).
func (s *Service) announceDue(ctx context.Context, activeDeliverers []deliverer, now time.Time) (baselineResult, int, error) {
	result, err := s.applyBaseline(ctx, now)
	if err != nil || result == baselineMoved {
		return result, 0, err
	}
	queuedCount := 0
	for _, queueDue := range []func(context.Context, []deliverer, time.Time) (int, error){
		s.queueAnnouncements, s.queueSeatSelectionOpenings, s.queueNewsAnnouncements,
	} {
		count, err := queueDue(ctx, activeDeliverers, now)
		queuedCount += count
		if err != nil {
			return result, queuedCount, err
		}
	}
	return result, queuedCount, nil
}

// ---------- Baseline ----------

// baselineResult is what applyBaseline did.
type baselineResult int

const (
	baselineUnchanged baselineResult = iota // nothing to apply
	baselineApplied                         // everything that runs now counts as announced
	// baselineMoved: another process switched something on meanwhile. What runs now may not be recorded yet, so this
	// run must not look for announcements; the next one goes by the new baseline.
	baselineMoved
)

// baselineCandidates is what the baseline records as announced: everything that ran when it was loaded.
type baselineCandidates struct {
	startedTournaments []tournaments.StartedTournament
	playableMatches    []tournaments.PlayableMatch
	publicNewsIDs      []int64
	openSelections     []seats.OpenSelection
}

// MoveBaseline sets the baseline to the moment a channel or a kind of tournament message is switched on (rule 3):
// everything that runs now counts as announced, so the channel switched on gets no flood in the middle of an event. The
// channels call it through their hooks (discord.Service.SetNotificationsSwitchedOnListener) before they save the
// switch – so the channels active right now are the ones from before it. On an error they save nothing.
//
// There is only one baseline for all channels, so it must take nothing from those that are active already. Under
// runMutex, like a run (saving the switch waits for a run in progress):
//   - What is due now is queued for them first.
//   - The baseline is applied here and not by the next run: a tournament that starts or a news post published until
//     then is news for every channel. It records only what was loaded before the queueing, so what begins in
//     between stays for the next run.
//   - Moving and applying are one transaction: if it fails, the old baseline stays, and the next run neither
//     swallows nor repeats anything.
func (s *Service) MoveBaseline(ctx context.Context, switchedOnAt time.Time) error {
	s.runMutex.Lock()
	defer s.runMutex.Unlock()
	now := s.now()

	// 1. What runs now
	candidates, err := s.loadBaselineCandidates(ctx, now)
	if err != nil {
		return err
	}

	// 2. Catch up the channels that are active already (none: nothing is due for anybody)
	if activeDeliverers := s.listActiveDeliverers(); len(activeDeliverers) > 0 {
		_, queuedCount, err := s.announceDue(ctx, activeDeliverers, now)
		if queuedCount > 0 {
			s.signalQueued()
		}
		if err != nil {
			return err
		}
	}

	// 3. Move the baseline and record what ran. The settings row comes first, as in applyBaseline
	return pgx.BeginFunc(ctx, s.store.db, func(tx pgx.Tx) error {
		if _, err := lockBaselineInTx(ctx, tx); err != nil {
			return err
		}
		if err := recordCandidatesInTx(ctx, tx, candidates, now); err != nil {
			return err
		}
		return saveMovedBaselineInTx(ctx, tx, switchedOnAt)
	})
}

// applyBaseline records everything that runs at now as announced without queueing anything, when
// notification_settings.enabled_at differs from the value applied last time. MoveBaseline sets and applies it in one
// step; what is left for a run is a moment set directly in the database (sample data, an older version of Respawn that
// was stopped before its next run). No baseline set yet (never switched on): nothing. The candidates are loaded before
// the transaction; it locks the settings row and looks whether the baseline is still the same, so two runs do not
// apply it twice.
func (s *Service) applyBaseline(ctx context.Context, now time.Time) (baselineResult, error) {
	// 1. Set and not applied yet? Then load all current candidates
	pending, err := s.store.loadBaseline(ctx)
	if err != nil || !pending.isPending() {
		return baselineUnchanged, err
	}
	candidates, err := s.loadBaselineCandidates(ctx, now)
	if err != nil {
		return baselineUnchanged, err
	}

	// 2. Record them
	result := baselineUnchanged
	err = pgx.BeginFunc(ctx, s.store.db, func(tx pgx.Tx) error {
		current, err := lockBaselineInTx(ctx, tx)
		if err != nil {
			return err
		}
		if !isSameMoment(current.EnabledAt, pending.EnabledAt) {
			result = baselineMoved
			return nil
		}
		if !current.isPending() {
			return nil // another run was faster
		}
		if err := recordCandidatesInTx(ctx, tx, candidates, now); err != nil {
			return err
		}
		result = baselineApplied
		return saveAppliedBaselineInTx(ctx, tx, *current.EnabledAt)
	})
	if err != nil {
		return baselineUnchanged, err
	}
	return result, nil
}

// loadBaselineCandidates loads what runs at now: started tournaments, playable pairings, news posts of the last day and
// open seat selections.
func (s *Service) loadBaselineCandidates(ctx context.Context, now time.Time) (baselineCandidates, error) {
	var candidates baselineCandidates
	var err error
	if candidates.startedTournaments, err = s.tournaments.ListStartedTournaments(ctx, now); err != nil {
		return candidates, err
	}
	if candidates.playableMatches, err = s.tournaments.ListPlayableMatches(ctx, now); err != nil {
		return candidates, err
	}
	if candidates.publicNewsIDs, err = s.store.listPublicNewsIDs(ctx, now); err != nil {
		return candidates, err
	}
	if s.seats != nil {
		candidates.openSelections, err = s.seats.ListOpenSelections(ctx, now)
	}
	return candidates, err
}

// recordCandidatesInTx records the candidates as announced, in the lock order of the application: tournaments, news,
// events. What is gone meanwhile is left out.
func recordCandidatesInTx(ctx context.Context, tx pgx.Tx, candidates baselineCandidates, now time.Time) error {
	if err := recordRunningTournamentsInTx(ctx, tx, candidates.startedTournaments, candidates.playableMatches, now); err != nil {
		return err
	}
	if err := recordPublicNewsInTx(ctx, tx, candidates.publicNewsIDs, now); err != nil {
		return err
	}
	return recordOpenSeatSelectionsInTx(ctx, tx, candidates.openSelections, now)
}
