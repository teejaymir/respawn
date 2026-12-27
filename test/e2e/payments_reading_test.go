//go:build e2e

package e2e

// Bereich „Zahlungen“, Teil Lesen: was die Benachrichtigungen und die Sperre für eingeschränkte Events vom Zahlungsdienst
// erfahren – und was nicht (fremdes Event, geratene Order, gelöschtes Konto).

import (
	"context"
	"fmt"
	"strconv"
	"testing"

	"respawn/internal/payments"
)

// describeMailPayment liefert "Zahlung|Zahler|Name=Status,…" für einen Vergleich.
func describeMailPayment(view payments.MailPayment, err error) string {
	if err != nil {
		return err.Error()
	}
	text := view.Payment.Status + "|" + view.PayerNickname + "|"
	for i, share := range view.Shares {
		if i > 0 {
			text += ","
		}
		text += share.Nickname + "=" + share.Share.Status
	}
	return text
}

// testPaymentReading prüft die Lesemethoden des Zahlungsdienstes, die andere Bereiche nutzen. Eigene Events und Konten
// (Präfix Lese); PayPal ist an.
func (s *suite) testPaymentReading(t *testing.T) {
	eventID := s.createEvent(t, "Leseparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	otherEventID := s.createEvent(t, "Andere Leseparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "leseparty", eventID)
	requireID(t, "andere leseparty", otherEventID)
	buyer, guest := s.newPayer(t, "LeseKaeufer"), s.newPayer(t, "LeseGast")
	s.attend(t, buyer, eventID)
	s.attend(t, guest, eventID)
	_, orderID := s.startPaymentWithForm(t, buyer, eventID, formValues("nickname", "LeseGast"))
	buyer.client.get(t, s.approveAtPayPal(t, buyer, orderID))

	ctx, service := context.Background(), s.ownPaymentService(t, s.appLogger)
	parseID := func(text string) int64 {
		id, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			t.Fatalf("id %q: %v", text, err)
		}
		return id
	}
	paymentID := parseID(s.queryText(t, "SELECT id FROM event_payments WHERE paypal_order_id = $1", orderID))
	guestShareID := parseID(s.queryText(t, "SELECT id FROM event_payment_shares WHERE payment_id = $1 AND user_id = $2", paymentID, guest.userID))
	findPayer := func(eventID, orderID string) string {
		payerUserID, isFound, err := service.FindOrderPayer(ctx, parseID(eventID), orderID)
		canSee, visibilityErr := service.CanOrderPayerSeeEvent(ctx, parseID(eventID), orderID)
		return fmt.Sprintf("%d %v %s|sieht das event: %v %s", payerUserID, isFound, outcomeOf(err), canSee, outcomeOf(visibilityErr))
	}

	// 1. Der Zahler einer Order: nur beim richtigen Event, alles andere ist derselbe Fall
	const noPayer = "0 false ok|sieht das event: false ok"
	s.check(t, "Zahler der Order", buyer.userID+" true ok|sieht das event: true ok", findPayer(eventID, orderID))
	s.check(t, "… anderes Event: kein Zahler", noPayer, findPayer(otherEventID, orderID))
	s.check(t, "… unbekannte Order: kein Zahler", noPayer, findPayer(eventID, "UNBEKANNT-1"))
	s.check(t, "… keine Order-ID: kein Zahler", noPayer, findPayer(eventID, "' OR 1=1 --"))

	// 2. Zahlung und Anteil für die Mails
	s.check(t, "Zahlung mit allen Personen", "completed|LeseKaeufer|LeseKaeufer=completed,LeseGast=completed",
		describeMailPayment(service.LoadMailPayment(ctx, paymentID)))
	s.check(t, "Ein Anteil: nur diese Person", "completed|LeseKaeufer|LeseGast=completed", describeMailPayment(service.LoadMailShare(ctx, guestShareID)))
	s.check(t, "Unbekannte Zahlung und unbekannter Anteil", payments.ErrNotFound.Error()+"|"+payments.ErrNotFound.Error(),
		describeMailPayment(service.LoadMailPayment(ctx, 0))+"|"+describeMailPayment(service.LoadMailShare(ctx, 0)))

	// 3. Das Konto des Zahlers ist gelöscht: kein Zahler, kein Nickname
	s.exec(t, "DELETE FROM users WHERE id = $1", buyer.userID)
	s.check(t, "Gelöschtes Konto: kein Zahler", noPayer, findPayer(eventID, orderID))
	s.check(t, "… Zahlung ohne Nickname", "completed||=completed,LeseGast=completed", describeMailPayment(service.LoadMailPayment(ctx, paymentID)))
}
