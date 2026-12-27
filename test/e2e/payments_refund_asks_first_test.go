//go:build e2e

package e2e

// Bereich „In PayPal erstattet“, Teil „Erstatten“: Bevor Respawn Geld zurückschickt, fragt es PayPal, ob von der Zahlung schon etwas
// zurückging, das noch niemandem zugeordnet ist. Sonst bekäme der Zahler es doppelt.

import (
	"bytes"
	"context"
	"log/slog"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/payments"
	"respawn/internal/paypal/paypaltest"
)

// refundUnassignedText ist die Meldung von „Erstatten“, wenn an der Zahlung amount zurückging, das niemandem zugeordnet ist.
func refundUnassignedText(amount string) string {
	return "Es wurde nichts überwiesen: In PayPal gingen von dieser Zahlung schon " + euros(amount) + " zurück, die noch keiner Person zugeordnet sind. " +
		"Trage sie zuerst in der Zahlungsliste mit „In PayPal erstattet“ ein. War das Geld für niemanden, der erstattet werden soll (z. B. ein Rabatt), " +
		"erstatte diese Person direkt in PayPal und trage sie dann ein."
}

// refundThroughRespawn klickt „Erstatten“ in der Teilnehmerliste und liefert Status und Meldung.
func (s *suite) refundThroughRespawn(t *testing.T, eventID, memberID string) response {
	t.Helper()
	return s.adminClient.postHTMX(t, "/management/events/"+eventID+"/attendees/"+memberID+"/refund", nil)
}

// refundedAtPayPal liefert, wie viel Cent von der Zahlung zur Order in PayPal zurückgingen.
func (s *suite) refundedAtPayPal(orderID string) string {
	return strconv.Itoa(s.paypalFake.RefundedCents(s.captureOfOrder(orderID)))
}

// testRefundAsksFirst prüft „Erstatten“ bei Geld, das schon in PayPal zurückging.
func (s *suite) testRefundAsksFirst(t *testing.T) {
	s.testRefundWithUnassignedMoney(t)
	s.testRefundAfterLostAnswer(t)
	s.testRefundWithUnknownAmount(t)
	s.testRefundDuringRecording(t)
}

// testRefundWithUnassignedMoney: „Erstatten“ überweist nichts, solange Geld ohne Person zurückging, egal wie wenig, und auch nicht für ein
// gelöschtes Konto. Danach geht es wieder.
func (s *suite) testRefundWithUnassignedMoney(t *testing.T) {
	eventID := s.createEvent(t, "Fragtvorher 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=25")
	requireID(t, "fragtvorher", eventID)
	first, second, gone := s.newPayer(t, "FragtEins"), s.newPayer(t, "FragtZwei"), s.newPayer(t, "FragtWeg")
	orderID := s.payTogether(t, eventID, first, map[string]payer{"FragtZwei": second, "FragtWeg": gone})
	goneShareID := s.shareIDIn(t, orderID, gone.userID)
	s.exec(t, "DELETE FROM users WHERE id = $1", gone.userID)
	const unchanged = "completed|false|FragtEins:completed:0,FragtZwei:completed:0,-:completed:0"

	refundID := s.refundOutside(t, orderID, "10.00")
	s.check(t, "10 € ohne Person: „Erstatten“ überweist nichts", "409 "+refundUnassignedText("10,00")+"|1000|"+unchanged,
		codeAndError(s.refundThroughRespawn(t, eventID, first.userID))+"|"+s.refundedAtPayPal(orderID)+"|"+s.recordedState(t, orderID))
	s.check(t, "… auch nicht für das gelöschte Konto in der Zahlungsliste", "409 "+refundUnassignedText("10,00")+"|1000|"+unchanged,
		codeAndError(s.adminClient.postHTMX(t, "/management/events/"+eventID+"/payments/shares/"+goneShareID+"/refund", nil))+"|"+s.refundedAtPayPal(orderID)+"|"+
			s.recordedState(t, orderID))
	s.paypalFake.SetRefundStatus(refundID, "PENDING")
	s.check(t, "… auch nicht, solange die Erstattung in PayPal noch läuft", "409 "+refundUnassignedText("10,00")+"|"+unchanged,
		codeAndError(s.refundThroughRespawn(t, eventID, first.userID))+"|"+s.recordedState(t, orderID))
	s.paypalFake.SetRefundStatus(refundID, "COMPLETED")

	s.record(t, orderID, second.userID, "10")
	s.check(t, "Eingetragen: „Erstatten“ geht für die anderen", "200|3500|completed|false|FragtEins:refunded:2500,FragtZwei:refunded:1000,-:completed:0",
		s.refundThroughRespawn(t, eventID, first.userID).code()+"|"+s.refundedAtPayPal(orderID)+"|"+s.recordedState(t, orderID))
	s.check(t, "… und für das gelöschte Konto", "/management/events/"+eventID+"/payments|6000|refunded",
		s.adminClient.postHTMX(t, "/management/events/"+eventID+"/payments/shares/"+goneShareID+"/refund", nil).header("HX-Redirect")+"|"+s.refundedAtPayPal(orderID)+"|"+
			s.queryText(t, "SELECT status FROM event_payments WHERE paypal_order_id = $1", orderID))

	// Eine gescheiterte Erstattung hat kein Geld bewegt und hält nichts auf
	single := s.newPayer(t, "FragtGescheitert")
	singleOrderID := s.payWithPayPal(t, single, eventID)
	s.paypalFake.SetRefundStatus(s.refundOutside(t, singleOrderID, "25.00"), "FAILED")
	s.check(t, "Gescheiterte Erstattung in PayPal: „Erstatten“ geht", "200|refunded|false|FragtGescheitert:refunded:2500",
		s.refundThroughRespawn(t, eventID, single.userID).code()+"|"+s.recordedState(t, singleOrderID))
}

// testRefundAfterLostAnswer: PayPal erstattet, aber die Antwort geht verloren. Das Geld ist weg, Respawn weiß es nicht und schickt es kein
// zweites Mal, auch nicht für jemand anderen.
func (s *suite) testRefundAfterLostAnswer(t *testing.T) {
	eventID := s.createEvent(t, "Antwortweg 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=25")
	requireID(t, "antwortweg", eventID)
	loseAnswer := func(orderID string, member payer) {
		t.Helper()
		s.paypalFake.SetRefundOutcome(paypaltest.OutcomeAnswerLost)
		s.check(t, "Antwort verloren: 503, PayPal hat erstattet", "503 PayPal ist gerade nicht erreichbar. In Respawn wurde nichts geändert – bitte versuche es gleich noch einmal.|2500",
			codeAndError(s.refundThroughRespawn(t, eventID, member.userID))+"|"+s.refundedAtPayPal(orderID))
		s.paypalFake.SetRefundOutcome(paypaltest.OutcomeCompleted)
	}

	// 1. Richtig weitergemacht: erst eintragen, dann die andere Person erstatten
	first, second := s.newPayer(t, "AntwortEins"), s.newPayer(t, "AntwortZwei")
	orderID := s.payTogether(t, eventID, first, map[string]payer{"AntwortZwei": second})
	loseAnswer(orderID, first)
	s.check(t, "Zweiter Klick und andere Person: nichts überwiesen", "409 "+refundUnassignedText("25,00")+"|409 "+refundUnassignedText("25,00")+"|2500",
		codeAndError(s.refundThroughRespawn(t, eventID, first.userID))+"|"+codeAndError(s.refundThroughRespawn(t, eventID, second.userID))+"|"+s.refundedAtPayPal(orderID))
	s.record(t, orderID, first.userID, "25")
	answer := s.refundThroughRespawn(t, eventID, second.userID)
	s.check(t, "Eingetragen, dann die andere erstattet: neues Geld, ohne Warnung", "200|0|5000|refunded|false|AntwortEins:refunded:2500,AntwortZwei:refunded:2500",
		answer.code()+"|"+has(answer.header("HX-Trigger"), "kein neues Geld")+"|"+s.refundedAtPayPal(orderID)+"|"+s.recordedState(t, orderID))

	// 2. Vertauscht: Die Orga trägt das Geld für die andere Person ein. „Erstatten“ für die erste wiederholt dann nur die alte Erstattung
	swapped, wrong := s.newPayer(t, "VertauschtEins"), s.newPayer(t, "VertauschtZwei")
	orderID = s.payTogether(t, eventID, swapped, map[string]payer{"VertauschtZwei": wrong})
	loseAnswer(orderID, swapped)
	s.record(t, orderID, wrong.userID, "25")
	answer = s.refundThroughRespawn(t, eventID, swapped.userID)
	s.check(t, "Vertauscht: Meldung sagt, dass kein neues Geld floss", "200|1|2500", answer.code()+"|"+
		has(answer.header("HX-Trigger"), "kein neues Geld")+"|"+s.refundedAtPayPal(orderID))
	s.check(t, "… und das Log auch", "1", boolText(strings.Contains(appLog.String(), `msg="paypal named a refund that it had made before, no new money went back"`)))

	// 3. Dasselbe in der Zahlungsliste bei einem gelöschten Konto
	left, gone := s.newPayer(t, "VertauschtDrei"), s.newPayer(t, "VertauschtWeg")
	orderID = s.payTogether(t, eventID, left, map[string]payer{"VertauschtWeg": gone})
	loseAnswer(orderID, gone)
	goneShareID := s.shareIDIn(t, orderID, gone.userID)
	s.record(t, orderID, left.userID, "25")
	s.exec(t, "DELETE FROM users WHERE id = $1", gone.userID)
	listPath := "/management/events/" + eventID + "/payments"
	s.check(t, "Vertauscht mit gelöschtem Konto: Meldung in der Zahlungsliste", listPath+"|1", s.adminClient.postHTMX(t, listPath+"/shares/"+goneShareID+"/refund", nil).header("HX-Redirect")+"|"+
		has(s.adminClient.get(t, listPath).Body, "kein neues Geld"))
}

// testRefundWithUnknownAmount: PayPal meldet eine teilweise Erstattung ohne Betrag. „Erstatten“ überweist dann nichts, außer Respawn hat
// selbst schon etwas erstattet und kennt den Grund. Sagt PayPal nichts zu der Zahlung, geht ebenso nichts hinaus.
func (s *suite) testRefundWithUnknownAmount(t *testing.T) {
	eventID := s.createEvent(t, "Betragunbekannt 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=25")
	requireID(t, "betragunbekannt", eventID)
	numericEventID, _ := strconv.ParseInt(eventID, 10, 64)
	first, second := s.newPayer(t, "UnbekanntEins"), s.newPayer(t, "UnbekanntZwei")
	orderID := s.payTogether(t, eventID, first, map[string]payer{"UnbekanntZwei": second})

	s.refundOutside(t, orderID, "10.00")
	s.paypalFake.SetOrderUnavailable(orderID, true)
	s.check(t, "Betrag unbekannt: nichts überwiesen", "409 Es wurde nichts überwiesen: PayPal meldet, dass von dieser Zahlung schon ein Teil erstattet wurde, nennt aber keinen Betrag. "+
		"Versuche es später noch einmal. Bleibt es dabei, erstatte die Zahlung in PayPal ganz und trage sie in der Zahlungsliste mit „In PayPal erstattet“ ein.|1000",
		codeAndError(s.refundThroughRespawn(t, eventID, first.userID))+"|"+s.refundedAtPayPal(orderID))
	s.paypalFake.SetOrderUnavailable(orderID, false)
	s.record(t, orderID, first.userID, "10")

	// Respawn hat selbst erstattet: Das erklärt den Status, es geht weiter
	third, fourth, fifth := s.newPayer(t, "UnbekanntDrei"), s.newPayer(t, "UnbekanntVier"), s.newPayer(t, "UnbekanntFuenf")
	orderID = s.payTogether(t, eventID, third, map[string]payer{"UnbekanntVier": fourth, "UnbekanntFuenf": fifth})
	s.check(t, "Eine Person über Respawn erstattet", "200", s.refundThroughRespawn(t, eventID, third.userID).code())
	s.paypalFake.SetOrderUnavailable(orderID, true)
	var serviceLog bytes.Buffer
	service := s.ownPaymentService(t, slog.New(slog.NewTextHandler(&serviceLog, nil)))
	fourthID, _ := strconv.ParseInt(fourth.userID, 10, 64)
	_, err := service.Refund(context.Background(), s.actorOf(t, fourthID), numericEventID, fourthID)
	s.check(t, "… die nächste geht, mit Warnung im Log", "ok|1|5000", outcomeOf(err)+"|"+
		has(serviceLog.String(), `level=WARN msg="refunding although paypal does not say how much went back"`)+"|"+s.refundedAtPayPal(orderID))
	s.paypalFake.SetOrderUnavailable(orderID, false)

	// PayPal weist die Fragen nach der Zahlung ab, nähme die Erstattung aber an
	captureID := s.captureOfOrder(orderID)
	s.paypalFake.SetOrderRejected(orderID, true)
	s.paypalFake.SetCaptureForgotten(captureID, true)
	const refused = "409 PayPal hat die Erstattung abgelehnt. Es wurde nichts geändert – bitte prüfe die Zahlung bei PayPal."
	s.check(t, "Ohne Antwort zur Zahlung: nichts überwiesen", refused+"|5000", codeAndError(s.refundThroughRespawn(t, eventID, fifth.userID))+"|"+s.refundedAtPayPal(orderID))
	s.paypalFake.SetOrderRejected(orderID, false)
	s.paypalFake.SetCaptureForgotten(captureID, false)

	// PayPal kennt die Zahlung nicht
	s.exec(t, "UPDATE event_payments SET paypal_order_id = paypal_order_id || 'X', paypal_capture_id = paypal_capture_id || 'X' WHERE paypal_order_id = $1", orderID)
	s.check(t, "PayPal kennt die Zahlung nicht: abgelehnt wie bisher", refused,
		codeAndError(s.refundThroughRespawn(t, eventID, fifth.userID)))

	// PayPal nicht erreichbar: Es kommt gar nicht erst zur Erstattung
	single := s.newPayer(t, "UnbekanntAusfall")
	singleOrderID := s.payWithPayPal(t, single, eventID)
	s.paypalFake.SetUnavailable(true)
	unavailable := s.refundThroughRespawn(t, eventID, single.userID)
	s.paypalFake.SetUnavailable(false)
	s.check(t, "PayPal nicht erreichbar: nichts überwiesen, letzter Fehler gemerkt", "503|0|completed|false|UnbekanntAusfall:completed:0|1", unavailable.code()+"|"+
		s.refundedAtPayPal(singleOrderID)+"|"+s.recordedState(t, singleOrderID)+"|"+boolText(s.lastPayPalError(t) != ""))
}

// testRefundDuringRecording: Während „Erstatten“ auf die Zahlung wartet, trägt jemand das Geld ein. Verglichen wird erst danach.
func (s *suite) testRefundDuringRecording(t *testing.T) {
	eventID := s.createEvent(t, "Eintragzugleich 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=25")
	requireID(t, "eintragzugleich", eventID)
	numericEventID, _ := strconv.ParseInt(eventID, 10, 64)
	recorder := s.lockUser(t, "ZugleichOrga")
	service, actor := s.ownPaymentService(t, s.appLogger), s.actorOf(t, recorder)
	refund := func(memberID int64) lockSide {
		return lockSide{"Erstatten", func(ctx context.Context) string {
			_, err := service.Refund(ctx, actor, numericEventID, memberID)
			return outcomeOf(err)
		}}
	}
	for _, testCase := range []struct {
		name         string
		isSamePerson bool
		want         string
	}{
		{"ZugleichAndere", false, "ok|ok|5000|refunded|false|ZugleichAndereA:refunded:2500,ZugleichAndereB:refunded:2500"},
		{"ZugleichSelbe", true, "ok|" + payments.ErrNothingToRefund.Error() + "|2500|completed|false|ZugleichSelbeA:refunded:2500,ZugleichSelbeB:completed:0"},
	} {
		first, second := s.newPayer(t, testCase.name+"A"), s.newPayer(t, testCase.name+"B")
		orderID := s.payTogether(t, eventID, first, map[string]payer{testCase.name + "B": second})
		s.refundOutside(t, orderID, "25.00")
		firstID, _ := strconv.ParseInt(first.userID, 10, 64)
		refundedID, _ := strconv.ParseInt(second.userID, 10, 64)
		if testCase.isSamePerson {
			refundedID = firstID
		}
		recorded, refunded := s.crossLocks(t, heldPayment(orderID), s.recordSide(t, orderID, firstID, recorder, 2500), refund(refundedID))
		s.check(t, "Eintragen und Erstatten zugleich: "+testCase.name, testCase.want, recorded+"|"+refunded+"|"+s.refundedAtPayPal(orderID)+"|"+s.recordedState(t, orderID))
	}
}
