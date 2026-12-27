// Unit tests of the planning times and of what keeps a planned mail waiting.

package circulars

import (
	"testing"
	"time"
)

func TestIsSchedulable(t *testing.T) {
	now := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	cases := map[time.Duration]bool{
		-time.Minute: false, 0: false, time.Minute: true,
		maxScheduleAhead: true, maxScheduleAhead + time.Minute: false,
	}
	for offset, want := range cases {
		if got := isSchedulable(now.Add(offset), now); got != want {
			t.Errorf("isSchedulable(now%+v) = %v, want %v", offset, got, want)
		}
	}
}

func TestIsOverdue(t *testing.T) {
	now := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	at := func(offset time.Duration) *time.Time {
		moment := now.Add(offset)
		return &moment
	}
	cases := []struct {
		name     string
		circular CircularMail
		want     bool
	}{
		{"just due", CircularMail{Status: StatusScheduled, DueAt: at(-time.Minute)}, false},
		{"waiting", CircularMail{Status: StatusScheduled, DueAt: at(-time.Hour)}, true},
		{"in the future", CircularMail{Status: StatusScheduled, DueAt: at(time.Hour)}, false},
		{"without a time", CircularMail{Status: StatusScheduled}, false},
		{"sent", CircularMail{Status: StatusSent, DueAt: at(-time.Hour)}, false},
	}
	for _, testCase := range cases {
		if got := testCase.circular.isOverdueAt(now); got != testCase.want {
			t.Errorf("%s: overdue = %v", testCase.name, got)
		}
	}
}

// TestWaitingReason checks which reason wins when several apply, and that the reasons do not depend on whether
// the mail is due: the templates decide which one they show before its time.
func TestWaitingReason(t *testing.T) {
	permitted, other := int64(1), int64(2)
	permittedSenders := map[int64]bool{permitted: true}
	ready, serverOff := DeliveryState{}, DeliveryState{IsMailServerOff: true}
	noURL, nothingSet := DeliveryState{IsPublicURLMissing: true}, DeliveryState{IsMailServerOff: true, IsPublicURLMissing: true}
	cases := []struct {
		name   string
		status string
		sender *int64
		state  DeliveryState
		want   string
	}{
		{"nothing in the way", StatusScheduled, &permitted, ready, ""},
		{"permission missing", StatusScheduled, &other, ready, waitingSenderNotPermitted},
		{"permission missing and mail server off", StatusScheduled, &other, serverOff, waitingSenderNotPermitted},
		{"permission missing and nothing set", StatusScheduled, &other, nothingSet, waitingSenderNotPermitted},
		{"account deleted", StatusScheduled, nil, ready, waitingSenderNotPermitted},
		{"account deleted and mail server off", StatusScheduled, nil, serverOff, waitingSenderNotPermitted},
		{"mail server off", StatusScheduled, &permitted, serverOff, waitingMailServerOff},
		{"public address missing", StatusScheduled, &permitted, noURL, waitingNoPublicURL},
		{"mail server off and public address missing", StatusScheduled, &permitted, nothingSet, waitingMailServerOff},
		{"draft", StatusDraft, nil, nothingSet, ""},
		{"sent", StatusSent, &other, nothingSet, ""},
	}
	for _, testCase := range cases {
		for dueName, offset := range map[string]time.Duration{"overdue": -time.Hour, "due later": time.Hour} {
			dueAt := time.Now().Add(offset)
			circular := CircularMail{Status: testCase.status, SenderUserID: testCase.sender, DueAt: &dueAt}
			if got := waitingReason(circular, permittedSenders, testCase.state); got != testCase.want {
				t.Errorf("%s (%s): reason %q, want %q", testCase.name, dueName, got, testCase.want)
			}
		}
	}
}
