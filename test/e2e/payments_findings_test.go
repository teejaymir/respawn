//go:build e2e

package e2e

// Bereich „Zahlungen“, Teil Funde (Issue #220): Der Rückweg von PayPal hält andere Zahlungen nicht auf, ändert den
// letzten Fehler nicht und verliert keine Abbuchung. PayPal (Fake) ist an und bucht am Ende wieder normal ab.

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	"respawn/internal/auth"
	"respawn/internal/payments"
	"respawn/internal/paypal"
	"respawn/internal/paypal/paypaltest"
	"respawn/internal/secrets"
)

// heldPayment hält die Zeile der Zahlung zur Order.
func heldPayment(orderID string) heldRow {
	return heldRow{sql: "SELECT 1 FROM event_payments WHERE paypal_order_id = $1 FOR UPDATE", args: []any{orderID}}
}

// returnSide ist der Rückweg von PayPal ohne Login als Seite für startSide; das Ergebnis ist Status und Ziel.
func (s *suite) returnSide(t *testing.T, returnPath string) lockSide {
	t.Helper()
	browser := s.newClient(t)
	return lockSide{name: "Rückweg", run: func(context.Context) string { return browser.get(t, returnPath).codeAndRedirect() }}
}

// lastPayPalError liefert „Letzter Fehler“ aus Admin → PayPal, "" ohne.
func (s *suite) lastPayPalError(t *testing.T) string {
	t.Helper()
	return s.queryText(t, "SELECT last_error FROM paypal_settings WHERE id = 1")
}

// lookupsOfOrder liefert, wie oft Respawn den Fake nach der Order gefragt hat.
func (s *suite) lookupsOfOrder(orderID string) string {
	for _, order := range s.paypalFake.Orders() {
		if order.ID == orderID {
			return strconv.Itoa(order.LookupCount)
		}
	}
	return "unbekannt"
}

// ownPaymentService baut einen Zahlungsdienst neben dem der App, mit denselben Einstellungen und dem Fake-PayPal, aber
// eigenem Log. PayPal muss eingeschaltet sein.
func (s *suite) ownPaymentService(t *testing.T, logger *slog.Logger) *payments.Service {
	t.Helper()
	box, err := secrets.New(testSecretKey)
	if err != nil {
		t.Fatalf("schlüssel: %v", err)
	}
	paypalService, err := paypal.Load(context.Background(), s.db, box, s.paypalFake.URL(), logger)
	if err != nil {
		t.Fatalf("paypal laden: %v", err)
	}
	return payments.NewService(s.db, auth.NewStore(s.db), paypalService, func() string { return discordPublicURL },
		func() string { return "Respawn" }, logger)
}

// forgetCommit setzt eine abgeschlossene Zahlung auf den Stand vor dem Speichern zurück, als wäre der Commit nach der
// Abbuchung fehlgeschlagen: PayPal hat das Geld, Respawn weiß es nicht.
func (s *suite) forgetCommit(t *testing.T, orderID string, member payer) {
	t.Helper()
	s.exec(t, `WITH reset AS (UPDATE event_payments SET status = 'created', paypal_capture_id = NULL, completed_at = NULL
		WHERE paypal_order_id = $1 RETURNING id)
		UPDATE event_payment_shares SET status = 'created' WHERE payment_id IN (SELECT id FROM reset)`, orderID)
	s.exec(t, `UPDATE event_attendees SET status = 'registered'
		WHERE user_id = $2 AND event_id = (SELECT event_id FROM event_payments WHERE paypal_order_id = $1)`, orderID, member.userID)
}

// testPaymentFindings prüft die Funde zu den Zahlungen aus dem Audit. Danach entfernt es seine Events: Die Startseite, die Übersicht und die
// Auswahl der Kasse zeigen höchstens 100 kommende (maxUpcomingEvents), sonst fehlen dort die Events späterer Bereiche.
func (s *suite) testPaymentFindings(t *testing.T) {
	lastEventID := s.queryText(t, "SELECT COALESCE(max(id), 0) FROM events")
	defer s.exec(t, "DELETE FROM events WHERE id > $1::bigint", lastEventID)
	s.testPaymentReturnGate(t)
	s.testPaymentReturnUnconfirmed(t)
	s.testPaymentReturnDecided(t)
	s.testPaymentReturnAfterLostCommit(t)
	s.testPaymentReturnSecondCharge(t)
	s.testPaymentTypedNames(t)
	s.testPaymentUnstorableNames(t)
	s.testPaymentUnknownCapture(t)
	s.testPaymentUnexpectedAmount(t)
	s.testPaymentRefundedUnrecorded(t)
	s.testPaymentRefundedUnrecordedPeople(t)
	s.testPaymentPartlyRefundedSecondCharge(t)
	s.testPaymentLateCapture(t)
	s.testPaymentLateCaptureStates(t)
	s.testPaymentLateCaptureOthers(t)
	s.testPaymentLateCaptureEnd(t)
	s.testPaymentLateCaptureOrder(t)
	s.testPaymentLateCaptureUnsaved(t)
	s.testPaymentLateCaptureBusy(t)
	s.testPaymentTickerWithoutAnswer(t)
	s.testPaymentTickerNotApproved(t)
	s.testPaymentTickerOutdatedList(t)
	s.testPaymentTickerBrokenOrder(t)
	s.testPaymentTickerBrokenCapture(t)
	s.testPaymentTickerTwoBroken(t)
	s.testPaymentTickerCapturesDown(t)
	s.testPaymentTickerOutage(t)
	s.testPaymentTickerStopped(t)
	s.testPaymentLastLook(t)
	s.testPaymentRefundByDeletedAccount(t)
	s.testPaymentRefundOfDeletedEvent(t)
	s.testPaymentRefundAborted(t)
	s.testPaymentRefundDuringTakeover(t)
}

// testPaymentReturnGate prüft, dass viele Rückwege einer Zahlung die Rückwege anderer nicht aufhalten: Es laufen nur zwei
// Abschlüsse gleichzeitig, und eine Zahlung darf davon höchstens einen belegen.
func (s *suite) testPaymentReturnGate(t *testing.T) {
	eventID := s.createEvent(t, "Rückwegparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "rückwegparty", eventID)
	blocked, waiting := s.newPayer(t, "RueckwegA"), s.newPayer(t, "RueckwegB")
	s.attend(t, blocked, eventID)
	s.attend(t, waiting, eventID)
	_, blockedOrderID := s.startPayment(t, blocked, eventID)
	_, waitingOrderID := s.startPayment(t, waiting, eventID)
	blockedReturnPath, waitingReturnPath := s.approveAtPayPal(t, blocked, blockedOrderID), s.approveAtPayPal(t, waiting, waitingOrderID)

	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	holder := s.holdRow(t, ctx, heldPayment(blockedOrderID))

	// 1. Zwei Rückwege von A: Der erste wartet auf die gehaltene Zeile. Der zweite darf keinen Platz belegen; täte er es
	//    doch, wartete auch er auf die Zeile. Dafür hat er eine Sekunde Zeit
	firstDone := startSide(ctx, s.returnSide(t, blockedReturnPath))
	s.check(t, "Rückweg von A wartet auf die gehaltene Zahlung", "1", boolText(waitBlockedBy(t, ctx, observer, holder.pid, firstDone) != 0))
	secondDone := startSide(ctx, s.returnSide(t, blockedReturnPath))
	waiterCount := "1"
	for deadline := time.Now().Add(time.Second); waiterCount == "1" && time.Now().Before(deadline); time.Sleep(lockPollInterval) {
		waiterCount = s.queryText(t, "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'")
	}
	s.check(t, "… der zweite Rückweg von A wartet nicht auch an der Datenbank", "1", waiterCount)

	// 2. B kommt trotzdem durch
	s.check(t, "Rückweg von B, während A hängt", "303 /events/"+eventID, waiting.client.get(t, waitingReturnPath).codeAndRedirect())
	s.check(t, "… B ist bezahlt", "completed||paid", s.paymentState(t, waitingOrderID))

	// 3. A wird frei: beide Rückwege enden, abgebucht wird einmal
	holder.release()
	s.check(t, "A frei: beide Rückwege enden", "303 /events/"+eventID, <-firstDone)
	s.check(t, "… der zweite ebenso", "303 /events/"+eventID, <-secondDone)
	s.check(t, "… A ist einmal abgebucht", "completed||paid|1", s.paymentState(t, blockedOrderID)+"|"+boolText(s.capturesOfOrder(blockedOrderID) == 1))
}

// testPaymentReturnUnconfirmed prüft den Rückweg einer Zahlung, die bei PayPal niemand bestätigt hat: Er wartet auf keine
// Sperre, fragt PayPal nicht jedes Mal neu und lässt den letzten Fehler unter Admin → PayPal stehen.
func (s *suite) testPaymentReturnUnconfirmed(t *testing.T) {
	eventID := s.createEvent(t, "Unbestätigtparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "unbestätigtparty", eventID)
	open := s.newPayer(t, "RueckwegOffen")
	s.attend(t, open, eventID)
	_, heldOrderID := s.startPayment(t, open, eventID)
	_, laterOrderID := s.startPayment(t, open, eventID)
	returnURL := func(orderID string) string { return "/events/" + eventID + "/payment/return?token=" + orderID }

	// 1. Ein gestörter Start hinterlässt einen letzten Fehler; ein fremder Rückweg ohne Bestätigung löscht ihn nicht
	s.paypalFake.SetUnavailable(true)
	open.client.post(t, "/events/"+eventID+"/payment", nil)
	s.paypalFake.SetUnavailable(false)
	storedError := s.lastPayPalError(t)
	s.check(t, "Gestörter Start: letzter Fehler steht", "1", boolText(storedError != ""))
	s.check(t, "Rückweg ohne Bestätigung und ohne Login", "303 /events/"+eventID, s.newClient(t).get(t, returnURL(laterOrderID)).codeAndRedirect())
	s.check(t, "… der letzte Fehler bleibt stehen", storedError, s.lastPayPalError(t))
	s.check(t, "Gleich noch einmal: PayPal wird nicht neu gefragt", "303 /events/"+eventID+"|1",
		s.newClient(t).get(t, returnURL(laterOrderID)).codeAndRedirect()+"|"+s.lookupsOfOrder(laterOrderID))

	// 2. Die Zeile der Zahlung ist gehalten: Der Rückweg antwortet trotzdem
	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	holder := s.holdRow(t, ctx, heldPayment(heldOrderID))
	done := startSide(ctx, s.returnSide(t, returnURL(heldOrderID)))
	s.check(t, "Rückweg ohne Bestätigung wartet auf keine Sperre", "0", boolText(waitBlockedBy(t, ctx, observer, holder.pid, done) != 0))
	holder.release()
	s.check(t, "… und endet auf der Event-Seite", "303 /events/"+eventID, <-done)
	s.check(t, "… die Zahlung bleibt offen", "created||registered", s.paymentState(t, heldOrderID))
}

// testPaymentReturnAfterLostCommit prüft eine Zahlung, die PayPal abgebucht, Respawn aber nicht gespeichert hat (der
// Commit nach der Abbuchung schlug fehl): Der Rückweg übernimmt sie, auch wenn das Event inzwischen voll ist.
func (s *suite) testPaymentReturnAfterLostCommit(t *testing.T) {
	eventID := s.createEvent(t, "Verlorenparty 2030", "max_participants=1&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "verlorenparty", eventID)
	charged, lastSeat := s.newPayer(t, "RueckwegBezahlt"), s.newPayer(t, "RueckwegLetzter")
	s.attend(t, charged, eventID)
	_, orderID := s.startPayment(t, charged, eventID)
	returnPath := s.approveAtPayPal(t, charged, orderID)
	charged.client.get(t, returnPath)
	s.check(t, "Abgebucht und gespeichert", "completed||paid", s.paymentState(t, orderID))

	// Zurück auf den Stand vor dem Commit; den einzigen Platz hat inzwischen jemand anderes
	s.forgetCommit(t, orderID, charged)
	s.addAttendee(t, eventID, lastSeat.userID, "paid")

	s.check(t, "Rückweg nach verlorenem Speichern", "303 /events/"+eventID, charged.client.get(t, returnPath).codeAndRedirect())
	s.check(t, "… bezahlt statt „nichts abgebucht“, weiter nur ein Capture", "completed||paid|1",
		s.paymentState(t, orderID)+"|"+boolText(s.capturesOfOrder(orderID) == 1))
	s.check(t, "… Flash nennt den Eingang", "1", has(charged.client.get(t, "/events/"+eventID).Body, "ist eingegangen"))
}

// testPaymentReturnDecided prüft den Rückweg einer Zahlung, über die schon entschieden ist, während der Ticker sie gerade
// bearbeitet: Er muss nicht warten, sein Ergebnis steht fest.
func (s *suite) testPaymentReturnDecided(t *testing.T) {
	eventID := s.createEvent(t, "Entschiedenparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "entschiedenparty", eventID)
	member := s.newPayer(t, "RueckwegPrueft")
	s.attend(t, member, eventID)
	s.paypalFake.SetCaptureOutcome(paypaltest.OutcomePending)
	_, orderID := s.startPayment(t, member, eventID)
	returnPath := s.approveAtPayPal(t, member, orderID)
	member.client.get(t, returnPath)
	s.paypalFake.SetCaptureOutcome(paypaltest.OutcomeCompleted)
	member.client.get(t, "/events/"+eventID) // zeigt und verbraucht die erste Meldung
	s.check(t, "PayPal prüft noch", "pending||registered", s.paymentState(t, orderID))

	// Der Ticker will die Freigabe übernehmen und hängt an der gehaltenen Zeile
	captureID := s.queryText(t, "SELECT paypal_capture_id FROM event_payments WHERE paypal_order_id = $1", orderID)
	s.check(t, "PayPal gibt das Geld frei", "1", boolText(s.paypalFake.CompletePendingCapture(captureID)))
	s.leaveOnlyForTicker(t, orderID)
	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	holder := s.holdRow(t, ctx, heldPayment(orderID))
	ticker := startSide(ctx, lockSide{name: "Ticker", run: func(ctx context.Context) string {
		s.application.RunPaymentTasks(ctx, s.appLogger)
		return "fertig"
	}})
	s.check(t, "Der Ticker wartet auf die gehaltene Zahlung", "1", boolText(waitBlockedBy(t, ctx, observer, holder.pid, ticker) != 0))

	member.client.get(t, returnPath)
	s.check(t, "Rückweg, während der Ticker die Zahlung bearbeitet: Meldung nennt den Stand", "1",
		has(member.client.get(t, "/events/"+eventID).Body, "PayPal prüft deine Zahlung noch. Sobald sie eingegangen ist"))
	holder.release()
	s.check(t, "… danach übernimmt der Ticker die Freigabe", "fertig|completed||paid", <-ticker+"|"+s.paymentState(t, orderID))
}

// testPaymentReturnSecondCharge prüft den Rückweg einer abgebuchten, aber nicht gespeicherten Zahlung, deren Anmeldung
// inzwischen mit einer zweiten Zahlung bezahlt ist: Das doppelt eingezogene Geld bleibt sichtbar.
func (s *suite) testPaymentReturnSecondCharge(t *testing.T) {
	eventID := s.createEvent(t, "Doppeltparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "doppeltparty", eventID)
	member := s.newPayer(t, "RueckwegDoppelt")
	firstOrderID := s.payWithPayPal(t, member, eventID)
	s.check(t, "Erste Zahlung abgebucht und gespeichert", "completed||paid", s.paymentState(t, firstOrderID))
	s.forgetCommit(t, firstOrderID, member)
	secondOrderID := s.payWithPayPal(t, member, eventID)
	s.check(t, "Zweite Zahlung abgeschlossen, die erste noch offen", "completed||paid|created||paid",
		s.paymentState(t, secondOrderID)+"|"+s.paymentState(t, firstOrderID))
	member.client.get(t, "/events/"+eventID) // zeigt und verbraucht die Meldung der zweiten Zahlung

	// 1. Der Rückweg meldet die zweite Abbuchung als Fehler im Log. In der App ließe das den ganzen Lauf scheitern, deshalb
	//    ein eigener Dienst mit eigenem Log
	ownLog := &lockedBuffer{}
	numericEventID, _ := strconv.ParseInt(eventID, 10, 64)
	_, err := s.ownPaymentService(t, slog.New(slog.NewTextHandler(ownLog, nil))).CompleteReturn(context.Background(), numericEventID, firstOrderID)
	s.check(t, "Rückweg der ersten Zahlung", "ok", outcomeOf(err))
	s.check(t, "… im Log als Fehler", "1", has(ownLog.String(), `level=ERROR msg="paypal took the money of a second payment of one registration`))
	s.check(t, "… und sonst kein Fehler", "1", strconv.Itoa(strings.Count(ownLog.String(), "level=ERROR")))
	s.check(t, "… erste verfallen mit Capture-ID, zweite weiter bezahlt", "expired||paid|1|completed||paid",
		s.paymentState(t, firstOrderID)+"|"+boolText(s.queryText(t, "SELECT paypal_capture_id FROM event_payments WHERE paypal_order_id = $1", firstOrderID) != "")+
			"|"+s.paymentState(t, secondOrderID))
	s.check(t, "… je Order genau ein Capture", "1|1", boolText(s.capturesOfOrder(firstOrderID) == 1)+"|"+boolText(s.capturesOfOrder(secondOrderID) == 1))

	// 2. Was die Person und die Orga sehen
	s.check(t, "Rückweg in der App", "303 /events/"+eventID, member.client.get(t, "/events/"+eventID+"/payment/return?token="+firstOrderID).codeAndRedirect())
	s.check(t, "… die Person soll sich bei der Orga melden", "1", has(member.client.get(t, "/events/"+eventID).Body,
		lateCaptureFlash))
	s.check(t, "… die Orga sieht die doppelte Abbuchung: Zeile, über der Liste, Event-Seite", "1|1|1",
		s.strandedMarks(t, eventID, "1 Zahlung wurde"))
}

// testPaymentRefundByDeletedAccount prüft eine Erstattung, deren Auslöser im selben Moment gelöscht wird: PayPal hat das Geld
// dann schon zurückgeschickt, also muss Respawn sie speichern, nur ohne die Person.
func (s *suite) testPaymentRefundByDeletedAccount(t *testing.T) {
	eventID := s.createEvent(t, "Erstattparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "erstattparty", eventID)
	paid := s.newPayer(t, "ErstattBezahlt")
	orderID := s.payWithPayPal(t, paid, eventID)
	s.check(t, "Bezahlt", "completed||paid", s.paymentState(t, orderID))

	// Ein eigener Dienst: So hängt die Erstattung nicht an der Sitzung des gelöschten Kontos
	service := s.ownPaymentService(t, s.appLogger)
	numericEventID, _ := strconv.ParseInt(eventID, 10, 64)
	paidUserID, _ := strconv.ParseInt(paid.userID, 10, 64)
	refunder := s.lockUser(t, "ErstattGeht")
	actor := s.actorOf(t, refunder)
	result := s.duringDeletion(t, "DELETE FROM users WHERE id = $1", refunder, lockSide{"Erstatten", func(ctx context.Context) string {
		_, err := service.Refund(ctx, actor, numericEventID, paidUserID)
		return outcomeOf(err)
	}})
	s.check(t, "Erstattung, während das Konto dahinter gelöscht wird", "ok", result)
	s.check(t, "… gespeichert, ohne Person; bei PayPal einmal erstattet", "refunded||registered|true|1000", s.paymentState(t, orderID)+"|"+
		s.queryText(t, `SELECT (refunded_by_user_id IS NULL)::text FROM event_payment_shares
			WHERE payment_id = (SELECT id FROM event_payments WHERE paypal_order_id = $1)`, orderID)+"|"+
		strconv.Itoa(s.paypalFake.RefundedCents(s.queryText(t, "SELECT paypal_capture_id FROM event_payments WHERE paypal_order_id = $1", orderID))))
}

// testPaymentRefundOfDeletedEvent prüft eine Erstattung, die auf ihre Zahlung wartet, während das Event samt Zahlung gelöscht
// wird (etwa weil jemand anderes gerade erstattet und dann das Event gelöscht hat): 404, und bei PayPal passiert nichts.
func (s *suite) testPaymentRefundOfDeletedEvent(t *testing.T) {
	eventID := s.createEvent(t, "Wegparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "wegparty", eventID)
	paid := s.newPayer(t, "WegBezahlt")
	orderID := s.payWithPayPal(t, paid, eventID)
	s.check(t, "Bezahlt", "completed||paid", s.paymentState(t, orderID))
	captureID := s.queryText(t, "SELECT paypal_capture_id FROM event_payments WHERE paypal_order_id = $1", orderID)

	numericEventID, _ := strconv.ParseInt(eventID, 10, 64)
	answer := s.duringDeletion(t, "DELETE FROM events WHERE id = $1", numericEventID, lockSide{"Erstatten", func(context.Context) string {
		refused := s.adminClient.postHTMX(t, "/management/events/"+eventID+"/attendees/"+paid.userID+"/refund", nil)
		return refused.code() + "|" + strings.TrimSpace(refused.Body)
	}})
	s.check(t, "Erstattung, während das Event gelöscht wird: gibt es nicht", "404|Dieses Event gibt es nicht (mehr).", answer)
	s.check(t, "… bei PayPal nichts erstattet", "0", strconv.Itoa(s.paypalFake.RefundedCents(captureID)))
}

// testPaymentRefundAborted bricht die Anfrage ab, nachdem PayPal erstattet hat und bevor die Person aus den Turnieren ist: Mit
// „bezahlt“ geht auch der Eintrag im Turnier.
func (s *suite) testPaymentRefundAborted(t *testing.T) {
	eventID := s.createEvent(t, "Abbruchparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=5&entry_fee=10")
	requireID(t, "abbruchparty", eventID)
	paid := s.newPayer(t, "ErstattAbbruch")
	orderID := s.payWithPayPal(t, paid, eventID)
	s.check(t, "Bezahlt", "completed||paid", s.paymentState(t, orderID))
	numericEventID, _ := strconv.ParseInt(eventID, 10, 64)
	paidUserID, _ := strconv.ParseInt(paid.userID, 10, 64)
	tournamentID := s.lockTournament(t, numericEventID, "Abbruch Erstattung", 1)
	s.lockSoloEntry(t, tournamentID, numericEventID, paidUserID)
	service, actor := s.ownEventService(t), s.actorOf(t, paidUserID)
	// Zuletzt liest der Dienst noch den Namen der Person, das bricht mit der Anfrage ab
	left := s.abortAtTournament(t, "Erstatten", tournamentID, context.Canceled.Error(), func(requestContext context.Context) error {
		_, err := service.RefundAttendee(requestContext, actor, numericEventID, paidUserID)
		return err
	})
	s.check(t, "Erstattet, Anfrage abgebrochen: Eintrag trotzdem weg", "refunded||registered|0", s.paymentState(t, orderID)+"|"+left)
}

// testPaymentRefundDuringTakeover erstattet, während ein Administrator ein Konto übernommen hat: Das Protokoll nennt beide,
// auch wenn PayPal ablehnt. In der Datenbank steht das übernommene Konto.
func (s *suite) testPaymentRefundDuringTakeover(t *testing.T) {
	eventID := s.createEvent(t, "Übernahmeparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "übernahmeparty", eventID)
	paid, deleted, refunder := s.newPayer(t, "ErstattProtokoll"), s.newPayer(t, "ErstattGeloescht"), s.newPayer(t, "ErstattKraft")
	orderID, deletedOrderID := s.payWithPayPal(t, paid, eventID), s.payWithPayPal(t, deleted, eventID)
	s.check(t, "Beide bezahlt", "completed||paid|completed||paid", s.paymentState(t, orderID)+"|"+s.paymentState(t, deletedOrderID))
	shareIDOf := func(orderID string) string {
		return s.queryText(t, `SELECT id FROM event_payment_shares
			WHERE payment_id = (SELECT id FROM event_payments WHERE paypal_order_id = $1)`, orderID)
	}
	s.exec(t, "DELETE FROM users WHERE id = $1", deleted.userID)
	s.exec(t, `WITH role AS (INSERT INTO roles (name) VALUES ('Erstattungskraft') RETURNING id),
		permissions AS (INSERT INTO role_permissions (role_id, permission)
			SELECT id, unnest(ARRAY['management.access', 'events.manage', 'payments.refund']) FROM role)
		INSERT INTO user_roles (user_id, role_id) SELECT $1, id FROM role`, refunder.userID)

	// Der Administrator handelt als die Erstattungskraft
	admin, adminID := s.adminClient, s.queryText(t, "SELECT id FROM users WHERE email = 'chef@example.org'")
	refundPath := "/management/events/" + eventID + "/attendees/" + paid.userID + "/refund"
	s.check(t, "Konto übernehmen", "/", admin.postHTMX(t, "/admin/users/"+refunder.userID+"/impersonate", nil).header("HX-Redirect"))
	s.paypalFake.SetRefundOutcome(paypaltest.OutcomeDeclined)
	s.check(t, "Während der Übernahme, PayPal lehnt ab",
		"409 PayPal hat die Erstattung abgelehnt. Es wurde nichts geändert – bitte prüfe die Zahlung bei PayPal.",
		codeAndError(admin.postHTMX(t, refundPath, nil)))
	s.paypalFake.SetRefundOutcome(paypaltest.OutcomeCompleted)
	s.check(t, "Während der Übernahme erstatten", "200", admin.postHTMX(t, refundPath, nil).code())
	s.check(t, "… auch den Anteil ohne Konto", "303 /management/events/"+eventID+"/payments",
		admin.post(t, "/management/events/"+eventID+"/payments/shares/"+shareIDOf(deletedOrderID)+"/refund", nil).codeAndRedirect())
	admin.post(t, "/impersonation/end", nil)

	logText, actors := appLog.String(), " by="+refunder.userID+" impersonator="+adminID+" "
	eventAndUser := "event=" + eventID + " user=" + paid.userID
	s.check(t, "Protokoll nennt beide Konten: abgelehnt, erstattet, Anteil ohne Konto", "1|1|1",
		has(logText, `msg="refunding a payment failed"`+actors+eventAndUser)+"|"+
			hasRegexp(logText, `(?m)msg="event payment refunded"`+actors+`.*`+eventAndUser)+"|"+
			hasRegexp(logText, `(?m)msg="event payment share refunded"`+actors+`.*share=`+shareIDOf(deletedOrderID)+` event=`+eventID))
	s.check(t, "… gespeichert ist das übernommene Konto", refunder.userID+"|"+refunder.userID, s.queryText(t, `
		SELECT string_agg(refunded_by_user_id::text, '|') FROM event_payment_shares WHERE event_id = $1`, eventID))
	s.exec(t, "DELETE FROM roles WHERE name = 'Erstattungskraft'")
}
