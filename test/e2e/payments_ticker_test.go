//go:build e2e

package e2e

// Bereich „Zahlungen“, Teil Ticker: was eine Runde über PayPal weiß und was sie als geprüft vermerkt.

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"respawn/internal/payments"
	"respawn/internal/paypal/paypaltest"
)

// leaveOnlyForTicker sorgt dafür, dass die nächste Runde des Tickers nur die Zahlungen zu den Orders ansieht: Alle anderen offenen
// und nicht abgebuchten gelten als gerade geprüft. Die Runde nimmt sie in der Reihenfolge, in der sie begonnen wurden, die offenen
// zuerst. Nach einer nicht abgebuchten sieht der Ticker nur alle zehn Minuten, deshalb gilt sie als vor elf Minuten geprüft: Ohne
// Zeit (NULL) sähe er sie nie an.
func (s *suite) leaveOnlyForTicker(t *testing.T, orderIDs ...string) {
	t.Helper()
	s.exec(t, `UPDATE event_payments SET last_checked_at = now() - CASE WHEN paypal_order_id = ANY($1) THEN interval '11 minutes' ELSE interval '0' END
		WHERE status = 'not_captured'`, orderIDs)
	s.exec(t, `UPDATE event_payments SET last_checked_at = CASE WHEN paypal_order_id = ANY($1) THEN NULL ELSE now() END
		WHERE status IN ('created', 'pending')`, orderIDs)
}

// failAtPayPal lässt einen Start an einem gestörten PayPal scheitern und liefert den letzten Fehler, der danach dasteht.
func (s *suite) failAtPayPal(t *testing.T, member payer, eventID string) string {
	t.Helper()
	s.paypalFake.SetUnavailable(true)
	member.client.post(t, "/events/"+eventID+"/payment", nil)
	s.paypalFake.SetUnavailable(false)
	storedError := s.lastPayPalError(t)
	s.check(t, "Gestörter Start: letzter Fehler steht", "1", boolText(storedError != ""))
	return storedError
}

// testPaymentTickerWithoutAnswer prüft Runden, in denen der Ticker PayPal gar nicht fragt: Sie sagen nichts über die
// Verbindung, der letzte Fehler bleibt stehen. Erst eine Antwort löscht ihn.
func (s *suite) testPaymentTickerWithoutAnswer(t *testing.T) {
	eventID := s.createEvent(t, "Tickerparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "tickerparty", eventID)
	member := s.newPayer(t, "TickerFehler")
	s.attend(t, member, eventID)
	s.paypalFake.SetCaptureOutcome(paypaltest.OutcomePending)
	_, orderID := s.startPayment(t, member, eventID)
	member.client.get(t, s.approveAtPayPal(t, member, orderID))
	s.paypalFake.SetCaptureOutcome(paypaltest.OutcomeCompleted)
	other := s.newPayer(t, "TickerAndere")
	s.attend(t, other, eventID)
	_, busyOrderID := s.startPayment(t, other, eventID)
	busyReturnPath := s.approveAtPayPal(t, other, busyOrderID)
	failing := s.newPayer(t, "TickerStoerung")
	s.attend(t, failing, eventID)
	storedError := s.failAtPayPal(t, failing, eventID)
	runRoundFor := func(orderID string) {
		s.leaveOnlyForTicker(t, orderID)
		s.application.RunPaymentTasks(context.Background(), s.appLogger)
	}

	// 1. Die einzige Zahlung der Runde gehört zum anderen Modus: Der Ticker wartet nur
	s.exec(t, "UPDATE event_payments SET is_sandbox = false WHERE paypal_order_id = $1", orderID)
	runRoundFor(orderID)
	s.check(t, "Runde ohne Frage an PayPal: letzter Fehler bleibt", storedError, s.lastPayPalError(t))
	s.exec(t, "UPDATE event_payments SET is_sandbox = true WHERE paypal_order_id = $1", orderID)

	// 2. An der einzigen Zahlung der Runde arbeitet gerade ein Rückweg: Der Ticker überspringt sie
	storedError = s.failAtPayPal(t, failing, eventID)
	s.leaveOnlyForTicker(t, busyOrderID)
	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	holder := s.holdRow(t, ctx, heldPayment(busyOrderID))
	returned := startSide(ctx, s.returnSide(t, busyReturnPath))
	s.check(t, "Rückweg wartet auf die gehaltene Zahlung", "1", boolText(waitBlockedBy(t, ctx, observer, holder.pid, returned) != 0))
	s.application.RunPaymentTasks(context.Background(), s.appLogger)
	s.check(t, "Runde mit besetzter Zahlung: letzter Fehler bleibt", storedError, s.lastPayPalError(t))
	holder.release()
	s.check(t, "… der Rückweg schließt ab", "303 /events/"+eventID+"|completed||paid", <-returned+"|"+s.paymentState(t, busyOrderID))

	// 3. Eine Antwort von PayPal löscht den Fehler
	s.failAtPayPal(t, failing, eventID)
	runRoundFor(orderID)
	s.check(t, "Runde mit Antwort von PayPal: letzter Fehler gelöscht, Zahlung weiter ausstehend", "|pending||registered",
		s.lastPayPalError(t)+"|"+s.paymentState(t, orderID))
}

// testPaymentTickerNotApproved prüft eine Order, die bei der Abfrage genehmigt ist, bei der Abbuchung aber nicht: Sie bleibt
// offen und gilt als geprüft, sonst stünde sie in jeder Runde wieder vorn.
func (s *suite) testPaymentTickerNotApproved(t *testing.T) {
	eventID := s.createEvent(t, "Widerrufparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "widerrufparty", eventID)
	member := s.newPayer(t, "TickerWiderruf")
	s.attend(t, member, eventID)
	_, orderID := s.startPayment(t, member, eventID)
	s.check(t, "Order genehmigt", "1", boolText(orderID != "" && s.paypalFake.Approve(orderID)))
	s.paypalFake.SetCaptureOutcome(paypaltest.OutcomeNotApproved)
	s.leaveOnlyForTicker(t, orderID)
	s.application.RunPaymentTasks(context.Background(), s.appLogger)
	s.paypalFake.SetCaptureOutcome(paypaltest.OutcomeCompleted)
	s.check(t, "Genehmigt, aber nicht abbuchbar: offen und geprüft", "created||registered|true", s.paymentState(t, orderID)+"|"+
		s.queryText(t, "SELECT (last_checked_at IS NOT NULL)::text FROM event_payments WHERE paypal_order_id = $1", orderID))
}

// testPaymentTickerOutdatedList: Der Ticker liest am Anfang der Runde alle offenen Zahlungen. Bis er bei einer ankommt, kann ihr
// Rückweg sie längst entschieden haben. Er richtet sich dann nach dem neuen Stand: Eine Zahlung, deren Geld PayPal hält, gibt er
// nie auf, sonst könnte die Person ein zweites Mal bezahlen.
func (s *suite) testPaymentTickerOutdatedList(t *testing.T) {
	eventID := s.createEvent(t, "Altstandparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "altstandparty", eventID)
	start := func(nickname string) (member payer, orderID, returnPath string) {
		member = s.newPayer(t, nickname)
		s.attend(t, member, eventID)
		_, orderID = s.startPayment(t, member, eventID)
		return member, orderID, s.approveAtPayPal(t, member, orderID)
	}

	// 1. Der Store selbst: Ohne Buchungsnummer verfällt eine Zahlung in Prüfung nie
	direct, directOrderID, directReturnPath := start("AltstandDirekt")
	s.paypalFake.SetCaptureOutcome(paypaltest.OutcomePending)
	direct.client.get(t, directReturnPath)
	s.paypalFake.SetCaptureOutcome(paypaltest.OutcomeCompleted)
	s.check(t, "PayPal prüft noch", "pending||registered", s.paymentState(t, directOrderID))
	paymentID := s.lockID(t, "SELECT id FROM event_payments WHERE paypal_order_id = $1", directOrderID)
	s.check(t, "Zahlung in Prüfung aufgeben: bleibt in Prüfung", "ok|pending||registered",
		outcomeOf(payments.NewStore(s.db).MarkExpired(context.Background(), paymentID))+"|"+s.paymentState(t, directOrderID))

	// 2. Eine Runde mit drei Zahlungen: Sie hängt an der ersten, die beiden anderen sind über 72 Stunden alt und offen
	_, firstOrderID, _ := start("AltstandErste")
	pending, pendingOrderID, pendingReturnPath := start("AltstandPrueft")
	paid, paidOrderID, paidReturnPath := start("AltstandBezahlt")
	s.exec(t, "UPDATE event_payments SET created_at = now() - interval '73 hours' WHERE paypal_order_id = ANY($1)", []string{pendingOrderID, paidOrderID})
	s.leaveOnlyForTicker(t, firstOrderID, pendingOrderID, paidOrderID)
	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	holder := s.holdRow(t, ctx, heldPayment(firstOrderID))
	tickerLog := &lockedBuffer{}
	ticker := startSide(ctx, lockSide{name: "Ticker", run: func(ctx context.Context) string {
		s.application.RunPaymentTasks(ctx, slog.New(slog.NewTextHandler(tickerLog, nil)))
		return "fertig"
	}})
	s.check(t, "Der Ticker wartet auf die erste Zahlung", "1", boolText(waitBlockedBy(t, ctx, observer, holder.pid, ticker) != 0))

	// 3. Inzwischen kommen beide Personen von PayPal zurück
	s.paypalFake.SetCaptureOutcome(paypaltest.OutcomePending)
	pending.client.get(t, pendingReturnPath)
	s.paypalFake.SetCaptureOutcome(paypaltest.OutcomeCompleted)
	paid.client.get(t, paidReturnPath)
	s.check(t, "Rückwege während der Runde: eine in Prüfung, eine bezahlt", "pending||registered|completed||paid",
		s.paymentState(t, pendingOrderID)+"|"+s.paymentState(t, paidOrderID))
	holder.release()
	s.check(t, "Runde fertig, erste Zahlung abgeschlossen", "fertig|completed||paid", <-ticker+"|"+s.paymentState(t, firstOrderID))
	s.check(t, "… die in Prüfung bleibt es, die bezahlte bleibt bezahlt", "pending||registered|completed||paid",
		s.paymentState(t, pendingOrderID)+"|"+s.paymentState(t, paidOrderID))
	_, counts, _ := strings.Cut(strings.TrimSpace(tickerLog.String()), `msg="open payments checked" `)
	s.check(t, "… der Bericht zählt nichts als verfallen", "checked=3 completed=1 expired=0", counts)
}

// ---------- Eine gestörte Zahlung, ein gestörtes PayPal ----------

// startApproved meldet eine neue Person an und lässt sie bei PayPal bestätigen; zurückgekehrt ist sie nicht.
func (s *suite) startApproved(t *testing.T, nickname, eventID string) (orderID string) {
	t.Helper()
	member := s.newPayer(t, nickname)
	s.attend(t, member, eventID)
	_, orderID = s.startPayment(t, member, eventID)
	s.check(t, nickname+": bei PayPal bestätigt", "1", boolText(orderID != "" && s.paypalFake.Approve(orderID)))
	return orderID
}

// refuseThenCapture lässt eine Abbuchung hängen, bis ihr Event voll ist und der Ticker sie absagt. Danach bucht PayPal doch ab: Der
// nächste Blick des Tickers fände das Geld.
func (s *suite) refuseThenCapture(t *testing.T, nickname, eventID string) (orderID string) {
	t.Helper()
	orderID, _ = s.startHangingCapture(t, s.newPayer(t, nickname), eventID, nil)
	s.addAttendee(t, eventID, s.newPayer(t, nickname+"Letzter").userID, "paid")
	s.runTickerFor(t, orderID)
	s.check(t, nickname+": abgesagt, danach bucht PayPal ab", "not_captured|event_full|registered|1",
		s.paymentState(t, orderID)+"|"+boolText(s.paypalFake.FinishLateCapture(orderID)))
	return orderID
}

// isJustChecked liefert "true", wenn der letzte Blick des Tickers auf die Zahlung zur Order höchstens eine Minute her ist.
func (s *suite) isJustChecked(t *testing.T, orderID string) string {
	t.Helper()
	return s.queryText(t, `SELECT COALESCE(last_checked_at > now() - interval '1 minute', false)::text
		FROM event_payments WHERE paypal_order_id = $1`, orderID)
}

// namesPayment liefert "1", wenn der letzte Fehler unter Admin → PayPal die Zahlung zur Order nennt.
func (s *suite) namesPayment(t *testing.T, orderID string) string {
	t.Helper()
	return has(s.lastPayPalError(t), "checking payment "+s.queryText(t, "SELECT id FROM event_payments WHERE paypal_order_id = $1", orderID)+": ")
}

// testPaymentTickerBrokenOrder: PayPal antwortet zu einer einzelnen Order immer mit einem Fehler. Die anderen Zahlungen warten nicht auf
// sie, auch nicht die Suche nach späten Abbuchungen, die erst nach den offenen Zahlungen kommt.
func (s *suite) testPaymentTickerBrokenOrder(t *testing.T) {
	eventID := s.createEvent(t, "Störorderparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "störorderparty", eventID)
	fullEventID := s.createEvent(t, "Störspätparty 2030", "max_participants=1&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "störspätparty", fullEventID)
	lateOrderID := s.refuseThenCapture(t, "StoerSpaet", fullEventID)
	brokenOrderID, nextOrderID := s.startApproved(t, "StoerOrder", eventID), s.startApproved(t, "StoerDahinter", eventID)

	s.paypalFake.SetOrderUnavailable(brokenOrderID, true)
	s.leaveOnlyForTicker(t, brokenOrderID, nextOrderID, lateOrderID)
	round := s.runOwnTicker(t)
	s.check(t, "Gestörte Order vorn: die dahinter wird in derselben Runde bezahlt", "completed||paid", s.paymentState(t, nextOrderID))
	s.check(t, "… die späte Abbuchung wird gefunden", "expired||registered|true|false", s.lostCaptureState(t, lateOrderID))
	s.check(t, "… die gestörte bleibt offen und ist geprüft", "created||registered|true", s.paymentState(t, brokenOrderID)+"|"+s.isJustChecked(t, brokenOrderID))
	s.check(t, "… die Runde meldet den Fehler, der letzte Fehler nennt die Zahlung", "0|1",
		boolText(round.outcome == "ok")+"|"+s.namesPayment(t, brokenOrderID))

	s.paypalFake.SetOrderUnavailable(brokenOrderID, false)
	s.leaveOnlyForTicker(t, brokenOrderID)
	round = s.runOwnTicker(t)
	s.check(t, "PayPal antwortet wieder: bezahlt, kein letzter Fehler", "ok|completed||paid|", round.outcome+"|"+s.paymentState(t, brokenOrderID)+"|"+s.lastPayPalError(t))
}

// testPaymentTickerBrokenCapture ist dasselbe mit einer Zahlung in Prüfung: Die gibt der Ticker nie auf, sie hielte die anderen für immer auf.
func (s *suite) testPaymentTickerBrokenCapture(t *testing.T) {
	eventID := s.createEvent(t, "Störprüfparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "störprüfparty", eventID)
	s.paypalFake.SetCaptureOutcome(paypaltest.OutcomePending)
	pendingOrderID := s.payWithPayPal(t, s.newPayer(t, "StoerPrueft"), eventID)
	s.paypalFake.SetCaptureOutcome(paypaltest.OutcomeCompleted)
	s.check(t, "PayPal prüft noch", "pending||registered", s.paymentState(t, pendingOrderID))
	nextOrderID := s.startApproved(t, "StoerPrueftDahinter", eventID)
	captureID := s.captureOfOrder(pendingOrderID)

	s.paypalFake.SetCaptureUnavailable(captureID, true)
	s.leaveOnlyForTicker(t, pendingOrderID, nextOrderID)
	s.runOwnTicker(t)
	s.check(t, "Gestörte Abbuchung vorn: die Zahlung dahinter wird bezahlt", "completed||paid", s.paymentState(t, nextOrderID))
	s.check(t, "… die gestörte bleibt in Prüfung, ist geprüft und steht im letzten Fehler", "pending||registered|true|1",
		s.paymentState(t, pendingOrderID)+"|"+s.isJustChecked(t, pendingOrderID)+"|"+s.namesPayment(t, pendingOrderID))

	s.paypalFake.SetCaptureUnavailable(captureID, false)
	s.check(t, "PayPal gibt das Geld frei", "1", boolText(s.paypalFake.CompletePendingCapture(captureID)))
	s.leaveOnlyForTicker(t, pendingOrderID)
	s.runOwnTicker(t)
	s.check(t, "… bezahlt, kein letzter Fehler", "completed||paid|", s.paymentState(t, pendingOrderID)+"|"+s.lastPayPalError(t))
}

// testPaymentTickerTwoBroken: Nach zwei Ausfällen fragt der Ticker in dieser Runde nach keiner offenen Zahlung mehr, nach späten
// Abbuchungen sucht er trotzdem. Die nächste Runde beginnt mit denen, die nicht dran waren, auch wenn die gestörten wieder fällig sind.
func (s *suite) testPaymentTickerTwoBroken(t *testing.T) {
	eventID := s.createEvent(t, "Störpaarparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "störpaarparty", eventID)
	fullEventID := s.createEvent(t, "Störpaarspätparty 2030", "max_participants=1&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "störpaarspätparty", fullEventID)
	lateOrderID := s.refuseThenCapture(t, "StoerpaarSpaet", fullEventID)
	brokenOrderIDs := []string{s.startApproved(t, "StoerpaarA", eventID), s.startApproved(t, "StoerpaarB", eventID)}
	nextOrderID := s.startApproved(t, "StoerpaarDahinter", eventID)
	for _, orderID := range brokenOrderIDs {
		s.paypalFake.SetOrderUnavailable(orderID, true)
	}
	s.leaveOnlyForTicker(t, append([]string{nextOrderID, lateOrderID}, brokenOrderIDs...)...)
	lookups := s.lookupsOfOrder(nextOrderID)
	s.runOwnTicker(t)
	s.check(t, "Zwei gestörte vorn: beide geprüft, nach der dritten nicht gefragt", "true|true|false|"+lookups,
		s.isJustChecked(t, brokenOrderIDs[0])+"|"+s.isJustChecked(t, brokenOrderIDs[1])+"|"+s.isJustChecked(t, nextOrderID)+"|"+s.lookupsOfOrder(nextOrderID))
	s.check(t, "… die späte Abbuchung wird in derselben Runde gefunden", "expired||registered|true|false", s.lostCaptureState(t, lateOrderID))

	s.exec(t, "UPDATE event_payments SET last_checked_at = last_checked_at - interval '2 minutes' WHERE paypal_order_id = ANY($1)", brokenOrderIDs)
	s.runOwnTicker(t)
	s.check(t, "Zwei Minuten später: die dritte ist zuerst dran und wird bezahlt", "completed||paid", s.paymentState(t, nextOrderID))

	for _, orderID := range brokenOrderIDs {
		s.paypalFake.SetOrderUnavailable(orderID, false)
	}
	s.leaveOnlyForTicker(t, brokenOrderIDs...)
	s.runOwnTicker(t)
	s.check(t, "PayPal antwortet wieder: beide bezahlt, kein letzter Fehler", "completed||paid|completed||paid|",
		s.paymentState(t, brokenOrderIDs[0])+"|"+s.paymentState(t, brokenOrderIDs[1])+"|"+s.lastPayPalError(t))
}

// testPaymentTickerCapturesDown: PayPal zeigt Orders, bucht aber nichts ab. Antworten zwischen den Ausfällen verlängern die Runde nicht:
// Jede hängende Abbuchung hält das Event bis zur Zeitüberschreitung gesperrt.
func (s *suite) testPaymentTickerCapturesDown(t *testing.T) {
	eventID := s.createEvent(t, "Störbuchparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "störbuchparty", eventID)
	startUnconfirmed := func(nickname string) (orderID string) {
		member := s.newPayer(t, nickname)
		s.attend(t, member, eventID)
		_, orderID = s.startPayment(t, member, eventID)
		return orderID
	}
	orderIDs := []string{s.startApproved(t, "StoerbuchA", eventID), startUnconfirmed("StoerbuchOffenA"), s.startApproved(t, "StoerbuchB", eventID),
		startUnconfirmed("StoerbuchOffenB"), s.startApproved(t, "StoerbuchC", eventID)}
	s.leaveOnlyForTicker(t, orderIDs...)
	s.paypalFake.SetCaptureOutcome(paypaltest.OutcomeUnavailable)
	s.runOwnTicker(t)
	s.paypalFake.SetCaptureOutcome(paypaltest.OutcomeCompleted)
	checked := make([]string, len(orderIDs))
	for i, orderID := range orderIDs {
		checked[i] = s.isJustChecked(t, orderID)
	}
	s.check(t, "Abbuchen gestört: nach zwei Ausfällen ist Schluss, trotz Antworten dazwischen", "true,true,true,false,false", strings.Join(checked, ","))

	s.leaveOnlyForTicker(t, orderIDs...)
	s.runOwnTicker(t)
	s.check(t, "PayPal bucht wieder ab: alle drei bezahlt, kein letzter Fehler", "completed||paid|completed||paid|completed||paid|",
		s.paymentState(t, orderIDs[0])+"|"+s.paymentState(t, orderIDs[2])+"|"+s.paymentState(t, orderIDs[4])+"|"+s.lastPayPalError(t))
	s.exec(t, "DELETE FROM event_payments WHERE event_id = $1 AND status = 'created'", eventID)
}

// testPaymentTickerOutage: PayPal ist ganz ausgefallen. Die Runde gibt nach zwei offenen Zahlungen auf, und die Suche nach späten
// Abbuchungen verbraucht dabei keinen Blick: Es wäre der letzte, und niemand erführe von dem Geld.
func (s *suite) testPaymentTickerOutage(t *testing.T) {
	eventID := s.createEvent(t, "Ausfallparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "ausfallparty", eventID)
	fullEventID := s.createEvent(t, "Ausfallspätparty 2030", "max_participants=1&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "ausfallspätparty", fullEventID)
	lateOrderID := s.refuseThenCapture(t, "AusfallSpaet", fullEventID)
	orderIDs := []string{s.startApproved(t, "AusfallA", eventID), s.startApproved(t, "AusfallB", eventID), s.startApproved(t, "AusfallC", eventID)}
	s.leaveOnlyForTicker(t, orderIDs...)
	s.exec(t, `UPDATE event_payments SET updated_at = now() - interval '25 hours', last_checked_at = now() - interval '2 hours'
		WHERE paypal_order_id = $1`, lateOrderID)

	s.paypalFake.SetUnavailable(true)
	round := s.runOwnTicker(t)
	s.paypalFake.SetUnavailable(false)
	s.check(t, "Ausfall: Fehler, zwei offene geprüft, die dritte und die nicht abgebuchte nicht", "0|true|true|false|false",
		boolText(round.outcome == "ok")+"|"+s.isJustChecked(t, orderIDs[0])+"|"+s.isJustChecked(t, orderIDs[1])+"|"+
			s.isJustChecked(t, orderIDs[2])+"|"+s.isJustChecked(t, lateOrderID))
	s.check(t, "… der letzte Fehler steht", "1", has(s.lastPayPalError(t), "503"))

	round = s.runOwnTicker(t)
	s.check(t, "PayPal ist zurück: die dritte wird bezahlt, das späte Geld gefunden, kein letzter Fehler", "ok|completed||paid|expired||registered|true|false|",
		round.outcome+"|"+s.paymentState(t, orderIDs[2])+"|"+s.lostCaptureState(t, lateOrderID)+"|"+s.lastPayPalError(t))
	s.leaveOnlyForTicker(t, orderIDs[:2]...)
	s.runOwnTicker(t)
	s.check(t, "… danach auch die beiden ersten", "completed||paid|completed||paid", s.paymentState(t, orderIDs[0])+"|"+s.paymentState(t, orderIDs[1]))
}

// testPaymentTickerStopped: Der Server stoppt, während der Ticker an einer Zahlung wartet. Das sagt nichts über PayPal und die Zahlung:
// keine Warnung, kein Blick gezählt, kein letzter Fehler.
func (s *suite) testPaymentTickerStopped(t *testing.T) {
	eventID := s.createEvent(t, "Stoppparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "stoppparty", eventID)
	orderID := s.startApproved(t, "TickerStopp", eventID)
	s.leaveOnlyForTicker(t, orderID)
	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	holder := s.holdRow(t, ctx, heldPayment(orderID))
	tickerLog := &lockedBuffer{}
	service := s.ownPaymentService(t, slog.New(slog.NewTextHandler(tickerLog, nil)))
	serverContext, stopServer := context.WithCancel(ctx)
	defer stopServer()
	ticker := startSide(serverContext, lockSide{name: "Ticker", run: func(ctx context.Context) string {
		_, err := service.RunOpenPaymentChecks(ctx)
		return outcomeOf(err)
	}})
	s.check(t, "Der Ticker wartet auf die Zahlung", "1", boolText(waitBlockedBy(t, ctx, observer, holder.pid, ticker) != 0))
	stopServer()
	s.check(t, "Server stoppt: Runde abgebrochen, nichts im Log", context.Canceled.Error()+"|", <-ticker+"|"+tickerLog.String())
	s.check(t, "… offen, nicht geprüft, kein letzter Fehler", "created||registered|false|",
		s.paymentState(t, orderID)+"|"+s.isJustChecked(t, orderID)+"|"+s.lastPayPalError(t))
	holder.release()
	s.runOwnTicker(t)
	s.check(t, "Nach dem Neustart: bezahlt", "completed||paid", s.paymentState(t, orderID))
}
