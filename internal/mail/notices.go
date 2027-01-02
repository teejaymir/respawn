// Notices to the owner of an account about a change that somebody else may have made.

package mail

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"respawn/internal/ratelimit"
)

// noticeWindow is the time the limits of Notices count over.
const noticeWindow = 24 * time.Hour

// Notices sends the mails about one kind of change, e.g. a replaced address. The change stands without its mail: sending happens in the
// background, and outcomes are only logged. All methods are safe for concurrent use.
//
// Two limits a day keep others from being flooded. Per address: changing back and forth would fill a mailbox. Per account: changing on and on
// would mail any number of strangers. They live in memory and turn nobody away, so they do not belong into Limiters().
type Notices struct {
	mail *Service
	log  *slog.Logger
	// subject names the change in log lines ("a one-time code").
	subject                string
	perAccount, perAddress *ratelimit.Window
}

// NewNotices creates the notices about subject, with the number of mails a day per account and per address.
func NewNotices(mailService *Service, log *slog.Logger, subject string, maxPerAccount, maxPerAddress int) *Notices {
	return &Notices{mail: mailService, log: log, subject: subject,
		perAccount: ratelimit.NewWindow(maxPerAccount, noticeWindow), perAddress: ratelimit.NewWindow(maxPerAddress, noticeWindow)}
}

// SendInBackground sends the mail templateName with data to email because of a change to the account userID, unless a limit is reached. The caller
// decides whether there is a mail at all, e.g. only while the mail server is on. It returns at once and does not end with the request.
func (n *Notices) SendInBackground(ctx context.Context, userID int64, email, templateName string, data any) {
	if !n.perAccount.Allow(ratelimit.UserKey(userID)) || !n.perAddress.Allow(strings.ToLower(email)) {
		n.log.Info("notice about "+n.subject+" refused by the limit", "user_id", userID)
		return
	}
	backgroundContext := context.WithoutCancel(ctx)
	go func() {
		if err := n.mail.SendTemplate(backgroundContext, email, templateName, data); err != nil {
			n.log.Warn("notice about "+n.subject+" could not be sent", "user_id", userID, "error", err)
			return
		}
		n.log.Info("notice about "+n.subject+" sent", "user_id", userID)
	}()
}
