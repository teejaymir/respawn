// Package payments lets registered participants pay the entry fee of an event with PayPal.
//
//   - store.go: the tables event_payments (the PayPal payment: one order, one capture, the payer)
//     and event_payment_shares (one share per paid participant: amount, status, refund) plus
//     its own SQL on events and event_attendees, so that the seat limit and the capture are
//     decided in one transaction; store_create.go: the new payment; store_changes.go: giving up,
//     capture and refund; store_lists.go: what the orga sees; store_locks.go: the row locks;
//     store_recipients.go: the accounts behind typed nicknames; store_mail.go: the notification mails
//   - service.go: starting a payment (order at PayPal), the hook PaymentChanged; recipients.go: the
//     people a payment is for; service_others.go: what the page "Clan-Anmeldung" asks; service_complete.go:
//     completing it after the payer's return or by the ticker (capture); service_checks.go: the ticker
//     for open payments; service_late_captures.go: captures that PayPal carries out after
//     Respawn has refused the payment; service_refund.go: refunding a completed share (permission payments.refund);
//     service_paypal_refund.go: recording a refund the orga made at PayPal itself, refund_amounts.go: what went back
//     there and for whom;
//     service_slots.go: how calls that need PayPal wait for each other, per payment and altogether;
//     service_reading.go: what the pages of the orga, the mails and the gate of the restricted events read
//   - handler.go: the routes "Mit PayPal bezahlen", the return from PayPal and the cancel page;
//     handler_others.go: the page "Clan-Anmeldung"; admin.go: the list of the payments of an event
//     (Verwaltung → Events → PayPal-Zahlungen) and the messages of a failed refund
//
// The flow: the card offers the button (internal/events, Card.CanPayOnline) → Start creates a
// row and an order at PayPal and sends the payer there → PayPal sends them back to the return
// route → CompleteReturn captures the money only if the seat is still free and the person is still
// registered, then sets the registration to "paid". Payers who never come back are completed
// by the ticker (RunOpenPaymentChecks) – Respawn has no webhooks, so it never has to be
// reachable from the internet.
//
// payments imports internal/paypal (the connection), attendance, auth, web and messages, but
// not internal/events: events imports payments (card, badge and refund in the participant
// list, deletion guard), like teamplan and tournaments. internal/notifications hears about
// completed and refunded payments through the hook Service.PaymentChanged (wired in internal/app) and
// reads the payment or share for the mail through Service.LoadMailPayment and LoadMailShare.
package payments

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"respawn/internal/auth"
	"respawn/internal/database"
	"respawn/internal/messages"
)

// PermRefund allows refunding PayPal payments in the participant list (together with
// events.manage). No role gets it by migration – only administrators have it, like
// paypal.manage, because a refund sends money back for good.
var PermRefund = auth.Define("payments.refund", messages.Text("payments.permission_group"),
	messages.Text("payments.permission_refund_label"), messages.Text("payments.permission_refund_description"))

// ---------- Status and reasons ----------

// Status of a payment (column event_payments.status) and of a share (event_payment_shares.status).
const (
	// StatusCreated: the order waits for the payer (or was never created at PayPal yet).
	StatusCreated = "created"
	// StatusPending: captured, but PayPal still holds the money (review, eCheck …).
	StatusPending = "pending"
	// StatusCompleted: paid; the registration has status "paid".
	StatusCompleted = "completed"
	// StatusRefunded: the orga refunded the money (Service.Refund); the registration went back
	// from "paid" to "registered". A share is refunded one by one; the payment is "refunded"
	// once none of its shares is pending or completed any more. Also a payment that was refunded in
	// full at PayPal before Respawn recorded its capture: all shares at once, without a refund ID.
	StatusRefunded = "refunded"
	// StatusDeclined: PayPal refused the payment.
	StatusDeclined = "declined"
	// StatusNotCaptured: Respawn did not capture (NotCapturedReason tells why); no money moved. If an earlier
	// capture that got no answer succeeds after all, the payment becomes StatusExpired with its capture ID.
	StatusNotCaptured = "not_captured"
	// StatusExpired: never approved, PayPal failed when creating the order, or given up. With a capture ID
	// PayPal has money that Respawn did not accept (Payment.HasStrandedCapture). Without one Respawn knows of no
	// capture, which does not mean that there was none: PayPal may not have shown the order (Service.handleMissingOrder).
	StatusExpired = "expired"
)

// Statuses lists every status in the order of the filter of the admin list.
var Statuses = []string{StatusCompleted, StatusPending, StatusCreated, StatusRefunded, StatusDeclined,
	StatusNotCaptured, StatusExpired}

// IsKnownStatus reports whether a value (e.g. the filter in the URL) is a status of a payment.
func IsKnownStatus(status string) bool {
	return slices.Contains(Statuses, status)
}

// Reasons why Respawn did not capture an approved order (column not_captured_reason).
const (
	ReasonEventFull     = "event_full"     // all seats were paid in the meantime
	ReasonEventEnded    = "event_ended"    // the event is over
	ReasonNotRegistered = "not_registered" // the registration is gone (withdrawn, removed by the orga)
	ReasonAlreadyPaid   = "already_paid"   // the orga set "paid" or "orga" in the meantime
)

// Payment is one row of event_payments: the PayPal payment (one order, one capture) and who pays.
// The people it pays for are its shares (Share). PayerUserID is 0 after the account was deleted.
type Payment struct {
	ID                int64      `db:"id"`
	EventID           int64      `db:"event_id"`
	PayerUserID       int64      `db:"payer_user_id"`
	AmountCents       int        `db:"amount_cents"` // sum of the shares; the entry fee at the start
	Currency          string     `db:"currency"`
	IsSandbox         bool       `db:"is_sandbox"`  // PayPal mode at the start
	RequestKey        string     `db:"request_key"` // UUID, base of the PayPal-Request-Id
	OrderID           string     `db:"paypal_order_id"`
	CaptureID         string     `db:"paypal_capture_id"`
	Status            string     `db:"status"`
	NotCapturedReason string     `db:"not_captured_reason"`
	CreatedAt         time.Time  `db:"created_at"`
	LastCheckedAt     *time.Time `db:"last_checked_at"`
	CompletedAt       *time.Time `db:"completed_at"`
	// IsCaptureUnknown: PayPal does not know the capture of this pending payment (the orga checks it
	// there). Only set while the payment is pending.
	IsCaptureUnknown bool `db:"is_capture_unknown"`
	// HasUnexpectedAmount: PayPal does not have AmountCents for this payment. It captured another amount
	// or currency, or a part was refunded there before Respawn recorded the capture.
	HasUnexpectedAmount bool `db:"has_unexpected_amount"`
}

// Share is one row of event_payment_shares: the part of a payment that pays the entry fee of one
// participant. Its status follows the payment (created, pending, completed, declined, not_captured,
// expired); "refunded" is set per share, because Respawn sends the money back person by person.
// UserID (the participant) and RefundedByUserID are 0 after the account was deleted.
type Share struct {
	ID                int64  `db:"id"`
	PaymentID         int64  `db:"payment_id"`
	EventID           int64  `db:"event_id"`
	UserID            int64  `db:"user_id"`
	AmountCents       int    `db:"amount_cents"`
	Status            string `db:"status"`
	NotCapturedReason string `db:"not_captured_reason"`
	RefundRequestKey  string `db:"refund_request_key"` // UUID, base of the PayPal-Request-Id of the refund
	// RefundID is PayPal's ID of the refund that Respawn made; "" if the money went back at PayPal itself.
	RefundID string `db:"paypal_refund_id"`
	// RefundedCents is what went back for this person: AmountCents, or less if the orga kept a part at PayPal.
	// 0 while the share is not refunded.
	RefundedCents    int        `db:"refunded_cents"`
	RefundedAt       *time.Time `db:"refunded_at"`
	RefundedByUserID int64      `db:"refunded_by_user_id"` // 0 = nobody or a deleted account
	CreatedAt        time.Time  `db:"created_at"`
}

// IsCompleted reports whether the share is paid (StatusCompleted).
func (share Share) IsCompleted() bool {
	return share.Status == StatusCompleted
}

// IsCompleted reports whether the payment is paid (StatusCompleted).
func (payment Payment) IsCompleted() bool {
	return payment.Status == StatusCompleted
}

// IsPending reports whether PayPal captured the payment but still holds the money (StatusPending).
func (payment Payment) IsPending() bool {
	return payment.Status == StatusPending
}

// HasStrandedCapture reports whether PayPal took the money of a payment that Respawn gave up:
// expired with a capture ID – a second charge of one registration that could not be recorded
// (see Service.adoptCapture), or a capture that arrived after the payment was refused (see
// Service.checkForLateCapture). The admin list marks it; the orga refunds it at PayPal.
func (payment Payment) HasStrandedCapture() bool {
	return payment.Status == StatusExpired && payment.CaptureID != ""
}

// IsAmountToCheck reports whether the orga has to look up a paid payment at PayPal, because the
// amount there differs (HasUnexpectedAmount). Once refunded, there is nothing left to check.
func (payment Payment) IsAmountToCheck() bool {
	return payment.HasUnexpectedAmount && payment.Status == StatusCompleted
}

// ---------- Errors ----------

// Errors of the service; the handlers turn them into messages for the user. What does not exist wraps
// database.ErrNotFound (web.TranslateStoreError); something PayPal does not know (paypal.ErrNotFound) does
// not, because that is an answer about money and never a missing page.
var (
	// ErrNotFound: the payment does not exist (unknown order ID, other event).
	ErrNotFound = fmt.Errorf("payment %w", database.ErrNotFound)
	// ErrUnavailable: online payment is switched off right now (PayPal not ready or no public
	// address of the site).
	ErrUnavailable = errors.New("online payment unavailable")
	// ErrEventNotFound: the event does not exist (anymore).
	ErrEventNotFound = fmt.Errorf("event %w", database.ErrNotFound)
	// ErrPayerNotFound: the account of the payer was deleted while the payment started.
	ErrPayerNotFound = fmt.Errorf("account of the payer %w", database.ErrNotFound)
	// ErrNoEntryFee: the event is free – nothing to pay.
	ErrNoEntryFee = errors.New("event has no entry fee")
	// ErrEventEnded: the event is over.
	ErrEventEnded = errors.New("event has ended")
	// ErrEventFull: all seats are paid; paying is possible again once a seat is free.
	ErrEventFull = errors.New("event is fully booked")
	// ErrNotRegistered: the user is not registered for the event.
	ErrNotRegistered = errors.New("not registered for the event")
	// ErrAlreadyPaid: the registration has status "paid" or a payment is already completed.
	ErrAlreadyPaid = errors.New("entry fee already paid")
	// ErrOrgaPaysNothing: members with status "orga" never pay.
	ErrOrgaPaysNothing = errors.New("orga does not pay the entry fee")
	// ErrPaymentPending: an earlier payment is captured and PayPal still checks it.
	ErrPaymentPending = errors.New("an earlier payment is still pending")
	// ErrRecipientsUnavailable: at least one of the people the payer wants to pay for cannot be
	// paid for – unknown, not active, not registered, already paid, orga or a payment still
	// pending. It deliberately does not say which of these (privacy): the payer only learns the
	// nicknames. The concrete error is a *RecipientsUnavailableError.
	ErrRecipientsUnavailable = errors.New("some people cannot be paid for")
	// ErrTooManyPeople: more than maxSharesPerPayment people in one payment.
	ErrTooManyPeople = errors.New("too many people in one payment")
	// ErrNoPeople: the payer chose nobody to pay for (not even themselves).
	ErrNoPeople = errors.New("no people to pay for")
	// ErrTooManyLookups: the payer typed too many nicknames that cannot be paid for within the
	// last hour – the entries are a way to find out who uses Respawn, so they are limited.
	ErrTooManyLookups = errors.New("too many lookups of nicknames")
	// ErrTooManyAttempts: too many payments were started for the registration in the last
	// hour – every start creates an order at PayPal, so this guards against a flood of calls.
	ErrTooManyAttempts = errors.New("too many payment attempts")
	// ErrPayPalFailed: PayPal could not be reached or refused the request, or it was not asked (busy, errOtherMode).
	// This call charged nothing that Respawn knows of; an open payment stays open, and the ticker looks again.
	ErrPayPalFailed = errors.New("paypal request failed")
	// ErrNothingToRefund: the registration has no completed share.
	ErrNothingToRefund = errors.New("no completed payment to refund")
	// ErrRefundRefused: PayPal refused the refund (declined, already refunded, unknown
	// capture); nothing changed.
	ErrRefundRefused = errors.New("paypal refused the refund")
	// ErrRefundOtherMode: the payment was made in the other PayPal mode (sandbox or live) than
	// the one set now – its capture only exists there, so it cannot be refunded from here.
	ErrRefundOtherMode = errors.New("payment belongs to the other paypal mode")
	// ErrUnassignedRefund: at PayPal money of the payment went back that Respawn did not refund and nobody recorded for
	// a person. Refunding now might send it twice. The concrete error is a *UnassignedRefundError with the amount.
	ErrUnassignedRefund = errors.New("money that went back at paypal is not recorded for anybody")
	// ErrRefundAmountUnknown: PayPal says that a part went back, but not how much, and Respawn did not refund anything of the payment.
	ErrRefundAmountUnknown = errors.New("paypal does not say how much was refunded")
	// ErrCaptureNotShown: PayPal answers, but does not show the payment (another PayPal account, or too old).
	ErrCaptureNotShown = errors.New("paypal does not show the payment")
	// ErrNothingToRecord: the payment or the person holds no money in Respawn any more, so there is no refund to record.
	ErrNothingToRecord = errors.New("no paid share to record a refund for")
	// ErrRefundsChanged: PayPal does not say any more what the page announced; nothing was recorded.
	ErrRefundsChanged = errors.New("the refunds at paypal changed")
	// errOtherMode: a live payment cannot be looked at while the sandbox is set; it stays open. Always wrapped in
	// ErrPayPalFailed.
	errOtherMode = errors.New("live payment while the sandbox mode is set")
)

// UnassignedRefundError is ErrUnassignedRefund with the amount for the message.
type UnassignedRefundError struct {
	AmountCents int // went back at PayPal or is on its way back, and nobody accounts for it
}

// Error names the amount in cents for the log.
func (unassigned *UnassignedRefundError) Error() string {
	return fmt.Sprintf("%s: %d cents", ErrUnassignedRefund, unassigned.AmountCents)
}

// Unwrap makes errors.Is find ErrUnassignedRefund.
func (unassigned *UnassignedRefundError) Unwrap() error { return ErrUnassignedRefund }

// ---------- Reported changes ----------

// Kinds of a PaymentChange.
const (
	// ChangeCompleted: the money arrived and the registrations are "paid" now.
	ChangeCompleted = "completed"
	// ChangeRefunded: the orga refunded one share; its registration is "registered" again.
	ChangeRefunded = "refunded"
)

// PaymentChange describes a change of a payment, reported after it was committed.
//
//   - ChangeCompleted: one report per payment; ShareID is 0 and AttendeeUserIDs lists every
//     participant who is paid for now (the payer may or may not be among them).
//   - ChangeRefunded: one report per refunded share; ShareID is that share and AttendeeUserIDs
//     holds its one participant.
//
// A user ID of 0 stands for a deleted account (PayerUserID as well as in AttendeeUserIDs).
type PaymentChange struct {
	Kind            string // Change…
	EventID         int64
	PaymentID       int64
	PayerUserID     int64
	ShareID         int64
	AttendeeUserIDs []int64
}
