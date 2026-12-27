// How much money went back at PayPal and for whom: pure arithmetic, without a database and without PayPal.
//
// PayPal lists the refunds of a payment, but not for which person each one was. Respawn knows the refunds it made itself
// by their ID. All others were made in the PayPal account; what of them no person accounts for yet is the unassigned
// amount.

package payments

import (
	"cmp"
	"slices"

	"respawn/internal/messages"
	"respawn/internal/paypal"
	"respawn/web"
)

// ---------- What PayPal says ----------

// refundPicture is what the refunds at PayPal mean for one payment and its shares.
type refundPicture struct {
	isEverythingBack bool // PayPal has nothing of the payment any more
	isDeclined       bool // PayPal never had the money: the capture was declined in the end
	isCapturePending bool // PayPal still checks the capture itself
	// isAmountUnknown: a part went back, but PayPal did not name the refunds. The amounts below are 0 then and mean nothing.
	isAmountUnknown bool
	unassignedCents int // went back, and no share accounts for it yet
	pendingCents    int // the same for refunds that PayPal is still carrying out
	remainingCents  int // what PayPal still has
	recordedCents   int // what the orga recorded already; Respawn's own refunds are not in it
}

// newRefundPicture compares the refunds at PayPal with what the shares of the payment account for: a refund whose ID a
// share has was made by Respawn, and what was recorded without an ID is taken off the others. A refund that failed or was
// cancelled moved no money; any other unknown status counts as pending, so nobody overlooks it.
func newRefundPicture(refunds paypal.CaptureRefunds, shares []Share) refundPicture {
	// 1. What Respawn knows
	ownRefundIDs := map[string]bool{}
	ownCents, recordedCents := 0, 0
	for _, share := range shares {
		switch {
		case share.Status != StatusRefunded:
		case share.RefundID != "":
			ownRefundIDs[share.RefundID] = true
			ownCents += share.RefundedCents
		default:
			recordedCents += share.RefundedCents
		}
	}

	// 2. What PayPal lists
	capture := refunds.Capture
	completedCents, foreignCents, foreignPendingCents := 0, 0, 0
	for _, refund := range refunds.Refunds {
		isForeign := !ownRefundIDs[refund.ID]
		switch refund.Status {
		case paypal.RefundStatusFailed, paypal.RefundStatusCancelled:
		case paypal.RefundStatusCompleted:
			completedCents += refund.AmountCents
			if isForeign {
				foreignCents += refund.AmountCents
			}
		default:
			if isForeign {
				foreignPendingCents += refund.AmountCents
			}
		}
	}

	// 3. The status of the capture has the last word
	picture := refundPicture{remainingCents: max(0, capture.AmountCents-completedCents), recordedCents: recordedCents}
	switch capture.Status {
	case paypal.CaptureStatusDeclined, paypal.CaptureStatusFailed:
		return refundPicture{isDeclined: true}
	case paypal.CaptureStatusPending:
		picture.isCapturePending = true
	case paypal.CaptureStatusPartiallyRefunded:
		if len(refunds.Refunds) == 0 {
			return refundPicture{isAmountUnknown: true}
		}
	case paypal.CaptureStatusRefunded:
		// Also without a list: whatever Respawn did not refund itself went back at PayPal
		picture.isEverythingBack, picture.remainingCents = true, 0
		foreignCents = max(foreignCents, capture.AmountCents-ownCents)
	}
	picture.unassignedCents = max(0, foreignCents-recordedCents)
	picture.pendingCents = max(0, foreignCents+foreignPendingCents-recordedCents) - picture.unassignedCents
	return picture
}

// Outcomes of asking PayPal about the refunds of a payment: what the page "In PayPal erstattet" shows and what can be recorded.
const (
	// RefundOutcomeEverything: all the money went back – recorded for everybody who still counts as paid.
	RefundOutcomeEverything = "everything"
	// RefundOutcomePart: some money went back that nobody accounts for – recorded for one person.
	RefundOutcomePart = "part"
	// RefundOutcomeDeclined: a payment that Respawn gave up never cost anything – recorded as declined.
	RefundOutcomeDeclined = "declined"
	// RefundOutcomeRest: of a payment that Respawn gave up PayPal still has a part, which has to go back first.
	RefundOutcomeRest = "rest"
	// RefundOutcomePending: PayPal has not finished the refund or the capture yet.
	RefundOutcomePending = "pending"
	// RefundOutcomeUnknown: a part went back, but PayPal does not say how much.
	RefundOutcomeUnknown = "unknown"
	// RefundOutcomeNothing: nothing went back, or somebody accounts for all of it already.
	RefundOutcomeNothing = "nothing"
)

// outcomeFor names what the picture means for a paid payment or one with stranded money (Payment.HasStrandedCapture).
func (picture refundPicture) outcomeFor(payment Payment) string {
	isStranded := payment.HasStrandedCapture()
	switch {
	case isStranded && picture.isDeclined:
		return RefundOutcomeDeclined
	case picture.isEverythingBack:
		return RefundOutcomeEverything
	case picture.isAmountUnknown:
		return RefundOutcomeUnknown
	case isStranded && picture.unassignedCents > 0:
		return RefundOutcomeRest
	case picture.unassignedCents > 0:
		return RefundOutcomePart
	case picture.pendingCents > 0 || picture.isCapturePending:
		return RefundOutcomePending
	}
	return RefundOutcomeNothing
}

// ---------- What to record ----------

// PayPalRefundInput is the form of the page "In PayPal erstattet".
type PayPalRefundInput struct {
	EventID   int64
	PaymentID int64
	// ShareID is the person whose button was clicked. For a part of the money it is the one to record it for; a payment
	// with stranded money has no such person, and the ID does not count.
	ShareID int64
	// AmountCents is how much of the unassigned money was for this person; 0 = missing or unreadable.
	AmountCents int
	// IsWholePayment: the page announced that all the money went back (or never came), so the whole payment is recorded.
	// Without it only this person is, even if the rest went back since.
	IsWholePayment bool
}

// findRecordableShare checks what PayPal does not have to be asked for: that the payment is paid or has stranded money
// (ErrNothingToRecord), that the person belongs to a paid payment (ErrNotFound) and still counts as paid if a part is recorded for them
// (ErrNothingToRecord). The share is empty for stranded money.
func findRecordableShare(payment Payment, shares []Share, shareID int64, isWholePayment bool) (Share, error) {
	if payment.HasStrandedCapture() {
		return Share{}, nil
	}
	if !payment.IsCompleted() {
		return Share{}, ErrNothingToRecord
	}
	index := slices.IndexFunc(shares, func(share Share) bool { return share.ID == shareID })
	if index < 0 {
		return Share{}, ErrNotFound
	}
	if !isWholePayment && !shares[index].IsCompleted() {
		return Share{}, ErrNothingToRecord
	}
	return shares[index], nil
}

// checkRefundAmount checks the amount for one person: at least a cent and at most what the person paid.
func checkRefundAmount(amountCents int, share Share) error {
	switch {
	case amountCents < 1:
		return web.FieldErrors{"amount": messages.Text("payments.recorded_amount_invalid")}
	case amountCents > share.AmountCents:
		return web.FieldErrors{"amount": messages.TextWith("payments.recorded_amount_above_share", web.FormatEuroCents(share.AmountCents))}
	}
	return nil
}

// refundRecord is what recording a refund changes.
type refundRecord struct {
	isDeclined   bool    // the payment becomes "declined" and not "refunded"; no shares then
	shares       []Share // who becomes "refunded", with RefundedCents set
	surplusCents int     // went back, but nobody can take it (RecordedPayPalRefund.SurplusCents)
}

// decideRefundRecord decides what to record, from the state behind the locks. It never records more than the page
// announced. Errors: those of findRecordableShare, web.FieldErrors for the amount, ErrRefundsChanged if the
// page announced the whole payment and that is no longer true, or if PayPal does not name the amount any more.
func decideRefundRecord(payment Payment, shares []Share, picture refundPicture, input PayPalRefundInput) (refundRecord, error) {
	person, err := findRecordableShare(payment, shares, input.ShareID, input.IsWholePayment)
	if err != nil {
		return refundRecord{}, err
	}
	outcome := picture.outcomeFor(payment)
	if input.IsWholePayment || payment.HasStrandedCapture() {
		switch {
		case !input.IsWholePayment:
			return refundRecord{}, ErrRefundsChanged
		case outcome == RefundOutcomeDeclined:
			return refundRecord{isDeclined: true}, nil
		case outcome == RefundOutcomeEverything:
			return recordEverybody(payment, shares, picture), nil
		}
		return refundRecord{}, ErrRefundsChanged
	}
	if err := checkRefundAmount(input.AmountCents, person); err != nil {
		return refundRecord{}, err
	}
	if picture.isAmountUnknown {
		return refundRecord{}, ErrRefundsChanged
	}
	if input.AmountCents > picture.unassignedCents {
		return refundRecord{}, web.FieldErrors{"amount": messages.TextWith("payments.recorded_amount_above_unassigned", web.FormatEuroCents(picture.unassignedCents))}
	}
	person.RefundedCents = input.AmountCents
	return refundRecord{shares: []Share{person}}, nil
}

// recordEverybody spreads the unassigned money over everybody who is not refunded yet: the paid shares, or all shares
// of a payment that Respawn gave up.
func recordEverybody(payment Payment, shares []Share, picture refundPicture) refundRecord {
	openStatus := StatusCompleted
	if payment.HasStrandedCapture() {
		openStatus = StatusExpired
	}
	record := refundRecord{}
	for _, share := range shares {
		if share.Status == openStatus {
			record.shares = append(record.shares, share)
		}
	}
	parts, surplusCents := splitRefund(picture.unassignedCents, record.shares)
	for i := range record.shares {
		record.shares[i].RefundedCents = parts[i]
	}
	record.surplusCents = surplusCents
	return record
}

// isAmountSettled reports whether nothing about the amount of a payment is left to check at PayPal once record is
// saved: PayPal captured what the payment asked for, and somebody accounts for everything that went back.
func (picture refundPicture) isAmountSettled(payment Payment, capture paypal.Capture, record refundRecord) bool {
	if capture.AmountCents != payment.AmountCents || capture.Currency != paypal.Currency || picture.pendingCents > 0 {
		return false
	}
	recordedCents := 0
	for _, share := range record.shares {
		recordedCents += share.RefundedCents
	}
	return recordedCents == picture.unassignedCents
}

// ---------- Splitting ----------

// splitRefund spreads refundedCents over shares as evenly as possible, but nobody gets more than they paid. The parts
// have the order of the shares. surplusCents is what is left over because everybody has their full amount.
func splitRefund(refundedCents int, shares []Share) (parts []int, surplusCents int) {
	// The smallest shares first: what they cannot take is spread over the others
	order := make([]int, len(shares))
	for i := range shares {
		order[i] = i
	}
	slices.SortStableFunc(order, func(first, second int) int {
		return cmp.Compare(shares[first].AmountCents, shares[second].AmountCents)
	})
	parts = make([]int, len(shares))
	for position, index := range order {
		peopleLeft := len(order) - position
		parts[index] = min(shares[index].AmountCents, (refundedCents+peopleLeft-1)/peopleLeft)
		refundedCents -= parts[index]
	}
	return parts, refundedCents
}
