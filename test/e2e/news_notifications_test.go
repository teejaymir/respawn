//go:build e2e

package e2e

// Bereich „News-Benachrichtigungen“: neu veröffentlichte News erreichen Mitglieder per Push (Kern
// internal/notifications, Fake-Push-Dienst webpushtest). Der Discord-Kanalpost ist ein eigener Teil.
//
// Geprüft werden: eine Push-Zeile je Empfänger mit Gerät und „News / Push“ an (nicht bei Thema aus,
// ohne Gerät, gesperrtem Konto), Titel, Text und Link beim Gerät (Titel der News unverändert als Text),
// Schalter aus, Entwurf und Zukunft, geplante News nach Ablauf, einmalige Ankündigung (Bearbeiten,
// Anpinnen, Entwurf und neu veröffentlichen), veraltete Nachrichten (zurück auf Entwurf, Schalter
// nachträglich aus), das 24-Stunden-Fenster mit Nachholen, die Grundlinie beim Einschalten, keine
// E-Mail, Mein Konto (nur die Push-Zelle), Editor und Admin-Liste sowie das Löschen (CASCADE).
// Die Zeitfälle werden per SQL auf news.published_at nachgestellt; gezählt wird immer nach news_id.

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/webpush/webpushtest"
)

// testNewsNotifications prüft die Benachrichtigung über neue News von der Erkennung bis zum Gerät.
func (s *suite) testNewsNotifications(t *testing.T) {
	admin, anonymous, fake := s.adminClient, s.anonymous, s.pushFake
	if admin == nil || anonymous == nil || fake == nil {
		t.Fatalf("sitzungen fehlen – vorige bereiche fehlgeschlagen")
	}
	ctx := context.Background()
	run := func() { s.application.RunNotificationTasks(ctx, s.appLogger) }
	if s.queryText(t, "SELECT is_enabled::text FROM push_settings WHERE id=1") != "true" {
		t.Fatalf("web-push ist nicht eingeschaltet – der bereich „Push“ muss vorher laufen")
	}
	run() // settle everything that is still open from other areas

	const accountURL = "/account"
	const messagesURL = "/admin/settings/push/messages"
	type account struct {
		client *client
		userID string
	}
	newAccount := func(nickname, email string) account {
		member, _ := s.registerLocally(t, nickname, email)
		userID := s.queryText(t, "SELECT id FROM users WHERE email=$1", email)
		requireID(t, nickname, userID)
		return account{client: member, userID: userID}
	}
	addDevice := func(member account) webpushtest.Device {
		t.Helper()
		device := fake.NewDevice()
		result := member.client.postHTMX(t, "/account/push/subscriptions", formValues("endpoint", device.Endpoint, "p256dh", device.PublicKey, "auth", device.AuthSecret))
		if result.code() != "204" {
			t.Fatalf("gerät anmelden: %s %s", result.code(), result.Body)
		}
		return device
	}
	// stateOf liefert den Stand der neuesten News-Push-Zeile einer News an ein Konto
	stateOf := func(newsID, userID string) string {
		return s.queryText(t, `SELECT coalesce((SELECT CASE WHEN sent_at IS NOT NULL THEN 'sent' WHEN dropped_reason<>'' THEN dropped_reason ELSE 'waiting' END
			FROM notification_messages WHERE kind='news_published' AND news_id=$1 AND recipient_user_id=$2 ORDER BY id DESC LIMIT 1), 'keine Zeile')`, newsID, userID)
	}
	rowCount := func(newsID string) string {
		return s.queryText(t, "SELECT count(*) FROM notification_messages WHERE news_id=$1", newsID)
	}
	announcementCount := func(newsID string) string {
		return s.queryText(t, "SELECT count(*) FROM notification_news_announcements WHERE news_id=$1", newsID)
	}
	lastMessage := func(device webpushtest.Device) webpushtest.Message {
		received := fake.MessagesFor(device.ID)
		if len(received) == 0 {
			return webpushtest.Message{}
		}
		return received[len(received)-1]
	}
	// createNews legt eine News an (Schalter an, wenn notifies) und liefert ihre ID
	createNews := func(title, status string, notifies bool, extra ...string) string {
		t.Helper()
		form := formValues("title", title, "body", "Erster Absatz mit **Markdown** und mehr.", "status", status)
		if notifies {
			form.Set("notifies_on_publish", "on")
		}
		for index := 0; index+1 < len(extra); index += 2 {
			form.Set(extra[index], extra[index+1])
		}
		admin.postHTMX(t, "/management/news", form)
		newsID := s.queryText(t, "SELECT id FROM news WHERE title=$1", title)
		requireID(t, title, newsID)
		return newsID
	}

	// ---------- Konten ----------
	listener := newAccount("NwsHoerer", "nws-hoerer@example.org")
	muted := newAccount("NwsStumm", "nws-stumm@example.org")
	deviceless := newAccount("NwsOhneGeraet", "nws-ohne-geraet@example.org")
	locked := newAccount("NwsGesperrt", "nws-gesperrt@example.org")
	listenerDevice := addDevice(listener)
	mutedDevice := addDevice(muted)
	lockedDevice := addDevice(locked)
	muted.client.postHTMX(t, "/account/notifications", url.Values{}) // every switch off, news / push included
	s.exec(t, "UPDATE users SET is_active=false WHERE id=$1", locked.userID)

	// ---------- a) Sofort veröffentlicht, Schalter an ----------
	const titleA = "NwsPush <script>alert(1)</script>"
	newsA := createNews(titleA, "published", true)
	s.check(t, "Vor dem Lauf: nichts eingereiht", "0|0", rowCount(newsA)+"|"+announcementCount(newsA))
	run()
	s.check(t, "Zeile nur für Konto mit Gerät und Thema an, gesendet", "sent|keine Zeile|keine Zeile|keine Zeile",
		stateOf(newsA, listener.userID)+"|"+stateOf(newsA, muted.userID)+"|"+stateOf(newsA, deviceless.userID)+"|"+stateOf(newsA, locked.userID))
	s.check(t, "Ein Lauf: genau eine Ankündigung, eine Zeile je Empfänger, nur Push, keine E-Mail", "1|1|0",
		announcementCount(newsA)+"|"+s.queryText(t, "SELECT (count(*) = count(DISTINCT recipient_user_id))::int FROM notification_messages WHERE news_id=$1", newsA)+"|"+
			s.queryText(t, "SELECT count(*) FROM notification_messages WHERE news_id=$1 AND channel <> 'push'", newsA))
	message := lastMessage(listenerDevice)
	s.check(t, "Gerät: Titel, Text mit News-Titel und Auszug (unverändert als Text), Link", "Neue News|1|1|/news/"+newsA,
		message.Title+"|"+boolText(strings.Contains(message.Body, titleA))+"|"+boolText(strings.Contains(message.Body, "Erster Absatz mit Markdown"))+"|"+message.URL)
	s.check(t, "Geräte der anderen Konten bekamen nichts", "0|0", boolText(len(fake.MessagesFor(mutedDevice.ID)) > 0)+"|"+boolText(len(fake.MessagesFor(lockedDevice.ID)) > 0))
	sentBefore := len(fake.MessagesFor(listenerDevice.ID))
	run()
	s.check(t, "Zweiter Lauf: nichts mehr gesendet, eine Ankündigung", "1|1", boolText(len(fake.MessagesFor(listenerDevice.ID)) == sentBefore)+"|"+announcementCount(newsA))
	s.check(t, "Zeile: Lebensdauer 24 Stunden", "1", s.queryText(t, `SELECT (expires_at - created_at = interval '24 hours')::int FROM notification_messages
		WHERE news_id=$1 AND recipient_user_id=$2`, newsA, listener.userID))

	// ---------- b) Schalter aus, Entwurf, Zukunft, geplant ----------
	newsOff := createNews("NwsSchalterAus", "published", false)
	newsDraft := createNews("NwsEntwurf", "draft", true)
	newsFuture := createNews("NwsZukunft", "scheduled", true, "publish_at", "2099-01-01T12:00")
	run()
	s.check(t, "Schalter aus, Entwurf, Zukunft: keine Zeile, keine Ankündigung", "0|0|0|0|0|0",
		rowCount(newsOff)+"|"+announcementCount(newsOff)+"|"+rowCount(newsDraft)+"|"+announcementCount(newsDraft)+"|"+rowCount(newsFuture)+"|"+announcementCount(newsFuture))
	s.exec(t, "UPDATE news SET published_at = now() - interval '1 minute' WHERE id=$1", newsFuture)
	run()
	s.check(t, "Geplante News nach Ablauf: beim nächsten Lauf Push, eine Ankündigung", "sent|1", stateOf(newsFuture, listener.userID)+"|"+announcementCount(newsFuture))
	s.check(t, "… Link auf die News", "/news/"+newsFuture, lastMessage(listenerDevice).URL)

	// ---------- c) Nur einmal ----------
	rowsBefore := rowCount(newsA)
	admin.saveLoaded(t, "/management/news/"+newsA, formValues("title", titleA, "body", "Anderer Text", "status", "published", "notifies_on_publish", "on", "is_pinned", "on"))
	admin.saveLoaded(t, "/management/news/"+newsA, formValues("title", titleA, "body", "Anderer Text", "status", "draft", "notifies_on_publish", "on"))
	run()
	admin.saveLoaded(t, "/management/news/"+newsA, formValues("title", titleA, "body", "Anderer Text", "status", "published", "notifies_on_publish", "on"))
	run()
	s.check(t, "Bearbeiten, anpinnen, Entwurf, neu veröffentlichen: keine weitere Zeile", rowsBefore+"|1", rowCount(newsA)+"|"+announcementCount(newsA))
	for len(s.application.NotificationTaskWakeups()) > 0 { // Wecksignale des Speicherns verbrauchen
		<-s.application.NotificationTaskWakeups()
	}
	admin.restoreVersion(t, "/management/news/"+newsA+"/versions/1")
	s.check(t, "Wiederherstellen einer öffentlichen News weckt den Versand", "1|1",
		has(s.queryText(t, "SELECT body FROM news WHERE id=$1", newsA), "Erster Absatz")+"|"+strconv.Itoa(len(s.application.NotificationTaskWakeups())))
	run()
	s.check(t, "… kündigt sie aber nicht noch einmal an", rowsBefore+"|1", rowCount(newsA)+"|"+announcementCount(newsA))

	// ---------- d) Veraltet vor dem Versand ----------
	newsBack := createNews("NwsZurueckAufEntwurf", "published", true)
	fake.SetStatus(listenerDevice.ID, 500)
	run()
	s.check(t, "Push-Dienst antwortet 500: Zeile wartet", "waiting", stateOf(newsBack, listener.userID))
	admin.saveLoaded(t, "/management/news/"+newsBack, formValues("title", "NwsZurueckAufEntwurf", "body", "x", "status", "draft", "notifies_on_publish", "on"))
	fake.SetStatus(listenerDevice.ID, 0)
	deliveredBefore := len(fake.MessagesFor(listenerDevice.ID))
	s.exec(t, "UPDATE notification_messages SET next_attempt_at = now() WHERE news_id=$1", newsBack)
	run()
	s.check(t, "Zurück auf Entwurf vor dem Versand: verworfen als überholt, nichts gesendet", "outdated|0", stateOf(newsBack, listener.userID)+"|"+
		boolText(len(fake.MessagesFor(listenerDevice.ID)) > deliveredBefore))
	newsSwitched := createNews("NwsSchalterSpaeter", "published", true)
	fake.SetStatus(listenerDevice.ID, 500)
	run()
	s.exec(t, "UPDATE news SET notifies_on_publish=false WHERE id=$1", newsSwitched)
	fake.SetStatus(listenerDevice.ID, 0)
	deliveredBefore = len(fake.MessagesFor(listenerDevice.ID))
	s.exec(t, "UPDATE notification_messages SET next_attempt_at = now() WHERE news_id=$1", newsSwitched)
	run()
	s.check(t, "Schalter vor dem Versand aus: verworfen als überholt", "outdated|0", stateOf(newsSwitched, listener.userID)+"|"+
		boolText(len(fake.MessagesFor(listenerDevice.ID)) > deliveredBefore))
	s.check(t, "Admin-Liste nennt den Grund", "1", has(admin.get(t, messagesURL).Body, "News nicht mehr öffentlich oder Ankündigung ausgeschaltet"))

	// ---------- e) Fenster von 24 Stunden und Nachholen ----------
	newsOld := createNews("NwsVor25Stunden", "draft", true)
	s.exec(t, "UPDATE news SET published_at = now() - interval '25 hours' WHERE id=$1", newsOld)
	newsCatchUp := createNews("NwsNachholen", "draft", false)
	s.exec(t, "UPDATE news SET published_at = now() - interval '2 hours' WHERE id=$1", newsCatchUp)
	run()
	s.check(t, "Vor 25 Stunden und Schalter aus: nichts", "0|0|0|0", rowCount(newsOld)+"|"+announcementCount(newsOld)+"|"+rowCount(newsCatchUp)+"|"+announcementCount(newsCatchUp))
	s.exec(t, "UPDATE news SET notifies_on_publish=true WHERE id=$1", newsCatchUp)
	run()
	s.check(t, "Schalter später an, vor 2 Stunden veröffentlicht: wird noch angekündigt", "sent|1", stateOf(newsCatchUp, listener.userID)+"|"+announcementCount(newsCatchUp))

	// ---------- f) Grundlinie: Einschalten holt nichts nach ----------
	newsBaseline := createNews("NwsGrundlinie", "draft", true)
	s.exec(t, "UPDATE news SET published_at = now() - interval '1 hour' WHERE id=$1", newsBaseline)
	s.exec(t, "UPDATE notification_settings SET enabled_at = now() WHERE id = 1")
	run()
	s.check(t, "Grundlinie: öffentliche News des Fensters gelten als angekündigt, ohne Zeile", "0|1", rowCount(newsBaseline)+"|"+announcementCount(newsBaseline))
	newsBaselineOff := createNews("NwsGrundlinieAus", "draft", false)
	s.exec(t, "UPDATE news SET published_at = now() - interval '1 hour' WHERE id=$1", newsBaselineOff)
	s.exec(t, "UPDATE notification_settings SET enabled_at = now() WHERE id = 1")
	run()
	s.check(t, "Grundlinie: auch News mit Schalter aus (später an: nichts)", "1", func() string {
		s.exec(t, "UPDATE news SET notifies_on_publish=true WHERE id=$1", newsBaselineOff)
		run()
		return boolText(rowCount(newsBaselineOff) == "0" && announcementCount(newsBaselineOff) == "1")
	}())

	// ---------- g) Nie per E-Mail ----------
	s.check(t, "Keine Zeile außerhalb von Push für irgendeine News", "0", s.queryText(t,
		"SELECT count(*) FROM notification_messages WHERE news_id IS NOT NULL AND channel <> 'push' AND kind = 'news_published'"))

	// ---------- h) Mein Konto ----------
	page := listener.client.get(t, accountURL)
	s.check(t, "Mein Konto rendert, Thema „News“ nur mit Push-Kästchen", "200|1|1|0|0", page.code()+"|"+has(page.Body, "<th scope=\"row\">News")+"|"+
		has(page.Body, `name="is_enabled_news_push" checked`)+"|"+has(page.Body, `is_enabled_news_email`)+"|"+has(page.Body, `is_enabled_news_discord`))
	listener.client.postHTMX(t, "/account/notifications", formValues("is_enabled_news_email", "on", "is_enabled_news_discord", "on", "is_enabled_news_push", "on"))
	s.check(t, "POST für News / E-Mail und News / Discord wird nicht gespeichert, News / Push schon", "0|1",
		s.queryText(t, "SELECT count(*) FROM notification_preferences WHERE user_id=$1 AND topic='news' AND channel IN ('email','discord')", listener.userID)+"|"+
			s.queryText(t, "SELECT count(*) FROM notification_preferences WHERE user_id=$1 AND topic='news' AND channel='push' AND is_enabled", listener.userID))
	listener.client.postHTMX(t, "/account/notifications", url.Values{})
	s.check(t, "News / Push aus gespeichert", "f", s.queryText(t, "SELECT is_enabled FROM notification_preferences WHERE user_id=$1 AND topic='news' AND channel='push'", listener.userID))
	newsMutedNow := createNews("NwsKontoAus", "published", true)
	run()
	s.check(t, "Thema aus: keine Zeile für dieses Konto", "keine Zeile|0", stateOf(newsMutedNow, listener.userID)+"|"+
		s.queryText(t, "SELECT count(*) FROM notification_messages WHERE news_id=$1 AND recipient_user_id=$2", newsMutedNow, listener.userID))
	listener.client.postHTMX(t, "/account/notifications", formValues("is_enabled_news_push", "on", "is_enabled_events_push", "on"))

	// ---------- i) Editor und Admin-Liste ----------
	editor := admin.get(t, "/management/news/"+newsA)
	s.check(t, "Editor: „Bereits angekündigt am“ nach der Ankündigung, nicht vorher", "200|1|0", editor.code()+"|"+has(editor.Body, "Bereits angekündigt am")+"|"+
		has(admin.get(t, "/management/news/"+newsDraft).Body, "Bereits angekündigt am"))
	list := admin.get(t, messagesURL)
	s.check(t, "Admin → Web-Push → Nachrichten: News-Zeile mit Link, Titel maskiert", "200|1|1|0|1", list.code()+"|"+has(list.Body, `href="/management/news/`+newsA+`"`)+"|"+
		has(list.Body, "Neue News")+"|"+has(list.Body, "<script>alert(1)</script>")+"|"+has(list.Body, "&lt;script&gt;alert(1)&lt;/script&gt;"))
	s.check(t, "Admin → Discord/E-Mail → Nachrichten rendern", "200|200", admin.get(t, "/admin/settings/discord/messages").code()+"|"+admin.get(t, "/admin/settings/mail/messages").code())
	s.check(t, "Öffentliche Seiten zeigen nichts davon", "0|0", has(anonymous.get(t, "/news/"+newsA).Body, "angekündigt")+"|"+has(anonymous.get(t, "/news").Body, "notification"))

	// ---------- Löschen: Zeilen und Ankündigung gehen mit ----------
	s.check(t, "Vor dem Löschen: Zeilen und Ankündigung da", "1", boolText(rowCount(newsA) != "0" && announcementCount(newsA) == "1"))
	admin.deleteHTMX(t, "/management/news/"+newsA)
	s.check(t, "News gelöscht: Zeilen und Ankündigung weg", "0|0", rowCount(newsA)+"|"+announcementCount(newsA))

	// ---------- Aufräumen: Konten und Geräte dieses Bereichs ----------
	s.exec(t, "DELETE FROM push_subscriptions WHERE user_id IN ($1, $2, $3, $4)", listener.userID, muted.userID, deviceless.userID, locked.userID)
}
