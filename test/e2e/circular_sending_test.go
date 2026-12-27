//go:build e2e

package e2e

// Bereich „Rundmail-Versand“: Bestätigungsseite, „Jetzt senden“ genau einmal (auch bei zwei
// gleichzeitigen Anfragen), eine Nachricht je Konto über die Warteschlange, die Gründe für Konten
// ohne Mail, der Bericht, das Thema „Rundmails“ unter Mein Konto und Admin → E-Mail → Nachrichten.
// Gegen einen Fake-SMTP-Server im Prozess.

import (
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"respawn/internal/mail/mailtest"
)

// testCircularSending prüft den Versand der Rundmails.
func (s *suite) testCircularSending(t *testing.T) {
	admin, participant, anonymous := s.adminClient, s.gastClient, s.anonymous
	if admin == nil || participant == nil || anonymous == nil {
		t.Fatalf("sitzungen fehlen – vorige bereiche fehlgeschlagen")
	}
	ctx := context.Background()
	run := func() { s.application.RunNotificationTasks(ctx, s.appLogger) }

	fake, err := mailtest.NewServer(mailtest.Options{})
	if err != nil {
		t.Fatalf("fake-smtp starten: %v", err)
	}
	defer fake.Close()
	mailForm := func(isEnabled bool) url.Values {
		form := formValues("host", fake.Host(), "port", strconv.Itoa(fake.Port()), "encryption", "none",
			"from_address", "respawn@respawn.test", "from_name", "Respawn E2E")
		if isEnabled {
			form.Set("is_enabled", "on")
		}
		return form
	}
	setPublicURL := func(publicURL string) {
		admin.postHTMX(t, "/admin/settings/appearance/public-url", formValues("public_url", publicURL))
	}
	admin.postHTMX(t, "/admin/settings/mail", mailForm(true))
	setPublicURL(circularPublicURL)

	writer, _ := s.createAccountWithRole(t, "Versand Verfasser", "VersandVerfasser", "versand-verfasser@example.org",
		"management.access", "circulars.manage")
	sender, _ := s.createAccountWithRole(t, "Versand Absender", "VersandAbsender", "versand-absender@example.org",
		"management.access", "circulars.send")
	operator, operatorID := s.createAccountWithRole(t, "Versand Beides", "VersandBeides", "versand-beides@example.org",
		"management.access", "circulars.manage", "circulars.send")

	// ---------- Empfänger ----------
	account := func(nickname string, isConfirmed bool) (id, email string) {
		email = strings.ToLower(nickname) + "@example.org"
		s.registerPlayer(t, nickname, email)
		id = s.queryText(t, "SELECT id FROM users WHERE email=$1", email)
		requireID(t, nickname, id)
		if isConfirmed {
			s.exec(t, "UPDATE users SET email_confirmed_at = now() WHERE id=$1", id)
		}
		return id, email
	}
	erikID, erikEmail := account("VersandErik", true)     // Gruppe
	finaID, finaEmail := account("VersandFina", true)     // Gruppe und Event (bezahlt)
	gretaID, gretaEmail := account("VersandGreta", false) // Gruppe, Adresse unbestätigt
	hugoID, hugoEmail := account("VersandHugo", true)     // Gruppe, gesperrt
	idaID, idaEmail := account("VersandIda", true)        // Gruppe, Thema abbestellt
	janID, janEmail := account("VersandJan", true)        // nur angemeldet
	kaiID, kaiEmail := account("VersandKai", true)        // bezahlt in einem anderen Event
	groupID := s.queryText(t, "INSERT INTO circular_groups (name) VALUES ('Versandgruppe') RETURNING id")
	requireID(t, "Versandgruppe", groupID)
	for _, userID := range []string{erikID, finaID, gretaID, hugoID, idaID} {
		s.exec(t, "INSERT INTO circular_group_members (group_id, user_id) VALUES ($1, $2)", groupID, userID)
	}
	s.exec(t, "UPDATE users SET is_active=false WHERE id=$1", hugoID)
	createEvent := func(name string) string {
		eventID := s.queryText(t, `INSERT INTO events (name, starts_at, ends_at, max_participants, min_age)
			VALUES ($1, now() + interval '60 days', now() + interval '62 days', 50, 0) RETURNING id`, name)
		requireID(t, name, eventID)
		return eventID
	}
	eventID, otherEventID := createEvent("Versand-Event"), createEvent("Anderes Versand-Event")
	s.addAttendee(t, eventID, finaID, "paid")
	s.addAttendee(t, eventID, janID, "registered")
	s.addAttendee(t, otherEventID, kaiID, "paid")

	// ---------- Mein Konto: Thema „Rundmails“, nur E-Mail ----------
	ida := s.loginPlayer(t, idaEmail)
	accountPage := ida.get(t, "/account")
	s.check(t, "Mein Konto: Thema Rundmails nur per E-Mail", "1|1|0|0",
		has(accountPage.Body, "Rundmails")+"|"+has(accountPage.Body, `name="is_enabled_circulars_email" checked`)+"|"+
			has(accountPage.Body, "is_enabled_circulars_push")+"|"+has(accountPage.Body, "is_enabled_circulars_discord"))
	ida.postHTMX(t, "/account/notifications", formValues())
	s.check(t, "… abbestellt", "f", s.queryText(t,
		"SELECT is_enabled FROM notification_preferences WHERE user_id=$1 AND topic='circulars' AND channel='email'", idaID))

	// ---------- Entwurf mit zwei Quellen ----------
	createCircular := func(subject, body string) string {
		circularID := trailingNumber(operator.postHTMX(t, "/management/circulars", formValues("subject", subject, "body", body)).header("HX-Redirect"))
		requireID(t, subject, circularID)
		return circularID
	}
	circularID := createCircular("Einlass <b>16</b> Uhr", "Hallo!\n\n[Eventseite](/events/"+eventID+")\n\n<script>alert(3)</script>")
	circularPath := "/management/circulars/" + circularID
	sendPath := circularPath + "/send"
	operator.postHTMX(t, circularPath+"/sources", formValues("kind", "group", "group_id", groupID))
	operator.postHTMX(t, circularPath+"/sources", formValues("kind", "event", "event_id", eventID, "statuses", "paid"))
	editCount := func(id string) string { return s.queryText(t, "SELECT edit_count FROM circular_mails WHERE id=$1", id) }
	sendForm := func(id string) url.Values { return formValues("edit_count", editCount(id), "timing", "now") }
	queuedRows := func(id string) string {
		return s.queryText(t, "SELECT count(*) FROM notification_messages WHERE circular_mail_id=$1", id)
	}
	state := func(id string) string {
		return s.queryText(t, `SELECT status || '|' || (SELECT count(*) FROM circular_mail_recipients WHERE circular_mail_id = circular_mails.id)
			|| '|' || (SELECT count(*) FROM notification_messages WHERE circular_mail_id = circular_mails.id)
			FROM circular_mails WHERE id=$1`, id)
	}

	// ---------- Rechte ----------
	s.check(t, "Anonym: Bestätigung und Senden → Login", "1|1",
		has(anonymous.get(t, sendPath).redirectURL(), "/login")+"|"+has(anonymous.post(t, sendPath, sendForm(circularID)).redirectURL(), "/login"))
	s.check(t, "Teilnehmer und reiner Verfasser: verboten", "403|403|403|403",
		participant.get(t, sendPath).code()+"|"+participant.post(t, sendPath, sendForm(circularID)).code()+"|"+
			writer.get(t, sendPath).code()+"|"+writer.post(t, sendPath, sendForm(circularID)).code())
	s.check(t, "„Senden …“ nur mit Senderecht", "1|0|1", has(operator.get(t, circularPath).Body, `href="`+sendPath+`"`)+"|"+
		has(writer.get(t, circularPath).Body, `href="`+sendPath+`"`)+"|"+has(sender.get(t, circularPath).Body, `href="`+sendPath+`"`))

	// ---------- Bestätigungsseite ----------
	compact := func(body string) string { return strings.Join(strings.Fields(body), " ") }
	confirmation := sender.get(t, sendPath)
	text := compact(confirmation.Body)
	s.check(t, "Bestätigung: 5 Konten, 2 erreichbar", "200|1|1|1", confirmation.code()+"|"+
		has(text, "<dt>Konten</dt><dd>5</dd>")+"|"+has(text, "<dt>Erreichbar</dt><dd>2</dd>")+"|"+has(text, "Jetzt an 2 Konten senden"))
	s.check(t, "… Gründe gezählt", "1|1|1",
		has(text, "<td>E-Mail-Adresse nicht bestätigt</td><td>1</td>")+"|"+has(text, "<td>Konto gesperrt oder gelöscht</td><td>1</td>")+"|"+
			has(text, "<td>Rundmails abbestellt</td><td>1</td>"))
	s.check(t, "… keine Adressen, kein Roh-HTML, Knopf aktiv", "0|0|0",
		has(confirmation.Body, erikEmail)+"|"+has(confirmation.Body, "<script>alert(3)")+"|"+has(confirmation.Body, `type="submit" disabled`))
	s.check(t, "GET ändert nichts", "draft|0|0", state(circularID))

	// ---------- Abgelehnte Anfragen ----------
	s.check(t, "Alter Stand, ohne Stand → 409; ohne Zeitpunkt → 422", "409|409|422",
		sender.postHTMX(t, sendPath, formValues("edit_count", "0", "timing", "now")).code()+"|"+
			sender.postHTMX(t, sendPath, formValues("timing", "now")).code()+"|"+
			sender.postHTMX(t, sendPath, formValues("edit_count", editCount(circularID))).code())
	s.check(t, "Unbekannte Rundmail → 404", "404|404", sender.get(t, "/management/circulars/999999/send").code()+"|"+
		sender.postHTMX(t, "/management/circulars/999999/send", formValues("edit_count", "0", "timing", "now")).code())
	admin.postHTMX(t, "/admin/settings/mail", mailForm(false))
	blocked := sender.get(t, sendPath)
	s.check(t, "Mailserver aus: Hinweis, „Jetzt senden“ aus, Senden → 503", "1|1|503",
		has(blocked.Body, "Der Mailserver ist ausgeschaltet")+"|"+has(blocked.Body, `value="now" disabled`)+"|"+
			sender.postHTMX(t, sendPath, sendForm(circularID)).code())
	admin.postHTMX(t, "/admin/settings/mail", mailForm(true))
	setPublicURL("")
	blocked = sender.get(t, sendPath)
	s.check(t, "Ohne öffentliche Adresse: Hinweis, Senden → 503", "1|503",
		has(blocked.Body, "Die öffentliche Adresse fehlt")+"|"+sender.postHTMX(t, sendPath, sendForm(circularID)).code())
	setPublicURL(circularPublicURL)
	admin.postHTMX(t, "/admin/users/"+operatorID+"/impersonate", nil)
	s.check(t, "Während Übernahme: Hinweis, Senden → 403", "1|403",
		has(admin.get(t, sendPath).Body, "Während einer Nutzer-Übernahme gesperrt")+"|"+admin.postHTMX(t, sendPath, sendForm(circularID)).code())
	admin.post(t, "/impersonation/end", nil)

	// Niemand erreichbar bzw. keine Quellen: bleibt Entwurf
	unreachableGroupID := s.queryText(t, "INSERT INTO circular_groups (name) VALUES ('Nur unbestätigt') RETURNING id")
	s.exec(t, "INSERT INTO circular_group_members (group_id, user_id) VALUES ($1, $2)", unreachableGroupID, gretaID)
	unreachableID := createCircular("Niemand", "x")
	operator.postHTMX(t, "/management/circulars/"+unreachableID+"/sources", formValues("kind", "group", "group_id", unreachableGroupID))
	emptyID := createCircular("Ohne Quellen", "x")
	s.check(t, "Niemand erreichbar, keine Quellen → 422", "422|422",
		sender.postHTMX(t, "/management/circulars/"+unreachableID+"/send", sendForm(unreachableID)).code()+"|"+
			sender.postHTMX(t, "/management/circulars/"+emptyID+"/send", sendForm(emptyID)).code())
	s.check(t, "… beide bleiben Entwürfe ohne Empfänger", "draft|0|0 draft|0|0", state(unreachableID)+" "+state(emptyID))
	s.check(t, "Bis hier nichts verschickt", "draft|0|0", state(circularID))

	// ---------- Senden: genau einmal ----------
	form := sendForm(circularID)
	codes := make([]string, 2)
	var waitGroup sync.WaitGroup
	waitGroup.Go(func() { codes[0] = operator.post(t, sendPath, form).code() })
	waitGroup.Go(func() { codes[1] = sender.post(t, sendPath, form).code() })
	waitGroup.Wait()
	slices.Sort(codes)
	s.check(t, "Zwei gleichzeitige Anfragen: eine sendet, eine bekommt 409", "303|409", strings.Join(codes, "|"))
	s.check(t, "Gesendet: 5 Empfänger, 2 Nachrichten", "sent|5|2", state(circularID))
	s.check(t, "… ein drittes Mal → 409", "409|409|2",
		sender.postHTMX(t, sendPath, sendForm(circularID)).code()+"|"+sender.get(t, sendPath).code()+"|"+queuedRows(circularID))
	s.check(t, "… eingereiht für Erik und Fina, per E-Mail", erikID+"|circular_mail|email\n"+finaID+"|circular_mail|email",
		s.queryText(t, "SELECT recipient_user_id, kind, channel FROM notification_messages WHERE circular_mail_id=$1 ORDER BY recipient_user_id", circularID))
	s.check(t, "… Zählung eingefroren (Event vor Gruppe)", "event|1|1\ngroup|5|4",
		s.queryText(t, "SELECT kind, matched_count, recipient_count FROM circular_mail_sources WHERE circular_mail_id=$1 ORDER BY kind", circularID))
	s.check(t, "… Gründe gespeichert", gretaID+"|email_unconfirmed\n"+hugoID+"|account_inactive\n"+idaID+"|notifications_off",
		s.queryText(t, "SELECT user_id, skip_reason FROM circular_mail_recipients WHERE circular_mail_id=$1 AND skip_reason<>'' ORDER BY user_id", circularID))
	report := compact(sender.get(t, circularPath).Body)
	s.check(t, "Bericht vor dem Lauf", "1|1|1|1",
		has(report, "<dt>Empfänger</dt><dd>5</dd>")+"|"+has(report, "<dt>Wartend</dt><dd>2</dd>")+"|"+
			has(report, "<dt>Nicht erreicht</dt><dd>3</dd>")+"|"+has(report, "<td>VersandGreta</td><td>E-Mail-Adresse nicht bestätigt</td>"))

	// ---------- Zustellung ----------
	fake.FailRecipient(finaEmail)
	run()
	received := fake.MessagesTo(erikEmail)
	s.check(t, "Erik bekommt genau eine Mail", "1", strconv.Itoa(len(received)))
	if len(received) == 1 {
		message := received[0]
		s.check(t, "… nur an ihn, ohne Cc und Bcc", erikEmail+"|<"+erikEmail+">||",
			strings.Join(message.Recipients, ",")+"|"+message.Header("To")+"|"+message.Header("Cc")+"|"+message.Header("Bcc"))
		s.check(t, "… keine fremde Adresse in der Mail", "0|0", has(message.Text()+message.HTML(), finaEmail)+"|"+has(message.Text()+message.HTML(), janEmail))
		s.check(t, "… Betreff, Maskierung, kein Roh-HTML", "Einlass <b>16</b> Uhr|0|0",
			message.Header("Subject")+"|"+has(message.HTML(), "<b>16</b>")+"|"+has(message.HTML(), "<script"))
		s.check(t, "… absoluter Link und Grund (Gruppe)", "1|1|0",
			has(message.Text(), "Eventseite ("+circularPublicURL+"/events/"+eventID+")")+"|"+
				has(message.Text(), "weil du in der Gruppe „Versandgruppe“ bist")+"|"+has(message.Text(), "Testmail"))
	}
	for name, email := range map[string]string{"unbestätigt": gretaEmail, "gesperrt": hugoEmail, "abbestellt": idaEmail,
		"nur angemeldet": janEmail, "anderes Event": kaiEmail} {
		s.check(t, "Keine Mail: "+name, "0", strconv.Itoa(len(fake.MessagesTo(email))))
	}
	report = compact(sender.get(t, circularPath).Body)
	s.check(t, "Bericht nach dem Lauf", "1|1|1|1",
		has(report, "<dt>Verschickt</dt><dd>1</dd>")+"|"+has(report, "<dt>Wartend</dt><dd>0</dd>")+"|"+
			has(report, "<dt>Nicht erreicht</dt><dd>4</dd>")+"|"+has(report, "<td>VersandFina</td><td>vom Mailserver abgelehnt"))
	s.check(t, "… ohne Adressen", "0|0", has(report, erikEmail)+"|"+has(report, finaEmail))
	fake.AcceptRecipient(finaEmail)

	// Spätere Änderungen an Gruppe und Event ändern die gesendete Rundmail nicht
	s.exec(t, "INSERT INTO circular_group_members (group_id, user_id) VALUES ($1, $2)", groupID, janID)
	s.exec(t, "UPDATE event_attendees SET status='paid' WHERE event_id=$1 AND user_id=$2", eventID, janID)
	run()
	s.check(t, "Empfänger bleiben eingefroren", "sent|5|2|0", state(circularID)+"|"+strconv.Itoa(len(fake.MessagesTo(janEmail))))

	// ---------- Warteschlange ----------
	queuePage := admin.get(t, "/admin/settings/mail/messages")
	s.check(t, "Admin → E-Mail → Nachrichten: Art, Betreff maskiert, Link", "200|1|1|0", queuePage.code()+"|"+
		has(queuePage.Body, "<td>Rundmail</td>")+"|"+has(queuePage.Body, `href="`+circularPath+`">Rundmail „Einlass &lt;b&gt;16`)+"|"+
		has(queuePage.Body, "<b>16</b>"))
	s.exec(t, "UPDATE notification_messages SET created_at = now() - interval '9 days', sent_at = sent_at - interval '9 days' WHERE circular_mail_id=$1", circularID)
	run()
	s.check(t, "Zeilen der Rundmail bleiben für den Bericht", "2", queuedRows(circularID))

	// Nicht rechtzeitig verschickt: der Bericht zählt die Zeile schon vor dem nächsten Lauf als abgelaufen
	lateID := createCircular("Zu spät", "x")
	operator.postHTMX(t, "/management/circulars/"+lateID+"/sources", formValues("kind", "group", "group_id", groupID))
	s.check(t, "Zweite Rundmail gesendet (HTMX → Bericht)", "/management/circulars/"+lateID,
		sender.postHTMX(t, "/management/circulars/"+lateID+"/send", sendForm(lateID)).header("HX-Redirect"))
	s.exec(t, "UPDATE notification_messages SET expires_at = now() - interval '1 minute' WHERE circular_mail_id=$1", lateID)
	report = compact(sender.get(t, "/management/circulars/"+lateID).Body)
	s.check(t, "Abgelaufen im Bericht", "1|1", has(report, "<dt>Wartend</dt><dd>0</dd>")+"|"+has(report, "zu alt (nicht innerhalb von 48 Stunden"))
	before := len(fake.MessagesTo(erikEmail))
	run()
	s.check(t, "… wird verworfen, nicht verschickt", "expired|0",
		s.queryText(t, "SELECT DISTINCT dropped_reason FROM notification_messages WHERE circular_mail_id=$1", lateID)+"|"+
			strconv.Itoa(len(fake.MessagesTo(erikEmail))-before))

	// ---------- Aufräumen ----------
	s.exec(t, "DELETE FROM circular_mails WHERE id IN ($1, $2, $3, $4)", circularID, unreachableID, emptyID, lateID)
	s.exec(t, "DELETE FROM circular_groups WHERE id IN ($1, $2)", groupID, unreachableGroupID)
	s.exec(t, "DELETE FROM events WHERE id IN ($1, $2)", eventID, otherEventID)
	admin.postHTMX(t, "/admin/settings/mail", mailForm(false))
	setPublicURL(discordPublicURL)
}
