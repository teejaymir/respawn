// The mail that tells the owner of an account that a one-time code was set up or removed.

package secondfactor

import (
	"context"

	"respawn/internal/auth"
)

// Limits of the mails a day, for whoever sets up and removes a code again and again.
const (
	maxNoticesPerAccount = 10
	maxNoticesPerAddress = 10
)

// noticeTemplate is the template of the mail (web/templates/mail).
const noticeTemplate = "second_factor_changed"

// changeNotice is what the mail gets as .Data.
type changeNotice struct {
	IsSetUp  bool // false: removed
	IsByOrga bool // removed by the user administration
}

// notify sends the mail to the address of user, only while the mail server is on and within the limits.
func (s *Service) notify(ctx context.Context, user auth.User, notice changeNotice) {
	if s.mail.IsEnabled() {
		s.notices.SendInBackground(ctx, user.ID, user.Email, noticeTemplate, notice)
	}
}
