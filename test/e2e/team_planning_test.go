//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// freeSeatsInTab liest die Zahl der freien Plätze im Tab der Schichtart (wie
// grep -A1 "tab=ID\"" | grep -o 'title="freie Plätze">[0-9]*' | head -1 in der Bash-Suite).
func freeSeatsInTab(page, shiftTypeID string) string {
	freeSeats := submatches(linesAfter(page, "tab="+shiftTypeID+`"`, 1), `title="freie Plätze">([0-9]*)`)
	if len(freeSeats) == 0 {
		return ""
	}
	return freeSeats[0]
}

// testTeamPlanning prüft die Teamplanung eines Events: Anwesenheitsfenster,
// Schichtarten und Schichten, Eintragen durch die Orga, die Tabs der
// Schichtarten, den Verlust des Status Orga und die Event-Seite für Teammitglieder.
func (s *suite) testTeamPlanning(t *testing.T) {
	anonymous := s.anonymous
	gast := s.gastClient
	orga := s.orgaClient
	if gast == nil || orga == nil || s.lisaID == "" || s.gastID == "" || s.smallEventID == "" {
		t.Fatalf("sitzungen, konten oder events fehlen – vorige bereiche fehlgeschlagen")
	}
	gastID, lisaID := s.gastID, s.lisaID
	teamEventID := s.createEvent(t, "Teamverwaltungsparty", "max_participants=10&max_tournament_tokens=10&min_age=0") // $TP
	if teamEventID == "" {
		t.Fatalf("event „Teamverwaltungsparty“ wurde nicht angelegt")
	}
	teamURL := "/management/events/" + teamEventID + "/team" // $TB
	s.chefID = s.queryText(t, "SELECT id FROM users WHERE email='chef@example.org'")
	chefID := s.chefID
	// shiftCapacities liefert die Personenzahlen der Schichten einer Schichtart nach Beginn ("2,2,4")
	shiftCapacities := func(shiftTypeID string) string {
		return s.queryText(t, "SELECT string_agg(capacity::text, ',' ORDER BY starts_at) FROM shifts WHERE shift_type_id=$1", shiftTypeID)
	}
	// Anwesenheitsfenster des Plans ±1 Tag ums Event, Blöcke à 2 Stunden
	presenceForm := "presence_starts_at=2030-08-09T18:00&presence_ends_at=2030-08-13T14:00&block_hours=2"

	// ---------- Plan anlegen ----------
	s.check(t, "Seite (Orga mit events.manage)", "200", orga.get(t, teamURL).code())
	s.check(t, "Teilnehmer: Seite verboten", "403", gast.get(t, teamURL).code())
	s.check(t, "Teilnehmer: Plan anlegen verboten", "403", gast.postHTMX(t, teamURL, curlForm(t, presenceForm)).code())
	s.check(t, "Event-Seite: Karte Teamplanung anlegen", "1",
		has(orga.get(t, "/management/events/"+teamEventID).Body, `href="/management/events/`+teamEventID+`/team">Teamplanung anlegen`))
	page := orga.get(t, teamURL).Body
	s.check(t, "ohne Plan: Fenster vorbelegt (Event ± 1 Tag)", "1|1|1",
		has(page, `value="2030-08-09T18:00"`)+"|"+has(page, `value="2030-08-13T14:00"`)+"|"+has(page, `<option value="2" selected>`))
	s.check(t, "ohne Plan: keine Schichten", "0", has(page, `id="teamplan-shifts"`))
	result := orga.postHTMX(t, teamURL, curlForm(t, "presence_starts_at=2030-08-09T18:00&presence_ends_at=2030-08-09T10:00&block_hours=2"))
	s.check(t, "Plan: Ende vor Beginn (HTMX 200)", "1|1", has(result.Body, "Ende muss nach dem Beginn")+"|"+boolText(result.Status == http.StatusOK))
	s.check(t, "Plan: länger als 14 Tage", "1",
		has(orga.postHTMX(t, teamURL, curlForm(t, "presence_starts_at=2030-08-01T00:00&presence_ends_at=2030-08-15T00:01&block_hours=2")).Body, "höchstens 14 Tage"))
	s.check(t, "Plan: ungültige Blocklänge", "1",
		has(orga.postHTMX(t, teamURL, curlForm(t, "presence_starts_at=2030-08-09T18:00&presence_ends_at=2030-08-13T14:00&block_hours=5")).Body, "Blocklänge von 1, 2, 3"))
	s.check(t, "Plan: Fehler ohne HTMX 422", "422", orga.post(t, teamURL, curlForm(t, "presence_starts_at=&presence_ends_at=&block_hours=2")).code())
	s.check(t, "Plan anlegen → Seite", teamURL, orga.postHTMX(t, teamURL, curlForm(t, presenceForm)).header("HX-Redirect"))
	s.check(t, "… gespeichert (UTC)", "2030-08-09 16:00:00+00|2",
		s.queryTextInUTC(t, "SELECT presence_starts_at||'|'||block_hours FROM team_plans WHERE event_id=$1", teamEventID))
	orga.postHTMX(t, teamURL, curlForm(t, "presence_starts_at=2030-08-09T18:00&presence_ends_at=2030-08-13T14:00&block_hours=4"))
	s.check(t, "Blocklänge ändern ohne Anwesenheit", "4", s.queryText(t, "SELECT block_hours FROM team_plans WHERE event_id=$1", teamEventID))
	orga.postHTMX(t, teamURL, curlForm(t, presenceForm))
	page = orga.get(t, teamURL).Body
	s.check(t, "mit Plan: Abschnitte", "1|1|1", has(page, "Anwesenheit des Teams")+"|"+has(page, `id="teamplan-shifts"`)+"|"+has(page, "Noch niemand im Team"))

	// ---------- Schichtarten ----------
	shiftTypeForm := "duration_hours=4&capacity=2&starts_at=2030-08-10T18:00&count=3" // $STBASE
	s.check(t, "Schichtart anlegen (Toast)", "1",
		countLines(orga.postHTMX(t, teamURL+"/shift-types", curlForm(t, "name=Theke&"+shiftTypeForm)).header("HX-Trigger"), "mit 3 Schichten angelegt"))
	barTypeID := s.queryText(t, "SELECT id FROM shift_types WHERE event_id=$1 AND name='Theke'", teamEventID) // $THEKE
	s.check(t, "… 3 Schichten erzeugt", "3", s.queryText(t, "SELECT count(*) FROM shifts WHERE shift_type_id=$1", barTypeID))
	s.check(t, "… lückenlos (UTC)", "2030-08-10 16:00:00+00|2030-08-11 00:00:00+00",
		s.queryTextInUTC(t, "SELECT min(starts_at)||'|'||max(starts_at) FROM shifts WHERE shift_type_id=$1", barTypeID))
	page = orga.postHTMX(t, teamURL+"/shift-types", curlForm(t, "name=Theke&"+shiftTypeForm)).Body
	s.check(t, "… liefert den Abschnitt", "1|0", has(page, `id="teamplan-shifts"`)+"|"+has(page, "<html"))
	s.check(t, "Name doppelt (Groß/klein egal)", "1",
		has(orga.postHTMX(t, teamURL+"/shift-types", curlForm(t, "name=THEKE&"+shiftTypeForm)).Body, "Eine Schichtart mit diesem Namen gibt es schon"))
	s.check(t, "Länge ungültig", "1",
		has(orga.postHTMX(t, teamURL+"/shift-types", curlForm(t, "name=X&duration_hours=30&capacity=2&starts_at=2030-08-10T18:00&count=3")).Body, "Länge von 0,25 bis 24 Stunden"))
	s.check(t, "Anzahl 101 beim Anlegen", "1|0",
		has(orga.postHTMX(t, teamURL+"/shift-types", curlForm(t, "name=Kurz&duration_hours=4&capacity=2&starts_at=2030-08-10T18:00&count=101")).Body, "Anzahl von 1 bis 100")+"|"+
			s.queryText(t, "SELECT count(*) FROM shift_types WHERE event_id=$1 AND name='Kurz'", teamEventID))
	s.check(t, "Schichtart: Fehler ohne HTMX 422", "422",
		orga.post(t, teamURL+"/shift-types", curlForm(t, "name=&duration_hours=4&capacity=2&starts_at=2030-08-10T18:00&count=3")).code())
	s.check(t, "Schichtart außerhalb des Fensters 409", "Schichten müssen im Anwesenheitsfenster liegen. 409",
		orga.postHTMX(t, teamURL+"/shift-types", curlForm(t, "name=Abbau&duration_hours=4&capacity=2&starts_at=2030-08-13T10:00&count=2")).bodyAndCode())
	s.check(t, "… nichts angelegt", "0", s.queryText(t, "SELECT count(*) FROM shift_types WHERE event_id=$1 AND name='Abbau'", teamEventID))
	s.check(t, "Teilnehmer: Schichtart anlegen verboten", "403", gast.postHTMX(t, teamURL+"/shift-types", curlForm(t, "name=Gast&"+shiftTypeForm)).code())

	// ---------- Einzelne Schichten ----------
	barShiftsURL := teamURL + "/shift-types/" + barTypeID + "/shifts"
	orga.postHTMX(t, barShiftsURL, curlForm(t, "starts_at=2030-08-11T06:00&duration_hours=4&capacity=4&count=1"))
	s.check(t, "Schicht hinzufügen mit capacity=4: neue 4, alte unverändert", "4|2,2,2,4",
		s.queryText(t, "SELECT count(*)||'|'||string_agg(capacity::text, ',' ORDER BY starts_at) FROM shifts WHERE shift_type_id=$1", barTypeID))
	s.check(t, "… Tab-Kopf gemischte Personenzahlen", "1", has(orga.get(t, teamURL+"?tab="+barTypeID).Body, `teamplan-type__meta">4 Std. · 2–4 Personen je Schicht`))
	s.check(t, "Spalte shifts.capacity NOT NULL", "NO",
		s.queryText(t, "SELECT is_nullable::text FROM information_schema.columns WHERE table_name='shifts' AND column_name='capacity'"))
	s.check(t, "Schichten hinzufügen ohne Personen: Formularfehler", "1",
		has(orga.postHTMX(t, barShiftsURL, curlForm(t, "starts_at=2030-08-11T10:00&duration_hours=4&count=1")).Body, "Personenzahl von 1 bis 50"))
	s.check(t, "Schicht hinzufügen außerhalb 409", "409", orga.postHTMX(t, barShiftsURL, curlForm(t, "starts_at=2030-08-13T12:00&duration_hours=4&capacity=2&count=1")).code())
	result = orga.postHTMX(t, barShiftsURL, curlForm(t, "starts_at=&duration_hours=4&capacity=2&count=1"))
	s.check(t, "Schichten hinzufügen ohne Beginn: Formularfehler", "1|200", has(result.Body, "Bitte den Beginn angeben.")+"|"+result.code())
	s.check(t, "Schichten hinzufügen: Fehler ohne HTMX 422", "422", orga.post(t, barShiftsURL, curlForm(t, "starts_at=&duration_hours=4&capacity=2&count=1")).code())

	// ---------- Mehrere Schichten nacheinander, gemischte Längen (eigene Schichtart, danach gelöscht) ----------
	result = orga.postHTMX(t, teamURL+"/shift-types", curlForm(t, "name=Mix&duration_hours=4&capacity=1&starts_at=2030-08-10T10:00&count=3"))
	mixTypeID := s.queryText(t, "SELECT id FROM shift_types WHERE event_id=$1 AND name='Mix'", teamEventID)
	mixShiftsURL := teamURL + "/shift-types/" + mixTypeID + "/shifts"
	s.check(t, "Anlegen count=3: Toast + nacheinander (UTC)",
		"1|2030-08-10 08:00:00+00-2030-08-10 12:00:00+00,2030-08-10 12:00:00+00-2030-08-10 16:00:00+00,2030-08-10 16:00:00+00-2030-08-10 20:00:00+00",
		countLines(result.header("HX-Trigger"), "mit 3 Schichten angelegt")+"|"+
			s.queryTextInUTC(t, "SELECT string_agg(starts_at||'-'||ends_at, ',' ORDER BY starts_at) FROM shifts WHERE shift_type_id=$1", mixTypeID))
	page = orga.get(t, teamURL+"?tab="+mixTypeID).Body
	s.check(t, "Hinzufügen: vorbelegt mit Ende der letzten + Vorschlägen", "1|1|1",
		has(page, `name="starts_at" type="datetime-local" required value="2030-08-10T22:00"`)+"|"+
			has(page, `id="shift-type-`+mixTypeID+`-duration" name="duration_hours" type="number" min="0.25" max="24" step="0.25" required value="4"`)+"|"+
			has(page, `id="shift-type-`+mixTypeID+`-batch-capacity" name="capacity" type="number" min="1" max="50" required value="1"`))
	result = orga.postHTMX(t, mixShiftsURL, curlForm(t, "starts_at=2030-08-10T22:00&duration_hours=6&capacity=1&count=2"))
	s.check(t, "Hinzufügen count=2, 6 Std. (Toast)", "1|2",
		countLines(result.header("HX-Trigger"), "2 Schichten hinzugef")+"|"+
			s.queryText(t, "SELECT count(*) FROM shifts WHERE shift_type_id=$1 AND ends_at - starts_at = interval '6 hours'", mixTypeID))
	s.check(t, "… Tab-Kopf gemischte Längen", "1", has(orga.get(t, teamURL+"?tab="+mixTypeID).Body, `teamplan-type__meta">4–6 Std.`))
	mixShiftCount := func() string { return s.queryText(t, "SELECT count(*) FROM shifts WHERE shift_type_id=$1", mixTypeID) }
	s.check(t, "Hinzufügen über Fensterende: 409, nichts angelegt", "409|5",
		orga.postHTMX(t, mixShiftsURL, curlForm(t, "starts_at=2030-08-13T06:00&duration_hours=4&capacity=1&count=3")).code()+"|"+mixShiftCount())
	s.check(t, "Hinzufügen count=0 / count=101: Fehler", "1|1|5",
		has(orga.postHTMX(t, mixShiftsURL, curlForm(t, "starts_at=2030-08-12T10:00&duration_hours=4&capacity=1&count=0")).Body, "Anzahl von 1 bis 100")+"|"+
			has(orga.postHTMX(t, mixShiftsURL, curlForm(t, "starts_at=2030-08-12T10:00&duration_hours=4&capacity=1&count=101")).Body, "Anzahl von 1 bis 100")+"|"+mixShiftCount())
	longShiftID := s.queryText(t, "SELECT id FROM shifts WHERE shift_type_id=$1 ORDER BY starts_at DESC LIMIT 1", mixTypeID)
	orga.postHTMX(t, teamURL+"/shifts/"+longShiftID, curlForm(t, "starts_at=2030-08-12T10:00&capacity=1"))
	s.check(t, "Verschieben behält 6 Std.", "2030-08-12 08:00:00+00|06:00:00",
		s.queryTextInUTC(t, "SELECT starts_at||'|'||(ends_at - starts_at) FROM shifts WHERE id=$1", longShiftID))
	orga.deleteHTMX(t, teamURL+"/shift-types/"+mixTypeID)
	lastBarShiftID := s.queryText(t, "SELECT id FROM shifts WHERE shift_type_id=$1 ORDER BY starts_at DESC LIMIT 1", barTypeID)
	lastBarShiftURL := teamURL + "/shifts/" + lastBarShiftID
	orga.postHTMX(t, lastBarShiftURL, curlForm(t, "starts_at=2030-08-11T08:00&capacity=3"))
	s.check(t, "Schicht ändern: Beginn + Personen 3", "2030-08-11 06:00:00+00|2030-08-11 10:00:00+00|3",
		s.queryTextInUTC(t, "SELECT starts_at||'|'||ends_at||'|'||capacity FROM shifts WHERE id=$1", lastBarShiftID))
	s.check(t, "Schicht ändern: Personen fehlen 422", "422|3",
		orga.postHTMX(t, lastBarShiftURL, curlForm(t, "starts_at=2030-08-11T08:00")).code()+"|"+s.queryText(t, "SELECT capacity FROM shifts WHERE id=$1", lastBarShiftID))
	s.check(t, "Schicht verschieben außerhalb 409", "409", orga.postHTMX(t, lastBarShiftURL, curlForm(t, "starts_at=2030-08-09T10:00&capacity=3")).code())
	result = orga.deleteHTMX(t, lastBarShiftURL)
	s.check(t, "Schicht löschen (Toast)", "1|3",
		countLines(result.header("HX-Trigger"), "Schicht gel")+"|"+s.queryText(t, "SELECT count(*) FROM shifts WHERE shift_type_id=$1", barTypeID))
	s.check(t, "Schicht eines anderen Events 404", "404",
		orga.deleteHTMX(t, "/management/events/"+s.smallEventID+"/team/shifts/"+s.queryText(t, "SELECT id FROM shifts WHERE shift_type_id=$1 LIMIT 1", barTypeID)).code())
	s.check(t, "unbekannte Schicht 404", "404", orga.deleteHTMX(t, teamURL+"/shifts/999999").code())
	s.check(t, "unbekannte Schichtart 404", "404", orga.postHTMX(t, teamURL+"/shift-types/999999", curlForm(t, "name=X&capacity=2")).code())

	// ---------- Fremde Objekte: Schichtart und Schicht eines anderen Events mit eigener Teamplanung ----------
	// Beide Events haben eine Teamplanung, die Adresse gehört also zu einem gültigen Plan –
	// abgelehnt wird allein, weil das Objekt zum anderen Event gehört (Prüfung im Store).
	foreignEventID := s.createEvent(t, "Fremdteamparty", "max_participants=10&max_tournament_tokens=10&min_age=0")
	requireID(t, "fremdes Event", foreignEventID)
	orga.postHTMX(t, "/management/events/"+foreignEventID+"/team", curlForm(t, presenceForm))
	orga.postHTMX(t, "/management/events/"+foreignEventID+"/team/shift-types", curlForm(t, "name=Fremd&duration_hours=2&capacity=2&starts_at=2030-08-10T18:00&count=1"))
	foreignTypeID := s.queryText(t, "SELECT id FROM shift_types WHERE event_id=$1 AND name='Fremd'", foreignEventID)
	requireID(t, "fremde Schichtart", foreignTypeID)
	foreignShiftID := s.queryText(t, "SELECT id FROM shifts WHERE shift_type_id=$1", foreignTypeID)
	requireID(t, "fremde Schicht", foreignShiftID)
	foreignState := func() string {
		return s.queryTextInUTC(t, `SELECT t.name||'|'||t.capacity||'|'||count(s.id)||'|'||min(s.starts_at)||'|'||min(s.capacity)||'|'||
			(SELECT count(*) FROM shift_assignments a JOIN shifts x ON x.id = a.shift_id WHERE x.shift_type_id = t.id)
			FROM shift_types t JOIN shifts s ON s.shift_type_id = t.id WHERE t.id=$1 GROUP BY t.id`, foreignTypeID)
	}
	foreignStateBefore := foreignState()
	foreignTypeURL := teamURL + "/shift-types/" + foreignTypeID
	foreignShiftURL := teamURL + "/shifts/" + foreignShiftID
	s.check(t, "fremde Schichtart: ändern, Schichten hinzufügen, löschen 404", "404|404|404",
		orga.postHTMX(t, foreignTypeURL, curlForm(t, "name=Gekapert&capacity=5&apply_to_shifts=true")).code()+"|"+
			orga.postHTMX(t, foreignTypeURL+"/shifts", curlForm(t, "starts_at=2030-08-10T20:00&duration_hours=2&capacity=2&count=1")).code()+"|"+
			orga.deleteHTMX(t, foreignTypeURL).code())
	s.check(t, "fremde Schicht: ändern, löschen, eintragen, austragen 404", "404|404|404|404",
		orga.postHTMX(t, foreignShiftURL, curlForm(t, "starts_at=2030-08-10T20:00&capacity=5")).code()+"|"+
			orga.deleteHTMX(t, foreignShiftURL).code()+"|"+
			orga.postHTMX(t, foreignShiftURL+"/assignments", formValues("user_id", lisaID)).code()+"|"+
			orga.deleteHTMX(t, foreignShiftURL+"/assignments/"+lisaID).code())
	s.check(t, "… fremde Schichtart und Schicht unverändert", foreignStateBefore, foreignState())
	s.check(t, "… Stand plausibel", "Fremd|2|1|2030-08-10 16:00:00+00|2|0", foreignStateBefore)

	// ---------- Eintragen ----------
	for _, memberID := range []string{gastID, lisaID, chefID} {
		orga.postHTMX(t, "/management/events/"+teamEventID+"/attendees", formValues("user_id", memberID, "status", "orga"))
	}
	firstBarShiftID := s.queryText(t, "SELECT id FROM shifts WHERE shift_type_id=$1 ORDER BY starts_at LIMIT 1", barTypeID) // $FIRST
	firstBarShiftURL := teamURL + "/shifts/" + firstBarShiftID
	s.check(t, "Mitglied ohne Anwesenheit 409", "„Gast Gustav“ ist in dieser Zeit nicht als anwesend eingetragen. 409",
		orga.postHTMX(t, firstBarShiftURL+"/assignments", formValues("user_id", gastID)).bodyAndCode())
	// Anwesenheit Sa 18:00 – So 06:00 (Ortszeit) für alle drei: 6 Blöcke à 2 Std.
	// IDs stammen aus der Datenbank (Zahlen), deshalb direkt im SQL wie in der Bash-Suite
	s.exec(t, fmt.Sprintf("INSERT INTO team_presence (event_id, user_id, block_start) SELECT %s, u, generate_series('2030-08-10 16:00+00'::timestamptz, '2030-08-11 02:00+00', '2 hours') FROM unnest(ARRAY[%s, %s, %s]) AS u",
		teamEventID, gastID, lisaID, chefID))
	s.check(t, "Mitglied mit Anwesenheit eintragen (Toast)", "1",
		countLines(orga.postHTMX(t, firstBarShiftURL+"/assignments", formValues("user_id", gastID)).header("HX-Trigger"), "eingetragen"))
	s.check(t, "… gespeichert", "1", s.queryText(t, "SELECT count(*) FROM shift_assignments WHERE shift_id=$1 AND user_id=$2", firstBarShiftID, gastID))
	orga.postHTMX(t, firstBarShiftURL+"/assignments", formValues("user_id", lisaID))
	s.check(t, "Schicht voll 409", "Die Schicht ist schon voll. 409", orga.postHTMX(t, firstBarShiftURL+"/assignments", formValues("user_id", chefID)).bodyAndCode())
	s.check(t, "Schicht: Personen unter Belegung 409, nichts geändert", "Die Schicht hat schon 2 Eingetragene. 409|2|2030-08-10 16:00:00+00",
		orga.postHTMX(t, firstBarShiftURL, curlForm(t, "starts_at=2030-08-10T20:00&capacity=1")).bodyAndCode()+"|"+
			s.queryTextInUTC(t, "SELECT capacity||'|'||starts_at FROM shifts WHERE id=$1", firstBarShiftID))
	// Eigene Personenzahl der Schicht zählt beim Eintragen, nicht die der Schichtart (2)
	secondBarShiftID := s.queryText(t, "SELECT id FROM shifts WHERE shift_type_id=$1 ORDER BY starts_at LIMIT 1 OFFSET 1", barTypeID)
	secondBarShiftURL := teamURL + "/shifts/" + secondBarShiftID
	orga.postHTMX(t, secondBarShiftURL, curlForm(t, "starts_at=2030-08-10T22:00&capacity=1"))
	orga.postHTMX(t, secondBarShiftURL+"/assignments", formValues("user_id", gastID))
	s.check(t, "Eintragen: voll nach Personenzahl der Schicht", "Die Schicht ist schon voll. 409|1",
		orga.postHTMX(t, secondBarShiftURL+"/assignments", formValues("user_id", chefID)).bodyAndCode()+"|"+
			s.queryText(t, "SELECT count(*) FROM shift_assignments WHERE shift_id=$1", secondBarShiftID))
	orga.deleteHTMX(t, secondBarShiftURL+"/assignments/"+gastID)
	orga.postHTMX(t, secondBarShiftURL, curlForm(t, "starts_at=2030-08-10T22:00&capacity=2"))
	page = orga.get(t, teamURL).Body
	s.check(t, "Tabelle: Belegung und Namen", "1|1", has(page, `teamplan-occupancy is-full">2 / 2`)+"|"+has(page, `aria-label="Lisa Muster austragen"`))
	s.check(t, "Raster: 3 anwesend", "1", has(page, `aria-label="3 anwesend"`))
	s.check(t, "Zeiträume je Mitglied", "1", has(page, "<dt>Lisa Muster</dt><dd>Sa 10.08., 18:00 – So 11.08., 06:00</dd>"))
	orga.postHTMX(t, teamURL+"/shift-types", curlForm(t, "name=Einlass&duration_hours=2&capacity=1&starts_at=2030-08-10T20:00&count=1"))
	entranceShiftID := s.queryText(t, "SELECT s.id FROM shifts s JOIN shift_types t ON t.id=s.shift_type_id WHERE t.event_id=$1 AND t.name='Einlass'", teamEventID) // $EINLASS

	// ---------- Tabs der Schichtarten (Einlass vor Theke, nach Name sortiert) ----------
	entranceTypeID := s.queryText(t, "SELECT id FROM shift_types WHERE event_id=$1 AND name='Einlass'", teamEventID)
	page = orga.get(t, teamURL).Body
	s.check(t, "Tabs: ohne tab erste Schichtart", "1|0|1|1|1",
		has(page, `<h3 class="teamplan-type__title">Einlass</h3>`)+"|"+has(page, `<h3 class="teamplan-type__title">Theke</h3>`)+"|"+
			has(page, `hx-get="/management/events/`+teamEventID+`/team/shifts?tab=`+barTypeID+`"`)+"|"+has(page, ">+ Schichtart</a>")+"|"+countLines(page, `aria-selected="true"`))
	page = orga.get(t, teamURL+"?tab="+barTypeID).Body
	s.check(t, "Tabs: ?tab=ID zeigt genau diese", "1|0|1|1",
		has(page, `<h3 class="teamplan-type__title">Theke</h3>`)+"|"+has(page, `<h3 class="teamplan-type__title">Einlass</h3>`)+"|"+
			has(page, `Einlass <span class="teamplan-tabs__count">1</span>`)+"|"+has(page, `Theke <span class="teamplan-tabs__count">3</span>`))
	page = orga.get(t, teamURL+"?tab=new").Body
	s.check(t, "Tabs: ?tab=new zeigt Anlege-Formular", "1|0", has(page, "Schichtart anlegen")+"|"+has(page, "teamplan-type__title"))
	page = orga.get(t, teamURL+"?tab=999999").Body
	s.check(t, "Tabs: unbekannte ID → erste", "1|0", has(page, `<h3 class="teamplan-type__title">Einlass</h3>`)+"|"+has(page, "Schichtart anlegen"))
	page = orga.getHTMX(t, teamURL+"/shifts?tab="+barTypeID).Body
	s.check(t, "Tabs: Fragment-Route (HTMX)", "1|0|1", has(page, `id="teamplan-shifts"`)+"|"+has(page, "<html")+"|"+has(page, `<h3 class="teamplan-type__title">Theke</h3>`))
	s.check(t, "Teilnehmer: Fragment-Route verboten", "403", gast.getHTMX(t, teamURL+"/shifts?tab="+barTypeID).code())
	result = orga.postHTMX(t, teamURL+"/shift-types", curlForm(t, "name=Abbau&duration_hours=2&capacity=1&starts_at=2030-08-11T00:00&count=1"))
	teardownTypeID := s.queryText(t, "SELECT id FROM shift_types WHERE event_id=$1 AND name='Abbau'", teamEventID)
	// Zeilenumbrüche entfernt wie tr -d '\n': aria-selected und href stehen evtl. auf zwei Zeilen
	s.check(t, "Tabs: anlegen → neuer Tab aktiv + HX-Push-Url", "1|1",
		hasRegexp(strings.ReplaceAll(result.Body, "\n", ""), regexp.QuoteMeta(`aria-selected="true"`)+` *`+regexp.QuoteMeta(`href="/management/events/`+teamEventID+`/team?tab=`+teardownTypeID+`#shifts"`))+"|"+
			countLines(result.header("HX-Push-Url"), "/team?tab="+teardownTypeID))
	s.check(t, "Tabs: Anlegefehler → Tab new", "1",
		countLines(orga.postHTMX(t, teamURL+"/shift-types", curlForm(t, "name=&duration_hours=2&capacity=1&starts_at=2030-08-11T00:00&count=1")).header("HX-Push-Url"), "/team?tab=new"))
	s.check(t, "Tabs: Schicht ändern → Tab der Schichtart", "1",
		countLines(orga.postHTMX(t, teamURL+"/shift-types/"+entranceTypeID+"/shifts", curlForm(t, "starts_at=2030-08-10T22:00&duration_hours=2&capacity=1&count=1")).header("HX-Push-Url"), "/team?tab="+entranceTypeID))
	s.check(t, "Tabs: ohne HTMX Redirect mit Tab", "/management/events/"+teamEventID+"/team?tab="+entranceTypeID+"#shifts",
		orga.post(t, teamURL+"/shift-types/"+entranceTypeID, curlForm(t, "name=Einlass&capacity=1")).header("Location"))
	s.check(t, "Tabs: löschen → erste Schichtart", "1",
		countLines(orga.deleteHTMX(t, teamURL+"/shift-types/"+teardownTypeID).header("HX-Push-Url"), "/team?tab="+entranceTypeID))
	newEntranceShiftID := s.queryText(t, "SELECT s.id FROM shifts s WHERE s.shift_type_id=$1 ORDER BY starts_at DESC LIMIT 1", entranceTypeID)
	orga.deleteHTMX(t, teamURL+"/shifts/"+newEntranceShiftID)
	// wie sed 's/.*Überschneidung … .* 409$/1 409/': bei passender Meldung "1 409", sonst die Antwort
	overlapResult := orga.postHTMX(t, teamURL+"/shifts/"+entranceShiftID+"/assignments", formValues("user_id", gastID)).bodyAndCode()
	if strings.Contains(overlapResult, "Überschneidung mit der Schicht „Theke“ (Sa 10.08., 18:00–22:00)") && strings.HasSuffix(overlapResult, " 409") {
		overlapResult = "1 409"
	}
	s.check(t, "Überschneidung 409", "1 409", overlapResult)
	s.check(t, "kein Teammitglied 409", "409",
		orga.postHTMX(t, teamURL+"/shifts/"+entranceShiftID+"/assignments", formValues("user_id", s.queryText(t, "SELECT id FROM users WHERE email='zoe@example.org'"))).code())
	barTypeCapacity := func() string { return s.queryText(t, "SELECT capacity FROM shift_types WHERE id=$1", barTypeID) }
	barTypeURL := teamURL + "/shift-types/" + barTypeID
	orga.postHTMX(t, barTypeURL, curlForm(t, "name=Theke&capacity=1"))
	s.check(t, "Schichtart: Vorschlag ohne Checkbox, Schichten unverändert", "1|2,2,2", barTypeCapacity()+"|"+shiftCapacities(barTypeID))
	s.check(t, "Schichtart: übernehmen unter Belegung 409, nichts geändert",
		"Die Schicht „Theke“ (Sa 10.08., 18:00–22:00) hat schon 2 Eingetragene – erst austragen, dann die Personenzahl verringern. 409|1|2,2,2",
		orga.postHTMX(t, barTypeURL, curlForm(t, "name=Theke&capacity=1&apply_to_shifts=on")).bodyAndCode()+"|"+barTypeCapacity()+"|"+shiftCapacities(barTypeID))
	orga.postHTMX(t, barTypeURL, curlForm(t, "name=Theke&capacity=5&apply_to_shifts=on"))
	s.check(t, "Schichtart: übernehmen auf alle Schichten", "5|5,5,5", barTypeCapacity()+"|"+shiftCapacities(barTypeID))
	s.check(t, "Personen: Eingabefehler am Formular", "1", has(orga.postHTMX(t, barTypeURL, curlForm(t, "name=Theke&capacity=0")).Body, "Personenzahl von 1 bis 50"))
	orga.postHTMX(t, barTypeURL, curlForm(t, "name=Bar&capacity=3"))
	s.check(t, "Schichtart umbenennen", "Bar|3", s.queryText(t, "SELECT name||'|'||capacity FROM shift_types WHERE id=$1", barTypeID))
	s.check(t, "Umbenennen auf vorhandenen Namen", "1", has(orga.postHTMX(t, barTypeURL, curlForm(t, "name=einlass&capacity=3")).Body, "Eine Schichtart mit diesem Namen gibt es schon"))
	s.check(t, "Verschieben: Eingetragene nicht anwesend 409", "409", orga.postHTMX(t, firstBarShiftURL, curlForm(t, "starts_at=2030-08-12T10:00&capacity=5")).code())
	result = orga.deleteHTMX(t, firstBarShiftURL+"/assignments/"+lisaID)
	s.check(t, "Austragen (Toast)", "1|1",
		countLines(result.header("HX-Trigger"), "ausgetragen")+"|"+s.queryText(t, "SELECT count(*) FROM shift_assignments WHERE shift_id=$1", firstBarShiftID))
	s.check(t, "Blocklänge mit Anwesenheit 409", "409",
		orga.postHTMX(t, teamURL, curlForm(t, "presence_starts_at=2030-08-09T18:00&presence_ends_at=2030-08-13T14:00&block_hours=4")).code())
	s.check(t, "Fenster zu klein 409", "409",
		orga.postHTMX(t, teamURL, curlForm(t, "presence_starts_at=2030-08-10T20:00&presence_ends_at=2030-08-13T14:00&block_hours=2")).code())
	s.check(t, "Event-Seite: Karte mit Kurzinfo", "1", has(orga.get(t, "/management/events/"+teamEventID).Body, "4 Schichten · 3 Teammitglieder"))

	// ---------- Status Orga verloren ----------
	gastStatusURL := "/management/events/" + teamEventID + "/attendees/" + gastID + "/status"
	s.check(t, "Orga → angemeldet (Toast)", "1",
		countLines(orga.postHTMX(t, gastStatusURL, formValues("status", "registered")).header("HX-Trigger"), "Anwesenheit und Schichten wurden entfernt"))
	s.check(t, "… Anwesenheit und Einträge weg", "0|0",
		s.queryText(t, "SELECT (SELECT count(*) FROM team_presence WHERE event_id=$1 AND user_id=$2)||'|'||(SELECT count(*) FROM shift_assignments WHERE event_id=$1 AND user_id=$2)", teamEventID, gastID))
	s.check(t, "… angemeldet → bezahlt ohne Zusatz", "0",
		countLines(orga.postHTMX(t, gastStatusURL, formValues("status", "paid")).header("HX-Trigger"), "Anwesenheit und Schichten"))
	lisaPresenceCount := func() string {
		return s.queryText(t, "SELECT count(*) FROM team_presence WHERE event_id=$1 AND user_id=$2", teamEventID, lisaID)
	}
	s.check(t, "… Lisa behält ihre Anwesenheit", "6", lisaPresenceCount())
	result = orga.deleteHTMX(t, barTypeURL)
	s.check(t, "Schichtart löschen (Toast)", "1|0",
		countLines(result.header("HX-Trigger"), "Schichtart gel")+"|"+s.queryText(t, "SELECT count(*) FROM shifts WHERE shift_type_id=$1", barTypeID))
	s.check(t, "Teilnehmer: Schichtart löschen verboten", "403", gast.deleteHTMX(t, barTypeURL).code())

	// ---------- Event-Seite für Teammitglieder ----------
	teamEventPageURL := "/events/" + teamEventID // $EB
	orga.postHTMX(t, gastStatusURL, formValues("status", "registered"))
	s.check(t, "Admin: Raster mit Datum im Tooltip", "1", has(orga.get(t, teamURL).Body, `title="Sa 10.08., 18:00–20:00: 2 anwesend"`))
	page = gast.get(t, teamEventPageURL).Body
	s.check(t, "Teilnehmer: Event-Seite ohne Teamplanung", "1|0|0|0",
		has(page, "event-card")+"|"+has(page, "Anwesenheit")+"|"+has(page, "Schichtplan")+"|"+has(page, "event-team"))
	s.check(t, "Anonym: Event-Seite ohne Teamplanung", "0", has(anonymous.get(t, teamEventPageURL).Body, "Schichtplan"))
	orga.postHTMX(t, teamURL+"/shift-types", curlForm(t, "name=Theke&duration_hours=2&capacity=2&starts_at=2030-08-11T04:00&count=2"))
	barTypeID = s.queryText(t, "SELECT id FROM shift_types WHERE event_id=$1 AND name='Theke'", teamEventID)
	firstNewBarShiftID := s.queryText(t, "SELECT id FROM shifts WHERE shift_type_id=$1 ORDER BY starts_at LIMIT 1", barTypeID)       // $T1
	secondNewBarShiftID := s.queryText(t, "SELECT id FROM shifts WHERE shift_type_id=$1 ORDER BY starts_at DESC LIMIT 1", barTypeID) // $T2
	firstAssignmentURL := teamEventPageURL + "/shifts/" + firstNewBarShiftID + "/assignment"
	presenceOn := "block_start=2030-08-10T16:00:00Z&is_present=true"
	s.check(t, "Teilnehmer: Routen 404", "404|404|404",
		gast.postHTMX(t, teamEventPageURL+"/presence", curlForm(t, presenceOn)).code()+"|"+gast.postHTMX(t, firstAssignmentURL, nil).code()+"|"+gast.deleteHTMX(t, firstAssignmentURL).code())
	s.check(t, "Anonym: Routen → Login", "303|303",
		anonymous.post(t, teamEventPageURL+"/presence", curlForm(t, presenceOn)).code()+"|"+anonymous.post(t, firstAssignmentURL, nil).code())
	s.check(t, "Event ohne Teamplanung: Routen 404", "404", orga.postHTMX(t, "/events/"+s.smallEventID+"/presence", curlForm(t, presenceOn)).code())
	page = orga.get(t, teamEventPageURL+"?tab="+barTypeID).Body
	s.check(t, "Orga: Teamplanung sichtbar", "1|1|1|1",
		has(page, "Meine Schichten")+"|"+has(page, "Noch keine Schicht.")+"|"+has(page, `<h2 class="card__title">Anwesenheit</h2>`)+"|"+has(page, "Schichtplan"))
	s.check(t, "Orga: eigene Blöcke angekreuzt", "6", countLines(page, `aria-pressed="true"`))
	orga.postHTMX(t, teamURL+"/shifts/"+secondNewBarShiftID, curlForm(t, "starts_at=2030-08-11T06:00&capacity=4"))
	s.check(t, "Orga: Event-Seite gemischte Personenzahlen", "1",
		has(orga.get(t, teamEventPageURL+"?tab="+barTypeID).Body, `teamplan-type__meta">2 Std. · 2–4 Personen je Schicht`))
	s.check(t, "Orga: Gründe im Schichtplan", "1", has(page, `<span class="teamplan-reason">nicht anwesend</span>`))
	result = orga.postHTMX(t, teamEventPageURL+"/presence", curlForm(t, "block_start=2030-08-10T14:00:00Z&is_present=true"))
	s.check(t, "Block ankreuzen (Fragment)", "1|0|1|7",
		has(result.Body, `id="event-team"`)+"|"+has(result.Body, "<html")+"|"+boolText(result.Status == http.StatusOK)+"|"+lisaPresenceCount())
	orga.postHTMX(t, teamEventPageURL+"/presence", curlForm(t, "block_start=2030-08-10T14:00:00Z&is_present=false"))
	s.check(t, "Block abwählen", "6", lisaPresenceCount())
	s.check(t, "kein Blockbeginn 404", "404", orga.postHTMX(t, teamEventPageURL+"/presence", curlForm(t, "block_start=2030-08-10T15:00:00Z&is_present=true")).code())
	s.check(t, "is_present ungültig 422", "422", orga.postHTMX(t, teamEventPageURL+"/presence", curlForm(t, "block_start=2030-08-10T14:00:00Z&is_present=vielleicht")).code())

	// ---------- „Ganzer Tag“ ----------
	// Fenster Fr 09.08. 18:00 – Di 13.08. 14:00 (Ortszeit), Blöcke à 2 Std.: am 09.08. 3 Blöcke,
	// am 12.08. 12. Lisa hat 10.08. und 11.08. je 3 Blöcke, der Chef dieselben 6.
	presenceDayURL := teamEventPageURL + "/presence/day"
	setDay := func(day, isPresent string) response {
		return orga.postHTMX(t, presenceDayURL, curlForm(t, "day="+day+"&is_present="+isPresent))
	}
	dayButton := func(page, day, isPressed string) string {
		return hasRegexp(strings.ReplaceAll(page, "\n", ""), `id="presence-day-`+day+`"[^>]*aria-pressed="`+isPressed+`"`)
	}
	chefPresenceCount := func() string {
		return s.queryText(t, "SELECT count(*) FROM team_presence WHERE event_id=$1 AND user_id=$2", teamEventID, chefID)
	}
	page = orga.get(t, teamEventPageURL).Body
	s.check(t, "Ganzer Tag: Knöpfe je Tag, nicht gedrückt", "1|1|1",
		dayButton(page, "2030-08-09", "false")+"|"+dayButton(page, "2030-08-12", "false")+"|"+dayButton(page, "2030-08-13", "false"))
	result = setDay("2030-08-12", "true")
	s.check(t, "Ganzer Tag ankreuzen (Fragment)", "1|0|200|18|1|1",
		has(result.Body, `id="event-team"`)+"|"+has(result.Body, "<html")+"|"+result.code()+"|"+lisaPresenceCount()+"|"+
			dayButton(result.Body, "2030-08-12", "true")+"|"+dayButton(result.Body, "2030-08-10", "false"))
	s.check(t, "Ganzer Tag doppelt ankreuzen ist harmlos", "200|18", setDay("2030-08-12", "true").code()+"|"+lisaPresenceCount())
	s.check(t, "Ganzer Tag leeren", "200|6", setDay("2030-08-12", "false").code()+"|"+lisaPresenceCount())
	s.check(t, "Ganzer Tag: kürzerer erster Tag", "9|6",
		func() string { setDay("2030-08-09", "true"); return lisaPresenceCount() }()+"|"+
			func() string { setDay("2030-08-09", "false"); return lisaPresenceCount() }())
	s.check(t, "Ganzer Tag leeren lässt die Häkchen anderer stehen", "200|3|6",
		setDay("2030-08-10", "false").code()+"|"+lisaPresenceCount()+"|"+chefPresenceCount())
	for _, blockStart := range []string{"2030-08-10T16:00:00Z", "2030-08-10T18:00:00Z", "2030-08-10T20:00:00Z"} {
		orga.postHTMX(t, teamEventPageURL+"/presence", curlForm(t, "block_start="+blockStart+"&is_present=true"))
	}
	s.check(t, "… einzeln wieder angekreuzt", "6", lisaPresenceCount())
	s.check(t, "Tag außerhalb des Fensters oder ungültig 404", "404|404|404|404|6",
		setDay("2030-08-08", "true").code()+"|"+setDay("2030-08-14", "false").code()+"|"+setDay("quatsch", "true").code()+"|"+
			setDay("", "true").code()+"|"+lisaPresenceCount())
	s.check(t, "Ganzer Tag: is_present ungültig 422", "422", setDay("2030-08-12", "vielleicht").code())
	s.check(t, "Ganzer Tag: Teilnehmer 404, Anonym → Login, ohne Teamplanung 404", "404|303|404",
		gast.postHTMX(t, presenceDayURL, curlForm(t, "day=2030-08-12&is_present=true")).code()+"|"+
			anonymous.post(t, presenceDayURL, curlForm(t, "day=2030-08-12&is_present=true")).code()+"|"+
			orga.postHTMX(t, "/events/"+s.smallEventID+"/presence/day", curlForm(t, "day=2030-08-12&is_present=true")).code())

	s.check(t, "Eintragen ohne Anwesenheit 409", "Du bist in dieser Zeit nicht als anwesend eingetragen. 409",
		orga.postHTMX(t, teamEventPageURL+"/shifts/"+secondNewBarShiftID+"/assignment", nil).bodyAndCode())
	result = orga.postHTMX(t, firstAssignmentURL, nil)
	lisaAssignmentCount := func() string {
		return s.queryText(t, "SELECT count(*) FROM shift_assignments WHERE shift_id=$1 AND user_id=$2", firstNewBarShiftID, lisaID)
	}
	s.check(t, "Eintragen mit Anwesenheit (Toast)", "1|1", countLines(result.header("HX-Trigger"), "Du bist eingetragen")+"|"+lisaAssignmentCount())
	page = orga.get(t, teamEventPageURL).Body
	s.check(t, "… unter Meine Schichten", "1|1", has(page, `teamplan-my-shift__name">Theke`)+"|"+has(page, `teamplan-my-shift__time">So 11.08., 04:00–06:00`))
	s.check(t, "Block mit Schicht abwählen 409", "Erst aus diesen Schichten austragen: „Theke“ (So 11.08., 04:00–06:00). 409",
		orga.postHTMX(t, teamEventPageURL+"/presence", curlForm(t, "block_start=2030-08-11T02:00:00Z&is_present=false")).bodyAndCode())
	s.check(t, "Ganzer Tag mit eigener Schicht leeren 409, alle Häkchen bleiben",
		"Erst aus diesen Schichten austragen: „Theke“ (So 11.08., 04:00–06:00). 409|6",
		setDay("2030-08-11", "false").bodyAndCode()+"|"+lisaPresenceCount())
	orga.postHTMX(t, teamURL+"/shift-types", curlForm(t, "name=Kasse&duration_hours=2&capacity=2&starts_at=2030-08-11T04:00&count=1"))
	cashShiftID := s.queryText(t, "SELECT s.id FROM shifts s JOIN shift_types t ON t.id=s.shift_type_id WHERE t.event_id=$1 AND t.name='Kasse'", teamEventID)
	cashTypeID := s.queryText(t, "SELECT id FROM shift_types WHERE event_id=$1 AND name='Kasse'", teamEventID)
	cashAssignmentURL := teamEventPageURL + "/shifts/" + cashShiftID + "/assignment"
	s.check(t, "Überschneidung 409", "Überschneidung mit deiner Schicht „Theke“ (So 11.08., 04:00–06:00). 409", orga.postHTMX(t, cashAssignmentURL, nil).bodyAndCode())
	s.check(t, "… Grund im Schichtplan", "1", has(orga.get(t, teamEventPageURL+"?tab="+cashTypeID).Body, `<span class="teamplan-reason">Überschneidung</span>`))
	orga.postHTMX(t, teamURL+"/shifts/"+entranceShiftID+"/assignments", formValues("user_id", chefID))
	s.check(t, "Schicht voll 409", "Die Schicht ist schon voll. 409", orga.postHTMX(t, teamEventPageURL+"/shifts/"+entranceShiftID+"/assignment", nil).bodyAndCode())
	s.check(t, "… Grund voll", "1", has(orga.get(t, teamEventPageURL).Body, `<span class="teamplan-reason">voll</span>`))
	s.check(t, "unbekannte Schicht 404", "404", orga.postHTMX(t, teamEventPageURL+"/shifts/999999/assignment", nil).code())
	foreignAssignmentURL := teamEventPageURL + "/shifts/" + foreignShiftID + "/assignment"
	s.check(t, "Schicht eines anderen Events: eintragen, austragen 404", "404|404",
		orga.postHTMX(t, foreignAssignmentURL, nil).code()+"|"+orga.deleteHTMX(t, foreignAssignmentURL).code())
	s.check(t, "… fremde Schicht unverändert", foreignStateBefore, foreignState())
	result = orga.deleteHTMX(t, firstAssignmentURL)
	s.check(t, "Austragen (Toast)", "1|0", countLines(result.header("HX-Trigger"), "Du bist ausgetragen")+"|"+lisaAssignmentCount())
	orga.postHTMX(t, firstAssignmentURL, nil)
	s.exec(t, "UPDATE shifts SET starts_at = now() - interval '1 hour' WHERE id=$1", firstNewBarShiftID)
	s.check(t, "Begonnene Schicht austragen 409", "Die Schicht hat schon begonnen. 409", orga.deleteHTMX(t, firstAssignmentURL).bodyAndCode())
	s.check(t, "… Meine Schichten: begonnen", "1", has(orga.get(t, teamEventPageURL).Body, `<span class="teamplan-reason">begonnen</span>`))

	// ---------- Schichtplan-Tabs auf der Event-Seite ----------
	entranceTypeOfShiftID := s.queryText(t, "SELECT shift_type_id FROM shifts WHERE id=$1", entranceShiftID) // $EINLASSTYP
	page = orga.get(t, teamEventPageURL).Body
	s.check(t, "Tabs: alle Schichtarten", "3|1|1|1",
		countLines(page, `class="teamplan-tabs__tab"`)+"|"+has(page, `href="/events/`+teamEventID+`?tab=`+barTypeID+`"`)+"|"+
			has(page, `hx-get="/events/`+teamEventID+`/team/shifts?tab=`+cashTypeID+`"`)+"|"+has(page, `title="freie Plätze"`))
	s.check(t, "Tabs: ohne tab erste Schichtart aktiv", "1|0",
		has(linesAfter(page, `aria-selected="true"`, 1), "tab="+entranceTypeOfShiftID+`"`)+"|"+has(page, `<h3 class="teamplan-type__title">Theke`))
	page = orga.get(t, teamEventPageURL+"?tab="+cashTypeID).Body
	s.check(t, "Tabs: ?tab= zeigt genau diese Schichtart", "1|1|0|1",
		has(linesAfter(page, `aria-selected="true"`, 1), "tab="+cashTypeID+`"`)+"|"+has(page, `<h3 class="teamplan-type__title">Kasse`)+"|"+
			has(page, `<h3 class="teamplan-type__title">Theke`)+"|"+has(page, "presence?tab="+cashTypeID))
	result = orga.getHTMX(t, teamEventPageURL+"/team/shifts?tab="+barTypeID)
	s.check(t, "Tabs: Fragment nur die Karte", "1|0|0|1|1",
		has(result.Body, `id="event-team-shifts"`)+"|"+has(result.Body, "<html")+"|"+has(result.Body, "Meine Schichten")+"|"+
			has(result.Body, `<h3 class="teamplan-type__title">Theke`)+"|"+boolText(result.Status == http.StatusOK))
	s.check(t, "Tabs: Teilnehmer 404, Anonym → Login", "404|303",
		gast.getHTMX(t, teamEventPageURL+"/team/shifts?tab="+barTypeID).code()+"|"+anonymous.get(t, teamEventPageURL+"/team/shifts?tab="+barTypeID).code())
	s.check(t, "Tabs: ohne Teamplanung 404", "404", orga.getHTMX(t, "/events/"+s.smallEventID+"/team/shifts").code())
	freeSeatsBefore := freeSeatsInTab(orga.get(t, teamEventPageURL+"?tab="+cashTypeID).Body, cashTypeID) // $FREI
	// begonnene Theke-Schicht ganz in die Vergangenheit legen, damit sie sich nicht mit der Kasse überschneidet
	s.exec(t, "UPDATE shifts SET starts_at = now() - interval '2 hours', ends_at = now() - interval '1 hour' WHERE id=$1", firstNewBarShiftID)
	result = orga.postHTMX(t, cashAssignmentURL, nil)
	s.check(t, "Tabs: Eintragen zweite Schichtart → deren Tab + HX-Replace-Url", "1|1|1",
		has(result.header("HX-Replace-Url"), "/events/"+teamEventID+"?tab="+cashTypeID)+"|"+
			has(linesAfter(result.Body, `aria-selected="true"`, 1), "tab="+cashTypeID+`"`)+"|"+has(result.Body, `id="event-team"`))
	freeSeatsAfter := freeSeatsInTab(result.Body, cashTypeID) // $FREI2
	// Wie $((FREI-1)) in Bash: eine fehlende Zahl gilt als 0
	freeSeatsBeforeNumber, _ := strconv.Atoi(freeSeatsBefore)
	s.check(t, "Tabs: freie Plätze nach Eintrag um 1 kleiner", strconv.Itoa(freeSeatsBeforeNumber-1), freeSeatsAfter)
	result = orga.postHTMX(t, teamEventPageURL+"/presence?tab="+barTypeID, curlForm(t, "block_start=2030-08-10T14:00:00Z&is_present=true"))
	s.check(t, "Tabs: Anwesenheit umschalten behält Tab", "1|1",
		has(linesAfter(result.Body, `aria-selected="true"`, 1), "tab="+barTypeID+`"`)+"|"+has(result.header("HX-Replace-Url"), "/events/"+teamEventID+"?tab="+barTypeID))
	// Das Raster und die Kachel behalten ihre id (Scroll-Position und Fokus), und es entsteht kein Verlaufseintrag
	// (2030-08-10T14:00:00Z = 1912600800)
	s.check(t, "Anwesenheit umschalten: Fragment mit stabilen ids, kein HX-Push-Url", "1|1|1|",
		has(result.Body, `id="teamplan-presence-grid" data-keep-scroll`)+"|"+has(result.Body, `id="presence-1912600800"`)+"|"+
			has(result.header("HX-Replace-Url"), "/events/"+teamEventID)+"|"+result.header("HX-Push-Url"))
	page = orga.get(t, teamEventPageURL).Body
	s.check(t, "Event-Seite: Raster und Kacheln mit stabilen ids", "1|1|1",
		has(page, `id="teamplan-presence-grid" data-keep-scroll`)+"|"+has(page, `id="presence-1912600800"`)+"|"+has(page, `id="presence-`))
	s.check(t, "Tabs: ohne HTMX Redirect mit tab", "303 /events/"+teamEventID+"?tab="+cashTypeID,
		orga.send(t, http.MethodDelete, cashAssignmentURL, nil, false).codeAndRedirect())

	// Hebt sich die Orga selbst ab, verschwindet die Teamplanung – deshalb lädt HTMX die ganze Seite neu
	result = orga.deleteHTMX(t, teamEventPageURL+"/attendance")
	s.check(t, "Orga meldet sich selbst ab: HX-Refresh", "1|0",
		countLines(strings.ToLower(result.headerText()), "hx-refresh: true")+"|"+
			s.queryText(t, "SELECT count(*) FROM event_attendees WHERE event_id=$1 AND user_id=$2", teamEventID, lisaID))

	// ---------- Obergrenzen je Event (am fremden Event, auf das oben nichts mehr zugreift) ----------
	// Bis knapp unter die Grenze per SQL auffüllen, dann über die Oberfläche einen Schritt zu weit gehen.
	foreignTeamURL := "/management/events/" + foreignEventID + "/team"
	foreignShiftTypeCount := func() string {
		return s.queryText(t, "SELECT count(*) FROM shift_types WHERE event_id=$1", foreignEventID)
	}
	foreignShiftCount := func() string {
		return s.queryText(t, "SELECT count(*) FROM shifts JOIN shift_types ON shift_types.id = shifts.shift_type_id WHERE shift_types.event_id=$1", foreignEventID)
	}
	s.exec(t, "INSERT INTO shift_types (event_id, name, duration_minutes, capacity) SELECT $1, 'Füller '||n, 120, 1 FROM generate_series(1, 49) n", foreignEventID)
	s.check(t, "Grenze Schichtarten: 51. Schichtart 409, nicht angelegt", "Ein Event hat höchstens 50 Schichtarten. 409|50",
		orga.postHTMX(t, foreignTeamURL+"/shift-types", curlForm(t, "name=Zuviel&duration_hours=2&capacity=1&starts_at=2030-08-10T20:00&count=1")).bodyAndCode()+"|"+foreignShiftTypeCount())
	s.exec(t, "DELETE FROM shift_types WHERE event_id=$1 AND name LIKE 'Füller %'", foreignEventID)
	foreignTypeShiftsURL := foreignTeamURL + "/shift-types/" + foreignTypeID + "/shifts"
	s.exec(t, `INSERT INTO shifts (shift_type_id, starts_at, ends_at, capacity)
		SELECT $1, timestamptz '2030-08-10 16:00+00', timestamptz '2030-08-10 18:00+00', 1 FROM generate_series(1, 1998)`, foreignTypeID)
	s.check(t, "Grenze Schichten: 2000. Schicht hinzufügen geht", "200|2000",
		orga.postHTMX(t, foreignTypeShiftsURL, curlForm(t, "starts_at=2030-08-10T20:00&duration_hours=2&capacity=1&count=1")).code()+"|"+foreignShiftCount())
	s.check(t, "Grenze Schichten: 2001. Schicht 409, nichts angelegt", "Ein Event hat höchstens 2000 Schichten. 409|2000",
		orga.postHTMX(t, foreignTypeShiftsURL, curlForm(t, "starts_at=2030-08-10T22:00&duration_hours=2&capacity=1&count=1")).bodyAndCode()+"|"+foreignShiftCount())
	s.check(t, "Grenze Schichten: neue Schichtart mit Schichten 409", "Ein Event hat höchstens 2000 Schichten. 409|1",
		orga.postHTMX(t, foreignTeamURL+"/shift-types", curlForm(t, "name=Zuviel&duration_hours=2&capacity=1&starts_at=2030-08-10T20:00&count=1")).bodyAndCode()+"|"+foreignShiftTypeCount())

	s.testLeavingTeam(t)
	s.testShiftMoveOverlap(t)
	s.testShiftTypeCharacters(t)
	s.testTeamPlanSubmitLocked(t)
}

// testLeavingTeam prüft, was mit Anwesenheit und Hinweis geschieht, wenn die Orga einer Person über „Teilnehmer
// anmelden“ einen anderen Status gibt, und dass übrig gebliebene Einträge beim nächsten Statuswechsel verschwinden.
func (s *suite) testLeavingTeam(t *testing.T) {
	orga := s.orgaClient
	eventID := s.createEvent(t, "Teamwechselparty", "max_participants=10&max_tournament_tokens=10&min_age=0")
	requireID(t, "event „Teamwechselparty“", eventID)
	orga.postHTMX(t, "/management/events/"+eventID+"/team", curlForm(t, "presence_starts_at=2030-08-09T18:00&presence_ends_at=2030-08-13T14:00&block_hours=2"))
	// setStatus meldet Gast Gustav mit dem Status an (oder ändert ihn) und liefert, ob der Hinweis auf das Team erscheint
	setStatus := func(status string) string {
		result := orga.postHTMX(t, "/management/events/"+eventID+"/attendees", formValues("user_id", s.gastID, "status", status))
		return result.code() + "|" + countLines(result.header("HX-Trigger"), "Anwesenheit und Schichten wurden entfernt")
	}
	addBlock := func() {
		s.exec(t, "INSERT INTO team_presence (event_id, user_id, block_start) VALUES ($1, $2, '2030-08-10 16:00+00')", eventID, s.gastID)
	}
	blockCount := func() string {
		return s.queryText(t, "SELECT count(*) FROM team_presence WHERE event_id=$1 AND user_id=$2", eventID, s.gastID)
	}
	s.check(t, "Neu als Orga anmelden: kein Hinweis", "200|0", setStatus("orga"))
	addBlock()
	s.check(t, "Orga → Orga: Anwesenheit bleibt, kein Hinweis", "200|0|1", setStatus("orga")+"|"+blockCount())
	s.check(t, "Orga → angemeldet über „Teilnehmer anmelden“: Anwesenheit weg, mit Hinweis", "200|1|0", setStatus("registered")+"|"+blockCount())
	addBlock()
	s.check(t, "Übrig gebliebene Anwesenheit ohne Status Orga geht beim nächsten Wechsel, ohne Hinweis", "200|0|0", setStatus("paid")+"|"+blockCount())
	orga.deleteHTMX(t, "/management/events/"+eventID)
}

// testShiftMoveOverlap verschiebt eine Schicht, deren Eingetragener noch in einer zweiten steht: auf deren Zeit geht es
// nicht, direkt davor schon, ebenso um weniger als die eigene Länge. Nur die Personenzahl zu ändern geht auch bei einer
// Überschneidung, die es schon gibt. Sind mehrere Eingetragene verplant, nennt die Meldung die Person mit der kleinsten ID.
func (s *suite) testShiftMoveOverlap(t *testing.T) {
	orga := s.orgaClient
	eventID := s.createEvent(t, "Schichttauschparty", "max_participants=10&max_tournament_tokens=10&min_age=0")
	requireID(t, "event „Schichttauschparty“", eventID)
	teamURL := "/management/events/" + eventID + "/team"
	orga.postHTMX(t, teamURL, curlForm(t, "presence_starts_at=2030-08-09T18:00&presence_ends_at=2030-08-13T14:00&block_hours=2"))
	orga.postHTMX(t, "/management/events/"+eventID+"/attendees", formValues("user_id", s.gastID, "status", "orga"))
	s.exec(t, `INSERT INTO team_presence (event_id, user_id, block_start)
		SELECT $1, $2, generate_series(timestamptz '2030-08-10 06:00+00', '2030-08-10 20:00+00', '2 hours')`, eventID, s.gastID)
	// createShift legt eine Schichtart mit einer Schicht von 2 Stunden an, trägt Gast Gustav ein und liefert die Schicht
	createShift := func(typeName, startsAt string) string {
		orga.postHTMX(t, teamURL+"/shift-types", formValues("name", typeName, "duration_hours", "2", "capacity", "2", "starts_at", startsAt, "count", "1"))
		shiftID := s.queryText(t, "SELECT shifts.id FROM shifts JOIN shift_types ON shift_types.id = shift_type_id WHERE event_id=$1 AND name=$2", eventID, typeName)
		requireID(t, "schicht "+typeName, shiftID)
		s.check(t, "Gast Gustav bei „"+typeName+"“ eintragen", "200", orga.postHTMX(t, teamURL+"/shifts/"+shiftID+"/assignments", formValues("user_id", s.gastID)).code())
		return shiftID
	}
	movedShiftID := createShift("Theke", "2030-08-10T14:00")
	createShift("Einlass", "2030-08-10T18:00")
	move := func(startsAt, capacity string) string {
		result := orga.postHTMX(t, teamURL+"/shifts/"+movedShiftID, formValues("starts_at", startsAt, "capacity", capacity))
		if result.Status == http.StatusOK {
			return result.code()
		}
		return result.bodyAndCode()
	}
	stored := func() string {
		return s.queryTextInUTC(t, "SELECT starts_at||'|'||capacity FROM shifts WHERE id=$1", movedShiftID)
	}
	s.check(t, "Verschieben auf die Zeit der zweiten Schicht: 409 mit Person und Schicht, nichts geändert",
		"Überschneidung mit der Schicht „Einlass“ (Sa 10.08., 18:00–20:00), in der „Gast Gustav“ schon eingetragen ist. 409|2030-08-10 12:00:00+00|2",
		move("2030-08-10T18:00", "3")+"|"+stored())
	s.check(t, "Verschieben direkt vor die zweite Schicht geht", "200|2030-08-10 14:00:00+00|2", move("2030-08-10T16:00", "2")+"|"+stored())
	s.check(t, "Verschieben um weniger als die Länge: Die eigene alte Zeit zählt nicht", "200|2030-08-10 13:00:00+00|2", move("2030-08-10T15:00", "2")+"|"+stored())
	s.exec(t, "UPDATE shifts SET starts_at = '2030-08-10 16:00+00', ends_at = '2030-08-10 18:00+00' WHERE id=$1", movedShiftID)
	s.check(t, "Überschneidung gibt es schon: Personenzahl ändern geht", "200|2030-08-10 16:00:00+00|4", move("2030-08-10T18:00", "4")+"|"+stored())
	s.check(t, "… und Verschieben auf eine freie Zeit auch", "200|2030-08-10 18:00:00+00|4", move("2030-08-10T20:00", "4")+"|"+stored())

	// Ein zweites Mitglied steht in beiden Schichten: später angelegt als Gast Gustav, nach dem Nickname aber vor ihm
	secondMemberID := s.lockUser(t, "AntonAushilfe")
	s.exec(t, "INSERT INTO event_attendees (event_id, user_id, status) VALUES ($1, $2, 'orga')", eventID, secondMemberID)
	s.exec(t, "INSERT INTO team_presence (event_id, user_id, block_start) SELECT event_id, $2, block_start FROM team_presence WHERE event_id=$1 AND user_id=$3", eventID, secondMemberID, s.gastID)
	s.exec(t, "INSERT INTO shift_assignments (shift_id, event_id, user_id) SELECT shift_id, event_id, $2 FROM shift_assignments WHERE event_id=$1 AND user_id=$3", eventID, secondMemberID, s.gastID)
	s.check(t, "Zwei Eingetragene sind schon verplant: Die Meldung nennt die Person mit der kleineren ID",
		"Überschneidung mit der Schicht „Einlass“ (Sa 10.08., 18:00–20:00), in der „Gast Gustav“ schon eingetragen ist. 409|2030-08-10 18:00:00+00|4",
		move("2030-08-10T18:00", "4")+"|"+stored())
	orga.deleteHTMX(t, "/management/events/"+eventID)
	s.exec(t, "DELETE FROM users WHERE id=$1", secondMemberID)
}

// testShiftTypeCharacters prüft ungültige Zeichen im Namen einer Schichtart, beim Anlegen und beim Ändern.
func (s *suite) testShiftTypeCharacters(t *testing.T) {
	orga := s.orgaClient
	eventID := s.createEvent(t, "Zeichenparty", "max_participants=10&max_tournament_tokens=10&min_age=0")
	requireID(t, "event „Zeichenparty“", eventID)
	teamURL := "/management/events/" + eventID + "/team"
	orga.postHTMX(t, teamURL, curlForm(t, "presence_starts_at=2030-08-09T18:00&presence_ends_at=2030-08-13T14:00&block_hours=2"))
	shiftForm := formValues("duration_hours", "2", "capacity", "2", "starts_at", "2030-08-10T18:00", "count", "1")
	shiftTypeNames := func() string {
		return s.queryText(t, "SELECT string_agg(name, ',' ORDER BY id) FROM shift_types WHERE event_id=$1", eventID)
	}
	orga.postHTMX(t, teamURL+"/shift-types", withValues(shiftForm, "name", "Theke"))
	s.checkInvalidCharacters(t, orga, teamURL+"/shift-types", "name", "", shiftForm)
	typeID := s.queryText(t, "SELECT id FROM shift_types WHERE event_id=$1 AND name='Theke'", eventID)
	s.checkInvalidCharacters(t, orga, teamURL+"/shift-types/"+typeID, "name", "", shiftForm)
	s.check(t, "… nichts angelegt, nichts geändert", "Theke", shiftTypeNames())
	orga.deleteHTMX(t, "/management/events/"+eventID)
}

// testTeamPlanSubmitLocked prüft die Sperre gegen doppeltes Absenden an allen Formularen der Teamplanung in der Verwaltung.
func (s *suite) testTeamPlanSubmitLocked(t *testing.T) {
	orga := s.orgaClient
	eventID := s.createEvent(t, "Doppelklickparty", "max_participants=10&max_tournament_tokens=10&min_age=0")
	requireID(t, "event „Doppelklickparty“", eventID)
	teamURL := "/management/events/" + eventID + "/team"
	s.checkSubmitLocked(t, "Teamplanung anlegen", `id="teamplan-plan-form"`, orga.get(t, teamURL).Body)
	orga.postHTMX(t, teamURL, curlForm(t, "presence_starts_at=2030-08-09T18:00&presence_ends_at=2030-08-13T14:00&block_hours=2"))
	orga.postHTMX(t, "/management/events/"+eventID+"/attendees", formValues("user_id", s.gastID, "status", "orga"))
	s.checkSubmitLocked(t, "Schichtart anlegen", `action="`+teamURL+`/shift-types" method`, orga.get(t, teamURL).Body)
	orga.postHTMX(t, teamURL+"/shift-types", curlForm(t, "name=Theke&duration_hours=2&capacity=2&starts_at=2030-08-10T18:00&count=1"))
	typeURL := teamURL + "/shift-types/" + s.queryText(t, "SELECT id FROM shift_types WHERE event_id=$1", eventID)
	shiftURL := teamURL + "/shifts/" + s.queryText(t, "SELECT shifts.id FROM shifts JOIN shift_types ON shift_types.id = shift_type_id WHERE event_id=$1", eventID)
	page := orga.get(t, teamURL).Body
	s.checkSubmitLocked(t, "Anwesenheitsfenster ändern", `id="teamplan-plan-form"`, page)
	s.checkSubmitLocked(t, "Schichtart ändern", `action="`+typeURL+`" method`, page)
	s.checkSubmitLocked(t, "Schichten hinzufügen", `action="`+typeURL+`/shifts" method`, page)
	s.checkSubmitLocked(t, "Schicht ändern", `action="`+shiftURL+`" method`, page)
	s.checkSubmitLocked(t, "Mitglied eintragen", `action="`+shiftURL+`/assignments" method`, page)
	orga.deleteHTMX(t, "/management/events/"+eventID)
}
