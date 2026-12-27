// Planned sending: a draft gets a time, is read-only until then and goes out with the first run
// of the notification core after it. Until it went out the planning can be cancelled. The
// recipients are resolved when the mail is sent, not when it is planned.
//
// A mail made from a scheduled news post can be planned with the news instead: its time is the
// time of the news, wherever that is moved to; while the news is a draft or deleted it waits.

package circulars

import "time"

// Limits of planning.
const (
	// maxScheduleAhead is how far in the future a circular mail can be planned.
	maxScheduleAhead = 365 * 24 * time.Hour
	// overdueGrace: the notification core runs every minute; a planned mail still waiting this
	// long after its time counts as overdue.
	overdueGrace = 2 * time.Minute
)

// isSchedulable reports whether a mail can be planned for moment: in the future and at most
// maxScheduleAhead away.
func isSchedulable(moment, now time.Time) bool {
	return moment.After(now) && !moment.After(now.Add(maxScheduleAhead))
}

// IsWaitingForNews reports whether the mail is planned with a news post that has no time at the
// moment, because it is a draft or deleted.
func (circular CircularMail) IsWaitingForNews() bool {
	return circular.IsScheduled() && circular.IsScheduledWithNews && circular.DueAt == nil
}

// IsOverdue reports whether the mail is planned and its time passed a while ago – something
// keeps it from going out.
func (circular CircularMail) IsOverdue() bool { return circular.isOverdueAt(time.Now()) }

// isOverdueAt is IsOverdue at the moment now.
func (circular CircularMail) isOverdueAt(now time.Time) bool {
	return circular.IsScheduled() && circular.DueAt != nil && now.Sub(*circular.DueAt) > overdueGrace
}

// ---------- What keeps a planned mail waiting ----------

// Codes of the reasons for the templates.
const (
	waitingSenderNotPermitted = "sender_not_permitted"
	waitingMailServerOff      = "mail_server_off"
	waitingNoPublicURL        = "public_url_missing"
	waitingTooMany            = "too_many_recipients"
)

// waitingReason is what keeps a planned circular mail from going out ("" = nothing known, or the mail
// is not planned). The missing permission comes first, because only a new planning helps there.
// permittedSenders are the accounts that may send.
func waitingReason(circular CircularMail, permittedSenders map[int64]bool, state DeliveryState) string {
	switch {
	case !circular.IsScheduled():
		return ""
	case circular.SenderUserID == nil || !permittedSenders[*circular.SenderUserID]:
		return waitingSenderNotPermitted
	case state.IsMailServerOff:
		return waitingMailServerOff
	case state.IsPublicURLMissing:
		return waitingNoPublicURL
	}
	return ""
}
