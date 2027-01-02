package emailconfirm

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"respawn/internal/auth"
	"respawn/internal/credentials"
)

// TestCheckSendLimits covers the interval of 5 minutes and the daily limits per account and
// per address.
func TestCheckSendLimits(t *testing.T) {
	testCases := []struct {
		name    string
		history sendHistory
		want    error
	}{
		{"first mail", sendHistory{sinceLastSend: -1}, nil},
		{"last mail 4 minutes ago", sendHistory{accountSendCount: 1, addressSendCount: 1, sinceLastSend: 4 * time.Minute}, ErrTooSoon},
		{"last mail just now", sendHistory{accountSendCount: 1, addressSendCount: 1, sinceLastSend: 0}, ErrTooSoon},
		{"last mail 5 minutes ago", sendHistory{accountSendCount: 1, addressSendCount: 1, sinceLastSend: 5 * time.Minute}, nil},
		{"9 mails of the account today", sendHistory{accountSendCount: 9, addressSendCount: 9, sinceLastSend: time.Hour}, nil},
		{"10 mails of the account today", sendHistory{accountSendCount: 10, addressSendCount: 10, sinceLastSend: time.Hour}, ErrDailyLimit},
		{"10 mails to the address from other accounts", sendHistory{accountSendCount: 0, addressSendCount: 10, sinceLastSend: -1}, ErrDailyLimit},
		{"daily limit wins over the interval", sendHistory{accountSendCount: 10, addressSendCount: 10, sinceLastSend: time.Minute}, ErrDailyLimit},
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

// TestTokenStateValidateAddressChange checks the link that replaces the address of an account: it counts while the account has the address
// of that time or already the new one, and nothing else.
func TestTokenStateValidateAddressChange(t *testing.T) {
	testCases := []struct {
		name              string
		currentEmail      string
		isAccountLocked   bool
		wantReplacement   bool
		wantValidateError error
	}{
		{"account has the old address", "alt@example.org", false, true, nil},
		{"account has the new address already", "Neu@Example.org", false, false, nil},
		{"account has a third address", "andere@example.org", false, false, ErrAddressChanged},
		{"old address differs in case", "Alt@example.org", false, false, ErrAddressChanged}, // like loadAddressChange, which compares in SQL
		{"account is locked", "alt@example.org", true, true, errAccountLocked},
	}
	for _, testCase := range testCases {
		state := tokenState{link: Link{Email: "neu@example.org", Purpose: PurposeChange, oldEmail: "alt@example.org"},
			currentEmail: testCase.currentEmail, isAccountLocked: testCase.isAccountLocked}
		if got := state.isReplacementPending(); got != testCase.wantReplacement {
			t.Errorf("%s: isReplacementPending = %t, want %t", testCase.name, got, testCase.wantReplacement)
		}
		if got := state.validate(); got != testCase.wantValidateError {
			t.Errorf("%s: validate = %v, want %v", testCase.name, got, testCase.wantValidateError)
		}
	}
	locked := tokenState{link: Link{Email: "alt@example.org", Purpose: PurposeRegistration}, currentEmail: "alt@example.org", isAccountLocked: true}
	if err := locked.validate(); err != nil {
		t.Errorf("registration link of a locked account: %v, want nil as before", err)
	}
}

// TestDescribeRefusal checks which errors use up a link and which give it back.
func TestDescribeRefusal(t *testing.T) {
	testCases := []struct {
		name        string
		err         error
		wantRefusal error
		wantFinal   bool
	}{
		{"address taken", credentials.ErrEmailTaken, errAddressTaken, true},
		{"refused by Keycloak, an ErrUnavailable as well", credentials.ErrAccountRefused, errAddressRefused, true},
		{"other address by now", auth.ErrEmailChanged, ErrAddressChanged, true},
		{"account locked", auth.ErrUserInactive, errAccountLocked, true},
		{"account deleted", auth.ErrNotFound, ErrTokenUnknown, true},
		{"Keycloak does not answer", credentials.ErrUnavailable, errChangeUnavailable, false},
		{"anything else", errInternal, errInternal, false},
	}
	for _, testCase := range testCases {
		refusal, isFinal := describeRefusal(fmt.Errorf("wrapped: %w", testCase.err))
		if !errors.Is(refusal, testCase.wantRefusal) || isFinal != testCase.wantFinal {
			t.Errorf("%s: describeRefusal = %v, %t, want %v, %t", testCase.name, refusal, isFinal, testCase.wantRefusal, testCase.wantFinal)
		}
	}
}

// TestReplaceAddressGivesLinkBack checks that a link is given back exactly if a second click could succeed, and also if the time
// for the confirmation has run out: that is what made it fail then.
func TestReplaceAddressGivesLinkBack(t *testing.T) {
	expired, cancel := context.WithTimeout(context.Background(), 0)
	defer cancel()
	testCases := []struct {
		name          string
		ctx           context.Context
		err           error
		wantRefusal   error
		wantGivenBack bool
	}{
		{"replaced", context.Background(), nil, nil, false},
		{"address taken", context.Background(), credentials.ErrEmailTaken, errAddressTaken, false},
		{"Keycloak does not answer", context.Background(), credentials.ErrUnavailable, errChangeUnavailable, true},
		{"time has run out", expired, context.DeadlineExceeded, context.DeadlineExceeded, true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			service := &Service{log: slog.New(slog.DiscardHandler), changeAddress: func(context.Context, int64, string, string, string) error { return testCase.err }}
			isGivenBack := false
			err := service.replaceAddress(testCase.ctx, Link{Purpose: PurposeChange}, "", func(ctx context.Context) error {
				isGivenBack = ctx.Err() == nil
				return ctx.Err()
			})
			if !errors.Is(err, testCase.wantRefusal) || isGivenBack != testCase.wantGivenBack {
				t.Errorf("replaceAddress = %v, given back %t; want %v, %t", err, isGivenBack, testCase.wantRefusal, testCase.wantGivenBack)
			}
		})
	}
}

// errInternal stands for an error nobody expects, such as one of the database.
var errInternal = errors.New("connection refused")
