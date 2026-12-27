package emailconfirm

import (
	"errors"
	"testing"
	"time"
)

// TestCheckSendLimits covers the interval of 5 minutes and the daily limits per account and
// per address.
func TestCheckSendLimits(t *testing.T) {
	testCases := []struct {
		name    string
		history sendHistory
		want    error
	}{
		{"first mail", sendHistory{sinceLastAccountSend: -1}, nil},
		{"last mail 4 minutes ago", sendHistory{accountSendCount: 1, addressSendCount: 1, sinceLastAccountSend: 4 * time.Minute}, ErrTooSoon},
		{"last mail just now", sendHistory{accountSendCount: 1, addressSendCount: 1, sinceLastAccountSend: 0}, ErrTooSoon},
		{"last mail 5 minutes ago", sendHistory{accountSendCount: 1, addressSendCount: 1, sinceLastAccountSend: 5 * time.Minute}, nil},
		{"9 mails of the account today", sendHistory{accountSendCount: 9, addressSendCount: 9, sinceLastAccountSend: time.Hour}, nil},
		{"10 mails of the account today", sendHistory{accountSendCount: 10, addressSendCount: 10, sinceLastAccountSend: time.Hour}, ErrDailyLimit},
		{"10 mails to the address from other accounts", sendHistory{accountSendCount: 0, addressSendCount: 10, sinceLastAccountSend: -1}, ErrDailyLimit},
		{"daily limit wins over the interval", sendHistory{accountSendCount: 10, addressSendCount: 10, sinceLastAccountSend: time.Minute}, ErrDailyLimit},
	}
	for _, testCase := range testCases {
		if got := checkSendLimits(testCase.history); !errors.Is(got, testCase.want) || (got == nil) != (testCase.want == nil) {
			t.Errorf("%s: checkSendLimits = %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

// TestMaskEmail checks the shortened address of the page behind the link.
func TestMaskEmail(t *testing.T) {
	testCases := map[string]string{
		"anna@example.org": "a***@example.org",
		"ä@example.org":    "ä***@example.org",
		"x@y":              "x***@y",
		"no-at-sign":       "***",
		"@example.org":     "***",
	}
	for email, want := range testCases {
		if got := MaskEmail(email); got != want {
			t.Errorf("MaskEmail(%q) = %q, want %q", email, got, want)
		}
	}
}

// TestTokenStateValidate checks the order of the reasons a token is refused.
func TestTokenStateValidate(t *testing.T) {
	valid := tokenState{link: Link{Email: "Anna@Example.org"}, currentEmail: "anna@example.org"}
	if err := valid.validate(); err != nil {
		t.Errorf("valid token (address differs only in case): %v", err)
	}
	used := valid
	used.isUsed, used.isExpired = true, true
	if err := used.validate(); !errors.Is(err, ErrTokenUsed) {
		t.Errorf("used and expired token: %v, want ErrTokenUsed", err)
	}
	expired := valid
	expired.isExpired = true
	if err := expired.validate(); !errors.Is(err, ErrTokenExpired) {
		t.Errorf("expired token: %v, want ErrTokenExpired", err)
	}
	changed := valid
	changed.currentEmail = "neu@example.org"
	if err := changed.validate(); !errors.Is(err, ErrAddressChanged) {
		t.Errorf("changed address: %v, want ErrAddressChanged", err)
	}
}
