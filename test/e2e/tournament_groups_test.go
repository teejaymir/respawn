//go:build e2e

package e2e

import (
	"net/http"
	"strings"
	"testing"
)

// testGroupStage prüft den Gruppenmodus in einem eigenen Event „Gruppenparty“:
// Vorlage GruppenRemis (à 4, 2 weiter, Unentschieden erlaubt) mit sieben
// Spielern → 2 Gruppen (4 + 3), 6 + 3 Gruppenspiele, 3 Gruppenrunden; Tausch
// zwischen Gruppen, Meldungen mit Remis, K.-o.-Runde über Kreuz, Korrektur nach
// dem K.-o.-Start. Die Vorlage GruppenOhneRemis prüft Mindestzahl, Gleichstand
// als Feldfehler und Disqualifikation.
func (s *suite) testGroupStage(t *testing.T) {
	anonymous, orga := s.anonymous, s.orgaClient

	// ---------- Vorlagen, Spieler, Event, Turniere ----------
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=GruppenRemis&rules=fair&team_size=1&round_minutes=30&format=groups&allows_draws=1&group_size=4&advancing_per_group=2&swiss_round_count=0&playoff_team_count=0"))
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=GruppenOhneRemis&rules=fair&team_size=1&round_minutes=30&format=groups&group_size=4&advancing_per_group=2&swiss_round_count=0&playoff_team_count=0"))
	drawsVersionID := s.templateVersionID(t, "GruppenRemis")                                                            // $GRV
	noDrawsVersionID := s.templateVersionID(t, "GruppenOhneRemis")                                                      // $GRV2
	groupPlayers, groupEventID := s.registerPaidPlayers(t, "Gruppler", "gruppler", 7, "Gruppenparty")                   // GRU[…], $TEVGR
	tournamentsURL := managementTournamentsURL(groupEventID)                                                            // $TBGR
	groupCupID := s.createTournament(t, groupEventID, drawsVersionID, "Gruppen Cup", "2030-08-11T12:00", "8", "0")      // $TGR
	noDrawsCupID := s.createTournament(t, groupEventID, noDrawsVersionID, "Remislos Cup", "2030-08-11T12:00", "8", "0") // $TGR2
	groupCupURL := tournamentsURL + "/" + groupCupID
	noDrawsCupURL := tournamentsURL + "/" + noDrawsCupID
	publicGroupCupURL := publicTournamentsURL(groupEventID) + "/" + groupCupID
	// addPlayer trägt einen Spieler als Ein-Personen-Team ein (grentry der Bash-Suite)
	addPlayer := func(tournamentID string, index int) {
		s.addSoloTeam(t, tournamentID, groupEventID, groupPlayers[index], "0")
	}
	// mismatchedGroupMatches zählt Spiele, deren Teams nicht in der Gruppe des Spiels sind
	mismatchedGroupMatches := func() string {
		return s.queryText(t, "SELECT count(*) FROM tournament_matches m JOIN tournament_teams a ON a.id=m.team1_id JOIN tournament_teams b ON b.id=m.team2_id WHERE m.tournament_id=$1 AND (a.group_number <> m.group_number OR b.group_number <> m.group_number)", groupCupID)
	}
	// playoffSnapshot fasst alle K.-o.-Spiele zusammen (Teams, Sieger, Status)
	playoffSnapshot := func() string {
		return s.queryText(t, "SELECT string_agg(id||':'||COALESCE(team1_id::text,'')||':'||COALESCE(team2_id::text,'')||':'||COALESCE(winner_team_id::text,'')||':'||status, ',' ORDER BY id) FROM tournament_matches WHERE tournament_id=$1 AND stage='playoff'", groupCupID)
	}

	// ---------- Start: Gruppen, Spiele, Seite ----------
	for i := 0; i <= 6; i++ {
		addPlayer(groupCupID, i)
	}
	s.check(t, "Gruppen: Start → Seite", "/management/events/"+groupEventID+"/tournaments/"+groupCupID,
		orga.postHTMX(t, groupCupURL+"/start", nil).header("HX-Redirect"))
	s.check(t, "Gruppen: 2 Gruppen (4 + 3), Spiele 6 + 3, 3 Zeitfenster, Lose 1–7 (SQL)", "running|1:4,2:3|1:6,2:3|3|7|1|7", strings.Join([]string{
		s.tournamentStatus(t, groupCupID),
		s.queryText(t, "SELECT string_agg(group_number||':'||n, ',' ORDER BY group_number) FROM (SELECT group_number, count(*) n FROM tournament_teams WHERE tournament_id=$1 GROUP BY group_number) s", groupCupID),
		s.queryText(t, "SELECT string_agg(group_number||':'||n, ',' ORDER BY group_number) FROM (SELECT group_number, count(*) n FROM tournament_matches WHERE tournament_id=$1 AND stage='group' GROUP BY group_number) s", groupCupID),
		s.queryText(t, "SELECT count(*) FROM tournament_time_slots WHERE tournament_id=$1", groupCupID),
		s.queryText(t, "SELECT count(DISTINCT seed) FROM tournament_teams WHERE tournament_id=$1", groupCupID),
		s.queryText(t, "SELECT min(seed) FROM tournament_teams WHERE tournament_id=$1", groupCupID),
		s.queryText(t, "SELECT max(seed) FROM tournament_teams WHERE tournament_id=$1", groupCupID)}, "|"))
	s.check(t, "Gruppen: jede Paarung einer Gruppe genau einmal, keine Verweise, Zeitfenster = Runde", "0|0|0",
		s.queryText(t, "SELECT count(*) FROM (SELECT least(team1_id, team2_id), greatest(team1_id, team2_id) FROM tournament_matches WHERE tournament_id=$1 GROUP BY 1, 2 HAVING count(*) > 1) d", groupCupID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND (winner_next_match_id IS NOT NULL OR time_slot <> round)", groupCupID)+"|"+
			mismatchedGroupMatches())
	page := orga.get(t, groupCupURL).Body
	s.check(t, "Gruppen: Admin-Seite mit Tabellen, Spielen, Zeitfenstern, ohne K.-o.-Knopf", "1|1|1|1|1|1|0", strings.Join([]string{
		has(page, `<h2 class="card__title">Gruppen und K.-o.-Runde</h2>`),
		has(page, `<h3 class="tournament-group__title">Gruppe A</h3>`),
		has(page, `<h3 class="tournament-group__title">Gruppe B</h3>`),
		boolText(countLines(page, `class="table tournament-standings"`) == "2"),
		has(page, `<option value="2">Gruppenrunde 2 – `),
		has(page, `class="table-wrap"`),
		has(page, "K.-o.-Runde starten")}, "|"))
	result := orga.postHTMX(t, groupCupURL+"/playoff", nil)
	s.check(t, "Gruppen: K.-o.-Runde zu früh → 409", "1|1|0",
		has(result.Body, "erst, wenn alle Gruppenspiele entschieden sind")+"|"+result.hasStatus(http.StatusConflict)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND stage='playoff'", groupCupID))

	// ---------- Tausch zwischen Gruppen (noch kein Gruppenspiel entschieden) ----------
	firstTeamOfGroupA := s.queryText(t, "SELECT id FROM tournament_teams WHERE tournament_id=$1 AND group_number=1 ORDER BY id LIMIT 1", groupCupID)     // $GA
	firstTeamOfGroupB := s.queryText(t, "SELECT id FROM tournament_teams WHERE tournament_id=$1 AND group_number=2 ORDER BY id LIMIT 1", groupCupID)     // $GB
	lastTeamOfGroupA := s.queryText(t, "SELECT id FROM tournament_teams WHERE tournament_id=$1 AND group_number=1 ORDER BY id DESC LIMIT 1", groupCupID) // $GA2
	requireID(t, "GA", firstTeamOfGroupA)
	requireID(t, "GB", firstTeamOfGroupB)
	requireID(t, "GA2", lastTeamOfGroupA)
	swapURL := groupCupURL + "/swap"
	s.check(t, "Gruppen: Tausch-Auswahl nennt Gruppen", "1|1", has(page, "(Gruppe A)</option>")+"|"+has(page, "(Gruppe B)</option>"))
	s.check(t, "Gruppen: Tausch in derselben Gruppe → 409", "409",
		orga.postHTMX(t, swapURL, formValues("first_team_id", firstTeamOfGroupA, "second_team_id", lastTeamOfGroupA)).code())
	s.check(t, "Gruppen: Tausch zwischen Gruppen → Redirect", "/management/events/"+groupEventID+"/tournaments/"+groupCupID,
		orga.postHTMX(t, swapURL, formValues("first_team_id", firstTeamOfGroupA, "second_team_id", firstTeamOfGroupB)).header("HX-Redirect"))
	s.check(t, "Gruppen: … Gruppe und Spiele getauscht (SQL)", "2|1|2|3|0", strings.Join([]string{
		s.queryText(t, "SELECT group_number FROM tournament_teams WHERE id=$1", firstTeamOfGroupA),
		s.queryText(t, "SELECT group_number FROM tournament_teams WHERE id=$1", firstTeamOfGroupB),
		s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND $2 IN (team1_id, team2_id) AND group_number=2", groupCupID, firstTeamOfGroupA),
		s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND $2 IN (team1_id, team2_id) AND group_number=1", groupCupID, firstTeamOfGroupB),
		mismatchedGroupMatches()}, "|"))

	// ---------- Öffentlich: ein Spieler meldet mehrere Gruppenspiele, Remis erlaubt ----------
	captainEmail := s.queryText(t, "SELECT u.email FROM tournament_teams t JOIN users u ON u.id=t.captain_user_id WHERE t.id=$1", firstTeamOfGroupA) // $GRCAPMAIL
	groupCaptain := s.loginPlayer(t, captainEmail)                                                                                                   // $D/gruppler
	page = groupCaptain.get(t, publicGroupCupURL).Body
	s.check(t, "Gruppen: öffentlich Tabellen und zwei eigene Spiele zum Melden", "1|1|2",
		has(page, `class="table tournament-standings"`)+"|"+has(page, "Dein Spiel (Gruppe B · Runde ")+"|"+countLines(page, `class="tournament-report__form"`))
	drawMatchID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND $2 IN (team1_id, team2_id) ORDER BY round LIMIT 1", groupCupID, firstTeamOfGroupA) // $GRM1
	requireID(t, "GRM1", drawMatchID)
	groupCaptain.postMatchForm(t, publicGroupCupURL+"/matches/"+drawMatchID+"/report", curlForm(t, "own_score=1&opponent_score=1"))
	reportedStatus := s.queryText(t, "SELECT status FROM tournament_matches WHERE id=$1", drawMatchID)
	orga.postMatchForm(t, groupCupURL+"/matches/"+drawMatchID+"/confirm", nil)
	s.check(t, "Gruppen: Remis gemeldet und bestätigt → unentschieden ohne Sieger", "reported|confirmed||1:1",
		reportedStatus+"|"+s.queryText(t, "SELECT status||'|'||COALESCE(winner_team_id::text,'')||'|'||score1||':'||score2 FROM tournament_matches WHERE id=$1", drawMatchID))
	s.check(t, "Gruppen: Tabelle zeigt das Remis (U = 1, 1 Punkt)", "1", has(withoutLineBreaks(orga.get(t, groupCupURL).Body), "unentschieden"))

	// ---------- Alle Gruppenspiele eintragen: Team 1 gewinnt 2:1 (feste Obergrenze) ----------
	for attempt := 1; attempt <= 20; attempt++ {
		nextMatchID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND stage='group' AND status IN ('pending','reported') ORDER BY time_slot, id LIMIT 1", groupCupID)
		if nextMatchID == "" {
			break
		}
		orga.postMatchForm(t, groupCupURL+"/matches/"+nextMatchID+"/score", curlForm(t, "score1=2&score2=1"))
	}
	s.check(t, "Gruppen: alle Gruppenspiele entschieden, läuft weiter", "0|running",
		s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND status NOT IN ('confirmed','walkover')", groupCupID)+"|"+s.tournamentStatus(t, groupCupID))
	page = orga.get(t, groupCupURL).Body
	s.check(t, "Gruppen: Knopf „K.-o.-Runde starten“ mit Rückfrage", "1|1",
		has(page, `hx-post="/management/events/`+groupEventID+`/tournaments/`+groupCupID+`/playoff"`)+"|"+has(page, "K.-o.-Runde jetzt starten?"))

	// ---------- K.-o.-Runde ----------
	s.check(t, "Gruppen: K.-o.-Runde starten → Seite", "/management/events/"+groupEventID+"/tournaments/"+groupCupID,
		orga.postHTMX(t, groupCupURL+"/playoff", nil).header("HX-Redirect"))
	s.check(t, "Gruppen: K.-o.-Runde mit 4 Teams, 2 je Gruppe, Zeitfenster 4–5, Verweise (SQL)", "3|2|5|2", strings.Join([]string{
		s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND stage='playoff'", groupCupID),
		s.queryText(t, "SELECT count(DISTINCT t.group_number) FROM tournament_matches m JOIN tournament_teams t ON t.id IN (m.team1_id, m.team2_id) WHERE m.tournament_id=$1 AND m.stage='playoff' AND m.round=1", groupCupID),
		s.queryText(t, "SELECT count(*) FROM tournament_time_slots WHERE tournament_id=$1", groupCupID),
		s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND stage='playoff' AND round=1 AND winner_next_match_id IS NOT NULL", groupCupID)}, "|"))
	s.check(t, "Gruppen: über Kreuz gesetzt – kein K.-o.-Spiel der ersten Runde mit zwei Teams derselben Gruppe", "0",
		s.queryText(t, "SELECT count(*) FROM tournament_matches m JOIN tournament_teams a ON a.id=m.team1_id JOIN tournament_teams b ON b.id=m.team2_id WHERE m.tournament_id=$1 AND m.stage='playoff' AND m.round=1 AND a.group_number=b.group_number", groupCupID))
	s.check(t, "Gruppen: Protokoll „K.-o.-Runde gestartet“", "1",
		s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE tournament_id=$1 AND action='playoff_started' AND details->>'team_count'='4' AND details->'pairings'->0->>'opponent' IS NOT NULL", groupCupID))
	s.check(t, "Gruppen: K.-o.-Runde zweimal → 409", "1|3",
		has(orga.postHTMX(t, groupCupURL+"/playoff", nil).Body, "schon gestartet")+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND stage='playoff'", groupCupID))
	page = orga.get(t, groupCupURL).Body
	s.check(t, "Gruppen: Seite zeigt K.-o.-Runde mit Halbfinale und Zeitfenster", "1|1|1|0", strings.Join([]string{
		has(page, `<h3 class="tournament-bracket-section__title">K.-o.-Runde</h3>`),
		has(page, `<h3 class="tournament-bracket__round-title">Halbfinale</h3>`),
		has(page, `<option value="4">Halbfinale – `),
		has(page, "K.-o.-Runde starten")}, "|"))
	s.check(t, "Gruppen: öffentlich K.-o.-Runde", "1", has(anonymous.get(t, publicGroupCupURL).Body, "tournament-bracket-section--playoff"))

	// K.-o.-Runde durchspielen (Team 1 gewinnt, feste Obergrenze)
	for attempt := 1; attempt <= 10; attempt++ {
		nextMatchID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND stage IN ('playoff','third_place') AND status='pending' AND team1_id IS NOT NULL AND team2_id IS NOT NULL ORDER BY time_slot, id LIMIT 1", groupCupID)
		if nextMatchID == "" {
			break
		}
		orga.postMatchForm(t, groupCupURL+"/matches/"+nextMatchID+"/score", curlForm(t, "score1=3&score2=0"))
	}
	s.check(t, "Gruppen: K.-o.-Runde durchgespielt → beendet", "finished|0",
		s.tournamentStatus(t, groupCupID)+"|"+s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND status IN ('pending','reported')", groupCupID))

	// ---------- Korrektur eines Gruppenspiels nach dem K.-o.-Start: nur die Tabelle ändert sich ----------
	correctedMatchID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND stage='group' AND winner_team_id IS NOT NULL ORDER BY id LIMIT 1", groupCupID) // $GRFIX
	requireID(t, "GRFIX", correctedMatchID)
	playoffBefore := playoffSnapshot() // $PLAYOFF_BEFORE
	page = orga.get(t, groupCupURL+"/matches/"+correctedMatchID).Body
	s.check(t, "Gruppen: Spielseite eines Gruppenspiels nennt Gruppe und Hinweis", "1|1",
		has(page, "<dd>Gruppe ")+"|"+has(page, "Die K.-o.-Runde ist schon gestartet – die Tabelle ändert sich, die Paarungen nicht."))
	result = orga.postMatchForm(t, groupCupURL+"/matches/"+correctedMatchID+"/score", curlForm(t, "score1=0&score2=4&reason=Korrektur"))
	s.check(t, "Gruppen: Korrektur ohne Rückfrage, K.-o.-Runde unverändert, beendet", "0|0:4|1|finished", strings.Join([]string{
		has(result.Body, "Dadurch werden zurückgesetzt"),
		s.queryText(t, "SELECT score1||':'||score2 FROM tournament_matches WHERE id=$1", correctedMatchID),
		boolText(playoffBefore == playoffSnapshot()),
		s.tournamentStatus(t, groupCupID)}, "|"))

	// ---------- Zweite Vorlage ohne Remis: Mindestzahl, Gleichstand als Feldfehler, Disqualifikation ----------
	addPlayer(noDrawsCupID, 0)
	addPlayer(noDrawsCupID, 1)
	result = orga.postHTMX(t, noDrawsCupURL+"/start", nil)
	s.check(t, "Gruppen: 2 Teams à 4 mit 2 weiter → 409 mit Hinweis", "1|1|registration",
		has(result.Body, "Für den Gruppenmodus reichen die vollständigen Teams nicht")+"|"+result.hasStatus(http.StatusConflict)+"|"+s.tournamentStatus(t, noDrawsCupID))
	addPlayer(noDrawsCupID, 2)
	orga.postHTMX(t, noDrawsCupURL+"/start", nil)
	s.check(t, "Gruppen: 3 Teams → eine Gruppe mit 3 Spielen", "running|3|1",
		s.tournamentStatus(t, noDrawsCupID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND stage='group'", noDrawsCupID)+"|"+
			s.queryText(t, "SELECT count(DISTINCT group_number) FROM tournament_teams WHERE tournament_id=$1", noDrawsCupID))
	tiedMatchID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 ORDER BY id LIMIT 1", noDrawsCupID) // $GRM2
	requireID(t, "GRM2", tiedMatchID)
	result = orga.postMatchForm(t, noDrawsCupURL+"/matches/"+tiedMatchID+"/score", curlForm(t, "score1=1&score2=1"))
	s.check(t, "Gruppen ohne Remis: Gleichstand → Feldfehler (HTMX 200), nichts gespeichert", "1|1|pending",
		has(result.Body, "Unentschieden gibt es nicht.")+"|"+result.hasStatus(http.StatusOK)+"|"+
			s.queryText(t, "SELECT status FROM tournament_matches WHERE id=$1", tiedMatchID))
	disqualifiedTeamID := s.queryText(t, "SELECT team1_id FROM tournament_matches WHERE id=$1", tiedMatchID) // $GRDQ
	requireID(t, "GRDQ", disqualifiedTeamID)
	orga.postHTMX(t, noDrawsCupURL+"/teams/"+disqualifiedTeamID+"/disqualification", formValues("reason", "Nicht erschienen"))
	s.check(t, "Gruppen: Disqualifikation → alle offenen Spiele des Teams kampflos für die Gegner", "2|0|1",
		s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND $2 IN (team1_id, team2_id) AND status='walkover' AND winner_team_id <> $2", noDrawsCupID, disqualifiedTeamID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND $2 IN (team1_id, team2_id) AND status <> 'walkover'", noDrawsCupID, disqualifiedTeamID)+"|"+
			hasRegexp(withoutLineBreaks(orga.get(t, noDrawsCupURL).Body), `tournament-standings__row[^"]*is-disqualified`))
}
