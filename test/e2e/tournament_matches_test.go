//go:build e2e

package e2e

import (
	"net/http"
	"strings"
	"testing"
)

// testTournamentMatches prüft die Spielverwaltung der Orga am Duell Cup:
// Spielseite, Ergebnis eintragen, Meldung bestätigen, Korrektur mit Rückfrage
// bei Siegerwechsel, kampflos werten, Hinweise, Zurücksetzen, Turnierende und
// das eingefrorene abgebrochene Turnier. Danach ist der Duell Cup beendet.
func (s *suite) testTournamentMatches(t *testing.T) {
	anonymous, gast, orga := s.anonymous, s.gastClient, s.orgaClient
	state := &s.tournament
	eventID, duelCupID := state.eventID, state.duelCupID
	duelCupURL := managementTournamentsURL(eventID) + "/" + duelCupID
	publicDuelCupURL := publicTournamentsURL(eventID) + "/" + duelCupID
	matchesURL := duelCupURL + "/matches" // $MP
	quarterFinalID := state.duelCupMatches.quarterFinalID
	firstSemiFinalID := state.duelCupMatches.firstSemiFinalID
	secondSemiFinalID := state.duelCupMatches.secondSemiFinalID
	finalID := state.duelCupMatches.finalID
	byeID := state.duelCupMatches.byeID
	quarterFinalURL := matchesURL + "/" + quarterFinalID
	finalURL := matchesURL + "/" + finalID
	// matchColumns liest Spalten eines Spiels (z. B. "status||'|'||score1")
	matchColumns := func(columns, matchID string) string {
		return s.queryText(t, "SELECT "+columns+" FROM tournament_matches WHERE id=$1", matchID)
	}
	tournamentStatus := func() string { return s.queryText(t, "SELECT status FROM tournaments WHERE id=$1", duelCupID) }

	// ---------- Spielseite ----------
	s.check(t, "Spielseite 200 / Teilnehmer 403 / unbekannt 404", "200|403|404",
		orga.get(t, quarterFinalURL).code()+"|"+gast.get(t, quarterFinalURL).code()+"|"+orga.get(t, matchesURL+"/999999").code())
	page := orga.get(t, quarterFinalURL).Body
	s.check(t, "Spielseite: Kopf, Werkzeuge, kein Zurücksetzen ohne Ergebnis", "1|1|1|1|1|0", strings.Join([]string{
		has(page, "Viertelfinale · Spiel 1"), has(page, `id="tournament-match-admin"`),
		has(page, `hx-post="/management/events/`+eventID+`/tournaments/`+duelCupID+`/matches/`+quarterFinalID+`/score"`),
		has(page, "Kampflos werten"), has(page, `class="back-link" href="/management/events/`+eventID+`/tournaments/`+duelCupID+`"`),
		has(page, "matches/"+quarterFinalID+`/reset"`)}, "|"))
	page = orga.get(t, duelCupURL).Body
	s.check(t, "Baum: Verwalten-Link (auch Freilos), kein Eintragen-Formular", "1|1|0",
		has(page, `href="/management/events/`+eventID+`/tournaments/`+duelCupID+`/matches/`+quarterFinalID+`">Verwalten`)+"|"+
			has(page, `href="/management/events/`+eventID+`/tournaments/`+duelCupID+`/matches/`+byeID+`">Verwalten`)+"|"+
			has(page, `name="score1"`))

	// ---------- Ergebnis eintragen ----------
	result := orga.postMatchForm(t, quarterFinalURL+"/score", curlForm(t, "score1=2&score2=2"))
	s.check(t, "Unentschieden → Feldfehler (HTMX 200)", "1|1", has(result.Body, "Unentschieden gibt es nicht")+"|"+result.hasStatus(http.StatusOK))
	s.check(t, "Unentschieden ohne HTMX 422", "422", orga.postMatchFormPage(t, quarterFinalURL+"/score", curlForm(t, "score1=2&score2=2")).code())
	s.check(t, "Spiel eines anderen Turniers 404", "404",
		s.postMatchWithoutPage(t, orga, "/management/events/"+eventID+"/tournaments/999999/matches/"+quarterFinalID+"/score", curlForm(t, "score1=1&score2=0")).code())
	// Spiel über die Adresse eines anderen, bestehenden Turniers: der Store prüft die Zugehörigkeit
	otherTournamentPath := s.queryText(t, "SELECT '/management/events/'||event_id||'/tournaments/'||id FROM tournaments WHERE id<>$1 ORDER BY id LIMIT 1", duelCupID) // $OTHER
	if !strings.HasPrefix(otherTournamentPath, "/management/events/") {
		t.Fatalf("setup kaputt: OTHER=%q", otherTournamentPath)
	}
	foreignMatchURL := otherTournamentPath + "/matches/" + quarterFinalID
	s.check(t, "Spiel über ein anderes Turnier: Seite, Eintragen, Bestätigen, kampflos, Zurücksetzen, Hinweis → 404, nichts geändert",
		"404|404|404|404|404|404|pending|0", strings.Join([]string{
			orga.get(t, foreignMatchURL).code(),
			s.postMatchWithoutPage(t, orga, foreignMatchURL+"/score", curlForm(t, "score1=1&score2=0")).code(),
			s.postMatchWithoutPage(t, orga, foreignMatchURL+"/confirm", nil).code(),
			s.postMatchWithoutPage(t, orga, foreignMatchURL+"/walkover", formValues("winner_team_id", matchColumns("team1_id", quarterFinalID))).code(),
			s.postMatchWithoutPage(t, orga, foreignMatchURL+"/reset", formValues("reason", "")).code(),
			orga.postHTMX(t, foreignMatchURL+"/note", formValues("note", "fremd")).code(),
			matchColumns("status", quarterFinalID),
			s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE match_id=$1", quarterFinalID)}, "|"))
	s.check(t, "Teilnehmer: Ergebnis eintragen 403", "403", s.postMatchWithoutPage(t, gast, quarterFinalURL+"/score", curlForm(t, "score1=1&score2=0")).code())
	result = orga.postMatchForm(t, quarterFinalURL+"/score", curlForm(t, "score1=3&score2=1&reason="+tooLongText))
	s.check(t, "Begründung zu lang → Feldfehler (HTMX 200), nichts gespeichert", "1|1|pending",
		has(result.Body, "Begründung darf höchstens 300")+"|"+result.hasStatus(http.StatusOK)+"|"+matchColumns("status", quarterFinalID))
	s.check(t, "Begründung zu lang ohne HTMX 422", "422", orga.postMatchFormPage(t, quarterFinalURL+"/score", curlForm(t, "score1=3&score2=1&reason="+tooLongText)).code())
	result = orga.postMatchForm(t, quarterFinalURL+"/score", curlForm(t, "score1=3&score2=1&reason= Schiri "))
	firstTeamID := matchColumns("team1_id", quarterFinalID)  // $W
	secondTeamID := matchColumns("team2_id", quarterFinalID) // $W2
	s.check(t, "Eintragen → bestätigt, Sieger rückt vor, Abschnitt + Toast", "confirmed|1|1|1",
		matchColumns("status", quarterFinalID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE id=$1 AND team1_id=$2", firstSemiFinalID, firstTeamID)+"|"+
			has(result.Body, `id="tournament-match-admin"`)+"|"+has(result.header("HX-Trigger"), "Ergebnis gespeichert"))
	s.check(t, "… Protokoll mit Begründung (SQL)", "1",
		s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE match_id=$1 AND action='score_entered' AND reason='Schiri' AND details->'match'->>'kind'='quarter_final' AND details->'match'->>'position'='1' AND details->>'score1'='3' AND details->>'score2'='1' AND actor_user_id IS NOT NULL", quarterFinalID))
	s.check(t, "Eintragen ohne HTMX → Redirect auf die Spielseite", "303 "+quarterFinalURL,
		orga.postMatchFormPage(t, quarterFinalURL+"/score", curlForm(t, "score1=3&score2=1")).codeAndRedirect())
	page = orga.get(t, quarterFinalURL).Body
	s.check(t, "Spielseite: Korrigieren + Zurücksetzen mit Rückfrage", "1|1",
		has(page, "Ergebnis korrigieren")+"|"+has(page, `hx-confirm="Ergebnis von Viertelfinale · Spiel 1 zurücksetzen?`))

	// ---------- Meldung bestätigen (Meldung per SQL, Orga übernimmt sie aus dem Baum) ----------
	s.exec(t, "UPDATE tournament_matches SET score1=0, score2=5, status='reported', reported_by_user_id=$1, reported_at=now() WHERE id=$2",
		state.playerIDs[0], firstSemiFinalID)
	page = orga.get(t, duelCupURL).Body
	s.check(t, "Seite: Meldung + Bestätigen", "1|1", has(page, "gemeldet von Spieler1")+"|"+has(page, ">Bestätigen</button>"))
	s.check(t, "Bestätigen mit anderen Punkten als gemeldet → 409, wie gemeldet 200", "409|200",
		orga.postHTMX(t, matchesURL+"/"+firstSemiFinalID+"/confirm", curlForm(t, "score1=9&score2=0")).code()+"|"+
			orga.postMatchForm(t, matchesURL+"/"+firstSemiFinalID+"/confirm", nil).code())
	s.check(t, "Meldung bestätigen → Team 2 rückt vor, Punkte wie gemeldet", "confirmed|0|1|1",
		matchColumns("status||'|'||score1", firstSemiFinalID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_matches f, tournament_matches m WHERE m.id=$1 AND f.id=$2 AND f.team1_id=m.team2_id", firstSemiFinalID, finalID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE match_id=$1 AND action='score_confirmed' AND details->'match'->>'kind'='semi_final' AND details->'match'->>'position'='1'", firstSemiFinalID))

	// ---------- Korrektur mit und ohne Siegerwechsel ----------
	result = orga.postMatchForm(t, quarterFinalURL+"/score", curlForm(t, "score1=4&score2=1"))
	s.check(t, "Korrektur ohne Siegerwechsel: ohne Rückfrage", "0|4|confirmed",
		has(result.Body, "Dadurch werden zurückgesetzt")+"|"+matchColumns("score1", quarterFinalID)+"|"+matchColumns("status", firstSemiFinalID))
	result = orga.postMatchForm(t, quarterFinalURL+"/score", curlForm(t, "score1=0&score2=1&reason=Vertauscht"))
	s.check(t, "Korrektur mit Siegerwechsel → Rückfrage (HTMX 200), nichts gespeichert", "1|1|1|1|1|4|confirmed", strings.Join([]string{
		has(result.Body, "Dadurch werden zurückgesetzt"), has(result.Body, "<li>Halbfinale · Spiel 1</li>"),
		has(result.Body, `name="reset_match_id" value="`+firstSemiFinalID+`"`), has(result.Body, `name="reason" value="Vertauscht"`),
		result.hasStatus(http.StatusOK), matchColumns("score1", quarterFinalID), matchColumns("status", firstSemiFinalID)}, "|"))
	s.check(t, "Rückfrage ohne HTMX: ganze Seite 200", "200|1",
		orga.postMatchFormPage(t, quarterFinalURL+"/score", curlForm(t, "score1=0&score2=1")).code()+"|"+
			has(orga.postMatchFormPage(t, quarterFinalURL+"/score", curlForm(t, "score1=0&score2=1")).Body, "Trotzdem speichern"))
	orga.postFollowUpPrompt(t, result)
	s.check(t, "… bestätigt → Folgespiele zurückgesetzt (SQL)", secondTeamID+"|pending|"+secondTeamID+"|||",
		matchColumns("winner_team_id", quarterFinalID)+"|"+
			matchColumns("status||'|'||team1_id||'|'||COALESCE(winner_team_id::text,'')||'|'||COALESCE(score1::text,'')||'|'||COALESCE(reported_by_user_id::text,'')", firstSemiFinalID))
	s.check(t, "… Platz im Finale leer, Protokoll nennt Folgespiel", "|1",
		matchColumns("COALESCE(team1_id::text,'')", finalID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE match_id=$1 AND action='score_corrected' AND reason='Vertauscht' AND details->>'score1'='0' AND details->>'score2'='1' AND details->'reset_matches' @> '[{\"kind\":\"semi_final\",\"position\":1}]'", quarterFinalID))

	// ---------- Kampflos: Halbfinale 2 (zwei Freilos-Sieger) ----------
	secondSemiFinalURL := matchesURL + "/" + secondSemiFinalID
	walkoverWinnerID := matchColumns("team1_id", secondSemiFinalID) // $M4A
	s.check(t, "Kampflos: Team nicht im Spiel 409", "409 1", refusals("Das gewählte Team spielt nicht in diesem Spiel.",
		orga.postMatchForm(t, secondSemiFinalURL+"/walkover", formValues("winner_team_id", firstTeamID))))
	result = orga.postMatchForm(t, secondSemiFinalURL+"/walkover", nil)
	s.check(t, "Kampflos ohne Sieger → Feldfehler (HTMX 200)", "1|1", has(result.Body, "Bitte den Sieger wählen")+"|"+result.hasStatus(http.StatusOK))
	result = orga.postMatchForm(t, secondSemiFinalURL+"/walkover", formValues("reason", "nicht erschienen", "winner_team_id", walkoverWinnerID))
	s.check(t, "Kampflos → walkover, Sieger rückt vor, Toast", "walkover|"+walkoverWinnerID+"||1|1",
		matchColumns("status||'|'||winner_team_id||'|'||COALESCE(score1::text,'')", secondSemiFinalID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE id=$1 AND team2_id=$2", finalID, walkoverWinnerID)+"|"+
			has(result.header("HX-Trigger"), "kampflos gewertet"))
	s.check(t, "… Protokoll + Baum: kampflos", "1|1",
		s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE match_id=$1 AND action='walkover' AND reason='nicht erschienen' AND details->'match'->>'kind'='semi_final' AND details->'match'->>'position'='2' AND details->>'winner'<>'' AND details->>'opponent'<>''", secondSemiFinalID)+"|"+
			has(anonymous.get(t, publicDuelCupURL).Body, "tournament-match--walkover"))

	// ---------- Hinweise ----------
	result = orga.postHTMX(t, finalURL+"/note", formValues("note", tooLongText))
	s.check(t, "Hinweis zu lang → Feldfehler (HTMX 200), ohne HTMX 422", "1|1|422",
		has(result.Body, "Hinweis darf höchstens 300")+"|"+result.hasStatus(http.StatusOK)+"|"+orga.post(t, finalURL+"/note", formValues("note", tooLongText)).code())
	result = orga.postHTMX(t, finalURL+"/note", formValues("note", "  Server 10.0.0.5, Tisch 3  "))
	s.check(t, "Hinweis gespeichert (getrimmt), Toast, Protokoll", "Server 10.0.0.5, Tisch 3|1|1",
		matchColumns("note", finalID)+"|"+has(result.header("HX-Trigger"), "Hinweis gespeichert")+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE match_id=$1 AND action='note_saved'", finalID))
	s.check(t, "Hinweis öffentlich und im Admin-Baum sichtbar", "1|1",
		has(anonymous.get(t, publicDuelCupURL).Body, `<p class="tournament-match__note">Server 10.0.0.5, Tisch 3</p>`)+"|"+
			has(orga.get(t, duelCupURL).Body, "tournament-match__note"))
	byeURL := matchesURL + "/" + byeID
	s.check(t, "Freilos: Hinweis erlaubt, Seite nur Hinweis", "200|0|1",
		orga.postHTMX(t, byeURL+"/note", formValues("note", "Tisch 7")).code()+"|"+
			has(orga.get(t, byeURL).Body, "matches/"+byeID+`/score"`)+"|"+has(orga.get(t, byeURL).Body, "matches/"+byeID+`/note"`))
	byeWinner := formValues("winner_team_id", matchColumns("winner_team_id", byeID))
	s.check(t, "Freilos: eintragen, kampflos, zurücksetzen → 409 geschlossen", "409 1|409 1|409 1", refusals(matchClosedMessage,
		s.postMatchWithoutPage(t, orga, byeURL+"/score", curlForm(t, "score1=1&score2=0")), s.postMatchWithoutPage(t, orga, byeURL+"/walkover", byeWinner),
		s.postMatchWithoutPage(t, orga, byeURL+"/reset", nil)))
	s.check(t, "… auch ohne Paarung: geschlossen kommt vor veraltet", "409 1|409 1|409 1", refusals(matchClosedMessage,
		orga.postHTMX(t, byeURL+"/score", curlForm(t, "score1=1&score2=0")), orga.postHTMX(t, byeURL+"/walkover", byeWinner), orga.postHTMX(t, byeURL+"/reset", nil)))
	s.check(t, "Offenes Spiel zurücksetzen → 409 geschlossen", "409 1|pending", refusals(matchClosedMessage, s.postMatchWithoutPage(t, orga, finalURL+"/reset", nil))+"|"+
		matchColumns("status", finalID))

	// ---------- Rest spielen: Halbfinale 1, Finale; Korrektur und Zurücksetzen ----------
	orga.postMatchForm(t, matchesURL+"/"+firstSemiFinalID+"/score", curlForm(t, "score1=1&score2=0"))
	// Das Spiel um Platz 3 (Verlierer der Halbfinals) gehört zum Turnierende: erst Platz 3, dann das Finale.
	thirdPlaceID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND stage='third_place'", duelCupID)
	s.check(t, "Spiel um Platz 3: beide Halbfinal-Verlierer stehen darin (SQL)", "2",
		s.queryText(t, "SELECT (team1_id IS NOT NULL)::int+(team2_id IS NOT NULL)::int FROM tournament_matches WHERE id=$1", thirdPlaceID))
	orga.postMatchForm(t, matchesURL+"/"+thirdPlaceID+"/score", curlForm(t, "score1=1&score2=0"))
	result = orga.postMatchForm(t, finalURL+"/score", curlForm(t, "score1=1&score2=0"))
	s.check(t, "Finale eingetragen → finished, Toast", "finished|1", tournamentStatus()+"|"+has(result.header("HX-Trigger"), "Turnier ist beendet"))
	finalSecondTeamID := matchColumns("team2_id", finalID) // $FB
	result = orga.postMatchForm(t, finalURL+"/score", curlForm(t, "score1=0&score2=2"))
	s.check(t, "Finale im beendeten Turnier korrigieren (ohne Rückfrage)", "0|finished|"+finalSecondTeamID,
		has(result.Body, "Dadurch werden zurückgesetzt")+"|"+tournamentStatus()+"|"+matchColumns("winner_team_id", finalID))
	result = orga.postMatchForm(t, finalURL+"/reset", formValues("reason", "Neu ansetzen"))
	s.check(t, "Finale zurücksetzen → Turnier läuft wieder", "running|pending||1",
		tournamentStatus()+"|"+matchColumns("status||'|'||COALESCE(winner_team_id::text,'')", finalID)+"|"+has(result.header("HX-Trigger"), "Ergebnis zur"))
	page = orga.get(t, finalURL).Body
	s.check(t, "Spielseite: Protokoll des Spiels", "1|1|1|1", strings.Join([]string{
		has(page, `id="tournament-log"`), has(page, "Finale: Ergebnis zurückgesetzt"), has(page, "Neu ansetzen"),
		has(page, "Finale: Hinweis „Server 10.0.0.5, Tisch 3“ gespeichert.")}, "|"))
	page = orga.get(t, duelCupURL).Body
	s.check(t, "… Turnierseite: Protokoll enthält alle Eingriffe", "1|1|1",
		has(page, "zurückgesetzt: Halbfinale · Spiel 1")+"|"+has(page, "kampflos für")+"|"+has(page, "Ergebnis bestätigt"))
	orga.postMatchForm(t, finalURL+"/score", curlForm(t, "score1=1&score2=0"))
	s.check(t, "Finale bestätigt → finished", "finished|0",
		tournamentStatus()+"|"+s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND status IN ('pending','reported')", duelCupID))
	s.check(t, "… Seite: beendet", "1", has(orga.get(t, duelCupURL).Body, "<dd>beendet</dd>"))

	// ---------- Abgebrochenes Turnier ist eingefroren ----------
	s.exec(t, "UPDATE tournaments SET status='cancelled' WHERE id=$1", duelCupID)
	s.check(t, "Abgebrochen: eintragen/kampflos/zurücksetzen/Hinweis/bestätigen 409", "409 1|409 1|409 1|409 1|409 1", refusals(tournamentCancelledMessage,
		s.postMatchWithoutPage(t, orga, finalURL+"/score", curlForm(t, "score1=2&score2=0")),
		s.postMatchWithoutPage(t, orga, finalURL+"/walkover", formValues("winner_team_id", finalSecondTeamID)),
		s.postMatchWithoutPage(t, orga, finalURL+"/reset", nil),
		orga.postHTMX(t, finalURL+"/note", formValues("note", "x")),
		s.postMatchWithoutPage(t, orga, finalURL+"/confirm", nil)))
	s.check(t, "Abgebrochenes Turnier: auch ohne Paarung und beim Freilos nennt die Meldung den Abbruch", "409 1|409 1", refusals(tournamentCancelledMessage,
		orga.postHTMX(t, finalURL+"/reset", nil), orga.postHTMX(t, byeURL+"/reset", nil)))
	s.check(t, "Abgebrochen: Spielseite nur Anzeige", "1|0",
		has(orga.get(t, finalURL).Body, "lässt sich nicht mehr ändern")+"|"+has(orga.get(t, finalURL).Body, "matches/"+finalID+`/note"`))
	s.exec(t, "UPDATE tournaments SET status='finished' WHERE id=$1", duelCupID)

	s.testShownMatchState(t)
}
