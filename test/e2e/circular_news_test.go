//go:build e2e

package e2e

// Bereich „Rundmail aus News“: „Als Rundmail senden“ im News-Editor, der Entwurf aus einer
// veröffentlichten oder geplanten News, und die Planung „mit der News“: Die Mail folgt dem
// Zeitpunkt der News, wartet, solange die News Entwurf oder gelöscht ist, und geht mit ihr
// raus. Gegen einen Fake-SMTP-Server im Prozess; veröffentlicht wird per SQL.

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/mail/mailtest"
)

// testCircularNews prüft die Rundmails aus News.
func (s *suite) testCircularNews(t *testing.T) {
	admin, participant, anonymous := s.adminClient, s.gastClient, s.anonymous
	if admin == nil || participant == nil || anonymous == nil || s.photoMediaID == "" {
		t.Fatalf("sitzungen oder foto fehlen – vorige bereiche fehlgeschlagen")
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

	orga, _ := s.createAccountWithRole(t, "Newsmail Orga", "NewsmailOrga", "newsmail-orga@example.org",
		"management.access", "news.create", "news.edit", "circulars.manage", "circulars.send")
	circularsOnly, _ := s.createAccountWithRole(t, "Newsmail Rundmails", "NewsmailRund", "newsmail-rund@example.org",
		"management.access", "circulars.manage", "circulars.send")
	newsOnly, _ := s.createAccountWithRole(t, "Newsmail Redaktion", "NewsmailNews", "newsmail-news@example.org",
		"management.access", "news.create", "news.edit")
	editorPage := circularsOnly.get(t, "/management/circulars/new")
	s.check(t, "Editor ohne media.upload: kein Bild-Upload, Hinweis zu fremden Bildern", "200|0|1", editorPage.code()+"|"+
		has(editorPage.Body, "data-upload-url")+"|"+has(editorPage.Body, "Bilder von anderen Websites kommen in der Mail als Link an, auch wenn die Vorschau und die Seiten der Rundmail sie als Bild zeigen."))

	s.registerPlayer(t, "NewsmailNora", "newsmail-nora@example.org")
	noraID := s.queryText(t, "SELECT id FROM users WHERE email='newsmail-nora@example.org'")
	requireID(t, "NewsmailNora", noraID)
	s.exec(t, "UPDATE users SET email_confirmed_at = now() WHERE id=$1", noraID)
	groupID := s.queryText(t, "INSERT INTO circular_groups (name) VALUES ('Newsmailgruppe') RETURNING id")
	requireID(t, "Newsmailgruppe", groupID)
	s.exec(t, "INSERT INTO circular_group_members (group_id, user_id) VALUES ($1, $2)", groupID, noraID)

	// ---------- News: veröffentlicht, geplant, Entwurf ----------
	createNews := func(title string, fields ...string) string {
		form := withValues(formValues(fields...), "title", title)
		newsID := trailingNumber(orga.postHTMX(t, "/management/news", form).header("HX-Redirect"))
		requireID(t, title, newsID)
		return newsID
	}
	newsBody := "Wir bauen auf.\n\n![Foto](/media/" + s.photoMediaID + ")"
	publishedID := createNews("Aufbau startet <script>alert(4)</script>", "body", newsBody, "status", "published")
	// Altbestand: Das Formular bereinigt Umbrüche im Titel inzwischen selbst, in der Datenbank können noch welche stehen
	s.exec(t, "UPDATE news SET title = $2 WHERE id=$1", publishedID, "Aufbau\r\n startet <script>alert(4)</script>")
	scheduledID := createNews("Zeitplan der LAN", "body", "Der Zeitplan.", "status", "scheduled", "publish_at", "2099-01-01T12:00")
	draftID := createNews("Noch geheim", "body", "Geheim.", "status", "draft")
	newsPath := func(newsID string) string { return "/management/news/" + newsID }
	cardPath := func(newsID string) string { return newsPath(newsID) + "/circular" }
	circularCount := func() string { return s.queryText(t, "SELECT count(*) FROM circular_mails") }
	countBefore := circularCount()

	// ---------- Karte im News-Editor ----------
	action := func(newsID string) string { return `action="` + cardPath(newsID) + `"` }
	published := orga.get(t, newsPath(publishedID))
	s.check(t, "Editor: Karte bei veröffentlichter News", "200|1|0", published.code()+"|"+
		has(published.Body, action(publishedID))+"|"+has(published.Body, "Weil die News geplant ist"))
	scheduled := orga.get(t, newsPath(scheduledID))
	s.check(t, "… bei geplanter News mit Hinweis", "1|1", has(scheduled.Body, action(scheduledID))+"|"+
		has(scheduled.Body, "Weil die News geplant ist"))
	draft := orga.get(t, newsPath(draftID))
	s.check(t, "… beim Entwurf leer, lädt sich aber nach dem Speichern neu", "1|0|0",
		has(draft.Body, `hx-get="`+cardPath(draftID)+`" hx-trigger="revisions-changed from:body"`)+"|"+
			has(draft.Body, action(draftID))+"|"+has(draft.Body, "Als Rundmail senden"))
	s.check(t, "… ohne Rundmail-Recht keine Karte", "0", has(newsOnly.get(t, newsPath(publishedID)).Body, "news-circular"))
	s.check(t, "Karte nachladen", "200|1|200|0", orga.get(t, cardPath(publishedID)).code()+"|"+
		has(orga.get(t, cardPath(publishedID)).Body, action(publishedID))+"|"+orga.get(t, cardPath(draftID)).code()+"|"+
		has(orga.get(t, cardPath(draftID)).Body, "<form"))

	// ---------- Rechte und abgelehnte Anfragen ----------
	s.check(t, "Anonym → Login", "1|1", has(anonymous.get(t, cardPath(publishedID)).redirectURL(), "/login")+"|"+
		has(anonymous.post(t, cardPath(publishedID), nil).redirectURL(), "/login"))
	s.check(t, "Teilnehmer, nur Rundmails, nur News → 403", "403|403|403|403|403|403",
		participant.get(t, cardPath(scheduledID)).code()+"|"+participant.post(t, cardPath(scheduledID), nil).code()+"|"+
			circularsOnly.get(t, cardPath(scheduledID)).code()+"|"+circularsOnly.post(t, cardPath(scheduledID), nil).code()+"|"+
			newsOnly.get(t, cardPath(scheduledID)).code()+"|"+newsOnly.post(t, cardPath(scheduledID), nil).code())
	s.check(t, "Verwaltung ohne news.edit: Versionen, weitere Seiten und Wiederherstellen → 403", "403|403|403|403",
		circularsOnly.getHTMX(t, newsPath(publishedID)+"/versions").code()+"|"+circularsOnly.getHTMX(t, newsPath(publishedID)+"/versions?page=2").code()+"|"+
			circularsOnly.get(t, newsPath(publishedID)+"/versions/1").code()+"|"+circularsOnly.postHTMX(t, newsPath(publishedID)+"/versions/1/restore", nil).code())
	s.check(t, "Unbekannte News → 404", "404|404", orga.get(t, cardPath("999999")).code()+"|"+orga.postHTMX(t, cardPath("999999"), nil).code())
	s.check(t, "News-Entwurf → 422", "422", orga.postHTMX(t, cardPath(draftID), nil).code())
	s.check(t, "… nichts angelegt", countBefore, circularCount())

	// ---------- Entwurf aus einer News ----------
	fromNews := func(newsID string) string {
		circularID := trailingNumber(orga.postHTMX(t, cardPath(newsID), nil).header("HX-Redirect"))
		requireID(t, "Rundmail aus News "+newsID, circularID)
		return circularID
	}
	copyID := fromNews(publishedID)
	circularPath := func(circularID string) string { return "/management/circulars/" + circularID }
	s.check(t, "Entwurf: Betreff in einer Zeile, Text kopiert, Herkunft, Verfasser",
		"draft|Aufbau startet <script>alert(4)</script>|t|"+publishedID+"|NewsmailOrga",
		s.queryText(t, "SELECT status, subject, body = (SELECT body FROM news WHERE id=$2), source_news_id, author_name "+
			"FROM circular_mails WHERE id=$1", copyID, publishedID))
	s.check(t, "… Bild als verwendet gemeldet", circularPath(copyID),
		s.queryText(t, "SELECT url FROM media_usages WHERE media_id=$1 AND source_type='circulars' AND source_id=$2", s.photoMediaID, copyID))
	editor := orga.get(t, circularPath(copyID))
	s.check(t, "… Titel maskiert", "200|0|1", editor.code()+"|"+has(editor.Body, "<script>alert(4)")+"|"+has(editor.Body, "&lt;script&gt;alert(4)"))
	orga.saveLoaded(t, newsPath(publishedID), formValues("title", "Aufbau verschoben", "body", "Neuer Text.", "status", "published"))
	s.check(t, "Spätere Änderung der News ändert die Mail nicht", "t|t",
		s.queryText(t, "SELECT subject LIKE 'Aufbau startet%', body LIKE 'Wir bauen auf.%' FROM circular_mails WHERE id=$1", copyID))

	// ---------- „Mit der News“ nur für geplante News ----------
	editCount := func(circularID string) string {
		return s.queryText(t, "SELECT edit_count FROM circular_mails WHERE id=$1", circularID)
	}
	withNews := func(circularID string) url.Values {
		return formValues("edit_count", editCount(circularID), "timing", "with_news")
	}
	sendPath := func(circularID string) string { return circularPath(circularID) + "/send" }
	addGroup := func(circularID string) {
		orga.postHTMX(t, circularPath(circularID)+"/sources", formValues("kind", "group", "group_id", groupID))
	}
	addGroup(copyID)
	confirmation := orga.get(t, sendPath(copyID))
	s.check(t, "Veröffentlichte News: kein „Mit der News“", "1|0|1", has(confirmation.Body, "Aus der News „Aufbau verschoben“")+"|"+
		has(confirmation.Body, `value="with_news"`)+"|"+has(confirmation.Body, `value="now" checked`))
	manualID := trailingNumber(orga.postHTMX(t, "/management/circulars", formValues("subject", "Von Hand", "body", "x")).header("HX-Redirect"))
	requireID(t, "Von Hand", manualID)
	addGroup(manualID)
	s.check(t, "„Mit der News“ ohne geplante News → 422", "422|422|draft|draft",
		orga.postHTMX(t, sendPath(copyID), withNews(copyID)).code()+"|"+orga.postHTMX(t, sendPath(manualID), withNews(manualID)).code()+"|"+
			s.queryText(t, "SELECT status FROM circular_mails WHERE id=$1", copyID)+"|"+
			s.queryText(t, "SELECT status FROM circular_mails WHERE id=$1", manualID))

	// ---------- Mit der News planen ----------
	plannedID := fromNews(scheduledID)
	addGroup(plannedID)
	confirmation = orga.get(t, sendPath(plannedID))
	s.check(t, "Geplante News: „Mit der News“ vorausgewählt", "1|0|1|1", has(confirmation.Body, `value="with_news" checked`)+"|"+
		has(confirmation.Body, `value="now" checked`)+"|"+has(confirmation.Body, "Mit der News planen")+"|"+
		has(confirmation.Body, "geplant für "))
	// Der Titel einer News, die noch nicht öffentlich ist, gehört nur denen, die News bearbeiten. Der Betreff
	// ist die Kopie von vorher, deshalb bekommt die News hier einen neuen Titel
	const secretTitle = "Überraschungsgast steht fest"
	renameNews := func(title string, fields ...string) {
		orga.saveLoaded(t, newsPath(scheduledID), withValues(formValues(fields...), "title", title, "body", "Der Zeitplan."))
	}
	// newsShown: der neue Titel und der Platzhalter auf der Seite, wie viewer sie sieht
	newsShown := func(viewer *client, path, placeholder string) string {
		shown := viewer.get(t, path)
		return shown.code() + "|" + has(shown.Body, secretTitle) + "|" + has(shown.Body, placeholder)
	}
	renameNews(secretTitle, "status", "scheduled", "publish_at", "2099-01-01T12:00")
	s.check(t, "Bestätigung: Titel der geplanten News nur mit News-Recht", "200|0|1#200|1|0",
		newsShown(circularsOnly, sendPath(plannedID), "Geplante News")+"#"+newsShown(orga, sendPath(plannedID), "Geplante News"))
	s.check(t, "… Titel einer öffentlichen News sehen alle", "1", has(circularsOnly.get(t, sendPath(copyID)).Body, "Aus der News „Aufbau verschoben“"))
	s.check(t, "Planen → Seite der Rundmail", circularPath(plannedID),
		orga.postHTMX(t, sendPath(plannedID), withNews(plannedID)).header("HX-Redirect"))
	state := func(circularID string) string {
		return s.queryText(t, `SELECT status || '|' || is_scheduled_with_news || '|' || (scheduled_at IS NULL) || '|' ||
			(SELECT count(*) FROM notification_messages WHERE circular_mail_id = circular_mails.id)
			FROM circular_mails WHERE id=$1`, circularID)
	}
	s.check(t, "Geplant mit der News, ohne eigenen Zeitpunkt", "scheduled|true|true|0", state(plannedID))
	s.check(t, "Seite der geplanten Rundmail: Titel nur mit News-Recht", "200|0|1#200|1|0",
		newsShown(circularsOnly, circularPath(plannedID), "Geplante News")+"#"+newsShown(orga, circularPath(plannedID), "Geplante News"))
	renameNews(secretTitle, "status", "draft")
	s.check(t, "… ebenso, wenn die News wieder Entwurf ist", "200|0|1#200|1|0",
		newsShown(circularsOnly, circularPath(plannedID), "News-Entwurf")+"#"+newsShown(orga, circularPath(plannedID), "News-Entwurf"))
	renameNews("Zeitplan der LAN", "status", "scheduled", "publish_at", "2099-01-01T12:00")
	page := func(circularID string) string {
		return strings.Join(strings.Fields(orga.get(t, circularPath(circularID)).Body), " ")
	}
	list := func() string {
		return strings.Join(strings.Fields(orga.get(t, "/management/circulars?status=scheduled").Body), " ")
	}
	s.check(t, "Seite und Liste nennen den Zeitpunkt der News", "1|1|1|0", has(page(plannedID), "mit der News am ")+"|"+
		has(page(plannedID), "<dt>News</dt><dd>Zeitplan der LAN</dd>")+"|"+has(list(), ".2099")+"|"+has(list(), "überfällig"))
	fake.Reset()
	run()
	s.check(t, "Vor der Zeit der News passiert nichts", "scheduled|true|true|0|0", state(plannedID)+"|"+strconv.Itoa(len(fake.Messages())))

	// Die News wird verschoben, die Mail folgt
	editNews := func(newsID string, fields ...string) {
		orga.saveLoaded(t, newsPath(newsID), withValues(formValues(fields...), "title", "Zeitplan der LAN", "body", "Der Zeitplan."))
	}
	editNews(scheduledID, "status", "scheduled", "publish_at", "2098-03-04T10:00")
	s.check(t, "News verschoben: Mail folgt", "1|0", has(list(), ".2098")+"|"+has(list(), ".2099"))

	// Die News wird zum Entwurf: Die Mail wartet
	editNews(scheduledID, "status", "draft")
	s.check(t, "News zum Entwurf: wartet auf die News", "1|1|0", has(page(plannedID), "Wartet auf die News.")+"|"+
		has(list(), "wartet auf die News")+"|"+has(list(), "überfällig"))
	run()
	s.check(t, "… ein Lauf sendet nichts", "scheduled|true|true|0|0", state(plannedID)+"|"+strconv.Itoa(len(fake.Messages())))
	s.check(t, "Planung aufheben → Seite der Rundmail", circularPath(plannedID),
		orga.postHTMX(t, circularPath(plannedID)+"/unschedule", nil).header("HX-Redirect"))
	s.check(t, "… wieder Entwurf", "draft|false|true|0", state(plannedID))
	s.check(t, "… ohne „Mit der News“, solange die News Entwurf ist", "0|422", has(orga.get(t, sendPath(plannedID)).Body, `value="with_news"`)+"|"+
		orga.postHTMX(t, sendPath(plannedID), withNews(plannedID)).code())

	// Wieder geplant, dann wird die News gelöscht
	editNews(scheduledID, "status", "scheduled", "publish_at", "2098-03-04T10:00")
	orga.postHTMX(t, sendPath(plannedID), withNews(plannedID))
	s.check(t, "Erneut mit der News geplant", "scheduled|true|true|0", state(plannedID))
	s.check(t, "News löschen", "200", admin.deleteHTMX(t, newsPath(scheduledID)).code())
	run()
	s.check(t, "News gelöscht: Mail bleibt und wartet", "scheduled|true|true|0|1", state(plannedID)+"|"+
		has(page(plannedID), "Wartet auf die News."))
	orga.postHTMX(t, circularPath(plannedID)+"/unschedule", nil)
	s.check(t, "… Planung aufheben geht", "draft|false|true|0", state(plannedID))

	// ---------- Die News erscheint ----------
	releaseID := createNews("Anmeldung offen", "body", "Ab jetzt.", "status", "scheduled", "publish_at", "2099-01-01T12:00")
	releaseCircularID := fromNews(releaseID)
	addGroup(releaseCircularID)
	orga.postHTMX(t, sendPath(releaseCircularID), withNews(releaseCircularID))
	s.exec(t, "UPDATE news SET published_at = now() - interval '1 hour' WHERE id=$1", releaseID)
	admin.postHTMX(t, "/admin/settings/mail", mailForm(false))
	s.check(t, "News erschienen, Mailserver aus: überfällig", "1", has(list(), "überfällig"))
	admin.postHTMX(t, "/admin/settings/mail", mailForm(true))
	fake.Reset()
	run()
	s.check(t, "News erschienen: Mail geht raus", "sent|false|true|1", state(releaseCircularID))
	received := fake.MessagesTo("newsmail-nora@example.org")
	s.check(t, "… eine Mail", "1", strconv.Itoa(len(received)))
	if len(received) == 1 {
		link := circularPublicURL + "/news/" + releaseID
		s.check(t, "… mit „Im Browser lesen“", "Anmeldung offen|1|1", received[0].Header("Subject")+"|"+
			has(received[0].Text(), "Im Browser lesen: "+link)+"|"+has(received[0].HTML(), `href="`+link+`"`))
	}

	// ---------- Aufräumen ----------
	orga.deleteHTMX(t, circularPath(copyID))
	orga.deleteHTMX(t, circularPath(manualID))
	orga.deleteHTMX(t, circularPath(plannedID))
	s.exec(t, "DELETE FROM circular_mails WHERE id=$1", releaseCircularID)
	for _, newsID := range []string{publishedID, draftID, releaseID} {
		admin.deleteHTMX(t, newsPath(newsID))
	}
	s.exec(t, "DELETE FROM circular_groups WHERE id=$1", groupID)
	s.check(t, "Aufgeräumt: Foto nicht mehr durch Rundmails belegt", "0",
		s.queryText(t, "SELECT count(*) FROM media_usages WHERE media_id=$1 AND source_type='circulars' AND source_id=$2", s.photoMediaID, copyID))
	admin.postHTMX(t, "/admin/settings/mail", mailForm(false))
	setPublicURL(discordPublicURL)
}
