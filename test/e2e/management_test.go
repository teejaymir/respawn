//go:build e2e

package e2e

import (
	"testing"
)

// testManagement prüft die Menübereiche aus Issue #67 und #102: Rechte für /management und
// /admin, Hauptmenü und Seitenmenüs (aria-current, Gruppen nach Rechten), die News in der
// Verwaltung, den Bild-Upload der Editoren dort ohne admin.access (Issue #110), alte Adressen
// mit 301 und das Recht management.access der Rolle Orga aus Migration 0022.
func (s *suite) testManagement(t *testing.T) {
	admin := s.adminClient
	requireID(t, "EV", s.eventID)

	// createMenuRole legt eine Rolle mit den Rechten an, registriert ein Konto, gibt ihm die
	// Rolle und liefert den angemeldeten Client.
	createMenuRole := func(roleName, nickname, email string, permissions ...string) *client {
		roleID := s.queryText(t, "INSERT INTO roles (name) VALUES ($1) RETURNING id", roleName)
		requireID(t, roleName, roleID)
		for _, permission := range permissions {
			s.exec(t, "INSERT INTO role_permissions (role_id, permission) VALUES ($1, $2)", roleID, permission)
		}
		s.registerPlayer(t, nickname, email)
		userID := s.queryText(t, "SELECT id FROM users WHERE email=$1", email)
		requireID(t, nickname, userID)
		s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", userID, roleID)
		return s.loginPlayer(t, email)
	}

	// ---------- Rolle A: nur Verwaltung + Events ----------
	eventManager := createMenuRole("Menütest Eventplanung", "MenueEvents", "menue-events@example.org", "management.access", "events.manage")
	page := eventManager.get(t, "/management/events")
	s.check(t, "Eventplanung: Verwaltung Events", "200", page.code())
	s.check(t, "Eventplanung: Hauptmenü Verwaltung ohne Admin", "1|0", has(page.Body, `href="/management"`)+"|"+has(page.Body, `>Admin</a>`))
	s.check(t, "Eventplanung: Seitenmenü Events aktiv, ohne Locations", "1|0",
		has(page.Body, `href="/management/events" aria-current="page">Events</a>`)+"|"+has(page.Body, `href="/management/locations"`))
	s.check(t, "Eventplanung: /admin verboten", "403", eventManager.get(t, "/admin").code())
	s.check(t, "Eventplanung: /management → Events", "303 /management/events", eventManager.get(t, "/management").codeAndRedirect())
	s.check(t, "Eventplanung: Locations verboten", "403", eventManager.get(t, "/management/locations").code())

	// ---------- Rolle B: Admin + Events, ohne Verwaltung ----------
	adminOnly := createMenuRole("Menütest Adminbereich", "MenueAdmin", "menue-admin@example.org", "admin.access", "events.manage")
	s.check(t, "Adminbereich: Verwaltung verboten", "403", adminOnly.get(t, "/management/events").code())
	page = adminOnly.get(t, "/admin")
	s.check(t, "Adminbereich: /admin erlaubt, kein Verwaltung im Menü", "200|0", page.code()+"|"+has(page.Body, `href="/management"`))

	// ---------- Rolle C: Verwaltung ohne Fachrecht ----------
	accessOnly := createMenuRole("Menütest Nur Zugang", "MenueZugang", "menue-zugang@example.org", "management.access")
	s.check(t, "Nur Zugang: /management verboten", "403", accessOnly.get(t, "/management").code())
	s.check(t, "Nur Zugang: kein Verwaltung im Menü", "0", has(accessOnly.get(t, "/news").Body, `>Verwaltung</a>`))

	// ---------- Ohne Login ----------
	s.check(t, "Anonym: Verwaltung → Login", "1", has(s.anonymous.get(t, "/management/events").redirectURL(), "/login"))
	s.check(t, "Anonym: Systemeinstellung → Login", "1", has(s.anonymous.get(t, "/admin/settings/discord").redirectURL(), "/login"))

	// ---------- Seitenmenü im Admin-Bereich ----------
	page = admin.get(t, "/admin/settings/discord")
	s.check(t, "Admin: System-Gruppe, Discord aktiv", "200|1|1", page.code()+"|"+has(page.Body, `<p class="area-nav__heading">System</p>`)+"|"+
		has(page.Body, `href="/admin/settings/discord" aria-current="page">Discord</a>`))
	newsEditor := createMenuRole("Menütest Redaktion", "MenueRedaktion", "menue-redaktion@example.org", "admin.access", "news.create")
	page = newsEditor.get(t, "/admin")
	s.check(t, "Redaktion: ohne System und Konten", "200|0|0", page.code()+"|"+has(page.Body, `<p class="area-nav__heading">System</p>`)+"|"+
		has(page.Body, `<p class="area-nav__heading">Konten</p>`))

	// ---------- News in der Verwaltung ----------
	welcomeNewsID := s.queryText(t, "SELECT min(id) FROM news")
	requireID(t, "Willkommens-News", welcomeNewsID)
	newsPath, oldNewsPath := "/management/news/"+welcomeNewsID, "/admin/news/"+welcomeNewsID
	// admin.access mit News-Rechten reicht nicht mehr: kein Menüpunkt, keine Seite, keine Version
	adminEditor := createMenuRole("Menütest Redaktion ohne Verwaltung", "MenueAltRedaktion", "menue-alt-redaktion@example.org",
		"admin.access", "news.create", "news.edit", "news.delete")
	page = adminEditor.get(t, "/admin")
	s.check(t, "Ohne Verwaltung: kein News-Link im Admin-Menü", "200|0|0", page.code()+"|"+
		has(page.Body, `href="/admin/news"`)+"|"+has(page.Body, `href="/management/news"`))
	s.check(t, "Ohne Verwaltung: Liste, Formular, Editor, Versionen verboten", "403|403|403|403|403",
		adminEditor.get(t, "/management/news").code()+"|"+adminEditor.get(t, "/management/news/new").code()+"|"+
			adminEditor.get(t, newsPath).code()+"|"+adminEditor.get(t, newsPath+"/versions").code()+"|"+
			adminEditor.get(t, newsPath+"/versions/1").code())
	s.check(t, "Ohne Verwaltung: Anlegen, Vorschau, Löschen, Wiederherstellen verboten", "403|403|403|403",
		adminEditor.post(t, "/management/news", formValues("title", "Verboten", "body", "x", "status", "draft")).code()+"|"+
			adminEditor.post(t, "/management/news/preview", formValues("body", "x")).code()+"|"+
			adminEditor.deleteHTMX(t, newsPath).code()+"|"+
			adminEditor.postHTMX(t, newsPath+"/versions/1/restore", nil).code())

	// Zugang zur Verwaltung mit einem News-Recht: Haupt- und Seitenmenü, Startseite der Verwaltung
	managementEditor := createMenuRole("Menütest Redaktion Verwaltung", "MenueNews", "menue-news@example.org", "management.access", "news.create")
	page = managementEditor.get(t, "/management/news")
	s.check(t, "Redaktion Verwaltung: News-Liste", "200", page.code())
	s.check(t, "Redaktion Verwaltung: Hauptmenü Verwaltung ohne Admin", "1|0",
		has(page.Body, `href="/management" aria-current="page">Verwaltung</a>`)+"|"+has(page.Body, `>Admin</a>`))
	s.check(t, "Redaktion Verwaltung: Seitenmenü News aktiv, ohne Events", "1|0",
		has(page.Body, `href="/management/news" aria-current="page">News</a>`)+"|"+has(page.Body, `href="/management/events"`))
	s.check(t, "Redaktion Verwaltung: /management → News", "303 /management/news", managementEditor.get(t, "/management").codeAndRedirect())
	s.check(t, "Redaktion Verwaltung: ohne news.edit kein Editor", "403", managementEditor.get(t, newsPath).code())
	s.check(t, "Anonym: News-Verwaltung → Login", "/login?return_to=%2Fmanagement%2Fnews", s.anonymous.get(t, "/management/news").redirectURL())

	// ---------- Bild-Upload der Editoren in der Verwaltung (Issue #110) ----------
	editorAreas := []string{"/management/news", "/management/circulars", "/management/sponsors", "/management/tournament-templates"}
	areaPermissions := []string{"management.access", "news.create", "news.edit", "circulars.manage", "sponsors.manage", "tournaments.manage"}

	// Mit media.upload, ohne admin.access: Knopf und Upload in jedem Editor
	uploader := createMenuRole("Menütest Editor-Upload", "MenueUpload", "menue-upload@example.org",
		append([]string{"media.upload"}, areaPermissions...)...)
	// Ohne media.upload: kein Knopf, Upload verboten
	writerOnly := createMenuRole("Menütest Editor ohne Upload", "MenueOhneUpload", "menue-ohne-upload@example.org", areaPermissions...)
	// media.upload ohne Fachrecht: verboten
	uploadWithoutArea := createMenuRole("Menütest Upload ohne Bereich", "MenueNurUpload", "menue-nur-upload@example.org",
		"management.access", "media.upload")
	// Alle Fachrechte und media.upload, aber ohne management.access: verboten
	withoutManagement := createMenuRole("Menütest Upload ohne Verwaltung", "MenueAdminUpload", "menue-admin-upload@example.org",
		"admin.access", "media.upload", "news.create", "news.edit", "circulars.manage", "sponsors.manage", "tournaments.manage")

	for _, area := range editorAreas {
		uploadPath := area + "/upload"
		editorPage := uploader.get(t, area+"/new")
		s.check(t, area+": Editor lädt in den eigenen Bereich hoch", "200|1",
			editorPage.code()+"|"+has(editorPage.Body, `data-upload-url="`+uploadPath+`"`))
		uploaded := uploader.upload(t, uploadPath, "file", "grafik.png", nil)
		match := mediaIDInJSON.FindStringSubmatch(uploaded.Body)
		if match == nil {
			t.Fatalf("%s: upload-antwort ohne ID: %d %s", uploadPath, uploaded.Status, uploaded.Body)
		}
		s.check(t, area+": Upload ohne admin.access", "200|application/json|1",
			uploaded.code()+"|"+uploaded.header("Content-Type")+"|"+has(uploaded.Body, `"markdown":"![grafik](/media/`+match[1]+`)"`))
		s.check(t, area+": Bild in der Mediathek", "1", s.queryText(t, "SELECT count(*) FROM media WHERE id=$1", match[1]))
		// Fehler kommen als Klartext, den der Editor als Meldung zeigt
		wrongType := uploader.upload(t, uploadPath, "file", "text.txt", nil)
		s.check(t, area+": falscher Dateityp als Klartext", "415|text/plain; charset=utf-8",
			wrongType.code()+"|"+wrongType.header("Content-Type"))
		missingFile := uploader.post(t, uploadPath, nil)
		s.check(t, area+": ohne Datei als Klartext", "400|text/plain; charset=utf-8",
			missingFile.code()+"|"+missingFile.header("Content-Type"))

		editorPage = writerOnly.get(t, area+"/new")
		s.check(t, area+": ohne media.upload kein Bild-Knopf", "200|0",
			editorPage.code()+"|"+has(editorPage.Body, "data-upload-url"))
		s.check(t, area+": ohne media.upload kein Upload", "403", writerOnly.upload(t, uploadPath, "file", "grafik.png", nil).code())
		s.check(t, area+": ohne Fachrecht kein Upload", "403", uploadWithoutArea.upload(t, uploadPath, "file", "grafik.png", nil).code())
		s.check(t, area+": ohne management.access kein Upload", "403",
			withoutManagement.upload(t, uploadPath, "file", "grafik.png", nil).code())
		anonymousUpload := s.anonymous.upload(t, uploadPath, "file", "grafik.png", nil)
		s.check(t, area+": anonym → Login", "303|1", anonymousUpload.code()+"|"+has(anonymousUpload.redirectURL(), "/login"))
	}
	s.check(t, "Editor-Upload: Mediathek bleibt hinter admin.access", "403|403",
		uploader.get(t, "/admin/media").code()+"|"+uploader.upload(t, "/admin/media", "file", "grafik.png", nil).code())
	s.check(t, "Artikel-Editor lädt weiter in die Mediathek hoch", "1",
		has(admin.get(t, "/admin/articles/new").Body, `data-upload-url="/admin/media"`))

	// ---------- Alte Adressen ----------
	s.check(t, "Alt: Event-Seite mit Query", "301 /management/events/"+s.eventID+"?x=1", admin.get(t, "/admin/events/"+s.eventID+"?x=1").codeAndRedirect())
	s.check(t, "Alt: Keycloak", "301 /admin/settings/keycloak", admin.get(t, "/admin/keycloak").codeAndRedirect())
	s.check(t, "Alt: Discord", "301 /admin/settings/discord", admin.get(t, "/admin/discord").codeAndRedirect())
	s.check(t, "Alt: POST wird nicht umgeleitet", "404", admin.post(t, "/admin/events/new", formValues("name", "Menütest")).code())
	s.check(t, "Alt: News-Liste", "301 /management/news", admin.get(t, "/admin/news").codeAndRedirect())
	s.check(t, "Alt: News-Editor und Versionsvergleich", "301 "+newsPath+"|301 "+newsPath+"/versions/1",
		admin.get(t, oldNewsPath).codeAndRedirect()+"|"+admin.get(t, oldNewsPath+"/versions/1").codeAndRedirect())
	s.check(t, "Alt: News-POST wird nicht umgeleitet", "404",
		admin.post(t, "/admin/news", formValues("title", "Alte Adresse", "body", "x", "status", "draft")).code())

	// ---------- Migration 0022 ----------
	s.check(t, "Orga hat management.access", "1",
		s.queryText(t, "SELECT count(*) FROM role_permissions rp JOIN roles r ON r.id=rp.role_id WHERE r.name='Orga' AND rp.permission='management.access'"))
}
