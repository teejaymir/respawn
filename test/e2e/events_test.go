//go:build e2e

package e2e

import (
	"strconv"
	"strings"
	"testing"
)

// createEvent legt wie newevent() der Bash-Suite als Orga ein Event vom 10. bis
// 12.08.2030 an und liefert seine ID; fields sind weitere Formularwerte in der
// Schreibweise von curl -d ("max_participants=10&min_age=0"). Auch Turniere nutzen das.
// Ohne Angabe zum Eintritt kostet das Event 25 € (withEntryFee).
func (s *suite) createEvent(t *testing.T, name, fields string) string {
	t.Helper()
	s.orgaClient.postHTMX(t, "/management/events",
		withEntryFee(curlForm(t, "name="+name+"&starts_at=2030-08-10T18:00&ends_at=2030-08-12T14:00&"+fields)))
	return s.queryText(t, "SELECT id FROM events WHERE name=$1", name)
}

// testEvents prüft Events: Anlegen und Bearbeiten durch die Orga, An-/Abmelden,
// vergangene und laufende Events, Löschen, die Anmelderegeln (Mindestalter,
// Anmeldebeginn, Auslastung, Status), das Anmelden durch die Orga und den
// Filter der Teilnehmerliste.
func (s *suite) testEvents(t *testing.T) {
	anonymous := s.anonymous
	gast := s.gastClient
	orga := s.orgaClient
	if gast == nil || orga == nil || s.lisaID == "" {
		t.Fatalf("sitzungen oder lisa fehlen – vorige bereiche fehlgeschlagen")
	}
	lisaID := s.lisaID

	// ---------- Anlegen und Bearbeiten ----------
	s.check(t, "Startseite ohne Events", "0", has(anonymous.get(t, "/").Body, "event-card"))
	s.check(t, "Übersicht leer", "1", has(anonymous.get(t, "/events").Body, "Gerade ist kein Event geplant"))
	s.check(t, "Hauptmenü: Events", "1", has(anonymous.get(t, "/news").Body, `href="/events"`))
	s.check(t, "Teilnehmer: Verwaltung verboten", "403", gast.get(t, "/management/events").code())
	s.check(t, "Orga: Verwaltung", "200", orga.get(t, "/management/events").code())
	s.check(t, "Orga: Hauptmenü Verwaltung", "1|0", has(orga.get(t, "/news").Body, `href="/management">Verwaltung</a>`)+"|"+has(gast.get(t, "/news").Body, `href="/management"`))
	s.check(t, "Orga: /management → erste Seite", "303 /management/news", orga.get(t, "/management").codeAndRedirect())
	s.check(t, "Orga: Hauptmenü Verwaltung aktiv", "1", has(orga.get(t, "/management/events").Body, `href="/management" aria-current="page">Verwaltung</a>`))
	s.check(t, "Orga: Verwaltungsmenü Events", "1", has(orga.get(t, "/management/events").Body, `href="/management/events"`))
	s.check(t, "Formular", "200", orga.get(t, "/management/events/new").code())
	page := orga.postHTMX(t, "/management/events", withEntryFee(curlForm(t, "name=&starts_at=2030-05-10T18:00&ends_at=2030-05-10T17:00"))).Body
	s.check(t, "Anlegen: Name fehlt (HTMX)", "1", has(page, "Bitte einen Namen"))
	s.check(t, "Anlegen: Ende vor Beginn", "1", has(page, "Ende muss nach dem Beginn"))
	s.check(t, "Anlegen: Fehler HTMX 200", "200", orga.postHTMX(t, "/management/events", withEntryFee(curlForm(t, "name=X&starts_at=&ends_at="))).code())
	s.check(t, "Anlegen: Fehler ohne HTMX 422", "422", orga.post(t, "/management/events", withEntryFee(curlForm(t, "name=X&starts_at=kaputt&ends_at="))).code())
	createRedirect := orga.postHTMX(t, "/management/events",
		withEntryFee(curlForm(t, "name=Respawn 2030&starts_at=2030-05-10T18:00&ends_at=2030-05-12T14:00&max_participants=2&max_tournament_tokens=10&min_age=18"))).header("HX-Redirect")
	s.eventID = s.queryText(t, "SELECT id FROM events WHERE name='Respawn 2030'")
	eventID := s.eventID
	if eventID == "" {
		t.Fatalf("event „Respawn 2030“ wurde nicht angelegt")
	}
	s.check(t, "Anlegen → Bearbeiten", "/management/events/"+eventID, createRedirect)
	// Grundangaben für die Anlege-Fehler der Regeln ($EVBASE)
	ruleTestBase := "name=Regeltest&starts_at=2030-06-10T18:00&ends_at=2030-06-12T14:00"
	s.check(t, "Anlegen: Teilnehmerzahl fehlt", "1",
		has(orga.postHTMX(t, "/management/events", withEntryFee(curlForm(t, ruleTestBase+"&max_tournament_tokens=10&min_age=18"))).Body, "Teilnehmerzahl von 1 bis 10000"))
	s.check(t, "Anlegen: Mindestalter zu hoch", "1",
		has(orga.postHTMX(t, "/management/events", withEntryFee(curlForm(t, ruleTestBase+"&max_participants=10&max_tournament_tokens=10&min_age=120"))).Body, "Mindestalter von 0 bis 99"))
	s.check(t, "Anlegen: Anmeldebeginn nach dem Ende", "1",
		has(orga.postHTMX(t, "/management/events", withEntryFee(curlForm(t, ruleTestBase+"&max_participants=10&max_tournament_tokens=10&min_age=18&registration_opens_at=2030-07-01T00:00"))).Body, "vor dem Ende des Events beginnen"))
	s.check(t, "Regeln gespeichert", "2|18|true",
		s.queryText(t, "SELECT max_participants||'|'||min_age||'|'||(registration_opens_at IS NULL) FROM events WHERE id=$1", eventID))
	s.check(t, "Formular: Mindestalter vorbelegt", "1",
		has(orga.get(t, "/management/events/new").Body, `name="min_age" type="number" min="0" max="99" required value="18"`))
	s.check(t, "… Ortszeit Europe/Berlin", "2030-05-10 16:00:00+00", s.queryTextInUTC(t, "SELECT starts_at::text FROM events WHERE id=$1", eventID))
	s.check(t, "Bearbeiten-Seite", "1", has(orga.get(t, "/management/events/"+eventID+"/edit").Body, `value="2030-05-10T18:00"`))
	page = orga.get(t, "/management/events/"+eventID).Body
	s.check(t, "Event-Seite: Eckdaten ohne Formular", "1|0|1",
		has(page, "Mindestalter</dt><dd>18 Jahre")+"|"+has(page, `name="starts_at"`)+"|"+has(page, `href="/management/events/`+eventID+`/edit"`))
	s.check(t, "Event-Liste: Bearbeiten führt zum Formular", "1", has(orga.get(t, "/management/events").Body, `href="/management/events/`+eventID+`/edit"`))
	s.check(t, "Startseite zeigt Event", "1", has(anonymous.get(t, "/").Body, "Respawn 2030"))
	s.check(t, "Zeitraum mit Wochentag", "1",
		has(anonymous.get(t, "/events").Body, "Fr.,\u00a010.05.2030,\u00a018:00\u00a0Uhr – So.,\u00a012.05.2030,\u00a014:00\u00a0Uhr"))
	s.check(t, "Status Demnächst", "1", has(anonymous.get(t, "/events/"+eventID).Body, "Demnächst"))

	// ---------- An- und Abmelden ----------
	attendanceURL := "/events/" + eventID + "/attendance"
	s.check(t, "Anonym: Link zum Login", "1", has(anonymous.get(t, "/events/"+eventID).Body, "/login?return_to=/events/"+eventID))
	s.check(t, "Anonym: Anmelden → Login", "303", anonymous.post(t, attendanceURL, nil).code())
	s.check(t, "Anmelden ohne HTMX → Event-Seite", "303 /events/"+eventID, gast.post(t, attendanceURL, nil).codeAndRedirect())
	s.check(t, "… gespeichert", "1", s.queryText(t, "SELECT count(*) FROM event_attendees WHERE event_id=$1", eventID))
	gast.post(t, attendanceURL, nil)
	s.check(t, "doppelt anmelden schadet nicht", "1", s.queryText(t, "SELECT count(*) FROM event_attendees WHERE event_id=$1", eventID))
	s.check(t, "Karte: Du bist angemeldet", "1", has(gast.get(t, "/").Body, "Du bist angemeldet"))
	s.check(t, "Anmelden HTMX (Toast)", "1", countLines(orga.postHTMX(t, attendanceURL, nil).header("HX-Trigger"), "angemeldet"))
	page = orga.postHTMX(t, attendanceURL, nil).Body
	s.check(t, "… liefert Karte mit Anzahl", "1", has(page, "2 angemeldet"))
	s.check(t, "… nur das Fragment", "0", has(page, "<html"))
	page = orga.get(t, "/management/events/"+eventID).Body
	s.check(t, "Admin: Angemeldete", "1", has(page, "2 Anmeldungen"))
	s.check(t, "… mit Nickname", "1", has(page, "Gast Gustav"))
	s.check(t, "… mit echtem Namen und Clan", "1", has(page, "Max Muster · Pixelpiraten"))
	s.check(t, "Liste: Anzahl", "1", has(orga.get(t, "/management/events").Body, "2 angemeldet</span>"))
	s.check(t, "Abmelden HTMX (Toast)", "1", countLines(orga.deleteHTMX(t, attendanceURL).header("HX-Trigger"), "abgemeldet"))
	s.check(t, "… entfernt", "1", s.queryText(t, "SELECT count(*) FROM event_attendees WHERE event_id=$1", eventID))
	s.gastID = s.queryText(t, "SELECT id FROM users WHERE email='gast@example.org'")
	gastID := s.gastID
	s.check(t, "Teilnehmer: Anmeldung entfernen verboten", "403", gast.deleteHTMX(t, "/management/events/"+eventID+"/attendees/"+gastID).code())
	s.check(t, "Admin entfernt Anmeldung", "1", has(orga.deleteHTMX(t, "/management/events/"+eventID+"/attendees/"+gastID).Body, "Noch niemand angemeldet"))
	s.check(t, "… in DB", "0", s.queryText(t, "SELECT count(*) FROM event_attendees WHERE event_id=$1", eventID))
	editRedirect := orga.saveEvent(t, eventID,
		curlForm(t, "name=Respawn 2030 XL&starts_at=2030-05-09T18:00&ends_at=2030-05-12T14:00&max_participants=2&max_tournament_tokens=10&min_age=18")).header("HX-Redirect")
	s.check(t, "Bearbeiten → Seite des Events", "1", countLines(editRedirect, "/management/events/"+eventID))
	s.check(t, "… gespeichert", "Respawn 2030 XL", s.queryText(t, "SELECT name FROM events WHERE id=$1", eventID))
	s.check(t, "Bearbeiten: Fehler HTMX 200", "1",
		has(orga.saveEvent(t, eventID, curlForm(t, "name=X&starts_at=2030-05-09T18:00&ends_at=2030-05-09T18:00")).Body, "Ende muss nach dem Beginn"))
	s.check(t, "unbekanntes Event 404", "404", anonymous.get(t, "/events/999999").code())
	s.check(t, "unbekanntes Event (Admin) 404", "404", orga.get(t, "/management/events/999999").code())

	// ---------- Vergangene und laufende Events, Löschen ----------
	pastEventID := s.queryText(t, "INSERT INTO events (name, starts_at, ends_at, max_participants, min_age, entry_fee_cents) VALUES ('Respawn 2020', '2020-05-08 18:00+02', '2020-05-10 14:00+02', 50, 0, 2500) RETURNING id")
	runningEventID := s.queryText(t, "INSERT INTO events (name, starts_at, ends_at, max_participants, min_age, entry_fee_cents) VALUES ('Läuft-Party', now() - interval '1 hour', now() + interval '1 day', 50, 0, 2500) RETURNING id")
	s.check(t, "vergangenes: anmelden 409", "409", gast.post(t, "/events/"+pastEventID+"/attendance", nil).code())
	s.check(t, "vergangenes: abmelden 409", "409", gast.deleteHTMX(t, "/events/"+pastEventID+"/attendance").code())
	s.check(t, "vergangenes: nicht auf der Startseite", "0", has(anonymous.get(t, "/").Body, "Respawn 2020"))
	s.check(t, "vergangenes: unter Vergangene Events", "1", has(anonymous.get(t, "/events").Body, "Vergangene Events"))
	s.check(t, "vergangenes: ohne Buttons", "0", has(gast.get(t, "/events/"+pastEventID).Body, "Zum Event anmelden"))
	s.check(t, "laufendes: Läuft gerade", "1", has(anonymous.get(t, "/").Body, "Läuft gerade"))
	firstEventLink := ""
	if eventNames := submatches(anonymous.get(t, "/").Body, `href="/events/[0-9]*">([^<]*)`); len(eventNames) > 0 {
		firstEventLink = eventNames[0]
	}
	s.check(t, "laufendes zuerst", "Läuft-Party", firstEventLink)
	gast.post(t, "/events/"+runningEventID+"/attendance", nil)
	s.addAttendee(t, runningEventID, s.queryText(t, "SELECT id FROM users WHERE email=$1", "chef@example.org"), "paid")
	s.check(t, "Löschen mit Bezahlten: 409", "409", orga.deleteHTMX(t, "/management/events/"+runningEventID).code())
	s.check(t, "… Event bleibt", "1", s.queryText(t, "SELECT count(*) FROM events WHERE id=$1", runningEventID))
	s.check(t, "… kein Löschen-Button in der Liste", "0",
		countLines(linesAfter(orga.get(t, "/management/events").Body, "admin-event-"+runningEventID+`"`, 8), "hx-delete"))
	s.check(t, "… Seite erklärt warum", "1",
		has(orga.get(t, "/management/events/"+runningEventID).Body, "bezahlte Teilnehmer und kann nicht gelöscht werden"))
	s.exec(t, "DELETE FROM event_attendees WHERE event_id=$1 AND status='paid'", runningEventID)
	orga.deleteHTMX(t, "/management/events/"+runningEventID)
	s.check(t, "Löschen", "0", s.queryText(t, "SELECT count(*) FROM events WHERE id=$1", runningEventID))
	s.check(t, "… Anmeldungen mit gelöscht", "0", s.queryText(t, "SELECT count(*) FROM event_attendees WHERE event_id=$1", runningEventID))
	s.check(t, "Löschen aus Editor → Liste", "/management/events", orga.deleteHTMX(t, "/management/events/"+pastEventID+"?from=editor").header("HX-Redirect"))

	// ---------- Höchstzahl kommender Events ----------
	s.exec(t, "INSERT INTO events (name, starts_at, ends_at, max_participants, min_age) SELECT 'Grenzparty ' || number, "+
		"'2040-01-01 18:00+01'::timestamptz + number * interval '1 day', '2040-01-02 14:00+01'::timestamptz + number * interval '1 day', 50, 0 "+
		"FROM generate_series(1, 101) AS number")
	eventLinks := `href="/events/[0-9]+">([^<]*)`
	s.check(t, "101 kommende Events: Übersicht und Startseite zeigen höchstens 100", "100|100",
		strconv.Itoa(len(submatches(anonymous.get(t, "/events").Body, eventLinks)))+"|"+strconv.Itoa(len(submatches(anonymous.get(t, "/").Body, eventLinks))))
	s.exec(t, "DELETE FROM events WHERE name LIKE 'Grenzparty %'")

	// ---------- Anmelderegeln (Mindestalter, Anmeldebeginn, Auslastung, Status) ----------
	s.minAgeEventID = s.createEvent(t, "Seniorenparty", "max_participants=10&max_tournament_tokens=10&min_age=99")
	minAgeEventID := s.minAgeEventID
	s.check(t, "Mindestalter: anmelden 403", "403", gast.postHTMX(t, "/events/"+minAgeEventID+"/attendance", nil).code())
	s.check(t, "… Meldung", "1", has(gast.postHTMX(t, "/events/"+minAgeEventID+"/attendance", nil).Body, "mindestens 99 Jahre"))
	page = gast.get(t, "/events/"+minAgeEventID).Body
	s.check(t, "… Karte: Hinweis statt Button", "1|0", has(page, "Anmeldung erst ab 99 Jahren")+"|"+has(page, "Zum Event anmelden"))
	s.check(t, "… Karte: ab 99 Jahren", "1", has(anonymous.get(t, "/events/"+minAgeEventID).Body, "ab 99 Jahren"))
	lateEventID := s.createEvent(t, "Spaetstart", "max_participants=10&max_tournament_tokens=10&min_age=0&registration_opens_at=2029-01-01T00:00")
	s.check(t, "Anmeldebeginn: anmelden 409", "409", gast.postHTMX(t, "/events/"+lateEventID+"/attendance", nil).code())
	s.check(t, "… Meldung mit Zeitpunkt", "1", has(gast.postHTMX(t, "/events/"+lateEventID+"/attendance", nil).Body, "beginnt am 01.01.2029, 00:00 Uhr"))
	s.check(t, "… Karte: Anmeldung ab", "1", has(gast.get(t, "/events/"+lateEventID).Body, "Anmeldung ab 01.01.2029"))
	s.check(t, "… Admin-Liste zeigt Anmeldebeginn", "1", has(orga.get(t, "/management/events").Body, "Anmeldung ab 01.01.2029"))
	fullEventID := s.createEvent(t, "Vollparty", "max_participants=1&max_tournament_tokens=10&min_age=0")
	s.addAttendee(t, fullEventID, s.queryText(t, "SELECT id FROM users WHERE email=$1", "chef@example.org"), "paid")
	gastStatusInFullEvent := func() string {
		return s.queryText(t, "SELECT status::text FROM event_attendees WHERE event_id=$1 AND user_id=$2", fullEventID, gastID)
	}
	s.check(t, "Ausgebucht: Karte", "1", has(anonymous.get(t, "/events/"+fullEventID).Body, "Ausgebucht"))
	s.check(t, "… Admin-Liste: 1 / 1 ausgebucht", "1", has(orga.get(t, "/management/events").Body, `1 / 1 <span class="tag">ausgebucht`))
	s.check(t, "… anmelden geht trotzdem", "303 /events/"+fullEventID, gast.post(t, "/events/"+fullEventID+"/attendance", nil).codeAndRedirect())
	s.check(t, "… Status angemeldet", "registered", gastStatusInFullEvent())
	s.check(t, "… Zählung (bezahlt zählt als angemeldet)", "1", has(anonymous.get(t, "/events/"+fullEventID).Body, "2 angemeldet · 1 von 1 Plätzen bezahlt"))
	s.exec(t, "UPDATE event_attendees SET status='paid' WHERE event_id=$1 AND user_id=$2", fullEventID, gastID)
	s.check(t, "Bezahlt: abmelden 409", "409", gast.deleteHTMX(t, "/events/"+fullEventID+"/attendance").code())
	s.check(t, "… Meldung", "1", has(gast.deleteHTMX(t, "/events/"+fullEventID+"/attendance").Body, "schon bezahlt"))
	page = gast.get(t, "/events/"+fullEventID).Body
	s.check(t, "… Karte ohne Abmelden", "1|0", has(page, "hast bezahlt")+"|"+has(page, "hx-delete="))
	gast.post(t, "/events/"+fullEventID+"/attendance", nil)
	s.check(t, "… erneut anmelden ändert Status nicht", "paid", gastStatusInFullEvent())
	s.exec(t, "UPDATE event_attendees SET status='orga' WHERE event_id=$1 AND user_id=$2", fullEventID, gastID)
	page = gast.get(t, "/events/"+fullEventID).Body
	s.check(t, "Orga-Status: Karte", "1|1", has(page, "als Orga dabei")+"|"+has(page, "hx-delete="))
	s.check(t, "… zählt nicht als angemeldet", "1", has(anonymous.get(t, "/events/"+fullEventID).Body, "1 angemeldet · 1 von 1 Plätzen bezahlt"))
	gast.deleteHTMX(t, "/events/"+fullEventID+"/attendance")
	s.check(t, "… abmelden erlaubt", "0", s.queryText(t, "SELECT count(*) FROM event_attendees WHERE event_id=$1 AND user_id=$2", fullEventID, gastID))

	// ---------- Admin: Status ändern, Teilnehmer anmelden ----------
	minAgeAttendeesURL := "/management/events/" + minAgeEventID + "/attendees"
	s.check(t, "Kandidaten: Suche", "1", has(orga.getHTMX(t, minAgeAttendeesURL+"/candidates?q=gast").Body, "Gast Gustav"))
	s.check(t, "Kandidaten: leere Suche", "0", countLines(orga.getHTMX(t, minAgeAttendeesURL+"/candidates?q=").Body, "<li"))
	s.check(t, "Kandidaten: niemand gefunden", "1", has(orga.getHTMX(t, minAgeAttendeesURL+"/candidates?q=zzzzzz").Body, "Niemand gefunden"))
	s.check(t, "Orga meldet trotz Mindestalter an (Toast)", "1",
		countLines(orga.postHTMX(t, minAgeAttendeesURL, formValues("user_id", gastID, "status", "paid")).header("HX-Trigger"), "als bezahlt angemeldet"))
	s.check(t, "… gespeichert als bezahlt", "paid", s.queryText(t, "SELECT status::text FROM event_attendees WHERE event_id=$1 AND user_id=$2", minAgeEventID, gastID))
	page = orga.get(t, "/management/events/"+minAgeEventID).Body
	s.check(t, "… Liste markiert unter 99", "1", has(page, "unter 99"))
	s.check(t, "… Zusammenfassung", "1", has(page, "Bezahlt 1 / 10 · Angemeldet 0 · Orga 0"))
	s.check(t, "… Status-Auswahl vorausgewählt", "1", has(page, `<option value="paid" selected>bezahlt</option>`))
	s.check(t, "Kandidaten: Angemeldete fehlen", "0", has(orga.getHTMX(t, minAgeAttendeesURL+"/candidates?q=gast").Body, "Gast Gustav"))
	orga.postHTMX(t, "/management/events/"+lateEventID+"/attendees", formValues("user_id", gastID, "status", "registered"))
	s.check(t, "Orga meldet vor Anmeldebeginn an", "registered", s.queryText(t, "SELECT status::text FROM event_attendees WHERE event_id=$1 AND user_id=$2", lateEventID, gastID))
	s.check(t, "Status ändern (Toast)", "1",
		countRegexpLines(orga.postHTMX(t, minAgeAttendeesURL+"/"+gastID+"/status", formValues("status", "orga")).header("HX-Trigger"), `Status ge.*: Orga`))
	s.check(t, "… gespeichert", "orga", s.queryText(t, "SELECT status::text FROM event_attendees WHERE event_id=$1 AND user_id=$2", minAgeEventID, gastID))
	s.check(t, "Status unbekannt 422", "422", orga.postHTMX(t, minAgeAttendeesURL+"/"+gastID+"/status", formValues("status", "vip")).code())
	s.check(t, "Status für Nicht-Angemeldete 404", "404", orga.postHTMX(t, minAgeAttendeesURL+"/"+lisaID+"/status", formValues("status", "paid")).code())
	s.check(t, "Anmelden: unbekanntes Konto 404", "404", orga.postHTMX(t, minAgeAttendeesURL, formValues("user_id", "999999", "status", "paid")).code())
	zoeID := s.queryText(t, "SELECT id FROM users WHERE email='zoe@example.org'")
	requireID(t, "zoe", zoeID)
	s.exec(t, "UPDATE users SET is_active=false WHERE id=$1", zoeID)
	s.check(t, "Anmelden: gesperrtes Konto 404, keine Anmeldung", "404|0", orga.postHTMX(t, minAgeAttendeesURL,
		formValues("user_id", zoeID, "status", "orga")).code()+"|"+
		s.queryText(t, "SELECT count(*) FROM event_attendees WHERE event_id=$1 AND user_id=$2", minAgeEventID, zoeID))
	s.exec(t, "UPDATE users SET is_active=true WHERE id=$1", zoeID)
	s.check(t, "Anmelden: unbekannter Status 422", "422", orga.postHTMX(t, minAgeAttendeesURL, formValues("user_id", lisaID, "status", "vip")).code())
	s.smallEventID = s.createEvent(t, "Miniparty", "max_participants=1&max_tournament_tokens=10&min_age=0")
	smallEventID := s.smallEventID
	smallAttendeesURL := "/management/events/" + smallEventID + "/attendees"
	orga.postHTMX(t, smallAttendeesURL, formValues("user_id", gastID, "status", "paid"))
	s.check(t, "Überbuchung: Warnung", "1",
		countLines(orga.postHTMX(t, smallAttendeesURL, formValues("user_id", lisaID, "status", "paid")).header("HX-Trigger"), "Achtung: Teilnehmerlimit"))
	s.check(t, "… Liste: überbucht", "1", has(orga.postHTMX(t, smallAttendeesURL+"/"+lisaID+"/status", formValues("status", "paid")).Body, "überbucht"))
	s.check(t, "Teilnehmer: Kandidaten verboten", "403", gast.getHTMX(t, minAgeAttendeesURL+"/candidates?q=a").code())
	s.check(t, "Teilnehmer: anmelden verboten", "403", gast.postHTMX(t, smallAttendeesURL, formValues("user_id", gastID, "status", "paid")).code())
	s.check(t, "Teilnehmer: Status ändern verboten", "403", gast.postHTMX(t, smallAttendeesURL+"/"+gastID+"/status", formValues("status", "orga")).code())

	// ---------- Teilnehmerliste filtern (wie die Nutzerliste) ----------
	smallEventURL := "/management/events/" + smallEventID
	s.addAttendee(t, smallEventID, s.queryText(t, "SELECT id FROM users WHERE email=$1", "zoe@example.org"), "orga")
	page = orga.getHTMX(t, smallEventURL+"?status=paid").Body
	s.check(t, "Filter: Status bezahlt", "2|0", strings.Join(submatches(page, `([0-9]*) Anmeldungen`), "\n")+"|"+has(page, "Zoe Zett"))
	s.check(t, "Filter: Status Orga", "1", has(orga.getHTMX(t, smallEventURL+"?status=orga").Body, "1 Anmeldungen"))
	s.check(t, "Filter: Suche nach Clan", "1", has(orga.getHTMX(t, smallEventURL+"?q=pixelpiraten").Body, "1 Anmeldungen"))
	s.check(t, "Filter: Suche ohne Treffer", "1", has(orga.getHTMX(t, smallEventURL+"?q=zzzz").Body, "Keine Teilnehmer gefunden"))
	s.check(t, "Filter: HTMX liefert nur die Tabelle", "0", has(orga.getHTMX(t, smallEventURL+"?status=paid").Body, "attendee-summary"))
	s.check(t, "Filter: ganze Seite ohne HTMX", "1", has(orga.get(t, smallEventURL+"?status=paid").Body, `<option value="paid" selected>bezahlt</option>`))
	s.check(t, "Filter: Status ändern behält Filter", "1",
		has(orga.postHTMX(t, smallAttendeesURL+"/"+gastID+"/status?status=orga", formValues("status", "paid")).Body, "1 Anmeldungen"))
	s.check(t, "… Adressen tragen den Filter", "1", has(orga.getHTMX(t, smallEventURL+"?status=paid&q=muster").Body, "/status?q=muster&amp;status=paid"))

	// ---------- Formular ----------
	s.testEventNameCharacters(t)
	s.testEventForm(t)
}
