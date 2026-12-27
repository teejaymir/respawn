//go:build e2e

package e2e

// Bereich „News im Discord-Kanal“: eine neu veröffentlichte News erscheint als Post im News-Kanal
// (Kern internal/notifications, Fake-Discord discordtest; Einstellungen in Schritt 5 unter Admin →
// Discord). Der Push-Teil derselben Ankündigung gehört zum Bereich „News-Benachrichtigungen“.
//
// Geprüft werden: genau ein Post mit Titel, Auszug, absolutem Link und Rollenerwähnung
// (allowed_mentions nur diese Rolle, ohne Rolle niemand), Maskierung von Markup, @everyone und
// Erwähnungen in Titel und Auszug, Schalter aus und Kanal leer (nichts eingereiht, nach dem
// Einschalten nichts nachgeholt), fehlende öffentliche Adresse (wartet, geht später raus), veraltet
// vor dem Versand, Kanal beim Discord gelöscht, geplante News, einmalige Ankündigung (Bearbeiten,
// Anpinnen, Entwurf, neu veröffentlichen) und die Seiten Admin → … → Nachrichten.
// Gezählt wird immer nach news_id bzw. nach dem Link der News am Ende des Posts, weil alle
// Bereiche eine Datenbank und einen Fake-Discord teilen. Am Ende stehen Anbindung, Schritt 5 und
// öffentliche Adresse wieder wie vorher.

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/discord/discordtest"
)

// IDs auf dem Fake-Discord, nur in diesem Bereich benutzt.
const (
	newsDiscordChannelID = "730000000000000012"
	newsDiscordRoleID    = "720000000000000012"
	// newsDiscordFakeRoleID und newsDiscordFakeUserID stehen nur im Text der News, den Server
	// gibt es nicht – sie dürfen nie als Erwähnung ankommen.
	newsDiscordFakeRoleID = "799000000000000001"
	newsDiscordFakeUserID = "799000000000000002"
)

// testNewsDiscordPosts prüft den Discord-Post zu neuen News von der Erkennung bis zum Kanal.
func (s *suite) testNewsDiscordPosts(t *testing.T) {
	admin, fake, pushFake := s.adminClient, s.discordFake, s.pushFake
	if admin == nil || fake == nil || pushFake == nil {
		t.Fatalf("sitzungen oder fakes fehlen – vorige bereiche fehlgeschlagen")
	}
	ctx := context.Background()
	run := func() { s.application.RunNotificationTasks(ctx, s.appLogger) }
	initialPublicURL := s.queryText(t, "SELECT coalesce((SELECT value FROM site_settings WHERE key='site.public_url'), '')")
	setPublicURL := func(publicURL string) {
		t.Helper()
		admin.postHTMX(t, "/admin/settings/appearance/public-url", formValues("public_url", publicURL))
	}
	setPublicURL(discordPublicURL)

	// ---------- Hilfen ----------
	// saveStepFive speichert Schritt 5 mit den Feldern (alles andere aus)
	saveStepFive := func(name string, extra ...string) {
		t.Helper()
		form := formValues(append([]string{"is_nickname_sync_enabled", "on"}, extra...)...)
		s.check(t, name, "/admin/settings/discord", admin.postHTMX(t, "/admin/settings/discord/options", form).header("HX-Redirect"))
	}
	allOn := []string{"news_channel_id", newsDiscordChannelID, "news_mention_role_id", newsDiscordRoleID, "notifies_news_published", "on"}
	withoutRole := []string{"news_channel_id", newsDiscordChannelID, "notifies_news_published", "on"}
	stateOf := func(newsID string) string {
		return s.queryText(t, `SELECT coalesce((SELECT CASE WHEN sent_at IS NOT NULL THEN 'sent' WHEN dropped_reason<>'' THEN dropped_reason ELSE 'waiting' END
			FROM notification_messages WHERE kind='channel_news_published' AND channel='discord' AND news_id=$1 ORDER BY id DESC LIMIT 1), 'keine Zeile')`, newsID)
	}
	rowCount := func(newsID string) string {
		return s.queryText(t, "SELECT count(*) FROM notification_messages WHERE kind='channel_news_published' AND news_id=$1", newsID)
	}
	announcementCount := func(newsID string) string {
		return s.queryText(t, "SELECT count(*) FROM notification_news_announcements WHERE news_id=$1", newsID)
	}
	// postsOf liefert die Posts im News-Kanal, deren Text mit dem Link dieser News endet
	postsOf := func(newsID string) []discordtest.SentMessage {
		var posts []discordtest.SentMessage
		for _, message := range fake.SentMessages() {
			if message.ChannelID == newsDiscordChannelID && strings.HasSuffix(message.Content, "/news/"+newsID) {
				posts = append(posts, message)
			}
		}
		return posts
	}
	postCount := func(newsID string) string { return strconv.Itoa(len(postsOf(newsID))) }
	onlyPost := func(newsID string) discordtest.SentMessage {
		t.Helper()
		posts := postsOf(newsID)
		if len(posts) != 1 {
			t.Errorf("news %s: %d posts statt einem", newsID, len(posts))
			return discordtest.SentMessage{}
		}
		return posts[0]
	}
	// mentionsOf beschreibt allowed_mentions eines Posts: „1 wenn parse leer|Rollen“
	mentionsOf := func(post discordtest.SentMessage) string {
		return boolText(post.HasAllowedMentions && post.AllowedMentionsParse != nil && len(post.AllowedMentionsParse) == 0) + "|" +
			strings.Join(post.AllowedMentionsRoles, ",")
	}
	createNews := func(title, body, status string, notifies bool, extra ...string) string {
		t.Helper()
		form := formValues("title", title, "body", body, "status", status)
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
	// takeNextAttemptNow lässt eine wartende Zeile beim nächsten Lauf wieder zu
	takeNextAttemptNow := func(newsID string) {
		s.exec(t, "UPDATE notification_messages SET next_attempt_at = now() WHERE news_id=$1 AND kind='channel_news_published'", newsID)
	}

	// ---------- Einrichtung: Kanal und Rolle auf dem Fake, Anbindung an ----------
	fake.AddChannel(discordGuildID, discordtest.Channel{ID: newsDiscordChannelID, Name: "news", Type: 0, Position: 9})
	fake.AddRole(discordGuildID, discordtest.Role{ID: newsDiscordRoleID, Name: "News-Leser", Position: 3, IsMentionable: true})
	saveStepFive("Schritt 5: News-Kanal, Rolle, Schalter an", allOn...)
	s.check(t, "Anbindung einschalten", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/activation", formValues("is_enabled", "on")).header("HX-Redirect"))
	run() // settle everything that is still open from other areas

	// ---------- Konto mit Gerät: der Push-Teil derselben Ankündigung bleibt unberührt ----------
	listener, _ := s.registerLocally(t, "NwdHoerer", "nwd-hoerer@example.org")
	listenerID := s.queryText(t, "SELECT id FROM users WHERE email='nwd-hoerer@example.org'")
	requireID(t, "listenerID", listenerID)
	device := pushFake.NewDevice()
	if result := listener.postHTMX(t, "/account/push/subscriptions", formValues("endpoint", device.Endpoint, "p256dh", device.PublicKey, "auth", device.AuthSecret)); result.code() != "204" {
		t.Fatalf("gerät anmelden: %s %s", result.code(), result.Body)
	}

	// ---------- a) Sofort veröffentlicht: genau ein Post mit Erwähnung ----------
	const titleA = "NwdDiscord Eins"
	newsA := createNews(titleA, "Erster Absatz mit **Markdown** und [Link](https://example.org).", "published", true)
	s.check(t, "Vor dem Lauf: nichts eingereiht, nichts gepostet", "keine Zeile|0", stateOf(newsA)+"|"+postCount(newsA))
	run()
	postA := onlyPost(newsA)
	s.check(t, "Ein Post: Erwähnung zuerst, Titel, Auszug als Klartext, absoluter Link am Ende", "1|1|1|1",
		boolText(strings.HasPrefix(postA.Content, "<@&"+newsDiscordRoleID+"> "))+"|"+has(postA.Content, titleA)+"|"+
			has(postA.Content, " – Erster Absatz mit Markdown und Link")+"|"+boolText(strings.HasSuffix(postA.Content, " "+discordPublicURL+"/news/"+newsA)))
	s.check(t, "… allowed_mentions: nichts außer genau dieser Rolle", "1|"+newsDiscordRoleID, mentionsOf(postA))
	s.check(t, "… Zeile ohne Empfänger gesendet, eine Ankündigung", "sent|1|1", stateOf(newsA)+"|"+announcementCount(newsA)+"|"+
		s.queryText(t, "SELECT count(*) FROM notification_messages WHERE kind='channel_news_published' AND news_id=$1 AND recipient_user_id IS NULL", newsA))
	s.check(t, "… der Push-Teil derselben News ging an das Gerät", "sent|1", s.queryText(t, `SELECT coalesce((SELECT CASE WHEN sent_at IS NOT NULL THEN 'sent' ELSE 'waiting' END
		FROM notification_messages WHERE kind='news_published' AND news_id=$1 AND recipient_user_id=$2), 'keine Zeile')`, newsA, listenerID)+"|"+
		strconv.Itoa(len(pushFake.MessagesFor(device.ID))))
	run()
	s.check(t, "Zweiter Lauf: kein zweiter Post, eine Zeile", "1|1", postCount(newsA)+"|"+rowCount(newsA))

	// ---------- h) Nur einmal: Bearbeiten, Anpinnen, Entwurf, neu veröffentlichen ----------
	admin.saveLoaded(t, "/management/news/"+newsA, formValues("title", titleA, "body", "Anderer Text", "status", "published", "notifies_on_publish", "on", "is_pinned", "on"))
	admin.saveLoaded(t, "/management/news/"+newsA, formValues("title", titleA, "body", "Anderer Text", "status", "draft", "notifies_on_publish", "on"))
	run()
	admin.saveLoaded(t, "/management/news/"+newsA, formValues("title", titleA, "body", "Anderer Text", "status", "published", "notifies_on_publish", "on"))
	run()
	s.check(t, "Bearbeiten, anpinnen, Entwurf, neu veröffentlichen: kein weiterer Post", "1|1|1", postCount(newsA)+"|"+rowCount(newsA)+"|"+announcementCount(newsA))

	// ---------- b) Markup, @everyone und Erwähnungen in Titel und Auszug ----------
	titleB := "NwdMarkup <script>alert(1)</script> **fett** @everyone <@&" + newsDiscordFakeRoleID + "> <@" + newsDiscordFakeUserID + ">"
	bodyB := "Text **fett** @everyone <@&" + newsDiscordFakeRoleID + "> und [Klick](https://evil.example)\n\nZweiter Absatz"
	newsB := createNews(titleB, bodyB, "published", true)
	run()
	postB := onlyPost(newsB)
	s.check(t, "Titel maskiert: kein rohes Markup, keine rohe Erwähnung", "1|1|1|0|0|0|0", strings.Join([]string{
		has(postB.Content, `\<script\>alert\(1\)\</script\>`), has(postB.Content, `\*\*fett\*\*`),
		has(postB.Content, `\<@&`+newsDiscordFakeRoleID+`\>`), has(postB.Content, "<script>"),
		has(postB.Content, "<@&"+newsDiscordFakeRoleID+">"), has(postB.Content, "<@"+newsDiscordFakeUserID+">"),
		has(postB.Content, "[Klick](https")}, "|"))
	s.check(t, "… Auszug eine Zeile Klartext, @everyone ohne Wirkung: nur die gewählte Rolle", "1|1|1|"+newsDiscordRoleID,
		has(postB.Content, " – Text fett @everyone ")+"|"+boolText(!strings.Contains(postB.Content, "\n"))+"|"+mentionsOf(postB))
	saveStepFive("Schritt 5 ohne Rolle", withoutRole...)
	newsB2 := createNews(titleB+" 2", bodyB, "published", true)
	run()
	postB2 := onlyPost(newsB2)
	s.check(t, "Ohne Rolle: keine Erwähnung am Anfang, allowed_mentions pingt niemanden", "0|1|", boolText(strings.HasPrefix(postB2.Content, "<@&"))+"|"+mentionsOf(postB2))
	s.check(t, "… auch dann nichts Rohes im Text", "0|0", has(postB2.Content, "<@&"+newsDiscordFakeRoleID+">")+"|"+has(postB2.Content, "<@"+newsDiscordFakeUserID+">"))
	saveStepFive("Schritt 5 wieder mit Rolle", allOn...)

	// ---------- c) Schalter aus und Kanal leer ----------
	saveStepFive("Schalter aus (Kanal und Rolle bleiben)", "news_channel_id", newsDiscordChannelID, "news_mention_role_id", newsDiscordRoleID)
	newsC := createNews("NwdSchalterAus", "Text", "published", true)
	run()
	s.check(t, "Schalter aus: keine Zeile, kein Post, als angekündigt vermerkt", "0|0|1", rowCount(newsC)+"|"+postCount(newsC)+"|"+announcementCount(newsC))
	saveStepFive("Schalter wieder an", allOn...)
	run()
	s.check(t, "Schalter wieder an: die News wird nicht nachgeholt (Grundlinie)", "0|0|1", rowCount(newsC)+"|"+postCount(newsC)+"|"+announcementCount(newsC))
	saveStepFive("Kanal leer, Schalter an", "notifies_news_published", "on")
	newsC2 := createNews("NwdKanalLeer", "Text", "published", true)
	run()
	s.check(t, "Kanal leer: nichts eingereiht, nichts gepostet", "0|0", rowCount(newsC2)+"|"+postCount(newsC2))
	saveStepFive("Kanal und Rolle wieder gesetzt", allOn...)
	run()
	s.check(t, "Kanal wieder da: auch diese News wird nicht nachgeholt", "0|0", rowCount(newsC2)+"|"+postCount(newsC2))

	// ---------- d) Öffentliche Adresse fehlt ----------
	// Ohne öffentliche Adresse ist die Anbindung nicht nutzbar (Settings.IsUsable): ein wartender Post
	// bleibt liegen und geht nach dem Setzen der Adresse raus; eine News in der Zwischenzeit wird
	// gar nicht erst für Discord eingereiht.
	newsD := createNews("NwdOhneAdresse", "Text für den Post ohne Adresse", "published", true)
	fake.FailNextMessages(1, 500)
	run()
	s.check(t, "Discord antwortet 500: Zeile wartet", "waiting|0", stateOf(newsD)+"|"+postCount(newsD))
	setPublicURL("")
	takeNextAttemptNow(newsD)
	newsDWithoutAddress := createNews("NwdWaehrendOhneAdresse", "Text", "published", true)
	run()
	s.check(t, "Ohne öffentliche Adresse: nichts gepostet, die wartende Zeile bleibt, die neue News bekommt keine Discord-Zeile",
		"waiting|0|0|0", stateOf(newsD)+"|"+postCount(newsD)+"|"+rowCount(newsDWithoutAddress)+"|"+postCount(newsDWithoutAddress))
	setPublicURL(discordPublicURL)
	takeNextAttemptNow(newsD)
	run()
	postD := onlyPost(newsD)
	s.check(t, "Adresse gesetzt: die wartende Zeile geht raus, absoluter Link", "sent|1", stateOf(newsD)+"|"+has(postD.Content, discordPublicURL+"/news/"+newsD))

	// ---------- e) Vor dem Versand überholt ----------
	newsE := createNews("NwdZurueckAufEntwurf", "Text", "published", true)
	fake.FailNextMessages(1, 500)
	run()
	s.check(t, "Discord antwortet 500: Zeile wartet, nichts gepostet", "waiting|0", stateOf(newsE)+"|"+postCount(newsE))
	admin.saveLoaded(t, "/management/news/"+newsE, formValues("title", "NwdZurueckAufEntwurf", "body", "x", "status", "draft", "notifies_on_publish", "on"))
	takeNextAttemptNow(newsE)
	run()
	s.check(t, "Zurück auf Entwurf vor dem Versand: überholt, nichts gepostet", "outdated|0", stateOf(newsE)+"|"+postCount(newsE))
	newsE2 := createNews("NwdSchalterSpaeter", "Text", "published", true)
	fake.FailNextMessages(1, 500)
	run()
	s.exec(t, "UPDATE news SET notifies_on_publish=false WHERE id=$1", newsE2)
	takeNextAttemptNow(newsE2)
	run()
	s.check(t, "Schalter der News vor dem Versand aus: überholt, nichts gepostet", "outdated|0", stateOf(newsE2)+"|"+postCount(newsE2))

	// ---------- f) Kanal beim Discord gelöscht ----------
	newsF := createNews("NwdKanalGeloescht", "Text", "published", true)
	fake.UpdateGuild(discordGuildID, func(guild *discordtest.Guild) {
		kept := guild.Channels[:0]
		for _, channel := range guild.Channels {
			if channel.ID != newsDiscordChannelID {
				kept = append(kept, channel)
			}
		}
		guild.Channels = kept
	})
	run()
	s.check(t, "Kanal bei Discord gelöscht: verworfen als channel_missing", "channel_missing|0", stateOf(newsF)+"|"+postCount(newsF))
	fake.AddChannel(discordGuildID, discordtest.Channel{ID: newsDiscordChannelID, Name: "news", Type: 0, Position: 9})

	// ---------- g) Geplante News ----------
	newsG := createNews("NwdGeplant", "Text der geplanten News", "scheduled", true, "publish_at", "2099-01-01T12:00")
	run()
	s.check(t, "Geplant, Zeit nicht erreicht: nichts", "0|0|0", rowCount(newsG)+"|"+announcementCount(newsG)+"|"+postCount(newsG))
	s.exec(t, "UPDATE news SET published_at = now() - interval '1 minute' WHERE id=$1", newsG)
	run()
	s.check(t, "Zeit abgelaufen: beim nächsten Lauf ein Post", "sent|1|1", stateOf(newsG)+"|"+postCount(newsG)+"|"+announcementCount(newsG))

	// ---------- i) Seiten Admin → … → Nachrichten ----------
	messagesPage := admin.get(t, "/admin/settings/discord/messages")
	s.check(t, "Admin → Discord → Nachrichten: Zeile mit Link, Art, Gründe, Titel maskiert", "200|1|1|1|1|1|0|1", strings.Join([]string{
		messagesPage.code(), has(messagesPage.Body, `href="/management/news/`+newsB+`"`), has(messagesPage.Body, "Neue News im Kanal"),
		has(messagesPage.Body, "überholt (News nicht mehr öffentlich oder Ankündigung ausgeschaltet)"), has(messagesPage.Body, "News-Kanal fehlt"),
		has(messagesPage.Body, "&lt;script&gt;alert(1)&lt;/script&gt;"), has(messagesPage.Body, "<script>alert(1)</script>"),
		has(messagesPage.Body, "News „NwdDiscord Eins“")}, "|"))
	s.check(t, "Admin → E-Mail und Web-Push → Nachrichten rendern", "200|200",
		admin.get(t, "/admin/settings/mail/messages").code()+"|"+admin.get(t, "/admin/settings/push/messages").code())
	s.check(t, "Kein Discord-Post der News ging an ein anderes Ziel als den News-Kanal", "0", func() string {
		for _, message := range fake.SentMessages() {
			if strings.Contains(message.Content, "Neue News:") && message.ChannelID != newsDiscordChannelID {
				return "1"
			}
		}
		return "0"
	}())

	// ---------- Aufräumen: Gerät, Anbindung, Schritt 5 und Adresse wie vorher ----------
	s.exec(t, "DELETE FROM push_subscriptions WHERE user_id=$1", listenerID)
	s.check(t, "Anbindung ausschalten", "/admin/settings/discord", admin.postHTMX(t, "/admin/settings/discord/activation", url.Values{}).header("HX-Redirect"))
	saveStepFive("Schritt 5 ohne News-Felder")
	s.check(t, "… Stand wie vorher", "||false", s.queryText(t, "SELECT news_channel_id||'|'||news_mention_role_id||'|'||notifies_news_published FROM discord_settings WHERE id=1"))
	setPublicURL(initialPublicURL)
}
