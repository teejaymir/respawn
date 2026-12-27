//go:build e2e

package e2e

// Bereich „Zahlungen“, Teil „bezahlt von“: wer erfährt, von wem der eigene Eintritt bezahlt wurde
// (Event-Karte auf Event-, Eventlisten- und Startseite, „Meine LAN“) und wer nicht (Käufer,
// Gäste, fremde Konten); die Teilnehmerliste der Orga mit Zahler im Badge und im Erstatten-Dialog,
// gelöschtes Zahler-Konto, ausstehende Anteile und Escaping. Läuft innerhalb von testPayments
// (PayPal ist an); der Fake-Ausgang ist am Ende wieder „abgeschlossen“.

import (
	"strconv"
	"strings"
	"testing"

	"respawn/internal/paypal/paypaltest"
)

// cardOf liefert die Event-Karte des Events aus einer Seite (ab dem Anker der Karte bis zu ihrem
// Ende, "" ohne Karte).
func cardOf(page, eventID string) string {
	_, card, found := strings.Cut(page, `id="event-`+eventID+`"`)
	if !found {
		return ""
	}
	card, _, _ = strings.Cut(card, "</article>")
	return card
}

// testPaymentsPaidBy prüft die Hinweise „bezahlt von …“. Eigene Konten (Präfix Pb) und Events.
func (s *suite) testPaymentsPaidBy(t *testing.T) {
	admin, fake, anonymous := s.adminClient, s.paypalFake, s.anonymous
	fake.SetCaptureOutcome(paypaltest.OutcomeCompleted)
	defer fake.SetCaptureOutcome(paypaltest.OutcomeCompleted)

	// ---------- Hilfen ----------
	pay := func(eventID string, buyer payer, nicknames ...string) {
		t.Helper()
		form := formValues("is_self_included", "true")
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
	}
	// cardsOf liefert die Karte des Events auf Event-, Eventlisten- und Startseite (200 geprüft).
	cardsOf := func(client *client, eventID string) (eventPage, listPage, homePage string) {
		t.Helper()
		pages := []string{"/events/" + eventID, "/events", "/"}
		cards := make([]string, len(pages))
		codes := make([]string, len(pages))
		for index, path := range pages {
			page := client.get(t, path)
			codes[index], cards[index] = page.code(), cardOf(page.Body, eventID)
		}
		s.check(t, "Seiten mit Event-Karte antworten 200", "200|200|200", strings.Join(codes, "|"))
		return cards[0], cards[1], cards[2]
	}
	allCards := func(client *client, eventID string) string {
		t.Helper()
		eventPage, listPage, homePage := cardsOf(client, eventID)
		return eventPage + "\n" + listPage + "\n" + homePage
	}

	// ---------- (1) Käufer bezahlt für sich und zwei andere ----------
	eventID := s.createEvent(t, "Zahlerparty 2032", "max_participants=20&min_age=0&max_tournament_tokens=0&entry_fee=25")
	requireID(t, "zahlerparty", eventID)
	buyer := s.newPayer(t, "PbKaeuferX1")
	first, second, stranger := s.newPayer(t, "PbEmpfaengerA"), s.newPayer(t, "PbEmpfaengerB"), s.newPayer(t, "PbFremder")
	for _, member := range []payer{buyer, first, second} {
		s.attend(t, member, eventID)
	}
	pay(eventID, buyer, "PbEmpfaengerA", "PbEmpfaengerB")
	s.check(t, "(1) alle drei bezahlt", "PbEmpfaengerA=paid,PbEmpfaengerB=paid,PbKaeuferX1=paid",
		s.attendeeStatuses(t, eventID, "PbKaeuferX1", "PbEmpfaengerA", "PbEmpfaengerB"))
	const paidLine = "Du bist angemeldet und hast bezahlt"
	firstCards := allCards(first.client, eventID)
	s.check(t, "(1) Empfänger A: Karte (Event, Liste, Start) nennt den Käufer, nicht B", "3|1|0",
		strconv.Itoa(strings.Count(firstCards, paidLine+" – bezahlt von PbKaeuferX1"))+"|"+
			has(firstCards, "bezahlt von PbKaeuferX1")+"|"+has(firstCards, "PbEmpfaengerB"))
	secondCards := allCards(second.client, eventID)
	s.check(t, "(1) Empfänger B: Karte nennt nur den Käufer, nicht A", "1|0",
		has(secondCards, "bezahlt von PbKaeuferX1")+"|"+has(secondCards, "PbEmpfaengerA"))
	buyerCards := allCards(buyer.client, eventID)
	s.check(t, "(1) Käufer: bezahlt, aber kein „bezahlt von“", "1|0|0", has(buyerCards, paidLine)+"|"+has(buyerCards, "bezahlt von")+"|"+
		has(buyerCards, "PbEmpfaenger"))
	guestCards, strangerCards := allCards(anonymous, eventID), allCards(stranger.client, eventID)
	s.check(t, "(1) Gast und Fremder: Karte da, aber nie „bezahlt von“ oder ein Nickname der Zahlung", "1|1|0|0|0|0",
		has(guestCards, "Zahlerparty 2032")+"|"+has(strangerCards, "Zahlerparty 2032")+"|"+has(guestCards, "bezahlt von")+"|"+
			has(strangerCards, "bezahlt von")+"|"+has(guestCards+strangerCards, "PbKaeuferX1")+"|"+has(guestCards+strangerCards, "PbEmpfaenger"))

	// ---------- (2) Meine LAN ----------
	firstDashboard := first.client.get(t, "/dashboard")
	buyerDashboard := buyer.client.get(t, "/dashboard")
	s.check(t, "(2) Meine LAN: Empfänger sieht den Käufer, der Käufer niemanden", "200|1|200|0|0",
		firstDashboard.code()+"|"+has(firstDashboard.Body, "bezahlt von PbKaeuferX1")+"|"+buyerDashboard.code()+"|"+
			has(buyerDashboard.Body, "bezahlt von")+"|"+has(buyerDashboard.Body, "PbEmpfaenger"))

	// ---------- (3) Teilnehmerliste der Orga ----------
	list := admin.get(t, "/management/events/"+eventID).Body
	rowOf := func(page, nickname string) string {
		_, row, _ := strings.Cut(page, "aria-label=\"Status von "+nickname+"\"")
		row, _, _ = strings.Cut(row, "</tr>")
		return row
	}
	firstRow, buyerRow := rowOf(list, "PbEmpfaengerA"), rowOf(list, "PbKaeuferX1")
	s.check(t, "(3) Liste: Empfänger mit Badge „von Käufer“ und Hinweis im Erstatten-Dialog, Käufer ohne", "1|1|1|0|0",
		has(firstRow, "PayPal 25,00")+"|"+has(firstRow, `von <span class="attendee-payment__payer">PbKaeuferX1</span>`)+"|"+
			has(firstRow, "Das Geld geht an PbKaeuferX1 zurück.")+"|"+has(buyerRow, "attendee-payment__payer")+"|"+has(buyerRow, "Das Geld geht an"))
	s.check(t, "(3) Liste: Abmelden-Rückfrage nennt den Zahler", "1", has(firstRow, "hat per PayPal bezahlt (bezahlt von PbKaeuferX1)"))

	// ---------- (4) Gelöschtes Zahler-Konto ----------
	s.exec(t, "DELETE FROM users WHERE id=$1", buyer.userID)
	list = admin.get(t, "/management/events/"+eventID).Body
	firstRow = rowOf(list, "PbEmpfaengerA")
	s.check(t, "(4) Zahler gelöscht: Badge „von gelöschtem Konto“, Dialog ohne Namen", "1|1|0",
		has(firstRow, "von gelöschtem Konto")+"|"+has(firstRow, "Das Geld geht an den Zahler (Konto gelöscht) zurück.")+"|"+has(firstRow, "PbKaeuferX1"))
	s.check(t, "(4) Zahler gelöscht: Karte des Empfängers ohne „bezahlt von“, noch bezahlt", "1|0",
		has(allCards(first.client, eventID), paidLine)+"|"+has(allCards(first.client, eventID), "bezahlt von"))

	// ---------- (5) Ausstehender Anteil ----------
	pendingEventID := s.createEvent(t, "Zahlerparty Ausstehend 2032", "max_participants=20&min_age=0&max_tournament_tokens=0&entry_fee=25")
	requireID(t, "zahlerparty ausstehend", pendingEventID)
	pendingBuyer, pendingTarget := s.newPayer(t, "PbKaeuferX2"), s.newPayer(t, "PbEmpfaengerC")
	s.attend(t, pendingBuyer, pendingEventID)
	s.attend(t, pendingTarget, pendingEventID)
	fake.SetCaptureOutcome(paypaltest.OutcomePending)
	pay(pendingEventID, pendingBuyer, "PbEmpfaengerC")
	fake.SetCaptureOutcome(paypaltest.OutcomeCompleted)
	pendingList := admin.get(t, "/management/events/"+pendingEventID).Body
	targetCards := allCards(pendingTarget.client, pendingEventID)
	s.check(t, "(5) Ausstehend: Karte „prüft noch“, kein „bezahlt von“; Liste ohne Zahler", "1|0|1|0",
		has(targetCards, "PayPal prüft deine Zahlung noch")+"|"+has(targetCards, "bezahlt von")+"|"+
			has(rowOf(pendingList, "PbEmpfaengerC"), "PayPal prüft noch")+"|"+has(rowOf(pendingList, "PbEmpfaengerC"), "PbKaeuferX2"))

	// ---------- (6) Nickname mit Markup erscheint nur escaped ----------
	markupEventID := s.createEvent(t, "Zahlerparty Markup 2032", "max_participants=20&min_age=0&max_tournament_tokens=0&entry_fee=25")
	requireID(t, "zahlerparty markup", markupEventID)
	markupNickname := "PbX<i>Zahler</i>"
	markupEmail := "pbxzahler@zahlung.example.org"
	s.registerPlayer(t, markupNickname, markupEmail)
	markupUserID := s.queryText(t, "SELECT id FROM users WHERE email=$1", markupEmail)
	requireID(t, "markup-konto", markupUserID)
	markupBuyer := payer{client: s.loginPlayer(t, markupEmail), userID: markupUserID}
	markupTarget := s.newPayer(t, "PbEmpfaengerD")
	s.attend(t, markupBuyer, markupEventID)
	s.attend(t, markupTarget, markupEventID)
	pay(markupEventID, markupBuyer, "PbEmpfaengerD")
	markupCards := allCards(markupTarget.client, markupEventID)
	markupDashboard := markupTarget.client.get(t, "/dashboard").Body
	markupList := rowOf(admin.get(t, "/management/events/"+markupEventID).Body, "PbEmpfaengerD")
	s.check(t, "(6) Markup im Nickname des Zahlers: Karte, Meine LAN und Liste escaped", "0|1|0|1|0|1",
		has(markupCards, "<i>Zahler</i>")+"|"+has(markupCards, "bezahlt von PbX&lt;i&gt;Zahler&lt;/i&gt;")+"|"+
			has(markupDashboard, "<i>Zahler</i>")+"|"+has(markupDashboard, "bezahlt von PbX&lt;i&gt;Zahler&lt;/i&gt;")+"|"+
			has(markupList, "<i>Zahler</i>")+"|"+has(markupList, "PbX&lt;i&gt;Zahler&lt;/i&gt;"))
}
