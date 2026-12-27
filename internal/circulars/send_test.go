// Unit tests of the report and the counting of reasons.

package circulars

import (
	"slices"
	"strconv"
	"testing"
)

func TestCountReasons(t *testing.T) {
	got := countReasons(map[int64]string{1: "", 2: "email_unconfirmed", 3: "account_inactive", 4: "email_unconfirmed", 5: "notifications_off"})
	want := []ReasonCount{{"email_unconfirmed", 2}, {"account_inactive", 1}, {"notifications_off", 1}}
	if !slices.Equal(got, want) {
		t.Errorf("reasons: %v", got)
	}
	if countReasons(nil) != nil {
		t.Error("no reasons must give nothing")
	}
}

// The report counts skipped accounts and messages given up later, each account once.
func TestBuildReport(t *testing.T) {
	recipients := []recipientState{
		{UserID: 1, Nickname: "anna"},
		{UserID: 2, Nickname: "bert", SkipReason: "email_unconfirmed"},
		{UserID: 3, Nickname: "cleo"},
		{UserID: 4, Nickname: "dora"},
	}
	report := buildReport(recipients, Deliveries{Sent: 1, Waiting: 1, DroppedReasons: map[int64]string{4: "rejected", 99: "expired"}})
	if report.Recipients != 4 || report.Sent != 1 || report.Waiting != 1 || report.UnreachedCount != 2 {
		t.Errorf("report: %+v", report)
	}
	want := []UnreachedRecipient{{"bert", "email_unconfirmed"}, {"dora", "rejected"}}
	if !slices.Equal(report.Unreached, want) {
		t.Errorf("unreached: %v", report.Unreached)
	}
}

// A long list of accounts without a mail is cut, the numbers stay complete.
func TestBuildReportCutsTheList(t *testing.T) {
	var recipients []recipientState
	for i := range maxUnreachedShown + 5 {
		recipients = append(recipients, recipientState{UserID: int64(i), Nickname: strconv.Itoa(i), SkipReason: "email_unconfirmed"})
	}
	report := buildReport(recipients, Deliveries{})
	if len(report.Unreached) != maxUnreachedShown || report.UnreachedCount != maxUnreachedShown+5 || report.HiddenUnreachedCount() != 5 {
		t.Errorf("shown %d, counted %d, hidden %d", len(report.Unreached), report.UnreachedCount, report.HiddenUnreachedCount())
	}
}
