//go:build e2e

package e2e

import (
	"net/url"
	"strconv"
	"testing"
)

// testTeamChangeLimit prüft die Grenze der Team-Änderungen: 30 je Konto und Stunde für Gründen, Beitreten, Entfernen, Übergeben und
// Auflösen zusammen. Danach gehen nur noch Verlassen, Auflösen und Einzelanmeldungen, bis die Sperre abläuft oder jemand sie aufhebt.
func (s *suite) testTeamChangeLimit(t *testing.T) {
	// 1. Ein Konto mit eigenem Team, in einem zweiten Turnier Mitglied, dazu ein leeres Turnier und eins ohne Teams
	id := func(value int64) string { return strconv.FormatInt(value, 10) }
	s.registerPlayer(t, "Vielwechsler", "vielwechsler@example.org")
	s.registerPlayer(t, "Wenigwechsler", "wenigwechsler@example.org")
	player := s.lockID(t, "SELECT id FROM users WHERE email = 'vielwechsler@example.org'")
	other := s.lockID(t, "SELECT id FROM users WHERE email = 'wenigwechsler@example.org'")
	playerClient, otherClient := s.loginPlayer(t, "vielwechsler@example.org"), s.loginPlayer(t, "wenigwechsler@example.org")
	host := s.lockUser(t, "SperrGastgeber")
	eventID := s.lockEvent(t, "Teamwechsel", "paid", player, other, host)
	ownID, foreignID := s.lockTournament(t, eventID, "Wechsel eigenes", 3), s.lockTournament(t, eventID, "Wechsel fremdes", 3)
	emptyID, soloID := s.lockTournament(t, eventID, "Wechsel leer", 3), s.lockTournament(t, eventID, "Wechsel allein", 1)
	foreignTeamID := s.lockTeam(t, foreignID, "Gastgeber", host)
	tournamentURL := func(tournamentID int64) string { return publicTournamentsURL(id(eventID)) + "/" + id(tournamentID) }
	found := func(sender *client, name string) response {
		return sender.postHTMX(t, tournamentURL(emptyID)+"/teams", url.Values{"name": {name}})
	}
	foundTeamID := func(tournamentID int64) string {
		return s.queryText(t, "SELECT id FROM tournament_teams WHERE tournament_id = $1 AND captain_user_id = $2", tournamentID, player)
	}
	leave := func(tournamentID int64, teamID string) response {
		return playerClient.deleteHTMX(t, tournamentURL(tournamentID)+"/teams/"+teamID+"/members/"+id(player))
	}
	playerClient.postHTMX(t, tournamentURL(ownID)+"/teams", url.Values{"name": {"Eigenes"}}) // 1
	ownTeamID := foundTeamID(ownID)
	requireID(t, "eigenes Team", ownTeamID)
	s.exec(t, "INSERT INTO tournament_entries (tournament_id, team_id, event_id, user_id, tokens_paid) VALUES ($1, $2, $3, $4, 1)", ownID, ownTeamID, eventID, other)
	joinURL, ownTeamURL := tournamentURL(foreignID)+"/teams/"+id(foreignTeamID)+"/members", tournamentURL(ownID)+"/teams/"+ownTeamID

	// 2. Was scheitert oder nichts ändert, zählt nicht
	for range 31 {
		playerClient.postHTMX(t, joinURL, formValues("team_password", "falsch"))
	}
	playerClient.postHTMX(t, ownTeamURL+"/captain", formValues("user_id", id(player)))
	found(playerClient, "")
	s.check(t, "Falsche Passwörter zählen nicht: Beitritt klappt", "200", playerClient.postHTMX(t, joinURL, formValues("team_password", "geheim")).code()) // 2

	// 3. Gründen und Auflösen zählen beide, bis 30 voll sind
	for range 14 {
		found(playerClient, "Kurz")
		leave(emptyID, foundTeamID(emptyID))
	}
	refused := found(playerClient, "Zu viel")
	s.check(t, "31. Team-Änderung: 429, der Text sagt, wann es weitergeht und was geht", "429|1|1|0", refused.code()+"|"+
		has(refused.Body, "Spätestens in einer Stunde")+"|"+has(refused.Body, "verlassen oder auflösen kannst du weiterhin")+"|"+
		s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE tournament_id = $1", emptyID))
	s.check(t, "… auch Entfernen, Übergeben und Beitreten", "429|429|429", playerClient.deleteHTMX(t, ownTeamURL+"/members/"+id(other)).code()+"|"+
		playerClient.postHTMX(t, ownTeamURL+"/captain", formValues("user_id", id(other))).code()+"|"+playerClient.postHTMX(t, joinURL, formValues("team_password", "geheim")).code())
	s.check(t, "… ein anderes Konto betrifft das nicht", "200", found(otherClient, "Wenig").code())

	// 4. Weiter möglich: Einzelanmeldung, Abmelden, Verlassen und Auflösen
	s.check(t, "Gesperrt: einzeln anmelden und abmelden geht", "200|200", playerClient.postHTMX(t, tournamentURL(soloID)+"/registration", nil).code()+"|"+
		playerClient.deleteHTMX(t, tournamentURL(soloID)+"/registration").code())
	s.check(t, "Gesperrt: Team verlassen und eigenes auflösen geht", "200|200|0", leave(foreignID, id(foreignTeamID)).code()+"|"+leave(ownID, ownTeamID).code()+"|"+
		s.queryText(t, "SELECT count(*) FROM tournament_entries WHERE user_id = $1", player))

	// 5. Die Sperre steht unter Admin → Sicherheit und lässt sich aufheben
	const limiterName = "Team-Änderungen bei Turnieren"
	s.check(t, "Sperre auf der Seite Sicherheit, ein Vorfall mit Konto", "1|1", s.hasBlock(t, s.adminClient, limiterName, "Vielwechsler")+"|"+
		s.queryText(t, "SELECT count(*) FROM security_incidents WHERE kind = 'team_changes_blocked' AND user_id = $1", player))
	s.adminClient.postHTMX(t, s.unblockURL(t, s.adminClient, limiterName, "Vielwechsler"), nil)
	s.check(t, "… aufgehoben: Gründen geht wieder", "0|200", s.hasBlock(t, s.adminClient, limiterName, "Vielwechsler")+"|"+found(playerClient, "Wieder da").code())

	s.exec(t, "DELETE FROM events WHERE id = $1", eventID)
	s.exec(t, "DELETE FROM users WHERE id = ANY($1)", []int64{player, other, host})
}
