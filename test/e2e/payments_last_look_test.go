//go:build e2e

package e2e

// Bereich „Zahlungen“, Teil letzter Blick: Bevor Respawn eine offene Zahlung aufgibt, hat PayPal geantwortet, oder nachweislich nur ihre
// Order ist gestört. Der Fake unterscheidet Sandbox und Live nicht: Eine Live-Zahlung ist hier eine Zeile mit is_sandbox = false, und dass
// Respawn sie in der Sandbox nicht anfasst, zeigt die Zahl der Abfragen.

import (
	"context"
	"testing"

	"respawn/internal/paypal/paypaltest"
)

// lostOrderLogLine ist die Warnung zu einer Zahlung, die Respawn aufgibt, ohne dass PayPal ihre Order gezeigt hat.
const lostOrderLogLine = `level=WARN msg="gave up an open paypal payment that paypal does not show – look it up at PayPal"`

// expiredPaymentFlash steht am Rückweg einer aufgegebenen Zahlung. Respawn weiß nicht, ob PayPal doch abgebucht hat, und behauptet es deshalb nicht.
const expiredPaymentFlash = "Diese Zahlung ist abgelaufen. Eine Abbuchung ist uns nicht bekannt. Sieh bitte trotzdem bei PayPal nach, bevor du neu bezahlst: Steht dort eine, melde dich bei der Orga."

// switchPayPalMode stellt PayPal unter Admin → PayPal auf "live" oder "sandbox" um.
func (s *suite) switchPayPalMode(t *testing.T, mode string) {
	t.Helper()
	s.check(t, "PayPal umstellen auf "+mode, "/admin/settings/paypal", s.adminClient.postHTMX(t, "/admin/settings/paypal", formValues("is_enabled", "on",
		"mode", mode, "client_id", paypaltest.ClientID)).header("HX-Redirect"))
}

// makeOlder legt den Start der Zahlung zur Order um age zurück.
func (s *suite) makeOlder(t *testing.T, orderID, age string) {
	t.Helper()
	s.exec(t, "UPDATE event_payments SET created_at = now() - $2::text::interval WHERE paypal_order_id = $1", orderID, age)
}

// makeLive macht aus der Zahlung zur Order eine Live-Zahlung oder wieder eine der Sandbox.
func (s *suite) makeLive(t *testing.T, orderID string, isLive bool) {
	t.Helper()
	s.exec(t, "UPDATE event_payments SET is_sandbox = NOT $2::boolean WHERE paypal_order_id = $1", orderID, isLive)
}

// isLookedAtAfter lässt eine Runde laufen, in der nur die Zahlung zur Order fällig sein kann, ihr letzter Blick ist lastCheck her. Liefert
// "true", wenn der Ticker sie angesehen hat.
func (s *suite) isLookedAtAfter(t *testing.T, orderID, lastCheck string) string {
	t.Helper()
	s.leaveOnlyForTicker(t)
	s.exec(t, "UPDATE event_payments SET last_checked_at = now() - $2::text::interval WHERE paypal_order_id = $1", orderID, lastCheck)
	s.runOwnTicker(t)
	return s.isJustChecked(t, orderID)
}

// testPaymentLastLook prüft die Regeln für das Aufgeben offener Zahlungen.
func (s *suite) testPaymentLastLook(t *testing.T) {
	s.testPaymentLastLookCharged(t)
	s.testPaymentLastLookUnpaid(t)
	s.testPaymentLastLookOtherMode(t)
	s.testPaymentLastLookModeSwitched(t)
	s.testPaymentModeSwitchedWhileWaiting(t)
	s.testPaymentLastLookSandboxPayment(t)
	s.testPaymentLastLookWithoutAnswer(t)
	s.testPaymentLastLookLostOrder(t)
	s.testPaymentLastLookUnsaved(t)
}

// testPaymentLastLookCharged: PayPal hat abgebucht, Respawn weiß es nicht und sieht erst nach über 72 Stunden nach. Das Geld zählt wie
// vorher auch, selbst wenn das Event inzwischen voll ist.
func (s *suite) testPaymentLastLookCharged(t *testing.T) {
	eventID := s.createEvent(t, "Spätblickparty 2030", "max_participants=1&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "spätblickparty", eventID)
	orderID, _ := s.chargeUnrecorded(t, s.newPayer(t, "SpaetblickAbgebucht"), eventID)
	s.addAttendee(t, eventID, s.newPayer(t, "SpaetblickLetzter").userID, "paid")
	s.makeOlder(t, orderID, "73 hours")
	s.leaveOnlyForTicker(t, orderID)
	round := s.runOwnTicker(t)
	s.check(t, "Seit 73 Stunden unbemerkt abgebucht: bezahlt mit Capture-ID, eine Änderung gemeldet", "ok|completed||paid|true|false|1",
		round.outcome+"|"+s.lostCaptureState(t, orderID)+"|"+boolText(round.reportedCount == 1))
	s.check(t, "… die Überbuchung steht im Log", "1", has(round.log, "the event is overbooked now"))

	// Die Person hat inzwischen ein zweites Mal bezahlt: Das erste Geld wird zum Erstatten markiert
	twiceEventID := s.createEvent(t, "Doppelblickparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "doppelblickparty", twiceEventID)
	member := s.newPayer(t, "SpaetblickDoppelt")
	firstOrderID, _ := s.chargeUnrecorded(t, member, twiceEventID)
	_, secondOrderID := s.startPayment(t, member, twiceEventID)
	member.client.get(t, s.approveAtPayPal(t, member, secondOrderID))
	s.makeOlder(t, firstOrderID, "73 hours")
	s.leaveOnlyForTicker(t, firstOrderID)
	s.runOwnTicker(t)
	s.check(t, "Inzwischen neu bezahlt: die alte ist zum Erstatten markiert, die neue gilt", "expired||paid|true|false|completed||paid|true|false",
		s.lostCaptureState(t, firstOrderID)+"|"+s.lostCaptureState(t, secondOrderID))
}

// testPaymentLastLookUnpaid ist die Gegenprobe: Ohne Geld bei PayPal gibt Respawn nach 72 Stunden auf, nach einer Nachfrage und ohne noch
// abzubuchen.
func (s *suite) testPaymentLastLookUnpaid(t *testing.T) {
	eventID := s.createEvent(t, "Leerblickparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "leerblickparty", eventID)
	member := s.newPayer(t, "LeerblickNie")
	s.attend(t, member, eventID)
	_, waitingOrderID := s.startPayment(t, member, eventID)
	approvedOrderID := s.startApproved(t, "LeerblickBestaetigt", eventID)
	for _, testCase := range []struct{ label, orderID string }{{"Nie bestätigt", waitingOrderID}, {"Nur bestätigt", approvedOrderID}} {
		lookups := s.lookupsOfOrder(testCase.orderID)
		s.makeOlder(t, testCase.orderID, "73 hours")
		s.leaveOnlyForTicker(t, testCase.orderID)
		round := s.runOwnTicker(t)
		s.check(t, testCase.label+" seit 73 Stunden: aufgegeben, nichts abgebucht, keine Warnung", "ok|expired||registered|false|false|0",
			round.outcome+"|"+s.lostCaptureState(t, testCase.orderID)+"|"+has(round.log, "level=WARN"))
		s.check(t, "… PayPal wurde vorher gefragt", "1", boolText(s.lookupsOfOrder(testCase.orderID) != lookups))
	}
}

// testPaymentLastLookOtherMode: Während die Sandbox eingestellt ist, kann Respawn nach einer Live-Zahlung nicht fragen. Sie wartet, bis
// zurückgestellt ist, wie alt sie auch ist; auch der Rückweg gibt sie nicht auf.
func (s *suite) testPaymentLastLookOtherMode(t *testing.T) {
	eventID := s.createEvent(t, "Modusblickparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "modusblickparty", eventID)
	for _, testCase := range []struct{ label, nickname, age string }{
		{"Frisch", "ModusblickFrisch", "1 hour"}, {"Nach 73 Stunden", "ModusblickAlt", "73 hours"}, {"Nach 40 Tagen", "ModusblickUralt", "40 days"},
	} {
		member := s.newPayer(t, testCase.nickname)
		orderID, returnPath := s.chargeUnrecorded(t, member, eventID)
		s.makeOlder(t, orderID, testCase.age)
		s.makeLive(t, orderID, true)
		lookups := s.lookupsOfOrder(orderID)

		s.leaveOnlyForTicker(t, orderID)
		round := s.runOwnTicker(t)
		s.check(t, testCase.label+" in der Sandbox: Live-Zahlung bleibt offen und ist geprüft", "ok|created||registered|true",
			round.outcome+"|"+s.paymentState(t, orderID)+"|"+s.isJustChecked(t, orderID))
		s.check(t, "… der nächste Blick kommt nach einer Stunde", "false|true",
			s.isLookedAtAfter(t, orderID, "5 minutes")+"|"+s.isLookedAtAfter(t, orderID, "61 minutes"))
		s.check(t, "… Rückweg: zurück zum Event", "303 /events/"+eventID, member.client.get(t, returnPath).codeAndRedirect())
		s.check(t, "… Meldung kündigt die nächste Prüfung an, Zahlung bleibt offen", "1|0|created||registered", func() string {
			page := member.client.get(t, "/events/"+eventID).Body
			return has(page, "Wir prüfen deine Zahlung automatisch noch einmal") + "|" + has(page, "Es wurde nichts abgebucht") + "|" + s.paymentState(t, orderID)
		}())
		s.check(t, "… PayPal wurde nicht gefragt", lookups, s.lookupsOfOrder(orderID))

		s.makeLive(t, orderID, false)
		s.leaveOnlyForTicker(t, orderID)
		s.runOwnTicker(t)
		s.check(t, "… zurückgestellt: bezahlt", "completed||paid|true|false", s.lostCaptureState(t, orderID))
	}
}

// testPaymentLastLookModeSwitched: Ein Administrator stellt um, während eine Runde läuft. Sie spricht weiter mit der Seite von PayPal, mit
// der sie begonnen hat, und fragt dort nicht nach Zahlungen der anderen.
func (s *suite) testPaymentLastLookModeSwitched(t *testing.T) {
	eventID := s.createEvent(t, "Wechselblickparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "wechselblickparty", eventID)
	firstOrderID := s.startApproved(t, "WechselblickErste", eventID)
	liveOrderID, _ := s.chargeUnrecorded(t, s.newPayer(t, "WechselblickLive"), eventID)
	s.makeLive(t, liveOrderID, true)
	lookups := s.lookupsOfOrder(liveOrderID)
	fullEventID := s.createEvent(t, "Wechselspätparty 2030", "max_participants=1&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "wechselspätparty", fullEventID)
	lateOrderID := s.refuseThenCapture(t, "WechselblickSpaet", fullEventID)
	s.makeLive(t, lateOrderID, true)
	lateLookups := s.lookupsOfOrder(lateOrderID)
	s.leaveOnlyForTicker(t, firstOrderID, liveOrderID, lateOrderID)

	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	holder := s.holdRow(t, ctx, heldPayment(firstOrderID))
	ticker := startSide(ctx, lockSide{name: "Ticker", run: func(ctx context.Context) string {
		s.application.RunPaymentTasks(ctx, s.appLogger)
		return "fertig"
	}})
	s.check(t, "Der Ticker wartet auf die erste Zahlung", "1", boolText(waitBlockedBy(t, ctx, observer, holder.pid, ticker) != 0))
	s.switchPayPalMode(t, "live")
	holder.release()
	s.check(t, "Mitten in der Runde umgestellt: die Sandbox-Zahlung wird noch abgeschlossen", "fertig|completed||paid", <-ticker+"|"+s.paymentState(t, firstOrderID))
	s.check(t, "… nach der Live-Zahlung fragt die Runde nicht, sie bleibt offen", lookups+"|created||registered",
		s.lookupsOfOrder(liveOrderID)+"|"+s.paymentState(t, liveOrderID))
	s.check(t, "… auch nicht nach der späten Abbuchung einer abgesagten Live-Zahlung", lateLookups, s.lookupsOfOrder(lateOrderID))
	s.exec(t, "DELETE FROM event_payments WHERE paypal_order_id = $1", lateOrderID) // der Fund wäre ein Fehler im Log der App
	s.runTickerFor(t, liveOrderID)
	s.check(t, "… die nächste Runde fragt: bezahlt", "completed||paid", s.paymentState(t, liveOrderID))
	s.switchPayPalMode(t, "sandbox")
}

// testPaymentModeSwitchedWhileWaiting: Ein Administrator stellt um, während der Rückweg oder eine Erstattung auf die Zahlung wartet. Beide
// haben ihre Verbindung zu PayPal schon und machen damit fertig.
func (s *suite) testPaymentModeSwitchedWhileWaiting(t *testing.T) {
	eventID := s.createEvent(t, "Wartewechselparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "wartewechselparty", eventID)
	returning, refunded := s.newPayer(t, "WartewechselRueckweg"), s.newPayer(t, "WartewechselErstattung")
	s.attend(t, returning, eventID)
	_, returnOrderID := s.startPayment(t, returning, eventID)
	returnPath := s.approveAtPayPal(t, returning, returnOrderID)
	refundOrderID := s.payWithPayPal(t, refunded, eventID)
	refundPath := "/management/events/" + eventID + "/attendees/" + refunded.userID + "/refund"
	for _, testCase := range []struct {
		label, orderID        string
		side                  lockSide
		wantAnswer, wantState string
	}{
		{"Rückweg", returnOrderID, s.returnSide(t, returnPath), "303 /events/" + eventID, "completed||paid"},
		{"Erstatten", refundOrderID, lockSide{name: "Erstatten", run: func(context.Context) string {
			return s.adminClient.postHTMX(t, refundPath, nil).code()
		}}, "200", "refunded||registered"},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
		observer := s.connectForLocks(t, ctx)
		holder := s.holdRow(t, ctx, heldPayment(testCase.orderID))
		waiting := startSide(ctx, testCase.side)
		s.check(t, testCase.label+" wartet auf die Zahlung", "1", boolText(waitBlockedBy(t, ctx, observer, holder.pid, waiting) != 0))
		s.switchPayPalMode(t, "live")
		holder.release()
		s.check(t, testCase.label+", inzwischen umgestellt: macht mit der Sandbox fertig", testCase.wantAnswer+"|"+testCase.wantState,
			<-waiting+"|"+s.paymentState(t, testCase.orderID))
		s.switchPayPalMode(t, "sandbox")
		observer.Close(context.Background())
		cancel()
	}
}

// testPaymentLastLookSandboxPayment ist die Gegenprobe zum anderen Modus: Hinter einer Sandbox-Zahlung steht kein echtes Geld, sie verfällt
// nach dem Umstellen auf Live, im Ticker und am Rückweg.
func (s *suite) testPaymentLastLookSandboxPayment(t *testing.T) {
	eventID := s.createEvent(t, "Testblickparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "testblickparty", eventID)
	tickerOrderID := s.startApproved(t, "TestblickTicker", eventID)
	returning := s.newPayer(t, "TestblickRueckweg")
	s.attend(t, returning, eventID)
	_, returnOrderID := s.startPayment(t, returning, eventID)
	returnPath := s.approveAtPayPal(t, returning, returnOrderID)
	lookups := s.lookupsOfOrder(tickerOrderID) + "|" + s.lookupsOfOrder(returnOrderID)

	s.switchPayPalMode(t, "live")
	s.runTickerFor(t, tickerOrderID)
	s.check(t, "Sandbox-Zahlung nach dem Umstellen auf Live: aufgegeben", "expired||registered", s.paymentState(t, tickerOrderID))
	returning.client.get(t, returnPath)
	s.check(t, "… auch am Rückweg, mit Meldung", "expired||registered|1", s.paymentState(t, returnOrderID)+"|"+
		has(returning.client.get(t, "/events/"+eventID).Body, expiredPaymentFlash))
	s.check(t, "… PayPal wurde nicht gefragt", lookups, s.lookupsOfOrder(tickerOrderID)+"|"+s.lookupsOfOrder(returnOrderID))
	s.switchPayPalMode(t, "sandbox")
}

// testPaymentLastLookWithoutAnswer: PayPal antwortet beim fälligen letzten Blick nicht. Die Zahlung bleibt offen und kommt stündlich dran,
// nach 40 Tagen mit einem ganz ausgefallenen PayPal genauso wie nach 73 Stunden.
func (s *suite) testPaymentLastLookWithoutAnswer(t *testing.T) {
	eventID := s.createEvent(t, "Stummblickparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "stummblickparty", eventID)
	orderID, _ := s.chargeUnrecorded(t, s.newPayer(t, "StummblickAlt"), eventID)
	s.makeOlder(t, orderID, "73 hours")
	s.paypalFake.SetOrderUnavailable(orderID, true)
	s.leaveOnlyForTicker(t, orderID)
	round := s.runOwnTicker(t)
	s.check(t, "Seit 73 Stunden offen, PayPal antwortet nicht: bleibt offen, Runde meldet den Fehler", "0|created||registered|true",
		boolText(round.outcome == "ok")+"|"+s.paymentState(t, orderID)+"|"+s.isJustChecked(t, orderID))
	s.check(t, "… der nächste Blick kommt nach einer Stunde", "false|true",
		s.isLookedAtAfter(t, orderID, "5 minutes")+"|"+s.isLookedAtAfter(t, orderID, "61 minutes"))
	s.paypalFake.SetOrderUnavailable(orderID, false)

	s.makeOlder(t, orderID, "40 days")
	s.paypalFake.SetUnavailable(true)
	s.leaveOnlyForTicker(t, orderID)
	round = s.runOwnTicker(t)
	s.paypalFake.SetUnavailable(false)
	s.check(t, "Nach 40 Tagen, PayPal ganz ausgefallen: bleibt offen", "0|created||registered|0",
		boolText(round.outcome == "ok")+"|"+s.paymentState(t, orderID)+"|"+has(round.log, lostOrderLogLine))
	s.leaveOnlyForTicker(t, orderID)
	round = s.runOwnTicker(t)
	s.check(t, "… PayPal ist zurück: bezahlt, kein letzter Fehler", "ok|completed||paid|true|false|",
		round.outcome+"|"+s.lostCaptureState(t, orderID)+"|"+s.lastPayPalError(t))
}

// testPaymentLastLookLostOrder: PayPal zeigt die Order nicht. Weist es sie ab, ist nach 72 Stunden Schluss, und das Log nennt die Order. Ein
// Fehler sagt dagegen nichts, auch nicht nach 31 Tagen: Dafür muss er einen Tag lang anhalten (TestOrderLostAfterADay). Und verweigert PayPal
// schon das Token, hat es über die Order gar nichts gesagt.
func (s *suite) testPaymentLastLookLostOrder(t *testing.T) {
	eventID := s.createEvent(t, "Verlorenblickparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "verlorenblickparty", eventID)
	const open, givenUp = "created||registered", "expired||registered"
	refuseToken := func(status int) func(string, bool) {
		return func(_ string, isRefused bool) {
			s.paypalFake.SetTokenStatus(map[bool]int{true: status}[isRefused])
		}
	}
	for _, testCase := range []struct {
		label, nickname, age string
		breakOrder           func(orderID string, isBroken bool)
		wantLastError        string
		wantState            string
	}{
		{"Abgewiesen, 71 Stunden alt", "VerlorenAbgewiesenFrisch", "71 hours", s.paypalFake.SetOrderRejected, "PERMISSION_DENIED", open},
		{"Abgewiesen, 73 Stunden alt", "VerlorenAbgewiesenAlt", "73 hours", s.paypalFake.SetOrderRejected, "", givenUp},
		{"Einmal gestört, 31 Tage alt", "VerlorenGestoert", "31 days", s.paypalFake.SetOrderUnavailable, "503", open},
		{"Token verweigert, 31 Tage alt", "VerlorenToken", "31 days", refuseToken(403), "403", open},
		{"Token-Adresse nicht gefunden, frisch", "VerlorenTokenadresse", "1 hour", refuseToken(404), "404", open},
	} {
		orderID := s.startApproved(t, testCase.nickname, eventID)
		s.makeOlder(t, orderID, testCase.age)
		testCase.breakOrder(orderID, true)
		s.leaveOnlyForTicker(t, orderID)
		round := s.runOwnTicker(t)
		testCase.breakOrder(orderID, false)
		isGivenUp := boolText(testCase.wantState == givenUp)
		s.check(t, testCase.label+": Stand, Runde ohne Fehler, Warnung mit Order-ID", testCase.wantState+"|"+isGivenUp+"|"+isGivenUp,
			s.paymentState(t, orderID)+"|"+boolText(round.outcome == "ok")+"|"+hasRegexp(round.log, lostOrderLogLine+` .*order=`+orderID))
		if testCase.wantState == open {
			s.check(t, "… der letzte Fehler nennt Zahlung und Grund", "1|1", s.namesPayment(t, orderID)+"|"+has(s.lastPayPalError(t), testCase.wantLastError))
			continue
		}
		payer, lookups := s.newClient(t), s.lookupsOfOrder(orderID)
		s.check(t, "… der Rückweg schickt zu PayPal und zur Orga, statt eine Abbuchung auszuschließen", "303 /events/"+eventID+"|1|"+testCase.wantState+"|"+lookups,
			payer.get(t, "/events/"+eventID+"/payment/return?token="+orderID).codeAndRedirect()+"|"+
				has(payer.get(t, "/events/"+eventID).Body, expiredPaymentFlash)+"|"+s.paymentState(t, orderID)+"|"+s.lookupsOfOrder(orderID))
	}
	s.exec(t, "DELETE FROM event_payments WHERE event_id = $1 AND status = 'created'", eventID) // bestätigt: sonst bucht ein späterer Ticker sie ab
}

// testPaymentLastLookUnsaved: PayPal zeigt das Geld, nur das Speichern scheitert. Die Zahlung bleibt offen, auch nach 40 Tagen, und die
// nächste Runde übernimmt sie.
func (s *suite) testPaymentLastLookUnsaved(t *testing.T) {
	eventID := s.createEvent(t, "Fehlerblickparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "fehlerblickparty", eventID)
	orderID, _ := s.chargeUnrecorded(t, s.newPayer(t, "FehlerblickAbgebucht"), eventID)
	s.makeOlder(t, orderID, "40 days")
	s.exec(t, `CREATE FUNCTION refuse_completed_payment() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused by the test'; END $$`)
	s.exec(t, `CREATE TRIGGER refuse_completed_payment BEFORE UPDATE ON event_payments FOR EACH ROW
		WHEN (NEW.status = 'completed') EXECUTE FUNCTION refuse_completed_payment()`)
	s.leaveOnlyForTicker(t, orderID)
	round := s.runOwnTicker(t)
	s.exec(t, "DROP FUNCTION refuse_completed_payment() CASCADE")
	s.check(t, "Speichern scheitert nach 40 Tagen: bleibt offen, das Log nennt die Capture-ID", "created||registered|1|1",
		s.paymentState(t, orderID)+"|"+has(round.outcome, "refused by the test")+"|"+has(round.log, s.captureOfOrder(orderID)))
	s.leaveOnlyForTicker(t, orderID)
	round = s.runOwnTicker(t)
	s.check(t, "… die nächste Runde speichert: bezahlt", "ok|completed||paid|true|false", round.outcome+"|"+s.lostCaptureState(t, orderID))
}
