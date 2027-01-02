//go:build e2e

package e2e

import (
	"net/url"
	"strconv"
	"testing"

	"respawn/internal/mail/mailtest"
)

// checkInURL ist die Adresse der Kasse eines Events.
func checkInURL(eventID string) string { return "/management/check-in/" + eventID }

// testCheckIn prüft die Check-in-Kasse (Verwaltung → Check-in): Rechte, Liste mit „Öffnen“-Knopf, Suche
// und LAN-Card, die Schritte im Personen-Panel (Anmelden, Bezahlt, Einchecken, Rückgängig), das
// Panel mit Kurzformular bzw. nur zum Lesen für Nicht-Angemeldete, die Warnung bei vollem Event und die
// Gegenproben.
func (s *suite) testCheckIn(t *testing.T) {
	anonymous, admin, orga := s.anonymous, s.adminClient, s.orgaClient
	if admin == nil || orga == nil || s.chefID == "" {
		t.Fatalf("sitzungen fehlen – vorige bereiche fehlgeschlagen")
	}
	orga.post(t, "/login", formValues("email", "lisa@example.org", "password", "passwort123"))

	// Fake-SMTP, damit die Anmeldung vor Ort eine Bestätigungsmail einreiht; danach wieder aus
	mailFake, err := mailtest.NewServer(mailtest.Options{})
	if err != nil {
		t.Fatalf("fake-smtp starten: %v", err)
	}
	defer mailFake.Close()
	mailForm := func(isEnabled bool) url.Values {
		form := formValues("host", mailFake.Host(), "port", strconv.Itoa(mailFake.Port()), "encryption", "none",
			"from_address", "respawn@respawn.test", "from_name", "Respawn E2E")
		if isEnabled {
			form.Set("is_enabled", "on")
		}
		return form
	}
	admin.postHTMX(t, "/admin/settings/mail", mailForm(true))
	defer admin.postHTMX(t, "/admin/settings/mail", mailForm(false))

	// ---------- Aufbau: Kassenkraft, Konten, Events ----------
	// Die Kassenkraft hat nur management.access und events.check_in
	createAccount := func(nickname, mailbox string) string {
		s.registerPlayer(t, nickname, mailbox+"@kasse.example.org")
		userID := s.queryText(t, "SELECT id FROM users WHERE email=$1", mailbox+"@kasse.example.org")
		requireID(t, "Kassen-Konto "+mailbox, userID)
		return userID
	}
	createRole := func(name, userID string, permissions ...string) {
		roleID := s.queryText(t, "INSERT INTO roles (name) VALUES ($1) RETURNING id", name)
		for _, permission := range permissions {
			s.exec(t, "INSERT INTO role_permissions (role_id, permission) VALUES ($1, $2)", roleID, permission)
		}
		s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", userID, roleID)
	}
	setPerson := func(userID, firstName, lastName, lanCardID string) {
		s.exec(t, "UPDATE users SET first_name=$2, last_name=$3, lan_card_id=NULLIF($4, ''), email_confirmed_at=now() WHERE id=$1",
			userID, firstName, lastName, lanCardID)
	}
	deskUserID := createAccount("Kassenkraft", "kraft")
	createRole("E2E-Kasse", deskUserID, "management.access", "events.check_in")
	managerUserID := createAccount("Eventverwaltung", "verwaltung")
	createRole("E2E-Events-ohne-Kasse", managerUserID, "management.access", "events.manage")

	paidUserID := createAccount("Kartenkarl", "karl")
	setPerson(paidUserID, "Karla", "Bezahlt", "0004100001")
	unpaidUserID := createAccount("Offenotto", "otto")
	setPerson(unpaidUserID, "Otto", "Offen", "")
	newcomerID := createAccount("Neuling", "neu")
	setPerson(newcomerID, "Nina", "Neu", "04:AA:BB:CC")
	orgaMemberID := createAccount("Aufbauhilfe", "aufbau")
	setPerson(orgaMemberID, "Anton", "Aufbau", "")
	pendingUserID := createAccount("Wartewilli", "willi")
	setPerson(pendingUserID, "Willi", "Warte", "")
	blockedUserID := createAccount("Gesperrtgerd", "gerd")
	s.exec(t, "UPDATE users SET is_active=false WHERE id=$1", blockedUserID)
	// Bleibt ohne Anmeldung: für das Panel, das nur liest
	strangerID := createAccount("Fremdling", "fremd")
	setPerson(strangerID, "Frieda", "Fremd", "0004100077")
	// Wird angemeldet, solange alle Plätze genau bezahlt sind
	lastSeatID := createAccount("Letztplatz", "letzt")
	setPerson(lastSeatID, "Lena", "Letzt", "")

	eventID := s.createEvent(t, "Kassenparty", "max_participants=1&min_age=18&max_tournament_tokens=0&entry_fee=25")
	freeEventID := s.createEvent(t, "Gratisparty", "max_participants=20&min_age=0&max_tournament_tokens=0&entry_fee=0")
	requireID(t, "Kassenparty", eventID)
	requireID(t, "Gratisparty", freeEventID)
	s.addAttendee(t, eventID, paidUserID, "paid")
	s.addAttendee(t, eventID, unpaidUserID, "registered")
	s.addAttendee(t, eventID, orgaMemberID, "orga")
	s.addAttendee(t, eventID, pendingUserID, "registered")
	s.addAttendee(t, freeEventID, unpaidUserID, "registered")
	// Eine Zahlung, die PayPal noch prüft
	s.exec(t, `WITH payment AS (
			INSERT INTO event_payments (event_id, payer_user_id, amount_cents, is_sandbox, status, paypal_order_id, paypal_capture_id)
			VALUES ($1, $2, 2500, true, 'pending', 'CHECKINORDER', 'CHECKINCAPTURE') RETURNING id)
		INSERT INTO event_payment_shares (payment_id, event_id, user_id, amount_cents, status)
		SELECT id, $1, $2, 2500, 'pending' FROM payment`, eventID, pendingUserID)

	helper := s.loginPlayer(t, "kraft@kasse.example.org")
	manager := s.loginPlayer(t, "verwaltung@kasse.example.org")
	participant := s.loginPlayer(t, "otto@kasse.example.org")

	desk := checkInURL(eventID)
	attendee := func(userID string) string { return desk + "/attendees/" + userID }
	checkedIn := func(eventID, userID string) string {
		return s.queryText(t, "SELECT count(*) FROM event_attendees WHERE event_id=$1 AND user_id=$2 AND checked_in_at IS NOT NULL",
			eventID, userID)
	}
	status := func(eventID, userID string) string {
		return s.queryText(t, "SELECT status FROM event_attendees WHERE event_id=$1 AND user_id=$2", eventID, userID)
	}

	// So zeigt das Panel die Adresse: mit Umbruchstelle vor dem @
	const karlEmail = "karl<wbr>@kasse.example.org"

	// ---------- Rechte ----------
	s.check(t, "Anonym: Kasse → Login", "303", anonymous.get(t, desk).code())
	s.check(t, "Anonym: Einchecken → Login", "303", anonymous.post(t, attendee(paidUserID)+"/checked-in", nil).code())
	s.check(t, "Teilnehmer: Kasse 403", "403", participant.get(t, desk).code())
	s.check(t, "events.manage allein: 403", "403|403|403",
		manager.get(t, desk).code()+"|"+manager.get(t, "/management/check-in").code()+"|"+
			manager.postHTMX(t, attendee(paidUserID)+"/checked-in", nil).code())
	s.check(t, "… und kein Menüpunkt", "0", has(manager.get(t, "/management/events").Body, `href="/management/check-in"`))
	s.check(t, "Kassenkraft: /management → Check-in", "303 /management/check-in", helper.get(t, "/management").codeAndRedirect())
	s.check(t, "Kassenkraft: Eventverwaltung 403", "403", helper.get(t, "/management/events").code())
	s.check(t, "Orga: Menüpunkt Check-in", "1", has(orga.get(t, "/management/events").Body, `href="/management/check-in"`))
	s.check(t, "Unbekanntes Event: 404", "404", helper.get(t, checkInURL("999999")).code())
	s.check(t, "nichts eingecheckt", "0", s.queryText(t, "SELECT count(*) FROM event_attendees WHERE checked_in_at IS NOT NULL AND event_id=$1", eventID))

	// ---------- Vollbild-Seite und Liste ----------
	page := helper.get(t, desk).Body
	s.check(t, "Kasse: ohne Kopf und Fuß", "1|0|0|0",
		has(page, "check-in-desk")+"|"+has(page, `class="site-header"`)+"|"+has(page, `class="site-footer"`)+"|"+has(page, "area-nav"))
	s.check(t, "Kasse: Dialog für die Rückfragen", "1", countText(page, "<dialog class=\"confirm-dialog\" data-confirm-dialog"))
	s.check(t, "Kasse: Spalten", "1|1|1",
		has(page, "<th>Vorname</th>")+"|"+has(page, "<th>Nachname</th>")+"|"+has(page, "<th>Check-in</th>"))
	s.check(t, "Kasse: Zähler (bezahlt + Orga)", "1", hasRegexp(page, `<strong>0</strong> von 2 eingecheckt`))
	s.check(t, "Kassenkraft: Beenden führt zur Startseite", "1", has(page, `href="/">Beenden</a>`))
	s.check(t, "Orga: Beenden führt zur Verwaltung", "1", has(orga.get(t, desk).Body, `href="/management">Beenden</a>`))
	s.check(t, "Liste: keine E-Mail, keine Straße", "0|0", has(page, "@kasse.example.org")+"|"+has(page, "Hauptstrasse"))
	s.check(t, "Liste: keine Aktionen", "0|0", has(page, "hx-post")+"|"+has(page, "hx-delete"))
	s.check(t, "Liste: die Zeile öffnet die Person", "1",
		has(page, `class="table__link" href="`+attendee(unpaidUserID)+`" hx-get="`+attendee(unpaidUserID)+`" hx-target="#check-in-person"`))
	s.check(t, "Liste: PayPal prüft noch", "1", has(page, "PayPal prüft noch"))

	search := func(query string) response { return helper.getHTMX(t, desk+"?q="+query) }
	for label, query := range map[string]string{"Vorname": "Karla", "Nachname": "Bezahlt", "Nickname": "kartenkarl"} {
		s.check(t, "Suche nach "+label, "1|0", has(search(query).Body, "Kartenkarl")+"|"+has(search(query).Body, "Offenotto"))
	}
	s.check(t, "Suche: nur das Fragment", "0", has(search("Karla").Body, "<html"))
	s.check(t, "Suche ohne Treffer", "1|0", has(search("Nirgendwer").Body, "Niemand gefunden")+"|"+has(search("Nirgendwer").Body, "Karte unbekannt"))

	// ---------- LAN-Card ----------
	scan := search("0004100001").Body
	s.check(t, "Karte: Treffer und Panel", "1|1|1",
		has(scan, "Kartenkarl")+"|"+has(scan, `id="check-in-person" hx-swap-oob="innerHTML"`)+"|"+has(scan, karlEmail))
	s.check(t, "Karte: Fokus auf Einchecken", "1", hasRegexp(scan, `checked-in\?q=0004100001"\s+hx-target="#check-in-results" autofocus`))
	s.check(t, "Karte: nur die ganze Nummer", "0|0", has(search("41000").Body, "Kartenkarl")+"|"+has(search("41000").Body, `id="check-in-person"`))
	s.check(t, "Karte: ohne Panel bei der Namenssuche", "0", has(search("Karla").Body, `id="check-in-person"`))
	scan = search("04%3Aaa%3Abb%3Acc").Body
	s.check(t, "Karte eines Nicht-Angemeldeten: Treffer ohne Knopf", "1|1|0|0",
		has(scan, "Neuling")+"|"+has(scan, `class="search-hits__link" href="`+attendee(newcomerID))+"|"+
			has(scan, "<form")+"|"+has(scan, "Karte unbekannt"))
	scan = search("0009999999").Body
	s.check(t, "Unbekannte Karte: Hinweis, offene Person wird geschlossen", "1|1",
		has(scan, "Karte unbekannt")+"|"+has(scan, `id="check-in-person" hx-swap-oob="innerHTML"`))
	hits := helper.getHTMX(t, desk+"/candidates?q=Neu").Body
	s.check(t, "Kandidaten-Suche: Treffer öffnet die Person", "1|1|0|0",
		has(hits, "Neuling")+"|"+has(hits, `hx-get="`+attendee(newcomerID)+`" hx-target="#check-in-person"`)+"|"+
			has(hits, "<button")+"|"+has(helper.getHTMX(t, desk+"/candidates?q=Kartenkarl").Body, "search-hits"))

	// ---------- Schritte im Panel ----------
	panelOf := func(userID string) string { return helper.getHTMX(t, attendee(userID)).Body }
	panel := panelOf(unpaidUserID)
	s.check(t, "Unbezahlt: nur „Bezahlt“, ausgewählt", "1|1|0|1",
		has(panel, attendee(unpaidUserID)+"/paid")+"|"+has(panel, "autofocus>Bezahlt</button>")+"|"+
			has(panel, "/checked-in")+"|"+has(panel, `hx-confirm="Achtung: Alle Plätze sind bezahlt (1 / 1). Hat Offenotto 25,00`))
	panel = panelOf(pendingUserID)
	s.check(t, "PayPal prüft noch: Knopf gesperrt", "1|0|0|0",
		has(panel, "disabled>Bezahlt</button>")+"|"+has(panel, "/paid")+"|"+has(panel, "/checked-in")+"|"+has(panel, "autofocus"))
	panel = panelOf(orgaMemberID)
	s.check(t, "Orga: direkt einchecken", "1|0", has(panel, "autofocus>Einchecken</button>")+"|"+has(panel, "/paid"))
	s.check(t, "Panel merkt sich die Suche", "1",
		has(helper.getHTMX(t, attendee(unpaidUserID)+"?q=Otto").Body, attendee(unpaidUserID)+"/paid?q=Otto"))
	s.check(t, "Zeile nach der Suche trägt sie", "1", has(search("Karla").Body, `hx-get="`+attendee(paidUserID)+`?q=Karla"`))

	// ---------- Volles Event: Warnung vor dem Anmelden und Kassieren ----------
	// Die Kassenparty hat einen Platz, und Kartenkarl hat bezahlt
	const fullWarning = `<p class="alert alert--warning">Achtung: Alle Plätze sind bezahlt (1 / 1).</p>`
	s.check(t, "Voll: Hinweis vor „Bezahlt“ und „Anmelden“", "1|1",
		has(panelOf(unpaidUserID), fullWarning)+"|"+has(panelOf(strangerID), fullWarning))
	s.check(t, "Voll: kein Hinweis für Bezahlte und Orga", "0|0",
		has(panelOf(paidUserID), "alert--warning")+"|"+has(panelOf(orgaMemberID), "alert--warning"))
	full := helper.postHTMX(t, desk+"/attendees", formValues("user_id", lastSeatID, "status", "registered"))
	s.check(t, "Voll: Anmelden geht, mit eigener Warnung", "200|registered|1|0",
		full.code()+"|"+status(eventID, lastSeatID)+"|"+has(full.header("HX-Trigger"), "sind bezahlt (1 / 1)")+"|"+
			has(full.header("HX-Trigger"), "berschritten"))
	s.check(t, "… und im Panel vor „Bezahlt“", "1|1",
		has(full.Body, fullWarning)+"|"+has(full.Body, "autofocus>Bezahlt</button>"))

	// ---------- Einchecken und zurücknehmen ----------
	result := helper.postHTMX(t, attendee(paidUserID)+"/checked-in", nil)
	s.check(t, "Einchecken", "200|1|1",
		result.code()+"|"+checkedIn(eventID, paidUserID)+"|"+has(result.header("HX-Trigger"), "Kartenkarl"))
	s.check(t, "… von der Kassenkraft", deskUserID,
		s.queryText(t, "SELECT checked_in_by_user_id FROM event_attendees WHERE event_id=$1 AND user_id=$2", eventID, paidUserID))
	s.check(t, "… Zähler kommt mit, das Panel schließt", "1|1|1|0",
		has(result.Body, `hx-swap-oob="true"`)+"|"+hasRegexp(result.Body, `<strong>1</strong> von 2 eingecheckt`)+"|"+
			has(result.Body, "check-in-person__empty")+"|"+has(result.Body, "check-in-person__header"))
	firstTime := s.queryText(t, "SELECT checked_in_at FROM event_attendees WHERE event_id=$1 AND user_id=$2", eventID, paidUserID)
	again := helper.postHTMX(t, attendee(paidUserID)+"/checked-in", nil)
	s.check(t, "Noch einmal einchecken: Zeit bleibt", "200|1|"+firstTime, again.code()+"|"+
		has(again.header("HX-Trigger"), "schon eingecheckt")+"|"+
		s.queryText(t, "SELECT checked_in_at FROM event_attendees WHERE event_id=$1 AND user_id=$2", eventID, paidUserID))
	s.check(t, "Filter Eingecheckt / Noch nicht da", "1|0",
		has(helper.getHTMX(t, desk+"?filter=checked-in").Body, "Kartenkarl")+"|"+has(helper.getHTMX(t, desk+"?filter=missing").Body, "Kartenkarl"))
	s.check(t, "Zähler-Fragment", "1", hasRegexp(helper.getHTMX(t, desk+"/counts").Body, `<strong>1</strong> von 2`))
	panel = panelOf(paidUserID)
	s.check(t, "Eingecheckt: nur „Rückgängig“, nicht ausgewählt", "1|0|0",
		has(panel, "Rückgängig</button>")+"|"+has(panel, "autofocus")+"|"+has(panel, ">Einchecken</button>"))
	result = helper.deleteHTMX(t, attendee(paidUserID)+"/checked-in")
	s.check(t, "Rückgängig: Panel bleibt, ohne Auswahl", "200|0|1|0", result.code()+"|"+checkedIn(eventID, paidUserID)+"|"+
		has(result.Body, ">Einchecken</button>")+"|"+has(result.Body, "autofocus"))
	helper.postHTMX(t, attendee(paidUserID)+"/checked-in", nil)
	s.check(t, "Statuswechsel behält den Check-in", "1", func() string {
		orga.postHTMX(t, "/management/events/"+eventID+"/attendees/"+paidUserID+"/status", formValues("status", "registered"))
		kept := checkedIn(eventID, paidUserID)
		s.addAttendee(t, eventID, paidUserID, "paid")
		return kept
	}())

	// ---------- Bezahlt ----------
	s.check(t, "Unbezahlt einchecken: 409", "409|0",
		helper.postHTMX(t, attendee(unpaidUserID)+"/checked-in", nil).code()+"|"+checkedIn(eventID, unpaidUserID))
	result = helper.postHTMX(t, attendee(unpaidUserID)+"/paid", nil)
	s.check(t, "Bezahlt: noch nicht eingecheckt", "200|paid|0",
		result.code()+"|"+status(eventID, unpaidUserID)+"|"+checkedIn(eventID, unpaidUserID))
	s.check(t, "… nächster Schritt ausgewählt", "1", has(result.Body, "autofocus>Einchecken</button>"))
	s.check(t, "… überbucht wird gemeldet", "1", has(result.header("HX-Trigger"), "2 / 1 bezahlt"))
	s.check(t, "… ein zweites Mal: 409", "409", helper.postHTMX(t, attendee(unpaidUserID)+"/paid", nil).code())
	helper.postHTMX(t, attendee(unpaidUserID)+"/checked-in", nil)
	s.check(t, "… danach eingecheckt", "1", checkedIn(eventID, unpaidUserID))
	s.check(t, "Orga bleibt Orga", "409|orga", helper.postHTMX(t, attendee(orgaMemberID)+"/paid", nil).code()+"|"+status(eventID, orgaMemberID))
	s.check(t, "PayPal prüft noch: abgelehnt", "409|registered|0",
		helper.postHTMX(t, attendee(pendingUserID)+"/paid", nil).code()+"|"+status(eventID, pendingUserID)+"|"+checkedIn(eventID, pendingUserID))

	// ---------- Anmelden vor Ort ----------
	register := func(targetEventID, userID, newStatus string) response {
		return helper.postHTMX(t, checkInURL(targetEventID)+"/attendees", formValues("user_id", userID, "status", newStatus))
	}
	s.check(t, "Anmelden als bezahlt, Orga oder ohne Status: 422", "422|422|422",
		register(eventID, newcomerID, "paid").code()+"|"+register(eventID, newcomerID, "orga").code()+"|"+
			register(eventID, newcomerID, "").code())
	s.check(t, "Anmelden gesperrtes Konto: 404", "404", register(eventID, blockedUserID, "registered").code())
	s.check(t, "… alle ohne Anmeldung", "0",
		s.queryText(t, "SELECT count(*) FROM event_attendees WHERE event_id=$1 AND user_id IN ($2, $3)", eventID, newcomerID, blockedUserID))
	result = register(eventID, newcomerID, "registered")
	s.check(t, "Anmelden vor Ort: weder bezahlt noch eingecheckt", "200|registered|0",
		result.code()+"|"+status(eventID, newcomerID)+"|"+checkedIn(eventID, newcomerID))
	s.check(t, "… nächster Schritt ausgewählt", "1", has(result.Body, "autofocus>Bezahlt</button>"))
	s.check(t, "… überbucht: nur die Limit-Warnung", "1|0",
		has(result.header("HX-Trigger"), "2 / 1 bezahlt")+"|"+has(result.header("HX-Trigger"), "sind bezahlt ("))
	s.check(t, "… Bestätigungsmail eingereiht", "1", s.queryText(t,
		"SELECT count(*) FROM notification_messages WHERE kind='event_registered' AND channel='email' AND recipient_user_id=$1 AND event_id=$2",
		newcomerID, eventID))
	s.check(t, "Schon angemeldet: Status bleibt", "409|orga", register(eventID, orgaMemberID, "registered").code()+"|"+status(eventID, orgaMemberID))
	helper.postHTMX(t, attendee(newcomerID)+"/paid", nil)
	helper.postHTMX(t, attendee(newcomerID)+"/checked-in", nil)
	s.check(t, "… danach bezahlt und eingecheckt", "paid|1", status(eventID, newcomerID)+"|"+checkedIn(eventID, newcomerID))

	// ---------- Event ohne Eintritt ----------
	freeDesk := checkInURL(freeEventID)
	panel = helper.getHTMX(t, freeDesk+"/attendees/"+unpaidUserID).Body
	s.check(t, "Ohne Eintritt: kein „Bezahlt“", "1|0",
		has(panel, freeDesk+"/attendees/"+unpaidUserID+"/checked-in")+"|"+has(panel, "/paid"))
	s.check(t, "Freie Plätze: kein Hinweis", "0|0", has(panel, "alert--warning")+"|"+
		has(helper.getHTMX(t, freeDesk+"/attendees/"+paidUserID).Body, "alert--warning"))
	helper.postHTMX(t, freeDesk+"/attendees/"+unpaidUserID+"/checked-in", nil)
	s.check(t, "Ohne Eintritt: angemeldet bleibt angemeldet", "registered|1", status(freeEventID, unpaidUserID)+"|"+checkedIn(freeEventID, unpaidUserID))
	result = register(freeEventID, newcomerID, "registered")
	s.check(t, "Ohne Eintritt: vor Ort anmelden, dann Einchecken", "registered|0|1",
		status(freeEventID, newcomerID)+"|"+checkedIn(freeEventID, newcomerID)+"|"+has(result.Body, "autofocus>Einchecken</button>"))
	s.check(t, "… ohne Warnung", "0|0", has(result.header("HX-Trigger"), "sind bezahlt")+"|"+has(result.Body, "alert--warning"))

	// ---------- Personen-Panel ----------
	panel = panelOf(paidUserID)
	s.check(t, "Panel: Angaben", "1|1|1|1|1", has(panel, "Karla")+"|"+has(panel, karlEmail)+"|"+
		has(panel, "0004100001")+"|"+has(panel, `value="1995-04-12"`)+"|"+has(panel, "von Kassenkraft"))
	s.check(t, "Panel: Fragment ohne Adresse", "0|0", has(panel, "<html")+"|"+has(panel, "Hauptstrasse"))
	s.check(t, "Panel: kein Admin-Link ohne users.view", "0", has(panel, "/admin/users/"))
	s.check(t, "Panel: Admin-Link für den Administrator", "1", has(admin.getHTMX(t, attendee(paidUserID)).Body, "/admin/users/"+paidUserID))
	s.check(t, "Panel ohne HTMX: ganze Kasse", "1|1", has(helper.get(t, attendee(paidUserID)).Body, "check-in-desk")+"|"+
		has(helper.get(t, attendee(paidUserID)).Body, karlEmail))
	// Karl ist beim Gratis-Event nicht angemeldet: nur ansehen und anmelden
	panel = helper.getHTMX(t, freeDesk+"/attendees/"+paidUserID).Body
	s.check(t, "Anmeldung eines anderen Events: nichts davon", "1|0|0|0",
		has(panel, "Noch nicht für dieses Event angemeldet")+"|"+has(panel, "/profile")+"|"+has(panel, karlEmail)+"|"+has(panel, "von Kassenkraft"))
	s.check(t, "… und keine Aktionen", "404|404|404",
		helper.postHTMX(t, freeDesk+"/attendees/"+paidUserID+"/checked-in", nil).code()+"|"+
			helper.postHTMX(t, freeDesk+"/attendees/"+paidUserID+"/paid", nil).code()+"|"+
			helper.postHTMX(t, freeDesk+"/attendees/"+paidUserID+"/profile", formValues("first_name", "X")).code())

	// ---------- Panel ohne Anmeldung: nur lesen ----------
	panel = panelOf(strangerID)
	s.check(t, "Nicht angemeldet: Angaben und „Anmelden“", "1|1|1|1|1", has(panel, "Frieda")+"|"+
		hasRegexp(panel, `<dt>Alter</dt><dd>35 Jahre`)+"|"+has(panel, "0004100077")+"|"+
		has(panel, "autofocus>Anmelden</button>")+"|"+has(panel, `name="user_id" value="`+strangerID+`"`))
	s.check(t, "… ohne E-Mail, Geburtsdatum, Status und Formular", "0|0|0|0|0", has(panel, "fremd<wbr>@")+"|"+
		has(panel, "12.04.1995")+"|"+has(panel, "1995-04-12")+"|"+has(panel, "<dt>Status</dt>")+"|"+has(panel, "/profile"))
	s.check(t, "… ohne HTMX: ganze Kasse", "1|1", has(helper.get(t, attendee(strangerID)).Body, "check-in-desk")+"|"+
		has(helper.get(t, attendee(strangerID)).Body, "autofocus>Anmelden</button>"))
	s.check(t, "… ohne Login bzw. Recht", "303|403", anonymous.get(t, attendee(strangerID)).code()+"|"+participant.get(t, attendee(strangerID)).code())
	strangerData := func() string {
		return s.queryText(t, "SELECT first_name||'|'||last_name||'|'||COALESCE(lan_card_id, '') FROM users WHERE id=$1", strangerID)
	}
	s.check(t, "… Kurzformular und Schritte: 404", "404|404|404|Frieda|Fremd|0004100077",
		helper.postHTMX(t, attendee(strangerID)+"/profile", formValues("first_name", "Böse", "last_name", "Böse", "birth_date", "1990-01-01")).code()+"|"+
			helper.postHTMX(t, attendee(strangerID)+"/checked-in", nil).code()+"|"+
			helper.postHTMX(t, attendee(strangerID)+"/paid", nil).code()+"|"+strangerData())
	s.check(t, "Gesperrt ohne Anmeldung oder unbekannt: 404", "404|404",
		helper.getHTMX(t, attendee(blockedUserID)).code()+"|"+helper.getHTMX(t, attendee("999999")).code())

	// ---------- Kurzformular ----------
	profileValues := func(firstName, lastName, birthDate, lanCardID string) response {
		return helper.postHTMX(t, attendee(paidUserID)+"/profile",
			formValues("first_name", firstName, "last_name", lastName, "birth_date", birthDate, "lan_card_id", lanCardID,
				"email", "fremd@example.org", "nickname", "Fremd", "is_active", "", "street", "Fremdweg 1"))
	}
	savedPerson := func() string {
		return s.queryText(t, "SELECT first_name||'|'||last_name||'|'||birth_date||'|'||lan_card_id||'|'||nickname||'|'||email||'|'||street||'|'||is_active FROM users WHERE id=$1", paidUserID)
	}
	result = profileValues(" Carla ", "Berichtigt", "1990-01-31", "ab:cd:12")
	s.check(t, "Speichern", "200|1", result.code()+"|"+has(result.Body, "Berichtigt"))
	s.check(t, "… nur die vier Felder", "Carla|Berichtigt|1990-01-31|AB:CD:12|Kartenkarl|karl@kasse.example.org|Hauptstrasse 1|true", savedPerson())
	unchanged := savedPerson()
	result = profileValues("Carla", "Berichtigt", "1990-01-31", "04:aa:bb:cc")
	s.check(t, "LAN-Card vergeben", "200|1", result.code()+"|"+has(result.Body, "bereits einem anderen Konto"))
	result = profileValues("", "Berichtigt", "", "kein gültiger wert")
	s.check(t, "Pflichtfelder und Format", "200|1|1|1", result.code()+"|"+has(result.Body, "Vornamen")+"|"+
		has(result.Body, "Geburtsdatum")+"|"+has(result.Body, "Höchstens 64 Zeichen"))
	result = profileValues("Car\x00la", "Berichtigt", "1990-01-31", "ab:cd:12")
	s.check(t, "Unzulässiges Zeichen im Namen: Feldfehler", "200|1", result.code()+"|"+has(result.Body, "ungültige Zeichen"))
	s.check(t, "… Fehler ohne HTMX: 422", "422",
		helper.post(t, attendee(paidUserID)+"/profile", formValues("first_name", "")).code())
	s.check(t, "… nichts geändert", unchanged, savedPerson())

	// ---------- Mehr Rechte und Übernahme ----------
	s.addAttendee(t, eventID, s.chefID, "orga")
	chefNames := s.queryText(t, "SELECT first_name||'|'||last_name FROM users WHERE id=$1", s.chefID)
	panel = helper.getHTMX(t, attendee(s.chefID)).Body
	s.check(t, "Administrator: nur lesen", "1|0", has(panel, "Rechte, die du nicht hast")+"|"+has(panel, "/profile"))
	s.check(t, "Administrator ändern: 403", "403|"+chefNames,
		helper.postHTMX(t, attendee(s.chefID)+"/profile", formValues("first_name", "Böse", "last_name", "Böse", "birth_date", "1990-01-01")).code()+"|"+
			s.queryText(t, "SELECT first_name||'|'||last_name FROM users WHERE id=$1", s.chefID))
	admin.postHTMX(t, "/admin/users/"+deskUserID+"/impersonate", nil)
	s.check(t, "Während Übernahme: Leiste an der Kasse", "1", has(admin.get(t, desk).Body, "impersonation-bar"))
	s.check(t, "Während Übernahme: nur lesen und 403", "0|403",
		has(admin.getHTMX(t, attendee(paidUserID)).Body, "/profile")+"|"+
			admin.postHTMX(t, attendee(paidUserID)+"/profile", formValues("first_name", "X", "last_name", "Y", "birth_date", "1990-01-01")).code())
	admin.post(t, "/impersonation/end", nil)
	s.check(t, "… nichts geändert", unchanged, savedPerson())

	// ---------- Escaping ----------
	s.exec(t, "UPDATE users SET nickname=$2, first_name=$3, last_name=$3 WHERE id=$1", paidUserID, xssName, xssPayloadAttribute)
	s.exec(t, "UPDATE users SET nickname=$2, first_name=$3, last_name=$3, clan=$3 WHERE id=$1",
		strangerID, xssName+" fremd", xssPayloadAttribute)
	page = helper.get(t, desk).Body + helper.getHTMX(t, attendee(paidUserID)).Body +
		helper.getHTMX(t, desk+"/candidates?q=fremd").Body + panelOf(strangerID)
	s.checkNoRawPayload(t, "Kasse", page)
	s.check(t, "Kasse: maskierter Nickname", "1", has(page, "&lt;script&gt;alert(1)"))

	// ---------- Eventwahl ----------
	// Genau ein laufendes Event → Weiterleitung. Laufende Events früherer Bereiche solange wegschieben.
	runningIDs := s.listIDs(t, "SELECT id FROM events WHERE starts_at <= now() AND ends_at > now()")
	shiftRunningEvents := func(years string) {
		for _, runningID := range runningIDs {
			s.exec(t, "UPDATE events SET starts_at = starts_at + $2::interval, ends_at = ends_at + $2::interval WHERE id=$1", runningID, years)
		}
	}
	shiftRunningEvents("-100 years")
	page = helper.get(t, "/management/check-in").Body
	s.check(t, "Eventwahl ohne laufendes Event", "1|1", has(page, checkInURL(eventID))+"|"+has(page, checkInURL(freeEventID)))
	s.testCheckInEventEnded(t, helper, eventID)
	s.exec(t, "UPDATE events SET starts_at = now() - interval '1 hour', ends_at = now() + interval '1 day' WHERE id=$1", eventID)
	s.check(t, "Ein laufendes Event → Kasse", "303 "+desk, helper.get(t, "/management/check-in").codeAndRedirect())
	s.exec(t, "UPDATE events SET starts_at = '2030-08-10 16:00+00', ends_at = '2030-08-12 12:00+00' WHERE id=$1", eventID)
	shiftRunningEvents("100 years")

	// ---------- Abmelden nimmt den Check-in mit ----------
	orga.deleteHTMX(t, "/management/events/"+eventID+"/attendees/"+newcomerID)
	s.check(t, "Abgemeldet: kein Check-in mehr", "0", checkedIn(eventID, newcomerID))
}
