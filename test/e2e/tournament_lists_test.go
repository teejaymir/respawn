//go:build e2e

// Listen der Turniere für andere Bereiche: „Meine LAN“ und die Benachrichtigungen (Aufruf in testTournaments).

package e2e

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"respawn/internal/tournaments"
)

// testTournamentLists prüft Auswahl und Reihenfolge der eigenen Turniere sowie der begonnenen Turniere und spielbaren Spiele, aus
// denen die Benachrichtigungen entstehen.
func (s *suite) testTournamentLists(t *testing.T) {
	service, ctx := tournaments.NewService(s.db, s.appLogger), context.Background()

	// 1. Vier Spieler im Event; Spieler 1 ist überall dabei, außer im fremden Turnier. Angelegt in anderer Reihenfolge als erwartet
	eventID := s.createEvent(t, "Listenparty", "max_participants=50&min_age=0&max_tournament_tokens=20")
	requireID(t, "Listenparty", eventID)
	numericEventID, err := strconv.ParseInt(eventID, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	var players []string
	for i := 1; i <= 4; i++ {
		s.registerPlayer(t, fmt.Sprintf("Listi%d", i), fmt.Sprintf("listi%d@example.org", i))
		players = append(players, s.queryText(t, "SELECT id FROM users WHERE email = $1", fmt.Sprintf("listi%d@example.org", i)))
		s.addAttendee(t, eventID, players[i-1], "paid")
	}
	create := func(name, clock string, members ...string) string {
		tournamentID := s.createTournament(t, eventID, s.tournament.duelVersionID, name, "2030-08-11T"+clock, "8", "0")
		for _, member := range members {
			s.addSoloTeam(t, tournamentID, eventID, member, "0")
		}
		return tournamentID
	}
	press := func(tournamentID, action string) {
		s.check(t, "Turnierlisten: "+action, "200", s.orgaClient.postHTMX(t, managementTournamentsURL(eventID)+"/"+tournamentID+"/"+action, nil).code())
	}
	finishedID := create("Beendet", "10:00", players[0], players[1])
	create("Offen spät", "18:00", players[0])
	drawnID := create("Ausgelost", "16:00", players[0], players[1])
	create("Offen früh", "15:00", players[0])
	fourID := create("Läuft zu viert", "14:00", players...)
	pairID := create("Läuft zu zweit", "12:00", players[0], players[1])
	cancelledID := create("Abgebrochen", "11:00", players[0], players[1])
	create("Fremd", "09:00", players[1])
	press(drawnID, "draw")
	for _, tournamentID := range []string{finishedID, fourID, pairID, cancelledID} {
		press(tournamentID, "start")
	}
	s.exec(t, "UPDATE tournaments SET status = 'finished' WHERE id = $1", finishedID)
	s.exec(t, "UPDATE tournaments SET status = 'cancelled' WHERE id = $1", cancelledID)

	// 2. „Meine LAN“: laufende, dann offene und ausgeloste gemischt, dann beendete, jeweils nach Beginn; nächstes Spiel nur in laufenden
	playerID, err := strconv.ParseInt(players[0], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	ownTournaments, err := service.ListOwnTournaments(ctx, numericEventID, playerID)
	if err != nil {
		t.Fatalf("eigene turniere: %v", err)
	}
	var ownRows []string
	for _, own := range ownTournaments {
		row := fmt.Sprintf("%s %s %t", own.Name, own.TeamLabel, own.IsCaptain)
		if own.NextMatch != nil {
			row += " " + own.NextMatch.Label + " " + own.NextMatch.StartsAt.In(s.appConfig.Location).Format("15:04")
		}
		ownRows = append(ownRows, row)
	}
	s.checkRows(t, "Eigene Turniere: Auswahl, Reihenfolge und nächstes Spiel", []string{
		"Läuft zu zweit Listi1 true Finale 12:00", "Läuft zu viert Listi1 true Halbfinale 14:00",
		"Offen früh Listi1 true", "Ausgelost Listi1 true", "Offen spät Listi1 true", "Beendet Listi1 true"}, ownRows)

	// 3. Begonnene Turniere mit ihren Teams in der Reihenfolge der Gründung
	afterStart := time.Date(2030, 8, 11, 20, 0, 0, 0, s.appConfig.Location)
	startedTournaments, err := service.ListStartedTournaments(ctx, afterStart)
	if err != nil {
		t.Fatalf("begonnene turniere: %v", err)
	}
	var startedRows []string
	for _, tournament := range startedTournaments {
		if tournament.EventID != numericEventID {
			continue
		}
		row := fmt.Sprintf("%s %d:", tournament.Name, tournament.TeamCount)
		for _, team := range tournament.Teams {
			row += fmt.Sprintf(" %s/%d", team.Label, len(team.MemberUserIDs))
		}
		startedRows = append(startedRows, row)
	}
	s.checkRows(t, "Begonnene Turniere: Reihenfolge und Teams", []string{
		"Läuft zu zweit 2: Listi1/1 Listi2/1", "Läuft zu viert 4: Listi1/1 Listi2/1 Listi3/1 Listi4/1"}, startedRows)

	// 4. Spielbare Spiele nach Zeitfenster, dann nach Spiel; wer gegen wen spielt, entscheidet das Los
	playableMatches, err := service.ListPlayableMatches(ctx, afterStart)
	if err != nil {
		t.Fatalf("spielbare spiele: %v", err)
	}
	var matchRows, semiFinalPlayers []string
	for _, match := range playableMatches {
		if match.EventID != numericEventID {
			continue
		}
		matchRows = append(matchRows, match.TournamentName+" "+match.Label+" "+match.TimeSlotStartsAt.In(s.appConfig.Location).Format("15:04"))
		if match.TournamentName == "Läuft zu viert" {
			semiFinalPlayers = append(semiFinalPlayers, match.Team1.Label, match.Team2.Label)
		}
	}
	slices.Sort(semiFinalPlayers)
	s.checkRows(t, "Spielbare Spiele: Reihenfolge und Namen", []string{
		"Läuft zu zweit Finale 12:00", "Läuft zu viert Halbfinale · Spiel 1 14:00", "Läuft zu viert Halbfinale · Spiel 2 14:00"}, matchRows)
	s.checkRows(t, "Spielbare Spiele: jeder Spieler einmal im Halbfinale", []string{"Listi1", "Listi2", "Listi3", "Listi4"}, semiFinalPlayers)
	s.exec(t, "DELETE FROM events WHERE id = $1", eventID)
}

// checkRows vergleicht eine Liste zeilenweise samt Reihenfolge.
func (s *suite) checkRows(t *testing.T, name string, want, got []string) {
	t.Helper()
	s.check(t, name, strings.Join(want, "\n"), strings.Join(got, "\n"))
}
