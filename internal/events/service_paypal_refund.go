// Recording a refund that the orga made directly at PayPal: internal/payments asks PayPal and records it, this file adds
// what only events knows – the tournaments that the people have to leave.

package events

import (
	"context"
	"errors"

	"respawn/internal/attendance"
	"respawn/internal/auth"
	"respawn/internal/payments"
)

// PreviewPayPalRefund tells what can be recorded for a payment of an event; see payments.Service.PreviewPayPalRefund,
// whose errors pass.
func (s *Service) PreviewPayPalRefund(ctx context.Context, eventID, paymentID, shareID int64) (payments.PayPalRefundPreview, error) {
	return s.payments.PreviewPayPalRefund(ctx, eventID, paymentID, shareID)
}

// RecordPayPalRefund records what went back at PayPal (payments.Service.RecordPayPalRefund, whose errors pass) and
// takes everybody whose status went back to "registered" out of the tournaments in the registration phase, like
// RefundAttendee. If that fails for one person, the others still leave: the refund is recorded already, and nobody
// comes by a second time; recorded is filled then although err is set. hasLeftTournaments reports whether anybody had an entry.
func (s *Service) RecordPayPalRefund(ctx context.Context, actor *auth.CurrentUser, input payments.PayPalRefundInput) (recorded payments.RecordedPayPalRefund, hasLeftTournaments bool, err error) {
	recorded, err = s.payments.RecordPayPalRefund(ctx, actor, input)
	if err != nil {
		return recorded, false, err
	}
	var failures []error
	for _, person := range recorded.People {
		if !person.IsRegistrationReset {
			continue
		}
		hasLeft, err := s.removeIneligibleTournamentEntries(ctx, input.EventID, person.UserID, attendance.StatusRegistered)
		hasLeftTournaments = hasLeftTournaments || hasLeft
		failures = append(failures, err)
	}
	return recorded, hasLeftTournaments, errors.Join(failures...)
}
