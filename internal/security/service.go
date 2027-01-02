// The service: recording incidents, listing and counting them, and the clean-up by the ticker. The
// active blocks are in service_blocks.go, the published credentials in known_credentials.go, the shared
// address in shared_address.go.

package security

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/ratelimit"
)

const (
	// incidentRetention is how long incidents are kept; client and e-mail addresses are personal data.
	incidentRetention = 90 * 24 * time.Hour
	// maxIncidentsPerKind bounds the table; beyond it the oldest rows of the kind are deleted.
	maxIncidentsPerKind = 2000
	// recordTimeout limits storing one incident: it happens within the request that caused it.
	recordTimeout = 5 * time.Second
)

// Service records incidents and knows the active blocks of this instance.
type Service struct {
	store     *Store
	registry  *ratelimit.Registry
	admission *admission
	log       *slog.Logger
	// knownCredentialCheck is set in production only (see CheckKnownCredentials)
	knownCredentialCheck *KnownCredentialCheck
	// sharedAddressCheck is set in production only (see CheckSharedAddress)
	sharedAddressCheck *SharedAddressCheck
}

// NewService creates the service and listens to new blocks of the registry.
func NewService(db *pgxpool.Pool, registry *ratelimit.Registry, log *slog.Logger) *Service {
	service := &Service{store: newStore(db), registry: registry, admission: newAdmission(maxIncidentsPerKindAndHour), log: log}
	registry.SetBlockListener(service.recordBlock)
	return service
}

// RegisterLimiters adds limiters whose blocks the page shows.
func (s *Service) RegisterLimiters(limiters ...ratelimit.Limiter) {
	s.registry.Register(limiters...)
}

// ---------- Recording ----------

// recordBlock stores a new block (ratelimit.BlockListener: called once per block).
func (s *Service) recordBlock(limiter ratelimit.LimiterName, subject ratelimit.Subject, blockedAt time.Time) {
	kind, isKnown := kindOfLimiter(limiter)
	if !isKnown {
		s.log.Error("limiter without kind of incident", "limiter", limiter)
		return
	}
	s.log.Warn("client blocked", "limiter", limiter, "client", subject.ClientNetwork, "user_id", subject.UserID)
	s.record("", newIncident{OccurredAt: blockedAt, Kind: kind, ClientNetwork: subject.ClientNetwork,
		UserID: subject.UserID, Subject: subject.Email, Detail: string(limiter)})
}

// RecordBotRejection stores a registration refused as automated, once per network, reason and
// hour. email is the typed address, reason one of account.Refusal….
func (s *Service) RecordBotRejection(clientNetwork, email, reason string) {
	s.record(repetitionKey(KindRegistrationBotRejected, clientNetwork, reason),
		newIncident{OccurredAt: time.Now(), Kind: KindRegistrationBotRejected, ClientNetwork: clientNetwork, Subject: email, Detail: reason})
}

// RecordCSPViolation stores a reported violation, once per network, directive, blocked address and
// hour.
func (s *Service) RecordCSPViolation(violation CSPViolation) {
	s.record(repetitionKey(KindCSPViolation, violation.ClientNetwork, violation.Directive, violation.BlockedURI),
		newIncident{OccurredAt: time.Now(), Kind: KindCSPViolation, ClientNetwork: violation.ClientNetwork,
			Subject: violation.Document, Detail: violation.Directive + " " + violation.BlockedURI})
}

// record stores an incident if the admission lets it through. It does not use the context of the
// request on purpose: a client that hangs up right after sending would otherwise cancel the
// insert and stay out of the list. A failure is only logged – the request goes on.
func (s *Service) record(repetitionKey string, incident newIncident) {
	if !s.admission.admits(incident.Kind, repetitionKey) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), recordTimeout)
	defer cancel()
	if err := s.store.insertIncident(ctx, incident); err != nil {
		s.log.Warn("recording a security incident failed", "kind", incident.Kind, "error", err)
	}
}

// ---------- Reading ----------

// incidentRow is one line of the incidents.
type incidentRow struct {
	Incident
	// IsBlock: the incident is a block, so the page tells whether it is still active.
	IsBlock  bool
	IsActive bool
}

// listIncidents returns a page of the incidents of a kind ("" = all), newest first, and how many there
// are. Those whose block is among the active ones are marked.
func (s *Service) listIncidents(ctx context.Context, kind Kind, activeBlocks []ratelimit.Block, limit, offset int) ([]incidentRow, int, error) {
	incidents, total, err := s.store.listIncidents(ctx, kind, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	activeReports := reportsOf(activeBlocks)
	rows := make([]incidentRow, len(incidents))
	for i, incident := range incidents {
		rows[i] = incidentRow{Incident: incident, IsBlock: isBlockKind(incident.Kind),
			IsActive: activeReports[reportOf(incident.Detail, incident.ClientNetwork, incident.OccurredAt)]}
	}
	return rows, total, nil
}

// ---------- Overview ----------

// overviewWindow is how far back the card on Admin → Übersicht counts incidents.
const overviewWindow = 24 * time.Hour

// OverviewFigures are the numbers of the card "Sicherheit" on Admin → Übersicht.
type OverviewFigures struct {
	ActiveBlocks  int // blocks of the limiters of this instance that are in force now
	Blocks        int // blocks that began within the last 24 hours, of every limiter
	BotRejections int // registrations refused as automated within the last 24 hours
	CSPViolations int // violations of the Content Security Policy reported within the last 24 hours
}

// OverviewFigures counts the active blocks and the incidents of the last 24 hours.
func (s *Service) OverviewFigures(ctx context.Context, now time.Time) (OverviewFigures, error) {
	countsByKind, err := s.store.countIncidentsSince(ctx, now.Add(-overviewWindow))
	if err != nil {
		return OverviewFigures{}, err
	}
	figures := OverviewFigures{ActiveBlocks: len(s.activeBlocks()),
		BotRejections: countsByKind[KindRegistrationBotRejected], CSPViolations: countsByKind[KindCSPViolation]}
	for _, kind := range blockKinds {
		figures.Blocks += countsByKind[kind]
	}
	return figures, nil
}

// ---------- Ticker ----------

// RunTasks stores how many incidents were suppressed since the last run and deletes incidents
// that are too old or too many. The ticker calls it every minute.
func (s *Service) RunTasks(ctx context.Context) error {
	var taskErrors []error
	for kind, count := range s.admission.takeSuppressed() {
		if err := s.store.addSuppressed(ctx, kind, count); err != nil {
			s.admission.returnSuppressed(kind, count)
			taskErrors = append(taskErrors, err)
		}
	}
	taskErrors = append(taskErrors, s.store.deleteOldIncidents(ctx, time.Now().Add(-incidentRetention), maxIncidentsPerKind))
	return errors.Join(taskErrors...)
}
