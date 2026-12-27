//go:build e2e

package e2e

// Bereich „Rundmail-Planung“: eine Rundmail für später planen, die Sperre einer geplanten
// Rundmail, „Planung aufheben“, der Versand fälliger Rundmails im Lauf der Benachrichtigungen
// (Empfänger erst dann) und das Warten samt „überfällig“, solange Mailserver oder öffentliche
// Adresse fehlen. Gegen einen Fake-SMTP-Server im Prozess; fällig wird per SQL.

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"respawn/internal/mail/mailtest"
)

// testCircularScheduling prüft die zeitliche Planung der Rundmails.
func (s *suite) testCircularScheduling(t *testing.T) {
	admin, participant, anonymous := s.adminClient, s.gastClient, s.anonymous
	if admin == nil || participant == nil || anonymous == nil {
		t.Fatalf("sitzungen fehlen – vorige bereiche fehlgeschlagen")
	}
	run := func() { s.application.RunNotificationTasks(context.Background(), s.appLogger) }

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

	writer, _ := s.createAccountWithRole(t, "Planung Verfasser", "PlanVerfasser", "plan-verfasser@example.org",
		"management.access", "circulars.manage")
	sender, _ := s.createAccountWithRole(t, "Planung Absender", "PlanAbsender", "plan-absender@example.org",
		"management.access", "circulars.send")
	operator, operatorID := s.createAccountWithRole(t, "Planung Beides", "PlanBeides", "plan-beides@example.org",
		"management.access", "circulars.manage", "circulars.send")
	s.exec(t, "UPDATE users SET email_confirmed_at = now() WHERE id=$1", operatorID)

	// ---------- Empfänger: eine Gruppe und die Bezahlten eines Events ----------
	account := func(nickname string) (id, email string) {
		email = strings.ToLower(nickname) + "@example.org"
		s.registerPlayer(t, nickname, email)
		id = s.queryText(t, "SELECT id FROM users WHERE email=$1", email)
		requireID(t, nickname, id)
		s.exec(t, "UPDATE users SET email_confirmed_at = now() WHERE id=$1", id)
		return id, email
	}
	lenaID, lenaEmail := account("PlanLena") // Gruppe
	miaID, miaEmail := account("PlanMia")    // Event, bezahlt erst nach dem Planen
	groupID := s.queryText(t, "INSERT INTO circular_groups (name) VALUES ('Plangruppe') RETURNING id")
	requireID(t, "Plangruppe", groupID)
	s.exec(t, "INSERT INTO circular_group_members (group_id, user_id) VALUES ($1, $2)", groupID, lenaID)
	eventID := s.queryText(t, `INSERT INTO events (name, starts_at, ends_at, max_participants, min_age)
		VALUES ('Plan-Event', now() + interval '60 days', now() + interval '62 days', 50, 0) RETURNING id`)
	requireID(t, "Plan-Event", eventID)
	s.addAttendee(t, eventID, miaID, "registered")

	createCircular := func(subject string, withSources bool) string {
		circularID := trailingNumber(operator.postHTMX(t, "/management/circulars", formValues("subject", subject, "body", "Bis bald!")).header("HX-Redirect"))
		requireID(t, subject, circularID)
		if withSources {
			operator.postHTMX(t, "/management/circulars/"+circularID+"/sources", formValues("kind", "group", "group_id", groupID))
			operator.postHTMX(t, "/management/circulars/"+circularID+"/sources", formValues("kind", "event", "event_id", eventID, "statuses", "paid"))
		}
		return circularID
	}
	circularID := createCircular("Anreise", true)
	circularPath := "/management/circulars/" + circularID
	sendPath, unschedulePath := circularPath+"/send", circularPath+"/unschedule"

	// Zeitpunkte im Format des Datumsfelds, in der Zeitzone der Anwendung
	localTime := func(offset time.Duration) string {
		return time.Now().Add(offset).In(s.appConfig.Location).Format("2006-01-02T15:04")
	}
	editCount := func(id string) string { return s.queryText(t, "SELECT edit_count FROM circular_mails WHERE id=$1", id) }
	planForm := func(id, scheduledAt string) url.Values {
		return formValues("edit_count", editCount(id), "timing", "at", "scheduled_at", scheduledAt)
	}
	state := func(id string) string {
		return s.queryText(t, `SELECT status || '|' || (scheduled_at IS NOT NULL) || '|' || sender_name || '|' ||
			(SELECT count(*) FROM circular_mail_recipients WHERE circular_mail_id = circular_mails.id) || '|' ||
			(SELECT count(*) FROM notification_messages WHERE circular_mail_id = circular_mails.id)
			FROM circular_mails WHERE id=$1`, id)
	}
	makeDue := func(id string) {
		s.exec(t, "UPDATE circular_mails SET scheduled_at = now() - interval '1 hour' WHERE id=$1", id)
	}
	compact := func(body string) string { return strings.Join(strings.Fields(body), " ") }

	// ---------- Bestätigungsseite ----------
	confirmation := sender.get(t, sendPath)
	s.check(t, "Bestätigung: jetzt oder später, Datumsfeld mit Grenzen", "200|1|1|1|1", confirmation.code()+"|"+
		has(confirmation.Body, `value="now" checked`)+"|"+has(confirmation.Body, `name="timing" value="at"`)+"|"+
		has(confirmation.Body, `name="scheduled_at" min="`+localTime(0)[:11])+"|"+has(confirmation.Body, "Versand planen"))

	// ---------- Abgelehnte Anfragen ----------
	s.check(t, "Ohne Zeitpunkt, Vergangenheit, mehr als ein Jahr, Unsinn → 422", "422|422|422|422",
		sender.postHTMX(t, sendPath, planForm(circularID, "")).code()+"|"+
			sender.postHTMX(t, sendPath, planForm(circularID, localTime(-time.Hour))).code()+"|"+
			sender.postHTMX(t, sendPath, planForm(circularID, localTime(367*24*time.Hour))).code()+"|"+
			sender.postHTMX(t, sendPath, planForm(circularID, "morgen")).code())
	s.check(t, "Alter Stand → 409", "409",
		sender.postHTMX(t, sendPath, formValues("edit_count", "0", "timing", "at", "scheduled_at", localTime(time.Hour))).code())
	emptyID := createCircular("Leer", false)
	s.check(t, "Ohne Empfänger: Hinweis, Knopf aus, 422", "1|1|422",
		has(sender.get(t, "/management/circulars/"+emptyID+"/send").Body, "Wähle erst Empfänger")+"|"+
			has(sender.get(t, "/management/circulars/"+emptyID+"/send").Body, `type="submit" disabled`)+"|"+
			sender.postHTMX(t, "/management/circulars/"+emptyID+"/send", planForm(emptyID, localTime(time.Hour))).code())
	s.check(t, "Rechte beim Planen", "1|403|403", has(anonymous.post(t, sendPath, planForm(circularID, localTime(time.Hour))).redirectURL(), "/login")+"|"+
		participant.post(t, sendPath, planForm(circularID, localTime(time.Hour))).code()+"|"+
		writer.post(t, sendPath, planForm(circularID, localTime(time.Hour))).code())
	admin.postHTMX(t, "/admin/users/"+operatorID+"/impersonate", nil)
	s.check(t, "Während Übernahme nicht planen → 403", "403", admin.postHTMX(t, sendPath, planForm(circularID, localTime(time.Hour))).code())
	admin.post(t, "/impersonation/end", nil)
	s.check(t, "Planung aufheben bei einem Entwurf → 409", "409", sender.postHTMX(t, unschedulePath, nil).code())
	s.check(t, "Noch immer Entwurf", "draft|false||0|0", state(circularID))

	// ---------- Planen, auch bei ausgeschaltetem Mailserver ----------
	admin.postHTMX(t, "/admin/settings/mail", mailForm(false))
	offPage := sender.get(t, sendPath)
	s.check(t, "Mailserver aus: nur Planen", "1|1|1|0", has(offPage.Body, `value="now" disabled`)+"|"+
		has(offPage.Body, `value="at" checked`)+"|"+has(offPage.Body, "Planen kannst du trotzdem")+"|"+
		has(offPage.Body, `type="submit" disabled`))
	plannedFor := localTime(24 * time.Hour)
	s.check(t, "Planen → Seite der Rundmail", circularPath, sender.postHTMX(t, sendPath, planForm(circularID, plannedFor)).header("HX-Redirect"))
	admin.postHTMX(t, "/admin/settings/mail", mailForm(true))
	s.check(t, "Geplant mit Absender, noch keine Empfänger", "scheduled|true|PlanAbsender|0|0", state(circularID))
	s.check(t, "… zur eingegebenen Ortszeit (Europe/Berlin)", plannedFor,
		s.queryText(t, `SELECT to_char(scheduled_at AT TIME ZONE 'Europe/Berlin', 'YYYY-MM-DD"T"HH24:MI') FROM circular_mails WHERE id=$1`, circularID))

	// ---------- Geplant ist gesperrt ----------
	locked := operator.get(t, circularPath)
	s.check(t, "Geplante Rundmail: kein Editor, Zeitpunkt, Aufheben, Testmail", "1|0|1|1|0|1", has(locked.Body, "Geplanter Versand")+"|"+
		has(locked.Body, `id="circular-editor"`)+"|"+has(locked.Body, `action="`+unschedulePath+`"`)+"|"+
		has(locked.Body, "Testmail an mich senden")+"|"+has(locked.Body, "Überfällig")+"|"+has(locked.Body, "PlanAbsender"))
	s.check(t, "… Verfasser sieht kein Aufheben, Absender keine Testmail", "0|0",
		has(writer.get(t, circularPath).Body, `action="`+unschedulePath+`"`)+"|"+has(sender.get(t, circularPath).Body, "Testmail an mich senden"))
	s.check(t, "… ändern, Quellen, löschen, senden → 409", "409|409|409|409|409",
		operator.postHTMX(t, circularPath, formValues("subject", "Neu", "body", "x")).code()+"|"+
			operator.postHTMX(t, circularPath+"/sources", formValues("kind", "team")).code()+"|"+
			operator.deleteHTMX(t, circularPath).code()+"|"+
			operator.get(t, sendPath).code()+"|"+
			operator.postHTMX(t, sendPath, formValues("edit_count", editCount(circularID), "timing", "now")).code())
	listPage := compact(operator.get(t, "/management/circulars?status=scheduled").Body)
	s.check(t, "Liste: geplant für, nicht überfällig", "1|1|0", has(listPage, "Anreise")+"|"+has(listPage, "geplant für ")+"|"+has(listPage, "überfällig"))
	fake.Reset()
	s.check(t, "Testmail einer geplanten Rundmail", "204|1", operator.postHTMX(t, circularPath+"/test-mail", nil).code()+"|"+
		strconv.Itoa(len(fake.MessagesTo("plan-beides@example.org"))))
	fake.Reset()
	run()
	s.check(t, "Vor der Zeit passiert nichts", "scheduled|true|PlanAbsender|0|0|0", state(circularID)+"|"+strconv.Itoa(len(fake.Messages())))

	// ---------- Planung aufheben ----------
	staleCount := editCount(circularID)
	s.check(t, "Rechte beim Aufheben", "1|403|403", has(anonymous.post(t, unschedulePath, nil).redirectURL(), "/login")+"|"+
		participant.post(t, unschedulePath, nil).code()+"|"+writer.post(t, unschedulePath, nil).code())
	s.check(t, "Unbekannte Rundmail → 404", "404", sender.postHTMX(t, "/management/circulars/999999/unschedule", nil).code())
	s.check(t, "Aufheben → wieder Entwurf", circularPath+"|draft|false||0|0",
		sender.postHTMX(t, unschedulePath, nil).header("HX-Redirect")+"|"+state(circularID))
	s.check(t, "… ein zweites Mal → 409", "409", sender.postHTMX(t, unschedulePath, nil).code())
	s.check(t, "… mit dem Stand von vor dem Aufheben → 409", "409",
		sender.postHTMX(t, sendPath, formValues("edit_count", staleCount, "timing", "at", "scheduled_at", localTime(time.Hour))).code())
	s.check(t, "… wieder mit Editor", "1", has(operator.get(t, circularPath).Body, `id="circular-editor"`))

	// ---------- Fällig, aber es kann nichts rausgehen ----------
	sender.postHTMX(t, sendPath, planForm(circularID, localTime(time.Hour)))
	makeDue(circularID)
	s.addAttendee(t, eventID, miaID, "paid") // bezahlt erst nach dem Planen
	waitingLines := func() int { return strings.Count(appLog.String(), "planned circular mail is waiting") }
	linesBefore := waitingLines()
	setPublicURL("")
	run()
	run()
	s.check(t, "Ohne öffentliche Adresse: wartet", "scheduled|true|PlanAbsender|0|0", state(circularID))
	s.check(t, "… einmal protokolliert", "1", strconv.Itoa(waitingLines()-linesBefore))
	page := operator.get(t, circularPath)
	s.check(t, "… überfällig mit Grund", "1|1", has(page.Body, "Überfällig.")+"|"+has(page.Body, "Die öffentliche Adresse fehlt – die Mail geht raus"))
	setPublicURL(circularPublicURL)
	admin.postHTMX(t, "/admin/settings/mail", mailForm(false))
	run()
	s.check(t, "Mailserver aus: wartet", "scheduled|true|PlanAbsender|0|0", state(circularID))
	listPage = compact(operator.get(t, "/management/circulars?status=scheduled").Body)
	s.check(t, "… Liste zeigt überfällig mit Grund", "1|1", has(listPage, "überfällig")+"|"+has(listPage, "Der Mailserver ist ausgeschaltet"))

	// ---------- Fällig ----------
	admin.postHTMX(t, "/admin/settings/mail", mailForm(true))
	fake.Reset()
	run()
	s.check(t, "Gesendet mit den Empfängern von jetzt", "sent|true|PlanAbsender|2|2", state(circularID))
	s.check(t, "… im selben Lauf zugestellt, je eine Mail", "1|1", strconv.Itoa(len(fake.MessagesTo(lenaEmail)))+"|"+
		strconv.Itoa(len(fake.MessagesTo(miaEmail))))
	if received := fake.MessagesTo(miaEmail); len(received) == 1 {
		s.check(t, "… ohne [Test], mit Grund (Event)", "Anreise|1", received[0].Header("Subject")+"|"+
			has(received[0].Text(), "weil du beim Event „Plan-Event“ angemeldet bist"))
	}
	run()
	s.check(t, "… ein weiterer Lauf sendet nichts", "2", strconv.Itoa(len(fake.Messages())))
	report := compact(sender.get(t, circularPath).Body)
	s.check(t, "Bericht", "1|1|0", has(report, "<dt>Verschickt</dt><dd>2</dd>")+"|"+has(report, "<dt>Gesendet von</dt><dd>PlanAbsender</dd>")+"|"+
		has(report, "Geplanter Versand"))
	s.check(t, "Aufheben nach dem Versand → 409", "409", sender.postHTMX(t, unschedulePath, nil).code())

	// ---------- Wer geplant hat, darf nicht mehr senden ----------
	const senderReason = "Wer sie geplant hat, darf keine Rundmails mehr senden"
	for _, revoked := range []struct {
		name, nickname string
		revoke         func(plannerID string)
	}{
		{"Senderecht entzogen", "PlanOhneRecht", func(plannerID string) {
			s.exec(t, "DELETE FROM role_permissions WHERE permission='circulars.send' AND role_id IN (SELECT role_id FROM user_roles WHERE user_id=$1)", plannerID)
		}},
		{"Zugang zur Verwaltung entzogen", "PlanOhneZugang", func(plannerID string) {
			s.exec(t, "DELETE FROM role_permissions WHERE permission='management.access' AND role_id IN (SELECT role_id FROM user_roles WHERE user_id=$1)", plannerID)
		}},
		{"Konto gesperrt", "PlanGesperrt", func(plannerID string) { s.exec(t, "UPDATE users SET is_active=false WHERE id=$1", plannerID) }},
		{"Konto gelöscht", "PlanGeloescht", func(plannerID string) { admin.deleteHTMX(t, "/admin/users/"+plannerID) }},
	} {
		planner, plannerID := s.createAccountWithRole(t, "Rolle "+revoked.nickname, revoked.nickname, strings.ToLower(revoked.nickname)+"@example.org",
			"management.access", "circulars.send")
		waitingID := createCircular("Wartet auf Rechte", true)
		waitingPath := "/management/circulars/" + waitingID
		planner.postHTMX(t, waitingPath+"/send", planForm(waitingID, localTime(time.Hour)))
		shown := func() string { // Grund auf Seite und Liste, „überfällig“ auf der Liste
			listPage := compact(operator.get(t, "/management/circulars?status=scheduled").Body)
			return has(operator.get(t, waitingPath).Body, senderReason) + "|" + has(listPage, senderReason) + "|" + has(listPage, "überfällig")
		}
		s.check(t, revoked.name+": vorher kein Hinweis", "scheduled|true|"+revoked.nickname+"|0|0#0|0|0", state(waitingID)+"#"+shown())
		revoked.revoke(plannerID)
		s.check(t, "… Grund sofort auf Seite und Liste, noch vor der Zeit", "1|1|0", shown())
		makeDue(waitingID)
		s.check(t, "… überfällig mit demselben Grund", "1|1|1", shown())
		linesBefore := waitingLines()
		fake.Reset()
		run()
		run()
		s.check(t, "… bleibt geplant, keine Mail", "scheduled|true|"+revoked.nickname+"|0|0#0", state(waitingID)+"#"+strconv.Itoa(len(fake.Messages())))
		s.check(t, "… der Grund steht einmal im Log", "1|1", strconv.Itoa(waitingLines()-linesBefore)+"|"+
			has(appLog.String(), "circular_id="+waitingID+` reason="sender not permitted"`))
		sender.postHTMX(t, waitingPath+"/unschedule", nil)
		sender.postHTMX(t, waitingPath+"/send", planForm(waitingID, localTime(time.Hour)))
		makeDue(waitingID)
		run()
		s.check(t, "… aufgehoben und neu geplant: gesendet", "sent|true|PlanAbsender|2|2#2", state(waitingID)+"#"+strconv.Itoa(len(fake.Messages())))
		s.exec(t, "DELETE FROM circular_mails WHERE id=$1", waitingID)
	}

	// Wer beim Versand niemanden erreicht, ist trotzdem gesendet – der Bericht nennt die Gründe
	nobodyID := createCircular("Niemand da", true)
	sender.postHTMX(t, "/management/circulars/"+nobodyID+"/send", planForm(nobodyID, localTime(time.Hour)))
	s.exec(t, "UPDATE users SET is_active=false WHERE id IN ($1, $2)", lenaID, miaID)
	makeDue(nobodyID)
	run()
	s.check(t, "Niemand erreichbar beim Versand: gesendet, nichts eingereiht", "sent|true|PlanAbsender|2|0", state(nobodyID))
	s.check(t, "… Bericht", "1", has(compact(sender.get(t, "/management/circulars/"+nobodyID).Body), "<dt>Nicht erreicht</dt><dd>2</dd>"))

	// ---------- Aufräumen ----------
	s.exec(t, "UPDATE users SET is_active=true WHERE id IN ($1, $2)", lenaID, miaID)
	s.exec(t, "DELETE FROM circular_mails WHERE id IN ($1, $2, $3)", circularID, emptyID, nobodyID)
	s.exec(t, "DELETE FROM circular_groups WHERE id=$1", groupID)
	s.exec(t, "DELETE FROM events WHERE id=$1", eventID)
	admin.postHTMX(t, "/admin/settings/mail", mailForm(false))
	setPublicURL(discordPublicURL)
}
