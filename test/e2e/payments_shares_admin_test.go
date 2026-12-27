//go:build e2e

package e2e

// Bereich „Zahlungen“, Teil „Sicht der Orga auf Zahlungen für mehrere Personen“: die Zahlungsliste
// (Verwaltung → Events → PayPal-Zahlungen) zeigt eine Zahlung mit allen Personen, Teil-Erstattungen
// über die Teilnehmerliste (je Anteil eine eigene Request-Id), das Erstatten eines Anteils ohne Konto
// über die Zahlungsliste (POST …/payments/shares/{id}/refund), Gegenproben, Escaping und die Seite
// in allen Status. Läuft innerhalb von testPayments (PayPal ist an); Mailserver an und am Ende wieder aus.

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/mail/mailtest"
	"respawn/internal/paypal/paypaltest"
)

// testPaymentSharesAdmin prüft die Zahlungsliste der Orga für Zahlungen mit mehreren Personen und
// das Erstatten eines Anteils ohne Konto. Eigene Konten (Präfix Ps) und Events (Anteilparty).
func (s *suite) testPaymentSharesAdmin(t *testing.T) {
	admin, orga, anonymous, fake := s.adminClient, s.orgaClient, s.anonymous, s.paypalFake
	ctx := context.Background()
	fake.SetCaptureOutcome(paypaltest.OutcomeCompleted)
	fake.SetRefundOutcome(paypaltest.OutcomeCompleted)
	defer fake.SetRefundOutcome(paypaltest.OutcomeCompleted)

	// ---------- Mailserver auf Fake-SMTP ----------
	mailFake, err := mailtest.NewServer(mailtest.Options{})
	if err != nil {
		t.Fatalf("fake-smtp starten: %v", err)
	}
	defer mailFake.Close()
	mailForm := formValues("host", mailFake.Host(), "port", strconv.Itoa(mailFake.Port()), "encryption", "none",
		"from_address", "respawn@respawn.test", "from_name", "Respawn E2E")
	mailForm.Set("is_enabled", "on")
	s.check(t, "Mailserver an", "/admin/settings/mail", admin.postHTMX(t, "/admin/settings/mail", mailForm).header("HX-Redirect"))
	defer func() {
		mailForm.Del("is_enabled")
		admin.postHTMX(t, "/admin/settings/mail", mailForm)
	}()
	s.application.RunNotificationTasks(ctx, s.appLogger) // Grundlinie

	// ---------- Hilfen ----------
	eventID := s.createEvent(t, "Anteilparty 2032", "max_participants=50&min_age=0&max_tournament_tokens=0&entry_fee=25")
	requireID(t, "anteilparty", eventID)
	listPath := "/management/events/" + eventID + "/payments"
	pay := func(buyer payer, nicknames ...string) string {
		t.Helper()
		form := formValues()
		for _, nickname := range nicknames {
			form.Add("nickname", nickname)
		}
		_, orderID := s.startPaymentWithForm(t, buyer, eventID, form)
		if orderID == "" {
			t.Fatalf("keine order für den start der zahlung")
		}
		returnPath := s.approveAtPayPal(t, buyer, orderID)
		if returnPath == "" {
			t.Fatalf("rückweg fehlt für order %s", orderID)
		}
		buyer.client.get(t, returnPath)
		return orderID
	}
	paymentIDOf := func(orderID string) string {
		id := s.queryText(t, "SELECT id FROM event_payments WHERE paypal_order_id=$1", orderID)
		requireID(t, "zahlung "+orderID, id)
		return id
	}
	shareIDOf := func(orderID, nickname string) string {
		id := s.queryText(t, `SELECT event_payment_shares.id FROM event_payment_shares
			JOIN event_payments ON event_payments.id = event_payment_shares.payment_id
			JOIN users ON users.id = event_payment_shares.user_id
			WHERE event_payments.paypal_order_id=$1 AND users.nickname=$2`, orderID, nickname)
		requireID(t, "anteil "+nickname, id)
		return id
	}
	refundKeyOf := func(shareID string) string {
		return "refund-" + s.queryText(t, "SELECT refund_request_key FROM event_payment_shares WHERE id=$1", shareID)
	}
	refundViaAttendeeList := func(member payer) string {
		return admin.postHTMX(t, "/management/events/"+eventID+"/attendees/"+member.userID+"/refund", nil).code()
	}
	refundsAtStart := len(fake.Refunds())
	refundCount := func() int { return len(fake.Refunds()) - refundsAtStart }
	lastRefund := func() paypaltest.Refund {
		refunds := fake.Refunds()
		return refunds[len(refunds)-1]
	}
	captureStatusOf := func(orderID string) string {
		for _, capture := range fake.Captures() {
			if capture.OrderID == orderID {
				return capture.Status
			}
		}
		return ""
	}
	// rowOf liefert die Zeile der Zahlung aus der Liste ("" ohne)
	rowOf := func(page, paymentID string) string {
		_, row, _ := strings.Cut(page, `id="payment-`+paymentID+`"`)
		row, _, _ = strings.Cut(row, "</tr>")
		return row
	}

	// ---------- (1) Eine Zahlung für drei Personen: eine Zeile mit allen ----------
	buyer, anna, bert := s.newPayer(t, "PsKaeufer"), s.newPayer(t, "PsAnna"), s.newPayer(t, "PsBert")
	for _, member := range []payer{buyer, anna, bert} {
		s.attend(t, member, eventID)
	}
	order := pay(buyer, "PsAnna", "PsBert")
	paymentID := paymentIDOf(order)
	s.check(t, "(1) alle drei bezahlt", "completed|PsAnna=paid,PsBert=paid,PsKaeufer=paid",
		s.queryText(t, "SELECT status FROM event_payments WHERE id=$1", paymentID)+"|"+s.attendeeStatuses(t, eventID, "PsAnna", "PsBert", "PsKaeufer"))
	page := admin.get(t, listPath).Body
	row := rowOf(page, paymentID)
	s.check(t, "(1) Liste: eine Zeile mit Zahler-Link, drei Personen, Summe 75,00 €, Status bezahlt", "1|1|1|1|1|1|1",
		strconv.Itoa(strings.Count(page, `id="payment-`+paymentID+`"`))+"|"+has(row, `href="/admin/users/`+buyer.userID+`"`)+"|"+has(row, "PsAnna")+"|"+
			has(row, "PsBert")+"|"+has(row, "PsKaeufer")+"|"+has(row, "75,00\u00a0€")+"|"+has(row, "bezahlt</span>"))
	s.check(t, "(1) Liste: Personen mit Konto verweisen auf die Teilnehmerliste, kein Erstatten-Knopf", "3|0",
		strconv.Itoa(strings.Count(row, "Erstattung über die Teilnehmerliste"))+"|"+strconv.Itoa(strings.Count(row, "/payments/shares/")))

	// ---------- (2) Teil-Erstattung über die Teilnehmerliste ----------
	annaShare, bertShare, buyerShare := shareIDOf(order, "PsAnna"), shareIDOf(order, "PsBert"), shareIDOf(order, "PsKaeufer")
	s.check(t, "(2) Erstatten (Anna): 200", "200", refundViaAttendeeList(anna))
	first := lastRefund()
	s.check(t, "(2) genau eine Erstattung über den Betrag eines Eintritts mit dem Schlüssel von Annas Anteil", "1|25.00|"+refundKeyOf(annaShare),
		strconv.Itoa(refundCount())+"|"+first.Amount+"|"+first.RequestID)
	s.check(t, "(2) Anna erstattet, die anderen bezahlt; Zahlung noch abgeschlossen", "PsAnna:refunded:,PsBert:completed:,PsKaeufer:completed:|completed",
		s.sharesOfOrder(t, order)+"|"+s.queryText(t, "SELECT status FROM event_payments WHERE id=$1", paymentID))
	row = rowOf(admin.get(t, listPath).Body, paymentID)
	s.check(t, "(2) Liste: „teilweise erstattet“ und „erstattet“ bei Anna", "1|1",
		has(row, "teilweise erstattet")+"|"+has(row, ">erstattet "))
	bertResult := refundViaAttendeeList(bert)
	second := lastRefund()
	s.check(t, "(2) Erstatten (Bert): 200, zweite Erstattung mit eigenem Schlüssel", "200|2|"+refundKeyOf(bertShare)+"|1",
		bertResult+"|"+strconv.Itoa(refundCount())+"|"+second.RequestID+"|"+strconv.Itoa(boolToInt(second.RequestID != first.RequestID)))
	s.check(t, "(2) nach der zweiten: Zahlung noch abgeschlossen, Capture teilweise erstattet", "completed|PARTIALLY_REFUNDED",
		s.queryText(t, "SELECT status FROM event_payments WHERE id=$1", paymentID)+"|"+captureStatusOf(order))
	s.check(t, "(2) Erstatten (Käufer): 200, Zahlung erstattet, Capture REFUNDED, drei Erstattungen mit drei Schlüsseln", "200|refunded|REFUNDED|3|"+refundKeyOf(buyerShare),
		refundViaAttendeeList(buyer)+"|"+s.queryText(t, "SELECT status FROM event_payments WHERE id=$1", paymentID)+"|"+captureStatusOf(order)+"|"+
			strconv.Itoa(refundCount())+"|"+lastRefund().RequestID)
	row = rowOf(admin.get(t, listPath).Body, paymentID)
	s.check(t, "(2) Liste: Status erstattet, nicht „teilweise“", "1|0", has(row, "erstattet</span>")+"|"+has(row, "teilweise erstattet"))

	// ---------- (3) Gelöschtes Konto: Anteil über die Zahlungsliste erstatten ----------
	buyer2, recipient := s.newPayer(t, "PsKaeufer2"), s.newPayer(t, "PsEmpfaenger")
	s.exec(t, "UPDATE users SET email_confirmed_at = now() WHERE id=$1", buyer2.userID)
	buyer2Email := "pskaeufer2@zahlung.example.org"
	s.attend(t, buyer2, eventID)
	s.attend(t, recipient, eventID)
	order2 := pay(buyer2, "PsEmpfaenger")
	payment2 := paymentIDOf(order2)
	recipientShare, buyer2Share := shareIDOf(order2, "PsEmpfaenger"), shareIDOf(order2, "PsKaeufer2")
	s.exec(t, "DELETE FROM users WHERE id=$1", recipient.userID)
	s.check(t, "(3) Empfänger gelöscht: Anteil ohne Konto, bezahlt", "|completed", s.queryText(t, "SELECT COALESCE(user_id::text, '') FROM event_payment_shares WHERE id=$1", recipientShare)+"|"+
		s.queryText(t, "SELECT status FROM event_payment_shares WHERE id=$1", recipientShare))
	shareRefundPath := func(shareID string) string { return listPath + "/shares/" + shareID + "/refund" }
	page = admin.get(t, listPath+"?status=completed").Body
	row = rowOf(page, payment2)
	s.check(t, "(3) Liste: „gelöschtes Konto“, Knopf nur für diesen Anteil mit Rückfrage und Filter", "1|1|0|1|1",
		has(row, "gelöschtes Konto")+"|"+has(row, `hx-post="`+shareRefundPath(recipientShare)+`?status=completed"`)+"|"+has(row, "/shares/"+buyer2Share+"/")+"|"+
			has(row, "per PayPal an den Zahler erstatten?")+"|"+has(row, "Erstattung über die Teilnehmerliste"))
	s.check(t, "(3) Orga ohne payments.refund sieht keinen Knopf", "0", has(orga.get(t, listPath).Body, "/payments/shares/"))
	refundsBefore := refundCount()
	refunded := admin.post(t, shareRefundPath(recipientShare)+"?status=completed", nil)
	s.check(t, "(3) Erstatten: Weiterleitung auf die gefilterte Liste", "303 "+listPath+"?status=completed", refunded.codeAndRedirect())
	s.check(t, "(3) Fake: eine neue Erstattung über 25,00 mit dem Schlüssel des Anteils", "1|25.00|"+refundKeyOf(recipientShare),
		strconv.Itoa(refundCount()-refundsBefore)+"|"+lastRefund().Amount+"|"+lastRefund().RequestID)
	s.check(t, "(3) Anteil erstattet, Käufer bleibt bezahlt, Zahlung abgeschlossen", "refunded|completed|completed|paid",
		s.queryText(t, "SELECT status FROM event_payment_shares WHERE id=$1", recipientShare)+"|"+s.queryText(t, "SELECT status FROM event_payment_shares WHERE id=$1", buyer2Share)+"|"+
			s.queryText(t, "SELECT status FROM event_payments WHERE id=$1", payment2)+"|"+s.queryText(t, "SELECT status FROM event_attendees WHERE event_id=$1 AND user_id=$2", eventID, buyer2.userID))
	afterPage := admin.get(t, listPath+"?status=completed").Body
	row = rowOf(afterPage, payment2)
	s.check(t, "(3) Liste danach: Meldung mit Betrag, teilweise erstattet, kein Knopf mehr", "1|1|0",
		has(afterPage, "an den Zahler erstattet.")+"|"+has(row, "teilweise erstattet")+"|"+has(row, "/payments/shares/"))
	s.application.RunNotificationTasks(ctx, s.appLogger)
	erstattungMails := 0
	for _, message := range mailFake.MessagesTo(buyer2Email) {
		if strings.HasPrefix(message.Header("Subject"), "Erstattung an dich: Anteilparty 2032") {
			erstattungMails++
			s.check(t, "(3) Mail „Erstattung an dich“ ohne Namen, mit PayPal-Konto", "1|0", has(message.Text(), "dein PayPal-Konto")+"|"+has(message.Text(), "PsEmpfaenger"))
		}
	}
	s.check(t, "(3) Käufer bekommt genau eine Mail „Erstattung an dich“", "1", strconv.Itoa(erstattungMails))

	// ---------- (4) Gegenproben der neuen Route ----------
	otherEventShare := s.queryText(t, "SELECT id FROM event_payment_shares WHERE event_id <> $1 ORDER BY id LIMIT 1", eventID)
	requireID(t, "anteil eines anderen events", otherEventShare)
	countBefore := refundCount()
	s.check(t, "(4) Ohne Login: Weiterleitung zum Login", "1", has(anonymous.post(t, shareRefundPath(buyer2Share), nil).redirectURL(), "/login"))
	s.check(t, "(4) Orga ohne payments.refund: 403", "403", orga.postHTMX(t, shareRefundPath(buyer2Share), nil).code())
	s.check(t, "(4) Teilnehmer: 403", "403", buyer2.client.postHTMX(t, shareRefundPath(buyer2Share), nil).code())
	s.check(t, "(4) Unbekannter Anteil: 404", "404", admin.postHTMX(t, shareRefundPath("999999"), nil).code())
	s.check(t, "(4) Anteil eines anderen Events: 404", "404", admin.postHTMX(t, shareRefundPath(otherEventShare), nil).code())
	s.check(t, "(4) Unbekanntes Event: 404", "404", admin.postHTMX(t, "/management/events/999999/payments/shares/"+buyer2Share+"/refund", nil).code())
	living := admin.postHTMX(t, shareRefundPath(buyer2Share), nil)
	s.check(t, "(4) Anteil mit lebendem Konto: 409 mit Meldung", "409|1", living.code()+"|"+has(living.Body, "keine abgeschlossene PayPal-Zahlung"))
	again := admin.postHTMX(t, shareRefundPath(recipientShare), nil)
	s.check(t, "(4) Schon erstatteter Anteil: 409 mit Meldung", "409|1", again.code()+"|"+has(again.Body, "keine abgeschlossene PayPal-Zahlung"))
	s.check(t, "(4) GET auf die Route ändert nichts: keine Route (404)", "404", strconv.Itoa(admin.get(t, shareRefundPath(recipientShare)).Status))
	s.check(t, "(4) PayPal wurde bei keiner Gegenprobe gefragt", "0", strconv.Itoa(refundCount()-countBefore))
	fake.SetRefundOutcome(paypaltest.OutcomeDeclined)
	declinedShare := s.insertDeletedShare(t, eventID, buyer2.userID, "completed")
	declined := admin.postHTMX(t, shareRefundPath(declinedShare), nil)
	s.check(t, "(4) PayPal lehnt ab: 409, Anteil unverändert", "409|1|completed",
		declined.code()+"|"+has(declined.Body, "PayPal hat die Erstattung abgelehnt")+"|"+s.queryText(t, "SELECT status FROM event_payment_shares WHERE id=$1", declinedShare))
	fake.SetRefundOutcome(paypaltest.OutcomeCompleted)

	// ---------- (5) Nicknames mit Markup nur escaped ----------
	markupNickname := "PsX<i>Zahler</i>"
	markupEmail := "psxzahler@zahlung.example.org"
	s.registerPlayer(t, markupNickname, markupEmail)
	markupUserID := s.queryText(t, "SELECT id FROM users WHERE email=$1", markupEmail)
	requireID(t, "markup-konto", markupUserID)
	s.exec(t, `WITH payment AS (
			INSERT INTO event_payments (event_id, payer_user_id, amount_cents, is_sandbox, status)
			VALUES ($1, $2, 2500, true, 'created') RETURNING id)
		INSERT INTO event_payment_shares (payment_id, event_id, user_id, amount_cents, status)
		SELECT id, $1, $2, 2500, 'created' FROM payment`, eventID, markupUserID)
	page = admin.get(t, listPath).Body
	s.check(t, "(5) Nickname mit Markup: nur escaped", "0|1", has(page, "<i>Zahler</i>")+"|"+has(page, "PsX&lt;i&gt;Zahler&lt;/i&gt;"))

	// ---------- (6) Die Liste in allen Status ----------
	for index, status := range []struct{ payment, share, reason string }{
		{"pending", "pending", ""}, {"declined", "declined", ""}, {"not_captured", "not_captured", "event_full"},
		{"not_captured", "not_captured", "not_registered"}, {"expired", "expired", ""},
	} {
		s.exec(t, `WITH payment AS (
				INSERT INTO event_payments (event_id, payer_user_id, amount_cents, is_sandbox, status, not_captured_reason, paypal_order_id, paypal_capture_id)
				VALUES ($1, $2, 2500, true, $3, $4, $5, CASE WHEN $3 = 'pending' THEN $6 ELSE NULL END) RETURNING id)
			INSERT INTO event_payment_shares (payment_id, event_id, user_id, amount_cents, status, not_captured_reason)
			SELECT id, $1, NULL, 2500, $3, $4 FROM payment`, eventID, markupUserID, status.payment, status.reason,
			"PSORDER"+strconv.Itoa(index), "PSCAP"+strconv.Itoa(index))
	}
	for _, filter := range append([]string{""}, "completed", "pending", "created", "refunded", "declined", "not_captured", "expired") {
		filtered := admin.get(t, listPath+"?status="+filter)
		s.check(t, "(6) Liste mit Filter „"+filter+"“ rendert", "200|0|0", filtered.code()+"|"+has(filtered.Body, "<no value>")+"|"+has(filtered.Body, "{{"))
	}
	notCaptured := admin.get(t, listPath+"?status=not_captured").Body
	s.check(t, "(6) nicht abgebucht mit beiden Gründen", "1|1", has(notCaptured, "ausgebucht")+"|"+has(notCaptured, "nicht mehr angemeldet"))
}

// boolToInt macht aus einem Wahrheitswert 1 oder 0, für die Vergleichszeilen von s.check.
func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

// insertDeletedShare legt einen Anteil ohne Konto mit dem Status status an einer neuen,
// abgeschlossenen Zahlung des Zahlers an (ohne Fake-Capture – für Gegenproben, bei denen
// PayPal den Aufruf ablehnt) und liefert seine ID.
func (s *suite) insertDeletedShare(t *testing.T, eventID, payerUserID, status string) string {
	t.Helper()
	shareID := s.queryText(t, `WITH payment AS (
			INSERT INTO event_payments (event_id, payer_user_id, amount_cents, is_sandbox, status, paypal_order_id, paypal_capture_id, completed_at)
			VALUES ($1, $2, 2500, true, 'completed', 'PSDELORDER' || floor(random() * 1000000000)::bigint, 'PSDELCAP', now()) RETURNING id)
		INSERT INTO event_payment_shares (payment_id, event_id, user_id, amount_cents, status)
		SELECT id, $1, NULL, 2500, $3 FROM payment RETURNING id`, eventID, payerUserID, status)
	requireID(t, "anteil ohne konto", shareID)
	return shareID
}
