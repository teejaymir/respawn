// The payment service: what it is built from, sorting the errors of PayPal and starting a payment.
// Completing is in service_complete.go, the ticker in service_checks.go, refunding in service_refund.go,
// reading for others in service_reading.go.

package payments

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/auth"
	"respawn/internal/eventaccess"
	"respawn/internal/hooks"
	"respawn/internal/messages"
	"respawn/internal/paypal"
	"respawn/internal/ratelimit"
	"respawn/web"
)

// paypalCallTimeout limits one call to PayPal (order, capture, lookups). The capture runs
// inside the transaction that holds the lock on the event, so it must not hang forever.
const paypalCallTimeout = 20 * time.Second

// Service starts and completes payments. Respawn's public address and the site title come from
// the site settings (functions, so a change applies at once).
type Service struct {
	store     *Store
	accounts  *auth.Store // roles of the payer, see CanOrderPayerSeeEvent
	paypal    *paypal.Service
	publicURL func() string // e.g. "https://lan.example.org"; "" = not set, no online payment
	siteTitle func() string // brand name on PayPal's page
	log       *slog.Logger
	now       func() time.Time
	// PaymentChanged fires after a payment change is committed (ChangeCompleted: the money arrived,
	// from the return route or the ticker; ChangeRefunded: the orga refunded). internal/app adds the
	// notification core, so payments does not import it. The receivers run in the request or the
	// ticker, so they should be quick.
	PaymentChanged *hooks.Hook[PaymentChange]
	// transactionSlots limits the completions and refunds running at once (nil = no limit).
	transactionSlots transactionSlots
	// paymentGates let one return, ticker or refund at a time work on a payment.
	paymentGates *paymentGates
	// unshownOrders remembers for the ticker which old orders PayPal does not show.
	unshownOrders *unshownOrders
	// lookupLimiter counts, per payer, the nicknames typed that cannot be paid for
	// (maxLookupsPerHour in lookupWindow), see ErrTooManyLookups.
	lookupLimiter *ratelimit.Window
}

// NewService creates the service. accounts loads the payer of an order with the roles. publicURL builds
// the return and cancel addresses for PayPal – never the Host header of the request, which an attacker
// controls. Whoever only reads payments (the sample data, tests) may leave PayPal and both functions nil.
func NewService(db *pgxpool.Pool, accounts *auth.Store, paypalService *paypal.Service, publicURL, siteTitle func() string, log *slog.Logger) *Service {
	return &Service{store: NewStore(db), accounts: accounts, paypal: paypalService, publicURL: publicURL, siteTitle: siteTitle, log: log, now: time.Now,
		transactionSlots: newTransactionSlots(maxConcurrentPayPalTransactions),
		paymentGates:     newPaymentGates(time.Now),
		unshownOrders:    newUnshownOrders(),
		lookupLimiter:    ratelimit.NewWindow(maxLookupsPerHour, lookupWindow),
		PaymentChanged:   hooks.New[PaymentChange]("payment changed", log)}
}

// IsEventVisible reports whether the viewer may see the event (internal/eventaccess) – for the
// pages the way back from PayPal ends on.
func (s *Service) IsEventVisible(ctx context.Context, eventID int64, viewer eventaccess.Viewer) (bool, error) {
	return eventaccess.IsVisible(ctx, s.store.db, eventID, viewer)
}

// IsAvailable reports whether entry fees can be paid online right now: PayPal is ready and
// Respawn's public address is set (PayPal needs it for the way back). Nil-safe.
func (s *Service) IsAvailable() bool {
	return s != nil && s.paypal.IsReady() && s.publicURL() != ""
}

// recordPayPalOutcome remembers the outcome of a PayPal call as the last error under Admin →
// PayPal (nil clears it). Failing to save it is only logged – the payment goes on.
func (s *Service) recordPayPalOutcome(ctx context.Context, callError error) {
	if err := s.paypal.RecordError(ctx, callError); err != nil {
		s.log.Warn("recording the paypal outcome failed", "error", err)
	}
}

// payPalErrorKind sorts an error of a PayPal call (classifyPayPalError) – the one place that
// decides what an error means for the ticker, the last error under Admin → PayPal and refunds.
type payPalErrorKind int

const (
	// payPalAnswer: no error, or a regular answer of PayPal about the payment (not approved,
	// declined, unknown, already captured) – never the last error under Admin → PayPal.
	payPalAnswer payPalErrorKind = iota
	// payPalOutage: PayPal did not answer in a usable way (not reachable, a 5xx or 429, an unreadable
	// answer, credentials refused). That is mostly PayPal as a whole, but it may be one order or capture:
	// the ticker gives up only after maxOutagesPerRound of them, a refund reports ErrPayPalFailed.
	payPalOutage
	// payPalRefusal: PayPal refused the request (ErrRejected) or answered with something Respawn
	// cannot use (errUnexpectedAnswer). It concerns one payment, but it is recorded as the last
	// error like an outage, because it often means wrong settings.
	payPalRefusal
	// payPalOtherFailure: anything else (a database error, an invalid ID) – one payment only,
	// not recorded as the last error by the ticker.
	payPalOtherFailure
)

// classifyPayPalError sorts err into a payPalErrorKind.
func classifyPayPalError(err error) payPalErrorKind {
	switch {
	case err == nil, errors.Is(err, paypal.ErrOrderNotApproved), errors.Is(err, paypal.ErrDeclined),
		errors.Is(err, paypal.ErrAlreadyCaptured), errors.Is(err, paypal.ErrNotFound):
		return payPalAnswer
	case errors.Is(err, paypal.ErrUnavailable), errors.Is(err, paypal.ErrAuthentication):
		return payPalOutage
	case errors.Is(err, paypal.ErrRejected), errors.Is(err, errUnexpectedAnswer):
		return payPalRefusal
	}
	return payPalOtherFailure
}

// isRecordedAsLastError reports whether the ticker records an error of this kind as the last
// error under Admin → PayPal: a failure of the connection or a refusal.
func (kind payPalErrorKind) isRecordedAsLastError() bool {
	return kind == payPalOutage || kind == payPalRefusal
}

// errUnexpectedAnswer: PayPal answered, but with something Respawn cannot use (an unknown
// capture status, a completed order without a capture). It concerns one payment only, so the
// ticker carries on with the others instead of treating it as an outage.
var errUnexpectedAnswer = errors.New("unexpected paypal answer")

// ---------- Starting ----------

// Start begins the payment of the entry fee of an event for the people in input (the payer
// and/or others, at most maxSharesPerPayment) and returns PayPal's checked approval link (the
// caller redirects there). Checks: online payment available (ErrUnavailable), event exists with
// an entry fee and is not over; the people (resolvePeople: ErrNoPeople, ErrTooManyPeople,
// ErrRecipientsUnavailable, ErrTooManyLookups); a free seat for each of them (a *NotEnoughSeatsError,
// pre-check without a lock – the completion decides again); the registrations (see Store.CreatePayment).
// One order of the whole sum is created at PayPal. If PayPal fails, the row is given up (expired)
// and ErrPayPalFailed comes back; nothing is charged either way, money only moves in the completion.
func (s *Service) Start(ctx context.Context, input StartInput) (string, error) {
	// 1. Pre-checks
	if !s.IsAvailable() {
		return "", ErrUnavailable
	}
	facts, err := loadEventFacts(ctx, s.store.db, input.EventID, false)
	if err != nil {
		return "", err
	}
	switch {
	case facts.EntryFeeCents == 0:
		return "", ErrNoEntryFee
	case facts.hasEnded(s.now()):
		return "", ErrEventEnded
	}

	// 2. The people, and a seat for each
	people, err := s.resolvePeople(ctx, input)
	if err != nil {
		return "", err
	}
	if !facts.hasRoomFor(len(people.AttendeeUserIDs)) {
		return "", &NotEnoughSeatsError{PeopleCount: len(people.AttendeeUserIDs)}
	}

	// 3. The row (checks the registrations and the attempts of the last hour). It carries the mode of the client that
	//    creates the order below, not of the setting: an administrator may switch it in between
	client, err := s.paypal.Client()
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	payment, err := s.store.CreatePayment(ctx, NewPayment{EventID: input.EventID, PayerUserID: input.PayerUserID,
		AttendeeUserIDs: people.AttendeeUserIDs, NicknamesByUserID: people.NicknamesByUserID,
		EntryFeeCents: facts.EntryFeeCents, IsSandbox: client.IsSandbox()})
	if err != nil {
		return "", err
	}

	// 4. The order at PayPal (one purchase unit, no items); return and cancel address from the
	//    public address of the site
	paymentAddress := fmt.Sprintf("%s/events/%d/payment", s.publicURL(), input.EventID)
	orderContext, cancel := context.WithTimeout(ctx, paypalCallTimeout)
	defer cancel()
	order, err := client.CreateOrder(orderContext, paypal.OrderRequest{
		RequestKey: payment.RequestKey, EventID: input.EventID,
		Description: orderDescription(facts.Name, len(people.AttendeeUserIDs)), AmountCents: payment.AmountCents,
		BrandName: s.siteTitle(), ReturnURL: paymentAddress + "/return", CancelURL: paymentAddress + "/cancel",
	})
	s.recordPayPalOutcome(ctx, err)
	if err != nil {
		s.log.Warn("creating the paypal order failed", "payment", payment.ID, "event", input.EventID, "error", err)
		s.expireAfterFailure(ctx, payment.ID)
		return "", fmt.Errorf("%w: %w", ErrPayPalFailed, err)
	}

	// 5. Remember the order; the ticker finds it from here on
	if err := s.store.SetOrderID(ctx, payment.ID, order.ID); err != nil {
		s.expireAfterFailure(ctx, payment.ID)
		return "", err
	}
	return order.ApproveURL, nil
}

// maxOrderDescriptionEventNameRunes is how much of the event name goes into the description of
// an order for several people; the rest of PayPal's 127 characters is for the text after it.
const maxOrderDescriptionEventNameRunes = 90

// orderDescription is the description PayPal shows for the order: the event name for one
// person, "<event> – Eintritt für N Personen" for several.
func orderDescription(eventName string, peopleCount int) string {
	if peopleCount <= 1 {
		return eventName
	}
	return messages.TextWith("payments.order_description_people", map[string]any{
		"Event": web.TruncateRunes(eventName, maxOrderDescriptionEventNameRunes), "People": peopleCount})
}

// expireAfterFailure gives up a payment whose order could not be created; a failure to do so
// is only logged (the ticker gives the row up after orderCreationGracePeriod anyway).
func (s *Service) expireAfterFailure(ctx context.Context, paymentID int64) {
	if err := s.store.MarkExpired(ctx, paymentID); err != nil {
		s.log.Warn("expiring a failed payment failed", "payment", paymentID, "error", err)
	}
}
