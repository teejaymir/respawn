//go:build e2e

package e2e

// Bereich „In PayPal erstattet“: zwei Vorgänge zugleich. Die Prüfungen ohne Gleichzeitigkeit und die Helfer stehen in
// payments_paypal_refund_test.go.

import (
	"context"
	"strconv"
	"testing"
	"time"

	"respawn/internal/payments"
)

// recordSide trägt in einem eigenen Dienst ein: So wartet der zweite Vorgang in der Datenbank und nicht schon vor der Schranke der App.
// amountCents 0 steht für die ganze Zahlung.
func (s *suite) recordSide(t *testing.T, orderID string, memberID, actorID int64, amountCents int) lockSide {
	t.Helper()
	service, actor := s.ownPaymentService(t, s.appLogger), s.actorOf(t, actorID)
	input := payments.PayPalRefundInput{AmountCents: amountCents, IsWholePayment: amountCents == 0,
		EventID:   s.lockID(t, "SELECT event_id FROM event_payments WHERE paypal_order_id = $1", orderID),
		PaymentID: s.lockID(t, "SELECT id FROM event_payments WHERE paypal_order_id = $1", orderID),
		ShareID: s.lockID(t, `SELECT event_payment_shares.id FROM event_payment_shares JOIN event_payments ON event_payments.id = payment_id
			WHERE paypal_order_id = $1 AND user_id = $2`, orderID, memberID)}
	return lockSide{"In PayPal erstattet eintragen", func(ctx context.Context) string {
		_, err := service.RecordPayPalRefund(ctx, actor, input)
		return outcomeOf(err)
	}}
}

// testPayPalRefundRaces lässt das Eintragen mit sich selbst und mit dem Löschen und Freigeben ineinanderlaufen.
func (s *suite) testPayPalRefundRaces(t *testing.T) {
	eventID := s.createEvent(t, "Eintragrennen 2030", "max_participants=50&min_age=0&max_tournament_tokens=0&entry_fee=25")
	requireID(t, "eintragrennen", eventID)
	numericEventID, _ := strconv.ParseInt(eventID, 10, 64)
	recorder := s.lockUser(t, "RennenOrga")
	idOf := func(member payer) int64 {
		id, _ := strconv.ParseInt(member.userID, 10, 64)
		return id
	}
	// payForTwo bezahlt für zwei neue Personen und liefert Order und IDs
	payForTwo := func(name string) (orderID string, firstID, secondID int64) {
		first, second := s.newPayer(t, name+"A"), s.newPayer(t, name+"B")
		orderID = s.payTogether(t, eventID, first, map[string]payer{name + "B": second})
		return orderID, idOf(first), idOf(second)
	}

	// 1. Zweimal dieselbe Person: Der zweite sieht, dass sie schon erstattet ist
	orderID, firstID, _ := payForTwo("RennenDoppelt")
	s.refundOutside(t, orderID, "50.00")
	won, lost := s.crossLocks(t, heldPayment(orderID), s.recordSide(t, orderID, firstID, recorder, 2500), s.recordSide(t, orderID, firstID, recorder, 2500))
	s.check(t, "Zweimal dieselbe Person: einer gelingt", "ok|"+payments.ErrNothingToRecord.Error()+"|completed|false|RennenDoppeltA:refunded:2500,RennenDoppeltB:completed:0",
		won+"|"+lost+"|"+s.recordedState(t, orderID))

	// 2. Zwei Personen, aber nur ein Eintritt ging zurück
	orderID, firstID, secondID := payForTwo("RennenZwei")
	s.refundOutside(t, orderID, "25.00")
	won, lost = s.crossLocks(t, heldPayment(orderID), s.recordSide(t, orderID, firstID, recorder, 2500), s.recordSide(t, orderID, secondID, recorder, 2500))
	s.check(t, "Zwei Personen, ein Eintritt: einer gelingt", "ok|invalid form fields: amount|completed|false|RennenZweiA:refunded:2500,RennenZweiB:completed:0",
		won+"|"+lost+"|"+s.recordedState(t, orderID))

	// 3. Alle Plätze freigeben: hält einen Platz und will den nächsten, das Eintragen nimmt sie andersherum
	orderID, firstID, secondID = payForTwo("RennenPlatz")
	third := s.lockUser(t, "RennenPlatzC")
	s.addAttendee(t, eventID, strconv.FormatInt(third, 10), "paid")
	planID := s.lockSeatingPlan(t, numericEventID, "Eintragkeller")
	for seatNumber, userID := range []int64{secondID, third, firstID} {
		s.exec(t, "INSERT INTO event_seats (event_id, seating_plan_id, seat_group, seat_number, user_id) VALUES ($1, $2, 'A', $3, $4)", eventID, planID, seatNumber+1, userID)
	}
	s.refundOutside(t, orderID, "50.00")
	cleared, recorded := s.crossLocks(t, heldRow{"SELECT 1 FROM event_seats WHERE event_id = $1 AND user_id = $2 FOR UPDATE", []any{eventID, third}},
		lockSide{"Alle Plätze freigeben", func(ctx context.Context) string {
			released, _, err := s.lockSeatService().ClearAll(ctx, numericEventID)
			return outcomeOf(err) + ":" + strconv.Itoa(len(released))
		}}, s.recordSide(t, orderID, firstID, recorder, 0))
	s.check(t, "Alle Plätze freigeben und eintragen: beides gelingt", "ok:3|ok|refunded|false|RennenPlatzA:refunded:2500,RennenPlatzB:refunded:2500",
		cleared+"|"+recorded+"|"+s.recordedState(t, orderID))

	// 4. Konto einer Person löschen, in beiden Richtungen
	orderID, firstID, secondID = payForTwo("RennenKonto")
	s.refundOutside(t, orderID, "50.00")
	deleted, recorded := s.crossLocks(t, s.heldRole(t, secondID), s.deleteAccount(t, secondID), s.recordSide(t, orderID, firstID, recorder, 0))
	s.check(t, "Konto löschen, dann eintragen: die Person ist ohne Konto erstattet", "/admin/users|ok|refunded|false|RennenKontoA:refunded:2500,-:refunded:2500",
		deleted+"|"+recorded+"|"+s.recordedState(t, orderID))
	orderID, firstID, secondID = payForTwo("RennenKontoSpaet")
	s.refundOutside(t, orderID, "50.00")
	recorded, deleted = s.crossLocks(t, heldAttendee(numericEventID, secondID), s.recordSide(t, orderID, firstID, recorder, 0), s.deleteAccount(t, secondID))
	s.check(t, "Eintragen, dann Konto löschen", "ok|/admin/users|refunded|false|RennenKontoSpaetA:refunded:2500,-:refunded:2500", recorded+"|"+deleted+"|"+s.recordedState(t, orderID))

	// 5. Das Konto, das einträgt, wird gerade gelöscht: eingetragen ohne Person
	orderID, firstID, _ = payForTwo("RennenGeht")
	s.refundOutside(t, orderID, "50.00")
	leaving := s.lockUser(t, "RennenOrgaGeht")
	recorded = s.duringDeletion(t, "DELETE FROM users WHERE id = $1", leaving, s.recordSide(t, orderID, firstID, leaving, 0))
	s.check(t, "Eintragen, während das eigene Konto gelöscht wird: ohne Person", "ok|refunded|2", recorded+"|"+
		s.queryText(t, "SELECT status FROM event_payments WHERE paypal_order_id = $1", orderID)+"|"+s.queryText(t, `SELECT count(*) FROM event_payment_shares
			WHERE payment_id = (SELECT id FROM event_payments WHERE paypal_order_id = $1) AND refunded_by_user_id IS NULL AND refunded_at IS NOT NULL`, orderID))

	s.testPayPalRefundSlots(t)
	s.testPayPalRefundGates(t)
	s.testPayPalRefundLockOrder(t)
	s.testRefundWhileStartingToCost(t)

	// 6. Zuletzt, weil es alle Zahlungen dieses Events mitnimmt: Das Event wird gerade gelöscht
	orderID, firstID, _ = payForTwo("RennenEvent")
	s.refundOutside(t, orderID, "50.00")
	path, form := s.recordPath(t, orderID, ""), formValues("share_id", s.shareIDIn(t, orderID, strconv.FormatInt(firstID, 10)), "is_whole_payment", "true")
	answer := s.duringDeletion(t, "DELETE FROM events WHERE id = $1", numericEventID, lockSide{"Eintragen", func(context.Context) string {
		return codeAndError(s.adminClient.postHTMX(t, path, form))
	}})
	s.check(t, "Eintragen, während das Event gelöscht wird: gibt es nicht", "404 Diese Zahlung gibt es nicht.", answer)
}

// testPayPalRefundSlots: Beide Transaktionsplätze sind belegt. Die Seite antwortet trotzdem, und Eintragen und Erstatten fragen PayPal, bevor
// sie auf einen Platz warten: Ein langsames PayPal hält so keine Zahler auf.
func (s *suite) testPayPalRefundSlots(t *testing.T) {
	eventID := s.createEvent(t, "Eintragplaetze 2030", "max_participants=50&min_age=0&max_tournament_tokens=0&entry_fee=25")
	requireID(t, "eintragplaetze", eventID)
	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	member := s.newPayer(t, "PlaetzeEintrag")
	orderID := s.payWithPayPal(t, member, eventID)
	s.refundOutside(t, orderID, "25.00")
	refunded := s.newPayer(t, "PlaetzeErstatten")
	refundedOrderID := s.payWithPayPal(t, refunded, eventID)

	// 1. Zwei Erstattungen halten die Plätze, weil ihre Zahlung gesperrt ist
	var releases []func()
	var refunds []chan string
	for _, name := range []string{"PlaetzeEins", "PlaetzeZwei"} {
		blocked := s.newPayer(t, name)
		holder := s.holdRow(t, ctx, heldPayment(s.payWithPayPal(t, blocked, eventID)))
		done := startSide(ctx, lockSide{"Erstatten " + name, func(context.Context) string {
			return s.adminClient.postHTMX(t, "/management/events/"+eventID+"/attendees/"+blocked.userID+"/refund", nil).code()
		}})
		s.check(t, name+" wartet auf die Zahlung", "1", boolText(waitBlockedBy(t, ctx, observer, holder.pid, done) != 0))
		releases, refunds = append(releases, holder.release), append(refunds, done)
	}

	// 2. Seite, Eintragen und Erstatten
	s.check(t, "Seite ohne freien Platz", "200|1", func() string {
		page := s.adminClient.get(t, s.recordPath(t, orderID, member.userID))
		return page.code() + "|" + has(page.Body, "vollständig zurückgezahlt")
	}())
	// untilAsked startet side und wartet, bis es PayPal nach der Order gefragt hat; das weiß nur der Fake
	untilAsked := func(orderID string, side lockSide) (done chan string, isAsked bool) {
		lookupsBefore, deadline := s.lookupsOfOrder(orderID), time.Now().Add(5*time.Second)
		done = startSide(ctx, side)
		for s.lookupsOfOrder(orderID) == lookupsBefore && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		return done, s.lookupsOfOrder(orderID) != lookupsBefore
	}
	recording, isAsked := untilAsked(orderID, lockSide{"Eintragen", func(context.Context) string { return s.recordEverything(t, orderID, member.userID).code() }})
	s.check(t, "Eintragen hat PayPal gefragt und wartet auf den Platz", "1|completed|false|PlaetzeEintrag:completed:0", boolText(isAsked)+"|"+s.recordedState(t, orderID))
	refunding, isAsked := untilAsked(refundedOrderID, lockSide{"Erstatten", func(context.Context) string { return s.refundThroughRespawn(t, eventID, refunded.userID).code() }})
	s.check(t, "Erstatten ebenso", "1|completed|false|PlaetzeErstatten:completed:0", boolText(isAsked)+"|"+s.recordedState(t, refundedOrderID))

	// 3. Plätze frei: alles geht zu Ende
	for _, release := range releases {
		release()
	}
	s.check(t, "Danach gelingt alles", "200|200|200|200", <-refunds[0]+"|"+<-refunds[1]+"|"+<-recording+"|"+<-refunding)
	s.check(t, "… beides gespeichert", "refunded|false|PlaetzeEintrag:refunded:2500|refunded|false|PlaetzeErstatten:refunded:2500",
		s.recordedState(t, orderID)+"|"+s.recordedState(t, refundedOrderID))
}

// testPayPalRefundGates: Zwei Klicks auf dieselbe Zahlung belegen zusammen höchstens einen Transaktionsplatz. Der zweite wartet vor der Schranke
// und nicht an der Datenbank, und andere Zahlungen kommen durch.
func (s *suite) testPayPalRefundGates(t *testing.T) {
	eventID := s.createEvent(t, "Eintragschranke 2030", "max_participants=50&min_age=0&max_tournament_tokens=0&entry_fee=25")
	requireID(t, "eintragschranke", eventID)
	for _, testCase := range []struct {
		name       string
		isRecorded bool
		wantSecond string // der zweite Klick, nachdem der erste gelungen ist
	}{
		{"SchrankeEintragen", true, "409"},
		{"SchrankeErstatten", false, "409"},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
		observer := s.connectForLocks(t, ctx)
		member, other := s.newPayer(t, testCase.name), s.newPayer(t, testCase.name+"Neben")
		orderID := s.payWithPayPal(t, member, eventID)
		s.payWithPayPal(t, other, eventID)
		click := lockSide{testCase.name, func(context.Context) string { return s.refundThroughRespawn(t, eventID, member.userID).code() }}
		if testCase.isRecorded {
			s.refundOutside(t, orderID, "25.00")
			click.run = func(context.Context) string { return s.recordEverything(t, orderID, member.userID).code() }
		}
		holder := s.holdRow(t, ctx, heldPayment(orderID))
		first := startSide(ctx, click)
		s.check(t, testCase.name+": der erste Klick wartet auf die Zahlung", "1", boolText(waitBlockedBy(t, ctx, observer, holder.pid, first) != 0))
		// Täte der zweite es auch, hätte er einen Platz. Dafür hat er eine Sekunde Zeit (wie in testPaymentReturnGate)
		second, waiterCount := startSide(ctx, click), "1"
		for deadline := time.Now().Add(time.Second); waiterCount == "1" && time.Now().Before(deadline); time.Sleep(lockPollInterval) {
			waiterCount = s.queryText(t, "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'")
		}
		s.check(t, "… der zweite wartet nicht auch an der Datenbank", "1", waiterCount)
		s.check(t, "… eine andere Zahlung kommt durch", "200", s.refundThroughRespawn(t, eventID, other.userID).code())
		holder.release()
		s.check(t, "… danach gelingt genau einer", "200|"+testCase.wantSecond+"|refunded|false|"+testCase.name+":refunded:2500", <-first+"|"+<-second+"|"+s.recordedState(t, orderID))
		_ = observer.Close(context.Background())
		cancel()
	}
}

// testPayPalRefundLockOrder: Das Eintragen sperrt die Anmeldungen vor dem Konto, das einträgt (Sperrfolge in .claude/rules/database.md). Eine
// Verklemmung ließe sich heute nicht zeigen, deshalb hält der Test eine Anmeldung und prüft, dass das Konto solange frei ist.
func (s *suite) testPayPalRefundLockOrder(t *testing.T) {
	eventID := s.createEvent(t, "Eintragfolge 2030", "max_participants=50&min_age=0&max_tournament_tokens=0&entry_fee=25")
	requireID(t, "eintragfolge", eventID)
	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	member, recorder := s.newPayer(t, "FolgePerson"), s.lockUser(t, "FolgeOrga")
	orderID := s.payWithPayPal(t, member, eventID)
	s.refundOutside(t, orderID, "25.00")
	holder := s.holdRow(t, ctx, heldRow{"SELECT 1 FROM event_attendees WHERE event_id = $1 AND user_id = $2 FOR UPDATE", []any{eventID, member.userID}})
	recording := startSide(ctx, s.recordSide(t, orderID, s.lockID(t, "SELECT id FROM users WHERE id = $1", member.userID), recorder, 0))
	s.check(t, "Eintragen wartet auf die Anmeldung", "1", boolText(waitBlockedBy(t, ctx, observer, holder.pid, recording) != 0))
	_, err := observer.Exec(ctx, "SELECT 1 FROM users WHERE id = $1 FOR UPDATE NOWAIT", recorder)
	s.check(t, "… und hält das Konto, das einträgt, noch nicht", "ok", outcomeOf(err))
	holder.release()
	s.check(t, "… danach gelingt es", "ok|refunded|false|FolgePerson:refunded:2500", <-recording+"|"+s.recordedState(t, orderID))
}
