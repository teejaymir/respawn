//go:build e2e

package e2e

import (
	"strconv"
	"strings"
	"testing"
)

// testTournamentSeeding prüft die Setzliste vor dem Start (Issue 27) in einem eigenen
// Event „Setzparty“ mit sieben Spielern: Setzen, Sortieren (Drag & Drop ohne HTMX,
// ↑/↓ mit und ohne HTMX), Entfernen, die Vorschau mit „gelost“-Plätzen, Gegenproben
// (ohne Login, ohne Recht, fremde Objekte, Highscore, nach dem Start) und den Start
// selbst: K.-o. nach Standard-Setzung, Gruppen in Schlangenreihenfolge, erste Schweizer
// Runde obere gegen untere Hälfte. Der Duell Cup der anderen Blöcke bleibt unberührt.
func (s *suite) testTournamentSeeding(t *testing.T) {
	anonymous, gast, orga := s.anonymous, s.gastClient, s.orgaClient

	// ---------- Vorlagen, Spieler, Event, Turniere ----------
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=SetzKO&rules=fair&team_size=1&round_minutes=30&format=single_elimination"))
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=SetzGruppen&rules=fair&team_size=1&round_minutes=30&format=groups&group_size=4&advancing_per_group=2&swiss_round_count=0&playoff_team_count=0"))
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=SetzSchweiz&rules=fair&team_size=1&round_minutes=30&format=swiss&group_size=4&advancing_per_group=2&swiss_round_count=0&playoff_team_count=0"))
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=SetzHighscore&rules=fair&team_size=1&round_minutes=30&format=highscore&score_kind=points&submission_minutes=90"))
	players, eventID := s.registerPaidPlayers(t, "Setzer", "setzer", 7, "Setzparty")
	tournamentsURL := managementTournamentsURL(eventID)
	knockoutCupID := s.createTournament(t, eventID, s.templateVersionID(t, "SetzKO"), "Setz Cup", "2030-08-11T12:00", "8", "0")
	groupCupID := s.createTournament(t, eventID, s.templateVersionID(t, "SetzGruppen"), "Setz Gruppen", "2030-08-11T12:00", "8", "0")
	swissCupID := s.createTournament(t, eventID, s.templateVersionID(t, "SetzSchweiz"), "Setz Schweiz", "2030-08-11T12:00", "8", "0")
	highscoreCupID := s.createTournament(t, eventID, s.templateVersionID(t, "SetzHighscore"), "Setz Highscore", "2030-08-11T12:00", "8", "0")
	knockoutURL := tournamentsURL + "/" + knockoutCupID

	// Spieler 1–6 als Ein-Personen-Teams im K.-o.-Turnier (teams[i] gehört Setzer(i+1))
	var teams []string
	for i := 0; i <= 5; i++ {
		teams = append(teams, s.addSoloTeam(t, knockoutCupID, eventID, players[i], "0"))
	}
	// seedingOrder fasst die Setzliste eines Turniers zusammen: „Team:Position“ in Reihenfolge
	seedingOrder := func(tournamentID string) string {
		return s.queryText(t, "SELECT COALESCE(string_agg(id||':'||seeding_position, ',' ORDER BY seeding_position), '') FROM tournament_teams WHERE tournament_id=$1 AND seeding_position IS NOT NULL", tournamentID)
	}
	// countDrawn zählt die „gelost“-Plätze im Baum der Vorschau
	countDrawn := func(page string) string {
		return strconv.Itoa(strings.Count(page, `<span class="tournament-match__label">gelost</span>`))
	}

	// ---------- Ohne Setzliste: Block da, keine Vorschau ----------
	page := orga.get(t, knockoutURL).Body
	s.check(t, "Setzliste: Block ohne Gesetzte, ohne Vorschau", "1|1|0|1", strings.Join([]string{
		has(page, `id="tournament-seeding"`),
		has(page, "Noch niemand gesetzt"),
		has(page, "Vorschau des Starts"),
		has(page, `<option value="`+teams[5]+`">Setzer6</option>`)}, "|"))

	// ---------- Setzen ----------
	result := orga.postHTMX(t, knockoutURL+"/seeding", formValues("team_id", teams[5]))
	s.check(t, "Setzen → Abschnitt Teams neu", "200|1", result.code()+"|"+has(result.Body, `id="tournament-teams"`))
	orga.postHTMX(t, knockoutURL+"/seeding", formValues("team_id", teams[2]))
	s.check(t, "Setzen: Positionen 1 und 2 (SQL)", teams[5]+":1,"+teams[2]+":2", seedingOrder(knockoutCupID))
	orga.postHTMX(t, knockoutURL+"/seeding", formValues("team_id", teams[5]))
	s.check(t, "Setzen: doppelt ändert nichts", teams[5]+":1,"+teams[2]+":2", seedingOrder(knockoutCupID))
	s.check(t, "Setzen: ohne Team → 422", "422", orga.postHTMX(t, knockoutURL+"/seeding", formValues("team_id", "")).code())

	// 6 Teams, Baum für 8: #1 und #2 mit Freilos, die übrigen vier Plätze in Runde 1 gelost
	page = orga.get(t, knockoutURL).Body
	s.check(t, "Vorschau: Gesetzte, gelost, Freilos, Startbestätigung", "1|1|1|4|1|1", strings.Join([]string{
		has(page, "Vorschau des Starts"),
		has(page, "#1 Setzer6"),
		has(page, "#2 Setzer3"),
		countDrawn(page),
		has(page, "Freilos"),
		has(page, "die gesetzten Teams kommen auf ihre Plätze aus der Vorschau")}, "|"))

	// ---------- Sortieren: Drag & Drop (normales fetch ohne HTMX), ↑/↓ ----------
	result = orga.post(t, knockoutURL+"/seeding/order", formValues("order", teams[2], "order", teams[5], "order", "999999", "order", teams[0]))
	s.check(t, "Reihenfolge ohne HTMX → Abschnitt, unbekannte/ungesetzte IDs ignoriert", "200|1|"+teams[2]+":1,"+teams[5]+":2",
		result.code()+"|"+has(result.Body, `id="tournament-teams"`)+"|"+seedingOrder(knockoutCupID))
	result = orga.postHTMX(t, knockoutURL+"/seeding/"+teams[5]+"/move?direction=up", nil)
	s.check(t, "↑ mit HTMX", "200|"+teams[5]+":1,"+teams[2]+":2", result.code()+"|"+seedingOrder(knockoutCupID))
	result = orga.post(t, knockoutURL+"/seeding/"+teams[5]+"/move?direction=down", nil)
	s.check(t, "↓ ohne HTMX → Weiterleitung", "303 "+knockoutURL+"|"+teams[2]+":1,"+teams[5]+":2",
		result.codeAndRedirect()+"|"+seedingOrder(knockoutCupID))
	orga.postHTMX(t, knockoutURL+"/seeding/"+teams[2]+"/move?direction=up", nil)
	s.check(t, "↑ am oberen Rand ändert nichts", teams[2]+":1,"+teams[5]+":2", seedingOrder(knockoutCupID))

	// ---------- Entfernen und erneut setzen ----------
	result = orga.deleteHTMX(t, knockoutURL+"/seeding/"+teams[2])
	s.check(t, "Entfernen → Rest rückt nach", "200|"+teams[5]+":1", result.code()+"|"+seedingOrder(knockoutCupID))
	orga.postHTMX(t, knockoutURL+"/seeding", formValues("team_id", teams[2]))
	orga.post(t, knockoutURL+"/seeding/order", formValues("order", teams[2], "order", teams[5]))
	s.check(t, "Erneut setzen: dicht nummeriert", teams[2]+":1,"+teams[5]+":2", seedingOrder(knockoutCupID))

	// ---------- Disqualifizierter Gesetzter: „–“, der nächste rückt nach ----------
	s.exec(t, "UPDATE tournament_teams SET is_disqualified=true WHERE id=$1", teams[2])
	page = orga.get(t, knockoutURL).Body
	s.check(t, "Disqualifizierter Gesetzter: ohne Rang, nächster ist #1", "1|1|0", strings.Join([]string{
		has(page, `<span class="tournament-seeding__rank">–</span>`),
		has(page, "#1 Setzer6"),
		has(page, "#2 Setzer6")}, "|"))
	s.exec(t, "UPDATE tournament_teams SET is_disqualified=false WHERE id=$1", teams[2])

	// ---------- Gegenproben ----------
	seedingURL := knockoutURL + "/seeding"
	s.check(t, "Ohne Login: Weiterleitung zum Login", "303|1", anonymous.post(t, seedingURL, formValues("team_id", teams[0])).code()+"|"+
		has(anonymous.postHTMX(t, seedingURL, formValues("team_id", teams[0])).header("HX-Redirect"), "/login"))
	s.check(t, "Teilnehmer ohne Recht: 403 auf allen Routen", "403|403|403|403", strings.Join([]string{
		gast.postHTMX(t, seedingURL, formValues("team_id", teams[0])).code(),
		gast.post(t, seedingURL+"/order", formValues("order", teams[5])).code(),
		gast.postHTMX(t, seedingURL+"/"+teams[2]+"/move?direction=down", nil).code(),
		gast.deleteHTMX(t, seedingURL+"/"+teams[2]).code()}, "|"))
	foreignTeamID := s.addSoloTeam(t, groupCupID, eventID, players[6], "0")
	s.check(t, "Fremdes Team, unbekannte IDs, fremdes Turnier: 404", "404|404|404|404|404|404", strings.Join([]string{
		orga.postHTMX(t, seedingURL, formValues("team_id", foreignTeamID)).code(),
		orga.postHTMX(t, seedingURL, formValues("team_id", "999999")).code(),
		orga.postHTMX(t, seedingURL+"/abc/move?direction=up", nil).code(),
		orga.deleteHTMX(t, seedingURL+"/"+foreignTeamID).code(),
		orga.postHTMX(t, tournamentsURL+"/999999/seeding", formValues("team_id", teams[0])).code(),
		orga.postHTMX(t, managementTournamentsURL(s.eventID)+"/"+knockoutCupID+"/seeding", formValues("team_id", teams[0])).code()}, "|"))
	s.check(t, "Nach den Gegenproben unverändert", teams[2]+":1,"+teams[5]+":2|", seedingOrder(knockoutCupID)+"|"+seedingOrder(groupCupID))
	highscoreTeamID := s.addSoloTeam(t, highscoreCupID, eventID, players[0], "0")
	s.check(t, "Highscore: keine Setzliste, Setzen → 409", "0|409", has(orga.get(t, tournamentsURL+"/"+highscoreCupID).Body, `id="tournament-seeding"`)+"|"+
		orga.postHTMX(t, tournamentsURL+"/"+highscoreCupID+"/seeding", formValues("team_id", highscoreTeamID)).code())
	publicPage := gast.get(t, publicTournamentsURL(eventID)+"/"+knockoutCupID).Body
	s.check(t, "Öffentliche Seite ohne Setzliste", "0|0|0", has(publicPage, "Setzliste")+"|"+has(publicPage, "tournament-seeding")+"|"+has(publicPage, "#1 "))

	// ---------- Start: #1 und #2 mit Freilos an den Positionen 0 und 2 ----------
	s.check(t, "Start mit Setzliste → Seite", knockoutURL, orga.postHTMX(t, knockoutURL+"/start", nil).header("HX-Redirect"))
	s.check(t, "Start: Freilose der Gesetzten, Runde 2, Protokoll (SQL)",
		"0:"+teams[2]+",2:"+teams[5]+"|0:"+teams[2]+",1:"+teams[5]+"|Setzer3,Setzer6", strings.Join([]string{
			s.queryText(t, "SELECT string_agg(position||':'||team1_id, ',' ORDER BY position) FROM tournament_matches WHERE tournament_id=$1 AND stage='bracket' AND round=1 AND status='bye'", knockoutCupID),
			s.queryText(t, "SELECT string_agg(position||':'||team1_id, ',' ORDER BY position) FROM tournament_matches WHERE tournament_id=$1 AND stage='bracket' AND round=2", knockoutCupID),
			s.queryText(t, "SELECT (details->'seeded_teams'->>0)||','||(details->'seeded_teams'->>1) FROM tournament_log_entries WHERE tournament_id=$1 AND action='started'", knockoutCupID)}, "|"))
	page = orga.get(t, knockoutURL).Body
	s.check(t, "Nach dem Start: kein Block, Protokoll nennt die Setzliste", "0|1",
		has(page, `id="tournament-seeding"`)+"|"+has(page, "Setzliste: „Setzer3“, „Setzer6“."))
	s.check(t, "Nach dem Start: alle Routen 409", "409|409|409|409", strings.Join([]string{
		orga.postHTMX(t, seedingURL, formValues("team_id", teams[0])).code(),
		orga.post(t, seedingURL+"/order", formValues("order", teams[5])).code(),
		orga.postHTMX(t, seedingURL+"/"+teams[5]+"/move?direction=up", nil).code(),
		orga.deleteHTMX(t, seedingURL+"/"+teams[5]).code()}, "|"))

	// ---------- Zurücksetzen: Setzliste bleibt ----------
	orga.postHTMX(t, knockoutURL+"/reset", formValues("reason", ""))
	s.check(t, "Zurücksetzen: Setzliste bleibt, Block wieder da", "registration|"+teams[2]+":1,"+teams[5]+":2|1",
		s.tournamentStatus(t, knockoutCupID)+"|"+seedingOrder(knockoutCupID)+"|"+has(orga.get(t, knockoutURL).Body, `id="tournament-seeding"`))

	// ---------- Gruppen: 7 Spieler, Gesetzte 7, 6, 5 → Gruppen A, B, B (Schlange) ----------
	groupURL := tournamentsURL + "/" + groupCupID
	groupTeams := map[int]string{6: foreignTeamID} // Setzer7 ist schon aus den Gegenproben im Turnier
	for i := 0; i <= 5; i++ {
		groupTeams[i] = s.addSoloTeam(t, groupCupID, eventID, players[i], "0")
	}
	for _, index := range []int{6, 5, 4} {
		orga.postHTMX(t, groupURL+"/seeding", formValues("team_id", groupTeams[index]))
	}
	page = orga.get(t, groupURL).Body
	s.check(t, "Gruppen: Vorschau mit Gruppen", "1|1|1", has(page, "Vorschau des Starts")+"|"+
		has(page, `<h5 class="tournament-group__title">Gruppe A</h5>`)+"|"+has(page, "<li>#1 Setzer7</li>"))
	orga.postHTMX(t, groupURL+"/start", nil)
	s.check(t, "Gruppen: Gesetzte in 1/2/2, Lose 1/2/3, Größen 4 + 3 (SQL)", "1,2,2|1,2,3|1:4,2:3", strings.Join([]string{
		s.queryText(t, "SELECT string_agg(group_number::text, ',' ORDER BY seeding_position) FROM tournament_teams WHERE tournament_id=$1 AND seeding_position IS NOT NULL", groupCupID),
		s.queryText(t, "SELECT string_agg(seed::text, ',' ORDER BY seeding_position) FROM tournament_teams WHERE tournament_id=$1 AND seeding_position IS NOT NULL", groupCupID),
		s.queryText(t, "SELECT string_agg(group_number||':'||n, ',' ORDER BY group_number) FROM (SELECT group_number, count(*) n FROM tournament_teams WHERE tournament_id=$1 GROUP BY group_number) s", groupCupID)}, "|"))

	// ---------- Schweizer System: 6 Spieler, zwei Gesetzte treffen sich in Runde 1 nicht ----------
	swissURL := tournamentsURL + "/" + swissCupID
	var swissTeams []string
	for i := 0; i <= 5; i++ {
		swissTeams = append(swissTeams, s.addSoloTeam(t, swissCupID, eventID, players[i], "0"))
	}
	orga.postHTMX(t, swissURL+"/seeding", formValues("team_id", swissTeams[3]))
	orga.postHTMX(t, swissURL+"/seeding", formValues("team_id", swissTeams[0]))
	page = orga.get(t, swissURL).Body
	s.check(t, "Schweizer System: Vorschau der ersten Runde", "1|1", has(page, "Vorschau des Starts")+"|"+has(page, "#2 Setzer1"))
	orga.postHTMX(t, swissURL+"/start", nil)
	s.check(t, "Schweizer System: Gesetzte als Team 1 an Position 0 und 1, nicht gegeneinander, Lose 1/2 (SQL)",
		"0:"+swissTeams[3]+",1:"+swissTeams[0]+"|0|1,2", strings.Join([]string{
			s.queryText(t, "SELECT string_agg(position||':'||team1_id, ',' ORDER BY position) FROM tournament_matches WHERE tournament_id=$1 AND round=1 AND team1_id IN ($2, $3)", swissCupID, swissTeams[3], swissTeams[0]),
			s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND round=1 AND team1_id IN ($2, $3) AND team2_id IN ($2, $3)", swissCupID, swissTeams[3], swissTeams[0]),
			s.queryText(t, "SELECT string_agg(seed::text, ',' ORDER BY seeding_position) FROM tournament_teams WHERE tournament_id=$1 AND seeding_position IS NOT NULL", swissCupID)}, "|"))
}
