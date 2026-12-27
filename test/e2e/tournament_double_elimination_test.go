//go:build e2e

package e2e

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// testDoubleElimination prüft den Modus Double Elimination in einem eigenen Event
// „Doppelparty“ mit der Vorlage ModusDE (Teamgröße 1) und sechs Spielern:
// Baumgröße 8 → Gewinnerbaum 7, Verliererbaum 6, großes Finale + Rückspiel,
// 7 Zeitfenster. Danach: Durchspielen mit Bracket-Reset, Korrekturen mit
// Rückfrage und Disqualifikation im Verliererbaum.
func (s *suite) testDoubleElimination(t *testing.T) {
	anonymous, orga := s.anonymous, s.orgaClient
	state := &s.tournament

	// ---------- Spieler, Event, Turnier ----------
	doublePlayers, doubleEventID := s.registerPaidPlayers(t, "Doppler", "doppler", 6, "Doppelparty")                                                                 // DEU[…], $TEVDE
	versionID := s.queryText(t, "SELECT id FROM tournament_template_versions WHERE template_id=$1 ORDER BY version DESC LIMIT 1", state.doubleEliminationTemplateID) // $MDEV
	requireID(t, "MDEV", versionID)
	cupID := s.createTournament(t, doubleEventID, versionID, "Doppel KO Cup", "2030-08-11T12:00", "8", "0") // $TDE
	cupURL := managementTournamentsURL(doubleEventID) + "/" + cupID
	publicCupURL := publicTournamentsURL(doubleEventID) + "/" + cupID
	// addPlayer trägt einen Spieler als Ein-Personen-Team ein (deentry der Bash-Suite)
	addPlayer := func(index int) { s.addSoloTeam(t, cupID, doubleEventID, doublePlayers[index], "0") }
	matchColumns := func(columns, matchID string) string {
		return s.queryText(t, "SELECT "+columns+" FROM tournament_matches WHERE id=$1", matchID)
	}

	// ---------- Start: Mindestzahl, Baum ----------
	addPlayer(0)
	addPlayer(1)
	result := orga.postHTMX(t, cupURL+"/start", nil)
	s.check(t, "DE: Start mit 2 Teilnehmern → 409 mit Hinweis", "1|1|registration",
		has(result.Body, "Double Elimination braucht mindestens 3 vollständige Teams.")+"|"+result.hasStatus(http.StatusConflict)+"|"+s.tournamentStatus(t, cupID))
	for i := 2; i <= 5; i++ {
		addPlayer(i)
	}
	s.check(t, "DE: Start mit 6 → Seite", "/management/events/"+doubleEventID+"/tournaments/"+cupID,
		orga.postHTMX(t, cupURL+"/start", nil).header("HX-Redirect"))
	s.check(t, "DE: Spiele je Bereich, Zeitfenster, Freilose (SQL)", "running|grand_final:2,losers:6,winners:7|7|2", strings.Join([]string{
		s.tournamentStatus(t, cupID),
		s.queryText(t, "SELECT string_agg(stage||':'||n, ',' ORDER BY stage) FROM (SELECT stage, count(*) n FROM tournament_matches WHERE tournament_id=$1 GROUP BY stage) s", cupID),
		s.queryText(t, "SELECT count(*) FROM tournament_time_slots WHERE tournament_id=$1", cupID),
		s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND stage='winners' AND round=1 AND status='bye'", cupID)}, "|"))
	s.check(t, "DE: Verweise – jedes Spiel außer dem Rückspiel hat einen Sieger-Verweis, Gewinnerbaum Verlierer-Verweise", "1|7",
		s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND winner_next_match_id IS NULL", cupID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND stage='winners' AND loser_next_match_id IS NOT NULL", cupID))
	s.check(t, "DE: Zubringer liegen in früheren Zeitfenstern", "0",
		s.queryText(t, "SELECT count(*) FROM tournament_matches m JOIN tournament_matches n ON n.id IN (m.winner_next_match_id, m.loser_next_match_id) WHERE m.tournament_id=$1 AND n.time_slot <= m.time_slot", cupID))
	page := orga.get(t, cupURL).Body
	s.check(t, "DE: Admin-Seite zeigt drei Bereiche mit Rundennamen", "1|1|1|1|1|1", strings.Join([]string{
		has(page, `<h3 class="tournament-bracket-section__title">Gewinnerbaum</h3>`),
		has(page, `<h3 class="tournament-bracket-section__title">Verliererbaum</h3>`),
		has(page, `<h3 class="tournament-bracket-section__title">Großes Finale</h3>`),
		has(page, "Finale Verliererbaum"), has(page, "Großes Finale – Rückspiel"), has(page, "Gewinnerbaum Runde 1")}, "|"))
	s.check(t, "DE: Zeitfenster-Auswahl nennt die Bereiche", "1|1",
		has(page, `<option value="2">Gewinnerbaum Runde 2 · Verliererbaum Runde 1 – `)+"|"+has(page, `<option value="7">Großes Finale – Rückspiel – `))
	page = anonymous.get(t, publicCupURL).Body
	s.check(t, "DE: öffentliche Seite zeigt die Bereiche", "1|1|1",
		has(page, "tournament-bracket-section--winners")+"|"+has(page, "tournament-bracket-section--losers")+"|"+has(page, "tournament-bracket-section--grand_final"))

	// ---------- Durchspielen ----------
	// Immer das offene Spiel mit zwei Teams im frühesten Zeitfenster; Team 1
	// gewinnt, nur im großen Finale das Team aus dem Verliererbaum (→ Rückspiel).
	// Feste Obergrenze, damit ein Fehler nicht endlos läuft (15 Spiele reichen).
	playedMatchCount := 0 // $DEPLAYED
	for attempt := 1; attempt <= 40; attempt++ {
		nextMatch := s.queryText(t, "SELECT id||'|'||stage||'|'||round FROM tournament_matches WHERE tournament_id=$1 AND status='pending' AND team1_id IS NOT NULL AND team2_id IS NOT NULL ORDER BY time_slot, id LIMIT 1", cupID)
		if nextMatch == "" {
			break
		}
		nextMatchID, stageAndRound, _ := strings.Cut(nextMatch, "|")
		score := "score1=1&score2=0"
		if stageAndRound == "grand_final|1" {
			score = "score1=0&score2=1"
		}
		orga.postMatchForm(t, cupURL+"/matches/"+nextMatchID+"/score", curlForm(t, score))
		playedMatchCount++
	}
	grandFinalID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND stage='grand_final' AND round=1", cupID) // $GF
	rematchID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND stage='grand_final' AND round=2", cupID)    // $REMATCH
	requireID(t, "GF", grandFinalID)
	requireID(t, "REMATCH", rematchID)
	s.check(t, "DE: durchgespielt → beendet, 11 echte Spiele, keine offenen", "finished|11|0",
		s.tournamentStatus(t, cupID)+"|"+strconv.Itoa(playedMatchCount)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND status IN ('pending','reported')", cupID))
	// Platz 3 = Verlierer des Verliererbaum-Finales (letztes Spiel des Verliererbaums), Platz 1 = Sieger des Rückspiels
	losersFinalID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND stage='losers' ORDER BY round DESC, position LIMIT 1", cupID)
	placementNickname := func(teamID string) string {
		return s.queryText(t, "SELECT u.nickname FROM tournament_teams t JOIN users u ON u.id=t.captain_user_id WHERE t.id=$1", teamID)
	}
	losersFinalLoserID := s.queryText(t, "SELECT CASE WHEN winner_team_id=team1_id THEN team2_id ELSE team1_id END FROM tournament_matches WHERE id=$1", losersFinalID)
	rematchWinnerID := matchColumns("winner_team_id", rematchID)
	placements := placementsText(anonymous.get(t, publicCupURL).Body)
	s.check(t, "DE: Platzierung – Rang 1 Sieger des Rückspiels, Rang 3 Verlierer des Verliererbaum-Finales", "1|1|3",
		boolText(strings.HasPrefix(placements, "1:"+placementNickname(rematchWinnerID)+","))+"|"+
			boolText(strings.HasSuffix(placements, ",3:"+placementNickname(losersFinalLoserID)))+"|"+placementCount(placements))
	s.check(t, "DE: Rückspiel gespielt, Champion = Team aus dem Verliererbaum", "confirmed|1|1",
		matchColumns("status", rematchID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_matches g, tournament_matches r WHERE g.id=$1 AND r.id=$2 AND r.winner_team_id=g.team2_id AND r.team1_id=g.team2_id AND r.team2_id=g.team1_id", grandFinalID, rematchID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE match_id=$1 AND action='score_entered' AND details->'match'->>'kind'='grand_final_rematch'", rematchID))
	s.check(t, "DE: automatische Freilose im Verliererbaum, kein Spiel ohne Ergebnis", "2|0",
		s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND stage='losers' AND status='bye'", cupID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND status NOT IN ('confirmed','walkover','bye','skipped')", cupID))
	s.check(t, "DE: Rückspiel öffentlich mit Ergebnis", "1", has(anonymous.get(t, publicCupURL).Body, "Großes Finale – Rückspiel"))

	// ---------- Großes Finale für Team 1 korrigieren → Rückspiel entfällt ----------
	// Rückfrage, weil das Rückspiel schon ein Ergebnis hatte
	grandFinalScoreURL := cupURL + "/matches/" + grandFinalID + "/score"
	result = orga.postMatchForm(t, grandFinalScoreURL, curlForm(t, "score1=2&score2=0"))
	s.check(t, "DE: großes Finale korrigieren → Rückfrage nennt Rückspiel", "1|1|confirmed",
		has(result.Body, "Dadurch werden zurückgesetzt")+"|"+has(result.Body, "<li>Großes Finale – Rückspiel</li>")+"|"+matchColumns("status", rematchID))
	orga.postFollowUpPrompt(t, result)
	s.check(t, "DE: … bestätigt → Rückspiel entfällt, Champion = Platz 1, beendet", "skipped|||finished",
		matchColumns("status||'|'||COALESCE(team1_id::text,'')||'|'||COALESCE(winner_team_id::text,'')", rematchID)+"|"+s.tournamentStatus(t, cupID))
	s.check(t, "DE: … Seiten zeigen „nicht nötig“", "1|1",
		has(orga.get(t, cupURL).Body, "nicht nötig")+"|"+has(anonymous.get(t, publicCupURL).Body, "tournament-match--skipped"))
	s.check(t, "DE: entfallenes Rückspiel zurücksetzen → 409 geschlossen, auch ohne Paarung", "409 1|409 1", refusals(matchClosedMessage,
		s.postMatchWithoutPage(t, orga, cupURL+"/matches/"+rematchID+"/reset", formValues("reason", "")),
		orga.postHTMX(t, cupURL+"/matches/"+rematchID+"/reset", formValues("reason", ""))))

	// ---------- Korrektur eines frühen Gewinnerbaum-Spiels mit Siegerwechsel ----------
	earlyMatchID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND stage='winners' AND round=1 AND status='confirmed' ORDER BY position LIMIT 1", cupID) // $EARLY
	requireID(t, "EARLY", earlyMatchID)
	earlyWinnerNextID := matchColumns("winner_next_match_id", earlyMatchID) // $EARLY_NEXT
	earlyLoserNextID := matchColumns("loser_next_match_id", earlyMatchID)   // $EARLY_LOSER_NEXT
	requireID(t, "EARLY_NEXT", earlyWinnerNextID)
	requireID(t, "EARLY_LOSER_NEXT", earlyLoserNextID)
	earlyScoreURL := cupURL + "/matches/" + earlyMatchID + "/score"
	result = orga.postMatchForm(t, earlyScoreURL, curlForm(t, "score1=0&score2=1&reason=Vertauscht"))
	s.check(t, "DE: Korrektur Gewinnerbaum → Rückfrage (HTMX 200), nichts gespeichert", "1|1|1|1|finished", strings.Join([]string{
		has(result.Body, "Dadurch werden zurückgesetzt"), has(result.Body, "<li>Gewinnerbaum Runde 2 · Spiel"), result.hasStatus(http.StatusOK),
		matchColumns("score1", earlyMatchID), s.tournamentStatus(t, cupID)}, "|"))
	orga.postFollowUpPrompt(t, result)
	s.check(t, "DE: … bestätigt → Folgespiel im Gewinnerbaum offen, Verlierer getauscht, läuft", "pending|1|running",
		matchColumns("status", earlyWinnerNextID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_matches e, tournament_matches l WHERE e.id=$1 AND l.id=$2 AND e.team1_id IN (l.team1_id, l.team2_id)", earlyMatchID, earlyLoserNextID)+"|"+
			s.tournamentStatus(t, cupID))
	s.check(t, "DE: … Protokoll nennt Folgespiele im Verliererbaum", "1",
		s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE match_id=$1 AND action='score_corrected' AND EXISTS (SELECT 1 FROM jsonb_array_elements(details->'reset_matches') reset_match WHERE reset_match->>'kind' LIKE 'losers%')", earlyMatchID))

	// ---------- Disqualifikation eines Teams im Verliererbaum → Gegner kampflos ----------
	losersMatchID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND stage='losers' AND status='pending' AND team1_id IS NOT NULL AND team2_id IS NOT NULL ORDER BY time_slot, id LIMIT 1", cupID) // $LM
	requireID(t, "LM", losersMatchID)
	disqualifiedTeamID := matchColumns("team1_id", losersMatchID) // $LM_TEAM
	opponentTeamID := matchColumns("team2_id", losersMatchID)     // $LM_OPPONENT
	requireID(t, "LM_TEAM", disqualifiedTeamID)
	requireID(t, "LM_OPPONENT", opponentTeamID)
	orga.postHTMX(t, cupURL+"/teams/"+disqualifiedTeamID+"/disqualification", formValues("reason", "Nicht erschienen"))
	s.check(t, "DE: Disqualifikation im Verliererbaum → Gegner kampflos", "t|walkover|"+opponentTeamID,
		s.queryText(t, "SELECT is_disqualified FROM tournament_teams WHERE id=$1", disqualifiedTeamID)+"|"+matchColumns("status||'|'||winner_team_id", losersMatchID))
	s.check(t, "DE: … Protokoll nennt Spiel im Verliererbaum", "1",
		s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE team_id=$1 AND action='team_disqualified' AND EXISTS (SELECT 1 FROM jsonb_array_elements(details->'walkovers') walkover WHERE walkover->'match'->>'kind' LIKE 'losers%')", disqualifiedTeamID))
}
