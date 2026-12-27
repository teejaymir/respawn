//go:build e2e

package e2e

// Benachrichtigungen, deren Empfänger oder Gegenstand beim Einreihen gerade gelöscht wird (Fund B7 aus #210): Wer noch da
// ist, bekommt seine Nachricht, und der Lauf kommt zum nächsten Turnier, Event und Beitrag. Geprüft an einem eigenen Kern
// mit E-Mail und Push auf der Test-Datenbank. Das Löschen ist jeweils schon ausgeführt, aber noch nicht bestätigt, wenn der
// Lauf die Empfänger liest (duringDeletion): Er sieht sie noch und wartet beim Schreiben.

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"respawn/internal/mail/mailtest"
	"respawn/internal/notifications"
	"respawn/internal/payments"
	"respawn/internal/support"
	"respawn/internal/tournaments"
	"respawn/internal/webpush"
	"respawn/web"
)

// Löschen eines Teams oder der Spiele eines Turniers wie im Store: unter der Sperre des Turniers.
const (
	deleteTeamSQL = `WITH locked AS (SELECT id FROM tournaments WHERE id = (SELECT tournament_id FROM tournament_teams WHERE id = $1) FOR UPDATE)
		DELETE FROM tournament_teams WHERE id = $1 AND tournament_id = (SELECT id FROM locked)`
	deleteMatchesSQL = `WITH locked AS (SELECT id FROM tournaments WHERE id = $1 FOR UPDATE)
		DELETE FROM tournament_matches WHERE tournament_id = (SELECT id FROM locked)`
	deleteUserSQL       = "DELETE FROM users WHERE id = $1"
	deleteTournamentSQL = "DELETE FROM tournaments WHERE id = $1"
	deleteEventSQL      = "DELETE FROM events WHERE id = $1"
	deleteNewsSQL       = "DELETE FROM news WHERE id = $1"
)

// testNotificationsOfDeleted prüft, dass ein gelöschter Empfänger oder Gegenstand weder die
// Nachricht der anderen noch den ganzen Lauf der Benachrichtigungen scheitern lässt.
func (s *suite) testNotificationsOfDeleted(t *testing.T) {
	core := s.startNotificationCore(t)
	core.run(t) // was aus anderen Bereichen noch ansteht
	s.testDeletedAtTournamentStart(t, core)
	s.testDeletedAtNextMatch(t, core)
	s.testDeletedAtSeatSelection(t, core)
	s.testDeletedAtNews(t, core)
	s.testDeletedAtTicket(t, core)
	s.testDeletedAtPayment(t, core)
	s.testDeletedNewAssignee(t, core)
	s.testDeletedAtBaseline(t, core)
	s.testBaselineMovedDuringRun(t, core)
	s.testMessagesOutliveTeam(t, core)
	s.testDueBeforeSwitchingOn(t, core)
	s.testDueAfterSwitchingOn(t, core)
	s.testDeletedWhileSavingSwitches(t)
}

// ---------- Helfer ----------

// notificationCore ist ein eigener Kern der Benachrichtigungen mit E-Mail und Push, dessen Nachrichten Fakes annehmen.
type notificationCore struct {
	service *notifications.Service
	mails   *mailtest.Server
	push    *webpush.Service
}

// startNotificationCore baut den Kern. Push wird dafür in der App eingeschaltet und am Ende des Bereichs wieder so
// gestellt, wie es war; die Zustellung an die Geräte übernimmt der Fake-Push-Dienst der Suite.
func (s *suite) startNotificationCore(t *testing.T) notificationCore {
	t.Helper()
	fake, err := mailtest.NewServer(mailtest.Options{})
	if err != nil {
		t.Fatalf("fake-smtp starten: %v", err)
	}
	t.Cleanup(fake.Close)
	const pushURL, contact = "/admin/settings/push", "mailto:orga@respawn.test"
	if s.queryText(t, "SELECT is_enabled::text FROM push_settings WHERE id = 1") != "true" {
		s.adminClient.postHTMX(t, pushURL, formValues("is_enabled", "on", "contact", contact))
		t.Cleanup(func() { s.adminClient.postHTMX(t, pushURL, formValues("contact", contact)) })
	}
	pushService, err := webpush.Load(context.Background(), s.db, s.lockSecretBox(t), webpush.Options{AllowedHosts: []string{s.pushFake.Host()}, AreInsecureEndpointsAllowed: true}, s.appLogger)
	if err != nil || !pushService.IsEnabled() {
		t.Fatalf("web-push laden: %v, eingeschaltet: %v", err, err == nil && pushService.IsEnabled())
	}
	service := s.lockMailNotificationsAt(t, fake.Host(), fake.Port())
	service.UseWebPush(pushService)
	return notificationCore{service: service, mails: fake, push: pushService}
}

// run lässt den Kern einmal laufen; der Lauf muss gelingen.
func (core notificationCore) run(t *testing.T) {
	t.Helper()
	if _, err := core.service.RunOnce(context.Background()); err != nil {
		t.Errorf("FAIL lauf der benachrichtigungen: %v", err)
	}
}

// runSide ist der Lauf als eine Seite von duringDeletion oder crossLocks.
func (core notificationCore) runSide() lockSide {
	return lockSide{"Lauf der Benachrichtigungen", func(ctx context.Context) string {
		_, err := core.service.RunOnce(ctx)
		return outcomeOf(err)
	}}
}

// lockPushDevice meldet für das Konto ein Gerät beim Fake-Push-Dienst an.
func (s *suite) lockPushDevice(t *testing.T, userID int64) {
	t.Helper()
	device := s.pushFake.NewDevice()
	s.exec(t, "INSERT INTO sessions (token_hash, user_id, expires_at) SELECT 'geraet-' || id, id, now() + interval '1 hour' FROM users WHERE id = $1", userID)
	s.exec(t, "INSERT INTO push_subscriptions (user_id, session_token_hash, endpoint, p256dh, auth) SELECT id, 'geraet-' || id, $2, $3, $4 FROM users WHERE id = $1",
		userID, device.Endpoint, device.PublicKey, device.AuthSecret)
}

// recipientsOf nennt die Nicknames der Konten mit einer Nachricht der Art zum Gegenstand (Spalte subjectColumn), je Kanal
// einmal, dahinter „+Spiel“, wenn die Nachricht ein Spiel nennt.
func (s *suite) recipientsOf(t *testing.T, kind, subjectColumn string, subjectID int64) string {
	t.Helper()
	return s.queryText(t, `SELECT COALESCE(string_agg(users.nickname || CASE WHEN match_id IS NULL THEN '' ELSE '+Spiel' END, ',' ORDER BY users.nickname), '-')
		FROM notification_messages JOIN users ON users.id = recipient_user_id WHERE kind = $1 AND `+subjectColumn+` = $2`, kind, subjectID)
}

// startedDuel ist ein laufendes Turnier zweier Spieler, deren erstes Spiel begonnen hat.
type startedDuel struct {
	tournamentID, firstTeamID, secondTeamID int64
}

// lockStartedDuel legt ein begonnenes Turnier mit zwei Teams und ihrem Spiel an. Ist der Start schon angekündigt, sucht
// der Lauf nur noch das Spiel. Die Turniere kommen in der Reihenfolge des Anlegens an die Reihe.
func (s *suite) lockStartedDuel(t *testing.T, eventID int64, name string, isStartAnnounced bool, first, second int64) startedDuel {
	t.Helper()
	duel := startedDuel{tournamentID: s.lockTournament(t, eventID, name, 2)}
	s.exec(t, "UPDATE tournaments SET status = 'running' WHERE id = $1", duel.tournamentID)
	duel.firstTeamID = s.lockTeam(t, duel.tournamentID, "Erste", first)
	duel.secondTeamID = s.lockTeam(t, duel.tournamentID, "Zweite", second)
	s.exec(t, "INSERT INTO tournament_time_slots (tournament_id, time_slot, starts_at) VALUES ($1, 1, now() - interval '1 minute')", duel.tournamentID)
	s.exec(t, "INSERT INTO tournament_matches (tournament_id, round, position, time_slot, team1_id, team2_id) VALUES ($1, 1, 0, 1, $2, $3)",
		duel.tournamentID, duel.firstTeamID, duel.secondTeamID)
	startLogEntryID := s.lockID(t, "INSERT INTO tournament_log_entries (tournament_id, action) VALUES ($1, 'started') RETURNING id", duel.tournamentID)
	if isStartAnnounced {
		s.exec(t, "INSERT INTO notification_tournament_announcements (start_log_entry_id, tournament_id) VALUES ($1, $2)", startLogEntryID, duel.tournamentID)
	}
	return duel
}

// ---------- Turniere ----------

// testDeletedAtTournamentStart löscht beim Ankündigen eines Turnierstarts einen Spieler, ein Team, das Spiel und das Turnier.
func (s *suite) testDeletedAtTournamentStart(t *testing.T, core notificationCore) {
	const kind = "tournament_started"
	first, second := s.teamChangeAccount(t, "WegStart1"), s.teamChangeAccount(t, "WegStart2")
	eventID := s.lockEvent(t, "Weg Turnierstart", "paid", first, second)

	gone := s.teamChangeAccount(t, "WegStart0")
	duel, next := s.lockStartedDuel(t, eventID, "Weg Start Konto", false, gone, second), s.lockStartedDuel(t, eventID, "Weg Start Konto danach", false, first, second)
	s.check(t, "Turnierstart, ein Spieler gerade gelöscht: Lauf ohne Fehler", "ok", s.duringDeletion(t, deleteUserSQL, gone, core.runSide()))
	s.check(t, "… der andere bekommt seine Nachricht, das nächste Turnier wird angekündigt", "WegStart2+Spiel|WegStart1+Spiel,WegStart2+Spiel",
		s.recipientsOf(t, kind, "tournament_id", duel.tournamentID)+"|"+s.recipientsOf(t, kind, "tournament_id", next.tournamentID))

	duel, next = s.lockStartedDuel(t, eventID, "Weg Start Team", false, first, second), s.lockStartedDuel(t, eventID, "Weg Start Team danach", false, first, second)
	s.check(t, "Turnierstart, ein Team gerade gelöscht: Lauf ohne Fehler", "ok", s.duringDeletion(t, deleteTeamSQL, duel.firstTeamID, core.runSide()))
	s.check(t, "… das andere Team erfährt den Start ohne Spiel", "WegStart2|WegStart1+Spiel,WegStart2+Spiel",
		s.recipientsOf(t, kind, "tournament_id", duel.tournamentID)+"|"+s.recipientsOf(t, kind, "tournament_id", next.tournamentID))

	duel, next = s.lockStartedDuel(t, eventID, "Weg Start Spiel", false, first, second), s.lockStartedDuel(t, eventID, "Weg Start Spiel danach", false, first, second)
	s.check(t, "Turnierstart, das Spiel gerade gelöscht: Lauf ohne Fehler", "ok", s.duringDeletion(t, deleteMatchesSQL, duel.tournamentID, core.runSide()))
	s.check(t, "… beide erfahren den Start ohne Spiel", "WegStart1,WegStart2|WegStart1+Spiel,WegStart2+Spiel",
		s.recipientsOf(t, kind, "tournament_id", duel.tournamentID)+"|"+s.recipientsOf(t, kind, "tournament_id", next.tournamentID))

	duel, next = s.lockStartedDuel(t, eventID, "Weg Start Turnier", false, first, second), s.lockStartedDuel(t, eventID, "Weg Start Turnier danach", false, first, second)
	s.check(t, "Turnierstart, das Turnier gerade gelöscht: Lauf ohne Fehler", "ok", s.duringDeletion(t, deleteTournamentSQL, duel.tournamentID, core.runSide()))
	s.check(t, "… keine Nachricht dazu, das nächste Turnier wird angekündigt", "-|WegStart1+Spiel,WegStart2+Spiel",
		s.recipientsOf(t, kind, "tournament_id", duel.tournamentID)+"|"+s.recipientsOf(t, kind, "tournament_id", next.tournamentID))
	s.exec(t, deleteEventSQL, eventID)
}

// testDeletedAtNextMatch löscht beim Ankündigen des nächsten Spiels einen Spieler, ein Team, das Spiel und das Turnier.
func (s *suite) testDeletedAtNextMatch(t *testing.T, core notificationCore) {
	const kind = "next_match"
	first, second := s.teamChangeAccount(t, "WegSpiel1"), s.teamChangeAccount(t, "WegSpiel2")
	eventID := s.lockEvent(t, "Weg nächstes Spiel", "paid", first, second)
	const nextTold = "WegSpiel1+Spiel,WegSpiel2+Spiel"

	gone := s.teamChangeAccount(t, "WegSpiel0")
	duel, next := s.lockStartedDuel(t, eventID, "Weg Spiel Konto", true, gone, second), s.lockStartedDuel(t, eventID, "Weg Spiel Konto danach", true, first, second)
	s.check(t, "Nächstes Spiel, ein Spieler gerade gelöscht: Lauf ohne Fehler", "ok", s.duringDeletion(t, deleteUserSQL, gone, core.runSide()))
	s.check(t, "… der andere bekommt seine Nachricht, das nächste Spiel wird angekündigt", "WegSpiel2+Spiel|"+nextTold,
		s.recipientsOf(t, kind, "tournament_id", duel.tournamentID)+"|"+s.recipientsOf(t, kind, "tournament_id", next.tournamentID))

	for _, deletion := range []struct {
		name, sql string
		id        func(duel startedDuel) int64
	}{
		{"ein Team", deleteTeamSQL, func(duel startedDuel) int64 { return duel.firstTeamID }},
		{"das Spiel (Zurücksetzen)", deleteMatchesSQL, func(duel startedDuel) int64 { return duel.tournamentID }},
		{"das Turnier", deleteTournamentSQL, func(duel startedDuel) int64 { return duel.tournamentID }},
	} {
		duel, next = s.lockStartedDuel(t, eventID, "Weg "+deletion.name, true, first, second), s.lockStartedDuel(t, eventID, "Danach "+deletion.name, true, first, second)
		s.check(t, "Nächstes Spiel, "+deletion.name+" gerade gelöscht: Lauf ohne Fehler", "ok", s.duringDeletion(t, deletion.sql, deletion.id(duel), core.runSide()))
		s.check(t, "… keine Nachricht dazu, das nächste Spiel wird angekündigt", "-|"+nextTold,
			s.recipientsOf(t, kind, "tournament_id", duel.tournamentID)+"|"+s.recipientsOf(t, kind, "tournament_id", next.tournamentID))
	}
	s.exec(t, deleteEventSQL, eventID)
}

// ---------- Platzwahl und News ----------

// lockOpenSelection legt ein Event an, dessen Platzwahl seit einer Minute offen ist, mit bezahlten Teilnehmern.
func (s *suite) lockOpenSelection(t *testing.T, name, planID string, userIDs ...int64) int64 {
	t.Helper()
	eventID := s.lockEvent(t, name, "paid", userIDs...)
	s.exec(t, `UPDATE events SET seating_plan_id = $2::bigint, location_id = (SELECT location_id FROM seating_plans WHERE id = $2::bigint),
		seat_reservation_opens_at = now() - interval '1 minute' WHERE id = $1`, eventID, planID)
	return eventID
}

// testDeletedAtSeatSelection löscht beim Ankündigen einer Platzwahl einen Teilnehmer und das Event.
func (s *suite) testDeletedAtSeatSelection(t *testing.T, core notificationCore) {
	const kind = "event_seat_selection_opened"
	locationID, planID := s.createSeatingPlanInSQL(t, "Weg Halle", "Weg Plan", seatHallCells, seatHallGroups, 5)
	gone, staying := s.lockUser(t, "WegPlatz0"), s.lockUser(t, "WegPlatz1")
	eventID, nextID := s.lockOpenSelection(t, "Weg Platzwahl", planID, gone, staying), s.lockOpenSelection(t, "Weg Platzwahl danach", planID, staying)
	s.check(t, "Platzwahl, ein Teilnehmer gerade gelöscht: Lauf ohne Fehler", "ok", s.duringDeletion(t, deleteUserSQL, gone, core.runSide()))
	s.check(t, "… der andere bekommt seine Nachricht, das nächste Event wird angekündigt", "WegPlatz1|WegPlatz1",
		s.recipientsOf(t, kind, "event_id", eventID)+"|"+s.recipientsOf(t, kind, "event_id", nextID))

	goneEventID, laterID := s.lockOpenSelection(t, "Weg Platzwahl Event", planID, staying), s.lockOpenSelection(t, "Weg Platzwahl Event danach", planID, staying)
	s.check(t, "Platzwahl, das Event gerade gelöscht: Lauf ohne Fehler", "ok", s.duringDeletion(t, deleteEventSQL, goneEventID, core.runSide()))
	s.check(t, "… keine Nachricht dazu, das nächste Event wird angekündigt", "-|WegPlatz1",
		s.recipientsOf(t, kind, "event_id", goneEventID)+"|"+s.recipientsOf(t, kind, "event_id", laterID))
	s.exec(t, "DELETE FROM events WHERE id = ANY($1)", []int64{eventID, nextID, laterID})
	s.exec(t, "DELETE FROM locations WHERE id = $1::bigint", locationID)
}

// lockNotifyingNews legt eine gerade veröffentlichte News an, die angekündigt werden soll.
func (s *suite) lockNotifyingNews(t *testing.T, title string) int64 {
	t.Helper()
	return s.lockID(t, `INSERT INTO news (title, body, author_name, notifies_on_publish, published_at)
		VALUES ($1, 'Text', 'Redaktion', true, now() - interval '1 minute') RETURNING id`, title)
}

// testDeletedAtNews löscht beim Ankündigen einer News ein Konto mit Gerät und die News.
func (s *suite) testDeletedAtNews(t *testing.T, core notificationCore) {
	const kind = "news_published"
	gone, staying := s.lockUser(t, "WegNews0"), s.lockUser(t, "WegNews1")
	s.lockPushDevice(t, gone)
	s.lockPushDevice(t, staying)
	isTold := func(newsID int64) string {
		return s.queryText(t, "SELECT count(*) FROM notification_messages WHERE kind = $1 AND news_id = $2 AND recipient_user_id = $3", kind, newsID, staying)
	}
	newsID, nextID := s.lockNotifyingNews(t, "Weg News"), s.lockNotifyingNews(t, "Weg News danach")
	s.check(t, "News, ein Konto gerade gelöscht: Lauf ohne Fehler", "ok", s.duringDeletion(t, deleteUserSQL, gone, core.runSide()))
	s.check(t, "… das andere bekommt seine Nachricht, die nächste News wird angekündigt", "1|1", isTold(newsID)+"|"+isTold(nextID))

	goneNewsID, laterID := s.lockNotifyingNews(t, "Weg News selbst"), s.lockNotifyingNews(t, "Weg News selbst danach")
	s.check(t, "News gerade gelöscht: Lauf ohne Fehler", "ok", s.duringDeletion(t, deleteNewsSQL, goneNewsID, core.runSide()))
	s.check(t, "… keine Nachricht dazu, die nächste News wird angekündigt", "0|1", isTold(goneNewsID)+"|"+isTold(laterID))
	s.exec(t, "DELETE FROM news WHERE id = ANY($1)", []int64{newsID, nextID, laterID})
	s.exec(t, deleteUserSQL, staying)
}

// ---------- Tickets und Zahlungen ----------

// lockSupportMember legt ein Konto an, das Tickets bearbeiten darf und neue Tickets per E-Mail gemeldet bekommt.
func (s *suite) lockSupportMember(t *testing.T, nickname string) int64 {
	t.Helper()
	userID := s.lockUser(t, nickname)
	roleID := s.lockID(t, "INSERT INTO roles (name) VALUES ('Support ' || $1) RETURNING id", nickname)
	s.exec(t, "INSERT INTO role_permissions (role_id, permission) SELECT $1, unnest(ARRAY['management.access', 'support.manage'])", roleID)
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", userID, roleID)
	s.exec(t, "INSERT INTO notification_preferences (user_id, topic, channel, is_enabled) VALUES ($1, 'support_team', 'email', true)", userID)
	return userID
}

// lockTicket legt ein Ticket mit seinem ersten Beitrag an.
func (s *suite) lockTicket(t *testing.T, author int64, subject string) (ticketID, postID int64) {
	t.Helper()
	ticketID = s.lockID(t, "INSERT INTO support_tickets (author_user_id, subject) VALUES ($1, $2) RETURNING id", author, subject)
	return ticketID, s.lockID(t, "INSERT INTO support_ticket_posts (ticket_id, author_user_id, body) VALUES ($1, $2, 'Frage') RETURNING id", ticketID, author)
}

// quietSide ist eine Meldung, deren Fehler nur im Log steht: Das Ergebnis nennt, ob sie eine Warnung geschrieben hat.
func quietSide(name string, report func(ctx context.Context)) lockSide {
	return lockSide{name, func(ctx context.Context) string {
		logStart := len(appLog.String())
		report(ctx)
		return "Warnung " + has(appLog.String()[logStart:], "level=WARN")
	}}
}

// testDeletedAtTicket löscht beim Melden eines neuen Tickets ein Mitglied des Support-Teams und das Ticket.
func (s *suite) testDeletedAtTicket(t *testing.T, core notificationCore) {
	author, gone, staying := s.lockUser(t, "WegTicketAutor"), s.lockSupportMember(t, "WegTicket0"), s.lockSupportMember(t, "WegTicket1")
	isTold := func(ticketID int64) string {
		return s.queryText(t, "SELECT count(*) FROM notification_messages WHERE ticket_id = $1 AND recipient_user_id = $2", ticketID, staying)
	}
	reportTicket := func(ticketID, postID int64) lockSide {
		return quietSide("Neues Ticket melden", func(ctx context.Context) {
			core.service.QueueTicketMessages(ctx, support.TicketChange{Kind: support.ChangeCreated, ActorUserID: author,
				Ticket: support.Ticket{ID: ticketID, AuthorUserID: author}, Post: &support.Post{ID: postID}})
		})
	}
	ticketID, postID := s.lockTicket(t, author, "Weg Ticket")
	s.check(t, "Neues Ticket, ein Mitglied des Teams gerade gelöscht: ohne Warnung", "Warnung 0", s.duringDeletion(t, deleteUserSQL, gone, reportTicket(ticketID, postID)))
	s.check(t, "… das andere bekommt seine Nachricht", "1", isTold(ticketID))

	ticketID, postID = s.lockTicket(t, author, "Weg Ticket selbst")
	s.check(t, "Neues Ticket selbst gerade gelöscht: ohne Warnung", "Warnung 0",
		s.duringDeletion(t, "DELETE FROM support_tickets WHERE id = $1", ticketID, reportTicket(ticketID, postID)))
	s.check(t, "… keine Nachricht dazu", "0", isTold(ticketID))
	s.exec(t, "DELETE FROM users WHERE id = ANY($1)", []int64{author, staying})
}

// testDeletedAtPayment löscht beim Melden einer Zahlung den Zahler und das Event; der Zahler hat auch für jemanden bezahlt.
func (s *suite) testDeletedAtPayment(t *testing.T, core notificationCore) {
	payer, guest := s.lockUser(t, "WegZahler"), s.lockUser(t, "WegGast")
	reportPayment := func(name, order string) (eventID int64, side lockSide) {
		eventID = s.lockEvent(t, name, "paid", payer, guest)
		paymentID := s.lockID(t, `INSERT INTO event_payments (event_id, payer_user_id, amount_cents, is_sandbox, status, paypal_order_id, paypal_capture_id, completed_at)
			VALUES ($1, $2, 4000, true, 'completed', $3, $3, now()) RETURNING id`, eventID, payer, order)
		s.exec(t, "INSERT INTO event_payment_shares (payment_id, event_id, user_id, amount_cents, status) SELECT $1, $2, unnest($3::bigint[]), 2000, 'completed'",
			paymentID, eventID, []int64{payer, guest})
		return eventID, quietSide("Zahlung melden", func(ctx context.Context) {
			core.service.QueueEventPayment(ctx, payments.PaymentChange{Kind: payments.ChangeCompleted, EventID: eventID, PaymentID: paymentID, PayerUserID: payer})
		})
	}
	eventID, side := reportPayment("Weg Zahlung Event", "WEGORDER1")
	s.check(t, "Zahlung, das Event gerade gelöscht: ohne Warnung", "Warnung 0", s.duringDeletion(t, `WITH locked AS (SELECT id FROM event_payments WHERE event_id = $1 FOR UPDATE)
		DELETE FROM events WHERE id = $1 AND EXISTS (SELECT 1 FROM locked)`, eventID, side))
	s.check(t, "… keine Nachricht dazu", "-", s.recipientsOf(t, "event_payment_received", "event_id", eventID))

	eventID, side = reportPayment("Weg Zahlung Konto", "WEGORDER2")
	s.check(t, "Zahlung, der Zahler gerade gelöscht: ohne Warnung", "Warnung 0", s.duringDeletion(t, deleteUserSQL, payer, side))
	s.check(t, "… wer bezahlt wurde, bekommt seine Nachricht", "WegGast", s.recipientsOf(t, "event_payment_received", "event_id", eventID))
	s.exec(t, deleteEventSQL, eventID)
	s.exec(t, deleteUserSQL, guest)
}

// testDeletedNewAssignee weist ein Ticket jemandem zu, dessen Konto beim Versand der wartenden Antwort gerade gelöscht wird.
// Die Antwort ist dann überholt; die Nachrichten dahinter gehen im selben Lauf hinaus.
func (s *suite) testDeletedNewAssignee(t *testing.T, core notificationCore) {
	author, former, gone := s.lockUser(t, "WegZuweisAutor"), s.lockSupportMember(t, "WegZuweis0"), s.lockSupportMember(t, "WegZuweis1")
	ticketID, postID := s.lockTicket(t, author, "Weg Zuweisung")
	s.exec(t, "UPDATE support_tickets SET assignee_user_id = $2 WHERE id = $1", ticketID, gone)
	queue := func(kind string, recipient int64) int64 {
		return s.lockID(t, `INSERT INTO notification_messages (channel, kind, recipient_user_id, ticket_id, ticket_post_id, expires_at)
			VALUES ('email', $1, $2, $3, $4, now() + interval '1 hour') RETURNING id`, kind, recipient, ticketID, postID)
	}
	replyID, staffReplyID := queue("ticket_user_reply", former), queue("ticket_staff_reply", author)
	s.check(t, "Antwort an neu Zugewiesenen, dessen Konto gerade gelöscht wird: Lauf ohne Fehler", "ok", s.duringDeletion(t, deleteUserSQL, gone, core.runSide()))
	s.check(t, "… die Antwort ist überholt, die nächste Nachricht geht hinaus", "outdated|true", s.queryText(t,
		`SELECT (SELECT dropped_reason FROM notification_messages WHERE id = $1) || '|' || (SELECT (sent_at IS NOT NULL)::text FROM notification_messages WHERE id = $2)`,
		replyID, staffReplyID))
	s.exec(t, "DELETE FROM users WHERE id = ANY($1)", []int64{author, former})
}

// ---------- Baseline ----------

// testDeletedAtBaseline löscht, was ein Lauf gerade als angekündigt vermerkt. Das nächste Turnier, Event und die nächste News
// gelten trotzdem als angekündigt. Ein Lauf wendet nur eine Baseline an, die direkt in der Datenbank steht (Beispieldaten,
// Update); beim Einschalten eines Kanals tut das MoveBaseline gleich selbst.
func (s *suite) testDeletedAtBaseline(t *testing.T, core notificationCore) {
	locationID, planID := s.createSeatingPlanInSQL(t, "Weg Halle 2", "Weg Plan 2", seatHallCells, seatHallGroups, 5)
	player, opponent := s.teamChangeAccount(t, "WegBasis1"), s.teamChangeAccount(t, "WegBasis2")
	eventID := s.lockEvent(t, "Weg Baseline", "paid", player, opponent)
	for _, deletion := range []struct {
		name, sql string
		create    func(title string) int64
	}{
		{"Turnier", deleteTournamentSQL, func(title string) int64 {
			return s.lockStartedDuel(t, eventID, title, false, player, opponent).tournamentID
		}},
		{"Platzwahl", deleteEventSQL, func(title string) int64 { return s.lockOpenSelection(t, title, planID, player) }},
		{"News", deleteNewsSQL, func(title string) int64 { return s.lockNotifyingNews(t, title) }},
	} {
		goneID, stayingID := deletion.create("Weg Baseline "+deletion.name), deletion.create("Weg Baseline danach "+deletion.name)
		s.exec(t, "UPDATE notification_settings SET enabled_at = now() WHERE id = 1")
		s.check(t, "Baseline, "+deletion.name+" gerade gelöscht: Lauf ohne Fehler", "ok", s.duringDeletion(t, deletion.sql, goneID, core.runSide()))
		s.check(t, "… sie gilt danach, das Verbliebene ist vermerkt und erzeugt keine Nachricht", "true|1|0", s.queryText(t, `
			SELECT (SELECT (baseline_applied_at = enabled_at)::text FROM notification_settings) || '|' ||
				((SELECT count(*) FROM notification_tournament_announcements WHERE $1 = 'Turnier' AND tournament_id = $2)
				+ (SELECT count(*) FROM notification_seat_selection_announcements WHERE $1 = 'Platzwahl' AND event_id = $2)
				+ (SELECT count(*) FROM notification_news_announcements WHERE $1 = 'News' AND news_id = $2)) || '|' ||
				(SELECT count(*) FROM notification_messages WHERE recipient_user_id IN ($3, $4))`, deletion.name, stayingID, player, opponent))
		s.exec(t, deletion.sql, stayingID)
	}
	s.exec(t, deleteEventSQL, eventID)
	s.exec(t, "DELETE FROM locations WHERE id = $1::bigint", locationID)
}

// testBaselineMovedDuringRun verschiebt den Einschaltzeitpunkt, während ein Lauf den vorigen gerade anwendet: Dann darf er
// das laufende Turnier nicht ankündigen, der nächste vermerkt es nur.
func (s *suite) testBaselineMovedDuringRun(t *testing.T, core notificationCore) {
	player, opponent := s.teamChangeAccount(t, "WegWechsel1"), s.teamChangeAccount(t, "WegWechsel2")
	eventID := s.lockEvent(t, "Weg Wechsel", "paid", player, opponent)
	duel := s.lockStartedDuel(t, eventID, "Weg Wechsel", false, player, opponent)
	messageCount := func() string {
		return s.queryText(t, "SELECT count(*) FROM notification_messages WHERE tournament_id = $1", duel.tournamentID)
	}
	s.exec(t, "UPDATE notification_settings SET enabled_at = now() WHERE id = 1")
	s.check(t, "Kanal während des Laufs eingeschaltet: Lauf ohne Fehler, keine Nachricht", "ok|0",
		s.duringChange(t, "UPDATE notification_settings SET enabled_at = now() + interval '1 second' WHERE id = $1", 1, core.runSide())+"|"+messageCount())
	core.run(t)
	s.check(t, "… auch der nächste Lauf vermerkt es nur", "0|1", messageCount()+"|"+
		s.queryText(t, "SELECT count(*) FROM notification_tournament_announcements WHERE tournament_id = $1", duel.tournamentID))
	s.exec(t, deleteEventSQL, eventID)
}

// ---------- Aufgelöste Teams ----------

// testMessagesOutliveTeam löst ein Team auf, während Nachrichten dazu warten: Wer vorher entfernt wurde, erfährt es trotzdem,
// alles andere ist ohne das Team überholt.
func (s *suite) testMessagesOutliveTeam(t *testing.T, core notificationCore) {
	captain, removed := s.teamChangeAccount(t, "WegTeam1"), s.teamChangeAccount(t, "WegTeam2")
	eventID := s.lockEvent(t, "Weg Team", "paid", captain, removed)
	tournamentID := s.lockTournament(t, eventID, "Weg Team Turnier", 2)
	teamID := s.lockTeam(t, tournamentID, "Kurzlebig", captain)
	report := func(kind tournaments.TeamChangeKind, teamName string, userID int64) {
		s.queueTeamChange(t, core.service, tournaments.TeamChange{Kind: kind, TournamentID: tournamentID, TeamID: teamID, TeamName: teamName,
			AffectedUserIDs: []int64{userID}, ChangedAt: time.Now()})
	}
	// messageStates nennt je Art der Nachrichten an ein Konto Stand, Teamname und ob sie das Team noch nennt
	messageStates := func(userID int64) string {
		return s.queryText(t, `SELECT string_agg(kind || ' ' || CASE WHEN sent_at IS NOT NULL THEN 'sent' WHEN dropped_reason <> '' THEN dropped_reason ELSE 'waiting' END
				|| ' ' || COALESCE(team_name, '-') || ' ' || (team_id IS NOT NULL)::text, ', ' ORDER BY kind)
			FROM notification_messages WHERE recipient_user_id = $1`, userID)
	}

	// 1. Entfernt und Kapitän geworden, dann ist das Team weg, bevor etwas verschickt ist
	report(tournaments.TeamChangeMemberRemoved, "Kurzlebig", removed)
	report(tournaments.TeamChangeCaptainAssigned, "Kurzlebig", captain)
	s.exec(t, "INSERT INTO notification_messages (channel, kind, recipient_user_id, tournament_id, team_id, expires_at) VALUES ('email', 'tournament_started', $1, $2, $3, now() + interval '1 hour')",
		captain, tournamentID, teamID)
	s.check(t, "Entfernt: Die Zeile nennt Team und Teamname", "tournament_member_removed waiting Kurzlebig true", messageStates(removed))
	s.exec(t, deleteTeamSQL, teamID)
	s.check(t, "… das Team ist weg, die Zeile bleibt mit dem Namen", "tournament_member_removed waiting Kurzlebig false", messageStates(removed))
	core.run(t)
	mails := core.mails.MessagesTo("wegteam2@sperren.example.org")
	mailText := ""
	if len(mails) > 0 {
		mailText = mails[len(mails)-1].Text()
	}
	s.check(t, "… die Mail kommt mit dem Teamnamen an", "tournament_member_removed sent Kurzlebig false|1|1",
		messageStates(removed)+"|"+strconv.Itoa(len(mails))+"|"+has(mailText, "Kurzlebig"))
	s.check(t, "… Neuer Kapitän und Turnierstart sind überholt", "tournament_captain_assigned outdated - false, tournament_started outdated - false", messageStates(captain))
	page := s.adminClient.get(t, "/admin/settings/mail/messages").Body
	s.check(t, "Nachrichten-Seite: Teamname nur, wo es einen gibt", "1|0", has(page, "Weg Team Turnier</a> · Team „Kurzlebig“")+"|"+has(page, "Team „“"))
	s.exec(t, "DELETE FROM notification_messages WHERE tournament_id = $1", tournamentID)

	// 2. Das Team ist schon beim Einreihen weg
	teamID = s.lockTeam(t, tournamentID, "Kürzestlebig", captain)
	s.check(t, "Entfernt, das Team beim Einreihen gerade aufgelöst: kein Fehler", "ok", s.duringDeletion(t, deleteTeamSQL, teamID,
		lockSide{"Entfernt melden", func(ctx context.Context) string {
			return outcomeOf(core.service.QueueTournamentTeamChange(ctx, tournaments.TeamChange{Kind: tournaments.TeamChangeMemberRemoved, TournamentID: tournamentID,
				TeamID: teamID, TeamName: "Kürzestlebig", AffectedUserIDs: []int64{removed}, ChangedAt: time.Now()}))
		}}))
	s.check(t, "… die Zeile entsteht ohne Team, aber mit dem Namen", "tournament_member_removed waiting Kürzestlebig false", messageStates(removed))

	// 3. Wieder im Team, das es noch gibt: überholt wie bisher
	s.exec(t, "DELETE FROM notification_messages WHERE tournament_id = $1", tournamentID)
	teamID = s.lockTeam(t, tournamentID, "Zurück", captain, removed)
	report(tournaments.TeamChangeMemberRemoved, "Zurück", removed)
	core.run(t)
	s.check(t, "Entfernt und wieder beigetreten: überholt", "tournament_member_removed outdated Zurück true", messageStates(removed))
	s.exec(t, deleteEventSQL, eventID)
	s.exec(t, "DELETE FROM users WHERE id = ANY($1)", []int64{captain, removed})
}

// ---------- Kanal einschalten ----------

// testDueBeforeSwitchingOn schaltet einen Kanal ein, während eine News, eine Platzwahl und ein Turnierstart gerade fällig
// geworden sind: Die schon aktiven Kanäle bekommen sie noch, der nächste Lauf vermerkt sie nicht bloß.
func (s *suite) testDueBeforeSwitchingOn(t *testing.T, core notificationCore) {
	core.run(t)
	locationID, planID := s.createSeatingPlanInSQL(t, "Weg Halle 3", "Weg Plan 3", seatHallCells, seatHallGroups, 5)
	player, opponent := s.teamChangeAccount(t, "WegEin1"), s.teamChangeAccount(t, "WegEin2")
	s.lockPushDevice(t, player)
	eventID := s.lockOpenSelection(t, "Weg Einschalten", planID, player)
	duel, newsID := s.lockStartedDuel(t, eventID, "Weg Einschalten", false, player, opponent), s.lockNotifyingNews(t, "Weg Einschalten")
	messageKinds := func() string {
		return s.queryText(t, `SELECT string_agg(DISTINCT kind, ',' ORDER BY kind) FROM notification_messages
			WHERE recipient_user_id = $1 AND (event_id = $2 OR tournament_id = $3 OR news_id = $4)`, player, eventID, duel.tournamentID, newsID)
	}
	const wantKinds = "event_seat_selection_opened,news_published,tournament_started"
	if err := core.service.MoveBaseline(context.Background(), time.Now()); err != nil {
		t.Errorf("FAIL [%s] einschaltzeitpunkt verschieben: %v", s.section, err)
	}
	s.check(t, "Kanal eingeschaltet: Turnierstart, Platzwahl und News sind für die aktiven eingereiht", wantKinds, messageKinds())
	core.run(t)
	s.check(t, "… und werden im nächsten Lauf versendet", "0", s.queryText(t,
		"SELECT count(*) FROM notification_messages WHERE recipient_user_id = $1 AND sent_at IS NULL", player))
	s.exec(t, deleteEventSQL, eventID)
	s.exec(t, deleteNewsSQL, newsID)
	s.exec(t, "DELETE FROM users WHERE id = ANY($1)", []int64{player, opponent})
	s.exec(t, "DELETE FROM locations WHERE id = $1::bigint", locationID)
}

// testDueAfterSwitchingOn schaltet Push ein, während nur E-Mail aktiv ist: Was zwischen dem Einschalten und dem nächsten Lauf
// beginnt, bekommen beide Kanäle. Was vorher schon lief, bekommt nur der aktive, für den neuen gibt es keine Flut. Scheitert
// das Einschalten, bleibt alles beim Alten.
func (s *suite) testDueAfterSwitchingOn(t *testing.T, core notificationCore) {
	core.run(t)
	locationID, planID := s.createSeatingPlanInSQL(t, "Weg Halle 4", "Weg Plan 4", seatHallCells, seatHallGroups, 5)
	player, opponent := s.teamChangeAccount(t, "WegNach1"), s.teamChangeAccount(t, "WegNach2")
	s.lockPushDevice(t, player)
	switching := notificationCore{service: s.lockMailNotificationsAt(t, core.mails.Host(), core.mails.Port())}
	// begin öffnet eine Platzwahl, startet ein Turnier und veröffentlicht eine News
	begin := func(name string) (told func() string, newsID int64) {
		eventID := s.lockOpenSelection(t, name, planID, player)
		duel, newsID := s.lockStartedDuel(t, eventID, name, false, player, opponent), s.lockNotifyingNews(t, name)
		t.Cleanup(func() {
			s.exec(t, deleteEventSQL, eventID)
			s.exec(t, deleteNewsSQL, newsID)
		})
		return func() string {
			return s.queryText(t, `SELECT COALESCE(string_agg(kind || '/' || channel, ' ' ORDER BY kind, channel), '-') FROM notification_messages
				WHERE recipient_user_id = $1 AND (event_id = $2 OR tournament_id = $3 OR news_id = $4)`, player, eventID, duel.tournamentID, newsID)
		}, newsID
	}
	const onlyMail = "event_seat_selection_opened/email tournament_started/email"
	const bothChannels = "event_seat_selection_opened/email event_seat_selection_opened/push news_published/push tournament_started/email tournament_started/push"

	// 1. Das Einschalten scheitert mittendrin: Eine News, die nur das Vermerken braucht, ist gehalten
	runningBefore, heldNewsID := begin("Weg vorher")
	holding, err := s.db.Begin(t.Context())
	if err != nil {
		t.Fatalf("transaktion beginnen: %v", err)
	}
	if _, err := holding.Exec(t.Context(), "SELECT 1 FROM news WHERE id = $1 FOR UPDATE", heldNewsID); err != nil {
		t.Fatalf("news halten: %v", err)
	}
	baselineState := func() string {
		return s.queryText(t, "SELECT enabled_at::text || '|' || baseline_applied_at::text FROM notification_settings WHERE id = 1")
	}
	stateBefore := baselineState()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	s.check(t, "Einschalten scheitert: Fehler, der Zeitpunkt bleibt", "timeout: context deadline exceeded|"+stateBefore,
		outcomeOf(switching.service.MoveBaseline(ctx, time.Now()))+"|"+baselineState())
	if err := holding.Rollback(t.Context()); err != nil {
		t.Fatalf("news freigeben: %v", err)
	}
	afterFailure, _ := begin("Weg nach dem Fehler")
	switching.run(t)
	s.check(t, "… der aktive Kanal bekommt alles genau einmal", onlyMail+"\n"+onlyMail, runningBefore()+"\n"+afterFailure())

	// 2. Es gelingt: Danach ist auch Push an. Während das Vermerken wartet, wird noch eine News öffentlich – nach dem
	//    Nachholen, sie darf also nicht als angekündigt gelten. Gehalten ist die Einstellungszeile, die das Vermerken zuerst
	//    sperrt: Wartete es erst auf eine News, sähe auch eine Auswahl an dieser Stelle die neue nicht mehr
	s.check(t, "Einschalten, während eine News öffentlich wird: ohne Fehler", "ok", s.duringChange(t, `
		WITH held AS (SELECT id FROM notification_settings WHERE id = $1 FOR UPDATE)
		INSERT INTO news (title, body, author_name, notifies_on_publish, published_at)
		SELECT 'Weg dazwischen', 'Text', 'Redaktion', true, now() - interval '1 minute' FROM held`, 1,
		lockSide{"Einschalten", func(ctx context.Context) string { return outcomeOf(switching.service.MoveBaseline(ctx, time.Now())) }}))
	newsBetweenID := s.lockID(t, "SELECT id FROM news WHERE title = 'Weg dazwischen'")
	switching.service.UseWebPush(core.push)
	afterSwitch, _ := begin("Weg nachher")
	switching.run(t)
	switching.run(t)
	s.check(t, "Nach dem Einschalten begonnen, vor dem nächsten Lauf: beide Kanäle bekommen es", bothChannels, afterSwitch())
	s.check(t, "… ebenso die News, die während des Einschaltens öffentlich wurde", "news_published/push",
		s.queryText(t, `SELECT COALESCE(string_agg(kind || '/' || channel, ' '), '-') FROM notification_messages
			WHERE recipient_user_id = $1 AND news_id = $2`, player, newsBetweenID))
	s.check(t, "… vorher Laufendes bekommt der neue Kanal nicht", onlyMail+"\n"+onlyMail, runningBefore()+"\n"+afterFailure())
	s.exec(t, "DELETE FROM users WHERE id = ANY($1)", []int64{player, opponent})
	s.exec(t, deleteNewsSQL, newsBetweenID)
	s.exec(t, "UPDATE events SET seating_plan_id = NULL, location_id = NULL WHERE seating_plan_id = $1::bigint", planID)
	s.exec(t, "DELETE FROM locations WHERE id = $1::bigint", locationID)
}

// ---------- Schalter ----------

// testDeletedWhileSavingSwitches löscht ein Konto, während es seine Schalter auf „Mein Konto“ speichert.
func (s *suite) testDeletedWhileSavingSwitches(t *testing.T) {
	member, _ := s.registerLocally(t, "WegSchalter", "wegschalter@example.org")
	memberID := s.lockID(t, "SELECT id FROM users WHERE nickname = 'WegSchalter'")
	saved := s.duringDeletion(t, deleteUserSQL, memberID, lockSide{"Schalter speichern", func(context.Context) string {
		answer := member.postHTMX(t, "/account/notifications", formValues("is_enabled_events_push", "on"))
		return answer.code() + "|" + strings.TrimSpace(answer.Body)
	}})
	s.check(t, "Schalter speichern, Konto gerade gelöscht: Konto nicht gefunden", "404|"+web.ErrAccountNotFound.Message, saved)
}
