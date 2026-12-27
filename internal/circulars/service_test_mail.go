// The service: the test mail, which goes to nobody but the person who asks for it.

package circulars

import (
	"context"
	"fmt"

	"respawn/internal/auth"
)

// TestMailError: composing or delivering the test mail failed. Its cause is for mail.DescribeError.
type TestMailError struct{ Cause error }

// Error implements error.
func (err *TestMailError) Error() string { return fmt.Sprintf("circular test mail: %v", err.Cause) }

// Unwrap returns the cause.
func (err *TestMailError) Unwrap() error { return err.Cause }

// SendTestMail sends the saved circular mail to the confirmed address of currentUser only and waits for
// the mail server. Errors: ErrImpersonating (the mail would go to somebody else), ErrNotFound,
// ErrNotEditable (sent already), ErrMailServerOff, ErrPublicURLMissing, ErrOwnAddressUnconfirmed and
// *TestMailError when the delivery failed.
func (s *Service) SendTestMail(ctx context.Context, currentUser *auth.CurrentUser, circularID int64) error {
	// 1. Who asks, and for which mail?
	if currentUser.IsImpersonating() {
		return ErrImpersonating
	}
	circular, err := s.store.Get(ctx, circularID)
	if err != nil {
		return err
	}
	if circular.IsSent() {
		return ErrNotEditable
	}

	// 2. Can it go out?
	state := s.DeliveryState()
	if err := state.blockingError(); err != nil {
		return err
	}
	if !currentUser.IsEmailConfirmed() {
		return ErrOwnAddressUnconfirmed
	}

	// 3. Build and send it like the real one
	data := BuildMailData(circular, state.publicURL)
	data.IsTest = true
	if data.NewsURL, err = s.loadNewsURL(ctx, circular, state.publicURL); err != nil {
		return err
	}
	if err := s.mailServer.SendTemplate(ctx, currentUser.Email, MailTemplateName, data); err != nil {
		s.log.Warn("circular test mail failed", "circular_id", circular.ID, "error", err)
		return &TestMailError{Cause: err}
	}
	return nil
}
