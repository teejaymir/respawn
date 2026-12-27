//go:build e2e

package e2e

import (
	"context"
	"strconv"
	"strings"
	"testing"
)

// testTournamentDraw prüft den Status „ausgelost“ (Issue 130, Teil 5) in einem eigenen Event
// „Auslosungsparty“ (10.–12.8.2030): Auslosen entfernt und erstattet unvollständige Teams, legt
// den Baum mit den Zeitfenstern des Zeitplans (Umbauzeit, Pause) an und hält ihn öffentlich
// geheim; in „ausgelost“ gehen Anmeldung, Ergebnisse und Disqualifizieren nicht, aber Paarungen
// tauschen, Zeitplan verschieben und Hinweise; Auslosung zurücknehmen, Starten aus „ausgelost“
// (Benachrichtigungen erst jetzt), Löschen; Highscore hat keine Auslosung; Gegenproben der Route.
func (s *suite) testTournamentDraw(t *testing.T) {
	anonymous, gast, orga := s.anonymous, s.gastClient, s.orgaClient
	run := func() { s.application.RunNotificationTasks(context.Background(), s.appLogger) }

	// ---------- Vorlagen, Spieler, Event, Turniere ----------
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=AuslosungSolo&rules=fair&team_size=1&round_minutes=30&format=single_elimination"))
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=AuslosungPaare&rules=fair&team_size=2&round_minutes=30&format=single_elimination"))
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=AuslosungHighscore&rules=fair&team_size=1&round_minutes=30&format=highscore&score_kind=points&submission_minutes=90"))
	players, eventID := s.registerPaidPlayers(t, "Ziehung", "ziehung", 8, "Auslosungsparty")
	tournamentsURL := managementTournamentsURL(eventID)
	soloVersionID := s.templateVersionID(t, "AuslosungSolo")
	cupID := s.createTournament(t, eventID, soloVersionID, "Auslosung Cup", "2030-08-11T12:00", "8", "0")
	emptyCupID := s.createTournament(t, eventID, soloVersionID, "Auslosung Leer", "2030-08-11T12:00", "8", "0")
	pairsID := s.createTournament(t, eventID, s.templateVersionID(t, "AuslosungPaare"), "Auslosung Paare", "2030-08-11T12:00", "8", "1")
	highscoreID := s.createTournament(t, eventID, s.templateVersionID(t, "AuslosungHighscore"), "Auslosung Highscore", "2030-08-11T12:00", "8", "0")
	cupURL, pairsURL, highscoreURL := tournamentsURL+"/"+cupID, tournamentsURL+"/"+pairsID, tournamentsURL+"/"+highscoreID
	publicCupURL := publicTournamentsURL(eventID) + "/" + cupID
	publicPairsURL := publicTournamentsURL(eventID) + "/" + pairsID
	// playerClient meldet den Spieler mit dem Index in players an (E-Mail ziehung<Index+1>)
	playerClient := func(index int) *client {
		return s.loginPlayer(t, "ziehung"+strconv.Itoa(index+1)+"@example.org")
	}
	logCount := func(tournamentID, action string) string {
		return s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE tournament_id=$1 AND action=$2", tournamentID, action)
	}
	matchCount := func(tournamentID string) string {
		return s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1", tournamentID)
	}
	slotCount := func(tournamentID string) string {
		return s.queryText(t, "SELECT count(*) FROM tournament_time_slots WHERE tournament_id=$1", tournamentID)
	}
	// startEpoch liefert den Beginn des Turniers in Sekunden (Bezugspunkt für slotOffsets)
	startEpoch := func(tournamentID string) string {
		return s.queryText(t, "SELECT extract(epoch FROM starts_at)::bigint FROM tournaments WHERE id=$1", tournamentID)
	}
	// slotOffsets liefert die Anfänge der ersten beiden Zeitfenster in Minuten nach dem Bezugspunkt baseEpoch
	slotOffsets := func(tournamentID, baseEpoch string) string {
		return s.queryText(t, `SELECT string_agg(((extract(epoch FROM starts_at)::bigint - $2::bigint) / 60)::text, ',' ORDER BY time_slot)
			FROM tournament_time_slots WHERE tournament_id = $1 AND time_slot <= 2`, tournamentID, baseEpoch)
	}
	// atLeast sagt, ob die Zahl im Text mindestens minimum ist
	atLeast := func(text string, minimum int) string {
		number, err := strconv.Atoi(text)
		if err != nil {
			t.Fatalf("keine zahl: %q", text)
		}
		return boolText(number >= minimum)
	}
	spentTokens := func(userID string) string {
		return s.queryText(t, "SELECT COALESCE(sum(tokens_paid), 0) FROM tournament_entries WHERE event_id=$1 AND user_id=$2", eventID, userID)
	}

	// Cup: vier Einzelspieler (Spieler 1–4), Leer: niemand, Highscore: zwei Spieler
	var cupTeamIDs []string
	for i := 0; i < 4; i++ {
		cupTeamIDs = append(cupTeamIDs, s.addSoloTeam(t, cupID, eventID, players[i], "0"))
	}
	s.addSoloTeam(t, highscoreID, eventID, players[0], "0")
	s.addSoloTeam(t, highscoreID, eventID, players[1], "0")
	// Paare: drei vollständige Teams (Spieler 1–6) und ein unvollständiges (Spieler 7), je 1 Token
	var pairTeamIDs []string
	for pair := 0; pair < 3; pair++ {
		teamID := s.queryText(t, "INSERT INTO tournament_teams (tournament_id, name, captain_user_id, join_password) VALUES ($1, $2, $3, 'Abcdefgh1234') RETURNING id",
			pairsID, "Paar"+strconv.Itoa(pair+1), players[pair*2])
		s.exec(t, "INSERT INTO tournament_entries (tournament_id, team_id, event_id, user_id, tokens_paid) VALUES ($1, $2, $3, $4, 1), ($1, $2, $3, $5, 1)",
			pairsID, teamID, eventID, players[pair*2], players[pair*2+1])
		pairTeamIDs = append(pairTeamIDs, teamID)
	}
	incompleteTeamID := s.queryText(t, "INSERT INTO tournament_teams (tournament_id, name, captain_user_id, join_password) VALUES ($1, 'Halb', $2, 'Abcdefgh1234') RETURNING id", pairsID, players[6])
	s.exec(t, "INSERT INTO tournament_entries (tournament_id, team_id, event_id, user_id, tokens_paid) VALUES ($1, $2, $3, $4, 1)", pairsID, incompleteTeamID, eventID, players[6])

	// ---------- Vor dem Auslosen: Knopf „Auslosen“ statt „Turnier starten“, Highscore startet direkt ----------
	page := orga.get(t, cupURL).Body
	s.check(t, "Anmeldephase: Knopf Auslosen, kein Starten", "1|0", has(page, `hx-post="`+cupURL+`/draw"`)+"|"+has(page, `hx-post="`+cupURL+`/start"`))
	page = orga.get(t, highscoreURL).Body
	s.check(t, "Highscore: Knopf Turnier starten, kein Auslosen", "1|0", has(page, `hx-post="`+highscoreURL+`/start"`)+"|"+has(page, `/draw"`))

	// ---------- Gegenproben der Route ----------
	s.check(t, "Auslosen ohne Login: Weiterleitung zum Login", "303|1", anonymous.post(t, cupURL+"/draw", nil).code()+"|"+
		has(anonymous.postHTMX(t, cupURL+"/draw", nil).header("HX-Redirect"), "/login"))
	s.check(t, "Auslosen ohne Recht: 403", "403", gast.postHTMX(t, cupURL+"/draw", nil).code())
	s.check(t, "Auslosen: unbekanntes Turnier und Turnier eines anderen Events 404", "404|404",
		orga.postHTMX(t, tournamentsURL+"/999999/draw", nil).code()+"|"+orga.postHTMX(t, managementTournamentsURL(s.eventID)+"/"+cupID+"/draw", nil).code())
	s.check(t, "Auslosen ohne Teams → 409, nichts geändert", "409|registration|0",
		orga.postHTMX(t, tournamentsURL+"/"+emptyCupID+"/draw", nil).code()+"|"+s.tournamentStatus(t, emptyCupID)+"|"+matchCount(emptyCupID))
	s.check(t, "Highscore: Auslosen → 409, unverändert", "409|registration|0",
		orga.postHTMX(t, highscoreURL+"/draw", nil).code()+"|"+s.tournamentStatus(t, highscoreID)+"|"+matchCount(highscoreID))
	s.check(t, "Nichts passiert bei den Gegenproben", "registration|registration|0|0", s.tournamentStatus(t, cupID)+"|"+s.tournamentStatus(t, pairsID)+"|"+matchCount(cupID)+"|"+matchCount(pairsID))

	// ---------- Paare: Auslosen entfernt und erstattet das unvollständige Team ----------
	orga.postHTMX(t, pairsURL+"/seeding", formValues("team_id", pairTeamIDs[0]))
	orga.postHTMX(t, pairsURL+"/schedule/settings", formValues("round_minutes", "45", "changeover_minutes", "15"))
	s.check(t, "Vor dem Auslosen: Token des unvollständigen Teams gebucht", "1", spentTokens(players[6]))
	result := orga.postHTMX(t, pairsURL+"/draw", nil)
	s.check(t, "Paare auslosen → Seite, Status ausgelost", pairsURL+"|drawn", result.header("HX-Redirect")+"|"+s.tournamentStatus(t, pairsID))
	s.check(t, "… drei Teams bleiben, das unvollständige ist weg und erstattet", "3|0|0", s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE tournament_id=$1", pairsID)+"|"+
		s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE id=$1", incompleteTeamID)+"|"+spentTokens(players[6]))
	s.check(t, "… Baum angelegt, Zeitfenster folgen dem Zeitplan (45 + 15)", "1|0,60", atLeast(matchCount(pairsID), 3)+"|"+slotOffsets(pairsID, startEpoch(pairsID)))
	s.check(t, "… Setzliste bleibt auf dem Team", "1", s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE id=$1 AND seeding_position IS NOT NULL", pairTeamIDs[0]))
	s.check(t, "… Protokoll: ausgelost mit Setzliste und Zahlen, nicht gestartet", "1|0|1|1|1", strings.Join([]string{
		logCount(pairsID, "drawn"), logCount(pairsID, "started"),
		s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE tournament_id=$1 AND action='drawn' AND details->>'team_count'='3' AND details->>'removed_count'='1'", pairsID),
		s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE tournament_id=$1 AND action='drawn' AND details->'seeded_teams' IS NOT NULL", pairsID),
		has(orga.get(t, pairsURL).Body, "Turnier ausgelost (3 Teams, 1 unvollständige entfernt).")}, "|"))
	s.check(t, "Nochmal auslosen → 409", "409", orga.postHTMX(t, pairsURL+"/draw", nil).code())

	// ---------- Paare in „ausgelost“: Anmeldung, Bearbeiten, Teams und Zeitplan sind zu ----------
	page = orga.get(t, pairsURL).Body
	s.check(t, "Seite der Orga: Status ausgelost, Baum, Starten, Auslosung zurücknehmen; keine Setzliste, keine Teamformulare", "1|1|1|1|0|0|0|0", strings.Join([]string{
		has(page, "<dd>ausgelost</dd>"), has(page, `id="tournament-bracket"`), has(page, `hx-post="`+pairsURL+`/start"`), has(page, "Auslosung zurücknehmen"),
		has(page, `hx-post="`+pairsURL+`/draw"`), has(page, `id="tournament-seeding"`), has(page, `href="`+pairsURL+`/edit"`), has(page, `hx-delete="`+pairsURL+`/teams/`)}, "|"))
	s.check(t, "Orga: Team entfernen, Teilnehmer eintragen, Team anlegen, Bearbeiten, Setzliste → 409 (Zeitplan und Pause gehen in „ausgelost“, siehe Turnier-Zeitplan)", "409|409|409|409|409", strings.Join([]string{
		orga.deleteHTMX(t, pairsURL+"/teams/"+pairTeamIDs[1]).code(),
		orga.deleteHTMX(t, pairsURL+"/entries/"+players[2]).code(),
		orga.postHTMX(t, pairsURL+"/teams", formValues("name", "Neu", "captain_user_id", players[7])).code(),
		orga.get(t, pairsURL+"/edit").code(),
		orga.postHTMX(t, pairsURL+"/seeding", formValues("team_id", pairTeamIDs[1])).code()}, "|"))
	outsider := playerClient(7)
	s.check(t, "Öffentlich: Team gründen, Beitreten, Austreten → 409", "409|409|409", strings.Join([]string{
		outsider.postHTMX(t, publicPairsURL+"/teams", formValues("name", "Spaet")).code(),
		outsider.postHTMX(t, publicPairsURL+"/teams/"+pairTeamIDs[0]+"/members", formValues("team_password", "Abcdefgh1234")).code(),
		playerClient(1).deleteHTMX(t, publicPairsURL+"/teams/"+pairTeamIDs[0]+"/members/"+players[1]).code()}, "|"))
	s.check(t, "Nach den Gegenproben: drei Teams, sechs Einträge", "3|6", s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE tournament_id=$1", pairsID)+"|"+
		s.queryText(t, "SELECT count(*) FROM tournament_entries WHERE tournament_id=$1", pairsID))
	s.check(t, "Disqualifizieren in „ausgelost“ → 409, Seite des Teams ohne Formular", "409|0", orga.postHTMX(t, pairsURL+"/teams/"+pairTeamIDs[1]+"/disqualification", formValues("reason", "x")).code()+"|"+
		has(orga.get(t, pairsURL+"/teams/"+pairTeamIDs[1]).Body, `/disqualification"`))
	s.check(t, "Team umbenennen und Kapitän ändern gehen in „ausgelost“", "200|200|1", strings.Join([]string{
		orga.postHTMX(t, pairsURL+"/teams/"+pairTeamIDs[1]+"/name", formValues("name", "Umbenannt")).code(),
		orga.postHTMX(t, pairsURL+"/teams/"+pairTeamIDs[1]+"/captain", formValues("captain_user_id", players[3])).code(),
		s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE id=$1 AND name='Umbenannt' AND captain_user_id=$2", pairTeamIDs[1], players[3])}, "|"))
	s.check(t, "Absagen in „ausgelost“ → 409 (stattdessen zurücknehmen oder löschen)", "409|drawn", orga.postHTMX(t, pairsURL+"/cancellation", formValues("reason", "x")).code()+"|"+s.tournamentStatus(t, pairsID))

	// ---------- Auslosung zurücknehmen: Anmeldephase, Setzliste bleibt, entferntes Team bleibt weg ----------
	tooLongReason := orga.postHTMX(t, pairsURL+"/reset", formValues("reason", tooLongText))
	s.check(t, "Zurücknehmen mit zu langer Begründung → Feldfehler, bleibt ausgelost", "200|drawn", tooLongReason.code()+"|"+s.tournamentStatus(t, pairsID))
	result = orga.postHTMX(t, pairsURL+"/reset", formValues("reason", "Falsche Teams"))
	s.check(t, "Auslosung zurücknehmen → Seite, Anmeldephase", pairsURL+"|registration", result.header("HX-Redirect")+"|"+s.tournamentStatus(t, pairsID))
	s.check(t, "… Baum und Zeitfenster weg, Teams und Setzliste bleiben, das entfernte Team bleibt entfernt", "0|0|3|1|0", strings.Join([]string{
		matchCount(pairsID), slotCount(pairsID), s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE tournament_id=$1", pairsID),
		s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE id=$1 AND seeding_position IS NOT NULL", pairTeamIDs[0]),
		s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE id=$1", incompleteTeamID)}, "|"))
	s.check(t, "… Protokoll: Auslosung zurückgenommen mit Begründung", "1|0|1", logCount(pairsID, "draw_withdrawn")+"|"+logCount(pairsID, "tournament_reset")+"|"+
		has(orga.get(t, pairsURL).Body, "Auslosung zurückgenommen – zurück in der Anmeldephase."))
	s.check(t, "Zurücknehmen in der Anmeldephase → 409", "409", orga.postHTMX(t, pairsURL+"/reset", nil).code())

	// ---------- Paare: wieder auslosen, dann löschen (Tokens erstattet) ----------
	orga.postHTMX(t, pairsURL+"/draw", nil)
	s.check(t, "Erneut ausgelost", "drawn|2", s.tournamentStatus(t, pairsID)+"|"+logCount(pairsID, "drawn"))
	s.check(t, "Löschen in „ausgelost“ → Tokens erstattet", "1|0|0|0", strings.Join([]string{
		boolText(orga.deleteHTMX(t, pairsURL).code() == "200"), s.queryText(t, "SELECT count(*) FROM tournaments WHERE id=$1", pairsID),
		s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1", pairsID), spentTokens(players[0])}, "|"))

	// ---------- Cup: auslosen mit Umbauzeit und Pause ----------
	orga.postHTMX(t, cupURL+"/schedule/settings", formValues("round_minutes", "45", "changeover_minutes", "15"))
	orga.postHTMX(t, cupURL+"/schedule/breaks", formValues("break_name", "Abendessen", "break_starts_at", "2030-08-11T12:50", "break_ends_at", "2030-08-11T13:20"))
	result = orga.postHTMX(t, cupURL+"/draw", nil)
	s.check(t, "Cup auslosen → Seite, Status ausgelost", cupURL+"|drawn", result.header("HX-Redirect")+"|"+s.tournamentStatus(t, cupID))
	cupStartEpoch := startEpoch(cupID)
	s.check(t, "… Halbfinale, Finale, Platz 3; Zeitfenster 12:00 und 13:20 (nach der Pause)", "1|0,80", atLeast(matchCount(cupID), 3)+"|"+slotOffsets(cupID, cupStartEpoch))
	s.check(t, "… kein Eintrag „gestartet“, kein Spiel entschieden", "0|0", logCount(cupID, "started")+"|"+
		s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND status NOT IN ('pending', 'bye')", cupID))

	// ---------- Öffentlich: wie geschlossene Anmeldung, ohne Baum ----------
	for _, viewer := range []struct {
		name   string
		client *client
	}{{"anonym", anonymous}, {"Teilnehmer", playerClient(0)}, {"Gast", gast}} {
		page = viewer.client.get(t, publicCupURL).Body
		s.check(t, "Turnierseite ("+viewer.name+"): Anmeldung geschlossen, Startzeit, kein Baum, kein Zeitplan, kein „ausgelost“", "1|1|0|0|0|0|0", strings.Join([]string{
			has(page, "Anmeldung geschlossen"), has(page, "So 11.08., 12:00"), has(page, `id="tournament-bracket"`), has(page, "Halbfinale"),
			has(page, "Finale"), has(page, "ausgelost"), has(page, "So 11.08., 13:20")}, "|"))
	}
	page = anonymous.get(t, "/events/"+eventID).Body
	s.check(t, "Event-Seite: Turnier als „Anmeldung geschlossen“, nicht als „ausgelost“", "1|0", has(page, "Anmeldung geschlossen")+"|"+has(page, "ausgelost"))
	// "Meine LAN" shows a drawn tournament like one with closed registration: status and start time,
	// no pairings and no label "ausgelost" (the dashboard template has its own status branches)
	dashboardResponse := playerClient(0).get(t, "/dashboard")
	s.check(t, "Meine LAN: ausgelostes Turnier als „Anmeldung geschlossen“ mit Startzeit, ohne Baum und ohne „ausgelost“", "200|1|1|0|0|0",
		dashboardResponse.code()+"|"+has(dashboardResponse.Body, "Anmeldung geschlossen")+"|"+has(dashboardResponse.Body, "Start So 11.08., 12:00")+"|"+
			has(dashboardResponse.Body, "ausgelost")+"|"+has(dashboardResponse.Body, "Halbfinale")+"|"+has(dashboardResponse.Body, "Nächstes Spiel"))
	s.check(t, "Anmelden, Abmelden → 409", "409|409", playerClient(5).postHTMX(t, publicCupURL+"/registration", nil).code()+"|"+
		playerClient(0).deleteHTMX(t, publicCupURL+"/registration").code())
	s.check(t, "Orga: Teilnehmer eintragen → 409", "409", orga.postHTMX(t, cupURL+"/entries", formValues("user_id", players[5])).code())

	// ---------- Orga in „ausgelost“: Baum sichtbar, Paarungen tauschen, Zeitplan verschieben, Hinweise ----------
	page = orga.get(t, cupURL).Body
	s.check(t, "Seite der Orga: Baum mit Halbfinale, Hinweis zur Auslosung, Tauschen angeboten, Starten", "1|1|1|1", strings.Join([]string{
		has(page, `id="tournament-bracket"`), has(page, "Das Turnier ist ausgelost"), has(page, `name="first_team_id"`), has(page, `hx-post="`+cupURL+`/start"`)}, "|"))
	semiFinalMatchID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND stage='bracket' AND round=1 ORDER BY position LIMIT 1", cupID)
	otherSemiFinalID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND stage='bracket' AND round=1 ORDER BY position OFFSET 1 LIMIT 1", cupID)
	requireID(t, "Halbfinale", semiFinalMatchID)
	requireID(t, "zweites Halbfinale", otherSemiFinalID)
	firstTeamID := s.queryText(t, "SELECT team1_id FROM tournament_matches WHERE id=$1", semiFinalMatchID)
	secondTeamID := s.queryText(t, "SELECT team1_id FROM tournament_matches WHERE id=$1", otherSemiFinalID)
	result = orga.postHTMX(t, cupURL+"/swap", formValues("first_team_id", firstTeamID, "second_team_id", secondTeamID))
	s.check(t, "Paarungen tauschen in „ausgelost“", cupURL+"|"+secondTeamID+"|"+firstTeamID+"|drawn|1", strings.Join([]string{
		result.header("HX-Redirect"), s.queryText(t, "SELECT team1_id FROM tournament_matches WHERE id=$1", semiFinalMatchID),
		s.queryText(t, "SELECT team1_id FROM tournament_matches WHERE id=$1", otherSemiFinalID), s.tournamentStatus(t, cupID), logCount(cupID, "pairings_swapped")}, "|"))
	result = orga.postHTMX(t, cupURL+"/schedule", curlForm(t, "from_time_slot=1&shift_minutes=10"))
	s.check(t, "Zeitplan verschieben in „ausgelost“", cupURL+"|10,90|drawn", result.header("HX-Redirect")+"|"+slotOffsets(cupID, cupStartEpoch)+"|"+s.tournamentStatus(t, cupID))
	// Der Beginn des Turniers wandert mit der ersten Runde; die Abstände bleiben also relativ zum alten Beginn
	s.check(t, "… Beginn des Turniers verschoben", "1", s.queryText(t, "SELECT count(*) FROM tournaments WHERE id=$1 AND starts_at = (SELECT starts_at FROM tournament_time_slots WHERE tournament_id=$1 AND time_slot=1)", cupID))
	orga.postHTMX(t, cupURL+"/schedule", curlForm(t, "from_time_slot=1&shift_minutes=-10"))
	s.check(t, "Zeitplan zurückverschoben", "0,80", slotOffsets(cupID, cupStartEpoch))
	matchURL := cupURL + "/matches/" + semiFinalMatchID
	orga.postHTMX(t, matchURL+"/note", formValues("note", "Tisch 4"))
	s.check(t, "Hinweis zum Spiel in „ausgelost“", "1", s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE id=$1 AND note='Tisch 4'", semiFinalMatchID))
	page = orga.get(t, matchURL).Body
	s.check(t, "Seite des Spiels: Hinweisformular, kein Ergebnisformular", "1|0|0", has(page, `matches/`+semiFinalMatchID+`/note"`)+"|"+has(page, `matches/`+semiFinalMatchID+`/score"`)+"|"+has(page, `matches/`+semiFinalMatchID+`/walkover"`))

	// ---------- Ergebnisse und Eingriffe der Wettkampfphase sind zu ----------
	// Nach dem Tausch steht ein anderes Team im Spiel: Es meldet dessen Captain, sonst hieße die Ablehnung „nicht im Spiel“
	captainClient := s.loginPlayer(t, s.queryText(t, `SELECT users.email FROM tournament_matches JOIN tournament_teams ON tournament_teams.id = tournament_matches.team1_id
		JOIN users ON users.id = tournament_teams.captain_user_id WHERE tournament_matches.id = $1`, semiFinalMatchID))
	firstCaptainTeamID := s.queryText(t, "SELECT team1_id FROM tournament_matches WHERE id=$1", semiFinalMatchID)
	s.check(t, "Ergebnis melden, eintragen, bestätigen, kampflos, zurücksetzen → 409 geschlossen", "409 1|409 1|409 1|409 1|409 1", refusals(matchClosedMessage,
		captainClient.postHTMX(t, publicCupURL+"/matches/"+semiFinalMatchID+"/report", curlForm(t, "own_score=1&opponent_score=0")),
		s.postMatchWithoutPage(t, orga, matchURL+"/score", curlForm(t, "score1=1&score2=0")),
		s.postMatchWithoutPage(t, orga, matchURL+"/confirm", nil),
		s.postMatchWithoutPage(t, orga, matchURL+"/walkover", formValues("winner_team_id", firstCaptainTeamID)),
		s.postMatchWithoutPage(t, orga, matchURL+"/reset", nil)))
	s.check(t, "… auch ohne Paarung: geschlossen kommt vor veraltet", "409 1|409 1|409 1|409 1", refusals(matchClosedMessage,
		orga.postHTMX(t, matchURL+"/score", curlForm(t, "score1=1&score2=0")), orga.postHTMX(t, matchURL+"/confirm", nil),
		orga.postHTMX(t, matchURL+"/walkover", formValues("winner_team_id", firstCaptainTeamID)), orga.postHTMX(t, matchURL+"/reset", nil)))
	s.check(t, "Disqualifizieren, Absagen, Schweizer Runde, K.-o.-Runde → 409", "409|409|409|409", strings.Join([]string{
		orga.postHTMX(t, cupURL+"/teams/"+cupTeamIDs[0]+"/disqualification", formValues("reason", "x")).code(),
		orga.postHTMX(t, cupURL+"/cancellation", formValues("reason", "x")).code(),
		orga.postHTMX(t, cupURL+"/swiss-rounds", nil).code(),
		orga.postHTMX(t, cupURL+"/playoff", nil).code()}, "|"))
	s.check(t, "Nichts wurde gespielt oder disqualifiziert", "0|0", s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND (status NOT IN ('pending', 'bye') OR score1 IS NOT NULL)", cupID)+"|"+
		s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE tournament_id=$1 AND is_disqualified", cupID))

	// ---------- Keine Benachrichtigung und keine Ankündigung vor dem Start ----------
	s.exec(t, "UPDATE tournaments SET starts_at = now() - interval '1 hour' WHERE id=$1", cupID)
	s.exec(t, "UPDATE tournament_time_slots SET starts_at = now() - interval '1 hour' WHERE tournament_id=$1 AND time_slot=1", cupID)
	page = orga.get(t, cupURL).Body
	s.check(t, "Startzeit vorbei: Hinweis auf der Seite der Orga", "1", has(page, "Die Startzeit ist vorbei – das Turnier ist noch nicht gestartet."))
	run()
	run()
	s.check(t, "Auch mit vergangener Startzeit: keine Nachricht, keine Ankündigung, öffentlich weiter ohne Baum", "0|0|0", strings.Join([]string{
		s.queryText(t, "SELECT count(*) FROM notification_messages WHERE tournament_id=$1", cupID),
		s.queryText(t, "SELECT count(*) FROM notification_match_announcements WHERE match_id IN (SELECT id FROM tournament_matches WHERE tournament_id=$1)", cupID),
		has(anonymous.get(t, publicCupURL).Body, `id="tournament-bracket"`)}, "|"))

	// ---------- Starten aus „ausgelost“: nur der Status wechselt, der Baum wird öffentlich ----------
	teamsBefore := s.queryText(t, "SELECT string_agg(team1_id::text || '-' || COALESCE(team2_id::text, ''), ',' ORDER BY id) FROM tournament_matches WHERE tournament_id=$1", cupID)
	s.check(t, "Starten gegenprobe: ohne Login, ohne Recht", "303|403", anonymous.post(t, cupURL+"/start", nil).code()+"|"+gast.postHTMX(t, cupURL+"/start", nil).code())
	result = orga.postHTMX(t, cupURL+"/start", nil)
	s.check(t, "Starten → Seite, Status läuft", cupURL+"|running", result.header("HX-Redirect")+"|"+s.tournamentStatus(t, cupID))
	s.check(t, "… Paarungen unverändert, Protokoll „gestartet“ mit 4 Teams ohne Setzliste", teamsBefore+"|1|1|0", strings.Join([]string{
		s.queryText(t, "SELECT string_agg(team1_id::text || '-' || COALESCE(team2_id::text, ''), ',' ORDER BY id) FROM tournament_matches WHERE tournament_id=$1", cupID),
		logCount(cupID, "started"), s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE tournament_id=$1 AND action='started' AND details->>'team_count'='4'", cupID),
		s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE tournament_id=$1 AND action='started' AND details->'seeded_teams' IS NOT NULL", cupID)}, "|"))
	page = anonymous.get(t, publicCupURL).Body
	s.check(t, "Öffentlich: Baum sichtbar, Status läuft", "1|1", has(page, "Halbfinale")+"|"+has(page, "läuft"))
	s.check(t, "Starten, Auslosen, Zurücknehmen im laufenden Turnier → 409", "409|409", orga.postHTMX(t, cupURL+"/start", nil).code()+"|"+orga.postHTMX(t, cupURL+"/draw", nil).code())
	s.check(t, "Ergebnisse gehen jetzt", "200", orga.postMatchForm(t, matchURL+"/score", curlForm(t, "score1=2&score2=1")).code())

	// ---------- Highscore: keine Auslosung, direkter Start wie bisher ----------
	result = orga.postHTMX(t, highscoreURL+"/start", nil)
	s.check(t, "Highscore starten → Seite, läuft, Ende der Einreichzeit gesetzt", highscoreURL+"|running|1", result.header("HX-Redirect")+"|"+s.tournamentStatus(t, highscoreID)+"|"+
		s.queryText(t, "SELECT count(*) FROM tournaments WHERE id=$1 AND submissions_end_at IS NOT NULL", highscoreID))
	s.check(t, "Highscore: kein Eintrag „ausgelost“, einer „gestartet“", "0|1", logCount(highscoreID, "drawn")+"|"+logCount(highscoreID, "started"))
}
