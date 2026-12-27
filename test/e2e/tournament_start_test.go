//go:build e2e

package e2e

import (
	"fmt"
	"testing"
)

// testTournamentStart registriert Spieler1–6, trägt sie per SQL in den Duell Cup
// ein (Anmelden über die Seite kommt erst in testPublicTournaments) und startet
// ihn mit fünf Teams: Baum mit Freilosen, Rundenbeginne, Verweise zwischen den
// Spielen, Protokoll. Merkt sich die Spiele des Baums für die folgenden Blöcke.
func (s *suite) testTournamentStart(t *testing.T) {
	gast, orga := s.gastClient, s.orgaClient
	state := &s.tournament
	eventID, duelCupID := state.eventID, state.duelCupID
	duelCupURL := managementTournamentsURL(eventID) + "/" + duelCupID

	// ---------- Spieler: sechs Konten, im Event bezahlt (Lisa als Orga) ----------
	for i := 1; i <= 6; i++ {
		s.registerPlayer(t, fmt.Sprintf("Spieler%d", i), fmt.Sprintf("spieler%d@example.org", i))
	}
	state.playerIDs = s.listIDs(t, "SELECT id FROM users WHERE email LIKE 'spieler%@example.org' ORDER BY email")
	if len(state.playerIDs) != 6 {
		t.Fatalf("setup kaputt: P=%v", state.playerIDs)
	}
	players := state.playerIDs
	for _, userID := range append(append([]string(nil), players...), s.gastID) {
		s.addAttendee(t, eventID, userID, "paid")
	}
	s.addAttendee(t, eventID, s.lisaID, "orga")

	// ---------- Teams eintragen, entfernen ----------
	s.addSoloTeam(t, duelCupID, eventID, players[0], "2")
	s.check(t, "Starten mit 1 Team → 409", "409", orga.postHTMX(t, duelCupURL+"/start", nil).code())
	for i := 1; i <= 4; i++ {
		s.addSoloTeam(t, duelCupID, eventID, players[i], "2")
	}
	page := orga.get(t, duelCupURL).Body
	s.check(t, "Teilnehmer-Liste + Auslosen-Button", "1|1|1",
		has(page, "Teilnehmer (5 / 8)")+"|"+has(page, "Spieler3")+"|"+has(page, `hx-post="/management/events/`+eventID+`/tournaments/`+duelCupID+`/draw"`))
	lastTeamID := s.addSoloTeam(t, duelCupID, eventID, players[5], "2") // $LAST
	page = orga.deleteHTMX(t, duelCupURL+"/teams/"+lastTeamID).Body
	s.check(t, "Team entfernen → Abschnitt neu", "1|0",
		has(page, "Teilnehmer (5 / 8)")+"|"+s.queryText(t, "SELECT count(*) FROM tournament_entries WHERE tournament_id=$1 AND user_id=$2", duelCupID, players[5]))
	s.check(t, "Team entfernen: unbekannt 404", "404", orga.deleteHTMX(t, duelCupURL+"/teams/999999").code())
	s.check(t, "Teilnehmer: starten verboten", "403", gast.postHTMX(t, duelCupURL+"/start", nil).code())

	// ---------- Bearbeiten mit Anmeldungen: Max. Teams nicht unter 5, Token-Kosten gesperrt ----------
	currentVersionID := s.queryText(t, "SELECT template_version_id FROM tournaments WHERE id=$1", duelCupID)
	requireID(t, "V1current", currentVersionID)
	result := orga.postHTMX(t, duelCupURL, tournamentForm(t, currentVersionID, "Duell Cup", "2030-08-11T12:00", "4", "2"))
	s.check(t, "Bearbeiten: Max. Teams 4 bei 5 Teams → Feldfehler, unverändert", "1|200|8",
		has(result.Body, "Es sind schon mehr Teams angemeldet")+"|"+result.code()+"|"+
			s.queryText(t, "SELECT max_teams FROM tournaments WHERE id=$1", duelCupID))
	result = orga.postHTMX(t, duelCupURL, tournamentForm(t, currentVersionID, "Duell Cup", "2030-08-11T12:00", "8", "3"))
	s.check(t, "Bearbeiten: Token-Kosten nach Anmeldungen → Feldfehler, unverändert", "1|2",
		has(result.Body, "Die Token-Kosten lassen sich nur ändern, solange es keine Anmeldungen gibt.")+"|"+
			s.queryText(t, "SELECT token_cost FROM tournaments WHERE id=$1", duelCupID))
	s.check(t, "Bearbeiten: Max. Teams = Teamzahl geht", duelCupURL+"|5",
		orga.postHTMX(t, duelCupURL, tournamentForm(t, currentVersionID, "Duell Cup", "2030-08-11T12:00", "5", "2")).header("HX-Redirect")+"|"+
			s.queryText(t, "SELECT max_teams FROM tournaments WHERE id=$1", duelCupID))
	orga.postHTMX(t, duelCupURL, tournamentForm(t, currentVersionID, "Duell Cup", "2030-08-11T12:00", "8", "2"))

	// ---------- Start: Baum, Freilose, Rundenbeginne, Verweise ----------
	s.check(t, "Starten → Seite", duelCupURL, orga.postHTMX(t, duelCupURL+"/start", nil).header("HX-Redirect"))
	// countMatches zählt die Spiele des Duell Cups, auf die die Bedingung zutrifft
	countMatches := func(condition string) string {
		return s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND "+condition, duelCupID)
	}
	s.check(t, "… Spiele, Freilose (SQL)", "running|8|3|2",
		s.queryText(t, "SELECT status FROM tournaments WHERE id=$1", duelCupID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1", duelCupID)+"|"+
			countMatches("status='bye'")+"|"+
			countMatches("round=2 AND (team1_id IS NOT NULL)::int+(team2_id IS NOT NULL)::int>=1"))
	s.check(t, "… Freilose verteilt, Sieger eingetragen", "1,2,3|3",
		s.queryText(t, "SELECT string_agg(position::text, ',' ORDER BY position) FROM tournament_matches WHERE tournament_id=$1 AND round=1 AND status='bye'", duelCupID)+"|"+
			countMatches("status='bye' AND winner_team_id=team1_id"))
	s.check(t, "… Rundenbeginne angelegt (SQL)", "3|1",
		s.queryText(t, "SELECT count(*) FROM tournament_time_slots WHERE tournament_id=$1", duelCupID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_time_slots r JOIN tournaments t ON t.id=r.tournament_id JOIN tournament_template_versions v ON v.id=t.template_version_id WHERE r.tournament_id=$1 AND r.time_slot=2 AND r.starts_at = t.starts_at + v.round_minutes * interval '1 minute'", duelCupID))
	s.check(t, "… Verweise: jedes Spiel außer dem Finale hat ein Folgespiel (SQL)", "6|0|2",
		countMatches("winner_next_match_id IS NOT NULL")+"|"+countMatches("winner_next_match_id IS NULL AND stage='bracket' AND round<>3")+"|"+countMatches("loser_next_match_id IS NOT NULL"))
	s.check(t, "… Verweise zeigen auf (Runde+1, Position/2), Platz Position%2+1 (SQL)", "6",
		s.queryText(t, "SELECT count(*) FROM tournament_matches m JOIN tournament_matches n ON n.id=m.winner_next_match_id WHERE m.tournament_id=$1 AND n.tournament_id=$1 AND n.round=m.round+1 AND n.position=m.position/2 AND m.winner_next_slot=m.position%2+1", duelCupID))
	s.check(t, "… Bereich bracket, Zeitfenster = Runde (SQL)", "7|7", countMatches("stage='bracket' AND group_number=0")+"|"+countMatches("stage='bracket' AND time_slot=round"))
	s.check(t, "… Spiel um Platz 3: Bereich third_place, Zeitfenster des Finales, Verlierer der Halbfinals (SQL)", "1|1|2",
		countMatches("stage='third_place' AND round=1 AND position=0")+"|"+countMatches("stage='third_place' AND time_slot=3")+"|"+countMatches("loser_next_match_id IN (SELECT id FROM tournament_matches WHERE tournament_id=$1 AND stage='third_place')"))
	s.check(t, "… Protokoll: Turnier gestartet (SQL)", "1",
		s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE tournament_id=$1 AND action='started' AND details->>'team_count'='5' AND actor_user_id IS NOT NULL", duelCupID))
	page = orga.get(t, duelCupURL).Body
	s.check(t, "Seite: Protokoll-Karte", "1|1", has(page, `id="tournament-log"`)+"|"+has(page, "Turnier gestartet (5"))
	s.check(t, "nochmal starten 409", "409", orga.postHTMX(t, duelCupURL+"/start", nil).code())
	s.check(t, "nach Start löschen 409", "409", orga.deleteHTMX(t, duelCupURL).code())
	anyTeamID := s.queryText(t, "SELECT id FROM tournament_teams WHERE tournament_id=$1 LIMIT 1", duelCupID)
	s.check(t, "nach Start Team entfernen 409", "409", orga.deleteHTMX(t, duelCupURL+"/teams/"+anyTeamID).code())
	page = orga.get(t, duelCupURL).Body
	s.check(t, "Seite: Baum", "1|1|1", has(page, "tournament-bracket")+"|"+has(page, "Finale")+"|"+has(page, "Freilos"))

	// ---------- Spiele des Baums merken ----------
	// Baum (5 Teams): Viertelfinale 1 offen, Viertelfinale 2–4 Freilose; Halbfinale 1 =
	// Sieger Viertelfinale 1 gegen Freilos 2, Halbfinale 2 = Freilos 3 gegen Freilos 4.
	matchAt := func(condition string) string {
		return s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND stage='bracket' AND "+condition, duelCupID)
	}
	state.duelCupMatches = duelCupMatchIDs{
		quarterFinalID:    matchAt("round=1 AND position=0"),
		firstSemiFinalID:  matchAt("round=2 AND position=0"),
		secondSemiFinalID: matchAt("round=2 AND position=1"),
		finalID:           matchAt("round=3"),
		byeID:             matchAt("round=1 AND position=1"),
	}
	s.check(t, "Bestätigen ohne Meldung 409", "409 1", refusals("Es gibt keine Meldung zum Bestätigen",
		s.postMatchWithoutPage(t, orga, duelCupURL+"/matches/"+state.duelCupMatches.quarterFinalID+"/confirm", nil)))
}
