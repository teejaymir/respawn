//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// testSwissSystem prüft das Schweizer System in einem eigenen Event „Schweizparty“:
//   - Ablauf A: Vorlage SchweizEndtabelle (3 Runden fest, nur Endtabelle), sechs
//     Spieler – Mindestzahl, Tausch, Meldung, Auslosen ohne Wiederholung, Ende, Korrektur.
//   - Ablauf C: Vorlage SchweizZuGross – mehr K.-o.-Teams als Teams.
//   - Ablauf B: Vorlage SchweizKO (Runden automatisch, Top 4 im K.-o., Remis
//     erlaubt), fünf Spieler – Freilos, Remis, K.-o.-Runde nach Rang, Zurücksetzen.
func (s *suite) testSwissSystem(t *testing.T) {
	anonymous, orga := s.anonymous, s.orgaClient

	// ---------- Vorlagen, Spieler, Event, Turniere ----------
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=SchweizEndtabelle&rules=fair&team_size=1&round_minutes=30&format=swiss&group_size=4&advancing_per_group=2&swiss_round_count=3&playoff_team_count=0"))
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=SchweizKO&rules=fair&team_size=1&round_minutes=30&format=swiss&allows_draws=1&group_size=4&advancing_per_group=2&swiss_round_count=0&playoff_team_count=4"))
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=SchweizZuGross&rules=fair&team_size=1&round_minutes=30&format=swiss&group_size=4&advancing_per_group=2&swiss_round_count=0&playoff_team_count=8"))
	finalTableVersionID := s.templateVersionID(t, "SchweizEndtabelle")                                                // $SWV1
	playoffVersionID := s.templateVersionID(t, "SchweizKO")                                                           // $SWV2
	tooLargeVersionID := s.templateVersionID(t, "SchweizZuGross")                                                     // $SWV3
	swissPlayers, swissEventID := s.registerPaidPlayers(t, "Schweizer", "schweizer", 6, "Schweizparty")               // SWU[…], $TEVSW
	tournamentsURL := managementTournamentsURL(swissEventID)                                                          // $TBSW
	cupAID := s.createTournament(t, swissEventID, finalTableVersionID, "Schweiz Cup A", "2030-08-11T12:00", "8", "0") // $TSWA
	cupBID := s.createTournament(t, swissEventID, playoffVersionID, "Schweiz Cup B", "2030-08-11T12:00", "8", "0")    // $TSWB
	cupCID := s.createTournament(t, swissEventID, tooLargeVersionID, "Schweiz Cup C", "2030-08-11T12:00", "8", "0")   // $TSWC
	cupAURL, cupBURL, cupCURL := tournamentsURL+"/"+cupAID, tournamentsURL+"/"+cupBID, tournamentsURL+"/"+cupCID
	publicCupAURL := publicTournamentsURL(swissEventID) + "/" + cupAID
	cupAPageURL := "/management/events/" + swissEventID + "/tournaments/" + cupAID
	cupBPageURL := "/management/events/" + swissEventID + "/tournaments/" + cupBID

	// addPlayer trägt einen Spieler als Ein-Personen-Team ein (swentry der Bash-Suite)
	addPlayer := func(tournamentID string, index int) {
		s.addSoloTeam(t, tournamentID, swissEventID, swissPlayers[index], "0")
	}
	// playOpenSwissMatches trägt alle offenen Schweizer Spiele ein: Team 1 gewinnt
	// 2:1 (swplay der Bash-Suite, feste Obergrenze)
	playOpenSwissMatches := func(tournamentID string) {
		for attempt := 1; attempt <= 10; attempt++ {
			nextMatchID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND stage='swiss' AND status IN ('pending','reported') ORDER BY time_slot, id LIMIT 1", tournamentID)
			if nextMatchID == "" {
				return
			}
			orga.postMatchForm(t, tournamentsURL+"/"+tournamentID+"/matches/"+nextMatchID+"/score", curlForm(t, "score1=2&score2=1"))
		}
	}
	// repeatedPairings zählt Paarungen, die es mehr als einmal gibt (swrepeats)
	repeatedPairings := func(tournamentID string) string {
		return s.queryText(t, "SELECT count(*) FROM (SELECT least(team1_id, team2_id), greatest(team1_id, team2_id) FROM tournament_matches WHERE tournament_id=$1 AND stage='swiss' AND team2_id IS NOT NULL GROUP BY 1, 2 HAVING count(*) > 1) d", tournamentID)
	}
	matchCount := func(tournamentID string) string {
		return s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1", tournamentID)
	}

	// ---------- Ablauf A – Mindestzahl, Start, Runde 1 ----------
	for i := 0; i <= 2; i++ {
		addPlayer(cupAID, i)
	}
	result := orga.postHTMX(t, cupAURL+"/start", nil)
	s.check(t, "Schweiz: 3 Teams → 409 mit Hinweis", "1|1|registration",
		has(result.Body, "mindestens 4 vollständige Teams")+"|"+result.hasStatus(http.StatusConflict)+"|"+s.tournamentStatus(t, cupAID))
	for i := 3; i <= 5; i++ {
		addPlayer(cupAID, i)
	}
	s.check(t, "Schweiz: Start → Seite", cupAPageURL, orga.postHTMX(t, cupAURL+"/start", nil).header("HX-Redirect"))
	s.check(t, "Schweiz: 3 Runden, Runde 1 mit 3 Spielen, 1 Zeitfenster, Lose 1–6, keine Verweise (SQL)", "running|3|3|1|6|0", strings.Join([]string{
		s.tournamentStatus(t, cupAID),
		s.queryText(t, "SELECT swiss_round_count FROM tournaments WHERE id=$1", cupAID),
		s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND stage='swiss' AND round=1 AND time_slot=1 AND status='pending'", cupAID),
		s.queryText(t, "SELECT count(*) FROM tournament_time_slots WHERE tournament_id=$1", cupAID),
		s.queryText(t, "SELECT count(DISTINCT seed) FROM tournament_teams WHERE tournament_id=$1 AND seed BETWEEN 1 AND 6", cupAID),
		s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND winner_next_match_id IS NOT NULL", cupAID)}, "|"))
	page := orga.get(t, cupAURL).Body
	s.check(t, "Schweiz: Admin-Seite mit Tabelle (Buchholz), Runde, Zeitfenster, ohne Knöpfe", "1|1|1|1|1|0|0", strings.Join([]string{
		has(page, `<h2 class="card__title">Schweizer System</h2>`),
		has(page, `title="Buchholz: Summe der Punkte der Gegner">Buchh.</th>`),
		has(page, `class="table-wrap"`),
		has(page, `<h4 class="tournament-group__round-title">Schweizer Runde 1 `),
		has(page, `<option value="1">Schweizer Runde 1 – `),
		has(page, "Nächste Runde auslosen"),
		has(page, "K.-o.-Runde starten")}, "|"))
	result = orga.postHTMX(t, cupAURL+"/swiss-rounds", nil)
	s.check(t, "Schweiz: nächste Runde zu früh → 409, nichts ausgelost", "1|1|3",
		has(result.Body, "erst ausgelost, wenn alle Spiele der bisherigen Runden entschieden sind")+"|"+result.hasStatus(http.StatusConflict)+"|"+matchCount(cupAID))
	s.check(t, "Schweiz: K.-o.-Runde ohne K.-o.-Teams → 409", "1|409",
		has(orga.postHTMX(t, cupAURL+"/playoff", nil).Body, "keine K.-o.-Runde")+"|"+orga.postHTMX(t, cupAURL+"/playoff", nil).code())

	// ---------- Tausch in der laufenden Runde ----------
	firstMatchID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND round=1 AND position=0", cupAID)  // $SWM1
	secondMatchID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND round=1 AND position=1", cupAID) // $SWM2
	requireID(t, "SWM1", firstMatchID)
	requireID(t, "SWM2", secondMatchID)
	firstMatchTeam1 := s.queryText(t, "SELECT team1_id FROM tournament_matches WHERE id=$1", firstMatchID)   // $SWX
	secondMatchTeam2 := s.queryText(t, "SELECT team2_id FROM tournament_matches WHERE id=$1", secondMatchID) // $SWY
	firstMatchTeam2 := s.queryText(t, "SELECT team2_id FROM tournament_matches WHERE id=$1", firstMatchID)   // $SWX2
	requireID(t, "SWX", firstMatchTeam1)
	requireID(t, "SWY", secondMatchTeam2)
	requireID(t, "SWX2", firstMatchTeam2)
	swapURL := cupAURL + "/swap"
	s.check(t, "Schweiz: Tausch-Auswahl nennt Runde und Spiel", "1|1",
		has(orga.get(t, cupAURL).Body, "(Schweizer Runde 1 · Spiel 1)</option>")+"|"+has(orga.get(t, cupAURL).Body, "(Schweizer Runde 1 · Spiel 3)</option>"))
	s.check(t, "Schweiz: Tausch im selben Spiel → 409", "409",
		orga.postHTMX(t, swapURL, formValues("first_team_id", firstMatchTeam1, "second_team_id", firstMatchTeam2)).code())
	s.check(t, "Schweiz: Tausch zwischen Spielen der laufenden Runde → Redirect", cupAPageURL,
		orga.postHTMX(t, swapURL, formValues("first_team_id", firstMatchTeam1, "second_team_id", secondMatchTeam2)).header("HX-Redirect"))
	s.check(t, "Schweiz: … Teams getauscht (SQL)", secondMatchTeam2+"|"+firstMatchTeam1,
		s.queryText(t, "SELECT team1_id FROM tournament_matches WHERE id=$1", firstMatchID)+"|"+
			s.queryText(t, "SELECT team2_id FROM tournament_matches WHERE id=$1", secondMatchID))

	// ---------- Öffentlich: Spieler meldet sein Spiel der Runde 1 ----------
	captainEmail := s.queryText(t, "SELECT u.email FROM tournament_teams t JOIN users u ON u.id=t.captain_user_id WHERE t.id=$1", secondMatchTeam2) // $SWCAPMAIL
	swissCaptain := s.loginPlayer(t, captainEmail)                                                                                                  // $D/schweizer
	page = swissCaptain.get(t, publicCupAURL).Body
	s.check(t, "Schweiz: öffentlich Tabelle, Runde und eigenes Spiel zum Melden", "1|1|1|1", strings.Join([]string{
		has(page, `class="table tournament-standings"`), has(page, "Schweizer Runde 1 "), has(page, "Dein Spiel (Schweizer Runde 1)"),
		countLines(page, `class="tournament-report__form"`)}, "|"))
	reportURL := publicCupAURL + "/matches/" + firstMatchID + "/report"
	swissCaptain.postMatchForm(t, reportURL, curlForm(t, "own_score=1&opponent_score=1"))
	s.check(t, "Schweiz ohne Remis: Gleichstand melden abgelehnt", "pending", s.queryText(t, "SELECT status FROM tournament_matches WHERE id=$1", firstMatchID))
	swissCaptain.postMatchForm(t, reportURL, curlForm(t, "own_score=3&opponent_score=0"))
	reportedStatus := s.queryText(t, "SELECT status FROM tournament_matches WHERE id=$1", firstMatchID)
	orga.postMatchForm(t, cupAURL+"/matches/"+firstMatchID+"/confirm", nil)
	s.check(t, "Schweiz: Meldung und Bestätigung", "reported|confirmed|"+secondMatchTeam2,
		reportedStatus+"|"+s.queryText(t, "SELECT status||'|'||winner_team_id FROM tournament_matches WHERE id=$1", firstMatchID))

	// ---------- Runde 1 fertig, Runden 2 und 3 auslosen und spielen ----------
	playOpenSwissMatches(cupAID)
	page = orga.get(t, cupAURL).Body
	s.check(t, "Schweiz: Knopf „Nächste Runde auslosen (Runde 2 von 3)“ mit Rückfrage", "1|1|1",
		has(page, "Nächste Runde auslosen (Runde 2 von 3)")+"|"+has(page, `hx-post="`+cupAPageURL+`/swiss-rounds"`)+"|"+has(page, "Runde 2 jetzt auslosen?"))
	s.check(t, "Schweiz: Runde 2 auslosen → Seite", cupAPageURL, orga.postHTMX(t, cupAURL+"/swiss-rounds", nil).header("HX-Redirect"))
	s.check(t, "Schweiz: Runde 2 mit 3 Spielen, Zeitfenster 2, keine Wiederholung, Protokoll (SQL)", "3|2|0|1", strings.Join([]string{
		s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND round=2 AND time_slot=2 AND status='pending'", cupAID),
		s.queryText(t, "SELECT count(*) FROM tournament_time_slots WHERE tournament_id=$1", cupAID),
		repeatedPairings(cupAID),
		s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE tournament_id=$1 AND action='swiss_round_drawn' AND details->'round'->>'kind'='swiss_round' AND details->'round'->>'round'='2' AND details->'pairings'->0->>'opponent' IS NOT NULL", cupAID)}, "|"))
	s.check(t, "Schweiz: Zeitfenster 2 eine Rundenzeit nach Zeitfenster 1", "1",
		s.queryText(t, "SELECT count(*) FROM tournament_time_slots a JOIN tournament_time_slots b ON b.tournament_id=a.tournament_id AND b.time_slot=2 WHERE a.tournament_id=$1 AND a.time_slot=1 AND b.starts_at = a.starts_at + interval '30 minutes'", cupAID))
	page = orga.get(t, cupAURL+"/matches/"+secondMatchID).Body
	s.check(t, "Schweiz: Spielseite Runde 1 nennt Runde und Hinweis", "1|1",
		has(page, "<dd>Schweizer Runde 1 · Spiel 2</dd>")+"|"+has(page, "Die nächste Runde ist schon ausgelost"))
	playOpenSwissMatches(cupAID)
	orga.postHTMX(t, cupAURL+"/swiss-rounds", nil)
	s.check(t, "Schweiz: Runde 3 ausgelost, 9 Spiele, keine Wiederholung über alle Runden", "3|9|0|running", strings.Join([]string{
		s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND round=3", cupAID),
		matchCount(cupAID), repeatedPairings(cupAID), s.tournamentStatus(t, cupAID)}, "|"))
	playOpenSwissMatches(cupAID)
	s.check(t, "Schweiz: letzte Runde entschieden → beendet", "finished|0",
		s.tournamentStatus(t, cupAID)+"|"+s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND status IN ('pending','reported')", cupAID))
	page = orga.get(t, cupAURL).Body
	s.check(t, "Schweiz: Endtabelle mit Platzierung (Rang 1–3) ohne markierte Zeile, keine Knöpfe", "3|0|0|0", strings.Join([]string{
		countLines(page, "tournament-placements__item "),
		countLines(page, "tournament-standings__row is-advancing"),
		has(page, "Nächste Runde auslosen"),
		has(page, "K.-o.-Runde starten")}, "|"))
	s.check(t, "Schweiz: Platzierung = die ersten drei Zeilen der Endtabelle", strings.Join(finalTableTop3(page), ","), placementsText(page))
	s.check(t, "Schweiz: öffentlich Platzierung", "1", has(anonymous.get(t, publicCupAURL).Body, `class="tournament-placements"`))
	result = orga.postHTMX(t, cupAURL+"/swiss-rounds", nil)
	s.check(t, "Schweiz: weitere Runde → 409", "1|1|9",
		has(result.Body, "Alle Schweizer Runden sind schon ausgelost.")+"|"+result.hasStatus(http.StatusConflict)+"|"+matchCount(cupAID))

	// Korrektur in der letzten Runde: zurücksetzen → läuft wieder, eintragen → beendet
	lastRoundMatchID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND round=3 ORDER BY id LIMIT 1", cupAID) // $SWLAST
	requireID(t, "SWLAST", lastRoundMatchID)
	orga.postMatchForm(t, cupAURL+"/matches/"+lastRoundMatchID+"/reset", formValues("reason", "Nachspiel"))
	s.check(t, "Schweiz: Spiel der letzten Runde zurückgesetzt → läuft wieder", "pending|running",
		s.queryText(t, "SELECT status FROM tournament_matches WHERE id=$1", lastRoundMatchID)+"|"+s.tournamentStatus(t, cupAID))
	orga.postMatchForm(t, cupAURL+"/matches/"+lastRoundMatchID+"/score", curlForm(t, "score1=0&score2=3"))
	s.check(t, "Schweiz: … wieder eingetragen → beendet", "finished", s.tournamentStatus(t, cupAID))

	// Korrektur in einer früheren Runde: Runde 1 zurückgesetzt → läuft wieder, obwohl Runde 3 entschieden ist
	firstRoundMatchID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND round=1 AND status='confirmed' ORDER BY id LIMIT 1", cupAID) // $SWFIRST
	requireID(t, "SWFIRST", firstRoundMatchID)
	orga.postMatchForm(t, cupAURL+"/matches/"+firstRoundMatchID+"/reset", formValues("reason", "Nachspiel Runde 1"))
	s.check(t, "Schweiz: Spiel der Runde 1 zurückgesetzt → läuft wieder", "pending|running",
		s.queryText(t, "SELECT status FROM tournament_matches WHERE id=$1", firstRoundMatchID)+"|"+s.tournamentStatus(t, cupAID))
	orga.postMatchForm(t, cupAURL+"/matches/"+firstRoundMatchID+"/score", curlForm(t, "score1=2&score2=1"))
	s.check(t, "Schweiz: … wieder eingetragen → beendet", "finished", s.tournamentStatus(t, cupAID))

	// ---------- Ablauf C – mehr K.-o.-Teams in der Vorlage als Teams ----------
	for i := 0; i <= 4; i++ {
		addPlayer(cupCID, i)
	}
	result = orga.postHTMX(t, cupCURL+"/start", nil)
	s.check(t, "Schweiz: K.-o.-Teams > Teamzahl → 409 mit Hinweis", "1|1|registration|0",
		has(result.Body, "mehr Teams in der K.-o.-Runde vor")+"|"+result.hasStatus(http.StatusConflict)+"|"+s.tournamentStatus(t, cupCID)+"|"+matchCount(cupCID))

	// ---------- Ablauf B – fünf Spieler, Freilos, Remis, Top 4 im K.-o. ----------
	for i := 0; i <= 4; i++ {
		addPlayer(cupBID, i)
	}
	s.check(t, "Schweiz B: Start → Seite", cupBPageURL, orga.postHTMX(t, cupBURL+"/start", nil).header("HX-Redirect"))
	s.check(t, "Schweiz B: 3 Runden (automatisch), 2 Spiele + Freilos (bye, Sieger = Team 1, ohne Team 2)", "3|2|1",
		s.queryText(t, "SELECT swiss_round_count FROM tournaments WHERE id=$1", cupBID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND round=1 AND status='pending'", cupBID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND round=1 AND status='bye' AND team2_id IS NULL AND winner_team_id=team1_id", cupBID))
	page = orga.get(t, cupBURL).Body
	s.check(t, "Schweiz B: Karte „Schweizer System und K.-o.-Runde“, Freilos angezeigt", "1|1",
		has(page, `<h2 class="card__title">Schweizer System und K.-o.-Runde</h2>`)+"|"+has(withoutLineBreaks(page), "tournament-group-match--bye"))
	drawMatchID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND status='pending' ORDER BY id LIMIT 1", cupBID) // $SWREMIS
	requireID(t, "SWREMIS", drawMatchID)
	orga.postMatchForm(t, cupBURL+"/matches/"+drawMatchID+"/score", curlForm(t, "score1=1&score2=1"))
	s.check(t, "Schweiz B: Remis eingetragen → unentschieden ohne Sieger", "confirmed||1:1",
		s.queryText(t, "SELECT status||'|'||COALESCE(winner_team_id::text,'')||'|'||score1||':'||score2 FROM tournament_matches WHERE id=$1", drawMatchID))
	// Runden spielen und auslosen, bis Runde 3 ausgelost ist (höchstens drei Durchgänge)
	for attempt := 1; attempt <= 3; attempt++ {
		playOpenSwissMatches(cupBID)
		if s.queryText(t, "SELECT max(round) >= 3 FROM tournament_matches WHERE tournament_id=$1", cupBID) == "t" {
			break
		}
		orga.postHTMX(t, cupBURL+"/swiss-rounds", nil)
	}
	s.check(t, "Schweiz B: 3 Runden je 2 Spiele + Freilos, Freilos an 3 verschiedene Teams, keine Wiederholung, läuft", "9|3|0|running", strings.Join([]string{
		s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND stage='swiss'", cupBID),
		s.queryText(t, "SELECT count(DISTINCT team1_id) FROM tournament_matches WHERE tournament_id=$1 AND status='bye'", cupBID),
		repeatedPairings(cupBID), s.tournamentStatus(t, cupBID)}, "|"))
	page = orga.get(t, cupBURL).Body
	s.check(t, "Schweiz B: Knopf „K.-o.-Runde starten“, K.-o.-Plätze markiert, kein Auslosen", "1|1|4|0", strings.Join([]string{
		has(page, `hx-post="`+cupBPageURL+`/playoff"`),
		has(page, "K.-o.-Runde jetzt starten? Die besten 4 der Tabelle"),
		countLines(page, "tournament-standings__row is-advancing"),
		has(page, "Nächste Runde auslosen")}, "|"))
	rankedNicknames := submatches(page, `class="tournament-standings__team">([^<]*)`) // RANKED[…]
	if len(rankedNicknames) != 5 {
		t.Fatalf("setup kaputt: RANKED=%v", rankedNicknames)
	}
	s.check(t, "Schweiz B: weitere Runde → 409", "409", orga.postHTMX(t, cupBURL+"/swiss-rounds", nil).code())
	// Spiel der Runde 1 zurückgesetzt → K.-o.-Runde startet nicht, bis es wieder entschieden ist
	reopenedMatchID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND round=1 AND status='confirmed' ORDER BY id LIMIT 1", cupBID) // $SWREOPEN
	requireID(t, "SWREOPEN", reopenedMatchID)
	reopenedScore := s.queryText(t, "SELECT 'score1='||score1||'&score2='||score2 FROM tournament_matches WHERE id=$1", reopenedMatchID)
	orga.postMatchForm(t, cupBURL+"/matches/"+reopenedMatchID+"/reset", formValues("reason", "Nachspiel"))
	s.check(t, "Schweiz B: offenes Spiel der Runde 1 → K.-o.-Runde 409, keine K.-o.-Spiele", "409|0",
		orga.postHTMX(t, cupBURL+"/playoff", nil).code()+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND stage='playoff'", cupBID))
	orga.postMatchForm(t, cupBURL+"/matches/"+reopenedMatchID+"/score", curlForm(t, reopenedScore))
	s.check(t, "Schweiz B: K.-o.-Runde starten → Seite", cupBPageURL, orga.postHTMX(t, cupBURL+"/playoff", nil).header("HX-Redirect"))
	// semiFinalNickname liefert den Nickname des Kapitäns von Team 1 oder 2 eines
	// Halbfinales (swlabel; Teamgröße 1 = Nickname des Kapitäns)
	semiFinalNickname := func(position, teamNumber int) string {
		return s.queryText(t, fmt.Sprintf("SELECT u.nickname FROM tournament_matches m JOIN tournament_teams t ON t.id = m.team%d_id JOIN users u ON u.id = t.captain_user_id WHERE m.tournament_id=$1 AND m.stage='playoff' AND m.round=1 AND m.position=$2", teamNumber), cupBID, position)
	}
	s.check(t, "Schweiz B: 2 Halbfinale nach Rang (1–4, 2–3), Finale, Zeitfenster 4–5",
		"3|"+rankedNicknames[0]+"-"+rankedNicknames[3]+"|"+rankedNicknames[1]+"-"+rankedNicknames[2]+"|5", strings.Join([]string{
			s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND stage='playoff'", cupBID),
			semiFinalNickname(0, 1) + "-" + semiFinalNickname(0, 2),
			semiFinalNickname(1, 1) + "-" + semiFinalNickname(1, 2),
			s.queryText(t, "SELECT count(*) FROM tournament_time_slots WHERE tournament_id=$1", cupBID)}, "|"))
	page = orga.get(t, cupBURL).Body
	s.check(t, "Schweiz B: Seite zeigt K.-o.-Runde, Zeitplan mit Halbfinale", "1|1|0",
		has(page, `<h3 class="tournament-bracket-section__title">K.-o.-Runde</h3>`)+"|"+has(page, `<option value="4">Halbfinale – `)+"|"+has(page, "K.-o.-Runde starten"))
	// K.-o.-Runde durchspielen (Team 1 gewinnt, feste Obergrenze)
	for attempt := 1; attempt <= 5; attempt++ {
		nextMatchID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND stage IN ('playoff','third_place') AND status='pending' AND team1_id IS NOT NULL AND team2_id IS NOT NULL ORDER BY time_slot, id LIMIT 1", cupBID)
		if nextMatchID == "" {
			break
		}
		orga.postMatchForm(t, cupBURL+"/matches/"+nextMatchID+"/score", curlForm(t, "score1=3&score2=0"))
	}
	s.check(t, "Schweiz B: Finale entschieden → beendet, Sieger = Rang 1", "finished|"+rankedNicknames[0],
		s.tournamentStatus(t, cupBID)+"|"+
			s.queryText(t, "SELECT u.nickname FROM tournament_matches m JOIN tournament_teams t ON t.id = m.winner_team_id JOIN users u ON u.id = t.captain_user_id WHERE m.tournament_id=$1 AND m.stage='playoff' AND m.round=2", cupBID))

	// Zurücksetzen: Rundenzahl und Lose weg
	orga.postHTMX(t, cupBURL+"/reset", formValues("reason", "Neu"))
	s.check(t, "Schweiz B: Zurücksetzen → Anmeldephase, Rundenzahl und Lose leer", "registration||0|0", strings.Join([]string{
		s.tournamentStatus(t, cupBID),
		s.queryText(t, "SELECT swiss_round_count FROM tournaments WHERE id=$1", cupBID),
		s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE tournament_id=$1 AND seed IS NOT NULL", cupBID),
		matchCount(cupBID)}, "|"))
}

// finalTableTop3 liefert "1:Name", "2:Name", "3:Name" aus den ersten drei Zeilen
// der Schweizer Endtabelle einer Turnierseite.
func finalTableTop3(page string) []string {
	var topThree []string
	for index, nickname := range submatches(page, `class="tournament-standings__team">([^<]*)`) {
		if index >= 3 {
			break
		}
		topThree = append(topThree, strconv.Itoa(index+1)+":"+nickname)
	}
	return topThree
}
