package payments

import (
	"errors"
	"slices"
	"testing"

	"respawn/internal/paypal"
	"respawn/web"
)

// sharesOver returns paid shares with these amounts; their IDs count up from 1.
func sharesOver(amountsCents ...int) []Share {
	shares := make([]Share, len(amountsCents))
	for i, amountCents := range amountsCents {
		shares[i] = Share{ID: int64(i + 1), AmountCents: amountCents, Status: StatusCompleted}
	}
	return shares
}

// TestSplitRefund checks that a refund is spread evenly, that nobody gets more than they paid and that no cent is lost.
func TestSplitRefund(t *testing.T) {
	for _, testCase := range []struct {
		name          string
		refundedCents int
		shares        []Share
		wantParts     []int
		wantSurplus   int
	}{
		{"everything", 5000, sharesOver(2500, 2500), []int{2500, 2500}, 0},
		{"one person", 2000, sharesOver(2500), []int{2000}, 0},
		{"too little for all", 4000, sharesOver(2500, 2500), []int{2000, 2000}, 0},
		{"cents that do not divide", 1000, sharesOver(2500, 2500, 2500), []int{334, 333, 333}, 0},
		{"more than was paid", 6000, sharesOver(2500, 2500), []int{2500, 2500}, 1000},
		{"different amounts, small one capped", 4000, sharesOver(3000, 1000, 3000), []int{1500, 1000, 1500}, 0},
		{"nothing", 0, sharesOver(2500, 2500), []int{0, 0}, 0},
		{"nobody", 1000, nil, nil, 1000},
	} {
		parts, surplusCents := splitRefund(testCase.refundedCents, testCase.shares)
		if !slices.Equal(parts, testCase.wantParts) || surplusCents != testCase.wantSurplus {
			t.Errorf("%s: %v, surplus %d; want %v, surplus %d", testCase.name, parts, surplusCents, testCase.wantParts, testCase.wantSurplus)
		}
	}
}

// refundsAtPayPal builds PayPal's answer about a capture over capturedCents.
func refundsAtPayPal(status string, capturedCents int, listed ...paypal.ListedRefund) paypal.CaptureRefunds {
	return paypal.CaptureRefunds{Capture: paypal.Capture{ID: "CAP-1", Status: status, AmountCents: capturedCents, Currency: paypal.Currency},
		Refunds: listed}
}

// TestNewRefundPicture checks how much of the money that went back at PayPal nobody accounts for yet.
func TestNewRefundPicture(t *testing.T) {
	paid := Share{ID: 1, AmountCents: 2500, Status: StatusCompleted}
	byRespawn := Share{ID: 2, AmountCents: 2500, Status: StatusRefunded, RefundID: "OWN", RefundedCents: 2500}
	recorded := Share{ID: 3, AmountCents: 2500, Status: StatusRefunded, RefundedCents: 2000}
	own := paypal.ListedRefund{ID: "OWN", Status: paypal.RefundStatusCompleted, AmountCents: 2500}
	foreign := func(status string, amountCents int) paypal.ListedRefund {
		return paypal.ListedRefund{ID: "F-" + status, Status: status, AmountCents: amountCents}
	}
	part, all := paypal.CaptureStatusPartiallyRefunded, paypal.CaptureStatusRefunded
	for _, testCase := range []struct {
		name    string
		refunds paypal.CaptureRefunds
		shares  []Share
		want    refundPicture
	}{
		{"nothing went back", refundsAtPayPal(paypal.CaptureStatusCompleted, 5000), []Share{paid, paid}, refundPicture{remainingCents: 5000}},
		{"a part by hand", refundsAtPayPal(part, 5000, foreign("COMPLETED", 2000)), []Share{paid, paid},
			refundPicture{unassignedCents: 2000, remainingCents: 3000}},
		{"only Respawn refunded", refundsAtPayPal(part, 5000, own), []Share{byRespawn, paid}, refundPicture{remainingCents: 2500}},
		{"one by Respawn, one by hand", refundsAtPayPal(part, 7500, own, foreign("COMPLETED", 2500)), []Share{byRespawn, paid, paid},
			refundPicture{unassignedCents: 2500, remainingCents: 2500}},
		{"already recorded", refundsAtPayPal(part, 5000, foreign("COMPLETED", 2000)), []Share{recorded, paid}, refundPicture{remainingCents: 3000, recordedCents: 2000}},
		{"recorded in part", refundsAtPayPal(part, 5000, foreign("COMPLETED", 4000)), []Share{recorded, paid},
			refundPicture{unassignedCents: 2000, remainingCents: 1000, recordedCents: 2000}},
		{"still running", refundsAtPayPal(part, 5000, foreign("PENDING", 2000)), []Share{paid, paid},
			refundPicture{pendingCents: 2000, remainingCents: 5000}},
		{"an unknown status counts as running", refundsAtPayPal(part, 5000, foreign("SOMETHING", 2000)), []Share{paid, paid},
			refundPicture{pendingCents: 2000, remainingCents: 5000}},
		{"failed and cancelled moved nothing", refundsAtPayPal(paypal.CaptureStatusCompleted, 5000, foreign("FAILED", 2000), foreign("CANCELLED", 2000)),
			[]Share{paid, paid}, refundPicture{remainingCents: 5000}},
		{"everything", refundsAtPayPal(all, 5000, foreign("COMPLETED", 5000)), []Share{paid, paid}, refundPicture{isEverythingBack: true, unassignedCents: 5000}},
		{"everything, without a list", refundsAtPayPal(all, 5000), []Share{byRespawn, paid}, refundPicture{isEverythingBack: true, unassignedCents: 2500}},
		{"a part, but no refund named", refundsAtPayPal(part, 5000), []Share{paid, paid}, refundPicture{isAmountUnknown: true}},
		{"declined", refundsAtPayPal(paypal.CaptureStatusDeclined, 5000), []Share{paid}, refundPicture{isDeclined: true}},
		{"capture still checked", refundsAtPayPal(paypal.CaptureStatusPending, 5000), []Share{paid}, refundPicture{isCapturePending: true, remainingCents: 5000}},
	} {
		if picture := newRefundPicture(testCase.refunds, testCase.shares); picture != testCase.want {
			t.Errorf("%s: %+v, want %+v", testCase.name, picture, testCase.want)
		}
	}
}

// TestDecideRefundRecord checks who is recorded with how much, and that nothing beyond the announcement of the page is.
func TestDecideRefundRecord(t *testing.T) {
	paidPayment := Payment{ID: 1, AmountCents: 5000, CaptureID: "CAP-1", Status: StatusCompleted}
	strandedPayment := Payment{ID: 1, AmountCents: 5000, CaptureID: "CAP-1", Status: StatusExpired}
	paidShares := sharesOver(2500, 2500)
	expiredShares := sharesOver(2500, 2500)
	for i := range expiredShares {
		expiredShares[i].Status = StatusExpired
	}
	refundedShares := sharesOver(2500, 2500)
	refundedShares[0].Status, refundedShares[0].RefundedCents = StatusRefunded, 2500
	everything, part := refundPicture{isEverythingBack: true, unassignedCents: 4000}, refundPicture{unassignedCents: 2000}
	for _, testCase := range []struct {
		name      string
		payment   Payment
		shares    []Share
		picture   refundPicture
		input     PayPalRefundInput
		wantParts []int // refunded cents by recorded share
		wantError error // nil also for a field error, see wantField
		wantField bool
	}{
		{"everything, spread", paidPayment, paidShares, everything, PayPalRefundInput{ShareID: 1, IsWholePayment: true}, []int{2000, 2000}, nil, false},
		{"everything, one refunded before", paidPayment, refundedShares, refundPicture{isEverythingBack: true, unassignedCents: 2500},
			PayPalRefundInput{ShareID: 2, IsWholePayment: true}, []int{2500}, nil, false},
		{"everything announced, only a part now", paidPayment, paidShares, part, PayPalRefundInput{ShareID: 1, IsWholePayment: true}, nil, ErrRefundsChanged, false},
		{"a part for one person", paidPayment, paidShares, part, PayPalRefundInput{ShareID: 2, AmountCents: 2000}, []int{2000}, nil, false},
		{"a part announced, everything now", paidPayment, paidShares, everything, PayPalRefundInput{ShareID: 2, AmountCents: 2000}, []int{2000}, nil, false},
		{"more than is unassigned", paidPayment, paidShares, part, PayPalRefundInput{ShareID: 1, AmountCents: 2001}, nil, nil, true},
		{"more than the person paid", paidPayment, paidShares, everything, PayPalRefundInput{ShareID: 1, AmountCents: 2501}, nil, nil, true},
		{"no amount", paidPayment, paidShares, part, PayPalRefundInput{ShareID: 1}, nil, nil, true},
		{"nothing unassigned", paidPayment, paidShares, refundPicture{}, PayPalRefundInput{ShareID: 1, AmountCents: 1}, nil, nil, true},
		{"refunded already", paidPayment, refundedShares, part, PayPalRefundInput{ShareID: 1, AmountCents: 100}, nil, ErrNothingToRecord, false},
		{"person of another payment", paidPayment, paidShares, part, PayPalRefundInput{ShareID: 9, AmountCents: 100}, nil, ErrNotFound, false},
		{"stranded, everything", strandedPayment, expiredShares, everything, PayPalRefundInput{IsWholePayment: true}, []int{2000, 2000}, nil, false},
		{"stranded, a rest", strandedPayment, expiredShares, part, PayPalRefundInput{IsWholePayment: true}, nil, ErrRefundsChanged, false},
		{"stranded, not the whole payment", strandedPayment, expiredShares, everything, PayPalRefundInput{ShareID: 1, AmountCents: 100}, nil, ErrRefundsChanged, false},
		{"stranded, declined", strandedPayment, expiredShares, refundPicture{isDeclined: true}, PayPalRefundInput{IsWholePayment: true}, nil, nil, false},
		{"paid, declined", paidPayment, paidShares, refundPicture{isDeclined: true}, PayPalRefundInput{ShareID: 1, IsWholePayment: true}, nil, ErrRefundsChanged, false},
	} {
		record, err := decideRefundRecord(testCase.payment, testCase.shares, testCase.picture, testCase.input)
		var parts []int
		for _, share := range record.shares {
			parts = append(parts, share.RefundedCents)
		}
		var fieldErrors web.FieldErrors
		isFieldError := errors.As(err, &fieldErrors)
		if !slices.Equal(parts, testCase.wantParts) || isFieldError != testCase.wantField || (!isFieldError && !errors.Is(err, testCase.wantError)) {
			t.Errorf("%s: %v, %v; want %v, %v (field error %v)", testCase.name, parts, err, testCase.wantParts, testCase.wantError, testCase.wantField)
		}
	}
}
