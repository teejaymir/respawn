// Sending a circular mail: the data of who it reaches right now (the confirmation page) and of the
// report of a sent mail. Sending itself is in service_sending.go; delivering the messages is the business
// of the notification core, which this package reaches through MailQueue.

package circulars

import (
	"cmp"
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
)

// ---------- The queue ----------

// MailQueue is what sending needs of the notification core. internal/notifications implements it
// and internal/app connects it (Service.UseQueue); this package does not import it.
type MailQueue interface {
	// CheckCircularRecipients returns for every account why it cannot get a circular mail right
	// now ("" = it can). The codes are those of a dropped message.
	CheckCircularRecipients(ctx context.Context, tx pgx.Tx, userIDs []int64) (map[int64]string, error)
	// QueueCircularMail queues one mail per account inside tx.
	QueueCircularMail(ctx context.Context, tx pgx.Tx, circularMailID int64, userIDs []int64) error
	// WakeSender sends queued messages at once; called after the commit.
	WakeSender()
	// SummarizeCircularDeliveries says what became of the queued messages of a circular mail.
	SummarizeCircularDeliveries(ctx context.Context, circularMailID int64) (Deliveries, error)
}

// Deliveries is what became of the queued messages of a sent circular mail.
type Deliveries struct {
	Sent           int
	Waiting        int
	DroppedReasons map[int64]string // by recipient: why the message was given up
}

// ---------- Who gets it ----------

// ReasonCount counts the accounts that get no mail for one reason.
type ReasonCount struct {
	Reason string
	Count  int
}

// countReasons counts the non-empty reasons, the most frequent first.
func countReasons(reasonByUserID map[int64]string) []ReasonCount {
	counts := map[string]int{}
	for _, reason := range reasonByUserID {
		if reason != "" {
			counts[reason]++
		}
	}
	var result []ReasonCount
	for reason, count := range counts {
		result = append(result, ReasonCount{Reason: reason, Count: count})
	}
	slices.SortFunc(result, func(first, second ReasonCount) int {
		return cmp.Or(cmp.Compare(second.Count, first.Count), cmp.Compare(first.Reason, second.Reason))
	})
	return result
}

// distribution is who the sources of a circular mail stand for and who of them can be reached.
type distribution struct {
	resolution  Resolution
	skipReasons map[int64]string // by recipient; "" = reachable
}

// reachableUserIDs are the recipients that get a message, in the order of the resolution.
func (d distribution) reachableUserIDs() []int64 {
	var userIDs []int64
	for _, recipient := range d.resolution.Recipients {
		if d.skipReasons[recipient.UserID] == "" {
			userIDs = append(userIDs, recipient.UserID)
		}
	}
	return userIDs
}

// SendCheck is what sending a circular mail would do right now.
type SendCheck struct {
	Total     int // accounts the sources stand for
	Reachable int // of those, how many get a mail
	Skipped   []ReasonCount
}

// IsTooLarge reports whether there are more recipients than one circular mail may have.
func (check SendCheck) IsTooLarge() bool { return check.Total > maxRecipients }

// ---------- Sending ----------

// mailSender is who sends a circular mail: the account and the copy of its nickname.
type mailSender struct {
	UserID *int64 // nil = the account that planned the mail is deleted
	Name   string
}

// ---------- Report ----------

// UnreachedRecipient is an account that got no mail, with the reason. Nickname only – the report
// never shows addresses.
type UnreachedRecipient struct {
	Nickname string
	Reason   string
}

// Report is what became of a sent circular mail.
type Report struct {
	Recipients     int // accounts the mail was meant for
	Sent           int
	Waiting        int
	UnreachedCount int // not queued at sending, or given up later
	Reasons        []ReasonCount
	Unreached      []UnreachedRecipient // the first maxUnreachedShown by nickname
}

// HiddenUnreachedCount is how many accounts without a mail the list leaves out.
func (report Report) HiddenUnreachedCount() int { return report.UnreachedCount - len(report.Unreached) }

// recipientState is a frozen recipient of a sent circular mail.
type recipientState struct {
	UserID     int64  `db:"user_id"`
	Nickname   string `db:"nickname"`
	SkipReason string `db:"skip_reason"`
}

// buildReport combines the reasons found at sending with those of messages given up later.
func buildReport(recipients []recipientState, deliveries Deliveries) Report {
	report := Report{Recipients: len(recipients), Sent: deliveries.Sent, Waiting: deliveries.Waiting}
	unreachedReasons := map[int64]string{}
	for _, recipient := range recipients {
		reason := cmp.Or(recipient.SkipReason, deliveries.DroppedReasons[recipient.UserID])
		if reason == "" {
			continue
		}
		unreachedReasons[recipient.UserID] = reason
		if len(report.Unreached) < maxUnreachedShown {
			report.Unreached = append(report.Unreached, UnreachedRecipient{Nickname: recipient.Nickname, Reason: reason})
		}
	}
	report.UnreachedCount = len(unreachedReasons)
	report.Reasons = countReasons(unreachedReasons)
	return report
}
