// Recording a refund that the orga made directly at PayPal (page "In PayPal erstattet", permissions events.manage and
// payments.refund). Respawn asks PayPal what went back, shows it (PreviewPayPalRefund) and records exactly that after a
// confirmation (RecordPayPalRefund). It never sends money itself here; refunding through Respawn is in service_refund.go,
// which asks the same question first (lookUpRefundsToChange).

package payments

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"respawn/internal/attendance"
	"respawn/internal/auth"
	"respawn/internal/paypal"
	"respawn/internal/seats"
)

// ---------- Asking PayPal ----------

// lookUpRefunds asks PayPal for the refunds of a payment, with a client the caller got before it waited for anything.
// Nothing is recorded as the last error under Admin → PayPal: a page that only reads must not change it.
//
// Errors: ErrRefundOtherMode without asking when the payment was made in the other PayPal mode; ErrPayPalFailed when
// PayPal cannot be reached; ErrCaptureNotShown when PayPal answers, but not about this payment (e.g. because the
// PayPal account was changed since).
func (s *Service) lookUpRefunds(ctx context.Context, client *paypal.Client, payment Payment) (paypal.CaptureRefunds, error) {
	if payment.IsSandbox != client.IsSandbox() {
		return paypal.CaptureRefunds{}, ErrRefundOtherMode
	}
	callContext, cancel := context.WithTimeout(ctx, paypalCallTimeout)
	defer cancel()
	refunds, err := client.LookUpRefunds(callContext, payment.OrderID, payment.CaptureID)
	if err == nil {
		return refunds, nil
	}
	s.log.Warn("asking paypal for the refunds of a payment failed", "payment", payment.ID, "event", payment.EventID, "error", err)
	if classifyPayPalError(err) == payPalOutage {
		return paypal.CaptureRefunds{}, fmt.Errorf("%w: %w", ErrPayPalFailed, err)
	}
	return paypal.CaptureRefunds{}, fmt.Errorf("%w: %w", ErrCaptureNotShown, err)
}

// lookUpRefundsToChange is lookUpRefunds for a caller that is about to change something: The outcome also becomes the
// last error under Admin → PayPal, or clears it. Whoever only gave up waiting says nothing about PayPal.
func (s *Service) lookUpRefundsToChange(ctx context.Context, client *paypal.Client, payment Payment) (paypal.CaptureRefunds, error) {
	refunds, err := s.lookUpRefunds(ctx, client, payment)
	if (err == nil || errors.Is(err, ErrPayPalFailed)) && ctx.Err() == nil {
		s.recordPayPalOutcome(ctx, err)
	}
	return refunds, err
}

// ---------- Looking ----------

// PayPalRefundPreview is what the page "In PayPal erstattet" shows before anything is recorded.
type PayPalRefundPreview struct {
	Payment Payment
	Outcome string // RefundOutcome…; "" if PayPal could not be asked (Problem)
	// People: everybody the refund is recorded for if all the money went back, with what each of them got back
	// (RefundedCents). For a part it is the one person whose button was clicked.
	People          []ShareRow
	UnassignedCents int // went back, and nobody accounts for it yet
	PendingCents    int // the same for refunds PayPal is still carrying out
	RemainingCents  int // what PayPal still has of the payment
	// RecordedCents is what the orga recorded for this payment before. If that was for the wrong person, a refund through
	// Respawn would pay the right one twice.
	RecordedCents int
	// Problem is why PayPal could not be asked: ErrUnavailable, ErrRefundOtherMode, ErrPayPalFailed or ErrCaptureNotShown.
	Problem error
}

// Person is the one person of a partial refund; empty without one.
func (preview PayPalRefundPreview) Person() ShareRow {
	if len(preview.People) != 1 {
		return ShareRow{}
	}
	return preview.People[0]
}

// PreviewPayPalRefund asks PayPal what went back of a payment and tells what can be recorded for it. It changes nothing
// and waits for nobody. If PayPal cannot be asked, the preview says why (Problem).
//
// Errors: ErrNotFound for an unknown payment, one of another event or a person (shareID) who does not belong to it;
// ErrNothingToRecord if it holds no money in Respawn, or this person is not paid any more.
func (s *Service) PreviewPayPalRefund(ctx context.Context, eventID, paymentID, shareID int64) (PayPalRefundPreview, error) {
	// 1. The payment and its people
	payment, err := s.store.LoadByEventAndID(ctx, eventID, paymentID)
	if err != nil {
		return PayPalRefundPreview{}, err
	}
	shareRows, err := listShareRows(ctx, s.store.db, []int64{payment.ID})
	if err != nil {
		return PayPalRefundPreview{}, err
	}
	shares := sharesOf(shareRows)
	if _, err := findRecordableShare(payment, shares, shareID, true); err != nil {
		return PayPalRefundPreview{}, err
	}

	// 2. What PayPal says
	preview := PayPalRefundPreview{Payment: payment}
	client, err := s.paypal.Client()
	if err != nil {
		preview.Problem = fmt.Errorf("%w: %w", ErrUnavailable, err)
		return preview, nil
	}
	refunds, err := s.lookUpRefunds(ctx, client, payment)
	if err != nil {
		preview.Problem = err
		return preview, nil
	}

	// 3. What can be recorded
	picture := newRefundPicture(refunds, shares)
	preview.Outcome = picture.outcomeFor(payment)
	preview.UnassignedCents, preview.PendingCents = picture.unassignedCents, picture.pendingCents
	preview.RemainingCents, preview.RecordedCents = picture.remainingCents, picture.recordedCents
	switch preview.Outcome {
	case RefundOutcomeEverything:
		preview.People = withNicknames(recordEverybody(payment, shares, picture).shares, shareRows)
	case RefundOutcomePart:
		person, err := findRecordableShare(payment, shares, shareID, false)
		if err != nil {
			return PayPalRefundPreview{}, err
		}
		preview.People = withNicknames([]Share{person}, shareRows)
	}
	return preview, nil
}

// sharesOf returns the shares of the rows, in the same order.
func sharesOf(shareRows []ShareRow) []Share {
	shares := make([]Share, len(shareRows))
	for i, shareRow := range shareRows {
		shares[i] = shareRow.Share
	}
	return shares
}

// withNicknames puts the nicknames of shareRows to some of their shares.
func withNicknames(shares []Share, shareRows []ShareRow) []ShareRow {
	nicknamesByShareID := make(map[int64]string, len(shareRows))
	for _, shareRow := range shareRows {
		nicknamesByShareID[shareRow.ID] = shareRow.Nickname
	}
	people := make([]ShareRow, len(shares))
	for i, share := range shares {
		people[i] = ShareRow{Share: share, Nickname: nicknamesByShareID[share.ID]}
	}
	return people
}

// ---------- Recording ----------

// RecordedPayPalRefund is what RecordPayPalRefund changed.
type RecordedPayPalRefund struct {
	Payment Payment // with its new status
	People  []RecordedPerson
	// SurplusCents went back as well, but nobody can take it: those who are left get their full amount, and what somebody
	// got before (e.g. less, with a deduction) does not change.
	SurplusCents int
}

// RecordedPerson is one person who is "refunded" now.
type RecordedPerson struct {
	ShareRow
	RegistrationReset
}

// RecordPayPalRefund asks PayPal once more what went back and records it: for one person (a part of the money), or for
// the whole payment if all of it went back. The shares become "refunded" with the amount, the time and actor, the
// payment too once nobody of it holds money any more; registrations with status "paid" go back to "registered" and lose
// their seat. After the commit PaymentChanged fires with ChangeRefunded for each person. A payment with stranded money
// (Payment.HasStrandedCapture) becomes "refunded", or "declined" if PayPal never had the money; the registrations stay as
// they are, and nobody is told: for them this payment never counted.
//
// PayPal is asked behind the gate of the payment, but before the transaction slot, so that a slow answer keeps no payer
// waiting.
//
// Errors, always without a change: those of PreviewPayPalRefund; web.FieldErrors for the amount; ErrRefundsChanged if
// PayPal does not say any more what the page announced; ErrUnavailable, ErrRefundOtherMode, ErrPayPalFailed and
// ErrCaptureNotShown if PayPal could not be asked.
func (s *Service) RecordPayPalRefund(ctx context.Context, actor *auth.CurrentUser, input PayPalRefundInput) (RecordedPayPalRefund, error) {
	// 1. What can be refused without PayPal
	payment, err := s.store.LoadByEventAndID(ctx, input.EventID, input.PaymentID)
	if err != nil {
		return RecordedPayPalRefund{}, err
	}
	shares, err := loadSharesOfPayment(ctx, s.store.db, payment.ID)
	if err != nil {
		return RecordedPayPalRefund{}, err
	}
	person, err := findRecordableShare(payment, shares, input.ShareID, input.IsWholePayment)
	if err != nil {
		return RecordedPayPalRefund{}, err
	}
	if !input.IsWholePayment && !payment.HasStrandedCapture() {
		if err := checkRefundAmount(input.AmountCents, person); err != nil {
			return RecordedPayPalRefund{}, err
		}
	}
	client, err := s.paypal.Client()
	if err != nil {
		return RecordedPayPalRefund{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}

	// 2. Ask PayPal and record it
	recorded, err := s.recordBehindGate(ctx, client, actor, payment, input)
	if err != nil {
		return RecordedPayPalRefund{}, err
	}

	// 3. After the commit: log and tell the others
	s.logRecordedRefund(actor, recorded)
	if !payment.HasStrandedCapture() {
		s.reportRecordedPeople(ctx, recorded)
	}
	return recorded, nil
}

// recordBehindGate is the part of RecordPayPalRefund that goes one at a time per payment: PayPal's answer, then the
// transaction. Gate and slot are free again when it returns, so telling the others afterwards keeps nobody waiting.
func (s *Service) recordBehindGate(ctx context.Context, client *paypal.Client, actor *auth.CurrentUser, payment Payment, input PayPalRefundInput) (RecordedPayPalRefund, error) {
	pass, err := s.enterGate(ctx, payment.ID)
	if err != nil {
		return RecordedPayPalRefund{}, err
	}
	defer pass.leave()
	refunds, err := s.lookUpRefundsToChange(ctx, client, payment)
	if err != nil {
		return RecordedPayPalRefund{}, err
	}
	releaseSlot, err := s.takeTransactionSlot(ctx)
	if err != nil {
		return RecordedPayPalRefund{}, err
	}
	defer releaseSlot()
	var recorded RecordedPayPalRefund
	err = pgx.BeginFunc(ctx, s.store.db, func(tx pgx.Tx) (err error) {
		recorded, err = s.recordPayPalRefundInTx(ctx, tx, actor, input, refunds)
		return err
	})
	return recorded, err
}

// recordPayPalRefundInTx decides and writes what RecordPayPalRefund records. The locks have the order payment → event →
// registrations → account of actor → seats. The event is locked because several people may lose their seats, and "Alle
// Plätze freigeben" holds it while it takes them away; and because its entry fee decides whether they do (see refundInTx).
func (s *Service) recordPayPalRefundInTx(ctx context.Context, tx pgx.Tx, actor *auth.CurrentUser, input PayPalRefundInput, refunds paypal.CaptureRefunds) (RecordedPayPalRefund, error) {
	// 1. Lock, then read: whoever waited sees what somebody else recorded meanwhile
	payment, err := lockPayment(ctx, tx, input.PaymentID)
	if err != nil {
		return RecordedPayPalRefund{}, err
	}
	if err := lockEventForPayment(ctx, tx, payment.EventID); err != nil {
		return RecordedPayPalRefund{}, err
	}
	shareRows, err := listShareRows(ctx, tx, []int64{payment.ID})
	if err != nil {
		return RecordedPayPalRefund{}, err
	}
	shares := sharesOf(shareRows)
	isStranded := payment.HasStrandedCapture()
	attendeeStatuses := map[int64]string{}
	if !isStranded {
		if attendeeStatuses, err = lockAttendeeStatuses(ctx, tx, payment.EventID, attendeeUserIDsOf(shares)); err != nil {
			return RecordedPayPalRefund{}, err
		}
	}

	// 2. Decide
	picture := newRefundPicture(refunds, shares)
	record, err := decideRefundRecord(payment, shares, picture, input)
	if err != nil {
		return RecordedPayPalRefund{}, err
	}
	if record.isDeclined {
		payment.Status = StatusDeclined
		return RecordedPayPalRefund{Payment: payment}, setCaptureOutcome(ctx, tx, payment.ID, StatusDeclined, payment.CaptureID, false)
	}

	// 3. Shares, then the payment
	if err := setRefundsRecorded(ctx, tx, payment.ID, record.shares, actor.ID); err != nil {
		return RecordedPayPalRefund{}, err
	}
	hasUnexpectedAmount := payment.HasUnexpectedAmount && !picture.isAmountSettled(payment, refunds.Capture, record)
	isPaymentRefunded, err := finishRefund(ctx, tx, payment.ID, hasUnexpectedAmount)
	if err != nil {
		return RecordedPayPalRefund{}, err
	}
	if isPaymentRefunded {
		payment.Status = StatusRefunded
	}

	// 4. Registrations and seats, ascending by user ID like every lock on them
	recorded := RecordedPayPalRefund{Payment: payment, SurplusCents: record.surplusCents}
	for _, person := range withNicknames(sortedByUserID(record.shares), shareRows) {
		person.Status = StatusRefunded
		reset := RegistrationReset{}
		if attendeeStatuses[person.UserID] == attendance.StatusPaid {
			if reset, err = resetRegistration(ctx, tx, payment.EventID, person.UserID); err != nil {
				return RecordedPayPalRefund{}, err
			}
		}
		recorded.People = append(recorded.People, RecordedPerson{ShareRow: person, RegistrationReset: reset})
	}
	return recorded, nil
}

// logRecordedRefund logs who recorded what: one line per person, or one for a payment that never cost anything.
func (s *Service) logRecordedRefund(actor *auth.CurrentUser, recorded RecordedPayPalRefund) {
	logAttributes := func(more ...any) []any {
		return append(append(actor.LogAttributes(), "payment", recorded.Payment.ID, "event", recorded.Payment.EventID), more...)
	}
	if recorded.Payment.Status == StatusDeclined {
		s.log.Info("payment recorded as declined at paypal", logAttributes()...)
		return
	}
	for _, person := range recorded.People {
		s.log.Info("refund at paypal recorded", logAttributes("share", person.ID, "user", person.UserID, "refunded_cents", person.RefundedCents)...)
	}
	if recorded.SurplusCents > 0 {
		s.log.Warn("money that went back at paypal belongs to nobody of the payment", logAttributes("unassigned_cents", recorded.SurplusCents)...)
	}
}

// reportRecordedPeople tells the others about each person of a paid payment who is refunded now.
func (s *Service) reportRecordedPeople(ctx context.Context, recorded RecordedPayPalRefund) {
	for _, person := range recorded.People {
		change := PaymentChange{Kind: ChangeRefunded, EventID: recorded.Payment.EventID, PaymentID: recorded.Payment.ID,
			PayerUserID: recorded.Payment.PayerUserID, ShareID: person.ID}
		if person.UserID != 0 {
			change.AttendeeUserIDs = []int64{person.UserID}
		}
		s.PaymentChanged.Fire(ctx, change)
	}
}

// ---------- Registration after a refund ----------

// RegistrationReset is what a refund took from the registration of a person.
type RegistrationReset struct {
	// IsRegistrationReset: the registration went from "paid" back to "registered". false when
	// it had another status (orga, already set back by hand) or is gone.
	IsRegistrationReset bool
	// ReleasedSeat is the seat the person lost with the status "paid" (internal/seats); nil = none.
	ReleasedSeat *seats.Seat
}

// resetRegistration sets a paid registration back to "registered" after its money went back. With an entry fee that
// status holds no seat – freed in the same transaction, so no reservation slips in. The caller holds the event.
func resetRegistration(ctx context.Context, tx pgx.Tx, eventID, userID int64) (RegistrationReset, error) {
	isReset, err := setAttendeeRegistered(ctx, tx, eventID, userID)
	if err != nil {
		return RegistrationReset{}, err
	}
	releasedSeat, err := seats.ReleaseIfIneligible(ctx, tx, eventID, userID)
	return RegistrationReset{IsRegistrationReset: isReset, ReleasedSeat: releasedSeat}, err
}
