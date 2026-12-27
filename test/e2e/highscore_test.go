//go:build e2e

package e2e

// Bereich „Highscore“: Einreichen, Bestätigen, Bestenliste (Highscore Abschnitt 2)
// und die Admin-Karte „Einreichungen“ (Abschnitt 3) im Event „Highscoreparty“,
// das der Bereich Turniere angelegt hat (tournamentState.highscoreEventID).

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

// testHighscore prüft zwei Highscore-Turniere – nach Zeit („Zeitjagd Bestenliste“)
// und nach Punkten („Punktejagd Bestenliste“) – mit HSSpieler1–3 als Teams und
// HSGast als bezahltem Teilnehmer ohne Team: Einreichen vor und nach dem Start,
// Formatfehler, Bestätigen/Ablehnen/Zurücknehmen, Rangfolge, Eintragen durch
// die Orga, Disqualifikation, das automatische Ende, Endzeit verschieben und
// Zurücksetzen.
func (s *suite) testHighscore(t *testing.T) {
	anonymous, orga := s.anonymous, s.orgaClient
	state := &s.tournament
	if state.highscoreEventID == "" || state.highscoreTimeVersionID == "" {
		t.Fatalf("highscore-event oder zeit-vorlage fehlen – bereich turniere fehlgeschlagen")
	}
	highscoreEventID := state.highscoreEventID

	// ---------- Spieler, Turniere, Teams ----------
	// HSSpieler1–3 (im Event bezahlt, in beiden Turnieren), HSGast (bezahlt, nicht im Turnier)
	for _, nickname := range []string{"HSSpieler1", "HSSpieler2", "HSSpieler3", "HSGast"} {
		s.registerPlayer(t, nickname, strings.ToLower(nickname)+"@example.org")
	}
	firstPlayer := s.loginPlayer(t, "hsspieler1@example.org")  // $D/hsspieler1
	secondPlayer := s.loginPlayer(t, "hsspieler2@example.org") // $D/hsspieler2
	thirdPlayer := s.loginPlayer(t, "hsspieler3@example.org")  // $D/hsspieler3
	guestPlayer := s.loginPlayer(t, "hsgast@example.org")      // $D/hsgast
	// Reihenfolge nach E-Mail: hsgast, hsspieler1, hsspieler2, hsspieler3 (HSP[…])
	highscoreUserIDs := s.listIDs(t, "SELECT id FROM users WHERE email IN ('hsspieler1@example.org', 'hsspieler2@example.org', 'hsspieler3@example.org', 'hsgast@example.org') ORDER BY email")
	if len(highscoreUserIDs) != 4 {
		t.Fatalf("setup kaputt: HSP=%v", highscoreUserIDs)
	}
	firstPlayerID, secondPlayerID, thirdPlayerID := highscoreUserIDs[1], highscoreUserIDs[2], highscoreUserIDs[3] // $HS1, $HS2, $HS3
	for _, userID := range highscoreUserIDs {
		s.addAttendee(t, highscoreEventID, userID, "paid")
	}
	pointsVersionID := s.templateVersionID(t, "Hochpunkt Jagd")                                                                              // $HPV
	timeCupID := s.createTournament(t, highscoreEventID, state.highscoreTimeVersionID, "Zeitjagd Bestenliste", "2030-08-11T15:00", "8", "0") // $TZJ
	pointsCupID := s.createTournament(t, highscoreEventID, pointsVersionID, "Punktejagd Bestenliste", "2030-08-11T16:00", "8", "0")          // $TPJ
	// addTeam legt ein Ein-Personen-Team an und liefert seine ID (hsteam der Bash-Suite)
	addTeam := func(tournamentID, userID, description string) string {
		teamID := s.addSoloTeam(t, tournamentID, highscoreEventID, userID, "0")
		requireID(t, description, teamID)
		return teamID
	}
	timeTeam1 := addTeam(timeCupID, firstPlayerID, "ZJ1")      // $ZJ1
	timeTeam2 := addTeam(timeCupID, secondPlayerID, "ZJ2")     // $ZJ2
	timeTeam3 := addTeam(timeCupID, thirdPlayerID, "ZJ3")      // $ZJ3
	pointsTeam1 := addTeam(pointsCupID, firstPlayerID, "PJ1")  // $PJ1
	pointsTeam2 := addTeam(pointsCupID, secondPlayerID, "PJ2") // $PJ2
	adminURL := managementTournamentsURL(highscoreEventID)     // $TBHS
	publicURL := publicTournamentsURL(highscoreEventID)        // $PHS
	timeCupAdminURL, pointsCupAdminURL := adminURL+"/"+timeCupID, adminURL+"/"+pointsCupID
	timeCupPageURL := "/management/events/" + highscoreEventID + "/tournaments/" + timeCupID

	// submitScore reicht einen Wert per HTMX ein und liefert den HTTP-Status (hssubmit)
	submitScore := func(player *client, tournamentID, score string) string {
		return player.postHTMX(t, publicURL+"/"+tournamentID+"/highscores", formValues("score", score)).code()
	}
	// latestEntryID liefert die ID der neuesten Einreichung eines Teams (hsentry)
	latestEntryID := func(tournamentID, teamID string) string {
		return s.queryText(t, "SELECT id FROM tournament_highscore_entries WHERE tournament_id=$1 AND team_id=$2 ORDER BY id DESC LIMIT 1", tournamentID, teamID)
	}
	// leaderboard liefert die Namen der öffentlichen Bestenliste in Rangfolge (hsorder)
	leaderboard := func(tournamentID string) string {
		return strings.Join(submatches(anonymous.get(t, publicURL+"/"+tournamentID).Body, `tournament-standings__team">([^<]*)`), ",")
	}
	// confirmLatestEntry bestätigt die neueste Einreichung eines Teams als Orga
	confirmLatestEntry := func(tournamentAdminURL, tournamentID, teamID string) {
		orga.postHTMX(t, tournamentAdminURL+"/highscores/"+latestEntryID(tournamentID, teamID)+"/confirmation", nil)
	}
	entryColumns := func(columns, entryID string) string {
		return s.queryText(t, "SELECT "+columns+" FROM tournament_highscore_entries WHERE id=$1", entryID)
	}

	// ---------- Vor dem Start ----------
	s.check(t, "HS2: Einreichen vor dem Start → 409, nichts gespeichert", "409|409|0",
		submitScore(firstPlayer, pointsCupID, "100")+"|"+firstPlayer.post(t, publicURL+"/"+pointsCupID+"/highscores", formValues("score", "100")).code()+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_highscore_entries WHERE tournament_id=$1", pointsCupID))
	orga.postHTMX(t, timeCupAdminURL+"/start", nil)
	orga.postHTMX(t, pointsCupAdminURL+"/start", nil)
	s.check(t, "HS2: beide gestartet", "running|running", s.tournamentStatus(t, timeCupID)+"|"+s.tournamentStatus(t, pointsCupID))

	// ---------- Seite nach dem Start ----------
	page := firstPlayer.get(t, publicURL+"/"+timeCupID).Body
	s.check(t, "HS2: öffentlich Endzeit, leere Bestenliste, Formular mit Zeit-Hilfe, Einreichzeit", "1|1|1|1|1|0", strings.Join([]string{
		has(page, "Einreichen bis <strong>So 11.08., 17:00</strong>"), has(page, "Noch kein bestätigter Wert."),
		has(page, `placeholder="1:23,456"`), has(page, `hx-post="/events/`+highscoreEventID+`/tournaments/`+timeCupID+`/highscores"`),
		has(page, "<dt>Einreichzeit</dt><dd>120 Minuten</dd>"), has(page, "Bestenliste folgt")}, "|"))
	s.check(t, "HS2: Punkte-Turnier mit Punkte-Hilfe", "1", has(firstPlayer.get(t, publicURL+"/"+pointsCupID).Body, `placeholder="12.500"`))
	s.check(t, "HS2: anonym und Nicht-Teilnehmer ohne Formular", "0|0|1",
		has(anonymous.get(t, publicURL+"/"+timeCupID).Body, `name="score"`)+"|"+has(guestPlayer.get(t, publicURL+"/"+timeCupID).Body, `name="score"`)+"|"+
			has(anonymous.get(t, publicURL+"/"+timeCupID).Body, "Einreichen bis"))

	// ---------- Einreichen: Zeit und Punkte ----------
	timeSubmitURL, pointsSubmitURL := publicURL+"/"+timeCupID+"/highscores", publicURL+"/"+pointsCupID+"/highscores"
	result := firstPlayer.postHTMX(t, timeSubmitURL, curlForm(t, "score=1:23,456&note=https://example.org/beweis.png"))
	s.check(t, "HS2: Zeit einreichen (HTMX) → Fragment mit eigener Einreichung, Toast", "1|1|1|1", strings.Join([]string{
		result.hasStatus(http.StatusOK), has(result.Body, "tournament-highscore-entry--submitted"),
		has(result.Body, "https://example.org/beweis.png"), has(result.header("HX-Trigger"), "Wert eingereicht")}, "|"))
	s.check(t, "HS2: … gespeichert als Millisekunden, Status eingereicht, kein Protokoll", "83456|submitted|"+firstPlayerID+"|0",
		s.queryText(t, "SELECT value||'|'||status||'|'||submitted_by_user_id FROM tournament_highscore_entries WHERE team_id=$1", timeTeam1)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE tournament_id=$1 AND action LIKE 'highscore%'", timeCupID))
	s.check(t, "HS2: Punkte einreichen (ohne HTMX) → Redirect, 12.500 = 12500", "303|12500",
		firstPlayer.post(t, pointsSubmitURL, formValues("score", "12.500")).code()+"|"+
			s.queryText(t, "SELECT value FROM tournament_highscore_entries WHERE team_id=$1", pointsTeam1))
	result = firstPlayer.postHTMX(t, timeSubmitURL, formValues("score", "1:2:3:4"))
	s.check(t, "HS2: Zeit-Formatfehler → Feldfehler (HTMX 200), Eingabe bleibt", "1|1|1",
		has(result.Body, "Bitte die Zeit als Sekunden")+"|"+result.hasStatus(http.StatusOK)+"|"+has(result.Body, `value="1:2:3:4"`))
	s.check(t, "HS2: … ohne HTMX 422, nichts gespeichert", "422|1",
		firstPlayer.post(t, timeSubmitURL, formValues("score", "1:2:3:4")).code()+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_highscore_entries WHERE team_id=$1", timeTeam1))
	result = firstPlayer.postHTMX(t, pointsSubmitURL, formValues("score", "1.5"))
	s.check(t, "HS2: Punkte-Formatfehler → Feldfehler (HTMX 200)", "1|1", has(result.Body, "Bitte die Punkte als ganze Zahl")+"|"+result.hasStatus(http.StatusOK))
	s.check(t, "HS2: Hinweis zu lang → Feldfehler", "1",
		has(firstPlayer.postHTMX(t, timeSubmitURL, formValues("score", "1:00,000", "note", tooLongText)).Body, "höchstens 300 Zeichen"))
	s.check(t, "HS2: Nicht-Teilnehmer → 409 (auch mit Formatfehler), anonym → Login", "409|409|303",
		submitScore(guestPlayer, timeCupID, "1:00,000")+"|"+submitScore(guestPlayer, timeCupID, "quatsch")+"|"+
			anonymous.post(t, timeSubmitURL, formValues("score", "1:00,000")).code())
	otherFormatTournamentPath := s.queryText(t, "SELECT 'events/'||t.event_id||'/tournaments/'||t.id FROM tournaments t JOIN tournament_template_versions v ON v.id = t.template_version_id WHERE v.format <> 'highscore' ORDER BY t.id LIMIT 1") // $NHT
	if !regexp.MustCompile(`^events/[0-9]+/tournaments/[0-9]+$`).MatchString(otherFormatTournamentPath) {
		t.Fatalf("setup kaputt: NHT=%q", otherFormatTournamentPath)
	}
	s.check(t, "HS2: Einreichen in Nicht-Highscore-Turnier → 409", "409",
		orga.postHTMX(t, "/"+otherFormatTournamentPath+"/highscores", formValues("score", "1")).code())

	// ---------- Bestätigen → Bestenliste ----------
	page = orga.get(t, timeCupAdminURL).Body
	firstEntryID := latestEntryID(timeCupID, timeTeam1) // $E1
	requireID(t, "E1", firstEntryID)
	firstEntryURL := timeCupAdminURL + "/highscores/" + firstEntryID
	s.check(t, "HS2: Admin zeigt offene Einreichung mit Bestätigen/Ablehnen und Wert eintragen", "1|1|1|1|1", strings.Join([]string{
		has(page, ">Einreichungen</h3>"), has(page, "highscores/"+firstEntryID+`/confirmation"`), has(page, "highscores/"+firstEntryID+`/rejection"`),
		has(page, `<td data-label="Wert" class="tournament-standings__points">1:23,456</td>`), has(page, "Wert eintragen</button>")}, "|"))
	s.check(t, "HS2: Bestätigen ohne Recht → 403", "403", firstPlayer.postHTMX(t, firstEntryURL+"/confirmation", nil).code())
	s.check(t, "HS2: Einreichung über fremdes Turnier → 404", "404",
		orga.postHTMX(t, pointsCupAdminURL+"/highscores/"+firstEntryID+"/confirmation", nil).code())
	result = orga.postHTMX(t, firstEntryURL+"/confirmation", nil)
	s.check(t, "HS2: bestätigen (HTMX) → Karte neu, Toast, Zeile bestätigt mit Zurücknehmen", "1|1|1|1|0", strings.Join([]string{
		has(result.Body, `id="tournament-bracket"`), has(result.header("HX-Trigger"), "Wert best"),
		has(result.Body, "tournament-highscore-review__row--confirmed"), has(result.Body, "Zurücknehmen</button>"),
		has(result.Body, "highscores/"+firstEntryID+`/confirmation"`)}, "|"))
	s.check(t, "HS2: … Status, Prüfer, Protokoll mit Team und Wert", "confirmed|1",
		entryColumns("status", firstEntryID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE team_id=$1 AND action='highscore_confirmed' AND details->>'value'='83456' AND details->>'team'='HSSpieler1'", timeTeam1))
	page = anonymous.get(t, publicURL+"/"+timeCupID).Body
	s.check(t, "HS2: öffentliche Bestenliste zeigt Wert", "1|HSSpieler1",
		has(page, `<td class="tournament-standings__number tournament-standings__points">1:23,456</td>`)+"|"+leaderboard(timeCupID))
	s.check(t, "HS2: doppelt bestätigen → 409", "409", orga.postHTMX(t, firstEntryURL+"/confirmation", nil).code())

	// ---------- Besserer Wert ersetzt, schlechterer nicht ----------
	submitScore(firstPlayer, timeCupID, "1:20,000")
	confirmLatestEntry(timeCupAdminURL, timeCupID, timeTeam1)
	s.check(t, "HS2: kürzere Zeit ersetzt den Bestwert", "1", has(anonymous.get(t, publicURL+"/"+timeCupID).Body, `tournament-standings__points">1:20,000</td>`))
	submitScore(firstPlayer, timeCupID, "1:30,000")
	confirmLatestEntry(timeCupAdminURL, timeCupID, timeTeam1)
	page = anonymous.get(t, publicURL+"/"+timeCupID).Body
	s.check(t, "HS2: längere Zeit ersetzt nicht, 3 bestätigte Werte", "1|0|1",
		has(page, `tournament-standings__points">1:20,000</td>`)+"|"+has(page, `tournament-standings__points">1:30,000</td>`)+"|"+has(page, `tournament-standings__detail">3</td>`))
	// Punkte: höher ist besser
	submitScore(secondPlayer, pointsCupID, "15000")
	confirmLatestEntry(pointsCupAdminURL, pointsCupID, pointsTeam1)
	confirmLatestEntry(pointsCupAdminURL, pointsCupID, pointsTeam2)
	s.check(t, "HS2: Punkte – mehr ist besser, Anzeige mit Tausenderpunkt", "HSSpieler2,HSSpieler1|1",
		leaderboard(pointsCupID)+"|"+has(anonymous.get(t, publicURL+"/"+pointsCupID).Body, `tournament-standings__points">15.000</td>`))
	// Gleichstand: früher eingereicht steht vorn
	submitScore(secondPlayer, timeCupID, "1:20,000")
	confirmLatestEntry(timeCupAdminURL, timeCupID, timeTeam2)
	s.check(t, "HS2: Gleichstand nach Zeitpunkt (Spieler1 früher)", "HSSpieler1,HSSpieler2", leaderboard(timeCupID))

	// ---------- Ablehnen mit Begründung, bestätigten Wert zurücknehmen ----------
	submitScore(thirdPlayer, timeCupID, "1:10,000")
	thirdEntryID := latestEntryID(timeCupID, timeTeam3) // $E3
	requireID(t, "E3", thirdEntryID)
	s.check(t, "HS2: Ablehnen über fremdes Turnier → 404, Einreichung bleibt offen", "404|submitted",
		orga.postHTMX(t, pointsCupAdminURL+"/highscores/"+thirdEntryID+"/rejection", formValues("reason", "fremd")).code()+"|"+
			entryColumns("status", thirdEntryID))
	result = orga.postHTMX(t, timeCupAdminURL+"/highscores/"+thirdEntryID+"/rejection", formValues("reason", "Kein Beweis"))
	s.check(t, "HS2: ablehnen → Toast, Status, Begründung, Protokoll", "1|rejected|Kein Beweis|1",
		has(result.header("HX-Trigger"), "Einreichung abgelehnt")+"|"+entryColumns("status||'|'||review_reason", thirdEntryID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE team_id=$1 AND action='highscore_rejected' AND details->>'value'='70000' AND details->>'team'='HSSpieler3' AND details->>'is_withdrawal' IS NULL AND reason='Kein Beweis'", timeTeam3))
	page = thirdPlayer.get(t, publicURL+"/"+timeCupID).Body
	s.check(t, "HS2: Teilnehmer sieht Ablehnung mit Begründung, nicht in der Bestenliste", "1|1|HSSpieler1,HSSpieler2",
		has(page, "tournament-highscore-entry--rejected")+"|"+has(page, "Begründung: Kein Beweis")+"|"+leaderboard(timeCupID))
	s.check(t, "HS2: doppelt ablehnen → 409", "409",
		orga.postHTMX(t, timeCupAdminURL+"/highscores/"+thirdEntryID+"/rejection", formValues("reason", "")).code())
	result = orga.postHTMX(t, timeCupAdminURL+"/highscores/"+latestEntryID(timeCupID, timeTeam2)+"/rejection", formValues("reason", "Bug genutzt"))
	s.check(t, "HS2: bestätigten Wert zurücknehmen → Toast, Protokoll, fehlt in der Bestenliste", "1|1|HSSpieler1",
		has(result.header("HX-Trigger"), "Wert zur")+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE team_id=$1 AND action='highscore_rejected' AND details->>'value'='80000' AND details->>'team'='HSSpieler2' AND details->>'is_withdrawal'='true' AND reason='Bug genutzt'", timeTeam2)+"|"+
			leaderboard(timeCupID))

	// ---------- HS3: Admin-Karte „Einreichungen“, Feldfehler am Begründungsfeld, Teamseite ----------
	withdrawnEntryID := s.queryText(t, "SELECT id FROM tournament_highscore_entries WHERE team_id=$1 AND status='rejected' ORDER BY id DESC LIMIT 1", timeTeam2) // $HS3ZJ2E
	requireID(t, "HS3ZJ2E", withdrawnEntryID)
	s.check(t, "HS3: zurückgenommener Wert hat Status rejected, Prüfer gesetzt", "rejected|true",
		entryColumns("status||'|'||(reviewed_by_user_id IS NOT NULL)", withdrawnEntryID))
	page = orga.get(t, timeCupAdminURL).Body
	s.check(t, "HS3: Admin-Einreichungen mit Status, Begründung, abgelehnte ohne Knöpfe", "1|1|1|1|0", strings.Join([]string{
		has(page, ">Einreichungen</h3>"), has(page, "tournament-highscore-review__row--rejected"), has(page, "Begründung: Bug genutzt"),
		has(page, ">abgelehnt</span>"), has(page, "highscores/"+withdrawnEntryID+`/rejection"`)}, "|"))
	s.check(t, "HS3: offene zuerst – erste Zeile ist eingereicht oder es gibt keine offene", "1",
		boolText(areSubmittedRowsFirst(submatches(page, `tournament-highscore-review__row--([a-z]*)`))))
	s.check(t, "HS3: Kosten ohne „pro Person“ bei 0 Tokens", "1|0", has(page, "<dt>Kosten</dt><dd>kostenlos</dd>")+"|"+has(page, "kostenlos pro Person"))
	s.check(t, "HS3: Turnierablauf mit Endzeit verschieben statt Tausch, Highscore-Texte", "1|0|0|1|1|1", strings.Join([]string{
		has(page, "Endzeit verschieben</h3>"), has(page, "Paarungen tauschen"), has(page, `name="from_time_slot"`),
		has(page, "Aktuelles Ende: <strong>"), has(page, "Zurücksetzen verwirft alle Einreichungen"), has(page, "die Bestenliste bleibt sichtbar")}, "|"))
	s.check(t, "HS3: Bestenliste blendet Zeitpunkt schmal aus", "1",
		has(anonymous.get(t, publicURL+"/"+timeCupID).Body, `<th class="tournament-standings__number tournament-standings__detail">Zeitpunkt</th>`))
	confirmedEntryID := s.queryText(t, "SELECT id FROM tournament_highscore_entries WHERE team_id=$1 AND status='confirmed' ORDER BY id DESC LIMIT 1", timeTeam1) // $HS3E1
	requireID(t, "HS3E1", confirmedEntryID)
	tooLongReason := strings.Repeat("y", 301)
	confirmedEntryRejectionURL := timeCupAdminURL + "/highscores/" + confirmedEntryID + "/rejection"
	result = orga.postHTMX(t, confirmedEntryRejectionURL, formValues("reason", tooLongReason))
	s.check(t, "HS3: zu lange Begründung → Feldfehler (HTMX 200), Eingabe bleibt, nichts geändert", "1|1|1|confirmed", strings.Join([]string{
		has(result.Body, "Die Begründung darf höchstens 300 Zeichen lang sein."), result.hasStatus(http.StatusOK),
		has(result.Body, `value="yyyyyyyyyy`), entryColumns("status", confirmedEntryID)}, "|"))
	s.check(t, "HS3: … ohne HTMX 422", "422", orga.post(t, confirmedEntryRejectionURL, formValues("reason", tooLongReason)).code())
	page = orga.get(t, timeCupAdminURL+"/teams/"+timeTeam2).Body
	s.check(t, "HS3: Teamseite zeigt Einreichungen des Teams mit Status", "1|1|1",
		has(page, "Einreichungen des Teams")+"|"+has(page, "tournament-highscore-entry--rejected")+"|"+has(page, "Begründung: Bug genutzt"))
	s.check(t, "HS3: Teilnehmer → 403 (Admin-Seite, Teamseite, Zurücknehmen, Endzeit)", "403|403|403|403", strings.Join([]string{
		firstPlayer.get(t, timeCupAdminURL).code(), firstPlayer.get(t, timeCupAdminURL+"/teams/"+timeTeam2).code(),
		firstPlayer.postHTMX(t, confirmedEntryRejectionURL, formValues("reason", "x")).code(),
		firstPlayer.postHTMX(t, timeCupAdminURL+"/schedule", formValues("shift_minutes", "5")).code()}, "|"))

	// ---------- Orga trägt einen Wert ein ----------
	timeEntriesURL := timeCupAdminURL + "/highscores"
	result = orga.postHTMX(t, timeEntriesURL, formValues("team_id", timeTeam3, "score", "1:2:3:4"))
	s.check(t, "HS2: Wert eintragen mit Formatfehler → Feldfehler (HTMX 200), Team bleibt gewählt", "1|1|1",
		has(result.Body, "Bitte die Zeit als Sekunden")+"|"+result.hasStatus(http.StatusOK)+"|"+has(result.Body, `value="`+timeTeam3+`" selected`))
	s.check(t, "HS2: … ohne Team → Feldfehler; ohne HTMX 422", "1|422",
		has(orga.postHTMX(t, timeEntriesURL, formValues("score", "1:15,000")).Body, "Bitte ein Team wählen.")+"|"+
			orga.post(t, timeEntriesURL, formValues("score", "1:15,000")).code())
	s.check(t, "HS2: … Team eines anderen Turniers → 404, ohne Recht → 403", "404|403",
		orga.postHTMX(t, timeEntriesURL, formValues("team_id", pointsTeam1, "score", "1:15,000")).code()+"|"+
			firstPlayer.postHTMX(t, timeEntriesURL, formValues("team_id", timeTeam1, "score", "1:15,000")).code())
	result = orga.postHTMX(t, timeEntriesURL, formValues("team_id", timeTeam3, "score", "1:15,000", "note", "Vor Ort gesehen"))
	s.check(t, "HS2: Wert eintragen → gleich bestätigt, Protokoll, Bestenliste vorn", "1|confirmed|1|HSSpieler3,HSSpieler1", strings.Join([]string{
		has(result.header("HX-Trigger"), "Wert eingetragen"), entryColumns("status", latestEntryID(timeCupID, timeTeam3)),
		s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE team_id=$1 AND action='highscore_entered' AND details->>'value'='75000' AND details->>'team'='HSSpieler3'", timeTeam3),
		leaderboard(timeCupID)}, "|"))

	// ---------- Disqualifizieren ohne Spiele: nur Markierung, fehlt in der Bestenliste, kann nicht einreichen ----------
	disqualificationURL := pointsCupAdminURL + "/teams/" + pointsTeam2 + "/disqualification"
	orga.postHTMX(t, disqualificationURL, formValues("reason", "Test"))
	s.check(t, "HS2: disqualifizieren im Highscore → markiert, Protokoll, fehlt in der Bestenliste", "t|1|HSSpieler1",
		s.queryText(t, "SELECT is_disqualified FROM tournament_teams WHERE id=$1", pointsTeam2)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE team_id=$1 AND action='team_disqualified'", pointsTeam2)+"|"+
			leaderboard(pointsCupID))
	s.check(t, "HS2: disqualifiziert einreichen → 409, Turnier läuft weiter", "409|running",
		submitScore(secondPlayer, pointsCupID, "99999")+"|"+s.tournamentStatus(t, pointsCupID))
	orga.deleteHTMX(t, disqualificationURL)
	s.check(t, "HS2: Disqualifikation aufheben → wieder in der Bestenliste", "f|HSSpieler2,HSSpieler1",
		s.queryText(t, "SELECT is_disqualified FROM tournament_teams WHERE id=$1", pointsTeam2)+"|"+leaderboard(pointsCupID))

	// ---------- Nach der Endzeit (per SQL in die Vergangenheit): Uhrzeit zählt, nicht der Status ----------
	s.exec(t, "UPDATE tournaments SET submissions_end_at = now() - interval '1 minute' WHERE id=$1", timeCupID)
	page = firstPlayer.get(t, publicURL+"/"+timeCupID).Body
	s.check(t, "HS2: nach der Endzeit → 409, Seite „Einreichen beendet“ mit Platzierung, kein Formular", "409|1|1|0", strings.Join([]string{
		submitScore(firstPlayer, timeCupID, "1:00,000"), has(page, "Einreichen beendet ("),
		has(page, `tournament-placements__item--rank-1`), has(page, `name="score"`)}, "|"))

	// Automatisches Ende: Die Bash-Suite wartet bis zu 70 s, bis der Ticker der
	// laufenden App (cmd/server, jede Minute) das Turnier beendet. Im Test läuft
	// kein Ticker – app.New startet ihn nicht –, deshalb ruft der Test genau den
	// Durchlauf auf, den der Ticker jede Minute ausführt (inklusive Logzeile).
	// Das ist schneller und ohne Warteschleife; geprüft wird danach dasselbe wie in der Bash-Suite.
	s.application.FinishExpiredHighscoreTournaments(context.Background(), s.appLogger)
	s.check(t, "HS2: Ticker beendet das Turnier", "finished", s.tournamentStatus(t, timeCupID))
	s.check(t, "HS2: … Platzierung aus der Bestenliste, Rang 1 = HSSpieler3", "1|1",
		has(placementsText(firstPlayer.get(t, publicURL+"/"+timeCupID).Body), "1:HSSpieler3")+"|"+
			boolText(strings.HasPrefix(placementsText(orga.get(t, timeCupAdminURL).Body), "1:HSSpieler3,")))
	s.check(t, "HS2: … Protokoll nennt den Sieger, ohne Person", "1",
		s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE tournament_id=$1 AND action='highscore_finished' AND actor_user_id IS NULL AND details->>'winner'='HSSpieler3' AND details->>'value'='75000'", timeCupID))
	s.check(t, "HS2: … Admin-Protokoll zeigt „automatisch“, Punkte-Turnier läuft weiter", "1|running",
		has(orga.get(t, timeCupAdminURL).Body, `<span class="table__secondary">automatisch</span>`)+"|"+s.tournamentStatus(t, pointsCupID))
	s.check(t, "HS2: … Log nennt die Anzahl", "1", has(linesAfter(appLog.String(), "highscore tournaments ended", 0), "count=1"))
	orga.postHTMX(t, timeEntriesURL, formValues("team_id", timeTeam1, "score", "1:14,000"))
	s.check(t, "HS2: Orga trägt auch nach dem Ende ein, Status bleibt beendet", "finished|HSSpieler1,HSSpieler3",
		s.tournamentStatus(t, timeCupID)+"|"+leaderboard(timeCupID))

	// ---------- Endzeit verschieben → läuft wieder ----------
	scheduleURL := timeCupAdminURL + "/schedule"
	result = orga.postHTMX(t, scheduleURL, formValues("shift_minutes", "-600"))
	s.check(t, "HS2: Endzeit in die Vergangenheit → Feldfehler (HTMX 200), bleibt beendet", "1|1|finished",
		has(result.Body, "Das neue Ende muss in der Zukunft liegen.")+"|"+result.hasStatus(http.StatusOK)+"|"+s.tournamentStatus(t, timeCupID))
	s.check(t, "HS2: Endzeit +120 min → Redirect, läuft wieder, Ende in der Zukunft", timeCupPageURL+"|running|t",
		orga.postHTMX(t, scheduleURL, formValues("shift_minutes", "120")).header("HX-Redirect")+"|"+s.tournamentStatus(t, timeCupID)+"|"+
			s.queryText(t, "SELECT submissions_end_at > now() + interval '110 minutes' FROM tournaments WHERE id=$1", timeCupID))
	s.check(t, "HS2: … Protokoll, Einreichen geht wieder", "1|200",
		s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE tournament_id=$1 AND action='schedule_shifted' AND details->>'is_submissions_end'='true' AND details->>'minutes'='120' AND details->>'is_later'='true' AND details->>'is_restarted'='true'", timeCupID)+"|"+
			submitScore(secondPlayer, timeCupID, "1:05,000"))

	// ---------- Höchstens 3 unbestätigte Einreichungen je Team ----------
	s.exec(t, "DELETE FROM tournament_highscore_entries WHERE team_id=$1", timeTeam3)
	for _, score := range []string{"1:01,000", "1:02,000", "1:03,000"} {
		submitScore(thirdPlayer, timeCupID, score)
	}
	s.check(t, "HS2: drei offene Einreichungen erlaubt", "3",
		s.queryText(t, "SELECT count(*) FROM tournament_highscore_entries WHERE team_id=$1 AND status='submitted'", timeTeam3))
	result = thirdPlayer.postHTMX(t, timeSubmitURL, formValues("score", "1:04,000"))
	s.check(t, "HS2: 4. offene Einreichung → Fehler am Formular (HTMX 200), Eingabe bleibt", "1|1|1",
		has(result.Body, "schon 3 Einträge, die noch nicht bestätigt")+"|"+result.hasStatus(http.StatusOK)+"|"+has(result.Body, `value="1:04,000"`))
	s.check(t, "HS2: … ohne HTMX 429, nichts gespeichert", "429|3",
		thirdPlayer.post(t, timeSubmitURL, formValues("score", "1:04,000")).code()+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_highscore_entries WHERE team_id=$1", timeTeam3))
	s.check(t, "HS2: anderes Team nicht betroffen", "200", submitScore(secondPlayer, timeCupID, "1:05,000"))
	confirmLatestEntry(timeCupAdminURL, timeCupID, timeTeam3)
	s.check(t, "HS2: nach einer Bestätigung geht die nächste Einreichung", "200|3",
		submitScore(thirdPlayer, timeCupID, "1:04,000")+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_highscore_entries WHERE team_id=$1 AND status='submitted'", timeTeam3))

	// ---------- Zurücksetzen löscht Einreichungen und Endzeit ----------
	orga.postHTMX(t, timeCupAdminURL+"/reset", formValues("reason", ""))
	s.check(t, "HS2: zurücksetzen → Anmeldephase, Einreichungen weg, Endzeit leer", "registration|0|t",
		s.tournamentStatus(t, timeCupID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_highscore_entries WHERE tournament_id=$1", timeCupID)+"|"+
			s.queryText(t, "SELECT submissions_end_at IS NULL FROM tournaments WHERE id=$1", timeCupID))

	// ---------- Welche Regel zuerst greift ----------
	s.testHighscoreRefusals(t, highscoreEventID, highscoreRefusalPeople{captain: firstPlayer, member: secondPlayer, guest: guestPlayer,
		captainUserID: firstPlayerID, memberUserID: secondPlayerID, otherTournamentTeamID: pointsTeam1, otherFormatPath: "/" + otherFormatTournamentPath})
}

// areSubmittedRowsFirst prüft die Reihenfolge der Admin-Einreichungen (Zustände
// der Zeilen von oben nach unten): Nach der ersten bestätigten oder abgelehnten
// Zeile darf keine eingereichte mehr folgen (das awk-Skript der Bash-Suite).
func areSubmittedRowsFirst(rowStatuses []string) bool {
	hasSeenReviewedRow := false
	for _, rowStatus := range rowStatuses {
		switch rowStatus {
		case "confirmed", "rejected":
			hasSeenReviewedRow = true
		case "submitted":
			if hasSeenReviewedRow {
				return false
			}
		}
	}
	return true
}
