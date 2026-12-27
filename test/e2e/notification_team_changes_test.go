//go:build e2e

package e2e

// Nachrichten über Team-Änderungen in der Warteschlange (Aufruf in testLockOrder, Fund B2 aus #222): Je Empfänger,
// Turnier und Kanal wartet höchstens eine, eine neue ersetzt die alte. Geprüft an eigenen Diensten mit E-Mail und
// Push auf der Test-Datenbank, damit die Zeitpunkte der Änderungen feststehen und eine Änderung genau dann eintreffen kann,
// während die vorige gerade verschickt wird. Die Mails nimmt ein Fake im Prozess an.

import (
	"context"
	"io"
	"net"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"respawn/internal/mail/mailtest"
	"respawn/internal/notifications"
	"respawn/internal/tournaments"
)

// testTeamChangeQueue prüft das Ersetzen wartender Nachrichten.
func (s *suite) testTeamChangeQueue(t *testing.T) {
	s.testTeamChangesReplaceWaiting(t)
	s.testTeamChangeWhileSending(t)
}

// ---------- Helfer ----------

// teamChangeAccount legt ein Konto an, das Turnier-Nachrichten per E-Mail will.
func (s *suite) teamChangeAccount(t *testing.T, nickname string) int64 {
	t.Helper()
	userID := s.lockUser(t, nickname)
	s.exec(t, "INSERT INTO notification_preferences (user_id, topic, channel, is_enabled) VALUES ($1, 'tournaments', 'email', true)", userID)
	return userID
}

// dissolvedTeam ist die Meldung, dass ein Team mit diesem Namen aufgelöst wurde. Sie braucht kein Team in der
// Datenbank, und der Name steht in der Zeile – so ist zu erkennen, welche Änderung übrig blieb.
func dissolvedTeam(tournamentID int64, teamName string, changedAt time.Time, userIDs ...int64) tournaments.TeamChange {
	return tournaments.TeamChange{Kind: tournaments.TeamChangeDissolved, TournamentID: tournamentID, TeamName: teamName,
		AffectedUserIDs: userIDs, ChangedAt: changedAt}
}

// queueTeamChange reiht eine Änderung ein, die gelingen muss.
func (s *suite) queueTeamChange(t *testing.T, service *notifications.Service, change tournaments.TeamChange) {
	t.Helper()
	if err := service.QueueTournamentTeamChange(context.Background(), change); err != nil {
		t.Errorf("FAIL [%s] team-änderung %q einreihen: %v", s.section, change.TeamName, err)
	}
}

// teamMessageStates nennt die Nachrichten an ein Konto zu einem Turnier auf einem Kanal in der Reihenfolge des
// Einreihens: Teamname (sonst die Art) und Stand.
func (s *suite) teamMessageStates(t *testing.T, tournamentID, userID int64, channel string) string {
	t.Helper()
	return s.queryText(t, `SELECT string_agg(COALESCE(team_name, kind) || ' '
			|| CASE WHEN sent_at IS NOT NULL THEN 'sent' ELSE '' END || dropped_reason
			|| CASE WHEN sent_at IS NULL AND dropped_reason = '' THEN 'waiting' ELSE '' END, ', ' ORDER BY id)
		FROM notification_messages WHERE tournament_id = $1 AND recipient_user_id = $2 AND channel = $3`, tournamentID, userID, channel)
}

// mailRelay steht vor dem Fake-SMTP-Server und ruft vor der nächsten Verbindung einmal eine Funktion auf: Dann ist
// die Nachricht schon aus der Schlange geholt, aber noch nicht verschickt.
type mailRelay struct {
	listener       net.Listener
	target         string
	beforeDelivery atomic.Pointer[func()]
}

// newMailRelay startet das Relais vor fake und beendet es mit dem Test.
func newMailRelay(t *testing.T, fake *mailtest.Server) *mailRelay {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("relais starten: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	relay := &mailRelay{listener: listener, target: net.JoinHostPort(fake.Host(), strconv.Itoa(fake.Port()))}
	go relay.serve()
	return relay
}

// serve nimmt Verbindungen an, bis das Relais endet.
func (relay *mailRelay) serve() {
	for {
		client, err := relay.listener.Accept()
		if err != nil {
			return
		}
		if beforeDelivery := relay.beforeDelivery.Swap(nil); beforeDelivery != nil {
			(*beforeDelivery)()
		}
		server, err := net.Dial("tcp", relay.target)
		if err != nil {
			_ = client.Close()
			continue
		}
		go func() {
			_, _ = io.Copy(server, client)
			_ = server.Close()
		}()
		go func() {
			_, _ = io.Copy(client, server)
			_ = client.Close()
		}()
	}
}

// ---------- Fälle ----------

// testTeamChangesReplaceWaiting reiht mehrere Änderungen hintereinander ein, ohne dass etwas verschickt wird.
func (s *suite) testTeamChangesReplaceWaiting(t *testing.T) {
	service := s.startNotificationCore(t).service // läuft hier nie, versendet also nichts

	// 1. Zwei Mitglieder, eines davon auch mit Gerät, und zwei Turniere
	member, other := s.teamChangeAccount(t, "SperrErsetzt1"), s.teamChangeAccount(t, "SperrErsetzt2")
	s.exec(t, "INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ('sperr-ersetzt', $1, now() + interval '1 hour')", member)
	s.exec(t, `INSERT INTO push_subscriptions (user_id, session_token_hash, endpoint, p256dh, auth)
		VALUES ($1, 'sperr-ersetzt', $2, repeat('A', 87), repeat('A', 22))`, member, "http://"+s.pushFake.Host()+"/ersetzt")
	eventID := s.lockEvent(t, "Sperre Ersetzen", "paid", member, other)
	tournamentID, otherTournamentID := s.lockTournament(t, eventID, "Sperre Ersetzen", 2), s.lockTournament(t, eventID, "Sperre Ersetzen 2", 2)
	teamID := s.lockID(t, "INSERT INTO tournament_teams (tournament_id, name, captain_user_id, join_password) VALUES ($1, 'Bleibt', $2, 'geheim') RETURNING id", tournamentID, member)

	// 2. Was nicht ersetzt werden darf: eine andere Art und ein anderes Turnier
	startedAt := time.Now().Add(-time.Hour).Truncate(time.Microsecond)
	s.exec(t, `INSERT INTO notification_messages (channel, kind, recipient_user_id, tournament_id, team_id, created_at, expires_at)
		VALUES ('email', 'tournament_started', $1, $2, $3, $4, now() + interval '1 hour')`, member, tournamentID, teamID, startedAt)
	s.queueTeamChange(t, service, dissolvedTeam(otherTournamentID, "Anderes", startedAt, member))

	// 3. Drei Änderungen hintereinander, die zweite nur an eines der Mitglieder
	s.queueTeamChange(t, service, dissolvedTeam(tournamentID, "Eins", startedAt.Add(time.Second), member, other))
	s.queueTeamChange(t, service, dissolvedTeam(tournamentID, "Zwei", startedAt.Add(2*time.Second), member))
	s.check(t, "Team-Änderung ersetzt nur die Nachricht des Betroffenen", "Eins outdated, Zwei waiting|Eins waiting",
		s.teamMessageStates(t, tournamentID, member, "push")+"|"+s.teamMessageStates(t, tournamentID, other, "email"))
	s.queueTeamChange(t, service, tournaments.TeamChange{Kind: tournaments.TeamChangeCaptainAssigned, TournamentID: tournamentID, TeamID: teamID,
		TeamName: "Bleibt", AffectedUserIDs: []int64{member}, ChangedAt: startedAt.Add(3 * time.Second)})
	s.check(t, "Mehrere Team-Änderungen: je Kanal wartet nur die letzte, auch über die Arten hinweg",
		"tournament_started waiting, Eins outdated, Zwei outdated, tournament_captain_assigned waiting|Eins outdated, Zwei outdated, tournament_captain_assigned waiting",
		s.teamMessageStates(t, tournamentID, member, "email")+"|"+s.teamMessageStates(t, tournamentID, member, "push"))
	s.check(t, "… die Nachricht zum anderen Turnier wartet weiter", "Anderes waiting|Anderes waiting",
		s.teamMessageStates(t, otherTournamentID, member, "email")+"|"+s.teamMessageStates(t, otherTournamentID, member, "push"))

	// 4. Die ältere Änderung trifft nach der neueren ein: nichts für den, der die neuere schon hat
	s.queueTeamChange(t, service, dissolvedTeam(tournamentID, "Verspätet", startedAt.Add(2500*time.Millisecond), member, other))
	s.check(t, "Ältere Änderung nach der neueren: nichts eingereiht, die neuere wartet weiter",
		"Eins outdated, Zwei outdated, tournament_captain_assigned waiting|Eins outdated, Verspätet waiting",
		s.teamMessageStates(t, tournamentID, member, "push")+"|"+s.teamMessageStates(t, tournamentID, other, "email"))
	s.exec(t, "UPDATE notification_messages SET sent_at = now() WHERE tournament_id = $1 AND kind = 'tournament_captain_assigned'", tournamentID)
	s.queueTeamChange(t, service, dissolvedTeam(tournamentID, "Verspätet", startedAt.Add(2500*time.Millisecond), member))
	s.check(t, "… auch wenn die neuere schon gesendet ist", "Eins outdated, Zwei outdated, tournament_captain_assigned sent",
		s.teamMessageStates(t, tournamentID, member, "push"))
	s.exec(t, "UPDATE notification_messages SET sent_at = NULL, dropped_reason = 'rejected' WHERE tournament_id = $1 AND kind = 'tournament_captain_assigned'", tournamentID)
	s.queueTeamChange(t, service, dissolvedTeam(tournamentID, "Verspätet", startedAt.Add(2500*time.Millisecond), member))
	s.check(t, "… auch wenn die neuere schon verworfen ist", "Eins outdated, Zwei outdated, tournament_captain_assigned rejected",
		s.teamMessageStates(t, tournamentID, member, "push"))

	// 5. PostgreSQL speichert Mikrosekunden: Zwei Änderungen in derselben gelten als neuer in der Reihenfolge des Eintreffens
	s.queueTeamChange(t, service, dissolvedTeam(otherTournamentID, "Fein1", startedAt.Add(time.Second+100*time.Nanosecond), member))
	s.queueTeamChange(t, service, dissolvedTeam(otherTournamentID, "Fein2", startedAt.Add(time.Second+900*time.Nanosecond), member))
	s.check(t, "Zwei Änderungen in derselben Mikrosekunde: die zweite ersetzt die erste", "Anderes outdated, Fein1 outdated, Fein2 waiting",
		s.teamMessageStates(t, otherTournamentID, member, "email"))
	s.check(t, "Zeile: Zeitpunkt der Änderung, 24 Stunden gültig, sofort fällig", "true|true|true", s.queryText(t, `
		SELECT (created_at = $2)::text, (expires_at = created_at + interval '24 hours')::text, (next_attempt_at = created_at)::text
		FROM notification_messages WHERE tournament_id = $1 AND team_name = 'Fein2' AND channel = 'email'`, otherTournamentID, startedAt.Add(time.Second)))

	// 6. Zwei Änderungen zugleich: Die zweite wartet auf die erste und sieht deren Nachricht
	atOnce := func(teamName string, changedAt time.Time) lockSide {
		return lockSide{"Team-Änderung „" + teamName + "“", func(ctx context.Context) string {
			return outcomeOf(service.QueueTournamentTeamChange(ctx, dissolvedTeam(tournamentID, teamName, changedAt, other)))
		}}
	}
	first, second := s.crossLocks(t, heldRow{"SELECT 1 FROM users WHERE id = $1 FOR UPDATE", []any{other}},
		atOnce("Zugleich1", startedAt.Add(4*time.Second)), atOnce("Zugleich2", startedAt.Add(5*time.Second)))
	s.check(t, "Zwei Änderungen zugleich: nur die spätere wartet", "ok|ok|Eins outdated, Verspätet outdated, Zugleich1 outdated, Zugleich2 waiting",
		first+"|"+second+"|"+s.teamMessageStates(t, tournamentID, other, "email"))
	s.exec(t, "DELETE FROM notification_messages WHERE tournament_id = ANY($1)", []int64{tournamentID, otherTournamentID})
}

// testTeamChangeWhileSending lässt die zweite Änderung eintreffen, während die Mail über die erste gerade verschickt
// wird: Die erste ist aus der Schlange geholt, ihr Ergebnis steht noch nicht fest.
func (s *suite) testTeamChangeWhileSending(t *testing.T) {
	ctx := context.Background()
	fake, err := mailtest.NewServer(mailtest.Options{})
	if err != nil {
		t.Fatalf("fake-smtp starten: %v", err)
	}
	t.Cleanup(fake.Close)
	relay := newMailRelay(t, fake)
	service := s.lockMailNotificationsAt(t, "127.0.0.1", relay.listener.Addr().(*net.TCPAddr).Port)
	run := func() {
		if _, err := service.RunOnce(ctx); err != nil {
			t.Errorf("FAIL [%s] lauf der benachrichtigungen: %v", s.section, err)
		}
	}
	run() // was aus anderen Bereichen noch wartet

	const nickname = "SperrVersand"
	const email = "sperrversand@sperren.example.org"
	member := s.teamChangeAccount(t, nickname)
	eventID := s.lockEvent(t, "Sperre Versand", "paid", member)
	mailCount := func() string { return strconv.Itoa(len(fake.MessagesTo(email))) }
	// replaceWhileSending verschickt „Alt“ und reiht dabei „Neu“ ein; es liefert das Turnier
	replaceWhileSending := func(name string) int64 {
		tournamentID := s.lockTournament(t, eventID, name, 2)
		changedAt := time.Now().Add(-time.Minute)
		s.queueTeamChange(t, service, dissolvedTeam(tournamentID, "Alt", changedAt, member))
		queueNewer := func() {
			s.queueTeamChange(t, service, dissolvedTeam(tournamentID, "Neu", changedAt.Add(time.Second), member))
			s.check(t, name+": während des Versands ersetzt", "Alt outdated, Neu waiting", s.teamMessageStates(t, tournamentID, member, "email"))
		}
		relay.beforeDelivery.Store(&queueNewer)
		run()
		return tournamentID
	}

	// Angenommen: Beide gehen hinaus, jede zählt einmal
	tournamentID := replaceWhileSending("Versand gelingt")
	s.check(t, "Ersetzt und trotzdem gesendet: zählt nur als gesendet", "Alt sent, Neu waiting|1", s.teamMessageStates(t, tournamentID, member, "email")+"|"+mailCount())
	run()
	s.check(t, "… die neue geht im nächsten Lauf hinaus", "Alt sent, Neu sent|2", s.teamMessageStates(t, tournamentID, member, "email")+"|"+mailCount())

	// Endgültig abgelehnt: Der Grund der Ablehnung zählt, die neue wartet
	fake.FailRecipient(email)
	tournamentID = replaceWhileSending("Versand abgelehnt")
	s.check(t, "Ersetzt und abgelehnt: ein Grund, die neue wartet", "Alt rejected, Neu waiting|2", s.teamMessageStates(t, tournamentID, member, "email")+"|"+mailCount())
	fake.AcceptRecipient(email)
	run()

	// Vorübergehend abgelehnt: Die ersetzte kommt nicht zurück in die Schlange
	fake.DeferRecipient(email)
	tournamentID = replaceWhileSending("Versand vertagt")
	fake.AcceptRecipient(email)
	s.exec(t, "UPDATE notification_messages SET next_attempt_at = now() - interval '1 minute' WHERE tournament_id = $1", tournamentID)
	mailsBefore := mailCount()
	run()
	s.check(t, "Ersetzt und vertagt: Nur die neue wird noch gesendet", "Alt outdated, Neu sent|3|4",
		s.teamMessageStates(t, tournamentID, member, "email")+"|"+mailsBefore+"|"+mailCount())
}
