// Unit tests of the limit checkSendLimits (per address). No database needed.

package passwordreset

import (
	"errors"
	"testing"
	"time"
)

// TestCheckSendLimits checks the limits per address: at most one mail every 5 minutes and 5 a day.
func TestCheckSendLimits(t *testing.T) {
	tests := []struct {
		name    string
		history sendHistory
		want    error
	}{
		{"no mail yet", sendHistory{addressSendCount: 0, sinceLastAddressSend: -1}, nil},
		{"last mail just now", sendHistory{addressSendCount: 1, sinceLastAddressSend: 0}, errTooSoon},
		{"last mail 4 minutes ago", sendHistory{addressSendCount: 1, sinceLastAddressSend: 4 * time.Minute}, errTooSoon},
		{"last mail exactly 5 minutes ago", sendHistory{addressSendCount: 1, sinceLastAddressSend: resendInterval}, nil},
		{"last mail an hour ago", sendHistory{addressSendCount: 4, sinceLastAddressSend: time.Hour}, nil},
		{"daily limit reached", sendHistory{addressSendCount: maxSendsPerAddressPerDay, sinceLastAddressSend: time.Hour}, errDailyLimit},
		{"daily limit beats too soon", sendHistory{addressSendCount: maxSendsPerAddressPerDay + 1, sinceLastAddressSend: time.Minute}, errDailyLimit},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := checkSendLimits(test.history); !errors.Is(got, test.want) || (got == nil) != (test.want == nil) {
				t.Errorf("checkSendLimits(%+v) = %v, want %v", test.history, got, test.want)
			}
		})
	}
}
