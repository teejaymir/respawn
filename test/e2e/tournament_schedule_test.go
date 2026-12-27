//go:build e2e

package e2e

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// testTournamentSchedule prüft die Karte „Zeitplan“ eines Turniers (Issue 130) in einem
// eigenen Event „Zeitplanparty“ (10.–12.8.2030): Rundenzeit und Umbauzeit ändern die
// Startzeiten in der Karte und in der Vorschau der Setzliste, eine Pause schiebt die
// folgende Runde auf ihr Ende, Feldfehler (außerhalb des Events, Überlappung, 11. Pause,
// Ende vor Beginn, Rundenzeit 4/601, Umbau 121), Entfernen, XSS im Pausennamen, die
// Gegenproben jeder Route (ohne Login, ohne Recht, fremde Pause, fremdes Event, nach dem
// Start, Highscore) und die nur lesende Karte im laufenden Turnier. Im Status „ausgelost“
// (Teil 6): Rundenzeit, Umbauzeit und Pausen berechnen alle Zeitfenster neu, Rundenzeiten
// einzeln setzen (Fehler, Idempotenz, Gegenproben der Route).
func (s *suite) testTournamentSchedule(t *testing.T) {
	anonymous, gast, orga := s.anonymous, s.gastClient, s.orgaClient

	// ---------- Vorlagen, Spieler, Event, Turniere ----------
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=ZeitplanKO&rules=fair&team_size=1&round_minutes=30&format=single_elimination"))
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=ZeitplanHighscore&rules=fair&team_size=1&round_minutes=30&format=highscore&score_kind=points&submission_minutes=90"))
	players, eventID := s.registerPaidPlayers(t, "Zeitplaner", "zeitplaner", 8, "Zeitplanparty")
	tournamentsURL := managementTournamentsURL(eventID)
	cupID := s.createTournament(t, eventID, s.templateVersionID(t, "ZeitplanKO"), "Zeitplan Cup", "2030-08-11T12:00", "8", "0")
	otherCupID := s.createTournament(t, eventID, s.templateVersionID(t, "ZeitplanKO"), "Zeitplan Nebencup", "2030-08-11T12:00", "8", "0")
	runningCupID := s.createTournament(t, eventID, s.templateVersionID(t, "ZeitplanKO"), "Zeitplan Lauf", "2030-08-11T12:00", "8", "0")
	highscoreCupID := s.createTournament(t, eventID, s.templateVersionID(t, "ZeitplanHighscore"), "Zeitplan Highscore", "2030-08-11T12:00", "8", "0")
	cupURL := tournamentsURL + "/" + cupID
	scheduleURL := cupURL + "/schedule"

	// Spieler 1–6 im Cup (6 Teams → Baum für 8: Viertelfinale, Halbfinale, Finale), 7–8 im Lauf-Turnier
	var teams []string
	for i := 0; i <= 5; i++ {
		teams = append(teams, s.addSoloTeam(t, cupID, eventID, players[i], "0"))
	}
	s.addSoloTeam(t, runningCupID, eventID, players[6], "0")
	s.addSoloTeam(t, runningCupID, eventID, players[7], "0")
	// breakCount zählt die Pausen eines Turniers, logCount die Protokolleinträge einer Aktion
	breakCount := func(tournamentID string) string {
		return s.queryText(t, "SELECT count(*) FROM tournament_breaks WHERE tournament_id=$1", tournamentID)
	}
	logCount := func(action string) string {
		return s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE tournament_id=$1 AND action=$2", cupID, action)
	}

	// ---------- Ohne Einstellungen: Vorlage, 30 Minuten, keine Pausen ----------
	page := orga.get(t, cupURL).Body
	s.check(t, "Karte: da, Platzhalter 30, Vorschau 12:00/12:30/13:00 ohne Pausen", "1|1|1|1|1|1|1|1", strings.Join([]string{
		has(page, `id="tournament-schedule"`),
		has(page, `placeholder="30"`),
		has(page, "Keine Pausen."),
		has(page, "Viertelfinale"),
		has(page, "<td>So 11.08., 12:00</td>"),
		has(page, "<td>So 11.08., 12:30</td>"),
		has(page, "<td>So 11.08., 13:00</td>"),
		has(page, "Geplante Runden")}, "|"))
	// Karte liegt zwischen „Teams“ und „Turnierablauf“-Bereich (Gefahrenzone folgt)
	s.check(t, "Karte steht nach dem Abschnitt Teams", "1", boolText(strings.Index(page, `id="tournament-teams"`) < strings.Index(page, `id="tournament-schedule"`)))

	// ---------- Rundenzeit 45 + Umbau 15 ändern Karte und Vorschau der Setzliste ----------
	orga.postHTMX(t, cupURL+"/seeding", formValues("team_id", teams[0]))
	result := orga.postHTMX(t, scheduleURL+"/settings", formValues("round_minutes", "45", "changeover_minutes", "15"))
	s.check(t, "Einstellungen speichern: Karte + Abschnitt Teams (OOB), Zeiten 12:00/13:00/14:00", "200|1|1|1|1|1", strings.Join([]string{
		result.code(),
		has(result.Body, `id="tournament-schedule"`),
		has(result.Body, `id="tournament-teams" class="card" hx-swap-oob="true"`),
		has(result.Body, "<td>So 11.08., 13:00</td>"),
		has(result.Body, "<td>So 11.08., 14:00</td>"),
		has(result.header("HX-Trigger"), "Zeitplan gespeichert")}, "|"))
	s.check(t, "Einstellungen (SQL)", "45|15", s.queryText(t, "SELECT round_minutes FROM tournaments WHERE id=$1", cupID)+"|"+
		s.queryText(t, "SELECT changeover_minutes FROM tournaments WHERE id=$1", cupID))
	page = orga.get(t, cupURL).Body
	s.check(t, "Vorschau der Setzliste zeigt dieselben Zeiten (Karte + Vorschau)", "1|1", strings.Join([]string{
		boolText(strings.Count(page, "So 11.08., 13:00") >= 2), boolText(strings.Count(page, "So 11.08., 14:00") >= 2)}, "|"))
	s.check(t, "Protokoll: Zeitplan geändert", "1|1", logCount("schedule_settings_changed")+"|"+
		has(page, "Zeitplan geändert: Rundenzeit 45 Minuten, Umbauzeit 15 Minuten."))
	orga.postHTMX(t, scheduleURL+"/settings", formValues("round_minutes", "", "changeover_minutes", "15"))
	s.check(t, "Rundenzeit leer → Vorlage (NULL)", "1", s.queryText(t, "SELECT (round_minutes IS NULL)::int FROM tournaments WHERE id=$1", cupID))
	orga.postHTMX(t, scheduleURL+"/settings", formValues("round_minutes", "45", "changeover_minutes", "15"))

	// ---------- Pause 12:50–13:20 schiebt Runde 2 auf 13:20, Runde 3 auf 14:20 ----------
	result = orga.postHTMX(t, scheduleURL+"/breaks", formValues("break_name", "Abendessen", "break_starts_at", "2030-08-11T12:50", "break_ends_at", "2030-08-11T13:20"))
	s.check(t, "Pause hinzufügen: 200, Zeiten 12:00/13:20/14:20", "200|1|1|1|0", strings.Join([]string{
		result.code(),
		has(result.Body, "<td>So 11.08., 13:20</td>"),
		has(result.Body, "<td>So 11.08., 14:20</td>"),
		has(result.Body, "Abendessen"),
		has(result.Body, "<td>So 11.08., 13:00</td>")}, "|"))
	page = orga.get(t, cupURL).Body
	s.check(t, "Vorschau der Setzliste verschiebt sich mit (13:20 zweimal)", "2|1|1", strings.Join([]string{
		countText(page, "So 11.08., 13:20"), has(page, "„Abendessen“ hinzugefügt (30 Minuten)."), logCount("break_added")}, "|"))
	breakID := s.queryText(t, "SELECT id FROM tournament_breaks WHERE tournament_id=$1", cupID)
	requireID(t, "Pause", breakID)

	// ---------- Feldfehler: 200 mit HTMX, 422 ohne; nichts wird gespeichert ----------
	fieldError := func(name, path string, form map[string]string, wantMessage string) {
		t.Helper()
		var pairs []string
		for key, value := range form {
			pairs = append(pairs, key, value)
		}
		htmxResult := orga.postHTMX(t, scheduleURL+path, formValues(pairs...))
		plainResult := orga.post(t, scheduleURL+path, formValues(pairs...))
		s.check(t, name, "200|1|422|1", htmxResult.code()+"|"+has(htmxResult.Body, wantMessage)+"|"+plainResult.code()+"|"+has(plainResult.Body, wantMessage))
	}
	fieldError("Rundenzeit 4", "/settings", map[string]string{"round_minutes": "4", "changeover_minutes": "0"}, "Die Rundenzeit muss zwischen 5 und 600")
	fieldError("Rundenzeit 601", "/settings", map[string]string{"round_minutes": "601", "changeover_minutes": "0"}, "Die Rundenzeit muss zwischen 5 und 600")
	fieldError("Umbau 121", "/settings", map[string]string{"round_minutes": "30", "changeover_minutes": "121"}, "Die Umbauzeit muss zwischen 0 und 120")
	fieldError("Pause vor dem Event", "/breaks", map[string]string{"break_starts_at": "2030-08-09T10:00", "break_ends_at": "2030-08-09T11:00"}, "innerhalb des Events")
	fieldError("Pause nach dem Event", "/breaks", map[string]string{"break_starts_at": "2030-08-12T13:00", "break_ends_at": "2030-08-12T15:00"}, "innerhalb des Events")
	fieldError("Ende vor Beginn", "/breaks", map[string]string{"break_starts_at": "2030-08-11T15:00", "break_ends_at": "2030-08-11T14:00"}, "nach ihrem Beginn")
	fieldError("Pause ohne Zeiten", "/breaks", map[string]string{"break_name": "x"}, "Bitte den Beginn der Pause angeben")
	fieldError("Pause länger als 24 Stunden", "/breaks", map[string]string{"break_starts_at": "2030-08-10T19:00", "break_ends_at": "2030-08-11T19:30"}, "höchstens 24 Stunden")
	fieldError("Name zu lang", "/breaks", map[string]string{"break_name": strings.Repeat("a", 61), "break_starts_at": "2030-08-11T16:00", "break_ends_at": "2030-08-11T16:30"}, "höchstens 60 Zeichen")
	fieldError("Überlappende Pause", "/breaks", map[string]string{"break_starts_at": "2030-08-11T13:10", "break_ends_at": "2030-08-11T13:40"}, "überschneidet sich")
	s.check(t, "Nach den Feldfehlern unverändert", "45|1|0", s.queryText(t, "SELECT round_minutes FROM tournaments WHERE id=$1", cupID)+"|"+breakCount(cupID)+"|"+
		s.queryText(t, "SELECT count(*) FROM tournament_breaks WHERE tournament_id=$1 AND name=''", cupID))
	// Eingaben bleiben im Formular stehen
	result = orga.postHTMX(t, scheduleURL+"/breaks", formValues("break_name", "Merkname", "break_starts_at", "2030-08-11T15:00", "break_ends_at", "2030-08-11T14:00"))
	s.check(t, "Fehler zeigt die Eingabe wieder", "1|1", has(result.Body, `value="Merkname"`)+"|"+has(result.Body, `value="2030-08-11T15:00"`))

	// ---------- Höchstens 10 Pausen ----------
	for i := 2; i <= 10; i++ {
		s.exec(t, "INSERT INTO tournament_breaks (tournament_id, name, starts_at, ends_at) VALUES ($1, $2, '2030-08-10T22:00:00Z'::timestamptz + make_interval(hours => $3::int), '2030-08-10T22:30:00Z'::timestamptz + make_interval(hours => $3::int))",
			cupID, "Füller", i)
	}
	s.check(t, "10 Pausen", "10", breakCount(cupID))
	result = orga.postHTMX(t, scheduleURL+"/breaks", formValues("break_starts_at", "2030-08-12T09:00", "break_ends_at", "2030-08-12T09:30"))
	s.check(t, "11. Pause → Feldfehler, nicht gespeichert", "200|1|10", result.code()+"|"+has(result.Body, "höchstens 10 Pausen")+"|"+breakCount(cupID))
	s.exec(t, "DELETE FROM tournament_breaks WHERE tournament_id=$1 AND name='Füller'", cupID)

	// ---------- XSS im Pausennamen ----------
	orga.postHTMX(t, scheduleURL+"/breaks", formValues("break_name", "<script>alert(1)</script>", "break_starts_at", "2030-08-11T18:00", "break_ends_at", "2030-08-11T18:30"))
	page = orga.get(t, cupURL).Body
	s.check(t, "Pausenname mit <script> erscheint nur escaped", "1|0", has(page, "&lt;script&gt;alert(1)&lt;/script&gt;")+"|"+has(page, "<script>alert(1)"))

	// ---------- Entfernen ----------
	xssBreakID := s.queryText(t, "SELECT id FROM tournament_breaks WHERE tournament_id=$1 AND name LIKE '<script>%'", cupID)
	requireID(t, "Pause mit Skriptname", xssBreakID)
	result = orga.deleteHTMX(t, scheduleURL+"/breaks/"+xssBreakID)
	s.check(t, "Pause entfernen: 200, Karte, weg, Protokoll", "200|1|1|1", result.code()+"|"+has(result.Body, `id="tournament-schedule"`)+"|"+breakCount(cupID)+"|"+logCount("break_removed"))
	result = orga.send(t, http.MethodDelete, scheduleURL+"/breaks/"+breakID, nil, false)
	s.check(t, "Pause entfernen ohne HTMX → Weiterleitung", "303 "+cupURL+"|0", result.codeAndRedirect()+"|"+breakCount(cupID))

	// ---------- Gegenproben ----------
	s.exec(t, "INSERT INTO tournament_breaks (tournament_id, name, starts_at, ends_at) VALUES ($1, 'Fremd', '2030-08-11T20:00:00Z', '2030-08-11T20:30:00Z')", otherCupID)
	foreignBreakID := s.queryText(t, "SELECT id FROM tournament_breaks WHERE tournament_id=$1", otherCupID)
	requireID(t, "fremde Pause", foreignBreakID)
	breakForm := formValues("break_name", "Gegenprobe", "break_starts_at", "2030-08-11T17:00", "break_ends_at", "2030-08-11T17:30")
	settingsForm := formValues("round_minutes", "30", "changeover_minutes", "0")
	s.check(t, "Ohne Login: Weiterleitung zum Login", "303|303|303|1", strings.Join([]string{
		anonymous.post(t, scheduleURL+"/settings", settingsForm).code(),
		anonymous.post(t, scheduleURL+"/breaks", breakForm).code(),
		anonymous.send(t, http.MethodDelete, scheduleURL+"/breaks/"+breakID, nil, false).code(),
		has(anonymous.postHTMX(t, scheduleURL+"/settings", settingsForm).header("HX-Redirect"), "/login")}, "|"))
	s.check(t, "Teilnehmer ohne Recht: 403 auf allen Routen", "403|403|403", strings.Join([]string{
		gast.postHTMX(t, scheduleURL+"/settings", settingsForm).code(),
		gast.postHTMX(t, scheduleURL+"/breaks", breakForm).code(),
		gast.deleteHTMX(t, scheduleURL+"/breaks/"+foreignBreakID).code()}, "|"))
	s.check(t, "Pause eines anderen Turniers und unbekannte Pausen: 404, Pause bleibt", "404|404|404|1", strings.Join([]string{
		orga.deleteHTMX(t, scheduleURL+"/breaks/"+foreignBreakID).code(),
		orga.deleteHTMX(t, scheduleURL+"/breaks/999999").code(),
		orga.deleteHTMX(t, scheduleURL+"/breaks/abc").code(),
		breakCount(otherCupID)}, "|"))
	s.check(t, "Unbekanntes Turnier und Turnier eines anderen Events: 404", "404|404|404", strings.Join([]string{
		orga.postHTMX(t, tournamentsURL+"/999999/schedule/settings", settingsForm).code(),
		orga.postHTMX(t, managementTournamentsURL(s.eventID)+"/"+cupID+"/schedule/breaks", breakForm).code(),
		orga.deleteHTMX(t, managementTournamentsURL(s.eventID)+"/"+otherCupID+"/schedule/breaks/"+foreignBreakID).code()}, "|"))
	s.check(t, "Highscore: keine Karte, alle Routen 409", "0|409|409|409", strings.Join([]string{
		has(orga.get(t, tournamentsURL+"/"+highscoreCupID).Body, `id="tournament-schedule"`),
		orga.postHTMX(t, tournamentsURL+"/"+highscoreCupID+"/schedule/settings", settingsForm).code(),
		orga.postHTMX(t, tournamentsURL+"/"+highscoreCupID+"/schedule/breaks", breakForm).code(),
		orga.deleteHTMX(t, tournamentsURL+"/"+highscoreCupID+"/schedule/breaks/"+breakID).code()}, "|"))

	// ---------- Nach dem Start: Karte nur lesend, alle Routen 409 ----------
	runningURL := tournamentsURL + "/" + runningCupID
	orga.postHTMX(t, runningURL+"/schedule/settings", formValues("round_minutes", "20", "changeover_minutes", "5"))
	orga.postHTMX(t, runningURL+"/schedule/breaks", formValues("break_name", "Vorher", "break_starts_at", "2030-08-11T09:00", "break_ends_at", "2030-08-11T09:30"))
	s.check(t, "Start des Lauf-Turniers", runningURL, orga.postHTMX(t, runningURL+"/start", nil).header("HX-Redirect"))
	runningBreakID := s.queryText(t, "SELECT id FROM tournament_breaks WHERE tournament_id=$1", runningCupID)
	requireID(t, "Pause im laufenden Turnier", runningBreakID)
	page = orga.get(t, runningURL).Body
	s.check(t, "Laufendes Turnier: Karte nur lesend (Werte, Pause, keine Formulare)", "1|1|1|0|0|0", strings.Join([]string{
		has(page, `id="tournament-schedule"`),
		has(page, "<dd>20 Minuten</dd>"),
		has(page, "Vorher"),
		has(page, `name="round_minutes"`),
		has(page, `name="break_starts_at"`),
		has(page, "Geplante Runden")}, "|"))
	s.check(t, "Nach dem Start: alle Routen 409, nichts geändert", "409|409|409|1|20", strings.Join([]string{
		orga.postHTMX(t, runningURL+"/schedule/settings", settingsForm).code(),
		orga.postHTMX(t, runningURL+"/schedule/breaks", breakForm).code(),
		orga.deleteHTMX(t, runningURL+"/schedule/breaks/"+runningBreakID).code(),
		breakCount(runningCupID),
		s.queryText(t, "SELECT round_minutes FROM tournaments WHERE id=$1", runningCupID)}, "|"))

	s.testTournamentScheduleDrawn(t, eventID, players, otherCupID, runningCupID, highscoreCupID, foreignBreakID)
}

// countText returns how often the text occurs on the page.
func countText(page, text string) string {
	return strconv.Itoa(strings.Count(page, text))
}

// testTournamentScheduleDrawn prüft Zeitplan und Rundenzeiten eines ausgelosten Turniers (Issue 130,
// Teil 6) im Event des Zeitplan-Bereichs: Rundenzeit, Umbauzeit und Pausen berechnen ALLE Zeitfenster
// neu (einzeln gesetzte Zeiten werden ersetzt), „Rundenzeiten speichern“ setzt sie einzeln, die
// Feldfehler (unlesbar, fehlt, nicht aufsteigend, außerhalb des Events), Idempotenz, Gegenproben.
func (s *suite) testTournamentScheduleDrawn(t *testing.T, eventID string, players []string, registrationCupID, runningCupID, highscoreCupID, foreignBreakID string) {
	anonymous, gast, orga := s.anonymous, s.gastClient, s.orgaClient
	tournamentsURL := managementTournamentsURL(eventID)
	cupID := s.createTournament(t, eventID, s.templateVersionID(t, "ZeitplanKO"), "Zeitplan Ausgelost", "2030-08-11T12:00", "8", "0")
	cupURL := tournamentsURL + "/" + cupID
	scheduleURL := cupURL + "/schedule"
	timeSlotsURL := scheduleURL + "/time-slots"
	for i := 0; i < 4; i++ {
		s.addSoloTeam(t, cupID, eventID, players[i], "0")
	}
	// slotOffsets liefert die Anfänge aller Zeitfenster in Minuten nach dem Bezugspunkt baseEpoch
	slotOffsets := func(baseEpoch string) string {
		return s.queryText(t, `SELECT string_agg(((extract(epoch FROM starts_at)::bigint - $2::bigint) / 60)::text, ',' ORDER BY time_slot)
			FROM tournament_time_slots WHERE tournament_id = $1`, cupID, baseEpoch)
	}
	startEpoch := func() string {
		return s.queryText(t, "SELECT extract(epoch FROM starts_at)::bigint FROM tournaments WHERE id=$1", cupID)
	}
	logCount := func(action string) string {
		return s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE tournament_id=$1 AND action=$2", cupID, action)
	}
	baseEpoch := startEpoch()

	// ---------- Vor dem Auslosen: Pausen erzeugen keine Zeitfenster, die Route ist zu ----------
	orga.postHTMX(t, tournamentsURL+"/"+registrationCupID+"/schedule/breaks", formValues("break_name", "Vorab", "break_starts_at", "2030-08-11T21:00", "break_ends_at", "2030-08-11T21:30"))
	s.check(t, "Anmeldephase: Pause ändert keine Zeitfenster (es gibt keine), Rundenzeiten speichern → 409", "0|409", s.queryText(t, "SELECT count(*) FROM tournament_time_slots WHERE tournament_id=$1", registrationCupID)+"|"+
		orga.postHTMX(t, tournamentsURL+"/"+registrationCupID+"/schedule/time-slots", formValues("starts_at_1", "2030-08-11T12:00")).code())
	s.check(t, "Anmeldephase: keine Tabelle der Rundenzeiten", "0", has(orga.get(t, tournamentsURL+"/"+registrationCupID).Body, `name="starts_at_1"`))

	// ---------- Auslosen: zwei Runden (Halbfinale, Finale) im Takt 30 + 0 ----------
	s.check(t, "Auslosen", cupURL, orga.postHTMX(t, cupURL+"/draw", nil).header("HX-Redirect"))
	s.check(t, "Zwei Zeitfenster im Takt der Rundenzeit", "0,30", slotOffsets(baseEpoch))
	page := orga.get(t, cupURL).Body
	s.check(t, "Karte in „ausgelost“: Formulare, Tabelle mit einem Feld je Runde, Speichern, Hinweis", "1|1|1|1|1|1|0", strings.Join([]string{
		has(page, `action="`+scheduleURL+`/settings"`), has(page, `action="`+scheduleURL+`/breaks"`),
		has(page, `name="starts_at_1"`), has(page, `name="starts_at_2"`), has(page, "Rundenzeiten speichern"),
		has(page, "Alle Rundenzeiten werden neu berechnet"), has(page, "Geplante Runden")}, "|"))

	// ---------- Rundenzeiten einzeln setzen ----------
	result := orga.postHTMX(t, timeSlotsURL, formValues("starts_at_1", "2030-08-11T12:00", "starts_at_2", "2030-08-11T15:00"))
	s.check(t, "Rundenzeiten speichern: Seite lädt neu, Zeiten, Protokoll", cupURL+"|0,180|1|1", result.header("HX-Redirect")+"|"+slotOffsets(baseEpoch)+"|"+logCount("time_slots_set")+"|"+
		has(orga.get(t, cupURL).Body, "Rundenzeiten einzeln gesetzt."))
	s.check(t, "… die Seite zeigt die Zeiten im Feld", "1", has(orga.get(t, cupURL).Body, `value="2030-08-11T15:00"`))
	orga.postHTMX(t, timeSlotsURL, formValues("starts_at_1", "2030-08-11T12:00", "starts_at_2", "2030-08-11T15:00"))
	s.check(t, "Dieselben Zeiten nochmal: kein weiterer Protokolleintrag", "0,180|1", slotOffsets(baseEpoch)+"|"+logCount("time_slots_set"))
	orga.postHTMX(t, timeSlotsURL, formValues("starts_at_1", "2030-08-11T11:00", "starts_at_2", "2030-08-11T15:00"))
	s.check(t, "Runde 1 früher: Zeitfenster und Protokoll", "-60,180|2", slotOffsets(baseEpoch)+"|"+logCount("time_slots_set"))
	s.check(t, "… Runde 1 setzt auch tournaments.starts_at (eine Stunde früher)", "-3600", s.queryText(t, "SELECT (extract(epoch FROM starts_at)::bigint - $2::bigint)::text FROM tournaments WHERE id=$1", cupID, baseEpoch))

	// ---------- Feldfehler: 200 mit HTMX, 422 ohne, Zeiten unverändert ----------
	unchanged := slotOffsets(baseEpoch)
	timeSlotError := func(name string, form map[string]string, wantMessage string) {
		t.Helper()
		var pairs []string
		for key, value := range form {
			pairs = append(pairs, key, value)
		}
		htmxResult := orga.postHTMX(t, timeSlotsURL, formValues(pairs...))
		plainResult := orga.post(t, timeSlotsURL, formValues(pairs...))
		s.check(t, name, "200|1|422|1|"+unchanged, htmxResult.code()+"|"+has(htmxResult.Body, wantMessage)+"|"+plainResult.code()+"|"+has(plainResult.Body, wantMessage)+"|"+slotOffsets(baseEpoch))
	}
	timeSlotError("Runde 2 vor Runde 1", map[string]string{"starts_at_1": "2030-08-11T11:00", "starts_at_2": "2030-08-11T10:00"}, "Die Runde muss nach der Runde davor beginnen")
	timeSlotError("Gleiche Zeit zweimal", map[string]string{"starts_at_1": "2030-08-11T11:00", "starts_at_2": "2030-08-11T11:00"}, "Die Runde muss nach der Runde davor beginnen")
	timeSlotError("Außerhalb des Events", map[string]string{"starts_at_1": "2030-08-11T11:00", "starts_at_2": "2030-08-20T10:00"}, "im Zeitraum des Events")
	timeSlotError("Runde 1 vor dem Event", map[string]string{"starts_at_1": "2030-08-01T11:00", "starts_at_2": "2030-08-11T15:00"}, "im Zeitraum des Events")
	timeSlotError("Unlesbar", map[string]string{"starts_at_1": "2030-08-11T11:00", "starts_at_2": "kaputt"}, "Bitte einen gültigen Beginn")
	timeSlotError("Runde fehlt", map[string]string{"starts_at_1": "2030-08-11T11:00"}, "Bitte einen gültigen Beginn")
	timeSlotError("Unbekannte Runde 3", map[string]string{"starts_at_1": "2030-08-11T11:00", "starts_at_2": "2030-08-11T15:00", "starts_at_3": "2030-08-11T16:00"}, "Diese Runde gibt es nicht")
	result = orga.postHTMX(t, timeSlotsURL, formValues("starts_at_1", "2030-08-11T11:00", "starts_at_2", "2030-08-11T10:00"))
	s.check(t, "Fehler zeigt die Eingabe wieder und den Fehler an der Runde", "1|1", has(result.Body, `value="2030-08-11T10:00"`)+"|"+has(result.Body, `field__error`))

	// ---------- Rundenzeit, Umbauzeit und Pausen berechnen alle Zeitfenster neu ----------
	result = orga.postHTMX(t, scheduleURL+"/settings", formValues("round_minutes", "45", "changeover_minutes", "15"))
	s.check(t, "Einstellungen in „ausgelost“: Seite lädt neu, ALLE Zeitfenster neu (die einzeln gesetzte Zeit ist ersetzt)", cupURL+"|-60,0|1", result.header("HX-Redirect")+"|"+slotOffsets(baseEpoch)+"|"+
		logCount("schedule_settings_changed"))
	result = orga.postHTMX(t, scheduleURL+"/breaks", formValues("break_name", "Essen", "break_starts_at", "2030-08-11T11:30", "break_ends_at", "2030-08-11T12:30"))
	s.check(t, "Pause hinzufügen: Runde 2 folgt dem Ende der Pause", cupURL+"|-60,30", result.header("HX-Redirect")+"|"+slotOffsets(baseEpoch))
	foreignBreak := orga.deleteHTMX(t, scheduleURL+"/breaks/"+foreignBreakID)
	s.check(t, "Pause eines anderen Turniers → 404, Zeiten unverändert", "404|-60,30", foreignBreak.code()+"|"+slotOffsets(baseEpoch))
	orga.postHTMX(t, timeSlotsURL, formValues("starts_at_1", "2030-08-11T11:00", "starts_at_2", "2030-08-11T15:00"))
	breakID := s.queryText(t, "SELECT id FROM tournament_breaks WHERE tournament_id=$1", cupID)
	requireID(t, "Pause im ausgelosten Turnier", breakID)
	s.check(t, "Pause entfernen: Seite lädt neu, wieder alle Zeitfenster aus dem Zeitplan", cupURL+"|-60,0", orga.deleteHTMX(t, scheduleURL+"/breaks/"+breakID).header("HX-Redirect")+"|"+slotOffsets(baseEpoch))
	s.check(t, "Rundenzeit leer → Vorlage (30) in „ausgelost“ gilt für alle Zeitfenster", "-60,-15", func() string {
		orga.postHTMX(t, scheduleURL+"/settings", formValues("round_minutes", "", "changeover_minutes", "15"))
		return slotOffsets(baseEpoch)
	}())
	s.check(t, "Ohne HTMX: Weiterleitung statt Fragment", "303 "+cupURL, orga.post(t, scheduleURL+"/settings", formValues("round_minutes", "30", "changeover_minutes", "0")).codeAndRedirect())

	// ---------- Ergebnisse und Disqualifizieren bleiben in „ausgelost“ zu ----------
	teamID := s.queryText(t, "SELECT id FROM tournament_teams WHERE tournament_id=$1 ORDER BY id LIMIT 1", cupID)
	s.check(t, "Disqualifizieren in „ausgelost“ → 409", "409", orga.postHTMX(t, cupURL+"/teams/"+teamID+"/disqualification", formValues("reason", "x")).code())

	// ---------- Gegenproben der Route ----------
	timeSlotsForm := formValues("starts_at_1", "2030-08-11T11:00", "starts_at_2", "2030-08-11T15:00")
	s.check(t, "Rundenzeiten ohne Login: Weiterleitung zum Login", "303|1", anonymous.post(t, timeSlotsURL, timeSlotsForm).code()+"|"+
		has(anonymous.postHTMX(t, timeSlotsURL, timeSlotsForm).header("HX-Redirect"), "/login"))
	s.check(t, "Rundenzeiten ohne Recht → 403", "403", gast.postHTMX(t, timeSlotsURL, timeSlotsForm).code())
	s.check(t, "Rundenzeiten: unbekanntes Turnier und Turnier eines anderen Events → 404", "404|404", orga.postHTMX(t, tournamentsURL+"/999999/schedule/time-slots", timeSlotsForm).code()+"|"+
		orga.postHTMX(t, managementTournamentsURL(s.eventID)+"/"+cupID+"/schedule/time-slots", timeSlotsForm).code())
	s.check(t, "Rundenzeiten: Anmeldephase, laufend und Highscore → 409", "409|409|409", strings.Join([]string{
		orga.postHTMX(t, tournamentsURL+"/"+registrationCupID+"/schedule/time-slots", timeSlotsForm).code(),
		orga.postHTMX(t, tournamentsURL+"/"+runningCupID+"/schedule/time-slots", timeSlotsForm).code(),
		orga.postHTMX(t, tournamentsURL+"/"+highscoreCupID+"/schedule/time-slots", timeSlotsForm).code()}, "|"))
	s.check(t, "Gegenproben ändern nichts", "-60,-30", slotOffsets(baseEpoch))
}
