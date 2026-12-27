//go:build e2e

package e2e

// Sperrfolgen der Benachrichtigungen (Issue #210): Einreihen an viele Konten, Schalter und Aufräumen gegen das Löschen
// eines Kontos. Die Helfer stehen in lock_order_test.go und notification_deleted_subjects_test.go.

import (
	"context"
	"testing"

	"respawn/internal/auth"
	"respawn/internal/notifications"
)

// testLocksNotificationQueue prüft die Vorgänge der Benachrichtigungen, die mehrere Zeilen und Konten halten.
func (s *suite) testLocksNotificationQueue(t *testing.T) {
	core := s.startNotificationCore(t)
	core.run(t)
	s.testLocksQueueingAndAccount(t, core)
	s.testLocksPreferencesAndAccount(t, core)
	s.testLocksCleanupAndDeletion(t, core)
}

// testLocksQueueingAndAccount kündigt eine News und eine Platzwahl an, während das Konto eines Empfängers gelöscht wird. Das
// Löschen hält das Konto schon, der Lauf wartet darauf; danach fehlt nur dieser Empfänger.
func (s *suite) testLocksQueueingAndAccount(t *testing.T, core notificationCore) {
	gone, staying := s.lockUser(t, "SperrReihe1"), s.lockUser(t, "SperrReihe2")
	s.lockPushDevice(t, gone)
	s.lockPushDevice(t, staying)
	newsID := s.lockNotifyingNews(t, "Sperre Einreihen")
	deleted, ran := s.crossLocks(t, s.heldRole(t, gone), s.deleteAccount(t, gone), core.runSide())
	s.check(t, "Konto löschen und News ankündigen: gelöscht, Lauf ohne Fehler", "/admin/users|ok", deleted+"|"+ran)
	s.check(t, "… der andere bekommt seine Nachricht", "0|1", s.countUser(t, gone)+"|"+
		s.queryText(t, "SELECT count(*) FROM notification_messages WHERE news_id = $1 AND recipient_user_id = $2", newsID, staying))
	s.exec(t, deleteNewsSQL, newsID)
	s.exec(t, deleteUserSQL, staying)
}

// testLocksPreferencesAndAccount speichert Schalter eines Kontos, das gerade gelöscht wird. Ein Schalter steht schon da, einer
// kommt dazu: Das Löschen braucht den vorhandenen (Kaskade), der neue verweist auf das Konto.
func (s *suite) testLocksPreferencesAndAccount(t *testing.T, core notificationCore) {
	member := s.lockUser(t, "SperrSchalter")
	storedSwitches := func() string {
		return s.queryText(t, "SELECT COALESCE(string_agg(topic || '/' || channel || ' ' || is_enabled::text, ', ' ORDER BY topic, channel), '-') FROM notification_preferences WHERE user_id = $1", member)
	}
	save := func(ctx context.Context, choices notifications.Preferences) string {
		return outcomeOf(core.service.SavePreferences(ctx, member, choices))
	}
	eventsByMail, newsByPush := notifications.Preference{Topic: "events", Channel: "email"}, notifications.Preference{Topic: "news", Channel: "push"}
	s.check(t, "Schalter speichern", "ok|events/email false", save(t.Context(), notifications.Preferences{eventsByMail: false})+"|"+storedSwitches())
	s.check(t, "Unbekanntes Paar: nichts gespeichert, auch das bekannte nicht", notifications.ErrUnknownPreference.Error()+"|events/email false",
		save(t.Context(), notifications.Preferences{eventsByMail: true, {Topic: "news", Channel: "email"}: true})+"|"+storedSwitches())

	deleted, saved := s.crossLocks(t, s.heldRole(t, member), s.deleteAccount(t, member), lockSide{"Schalter speichern", func(ctx context.Context) string {
		return save(ctx, notifications.Preferences{eventsByMail: true, newsByPush: false})
	}})
	s.check(t, "Konto löschen und Schalter speichern: gelöscht, Konto nicht gefunden", "/admin/users|"+auth.ErrNotFound.Error()+"|-", deleted+"|"+saved+"|"+storedSwitches())
}

// testLocksCleanupAndDeletion räumt alte Nachrichten auf, während ein Event oder ein Konto gelöscht wird. Die Kaskade kommt
// über Turniere, Tickets und Empfänger an dieselben Zeilen, in einer Reihenfolge, die das Aufräumen nicht treffen kann: Als
// es noch wartete, verklemmten sich beide (crossLocks zählte je einen Deadlock, die Wiederholung beim Löschen verdeckte
// ihn). Deshalb wartet es nie.
func (s *suite) testLocksCleanupAndDeletion(t *testing.T, core notificationCore) {
	author, player := s.lockUser(t, "SperrAlt1"), s.lockUser(t, "SperrAlt2")
	eventID := s.lockEvent(t, "SperrAlt", "registered")
	firstTournamentID, secondTournamentID := s.lockTournament(t, eventID, "SperrAlt1", 2), s.lockTournament(t, eventID, "SperrAlt2", 2)
	ticketID, _ := s.lockTicket(t, player, "SperrAlt")
	uninvolvedTicketID, _ := s.lockTicket(t, author, "Unbeteiligt")
	insert := func(kind, subjectColumn string, recipientID, subjectID int64) {
		s.exec(t, `INSERT INTO notification_messages (channel, kind, recipient_user_id, `+subjectColumn+`, created_at, expires_at, sent_at)
			VALUES ('email', $1, $2, $3, now() - interval '10 days', now() - interval '9 days', now() - interval '10 days')`, kind, recipientID, subjectID)
	}
	oldMessages := func() string {
		return s.queryText(t, "SELECT count(*) FROM notification_messages WHERE created_at < now() - interval '9 days'")
	}
	// cleanDuring räumt auf, während deletion ausgeführt, aber noch nicht bestätigt ist. Es liefert das Ergebnis, die Zahl
	// der alten Nachrichten danach und die nach dem Bestätigen.
	cleanDuring := func(deletion string, id int64) string {
		deleting, err := s.db.Begin(t.Context())
		if err != nil {
			t.Fatalf("transaktion beginnen: %v", err)
		}
		defer deleting.Rollback(context.Background())
		if _, err := deleting.Exec(t.Context(), deletion, id); err != nil {
			t.Fatalf("löschen: %v", err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), lockWaitTimeout)
		defer cancel()
		result := core.runSide().run(ctx) + "|" + oldMessages()
		if err := deleting.Commit(t.Context()); err != nil {
			t.Fatalf("löschen bestätigen: %v", err)
		}
		return result + "|" + oldMessages()
	}

	// 1. Ein Event mit zwei Turnieren: Die Kaskade löscht erst die Nachrichten des einen, dann die des anderen
	insert("tournament_started", "tournament_id", author, secondTournamentID)
	insert("ticket_assigned", "ticket_id", author, uninvolvedTicketID)
	insert("tournament_started", "tournament_id", author, firstTournamentID)
	s.check(t, "Aufräumen, während ein Event gelöscht wird: wartet nicht und lässt nur dessen Nachrichten liegen", "ok|2|0", cleanDuring(deleteEventSQL, eventID))

	// 2. Ein Konto mit eigenem Ticket: erst die Nachrichten an das Konto, dann die zu seinem Ticket
	insert("ticket_assigned", "ticket_id", author, ticketID)
	insert("ticket_assigned", "ticket_id", author, uninvolvedTicketID)
	insert("ticket_assigned", "ticket_id", player, uninvolvedTicketID)
	s.check(t, "Aufräumen, während ein Konto gelöscht wird: wartet nicht und lässt nur dessen Nachrichten liegen", "ok|2|0", cleanDuring(deleteUserSQL, player))

	// 3. Ohne jemanden daneben geht alles Alte weg
	insert("ticket_assigned", "ticket_id", author, uninvolvedTicketID)
	s.check(t, "Aufräumen allein: nichts Altes bleibt", "ok|0", core.runSide().run(t.Context())+"|"+oldMessages())
}
