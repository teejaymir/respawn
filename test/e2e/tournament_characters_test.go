//go:build e2e

package e2e

import (
	"net/url"
	"testing"
)

// testTournamentCharacters schickt an jedes Textfeld der Turniere Zeichen, die PostgreSQL ablehnt oder die niemand sieht:
// Das Feld meldet sie, statt dass die Seite mit 500 antwortet, und nichts wird gespeichert.
func (s *suite) testTournamentCharacters(t *testing.T) {
	// ---------- Turniere in Anmeldung und laufend, ein Highscore mit einer Einreichung ----------
	orga, state := s.orgaClient, &s.tournament
	players, eventID := s.registerPaidPlayers(t, "Zeichen", "zeichen", 4, "Zeichenparty")
	tournamentsURL := managementTournamentsURL(eventID)
	pairsID := s.createTournament(t, eventID, state.doublesVersionID, "Zeichen Paare", "2030-08-11T12:00", "8", "0")
	teamID := s.queryText(t, "INSERT INTO tournament_teams (tournament_id, name, captain_user_id, join_password) VALUES ($1, 'Zeichen', $2, 'geheim') RETURNING id", pairsID, players[0])
	cupID := s.createTournament(t, eventID, state.duelVersionID, "Zeichen Cup", "2030-08-11T12:00", "8", "0")
	highscoreID := s.createTournament(t, eventID, state.highscoreTimeVersionID, "Zeichen Highscore", "2030-08-11T12:00", "8", "0")
	var cupTeamID, highscoreTeamID string
	for _, playerID := range players[:2] {
		cupTeamID, highscoreTeamID = s.addSoloTeam(t, cupID, eventID, playerID, "0"), s.addSoloTeam(t, highscoreID, eventID, playerID, "0")
	}
	for _, tournamentID := range []string{cupID, highscoreID} {
		s.check(t, "Zeichen: Turnier gestartet", "200", orga.postHTMX(t, tournamentsURL+"/"+tournamentID+"/start", nil).code())
	}
	matchURL := tournamentsURL + "/" + cupID + "/matches/" + s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 LIMIT 1", cupID)
	entryID := s.queryText(t, "INSERT INTO tournament_highscore_entries (tournament_id, team_id, value) VALUES ($1, $2, 1000) RETURNING id", highscoreID, highscoreTeamID)
	templateForm := curlForm(t, "name=Zeichen&rules=fair&team_size=1&round_minutes=30&format=single_elimination")
	state.playerClients[players[2]] = s.loginPlayer(t, "zeichen3@example.org")
	state.playerClients[players[1]] = s.loginPlayer(t, "zeichen2@example.org")
	player, captain := s.playerClient(players[2]), s.playerClient(players[1])

	// ---------- Jedes Feld mit NUL, kaputtem UTF-8 und – bei Teamnamen – einem unsichtbaren Zeichen ----------
	const nul, broken, invisible = "Text\x00Text", "Text\xffText", "Text\u200bText"
	for _, target := range []struct {
		name    string
		client  *client
		address string
		form    url.Values
		field   string
		texts   []string
	}{
		{"Vorlage: Name", orga, tournamentTemplatesURL, templateForm, "name", []string{nul, broken, "Zwei\nZeilen"}},
		{"Vorlage: Regeln", orga, tournamentTemplatesURL, templateForm, "rules", []string{nul, broken}},
		{"Turnier: Name", orga, tournamentsURL, tournamentForm(t, state.duelVersionID, "X", "2030-08-11T12:00", "8", "0"), "name", []string{nul, broken}},
		{"Team gründen", player, publicTournamentsURL(eventID) + "/" + pairsID + "/teams", nil, "name", []string{nul, broken, invisible}},
		{"Team anlegen", orga, tournamentsURL + "/" + pairsID + "/teams", formValues("captain_user_id", players[3]), "name", []string{nul, broken, invisible}},
		{"Team umbenennen", orga, tournamentsURL + "/" + pairsID + "/teams/" + teamID + "/name", nil, "name", []string{nul, broken, invisible}},
		{"Pause", orga, tournamentsURL + "/" + pairsID + "/schedule/breaks",
			formValues("break_starts_at", "2030-08-11T12:50", "break_ends_at", "2030-08-11T13:20"), "break_name", []string{nul, broken}},
		{"Hinweis zum Spiel", orga, matchURL + "/note", nil, "note", []string{nul, broken}},
		{"Kampflos: Begründung", orga, matchURL + "/walkover",
			orga.withShownMatch(t, matchURL+"/walkover", formValues("winner_team_id", cupTeamID)), "reason", []string{nul, broken}},
		{"Disqualifizieren: Begründung", orga, tournamentsURL + "/" + cupID + "/teams/" + cupTeamID + "/disqualification", nil, "reason", []string{nul, broken}},
		{"Highscore eintragen: Hinweis", orga, tournamentsURL + "/" + highscoreID + "/highscores", formValues("team_id", highscoreTeamID, "score", "1:00"), "note", []string{nul, broken}},
		{"Highscore einreichen: Hinweis", captain, publicTournamentsURL(eventID) + "/" + highscoreID + "/highscores", formValues("score", "1:00"), "note", []string{nul, broken}},
		{"Highscore ablehnen: Begründung", orga, tournamentsURL + "/" + highscoreID + "/highscores/" + entryID + "/rejection", nil, "reason", []string{nul, broken}},
		{"Zurücksetzen: Begründung", orga, tournamentsURL + "/" + cupID + "/reset", nil, "reason", []string{nul, broken}},
		{"Abbrechen: Begründung", orga, tournamentsURL + "/" + cupID + "/cancellation", nil, "reason", []string{nul, broken}},
	} {
		for _, text := range target.texts {
			form := withValues(target.form)
			form.Set(target.field, text)
			result := target.client.postHTMX(t, target.address, form)
			s.check(t, target.name+" mit ungültigen Zeichen → Feldfehler", "200|1", result.code()+"|"+has(result.Body, "Die Eingabe enthält ungültige Zeichen"))
		}
	}
	s.check(t, "Ungültige Zeichen: nichts gespeichert", "running|1|0|submitted", s.tournamentStatus(t, cupID)+"|"+
		s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE tournament_id=$1", pairsID)+"|"+
		s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE tournament_id=$1 AND is_disqualified", cupID)+"|"+
		s.queryText(t, "SELECT status FROM tournament_highscore_entries WHERE id=$1", entryID))
}
