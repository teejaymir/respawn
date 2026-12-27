//go:build e2e

package e2e

// Bereich „Zahlungen“, Teil verlorene Abbuchungen (Issue #233): PayPal hat Geld bewegt, und Respawn weiß es nicht. Entweder
// wurde die Abbuchung direkt in PayPal erstattet, bevor Respawn sie kannte, oder sie gelang erst, als Respawn die Zahlung schon
// abgesagt hatte („nicht abgebucht“). In beiden Fällen steht am Ende in Respawn, was PayPal hat, und die Orga sieht, was zu tun ist.

import (
	"context"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/database"
	"respawn/internal/payments"
	"respawn/internal/paypal/paypaltest"
)

// refundAmountWarning steht zusätzlich in der Rückfrage der Knöpfe „Erstatten“, wenn der Betrag in PayPal abweicht.
const refundAmountWarning = " Achtung: Der Betrag dieser Zahlung weicht in PayPal ab. Prüfe dort zuerst, ob schon etwas erstattet wurde."

// captureOfOrder liefert die Capture-ID des Fakes zur Order, "" ohne Abbuchung.
func (s *suite) captureOfOrder(orderID string) string {
	for _, capture := range s.paypalFake.Captures() {
		if capture.OrderID == orderID {
			return capture.ID
		}
	}
	return ""
}

// lostCaptureState liefert paymentState, dazu ob die Zahlung die Capture-ID des Fakes trägt und ob ihr Betrag abweicht.
func (s *suite) lostCaptureState(t *testing.T, orderID string) string {
	t.Helper()
	return s.paymentState(t, orderID) + "|" + s.queryText(t, `
		SELECT (COALESCE(paypal_capture_id, '') = $2 AND $2 <> '')::text || '|' || has_unexpected_amount::text
		FROM event_payments WHERE paypal_order_id = $1`, orderID, s.captureOfOrder(orderID))
}

// chargeUnrecorded bucht die Zahlung des Mitglieds ab, ohne dass Respawn es weiß, und liefert Order und Rückweg.
func (s *suite) chargeUnrecorded(t *testing.T, member payer, eventID string) (orderID, returnPath string) {
	t.Helper()
	orderID = s.payWithPayPal(t, member, eventID)
	s.check(t, "Abgebucht und gespeichert", "completed||paid", s.paymentState(t, orderID))
	s.forgetCommit(t, orderID, member)
	member.client.get(t, "/events/"+eventID) // zeigt und verbraucht die Meldung der ersten Rückkehr
	return orderID, "/events/" + eventID + "/payment/return?token=" + orderID
}

// runTickerFor lässt den Ticker der App eine Runde nur für die genannten Orders laufen.
func (s *suite) runTickerFor(t *testing.T, orderIDs ...string) {
	t.Helper()
	s.leaveOnlyForTicker(t, orderIDs...)
	s.application.RunPaymentTasks(context.Background(), s.appLogger)
}

// lostRefund ist eine Erstattung direkt in PayPal, von der Respawn vor der Abbuchung erfährt.
type lostRefund struct {
	captureStatus string // Status der Abbuchung in PayPal
	wantState     string // Ergebnis von lostCaptureState
	wantFlash     string // Meldung am Rückweg
}

// testPaymentRefundedUnrecorded prüft Abbuchungen, die in PayPal ganz oder teilweise erstattet wurden, bevor Respawn sie kannte: am
// Rückweg, im Ticker und nach „PayPal prüft noch“.
func (s *suite) testPaymentRefundedUnrecorded(t *testing.T) {
	fullEventID := s.createEvent(t, "Erstattetparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	partEventID := s.createEvent(t, "Teilerstattetparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "erstattetparty", fullEventID)
	requireID(t, "teilerstattetparty", partEventID)
	full := lostRefund{"REFUNDED", "refunded||registered|true|false", "Diese Zahlung wurde erstattet."}
	part := lostRefund{"PARTIALLY_REFUNDED", "completed||paid|true|true", "ist eingegangen"}

	refundedMember := s.checkLostRefund(t, fullEventID, "Ganz", full)
	partMember := s.checkLostRefund(t, partEventID, "Teil", part)

	// 1. Was die Orga sieht: die ganze Erstattung als erstattet, die teilweise mit Kennzeichen
	const notice = "3 Zahlungen, deren Betrag in PayPal abweicht – bitte in PayPal prüfen."
	s.check(t, "Ganz erstattet: kein Kennzeichen, drei Personen als erstattet gezählt", "0|0|0|1",
		s.paymentMarks(t, fullEventID, unexpectedAmountMark, "deren Betrag in PayPal abweicht")+"|"+
			has(s.orgaClient.get(t, "/management/events/"+fullEventID+"/payments").Body, "<dt>Erstattet (Personen)</dt><dd>3 · 30,00\u00a0€</dd>"))
	s.check(t, "Teilweise erstattet: Kennzeichen in der Zeile, über der Liste und auf der Event-Seite", "1|1|1",
		s.paymentMarks(t, partEventID, unexpectedAmountMark, notice))

	// 2. Eine Erstattung, die Respawn nicht selbst gemacht hat, hat weder Refund-ID noch Zeit noch Person
	s.check(t, "Ganz erstattet: ohne Refund-ID, Zeit und Person", "3", s.queryText(t, `SELECT count(*) FROM event_payment_shares
		WHERE event_id = $1 AND status = 'refunded' AND paypal_refund_id IS NULL AND refunded_at IS NULL AND refunded_by_user_id IS NULL`, fullEventID))
	s.check(t, "… mit dem ganzen Betrag je Person", "3", s.queryText(t, `SELECT count(*) FROM event_payment_shares
		WHERE event_id = $1 AND status = 'refunded' AND refunded_cents = amount_cents`, fullEventID))
	_, err := s.db.Exec(context.Background(), "UPDATE event_payment_shares SET refunded_by_user_id = $2 WHERE event_id = $1 AND status = 'refunded'",
		fullEventID, refundedMember.userID)
	s.check(t, "Erstattet mit Person, aber ohne Zeit und Refund-ID: die Datenbank lehnt ab", "event_payment_shares_refunded_check",
		database.ViolatedConstraintName(err))

	// 3. Wer erstattet wurde, kann neu bezahlen
	_, newOrderID := s.startPayment(t, refundedMember, fullEventID)
	refundedMember.client.get(t, s.approveAtPayPal(t, refundedMember, newOrderID))
	s.check(t, "Nach der Erstattung neu bezahlt", "completed||paid|true|false", s.lostCaptureState(t, newOrderID))

	// 4. Die Rückfrage in der Teilnehmerliste warnt nur bei abweichendem Betrag
	confirmOf := func(pagePath, buttonPath string) string {
		_, button, _ := strings.Cut(s.adminClient.get(t, pagePath).Body, buttonPath)
		button, _, _ = strings.Cut(button, "</button>")
		return has(button, "per PayPal") + "|" + has(button, refundAmountWarning)
	}
	s.check(t, "Teilnehmerliste, Betrag weicht ab: Rückfrage warnt", "1|1",
		confirmOf("/management/events/"+partEventID, "/attendees/"+partMember.userID+"/refund"))
	s.check(t, "… Betrag stimmt: ohne Warnung", "1|0",
		confirmOf("/management/events/"+fullEventID, "/attendees/"+refundedMember.userID+"/refund"))

	// 5. Ebenso in der Zahlungsliste, dort für Personen ohne Konto
	shareIDOf := func(member payer) string {
		return s.queryText(t, "SELECT id FROM event_payment_shares WHERE user_id = $1 AND status = 'completed'", member.userID)
	}
	partShareID, usualShareID := shareIDOf(partMember), shareIDOf(refundedMember)
	s.exec(t, "DELETE FROM users WHERE id IN ($1, $2)", partMember.userID, refundedMember.userID)
	s.check(t, "Zahlungsliste, Betrag weicht ab: Rückfrage warnt", "1|1",
		confirmOf("/management/events/"+partEventID+"/payments", "/payments/shares/"+partShareID+"/refund"))
	s.check(t, "… Betrag stimmt: ohne Warnung", "1|0",
		confirmOf("/management/events/"+fullEventID+"/payments", "/payments/shares/"+usualShareID+"/refund"))
}

// checkLostRefund prüft eine Erstattung auf allen drei Wegen im Event und liefert die Person des ersten. label unterscheidet die Konten.
func (s *suite) checkLostRefund(t *testing.T, eventID, label string, refund lostRefund) payer {
	t.Helper()
	// 1. Der Rückweg findet die erstattete Abbuchung
	returning := s.newPayer(t, "Verloren"+label+"Rueckweg")
	orderID, returnPath := s.chargeUnrecorded(t, returning, eventID)
	s.check(t, refund.captureStatus+" in PayPal", "1", boolText(s.paypalFake.SetCaptureStatus(s.captureOfOrder(orderID), refund.captureStatus)))
	s.check(t, refund.captureStatus+" am Rückweg: zurück zum Event", "303 /events/"+eventID, returning.client.get(t, returnPath).codeAndRedirect())
	s.check(t, "… gespeichert", refund.wantState, s.lostCaptureState(t, orderID))
	s.check(t, "… Meldung", "1", has(returning.client.get(t, "/events/"+eventID).Body, refund.wantFlash))

	// 2. Der Ticker findet sie
	absent := s.newPayer(t, "Verloren"+label+"Ticker")
	orderID, _ = s.chargeUnrecorded(t, absent, eventID)
	s.paypalFake.SetCaptureStatus(s.captureOfOrder(orderID), refund.captureStatus)
	s.runTickerFor(t, orderID)
	s.check(t, refund.captureStatus+" im Ticker: gespeichert", refund.wantState, s.lostCaptureState(t, orderID))

	// 3. PayPal prüfte noch, als Respawn die Abbuchung speicherte
	pending := s.newPayer(t, "Verloren"+label+"Prueft")
	s.paypalFake.SetCaptureOutcome(paypaltest.OutcomePending)
	orderID = s.payWithPayPal(t, pending, eventID)
	s.paypalFake.SetCaptureOutcome(paypaltest.OutcomeCompleted)
	s.check(t, "PayPal prüft noch", "pending||registered|true|false", s.lostCaptureState(t, orderID))
	s.paypalFake.SetCaptureStatus(s.captureOfOrder(orderID), refund.captureStatus)
	s.runTickerFor(t, orderID)
	s.check(t, refund.captureStatus+" nach der Prüfung: gespeichert", refund.wantState, s.lostCaptureState(t, orderID))
	return returning
}

// testPaymentRefundedUnrecordedPeople prüft dieselben Erstattungen bei einer Zahlung für zwei Personen, und wem Respawn davon erzählt:
// Die ganze Erstattung meldet es niemandem, die teilweise wie jede bezahlte Zahlung.
func (s *suite) testPaymentRefundedUnrecordedPeople(t *testing.T) {
	eventID := s.createEvent(t, "Paarverlorenparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "paarverlorenparty", eventID)
	numericEventID, _ := strconv.ParseInt(eventID, 10, 64)
	var reportedKinds []string
	service := s.ownPaymentService(t, s.appLogger)
	service.PaymentChanged.Add(func(_ context.Context, change payments.PaymentChange) error {
		reportedKinds = append(reportedKinds, change.Kind+":"+strconv.Itoa(len(change.AttendeeUserIDs)))
		return nil
	})
	for _, testCase := range []struct{ label, captureStatus, shareStatus, attendeeStatus, reported string }{
		{"PaarGanz", "REFUNDED", "refunded", "registered", ""},
		{"PaarTeil", "PARTIALLY_REFUNDED", "completed", "paid", "completed:2"},
	} {
		buyerName, otherName := testCase.label+"A", testCase.label+"B"
		buyer, other := s.newPayer(t, buyerName), s.newPayer(t, otherName)
		s.attend(t, buyer, eventID)
		s.attend(t, other, eventID)
		_, orderID := s.startPaymentWithForm(t, buyer, eventID, formValues("is_self_included", "true", "nickname", otherName))
		buyer.client.get(t, s.approveAtPayPal(t, buyer, orderID))
		s.forgetCommit(t, orderID, buyer)
		s.addAttendee(t, eventID, other.userID, "registered")
		s.paypalFake.SetCaptureStatus(s.captureOfOrder(orderID), testCase.captureStatus)

		reportedKinds = nil
		_, err := service.CompleteReturn(context.Background(), numericEventID, orderID)
		s.check(t, testCase.captureStatus+" für zwei Personen", "ok", outcomeOf(err))
		s.check(t, "… beide Anteile und Anmeldungen", buyerName+":"+testCase.shareStatus+":,"+otherName+":"+testCase.shareStatus+":|"+
			buyerName+"="+testCase.attendeeStatus+","+otherName+"="+testCase.attendeeStatus,
			s.sharesOfOrder(t, orderID)+"|"+s.attendeeStatuses(t, eventID, buyerName, otherName))
		s.check(t, "… gemeldet", testCase.reported, strings.Join(reportedKinds, ","))
	}
}

// testPaymentPartlyRefundedSecondCharge prüft eine teilweise erstattete Abbuchung, wenn die Anmeldung inzwischen mit einer anderen Zahlung
// bezahlt ist: Sie zählt nicht als zweite Bezahlung, sondern bleibt als eingezogenes Geld sichtbar.
func (s *suite) testPaymentPartlyRefundedSecondCharge(t *testing.T) {
	eventID := s.createEvent(t, "Teildoppeltparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "teildoppeltparty", eventID)
	member := s.newPayer(t, "VerlorenTeilDoppelt")
	firstOrderID, _ := s.chargeUnrecorded(t, member, eventID)
	secondOrderID := s.payWithPayPal(t, member, eventID)
	s.check(t, "Zweite Zahlung verbucht", "completed||paid", s.paymentState(t, secondOrderID))
	s.paypalFake.SetCaptureStatus(s.captureOfOrder(firstOrderID), "PARTIALLY_REFUNDED")

	s.leaveOnlyForTicker(t, firstOrderID)
	round := s.runOwnTicker(t)
	s.check(t, "Erste teilweise erstattet: Geld eingezogen, die zweite bleibt bezahlt",
		"ok|expired||paid|true|false|completed||paid|true|false",
		round.outcome+"|"+s.lostCaptureState(t, firstOrderID)+"|"+s.lostCaptureState(t, secondOrderID))
	s.check(t, "… im Log als einziger Fehler, niemand bekommt eine Mail", "1|1|0",
		has(round.log, `level=ERROR msg="paypal took the money of a second payment of one registration`)+"|"+
			strconv.Itoa(strings.Count(round.log, "level=ERROR"))+"|"+strconv.Itoa(round.reportedCount))
	s.check(t, "… die Orga sieht es in der Zeile, über der Liste und auf der Event-Seite", "1|1|1", s.strandedMarks(t, eventID, "1 Zahlung wurde"))
}

// ---------- Abbuchung gelingt erst nach der Absage ----------

const (
	// lateCaptureFlash ist die Meldung am Rückweg, wenn PayPal Geld hat, das Respawn nicht mehr annimmt.
	lateCaptureFlash = "PayPal hat das Geld eingezogen, obwohl die Zahlung nicht mehr angenommen werden konnte. Bitte melde dich bei der Orga, sie erstattet es."
	// lateCaptureLogLine steht für jede späte Abbuchung einmal im Log.
	lateCaptureLogLine = `level=ERROR msg="paypal captured a payment that respawn had already given up – refund it at PayPal"`
)

// strandedMarks zählt, wo die Orga eingezogenes Geld sieht, das zu erstatten ist: "Zeile der Liste|Hinweis über der Liste|Hinweis auf
// der Event-Seite". noticeStart ist der Anfang des Hinweises mit der Zahl der Zahlungen.
func (s *suite) strandedMarks(t *testing.T, eventID, noticeStart string) string {
	t.Helper()
	notice := noticeStart + " eingezogen, obwohl Respawn sie nicht annehmen konnte – in der Zahlungsliste mit „Geld eingezogen“ markiert. Bitte in PayPal erstatten und danach in der Liste mit „In PayPal erstattet“ eintragen"
	list := s.orgaClient.get(t, "/management/events/"+eventID+"/payments").Body
	return has(list, "Geld eingezogen, bitte in PayPal erstatten</span>") + "|" + has(list, notice) + "|" +
		has(s.orgaClient.get(t, "/management/events/"+eventID).Body, notice)
}

// ownTickerRound ist das Ergebnis einer Runde des Tickers in einem eigenen Dienst.
type ownTickerRound struct {
	log           string
	outcome       string // "ok" oder der Fehler der Runde
	reportedCount int    // gemeldete Änderungen an Zahlungen (Mails)
}

// runOwnTicker lässt den Ticker eine Runde in einem eigenen Dienst mit eigenem Log laufen: Eine späte Abbuchung ist ein Fehler im Log, in
// der App ließe das den ganzen Lauf scheitern. Vorher leaveOnlyForTicker, sonst schließt er fremde offene Zahlungen ab, ohne dass
// jemand davon erfährt.
func (s *suite) runOwnTicker(t *testing.T) ownTickerRound {
	t.Helper()
	ownLog, round := &lockedBuffer{}, ownTickerRound{}
	service := s.ownPaymentService(t, slog.New(slog.NewTextHandler(ownLog, nil)))
	service.PaymentChanged.Add(func(context.Context, payments.PaymentChange) error { round.reportedCount++; return nil })
	_, err := service.RunOpenPaymentChecks(context.Background())
	round.log, round.outcome = ownLog.String(), outcomeOf(err)
	return round
}

// startHangingCapture meldet die Person an und lässt sie zahlen; die Abbuchung bekommt keine Antwort. Die Zahlung bleibt offen, und
// der Fake kann sie mit FinishLateCapture nachholen. form nennt weitere Personen, nil = nur sie selbst.
func (s *suite) startHangingCapture(t *testing.T, member payer, eventID string, form url.Values) (orderID, returnPath string) {
	t.Helper()
	s.attend(t, member, eventID)
	_, orderID = s.startPaymentWithForm(t, member, eventID, form)
	returnPath = s.approveAtPayPal(t, member, orderID)
	s.paypalFake.SetCaptureOutcome(paypaltest.OutcomeUnavailable)
	answer := member.client.get(t, returnPath).codeAndRedirect()
	s.paypalFake.SetCaptureOutcome(paypaltest.OutcomeCompleted)
	s.check(t, "Abbuchung ohne Antwort: zurück zum Event, nichts bei PayPal", "303 /events/"+eventID+"|0", answer+"|"+strconv.Itoa(s.capturesOfOrder(orderID)))
	return orderID, returnPath
}

// removeNotCaptured löscht die nicht abgebuchten Zahlungen des Events, damit keine spätere Runde des Tickers sie noch einmal ansieht.
func (s *suite) removeNotCaptured(t *testing.T, eventID string) {
	t.Helper()
	s.exec(t, "DELETE FROM event_payments WHERE event_id = $1 AND status = 'not_captured'", eventID)
}

// testPaymentLateCapture geht eine späte Abbuchung Schritt für Schritt durch: bestätigt, Abbuchung ohne Antwort, Event voll, Ticker sagt
// ab, dann gelingt die Abbuchung doch.
func (s *suite) testPaymentLateCapture(t *testing.T) {
	eventID := s.createEvent(t, "Spätparty 2030", "max_participants=1&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "spätparty", eventID)
	late, lastSeat := s.newPayer(t, "SpaetAbgebucht"), s.newPayer(t, "SpaetLetzter")
	orderID, returnPath := s.startHangingCapture(t, late, eventID, nil)
	s.check(t, "Abbuchung ohne Antwort: Zahlung bleibt offen", "created||registered", s.paymentState(t, orderID))

	// 1. Das Event wird voll, der Ticker sagt die Zahlung ab
	s.addAttendee(t, eventID, lastSeat.userID, "paid")
	s.runTickerFor(t, orderID)
	s.check(t, "Event voll: nicht abgebucht", "not_captured|event_full|registered|0",
		s.paymentState(t, orderID)+"|"+strconv.Itoa(s.capturesOfOrder(orderID)))

	// 2. Jetzt führt PayPal die erste Abbuchung aus. Nach fünf Minuten sieht der Ticker noch nicht nach
	s.check(t, "Abbuchung gelingt nachträglich, genau einmal", "1|0|1", boolText(s.paypalFake.FinishLateCapture(orderID))+"|"+
		boolText(s.paypalFake.FinishLateCapture(orderID))+"|"+strconv.Itoa(s.capturesOfOrder(orderID)))
	s.leaveOnlyForTicker(t)
	s.exec(t, "UPDATE event_payments SET last_checked_at = now() - interval '5 minutes' WHERE paypal_order_id = $1", orderID)
	lookups := s.lookupsOfOrder(orderID)
	round := s.runOwnTicker(t)
	s.check(t, "Nach fünf Minuten: noch kein Blick", "ok|not_captured|event_full|registered|"+lookups,
		round.outcome+"|"+s.paymentState(t, orderID)+"|"+s.lookupsOfOrder(orderID))

	// 3. Nach elf Minuten findet er das Geld: zum Erstatten markiert, die Person bleibt, wie sie ist
	s.leaveOnlyForTicker(t, orderID)
	round = s.runOwnTicker(t)
	s.check(t, "Nach elf Minuten: aufgegeben mit Capture-ID, Anmeldung unverändert", "ok|expired||registered|true|false",
		round.outcome+"|"+s.lostCaptureState(t, orderID))
	s.check(t, "… niemand bekommt eine Mail", "0", strconv.Itoa(round.reportedCount))
	paymentID := s.queryText(t, "SELECT id FROM event_payments WHERE paypal_order_id = $1", orderID)
	s.check(t, "… genau eine Fehlerzeile mit allem, was die Orga braucht", "1|1",
		has(round.log, lateCaptureLogLine+" payment="+paymentID+" event="+eventID+" payer="+late.userID+" reason=event_full capture="+s.captureOfOrder(orderID)+"\n")+
			"|"+strconv.Itoa(strings.Count(round.log, "level=ERROR")))
	s.check(t, "… die Orga sieht es in der Zeile, über der Liste und auf der Event-Seite", "1|1|1", s.strandedMarks(t, eventID, "1 Zahlung wurde"))
	late.client.get(t, "/events/"+eventID) // zeigt und verbraucht die erste Meldung
	s.check(t, "… Rückweg", "303 /events/"+eventID, late.client.get(t, returnPath).codeAndRedirect())
	s.check(t, "… die Person soll sich bei der Orga melden", "1", has(late.client.get(t, "/events/"+eventID).Body, lateCaptureFlash))

	// 4. Damit ist die Zahlung entschieden, niemand fragt mehr nach ihr
	lookups = s.lookupsOfOrder(orderID)
	s.leaveOnlyForTicker(t, orderID)
	round = s.runOwnTicker(t)
	s.check(t, "Nächste Runde: kein Blick mehr", "0|"+lookups, has(round.log, "level=ERROR")+"|"+s.lookupsOfOrder(orderID))
}

// testPaymentLateCaptureStates prüft je Stand der späten Abbuchung, ob Respawn sie markiert: nur, wenn PayPal Geld hat.
func (s *suite) testPaymentLateCaptureStates(t *testing.T) {
	eventID := s.createEvent(t, "Spätstandparty 2030", "max_participants=1&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "spätstandparty", eventID)
	const stranded, refused = "expired||registered|true|false", "not_captured|event_full|registered"
	const unchanged = refused + "|false|false"
	testCases := []struct{ label, captureStatus, wantState string }{
		{"Eingezogen", "COMPLETED", stranded},
		{"Prueft", "PENDING", stranded},
		{"Teilerstattet", "PARTIALLY_REFUNDED", stranded},
		{"Abgelehnt", "DECLINED", unchanged},
		{"Erstattet", "REFUNDED", unchanged},
		{"Nie", "", unchanged}, // PayPal führt die Abbuchung nie aus
	}
	orderIDs := make([]string, len(testCases))
	for i, testCase := range testCases {
		orderIDs[i], _ = s.startHangingCapture(t, s.newPayer(t, "Spaetstand"+testCase.label), eventID, nil)
	}
	otherModeOrderID, _ := s.startHangingCapture(t, s.newPayer(t, "SpaetstandModus"), eventID, nil)
	s.addAttendee(t, eventID, s.newPayer(t, "SpaetstandLetzter").userID, "paid")
	s.runTickerFor(t, append([]string{otherModeOrderID}, orderIDs...)...)
	for i, testCase := range testCases {
		s.check(t, testCase.label+": nicht abgebucht", unchanged, s.lostCaptureState(t, orderIDs[i]))
		if testCase.captureStatus != "" {
			s.check(t, testCase.label+": PayPal bucht nachträglich ab", "1|1", boolText(s.paypalFake.FinishLateCapture(orderIDs[i]))+"|"+
				boolText(s.paypalFake.SetCaptureStatus(s.captureOfOrder(orderIDs[i]), testCase.captureStatus)))
		}
	}
	s.check(t, "Anderer Modus: PayPal bucht nachträglich ab", "1", boolText(s.paypalFake.FinishLateCapture(otherModeOrderID)))
	s.exec(t, "UPDATE event_payments SET is_sandbox = false WHERE paypal_order_id = $1", otherModeOrderID)

	lookups := s.lookupsOfOrder(otherModeOrderID)
	s.leaveOnlyForTicker(t, append([]string{otherModeOrderID}, orderIDs...)...)
	round := s.runOwnTicker(t)
	for i, testCase := range testCases {
		s.check(t, testCase.label+": Stand nach dem Blick", testCase.wantState+"|true", s.lostCaptureState(t, orderIDs[i])+"|"+
			s.queryText(t, "SELECT (last_checked_at > now() - interval '1 minute')::text FROM event_payments WHERE paypal_order_id = $1", orderIDs[i]))
	}
	s.check(t, "Anderer Modus: PayPal wird nicht gefragt", refused+"|"+lookups,
		s.paymentState(t, otherModeOrderID)+"|"+s.lookupsOfOrder(otherModeOrderID))
	s.check(t, "Drei späte Abbuchungen: drei Fehlerzeilen, Hinweise in der Mehrzahl", "ok|3|3|1|1|1", round.outcome+"|"+
		strconv.Itoa(strings.Count(round.log, lateCaptureLogLine))+"|"+strconv.Itoa(strings.Count(round.log, "level=ERROR"))+"|"+
		s.strandedMarks(t, eventID, "3 Zahlungen wurden"))
	s.removeNotCaptured(t, eventID)
}

// testPaymentLateCaptureOthers prüft späte Abbuchungen, wenn mehrere Personen beteiligt sind oder inzwischen anders bezahlt ist.
func (s *suite) testPaymentLateCaptureOthers(t *testing.T) {
	eventID := s.createEvent(t, "Spätpaarparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "spätpaarparty", eventID)

	// 1. Zwei Personen, eine ist nicht mehr angemeldet: Nur ihr Anteil nennt den Grund, abgesagt werden beide
	buyer, gone := s.newPayer(t, "SpaetpaarA"), s.newPayer(t, "SpaetpaarB")
	s.attend(t, gone, eventID)
	pairOrderID, _ := s.startHangingCapture(t, buyer, eventID, formValues("is_self_included", "true", "nickname", "SpaetpaarB"))
	s.exec(t, "DELETE FROM event_attendees WHERE event_id = $1 AND user_id = $2", eventID, gone.userID)

	// 2. Eine Person bezahlt mit einer zweiten Zahlung, während die erste hängt
	twice := s.newPayer(t, "SpaetpaarZweimal")
	firstOrderID, _ := s.startHangingCapture(t, twice, eventID, nil)
	_, secondOrderID := s.startPayment(t, twice, eventID)
	twice.client.get(t, s.approveAtPayPal(t, twice, secondOrderID))
	s.runTickerFor(t, pairOrderID, firstOrderID)
	s.check(t, "Nicht abgebucht: abgemeldet bzw. schon bezahlt",
		"SpaetpaarA:not_captured:,SpaetpaarB:not_captured:not_registered|not_captured|already_paid|paid",
		s.sharesOfOrder(t, pairOrderID)+"|"+s.paymentState(t, firstOrderID))

	s.check(t, "PayPal bucht beide nachträglich ab", "1|1",
		boolText(s.paypalFake.FinishLateCapture(pairOrderID))+"|"+boolText(s.paypalFake.FinishLateCapture(firstOrderID)))
	s.leaveOnlyForTicker(t, pairOrderID, firstOrderID)
	round := s.runOwnTicker(t)
	s.check(t, "Zwei Personen: beide Anteile aufgegeben, Anmeldungen unverändert",
		"ok|SpaetpaarA:expired:,SpaetpaarB:expired:|SpaetpaarA=registered,SpaetpaarB=-",
		round.outcome+"|"+s.sharesOfOrder(t, pairOrderID)+"|"+s.attendeeStatuses(t, eventID, "SpaetpaarA", "SpaetpaarB"))
	s.check(t, "Zweite Zahlung: die späte erste ist markiert, die zweite bleibt bezahlt",
		"expired||paid|true|false|completed||paid|true|false", s.lostCaptureState(t, firstOrderID)+"|"+s.lostCaptureState(t, secondOrderID))
}

// testPaymentLateCaptureEnd prüft, wann das Nachsehen endet: mit dem ersten Blick, der mindestens 24 Stunden nach der Absage liegt, auch
// wenn PayPal die Order nie beantwortet. Bis dahin hält eine solche Order die anderen nicht auf.
func (s *suite) testPaymentLateCaptureEnd(t *testing.T) {
	eventID := s.createEvent(t, "Spätendeparty 2030", "max_participants=1&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "spätendeparty", eventID)
	quietOrderID, _ := s.startHangingCapture(t, s.newPayer(t, "SpaetendeStill"), eventID, nil)
	brokenOrderID, _ := s.startHangingCapture(t, s.newPayer(t, "SpaetendeGestoert"), eventID, nil)
	nextOrderID, _ := s.startHangingCapture(t, s.newPayer(t, "SpaetendeNaechste"), eventID, nil)
	s.addAttendee(t, eventID, s.newPayer(t, "SpaetendeLetzter").userID, "paid")
	s.runTickerFor(t, quietOrderID, brokenOrderID, nextOrderID)
	// asked lässt eine Runde laufen, in der nur die Order fällig sein kann, und liefert, ob der Ticker nach ihr gefragt hat. Die Absage
	// ist 25 Stunden her, der letzte Blick lastCheck
	asked := func(orderID, lastCheck string) string {
		s.leaveOnlyForTicker(t)
		s.exec(t, `UPDATE event_payments SET updated_at = now() - interval '25 hours', last_checked_at = now() - $2::text::interval
			WHERE paypal_order_id = $1`, orderID, lastCheck)
		lookups := s.lookupsOfOrder(orderID)
		s.runOwnTicker(t)
		return boolText(s.lookupsOfOrder(orderID) != lookups)
	}

	// 1. Der letzte Blick lag 23 Stunden nach der Absage, dann einer nach 24 Stunden und 49 Minuten
	s.check(t, "Letzter Blick vor Ablauf der 24 Stunden: noch einer, danach keiner mehr", "1|0",
		asked(quietOrderID, "2 hours")+"|"+asked(quietOrderID, "11 minutes"))

	// 2. PayPal beantwortet eine Order nie: Die Runde endet mit dem Fehler, die nächste Runde kommt zur nächsten Order
	s.paypalFake.SetOrderUnavailable(brokenOrderID, true)
	s.check(t, "Nächste Order: PayPal bucht nachträglich ab", "1", boolText(s.paypalFake.FinishLateCapture(nextOrderID)))
	s.leaveOnlyForTicker(t, brokenOrderID, nextOrderID)
	round := s.runOwnTicker(t)
	s.check(t, "Gestörte Order: Runde endet, letzter Fehler steht, die nächste ist noch nicht dran", "0|1|not_captured|event_full|registered",
		boolText(round.outcome == "ok")+"|"+has(s.lastPayPalError(t), "503")+"|"+s.paymentState(t, nextOrderID))
	s.check(t, "… der letzte Fehler nennt die Zahlung", "1", has(s.lastPayPalError(t), "looking for a late capture of payment "+
		s.queryText(t, "SELECT id FROM event_payments WHERE paypal_order_id = $1", brokenOrderID)+": "))
	round = s.runOwnTicker(t)
	s.check(t, "… die nächste Runde kommt zu ihr", "ok|expired||registered|true|false|", round.outcome+"|"+s.lostCaptureState(t, nextOrderID)+"|"+s.lastPayPalError(t))
	s.check(t, "… nach 24 Stunden wird auch die gestörte nicht mehr gefragt", "1|0", asked(brokenOrderID, "2 hours")+"|"+asked(brokenOrderID, "11 minutes"))
	s.paypalFake.SetOrderUnavailable(brokenOrderID, false)
	s.removeNotCaptured(t, eventID)
}

// testPaymentLateCaptureOrder prüft, wie sich offene und nicht abgebuchte Zahlungen eine Runde teilen, und eine Order, die PayPal ablehnt.
func (s *suite) testPaymentLateCaptureOrder(t *testing.T) {
	eventID := s.createEvent(t, "Spätfolgeparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "spätfolgeparty", eventID)
	open := s.newPayer(t, "SpaetfolgeOffen")
	s.attend(t, open, eventID)
	_, openOrderID := s.startPayment(t, open, eventID)
	s.check(t, "Offene Zahlung bestätigt", "1", boolText(openOrderID != "" && s.paypalFake.Approve(openOrderID)))

	// 1. Zwanzig nicht abgebuchte sind länger fällig als die offene: Sie kommt trotzdem zuerst, für die anderen bleiben 19 Plätze
	s.leaveOnlyForTicker(t, openOrderID)
	s.exec(t, `INSERT INTO event_payments (event_id, payer_user_id, amount_cents, is_sandbox, status, not_captured_reason, paypal_order_id, updated_at, last_checked_at)
		SELECT $1, $2, 1000, true, 'not_captured', 'event_full', 'SPAETORDER' || number, now() - interval '1 hour', now() - interval '1 hour'
		FROM generate_series(1, 20) AS number`, eventID, open.userID)
	checkedCount := func() string {
		return s.queryText(t, "SELECT count(*) FROM event_payments WHERE paypal_order_id LIKE 'SPAETORDER%' AND last_checked_at > now() - interval '5 minutes'")
	}
	s.application.RunPaymentTasks(context.Background(), s.appLogger)
	s.check(t, "Offene Zahlung geht vor, danach 19 der 20 nicht abgebuchten", "completed||paid|19", s.paymentState(t, openOrderID)+"|"+checkedCount())

	// 2. Zwanzig offene füllen die Runde allein; sie warten noch auf ihre Order, PayPal wird nicht gefragt
	s.exec(t, `INSERT INTO event_payments (event_id, payer_user_id, amount_cents, is_sandbox, status)
		SELECT $1, $2, 1000, true, 'created' FROM generate_series(1, 20)`, eventID, open.userID)
	s.application.RunPaymentTasks(context.Background(), s.appLogger)
	s.check(t, "Volle Runde mit offenen: kein Blick auf nicht abgebuchte", "19", checkedCount())
	s.exec(t, "DELETE FROM event_payments WHERE event_id = $1 AND status = 'created'", eventID)
	s.application.RunPaymentTasks(context.Background(), s.appLogger)
	s.check(t, "… in der nächsten Runde wieder", "20", checkedCount())
	s.removeNotCaptured(t, eventID)

	// 3. PayPal lehnt eine Order ab: Das steht nur im Log, die nächste Order derselben Runde kommt dran
	rejectedOrderID, _ := s.startHangingCapture(t, s.newPayer(t, "SpaetfolgeAbgelehnt"), eventID, nil)
	nextOrderID, _ := s.startHangingCapture(t, s.newPayer(t, "SpaetfolgeNaechste"), eventID, nil)
	s.exec(t, "UPDATE events SET max_participants = 1 WHERE id = $1", eventID)
	s.runTickerFor(t, rejectedOrderID, nextOrderID)
	s.paypalFake.SetOrderRejected(rejectedOrderID, true)
	s.check(t, "Nächste Order: PayPal bucht nachträglich ab", "1", boolText(s.paypalFake.FinishLateCapture(nextOrderID)))
	s.leaveOnlyForTicker(t, rejectedOrderID, nextOrderID)
	round := s.runOwnTicker(t)
	s.check(t, "Abgelehnte Order: bleibt, gilt als geprüft, steht als Warnung im Log", "not_captured|event_full|registered|true|1",
		s.paymentState(t, rejectedOrderID)+"|"+
			s.queryText(t, "SELECT (last_checked_at > now() - interval '1 minute')::text FROM event_payments WHERE paypal_order_id = $1", rejectedOrderID)+"|"+
			has(round.log, `level=WARN msg="looking for a late capture failed – trying the others"`))
	s.check(t, "… die nächste ist markiert, kein letzter Fehler", "ok|expired||registered|true|false|", round.outcome+"|"+s.lostCaptureState(t, nextOrderID)+"|"+s.lastPayPalError(t))
	s.paypalFake.SetOrderRejected(rejectedOrderID, false)
	s.removeNotCaptured(t, eventID)
}

// testPaymentLateCaptureUnsaved prüft den letzten Blick, wenn PayPal das Geld hat, Respawn es aber nicht speichern kann: Die Capture-ID
// steht im Log, und die nächste Runde versucht es wieder, obwohl die 24 Stunden vorbei sind.
func (s *suite) testPaymentLateCaptureUnsaved(t *testing.T) {
	eventID := s.createEvent(t, "Spätfehlerparty 2030", "max_participants=1&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "spätfehlerparty", eventID)
	orderID, _ := s.startHangingCapture(t, s.newPayer(t, "SpaetfehlerAbgebucht"), eventID, nil)
	s.addAttendee(t, eventID, s.newPayer(t, "SpaetfehlerLetzter").userID, "paid")
	s.runTickerFor(t, orderID)
	s.check(t, "PayPal bucht nachträglich ab", "1", boolText(s.paypalFake.FinishLateCapture(orderID)))
	s.leaveOnlyForTicker(t)
	s.exec(t, `UPDATE event_payments SET updated_at = now() - interval '25 hours', last_checked_at = now() - interval '2 hours'
		WHERE paypal_order_id = $1`, orderID)

	// 1. Die Datenbank nimmt nur das Aufgeben nicht an, alles andere schon
	s.exec(t, `CREATE FUNCTION refuse_expired_payment() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused by the test'; END $$`)
	s.exec(t, `CREATE TRIGGER refuse_expired_payment BEFORE UPDATE ON event_payments FOR EACH ROW
		WHEN (NEW.status = 'expired') EXECUTE FUNCTION refuse_expired_payment()`)
	round := s.runOwnTicker(t)
	s.exec(t, "DROP FUNCTION refuse_expired_payment() CASCADE")
	s.check(t, "Speichern scheitert: weiter nicht abgebucht, das Log nennt die Capture-ID", "ok|not_captured|event_full|registered|1",
		round.outcome+"|"+s.paymentState(t, orderID)+"|"+
			hasRegexp(round.log, `level=WARN msg="looking for a late capture failed – trying the others" .*`+s.captureOfOrder(orderID)+`.*refused by the test`))

	// 2. Der Blick zählt nicht, die nächste Runde speichert
	round = s.runOwnTicker(t)
	s.check(t, "… die nächste Runde markiert die Zahlung", "ok|expired||registered|true|false|1", round.outcome+"|"+s.lostCaptureState(t, orderID)+"|"+
		strconv.Itoa(strings.Count(round.log, lateCaptureLogLine)))
}

// testPaymentLateCaptureBusy lässt zwei Runden desselben Dienstes laufen, während die erste an der Zahlung arbeitet: Die zweite lässt sie
// aus, statt PayPal noch einmal zu fragen und zu warten.
func (s *suite) testPaymentLateCaptureBusy(t *testing.T) {
	eventID := s.createEvent(t, "Spätbelegtparty 2030", "max_participants=1&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "spätbelegtparty", eventID)
	orderID, _ := s.startHangingCapture(t, s.newPayer(t, "SpaetbelegtAbgebucht"), eventID, nil)
	s.addAttendee(t, eventID, s.newPayer(t, "SpaetbelegtLetzter").userID, "paid")
	s.runTickerFor(t, orderID)
	s.check(t, "PayPal bucht nachträglich ab", "1", boolText(s.paypalFake.FinishLateCapture(orderID)))
	s.leaveOnlyForTicker(t, orderID)

	ownLog := &lockedBuffer{}
	service := s.ownPaymentService(t, slog.New(slog.NewTextHandler(ownLog, nil)))
	roundSide := lockSide{name: "Ticker", run: func(ctx context.Context) string {
		_, err := service.RunOpenPaymentChecks(ctx)
		return outcomeOf(err)
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	holder := s.holdRow(t, ctx, heldPayment(orderID))
	first := startSide(ctx, roundSide)
	s.check(t, "Erste Runde hat PayPal gefragt und wartet mit dem Speichern", "1", boolText(waitBlockedBy(t, ctx, observer, holder.pid, first) != 0))
	lookups := s.lookupsOfOrder(orderID)
	s.check(t, "Zweite Runde lässt die belegte Zahlung aus", "ok|not_captured|event_full|registered|"+lookups,
		<-startSide(ctx, roundSide)+"|"+s.paymentState(t, orderID)+"|"+s.lookupsOfOrder(orderID))
	holder.release()
	s.check(t, "… die erste markiert sie, eine Fehlerzeile", "ok|expired||registered|true|false|1",
		<-first+"|"+s.lostCaptureState(t, orderID)+"|"+strconv.Itoa(strings.Count(ownLog.String(), "level=ERROR")))
}
