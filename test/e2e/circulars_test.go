//go:build e2e

package e2e

// Bereich „Rundmails“: Verwaltung → Rundmails gegen einen Fake-SMTP-Server im Prozess. Rechte
// (schreiben und senden getrennt), Entwürfe anlegen, prüfen, bearbeiten und löschen, Vorschau,
// XSS, Bilder in der Mediathek, Testmail nur an die eigene bestätigte Adresse (mit absoluten
// Links) und Schutz gesendeter Rundmails. Nie ein echter Mailserver.

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/circulars"
	"respawn/internal/mail/mailtest"
)

// circularPublicURL ist die öffentliche Adresse in diesem Bereich; alle Links in den Mails beginnen damit.
const circularPublicURL = "https://lan-circular-e2e.example.org/lan"

// createAccountWithRole legt eine Rolle mit den Rechten an und liefert ein neues Konto mit ihr:
// angemeldeter Client und Konto-ID.
func (s *suite) createAccountWithRole(t *testing.T, roleName, nickname, email string, permissions ...string) (*client, string) {
	t.Helper()
	roleID := s.queryText(t, "INSERT INTO roles (name) VALUES ($1) RETURNING id", roleName)
	requireID(t, roleName, roleID)
	for _, permission := range permissions {
		s.exec(t, "INSERT INTO role_permissions (role_id, permission) VALUES ($1, $2)", roleID, permission)
	}
	s.registerPlayer(t, nickname, email)
	userID := s.queryText(t, "SELECT id FROM users WHERE email=$1", email)
	requireID(t, nickname, userID)
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", userID, roleID)
	return s.loginPlayer(t, email), userID
}

// testCirculars prüft die Rundmails der Verwaltung.
func (s *suite) testCirculars(t *testing.T) {
	admin, participant, anonymous := s.adminClient, s.gastClient, s.anonymous
	if admin == nil || participant == nil || anonymous == nil {
		t.Fatalf("sitzungen fehlen – vorige bereiche fehlgeschlagen")
	}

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
	admin.postHTMX(t, "/admin/settings/mail", mailForm(false))
	setPublicURL("")

	writer, writerID := s.createAccountWithRole(t, "Rundmail Verfasser", "RundmailVerfasser", "rundmail-verfasser@example.org",
		"management.access", "circulars.manage", "media.upload")
	sender, _ := s.createAccountWithRole(t, "Rundmail Versand", "RundmailVersand", "rundmail-versand@example.org",
		"management.access", "circulars.send")
	const writerEmail = "rundmail-verfasser@example.org"
	circularCount := func() string { return s.queryText(t, "SELECT count(*) FROM circular_mails") }
	createDraft := func(subject, body string) string {
		location := writer.postHTMX(t, "/management/circulars", formValues("subject", subject, "body", body)).header("HX-Redirect")
		circularID := trailingNumber(location)
		requireID(t, "Rundmail "+subject, circularID)
		return circularID
	}

	// ---------- Migration und Rechte ----------
	s.check(t, "Orga hat Rundmail-Rechte", "2", s.queryText(t,
		"SELECT count(*) FROM role_permissions rp JOIN roles r ON r.id=rp.role_id WHERE r.name='Orga' AND rp.permission IN ('circulars.manage','circulars.send')"))
	s.check(t, "Anonym: Liste und Anlegen → Login", "1|1",
		has(anonymous.get(t, "/management/circulars").redirectURL(), "/login")+"|"+
			has(anonymous.post(t, "/management/circulars", formValues("subject", "x", "body", "y")).redirectURL(), "/login"))
	s.check(t, "Teilnehmer: Liste, Formular, Anlegen, Vorschau", "403|403|403|403",
		participant.get(t, "/management/circulars").code()+"|"+participant.get(t, "/management/circulars/new").code()+"|"+
			participant.post(t, "/management/circulars", formValues("subject", "x", "body", "y")).code()+"|"+
			participant.post(t, "/management/circulars/preview", formValues("body", "x")).code())
	s.check(t, "… nichts angelegt", "0", circularCount())

	page := writer.get(t, "/management/circulars")
	s.check(t, "Verfasser: Liste, Menüpunkt aktiv, Knopf", "200|1|1", page.code()+"|"+
		has(page.Body, `href="/management/circulars" aria-current="page">Rundmails</a>`)+"|"+has(page.Body, `href="/management/circulars/new"`))
	s.check(t, "Verfasser: /management → Rundmails", "303 /management/circulars", writer.get(t, "/management").codeAndRedirect())
	page = writer.get(t, "/management/circulars/new")
	s.check(t, "Editor lädt Bilder in den eigenen Bereich hoch", "200|1", page.code()+"|"+has(page.Body, `data-upload-url="/management/circulars/upload"`))

	// ---------- Prüfen ----------
	for _, invalid := range []struct{ name, subject, body string }{
		{"leerer Betreff", "", "Text"},
		{"Zeilenumbruch im Betreff", "Hallo\r\nBcc: opfer@example.org", "Text"},
		{"Tabulator im Betreff", "a\tb", "Text"},
		{"Betreff zu lang", strings.Repeat("a", 201), "Text"},
		{"leerer Text", "Betreff", ""},
	} {
		form := formValues("subject", invalid.subject, "body", invalid.body)
		htmx := writer.postHTMX(t, "/management/circulars", form)
		s.check(t, "Anlegen: "+invalid.name+" (HTMX 200 mit Fehler, ohne 422)", "200|1|422",
			htmx.code()+"|"+has(htmx.Body, "field__error")+"|"+writer.post(t, "/management/circulars", form).code())
	}
	s.check(t, "… nichts angelegt", "0", circularCount())
	s.checkTooComplexText(t, writer, "/management/circulars", "body", formValues("subject", "Zu aufwendig"),
		"SELECT count(*) FROM circular_mails WHERE subject='Zu aufwendig'")
	s.checkInvalidCharacters(t, writer, "/management/circulars", "subject", "body", formValues())
	s.check(t, "… nichts angelegt", "0", circularCount())

	preview := writer.post(t, "/management/circulars/preview", formValues("body", "**fett** <script>alert(1)</script>"))
	s.check(t, "Vorschau: fett, ohne Roh-HTML", "200|1|0", preview.code()+"|"+has(preview.Body, "<strong>fett</strong>")+"|"+has(preview.Body, "<script"))

	// ---------- Entwurf mit Bild ----------
	uploaded := writer.upload(t, "/management/circulars/upload", "file", "grafik.png", nil)
	match := mediaIDInJSON.FindStringSubmatch(uploaded.Body)
	if match == nil {
		t.Fatalf("upload ohne ID: %d %s", uploaded.Status, uploaded.Body)
	}
	pictureID := match[1]
	body := "Hallo!\n\n![Plan](/media/" + pictureID + ")\n\n[Zum Event](/events/1)\n\n![Zählbild](https://zaehler.example/pixel.png)"
	draftID := createDraft("Einlass <script>alert(1)</script>", body)
	draftPath := "/management/circulars/" + draftID
	s.check(t, "Entwurf: Status, Verfasser", "draft|RundmailVerfasser",
		s.queryText(t, "SELECT status||'|'||author_name FROM circular_mails WHERE id=$1", draftID))
	page = writer.get(t, draftPath)
	s.check(t, "Editor: Betreff maskiert", "200|0|1", page.code()+"|"+has(page.Body, "<script>alert")+"|"+has(page.Body, "&lt;script&gt;alert"))
	s.check(t, "Editor: Vorschau zeigt fremde Bilder", "1", has(page.Body, `<img src="https://zaehler.example/pixel.png" alt="Zählbild">`))
	page = writer.get(t, "/management/circulars")
	s.check(t, "Liste: Betreff maskiert", "200|0", page.code()+"|"+has(page.Body, "<script>alert"))
	s.check(t, "Mediathek: Verwendung der Rundmail", "/management/circulars/"+draftID,
		s.queryText(t, "SELECT url FROM media_usages WHERE media_id=$1 AND source_type='circulars'", pictureID))
	s.check(t, "Liste: Suche und Statusfilter", "1|0|1",
		has(writer.getHTMX(t, "/management/circulars?q=Einlass").Body, draftPath)+"|"+
			has(writer.getHTMX(t, "/management/circulars?q=gibtsnicht").Body, draftPath)+"|"+
			has(writer.getHTMX(t, "/management/circulars?status=draft").Body, draftPath))
	s.check(t, "Liste: Filter „Gesendet“ ohne Entwurf", "0", has(writer.getHTMX(t, "/management/circulars?status=sent").Body, draftPath))
	page = writer.get(t, "/management/circulars")
	s.check(t, "Liste: Zeilen-Link, „Öffnen“-Knopf mit gleicher Adresse und Löschen für Entwurf", "1|1|1",
		has(page.Body, `class="table__link" href="`+draftPath+`"`)+"|"+has(page.Body, `<a class="btn btn--small" href="`+draftPath+`">Öffnen</a>`)+"|"+
			has(page.Body, `hx-delete="`+draftPath+`"`))

	saved := writer.saveLoaded(t, draftPath, formValues("subject", "Einlass ab 16 Uhr", "body", body+"\n\nBis gleich!"))
	s.check(t, "Speichern (HTMX): Formular und Meldung", "200|1|1", saved.code()+"|"+has(saved.Body, `id="circular-editor"`)+"|"+has(saved.header("HX-Trigger"), "toast"))
	s.check(t, "… gespeichert, Änderung gezählt", "Einlass ab 16 Uhr|1",
		s.queryText(t, "SELECT subject||'|'||edit_count FROM circular_mails WHERE id=$1", draftID))
	s.check(t, "Speichern ohne HTMX → Editor", "303 "+draftPath,
		writer.post(t, draftPath, formValues("subject", "Einlass ab 16 Uhr", "body", body,
			"form_version", writer.formVersion(t, draftPath))).codeAndRedirect())
	invalidUpdate := writer.saveLoaded(t, draftPath, formValues("subject", "a\nb", "body", body))
	s.check(t, "Speichern: Zeilenumbruch abgelehnt", "200|1|Einlass ab 16 Uhr",
		invalidUpdate.code()+"|"+has(invalidUpdate.Body, "field__error")+"|"+s.queryText(t, "SELECT subject FROM circular_mails WHERE id=$1", draftID))
	s.checkInvalidCharacters(t, writer, draftPath, "subject", "body", formValues())
	s.check(t, "… nichts geändert", "Einlass ab 16 Uhr", s.queryText(t, "SELECT subject FROM circular_mails WHERE id=$1", draftID))

	s.testCircularTwoTabs(t, writer, draftPath)
	s.testCircularSavedTogether(t, writerID, pictureID)
	s.checkSubmitLocked(t, "Rundmail schreiben", `id="circular-editor"`, writer.get(t, "/management/circulars/new").Body)
	page = writer.get(t, draftPath)
	for _, form := range []struct{ name, marker string }{
		{"Rundmail bearbeiten", `id="circular-editor"`}, {"Testmail", `action="` + draftPath + `/test-mail"`},
	} {
		s.checkSubmitLocked(t, form.name, form.marker, page.Body)
	}
	s.check(t, "Alle vier Formulare für Empfänger sperren ihren Knopf", "4", strconv.Itoa(strings.Count(page.Body,
		`hx-post="`+draftPath+`/sources" hx-target="#circular-sources" hx-swap="outerHTML" hx-disabled-elt="find button[type=submit]"`)))

	// ---------- Nur Senderecht: lesen, nicht schreiben ----------
	page = sender.get(t, "/management/circulars")
	s.check(t, "Versand: Liste ohne „Rundmail schreiben“", "200|0|1", page.code()+"|"+has(page.Body, `href="/management/circulars/new"`)+"|"+has(page.Body, draftPath))
	s.check(t, "Versand: Liste mit Zeilen-Link und „Öffnen“-Knopf, ohne Löschen", "1|1|0",
		has(page.Body, `class="table__link" href="`+draftPath+`"`)+"|"+has(page.Body, `<a class="btn btn--small" href="`+draftPath+`">Öffnen</a>`)+"|"+has(page.Body, "hx-delete="))
	page = sender.get(t, draftPath)
	s.check(t, "Versand: Entwurf nur lesend", "200|0|1", page.code()+"|"+has(page.Body, `id="circular-editor"`)+"|"+has(page.Body, "Zum Event"))
	confirmation := sender.get(t, draftPath+"/send")
	s.check(t, "Bestätigung: zeigt fremde Bilder und sagt, dass sie als Link ankommen", "200|1|1", confirmation.code()+"|"+
		has(confirmation.Body, `<img src="https://zaehler.example/pixel.png"`)+"|"+has(confirmation.Body, "Bilder von anderen Websites kommen in der Mail als Link an"))
	s.check(t, "Versand: Anlegen, Vorschau, Speichern, Löschen, Testmail verboten", "403|403|403|403|403|403",
		sender.get(t, "/management/circulars/new").code()+"|"+
			sender.post(t, "/management/circulars", formValues("subject", "x", "body", "y")).code()+"|"+
			sender.post(t, "/management/circulars/preview", formValues("body", "x")).code()+"|"+
			sender.postHTMX(t, draftPath, formValues("subject", "x", "body", "y")).code()+"|"+
			sender.deleteHTMX(t, draftPath).code()+"|"+
			sender.postHTMX(t, draftPath+"/test-mail", nil).code())
	s.check(t, "Teilnehmer: Entwurf lesen, speichern, löschen", "403|403|403",
		participant.get(t, draftPath).code()+"|"+participant.postHTMX(t, draftPath, formValues("subject", "x", "body", "y")).code()+"|"+
			participant.deleteHTMX(t, draftPath).code())

	// ---------- Unbekannte Rundmails ----------
	s.check(t, "Unbekannt: lesen, speichern, löschen, Testmail, keine Zahl", "404|404|404|404|404",
		writer.get(t, "/management/circulars/999999").code()+"|"+
			writer.postHTMX(t, "/management/circulars/999999", formValues("subject", "x", "body", "y")).code()+"|"+
			writer.deleteHTMX(t, "/management/circulars/999999").code()+"|"+
			writer.postHTMX(t, "/management/circulars/999999/test-mail", nil).code()+"|"+
			writer.get(t, "/management/circulars/abc").code())

	// ---------- Testmail ----------
	testMailPath := draftPath + "/test-mail"
	s.check(t, "Testmail: Mailserver aus → 503", "503", writer.postHTMX(t, testMailPath, nil).code())
	admin.postHTMX(t, "/admin/settings/mail", mailForm(true))
	s.check(t, "Testmail: ohne öffentliche Adresse → 503", "503", writer.postHTMX(t, testMailPath, nil).code())
	setPublicURL(circularPublicURL)
	s.check(t, "Testmail: eigene Adresse unbestätigt → 422", "422", writer.postHTMX(t, testMailPath, nil).code())
	s.check(t, "… keine Mail", "0", strconv.Itoa(len(fake.Messages())))
	s.exec(t, "UPDATE users SET email_confirmed_at = now() WHERE id=$1", writerID)
	testSent := writer.postHTMX(t, testMailPath, nil)
	s.check(t, "Testmail: Meldung", "204|1", testSent.code()+"|"+has(testSent.header("HX-Trigger"), "Testmail an "+writerEmail+" verschickt"))
	s.check(t, "… genau eine Mail", "1", strconv.Itoa(len(fake.Messages())))
	if received := fake.MessagesTo(writerEmail); len(received) == 1 {
		message := received[0]
		s.check(t, "… nur an die eigene Adresse, ohne Cc und Bcc", writerEmail+"|<"+writerEmail+">||",
			strings.Join(message.Recipients, ",")+"|"+message.Header("To")+"|"+message.Header("Cc")+"|"+message.Header("Bcc"))
		s.check(t, "… Betreff markiert", "[Test] Einlass ab 16 Uhr", message.Header("Subject"))
		s.check(t, "… absolute Adressen im HTML-Teil", "1|1",
			has(message.HTML(), `src="`+circularPublicURL+`/media/`+pictureID+`"`)+"|"+has(message.HTML(), `href="`+circularPublicURL+`/events/1"`))
		s.check(t, "… fremdes Bild nur als Link", "0|1|1", has(message.HTML(), `src="https://zaehler.example`)+"|"+
			has(message.HTML(), `<a href="https://zaehler.example/pixel.png">Zählbild</a>`)+"|"+has(message.Text(), "Zählbild (https://zaehler.example/pixel.png)"))
		s.check(t, "… lesbarer Textteil mit absoluten Adressen", "1|1|0",
			has(message.Text(), "Zum Event ("+circularPublicURL+"/events/1)")+"|"+has(message.Text(), "Plan ("+circularPublicURL+"/media/"+pictureID+")")+
				"|"+has(message.Text(), "]("))
		s.check(t, "… Fußzeile mit Link zu den Benachrichtigungen", "1", has(message.Text(), circularPublicURL+"/account#notifications"))
	} else {
		t.Errorf("testmail fehlt: %d", len(received))
	}
	// Während einer Nutzer-Übernahme ginge die Mail an die übernommene Person
	admin.postHTMX(t, "/admin/users/"+writerID+"/impersonate", nil)
	s.check(t, "Testmail während Übernahme → 403", "403", admin.postHTMX(t, testMailPath, nil).code())
	admin.post(t, "/impersonation/end", nil)
	s.check(t, "… keine weitere Mail", "1", strconv.Itoa(len(fake.Messages())))

	// ---------- Gesendete Rundmails sind schreibgeschützt ----------
	sentID := createDraft("Schon gesendet", "Alt")
	s.exec(t, "UPDATE circular_mails SET status='sent', sent_at=now(), sender_name='Test' WHERE id=$1", sentID)
	sentPath := "/management/circulars/" + sentID
	page = writer.get(t, sentPath)
	s.check(t, "Gesendet: nur lesend", "200|0|1", page.code()+"|"+has(page.Body, `id="circular-editor"`)+"|"+has(page.Body, "Gesendet"))
	s.check(t, "Gesendet: speichern, löschen, Testmail → 409", "409|409|409",
		writer.postHTMX(t, sentPath, formValues("subject", "geändert", "body", "neu")).code()+"|"+
			writer.deleteHTMX(t, sentPath).code()+"|"+writer.postHTMX(t, sentPath+"/test-mail", nil).code())
	s.check(t, "… unverändert", "Schon gesendet", s.queryText(t, "SELECT subject FROM circular_mails WHERE id=$1", sentID))
	s.exec(t, "DELETE FROM circular_mails WHERE id=$1", sentID)

	// ---------- Löschen ----------
	secondID := createDraft("Zweiter Entwurf", "x")
	s.check(t, "GET ändert nichts", "200|1", writer.get(t, "/management/circulars/"+secondID).code()+"|"+
		s.queryText(t, "SELECT count(*) FROM circular_mails WHERE id=$1", secondID))
	deletedRow := writer.deleteHTMX(t, "/management/circulars/"+secondID)
	s.check(t, "Löschen aus der Liste", "200|0", deletedRow.code()+"|"+s.queryText(t, "SELECT count(*) FROM circular_mails WHERE id=$1", secondID))
	s.check(t, "Löschen aus dem Editor → Liste", "/management/circulars",
		writer.deleteHTMX(t, draftPath+"?from=editor").header("HX-Redirect"))
	s.check(t, "… Bild wieder frei", "0", s.queryText(t, "SELECT count(*) FROM media_usages WHERE media_id=$1", pictureID))

	// ---------- Aufräumen ----------
	admin.postHTMX(t, "/admin/settings/mail", mailForm(false))
	setPublicURL(discordPublicURL)
}

// testCircularTwoTabs speichert den Entwurf unter draftPath aus zwei Tabs: Es gilt der erste, der zweite
// bekommt 409. Neue Empfänger machen den offenen Editor nicht alt.
func (s *suite) testCircularTwoTabs(t *testing.T, writer *client, draftPath string) {
	draftID := trailingNumber(draftPath)
	content := func() string {
		return s.queryText(t, "SELECT subject||'|'||body FROM circular_mails WHERE id=$1", draftID)
	}
	previousSubject, previousBody, _ := strings.Cut(content(), "|")
	form := func(subject, version string) url.Values {
		return formValues("subject", subject, "body", previousBody, "form_version", version)
	}

	staleVersion := writer.formVersion(t, draftPath)
	first := writer.postHTMX(t, draftPath, form("Erster Tab", staleVersion))
	s.check(t, "Zwei Tabs: erster speichert", "200", first.code())
	second := writer.postHTMX(t, draftPath, form("Zweiter Tab", staleVersion))
	s.check(t, "Zwei Tabs: zweiter → 409 mit Hinweis, auch ohne HTMX und ohne Stand", "409|1|409|409", second.code()+"|"+
		has(second.Body, "inzwischen")+"|"+writer.post(t, draftPath, form("Zweiter Tab", staleVersion)).code()+"|"+
		writer.postHTMX(t, draftPath, formValues("subject", "Zweiter Tab", "body", "x")).code())
	s.check(t, "… es gilt der erste", "Erster Tab|"+previousBody, content())
	invalid := writer.postHTMX(t, draftPath, form("", staleVersion))
	s.check(t, "Feldfehler: Das Formular behält den alten Stand", "200|1|"+staleVersion,
		invalid.code()+"|"+has(invalid.Body, "field__error")+"|"+formVersionIn(invalid.Body))

	// Das Formular aus der Antwort und neue Empfänger auf derselben Seite
	freshVersion := formVersionIn(first.Body)
	sources := draftPath + "/sources"
	s.check(t, "Empfänger hinzufügen", "200", writer.postHTMX(t, sources, formValues("kind", "team")).code())
	afterSource := writer.postHTMX(t, draftPath, form("Nach neuer Quelle", freshVersion))
	s.check(t, "Offener Editor speichert nach neuer Quelle und Speichern davor", "200", afterSource.code())
	sourceID := s.queryText(t, "SELECT id FROM circular_mail_sources WHERE circular_mail_id=$1", draftID)
	s.check(t, "Empfänger entfernen", "200", writer.deleteHTMX(t, sources+"/"+sourceID).code())
	s.check(t, "Offener Editor speichert nach entfernter Quelle", "200",
		writer.postHTMX(t, draftPath, form(previousSubject, formVersionIn(afterSource.Body))).code())
	s.check(t, "… wieder der alte Inhalt", previousSubject+"|"+previousBody, content())
}

// testCircularSavedTogether lässt die Verwendung in der Mediathek scheitern (Trigger in der Test-Datenbank):
// Dann ist auch die Rundmail nicht angelegt, geändert oder gelöscht. authorID schreibt sie, pictureID ist ein
// Bild der Mediathek.
func (s *suite) testCircularSavedTogether(t *testing.T, authorID, pictureID string) {
	// Direkt am Service: Über HTTP stünde der gewollte Fehler im Log, das am Ende geprüft wird
	ctx, service := context.Background(), s.lockCirculars()
	author := lockCurrentUser(s.lockID(t, "SELECT $1::bigint", authorID), "RundmailVerfasser")
	newsID := s.lockID(t, `INSERT INTO news (title, body, author_name, notifies_on_publish, published_at)
		VALUES ('Alles oder nichts', '![Foto](/media/' || $1 || ')', 'Test', false, now()) RETURNING id`, pictureID)
	withPicture := circulars.Input{Subject: "Alles oder nichts", Body: "![Foto](/media/" + pictureID + ")"}
	circular, err := service.Create(ctx, author, withPicture)
	if err != nil {
		t.Fatalf("rundmail anlegen: %v", err)
	}
	state := func() string {
		return s.queryText(t, `SELECT (SELECT count(*) FROM circular_mails) || '|' || subject || '|' || (SELECT count(*) FROM media_usages
			WHERE source_type = 'circulars' AND source_id = circular_mails.id) FROM circular_mails WHERE id = $1`, circular.ID)
	}
	before := state()
	s.check(t, "Angelegt mit Bild", "Alles oder nichts|1", before[strings.Index(before, "|")+1:])

	changed := circulars.Input{Subject: "Halb gespeichert", Body: "ohne Bild"}
	s.exec(t, "CREATE FUNCTION fail_for_test() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'gewollter Fehler'; END $$")
	s.exec(t, "CREATE TRIGGER fail_for_test BEFORE INSERT OR DELETE ON media_usages FOR EACH ROW EXECUTE FUNCTION fail_for_test()")
	_, createErr := service.Create(ctx, author, withPicture)
	_, newsErr := service.CreateFromNews(ctx, author, newsID)
	_, updateErr := service.Update(ctx, circular.ID, circular.UpdatedAt, changed)
	deleteErr := service.Delete(ctx, circular.ID)
	s.exec(t, "DROP TRIGGER fail_for_test ON media_usages")
	s.exec(t, "DROP FUNCTION fail_for_test()")
	for _, failed := range []struct {
		name string
		err  error
	}{{"Anlegen", createErr}, {"Aus News anlegen", newsErr}, {"Ändern", updateErr}, {"Löschen", deleteErr}} {
		s.check(t, failed.name+" scheitert mit der Verwendung der Bilder", "1", has(outcomeOf(failed.err), "gewollter Fehler"))
	}
	s.check(t, "… nichts davon ist gespeichert", before, state())

	_, updateErr = service.Update(ctx, circular.ID, circular.UpdatedAt, changed)
	s.check(t, "Danach ohne Bild speichern: Verwendung weg", "ok|Halb gespeichert|0", outcomeOf(updateErr)+"|"+state()[strings.Index(before, "|")+1:])
	s.check(t, "Danach löschen", "ok", outcomeOf(service.Delete(ctx, circular.ID)))
	s.exec(t, "DELETE FROM news WHERE id = $1", newsID)
}
