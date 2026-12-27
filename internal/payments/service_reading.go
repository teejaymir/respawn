// Reading payments for others: the pages of the orga (participant list, event page and the list
// "PayPal-Zahlungen"), the notification mails and the gate of the restricted events. Nothing here
// changes anything.

package payments

import (
	"context"
	"errors"

	"respawn/internal/auth"
	"respawn/internal/eventaccess"
	"respawn/internal/paypal"
)

// ---------- Pages of the orga ----------

// LoadSummary counts the payments of an event for the card "PayPal-Zahlungen" on its admin page.
func (s *Service) LoadSummary(ctx context.Context, eventID int64) (Summary, error) {
	return s.store.LoadSummary(ctx, eventID)
}

// ListSuccessfulByEvent returns the shares of an event that hold money (pending or completed) by user
// ID, each with its payer – for the badge and the button "Erstatten" in the participant list.
func (s *Service) ListSuccessfulByEvent(ctx context.Context, eventID int64) (map[int64]HeldShare, error) {
	return s.store.ListSuccessfulByEvent(ctx, eventID)
}

// HasSuccessfulPayment reports whether PayPal holds money for a registration (a pending or completed
// share) – the orga is warned before it removes or downgrades the person.
func (s *Service) HasSuccessfulPayment(ctx context.Context, eventID, userID int64) (bool, error) {
	return s.store.HasSuccessfulPayment(ctx, eventID, userID)
}

// PaymentList is what the list "PayPal-Zahlungen" of an event shows.
type PaymentList struct {
	EventName     string
	Summary       Summary      // counts of all payments of the event, whatever the filter
	Rows          []PaymentRow // one page, the newest first
	Total         int          // rows matching the filter
	IsPayPalReady bool         // PayPal is set up
}

// LoadPaymentList reads one page of the payments of an event, optionally only those with status (a
// Status… value; "" = all), together with the counts of the event; ErrEventNotFound if there is no
// such event.
func (s *Service) LoadPaymentList(ctx context.Context, eventID int64, status string, limit, offset int) (PaymentList, error) {
	facts, err := loadEventFacts(ctx, s.store.db, eventID, false)
	if err != nil {
		return PaymentList{}, err
	}
	summary, err := s.store.LoadSummary(ctx, eventID)
	if err != nil {
		return PaymentList{}, err
	}
	rows, total, err := s.store.ListByEvent(ctx, eventID, status, limit, offset)
	if err != nil {
		return PaymentList{}, err
	}
	return PaymentList{EventName: facts.Name, Summary: summary, Rows: rows, Total: total, IsPayPalReady: s.paypal.IsReady()}, nil
}

// ---------- Notification mails ----------

// LoadMailPayment reads a payment with the nicknames of the payer and of everybody it paid for;
// ErrNotFound if the payment is gone.
func (s *Service) LoadMailPayment(ctx context.Context, paymentID int64) (MailPayment, error) {
	return s.store.LoadMailPayment(ctx, paymentID)
}

// LoadMailShare reads one share with its payment and the nicknames of the payer and the participant;
// ErrNotFound if the share is gone.
func (s *Service) LoadMailShare(ctx context.Context, shareID int64) (MailPayment, error) {
	return s.store.LoadMailShare(ctx, shareID)
}

// ---------- Gate of the restricted events ----------

// FindOrderPayer returns the account that pays the PayPal order orderID of an event. isFound is false
// for a malformed or unknown order ID, an order of another event and a payer whose account was deleted:
// whoever asks with a guessed order learns nothing from the difference.
func (s *Service) FindOrderPayer(ctx context.Context, eventID int64, orderID string) (payerUserID int64, isFound bool, err error) {
	if !paypal.IsValidID(orderID) {
		return 0, false, nil
	}
	payment, err := s.store.LoadByOrderID(ctx, orderID)
	if errors.Is(err, ErrNotFound) || (err == nil && payment.EventID != eventID) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return payment.PayerUserID, payment.PayerUserID != 0, nil
}

// CanOrderPayerSeeEvent reports whether whoever pays the PayPal order orderID may see its event
// (internal/eventaccess). The gate of the restricted events asks on the way back from PayPal, where often
// nobody is logged in. What FindOrderPayer does not find, and an account deleted in between, may see nothing.
func (s *Service) CanOrderPayerSeeEvent(ctx context.Context, eventID int64, orderID string) (bool, error) {
	payerUserID, isFound, err := s.FindOrderPayer(ctx, eventID, orderID)
	if err != nil || !isFound {
		return false, err
	}
	payer, err := s.accounts.GetUser(ctx, payerUserID)
	if errors.Is(err, auth.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return s.IsEventVisible(ctx, eventID, eventaccess.ViewerOfUser(payer))
}
