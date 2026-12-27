//go:build e2e

package e2e

// Spiele, die sich ändern, während jemand die Seite offen hat (Aufruf in testTournamentMatches): Was die Orga bestätigt oder
// eingreift und was ein Captain meldet, gilt nur für den Stand, den die Seite gezeigt hat, und geänderte Meldungen stehen im Protokoll.

import (
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// shownCup ist ein laufendes Einzelturnier mit vier Teilnehmern in einem eigenen Event: zwei Halbfinals, Finale, Spiel um Platz 3.
type shownCup struct {
	eventID        int64
	cupURL         string // Turnierseite der Orga
	publicURL      string
	semiFinalIDs   [2]string
	finalID        string
	userIDs        []int64
	firstCaptain   *client // Teilnehmer auf Platz 1 des ersten Halbfinales
	secondCaptain  *client // … auf Platz 2
	firstCaptainID string
}

// startShownCup legt das Turnier an und startet es; removeShownCup räumt es wieder ab.
func (s *suite) startShownCup(t *testing.T) shownCup {
	t.Helper()
	var cup shownCup
	for i := 1; i <= 4; i++ {
		email := "stand" + strconv.Itoa(i) + "@stand.example.org"
		s.registerPlayer(t, "Stand"+strconv.Itoa(i), email)
		cup.userIDs = append(cup.userIDs, s.lockID(t, "SELECT id FROM users WHERE email = $1", email))
	}
	cup.eventID = s.lockEvent(t, "Gezeigter Stand", "paid", cup.userIDs...)
	tournamentID := s.lockTournament(t, cup.eventID, "Gezeigter Stand", 1)
	for _, userID := range cup.userIDs {
		s.lockTeam(t, tournamentID, "", userID)
	}
	path := "/" + strconv.FormatInt(tournamentID, 10)
	cup.cupURL, cup.publicURL = managementTournamentsURL(strconv.FormatInt(cup.eventID, 10))+path, publicTournamentsURL(strconv.FormatInt(cup.eventID, 10))+path
	s.orgaClient.postHTMX(t, cup.cupURL+"/start", nil)
	matchID := func(condition string) string {
		id := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id = $1 AND stage = 'bracket' AND "+condition, tournamentID)
		requireID(t, "Spiel "+condition, id)
		return id
	}
	cup.semiFinalIDs, cup.finalID = [2]string{matchID("round = 1 AND position = 0"), matchID("round = 1 AND position = 1")}, matchID("round = 2")
	cup.firstCaptain, cup.firstCaptainID = s.loginMatchCaptain(t, cup.semiFinalIDs[0], "team1_id")
	cup.secondCaptain, _ = s.loginMatchCaptain(t, cup.semiFinalIDs[0], "team2_id")
	return cup
}

// loginMatchCaptain meldet den Captain an, dessen Team im Spiel auf dem Platz slot (team1_id oder team2_id) steht.
func (s *suite) loginMatchCaptain(t *testing.T, matchID, slot string) (captain *client, userID string) {
	t.Helper()
	userID = s.queryText(t, "SELECT captain_user_id FROM tournament_teams JOIN tournament_matches m ON m."+slot+" = tournament_teams.id WHERE m.id = $1", matchID)
	return s.loginPlayer(t, s.queryText(t, "SELECT email FROM users WHERE id = $1", userID)), userID
}

// removeShownCup löscht Event, Vorlage und Konten von startShownCup.
func (s *suite) removeShownCup(t *testing.T, cup shownCup) {
	t.Helper()
	s.exec(t, "DELETE FROM events WHERE id = $1", cup.eventID)
	s.exec(t, "DELETE FROM tournament_templates WHERE id IN (SELECT template_id FROM tournament_template_versions WHERE name = 'Gezeigter Stand')")
	s.exec(t, "DELETE FROM users WHERE id = ANY($1)", cup.userIDs)
}

// matchState liefert Status, Punkte und Zahl der Protokolleinträge eines Spiels.
func (s *suite) matchState(t *testing.T, matchID string) string {
	t.Helper()
	return s.queryText(t, `SELECT status || '|' || COALESCE(score1::text, '-') || ':' || COALESCE(score2::text, '-') || '|' ||
		(SELECT count(*) FROM tournament_log_entries WHERE match_id = m.id) FROM tournament_matches m WHERE id = $1`, matchID)
}

// testShownMatchState prüft Meldungen und Eingriffe, deren Seite nicht mehr dem gespeicherten Stand entspricht.
func (s *suite) testShownMatchState(t *testing.T) {
	cup := s.startShownCup(t)
	s.testChangedReports(t, cup)
	s.testConfirmShownReport(t, cup)
	s.testInterventionInShownPairing(t, cup)
	s.testNamedFollowUps(t, cup)
	s.removeShownCup(t, cup)

	// Ein eigenes Turnier: Der Tausch der Teams geht nur, solange kein Ergebnis bestätigt ist
	cup = s.startShownCup(t)
	s.testReportAfterSwap(t, cup)
	s.testReportAfterCorrection(t, cup)
	s.removeShownCup(t, cup)
}

// testChangedReports überschreibt Meldungen: Jede Änderung steht im Protokoll, höchstens zehn je Konto und Spiel.
func (s *suite) testChangedReports(t *testing.T, cup shownCup) {
	matchID := cup.semiFinalIDs[0]
	reportURL := cup.publicURL + "/matches/" + matchID + "/report"
	report := func(captain *client, ownScore, opponentScore int) response {
		return captain.postMatchForm(t, reportURL, formValues("own_score", strconv.Itoa(ownScore), "opponent_score", strconv.Itoa(opponentScore)))
	}
	report(cup.firstCaptain, 3, 0)
	report(cup.firstCaptain, 3, 0)
	s.check(t, "Erste und gleiche Meldung: kein Protokoll", "reported|3:0|0", s.matchState(t, matchID))
	report(cup.secondCaptain, 0, 3)
	s.check(t, "Gegner meldet dasselbe: kein Protokoll, zuletzt gemeldet zählt", "reported|3:0|0|true", s.matchState(t, matchID)+"|"+
		s.queryText(t, "SELECT (reported_by_user_id <> $2::bigint)::text FROM tournament_matches WHERE id = $1", matchID, cup.firstCaptainID))
	report(cup.secondCaptain, 2, 1)
	s.check(t, "Gegner überschreibt die Meldung: Protokoll mit altem und neuem Ergebnis", "reported|1:2|1|3:0 1:2", s.matchState(t, matchID)+"|"+
		s.queryText(t, `SELECT (details->>'previous_score1') || ':' || (details->>'previous_score2') || ' ' || (details->>'score1') || ':' || (details->>'score2')
			FROM tournament_log_entries WHERE match_id = $1 AND action = 'report_changed' AND actor_user_id IS NOT NULL`, matchID))

	// Grenze: Der erste Captain ändert zehnmal, die elfte Änderung lehnt das Formular ab
	for i := 1; i <= 10; i++ {
		report(cup.firstCaptain, 10+i, 0)
	}
	s.check(t, "Zehn geänderte Meldungen sind erlaubt", "reported|20:0|11", s.matchState(t, matchID))
	const limitHint = "sprich bitte die Orga an"
	answer := report(cup.firstCaptain, 77, 0)
	s.check(t, "Elfte Änderung (HTMX): 200, Hinweis am Formular mit der Eingabe, nichts gespeichert", "200|1|1|reported|20:0|11",
		answer.code()+"|"+has(answer.Body, limitHint)+"|"+has(answer.Body, `value="77"`)+"|"+s.matchState(t, matchID))
	answer = cup.firstCaptain.postMatchFormPage(t, reportURL, formValues("own_score", "77", "opponent_score", "0"))
	s.check(t, "… ohne HTMX: ganze Seite mit 429", "429|1|reported|20:0|11", answer.code()+"|"+has(answer.Body, limitHint)+"|"+s.matchState(t, matchID))
	s.check(t, "… dieselben Punkte noch einmal melden geht", "200|1|reported|20:0|11", func() string {
		same := report(cup.firstCaptain, 20, 0)
		return same.code() + "|" + has(same.header("HX-Trigger"), "Ergebnis gemeldet") + "|" + s.matchState(t, matchID)
	}())
	report(cup.secondCaptain, 4, 0)
	s.check(t, "Die Grenze gilt je Konto: Der Gegner darf noch ändern", "reported|0:4|12", s.matchState(t, matchID))
	labels := s.queryText(t, `SELECT (details->>'team1') || '|' || (details->>'team2') FROM tournament_log_entries WHERE match_id = $1 ORDER BY id DESC LIMIT 1`, matchID)
	firstLabel, secondLabel, _ := strings.Cut(labels, "|")
	s.check(t, "Spielseite: Protokoll nennt altes und neues Ergebnis", "1", has(s.orgaClient.get(t, cup.cupURL+"/matches/"+matchID).Body,
		"Halbfinale · Spiel 1: Meldung geändert – "+firstLabel+" 0:4 "+secondLabel+" (vorher 20:0)."))
}

// testConfirmShownReport bestätigt Meldungen, die seit dem Laden der Turnierseite überschrieben wurden: Bestätigt wird nur, was
// die Orga gesehen hat.
func (s *suite) testConfirmShownReport(t *testing.T, cup shownCup) {
	orga, matchID := s.orgaClient, cup.semiFinalIDs[0]
	confirmURL := cup.cupURL + "/matches/" + matchID + "/confirm"
	const changedMessage = "Die Meldung hat sich inzwischen geändert – bitte die Seite neu laden und noch einmal prüfen."
	before := s.matchState(t, matchID)
	// refused sendet das Formular und liefert Status, Meldung und ob das Spiel unverändert ist
	refused := func(form url.Values) string {
		answer := orga.postHTMX(t, confirmURL, form)
		return answer.code() + "|" + has(answer.Body, changedMessage) + "|" + boolText(s.matchState(t, matchID) == before)
	}

	// 1. Der Captain überschreibt die Meldung (bisher 0:4), während die Seite der Orga offen ist
	shown := hiddenFieldsIn(t, orga.get(t, cup.cupURL).Body, confirmURL)
	cup.secondCaptain.postMatchForm(t, cup.publicURL+"/matches/"+matchID+"/report", formValues("own_score", "0", "opponent_score", "5"))
	before = s.matchState(t, matchID)
	s.check(t, "Überschriebene Meldung bestätigen → 409, nichts gespeichert", "409|1|1|reported|5:0|13", refused(shown)+"|"+before)

	// 2. Fehlende Felder, andere Punkte und eine andere Paarung gelten ebenso als geändert
	shown = hiddenFieldsIn(t, orga.get(t, cup.cupURL).Body, confirmURL)
	s.check(t, "Das Formular schickt Punkte und Teams", "5|0|2", shown.Get("score1")+"|"+shown.Get("score2")+"|"+
		s.queryText(t, "SELECT (team1_id::text = $2)::int + (team2_id::text = $3)::int FROM tournament_matches WHERE id = $1", matchID, shown.Get("team1_id"), shown.Get("team2_id")))
	s.check(t, "Bestätigen ohne Felder → 409", "409|1|1", refused(nil))
	for _, name := range []string{"score1", "score2", "team1_id", "team2_id"} {
		incomplete := withValues(shown)
		incomplete.Del(name)
		s.check(t, "Bestätigen ohne "+name+" → 409", "409|1|1", refused(incomplete))
	}
	swapped := withValues(shown)
	swapped.Set("team1_id", shown.Get("team2_id"))
	swapped.Set("team2_id", shown.Get("team1_id"))
	s.check(t, "Bestätigen mit einer anderen Paarung → 409", "409|1|1", refused(swapped))

	// 3. Wer nichts darf, bekommt weiter 403; die unveränderte Meldung lässt sich bestätigen, danach gibt es keine mehr
	s.check(t, "Teilnehmer: Bestätigen 403", "403", cup.secondCaptain.postHTMX(t, confirmURL, shown).code())
	s.check(t, "Gezeigte Meldung bestätigen → bestätigt, eine mitgeschickte Begründung zählt nicht", "200|confirmed|5:0|14|",
		orga.postHTMX(t, confirmURL, withValues(shown, "reason", "untergeschoben")).code()+"|"+s.matchState(t, matchID)+"|"+
			s.queryText(t, "SELECT reason FROM tournament_log_entries WHERE match_id = $1 ORDER BY id DESC LIMIT 1", matchID))
	answer := orga.postHTMX(t, confirmURL, formValues("score1", "9"))
	s.check(t, "Noch einmal bestätigen → 409, keine Meldung", "409|1", answer.code()+"|"+has(answer.Body, "Es gibt keine Meldung zum Bestätigen"))
}

// testInterventionInShownPairing greift mit einer Seite ein, deren Paarung nicht mehr stimmt: Inzwischen hat die Orga ein
// Halbfinale korrigiert, im Finale steht ein anderes Team. Vorher hätten die Punkte für das falsche Team gezählt.
func (s *suite) testInterventionInShownPairing(t *testing.T, cup shownCup) {
	orga := s.orgaClient
	semiFinalURL, finalURL := cup.cupURL+"/matches/"+cup.semiFinalIDs[0], cup.cupURL+"/matches/"+cup.finalID
	const outdatedMessage = "Der Eintrag wurde inzwischen geändert"

	// 1. Die Finalseite ist offen, dann wechselt der Sieger des ersten Halbfinales
	orga.postMatchForm(t, cup.cupURL+"/matches/"+cup.semiFinalIDs[1]+"/score", formValues("score1", "1", "score2", "0"))
	openPage := orga.get(t, finalURL).Body
	remainingTeamID := s.queryText(t, "SELECT team2_id FROM tournament_matches WHERE id = $1", cup.finalID)
	orga.postMatchForm(t, semiFinalURL+"/score", formValues("score1", "0", "score2", "5"))
	s.check(t, "Aufbau: Halbfinale korrigiert, Finale offen", "confirmed|0:5|15 pending|-:-|0", s.matchState(t, cup.semiFinalIDs[0])+" "+s.matchState(t, cup.finalID))

	// refused sendet ein Formular des Finales und liefert Status, Meldung und ob das Spiel unverändert ist
	refused := func(tool string, form url.Values) string {
		before := s.matchState(t, cup.finalID)
		answer := orga.postHTMX(t, finalURL+tool, form)
		return answer.code() + "|" + has(answer.Body, outdatedMessage) + "|" + boolText(s.matchState(t, cup.finalID) == before)
	}
	points, winner := formValues("score1", "2", "score2", "1"), formValues("winner_team_id", remainingTeamID)
	s.check(t, "Eintragen mit alter Paarung → 409, nichts gespeichert", "409|1|1", refused("/score", mergeValues(points, hiddenFieldsIn(t, openPage, finalURL+"/score"))))
	s.check(t, "Kampflos mit alter Paarung → 409, nichts gespeichert", "409|1|1", refused("/walkover", mergeValues(winner, hiddenFieldsIn(t, openPage, finalURL+"/walkover"))))
	s.check(t, "Eintragen ohne Paarung → 409", "409|1|1", refused("/score", points))
	s.check(t, "Kampflos ohne Paarung → 409", "409|1|1", refused("/walkover", winner))
	s.check(t, "Veraltet vor Feldfehler: ungültige Punkte mit alter Paarung → 409", "409|1|1",
		refused("/score", mergeValues(formValues("score1", "2", "score2", "2"), hiddenFieldsIn(t, openPage, finalURL+"/score"))))

	// 2. Ein Feldfehler zeigt die abgeschickte Paarung wieder, nicht die frische: Sonst ginge der nächste Versuch durch
	stale := hiddenFieldsIn(t, openPage, finalURL+"/walkover")
	answer := orga.postHTMX(t, finalURL+"/walkover", stale)
	s.check(t, "Kampflos ohne Sieger: Feldfehler mit der abgeschickten Paarung", "200|1|1|true", answer.code()+"|"+has(answer.Body, "Bitte den Sieger wählen")+"|"+
		boolText(stale.Get("team1_id") != "")+"|"+strconv.FormatBool(hiddenFieldsIn(t, answer.Body, finalURL+"/walkover").Encode() == stale.Encode()))
	s.check(t, "… die anderen Formulare der Seite zeigen die frische", "1", boolText(hiddenFieldsIn(t, answer.Body, finalURL+"/score").Get("team1_id") ==
		s.queryText(t, "SELECT team1_id FROM tournament_matches WHERE id = $1", cup.finalID)))
	answer = orga.postHTMX(t, finalURL+"/walkover", formValues("team1_id", `"><script>alert(1)</script>`))
	s.check(t, "… ein untergeschobener Wert erscheint nur escaped", "200|0", answer.code()+"|"+has(answer.Body, "<script>alert(1)"))

	// 3. Zurücksetzen: Die neue Paarung hat schon wieder eine Meldung
	s.exec(t, "UPDATE tournament_matches SET score1 = 3, score2 = 0, status = 'reported', reported_at = now() WHERE id = $1", cup.finalID)
	s.check(t, "Zurücksetzen mit alter Paarung → 409, Meldung bleibt", "409|1|1", refused("/reset", hiddenFieldsIn(t, openPage, finalURL+"/score")))
	s.check(t, "Zurücksetzen ohne Paarung → 409", "409|1|1", refused("/reset", formValues("reason", "x")))
	s.check(t, "Teilnehmer: Eintragen, kampflos, zurücksetzen 403", "403|403|403", cup.firstCaptain.postHTMX(t, finalURL+"/score", points).code()+"|"+
		cup.firstCaptain.postHTMX(t, finalURL+"/walkover", winner).code()+"|"+cup.firstCaptain.postHTMX(t, finalURL+"/reset", nil).code())
	s.check(t, "Mit der gezeigten Paarung: zurückgesetzt", "200|pending|-:-|1", orga.postMatchForm(t, finalURL+"/reset", nil).code()+"|"+s.matchState(t, cup.finalID))
}

// testNamedFollowUps bestätigt die Rückfrage „Folgespiele zurücksetzen?“, während ein weiteres Folgespiel entschieden wurde:
// Zurückgesetzt wird nur, was die Rückfrage genannt hat.
func (s *suite) testNamedFollowUps(t *testing.T, cup shownCup) {
	orga := s.orgaClient
	semiFinalURL := cup.cupURL + "/matches/" + cup.semiFinalIDs[0]
	thirdPlaceID := s.queryText(t, "SELECT id FROM tournament_matches WHERE stage = 'third_place' AND tournament_id = (SELECT tournament_id FROM tournament_matches WHERE id = $1)", cup.finalID)
	named := func(answer response) string {
		return has(answer.Body, "<li>Spiel um Platz 3</li>") + "|" + has(answer.Body, "<li>Finale</li>")
	}
	states := func() string {
		return s.matchState(t, cup.semiFinalIDs[0]) + " " + s.matchState(t, thirdPlaceID) + " " + s.matchState(t, cup.finalID)
	}
	orga.postMatchForm(t, cup.cupURL+"/matches/"+thirdPlaceID+"/score", formValues("score1", "1", "score2", "0"))
	prompt := orga.postMatchForm(t, semiFinalURL+"/score", formValues("score1", "5", "score2", "0", "reason", "Vertauscht"))
	s.check(t, "Rückfrage nennt nur das Spiel um Platz 3", "1|0", named(prompt))
	orga.postMatchForm(t, cup.cupURL+"/matches/"+cup.finalID+"/score", formValues("score1", "2", "score2", "0"))
	before := states()

	again := orga.postFollowUpPrompt(t, prompt)
	s.check(t, "Inzwischen ist auch das Finale entschieden → fragt mit beiden noch einmal, nichts gespeichert", "200|1|1|true",
		again.code()+"|"+named(again)+"|"+strconv.FormatBool(states() == before))
	fields := hiddenFieldsIn(t, again.Body, semiFinalURL+"/score")
	fields["reset_match_id"] = []string{thirdPlaceID, "999999", "x"}
	s.check(t, "Rückfrage mit fremden IDs → fragt noch einmal", "1|1|true", named(orga.postHTMX(t, semiFinalURL+"/score", fields))+"|"+strconv.FormatBool(states() == before))
	fields = hiddenFieldsIn(t, again.Body, semiFinalURL+"/score")
	fields.Set("team1_id", "")
	s.check(t, "Rückfrage mit anderer Paarung → 409", "409 1|true",
		refusals("Der Eintrag wurde inzwischen geändert", orga.postHTMX(t, semiFinalURL+"/score", fields))+"|"+strconv.FormatBool(states() == before))
	s.check(t, "Zweite Rückfrage bestätigt → gespeichert, beide wieder offen, Begründung im Protokoll", "200|confirmed|5:0|16 pending|-:-|1 pending|-:-|2|Vertauscht",
		orga.postFollowUpPrompt(t, again).code()+"|"+states()+"|"+
			s.queryText(t, "SELECT reason FROM tournament_log_entries WHERE match_id = $1 ORDER BY id DESC LIMIT 1", cup.semiFinalIDs[0]))
}

// ---------- Ergebnis melden ----------

// refusedReport sendet eine Meldung und liefert Status, ob die Antwort „inzwischen geändert“ sagt, und den Stand des Spiels.
func (s *suite) refusedReport(t *testing.T, captain *client, reportURL, matchID string, form url.Values) string {
	t.Helper()
	answer := captain.postHTMX(t, reportURL, form)
	return answer.code() + "|" + has(answer.Body, "Der Eintrag wurde inzwischen geändert") + "|" + has(answer.header("HX-Trigger"), "Ergebnis gemeldet") + "|" + s.matchState(t, matchID)
}

// testReportAfterSwap meldet mit einer Seite, deren Gegner die Orga inzwischen mit „Paarungen tauschen“ ausgewechselt hat. Vorher
// zählten die Punkte gegen den neuen Gegner.
func (s *suite) testReportAfterSwap(t *testing.T, cup shownCup) {
	matchID := cup.semiFinalIDs[0]
	reportURL := cup.publicURL + "/matches/" + matchID + "/report"
	points := formValues("own_score", "3", "opponent_score", "0")
	teamIn := func(matchID, slot string) string {
		return s.queryText(t, "SELECT "+slot+" FROM tournament_matches WHERE id = $1", matchID)
	}

	// 1. Der Captain hat die Seite offen, dann tauscht die Orga seinen Gegner
	stale := cup.firstCaptain.withShownMatch(t, reportURL, nil)
	oldOpponentID, newOpponentID := teamIn(matchID, "team2_id"), teamIn(cup.semiFinalIDs[1], "team2_id")
	s.orgaClient.postHTMX(t, cup.cupURL+"/swap", formValues("first_team_id", oldOpponentID, "second_team_id", newOpponentID))
	s.check(t, "Aufbau: Gegner getauscht, Spiel offen", newOpponentID+"|pending|-:-|0", teamIn(matchID, "team2_id")+"|"+s.matchState(t, matchID))
	const refused = "409|1|0|pending|-:-|0"
	s.check(t, "Melden nach „Paarungen tauschen“ mit alter Paarung → 409, nichts gemeldet", refused,
		s.refusedReport(t, cup.firstCaptain, reportURL, matchID, mergeValues(points, stale)))
	s.check(t, "Veraltet vor Feldfehler: Unentschieden mit alter Paarung → 409", refused,
		s.refusedReport(t, cup.firstCaptain, reportURL, matchID, mergeValues(formValues("own_score", "2", "opponent_score", "2"), stale)))
	answer := cup.firstCaptain.post(t, reportURL, mergeValues(points, stale))
	s.check(t, "… ohne HTMX: Fehlerseite mit 409", "409|1|pending|-:-|0", answer.code()+"|"+has(answer.Body, "Der Eintrag wurde inzwischen geändert")+"|"+s.matchState(t, matchID))

	// 2. Fehlende, vertauschte und ungültige Felder gelten ebenso als geändert
	shown := cup.firstCaptain.withShownMatch(t, reportURL, nil)
	s.check(t, "Das Formular schickt die gezeigte Paarung", teamIn(matchID, "team1_id")+"|"+newOpponentID, shown.Get("team1_id")+"|"+shown.Get("team2_id"))
	s.check(t, "Melden ohne Paarung → 409", refused, s.refusedReport(t, cup.firstCaptain, reportURL, matchID, points))
	for _, name := range []string{"team1_id", "team2_id"} {
		incomplete, invalid := mergeValues(points, shown), mergeValues(points, shown)
		incomplete.Del(name)
		invalid.Set(name, `"><script>alert(1)</script>`)
		s.check(t, "Melden ohne "+name+" → 409", refused, s.refusedReport(t, cup.firstCaptain, reportURL, matchID, incomplete))
		s.check(t, "Melden mit ungültiger "+name+" → 409", refused, s.refusedReport(t, cup.firstCaptain, reportURL, matchID, invalid))
	}
	s.check(t, "Melden mit vertauschten Teams → 409", refused, s.refusedReport(t, cup.firstCaptain, reportURL, matchID,
		mergeValues(points, formValues("team1_id", shown.Get("team2_id"), "team2_id", shown.Get("team1_id")))))
	s.check(t, "Der alte Gegner ist nicht mehr im Spiel: Das kommt vor „veraltet“", "409 1", refusals("Ergebnisse meldet nur der Kapitän",
		cup.secondCaptain.postHTMX(t, reportURL, mergeValues(points, stale))))

	// 3. Ein Feldfehler zeigt die abgeschickte Paarung wieder
	answer = cup.firstCaptain.postHTMX(t, reportURL, mergeValues(formValues("own_score", "2", "opponent_score", "2"), shown))
	s.check(t, "Unentschieden mit gezeigter Paarung: Feldfehler, Formular trägt die Paarung", "200|1|true", answer.code()+"|"+has(answer.Body, "Unentschieden gibt es nicht")+"|"+
		strconv.FormatBool(hiddenFieldsIn(t, answer.Body, reportURL).Encode() == shown.Encode()))

	// 4. Verglichen wird nur die Paarung, nicht die Punkte: Dieselbe Seite meldet, ändert die eigene Meldung und überschreibt die des Gegners
	report := func(captain *client, ownScore, opponentScore string) string {
		answer := captain.postHTMX(t, reportURL, mergeValues(formValues("own_score", ownScore, "opponent_score", opponentScore), shown))
		return answer.code() + "|" + has(answer.header("HX-Trigger"), "Ergebnis gemeldet") + "|" + s.matchState(t, matchID)
	}
	s.check(t, "Melden mit gezeigter Paarung → gemeldet", "200|1|reported|3:0|0", report(cup.firstCaptain, "3", "0"))
	s.check(t, "Eigene Meldung ändern, Seite von vor der Meldung → geht", "200|1|reported|3:1|1", report(cup.firstCaptain, "3", "1"))
	newOpponent, _ := s.loginMatchCaptain(t, matchID, "team2_id")
	s.check(t, "Gegner meldet anders → überschreibt", "200|1|reported|0:4|2", report(newOpponent, "4", "0"))
	s.check(t, "Der Gegner hat schon gemeldet, Seite von vorher → überschreibt wie bisher", "200|1|reported|3:1|3", report(cup.firstCaptain, "3", "1"))
}

// testReportAfterCorrection meldet das Finale mit einer Seite, deren Gegner durch eine Korrektur im Halbfinale gewechselt hat.
func (s *suite) testReportAfterCorrection(t *testing.T, cup shownCup) {
	orga := s.orgaClient
	reportURL := cup.publicURL + "/matches/" + cup.finalID + "/report"
	for _, semiFinalID := range cup.semiFinalIDs {
		orga.postMatchForm(t, cup.cupURL+"/matches/"+semiFinalID+"/score", formValues("score1", "1", "score2", "0"))
	}
	finalist, _ := s.loginMatchCaptain(t, cup.finalID, "team2_id")
	stale := finalist.withShownMatch(t, reportURL, nil)
	opponentQuery := "SELECT team1_id FROM tournament_matches WHERE id = $1"
	oldOpponentID := s.queryText(t, opponentQuery, cup.finalID)
	orga.postMatchForm(t, cup.cupURL+"/matches/"+cup.semiFinalIDs[0]+"/score", formValues("score1", "0", "score2", "5"))
	s.check(t, "Aufbau: Halbfinale korrigiert, anderer Gegner im Finale", "true|pending|-:-|0",
		strconv.FormatBool(s.queryText(t, opponentQuery, cup.finalID) != oldOpponentID)+"|"+s.matchState(t, cup.finalID))

	points := formValues("own_score", "2", "opponent_score", "0")
	s.check(t, "Melden nach Korrektur im Vorspiel mit alter Paarung → 409, nichts gemeldet", "409|1|0|pending|-:-|0",
		s.refusedReport(t, finalist, reportURL, cup.finalID, mergeValues(points, stale)))
	s.check(t, "Mit neu geladener Seite → gemeldet", "200|reported|0:2|0", finalist.postMatchForm(t, reportURL, points).code()+"|"+s.matchState(t, cup.finalID))
}
