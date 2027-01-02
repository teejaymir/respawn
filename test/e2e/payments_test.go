//go:build e2e

package e2e

// Bereich „Zahlungen“: Eintritt im Event-Formular (Feldwerte, Anzeige auf Karte und
// Admin-Seite), „Mit PayPal bezahlen“ gegen den Fake-PayPal (Rückweg, Ticker, Platz weg,
// inzwischen bezahlt, abgelehnt, ausstehend, PayPal nicht erreichbar, doppelter Rückweg),
// Abbruch und alle Gegenproben; danach die Verwaltung (Badge und Erstatten in der Teilnehmerliste,
// Liste aller Zahlungen, Löschschutz, Mails „Zahlung eingegangen/erstattet“ gegen einen Fake-SMTP).
// Der Bereich schaltet PayPal selbst ein und am Ende wieder aus (Secret entfernt), damit spätere
// Bereiche keinen Bezahlknopf sehen. Nie echtes PayPal, nie ein echter Mailserver.

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/mail/mailtest"
	"respawn/internal/paypal/paypaltest"
)

// paymentFeeLabel ist der Eintritt der Bezahlparty, wie Karte und Knopf ihn zeigen (mit
// geschütztem Leerzeichen vor dem Euro-Zeichen).
const paymentFeeLabel = "25,00\u00a0€"

// payer ist ein Konto des Bereichs mit eigener Sitzung.
type payer struct {
	client *client
	userID string
}

// newPayer registriert ein Konto, meldet es an und liefert Sitzung und ID.
func (s *suite) newPayer(t *testing.T, nickname string) payer {
	t.Helper()
	email := strings.ToLower(nickname) + "@zahlung.example.org"
	s.registerPlayer(t, nickname, email)
	userID := s.queryText(t, "SELECT id FROM users WHERE email=$1", email)
	requireID(t, "konto "+nickname, userID)
	return payer{client: s.loginPlayer(t, email), userID: userID}
}

// attend meldet den Zahler (HTMX) zum Event an.
func (s *suite) attend(t *testing.T, member payer, eventID string) {
	t.Helper()
	s.check(t, "Anmeldung zum Event "+eventID, "200", member.client.postHTMX(t, "/events/"+eventID+"/attendance", nil).code())
}

// startPayment sendet „Mit PayPal bezahlen“ wie der Knopf (normales Formular, ohne HTMX) und
// liefert die Antwort und die Order-ID aus der Weiterleitung zum Fake-Checkout ("" ohne).
func (s *suite) startPayment(t *testing.T, member payer, eventID string) (response, string) {
	t.Helper()
	return s.startPaymentWithForm(t, member, eventID, nil)
}

// startPaymentWithForm startet wie startPayment, sendet aber die Felder von form mit
// (nickname, is_self_included): die Zahlung für andere Personen.
func (s *suite) startPaymentWithForm(t *testing.T, member payer, eventID string, form url.Values) (response, string) {
	t.Helper()
	started := member.client.post(t, "/events/"+eventID+"/payment", form)
	approveURL, err := url.Parse(started.Header.Get("Location"))
	if err != nil || started.Status != http.StatusSeeOther || !strings.HasPrefix(approveURL.String(), s.paypalFake.URL()+"/checkoutnow") {
		return started, ""
	}
	return started, approveURL.Query().Get("token")
}

// approveAtPayPal ruft die Checkout-Seite des Fakes auf (genehmigt die Order) und liefert den
// Rückweg ohne die öffentliche Adresse ("/events/…/payment/return?…"), "" bei Fehlern.
func (s *suite) approveAtPayPal(t *testing.T, member payer, orderID string) string {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, s.paypalFake.URL()+"/checkoutnow?token="+url.QueryEscape(orderID), nil)
	if err != nil {
		t.Fatalf("checkout-anfrage bauen: %v", err)
	}
	approved := member.client.do(t, request)
	location := approved.Header.Get("Location")
	if approved.Status != http.StatusSeeOther || !strings.HasPrefix(location, discordPublicURL+"/") {
		return ""
	}
	return strings.TrimPrefix(location, discordPublicURL)
}

// capturesOfOrder zählt die Captures des Fakes für eine Order.
func (s *suite) capturesOfOrder(orderID string) int {
	count := 0
	for _, capture := range s.paypalFake.Captures() {
		if capture.OrderID == orderID {
			count++
		}
	}
	return count
}

// paymentState liefert "Zahlungsstatus|Grund|Anmeldestatus" der Zahlung zur Order; die Anmeldung
// ist die der Person, für die der (einzige) Anteil der Zahlung bezahlt.
func (s *suite) paymentState(t *testing.T, orderID string) string {
	t.Helper()
	return s.queryText(t, `
		SELECT event_payments.status || '|' || event_payments.not_captured_reason || '|' || COALESCE(event_attendees.status, '-')
		FROM event_payments
		JOIN event_payment_shares ON event_payment_shares.payment_id = event_payments.id
		LEFT JOIN event_attendees ON event_attendees.event_id = event_payment_shares.event_id
		                         AND event_attendees.user_id = event_payment_shares.user_id
		WHERE event_payments.paypal_order_id = $1`, orderID)
}

// shareState liefert "Anteilsstatus|Grund|Betrag in Cent|Zahl der Anteile der Zahlung" des
// Anteils zur Order – der Anteil spiegelt den Status seiner Zahlung (außer „erstattet“, das
// gilt je Anteil).
func (s *suite) shareState(t *testing.T, orderID string) string {
	t.Helper()
	return s.queryText(t, `
		SELECT event_payment_shares.status || '|' || event_payment_shares.not_captured_reason || '|' ||
		       event_payment_shares.amount_cents || '|' ||
		       (SELECT count(*) FROM event_payment_shares WHERE payment_id = event_payments.id)
		FROM event_payments
		JOIN event_payment_shares ON event_payment_shares.payment_id = event_payments.id
		WHERE event_payments.paypal_order_id = $1`, orderID)
}

// runPaymentTicker lässt den Ticker für offene Zahlungen einmal laufen. Vorher gilt jede offene
// Zahlung als nie geprüft – sonst wartet der Ticker eine Minute seit dem letzten Blick.
func (s *suite) runPaymentTicker(t *testing.T) {
	t.Helper()
	s.exec(t, "UPDATE event_payments SET last_checked_at = NULL WHERE status IN ('created', 'pending')")
	s.application.RunPaymentTasks(context.Background(), s.appLogger)
}

// entryFeeMessage ist die Meldung am Feld „Eintritt“ des Event-Formulars.
const entryFeeMessage = "Trage einen Betrag bis 1000 € ein, z. B. 25 oder 12,50, oder wähle „Eintritt frei“."

// testPayments prüft Eintritt und Bezahlen mit PayPal.
func (s *suite) testPayments(t *testing.T) {
	admin, orga, anonymous, fake := s.adminClient, s.orgaClient, s.anonymous, s.paypalFake
	if admin == nil || orga == nil || anonymous == nil || fake == nil {
		t.Fatalf("sitzungen oder fake fehlen – vorige bereiche fehlgeschlagen")
	}
	fake.SetCaptureOutcome(paypaltest.OutcomeCompleted)
	fake.SetUnavailable(false)

	// ---------- Eintritt im Event-Formular ----------
	baseForm := "starts_at=2030-09-10T18:00&ends_at=2030-09-12T14:00&max_participants=10&min_age=0&max_tournament_tokens=0"
	for _, invalidFee := range []string{"-1", "abc", "100001", "1.000,00", "12,345", "", "0", "0,00"} {
		answer := orga.postHTMX(t, "/management/events", curlForm(t, "name=Zahlfehler&"+baseForm+"&has_entry_fee=1&entry_fee="+url.QueryEscape(invalidFee)))
		s.check(t, "Kostet Eintritt mit Betrag „"+invalidFee+"“ → Feldfehler, Auswahl bleibt", "200|1|1|0", answer.code()+"|"+
			has(answer.Body, entryFeeMessage)+"|"+has(answer.Body, `name="has_entry_fee" value="1" checked`)+"|"+
			s.queryText(t, "SELECT count(*) FROM events WHERE name='Zahlfehler'"))
	}
	for _, unknownChoice := range []string{"", "&has_entry_fee=", "&has_entry_fee=2"} {
		answer := orga.postHTMX(t, "/management/events", curlForm(t, "name=Zahlfehler&"+baseForm+"&entry_fee=25"+unknownChoice))
		s.check(t, "Auswahl zum Eintritt fehlt oder ist unbekannt („"+unknownChoice+"“) → Feldfehler, nie frei", "1|1|0",
			has(answer.Body, entryFeeMessage)+"|"+has(answer.Body, `name="has_entry_fee" value="1" checked`)+"|"+
				s.queryText(t, "SELECT count(*) FROM events WHERE name='Zahlfehler'"))
	}
	newForm := orga.get(t, "/management/events/new").Body
	s.check(t, "Neues Event: steht auf „Kostet Eintritt“, der Betrag ist leer, keine Warnung", "1|0|1|0", has(newForm, `name="has_entry_fee" value="1" checked`)+"|"+
		has(newForm, `name="has_entry_fee" value="0" checked`)+"|"+has(newForm, `placeholder="25,00" value=""`)+"|"+has(newForm, "Das Event ist bisher frei"))
	paidEventID := s.createEvent(t, "Zahlparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=12,5")
	requireID(t, "zahlparty", paidEventID)
	s.check(t, "Eintritt 12,5 → 1250 Cent", "1250", s.queryText(t, "SELECT entry_fee_cents FROM events WHERE id=$1", paidEventID))
	s.check(t, "Bearbeiten zeigt 12,50", "1", has(orga.get(t, "/management/events/"+paidEventID+"/edit").Body, `placeholder="25,00" value="12,50"`))
	s.check(t, "Admin-Seite zeigt den Eintritt", "1", has(orga.get(t, "/management/events/"+paidEventID).Body, "<dt>Eintritt</dt><dd>12,50\u00a0€</dd>"))
	orga.saveEvent(t, paidEventID, curlForm(t, "name=Zahlparty 2030&"+baseForm+"&entry_fee=25 €"))
	s.check(t, "Bearbeiten: 25 € → 2500 Cent", "2500", s.queryText(t, "SELECT entry_fee_cents FROM events WHERE id=$1", paidEventID))
	smallEventID := s.createEvent(t, "Zahlmini 2030", "max_participants=1&min_age=0&max_tournament_tokens=0&entry_fee=10")
	freeEventID := s.createEvent(t, "Zahlfrei 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&has_entry_fee=0&entry_fee=25")
	requireID(t, "zahlmini", smallEventID)
	requireID(t, "zahlfrei", freeEventID)
	s.check(t, "Eintritt frei → 0 Cent, der Betrag daneben wird verworfen", "0", s.queryText(t, "SELECT entry_fee_cents FROM events WHERE id=$1", freeEventID))
	s.check(t, "Karte: Eintritt bzw. frei", "1|1", has(anonymous.get(t, "/events/"+paidEventID).Body, "Eintritt "+paymentFeeLabel)+"|"+
		has(anonymous.get(t, "/events/"+freeEventID).Body, "Eintritt frei"))

	// ---------- PayPal aus: kein Knopf, 409 ----------
	alice := s.newPayer(t, "ZahlerAlice")
	s.attend(t, alice, paidEventID)
	s.check(t, "PayPal aus: kein Bezahlknopf", "0", has(alice.client.get(t, "/events/"+paidEventID).Body, "/payment\""))
	s.check(t, "PayPal aus: Start 409", "409", alice.client.postHTMX(t, "/events/"+paidEventID+"/payment", nil).code())

	// ---------- PayPal einschalten (Sandbox, Fake) und öffentliche Adresse setzen ----------
	admin.postHTMX(t, "/admin/settings/appearance/public-url", formValues("public_url", discordPublicURL))
	s.check(t, "PayPal einschalten", "/admin/settings/paypal", admin.postHTMX(t, "/admin/settings/paypal", formValues("is_enabled", "on",
		"mode", "sandbox", "client_id", paypaltest.ClientID, "client_secret", paypaltest.ClientSecret)).header("HX-Redirect"))

	// ---------- Karte: Knopf nur, wenn erlaubt ----------
	page := alice.client.get(t, "/events/"+paidEventID).Body
	s.check(t, "Angemeldet: Knopf als normales Formular mit Betrag", "1|1|0",
		has(page, `<form action="/events/`+paidEventID+`/payment" method="post">`)+"|"+
			has(page, "Mit PayPal bezahlen ("+paymentFeeLabel+")")+"|"+has(page, `hx-post="/events/`+paidEventID+`/payment"`))
	s.check(t, "Startseite zeigt den Knopf auch", "1", has(alice.client.get(t, "/").Body, "Mit PayPal bezahlen ("+paymentFeeLabel+")"))
	s.check(t, "Anonym: kein Knopf", "0", has(anonymous.get(t, "/events/"+paidEventID).Body, "Mit PayPal bezahlen"))
	notRegistered := s.newPayer(t, "ZahlerOhne")
	s.check(t, "Nicht angemeldet: kein Knopf", "0", has(notRegistered.client.get(t, "/events/"+paidEventID).Body, "Mit PayPal bezahlen"))
	s.attend(t, alice, freeEventID)
	s.check(t, "Freies Event: kein Knopf", "0", has(alice.client.get(t, "/events/"+freeEventID).Body, "Mit PayPal bezahlen"))

	// ---------- Happy Path: Knopf → Fake-Checkout → Rückweg ----------
	capturesBefore := fake.CaptureCount()
	started, aliceOrderID := s.startPayment(t, alice, paidEventID)
	s.check(t, "Start → 303 zum Fake-Checkout", "303|1", started.code()+"|"+boolText(aliceOrderID != ""))
	var aliceOrder paypaltest.Order
	for _, order := range fake.Orders() {
		if order.ID == aliceOrderID {
			aliceOrder = order
		}
	}
	aliceRequestKey := s.queryText(t, "SELECT request_key FROM event_payments WHERE paypal_order_id=$1", aliceOrderID)
	s.check(t, "Order: Betrag, Bezug, custom_id, Rückweg und Abbruch aus der öffentlichen Adresse",
		"25.00|EUR|event-"+paidEventID+"|"+aliceRequestKey+"|"+discordPublicURL+"/events/"+paidEventID+"/payment/return|"+
			discordPublicURL+"/events/"+paidEventID+"/payment/cancel|order-"+aliceRequestKey,
		aliceOrder.Amount+"|"+aliceOrder.Currency+"|"+aliceOrder.ReferenceID+"|"+aliceOrder.CustomID+"|"+aliceOrder.ReturnURL+"|"+
			aliceOrder.CancelURL+"|"+aliceOrder.RequestID)
	s.check(t, "… Zahlung angelegt (Betrag als Schnappschuss, Sandbox)", "created|2500|true", s.queryText(t,
		"SELECT status||'|'||amount_cents||'|'||is_sandbox FROM event_payments WHERE paypal_order_id=$1", aliceOrderID))
	s.check(t, "… mit genau einem Anteil für Alice (Zahler = Teilnehmer, gleicher Betrag)", "created||2500|1|1", s.shareState(t, aliceOrderID)+"|"+
		s.queryText(t, `SELECT (event_payments.payer_user_id = event_payment_shares.user_id)::int FROM event_payments
			JOIN event_payment_shares ON event_payment_shares.payment_id = event_payments.id WHERE event_payments.paypal_order_id=$1`, aliceOrderID))
	aliceReturnPath := s.approveAtPayPal(t, alice, aliceOrderID)
	s.check(t, "Fake leitet auf den Rückweg", "1", has(aliceReturnPath, "/events/"+paidEventID+"/payment/return?"))
	s.check(t, "Rückweg → Event-Seite", "303 /events/"+paidEventID, alice.client.get(t, aliceReturnPath).codeAndRedirect())
	page = alice.client.get(t, "/events/"+paidEventID).Body
	s.check(t, "… Flash, Status bezahlt, kein Knopf mehr", "1|1|0",
		has(page, "Deine Zahlung über "+paymentFeeLabel+" ist eingegangen")+"|"+has(page, "Du bist angemeldet und hast bezahlt")+"|"+
			has(page, "Mit PayPal bezahlen"))
	s.check(t, "… Zahlung abgeschlossen, Anmeldung bezahlt, ein Capture", "completed||paid|1",
		s.paymentState(t, aliceOrderID)+"|"+boolText(fake.CaptureCount() == capturesBefore+1))
	s.check(t, "Doppelter Rückweg: wieder Event-Seite, kein zweiter Capture", "303 /events/"+paidEventID+"|1",
		alice.client.get(t, aliceReturnPath).codeAndRedirect()+"|"+boolText(s.capturesOfOrder(aliceOrderID) == 1))
	s.check(t, "Bezahlt: erneuter Start 409", "409", alice.client.postHTMX(t, "/events/"+paidEventID+"/payment", nil).code())

	// ---------- Ticker: genehmigt, aber nie zurückgekommen ----------
	bob := s.newPayer(t, "ZahlerBob")
	s.attend(t, bob, paidEventID)
	_, bobOrderID := s.startPayment(t, bob, paidEventID)
	s.check(t, "Bob: Order genehmigt", "1", boolText(bobOrderID != "" && fake.Approve(bobOrderID)))
	s.runPaymentTicker(t)
	s.check(t, "Ticker schließt ab", "completed||paid|1", s.paymentState(t, bobOrderID)+"|"+boolText(s.capturesOfOrder(bobOrderID) == 1))

	// ---------- Platz weg: A schließt ab, B kommt zurück → kein Capture ----------
	carla, dennis := s.newPayer(t, "ZahlerCarla"), s.newPayer(t, "ZahlerDennis")
	s.attend(t, carla, smallEventID)
	s.attend(t, dennis, smallEventID)
	_, carlaOrderID := s.startPayment(t, carla, smallEventID)
	_, dennisOrderID := s.startPayment(t, dennis, smallEventID)
	carlaReturnPath, dennisReturnPath := s.approveAtPayPal(t, carla, carlaOrderID), s.approveAtPayPal(t, dennis, dennisOrderID)
	s.check(t, "Carla und Dennis genehmigt", "1|1", boolText(carlaReturnPath != "")+"|"+boolText(dennisReturnPath != ""))
	// Rückweg ohne Login (PayPal kehrt auf dem Handy oft in einem anderen Browser zurück)
	s.check(t, "Carla: Rückweg ohne Login", "303 /events/"+smallEventID, s.newClient(t).get(t, carlaReturnPath).codeAndRedirect())
	s.check(t, "… Carla bezahlt", "completed||paid", s.paymentState(t, carlaOrderID))
	s.check(t, "Dennis: Rückweg", "303 /events/"+smallEventID, dennis.client.get(t, dennisReturnPath).codeAndRedirect())
	page = dennis.client.get(t, "/events/"+smallEventID).Body
	s.check(t, "… nicht abgebucht (ausgebucht), Flash, Hinweis statt Knopf", "not_captured|event_full|registered|0|1|1|0",
		s.paymentState(t, dennisOrderID)+"|"+boolText(s.capturesOfOrder(dennisOrderID) != 0)+"|"+
			has(page, "inzwischen ausgebucht. Es wurde nichts abgebucht")+"|"+
			has(page, "Ausgebucht – Bezahlen erst, wenn wieder ein Platz frei ist.")+"|"+has(page, "Mit PayPal bezahlen"))
	s.check(t, "Ausgebucht: Start 409", "409", dennis.client.postHTMX(t, "/events/"+smallEventID+"/payment", nil).code())

	// ---------- Orga setzt zwischendurch „bezahlt“ → kein Capture ----------
	emil := s.newPayer(t, "ZahlerEmil")
	s.attend(t, emil, paidEventID)
	_, emilOrderID := s.startPayment(t, emil, paidEventID)
	emilReturnPath := s.approveAtPayPal(t, emil, emilOrderID)
	orga.postHTMX(t, "/management/events/"+paidEventID+"/attendees/"+emil.userID+"/status", formValues("status", "paid"))
	emil.client.get(t, emilReturnPath)
	s.check(t, "Inzwischen bezahlt: nicht abgebucht, Flash", "not_captured|already_paid|paid|0|1",
		s.paymentState(t, emilOrderID)+"|"+boolText(s.capturesOfOrder(emilOrderID) != 0)+"|"+
			has(emil.client.get(t, "/events/"+paidEventID).Body, "Du bist schon als bezahlt eingetragen. Es wurde nichts abgebucht."))

	// ---------- Zweite Zahlung derselben Anmeldung: nie doppelt abbuchen ----------
	// Drei Zahlungen genehmigt, die erste abgeschlossen, dann setzt die Orga ohne Erstattung
	// zurück auf „angemeldet“: Rückweg und Ticker buchen die anderen beiden nicht mehr ab.
	julia := s.newPayer(t, "ZahlerJulia")
	s.attend(t, julia, paidEventID)
	_, juliaFirstOrderID := s.startPayment(t, julia, paidEventID)
	_, juliaSecondOrderID := s.startPayment(t, julia, paidEventID)
	_, juliaThirdOrderID := s.startPayment(t, julia, paidEventID)
	juliaFirstReturnPath := s.approveAtPayPal(t, julia, juliaFirstOrderID)
	juliaSecondReturnPath := s.approveAtPayPal(t, julia, juliaSecondOrderID)
	s.check(t, "Julia: drei Orders, alle genehmigt", "1|1|1", boolText(juliaFirstReturnPath != "")+"|"+
		boolText(juliaSecondReturnPath != "")+"|"+boolText(fake.Approve(juliaThirdOrderID)))
	julia.client.get(t, juliaFirstReturnPath)
	s.check(t, "… erste abgeschlossen", "completed||paid", s.paymentState(t, juliaFirstOrderID))
	orga.postHTMX(t, "/management/events/"+paidEventID+"/attendees/"+julia.userID+"/status", formValues("status", "registered"))
	julia.client.get(t, juliaSecondReturnPath)
	s.check(t, "… zweite per Rückweg: nicht abgebucht, kein Capture", "not_captured|already_paid|registered|0",
		s.paymentState(t, juliaSecondOrderID)+"|"+boolText(s.capturesOfOrder(juliaSecondOrderID) != 0))
	s.runPaymentTicker(t)
	s.check(t, "… dritte per Ticker: nicht abgebucht, kein Capture", "not_captured|already_paid|registered|0",
		s.paymentState(t, juliaThirdOrderID)+"|"+boolText(s.capturesOfOrder(juliaThirdOrderID) != 0))
	s.check(t, "… genau ein Capture für Julia", "1", boolText(s.capturesOfOrder(juliaFirstOrderID) == 1))

	// ---------- Abgelehnt (Capture DECLINED und 422 INSTRUMENT_DECLINED) ----------
	frida := s.newPayer(t, "ZahlerFrida")
	s.attend(t, frida, paidEventID)
	for _, outcome := range []paypaltest.Outcome{paypaltest.OutcomeDeclined, paypaltest.OutcomeInstrumentDeclined} {
		fake.SetCaptureOutcome(outcome)
		_, fridaOrderID := s.startPayment(t, frida, paidEventID)
		frida.client.get(t, s.approveAtPayPal(t, frida, fridaOrderID))
		s.check(t, "Abgelehnt ("+string(outcome)+"): Status und Flash", "declined||registered|1",
			s.paymentState(t, fridaOrderID)+"|"+has(frida.client.get(t, "/events/"+paidEventID).Body, "PayPal hat die Zahlung abgelehnt."))
	}
	fake.SetCaptureOutcome(paypaltest.OutcomeCompleted)
	s.check(t, "Nach Ablehnung wieder Knopf", "1", has(frida.client.get(t, "/events/"+paidEventID).Body, "Mit PayPal bezahlen"))

	// ---------- Ausstehend → PayPal entscheidet später → Ticker ----------
	greta := s.newPayer(t, "ZahlerGreta")
	s.attend(t, greta, paidEventID)
	fake.SetCaptureOutcome(paypaltest.OutcomePending)
	_, gretaOrderID := s.startPayment(t, greta, paidEventID)
	greta.client.get(t, s.approveAtPayPal(t, greta, gretaOrderID))
	fake.SetCaptureOutcome(paypaltest.OutcomeCompleted)
	page = greta.client.get(t, "/events/"+paidEventID).Body
	s.check(t, "Ausstehend: Status, Flash, Karte prüft noch, kein Knopf", "pending||registered|1|1|0",
		s.paymentState(t, gretaOrderID)+"|"+has(page, "PayPal prüft deine Zahlung noch. Sobald sie eingegangen ist")+"|"+
			has(page, "PayPal prüft deine Zahlung noch – sobald sie eingegangen ist")+"|"+has(page, "Mit PayPal bezahlen"))
	s.check(t, "Ausstehend: erneuter Start 409", "409", greta.client.postHTMX(t, "/events/"+paidEventID+"/payment", nil).code())
	s.check(t, "Ausstehend: kein Abmelden-Knopf", "0", has(page, `hx-delete="/events/`+paidEventID+`/attendance"`))
	withdrawn := greta.client.deleteHTMX(t, "/events/"+paidEventID+"/attendance")
	s.check(t, "Ausstehend: Selbst-Abmeldung 409 mit Meldung, Anmeldung bleibt", "409|1|pending||registered",
		withdrawn.code()+"|"+has(withdrawn.Body, "PayPal hat deine Zahlung schon erhalten oder prüft sie noch")+"|"+s.paymentState(t, gretaOrderID))
	s.runPaymentTicker(t)
	s.check(t, "Ticker: noch ausstehend bleibt", "pending||registered", s.paymentState(t, gretaOrderID))
	gretaCaptureID := s.queryText(t, "SELECT paypal_capture_id FROM event_payments WHERE paypal_order_id=$1", gretaOrderID)
	s.check(t, "PayPal schließt den Capture ab", "1", boolText(fake.CompletePendingCapture(gretaCaptureID)))
	s.runPaymentTicker(t)
	s.check(t, "Ticker: abgeschlossen und bezahlt", "completed||paid", s.paymentState(t, gretaOrderID))

	// ---------- Ausstehend länger als 72 Stunden: nie aufgeben (sonst doppelte Abbuchung) ----------
	rita := s.newPayer(t, "ZahlerRita")
	s.attend(t, rita, paidEventID)
	fake.SetCaptureOutcome(paypaltest.OutcomePending)
	_, ritaOrderID := s.startPayment(t, rita, paidEventID)
	rita.client.get(t, s.approveAtPayPal(t, rita, ritaOrderID))
	fake.SetCaptureOutcome(paypaltest.OutcomeCompleted)
	s.exec(t, "UPDATE event_payments SET created_at = now() - interval '73 hours' WHERE paypal_order_id=$1", ritaOrderID)
	s.runPaymentTicker(t)
	s.check(t, "Ausstehend seit 73 Stunden: bleibt ausstehend, kein zweiter Start", "pending||registered|409",
		s.paymentState(t, ritaOrderID)+"|"+rita.client.postHTMX(t, "/events/"+paidEventID+"/payment", nil).code())
	ritaCaptureID := s.queryText(t, "SELECT paypal_capture_id FROM event_payments WHERE paypal_order_id=$1", ritaOrderID)
	s.check(t, "PayPal gibt Ritas Geld frei", "1", boolText(fake.CompletePendingCapture(ritaCaptureID)))
	s.exec(t, "UPDATE event_payments SET last_checked_at = now() - interval '5 minutes' WHERE paypal_order_id=$1", ritaOrderID)
	s.application.RunPaymentTasks(context.Background(), s.appLogger)
	s.check(t, "… alte ausstehende Zahlung nur stündlich geprüft: noch ausstehend", "pending||registered", s.paymentState(t, ritaOrderID))
	s.runPaymentTicker(t)
	s.check(t, "… nächste Prüfung: bezahlt", "completed||paid", s.paymentState(t, ritaOrderID))
	sven := s.newPayer(t, "ZahlerSven")
	s.attend(t, sven, paidEventID)
	_, svenOrderID := s.startPayment(t, sven, paidEventID)
	s.exec(t, "UPDATE event_payments SET created_at = now() - interval '73 hours' WHERE paypal_order_id=$1", svenOrderID)
	s.runPaymentTicker(t)
	s.check(t, "Unbestätigt seit 73 Stunden: aufgegeben", "expired||registered", s.paymentState(t, svenOrderID))

	// ---------- PayPal beim Capture nicht erreichbar → bleibt offen → Ticker ----------
	hans := s.newPayer(t, "ZahlerHans")
	s.attend(t, hans, paidEventID)
	_, hansOrderID := s.startPayment(t, hans, paidEventID)
	hansReturnPath := s.approveAtPayPal(t, hans, hansOrderID)
	fake.SetCaptureOutcome(paypaltest.OutcomeUnavailable)
	s.check(t, "Nicht erreichbar: Rückweg → Event-Seite", "303 /events/"+paidEventID, hans.client.get(t, hansReturnPath).codeAndRedirect())
	s.check(t, "… bleibt offen, Flash, letzter Fehler", "created||registered|1|1",
		s.paymentState(t, hansOrderID)+"|"+has(hans.client.get(t, "/events/"+paidEventID).Body, "Wir prüfen deine Zahlung automatisch noch einmal")+"|"+
			boolText(s.queryText(t, "SELECT last_error FROM paypal_settings WHERE id=1") != ""))
	s.runPaymentTicker(t)
	s.check(t, "… Ticker bei weiter gestörtem PayPal: offen", "created||registered", s.paymentState(t, hansOrderID))
	fake.SetCaptureOutcome(paypaltest.OutcomeCompleted)
	s.runPaymentTicker(t)
	s.check(t, "… Ticker später: bezahlt, ein Capture, letzter Fehler gelöscht", "completed||paid|1|",
		s.paymentState(t, hansOrderID)+"|"+boolText(s.capturesOfOrder(hansOrderID) == 1)+"|"+
			s.queryText(t, "SELECT last_error FROM paypal_settings WHERE id=1"))

	// ---------- Eine Zahlung scheitert dauerhaft → Ticker macht mit den anderen weiter ----------
	// PayPal weist Abfrage und Capture einer Order dauerhaft ab (400, z. B. nach einem Wechsel des
	// PayPal-Kontos). Die Zahlung steht vorn in der Warteschlange; die Runde darf trotzdem nicht abbrechen.
	olga, paul := s.newPayer(t, "ZahlerOlga"), s.newPayer(t, "ZahlerPaul")
	s.attend(t, olga, paidEventID)
	s.attend(t, paul, paidEventID)
	_, olgaOrderID := s.startPayment(t, olga, paidEventID)
	_, paulOrderID := s.startPayment(t, paul, paidEventID)
	s.check(t, "Olga und Paul: Orders genehmigt", "1|1", boolText(olgaOrderID != "" && fake.Approve(olgaOrderID))+"|"+
		boolText(paulOrderID != "" && fake.Approve(paulOrderID)))
	fake.SetOrderRejected(olgaOrderID, true)
	s.runPaymentTicker(t)
	s.check(t, "Dauerhaft abgewiesen: Olga offen und geprüft, Paul trotzdem bezahlt, letzter Fehler",
		"created||registered|true|completed||paid|1", s.paymentState(t, olgaOrderID)+"|"+
			s.queryText(t, "SELECT (last_checked_at IS NOT NULL)::text FROM event_payments WHERE paypal_order_id=$1", olgaOrderID)+"|"+
			s.paymentState(t, paulOrderID)+"|"+boolText(s.queryText(t, "SELECT last_error FROM paypal_settings WHERE id=1") != ""))
	fake.SetOrderRejected(olgaOrderID, false)
	s.runPaymentTicker(t)
	s.check(t, "… PayPal nimmt die Order wieder an: Olga bezahlt, letzter Fehler gelöscht", "completed||paid|",
		s.paymentState(t, olgaOrderID)+"|"+s.queryText(t, "SELECT last_error FROM paypal_settings WHERE id=1"))

	// ---------- PayPal beim Start nicht erreichbar → 503, Zeile verfallen ----------
	ida := s.newPayer(t, "ZahlerIda")
	s.attend(t, ida, paidEventID)
	fake.SetUnavailable(true)
	s.check(t, "Start bei gestörtem PayPal: 503 (HTMX)", "503", ida.client.postHTMX(t, "/events/"+paidEventID+"/payment", nil).code())
	started = ida.client.post(t, "/events/"+paidEventID+"/payment", nil)
	fake.SetUnavailable(false)
	s.check(t, "… ohne HTMX: Flash auf der Event-Seite", "303 /events/"+paidEventID+"|1", started.codeAndRedirect()+"|"+
		has(ida.client.get(t, "/events/"+paidEventID).Body, "PayPal ist gerade nicht erreichbar. Es wurde nichts abgebucht"))
	s.check(t, "… Zeilen verfallen", "expired,expired", s.queryText(t,
		"SELECT string_agg(status, ',') FROM event_payments WHERE payer_user_id=$1", ida.userID))

	// ---------- Abbruch bei PayPal ----------
	_, idaOrderID := s.startPayment(t, ida, paidEventID)
	s.check(t, "Abbruch → Event-Seite mit Flash, nichts geändert", "303 /events/"+paidEventID+"|1|created",
		ida.client.get(t, "/events/"+paidEventID+"/payment/cancel?token="+idaOrderID).codeAndRedirect()+"|"+
			has(ida.client.get(t, "/events/"+paidEventID).Body, "Zahlung abgebrochen, es wurde nichts abgebucht.")+"|"+
			s.queryText(t, "SELECT status FROM event_payments WHERE paypal_order_id=$1", idaOrderID))
	ida.client.get(t, "/events/"+paidEventID+"/payment/return?token="+idaOrderID)
	s.check(t, "Rückweg ohne Genehmigung: offen, Flash „noch nicht bestätigt“", "created|1",
		s.queryText(t, "SELECT status FROM event_payments WHERE paypal_order_id=$1", idaOrderID)+"|"+
			has(ida.client.get(t, "/events/"+paidEventID).Body, "Die Zahlung ist bei PayPal noch nicht bestätigt."))
	fake.Void(idaOrderID)
	s.runPaymentTicker(t)
	s.check(t, "Ticker: verworfene Order verfällt", "expired", s.queryText(t, "SELECT status FROM event_payments WHERE paypal_order_id=$1", idaOrderID))

	// ---------- Gegenproben ----------
	s.check(t, "Ohne Login: Start → Login", "1", has(anonymous.post(t, "/events/"+paidEventID+"/payment", nil).redirectURL(), "/login"))
	s.check(t, "Nicht angemeldet: 409 mit Meldung", "409|1", func() string {
		refused := notRegistered.client.postHTMX(t, "/events/"+paidEventID+"/payment", nil)
		return refused.code() + "|" + has(refused.Body, "Melde dich zuerst zum Event an.")
	}())
	s.check(t, "Freies Event: 409", "409", alice.client.postHTMX(t, "/events/"+freeEventID+"/payment", nil).code())
	s.check(t, "Unbekanntes Event: 404", "404", alice.client.postHTMX(t, "/events/999999/payment", nil).code())
	orgaMember := s.newPayer(t, "ZahlerOrga")
	s.attend(t, orgaMember, paidEventID)
	orga.postHTMX(t, "/management/events/"+paidEventID+"/attendees/"+orgaMember.userID+"/status", formValues("status", "orga"))
	s.check(t, "Status Orga: kein Knopf, 409", "0|409", has(orgaMember.client.get(t, "/events/"+paidEventID).Body, "Mit PayPal bezahlen")+"|"+
		orgaMember.client.postHTMX(t, "/events/"+paidEventID+"/payment", nil).code())

	// Übernahme: niemand bezahlt mit einem fremden Konto
	s.attend(t, notRegistered, paidEventID)
	admin.postHTMX(t, "/admin/users/"+notRegistered.userID+"/impersonate", nil)
	s.check(t, "Übernahme: Start 403, keine Zeile", "403|0", admin.postHTMX(t, "/events/"+paidEventID+"/payment", nil).code()+"|"+
		s.queryText(t, "SELECT count(*) FROM event_payments WHERE payer_user_id=$1", notRegistered.userID))
	admin.post(t, "/impersonation/end", nil)

	// Rückweg: fremde Event-ID, ungültiger und unbekannter Token
	s.check(t, "Rückweg mit fremder Event-ID: 404", "404", alice.client.get(t, "/events/"+freeEventID+"/payment/return?token="+aliceOrderID).code())
	s.check(t, "Rückweg mit ungültigem Token: 404", "404|404", alice.client.get(t, "/events/"+paidEventID+"/payment/return?token=abc'%3E").code()+"|"+
		alice.client.get(t, "/events/"+paidEventID+"/payment/return").code())
	s.check(t, "Rückweg mit unbekannter Order: 404", "404", alice.client.get(t, "/events/"+paidEventID+"/payment/return?token=ORD-UNBEKANNT").code())
	s.check(t, "Abbruch mit kaputter Event-ID: 404", "404", anonymous.get(t, "/events/abc/payment/cancel").code())

	// Vorbei: kein Knopf, 409
	orga.postHTMX(t, "/management/events", withEntryFee(curlForm(t, "name=Zahlende 2020&starts_at=2020-09-10T18:00&ends_at=2020-09-12T14:00&max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=5")))
	endedEventID := s.queryText(t, "SELECT id FROM events WHERE name='Zahlende 2020'")
	requireID(t, "zahlende", endedEventID)
	s.addAttendee(t, endedEventID, notRegistered.userID, "registered")
	s.check(t, "Vorbei: kein Knopf, 409", "0|409", has(notRegistered.client.get(t, "/events/"+endedEventID).Body, "Mit PayPal bezahlen")+"|"+
		notRegistered.client.postHTMX(t, "/events/"+endedEventID+"/payment", nil).code())

	// Höchstens fünf Versuche je Stunde
	for attempt := 1; attempt <= 5; attempt++ {
		s.check(t, "Versuch erlaubt", "303", notRegistered.client.post(t, "/events/"+paidEventID+"/payment", nil).code())
	}
	s.check(t, "6. Versuch in einer Stunde: 429", "429", notRegistered.client.postHTMX(t, "/events/"+paidEventID+"/payment", nil).code())

	// ---------- Zahlung für mehrere Personen ----------
	s.testPaymentsPaidBy(t)
	s.testPaymentsOthersPage(t)
	s.testPaymentsForOthers(t)
	s.testPaymentFindings(t)
	s.testPaymentReading(t)
	s.testPaymentMails(t)
	s.testPaymentSharesAdmin(t)

	// ---------- Verwaltung: Teilnehmerliste, Liste aller Zahlungen, Erstatten, Mails ----------
	s.testPaymentAdministration(t, paidEventID, freeEventID, alice, bob)

	// ---------- Aufräumen: PayPal aus, Secret entfernt ----------
	s.check(t, "PayPal ausschalten", "/admin/settings/paypal", admin.postHTMX(t, "/admin/settings/paypal", formValues("mode", "sandbox",
		"client_id", paypaltest.ClientID, "should_remove_client_secret", "on")).header("HX-Redirect"))
	s.check(t, "Aus: kein Knopf mehr", "0", has(frida.client.get(t, "/events/"+paidEventID).Body, "Mit PayPal bezahlen"))
	const stillChecked = "Wir prüfen deine Zahlung automatisch noch einmal"
	ida.client.get(t, "/events/"+paidEventID+"/payment/return?token="+idaOrderID)
	s.check(t, "… der Rückweg einer abgelaufenen Zahlung nennt ihren Ausgang", "expired|1|0", func() string {
		page := ida.client.get(t, "/events/"+paidEventID).Body
		return s.queryText(t, "SELECT status FROM event_payments WHERE paypal_order_id=$1", idaOrderID) + "|" +
			has(page, expiredPaymentFlash) + "|" + has(page, stillChecked)
	}())
	s.exec(t, "UPDATE event_payments SET status='created' WHERE paypal_order_id=$1", idaOrderID)
	ida.client.get(t, "/events/"+paidEventID+"/payment/return?token="+idaOrderID)
	s.check(t, "… eine offene wird weiter geprüft und bleibt offen", "created|1", s.queryText(t,
		"SELECT status FROM event_payments WHERE paypal_order_id=$1", idaOrderID)+"|"+has(ida.client.get(t, "/events/"+paidEventID).Body, stillChecked))
	s.exec(t, "UPDATE event_payments SET status='expired' WHERE paypal_order_id=$1", idaOrderID)
	s.runPaymentTicker(t) // PayPal nicht bereit: ändert nichts
	s.check(t, "… Ticker ruht, offene Zahlungen bleiben", "1", boolText(s.queryText(t,
		"SELECT count(*) FROM event_payments WHERE status='created'") != "0"))
}

// payWithPayPal meldet den Zahler an, bezahlt über Knopf, Fake-Checkout und Rückweg und
// liefert die Order-ID ("" bei Fehlern).
func (s *suite) payWithPayPal(t *testing.T, member payer, eventID string) string {
	t.Helper()
	s.attend(t, member, eventID)
	_, orderID := s.startPayment(t, member, eventID)
	if orderID == "" {
		return ""
	}
	returnPath := s.approveAtPayPal(t, member, orderID)
	if returnPath == "" {
		return ""
	}
	member.client.get(t, returnPath)
	return orderID
}

// testPaymentAdministration prüft die Verwaltung der Zahlungen bei eingeschaltetem PayPal (Fake):
// Badge und „Erstatten“ in der Teilnehmerliste, Erstatten mit allen Gegenproben, Warnung beim
// Herabstufen, Löschschutz, die Liste aller Zahlungen und die Mails über Zahlungen.
func (s *suite) testPaymentAdministration(t *testing.T, paidEventID, freeEventID string, alice, bob payer) {
	admin, orga, anonymous, fake := s.adminClient, s.orgaClient, s.anonymous, s.paypalFake
	ctx := context.Background()
	runNotifications := func() { s.application.RunNotificationTasks(ctx, s.appLogger) }
	refundPath := func(eventID string, member payer) string {
		return "/management/events/" + eventID + "/attendees/" + member.userID + "/refund"
	}
	// refunds of earlier areas (testPaymentMails) stay in the fake: count only the new ones
	refundsAtStart := len(fake.Refunds())
	refundCount := func() int { return len(fake.Refunds()) - refundsAtStart }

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
	runNotifications() // Grundlinie
	newConfirmedPayer := func(nickname string) (payer, string) {
		member := s.newPayer(t, nickname)
		s.exec(t, "UPDATE users SET email_confirmed_at = now() WHERE id=$1", member.userID)
		return member, strings.ToLower(nickname) + "@zahlung.example.org"
	}
	// paymentMails liefert die Mails über Zahlungen an email (ohne die Bestätigung der Anmeldung)
	paymentMails := func(email string) []mailtest.Message {
		var paymentMessages []mailtest.Message
		for _, message := range mailFake.MessagesTo(email) {
			if strings.HasPrefix(message.Header("Subject"), "Zahlung ") {
				paymentMessages = append(paymentMessages, message)
			}
		}
		return paymentMessages
	}
	mailSubjects := func(email string) string {
		var subjects []string
		for _, message := range paymentMails(email) {
			subjects = append(subjects, message.Header("Subject"))
		}
		return strings.Join(subjects, "|")
	}

	// ---------- Bezahlt → Mail „Zahlung eingegangen“ ----------
	kai, kaiEmail := newConfirmedPayer("ZahlerKai")
	kaiOrderID := s.payWithPayPal(t, kai, paidEventID)
	s.check(t, "Kai bezahlt", "completed||paid", s.paymentState(t, kaiOrderID))
	runNotifications()
	received := paymentMails(kaiEmail)
	s.check(t, "Mail „Zahlung eingegangen“: Betreff, Betrag, absoluter Link", "1|1|1|1", func() string {
		if len(received) != 1 {
			return "keine mail: " + strconv.Itoa(len(received))
		}
		return has(received[0].Header("Subject"), "Zahlung eingegangen: Zahlparty 2030") + "|" +
			has(received[0].Text(), "deine Zahlung über "+paymentFeeLabel) + "|" +
			has(received[0].Text(), discordPublicURL+"/events/"+paidEventID) + "|" +
			has(received[0].HTML(), `href="`+discordPublicURL+"/events/"+paidEventID+`"`)
	}())

	// ---------- Teilnehmerliste: Badge, Knopf nur mit Recht ----------
	adminPage := admin.get(t, "/management/events/"+paidEventID+"?q=ZahlerKai").Body
	s.check(t, "Admin: Badge, Erstatten mit Rückfrage, Warnung beim Abmelden", "1|1|1|1", strings.Join([]string{
		has(adminPage, "PayPal "+paymentFeeLabel), has(adminPage, `hx-post="`+refundPath(paidEventID, kai)),
		has(adminPage, paymentFeeLabel+" an ZahlerKai per PayPal erstatten? Der Status wird auf angemeldet gesetzt."),
		has(adminPage, "ZahlerKai hat per PayPal bezahlt. Die Zahlung wird nicht automatisch erstattet.")}, "|"))
	orgaPage := orga.get(t, "/management/events/"+paidEventID+"?q=ZahlerKai").Body
	s.check(t, "Orga ohne payments.refund: Badge ja, Erstatten nein", "1|0",
		has(orgaPage, "PayPal "+paymentFeeLabel)+"|"+has(orgaPage, "/refund"))
	eventPage := admin.get(t, "/management/events/"+paidEventID).Body
	s.check(t, "Admin-Seite: Karte PayPal-Zahlungen mit Link, kein Löschen", "1|1|0", has(eventPage, "PayPal-Zahlungen</h2>")+"|"+
		has(eventPage, `href="/management/events/`+paidEventID+`/payments"`)+"|"+has(eventPage, `hx-delete="/management/events/`+paidEventID+`?from=editor"`))

	// ---------- Gegenproben Erstatten ----------
	s.check(t, "Ohne Login: Erstatten → Login", "1", has(anonymous.post(t, refundPath(paidEventID, kai), nil).redirectURL(), "/login"))
	s.check(t, "Ohne payments.refund: 403", "403", orga.postHTMX(t, refundPath(paidEventID, kai), nil).code())
	s.check(t, "Teilnehmer: 403", "403", kai.client.postHTMX(t, refundPath(paidEventID, kai), nil).code())
	s.check(t, "Unbekanntes Event: 404", "404", admin.postHTMX(t, "/management/events/999999/attendees/"+kai.userID+"/refund", nil).code())
	notPaid := admin.postHTMX(t, refundPath(freeEventID, alice), nil)
	s.check(t, "Ohne Zahlung: 409 mit Meldung", "409|1", notPaid.code()+"|"+has(notPaid.Body, "keine abgeschlossene PayPal-Zahlung"))
	s.check(t, "… nichts erstattet, Kai unverändert", "0|completed||paid", strconv.Itoa(refundCount())+"|"+s.paymentState(t, kaiOrderID))

	// PayPal lehnt ab / ist nicht erreichbar: Meldung, nichts geändert
	fake.SetRefundOutcome(paypaltest.OutcomeDeclined)
	declined := admin.postHTMX(t, refundPath(paidEventID, kai), nil)
	s.check(t, "PayPal lehnt ab: 409 mit Meldung, nichts geändert", "409|1|0|completed||paid",
		declined.code()+"|"+has(declined.Body, "PayPal hat die Erstattung abgelehnt")+"|"+strconv.Itoa(refundCount())+"|"+s.paymentState(t, kaiOrderID))
	fake.SetRefundOutcome(paypaltest.OutcomeUnavailable)
	unavailable := admin.postHTMX(t, refundPath(paidEventID, kai), nil)
	s.check(t, "PayPal nicht erreichbar: 503 mit Meldung, nichts geändert, letzter Fehler", "503|1|0|completed||paid|1",
		unavailable.code()+"|"+has(unavailable.Body, "In Respawn wurde nichts geändert")+"|"+strconv.Itoa(refundCount())+"|"+
			s.paymentState(t, kaiOrderID)+"|"+boolText(s.queryText(t, "SELECT last_error FROM paypal_settings WHERE id=1") != ""))
	fake.SetRefundOutcome(paypaltest.OutcomeCompleted)

	// Anderer Modus: Eine Sandbox-Zahlung lässt sich im Live-Modus nicht erstatten – eigene Meldung,
	// kein Aufruf bei PayPal
	s.switchPayPalMode(t, "live")
	otherMode := admin.postHTMX(t, refundPath(paidEventID, kai), nil)
	s.check(t, "Sandbox-Zahlung im Live-Modus: 409 mit eigener Meldung, nichts geändert", "409|1|0|completed||paid",
		otherMode.code()+"|"+has(otherMode.Body, "Diese Zahlung lief über den anderen PayPal-Modus")+"|"+strconv.Itoa(refundCount())+"|"+
			s.paymentState(t, kaiOrderID))
	s.switchPayPalMode(t, "sandbox")

	// ---------- Erstatten ----------
	// Der Schlüssel der Erstattung gehört dem Anteil, nicht der Zahlung
	kaiRefundRequestKey := s.queryText(t, `SELECT event_payment_shares.refund_request_key FROM event_payment_shares
		JOIN event_payments ON event_payments.id = event_payment_shares.payment_id WHERE event_payments.paypal_order_id=$1`, kaiOrderID)
	// Kai sitzt auf A-01 eines Sitzplans: Mit „bezahlt“ geht auch der Platz (internal/seats)
	paymentLocationID, paymentPlanID := s.createSeatingPlanInSQL(t, "Zahlhalle", "Zahlreihe", seatHallCells, seatHallGroups, 5)
	s.exec(t, "UPDATE events SET location_id=$1, seating_plan_id=$2 WHERE id=$3", paymentLocationID, paymentPlanID, paidEventID)
	s.exec(t, "INSERT INTO event_seats (event_id, seating_plan_id, seat_group, seat_number, user_id) VALUES ($1, $2, 'A', 1, $3)",
		paidEventID, paymentPlanID, kai.userID)
	refunded := admin.postHTMX(t, refundPath(paidEventID, kai)+"?q=ZahlerKai", nil)
	s.check(t, "Erstatten: 200, Liste neu, Toast", "200|1|1", refunded.code()+"|"+has(refunded.Body, `id="event-attendees"`)+"|"+
		has(refunded.header("HX-Trigger"), " an ZahlerKai erstattet."))
	s.check(t, "… Platz A-01 freigegeben", "1|0", has(refunded.header("HX-Trigger"), "Platz A-01 freigegeben.")+"|"+
		s.queryText(t, "SELECT count(*) FROM event_seats WHERE event_id=$1", paidEventID))
	s.check(t, "… Zahlung erstattet, Anmeldung angemeldet, von Admin, Refund-ID; kein Badge mehr", "refunded||registered|1|0",
		s.paymentState(t, kaiOrderID)+"|"+s.queryText(t, `SELECT count(*) FROM event_payment_shares
			JOIN event_payments ON event_payments.id = event_payment_shares.payment_id
			WHERE event_payments.paypal_order_id=$1 AND refunded_at IS NOT NULL AND refunded_by_user_id IS NOT NULL
			  AND paypal_refund_id IS NOT NULL`, kaiOrderID)+"|"+
			has(refunded.Body, "PayPal "+paymentFeeLabel+"</span>"))
	s.check(t, "… Anteil erstattet, Betrag und Zahl der Anteile bleiben", "refunded||2500|1", s.shareState(t, kaiOrderID))
	refunds := fake.Refunds()[refundsAtStart:]
	s.check(t, "… genau ein Refund im Fake über den vollen Betrag mit refund_request_key des Anteils", "1|25.00|EUR|refund-"+kaiRefundRequestKey, func() string {
		if len(refunds) != 1 {
			return strconv.Itoa(len(refunds))
		}
		return "1|" + refunds[0].Amount + "|" + refunds[0].Currency + "|" + refunds[0].RequestID
	}())
	s.check(t, "… zweites Erstatten: 409, kein weiterer Refund", "409|1", admin.postHTMX(t, refundPath(paidEventID, kai), nil).code()+"|"+
		strconv.Itoa(refundCount()))
	runNotifications()
	s.check(t, "Mail „Zahlung erstattet“", "Zahlung eingegangen: Zahlparty 2030|Zahlung erstattet: Zahlparty 2030", mailSubjects(kaiEmail))
	s.check(t, "… mit Betrag und Link", "1|1", func() string {
		received := paymentMails(kaiEmail)
		last := received[len(received)-1]
		return has(last.Text(), "deine Zahlung über "+paymentFeeLabel) + "|" + has(last.Text(), discordPublicURL+"/events/"+paidEventID)
	}())
	s.check(t, "Kai sieht wieder den Bezahlknopf", "1", has(kai.client.get(t, "/events/"+paidEventID).Body, "Mit PayPal bezahlen"))

	// ---------- Mail überholt: erstattet, bevor „eingegangen“ hinausging ----------
	mia, miaEmail := newConfirmedPayer("ZahlerMia")
	miaOrderID := s.payWithPayPal(t, mia, paidEventID)
	s.check(t, "Mia: bezahlt, dann sofort erstattet", "200|refunded||registered",
		admin.postHTMX(t, refundPath(paidEventID, mia), nil).code()+"|"+s.paymentState(t, miaOrderID))
	runNotifications()
	s.check(t, "… „eingegangen“ als überholt verworfen, nur „erstattet“ verschickt", "outdated|Zahlung erstattet: Zahlparty 2030",
		s.queryText(t, `SELECT dropped_reason FROM notification_messages WHERE channel='email' AND kind='event_payment_completed'
			AND recipient_user_id=$1`, mia.userID)+"|"+mailSubjects(miaEmail))
	mailPage := admin.get(t, "/admin/settings/mail/messages").Body
	s.check(t, "Admin → E-Mail → Nachrichten zeigt die Arten", "1|1|1", has(mailPage, "Zahlung eingegangen")+"|"+
		has(mailPage, "Zahlung erstattet")+"|"+has(mailPage, "überholt (Zahlung inzwischen geändert)"))

	// ---------- Warnung beim Herabstufen ----------
	downgraded := orga.postHTMX(t, "/management/events/"+paidEventID+"/attendees/"+bob.userID+"/status", formValues("status", "registered"))
	s.check(t, "Bob herabgestuft: Toast warnt, Zahlung bleibt", "200|1|completed",
		downgraded.code()+"|"+has(downgraded.header("HX-Trigger"), "Die Zahlung wird nicht automatisch erstattet.")+"|"+
			s.queryText(t, "SELECT status FROM event_payment_shares WHERE event_id=$1 AND user_id=$2 AND status='completed'", paidEventID, bob.userID))
	s.check(t, "… Bob kann sich trotz „angemeldet“ nicht selbst abmelden (Geld bei PayPal)", "409|registered",
		bob.client.deleteHTMX(t, "/events/"+paidEventID+"/attendance").code()+"|"+
			s.queryText(t, "SELECT status FROM event_attendees WHERE event_id=$1 AND user_id=$2", paidEventID, bob.userID))

	// ---------- Löschschutz: Zahlung ohne bezahlte Anmeldung ----------
	deleteEventID := s.createEvent(t, "Zahllösch 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "zahllösch", deleteEventID)
	lena, _ := newConfirmedPayer("ZahlerLena")
	lenaOrderID := s.payWithPayPal(t, lena, deleteEventID)
	removed := orga.deleteHTMX(t, "/management/events/"+deleteEventID+"/attendees/"+lena.userID)
	s.check(t, "Lena abgemeldet: Toast warnt", "200|1", removed.code()+"|"+has(removed.header("HX-Trigger"), "Die Zahlung wird nicht automatisch erstattet."))
	refused := orga.deleteHTMX(t, "/management/events/"+deleteEventID)
	s.check(t, "Event mit nicht erstatteter Zahlung löschen: 409 mit Meldung", "409|1|1", refused.code()+"|"+
		has(refused.Body, "PayPal-Zahlungen, die nicht erstattet sind")+"|"+s.queryText(t, "SELECT count(*) FROM events WHERE id=$1", deleteEventID))
	s.check(t, "… Admin-Seite: Hinweis statt Löschen", "1|0", func() string {
		page := orga.get(t, "/management/events/"+deleteEventID).Body
		return has(page, "Bitte erst erstatten, dann löschen.") + "|" + has(page, `hx-delete="/management/events/`+deleteEventID+`?from=editor"`)
	}())
	s.check(t, "Abgemeldete Lena erstatten: Zahlung erstattet, keine Anmeldung", "200|refunded||-",
		admin.postHTMX(t, refundPath(deleteEventID, lena), nil).code()+"|"+s.paymentState(t, lenaOrderID))
	// Nur noch eine bestätigte, aber nicht abgebuchte Zahlung: Löschen geht, der Rückweg danach bucht nichts ab
	tina, _ := newConfirmedPayer("ZahlerTina")
	s.attend(t, tina, deleteEventID)
	_, tinaOrderID := s.startPayment(t, tina, deleteEventID)
	tinaReturnPath := s.approveAtPayPal(t, tina, tinaOrderID)
	s.check(t, "Event mit erstatteter und offener Zahlung löschen: 200, Zahlungen weg", "200|0|0",
		orga.deleteHTMX(t, "/management/events/"+deleteEventID).code()+"|"+s.queryText(t, "SELECT count(*) FROM events WHERE id=$1", deleteEventID)+"|"+
			s.queryText(t, "SELECT count(*) FROM event_payments WHERE event_id=$1", deleteEventID))
	s.check(t, "… Rückweg danach: 404, kein Capture", "404|0", tina.client.get(t, tinaReturnPath).code()+"|"+
		strconv.Itoa(s.capturesOfOrder(tinaOrderID)))

	// ---------- Liste aller Zahlungen ----------
	listPath := "/management/events/" + paidEventID + "/payments"
	s.check(t, "Liste ohne Login → Login", "1", has(anonymous.get(t, listPath).redirectURL(), "/login"))
	s.check(t, "Liste ohne events.manage: 403", "403", kai.client.get(t, listPath).code())
	s.check(t, "Liste: unbekanntes Event 404, kaputte ID 404", "404|404", admin.get(t, "/management/events/999999/payments").code()+"|"+
		admin.get(t, "/management/events/abc/payments").code())
	list := orga.get(t, listPath)
	s.check(t, "Liste (Orga): Spalten, erstattet von, Sandbox, Status mit Grund", "200|1|1|1|1|1|1", list.code()+"|"+strings.Join([]string{
		has(list.Body, ">ZahlerKai</a>"), has(list.Body, "Order "+kaiOrderID), has(list.Body, "von "+s.queryText(t, `SELECT refunder.nickname FROM event_payments
			JOIN event_payment_shares ON event_payment_shares.payment_id = event_payments.id
			JOIN users refunder ON refunder.id = event_payment_shares.refunded_by_user_id WHERE paypal_order_id=$1`, kaiOrderID)+"</span>"),
		has(list.Body, "Sandbox"), has(list.Body, "nicht abgebucht"), has(list.Body, "schon bezahlt")}, "|"))
	refundedOnly := orga.get(t, listPath+"?status=refunded").Body
	s.check(t, "Filter erstattet: Kai und Mia, nicht Alice", "1|1|0|1", has(refundedOnly, "Order "+kaiOrderID)+"|"+
		has(refundedOnly, "Order "+miaOrderID)+"|"+has(refundedOnly, ">ZahlerAlice</a>")+"|"+has(refundedOnly, "<p class=\"results-meta\">2 Zahlungen</p>"))
	s.check(t, "Unbekannter Filter zeigt alle", "1", has(orga.get(t, listPath+"?status=kaputt").Body, ">ZahlerAlice</a>"))

	// ---------- Teilnehmerliste: Seiten hinter dem Ende ----------
	// Steht hier und nicht bei den Events, weil es erst jetzt genug Konten für zwei Seiten gibt.
	pagingEventID := s.createEvent(t, "Seitenparty 2030", "max_participants=100&min_age=0&max_tournament_tokens=0")
	requireID(t, "seitenparty", pagingEventID)
	s.exec(t, "INSERT INTO event_attendees (event_id, user_id) SELECT $1, id FROM users ORDER BY id LIMIT 26", pagingEventID)
	s.check(t, "Seitenparty: 26 Anmeldungen", "26", s.queryText(t, "SELECT count(*) FROM event_attendees WHERE event_id=$1", pagingEventID))
	pagingEventURL := "/management/events/" + pagingEventID
	hugePage := orga.getHTMX(t, pagingEventURL+"?page=9223372036854775807")
	s.check(t, "Riesige Seitenzahl: 200, letzte Seite mit Gesamtzahl", "200|1|1", hugePage.code()+"|"+
		has(hugePage.Body, "26 Anmeldungen")+"|"+has(hugePage.Body, "Seite 2 von 2"))
	lastAttendeeID := s.queryText(t, "SELECT user_id FROM event_attendees WHERE event_id=$1 ORDER BY created_at DESC, user_id DESC LIMIT 1", pagingEventID)
	requireID(t, "letzte anmeldung", lastAttendeeID)
	lastRemoved := orga.deleteHTMX(t, pagingEventURL+"/attendees/"+lastAttendeeID+"?page=2")
	s.check(t, "Letzte Zeile der letzten Seite entfernt: Liste zeigt Seite 1 mit 25 Anmeldungen", "200|1|0|0", lastRemoved.code()+"|"+
		has(lastRemoved.Body, "25 Anmeldungen")+"|"+has(lastRemoved.Body, "0 Anmeldungen")+"|"+has(lastRemoved.Body, "Seite 2"))

	// ---------- Aufräumen: Mailserver aus ----------
	mailForm.Del("is_enabled")
	admin.postHTMX(t, "/admin/settings/mail", mailForm)
}

// sharesOfOrder liefert die Anteile der Zahlung zur Order als "Nickname:Status:Grund", nach
// Nickname sortiert und mit Komma getrennt.
func (s *suite) sharesOfOrder(t *testing.T, orderID string) string {
	t.Helper()
	return s.queryText(t, `
		SELECT string_agg(COALESCE(users.nickname, '-') || ':' || event_payment_shares.status || ':' ||
		                  event_payment_shares.not_captured_reason, ',' ORDER BY users.nickname)
		FROM event_payments
		JOIN event_payment_shares ON event_payment_shares.payment_id = event_payments.id
		LEFT JOIN users ON users.id = event_payment_shares.user_id
		WHERE event_payments.paypal_order_id = $1`, orderID)
}

// attendeeStatuses liefert "Nickname=Status" der Anmeldungen zum Event, nach Nickname sortiert
// ("-" = nicht angemeldet).
func (s *suite) attendeeStatuses(t *testing.T, eventID string, nicknames ...string) string {
	t.Helper()
	return s.queryText(t, `
		SELECT string_agg(users.nickname || '=' || COALESCE(event_attendees.status, '-'), ',' ORDER BY users.nickname)
		FROM users LEFT JOIN event_attendees ON event_attendees.user_id = users.id AND event_attendees.event_id = $1
		WHERE users.nickname = ANY($2)`, eventID, nicknames)
}

// paymentCountOf zählt die Zahlungen, die ein Konto im Event gestartet hat.
func (s *suite) paymentCountOf(t *testing.T, eventID string, member payer) string {
	t.Helper()
	return s.queryText(t, "SELECT count(*) FROM event_payments WHERE event_id=$1 AND payer_user_id=$2", eventID, member.userID)
}

// testPaymentsForOthers prüft die Zahlung für mehrere Personen in einer PayPal-Zahlung: Start mit
// Nicknames (Käufer angemeldet oder nicht), eine Order über die Summe, Rückkehr, Abmeldung und
// volles Event zwischen Start und Rückkehr (nichts abgebucht), ausstehende Zahlung, die gemeinsame
// Meldung für Personen, für die nicht bezahlt werden kann, die Grenzen (zehn Personen, Versuche je
// Stunde, Abfragen je Stunde) und die Gegenproben. Eigene Events und Konten; PayPal ist an, der
// Fake-Ausgang steht am Ende wieder auf „abgeschlossen“.
func (s *suite) testPaymentsForOthers(t *testing.T) {
	anonymous, fake := s.anonymous, s.paypalFake
	const (
		eventBase    = "max_participants=%s&min_age=0&max_tournament_tokens=0&entry_fee=25"
		fiftyEuros   = "50,00\u00a0€"
		unavailable  = "Für diese Personen kann nicht bezahlt werden – nicht angemeldet oder schon bezahlt"
		nothingTaken = "Es wurde nichts abgebucht."
	)
	newEvent := func(name, maxParticipants string) string {
		eventID := s.createEvent(t, name, strings.Replace(eventBase, "%s", maxParticipants, 1))
		requireID(t, name, eventID)
		return eventID
	}
	orderOf := func(orderID string) paypaltest.Order {
		for _, order := range fake.Orders() {
			if order.ID == orderID {
				return order
			}
		}
		return paypaltest.Order{}
	}
	fake.SetCaptureOutcome(paypaltest.OutcomeCompleted)
	refundsBefore := len(fake.Refunds())

	// ---------- Käufer nicht angemeldet bezahlt für zwei andere (Nicknames ohne Beachtung der Großschreibung) ----------
	partyID := newEvent("Sammelparty 2030", "10")
	buyer, anna, berta := s.newPayer(t, "FremdKaeufer"), s.newPayer(t, "FremdAnna"), s.newPayer(t, "FremdBerta")
	s.attend(t, anna, partyID)
	s.attend(t, berta, partyID)
	started, orderID := s.startPaymentWithForm(t, buyer, partyID, formValues("is_self_included", "false",
		"nickname", "fremdanna", "nickname", "  FREMDBERTA ", "nickname", "FremdAnna", "nickname", ""))
	s.check(t, "Für zwei andere: Start → 303 zum Fake-Checkout", "303|1", started.code()+"|"+boolText(orderID != ""))
	order := orderOf(orderID)
	s.check(t, "… eine Order über 2 × Eintritt, Beschreibung mit Personenzahl, nichts erstattet", "50.00|Sammelparty 2030 – Eintritt für 2 Personen|0",
		order.Amount+"|"+order.Description+"|"+strconv.Itoa(len(fake.Refunds())-refundsBefore))
	s.check(t, "… Zahlung 5000 Cent, Käufer als Zahler, zwei Anteile à 2500", "created|5000|1|FremdAnna:created:,FremdBerta:created:|2500,2500",
		s.queryText(t, "SELECT status||'|'||amount_cents||'|'||(payer_user_id=$2)::int FROM event_payments WHERE paypal_order_id=$1", orderID, buyer.userID)+"|"+
			s.sharesOfOrder(t, orderID)+"|"+s.queryText(t, `SELECT string_agg(event_payment_shares.amount_cents::text, ',' ORDER BY event_payment_shares.id) FROM event_payment_shares
				JOIN event_payments ON event_payments.id = event_payment_shares.payment_id WHERE paypal_order_id=$1`, orderID))
	s.check(t, "… bis zur Rückkehr bleiben beide angemeldet", "FremdAnna=registered,FremdBerta=registered", s.attendeeStatuses(t, partyID, "FremdAnna", "FremdBerta"))
	buyer.client.get(t, s.approveAtPayPal(t, buyer, orderID))
	s.check(t, "Rückkehr: Zahlung und beide Anteile abgeschlossen, ein Capture, beide bezahlt", "completed||FremdAnna:completed:,FremdBerta:completed:|1|FremdAnna=paid,FremdBerta=paid",
		s.queryText(t, "SELECT status||'|'||not_captured_reason FROM event_payments WHERE paypal_order_id=$1", orderID)+"|"+s.sharesOfOrder(t, orderID)+"|"+strconv.Itoa(s.capturesOfOrder(orderID))+"|"+
			s.attendeeStatuses(t, partyID, "FremdAnna", "FremdBerta"))
	page := buyer.client.get(t, "/events/"+partyID).Body
	s.check(t, "… Käufer bleibt unangemeldet, Meldung mit Personenzahl und Betrag", "FremdKaeufer=-|1",
		s.attendeeStatuses(t, partyID, "FremdKaeufer")+"|"+has(page, "Deine Zahlung über "+fiftyEuros+" für 2 Personen ist eingegangen"))

	// ---------- Käufer angemeldet bezahlt sich selbst und zwei andere ----------
	buyerB, carl, dora := s.newPayer(t, "FremdKaeuferB"), s.newPayer(t, "FremdCarl"), s.newPayer(t, "FremdDora")
	for _, member := range []payer{buyerB, carl, dora} {
		s.attend(t, member, partyID)
	}
	_, orderB := s.startPaymentWithForm(t, buyerB, partyID, formValues("nickname", "FremdCarl", "nickname", "FremdDora"))
	s.check(t, "Selbst + 2 andere: Order über 3 × Eintritt", "75.00|Sammelparty 2030 – Eintritt für 3 Personen",
		orderOf(orderB).Amount+"|"+orderOf(orderB).Description)
	buyerB.client.get(t, s.approveAtPayPal(t, buyerB, orderB))
	s.check(t, "… alle drei bezahlt, drei Anteile, ein Capture", "completed|FremdCarl:completed:,FremdDora:completed:,FremdKaeuferB:completed:|1|FremdCarl=paid,FremdDora=paid,FremdKaeuferB=paid",
		s.queryText(t, "SELECT status FROM event_payments WHERE paypal_order_id=$1", orderB)+"|"+s.sharesOfOrder(t, orderB)+"|"+
			strconv.Itoa(s.capturesOfOrder(orderB))+"|"+s.attendeeStatuses(t, partyID, "FremdKaeuferB", "FremdCarl", "FremdDora"))
	s.check(t, "… Meldung nennt 3 Personen und 75,00 €", "1|1", func() string {
		flash := buyerB.client.get(t, "/events/"+partyID).Body
		return has(flash, "Deine Zahlung über 75,00\u00a0€ für 3 Personen ist eingegangen") + "|" + has(flash, "alle sind als bezahlt eingetragen")
	}())

	// ---------- Ein Empfänger meldet sich zwischen Start und Rückkehr ab ----------
	buyerC, egon, finn := s.newPayer(t, "FremdKaeuferC"), s.newPayer(t, "FremdEgon"), s.newPayer(t, "FremdFinn")
	s.attend(t, egon, partyID)
	s.attend(t, finn, partyID)
	_, orderC := s.startPaymentWithForm(t, buyerC, partyID, formValues("is_self_included", "false", "nickname", "FremdEgon", "nickname", "FremdFinn"))
	returnPathC := s.approveAtPayPal(t, buyerC, orderC)
	s.check(t, "Finn meldet sich ab", "200", finn.client.deleteHTMX(t, "/events/"+partyID+"/attendance").code())
	buyerC.client.get(t, returnPathC)
	page = buyerC.client.get(t, "/events/"+partyID).Body
	s.check(t, "Nichts abgebucht: Grund nur bei Finn, Egon bleibt angemeldet, Meldung nennt Finn", "not_captured|not_registered|FremdEgon:not_captured:,FremdFinn:not_captured:not_registered|0|FremdEgon=registered,FremdFinn=-|1|1|0",
		s.queryText(t, "SELECT status||'|'||not_captured_reason FROM event_payments WHERE paypal_order_id=$1", orderC)+"|"+s.sharesOfOrder(t, orderC)+"|"+
			strconv.Itoa(s.capturesOfOrder(orderC))+"|"+s.attendeeStatuses(t, partyID, "FremdEgon", "FremdFinn")+"|"+
			has(page, "Für FremdFinn konnte nicht bezahlt werden")+"|"+has(page, nothingTaken)+"|"+has(page, "FremdEgon konnte"))

	// ---------- Das Event wird zwischen Start und Rückkehr für alle zu voll ----------
	miniID := newEvent("Sammelmini 2030", "3")
	buyerD, gina, hugo, ivo, jana := s.newPayer(t, "FremdKaeuferD"), s.newPayer(t, "FremdGina"), s.newPayer(t, "FremdHugo"),
		s.newPayer(t, "FremdIvo"), s.newPayer(t, "FremdJana")
	for _, member := range []payer{gina, hugo, ivo, jana} {
		s.attend(t, member, miniID)
	}
	ginaAndHugo := formValues("is_self_included", "false", "nickname", "FremdGina", "nickname", "FremdHugo")
	_, orderD := s.startPaymentWithForm(t, buyerD, miniID, ginaAndHugo)
	returnPathD := s.approveAtPayPal(t, buyerD, orderD)
	s.check(t, "Zwei Plätze von drei frei: Start erlaubt", "1", boolText(orderD != "" && returnPathD != ""))
	s.addAttendee(t, miniID, ivo.userID, "paid")
	s.addAttendee(t, miniID, jana.userID, "paid")
	buyerD.client.get(t, returnPathD)
	page = buyerD.client.get(t, "/events/"+miniID).Body
	s.check(t, "Nicht genug Plätze für beide: nichts abgebucht, Grund für alle, beide bleiben angemeldet", "not_captured|event_full|FremdGina:not_captured:event_full,FremdHugo:not_captured:event_full|0|FremdGina=registered,FremdHugo=registered|1",
		s.queryText(t, "SELECT status||'|'||not_captured_reason FROM event_payments WHERE paypal_order_id=$1", orderD)+"|"+s.sharesOfOrder(t, orderD)+"|"+
			strconv.Itoa(s.capturesOfOrder(orderD))+"|"+s.attendeeStatuses(t, miniID, "FremdGina", "FremdHugo")+"|"+
			has(page, "Nicht genug freie Plätze für alle 2 Personen. "+nothingTaken))
	paymentsBefore := s.paymentCountOf(t, miniID, buyerD)
	tooFull := buyerD.client.postHTMX(t, "/events/"+miniID+"/payment", ginaAndHugo)
	s.check(t, "Start bei zu wenig Plätzen für alle: 409 mit Meldung, keine neue Zahlung", "409|1|"+paymentsBefore,
		tooFull.code()+"|"+has(tooFull.Body, "nicht genug Plätze frei")+"|"+s.paymentCountOf(t, miniID, buyerD))

	// ---------- Start: Grenzen und die gemeinsame Meldung ----------
	edgeID := newEvent("Sammelrand 2030", "20")
	checker := s.newPayer(t, "FremdPruefer")
	s.newPayer(t, "FremdAbwesend") // Konto, nicht angemeldet
	paidPerson, orgaPerson := s.newPayer(t, "FremdBezahlt"), s.newPayer(t, "FremdOrgaPerson")
	s.addAttendee(t, edgeID, paidPerson.userID, "paid")
	s.addAttendee(t, edgeID, orgaPerson.userID, "orga")
	var messageTexts []string
	for _, nickname := range []string{"FremdGibtEsNicht", "FremdAbwesend", "FremdBezahlt", "FremdOrgaPerson"} {
		refused := checker.client.postHTMX(t, "/events/"+edgeID+"/payment", formValues("is_self_included", "false", "nickname", nickname))
		s.check(t, "Nicht bezahlbar ("+nickname+"): 409 mit Namen und ohne Abbuchung", "409|1|1", refused.code()+"|"+
			has(refused.Body, unavailable+": "+nickname+".")+"|"+has(refused.Body, nothingTaken))
		messageTexts = append(messageTexts, strings.ReplaceAll(refused.Body, nickname, "NAME"))
	}
	s.check(t, "… die vier Fälle haben denselben Text (der Käufer erfährt nie, warum)", "1|0", boolText(
		messageTexts[0] == messageTexts[1] && messageTexts[1] == messageTexts[2] && messageTexts[2] == messageTexts[3])+"|"+s.paymentCountOf(t, edgeID, checker))
	manyNicknames := url.Values{"is_self_included": {"false"}}
	for i := 1; i <= 11; i++ {
		manyNicknames.Add("nickname", "FremdViele"+strconv.Itoa(i))
	}
	tooMany := checker.client.postHTMX(t, "/events/"+edgeID+"/payment", manyNicknames)
	s.check(t, "11 Personen: 422, keine Zahlung", "422|1|0", tooMany.code()+"|"+has(tooMany.Body, "höchstens für 10 Personen")+"|"+s.paymentCountOf(t, edgeID, checker))
	manyNicknames.Del("is_self_included")
	manyNicknames.Del("nickname")
	for i := 1; i <= 10; i++ {
		manyNicknames.Add("nickname", "FremdViele"+strconv.Itoa(i))
	}
	s.check(t, "10 andere + man selbst = 11 Personen: 422", "422", checker.client.postHTMX(t, "/events/"+edgeID+"/payment", manyNicknames).code())
	flood := url.Values{"is_self_included": {"false"}}
	for i := 1; i <= 51; i++ {
		flood.Add("nickname", "FremdFlut"+strconv.Itoa(i))
	}
	s.check(t, "Über 50 Werte im Formular: 422, bevor etwas nachgeschlagen wird", "422", checker.client.postHTMX(t, "/events/"+edgeID+"/payment", flood).code())
	nobody := checker.client.postHTMX(t, "/events/"+edgeID+"/payment", formValues("is_self_included", "false", "nickname", "  "))
	s.check(t, "Niemand gewählt: 422 mit Meldung", "422|1", nobody.code()+"|"+has(nobody.Body, "Wähle mindestens eine Person"))

	// Der eigene Nickname in der Liste ist man selbst
	selfBuyer := s.newPayer(t, "FremdSelbst")
	s.attend(t, selfBuyer, edgeID)
	_, selfOrderID := s.startPaymentWithForm(t, selfBuyer, edgeID, formValues("is_self_included", "false", "nickname", "fremdselbst"))
	s.check(t, "Eigener Nickname in der Liste = selbst: eine Person, Betrag und Beschreibung wie beim Knopf", "2500|Sammelrand 2030|FremdSelbst:created:",
		s.queryText(t, "SELECT amount_cents FROM event_payments WHERE paypal_order_id=$1", selfOrderID)+"|"+orderOf(selfOrderID).Description+"|"+s.sharesOfOrder(t, selfOrderID))
	selfBuyer.client.get(t, s.approveAtPayPal(t, selfBuyer, selfOrderID))
	s.check(t, "… und bezahlt", "completed", s.queryText(t, "SELECT status FROM event_payments WHERE paypal_order_id=$1", selfOrderID))

	// Nicknames sind Eingaben: in der Meldung nur als Text
	scriptName := "<script>alert(1)</script>"
	checker.client.post(t, "/events/"+edgeID+"/payment", formValues("is_self_included", "false", "nickname", scriptName))
	page = checker.client.get(t, "/events/"+edgeID).Body
	s.check(t, "XSS im Nickname: nur escaped in der Meldung", "1|0", has(page, "&lt;script&gt;alert(1)&lt;/script&gt;")+"|"+has(page, scriptName))

	// ---------- Ausstehend: alle bleiben angemeldet, niemand kann doppelt bezahlen ----------
	waitID := newEvent("Sammelwarte 2030", "10")
	buyerE, kira, lena := s.newPayer(t, "FremdKaeuferE"), s.newPayer(t, "FremdKira"), s.newPayer(t, "FremdLena")
	s.attend(t, kira, waitID)
	s.attend(t, lena, waitID)
	fake.SetCaptureOutcome(paypaltest.OutcomePending)
	_, orderE := s.startPaymentWithForm(t, buyerE, waitID, formValues("is_self_included", "false", "nickname", "FremdKira", "nickname", "FremdLena"))
	buyerE.client.get(t, s.approveAtPayPal(t, buyerE, orderE))
	fake.SetCaptureOutcome(paypaltest.OutcomeCompleted)
	s.check(t, "Ausstehend: alle Anteile ausstehend, beide bleiben angemeldet, Meldung", "pending|FremdKira:pending:,FremdLena:pending:|FremdKira=registered,FremdLena=registered|1",
		s.queryText(t, "SELECT status FROM event_payments WHERE paypal_order_id=$1", orderE)+"|"+s.sharesOfOrder(t, orderE)+"|"+
			s.attendeeStatuses(t, waitID, "FremdKira", "FremdLena")+"|"+has(buyerE.client.get(t, "/events/"+waitID).Body, "PayPal prüft deine Zahlung noch"))
	twice := buyerE.client.postHTMX(t, "/events/"+waitID+"/payment", formValues("is_self_included", "false", "nickname", "FremdKira"))
	s.check(t, "Während der Prüfung: erneut für Kira bezahlen → gemeinsame Meldung", "409|1", twice.code()+"|"+has(twice.Body, unavailable+": FremdKira."))
	s.runPaymentTicker(t)
	s.check(t, "Ticker: noch ausstehend", "pending", s.queryText(t, "SELECT status FROM event_payments WHERE paypal_order_id=$1", orderE))
	s.check(t, "PayPal gibt das Geld frei", "1", boolText(fake.CompletePendingCapture(s.queryText(t, "SELECT paypal_capture_id FROM event_payments WHERE paypal_order_id=$1", orderE))))
	s.runPaymentTicker(t)
	s.check(t, "Ticker: beide bezahlt", "completed|FremdKira:completed:,FremdLena:completed:|FremdKira=paid,FremdLena=paid",
		s.queryText(t, "SELECT status FROM event_payments WHERE paypal_order_id=$1", orderE)+"|"+s.sharesOfOrder(t, orderE)+"|"+s.attendeeStatuses(t, waitID, "FremdKira", "FremdLena"))

	// ---------- Höchstens fünf Zahlungen je Käufer und Event, auch für andere ----------
	limitID := newEvent("Sammelgrenze 2030", "10")
	buyerF, maxPlayer := s.newPayer(t, "FremdKaeuferF"), s.newPayer(t, "FremdMax")
	s.attend(t, maxPlayer, limitID)
	for attempt := 1; attempt <= 5; attempt++ {
		s.check(t, "Versuch für andere erlaubt", "303", buyerF.client.post(t, "/events/"+limitID+"/payment",
			formValues("is_self_included", "false", "nickname", "FremdMax")).code())
	}
	sixth := buyerF.client.postHTMX(t, "/events/"+limitID+"/payment", formValues("is_self_included", "false", "nickname", "FremdMax"))
	s.check(t, "6. Versuch in einer Stunde: 429", "429|5", sixth.code()+"|"+s.paymentCountOf(t, limitID, buyerF))
	for _, openOrderID := range strings.Fields(s.queryText(t, "SELECT string_agg(paypal_order_id, ' ') FROM event_payments WHERE event_id=$1", limitID)) {
		fake.Void(openOrderID)
	}
	s.runPaymentTicker(t)
	s.check(t, "… offene Orders aufgegeben", "0", s.queryText(t, "SELECT count(*) FROM event_payments WHERE event_id=$1 AND status <> 'expired'", limitID))

	// ---------- Abfragen je Konto und Stunde ----------
	searcher := s.newPayer(t, "FremdSucher")
	unknownNicknames := func(batch int) url.Values {
		form := url.Values{"is_self_included": {"false"}}
		for i := 1; i <= 10; i++ {
			form.Add("nickname", "FremdNiemand"+strconv.Itoa(batch)+"x"+strconv.Itoa(i))
		}
		return form
	}
	for batch := 1; batch <= 3; batch++ {
		s.check(t, "30 unbekannte Nicknames in drei Anfragen: je 409", "409", searcher.client.postHTMX(t, "/events/"+edgeID+"/payment", unknownNicknames(batch)).code())
	}
	limited := searcher.client.postHTMX(t, "/events/"+edgeID+"/payment", unknownNicknames(4))
	s.check(t, "Ab dem 31. Nickname in einer Stunde: 429 mit Meldung", "429|1", limited.code()+"|"+has(limited.Body, "zu viele Namen"))
	s.check(t, "… andere Konten sind nicht betroffen", "409", checker.client.postHTMX(t, "/events/"+edgeID+"/payment",
		formValues("is_self_included", "false", "nickname", "FremdNochNiemand")).code())

	// ---------- Gegenproben ----------
	s.check(t, "Ohne Login: Start für andere → Login", "1", has(anonymous.post(t, "/events/"+partyID+"/payment",
		formValues("nickname", "FremdAnna")).redirectURL(), "/login"))
	s.check(t, "Order eines anderen Events auf der Rückkehr-Route: 404", "404", buyer.client.get(t, "/events/"+miniID+"/payment/return?token="+orderID).code())
	s.check(t, "Bezahlte Person: erneut für sie zu bezahlen scheitert mit der gemeinsamen Meldung", "409|1", func() string {
		again := buyer.client.postHTMX(t, "/events/"+partyID+"/payment", formValues("is_self_included", "false", "nickname", "FremdAnna"))
		return again.code() + "|" + has(again.Body, unavailable+": FremdAnna.")
	}())
}
