//go:build e2e

package e2e

// Bereich „E-Mail-Benachrichtigungen“: der Kanal E-Mail des Benachrichtigungs-Kerns gegen einen
// Fake-SMTP-Server im Prozess. Mein Konto (Spalte E-Mail nur bei aktivem Mailserver, Bestätigungsmail
// beim Einschalten), Event-Anmeldung (selbst und durch die Orga, keine Mail bei Statuswechsel),
// Turnierstart und nächstes Spiel, Support (Zuweisung, Antworten, neue Tickets ans Support-Team ohne
// Autor, interne Notizen nie), Standardwerte, nur bestätigte Adressen, Schalter aus, XSS im HTML-Teil,
// vorübergehender Fehler (Wiederholung) und 5xx (verworfen), Admin → E-Mail → Nachrichten mit
// Rechteprüfung, und Keycloak: Konten mit Bestätigungspflicht bleiben dort gesperrt, bis die Adresse
// bestätigt ist. Nie ein echter Mailserver und nie ein echtes Keycloak.

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/keycloak/keycloaktest"
	"respawn/internal/mail/mailtest"
)

// notifyPublicURL ist die öffentliche Adresse in diesem Bereich; alle Links in den Mails beginnen damit.
const notifyPublicURL = "https://lan-mail-e2e.example.org"

// testEmailNotifications prüft die Benachrichtigungen per E-Mail.
func (s *suite) testEmailNotifications(t *testing.T) {
	admin, orga, anonymous := s.adminClient, s.orgaClient, s.anonymous
	if admin == nil || orga == nil || anonymous == nil || s.orgaRoleID == "" {
		t.Fatalf("sitzungen fehlen – vorige bereiche fehlgeschlagen")
	}
	ctx := context.Background()
	run := func() { s.application.RunNotificationTasks(ctx, s.appLogger) }

	fake, err := mailtest.NewServer(mailtest.Options{})
	if err != nil {
		t.Fatalf("fake-smtp starten: %v", err)
	}
	defer fake.Close()
	mailForm := func(isEnabled, requiresConfirmation bool) url.Values {
		form := formValues("host", fake.Host(), "port", strconv.Itoa(fake.Port()), "encryption", "none",
			"from_address", "respawn@respawn.test", "from_name", "Respawn E2E")
		if isEnabled {
			form.Set("is_enabled", "on")
		}
		if requiresConfirmation {
			form.Set("requires_confirmed_addresses", "on")
		}
		return form
	}
	mailCount := func(email string) int { return len(fake.MessagesTo(email)) }
	// lastMail liefert die neueste Mail an email (leer, wenn keine da ist)
	lastMail := func(email string) mailtest.Message {
		received := fake.MessagesTo(email)
		if len(received) == 0 {
			return mailtest.Message{}
		}
		return received[len(received)-1]
	}
	// stateOf liefert den Stand der neuesten E-Mail-Zeile einer Art an ein Konto
	stateOf := func(kind, userID string) string {
		return s.queryText(t, `SELECT CASE WHEN sent_at IS NOT NULL THEN 'sent' WHEN dropped_reason<>'' THEN dropped_reason ELSE 'waiting' END
			FROM notification_messages WHERE channel='email' AND kind=$1 AND recipient_user_id=$2 ORDER BY id DESC LIMIT 1`, kind, userID)
	}
	emailRows := func() string {
		return s.queryText(t, "SELECT count(*) FROM notification_messages WHERE channel='email'")
	}
	// account ist ein Konto des Bereichs mit Sitzung, ID und Adresse
	type account struct {
		client *client
		userID string
		email  string
	}
	newAccount := func(nickname, email string, isConfirmed bool) account {
		member, _ := s.registerLocally(t, nickname, email)
		userID := s.queryText(t, "SELECT id FROM users WHERE email=$1", email)
		requireID(t, nickname, userID)
		if isConfirmed {
			s.exec(t, "UPDATE users SET email_confirmed_at = now() WHERE id=$1", userID)
		}
		return account{client: member, userID: userID, email: email}
	}
	// setPreferences speichert die Schalter eines Kontos (nicht genannte Zellen sind aus)
	setPreferences := func(member account, fieldNames ...string) response {
		form := url.Values{}
		for _, fieldName := range fieldNames {
			form.Set(fieldName, "on")
		}
		return member.client.postHTMX(t, "/account/notifications", form)
	}
	// checkMail prüft eine Mail: Betreff, Text und HTML enthalten das Erwartete, der Link steht absolut in beiden Teilen
	checkMail := func(name string, message mailtest.Message, subject, text, link string) {
		s.check(t, name+": Betreff, Text, HTML, absoluter Link in Text und HTML", "1|1|1|1|1", strings.Join([]string{
			has(message.Header("Subject"), subject), has(message.Text(), text), boolText(message.HTML() != ""),
			has(message.Text(), notifyPublicURL+link), has(message.HTML(), `href="`+notifyPublicURL+link+`"`)}, "|"))
	}

	// ---------- Konten ----------
	player := newAccount("EnbSpieler", "enb-spieler@example.org", true)
	opponent := newAccount("EnbGegner", "enb-gegner@example.org", true)
	unconfirmed := newAccount("EnbOffen", "enb-offen@example.org", false)
	muted := newAccount("EnbStumm", "enb-stumm@example.org", true)
	author := newAccount("EnbAutor", "enb-autor@example.org", true)
	staffOn := newAccount("EnbTeamAn", "enb-team-an@example.org", true)
	staffDefault := newAccount("EnbTeamStandard", "enb-team-standard@example.org", true)
	staffUnconfirmed := newAccount("EnbTeamOffen", "enb-team-offen@example.org", false)
	for _, staff := range []account{staffOn, staffDefault, staffUnconfirmed} {
		s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", staff.userID, s.orgaRoleID)
	}

	// ---------- Mailserver aus: kein Block, keine Zeilen ----------
	s.check(t, "Mailserver und Discord aus", "false|false",
		s.queryText(t, "SELECT is_enabled::text FROM mail_settings WHERE id=1")+"|"+s.queryText(t, "SELECT is_enabled::text FROM discord_settings WHERE id=1"))
	withoutNotifications := player.client.get(t, "/account").Body
	s.check(t, "Mein Konto ohne Benachrichtigungen", "0", has(withoutNotifications, `id="notifications-form"`))
	s.check(t, "… Farbschema rechts nach Zugangsdaten und Support", "1|1",
		appearsBefore(withoutNotifications, `id="password-form"`, `href="/support">Meine Tickets`)+"|"+
			appearsBefore(withoutNotifications, `href="/support">Meine Tickets`, `id="color-mode-form"`))
	s.check(t, "Speichern ohne Kanal: 404", "404", setPreferences(player, "is_enabled_events_email").code())
	offEventID := s.createEvent(t, "EnbAusLAN", "max_participants=50&min_age=0&max_tournament_tokens=20")
	requireID(t, "offEventID", offEventID)
	player.client.postHTMX(t, "/events/"+offEventID+"/attendance", nil)
	s.check(t, "Anmeldung bei Mailserver aus: nichts eingereiht", "0", emailRows())

	// ---------- Einschalten ----------
	admin.postHTMX(t, "/admin/settings/appearance/public-url", formValues("public_url", notifyPublicURL))
	s.check(t, "Mailserver an", "/admin/settings/mail", admin.postHTMX(t, "/admin/settings/mail", mailForm(true, false)).header("HX-Redirect"))
	run() // Grundlinie

	// ---------- Mein Konto: Spalte E-Mail ----------
	page := player.client.get(t, "/account").Body
	s.check(t, "Mein Konto: Block mit Spalte E-Mail, Discord-Spalte fehlt, Adresse bestätigt", "1|1|0|1", strings.Join([]string{
		has(page, `id="notifications-form"`), has(page, `name="is_enabled_events_email" checked`),
		has(page, `name="is_enabled_support_discord"`), has(page, "Adresse bestätigt")}, "|"))
	s.check(t, "… Zugangsdaten links, rechts Farbschema vor den Benachrichtigungen", "1|1",
		appearsBefore(page, `id="password-form"`, `id="color-mode-form"`)+"|"+
			appearsBefore(page, `id="color-mode-form"`, `id="notifications-form"`))
	s.check(t, "… Standard: Turniere aus, Support an; Neue Tickets nur fürs Team", "1|1|0|1",
		has(page, `name="is_enabled_tournaments_email">`)+"|"+has(page, `name="is_enabled_support_email" checked`)+"|"+
			has(page, `is_enabled_support_team_email`)+"|"+has(staffOn.client.get(t, "/account").Body, `name="is_enabled_support_team_email">`))
	offenPage := unconfirmed.client.get(t, "/account").Body
	s.check(t, "Unbestätigt: „Bestätigung ausstehend“ mit Knopf eines eigenen Formulars (Enter speichert)", "1|1|0",
		has(offenPage, "Bestätigung ausstehend")+"|"+has(offenPage, `form="confirm-email-form">erneut senden`)+"|"+has(offenPage, "formaction="))
	switchedOn := setPreferences(unconfirmed, "is_enabled_tournaments_email", "is_enabled_support_email", "is_enabled_events_email")
	s.check(t, "Unbestätigt schaltet Turniere ein: gespeichert und Bestätigungsmail", "200|1|1|true",
		switchedOn.code()+"|"+has(switchedOn.header("HX-Trigger"), unconfirmed.email)+"|"+strconv.Itoa(mailCount(unconfirmed.email))+"|"+
			s.queryText(t, "SELECT is_enabled::text FROM notification_preferences WHERE user_id=$1 AND topic='tournaments' AND channel='email'", unconfirmed.userID))
	s.check(t, "… Mail für Benachrichtigungen", "1", has(lastMail(unconfirmed.email).Header("Subject"), "Benachrichtigungen"))
	again := setPreferences(unconfirmed, "is_enabled_tournaments_email", "is_enabled_support_email", "is_enabled_events_email")
	s.check(t, "… erneut speichern ohne neuen Schalter: keine zweite Mail", "200|1", again.code()+"|"+strconv.Itoa(mailCount(unconfirmed.email)))
	setPreferences(muted)
	setPreferences(staffOn, "is_enabled_support_email", "is_enabled_support_team_email", "is_enabled_events_email")
	s.exec(t, "INSERT INTO notification_preferences (user_id, topic, channel, is_enabled) VALUES ($1, 'support_team', 'email', true)", staffUnconfirmed.userID)
	s.check(t, "Teilnehmer kann support_team nicht setzen", "0", func() string {
		setPreferences(player, "is_enabled_support_team_email", "is_enabled_support_email", "is_enabled_events_email")
		return s.queryText(t, "SELECT count(*) FROM notification_preferences WHERE user_id=$1 AND topic='support_team'", player.userID)
	}())

	// ---------- Event-Anmeldung ----------
	const eventName = "EnbLAN <script>alert(1)</script>"
	eventID := s.createEvent(t, eventName, "max_participants=50&min_age=0&max_tournament_tokens=20")
	requireID(t, "eventID", eventID)
	locationName := s.queryText(t, "SELECT name FROM locations ORDER BY id LIMIT 1")
	if locationName != "" {
		s.exec(t, "UPDATE events SET location_id = (SELECT id FROM locations ORDER BY id LIMIT 1) WHERE id=$1", eventID)
	}
	attendanceURL := "/events/" + eventID + "/attendance"
	attendeesURL := "/management/events/" + eventID + "/attendees"
	player.client.postHTMX(t, attendanceURL, nil)
	s.check(t, "Selbst angemeldet: Mail eingereiht", "waiting", stateOf("event_registered", player.userID))
	run()
	eventMail := lastMail(player.email)
	checkMail("Event-Anmeldung", eventMail, "Du bist angemeldet für EnbLAN", "Status: angemeldet", "/events/"+eventID)
	s.check(t, "… Zeitraum, Ort", "1|1", has(eventMail.Text(), "10.08.2030")+"|"+boolText(locationName == "" || strings.Contains(eventMail.Text(), locationName)))
	s.check(t, "… Event-Name im HTML maskiert, im Text wie eingegeben", "0|1|1",
		has(eventMail.HTML(), "<script>")+"|"+has(eventMail.HTML(), "EnbLAN &lt;script&gt;")+"|"+has(eventMail.Text(), eventName))
	// Selbst abmelden und wieder anmelden: höchstens eine Anmeldemail je Konto, Event und Tag
	registrationRows := func(userID string) string {
		return s.queryText(t, "SELECT count(*) FROM notification_messages WHERE kind='event_registered' AND recipient_user_id=$1 AND event_id=$2", userID, eventID)
	}
	player.client.deleteHTMX(t, attendanceURL)
	player.client.postHTMX(t, attendanceURL, nil)
	s.check(t, "Abmelden und erneut Anmelden: weiter genau eine Anmeldemail", "1", registrationRows(player.userID))
	// Die Orga meldet immer mit Mail an, auch wenn das Konto am selben Tag schon eine bekam
	player.client.deleteHTMX(t, attendanceURL)
	orga.postHTMX(t, attendeesURL, formValues("user_id", player.userID, "status", "registered"))
	s.check(t, "Anmeldung durch die Orga: zweite Mail eingereiht", "2", registrationRows(player.userID))
	run()
	before := mailCount(player.email)
	player.client.postHTMX(t, attendanceURL, nil)
	orga.postHTMX(t, attendeesURL+"/"+player.userID+"/status", formValues("status", "paid"))
	run()
	s.check(t, "Zweites Anmelden und Statuswechsel: keine Mail", strconv.Itoa(before), strconv.Itoa(mailCount(player.email)))
	orga.postHTMX(t, attendeesURL, formValues("user_id", opponent.userID, "status", "paid"))
	run()
	checkMail("Anmeldung durch die Orga", lastMail(opponent.email), "Du bist angemeldet für", "Status: bezahlt", "/events/"+eventID)
	unconfirmed.client.postHTMX(t, attendanceURL, nil)
	muted.client.postHTMX(t, attendanceURL, nil)
	run()
	s.check(t, "Unbestätigt und Schalter aus: nichts eingereiht, keine Mail", "0|0|0", strings.Join([]string{
		s.queryText(t, "SELECT count(*) FROM notification_messages WHERE channel='email' AND kind='event_registered' AND recipient_user_id IN ($1, $2)",
			unconfirmed.userID, muted.userID),
		strconv.Itoa(mailCount(unconfirmed.email) - 1), strconv.Itoa(mailCount(muted.email))}, "|"))

	// ---------- Platzwahl: geöffnet und Platz durch die Orga geändert ----------
	// Spieler und Gegner sind bezahlt, Unbestätigt und Stumm nur angemeldet
	seatLocationID, seatPlanID := s.createSeatingPlanInSQL(t, "EnbHalle", "EnbReihe", seatHallCells, seatHallGroups, 5)
	s.exec(t, "UPDATE events SET location_id=$1, seating_plan_id=$2 WHERE id=$3", seatLocationID, seatPlanID, eventID)
	seatRows := func(kind, userID string) string {
		return s.queryText(t, `SELECT string_agg(CASE WHEN sent_at IS NOT NULL THEN 'sent' WHEN dropped_reason<>'' THEN dropped_reason ELSE 'waiting' END, ',' ORDER BY id)
			FROM notification_messages WHERE channel='email' AND kind=$1 AND recipient_user_id=$2 AND event_id=$3`, kind, userID, eventID)
	}
	run()
	s.check(t, "Platzwahl noch aus: keine Mail", "|", seatRows("event_seat_selection_opened", player.userID)+"|"+
		seatRows("event_seat_selection_opened", opponent.userID))
	s.exec(t, "UPDATE events SET seat_reservation_opens_at = now() - interval '1 minute' WHERE id=$1", eventID)
	run()
	s.check(t, "Platzwahl geöffnet: Mail an beide Bezahlten, nicht an Angemeldete", "sent|sent||", strings.Join([]string{
		seatRows("event_seat_selection_opened", player.userID), seatRows("event_seat_selection_opened", opponent.userID),
		seatRows("event_seat_selection_opened", unconfirmed.userID), seatRows("event_seat_selection_opened", muted.userID)}, "|"))
	seatLink := "/events/" + eventID + "#event-seats"
	checkMail("Platzwahl geöffnet", lastMail(player.email), "Platzwahl ge", "jetzt die Platzwahl", seatLink)
	run()
	s.check(t, "Zweiter Lauf: nicht noch einmal", "sent", seatRows("event_seat_selection_opened", player.userID))
	opponent.client.postHTMX(t, "/events/"+eventID+"/seat", formValues("seat", "A-01"))
	s.exec(t, "UPDATE events SET seat_reservation_opens_at = now() - interval '30 seconds' WHERE id=$1", eventID)
	run()
	s.check(t, "Platzwahl verschoben: neue Mail nur an Bezahlte ohne Platz", "sent,sent|sent", seatRows("event_seat_selection_opened", player.userID)+"|"+
		seatRows("event_seat_selection_opened", opponent.userID))
	s.check(t, "Eigene Wahl: keine Mail „Platz geändert“", "", seatRows("event_seat_changed", opponent.userID))
	seatsURL := "/management/events/" + eventID + "/seats"
	const seatReason = "Nahe am Eingang <script>x</script>"
	orga.postHTMX(t, seatsURL, formValues("user_id", player.userID, "seat", "A-02", "reason", seatReason))
	run()
	s.check(t, "Orga weist zu: Mail", "sent", seatRows("event_seat_changed", player.userID))
	assignedMail := lastMail(player.email)
	checkMail("Platz zugewiesen", assignedMail, "Dein Platz: A-02", "Du sitzt auf Platz A-02", seatLink)
	s.check(t, "Grund der Orga: Zeile „Grund“ im Text wie eingegeben, im HTML maskiert", "1|1|0", has(assignedMail.Text(), "Grund: "+seatReason)+"|"+
		has(assignedMail.HTML(), "Nahe am Eingang &lt;script&gt;x&lt;/script&gt;")+"|"+has(assignedMail.HTML(), "<script>"))
	s.check(t, "Grund der Orga: nur in der Nachricht, nirgends sonst", "1|0|0", s.queryText(t, `SELECT count(*) FROM notification_messages
		WHERE kind='event_seat_changed' AND channel='email' AND seat_change_reason=$1`, seatReason)+"|"+
		has(orga.get(t, seatsURL).Body, "Nahe am Eingang")+"|"+has(player.client.get(t, "/events/"+eventID).Body, "Nahe am Eingang"))
	orga.postHTMX(t, seatsURL, formValues("user_id", player.userID, "seat", "A-03"))
	orga.deleteHTMX(t, seatsURL+"/"+player.userID)
	run()
	s.check(t, "Umsetzen und Freigeben: nur die letzte Mail geht hinaus", "sent,outdated,sent", seatRows("event_seat_changed", player.userID))
	checkMail("Platz freigegeben", lastMail(player.email), "Platz freigegeben", "deinen Platz beim Event", seatLink)
	s.check(t, "Freigeben und Umsetzen ohne Grund: keine Zeile „Grund“", "0", has(lastMail(player.email).Text(), "Grund"))
	tooLongReason := orga.postHTMX(t, seatsURL, formValues("user_id", player.userID, "seat", "A-03", "reason", strings.Repeat("x", 101)))
	s.check(t, "Grund über 100 Zeichen → 422, nichts zugewiesen, nichts eingereiht", "422|1|0", tooLongReason.code()+"|"+
		has(tooLongReason.Body, "höchstens 100 Zeichen")+"|"+s.queryText(t, `SELECT count(*) FROM event_seats WHERE event_id=$1 AND user_id=$2`, eventID, player.userID))
	orga.postHTMX(t, seatsURL, formValues("user_id", player.userID, "seat", "A-02"))
	run()
	s.check(t, "Zuweisen ohne Grund: Mail ohne Zeile „Grund“", "sent,outdated,sent,sent|0", seatRows("event_seat_changed", player.userID)+"|"+
		has(lastMail(player.email).Text(), "Grund"))
	orga.deleteHTMX(t, seatsURL)
	run()
	s.check(t, "Alle freigeben: Mail an den Gegner", "sent", seatRows("event_seat_changed", opponent.userID))
	s.check(t, "Nachrichten-Seite: Arten der Platz-Mails, Grund der Orga steht dort nicht", "1|1|0", func() string {
		messagesPage := admin.get(t, "/admin/settings/mail/messages").Body
		return has(messagesPage, "Platzwahl geöffnet") + "|" + has(messagesPage, "Platz geändert") + "|" + has(messagesPage, "Nahe am Eingang")
	}())

	// ---------- Platzwahl bei einem Event ohne Eintritt, danach kostet es doch etwas ----------
	// Niemand hat bezahlt. Mail bekommen trotzdem alle Angemeldeten ohne Platz
	freeForm := func(hasEntryFee, entryFee string) url.Values {
		return formValues("name", "EnbFreiLAN", "starts_at", "2030-08-10T18:00", "ends_at", "2030-08-12T14:00", "max_participants", "50",
			"min_age", "0", "max_tournament_tokens", "20", "location_id", seatLocationID, "seating_plan_id", seatPlanID,
			"seat_reservation_opens_at", "2020-01-01T10:00", "has_entry_fee", hasEntryFee, "entry_fee", entryFee)
	}
	orga.postHTMX(t, "/management/events", freeForm("0", ""))
	freeEventID := s.queryText(t, "SELECT id FROM events WHERE name='EnbFreiLAN'")
	requireID(t, "EnbFreiLAN", freeEventID)
	freeSeatRows := func(kind, userID string) string {
		return s.queryText(t, `SELECT string_agg(CASE WHEN sent_at IS NOT NULL THEN 'sent' WHEN dropped_reason<>'' THEN dropped_reason ELSE 'waiting' END, ',' ORDER BY id)
			FROM notification_messages WHERE channel='email' AND kind=$1 AND recipient_user_id=$2 AND event_id=$3`, kind, userID, freeEventID)
	}
	for _, member := range []account{player, opponent} {
		member.client.postHTMX(t, "/events/"+freeEventID+"/attendance", nil)
	}
	opponent.client.postHTMX(t, "/events/"+freeEventID+"/seat", formValues("seat", "A-02"))
	run()
	freeSeatLink := "/events/" + freeEventID + "#event-seats"
	s.check(t, "Freies Event, Platzwahl geöffnet: Mail an Angemeldete ohne Platz, nicht an den mit Platz", "sent|", freeSeatRows("event_seat_selection_opened", player.userID)+"|"+
		freeSeatRows("event_seat_selection_opened", opponent.userID))
	checkMail("Freies Event: Platzwahl geöffnet", lastMail(player.email), "Platzwahl ge", "jetzt die Platzwahl", freeSeatLink)
	playerMailCount := mailCount(player.email)
	s.check(t, "Eintritt eingeführt: gespeichert", "/management/events/"+freeEventID, orga.saveEvent(t, freeEventID, freeForm("1", "25")).header("HX-Redirect"))
	run()
	s.check(t, "… Mail nur an die Person, die ihren Platz verliert", "|sent|0", freeSeatRows("event_seat_changed", player.userID)+"|"+
		freeSeatRows("event_seat_changed", opponent.userID)+"|"+strconv.Itoa(mailCount(player.email)-playerMailCount))
	checkMail("Eintritt eingeführt: Platz freigegeben", lastMail(opponent.email), "Platz freigegeben", "deinen Platz beim Event", freeSeatLink)
	s.check(t, "… mit dem Grund", "1", has(lastMail(opponent.email).Text(), "Grund: Das Event kostet jetzt Eintritt. Einen Platz gibt es mit dem Status „bezahlt“."))
	s.exec(t, "DELETE FROM events WHERE id=$1", freeEventID)

	// ---------- Turniere: Standard aus, eingeschaltet kommt Start und nächstes Spiel ----------
	setPreferences(player, "is_enabled_tournaments_email", "is_enabled_support_email", "is_enabled_events_email")
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=EnbKO&rules=fair&team_size=1&round_minutes=30&format=single_elimination"))
	versionID := s.templateVersionID(t, "EnbKO")
	tournamentID := s.createTournament(t, eventID, versionID, "EnbPokal", "2030-08-11T12:00", "8", "0")
	s.addSoloTeam(t, tournamentID, eventID, player.userID, "0")
	s.addSoloTeam(t, tournamentID, eventID, opponent.userID, "0")
	tournamentLink := "/events/" + eventID + "/tournaments/" + tournamentID
	orga.postHTMX(t, managementTournamentsURL(eventID)+"/"+tournamentID+"/start", nil)
	s.exec(t, "UPDATE tournament_time_slots SET starts_at = now() - interval '1 hour' WHERE tournament_id=$1 AND time_slot=1", tournamentID)
	playerBefore, opponentBefore := mailCount(player.email), mailCount(opponent.email)
	run()
	checkMail("Turnierstart", lastMail(player.email), "EnbPokal hat begonnen", "EnbSpieler gegen EnbGegner", tournamentLink)
	s.check(t, "… Gegner (Standard aus) bekommt nichts", strconv.Itoa(playerBefore+1)+"|"+strconv.Itoa(opponentBefore),
		strconv.Itoa(mailCount(player.email))+"|"+strconv.Itoa(mailCount(opponent.email)))
	// Die Paarung gilt als angekündigt; nach dem Löschen der Ankündigung kommt sie als „nächstes Spiel“
	s.exec(t, "DELETE FROM notification_match_announcements WHERE match_id IN (SELECT id FROM tournament_matches WHERE tournament_id=$1)", tournamentID)
	run()
	checkMail("Nächstes Spiel", lastMail(player.email), "Dein nächstes Spiel in EnbPokal", "EnbSpieler gegen EnbGegner", tournamentLink)

	// ---------- Turniere: Team aufgelöst, Mitglied entfernt, neuer Kapitän ----------
	// Kapitän, drei Mitglieder (eines mit ausgeschaltetem Thema), ein Unbeteiligter im anderen Team
	teamCaptain := newAccount("EnbTeamKapitaen", "enb-tk-kapitaen@example.org", true)
	teamFirst := newAccount("EnbTeamErster", "enb-tk-erster@example.org", true)
	teamQuiet := newAccount("EnbTeamLeise", "enb-tk-leise@example.org", true)
	teamThird := newAccount("EnbTeamDritter", "enb-tk-dritter@example.org", true)
	teamOutsider := newAccount("EnbTeamFremd", "enb-tk-fremd@example.org", true)
	teamAccounts := []account{teamCaptain, teamFirst, teamQuiet, teamThird, teamOutsider}
	for _, teamAccount := range teamAccounts {
		s.addAttendee(t, eventID, teamAccount.userID, "paid")
		setPreferences(teamAccount, "is_enabled_tournaments_email", "is_enabled_support_email", "is_enabled_events_email")
	}
	setPreferences(teamQuiet, "is_enabled_support_email", "is_enabled_events_email") // Thema „Turniere“ per E-Mail aus
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=EnbDuell&rules=fair&team_size=4&round_minutes=30&format=single_elimination"))
	teamTournamentID := s.createTournament(t, eventID, s.templateVersionID(t, "EnbDuell"), "EnbTeamPokal", "2030-08-11T12:00", "8", "0")
	teamTournamentURL := publicTournamentsURL(eventID) + "/" + teamTournamentID
	const teamName = "<script>alert(1)</script>"
	teamCaptain.client.postHTMX(t, teamTournamentURL+"/teams", formValues("name", teamName))
	teamID := s.queryText(t, "SELECT id FROM tournament_teams WHERE tournament_id=$1 AND name=$2", teamTournamentID, teamName)
	requireID(t, "Team", teamID)
	teamURL := teamTournamentURL + "/teams/" + teamID
	teamPassword := s.queryText(t, "SELECT join_password FROM tournament_teams WHERE id=$1", teamID)
	joinTeam := func(member account) {
		member.client.postHTMX(t, teamURL+"/members", formValues("team_password", teamPassword))
	}
	for _, member := range []account{teamFirst, teamQuiet, teamThird} {
		joinTeam(member)
	}
	teamOutsider.client.postHTMX(t, teamTournamentURL+"/teams", formValues("name", "EnbAndere"))
	s.check(t, "Team mit vier Mitgliedern, ein fremdes Team", "4|1", s.queryText(t, "SELECT count(*) FROM tournament_entries WHERE team_id=$1", teamID)+"|"+
		s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE tournament_id=$1 AND name='EnbAndere'", teamTournamentID))
	// teamRows nennt die Stände der E-Mail-Zeilen einer Art an ein Konto, älteste zuerst
	teamRows := func(kind, userID string) string {
		return s.queryText(t, `SELECT string_agg(CASE WHEN sent_at IS NOT NULL THEN 'sent' WHEN dropped_reason<>'' THEN dropped_reason ELSE 'waiting' END, ',' ORDER BY id)
			FROM notification_messages WHERE channel='email' AND kind=$1 AND recipient_user_id=$2 AND tournament_id=$3`, kind, userID, teamTournamentID)
	}
	teamKinds := []string{"tournament_captain_assigned", "tournament_member_removed", "tournament_team_dissolved"}
	// teamRowCount zählt alle drei Arten an ein Konto
	teamRowCount := func(userID string) string {
		return s.queryText(t, "SELECT count(*) FROM notification_messages WHERE channel='email' AND recipient_user_id=$1 AND tournament_id=$2 AND kind = ANY($3)",
			userID, teamTournamentID, teamKinds)
	}
	run()
	s.check(t, "Team gegründet und beigetreten: keine Team-Mails", "0|0|0|0|0", strings.Join([]string{teamRowCount(teamCaptain.userID),
		teamRowCount(teamFirst.userID), teamRowCount(teamQuiet.userID), teamRowCount(teamThird.userID), teamRowCount(teamOutsider.userID)}, "|"))

	// (c) Kapitän übergeben: nur der neue Kapitän bekommt eine Mail
	teamCaptain.client.postHTMX(t, teamURL+"/captain", formValues("user_id", teamFirst.userID))
	s.check(t, "Kapitän übergeben: eine Zeile nur für den neuen Kapitän", "waiting|0|0|0|0", teamRows("tournament_captain_assigned", teamFirst.userID)+"|"+
		teamRowCount(teamCaptain.userID)+"|"+teamRowCount(teamQuiet.userID)+"|"+teamRowCount(teamThird.userID)+"|"+teamRowCount(teamOutsider.userID))
	firstBefore := mailCount(teamFirst.email)
	run()
	captainMail := lastMail(teamFirst.email)
	s.check(t, "Neuer Kapitän: genau eine Mail, Betreff, Text, absoluter Link", "1|1|1|1|1", strings.Join([]string{
		strconv.Itoa(mailCount(teamFirst.email) - firstBefore), has(captainMail.Header("Subject"), "Du bist jetzt Kapitän"),
		has(captainMail.Text(), "siehst das Team-Passwort"), has(captainMail.Text(), notifyPublicURL+"/events/"+eventID+"/tournaments/"+teamTournamentID),
		has(captainMail.HTML(), `href="`+notifyPublicURL+"/events/"+eventID+"/tournaments/"+teamTournamentID+`"`)}, "|"))
	s.check(t, "… Teamname im HTML nur maskiert, im Text wie eingegeben", "0|1|1",
		has(captainMail.HTML(), "<script>")+"|"+has(captainMail.HTML(), "&lt;script&gt;alert(1)&lt;/script&gt;")+"|"+has(captainMail.Text(), teamName))
	s.check(t, "… das Team-Passwort steht nicht in der Mail", "0|0", has(captainMail.Text(), teamPassword)+"|"+has(captainMail.HTML(), teamPassword))
	// Wieder Kapitän-Wechsel nach dem Senden: die gesendete Zeile bleibt „sent“
	s.check(t, "Zustellung: gesendet", "sent", teamRows("tournament_captain_assigned", teamFirst.userID))

	// (b) + (f) Der neue Kapitän entfernt den Dritten; tritt er vor dem Versand wieder bei, ist die Mail überholt
	thirdBefore := mailCount(teamThird.email)
	teamFirst.client.deleteHTMX(t, teamURL+"/members/"+teamThird.userID)
	s.check(t, "Mitglied entfernt: eine Zeile nur für dieses Mitglied", "waiting|0|0|0", teamRows("tournament_member_removed", teamThird.userID)+"|"+
		teamRowCount(teamCaptain.userID)+"|"+teamRowCount(teamQuiet.userID)+"|"+teamRowCount(teamOutsider.userID))
	joinTeam(teamThird)
	run()
	s.check(t, "Vor dem Versand wieder im Team: überholt, keine Mail", "outdated|0", teamRows("tournament_member_removed", teamThird.userID)+"|"+strconv.Itoa(mailCount(teamThird.email)-thirdBefore))
	teamFirst.client.deleteHTMX(t, teamURL+"/members/"+teamThird.userID)
	run()
	removedMail := lastMail(teamThird.email)
	s.check(t, "Erneut entfernt: genau eine weitere Mail mit Betreff und Text", "outdated,sent|1|1|1", teamRows("tournament_member_removed", teamThird.userID)+"|"+
		strconv.Itoa(mailCount(teamThird.email)-thirdBefore)+"|"+has(removedMail.Header("Subject"), "aus dem Team entfernt")+"|"+has(removedMail.Text(), "Deine Tokens sind erstattet"))
	s.check(t, "… Kapitän, Mitglied mit Thema aus und Fremder: nichts", "0|0|0", teamRowCount(teamCaptain.userID)+"|"+teamRowCount(teamQuiet.userID)+"|"+teamRowCount(teamOutsider.userID))

	// Beitreten und entfernen im Wechsel, bevor etwas verschickt ist: Es wartet immer nur die letzte Nachricht
	thirdBefore = mailCount(teamThird.email)
	for range 3 {
		joinTeam(teamThird)
		teamFirst.client.deleteHTMX(t, teamURL+"/members/"+teamThird.userID)
	}
	s.check(t, "Dreimal entfernt ohne Versand dazwischen: eine wartende Zeile", "outdated,sent,outdated,outdated,waiting", teamRows("tournament_member_removed", teamThird.userID))
	run()
	s.check(t, "… und eine Mail", "outdated,sent,outdated,outdated,sent|1", teamRows("tournament_member_removed", teamThird.userID)+"|"+
		strconv.Itoa(mailCount(teamThird.email)-thirdBefore))

	// Vor dem Auflösen prüfen: „Neuer Kapitän“ kennt seinen Teamnamen nur über team_id, und den Verweis leert das
	// Auflösen
	teamMessagesPage := admin.get(t, "/admin/settings/mail/messages").Body
	s.check(t, "Admin → E-Mail → Nachrichten: Arten „Aus Team entfernt“ und „Neuer Kapitän“ mit Teamname maskiert", "1|1|1|0", has(teamMessagesPage, "Aus Team entfernt")+"|"+
		has(teamMessagesPage, "Neuer Kapitän")+"|"+has(teamMessagesPage, "&lt;script&gt;alert(1)&lt;/script&gt;")+"|"+has(teamMessagesPage, "<script>alert"))

	// (a) + (d) Der Kapitän löst das Team auf: alle anderen Mitglieder, nicht der Handelnde, nicht das Mitglied mit Thema aus
	joinTeam(teamThird)
	captainBefore, quietBefore, outsiderBefore := mailCount(teamCaptain.email), mailCount(teamQuiet.email), mailCount(teamOutsider.email)
	thirdBefore = mailCount(teamThird.email)
	firstBefore = mailCount(teamFirst.email)
	teamFirst.client.deleteHTMX(t, teamURL+"/members/"+teamFirst.userID)
	s.check(t, "Aufgelöst: Team weg, Zeilen für die anderen Mitglieder, keine für Handelnden, Thema-aus und Fremden", "0|waiting|waiting||0|0", strings.Join([]string{
		s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE id=$1", teamID),
		teamRows("tournament_team_dissolved", teamCaptain.userID), teamRows("tournament_team_dissolved", teamThird.userID),
		teamRows("tournament_team_dissolved", teamFirst.userID), teamRowCount(teamQuiet.userID), teamRowCount(teamOutsider.userID)}, "|"))
	s.check(t, "… die Zeile überlebt das Team: team_id leer, Teamname gesetzt", "true|"+teamName, s.queryText(t,
		"SELECT (team_id IS NULL)::text || '|' || team_name FROM notification_messages WHERE kind='tournament_team_dissolved' AND recipient_user_id=$1 AND channel='email'", teamCaptain.userID))
	run()
	dissolvedMail := lastMail(teamCaptain.email)
	s.check(t, "Aufgelöst: je genau eine Mail an die beiden, keine an Handelnden, Thema-aus und Fremden", "1|1|0|0|0", strings.Join([]string{
		strconv.Itoa(mailCount(teamCaptain.email) - captainBefore), strconv.Itoa(mailCount(teamThird.email) - thirdBefore),
		strconv.Itoa(mailCount(teamFirst.email) - firstBefore), strconv.Itoa(mailCount(teamQuiet.email) - quietBefore),
		strconv.Itoa(mailCount(teamOutsider.email) - outsiderBefore)}, "|"))
	s.check(t, "… Betreff und Text, Teamname im HTML nur maskiert", "1|1|0|1", strings.Join([]string{
		has(dissolvedMail.Header("Subject"), "Dein Team wurde aufgelöst"), has(dissolvedMail.Text(), "vom Kapitän aufgelöst"),
		has(dissolvedMail.HTML(), "<script>"), has(dissolvedMail.HTML(), "&lt;script&gt;alert(1)&lt;/script&gt;")}, "|"))
	teamMessagesPage = admin.get(t, "/admin/settings/mail/messages").Body
	s.check(t, "Admin → E-Mail → Nachrichten: Art, Teamname maskiert, nichts Rohes", "1|0", has(teamMessagesPage, "Team aufgelöst")+"|"+has(teamMessagesPage, "<script>alert"))
	s.check(t, "Orga (Unbeteiligte) bekam nie eine Team-Mail", "0", s.queryText(t,
		"SELECT count(*) FROM notification_messages WHERE tournament_id=$1 AND kind = ANY($2) AND recipient_user_id NOT IN ($3,$4,$5,$6)",
		teamTournamentID, teamKinds, teamCaptain.userID, teamFirst.userID, teamThird.userID, teamQuiet.userID))

	// ---------- Support ----------
	technikID := s.queryText(t, "SELECT id FROM support_categories WHERE name='Technik & Netzwerk'")
	requireID(t, "technikID", technikID)
	createTicket := func(member account, subject, body string) string {
		t.Helper()
		member.client.postHTMX(t, "/support/new", formValues("subject", subject, "category_id", technikID, "body", body))
		ticketID := s.queryText(t, "SELECT id FROM support_tickets WHERE subject=$1", subject)
		requireID(t, "ticket "+subject, ticketID)
		// Das Anlegen ist je Konto begrenzt (3 Tickets pro Stunde): zurückdatieren.
		s.backdateTicket(t, ticketID)
		return ticketID
	}
	const ticketSubject = "Hilfe <script>alert(2)</script> EnbTicket"
	const hiddenTail = "ENDE-NICHT-IM-AUSZUG"
	longBody := "<b>fett</b> Mein PC startet nicht. " + strings.Repeat("Mehr Text. ", 40) + hiddenTail
	before = mailCount(staffDefault.email)
	ticketID := createTicket(author, ticketSubject, longBody)
	managementTicketURL, ownTicketURL := "/management/support/"+ticketID, "/support/"+ticketID
	run()
	teamMail := lastMail(staffOn.email)
	checkMail("Neues Ticket ans Team", teamMail, "Neues Support-Ticket #"+ticketID, "EnbAutor hat das Support-Ticket", managementTicketURL)
	s.check(t, "… Auszug gekürzt, Betreff und Text im HTML maskiert", "0|1|0|1|0", strings.Join([]string{
		has(teamMail.Text(), hiddenTail), has(teamMail.Text(), "…"), has(teamMail.HTML(), "<script>"),
		has(teamMail.HTML(), "&lt;b&gt;fett&lt;/b&gt;"), has(teamMail.HTML(), "<b>fett")}, "|"))
	s.check(t, "… Team-Standard aus, unbestätigt, Autor: keine Mail, keine Zeile", strconv.Itoa(before)+"|0|0",
		strconv.Itoa(mailCount(staffDefault.email))+"|"+strconv.Itoa(mailCount(staffUnconfirmed.email))+"|"+
			s.queryText(t, "SELECT count(*) FROM notification_messages WHERE kind='support_team_ticket_created' AND recipient_user_id IN ($1, $2, $3)",
				staffDefault.userID, staffUnconfirmed.userID, author.userID))
	before = mailCount(staffOn.email)
	createTicket(staffOn, "Eigenes Ticket EnbTicket", "Selbst geschrieben")
	run()
	s.check(t, "Eigenes Ticket des Teammitglieds: keine Mail an sich selbst", strconv.Itoa(before), strconv.Itoa(mailCount(staffOn.email)))

	staffOn.client.post(t, managementTicketURL+"/assignee", formValues("assignee_user_id", staffDefault.userID))
	run()
	checkMail("Zuweisung", lastMail(staffDefault.email), "wurde dir zugewiesen", "zugewiesen", managementTicketURL)
	author.client.postHTMX(t, ownTicketURL+"/replies", formValues("body", "Antwort des Autors EnbTicket"))
	run()
	checkMail("Antwort des Users", lastMail(staffDefault.email), "Neue Antwort im Support-Ticket #"+ticketID, "„Antwort des Autors EnbTicket“", managementTicketURL)
	staffDefault.client.postHTMX(t, managementTicketURL+"/replies", formValues("body", "Antwort des Teams EnbTicket"))
	run()
	staffReply := lastMail(author.email)
	checkMail("Antwort des Teams", staffReply, "Neue Antwort auf dein Support-Ticket #"+ticketID, "„Antwort des Teams EnbTicket“", ownTicketURL)
	s.check(t, "… an den Autor kein Orga-Link", "0", has(staffReply.Text(), "/admin/"))
	before = mailCount(author.email)
	staffDefault.client.postHTMX(t, managementTicketURL+"/notes", formValues("body", "Geheime Notiz EnbTicket"))
	run()
	s.check(t, "Interne Notiz: keine Mail, in keiner Mail", strconv.Itoa(before)+"|0", strconv.Itoa(mailCount(author.email))+"|"+func() string {
		for _, message := range fake.Messages() {
			if strings.Contains(message.Data, "Geheime Notiz") {
				return "1"
			}
		}
		return "0"
	}())

	// ---------- Beim Senden geprüft: Adresse, Schalter ----------
	recheckEventID := s.createEvent(t, "EnbPruefLAN", "max_participants=50&min_age=0&max_tournament_tokens=20")
	requireID(t, "recheckEventID", recheckEventID)
	player.client.postHTMX(t, "/events/"+recheckEventID+"/attendance", nil)
	s.exec(t, "UPDATE users SET email_confirmed_at = NULL WHERE id=$1", player.userID)
	run()
	s.check(t, "Adresse vor dem Senden unbestätigt: verworfen", "email_unconfirmed", stateOf("event_registered", player.userID))
	s.exec(t, "UPDATE users SET email_confirmed_at = now() WHERE id=$1", player.userID)
	// Ein zweites Event: Abmelden und erneut Anmelden am selben Event bekäme am selben Tag keine zweite Mail
	secondRecheckEventID := s.createEvent(t, "EnbPruefZweiLAN", "max_participants=50&min_age=0&max_tournament_tokens=20")
	requireID(t, "secondRecheckEventID", secondRecheckEventID)
	player.client.postHTMX(t, "/events/"+secondRecheckEventID+"/attendance", nil)
	setPreferences(player, "is_enabled_tournaments_email", "is_enabled_support_email")
	run()
	s.check(t, "Schalter vor dem Senden aus: verworfen", "notifications_off", stateOf("event_registered", player.userID))
	setPreferences(player, "is_enabled_tournaments_email", "is_enabled_support_email", "is_enabled_events_email")

	// ---------- SMTP: vorübergehend → Wiederholung, 5xx → verworfen ----------
	retryEventID := s.createEvent(t, "EnbWiederholungLAN", "max_participants=50&min_age=0&max_tournament_tokens=20")
	requireID(t, "retryEventID", retryEventID)
	fake.DeferRecipient(player.email)
	before = mailCount(player.email)
	player.client.postHTMX(t, "/events/"+retryEventID+"/attendance", nil)
	run()
	s.check(t, "450: wartet mit einem Versuch, Fehler unter Admin → E-Mail", "waiting|1|1|"+strconv.Itoa(before), strings.Join([]string{
		stateOf("event_registered", player.userID),
		s.queryText(t, "SELECT attempt_count FROM notification_messages WHERE channel='email' AND event_id=$1", retryEventID),
		has(admin.get(t, "/admin/settings/mail").Body, "450"), strconv.Itoa(mailCount(player.email))}, "|"))
	fake.AcceptRecipient(player.email)
	s.exec(t, "UPDATE notification_messages SET next_attempt_at = now() WHERE channel='email' AND event_id=$1", retryEventID)
	run()
	s.check(t, "… nächster Versuch: gesendet, letzter Fehler gelöscht", "sent|"+strconv.Itoa(before+1)+"|",
		stateOf("event_registered", player.userID)+"|"+strconv.Itoa(mailCount(player.email))+"|"+s.queryText(t, "SELECT last_error FROM mail_settings WHERE id=1"))
	fake.FailRecipient(opponent.email)
	before = mailCount(opponent.email)
	orga.postHTMX(t, "/management/events/"+retryEventID+"/attendees", formValues("user_id", opponent.userID, "status", "registered"))
	run()
	s.check(t, "550: verworfen als rejected, keine Mail", "rejected|"+strconv.Itoa(before),
		stateOf("event_registered", opponent.userID)+"|"+strconv.Itoa(mailCount(opponent.email)))
	fake.AcceptRecipient(opponent.email)

	// ---------- Mailserver nicht erreichbar: ein Versuch je Lauf, der Rest wartet unberührt ----------
	deadFake, err := mailtest.NewServer(mailtest.Options{})
	if err != nil {
		t.Fatalf("zweiten fake-smtp starten: %v", err)
	}
	deadPort := strconv.Itoa(deadFake.Port())
	deadFake.Close() // niemand hört mehr auf dem Port: Verbindung abgelehnt
	deadForm := mailForm(true, false)
	deadForm.Set("port", deadPort)
	admin.postHTMX(t, "/admin/settings/mail", deadForm)
	downEventID := s.createEvent(t, "EnbAusfallLAN", "max_participants=50&min_age=0&max_tournament_tokens=20")
	requireID(t, "downEventID", downEventID)
	player.client.postHTMX(t, "/events/"+downEventID+"/attendance", nil)
	orga.postHTMX(t, "/management/events/"+downEventID+"/attendees", formValues("user_id", opponent.userID, "status", "registered"))
	downAttempts := func() string {
		return s.queryText(t, `SELECT string_agg(attempt_count::text, ',' ORDER BY attempt_count)
			FROM notification_messages WHERE channel='email' AND event_id=$1 AND sent_at IS NULL AND dropped_reason=''`, downEventID)
	}
	run()
	s.check(t, "Nicht erreichbar: nur ein Versuch, die zweite Mail wartet ohne Versuch", "0,1", downAttempts())
	s.check(t, "… Fehler unter Admin → E-Mail", "1", has(admin.get(t, "/admin/settings/mail").Body, "nicht erreichbar"))
	admin.postHTMX(t, "/admin/settings/mail", mailForm(true, false))
	s.exec(t, "UPDATE notification_messages SET next_attempt_at = now() WHERE channel='email' AND event_id=$1", downEventID)
	run()
	s.check(t, "… wieder erreichbar: beide gesendet", "2", s.queryText(t,
		"SELECT count(*) FROM notification_messages WHERE channel='email' AND event_id=$1 AND sent_at IS NOT NULL", downEventID))

	// ---------- Admin → E-Mail → Nachrichten ----------
	messagesPage := admin.get(t, "/admin/settings/mail/messages")
	s.check(t, "Nachrichten-Seite: Arten, Gründe, Links", "200|1|1|1|1|1|1", strings.Join([]string{
		messagesPage.code(), has(messagesPage.Body, "Event-Anmeldung"), has(messagesPage.Body, "Neues Ticket (Support-Team)"),
		has(messagesPage.Body, "vom Mailserver abgelehnt"), has(messagesPage.Body, "E-Mail-Adresse nicht bestätigt"),
		has(messagesPage.Body, `href="/management/support/`+ticketID+`"`), has(admin.get(t, "/admin/settings/mail").Body, `href="/admin/settings/mail/messages"`)}, "|"))
	s.check(t, "… Betreff maskiert", "0", has(messagesPage.Body, "<script>alert"))
	s.check(t, "… Orga (ohne mail.manage) 403, Teilnehmer 403, anonym zur Anmeldung", "403|403|1",
		orga.get(t, "/admin/settings/mail/messages").code()+"|"+player.client.get(t, "/admin/settings/mail/messages").code()+"|"+
			has(anonymous.get(t, "/admin/settings/mail/messages").redirectURL(), "/login"))

	// ---------- Keycloak: gesperrt bis zur Bestätigung ----------
	s.testEmailNotificationsKeycloak(t, fake, mailForm)

	// ---------- Mailserver einschalten, kurz nachdem ein Turnier begonnen hat ----------
	s.testEmailSwitchedOnAfterTournamentStart(t, eventID, versionID, player.userID, opponent.userID, player.email, mailForm, mailCount)

	// ---------- Mailserver aus: Spalte weg ----------
	admin.postHTMX(t, "/admin/settings/mail", mailForm(false, false))
	s.check(t, "Mailserver aus: kein Block mehr", "0", has(player.client.get(t, "/account").Body, `id="notifications-form"`))
	admin.postHTMX(t, "/admin/settings/appearance/public-url", formValues("public_url", discordPublicURL))
}

// testEmailSwitchedOnAfterTournamentStart prüft die gemeinsame Grundlinie: Discord ist aktiv, ein
// Turnier beginnt, und noch vor dem nächsten Lauf wird der Mailserver eingeschaltet. Der Post im
// Discord-Kanal kommt trotzdem (MoveBaseline reiht ihn vor dem Verschieben ein), per Mail kommt keine
// alte Ankündigung, obwohl der Spieler Turniere per Mail eingeschaltet hat. Danach sind Discord und die
// Discord-Optionen wieder aus; der Mailserver bleibt an.
func (s *suite) testEmailSwitchedOnAfterTournamentStart(t *testing.T, eventID, versionID, playerID, opponentID, playerEmail string,
	mailForm func(isEnabled, requiresConfirmation bool) url.Values, mailCount func(email string) int) {
	admin, orga, discordFake := s.adminClient, s.orgaClient, s.discordFake
	if discordFake == nil {
		t.Fatalf("fake-discord fehlt")
	}
	ctx := context.Background()
	run := func() { s.application.RunNotificationTasks(ctx, s.appLogger) }

	// 1. Mailserver aus, Discord mit Kanal-Post zum Turnierstart an, Grundlinie anwenden
	admin.postHTMX(t, "/admin/settings/mail", mailForm(false, false))
	s.check(t, "Grundlinie: Discord-Kanal und Turnierstart einschalten", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/options", formValues("announcement_channel_id", discordTextChannelID,
			"notifies_tournament_start", "on")).header("HX-Redirect"))
	s.check(t, "Grundlinie: Discord an", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/activation", formValues("is_enabled", "on")).header("HX-Redirect"))
	run()

	// 2. Turnier beginnt, noch kein Lauf; dann Mailserver an
	tournamentID := s.createTournament(t, eventID, versionID, "EnbGrundlinie", "2030-08-11T12:00", "8", "0")
	s.addSoloTeam(t, tournamentID, eventID, playerID, "0")
	s.addSoloTeam(t, tournamentID, eventID, opponentID, "0")
	orga.postHTMX(t, managementTournamentsURL(eventID)+"/"+tournamentID+"/start", nil)
	s.exec(t, "UPDATE tournament_time_slots SET starts_at = now() - interval '1 hour' WHERE tournament_id=$1 AND time_slot=1", tournamentID)
	sentBefore, mailsBefore := len(discordFake.SentMessages()), mailCount(playerEmail)
	s.check(t, "Grundlinie: Mailserver kurz nach dem Start einschalten", "/admin/settings/mail",
		admin.postHTMX(t, "/admin/settings/mail", mailForm(true, false)).header("HX-Redirect"))
	s.check(t, "… Kanal-Post schon beim Einschalten eingereiht, keine Mail-Zeile", "channel_tournament_started/discord",
		s.queryText(t, "SELECT coalesce(string_agg(kind||'/'||channel, ','), '') FROM notification_messages WHERE tournament_id=$1", tournamentID))
	run()

	// 3. Discord bekommt den Post, per Mail kommt nichts
	posts := 0
	for _, message := range discordFake.SentMessages()[sentBefore:] {
		if message.RecipientUserID == "" && message.ChannelID == discordTextChannelID && strings.Contains(message.Content, "EnbGrundlinie") {
			posts++
		}
	}
	s.check(t, "… Discord-Post gesendet, keine Mail an den Spieler", "1|sent|"+strconv.Itoa(mailsBefore), strings.Join([]string{
		strconv.Itoa(posts),
		s.queryText(t, "SELECT CASE WHEN sent_at IS NOT NULL THEN 'sent' ELSE 'not sent' END FROM notification_messages WHERE tournament_id=$1", tournamentID),
		strconv.Itoa(mailCount(playerEmail))}, "|"))
	s.check(t, "… Grundlinie angewendet, keine Mail-Zeile nachgereicht", "true|0",
		s.queryText(t, "SELECT (baseline_applied_at = enabled_at)::text FROM notification_settings WHERE id=1")+"|"+
			s.queryText(t, "SELECT count(*) FROM notification_messages WHERE tournament_id=$1 AND channel='email'", tournamentID))

	// 4. Aufräumen: Discord und seine Optionen aus
	s.check(t, "Aufräumen: Discord aus, Optionen leer", "/admin/settings/discord|/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/activation", url.Values{}).header("HX-Redirect")+"|"+
			admin.postHTMX(t, "/admin/settings/discord/options", url.Values{}).header("HX-Redirect"))
}

// testEmailNotificationsKeycloak prüft gegen einen Fake-Keycloak: Registrierung mit
// Bestätigungspflicht legt den Keycloak-Nutzer gesperrt und unbestätigt an; der Link in der Mail
// und „Als bestätigt markieren“ geben ihn frei. Danach ist Keycloak wieder aus.
func (s *suite) testEmailNotificationsKeycloak(t *testing.T, mailFake *mailtest.Server, mailForm func(isEnabled, requiresConfirmation bool) url.Values) {
	admin, anonymous := s.adminClient, s.anonymous
	fake := keycloaktest.NewServer()
	defer fake.Close()
	fake.SetClient("respawn", "geheim")
	// Der Fake vergibt IDs ab user-0001; frühere Bereiche haben solche Subjects schon verknüpft –
	// Platzhalter schieben die neuen IDs dahinter
	highestSubject := mustAtoi(t, s.queryText(t,
		"SELECT COALESCE(max(substring(keycloak_subject FROM 6)::int), 0) FROM users WHERE keycloak_subject ~ '^user-[0-9]+$'"))
	for i := 0; i <= highestSubject; i++ {
		fake.AddUser(keycloaktest.User{Email: "platzhalter-" + strconv.Itoa(i) + "@keycloak.test"})
	}
	s.saveKeycloakSettings(t, fake, true, false)
	s.check(t, "Bestätigungspflicht an", "/admin/settings/mail", admin.postHTMX(t, "/admin/settings/mail", mailForm(true, true)).header("HX-Redirect"))
	// Aufräumen auch nach einem Abbruch: Keycloak und Pflicht aus
	defer func() {
		s.saveKeycloakSettings(t, fake, false, false)
		admin.postHTMX(t, "/admin/settings/mail", mailForm(true, false))
	}()
	keycloakState := func(email string) string {
		user, isFound := fakeUserByEmail(fake, email)
		if !isFound {
			return "fehlt"
		}
		return boolText(user.IsEnabled) + "|" + boolText(user.IsEmailVerified)
	}

	// Teilnehmer bleiben auch mit Bestätigungspflicht lokal
	const participantEmail = "enb-keycloak-teilnehmer@example.org"
	_, participantRegistered := s.registerLocally(t, "EnbKeycloakTeil", participantEmail)
	s.check(t, "Teilnehmer mit Pflicht: registriert, nicht in Keycloak", "200|fehlt|true|true",
		participantRegistered.code()+"|"+keycloakState(participantEmail)+"|"+s.keycloakAccess(t, participantEmail))
	// Im Rest gehören neue Konten über eine Team-Standardrolle nach Keycloak
	defaultTeamRoleID := s.createTeamRole(t, "EnbStandardTeam", true)
	defer s.deleteRole(t, defaultTeamRoleID)

	// Link in der Mail
	const linkEmail = "enb-keycloak-link@example.org"
	member, registered := s.registerLocally(t, "EnbKeycloakLink", linkEmail)
	s.check(t, "Registrierung mit Pflicht: Seite „Bitte bestätige“", "200|1", registered.code()+"|"+has(registered.Body, "Bitte bestätige"))
	s.check(t, "… Keycloak-Nutzer gesperrt und unbestätigt", "0|0", keycloakState(linkEmail))
	refused := member.post(t, "/login", formValues("email", linkEmail, "password", "respawn123"))
	s.check(t, "… Login: Hinweis auf die Bestätigung statt „gesperrt“", "403|1", refused.code()+"|"+has(refused.Body, "Bitte bestätige zuerst"))
	if len(mailFake.MessagesTo(linkEmail)) == 0 {
		t.Fatalf("keine bestätigungsmail an %s", linkEmail)
	}
	tokens := submatches(mailFake.MessagesTo(linkEmail)[0].Text(), `/account/confirm-email\?token=([A-Za-z0-9_-]+)`)
	if len(tokens) != 1 {
		t.Fatalf("kein bestätigungslink in der mail")
	}
	confirmed := anonymous.post(t, "/account/confirm-email", formValues("token", tokens[0]))
	s.check(t, "Link bestätigt: Keycloak-Nutzer frei und bestätigt", "200|1|1|1", confirmed.code()+"|"+keycloakState(linkEmail)+"|"+
		has(confirmed.Body, "Deine E-Mail-Adresse ist bestätigt"))
	s.check(t, "… Login über Keycloak", "303 /", member.post(t, "/login", formValues("email", linkEmail, "password", "respawn123")).codeAndRedirect())

	// Als bestätigt markieren
	const markEmail = "enb-keycloak-markiert@example.org"
	s.registerLocally(t, "EnbKeycloakMark", markEmail)
	markID := s.queryText(t, "SELECT id FROM users WHERE email=$1", markEmail)
	requireID(t, "markID", markID)
	s.check(t, "Zweite Registrierung: gesperrt in Keycloak", "0|0", keycloakState(markEmail))
	s.check(t, "Admin markiert als bestätigt", "/admin/users/"+markID, s.markEmailConfirmed(t, markID).header("HX-Redirect"))
	s.check(t, "… Keycloak-Nutzer frei und bestätigt", "1|1", keycloakState(markEmail))

	// Keycloak nicht erreichbar: lokal bestätigt, Hinweis
	const downEmail = "enb-keycloak-weg@example.org"
	s.registerLocally(t, "EnbKeycloakWeg", downEmail)
	downID := s.queryText(t, "SELECT id FROM users WHERE email=$1", downEmail)
	requireID(t, "downID", downID)
	fake.SetUnavailable(true)
	s.markEmailConfirmed(t, downID)
	s.check(t, "Keycloak weg: lokal bestätigt, in Keycloak noch gesperrt, Hinweis", "true|0|0|1",
		s.queryText(t, "SELECT (email_confirmed_at IS NOT NULL)::text FROM users WHERE id=$1", downID)+"|"+keycloakState(downEmail)+"|"+
			has(admin.get(t, "/admin/users/"+downID).Body, "Keycloak war nicht erreichbar"))
	fake.SetUnavailable(false)
}
