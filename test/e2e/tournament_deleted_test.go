//go:build e2e

// Turnier gleich nach dem Speichern gelöscht (Aufruf in testLocksTournaments): Die Aktion hat geklappt, zum Antworten gibt es
// aber nichts mehr zu laden. Das ist ein 404 mit der Meldung zum Turnier, kein Fehler des Servers.

package e2e

import (
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// deletedOnCommit führt action aus und löscht das Turnier im selben Moment, in dem sie einen Eintrag speichert: Ein
// verzögerter Trigger läuft beim COMMIT. Die Antwort findet es also immer schon gelöscht vor, ohne dass die Zeit eine Rolle spielt.
func (s *suite) deletedOnCommit(t *testing.T, tournamentID int64, action func() response) response {
	t.Helper()
	s.exec(t, `CREATE FUNCTION delete_tournament_of_entry() RETURNS trigger LANGUAGE plpgsql AS
		$$ BEGIN DELETE FROM tournaments WHERE id = NEW.tournament_id; RETURN NULL; END $$`)
	s.exec(t, `CREATE CONSTRAINT TRIGGER delete_tournament_of_entry AFTER INSERT ON tournament_entries
		DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION delete_tournament_of_entry()`)
	defer s.exec(t, "DROP FUNCTION delete_tournament_of_entry() CASCADE")
	answer := action()
	s.check(t, "Turnier beim Speichern gelöscht", "0", s.queryText(t, "SELECT count(*) FROM tournaments WHERE id = $1", tournamentID))
	return answer
}

// testTournamentDeletedAfterSaving lässt das Turnier verschwinden, während sich jemand anmeldet, ein Team gründet oder die Orga
// jemanden einträgt.
func (s *suite) testTournamentDeletedAfterSaving(t *testing.T) {
	const gone = "404|Dieses Turnier gibt es nicht (mehr)."
	s.registerPlayer(t, "SperrWeg", "weg@sperren.example.org")
	playerClient := s.loginPlayer(t, "weg@sperren.example.org")
	player, other := s.lockID(t, "SELECT id FROM users WHERE email = 'weg@sperren.example.org'"), s.lockUser(t, "SperrAnderer")
	eventID := s.lockEvent(t, "Sperre Weg", "paid", player, other)
	event := strconv.FormatInt(eventID, 10)
	for _, testCase := range []struct {
		name     string
		teamSize int
		action   func(tournament string, tournamentID int64) response
	}{
		{"Anmelden", 1, func(tournament string, _ int64) response {
			return playerClient.postHTMX(t, publicTournamentsURL(event)+"/"+tournament+"/registration", nil)
		}},
		{"Team gründen", 2, func(tournament string, _ int64) response {
			return playerClient.postHTMX(t, publicTournamentsURL(event)+"/"+tournament+"/teams", url.Values{"name": {"Weg"}})
		}},
		{"Teilnehmer eintragen", 1, func(tournament string, _ int64) response {
			return s.adminClient.postHTMX(t, managementTournamentsURL(event)+"/"+tournament+"/entries", url.Values{"user_id": {strconv.FormatInt(other, 10)}})
		}},
		{"Mitglied hinzufügen", 2, func(tournament string, tournamentID int64) response {
			teamID := s.queryText(t, "INSERT INTO tournament_teams (tournament_id, name, captain_user_id, join_password) VALUES ($1, 'Rest', $2, 'geheim') RETURNING id", tournamentID, player)
			return s.adminClient.postHTMX(t, managementTournamentsURL(event)+"/"+tournament+"/teams/"+teamID+"/members", url.Values{"user_id": {strconv.FormatInt(other, 10)}})
		}},
	} {
		tournamentID := s.lockTournament(t, eventID, "Sperre "+testCase.name, testCase.teamSize)
		answer := s.deletedOnCommit(t, tournamentID, func() response {
			return testCase.action(strconv.FormatInt(tournamentID, 10), tournamentID)
		})
		s.check(t, testCase.name+", Turnier gleich danach gelöscht: 404", gone, answer.code()+"|"+strings.TrimSpace(answer.Body))
	}
	s.exec(t, "DELETE FROM events WHERE id = $1", eventID)
	s.exec(t, "DELETE FROM users WHERE id = ANY($1)", []int64{player, other})
}
