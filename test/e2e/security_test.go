//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// testSecurity prüft Sicherheits-Header und CSP, den Berichts-Endpunkt, die
// Größengrenze für Anfragen, fehlende Verzeichnislisten und die Seitenzahl-Kappung.
func (s *suite) testSecurity(t *testing.T) {
	anonymous := s.anonymous
	if anonymous == nil {
		t.Fatalf("sitzung fehlt – vorige bereiche fehlgeschlagen")
	}

	// ---------- Header ----------
	pages := map[string]response{
		"Startseite": anonymous.get(t, "/"),
		"404-Seite":  anonymous.get(t, "/gibt-es-nicht"),
		"statisches": anonymous.get(t, "/static/css/main.css"),
	}
	for name, page := range pages {
		s.check(t, name+": CSP Skripte", "1", has(page.header("Content-Security-Policy"), "script-src 'self' 'sha256-"))
		s.check(t, name+": CSP frame-ancestors", "1", has(page.header("Content-Security-Policy"), "frame-ancestors 'none'"))
		s.check(t, name+": CSP report-uri", "1", has(page.header("Content-Security-Policy"), "report-uri /csp-report"))
		s.check(t, name+": nosniff", "nosniff", page.header("X-Content-Type-Options"))
		s.check(t, name+": X-Frame-Options", "DENY", page.header("X-Frame-Options"))
		s.check(t, name+": Referrer-Policy", "strict-origin-when-cross-origin", page.header("Referrer-Policy"))
		// Kennzeichen der App: Daran erkennt der Service Worker die Fehlerseite eines Proxys
		s.check(t, name+": Respawn-App", "1", page.header("Respawn-App"))
	}

	// ---------- Keine Verzeichnislisten ----------
	s.check(t, "/static/ ohne Liste", "404", anonymous.get(t, "/static/").code())
	s.check(t, "/static/css/ ohne Liste", "404", anonymous.get(t, "/static/css/").code())
	s.check(t, "Datei weiterhin erreichbar", "200", anonymous.get(t, "/static/css/main.css").code())

	// ---------- CSP-Bericht ----------
	report := `{"csp-report":{"document-uri":"http://example.test/","violated-directive":"script-src","blocked-uri":"inline","source-file":"http://example.test/","line-number":3}}`
	reportRequest, err := http.NewRequest(http.MethodPost, s.baseURL+"/csp-report", strings.NewReader(report))
	if err != nil {
		t.Fatal(err)
	}
	reportRequest.Header.Set("Content-Type", "application/csp-report")
	s.check(t, "CSP-Bericht angenommen", "204", anonymous.do(t, reportRequest).code())
	s.check(t, "… im Log", "1", has(appLog.String(), "csp violation"))
	brokenRequest, err := http.NewRequest(http.MethodPost, s.baseURL+"/csp-report", strings.NewReader("not json"))
	if err != nil {
		t.Fatal(err)
	}
	s.check(t, "CSP-Bericht ungültig", "400", anonymous.do(t, brokenRequest).code())

	// ---------- Größengrenze ----------
	oversizedBody := strings.Repeat("a", 3<<20)
	oversizedRequest, err := http.NewRequest(http.MethodPost, s.baseURL+"/login", strings.NewReader(oversizedBody))
	if err != nil {
		t.Fatal(err)
	}
	oversizedRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	s.check(t, "3 MiB Anfrage abgelehnt", "413", anonymous.do(t, oversizedRequest).code())

	// ---------- Seitenzahl ----------
	s.check(t, "riesige Seitenzahl", "200", anonymous.get(t, "/news?page=99999999999999999999").code())

	// ---------- Weitere Negativtests ----------
	if s.adminClient == nil || s.gastClient == nil || s.landscapeMediaID == "" {
		t.Fatalf("sitzungen oder bilder fehlen – vorige bereiche fehlgeschlagen")
	}
	s.testSecurityEscaping(t)
	s.testSecurityCSRF(t)
	s.testSecurityAccess(t)
	s.testSecurityDrafts(t)
	s.testSecurityRedirects(t)
	s.testSecurityTournaments(t)
	s.testSecurityUploads(t)
}

// xssPayloadScript und xssPayloadAttribute sind die Angriffstexte, die als Namen
// und Titel gespeichert werden; xssName kombiniert beide in einem Wert.
const (
	xssPayloadScript    = `<script>alert(1)</script>`
	xssPayloadAttribute = `"><img src=x onerror=alert(1)>`
	xssName             = xssPayloadScript + " " + xssPayloadAttribute
)

// sendWithHeaders sendet eine POST-Anfrage ohne Formular, aber mit zusätzlichen
// Headern (z. B. Sec-Fetch-Site oder Origin), um Cross-Site-Anfragen nachzustellen.
func (c *client) sendWithHeaders(t *testing.T, path string, headers map[string]string) response {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, c.suite.baseURL+path, nil)
	if err != nil {
		t.Fatalf("anfrage POST %s bauen: %v", path, err)
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	return c.do(t, request)
}

// checkNoRawPayload prüft, dass eine Seite die Angriffstexte nur maskiert zeigt:
// weder das rohe Skript-Tag noch das ausbrechende Attribut kommen vor.
func (s *suite) checkNoRawPayload(t *testing.T, name, page string) {
	t.Helper()
	s.check(t, name+": kein rohes <script>", "0", has(page, "<script>alert(1)"))
	s.check(t, name+": kein ausbrechendes Attribut", "0", has(page, `"><img src=x`))
	s.check(t, name+": kein rohes <img>", "0", has(page, "<img src=x"))
}

// ---------- Escaping ----------

// testSecurityEscaping prüft Titel und Namen mit Skript-Texten (News, Album, Event,
// Location, Sponsor, Nickname) auf öffentlichen und Admin-Seiten samt hx-confirm,
// dazu Markdown-Inhalt und die Website-Prüfung bei Sponsoren.
func (s *suite) testSecurityEscaping(t *testing.T) {
	anonymous, admin := s.anonymous, s.adminClient

	// ---------- News ----------
	admin.postHTMX(t, "/management/news", formValues("title", xssName, "body", "Text", "status", "published"))
	newsID := s.queryText(t, "SELECT id FROM news WHERE title=$1", xssName)
	requireID(t, "XSS-News", newsID)
	publicNews := anonymous.get(t, "/news").Body + anonymous.get(t, "/news/"+newsID).Body
	s.checkNoRawPayload(t, "News öffentlich", publicNews)
	s.check(t, "News öffentlich: maskierter Titel", "1", has(publicNews, "&lt;script&gt;alert(1)"))
	adminNews := admin.get(t, "/management/news").Body + admin.get(t, "/management/news/"+newsID).Body
	s.checkNoRawPayload(t, "News Admin (inkl. hx-confirm)", adminNews)
	s.check(t, "News Admin: maskierter Titel", "1", has(adminNews, "&lt;script&gt;alert(1)"))

	// ---------- Album ----------
	admin.postHTMX(t, "/admin/gallery", formValues("title", xssName, "status", "published"))
	albumID := s.queryText(t, "SELECT id FROM gallery_albums WHERE title=$1", xssName)
	requireID(t, "XSS-Album", albumID)
	admin.postHTMX(t, "/admin/gallery/"+albumID+"/items", formValues("media_id", s.landscapeMediaID))
	publicAlbum := anonymous.get(t, "/gallery").Body + anonymous.get(t, "/gallery/"+albumID).Body
	s.checkNoRawPayload(t, "Album öffentlich", publicAlbum)
	s.check(t, "Album öffentlich: maskierter Titel", "1", has(publicAlbum, "&lt;script&gt;alert(1)"))
	adminAlbum := admin.get(t, "/admin/gallery").Body + admin.get(t, "/admin/gallery/"+albumID).Body
	s.checkNoRawPayload(t, "Album Admin (inkl. hx-confirm)", adminAlbum)

	// ---------- Event ----------
	admin.postHTMX(t, "/management/events", formValues("name", xssName, "starts_at", "2031-08-10T18:00", "ends_at", "2031-08-12T14:00",
		"max_participants", "10", "min_age", "0", "max_tournament_tokens", "0", "has_entry_fee", "0"))
	securityEventID := s.queryText(t, "SELECT id FROM events WHERE name=$1", xssName)
	requireID(t, "XSS-Event", securityEventID)
	publicEvents := anonymous.get(t, "/").Body + anonymous.get(t, "/events").Body + anonymous.get(t, "/events/"+securityEventID).Body
	s.checkNoRawPayload(t, "Event öffentlich", publicEvents)
	s.check(t, "Event öffentlich: maskierter Name", "1", has(publicEvents, "&lt;script&gt;alert(1)"))
	adminEvents := admin.get(t, "/management/events").Body + admin.get(t, "/management/events/"+securityEventID).Body
	s.checkNoRawPayload(t, "Event Admin (inkl. hx-confirm)", adminEvents)

	// ---------- Location ----------
	admin.postHTMX(t, "/management/locations", formValues("name", xssName, "street", "Hauptstrasse 12", "postal_code", "49074", "city", "Osnabrueck"))
	locationID := s.queryText(t, "SELECT id FROM locations WHERE name=$1", xssName)
	requireID(t, "XSS-Location", locationID)
	adminLocations := admin.get(t, "/management/locations").Body + admin.get(t, "/management/locations/"+locationID).Body
	s.checkNoRawPayload(t, "Location Admin (inkl. hx-confirm)", adminLocations)
	s.check(t, "Location Admin: maskierter Name", "1", has(adminLocations, "&lt;script&gt;alert(1)"))

	// ---------- Sponsor ----------
	admin.postHTMX(t, "/management/sponsors", formValues("name", xssName, "is_active", "on"))
	sponsorID := s.queryText(t, "SELECT id FROM sponsors WHERE name=$1", xssName)
	requireID(t, "XSS-Sponsor", sponsorID)
	adminSponsors := admin.get(t, "/management/sponsors").Body + admin.get(t, "/management/sponsors/"+sponsorID).Body
	s.checkNoRawPayload(t, "Sponsor Admin (inkl. hx-confirm)", adminSponsors)
	s.check(t, "Sponsor Admin: maskierter Name", "1", has(adminSponsors, "&lt;script&gt;alert(1)"))
	// Active sponsors also appear in the public sidebar: escaped there too
	publicSponsorPages := anonymous.get(t, "/news").Body + anonymous.get(t, "/").Body
	s.checkNoRawPayload(t, "Sponsor öffentlich (Seitenleiste)", publicSponsorPages)
	s.check(t, "Sponsor öffentlich: maskierter Name", "1", has(publicSponsorPages, "&lt;script&gt;alert(1)"))

	// ---------- Sponsor-Website ----------
	javascriptSite := admin.postHTMX(t, "/management/sponsors", formValues("name", "Skriptlink Sponsor", "website_url", "javascript:alert(1)", "is_active", "on"))
	s.check(t, "Sponsor-Website javascript: abgelehnt", "1|0",
		has(javascriptSite.Body, "mit http:// oder https://")+"|"+s.queryText(t, "SELECT count(*) FROM sponsors WHERE name='Skriptlink Sponsor'"))
	s.check(t, "Sponsor-Website: kein javascript:-Link in der Antwort", "0", has(javascriptSite.Body, `href="javascript:`))

	// ---------- Nickname ----------
	registration := anonymous.register(t,
		withValues(profileForm("<b>xss</b>", "xss-nick@example.org"), "password", "passwort123", "password_confirm", "passwort123"))
	if s.queryText(t, "SELECT count(*) FROM users WHERE email='xss-nick@example.org'") == "0" {
		s.check(t, "Nickname mit HTML abgelehnt (422)", "422", registration.code())
	} else {
		nicknameID := s.queryText(t, "SELECT id FROM users WHERE email='xss-nick@example.org'")
		nicknamePages := admin.get(t, "/admin/users?q=xss").Body + admin.get(t, "/admin/users/"+nicknameID).Body
		s.check(t, "Nickname Admin: kein rohes <b>", "0", has(nicknamePages, "<b>xss</b>"))
		s.check(t, "Nickname Admin: maskiert", "1", has(nicknamePages, "&lt;b&gt;xss&lt;/b&gt;"))
	}

	// ---------- Markdown ----------
	markdownBody := "[klick](javascript:alert(1))\n\n<script>alert(2)</script>\n\n<img src=x onerror=alert(3)>\n\nNormaler Text"
	admin.postHTMX(t, "/management/news", formValues("title", "Markdown-Angriff", "body", markdownBody, "status", "published"))
	markdownNewsID := s.queryText(t, "SELECT id FROM news WHERE title='Markdown-Angriff'")
	requireID(t, "Markdown-News", markdownNewsID)
	markdownPage := anonymous.get(t, "/news/"+markdownNewsID).Body
	s.check(t, "Markdown: Seite gerendert", "1", has(markdownPage, "Normaler Text"))
	s.check(t, "Markdown: kein javascript:-Link", "0", has(markdownPage, `href="javascript:`))
	s.check(t, "Markdown: kein rohes <script>", "0", has(markdownPage, "<script>alert(2)"))
	// The sponsor sidebar of every public page shows the (escaped) name of the XSS sponsor from above,
	// which contains the harmless text "onerror=" – only the content of the page counts here
	markdownContent := strings.Replace(markdownPage, sidebarOf(markdownPage), "", 1)
	s.check(t, "Markdown: kein onerror=", "0", has(markdownContent, "onerror="))
}

// ---------- CSRF ----------

// testSecurityCSRF prüft, dass Cross-Site-Anfragen mit Sitzung abgelehnt werden
// und die Sitzung dabei erhalten bleibt, und dass /csp-report die Ausnahme bleibt.
// Legt Sicherheit1–4 an (Passwort passwort123).
func (s *suite) testSecurityCSRF(t *testing.T) {
	for i := 1; i <= 4; i++ {
		number := string(rune('0' + i))
		s.registerPlayer(t, "Sicherheit"+number, "sicherheit"+number+"@example.org")
	}
	victim := s.loginPlayer(t, "sicherheit3@example.org")
	s.check(t, "CSRF: Sitzung steht", "200", victim.get(t, "/account").code())

	s.check(t, "Logout mit Sec-Fetch-Site cross-site → 403", "403",
		victim.sendWithHeaders(t, "/logout", map[string]string{"Sec-Fetch-Site": "cross-site"}).code())
	s.check(t, "… Sitzung bleibt", "200", victim.get(t, "/account").code())
	s.check(t, "Logout mit fremdem Origin → 403", "403",
		victim.sendWithHeaders(t, "/logout", map[string]string{"Origin": "https://evil.example"}).code())
	s.check(t, "… Sitzung bleibt", "200", victim.get(t, "/account").code())
	cspReport, err := http.NewRequest(http.MethodPost, s.baseURL+"/csp-report", strings.NewReader(`{"csp-report":{"violated-directive":"script-src","blocked-uri":"inline"}}`))
	if err != nil {
		t.Fatal(err)
	}
	cspReport.Header.Set("Content-Type", "application/csp-report")
	cspReport.Header.Set("Origin", "null")
	cspReport.Header.Set("Sec-Fetch-Site", "cross-site")
	s.check(t, "CSP-Bericht mit Origin null → 204 (Ausnahme)", "204", s.anonymous.do(t, cspReport).code())
	s.check(t, "Logout mit Sec-Fetch-Site same-origin → 303", "303",
		victim.sendWithHeaders(t, "/logout", map[string]string{"Sec-Fetch-Site": "same-origin"}).code())
}

// ---------- Zugriffsmatrix ----------

// testSecurityAccess prüft, dass ein Teilnehmer keine Admin-Seite und keine
// Verwaltungsaktion erreicht, Anonyme zum Login geleitet werden und eine Rolle mit
// nur admin.access und news.edit weder Nutzer noch Rollen sieht.
func (s *suite) testSecurityAccess(t *testing.T) {
	anonymous, admin, participant := s.anonymous, s.adminClient, s.gastClient

	// ---------- Teilnehmer ----------
	for _, path := range []string{"/admin", "/admin/users", "/admin/users/new", "/admin/roles", "/management/news", "/management/news/new",
		"/management/circulars", "/management/circulars/new", "/management/circular-groups",
		"/admin/articles", "/admin/media", "/admin/gallery", "/admin/team", "/management/events", "/management/locations",
		"/management/sponsors", "/management/sponsor-levels", "/management/tournament-templates", "/admin/settings/appearance", "/admin/settings/keycloak", "/admin/settings/mail", "/admin/security"} {
		s.check(t, "Teilnehmer: GET "+path, "403", participant.get(t, path).code())
	}
	s.check(t, "Teilnehmer: POST /management/news", "403", participant.post(t, "/management/news", formValues("title", "Verbotene News", "body", "x", "status", "draft")).code())
	s.check(t, "Teilnehmer: DELETE /admin/users/1", "403", participant.deleteHTMX(t, "/admin/users/1").code())
	if s.eventID != "" {
		seatsPath := "/management/events/" + s.eventID + "/seats"
		s.check(t, "Teilnehmer: Platzvergabe zuweisen, sperren, alle freigeben", "403|403|403",
			participant.postHTMX(t, seatsPath, formValues("user_id", s.gastID, "seat", "A-01")).code()+"|"+
				participant.postHTMX(t, seatsPath+"/blocks", formValues("seat", "A-01")).code()+"|"+
				participant.deleteHTMX(t, seatsPath).code())
	}
	s.check(t, "Teilnehmer: POST impersonate", "403", participant.post(t, "/admin/users/1/impersonate", nil).code())
	s.check(t, "Teilnehmer: keine News angelegt", "0", s.queryText(t, "SELECT count(*) FROM news WHERE title='Verbotene News'"))

	// ---------- Anonym ----------
	s.check(t, "Anonym: /admin → Login mit Rücksprung", "/login?return_to=%2Fadmin", anonymous.get(t, "/admin").redirectURL())
	s.check(t, "Anonym: /account/complete → Login mit Rücksprung", "/login?return_to=%2Faccount%2Fcomplete", anonymous.get(t, "/account/complete").redirectURL())
	s.check(t, "Anonym: POST /account/complete → Login", "303", anonymous.post(t, "/account/complete", nil).code())

	// ---------- Redaktion mit nur management.access und news.edit ----------
	roleRedirect := admin.post(t, "/admin/roles", formValues("name", "Nur News", "color", "#336699",
		"permissions", "management.access", "permissions", "news.edit")).redirectURL()
	editorRoleID := s.queryText(t, "SELECT id FROM roles WHERE name='Nur News'")
	requireID(t, "Rolle Nur News", editorRoleID)
	s.check(t, "Rolle Nur News angelegt", "/admin/roles/"+editorRoleID, roleRedirect)
	admin.post(t, "/admin/users", withValues(profileForm("Nur News", "nurnews@example.org"),
		"password", "passwort123", "is_active", "on", "roles", editorRoleID))
	newsEditor := s.loginPlayer(t, "nurnews@example.org")
	s.check(t, "Redaktion: Admin-Bereich verboten", "403", newsEditor.get(t, "/admin").code())
	s.check(t, "Redaktion: /management → News", "303 /management/news", newsEditor.get(t, "/management").codeAndRedirect())
	s.check(t, "Redaktion: News-Verwaltung", "200", newsEditor.get(t, "/management/news").code())
	welcomeNewsID := s.queryText(t, "SELECT min(id) FROM news")
	requireID(t, "Willkommens-News", welcomeNewsID)
	s.check(t, "Redaktion: Editor, Versionsliste und Vergleich ohne admin.access", "200|200|200",
		newsEditor.get(t, "/management/news/"+welcomeNewsID).code()+"|"+
			newsEditor.getHTMX(t, "/management/news/"+welcomeNewsID+"/versions").code()+"|"+
			newsEditor.get(t, "/management/news/"+welcomeNewsID+"/versions/1").code())
	s.check(t, "Redaktion: ohne news.create und news.delete", "403|403",
		newsEditor.get(t, "/management/news/new").code()+"|"+newsEditor.deleteHTMX(t, "/management/news/"+welcomeNewsID).code())
	s.check(t, "Redaktion: Nutzer verboten", "403", newsEditor.get(t, "/admin/users").code())
	s.check(t, "Redaktion: Rollen verboten", "403", newsEditor.get(t, "/admin/roles").code())
	s.check(t, "Redaktion: Events verboten", "403", newsEditor.get(t, "/management/events").code())
	s.check(t, "Redaktion: Übernehmen verboten", "403", newsEditor.post(t, "/admin/users/1/impersonate", nil).code())
}

// ---------- Entwürfe ----------

// testSecurityDrafts prüft, dass Entwürfe nirgends für Anonyme auftauchen – auch
// nicht in den Listen, die die Einzelseiten-Tests (News, Galerie, Artikel) nicht prüfen.
func (s *suite) testSecurityDrafts(t *testing.T) {
	anonymous, admin := s.anonymous, s.adminClient

	admin.postHTMX(t, "/management/news", formValues("title", "Sicherheitsentwurf News", "body", "geheim", "status", "draft"))
	draftNewsID := s.queryText(t, "SELECT id FROM news WHERE title='Sicherheitsentwurf News'")
	requireID(t, "Entwurf News", draftNewsID)
	s.check(t, "Entwurf News: Einzelseite anonym", "404", anonymous.get(t, "/news/"+draftNewsID).code())
	s.check(t, "Entwurf News: nicht in Liste (auch HTMX, Startseite)", "0|0|0",
		has(anonymous.get(t, "/news").Body, "Sicherheitsentwurf News")+"|"+has(anonymous.getHTMX(t, "/news").Body, "Sicherheitsentwurf News")+"|"+
			has(anonymous.get(t, "/").Body, "Sicherheitsentwurf News"))

	admin.postHTMX(t, "/admin/articles", formValues("title", "Sicherheitsentwurf Artikel", "slug", "sicherheitsentwurf", "status", "draft", "placement", "none"))
	s.check(t, "Entwurf Artikel: anonym", "404", anonymous.get(t, "/articles/sicherheitsentwurf").code())
	s.check(t, "Entwurf Artikel: nicht in der Übersicht", "0", has(anonymous.get(t, "/info").Body, "Sicherheitsentwurf Artikel"))

	admin.postHTMX(t, "/admin/gallery", formValues("title", "Sicherheitsentwurf Album", "status", "draft"))
	draftAlbumID := s.queryText(t, "SELECT id FROM gallery_albums WHERE title='Sicherheitsentwurf Album'")
	requireID(t, "Entwurf Album", draftAlbumID)
	admin.postHTMX(t, "/admin/gallery/"+draftAlbumID+"/items", formValues("media_id", s.landscapeMediaID))
	s.check(t, "Entwurf Album: Einzelbild anonym", "404", anonymous.get(t, "/gallery/"+draftAlbumID+"/1").code())
	s.check(t, "Entwurf Album: nicht in der Galerie", "0", has(anonymous.get(t, "/gallery").Body, "Sicherheitsentwurf Album"))
}

// ---------- Weiterleitungen ----------

// testSecurityRedirects prüft, dass der Rücksprung nach dem Login nur eigene
// Pfade zulässt (kein Open Redirect).
func (s *suite) testSecurityRedirects(t *testing.T) {
	anonymous := s.anonymous
	page := anonymous.get(t, "/login?return_to=https://evil.example").Body
	s.check(t, "Login-Formular: fremde Adresse als Rücksprung", "0|1",
		has(page, "evil.example")+"|"+has(page, `name="return_to" value="/"`))
	s.check(t, "Login-Formular: //-Adresse", "0", has(anonymous.get(t, "/login?return_to=//evil.example").Body, "evil.example"))

	// Browser lassen Tabulator und Zeilenumbruch in einer Adresse weg: aus „/<Tab>/evil.example“ wird „//evil.example“
	for _, returnTo := range []string{"//evil.example", `/\evil.example`, "https://evil.example", "javascript:alert(1)",
		"/\t/evil.example", "/\n/evil.example", "https:evil.example"} {
		freshClient := s.newClient(t)
		s.check(t, fmt.Sprintf("Login-Rücksprung %q → /", returnTo), "303 /",
			freshClient.post(t, "/login", formValues("email", "sicherheit1@example.org", "password", "passwort123", "return_to", returnTo)).codeAndRedirect())
	}
	freshClient := s.newClient(t)
	s.check(t, "Login-Rücksprung eigener Pfad bleibt", "/events",
		freshClient.post(t, "/login", formValues("email", "sicherheit1@example.org", "password", "passwort123", "return_to", "/events")).redirectURL())
}

// ---------- Turniere ----------

// testSecurityTournaments prüft, dass Teilnehmer ohne Platz im Team bzw. Spiel
// fremde Teams nicht verändern und keine Ergebnisse melden können. Sicherheit1 und 2
// sind im Team, Sicherheit3 steht außen.
func (s *suite) testSecurityTournaments(t *testing.T) {
	orga := s.orgaClient
	state := &s.tournament
	if orga == nil || state.duelVersionID == "" || state.doublesVersionID == "" {
		t.Fatalf("orga-sitzung oder turniervorlagen fehlen – vorige bereiche fehlgeschlagen")
	}
	playerIDs := s.listIDs(t, "SELECT id FROM users WHERE email LIKE 'sicherheit_@example.org' ORDER BY email")
	if len(playerIDs) != 4 {
		t.Fatalf("setup kaputt: sicherheits-spieler=%v", playerIDs)
	}
	captainID, memberID := playerIDs[0], playerIDs[1]
	outsider := s.loginPlayer(t, "sicherheit3@example.org")
	member := s.loginPlayer(t, "sicherheit2@example.org")
	// Wie in testImpersonation: die Orga-Sitzung neu anmelden, falls sie gerade endete
	orga.post(t, "/login", formValues("email", "lisa@example.org", "password", "passwort123"))

	eventID := s.createEvent(t, "Sicherheitsparty", "max_participants=50&min_age=0&max_tournament_tokens=20")
	requireID(t, "Sicherheitsparty", eventID)
	for _, userID := range playerIDs {
		s.addAttendee(t, eventID, userID, "paid")
	}

	// ---------- Team in der Anmeldephase ----------
	teamTournamentID := s.createTournament(t, eventID, state.doublesVersionID, "Sicherheits Team Cup", "2030-08-11T12:00", "4", "0")
	teamID := s.queryText(t, "INSERT INTO tournament_teams (tournament_id, name, captain_user_id, join_password) VALUES ($1, 'Innen', $2, 'Abcdefgh') RETURNING id", teamTournamentID, captainID)
	s.exec(t, "INSERT INTO tournament_entries (tournament_id, team_id, event_id, user_id, tokens_paid) VALUES ($1, $2, $3, $4, 0), ($1, $2, $3, $5, 0)",
		teamTournamentID, teamID, eventID, captainID, memberID)
	teamURL := publicTournamentsURL(eventID) + "/" + teamTournamentID + "/teams/" + teamID
	passwordQuery := "SELECT join_password FROM tournament_teams WHERE id=$1"
	entryCountQuery := "SELECT count(*) FROM tournament_entries WHERE team_id=$1"

	s.check(t, "Außenstehender entfernt Kapitän → Fehler", "1", boolText(outsider.deleteHTMX(t, teamURL+"/members/"+captainID).Status >= 400))
	s.check(t, "… Team unverändert", "2", s.queryText(t, entryCountQuery, teamID))
	s.check(t, "Außenstehender entfernt Mitglied → Fehler", "1", boolText(outsider.deleteHTMX(t, teamURL+"/members/"+memberID).Status >= 400))
	s.check(t, "… Team unverändert", "2", s.queryText(t, entryCountQuery, teamID))
	s.check(t, "Außenstehender erzeugt Team-Passwort → Fehler", "1", boolText(outsider.postHTMX(t, teamURL+"/password", nil).Status >= 400))
	s.check(t, "… Passwort unverändert", "Abcdefgh", s.queryText(t, passwordQuery, teamID))
	s.check(t, "Mitglied (kein Kapitän) erzeugt Team-Passwort → Fehler", "1|Abcdefgh",
		boolText(member.postHTMX(t, teamURL+"/password", nil).Status >= 400)+"|"+s.queryText(t, passwordQuery, teamID))
	s.check(t, "Anonym entfernt Mitglied → Login", "1", boolText(s.anonymous.deleteHTMX(t, teamURL+"/members/"+memberID).header("HX-Redirect") != ""))

	// ---------- Spiel im laufenden Turnier ----------
	duelTournamentID := s.createTournament(t, eventID, state.duelVersionID, "Sicherheits Duell", "2030-08-11T13:00", "4", "0")
	s.addSoloTeam(t, duelTournamentID, eventID, captainID, "0")
	s.addSoloTeam(t, duelTournamentID, eventID, memberID, "0")
	orga.postHTMX(t, managementTournamentsURL(eventID)+"/"+duelTournamentID+"/start", nil)
	s.check(t, "Duell gestartet", "running", s.tournamentStatus(t, duelTournamentID))
	matchID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1", duelTournamentID)
	requireID(t, "Sicherheits-Spiel", matchID)
	reportURL := publicTournamentsURL(eventID) + "/" + duelTournamentID + "/matches/" + matchID + "/report"
	reportForm := curlForm(t, "own_score=5&opponent_score=0")
	s.check(t, "Außenstehender meldet Ergebnis → Fehler", "1", boolText(s.postMatchWithoutPage(t, outsider, reportURL, reportForm).Status >= 400))
	s.check(t, "… Spiel unverändert", "pending|0",
		s.queryText(t, "SELECT status FROM tournament_matches WHERE id=$1", matchID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE id=$1 AND score1 IS NOT NULL", matchID))
	s.check(t, "Anonym meldet Ergebnis → Login", "1", boolText(s.anonymous.postHTMX(t, reportURL, reportForm).header("HX-Redirect") != ""))
}

// ---------- Uploads ----------

// testSecurityUploads prüft, dass SVG-Dateien (können Skripte enthalten) von der
// Mediathek abgelehnt und nicht gespeichert werden.
func (s *suite) testSecurityUploads(t *testing.T) {
	admin := s.adminClient
	mediaCountQuery := "SELECT count(*) FROM media"
	countBefore := s.queryText(t, mediaCountQuery)

	s.check(t, "SVG-Upload abgelehnt", "415", admin.upload(t, "/admin/media", "file", "evil.svg", nil).code())
	admin.uploadHTMX(t, "/admin/media", "file", "evil.svg", nil) // HTMX meldet den Fehler als Toast (Status 200)
	s.check(t, "… nichts gespeichert", countBefore, s.queryText(t, mediaCountQuery))
	s.check(t, "… keine SVG-Zeile", "0", s.queryText(t, "SELECT count(*) FROM media WHERE filename ILIKE '%.svg'"))
	s.check(t, "Upload ohne Anmeldung abgelehnt", "1", boolText(s.anonymous.upload(t, "/admin/media", "file", "evil.svg", nil).Status >= 300))
}
