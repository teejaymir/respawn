//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// testTournamentTeams prüft die Teamverwaltung der Orga in einem eigenen Event
// „Turnierteamparty“ (20 Tokens) mit Teamturnier (Größe 2, 3 Tokens) und
// Soloturnier: Teamseite, Umbenennen, Kapitän wechseln, Mitglieder tauschen,
// Disqualifizieren mit und ohne Erstattung und das abgebrochene Turnier.
func (s *suite) testTournamentTeams(t *testing.T) {
	anonymous, gast, orga := s.anonymous, s.gastClient, s.orgaClient
	state := &s.tournament

	// ---------- Teamer1–7, Event, Turniere; Einträge per SQL ----------
	for i := 1; i <= 7; i++ {
		s.registerPlayer(t, fmt.Sprintf("Teamer%d", i), fmt.Sprintf("teamer%d@example.org", i))
	}
	teamers := s.listIDs(t, "SELECT id FROM users WHERE email LIKE 'teamer%@example.org' ORDER BY email") // TM[…]
	if len(teamers) != 7 {
		t.Fatalf("setup kaputt: TM=%v", teamers)
	}
	teamEventID := s.createEvent(t, "Turnierteamparty", "max_participants=50&min_age=0&max_tournament_tokens=20") // $TEV4
	requireID(t, "TEV4", teamEventID)
	for _, i := range []int{0, 1, 2, 3, 4, 6} {
		s.addAttendee(t, teamEventID, teamers[i], "paid")
	}
	s.addAttendee(t, teamEventID, teamers[5], "registered")
	tournamentsURL := managementTournamentsURL(teamEventID) // $TB4
	teamCupID := trailingNumber(orga.postHTMX(t, tournamentsURL,
		tournamentForm(t, state.doublesVersionID, "Team Cup", "2030-08-11T12:00", "4", "3")).header("HX-Redirect")) // $TV
	soloCupID := trailingNumber(orga.postHTMX(t, tournamentsURL,
		tournamentForm(t, state.duelVersionID, "Solo Cup", "2030-08-11T12:00", "4", "0")).header("HX-Redirect")) // $TS
	requireID(t, "TV", teamCupID)
	requireID(t, "TS", soloCupID)
	// addPairTeam legt im Teamturnier ein Team mit Kapitän, Mitglied und dem
	// Passwort Abcdefgh an, beide zahlen 3 Tokens (duo() der Bash-Suite)
	addPairTeam := func(name, captainID, memberID string) string {
		teamID := s.queryText(t, "INSERT INTO tournament_teams (tournament_id, name, captain_user_id, join_password) VALUES ($1, $2, $3, 'Abcdefgh') RETURNING id", teamCupID, name, captainID)
		s.exec(t, "INSERT INTO tournament_entries (tournament_id, team_id, event_id, user_id, tokens_paid) VALUES ($1, $2, $3, $4, 3), ($1, $2, $3, $5, 3)",
			teamCupID, teamID, teamEventID, captainID, memberID)
		return teamID
	}
	redTeamID := addPairTeam("Rot", teamers[0], teamers[1])                 // $ROT
	blueTeamID := addPairTeam("Blau", teamers[2], teamers[3])               // $BLAU
	soloTeamID := s.addSoloTeam(t, soloCupID, teamEventID, teamers[6], "0") // $SOLO4
	for description, id := range map[string]string{"ROT": redTeamID, "BLAU": blueTeamID, "SOLO4": soloTeamID} {
		requireID(t, description, id)
	}
	teamsURL := tournamentsURL + "/" + teamCupID + "/teams" // $TP4
	redTeamURL := teamsURL + "/" + redTeamID
	blueTeamURL := teamsURL + "/" + blueTeamID
	soloTeamURL := tournamentsURL + "/" + soloCupID + "/teams/" + soloTeamID
	// teamLogCount zählt Protokolleinträge eines Teams mit der Aktion
	teamLogCount := func(teamID, action string) string {
		return s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE team_id=$1 AND action=$2", teamID, action)
	}
	redTeamColumn := func(column string) string {
		return s.queryText(t, "SELECT "+column+" FROM tournament_teams WHERE id=$1", redTeamID)
	}

	// ---------- Teamseite ----------
	page := orga.get(t, redTeamURL).Body
	s.check(t, "Teamseite: Eckdaten, Kapitän, Passwort, Werkzeuge", "1|1|1|1|1|1", strings.Join([]string{
		has(page, `id="tournament-team-admin"`), has(page, "Kapitän</span>"), has(page, "Abcdefgh"),
		has(page, "teams/"+redTeamID+`/name"`), has(page, "Teamer5 ("), has(page, `href="/management/events/`+teamEventID+`/tournaments/`+teamCupID+`"`)}, "|"))
	s.check(t, "Teamseite: Teamer6 (nur angemeldet) kein Kandidat, keine Disqualifikation in der Anmeldung", "0|0",
		has(page, "Teamer6 (")+"|"+has(page, "teams/"+redTeamID+`/disqualification"`))
	s.check(t, "Teamseite: Teilnehmer 403", "403", gast.get(t, redTeamURL).code())
	s.check(t, "Teamseite: fremdes Team 404", "404", orga.get(t, teamsURL+"/"+soloTeamID).code())
	s.check(t, "Teamseite: Soloteam ohne Umbenennen/Passwort", "200|0|0",
		orga.get(t, soloTeamURL).code()+"|"+has(orga.get(t, soloTeamURL).Body, `/name"`)+"|"+has(orga.get(t, soloTeamURL).Body, "Team-Passwort"))
	s.check(t, "Turnierseite: Team verlinkt", "1",
		has(orga.get(t, tournamentsURL+"/"+teamCupID).Body, `href="/management/events/`+teamEventID+`/tournaments/`+teamCupID+`/teams/`+redTeamID+`"`))

	// ---------- Umbenennen ----------
	result := orga.postHTMX(t, redTeamURL+"/name", formValues("name", "Rotweiss"))
	s.check(t, "umbenennen → Name, Toast, Protokoll", "Rotweiss|1|1",
		redTeamColumn("name")+"|"+has(result.header("HX-Trigger"), "Teamname gespeichert")+"|"+teamLogCount(redTeamID, "team_renamed"))
	result = orga.postHTMX(t, redTeamURL+"/name", formValues("name", "blau"))
	s.check(t, "umbenennen doppelt → Feldfehler (HTMX 200)", "1|1|Rotweiss",
		has(result.Body, "gibt es in diesem Turnier schon")+"|"+result.hasStatus(http.StatusOK)+"|"+redTeamColumn("name"))
	s.check(t, "umbenennen doppelt ohne HTMX 422", "422", orga.post(t, redTeamURL+"/name", formValues("name", "Blau")).code())
	s.check(t, "umbenennen leer → Feldfehler", "1", has(orga.postHTMX(t, redTeamURL+"/name", formValues("name", "")).Body, "1 bis 40 Zeichen"))
	s.check(t, "umbenennen Teamgröße 1 → 409", "409", orga.postHTMX(t, soloTeamURL+"/name", formValues("name", "X")).code())
	orga.postHTMX(t, redTeamURL+"/name", formValues("name", "Rotweiss"))
	s.check(t, "umbenennen unverändert → kein Protokoll", "1", teamLogCount(redTeamID, "team_renamed"))
	s.check(t, "umbenennen: Teilnehmer 403", "403", gast.postHTMX(t, redTeamURL+"/name", formValues("name", "X")).code())

	// ---------- Kapitän ----------
	orga.postHTMX(t, redTeamURL+"/captain", formValues("captain_user_id", teamers[1]))
	s.check(t, "Kapitän wechseln", teamers[1]+"|1", redTeamColumn("captain_user_id")+"|"+teamLogCount(redTeamID, "captain_changed"))
	result = orga.postHTMX(t, redTeamURL+"/captain", formValues("captain_user_id", teamers[2]))
	s.check(t, "Kapitän: Nicht-Mitglied → Feldfehler", "1|1|"+teamers[1],
		has(result.Body, "Bitte ein Mitglied des Teams")+"|"+result.hasStatus(http.StatusOK)+"|"+redTeamColumn("captain_user_id"))
	s.check(t, "Kapitän: Teamgröße 1 → 409", "409", orga.postHTMX(t, soloTeamURL+"/captain", formValues("captain_user_id", teamers[6])).code())

	// ---------- Tauschen ----------
	replacementURL := func(teamURL, memberID string) string { return teamURL + "/members/" + memberID + "/replacement" }
	s.check(t, "tauschen: nicht berechtigt → Feldfehler", "1",
		has(orga.postHTMX(t, replacementURL(redTeamURL, teamers[1]), formValues("replacement_user_id", teamers[5])).Body, "darf nicht teilnehmen"))
	s.check(t, "tauschen: schon im Turnier → Feldfehler", "1",
		has(orga.postHTMX(t, replacementURL(redTeamURL, teamers[1]), formValues("replacement_user_id", teamers[2])).Body, "schon eingetragen"))
	s.check(t, "tauschen: ohne Wahl ohne HTMX 422", "422", orga.post(t, replacementURL(redTeamURL, teamers[1]), formValues("replacement_user_id", "")).code())
	s.check(t, "tauschen: Nicht-Mitglied 404", "404", orga.postHTMX(t, replacementURL(redTeamURL, teamers[2]), formValues("replacement_user_id", teamers[4])).code())
	result = orga.postHTMX(t, replacementURL(redTeamURL, teamers[1]), formValues("replacement_user_id", teamers[4]))
	s.check(t, "tauschen → neuer Eintrag zahlt, alter weg, Kapitän übertragen, Protokoll", "3|0|"+teamers[4]+"|1|1", strings.Join([]string{
		s.queryText(t, "SELECT tokens_paid FROM tournament_entries WHERE team_id=$1 AND user_id=$2", redTeamID, teamers[4]),
		s.queryText(t, "SELECT count(*) FROM tournament_entries WHERE user_id=$1", teamers[1]),
		redTeamColumn("captain_user_id"),
		s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE team_id=$1 AND action='member_replaced' AND details->>'is_captain'='true'", redTeamID),
		has(result.header("HX-Trigger"), "Mitglied getauscht")}, "|"))

	// ---------- Disqualifizieren ----------
	s.check(t, "disqualifizieren in der Anmeldephase → 409", "409", orga.postHTMX(t, blueTeamURL+"/disqualification", formValues("reason", "x")).code())
	orga.postHTMX(t, tournamentsURL+"/"+teamCupID+"/start", nil)
	teamCupMatchID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1", teamCupID) // $MV
	teamCupStatus := func() string { return s.queryText(t, "SELECT status FROM tournaments WHERE id=$1", teamCupID) }
	blueTokens := func() string {
		return s.queryText(t, "SELECT string_agg(tokens_paid::text, ',') FROM tournament_entries WHERE team_id=$1", blueTeamID)
	}
	blueIsDisqualified := func() string {
		return s.queryText(t, "SELECT is_disqualified FROM tournament_teams WHERE id=$1", blueTeamID)
	}
	s.check(t, "Teamturnier gestartet, ein Spiel", "running|pending",
		teamCupStatus()+"|"+s.queryText(t, "SELECT status FROM tournament_matches WHERE id=$1", teamCupMatchID))
	s.check(t, "laufend: Disqualifizieren angeboten", "1", has(orga.get(t, blueTeamURL).Body, "teams/"+blueTeamID+`/disqualification"`))
	s.check(t, "disqualifizieren: Begründung zu lang → Feldfehler", "1",
		has(orga.postHTMX(t, blueTeamURL+"/disqualification", formValues("reason", tooLongText)).Body, "höchstens 300 Zeichen"))
	orga.postHTMX(t, blueTeamURL+"/disqualification", formValues("reason", "Schummeln"))
	s.check(t, "disqualifizieren ohne Erstattung → Gegner kampflos, Tokens bleiben", "t|walkover|"+redTeamID+"|3,3|finished",
		blueIsDisqualified()+"|"+s.queryText(t, "SELECT status||'|'||winner_team_id FROM tournament_matches WHERE id=$1", teamCupMatchID)+"|"+blueTokens()+"|"+teamCupStatus())
	s.check(t, "… Protokoll mit team_id, kampflos genannt, Begründung", "1",
		s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE team_id=$1 AND action='team_disqualified' AND details->'walkovers' @> '[{\"match\":{\"kind\":\"final\"},\"winner\":\"Rotweiss\"}]' AND reason='Schummeln'", blueTeamID))
	s.check(t, "… Markierung Turnierseite + öffentlich, Teamseite Aufheben", "1|1|1",
		has(orga.get(t, tournamentsURL+"/"+teamCupID).Body, "disqualifiziert</span>")+"|"+
			has(anonymous.get(t, publicTournamentsURL(teamEventID)+"/"+teamCupID).Body, "disqualifiziert</span>")+"|"+
			has(orga.get(t, blueTeamURL).Body, `hx-delete="/management/events/`+teamEventID+`/tournaments/`+teamCupID+`/teams/`+blueTeamID+`/disqualification"`))
	s.check(t, "doppelt disqualifizieren → 409", "409", orga.postHTMX(t, blueTeamURL+"/disqualification", formValues("reason", "")).code())
	result = orga.deleteHTMX(t, blueTeamURL+"/disqualification")
	s.check(t, "aufheben → Spalte false, Spiel bleibt, Protokoll", "f|walkover|1|1",
		blueIsDisqualified()+"|"+s.queryText(t, "SELECT status FROM tournament_matches WHERE id=$1", teamCupMatchID)+"|"+
			teamLogCount(blueTeamID, "disqualification_lifted")+"|"+has(result.header("HX-Trigger"), "Disqualifikation aufgehoben"))
	s.check(t, "doppelt aufheben → 409", "409", orga.deleteHTMX(t, blueTeamURL+"/disqualification").code())
	orga.postHTMX(t, blueTeamURL+"/disqualification", formValues("are_tokens_refunded", "true"))
	s.check(t, "disqualifizieren mit Erstattung → Tokens 0, Protokoll", "t|0,0|1",
		blueIsDisqualified()+"|"+blueTokens()+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE team_id=$1 AND action='team_disqualified' AND details->>'is_tokens_refunded'='true'", blueTeamID))
	// Spiel des disqualifizierten Teams wieder offen: Melden mit leerem Feld ist
	// kein Formularfehler (das Formular fehlt auf der Seite), sondern 409
	teamCupMatchURL := tournamentsURL + "/" + teamCupID + "/matches/" + teamCupMatchID
	orga.postMatchForm(t, teamCupMatchURL+"/reset", nil)
	blueCaptain := s.loginPlayer(t, "teamer3@example.org")
	publicTeamCupURL := publicTournamentsURL(teamEventID) + "/" + teamCupID
	s.check(t, "disqualifiziert: Spiel offen, kein Formular, Melden → 409", "pending|0|409 1|409 1", strings.Join([]string{
		s.queryText(t, "SELECT status FROM tournament_matches WHERE id=$1", teamCupMatchID),
		has(blueCaptain.get(t, publicTeamCupURL).Body, "/matches/"+teamCupMatchID+"/report"),
		refusals("disqualifiziert", blueCaptain.postHTMX(t, publicTeamCupURL+"/matches/"+teamCupMatchID+"/report", formValues("own_score", "", "opponent_score", "")),
			blueCaptain.postHTMX(t, publicTeamCupURL+"/matches/"+teamCupMatchID+"/report", formValues("own_score", "1", "opponent_score", "0")))}, "|"))
	orga.postMatchForm(t, teamCupMatchURL+"/walkover", formValues("winner_team_id", redTeamID))
	s.check(t, "… kampflos wieder an Rot, Turnier beendet", "walkover|finished",
		s.queryText(t, "SELECT status FROM tournament_matches WHERE id=$1", teamCupMatchID)+"|"+teamCupStatus())
	orga.postHTMX(t, replacementURL(blueTeamURL, teamers[3]), formValues("replacement_user_id", teamers[1]))
	s.check(t, "tauschen im beendeten Turnier", "3|"+teamers[2],
		s.queryText(t, "SELECT tokens_paid FROM tournament_entries WHERE team_id=$1 AND user_id=$2", blueTeamID, teamers[1])+"|"+
			s.queryText(t, "SELECT captain_user_id FROM tournament_teams WHERE id=$1", blueTeamID))
	page = orga.get(t, blueTeamURL).Body
	s.check(t, "Teamseite: Protokoll des Teams", "1|1", has(page, `id="tournament-log"`)+"|"+has(page, "Disqualifikation von „Blau“ aufgehoben"))

	// ---------- Abgebrochenes Turnier ----------
	s.exec(t, "UPDATE tournaments SET status='cancelled' WHERE id=$1", teamCupID)
	s.check(t, "abgebrochen: Teamseite nur Anzeige, Eingriff 409", "1|0|409",
		has(orga.get(t, redTeamURL).Body, "lässt sich nicht mehr ändern")+"|"+has(orga.get(t, redTeamURL).Body, "teams/"+redTeamID+`/name"`)+"|"+
			orga.postHTMX(t, redTeamURL+"/name", formValues("name", "Neu")).code())

	// ---------- Kapitän löscht sein Konto ----------
	// Anmeldephase: Team wird aufgelöst (wie Abmelden), alle bekommen ihre Tokens zurück
	handoverCupID := trailingNumber(orga.postHTMX(t, tournamentsURL,
		tournamentForm(t, state.doublesVersionID, "Kapitaenwechsel", "2030-08-11T12:00", "4", "3")).header("HX-Redirect")) // $TKW
	requireID(t, "TKW", handoverCupID)
	greenTeamID := s.queryText(t, "INSERT INTO tournament_teams (tournament_id, name, captain_user_id) VALUES ($1, 'Gruen', $2) RETURNING id", handoverCupID, teamers[4])
	requireID(t, "GRUEN", greenTeamID)
	s.exec(t, "INSERT INTO tournament_entries (tournament_id, team_id, event_id, user_id, tokens_paid) VALUES ($1, $2, $3, $4, 3), ($1, $2, $3, $5, 3)",
		handoverCupID, greenTeamID, teamEventID, teamers[4], teamers[6])
	s.check(t, "Kapitän gelöscht (Anmeldephase) → Team aufgelöst, Mitglied ausgetragen", "/admin/users|0|0",
		s.adminClient.deleteHTMX(t, "/admin/users/"+teamers[4]).header("HX-Redirect")+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE id=$1", greenTeamID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_entries WHERE tournament_id=$1 AND user_id=$2", handoverCupID, teamers[6]))
	// Gestartet (hier abgebrochen): das verbleibende Mitglied wird Kapitän, Protokoll ohne Person
	s.check(t, "Kapitän gelöscht (nach dem Start) → Mitglied wird Kapitän, Protokoll", "/admin/users|"+teamers[1]+"|1",
		s.adminClient.deleteHTMX(t, "/admin/users/"+teamers[2]).header("HX-Redirect")+"|"+
			s.queryText(t, "SELECT captain_user_id FROM tournament_teams WHERE id=$1", blueTeamID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE team_id=$1 AND action='captain_changed' AND actor_user_id IS NULL AND details->>'nickname'='Teamer2' AND details->>'team'='Blau'", blueTeamID))

	// ---------- Protokoll höchstens 1000 Zeilen ----------
	s.exec(t, "INSERT INTO tournament_log_entries (tournament_id, team_id, action, details) SELECT $1, $2, 'team_renamed', '{\"team\":\"Alt\",\"name\":\"Neu\"}' FROM generate_series(1, 1001)", teamCupID, redTeamID)
	page = orga.get(t, redTeamURL).Body
	s.check(t, "Protokoll > 1000: Teamseite und Turnierseite zeigen 1000 Zeilen mit Hinweis", "1|1",
		has(page, "Es gibt ältere Einträge – angezeigt werden nur die neuesten 1000.")+"|"+
			has(orga.get(t, tournamentsURL+"/"+teamCupID).Body, "Es gibt ältere Einträge – angezeigt werden nur die neuesten 1000."))
	s.check(t, "Protokoll ≤ 1000: kein Hinweis", "0",
		has(orga.get(t, tournamentsURL+"/"+handoverCupID).Body, "Es gibt ältere Einträge"))
}
