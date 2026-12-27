//go:build e2e

// Zurücksetzen eines Turniers (Aufruf in testLocksTournaments): Wer nicht mehr teilnehmen darf, kommt nicht mit zurück in
// die Anmeldephase – auch dann nicht, wenn sich sein Status oder das Event im selben Moment ändert.

package e2e

import (
	"context"
	"net/url"
	"strconv"
	"testing"

	"respawn/internal/tournaments"
)

// testTournamentReset prüft das Zurücksetzen mit Personen, die nicht mehr teilnehmen dürfen.
func (s *suite) testTournamentReset(t *testing.T) {
	s.testResetRemovesIneligible(t)
	s.testResetDuringStatusChange(t)
	s.testResetDuringOrgaBan(t)
}

// runningTournament legt ein laufendes Turnier ohne Spiele an.
func (s *suite) runningTournament(t *testing.T, eventID int64, name string, teamSize int) int64 {
	t.Helper()
	tournamentID := s.lockTournament(t, eventID, name, teamSize)
	s.exec(t, "UPDATE tournaments SET status = 'running' WHERE id = $1", tournamentID)
	return tournamentID
}

// resetTournament setzt ein Turnier zurück.
func (s *suite) resetTournament(tournamentID, actorID int64) lockSide {
	return lockSide{"Turnier zurücksetzen", func(ctx context.Context) string {
		return outcomeOf(tournaments.NewService(s.db, s.appLogger).ResetTournament(ctx, tournamentID, "", actorID))
	}}
}

// resetState liefert Status, Teams und Einträge eines Turniers und wie viele Personen das Protokoll als entfernt nennt.
func (s *suite) resetState(t *testing.T, tournamentID int64) string {
	t.Helper()
	return s.queryText(t, `SELECT status || '|' || (SELECT count(*) FROM tournament_teams WHERE tournament_id = $1) || '|' ||
		(SELECT count(*) FROM tournament_entries WHERE tournament_id = $1) || '|' ||
		(SELECT count(*) FROM tournament_log_entries WHERE tournament_id = $1 AND action = 'entry_removed') FROM tournaments WHERE id = $1`, tournamentID)
}

// testResetRemovesIneligible setzt ein laufendes und ein ausgelostes Turnier zurück, in denen ein ganzes Team und ein
// einzelnes Mitglied nicht mehr teilnehmen dürfen.
func (s *suite) testResetRemovesIneligible(t *testing.T) {
	var users []int64
	for i := 1; i <= 6; i++ {
		users = append(users, s.lockUser(t, "Rücksetzer"+strconv.Itoa(i)))
	}
	// spentTokens liefert die im Event ausgegebenen Tokens je Person, in der Reihenfolge von users
	spentTokens := func(eventID int64) string {
		return s.queryText(t, `SELECT string_agg(spent.tokens::text, ',' ORDER BY person.position)
			FROM unnest($2::bigint[]) WITH ORDINALITY AS person (id, position)
			CROSS JOIN LATERAL (SELECT COALESCE(sum(tokens_paid), 0) AS tokens FROM tournament_entries WHERE event_id = $1 AND user_id = person.id) spent`,
			eventID, users)
	}
	for _, status := range []string{"running", "drawn"} {
		eventID := s.lockEvent(t, "Rücksetzen", "paid", users...)
		tournamentID := s.runningTournament(t, eventID, "Rücksetzen", 2)
		s.exec(t, "UPDATE tournaments SET status = $2 WHERE id = $1", tournamentID, status)
		goneTeamID := s.lockTeam(t, tournamentID, "Weg", users[0], users[1])
		openTeamID := s.lockTeam(t, tournamentID, "Offen", users[2], users[3])
		orgaTeamID := s.lockTeam(t, tournamentID, "Orga", users[4], users[5])
		s.exec(t, "UPDATE tournament_teams SET seed = 1 WHERE id = $1", openTeamID)
		// Setzliste: 1. „Weg“, 2. „Orga“, 3. „Offen“
		s.exec(t, "UPDATE tournament_teams SET seeding_position = array_position($2::bigint[], id) WHERE tournament_id = $1",
			tournamentID, []int64{goneTeamID, orgaTeamID, openTeamID})
		// Kapitän und Mitglied von „Weg“ sind nur noch angemeldet, das Mitglied von „Offen“ ist nicht mehr im Event; Team „Orga“ darf
		s.exec(t, "UPDATE event_attendees SET status = 'registered' WHERE event_id = $1 AND user_id = ANY($2)", eventID, users[:2])
		s.exec(t, "DELETE FROM event_attendees WHERE event_id = $1 AND user_id = $2", eventID, users[3])
		s.exec(t, "UPDATE event_attendees SET status = 'orga' WHERE event_id = $1 AND user_id = $2", eventID, users[5])

		tokensBefore := spentTokens(eventID)
		result := s.resetTournament(tournamentID, users[4]).run(context.Background())
		s.check(t, "Zurücksetzen ("+status+"): wer nicht mehr teilnehmen darf, ist draußen", "ok|registration|2|3|2", result+"|"+s.resetState(t, tournamentID))
		s.check(t, "… das Team des Kapitäns ist aufgelöst, das andere bleibt mit seinem Kapitän ohne Losnummer", "Offen,Orga|1|true", s.queryText(t, `SELECT
			(SELECT string_agg(name, ',' ORDER BY name) FROM tournament_teams WHERE tournament_id = $1) || '|' ||
			(SELECT count(*) FROM tournament_entries WHERE team_id = $2) || '|' || (SELECT (seed IS NULL)::text FROM tournament_teams WHERE id = $2)`, tournamentID, openTeamID))
		s.check(t, "… wer draußen ist, hat seine Tokens zurück, die anderen nicht", "1,1,1,1,1,1|0,0,1,0,1,1", tokensBefore+"|"+spentTokens(eventID))
		s.check(t, "… die Setzliste behält ihre Reihenfolge ohne das aufgelöste Team", "Orga,Offen", s.queryText(t, `SELECT string_agg(name, ',' ORDER BY seeding_position)
			FROM tournament_teams WHERE tournament_id = $1 AND seeding_position IS NOT NULL`, tournamentID))
		page := s.adminClient.get(t, managementTournamentsURL(strconv.FormatInt(eventID, 10))+"/"+strconv.FormatInt(tournamentID, 10)).Body
		s.check(t, "… das Protokoll nennt beide und den Grund", "1|1", has(page, "Kapitän Rücksetzer1 entfernt – Team „Weg“ aufgelöst (nicht mehr teilnahmeberechtigt, Tokens erstattet).")+"|"+
			has(page, "Rücksetzer4 aus Team „Offen“ entfernt (nicht mehr teilnahmeberechtigt, Tokens erstattet)."))
		s.exec(t, "DELETE FROM events WHERE id = $1", eventID)
	}
	s.exec(t, "DELETE FROM users WHERE id = ANY($1)", users)
}

// testResetDuringStatusChange ändert den Status einer Anmeldung, während ihr Turnier zurückgesetzt wird. Wer zuerst kommt,
// ist egal: Die Person ist danach nicht mehr im Turnier.
func (s *suite) testResetDuringStatusChange(t *testing.T) {
	player, orga := s.lockUser(t, "RücksetzStatus"), s.lockUser(t, "RücksetzOrga")
	eventID := s.lockEvent(t, "Rücksetzen Status", "paid", player, orga)

	// Der Status ist geändert, aber noch nicht gespeichert
	tournamentID := s.runningTournament(t, eventID, "Rücksetzen nach Status", 1)
	s.lockTeam(t, tournamentID, "", player)
	result := s.duringChange(t, "UPDATE event_attendees SET status = 'registered' WHERE user_id = $1", player, s.resetTournament(tournamentID, orga))
	s.check(t, "Zurücksetzen, während der Status wechselt: nicht mehr im Turnier", "ok|registration|0|0|1", result+"|"+s.resetState(t, tournamentID))

	// Das Zurücksetzen läuft schon
	s.exec(t, "UPDATE event_attendees SET status = 'paid' WHERE event_id = $1 AND user_id = $2", eventID, player)
	tournamentID = s.runningTournament(t, eventID, "Rücksetzen vor Status", 1)
	teamID := s.lockTeam(t, tournamentID, "", player)
	statusURL := "/management/events/" + strconv.FormatInt(eventID, 10) + "/attendees/" + strconv.FormatInt(player, 10) + "/status"
	result, code := s.crossLocks(t, heldRow{"SELECT 1 FROM tournament_teams WHERE id = $1 FOR UPDATE", []any{teamID}}, s.resetTournament(tournamentID, orga),
		lockSide{"Status auf angemeldet setzen", func(context.Context) string {
			return s.adminClient.postHTMX(t, statusURL, formValues("status", "registered")).code()
		}})
	s.check(t, "Status wechseln, während zurückgesetzt wird: nicht mehr im Turnier", "ok|200|registration|0|0|0", result+"|"+code+"|"+s.resetState(t, tournamentID))
	s.exec(t, "DELETE FROM events WHERE id = $1", eventID)
	s.exec(t, "DELETE FROM users WHERE id = ANY($1)", []int64{player, orga})
}

// testResetDuringOrgaBan schaltet „Orga darf an Turnieren teilnehmen“ ab, während das Turnier zurückgesetzt wird.
func (s *suite) testResetDuringOrgaBan(t *testing.T) {
	orga := s.lockUser(t, "RücksetzTeam")
	eventID := s.lockEvent(t, "Rücksetzen Orga", "orga", orga)
	event := strconv.FormatInt(eventID, 10)

	// Das Event ist geändert, aber noch nicht gespeichert (Speichern sperrt es mit FOR UPDATE)
	tournamentID := s.runningTournament(t, eventID, "Rücksetzen nach Event", 1)
	s.lockTeam(t, tournamentID, "", orga)
	result := s.duringChange(t, `WITH locked AS (SELECT id FROM events WHERE id = $1 FOR UPDATE)
		UPDATE events SET can_orga_join_tournaments = false FROM locked WHERE events.id = locked.id`, eventID, s.resetTournament(tournamentID, orga))
	s.check(t, "Zurücksetzen, während die Orga ausgeschlossen wird: nicht mehr im Turnier", "ok|registration|0|0|1", result+"|"+s.resetState(t, tournamentID))

	// Das Zurücksetzen läuft schon
	s.exec(t, "UPDATE events SET can_orga_join_tournaments = true WHERE id = $1", eventID)
	tournamentID = s.runningTournament(t, eventID, "Rücksetzen vor Event", 1)
	teamID := s.lockTeam(t, tournamentID, "", orga)
	form := url.Values{"name": {"Rücksetzen Orga"}, "max_participants": {"50"}, "min_age": {"0"}, "max_tournament_tokens": {"100"},
		"starts_at": {s.queryText(t, "SELECT to_char(starts_at, 'YYYY-MM-DD\"T\"HH24:MI') FROM events WHERE id = $1", eventID)},
		"ends_at":   {s.queryText(t, "SELECT to_char(ends_at + interval '1 day', 'YYYY-MM-DD\"T\"HH24:MI') FROM events WHERE id = $1", eventID)}}
	result, target := s.crossLocks(t, heldRow{"SELECT 1 FROM tournament_teams WHERE id = $1 FOR UPDATE", []any{teamID}}, s.resetTournament(tournamentID, orga),
		lockSide{"Event ohne Orga in Turnieren speichern", func(context.Context) string {
			return s.adminClient.saveEvent(t, event, form).header("HX-Redirect")
		}})
	s.check(t, "Orga ausschließen, während zurückgesetzt wird: nicht mehr im Turnier", "ok|/management/events/"+event+"|registration|0|0|0",
		result+"|"+target+"|"+s.resetState(t, tournamentID))
	s.exec(t, "DELETE FROM events WHERE id = $1", eventID)
	s.exec(t, "DELETE FROM users WHERE id = $1", orga)
}
