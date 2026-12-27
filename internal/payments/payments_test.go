package payments

// Unit tests without a database: the seat and registration rules of the completion, the
// messages per outcome and error, and the hook PaymentChanged. The flows with PayPal and the
// database are covered by the integration tests (test/e2e/payments_test.go).

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"respawn/internal/attendance"
	"respawn/internal/paypal"
	"respawn/internal/ratelimit"
	"respawn/web"
)

// TestNotCapturedReasons checks the order of the checks before a capture, for one person and
// for several: personal reasons first (and per person), then the end, then the seats for all.
func TestNotCapturedReasons(t *testing.T) {
	now := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	service := &Service{now: func() time.Time { return now }}
	open := eventFacts{EndsAt: now.Add(time.Hour), MaxParticipants: 4, PaidCount: 1}
	exactFit := eventFacts{EndsAt: now.Add(time.Hour), MaxParticipants: 4, PaidCount: 2}
	oneTooMany := eventFacts{EndsAt: now.Add(time.Hour), MaxParticipants: 4, PaidCount: 3}
	ended := eventFacts{EndsAt: now, MaxParticipants: 4}
	full := eventFacts{EndsAt: now.Add(time.Hour), MaxParticipants: 2, PaidCount: 2}
	oneShare := []Share{{ID: 1, UserID: 10}}
	twoShares := []Share{{ID: 1, UserID: 10}, {ID: 2, UserID: 11}}
	registered := map[int64]string{10: attendance.StatusRegistered, 11: attendance.StatusRegistered}
	testCases := []struct {
		description       string
		facts             eventFacts
		shares            []Share
		attendeeStatuses  map[int64]string
		hasOtherShare     map[int64]bool
		wantPaymentReason string
		wantSharesReasons []string
	}{
		{"seat free", open, oneShare, registered, nil, "", []string{""}},
		{"registration gone", open, oneShare, map[int64]string{}, nil, ReasonNotRegistered, []string{ReasonNotRegistered}},
		{"paid in the meantime", full, oneShare, map[int64]string{10: attendance.StatusPaid}, nil, ReasonAlreadyPaid, []string{ReasonAlreadyPaid}},
		{"other payment holds the money", full, oneShare, registered, map[int64]bool{10: true}, ReasonAlreadyPaid, []string{ReasonAlreadyPaid}},
		{"orga in the meantime", open, oneShare, map[int64]string{10: attendance.StatusOrga}, nil, ReasonAlreadyPaid, []string{ReasonAlreadyPaid}},
		{"event over", ended, oneShare, registered, nil, ReasonEventEnded, []string{ReasonEventEnded}},
		{"fully booked", full, oneShare, registered, nil, ReasonEventFull, []string{ReasonEventFull}},
		{"two people fit exactly", exactFit, twoShares, registered, nil, "", []string{"", ""}},
		{"two people, one seat too few", oneTooMany, twoShares, registered, nil, ReasonEventFull, []string{ReasonEventFull, ReasonEventFull}},
		{"two people, event over", ended, twoShares, registered, nil, ReasonEventEnded, []string{ReasonEventEnded, ReasonEventEnded}},
		{"only the blocking person has a reason", open, twoShares, map[int64]string{10: attendance.StatusRegistered}, nil,
			ReasonNotRegistered, []string{"", ReasonNotRegistered}},
		{"not registered outweighs already paid", open, twoShares,
			map[int64]string{10: attendance.StatusPaid}, nil, ReasonNotRegistered, []string{ReasonAlreadyPaid, ReasonNotRegistered}},
		{"a personal reason beats a full event", full, twoShares,
			map[int64]string{10: attendance.StatusRegistered, 11: attendance.StatusPaid}, nil, ReasonAlreadyPaid, []string{"", ReasonAlreadyPaid}},
		{"deleted account counts as not registered", open, []Share{{ID: 1, UserID: 0}}, registered, nil, ReasonNotRegistered, []string{ReasonNotRegistered}},
	}
	for _, testCase := range testCases {
		gotPaymentReason, gotShareReasons := service.notCapturedReasons(testCase.facts, testCase.shares,
			testCase.attendeeStatuses, testCase.hasOtherShare)
		if gotPaymentReason != testCase.wantPaymentReason || !slices.Equal(gotShareReasons, testCase.wantSharesReasons) {
			t.Errorf("%s: reasons %q %q, want %q %q", testCase.description, gotPaymentReason, gotShareReasons,
				testCase.wantPaymentReason, testCase.wantSharesReasons)
		}
	}
}

// TestReturnFlash checks that every outcome of the return gets its own message of the right kind.
func TestReturnFlash(t *testing.T) {
	onlyPayer := ReturnSummary{PeopleCount: 1, IsOnlyPayer: true}
	testCases := []struct {
		payment  Payment
		wantKind string
	}{
		{Payment{Status: StatusCompleted, AmountCents: 2500}, web.KindSuccess},
		{Payment{Status: StatusPending}, web.KindInfo},
		{Payment{Status: StatusDeclined}, web.KindError},
		{Payment{Status: StatusRefunded}, web.KindInfo},
		{Payment{Status: StatusExpired}, web.KindError},
		{Payment{Status: StatusExpired, CaptureID: "CAP1"}, web.KindError}, // the money was taken, it must not say otherwise
		{Payment{Status: StatusCreated}, web.KindInfo},
		{Payment{Status: StatusNotCaptured, NotCapturedReason: ReasonEventFull}, web.KindError},
		{Payment{Status: StatusNotCaptured, NotCapturedReason: ReasonEventEnded}, web.KindError},
		{Payment{Status: StatusNotCaptured, NotCapturedReason: ReasonNotRegistered}, web.KindError},
		{Payment{Status: StatusNotCaptured, NotCapturedReason: ReasonAlreadyPaid}, web.KindInfo},
	}
	seenMessages := map[string]bool{}
	for _, testCase := range testCases {
		kind, message := returnFlash(ReturnResult{Payment: testCase.payment, Summary: onlyPayer})
		if kind != testCase.wantKind || message == "" {
			t.Errorf("%s/%s: kind %q, message %q", testCase.payment.Status, testCase.payment.NotCapturedReason, kind, message)
		}
		if seenMessages[message] {
			t.Errorf("%s/%s: message %q used twice", testCase.payment.Status, testCase.payment.NotCapturedReason, message)
		}
		seenMessages[message] = true
	}
}

// TestReturnFlashForPeople checks the messages of payments for several people: the number of
// people and the amount, the names of the blocking people (as plain text), the seats for all.
func TestReturnFlashForPeople(t *testing.T) {
	summary := ReturnSummary{PeopleCount: 3, BlockedNicknames: []string{"Anna", "<b>Bo</b>"}}
	testCases := []struct {
		description string
		payment     Payment
		summary     ReturnSummary
		wantKind    string
		wantParts   []string
	}{
		{"completed", Payment{Status: StatusCompleted, AmountCents: 7500}, summary, web.KindSuccess, []string{"75,00", "3 Personen"}},
		{"completed for one other person", Payment{Status: StatusCompleted, AmountCents: 2500}, ReturnSummary{PeopleCount: 1},
			web.KindSuccess, []string{"25,00", "1 Person "}},
		{"pending", Payment{Status: StatusPending}, summary, web.KindInfo, []string{"alle"}},
		{"people blocked", Payment{Status: StatusNotCaptured, NotCapturedReason: ReasonNotRegistered}, summary, web.KindError,
			[]string{"Anna, <b>Bo</b>", "nichts abgebucht"}},
		{"people blocked, accounts deleted", Payment{Status: StatusNotCaptured, NotCapturedReason: ReasonAlreadyPaid},
			ReturnSummary{PeopleCount: 2}, web.KindError, []string{"mindestens eine Person", "nichts abgebucht"}},
		{"not enough seats", Payment{Status: StatusNotCaptured, NotCapturedReason: ReasonEventFull}, summary, web.KindError,
			[]string{"alle 3 Personen", "nichts abgebucht"}},
		{"event ended keeps the plain text", Payment{Status: StatusNotCaptured, NotCapturedReason: ReasonEventEnded}, summary,
			web.KindError, []string{"vorbei"}},
		{"declined keeps the plain text", Payment{Status: StatusDeclined}, summary, web.KindError, []string{"abgelehnt"}},
	}
	for _, testCase := range testCases {
		kind, message := returnFlash(ReturnResult{Payment: testCase.payment, Summary: testCase.summary})
		if kind != testCase.wantKind {
			t.Errorf("%s: kind %q, want %q", testCase.description, kind, testCase.wantKind)
		}
		for _, part := range testCase.wantParts {
			if !strings.Contains(message, part) {
				t.Errorf("%s: message %q lacks %q", testCase.description, message, part)
			}
		}
	}
}

// TestReturnFlashOfExpiredPayment checks that a payment given up without a capture ID never says that nothing was charged,
// whoever it was for: Respawn only knows of no capture, so the payer has to look at PayPal before paying again.
func TestReturnFlashOfExpiredPayment(t *testing.T) {
	for description, summary := range map[string]ReturnSummary{
		"for the payer alone":  {PeopleCount: 1, IsOnlyPayer: true},
		"for one other person": {PeopleCount: 1},
		"for several people":   {PeopleCount: 3},
	} {
		kind, message := returnFlash(ReturnResult{Payment: Payment{Status: StatusExpired}, Summary: summary})
		if kind != web.KindError {
			t.Errorf("%s: kind %q, want %q", description, kind, web.KindError)
		}
		if strings.Contains(message, "nichts abgebucht") {
			t.Errorf("%s: message %q claims that nothing was charged", description, message)
		}
		for _, part := range []string{"abgelaufen", "Sieh bitte trotzdem bei PayPal nach", "melde dich bei der Orga"} {
			if !strings.Contains(message, part) {
				t.Errorf("%s: message %q lacks %q", description, message, part)
			}
		}
	}
}

// TestStartErrorMessage checks the status per error of Start, also for wrapped errors.
func TestStartErrorMessage(t *testing.T) {
	testCases := map[error]int{
		ErrEventNotFound: http.StatusNotFound, ErrUnavailable: http.StatusConflict, ErrNoEntryFee: http.StatusConflict,
		ErrEventEnded: http.StatusConflict, ErrEventFull: http.StatusConflict, ErrNotRegistered: http.StatusConflict,
		ErrAlreadyPaid: http.StatusConflict, ErrOrgaPaysNothing: http.StatusConflict, ErrPaymentPending: http.StatusConflict,
		ErrTooManyAttempts: http.StatusTooManyRequests, ErrTooManyPeople: http.StatusUnprocessableEntity,
		ErrNoPeople: http.StatusUnprocessableEntity, ErrTooManyLookups: http.StatusTooManyRequests,
		&RecipientsUnavailableError{Nicknames: []string{"Anna", "Bo"}}: http.StatusConflict,
		ErrPayerNotFound: http.StatusNotFound,
		fmt.Errorf("wrapped: %w", &NotEnoughSeatsError{PeopleCount: 3}): http.StatusConflict,
		fmt.Errorf("%w: %w", ErrPayPalFailed, paypal.ErrUnavailable):    http.StatusServiceUnavailable,
	}
	for err, wantStatus := range testCases {
		userError := startErrorMessage(err)
		if userError == nil || userError.Status != wantStatus || userError.Message == "" {
			t.Errorf("%v: %+v, want status %d", err, userError, wantStatus)
		}
	}
	if startErrorMessage(errors.New("database down")) != nil {
		t.Error("unknown error: want no message (500)")
	}
}

// TestPaymentChangedHook checks that a completed payment reaches the receiver and that no
// receiver is fine.
func TestPaymentChangedHook(t *testing.T) {
	service := NewService(nil, nil, nil, nil, nil, slog.New(slog.DiscardHandler))
	service.PaymentChanged.Fire(context.Background(), PaymentChange{Kind: ChangeCompleted}) // no receiver: nothing happens
	var received []PaymentChange
	service.PaymentChanged.Add(func(_ context.Context, change PaymentChange) error {
		received = append(received, change)
		return nil
	})
	change := PaymentChange{Kind: ChangeCompleted, EventID: 3, PaymentID: 11, PayerUserID: 5, AttendeeUserIDs: []int64{7, 8}}
	service.PaymentChanged.Fire(context.Background(), change)
	if len(received) != 1 || !reflect.DeepEqual(received[0], change) {
		t.Errorf("receiver got %+v, want %+v", received, change)
	}
}

// TestIsAvailableWithoutService checks that a nil service means "no online payment".
func TestIsAvailableWithoutService(t *testing.T) {
	var service *Service
	if service.IsAvailable() {
		t.Error("nil service: want unavailable")
	}
}

// TestClassifyPayPalError checks the one place that sorts the errors of PayPal calls: regular
// answers go on, two outages stop the ticker round (and one makes a refund ErrPayPalFailed),
// everything else only skips the payment – and which kinds become the last error under
// Admin → PayPal.
func TestClassifyPayPalError(t *testing.T) {
	testCases := []struct {
		description   string
		err           error
		wantKind      payPalErrorKind
		wantLastError bool
	}{
		{"no error", nil, payPalAnswer, false},
		{"not approved yet", paypal.ErrOrderNotApproved, payPalAnswer, false},
		{"declined", paypal.ErrDeclined, payPalAnswer, false},
		{"already captured", paypal.ErrAlreadyCaptured, payPalAnswer, false},
		{"unknown at PayPal", paypal.ErrNotFound, payPalAnswer, false},
		{"not reachable", fmt.Errorf("%w: %w", ErrPayPalFailed, paypal.ErrUnavailable), payPalOutage, true},
		{"credentials refused", paypal.ErrAuthentication, payPalOutage, true},
		{"request refused for one order", fmt.Errorf("%w: %w", ErrPayPalFailed, paypal.ErrRejected), payPalRefusal, true},
		{"unexpected capture status", fmt.Errorf("%w: unexpected capture status %q", errUnexpectedAnswer, "UNHEARD_OF"),
			payPalRefusal, true},
		{"invalid id", paypal.ErrInvalidID, payPalOtherFailure, false},
		{"database error", errors.New("database down"), payPalOtherFailure, false},
	}
	for _, testCase := range testCases {
		kind := classifyPayPalError(testCase.err)
		if kind != testCase.wantKind {
			t.Errorf("%s: kind %d, want %d", testCase.description, kind, testCase.wantKind)
		}
		if got := kind.isRecordedAsLastError(); got != testCase.wantLastError {
			t.Errorf("%s: last error %v, want %v", testCase.description, got, testCase.wantLastError)
		}
	}
}

// TestDecideOpenPaymentStep checks what the ticker does with an open payment before asking
// PayPal – above all that nothing is given up here that may stand for real money: neither a pending
// payment nor a live one with an order, however old or whatever the mode now.
func TestDecideOpenPaymentStep(t *testing.T) {
	now := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	ancient, old, fresh, young := now.Add(-40*24*time.Hour), now.Add(-73*time.Hour), now.Add(-time.Hour), now.Add(-5*time.Minute)
	const sandbox, live = true, false
	testCases := []struct {
		description string
		payment     Payment
		mode        bool // the mode of PayPal now, true = sandbox
		want        openPaymentStep
	}{
		{"created with order", Payment{Status: StatusCreated, OrderID: "ORD-1", IsSandbox: true, CreatedAt: fresh}, sandbox, stepCheckAtPayPal},
		{"created older than 72 hours", Payment{Status: StatusCreated, OrderID: "ORD-1", IsSandbox: true, CreatedAt: old}, sandbox, stepCheckAtPayPal},
		{"created 40 days ago", Payment{Status: StatusCreated, OrderID: "ORD-1", CreatedAt: ancient}, live, stepCheckAtPayPal},
		{"live payment in the sandbox", Payment{Status: StatusCreated, OrderID: "ORD-1", CreatedAt: fresh}, sandbox, stepWait},
		{"old live payment in the sandbox", Payment{Status: StatusCreated, OrderID: "ORD-1", CreatedAt: ancient}, sandbox, stepWait},
		{"sandbox payment in live mode", Payment{Status: StatusCreated, OrderID: "ORD-1", IsSandbox: true, CreatedAt: fresh}, live, stepExpire},
		{"created without order, young", Payment{Status: StatusCreated, IsSandbox: true, CreatedAt: young}, sandbox, stepWait},
		{"created without order, too old", Payment{Status: StatusCreated, IsSandbox: true, CreatedAt: fresh}, sandbox, stepExpire},
		{"live without order in the sandbox, young", Payment{Status: StatusCreated, CreatedAt: young}, sandbox, stepWait},
		{"live without order in the sandbox, too old", Payment{Status: StatusCreated, CreatedAt: fresh}, sandbox, stepExpire},
		{"pending", Payment{Status: StatusPending, OrderID: "ORD-1", IsSandbox: true, CreatedAt: fresh}, sandbox, stepCheckAtPayPal},
		{"pending older than 72 hours", Payment{Status: StatusPending, OrderID: "ORD-1", IsSandbox: true, CreatedAt: old}, sandbox, stepCheckAtPayPal},
		{"live pending in the sandbox", Payment{Status: StatusPending, OrderID: "ORD-1", CreatedAt: old}, sandbox, stepWait},
		{"sandbox pending in live mode", Payment{Status: StatusPending, OrderID: "ORD-1", IsSandbox: true, CreatedAt: old}, live, stepWait},
	}
	for _, testCase := range testCases {
		if got := decideOpenPaymentStep(testCase.payment, now, testCase.mode); got != testCase.want {
			t.Errorf("%s: step %d, want %d", testCase.description, got, testCase.want)
		}
	}
}

// TestCheckFindings checks what a round of the ticker records as the last error under Admin → PayPal: a
// refusal of PayPal stays, also when another payment fails at the database afterwards, and only an
// answer of PayPal in a round without failures clears it.
func TestCheckFindings(t *testing.T) {
	refusal, databaseError := fmt.Errorf("checking payment 1: %w", paypal.ErrRejected), errors.New("checking payment 2: database down")
	testCases := []struct {
		description     string
		failures        []error
		hasPayPalAnswer bool
		wantCallError   error
		wantIsKnown     bool
	}{
		{"nothing asked", nil, false, nil, false},
		{"answered", nil, true, nil, true},
		{"refused, others answered", []error{refusal}, true, refusal, true},
		{"database failed, others answered", []error{databaseError}, true, nil, false},
		{"database failed, then refused", []error{databaseError, refusal}, false, refusal, true},
		{"refused, then the database failed", []error{refusal, databaseError}, true, refusal, true},
	}
	for _, testCase := range testCases {
		findings := checkFindings{hasPayPalAnswer: testCase.hasPayPalAnswer}
		var lastFailure error
		for _, failure := range testCase.failures {
			findings.noteFailure(failure)
			lastFailure = failure
		}
		callError, isKnown := findings.connectionOutcome()
		if callError != testCase.wantCallError || isKnown != testCase.wantIsKnown {
			t.Errorf("%s: outcome %v, known %v, want %v, %v", testCase.description, callError, isKnown, testCase.wantCallError, testCase.wantIsKnown)
		}
		if findings.lastFailure != lastFailure {
			t.Errorf("%s: last failure %v, want %v", testCase.description, findings.lastFailure, lastFailure)
		}
	}
}

// TestCheckFindingsOutages checks what a round counts as an outage and when PayPal seems to be down as a whole: only
// while nothing in the round shows that it still answers. A refusal and an unknown order are answers, a database
// error says nothing.
func TestCheckFindingsOutages(t *testing.T) {
	outage := fmt.Errorf("checking payment 1: %w: %w", ErrPayPalFailed, paypal.ErrUnavailable)
	credentials := fmt.Errorf("checking payment 2: %w", paypal.ErrAuthentication)
	refusal, databaseError := fmt.Errorf("checking payment 3: %w", paypal.ErrRejected), errors.New("checking payment 4: database down")
	unknownOrder := fmt.Errorf("checking payment 5: %w: %w", ErrPayPalFailed, paypal.ErrNotFound)
	testCases := []struct {
		description     string
		failures        []error
		hasPayPalAnswer bool
		wantOutageCount int
		wantIsDown      bool
	}{
		{"nothing asked", nil, false, 0, false},
		{"answered", nil, true, 0, false},
		{"one outage", []error{outage}, false, 1, true},
		{"two outages", []error{outage, credentials}, false, 2, true},
		{"one outage, others answered", []error{outage}, true, 1, false},
		{"two outages, others answered", []error{outage, outage}, true, 2, false},
		{"outage, then refused", []error{outage, refusal}, false, 1, false},
		{"refused, then outage", []error{refusal, outage}, false, 1, false},
		{"outage, then an unknown order", []error{outage, unknownOrder}, false, 1, false},
		{"outages around a database error", []error{outage, databaseError, outage}, false, 2, true},
		{"only the database failed", []error{databaseError}, false, 0, false},
	}
	for _, testCase := range testCases {
		findings := checkFindings{hasPayPalAnswer: testCase.hasPayPalAnswer}
		for _, failure := range testCase.failures {
			findings.noteFailure(failure)
		}
		if findings.outageCount != testCase.wantOutageCount || findings.isPayPalDown() != testCase.wantIsDown {
			t.Errorf("%s: %d outages, down %v, want %d, %v", testCase.description, findings.outageCount, findings.isPayPalDown(),
				testCase.wantOutageCount, testCase.wantIsDown)
		}
	}
}

// TestTransactionSlots checks the limit of concurrent completions and refunds: no more than
// the slots at once, a freed slot is free again, waiting ends with the context, and nil slots
// do not limit anything.
func TestTransactionSlots(t *testing.T) {
	slots := newTransactionSlots(2)
	releaseFirst, err := slots.acquire(context.Background(), time.Second)
	if err != nil {
		t.Fatalf("first slot: %v", err)
	}
	releaseSecond, err := slots.acquire(context.Background(), time.Second)
	if err != nil {
		t.Fatalf("second slot: %v", err)
	}
	if _, err := slots.acquire(context.Background(), 10*time.Millisecond); !errors.Is(err, errTooManyTransactions) {
		t.Errorf("third slot: error %v, want errTooManyTransactions", err)
	}
	cancelledContext, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := slots.acquire(cancelledContext, time.Second); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled wait: error %v, want context.Canceled", err)
	}

	// A slot freed while someone waits goes to the waiting one
	acquired := make(chan error, 1)
	go func() {
		release, err := slots.acquire(context.Background(), time.Second)
		if err == nil {
			release()
		}
		acquired <- err
	}()
	releaseFirst()
	if err := <-acquired; err != nil {
		t.Errorf("slot after release: %v", err)
	}
	releaseSecond()
	if len(slots) != 0 {
		t.Errorf("%d slots still taken, want 0", len(slots))
	}

	var noSlots transactionSlots
	release, err := noSlots.acquire(context.Background(), 0)
	if err != nil {
		t.Errorf("nil slots: %v", err)
	}
	release()
}

// TestMissingRecords checks that every error for something that does not exist is recognised by
// web.TranslateStoreError and stays distinguishable, and that an answer of PayPal ("unknown capture")
// never turns into a missing page.
func TestMissingRecords(t *testing.T) {
	missingErrors := []error{ErrNotFound, ErrEventNotFound, ErrPayerNotFound}
	for i, missing := range missingErrors {
		if got := web.TranslateStoreError(fmt.Errorf("reading: %w", missing), web.ErrEventNotFound); got != web.ErrEventNotFound {
			t.Errorf("%v: translated to %v, want the message of the page", missing, got)
		}
		for j, other := range missingErrors {
			if i != j && errors.Is(missing, other) {
				t.Errorf("%v counts as %v", missing, other)
			}
		}
	}
	refused := fmt.Errorf("%w: %w", ErrRefundRefused, paypal.ErrNotFound)
	if got := web.TranslateStoreError(refused, web.ErrEventNotFound); got != refused {
		t.Errorf("unknown capture: translated to %v, want it unchanged", got)
	}
}

// TestRefundErrorMessage checks the status per error of Refund, also for wrapped errors, and
// that every case has its own message.
func TestRefundErrorMessage(t *testing.T) {
	testCases := map[error]int{
		ErrNothingToRefund: http.StatusConflict, ErrUnavailable: http.StatusConflict,
		ErrRefundOtherMode: http.StatusConflict,
		fmt.Errorf("%w: %w", ErrRefundRefused, paypal.ErrDeclined):   http.StatusConflict,
		fmt.Errorf("%w: %w", ErrPayPalFailed, paypal.ErrUnavailable): http.StatusServiceUnavailable,
	}
	seenMessages := map[string]bool{}
	for err, wantStatus := range testCases {
		userError := RefundErrorMessage(err)
		if userError == nil || userError.Status != wantStatus || userError.Message == "" {
			t.Errorf("%v: %+v, want status %d", err, userError, wantStatus)
			continue
		}
		if seenMessages[userError.Message] {
			t.Errorf("%v: message %q used twice", err, userError.Message)
		}
		seenMessages[userError.Message] = true
	}
	if RefundErrorMessage(errors.New("database down")) != nil {
		t.Error("unknown error: want no message (500)")
	}
}

// TestPaymentStatusQuestions checks IsCompleted, IsPending and HasStrandedCapture: a capture
// counts as stranded only on a payment that Respawn gave up (expired).
func TestPaymentStatusQuestions(t *testing.T) {
	for _, status := range Statuses {
		payment := Payment{Status: status}
		if payment.IsCompleted() != (status == StatusCompleted) || payment.IsPending() != (status == StatusPending) {
			t.Errorf("status %q: IsCompleted %v, IsPending %v", status, payment.IsCompleted(), payment.IsPending())
		}
		payment.CaptureID = "CAPTURE-1"
		if payment.HasStrandedCapture() != (status == StatusExpired) {
			t.Errorf("status %q with a capture: HasStrandedCapture %v", status, payment.HasStrandedCapture())
		}
	}
	if (Payment{Status: StatusExpired}).HasStrandedCapture() {
		t.Error("expired without a capture: want not stranded")
	}
	for _, status := range Statuses {
		marked := Payment{Status: status, HasUnexpectedAmount: true}
		if marked.IsAmountToCheck() != (status == StatusCompleted) {
			t.Errorf("%s with another amount: IsAmountToCheck %v", status, marked.IsAmountToCheck())
		}
	}
	if (Payment{Status: StatusCompleted}).IsAmountToCheck() {
		t.Error("completed with the right amount: nothing to check")
	}
}

// TestIsKnownStatus checks the filter of the admin list: every status, nothing else.
func TestIsKnownStatus(t *testing.T) {
	for _, status := range Statuses {
		if !IsKnownStatus(status) {
			t.Errorf("%q: want known", status)
		}
	}
	for _, status := range []string{"", "paid", "COMPLETED"} {
		if IsKnownStatus(status) {
			t.Errorf("%q: want unknown", status)
		}
	}
}

// TestCheckReportHasActivity checks that only completed or expired payments are worth a log line.
func TestCheckReportHasActivity(t *testing.T) {
	if (CheckReport{Checked: 5}).HasActivity() || !(CheckReport{Completed: 1}).HasActivity() ||
		!(CheckReport{Expired: 1}).HasActivity() {
		t.Error("HasActivity: want true only with completed or expired payments")
	}
}

// TestStartErrorMessageForPeople checks the texts that depend on the people: the nicknames in the
// message about people who cannot be paid for (text only, as typed) and the seats for several.
func TestStartErrorMessageForPeople(t *testing.T) {
	unavailable := startErrorMessage(&RecipientsUnavailableError{Nicknames: []string{"Anna", "<script>x</script>"}})
	if unavailable == nil || !strings.Contains(unavailable.Message, "Anna, <script>x</script>") ||
		!strings.Contains(unavailable.Message, "nichts abgebucht") {
		t.Errorf("unavailable message: %+v", unavailable)
	}
	single := startErrorMessage(&NotEnoughSeatsError{PeopleCount: 1})
	several := startErrorMessage(&NotEnoughSeatsError{PeopleCount: 3})
	if single == nil || several == nil || single.Message == several.Message || !strings.Contains(several.Message, "3") {
		t.Errorf("seat messages: %+v / %+v", single, several)
	}
}

// TestNormalizeNicknames checks trimming, dropping empty entries and repeats (ignoring case).
func TestNormalizeNicknames(t *testing.T) {
	got := normalizeNicknames([]string{" Anna ", "", "   ", "anna", "BO", "Bo ", "Cy"})
	want := []string{"Anna", "BO", "Cy"}
	if !slices.Equal(got, want) {
		t.Errorf("normalizeNicknames = %q, want %q", got, want)
	}
}

// TestResolvePeopleCounts checks the checks that need no database: nobody, more than the maximum
// (repeats and the empty entries do not count), and the payer alone.
func TestResolvePeopleCounts(t *testing.T) {
	service := &Service{}
	manyNicknames := func(count int) []string {
		nicknames := make([]string, count)
		for i := range nicknames {
			nicknames[i] = fmt.Sprintf("player%d", i)
		}
		return nicknames
	}
	if _, err := service.resolvePeople(context.Background(), StartInput{PayerUserID: 1, Nicknames: []string{" ", ""}}); !errors.Is(err, ErrNoPeople) {
		t.Errorf("nobody: %v, want ErrNoPeople", err)
	}
	if _, err := service.resolvePeople(context.Background(), StartInput{PayerUserID: 1, IsSelfIncluded: true,
		Nicknames: manyNicknames(maxSharesPerPayment)}); !errors.Is(err, ErrTooManyPeople) {
		t.Errorf("11 people: %v, want ErrTooManyPeople", err)
	}
	people, err := service.resolvePeople(context.Background(), StartInput{PayerUserID: 1, IsSelfIncluded: true})
	if err != nil || !people.isOnlyPayer(1) || !people.IsSelfIncluded {
		t.Errorf("payer alone: %+v, %v", people, err)
	}
}

// TestLookupLimiter checks that the lookups of one payer are limited per hour and per account.
func TestLookupLimiter(t *testing.T) {
	service := NewService(nil, nil, nil, nil, nil, nil)
	for i := 0; i < maxLookupsPerHour; i++ {
		if !service.lookupLimiter.Allow(ratelimit.UserKey(1)) {
			t.Fatalf("lookup %d refused, want allowed", i+1)
		}
	}
	if service.lookupLimiter.Allow(ratelimit.UserKey(1)) {
		t.Error("lookup beyond the limit allowed")
	}
	if !service.lookupLimiter.Allow(ratelimit.UserKey(2)) {
		t.Error("another account is limited by the first one")
	}

	// Admin → Sicherheit sees the account behind the key
	blockedKeys := service.Limiters()[0].Window.Blocked()
	if len(blockedKeys) != 1 {
		t.Fatalf("%d blocked keys, want 1", len(blockedKeys))
	}
	if subject := service.Limiters()[0].Describe(blockedKeys[0].Key); subject.UserID != 1 || subject.Email != "" || subject.ClientNetwork != "" {
		t.Errorf("blocked key describes %+v, want account 1", subject)
	}
}

// TestHasRoomFor checks the seats for several people at once.
func TestHasRoomFor(t *testing.T) {
	facts := eventFacts{MaxParticipants: 5, PaidCount: 3}
	for peopleCount, want := range map[int]bool{1: true, 2: true, 3: false} {
		if got := facts.hasRoomFor(peopleCount); got != want {
			t.Errorf("hasRoomFor(%d) = %v, want %v", peopleCount, got, want)
		}
	}
}

// TestOrderDescription checks the text PayPal shows: the event name for one person, a text with
// the number of people for several, and that a long event name never pushes the number out.
func TestOrderDescription(t *testing.T) {
	if got := orderDescription("Lan 2026", 1); got != "Lan 2026" {
		t.Errorf("one person: %q", got)
	}
	if got := orderDescription("Lan 2026", 3); got != "Lan 2026 – Eintritt für 3 Personen" {
		t.Errorf("three people: %q", got)
	}
	longName := strings.Repeat("ä", 200)
	if got := orderDescription(longName, 3); len([]rune(got)) > 127 || !strings.HasSuffix(got, "für 3 Personen") {
		t.Errorf("long name: %q", got)
	}
}

// TestPersonalStartError checks the exact reasons a person cannot be paid for at the start.
func TestPersonalStartError(t *testing.T) {
	testCases := []struct {
		attendeeStatus, heldShareStatus string
		want                            error
	}{
		{"", "", ErrNotRegistered},
		{attendance.StatusPaid, "", ErrAlreadyPaid},
		{attendance.StatusOrga, "", ErrOrgaPaysNothing},
		{attendance.StatusRegistered, StatusCompleted, ErrAlreadyPaid},
		{attendance.StatusRegistered, StatusPending, ErrPaymentPending},
		{attendance.StatusRegistered, "", nil},
	}
	for _, testCase := range testCases {
		if got := personalStartError(testCase.attendeeStatus, testCase.heldShareStatus); got != testCase.want {
			t.Errorf("%q/%q: %v, want %v", testCase.attendeeStatus, testCase.heldShareStatus, got, testCase.want)
		}
	}
}
