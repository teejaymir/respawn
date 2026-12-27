//go:build e2e

package e2e

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
)

// testTournamentControl prüft den Turnierablauf für die Orga in einem eigenen
// Event „Steuerungsparty“: Zeitplan verschieben, Paarungen tauschen, Zurücksetzen,
// Abbrechen mit und ohne Erstattung, Löschen, und die Rolle „Turnierleitung“
// (nur management.access + tournaments.manage), deren Links zu den Vorlagen führen.
func (s *suite) testTournamentControl(t *testing.T) {
	gast, orga := s.gastClient, s.orgaClient
	state := &s.tournament

	// ---------- Steuerer1–5 im eigenen Event ----------
	for i := 1; i <= 5; i++ {
		s.registerPlayer(t, fmt.Sprintf("Steuerer%d", i), fmt.Sprintf("steuerer%d@example.org", i))
	}
	controllers := s.listIDs(t, "SELECT id FROM users WHERE email LIKE 'steuerer%@example.org' ORDER BY email") // STU[…]
	if len(controllers) != 5 {
		t.Fatalf("setup kaputt: STU=%v", controllers)
	}
	controlEventID := s.createEvent(t, "Steuerungsparty", "max_participants=50&min_age=0&max_tournament_tokens=20") // $TEV5
	requireID(t, "TEV5", controlEventID)
	for _, userID := range controllers {
		s.addAttendee(t, controlEventID, userID, "paid")
	}
	firstController := s.loginPlayer(t, "steuerer1@example.org") // $D/st1
	tournamentsURL := managementTournamentsURL(controlEventID)   // $TB5
	// createControlCup legt ein Soloturnier an, trägt die fünf Steuerer ein (je
	// 2 Tokens) und liefert die ID (steuercup() der Bash-Suite). 5 Teilnehmer →
	// 3 Runden, in Runde 1 ein echtes Spiel und drei Freilose.
	createControlCup := func(name string) string {
		tournamentID := trailingNumber(orga.postHTMX(t, tournamentsURL,
			tournamentForm(t, state.duelVersionID, name, "2030-08-11T12:00", "8", "2")).header("HX-Redirect"))
		requireID(t, "Turnier "+name, tournamentID)
		for _, userID := range controllers {
			s.addSoloTeam(t, tournamentID, controlEventID, userID, "2")
		}
		return tournamentID
	}
	firstCupID := createControlCup("Steuer Cup Eins") // $T5
	firstCupURL := tournamentsURL + "/" + firstCupID
	firstCupStatus := func() string { return s.queryText(t, "SELECT status FROM tournaments WHERE id=$1", firstCupID) }
	// roundStarts liefert die Beginne der Zeitfenster als Unix-Sekunden ("a,b,c")
	roundStarts := func() string {
		return s.queryText(t, "SELECT string_agg(extract(epoch FROM starts_at)::bigint::text, ',' ORDER BY time_slot) FROM tournament_time_slots WHERE tournament_id=$1", firstCupID)
	}
	// tournamentStart liefert den Turnierbeginn als Unix-Sekunden
	tournamentStart := func() string {
		return s.queryText(t, "SELECT extract(epoch FROM starts_at)::bigint FROM tournaments WHERE id=$1", firstCupID)
	}
	// logCount zählt Protokolleinträge eines Turniers, auf die die Bedingung zutrifft
	logCount := func(tournamentID, condition string, args ...any) string {
		return s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE tournament_id=$1 AND "+condition, append([]any{tournamentID}, args...)...)
	}

	// ---------- Anmeldephase und Start ----------
	s.check(t, "Anmeldephase: zurücksetzen/abbrechen/verschieben 409, kein Turnierablauf", "409|409|409|0", strings.Join([]string{
		orga.postHTMX(t, firstCupURL+"/reset", formValues("reason", "")).code(),
		orga.postHTMX(t, firstCupURL+"/cancellation", formValues("reason", "")).code(),
		orga.postHTMX(t, firstCupURL+"/schedule", curlForm(t, "from_time_slot=1&shift_minutes=5")).code(),
		has(orga.get(t, firstCupURL).Body, "Turnierablauf")}, "|"))
	orga.postHTMX(t, firstCupURL+"/start", nil)
	s.check(t, "gestartet", "running", firstCupStatus())
	page := orga.get(t, firstCupURL).Body
	s.check(t, "Turnierseite: Turnierablauf, Verschieben, Tauschen, Zurücksetzen, Abbrechen, kein Löschen", "1|1|1|1|1|0", strings.Join([]string{
		has(page, "Turnierablauf"), has(page, `hx-post="/management/events/`+controlEventID+`/tournaments/`+firstCupID+`/schedule"`),
		has(page, `name="second_team_id"`), has(page, firstCupID+`/reset"`), has(page, firstCupID+`/cancellation"`),
		has(page, `hx-delete="/management/events/`+controlEventID+`/tournaments/`+firstCupID+`"`)}, "|"))
	s.check(t, "… Runden zur Auswahl mit Beginn", "1", has(page, `<option value="2">Halbfinale – `))

	// ---------- Zeitplan verschieben ----------
	var startsBefore []int64 // $BEFORE
	for _, roundStart := range strings.Split(roundStarts(), ",") {
		seconds, err := strconv.ParseInt(roundStart, 10, 64)
		if err != nil {
			t.Fatalf("setup kaputt: BEFORE=%q", roundStarts())
		}
		startsBefore = append(startsBefore, seconds)
	}
	if len(startsBefore) != 3 {
		t.Fatalf("setup kaputt: BEFORE=%v", startsBefore)
	}
	tournamentStartBefore, err := strconv.ParseInt(tournamentStart(), 10, 64) // $START_BEFORE
	if err != nil {
		t.Fatalf("setup kaputt: START_BEFORE=%q", tournamentStart())
	}
	scheduleURL := firstCupURL + "/schedule"
	s.check(t, "ab Runde 2 um 15 Minuten → Redirect", firstCupURL,
		orga.postHTMX(t, scheduleURL, curlForm(t, "from_time_slot=2&shift_minutes=15")).header("HX-Redirect"))
	s.check(t, "… nur Runden ≥ 2, Turnierstart bleibt",
		fmt.Sprintf("%d,%d,%d|%d", startsBefore[0], startsBefore[1]+900, startsBefore[2]+900, tournamentStartBefore),
		roundStarts()+"|"+tournamentStart())
	orga.postHTMX(t, scheduleURL, curlForm(t, "from_time_slot=1&shift_minutes=-30"))
	s.check(t, "ab Runde 1 um −30 Minuten: alle Runden und Turnierstart",
		fmt.Sprintf("%d,%d,%d|%d", startsBefore[0]-1800, startsBefore[1]-900, startsBefore[2]-900, tournamentStartBefore-1800),
		roundStarts()+"|"+tournamentStart())
	s.check(t, "… Protokoll", "1|1",
		logCount(firstCupID, "action='schedule_shifted' AND details->'time_slot'->0->>'kind'='semi_final' AND details->>'minutes'='15' AND details->>'is_later'='true'")+"|"+
			logCount(firstCupID, "action='schedule_shifted' AND details->'time_slot'->0->>'kind'='quarter_final' AND details->>'minutes'='30' AND details->>'is_later' IS NULL"))
	// Runde 2 so weit nach vorn, dass sie mit Runde 1 beginnen würde → Reihenfolge bleibt, nichts geändert
	startsBeforeReorder := roundStarts()
	gapMinutes := (startsBefore[1] - startsBefore[0] + 900) / 60
	result := orga.postHTMX(t, scheduleURL, curlForm(t, fmt.Sprintf("from_time_slot=2&shift_minutes=-%d", gapMinutes)))
	s.check(t, "Runde 2 vor/auf Runde 1 → Feldfehler (HTMX 200), nichts geändert", "1|200|"+startsBeforeReorder,
		has(result.Body, "Die Runde muss nach der Runde davor beginnen.")+"|"+result.code()+"|"+roundStarts())
	s.check(t, "… eine Minute weniger geht", firstCupURL,
		orga.postHTMX(t, scheduleURL, curlForm(t, fmt.Sprintf("from_time_slot=2&shift_minutes=-%d", gapMinutes-1))).header("HX-Redirect"))
	orga.postHTMX(t, scheduleURL, curlForm(t, fmt.Sprintf("from_time_slot=2&shift_minutes=%d", gapMinutes-1)))
	// Zweimal −600: das erste Mal bleibt im Event (Start am 11.), das zweite läge vor dem Eventbeginn
	orga.postHTMX(t, scheduleURL, curlForm(t, "from_time_slot=1&shift_minutes=-600"))
	shiftedStarts := roundStarts() // $SHIFTED
	result = orga.postHTMX(t, scheduleURL, curlForm(t, "from_time_slot=1&shift_minutes=-600"))
	s.check(t, "außerhalb des Events → Feldfehler (HTMX 200), nichts geändert", "1|1|200|"+shiftedStarts,
		has(result.Body, "Die Runden müssen im Zeitraum des Events liegen.")+"|"+has(result.Body, `id="tournament-control"`)+"|"+result.code()+"|"+roundStarts())
	orga.postHTMX(t, scheduleURL, curlForm(t, "from_time_slot=1&shift_minutes=600"))
	result = orga.postHTMX(t, scheduleURL, curlForm(t, "from_time_slot=2&shift_minutes=0"))
	s.check(t, "0 Minuten → Feldfehler (HTMX 200), ohne HTMX 422", "1|1|200|422",
		has(result.Body, "nicht 0")+"|"+has(result.Body, "has-error")+"|"+result.code()+"|"+
			orga.post(t, scheduleURL, curlForm(t, "from_time_slot=2&shift_minutes=0")).code())
	s.check(t, "601 Minuten / unbekannte Runde → Feldfehler", "1|1",
		has(orga.postHTMX(t, scheduleURL, curlForm(t, "from_time_slot=2&shift_minutes=601")).Body, "zwischen −600 und 600")+"|"+
			has(orga.postHTMX(t, scheduleURL, curlForm(t, "from_time_slot=9&shift_minutes=5")).Body, "Diese Runde gibt es nicht."))

	// ---------- Paarungen tauschen: Team 1 des echten Spiels gegen das Freilos-Team eines anderen Spiels ----------
	realMatchID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND round=1 AND team2_id IS NOT NULL", firstCupID)                  // $REAL
	realMatchTeamID := s.queryText(t, "SELECT team1_id FROM tournament_matches WHERE id=$1", realMatchID)                                                       // $REAL_TEAM
	byeMatchID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND round=1 AND status='bye' ORDER BY position LIMIT 1", firstCupID) // $BYE
	byeTeamID := s.queryText(t, "SELECT team1_id FROM tournament_matches WHERE id=$1", byeMatchID)                                                              // $BYE_TEAM
	requireID(t, "REAL", realMatchID)
	requireID(t, "REAL_TEAM", realMatchTeamID)
	requireID(t, "BYE", byeMatchID)
	requireID(t, "BYE_TEAM", byeTeamID)
	swapURL := firstCupURL + "/swap"
	swapForm := formValues("first_team_id", byeTeamID, "second_team_id", realMatchTeamID)
	s.check(t, "Tauschen: gleiche Teams → Feldfehler", "1",
		has(orga.postHTMX(t, swapURL, formValues("first_team_id", realMatchTeamID, "second_team_id", realMatchTeamID)).Body, "zwei verschiedene Teams"))
	s.check(t, "Tauschen erlaubt → Redirect", firstCupURL,
		orga.postHTMX(t, swapURL, formValues("first_team_id", realMatchTeamID, "second_team_id", byeTeamID)).header("HX-Redirect"))
	s.check(t, "… Teams vertauscht, Freilos-Sieger neu", byeTeamID+"|"+realMatchTeamID+"|"+realMatchTeamID,
		s.queryText(t, "SELECT team1_id FROM tournament_matches WHERE id=$1", realMatchID)+"|"+
			s.queryText(t, "SELECT team1_id FROM tournament_matches WHERE id=$1", byeMatchID)+"|"+
			s.queryText(t, "SELECT winner_team_id FROM tournament_matches WHERE id=$1", byeMatchID))
	s.check(t, "… Protokoll", "1", logCount(firstCupID, "action='pairings_swapped' AND details->>'team' LIKE 'Steuerer%' AND details->>'other_team' LIKE 'Steuerer%'"))
	orga.postMatchForm(t, firstCupURL+"/matches/"+realMatchID+"/score", curlForm(t, "score1=1&score2=0"))
	s.check(t, "Tauschen verboten: entschiedenes Spiel → 409", "409", orga.postHTMX(t, swapURL, swapForm).code())
	s.check(t, "Teilnehmer: verschieben/tauschen/zurücksetzen/abbrechen 403", "403|403|403|403", strings.Join([]string{
		gast.postHTMX(t, scheduleURL, curlForm(t, "from_time_slot=1&shift_minutes=5")).code(),
		gast.postHTMX(t, swapURL, swapForm).code(),
		gast.postHTMX(t, firstCupURL+"/reset", formValues("reason", "")).code(),
		gast.postHTMX(t, firstCupURL+"/cancellation", formValues("reason", "")).code()}, "|"))

	// ---------- Zurücksetzen ----------
	result = orga.postHTMX(t, firstCupURL+"/reset", formValues("reason", tooLongText))
	s.check(t, "Zurücksetzen: zu lange Begründung → Feldfehler (HTMX 200)", "1|200|running",
		has(result.Body, "höchstens 300 Zeichen")+"|"+result.code()+"|"+firstCupStatus())
	s.check(t, "Zurücksetzen → Redirect", firstCupURL, orga.postHTMX(t, firstCupURL+"/reset", formValues("reason", "Falsch gesetzt")).header("HX-Redirect"))
	s.check(t, "… Anmeldephase, keine Spiele/Runden, Teams und Tokens bleiben", "registration|0|0|5|10", strings.Join([]string{
		firstCupStatus(),
		s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1", firstCupID),
		s.queryText(t, "SELECT count(*) FROM tournament_time_slots WHERE tournament_id=$1", firstCupID),
		s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE tournament_id=$1", firstCupID),
		s.queryText(t, "SELECT sum(tokens_paid) FROM tournament_entries WHERE tournament_id=$1", firstCupID)}, "|"))
	s.check(t, "… Protokoll mit Begründung", "1", logCount(firstCupID, "action='tournament_reset' AND reason='Falsch gesetzt'"))
	orga.postHTMX(t, firstCupURL+"/start", nil)
	s.check(t, "erneut gestartet", "running|3",
		firstCupStatus()+"|"+s.queryText(t, "SELECT count(*) FROM tournament_time_slots WHERE tournament_id=$1", firstCupID))

	// ---------- Abbrechen ohne Erstattung ----------
	s.check(t, "Abbrechen → Redirect", firstCupURL, orga.postHTMX(t, firstCupURL+"/cancellation", formValues("reason", "Stromausfall")).header("HX-Redirect"))
	s.check(t, "… abgebrochen, Tokens bleiben, Protokoll", "cancelled|10|1",
		firstCupStatus()+"|"+s.queryText(t, "SELECT sum(tokens_paid) FROM tournament_entries WHERE tournament_id=$1", firstCupID)+"|"+
			logCount(firstCupID, "action='tournament_cancelled' AND reason='Stromausfall'"))
	cancelledMatchID := s.queryText(t, "SELECT m.id FROM tournament_matches m JOIN tournament_teams t ON t.id IN (m.team1_id, m.team2_id) WHERE m.tournament_id=$1 AND m.round=1 AND m.team2_id IS NOT NULL LIMIT 1", firstCupID) // $CM
	cancelledMatchCaptainEmail := s.queryText(t, "SELECT u.email FROM tournament_matches m JOIN tournament_teams t ON t.id=m.team1_id JOIN users u ON u.id=t.captain_user_id WHERE m.id=$1", cancelledMatchID)
	requireID(t, "CM", cancelledMatchID)
	cancelledMatchCaptain := s.loginPlayer(t, cancelledMatchCaptainEmail) // $D/stc
	s.check(t, "Abgebrochen: Ergebnis eintragen / melden 409", "409 1|409 1", refusals(tournamentCancelledMessage,
		s.postMatchWithoutPage(t, orga, firstCupURL+"/matches/"+cancelledMatchID+"/score", curlForm(t, "score1=1&score2=0")),
		cancelledMatchCaptain.postHTMX(t, publicTournamentsURL(controlEventID)+"/"+firstCupID+"/matches/"+cancelledMatchID+"/report", curlForm(t, "own_score=1&opponent_score=0"))))
	s.check(t, "Abgebrochen: verschieben/tauschen/zurücksetzen/abbrechen 409", "409|409|409|409", strings.Join([]string{
		orga.postHTMX(t, scheduleURL, curlForm(t, "from_time_slot=1&shift_minutes=5")).code(),
		orga.postHTMX(t, swapURL, swapForm).code(),
		orga.postHTMX(t, firstCupURL+"/reset", formValues("reason", "")).code(),
		orga.postHTMX(t, firstCupURL+"/cancellation", formValues("reason", "")).code()}, "|"))
	page = orga.get(t, firstCupURL).Body
	s.check(t, "Abgebrochen: Turnierseite mit Hinweis, Löschen mit Erstattungstext, kein Turnierablauf", "1|1|1|0", strings.Join([]string{
		has(page, "Dieses Turnier wurde abgebrochen"), has(page, "Alle noch nicht erstatteten Tokens werden dabei erstattet."),
		has(page, `hx-delete="/management/events/`+controlEventID+`/tournaments/`+firstCupID+`"`), has(page, "Turnierablauf")}, "|"))
	s.check(t, "Abgebrochen: öffentlich mit Hinweis", "1",
		has(firstController.get(t, publicTournamentsURL(controlEventID)+"/"+firstCupID).Body, "Dieses Turnier wurde abgebrochen."))
	deleteRedirect := orga.deleteHTMX(t, firstCupURL).header("HX-Redirect")
	s.check(t, "Abgebrochen: löschen → Redirect, Turnier weg", "1|0",
		countLines(deleteRedirect, "/management/events/"+controlEventID)+"|"+s.queryText(t, "SELECT count(*) FROM tournaments WHERE id=$1", firstCupID))

	// ---------- Abbrechen mit Erstattung (zweites Turnier) ----------
	secondCupID := createControlCup("Steuer Cup Zwei") // $T6
	secondCupURL := tournamentsURL + "/" + secondCupID
	orga.postHTMX(t, secondCupURL+"/start", nil)
	s.check(t, "Laufend: löschen verboten", "409", orga.deleteHTMX(t, secondCupURL).code())
	orga.postHTMX(t, secondCupURL+"/cancellation", curlForm(t, "are_tokens_refunded=true&reason="))
	s.check(t, "Abbrechen mit Erstattung: tokens_paid 0, Einträge bleiben, Protokoll", "cancelled|0|5|1", strings.Join([]string{
		s.queryText(t, "SELECT status FROM tournaments WHERE id=$1", secondCupID),
		s.queryText(t, "SELECT sum(tokens_paid) FROM tournament_entries WHERE tournament_id=$1", secondCupID),
		s.queryText(t, "SELECT count(*) FROM tournament_entries WHERE tournament_id=$1", secondCupID),
		logCount(secondCupID, "action='tournament_cancelled' AND details->>'is_tokens_refunded'='true'")}, "|"))

	// ---------- Nur management.access + tournaments.manage (ohne events.manage): Links führen zu den Vorlagen ----------
	s.registerPlayer(t, "Turnierleiter", "leiter@example.org")
	tournamentLeadRoleID := s.queryText(t, "INSERT INTO roles (name) VALUES ('Turnierleitung') RETURNING id") // $TLR
	s.exec(t, "INSERT INTO role_permissions (role_id, permission) VALUES ($1, 'management.access'), ($1, 'tournaments.manage')", tournamentLeadRoleID)
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) SELECT id, $1 FROM users WHERE email='leiter@example.org'", tournamentLeadRoleID)
	tournamentLead := s.loginPlayer(t, "leiter@example.org")
	partyID := state.eventID
	partyTournamentsURL := managementTournamentsURL(partyID)
	soloAdminURL := partyTournamentsURL + "/" + state.soloID
	s.check(t, "Turnierleitung: Event-Admin verboten", "403", tournamentLead.get(t, "/management/events/"+partyID).code())
	s.check(t, "Turnierleitung: Zurück-Link zu den Vorlagen", "200|1",
		tournamentLead.get(t, soloAdminURL).code()+"|"+has(tournamentLead.get(t, soloAdminURL).Body, `class="back-link" href="/management/tournament-templates">Turniervorlagen`))
	s.check(t, "Orga: Zurück-Link zum Event", "1", has(orga.get(t, soloAdminURL).Body, `class="back-link" href="/management/events/`+partyID+`"`))
	page = tournamentLead.get(t, partyTournamentsURL+"/new").Body
	s.check(t, "Turnierleitung: Neues Turnier, Zurück + Abbrechen zu den Vorlagen", "1|1|0",
		has(page, `class="back-link" href="/management/tournament-templates">Turniervorlagen`)+"|"+has(page, `href="/management/tournament-templates">Abbrechen`)+"|"+
			has(page, `href="/management/events/`+partyID+`"`))
	page = orga.get(t, partyTournamentsURL+"/new").Body
	s.check(t, "Orga: Neues Turnier, Zurück zum Event", "1|1",
		has(page, `class="back-link" href="/management/events/`+partyID+`"`)+"|"+has(page, `href="/management/events/`+partyID+`">Abbrechen`))
	throwawayID := trailingNumber(tournamentLead.postHTMX(t, partyTournamentsURL,
		tournamentForm(t, state.doublesVersionID, "Wegwerf2", "2030-08-11T12:00", "4", "0")).header("HX-Redirect")) // $TX
	deleteRedirect = tournamentLead.deleteHTMX(t, partyTournamentsURL+"/"+throwawayID).header("HX-Redirect")
	s.check(t, "Turnierleitung: löschen → Vorlagen", "/management/tournament-templates|0",
		deleteRedirect+"|"+s.queryText(t, "SELECT count(*) FROM tournaments WHERE id=$1", throwawayID))

	s.testTournamentCharacters(t)
}
