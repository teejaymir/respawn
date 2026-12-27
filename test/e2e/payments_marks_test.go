//go:build e2e

package e2e

// Bereich „Zahlungen“, Teil Kennzeichen (Issue #220): Abbuchungen, die PayPal nicht kennt, und Abbuchungen über einen
// anderen Betrag stehen in der Liste der Zahlungen, bis sie geklärt sind.

import (
	"context"
	"testing"

	"respawn/internal/paypal/paypaltest"
)

const (
	unknownCaptureMark   = "PayPal kennt die Abbuchung nicht – bitte in PayPal prüfen"
	unexpectedAmountMark = "Betrag weicht ab – bitte in PayPal prüfen"
)

// paymentMarks zählt, wo die Orga ein Kennzeichen sieht: "Zeile der Liste|Hinweis über der Liste|Hinweis auf der Event-Seite".
func (s *suite) paymentMarks(t *testing.T, eventID, rowMark, notice string) string {
	t.Helper()
	list := s.orgaClient.get(t, "/management/events/"+eventID+"/payments").Body
	return has(list, `<span class="badge badge--warning payments-table__mark">`+rowMark) + "|" + has(list, notice) + "|" +
		has(s.orgaClient.get(t, "/management/events/"+eventID).Body, notice)
}

// testPaymentUnknownCapture prüft ausstehende Zahlungen, deren Abbuchung PayPal nicht (mehr) kennt: Sie halten den Ticker
// nicht auf, sind gekennzeichnet und werden nur noch stündlich geprüft.
func (s *suite) testPaymentUnknownCapture(t *testing.T) {
	const notice = "1 Zahlung, deren Abbuchung PayPal nicht kennt"
	eventID := s.createEvent(t, "Vergessenparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "vergessenparty", eventID)
	forgotten, waiting := s.newPayer(t, "MarkeVergessen"), s.newPayer(t, "MarkeWartet")

	// 1. Eine ausstehende Zahlung, deren Abbuchung PayPal vergisst
	s.paypalFake.SetCaptureOutcome(paypaltest.OutcomePending)
	forgottenOrderID := s.payWithPayPal(t, forgotten, eventID)
	s.paypalFake.SetCaptureOutcome(paypaltest.OutcomeCompleted)
	captureID := s.queryText(t, "SELECT paypal_capture_id FROM event_payments WHERE paypal_order_id = $1", forgottenOrderID)
	s.paypalFake.SetCaptureForgotten(captureID, true)

	// 2. Zwanzig solche Zahlungen füllen eine ganze Runde des Tickers; danach kommt eine genehmigte an die Reihe
	s.exec(t, `INSERT INTO event_payments (event_id, payer_user_id, amount_cents, is_sandbox, status, paypal_order_id, paypal_capture_id)
		SELECT $1, $2, 1000, true, 'pending', 'VERGESSENORDER' || number, 'VERGESSENCAPTURE' || number FROM generate_series(1, 20) AS number`,
		eventID, forgotten.userID)
	s.attend(t, waiting, eventID)
	_, waitingOrderID := s.startPayment(t, waiting, eventID)
	s.check(t, "Order hinter den vergessenen genehmigt", "1", boolText(waitingOrderID != "" && s.paypalFake.Approve(waitingOrderID)))
	s.exec(t, "UPDATE event_payments SET last_checked_at = NULL WHERE status IN ('created', 'pending')")
	for range 5 {
		s.application.RunPaymentTasks(context.Background(), s.appLogger)
	}
	s.check(t, "Unbekannte Abbuchungen halten den Ticker nicht auf", "completed||paid", s.paymentState(t, waitingOrderID))
	s.exec(t, "DELETE FROM event_payments WHERE paypal_order_id LIKE 'VERGESSENORDER%'")
	s.check(t, "Unbekannte Abbuchung: bleibt ausstehend, ist geprüft", "pending||registered|true", s.paymentState(t, forgottenOrderID)+"|"+
		s.queryText(t, "SELECT (last_checked_at IS NOT NULL)::text FROM event_payments WHERE paypal_order_id = $1", forgottenOrderID))
	s.check(t, "… Kennzeichen in der Zeile, über der Liste und auf der Event-Seite", "1|1|1", s.paymentMarks(t, eventID, unknownCaptureMark, notice))

	// 3. Nach fünf Minuten schaut der Ticker noch nicht wieder nach, nach einer Stunde schon
	checkedAgain := func(age string) string {
		s.exec(t, "UPDATE event_payments SET last_checked_at = now() - $2::text::interval WHERE paypal_order_id = $1", forgottenOrderID, age)
		s.application.RunPaymentTasks(context.Background(), s.appLogger)
		return s.queryText(t, "SELECT (last_checked_at > now() - interval '1 minute')::text FROM event_payments WHERE paypal_order_id = $1", forgottenOrderID)
	}
	s.check(t, "… geprüft nach 5 Minuten, nach 61 Minuten", "false|true", checkedAgain("5 minutes")+"|"+checkedAgain("61 minutes"))

	// 4. Im anderen Modus (Sandbox/Live) kann der Ticker nicht fragen: Das Kennzeichen bleibt
	s.exec(t, "UPDATE event_payments SET is_sandbox = false WHERE paypal_order_id = $1", forgottenOrderID)
	s.runPaymentTicker(t)
	s.check(t, "Anderer Modus: geprüft, weiter ausstehend und gekennzeichnet", "true|pending||registered|1|1|1",
		s.queryText(t, "SELECT (last_checked_at IS NOT NULL)::text FROM event_payments WHERE paypal_order_id = $1", forgottenOrderID)+"|"+
			s.paymentState(t, forgottenOrderID)+"|"+s.paymentMarks(t, eventID, unknownCaptureMark, notice))
	s.exec(t, "UPDATE event_payments SET is_sandbox = true WHERE paypal_order_id = $1", forgottenOrderID)

	// 5. PayPal kennt sie wieder: Das Kennzeichen ist weg, die Zahlung geht ihren Weg
	s.paypalFake.SetCaptureForgotten(captureID, false)
	s.runPaymentTicker(t)
	s.check(t, "PayPal kennt sie wieder: weiter ausstehend, kein Kennzeichen", "pending||registered|0|0|0",
		s.paymentState(t, forgottenOrderID)+"|"+s.paymentMarks(t, eventID, unknownCaptureMark, notice))
	s.check(t, "PayPal gibt das Geld frei", "1", boolText(s.paypalFake.CompletePendingCapture(captureID)))
	s.runPaymentTicker(t)
	s.check(t, "… bezahlt", "completed||paid", s.paymentState(t, forgottenOrderID))
}

// testPaymentUnexpectedAmount prüft eine Abbuchung über einen anderen Betrag: Die Person ist bezahlt (sonst zahlte sie ein
// zweites Mal), die Orga sieht das Kennzeichen bis zur Erstattung.
func (s *suite) testPaymentUnexpectedAmount(t *testing.T) {
	const notice = "1 Zahlung, deren Betrag in PayPal abweicht – bitte in PayPal prüfen."
	eventID := s.createEvent(t, "Betragparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "betragparty", eventID)
	usual, charged := s.newPayer(t, "BetragRichtig"), s.newPayer(t, "BetragAnders")
	s.payWithPayPal(t, usual, eventID)
	s.check(t, "Richtiger Betrag: kein Kennzeichen", "0|0|0", s.paymentMarks(t, eventID, unexpectedAmountMark, notice))

	s.paypalFake.SetCapturedAmount("15.00")
	orderID := s.payWithPayPal(t, charged, eventID)
	s.paypalFake.SetCapturedAmount("")
	s.check(t, "Anderer Betrag: trotzdem bezahlt", "completed||paid", s.paymentState(t, orderID))
	s.check(t, "… Kennzeichen in der Zeile, über der Liste und auf der Event-Seite", "1|1|1", s.paymentMarks(t, eventID, unexpectedAmountMark, notice))

	s.check(t, "Erstatten", "200", s.adminClient.postHTMX(t, "/management/events/"+eventID+"/attendees/"+charged.userID+"/refund", nil).code())
	s.check(t, "… erstattet, kein Hinweis mehr", "refunded||registered|0|0|0",
		s.paymentState(t, orderID)+"|"+s.paymentMarks(t, eventID, unexpectedAmountMark, notice))
}
