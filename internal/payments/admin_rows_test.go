package payments

import "testing"

// TestPaymentRowIsPartlyRefunded checks the status "teilweise erstattet": only a paid payment
// with some, but not all, shares refunded.
func TestPaymentRowIsPartlyRefunded(t *testing.T) {
	shareWith := func(status string) ShareRow { return ShareRow{Share: Share{Status: status}} }
	cases := []struct {
		name          string
		paymentStatus string
		shareStatuses []string
		expected      bool
	}{
		{"no share refunded", StatusCompleted, []string{StatusCompleted, StatusCompleted}, false},
		{"one of two refunded", StatusCompleted, []string{StatusRefunded, StatusCompleted}, true},
		{"two of three refunded", StatusCompleted, []string{StatusRefunded, StatusRefunded, StatusCompleted}, true},
		{"all refunded", StatusRefunded, []string{StatusRefunded, StatusRefunded}, false},
		{"single person refunded", StatusRefunded, []string{StatusRefunded}, false},
		{"single person paid", StatusCompleted, []string{StatusCompleted}, false},
		{"declined payment", StatusDeclined, []string{StatusDeclined, StatusDeclined}, false},
	}
	for _, testCase := range cases {
		row := PaymentRow{Payment: Payment{Status: testCase.paymentStatus}}
		for _, status := range testCase.shareStatuses {
			row.Shares = append(row.Shares, shareWith(status))
		}
		if got := row.IsPartlyRefunded(); got != testCase.expected {
			t.Errorf("%s: IsPartlyRefunded = %v, want %v", testCase.name, got, testCase.expected)
		}
	}
}

// TestShareRowIsRefundableHere checks that only a paid share without an account gets the button.
func TestShareRowIsRefundableHere(t *testing.T) {
	cases := []struct {
		name     string
		share    Share
		expected bool
	}{
		{"paid, deleted account", Share{Status: StatusCompleted}, true},
		{"paid, living account", Share{Status: StatusCompleted, UserID: 7}, false},
		{"refunded, deleted account", Share{Status: StatusRefunded}, false},
		{"pending, deleted account", Share{Status: StatusPending}, false},
	}
	for _, testCase := range cases {
		if got := (ShareRow{Share: testCase.share}).IsRefundableHere(); got != testCase.expected {
			t.Errorf("%s: IsRefundableHere = %v, want %v", testCase.name, got, testCase.expected)
		}
	}
}

// TestPaymentRowHasOnlyPayer checks that the payer paying for themselves alone is detected.
func TestPaymentRowHasOnlyPayer(t *testing.T) {
	payer := PaymentRow{Payment: Payment{PayerUserID: 3}, Shares: []ShareRow{{Share: Share{UserID: 3}}}}
	if !payer.HasOnlyPayer() {
		t.Error("one share for the payer: want true")
	}
	other := PaymentRow{Payment: Payment{PayerUserID: 3}, Shares: []ShareRow{{Share: Share{UserID: 4}}}}
	if other.HasOnlyPayer() {
		t.Error("one share for somebody else: want false")
	}
	deleted := PaymentRow{Shares: []ShareRow{{}}}
	if deleted.HasOnlyPayer() {
		t.Error("deleted accounts on both sides: want false")
	}
}
