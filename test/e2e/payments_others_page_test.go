//go:build e2e

package e2e

// Bereich „Zahlungen“, Teil „Clan-Anmeldung“: die Seite /events/{id}/payment/others
// (Häkchen für den eigenen Eintritt, Hinzufügen und Entfernen, die gemeinsame Meldung für
// Personen, für die nicht bezahlt werden kann, Grenzen, HTMX-Fragment und ganze Seite, Weg bis
// zur Fake-Order, Gegenproben, XSS) und der Link auf der Event-Karte. Läuft innerhalb von
// testPayments (PayPal ist an); schaltet PayPal kurz aus und am Ende wieder ein.

import (
	"net/url"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/paypal/paypaltest"
)

// payFormOf liefert den Teil der Seite ab dem Formular „Mit PayPal bezahlen“ („“ ohne Formular).
func payFormOf(page string) string {
	_, payForm, _ := strings.Cut(page, `class="payment-others__pay"`)
	return payForm
}

// othersFormValues baut die Felder des Bearbeiten-Formulars: die Liste, den Zustand des Häkchens
// (wie der Browser: erst ein verstecktes „false“, bei gesetztem Häkchen danach „true“) und die
// Aktion (Name und Wert, "" = keine).
func othersFormValues(nicknames []string, isSelfTicked bool, actionName, actionValue string) url.Values {
	form := url.Values{}
	for _, nickname := range nicknames {
		form.Add("nickname", nickname)
	}
	form.Add("is_self_included", "false")
	if isSelfTicked {
		form.Add("is_self_included", "true")
	}
	if actionName != "" {
		form.Set(actionName, actionValue)
	}
	return form
}

// testPaymentsOthersPage prüft die Seite „Clan-Anmeldung“. Eigene Events und Konten
// (Nicknames mit „Liste“), der Fake-Ausgang ist „abgeschlossen“, PayPal ist am Ende wieder an.
func (s *suite) testPaymentsOthersPage(t *testing.T) {
	admin, orga, anonymous, fake := s.adminClient, s.orgaClient, s.anonymous, s.paypalFake
	const (
		notPayable = "Für diesen Namen kann nicht bezahlt werden – nicht angemeldet oder schon bezahlt."
		fifty      = "50,00 €"
	)
	fake.SetCaptureOutcome(paypaltest.OutcomeCompleted)
	orderAmount := func(orderID string) string {
		for _, order := range fake.Orders() {
			if order.ID == orderID {
				return order.Amount
			}
		}
		return ""
	}
	partyID := s.createEvent(t, "Listenparty 2031", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=25")
	requireID(t, "listenparty", partyID)
	othersURL := "/events/" + partyID + "/payment/others"

	buyer, buyerRegistered := s.newPayer(t, "ListeKaeufer"), s.newPayer(t, "ListeSelbst")
	anna, bert, clara, orgaMember := s.newPayer(t, "ListeAnna"), s.newPayer(t, "ListeBert"), s.newPayer(t, "ListeClara"), s.newPayer(t, "ListeOrga")
	s.newPayer(t, "ListeAbwesend") // Konto ohne Anmeldung
	for _, member := range []payer{buyerRegistered, anna, bert, clara, orgaMember} {
		s.attend(t, member, partyID)
	}
	s.addAttendee(t, partyID, clara.userID, "paid")
	s.addAttendee(t, partyID, orgaMember.userID, "orga")

	// ---------- Seite: Häkchen nur, wenn der eigene Eintritt bezahlbar ist ----------
	registeredPage := buyerRegistered.client.get(t, othersURL)
	s.check(t, "Seite für Angemeldeten: 200, Titel, Einleitung, Eventname, Eintritt, vorgewähltes Häkchen, Summe 1 Person", "200|1|1|1|1|1|1",
		registeredPage.code()+"|"+has(registeredPage.Body, `<h1 class="page-title">Clan-Anmeldung</h1>`)+"|"+
			has(registeredPage.Body, "Clan oder deine Freunde in einer PayPal-Zahlung")+"|"+has(registeredPage.Body, "Listenparty 2031")+"|"+
			has(registeredPage.Body, "25,00 €")+"|"+has(registeredPage.Body, `name="is_self_included" value="true" checked`)+"|"+
			has(registeredPage.Body, "1 Person · "+paymentFeeLabel))
	page := buyer.client.get(t, othersURL)
	s.check(t, "Seite für Unangemeldeten: kein Häkchen, noch niemand, kein Bezahlknopf", "200|0|1|0",
		page.code()+"|"+has(page.Body, `type="checkbox"`)+"|"+has(page.Body, "Noch niemand ausgewählt")+"|"+has(page.Body, "Mit PayPal bezahlen"))
	s.check(t, "Enter im Feld fügt hinzu: erster Knopf des Formulars ist „Hinzufügen“, das Zahlen-Formular hat kein hx-post", "1|0",
		has(page.Body, `<button class="visually-hidden" type="submit" tabindex="-1" aria-hidden="true">Hinzufügen</button>`)+"|"+
			has(payFormOf(registeredPage.Body), "hx-post"))
	s.check(t, "Event-Karte der Seite: Zurück-Link", "1", has(page.Body, `href="/events/`+partyID+`"`))

	// ---------- Hinzufügen und Entfernen (HTMX: nur das Fragment, Status 200) ----------
	added := buyer.client.postHTMX(t, othersURL, othersFormValues(nil, false, "new_nickname", "listeanna"))
	s.check(t, "Hinzufügen (andere Schreibweise): 200, nur Fragment, gespeicherter Nickname, Betrag, Summe", "200|0|1|1|1|0",
		added.code()+"|"+has(added.Body, "<html")+"|"+has(added.Body, `id="payment-people"`)+"|"+has(added.Body, `name="nickname" value="ListeAnna"`)+"|"+
			has(added.Body, "1 Person · "+paymentFeeLabel)+"|"+has(added.Body, "alert--error"))
	both := buyer.client.postHTMX(t, othersURL, othersFormValues([]string{"ListeAnna"}, false, "new_nickname", "ListeBert"))
	s.check(t, "Zweite Person: Summe 2 Personen, beide in der Liste", "1|1|1", has(both.Body, "2 Personen · "+fifty)+"|"+
		has(both.Body, `name="nickname" value="ListeAnna"`)+"|"+has(both.Body, `name="nickname" value="ListeBert"`))
	removed := buyer.client.postHTMX(t, othersURL, othersFormValues([]string{"ListeAnna", "ListeBert"}, false, "remove_nickname", "listeanna"))
	s.check(t, "Entfernen (andere Schreibweise): Anna weg, Bert bleibt, Summe 1 Person", "0|1|1", has(removed.Body, "ListeAnna")+"|"+
		has(removed.Body, `name="nickname" value="ListeBert"`)+"|"+has(removed.Body, "1 Person · "+paymentFeeLabel))
	listed := buyer.client.postHTMX(t, othersURL, othersFormValues([]string{"ListeAnna"}, false, "new_nickname", "LISTEANNA"))
	s.check(t, "Schon in der Liste: Hinweis, nicht doppelt", "1|1", has(listed.Body, "Diese Person steht schon in der Liste.")+"|"+
		has(listed.Body, "1 Person · "+paymentFeeLabel))

	// ---------- Nicht bezahlbar: immer derselbe Text, die Person erscheint nicht ----------
	var refusals []string
	for _, nickname := range []string{"ListeGibtEsNicht", "ListeAbwesend", "ListeClara", "ListeOrga"} {
		refused := buyer.client.postHTMX(t, othersURL, othersFormValues(nil, false, "new_nickname", nickname))
		s.check(t, "Nicht bezahlbar ("+nickname+"): 200, gemeinsame Meldung, keine Person, nichts zu bezahlen", "200|1|0|0|1",
			refused.code()+"|"+has(refused.Body, notPayable)+"|"+has(refused.Body, "payment-others__person")+"|"+has(refused.Body, "Mit PayPal bezahlen")+"|"+
				has(refused.Body, "0 Personen"))
		refusals = append(refusals, refused.Body)
	}
	s.check(t, "… die vier Fälle ergeben dieselbe Antwort", "1", boolText(refusals[0] == refusals[1] && refusals[1] == refusals[2] && refusals[2] == refusals[3]))

	// ---------- Eigener Nickname, Häkchen ----------
	selfAdd := buyerRegistered.client.postHTMX(t, othersURL, othersFormValues(nil, false, "new_nickname", "listeselbst"))
	s.check(t, "Eigener Nickname: Hinweis auf das Häkchen, nicht in der Liste, keine Person", "1|0|1", has(selfAdd.Body, "Setze dafür das Häkchen")+"|"+
		has(selfAdd.Body, `name="nickname" value="ListeSelbst"`)+"|"+has(selfAdd.Body, "0 Personen"))
	ticked := buyerRegistered.client.postHTMX(t, othersURL, othersFormValues([]string{"ListeAnna"}, true, "", ""))
	s.check(t, "Häkchen gesetzt (hidden false, dann true): 2 Personen, Zahlen-Formular mit „true“", "1|1|1", has(ticked.Body, "2 Personen · "+fifty)+"|"+
		has(ticked.Body, `name="is_self_included" value="true" checked`)+"|"+has(payFormOf(ticked.Body), `name="is_self_included" value="true"`))
	unticked := buyerRegistered.client.postHTMX(t, othersURL, othersFormValues([]string{"ListeAnna"}, false, "", ""))
	s.check(t, "Häkchen weg (nur hidden false): 1 Person, Zahlen-Formular mit „false“", "1|0|1", has(unticked.Body, "1 Person · "+paymentFeeLabel)+"|"+
		has(unticked.Body, "checked")+"|"+has(payFormOf(unticked.Body), `name="is_self_included" value="false"`))
	fakeTick := buyer.client.postHTMX(t, othersURL, othersFormValues([]string{"ListeAnna"}, true, "", ""))
	s.check(t, "Unangemeldeter schickt trotzdem „true“: wird ignoriert", "1|0", has(fakeTick.Body, "1 Person · "+paymentFeeLabel)+"|"+has(fakeTick.Body, `type="checkbox"`))

	// ---------- Zehn Personen ----------
	nine := make([]string, 9)
	for i := range nine {
		nine[i] = "ListeFremd" + strconv.Itoa(i+1)
	}
	tenth := buyer.client.postHTMX(t, othersURL, othersFormValues(nine, false, "new_nickname", "ListeBert"))
	s.check(t, "Die zehnte Person passt", "1|0", has(tenth.Body, "10 Personen · 250,00 €")+"|"+has(tenth.Body, "höchstens für 10 Personen"))
	eleventh := buyer.client.postHTMX(t, othersURL, othersFormValues(append(nine, "ListeBert"), false, "new_nickname", "ListeAnna"))
	s.check(t, "Die elfte Person: 200, Hinweis, nicht aufgenommen", "200|1|0", eleventh.code()+"|"+has(eleventh.Body, "höchstens für 10 Personen")+"|"+
		has(eleventh.Body, `name="nickname" value="ListeAnna"`))
	selfTooMany := buyerRegistered.client.postHTMX(t, othersURL, othersFormValues(append(nine, "ListeBert"), true, "", ""))
	s.check(t, "Zehn andere + Häkchen: Häkchen abgeschaltet, Hinweis, zehn Personen", "1|1", has(selfTooMany.Body, "höchstens für 10 Personen")+"|"+has(selfTooMany.Body, "10 Personen · 250,00 €"))
	flood := url.Values{"is_self_included": {"false"}}
	for i := 1; i <= 51; i++ {
		flood.Add("nickname", "ListeFlut"+strconv.Itoa(i))
	}
	tooLong := buyer.client.post(t, othersURL, flood)
	s.check(t, "Über 50 Werte: 422, Hinweis, höchstens zehn Personen übernommen", "422|1|20",
		tooLong.code()+"|"+has(tooLong.Body, "höchstens für 10 Personen")+"|"+strconv.Itoa(strings.Count(tooLong.Body, `name="nickname" value="ListeFlut`)))

	// ---------- HTMX und ganze Seite ----------
	plain := buyer.client.post(t, othersURL, othersFormValues(nil, false, "new_nickname", "ListeAnna"))
	s.check(t, "Ohne HTMX: ganze Seite mit Status 200", "200|1|1|1", plain.code()+"|"+has(plain.Body, "<html")+"|"+has(plain.Body, "<nav")+"|"+
		has(plain.Body, `name="nickname" value="ListeAnna"`))
	plainError := buyer.client.post(t, othersURL, othersFormValues(nil, false, "new_nickname", "ListeGibtEsNicht"))
	s.check(t, "Ohne HTMX, Hinweis: ganze Seite mit Status 422", "422|1|1", plainError.code()+"|"+has(plainError.Body, "<html")+"|"+has(plainError.Body, notPayable))

	// ---------- Der ganze Weg bis zur Order ----------
	flow := buyer.client.postHTMX(t, othersURL, othersFormValues([]string{"ListeAnna"}, false, "new_nickname", "ListeBert"))
	payForm := payFormOf(flow.Body)
	s.check(t, "Zahlen-Formular: Knopf mit Summe, beide Nicknames, is_self_included false, Ziel /payment", "1|1|1|1|1",
		has(payForm, "Mit PayPal bezahlen ("+fifty+")")+"|"+has(payForm, `name="nickname" value="ListeAnna"`)+"|"+has(payForm, `name="nickname" value="ListeBert"`)+"|"+
			has(payForm, `name="is_self_included" value="false"`)+"|"+has(flow.Body, `action="/events/`+partyID+`/payment" method="post"`))
	started, orderID := s.startPaymentWithForm(t, buyer, partyID, formValues("is_self_included", "false", "nickname", "ListeAnna", "nickname", "ListeBert"))
	s.check(t, "Bezahlen mit dieser Liste: 303 zum Fake-Checkout, Order über 2 × Eintritt", "303|50.00", started.code()+"|"+orderAmount(orderID))
	withSelf := buyerRegistered.client.postHTMX(t, othersURL, othersFormValues([]string{"ListeAnna"}, true, "new_nickname", "ListeBert"))
	s.check(t, "Mit Häkchen: Summe 3 Personen, Zahlen-Formular mit „true“", "1|1", has(withSelf.Body, "3 Personen · 75,00 €")+"|"+
		has(payFormOf(withSelf.Body), `name="is_self_included" value="true"`))
	_, orderWithSelf := s.startPaymentWithForm(t, buyerRegistered, partyID, formValues("is_self_included", "true", "nickname", "ListeAnna", "nickname", "ListeBert"))
	s.check(t, "Bezahlen mit Häkchen: Order über 3 × Eintritt", "75.00", orderAmount(orderWithSelf))

	// ---------- Prüfgrenze: 30 Eingaben je Stunde und Konto ----------
	searcher := s.newPayer(t, "ListeSucher")
	for i := 1; i <= 30; i++ {
		answer := searcher.client.postHTMX(t, othersURL, othersFormValues(nil, false, "new_nickname", "ListeNiemand"+strconv.Itoa(i)))
		if answer.Status != 200 || !strings.Contains(answer.Body, notPayable) {
			t.Fatalf("eingabe %d: status %d ohne die gemeinsame meldung", i, answer.Status)
		}
	}
	limited := searcher.client.postHTMX(t, othersURL, othersFormValues(nil, false, "new_nickname", "ListeAnna"))
	s.check(t, "31. Eingabe in einer Stunde (auch ein Treffer): 200 mit Grenzmeldung, nicht hinzugefügt", "200|1|0", limited.code()+"|"+
		has(limited.Body, "zu viele Namen")+"|"+has(limited.Body, `name="nickname" value="ListeAnna"`))
	s.check(t, "… ohne HTMX 422", "422", searcher.client.post(t, othersURL, othersFormValues(nil, false, "new_nickname", "ListeAnna")).code())
	s.check(t, "… andere Konten sind nicht betroffen", "1", has(buyer.client.postHTMX(t, othersURL, othersFormValues(nil, false, "new_nickname", "ListeAnna")).Body,
		`name="nickname" value="ListeAnna"`))

	// ---------- XSS: Nicknames aus dem Formular erscheinen nur als Text ----------
	for _, payload := range []string{"<script>alert(1)</script>", `"><img src=x onerror=alert(1)>`} {
		fragment := buyer.client.postHTMX(t, othersURL, othersFormValues([]string{payload}, false, "", ""))
		wholePage := buyer.client.post(t, othersURL, othersFormValues([]string{payload}, false, "", ""))
		s.check(t, "XSS "+payload+": nie als Markup (Fragment und Seite)", "0|0|0|0", has(fragment.Body, "<script>alert(1)")+"|"+has(wholePage.Body, "<script>alert(1)")+"|"+
			has(fragment.Body, "<img src=x")+"|"+has(wholePage.Body, "<img src=x"))
	}
	scriptFragment := buyer.client.postHTMX(t, othersURL, othersFormValues([]string{"<script>alert(1)</script>"}, false, "", ""))
	s.check(t, "XSS: als maskierter Text sichtbar", "1", has(scriptFragment.Body, "&lt;script&gt;alert(1)&lt;/script&gt;"))
	s.check(t, "Neue Eingabe mit Script: nicht aufgenommen, nirgends roh", "0", has(buyer.client.postHTMX(t, othersURL,
		othersFormValues(nil, false, "new_nickname", "<script>alert(1)</script>")).Body, "<script>alert(1)"))

	// ---------- Gegenproben ----------
	s.check(t, "Ohne Login: GET → Login", "1", has(anonymous.get(t, othersURL).redirectURL(), "/login"))
	s.check(t, "Ohne Login: POST → Login", "1", has(anonymous.post(t, othersURL, othersFormValues(nil, false, "new_nickname", "ListeAnna")).redirectURL(), "/login"))
	s.check(t, "Unbekanntes Event: 404 (GET und POST)", "404|404", buyer.client.get(t, "/events/999999/payment/others").code()+"|"+
		buyer.client.postHTMX(t, "/events/999999/payment/others", nil).code())
	freeID := s.createEvent(t, "Listenfrei 2031", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=")
	requireID(t, "listenfrei", freeID)
	freeAnswer := buyer.client.get(t, "/events/"+freeID+"/payment/others")
	s.check(t, "Kostenloses Event: Weiterleitung auf die Event-Seite mit Hinweis", "303 /events/"+freeID+"|1", freeAnswer.codeAndRedirect()+"|"+
		has(buyer.client.get(t, "/events/"+freeID).Body, "Für dieses Event ist kein Eintritt zu zahlen."))
	s.check(t, "Kostenloses Event: POST ebenso", "303 /events/"+freeID, buyer.client.post(t, "/events/"+freeID+"/payment/others", nil).codeAndRedirect())
	orga.postHTMX(t, "/management/events", withEntryFee(curlForm(t, "name=Listenende 2020&starts_at=2020-09-10T18:00&ends_at=2020-09-12T14:00&max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=5")))
	endedID := s.queryText(t, "SELECT id FROM events WHERE name='Listenende 2020'")
	requireID(t, "listenende", endedID)
	s.check(t, "Vorbei: Weiterleitung auf die Event-Seite mit Hinweis", "303 /events/"+endedID+"|1", buyer.client.get(t, "/events/"+endedID+"/payment/others").codeAndRedirect()+"|"+
		has(buyer.client.get(t, "/events/"+endedID).Body, "Das Event ist vorbei"))
	fullID := s.createEvent(t, "Listenvoll 2031", "max_participants=1&min_age=0&max_tournament_tokens=0&entry_fee=25")
	requireID(t, "listenvoll", fullID)
	s.addAttendee(t, fullID, clara.userID, "paid")
	s.check(t, "Ausgebucht: Weiterleitung auf die Event-Seite mit Hinweis", "303 /events/"+fullID+"|1", buyer.client.get(t, "/events/"+fullID+"/payment/others").codeAndRedirect()+"|"+
		has(buyer.client.get(t, "/events/"+fullID).Body, "Das Event ist ausgebucht."))
	admin.postHTMX(t, "/admin/users/"+buyer.userID+"/impersonate", nil)
	s.check(t, "Übernahme: GET und POST 403", "403|403", admin.get(t, othersURL).code()+"|"+admin.postHTMX(t, othersURL, nil).code())
	admin.post(t, "/impersonation/end", nil)

	// ---------- Link auf der Event-Karte ----------
	const linkText = `/payment/others"`
	s.check(t, "Karte: Link für Angemeldete, auch unangemeldet am Event; nicht für Gäste", "1|1|0", has(buyer.client.get(t, "/events/"+partyID).Body, "/events/"+partyID+linkText)+"|"+
		has(buyerRegistered.client.get(t, "/events/"+partyID).Body, "/events/"+partyID+linkText)+"|"+has(anonymous.get(t, "/events/"+partyID).Body, linkText))
	s.check(t, "Karte: Link heißt „Clan-Anmeldung“", "1", has(buyer.client.get(t, "/events/"+partyID).Body,
		"/events/"+partyID+linkText+`>Clan-Anmeldung</a>`))
	s.check(t, "Karte: Link auch in der Eventliste und auf der Startseite", "1|1", has(buyer.client.get(t, "/events").Body, "/events/"+partyID+linkText)+"|"+
		has(buyer.client.get(t, "/").Body, "/events/"+partyID+linkText))
	s.check(t, "Karte: kein Link bei kostenlosem, vorbeigegangenem und ausgebuchtem Event", "0|0|0", has(buyer.client.get(t, "/events/"+freeID).Body, linkText)+"|"+
		has(buyer.client.get(t, "/events/"+endedID).Body, linkText)+"|"+has(buyer.client.get(t, "/events/"+fullID).Body, linkText))

	// ---------- PayPal aus: Weiterleitung, kein Link ----------
	const payPalFields = "client_id"
	s.check(t, "PayPal ausschalten", "/admin/settings/paypal", admin.postHTMX(t, "/admin/settings/paypal", formValues("mode", "sandbox", payPalFields, paypaltest.ClientID)).header("HX-Redirect"))
	s.check(t, "PayPal aus: Weiterleitung mit Hinweis, kein Link auf der Karte", "303 /events/"+partyID+"|1|0", buyer.client.get(t, othersURL).codeAndRedirect()+"|"+
		has(buyer.client.get(t, "/events/"+partyID).Body, "Online-Zahlung ist gerade nicht möglich.")+"|"+has(buyer.client.get(t, "/events/"+partyID).Body, linkText))
	s.check(t, "PayPal wieder einschalten", "/admin/settings/paypal", admin.postHTMX(t, "/admin/settings/paypal", formValues("is_enabled", "on",
		"mode", "sandbox", "client_id", paypaltest.ClientID, "client_secret", paypaltest.ClientSecret)).header("HX-Redirect"))
	s.check(t, "PayPal an: die Seite geht wieder", "200", buyer.client.get(t, othersURL).code())

	// Offene Orders aufgeben, damit spätere Abschnitte keine offenen Zahlungen dieser Konten sehen
	for _, openOrderID := range strings.Fields(s.queryText(t, "SELECT COALESCE(string_agg(paypal_order_id, ' '), '') FROM event_payments WHERE event_id=$1", partyID)) {
		fake.Void(openOrderID)
	}
	s.runPaymentTicker(t)
}
