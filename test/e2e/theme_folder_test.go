//go:build e2e

package e2e

import (
	"context"
	"io/fs"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"respawn/internal/app"
	"respawn/internal/mail/mailtest"
)

// startThemeApp startet eine zweite App mit THEME_DIR auf derselben Datenbank (Sitzungen gelten
// dort auch) und liefert eine Suite, die auf sie zeigt, samt ihrem Log. Sie endet mit dem Test.
func (s *suite) startThemeApp(t *testing.T, themeDirectory string) (*suite, *lockedBuffer) {
	t.Helper()
	themeConfig := s.appConfig
	themeConfig.ThemeDirectory = themeDirectory
	themeLog := &lockedBuffer{}
	themeApplication, err := app.New(context.Background(), themeConfig, slog.New(slog.NewTextHandler(themeLog, nil)))
	if err != nil {
		t.Fatalf("app mit theme-ordner starten: %v", err)
	}
	// Cleanups laufen rückwärts: erst der Server, dann die App
	t.Cleanup(themeApplication.Close)
	themeServer := httptest.NewServer(themeApplication.Handler)
	t.Cleanup(themeServer.Close)
	themeSuite := *s
	themeSuite.baseURL = themeServer.URL
	return &themeSuite, themeLog
}

// themeStylesheetPath liefert die Adresse der theme.css aus dem Seitenkopf; leer, wenn keine
// eingebunden ist.
func themeStylesheetPath(page string) string {
	match := regexp.MustCompile(`href="(/theme/theme\.css\?v=[0-9a-f]{16})"`).FindStringSubmatch(page)
	if len(match) != 2 {
		return ""
	}
	return match[1]
}

// testThemeFolder prüft den Theme-Ordner (THEME_DIR) mit mehreren Themes an einer zweiten App:
// welche Unterordner zur Auswahl stehen (auch mit Großbuchstaben) und welche wegen ihres Namens
// als übersprungen gemeldet werden, die Wahl und der Wechsel zur Laufzeit (eigenes Layout,
// eigene Seite, theme.css, Assets samt ETag, eingebautes Theme), gefilterte Menüs im eigenen
// Layout, Neu laden, neue und verschwundene Themes, Rückfall auf die eingebauten Templates bei
// Fehlern, die Gegenproben zur Wahl und dass weder Namen, Pfade noch Symlinks aus dem Ordner
// herausführen.
func (s *suite) testThemeFolder(t *testing.T) {
	admin, orga := s.adminClient, s.orgaClient
	if admin == nil || orga == nil {
		t.Fatalf("sitzungen fehlen – vorige bereiche fehlgeschlagen")
	}
	const (
		appearanceURL = "/admin/settings/appearance"
		folderURL     = appearanceURL + "/theme-folder"
	)
	// Spätere Bereiche sollen wieder das eingebaute Aussehen vorfinden
	t.Cleanup(func() { s.exec(t, "DELETE FROM site_settings WHERE key='theme.active'") })

	// 1. Beispiel-Themes in ein temporäres Verzeichnis kopieren (dort lassen sie sich kaputt
	//    machen), dazu, was nie ein Theme ist, und eine Datei, die nie ausgeliefert werden darf,
	//    samt Symlinks darauf
	themeDirectory := t.TempDir()
	if err := os.CopyFS(themeDirectory, os.DirFS("testdata/theme")); err != nil {
		t.Fatalf("beispiel-themes kopieren: %v", err)
	}
	writeFile := func(name, content string) {
		t.Helper()
		path := filepath.Join(themeDirectory, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("ordner für %s anlegen: %v", name, err)
		}
		if err := os.WriteFile(path, []byte(content), fs.FileMode(0o644)); err != nil {
			t.Fatalf("%s schreiben: %v", name, err)
		}
	}
	writeFile("theme.css", ":root { --brand-primary: #070809; }")
	writeFile(".git/theme.css", "x")
	writeFile("Signal/theme.css", ":root { --brand-primary: #0d0e0f; }")
	longSkippedName := strings.Repeat("l", 65)
	for _, skippedName := range []string{"mit leerzeichen", "punkt.name", "-strich", longSkippedName} {
		writeFile(skippedName+"/theme.css", "x")
	}
	writeFile("Templates/layouts/theme.html", "x")
	writeFile("notiz", "eine datei, kein theme")
	outsideDirectory := t.TempDir()
	secretFile := filepath.Join(outsideDirectory, "theme.css")
	if err := os.WriteFile(secretFile, []byte("GEHEIMER-INHALT"), 0o600); err != nil {
		t.Fatalf("geheime datei anlegen: %v", err)
	}
	if err := os.Symlink(secretFile, filepath.Join(themeDirectory, "alpha", "assets", "link.css")); err != nil {
		t.Fatalf("symlink anlegen: %v", err)
	}
	if err := os.Symlink(outsideDirectory, filepath.Join(themeDirectory, "ausbruch")); err != nil {
		t.Fatalf("symlink auf ordner anlegen: %v", err)
	}
	// Beta bekommt ein Logo, das älter ist als das von Alpha
	if err := os.Chtimes(filepath.Join(themeDirectory, "beta", "assets", "logo.png"), time.Unix(946684800, 0), time.Unix(946684800, 0)); err != nil {
		t.Fatalf("alter des logos setzen: %v", err)
	}

	// 2. Zweite App mit THEME_DIR
	themeSuite, themeLog := s.startThemeApp(t, themeDirectory)
	anonymous := &client{suite: themeSuite, httpClient: s.anonymous.httpClient}
	themeAdmin := &client{suite: themeSuite, httpClient: admin.httpClient}
	themeOrga := &client{suite: themeSuite, httpClient: orga.httpClient}
	choose := func(themeName string) response {
		return themeAdmin.postHTMX(t, folderURL, formValues("active_theme", themeName))
	}
	reload := func() response { return themeAdmin.postHTMX(t, folderURL+"/reload", nil) }
	adminPage := func() string { return themeAdmin.get(t, appearanceURL).Body }
	storedTheme := func() string {
		return s.queryText(t, "SELECT coalesce((SELECT value FROM site_settings WHERE key='theme.active'),'')")
	}

	// ---------- Auswahl ohne Wahl ----------
	page := adminPage()
	s.check(t, "Auswahl: eingebautes Theme gewählt, alpha, beta und Signal gefunden", "1|1|1|1|1",
		has(page, `<option value="" selected>Eingebautes Theme (kein Ordner)</option>`)+"|"+
			has(page, `<option value="alpha">alpha</option>`)+"|"+has(page, `<option value="beta">beta</option>`)+"|"+
			has(page, `<option value="Signal">Signal</option>`)+"|"+
			has(page, "<code>alpha</code>, <code>beta</code>, <code>Signal</code>"))
	s.check(t, "… keine versteckten, reservierten oder nach außen führenden Ordner und keine Dateien", "0|0|0|0",
		has(page, `value=".git"`)+"|"+has(page, `value="Templates"`)+"|"+has(page, `value="ausbruch"`)+"|"+has(page, `value="notiz"`))
	skippedHint := regexp.MustCompile(`(?s)Übersprungen wegen ungültigem Namen:.*?</p>`).FindString(page)
	s.check(t, "… Hinweis auf übersprungene Ordner mit ungültigem Namen", "1|1|1|1",
		has(skippedHint, "<code>mit leerzeichen</code>")+"|"+has(skippedHint, "<code>punkt.name</code>")+"|"+
			has(skippedHint, "<code>-strich</code>")+"|"+has(skippedHint, "<code>"+longSkippedName+"</code>"))
	s.check(t, "… ohne versteckte, reservierte oder nach außen führende Einträge und Dateien", "0|0|0|0|0",
		has(skippedHint, ".git")+"|"+has(skippedHint, "Templates")+"|"+has(skippedHint, "ausbruch")+"|"+
			has(skippedHint, "notiz")+"|"+has(skippedHint, "und weitere"))
	s.check(t, "… Hinweis auf Dateien direkt im Ordner", "1", has(page, "werden nicht mehr verwendet"))
	s.check(t, "Ohne Wahl eingebautes Aussehen, die theme.css im Ordner selbst wirkt nicht", "0||404|404",
		has(anonymous.get(t, "/").Body, "Theme-Fußzeile")+"|"+themeStylesheetPath(anonymous.get(t, "/").Body)+"|"+
			anonymous.get(t, "/theme/theme.css").code()+"|"+anonymous.get(t, "/theme/assets/logo.png").code())

	// ---------- Gegenproben zur Wahl ----------
	s.check(t, "Wahl ohne Login: zum Login", "303 /login?return_to=%2F",
		anonymous.post(t, folderURL, formValues("active_theme", "alpha")).codeAndRedirect())
	s.check(t, "Wahl: Orga ohne site.manage → 403", "403|403",
		themeOrga.post(t, folderURL, formValues("active_theme", "alpha")).code()+"|"+themeOrga.post(t, folderURL+"/reload", nil).code())
	refusedNames := []string{"../x", "..", "a/b", "alpha/", "alpha/assets", ".git", "ausbruch", "templates", "Templates", "notiz",
		"signal", "SIGNAL", "Signal/", "punkt.name", "mit leerzeichen", "gibtsnicht", strings.Repeat("a", 65)}
	for _, themeName := range refusedNames {
		s.check(t, "Name abgelehnt: "+themeName, "422", themeAdmin.post(t, folderURL, formValues("active_theme", themeName)).code())
	}
	s.check(t, "GET wählt nichts", "404", themeAdmin.get(t, folderURL+"?active_theme=alpha").code())
	s.check(t, "… nichts gespeichert, weiter eingebaut", "|0", storedTheme()+"|"+has(anonymous.get(t, "/").Body, "Theme-Fußzeile"))

	// ---------- Alpha wählen: eigenes Layout und eigene Seite ----------
	s.check(t, "Alpha wählen", appearanceURL+"|alpha", choose("alpha").header("HX-Redirect")+"|"+storedTheme())
	home := anonymous.get(t, "/")
	s.check(t, "Theme: eigenes Layout und eigene Startseite", "200|1|1",
		home.code()+"|"+has(home.Body, "Theme-Fußzeile")+"|"+has(home.Body, "<h1>Theme-Startseite</h1>"))
	s.check(t, "… andere Seiten im eigenen Layout mit eingebautem Inhalt", "1|1",
		has(anonymous.get(t, "/news").Body, "Theme-Fußzeile")+"|"+has(anonymous.get(t, "/news").Body, `class="page-title"`))
	s.check(t, "… Menü im Theme gefiltert: Gast ohne Admin, Admin mit", "0|0|1|1",
		has(home.Body, `href="/admin"`)+"|"+has(home.Body, `href="/management"`)+"|"+
			has(themeAdmin.get(t, "/").Body, `href="/admin"`)+"|"+has(themeAdmin.get(t, "/").Body, `href="/management"`))
	s.check(t, "… die normale App bleibt beim eingebauten Layout", "0", has(s.anonymous.get(t, "/").Body, "Theme-Fußzeile"))
	s.check(t, "… Abmelden und Neu-laden-Knopf aus dem eingebauten Block user_menu", "1|1",
		has(themeAdmin.get(t, "/").Body, `action="/logout"`)+"|"+has(themeAdmin.get(t, "/").Body, "data-reload-page"))

	// ---------- Admin-Bereich und Verwaltung: Rahmen vom Theme, Inhalt eingebaut ----------
	adminRoles := themeAdmin.get(t, "/admin/roles").Body
	s.check(t, "Admin-Seite im Layout des Themes, Inhalt im Inhaltsbereich", "1|1|1",
		has(adminRoles, "Theme-Fußzeile")+"|"+has(adminRoles, `class="container site-body"`)+"|"+has(adminRoles, `<div class="admin">`))
	s.check(t, "… Fragmente des Themes nur öffentlich: Rollen-Abzeichen", "1|0",
		has(themeAdmin.get(t, "/account").Body, "Theme-Rolle")+"|"+has(adminRoles, "Theme-Rolle"))
	s.check(t, "… Verwaltung ebenso", "1|0", has(themeOrga.get(t, "/management/events").Body, "Theme-Fußzeile")+"|"+
		has(themeOrga.get(t, "/management/events").Body, "Theme-Rolle"))

	// ---------- theme.css und Assets ----------
	alphaStylesheet := themeStylesheetPath(home.Body)
	if alphaStylesheet == "" {
		t.Fatalf("theme.css nicht im seitenkopf")
	}
	stylesheet := anonymous.get(t, alphaStylesheet)
	s.check(t, "theme.css: öffentlich, cachebar, nach dem Stylesheet von main.css", "200|text/css; charset=utf-8|1|1",
		stylesheet.code()+"|"+stylesheet.header("Content-Type")+"|"+has(stylesheet.Body, "--brand-primary: #010203;")+"|"+
			hasRegexp(home.Body, `main\.css\?v=[0-9a-f]{16}">\s*<link rel="stylesheet" href="/theme/theme\.css`))
	alphaLogo := anonymous.get(t, "/theme/assets/logo.png")
	alphaLogoTag := alphaLogo.header("ETag")
	s.check(t, "Asset: Bild und Schrift", "200|image/png|no-cache|200|font/woff2",
		alphaLogo.code()+"|"+alphaLogo.header("Content-Type")+"|"+alphaLogo.header("Cache-Control")+"|"+
			anonymous.get(t, "/theme/assets/fonts/titel.woff2").code()+"|"+anonymous.get(t, "/theme/assets/fonts/titel.woff2").header("Content-Type"))
	s.check(t, "theme.css und Asset: der Browser darf sie auch für Angemeldete behalten", longCache+"|no-cache",
		themeAdmin.get(t, alphaStylesheet).header("Cache-Control")+"|"+themeAdmin.get(t, "/theme/assets/logo.png").header("Cache-Control"))
	s.check(t, "Asset: unverändert → 304", "304", anonymous.getWithHeader(t, "/theme/assets/logo.png", "If-None-Match", alphaLogoTag).code())
	s.check(t, "Asset: kein JavaScript, kein Ausbruch, kein Symlink nach außen", "404|404|404|404|404|0",
		anonymous.get(t, "/theme/assets/script.js").code()+"|"+anonymous.get(t, "/theme/assets/..%2Ftheme.css").code()+"|"+
			anonymous.get(t, "/theme/assets/..%2F..%2Fbeta%2Ftheme.css").code()+"|"+
			anonymous.get(t, "/theme/assets/fonts/..%2F..%2Ftemplates%2Flayouts%2Ftheme.html").code()+"|"+
			anonymous.get(t, "/theme/assets/link.css").code()+"|"+has(anonymous.get(t, "/theme/assets/link.css").Body, "GEHEIMER-INHALT"))

	// ---------- Admin → Darstellung, Karte „Theme-Ordner“ ----------
	page = adminPage()
	s.check(t, "Admin: Status mit aktivem Theme, Blöcken, Seiten und theme.css", "1|1|1|1|1",
		has(page, `<option value="alpha" selected>alpha</option>`)+"|"+has(page, "<code>base</code>, <code>role_badge</code>")+"|"+
			has(page, "<code>home</code>, <code>team</code>")+"|"+has(page, "eingebunden (")+"|"+has(page, `status--ok">aktiv</span>`))

	// ---------- Rückfall bei einem Fehler zur Laufzeit ----------
	team := anonymous.get(t, "/team")
	s.check(t, "Kaputte Seite des Themes: eingebauter Inhalt, kein 500", "200|1|0", team.code()+"|"+has(team.Body, `class="page-title"`)+"|"+has(team.Body, "Theme-Fußzeile"))
	s.check(t, "… im Admin als Rückfall gemeldet", "1", has(adminPage(), "page team: template:"))

	// ---------- Wechsel zu Beta, eingebaut, zurück ----------
	choose("beta")
	home = anonymous.get(t, "/")
	betaStylesheet := themeStylesheetPath(home.Body)
	s.check(t, "Beta: sofort eigene Startseite, ohne das Layout von Alpha", "1|0|1",
		has(home.Body, "<h1>Beta-Startseite</h1>")+"|"+has(home.Body, "Theme-Fußzeile")+"|"+boolText(betaStylesheet != "" && betaStylesheet != alphaStylesheet))
	s.check(t, "… theme.css von Beta", "1", has(anonymous.get(t, betaStylesheet).Body, "--brand-primary: #040506;"))
	betaLogo := anonymous.getWithHeader(t, "/theme/assets/logo.png", "If-None-Match", alphaLogoTag)
	s.check(t, "… gleichnamiges, älteres Logo trotz Stand von Alpha neu ausgeliefert", "200|1|1",
		betaLogo.code()+"|"+boolText(betaLogo.Body != alphaLogo.Body)+"|"+boolText(betaLogo.header("ETag") != alphaLogoTag))
	s.check(t, "… die Schrift von Alpha ist nicht mehr da", "404", anonymous.get(t, "/theme/assets/fonts/titel.woff2").code())
	page = adminPage()
	s.check(t, "… Meldung, Auswahl, Rückfälle neu gezählt", "1|1|0",
		has(page, "Theme „beta“ ist aktiv.")+"|"+has(page, `<option value="beta" selected>beta</option>`)+"|"+has(page, "page team: template:"))

	s.check(t, "Eingebautes Theme wählen", appearanceURL+"|", choose("").header("HX-Redirect")+"|"+storedTheme())
	home = anonymous.get(t, "/")
	s.check(t, "… eingebautes Layout, kein theme.css, keine Assets", "0|0||404|404",
		has(home.Body, "Theme-Fußzeile")+"|"+has(home.Body, "Beta-Startseite")+"|"+themeStylesheetPath(home.Body)+"|"+
			anonymous.get(t, "/theme/theme.css").code()+"|"+anonymous.get(t, "/theme/assets/logo.png").code())

	// ---------- Theme mit Großbuchstaben im Namen ----------
	s.check(t, "Signal wählen: Name bleibt wie geschrieben", appearanceURL+"|Signal",
		choose("Signal").header("HX-Redirect")+"|"+storedTheme())
	signalStylesheet := themeStylesheetPath(anonymous.get(t, "/").Body)
	if signalStylesheet == "" {
		t.Fatalf("theme.css von Signal nicht im seitenkopf")
	}
	s.check(t, "… theme.css von Signal", "1", has(anonymous.get(t, signalStylesheet).Body, "--brand-primary: #0d0e0f;"))
	page = adminPage()
	s.check(t, "… Meldung, Auswahl und Status", "1|1|1", has(page, "Theme „Signal“ ist aktiv.")+"|"+
		has(page, `<option value="Signal" selected>Signal</option>`)+"|"+has(page, `status--ok">aktiv</span>`))
	reload()
	s.check(t, "… nach Neu laden unverändert", "Signal|1|1", storedTheme()+"|"+
		has(adminPage(), `<option value="Signal" selected>Signal</option>`)+"|"+
		boolText(themeStylesheetPath(anonymous.get(t, "/").Body) == signalStylesheet))

	choose("alpha")
	s.check(t, "Zurück zu Alpha", "1|1", has(anonymous.get(t, "/").Body, "Theme-Fußzeile")+"|"+
		boolText(themeStylesheetPath(anonymous.get(t, "/").Body) == alphaStylesheet))

	// ---------- Kaputtes Theme nach Neu laden ----------
	layoutFile := filepath.Join("alpha", "templates", "layouts", "theme.html")
	originalLayout, err := os.ReadFile(filepath.Join(themeDirectory, layoutFile))
	if err != nil {
		t.Fatalf("layout lesen: %v", err)
	}
	writeThemeFile := func(content string) { writeFile(layoutFile, content) }
	writeThemeFile(`{{define "base"}}{{if}}{{end}}`)
	s.check(t, "Parse-Fehler: Neu laden meldet Fehler, Seite eingebaut", "1|0|1",
		has(reload().header("HX-Redirect"), appearanceURL)+"|"+
			has(anonymous.get(t, "/").Body, "Theme-Fußzeile")+"|"+has(adminPage(), "Templates nicht geladen"))
	writeThemeFile(`{{define "base"}}VERSTECKT <html>{{template "head_assets" .}}{{template "impersonation_bar" .}}{{template "site_main" .}}{{end}}`)
	reload()
	s.check(t, "Layout ohne <html>-Block abgelehnt", "0|1",
		has(anonymous.get(t, "/").Body, "VERSTECKT")+"|"+has(adminPage(), "html_start"))
	writeThemeFile(`{{define "base"}}VERSTECKT {{template "html_start" .}}{{template "head_assets" .}}{{template "site_main" .}}{{end}}`)
	reload()
	s.check(t, "Layout ohne Übernahme-Leiste abgelehnt", "0|1",
		has(anonymous.get(t, "/").Body, "VERSTECKT")+"|"+has(adminPage(), "impersonation_bar"))
	writeThemeFile(string(originalLayout) + `{{define "theme_extra"}}<form method="post" action="/admin/users/1/roles"><button>Weiter</button></form>{{end}}`)
	reload()
	s.check(t, "Formular im Theme abgelehnt", "0|1",
		has(anonymous.get(t, "/").Body, "Theme-Fußzeile")+"|"+has(adminPage(), "must not contain forms"))
	writeThemeFile(string(originalLayout))
	reload()
	s.check(t, "Repariert und neu geladen", "1", has(anonymous.get(t, "/").Body, "Theme-Fußzeile"))

	// ---------- Blöcke, die den Attributwert verlassen, in dem sie aufgerufen werden ----------
	// Der Block schließt das Anführungszeichen und schreibt über eine Aktion einen Attributnamen
	// („hx-{{"post"}}“); der feste Text allein zeigt das nicht. Das Theme darf dann nicht laden.
	leakFile := filepath.Join("alpha", "templates", "partials", "attributblock.html")
	pagesAfterLeak := func() string {
		return has(anonymous.get(t, "/").Body, "Theme-Fußzeile") + "|" + has(anonymous.get(t, "/news").Body, "/admin/e2e-attribut") +
			"|" + has(anonymous.get(t, "/").Body, "hx-trigger=\"load")
	}
	writeFile(leakFile, `{{define "theme_attribute_leak"}}a" hx-{{"post"}}="/admin/e2e-attribut" hx-trigger="load{{end}}`+
		`{{define "pagination"}}<div class="{{template "theme_attribute_leak"}}">weiter</div>{{end}}`)
	reload()
	page = adminPage()
	s.check(t, "Eigener Hilfsblock im Attribut verlässt den Wert: Theme abgelehnt, Block und Grund genannt", "0|0|1|1|1",
		has(anonymous.get(t, "/").Body, "Theme-Fußzeile")+"|"+has(anonymous.get(t, "/news").Body, "/admin/e2e-attribut")+"|"+
			has(page, "Templates nicht geladen")+"|"+has(page, "theme_attribute_leak")+"|"+has(page, "must not contain"))
	s.check(t, "… eingebauter Rückfall: Seiten ohne Theme, ohne fremde Attribute", "0|0|0", pagesAfterLeak())
	writeFile(leakFile, `{{define "seat_map_title"}}x" hx-{{"post"}}="/admin/e2e-attribut" hx-trigger="load{{end}}`)
	reload()
	page = adminPage()
	s.check(t, "Ersetzter eingebauter Block, den ein Fragment im Attribut aufruft: Theme abgelehnt, Block genannt", "0|1|1|1",
		has(anonymous.get(t, "/").Body, "Theme-Fußzeile")+"|"+has(page, "Templates nicht geladen")+"|"+has(page, "seat_map_title")+"|"+has(page, "must not contain"))
	writeFile(leakFile, `{{define "theme_attribute_class"}}theme-link{{end}}`+
		`{{define "seat_map_title"}}Platz{{end}}`+
		`{{define "pagination"}}<div class="{{template "theme_attribute_class"}}">weiter</div>{{end}}`)
	reload()
	s.check(t, "Gegenprobe: ein harmloser Block im Attribut lädt", "1|0", has(anonymous.get(t, "/").Body, "Theme-Fußzeile")+"|"+has(adminPage(), "Templates nicht geladen"))
	if err := os.Remove(filepath.Join(themeDirectory, leakFile)); err != nil {
		t.Fatalf("attributblock entfernen: %v", err)
	}
	reload()
	s.check(t, "… ohne die Datei wieder das normale Theme", "1|0", has(anonymous.get(t, "/").Body, "Theme-Fußzeile")+"|"+has(adminPage(), "Templates nicht geladen"))

	// ---------- Neues Theme erscheint, verschwundenes lässt das eingebaute Aussehen ----------
	writeFile("gamma/theme.css", ":root { --brand-primary: #0a0b0c; }")
	s.check(t, "Neuer Ordner erst nach Neu laden", "0", has(adminPage(), `value="gamma"`))
	reload()
	s.check(t, "… danach in der Auswahl", "1", has(adminPage(), `<option value="gamma">gamma</option>`))

	moveTheme := func(from, to string) {
		t.Helper()
		if err := os.Rename(filepath.Join(themeDirectory, from), filepath.Join(themeDirectory, to)); err != nil {
			t.Fatalf("theme umbenennen: %v", err)
		}
	}
	moveTheme("alpha", "alpha-weg")
	reload()
	page = adminPage()
	s.check(t, "Aktives Theme verschwunden: eingebaut, Hinweis, Wahl bleibt gespeichert", "0||1|1|alpha",
		has(anonymous.get(t, "/").Body, "Theme-Fußzeile")+"|"+themeStylesheetPath(anonymous.get(t, "/").Body)+"|"+
			has(page, "<code>alpha</code> nicht gefunden")+"|"+has(page, `<option value="" selected>`)+"|"+storedTheme())
	restartedSuite, restartedLog := s.startThemeApp(t, themeDirectory)
	restartedAdmin := &client{suite: restartedSuite, httpClient: admin.httpClient}
	restartedAnonymous := &client{suite: restartedSuite, httpClient: s.anonymous.httpClient}
	s.check(t, "… auch nach einem Neustart", "200|0|1",
		restartedAnonymous.get(t, "/").code()+"|"+has(restartedAnonymous.get(t, "/").Body, "Theme-Fußzeile")+"|"+
			has(restartedAdmin.get(t, appearanceURL).Body, "<code>alpha</code> nicht gefunden"))
	moveTheme("alpha-weg", "alpha")
	reload()
	s.check(t, "Ordner wieder da: Theme wieder aktiv", "1", has(anonymous.get(t, "/").Body, "Theme-Fußzeile"))

	s.check(t, "Am Ende eingebautes Theme, keine Wahl gespeichert", appearanceURL+"|0",
		choose("").header("HX-Redirect")+"|"+s.queryText(t, "SELECT count(*) FROM site_settings WHERE key LIKE 'theme.%'"))
	for _, logLine := range strings.Split(themeLog.String()+restartedLog.String(), "\n") {
		if strings.Contains(logLine, "level=ERROR") && !strings.Contains(logLine, "theme templates not loaded") {
			t.Errorf("theme-app: %s", logLine)
		}
	}
	s.testThemeAccountPage(t)
}

// testThemeAccountPage ersetzt die Seite „Mein Konto“ durch ein Theme, das die eingebauten Blöcke aufruft: Es darf selbst kein Formular
// enthalten, also muss es auch das leere Formular hinter „Bestätigung senden“ als Block geben. Sonst täte der Knopf nichts.
func (s *suite) testThemeAccountPage(t *testing.T) {
	t.Helper()
	themeDirectory := t.TempDir()
	pagePath := filepath.Join(themeDirectory, "konto", "templates", "pages", "account.html")
	if err := os.MkdirAll(filepath.Dir(pagePath), 0o755); err != nil {
		t.Fatalf("ordner für das theme anlegen: %v", err)
	}
	const themePage = `{{define "content"}}<h1>Konto im Theme</h1>
{{template "account_confirm_email_form"}}
{{with .Data}}{{template "account_profile_form" .Profile}}{{template "account_email_form" .Email}}{{template "account_password_form" .Password}}{{end}}
{{end}}`
	if err := os.WriteFile(pagePath, []byte(themePage), 0o644); err != nil {
		t.Fatalf("seite des themes schreiben: %v", err)
	}
	themeSuite, _ := s.startThemeApp(t, themeDirectory)
	admin := &client{suite: themeSuite, httpClient: s.adminClient.httpClient}
	const folderURL = "/admin/settings/appearance/theme-folder"
	admin.postHTMX(t, folderURL, formValues("active_theme", "konto"))
	page := admin.get(t, "/account").Body
	s.check(t, "Theme ersetzt „Mein Konto“ und ruft die eingebauten Blöcke auf: geladen, Formular der Bestätigungsmail genau einmal, E-Mail ändern", "0|1|1|1",
		has(admin.get(t, "/admin/settings/appearance").Body, "Templates nicht geladen")+"|"+has(page, "<h1>Konto im Theme</h1>")+"|"+
			strconv.Itoa(strings.Count(page, `<form id="confirm-email-form" action="/account/confirm-email/resend" method="post"`))+"|"+has(page, `<form id="email-form"`))
	admin.postHTMX(t, folderURL, formValues("active_theme", ""))
}

// testThemeMails prüft das E-Mail-Layout eines Themes (templates/mail/layout.html) an einer
// zweiten App mit Fake-SMTP: Testmail und „Passwort vergessen“ im Aussehen des Themes (der Link
// bleibt), auch nach einem Neustart; ein Layout mit externer Ressource oder eine fremde
// Mail-Datei wird mit Grund unter Admin → Darstellung abgelehnt und die Mails gehen im
// eingebauten Aussehen raus; ein Layout, das erst beim Versenden scheitert, hält keine Mail auf
// und wird als Rückfall gezählt; zurück zum eingebauten Theme gelten die eingebauten Farben.
func (s *suite) testThemeMails(t *testing.T) {
	admin := s.adminClient
	if admin == nil {
		t.Fatalf("sitzungen fehlen – vorige bereiche fehlgeschlagen")
	}
	const (
		appearanceURL = "/admin/settings/appearance"
		folderURL     = appearanceURL + "/theme-folder"
		adminAddress  = "chef@example.org"
		builtInBorder = "border-top:4px solid #4706b0;"
		themeBorder   = "border-top:4px solid #ff4d00;"
		colorLayout   = `{{define "mail_color_accent"}}#ff4d00{{end}}`
	)
	themeDirectory := t.TempDir()
	layoutFile := filepath.Join(themeDirectory, "orange", "templates", "mail", "layout.html")
	if err := os.MkdirAll(filepath.Dir(layoutFile), 0o755); err != nil {
		t.Fatalf("theme anlegen: %v", err)
	}
	writeLayout := func(content string) {
		t.Helper()
		if err := os.WriteFile(layoutFile, []byte(content), 0o644); err != nil {
			t.Fatalf("e-mail-layout schreiben: %v", err)
		}
	}
	writeLayout(colorLayout)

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
	// Aufräumen über die erste App, damit auch ihr Speicher wieder zur Datenbank passt
	defer func() {
		s.exec(t, "DELETE FROM site_settings WHERE key='theme.active'")
		admin.postHTMX(t, "/admin/settings/mail", mailForm(false))
		admin.postHTMX(t, appearanceURL+"/public-url", formValues("public_url", discordPublicURL))
	}()

	themeSuite, themeLog := s.startThemeApp(t, themeDirectory)
	themeAdmin := &client{suite: themeSuite, httpClient: admin.httpClient}
	themeAnonymous := &client{suite: themeSuite, httpClient: s.anonymous.httpClient}
	s.check(t, "Vorbereitung: Mailserver und öffentliche Adresse", "/admin/settings/mail|200",
		themeAdmin.postHTMX(t, "/admin/settings/mail", mailForm(true)).header("HX-Redirect")+"|"+
			themeAdmin.postHTMX(t, appearanceURL+"/public-url", formValues("public_url", resetPublicURL)).code())
	adminPage := func() string { return themeAdmin.get(t, appearanceURL).Body }
	choose := func(themeName string) response {
		return themeAdmin.postHTMX(t, folderURL, formValues("active_theme", themeName))
	}
	reload := func() response { return themeAdmin.postHTMX(t, folderURL+"/reload", nil) }
	// sendTestMail schickt die Testmail an der App von sender und liefert den HTML-Teil
	sendTestMail := func(sender *client) string {
		t.Helper()
		countBefore := len(fake.MessagesTo(adminAddress))
		sender.postHTMX(t, "/admin/settings/mail/test", nil)
		received := fake.MessagesTo(adminAddress)
		if len(received) != countBefore+1 {
			t.Fatalf("testmail nicht angekommen: %d statt %d", len(received), countBefore+1)
		}
		return received[countBefore].HTML()
	}
	// look fasst zusammen, in welchem Aussehen eine Mail kam
	look := func(html string) string { return has(html, themeBorder) + "|" + has(html, builtInBorder) }

	// ---------- Ohne Theme ----------
	s.check(t, "Ohne Theme: eingebautes E-Mail-Layout", "0|1", look(sendTestMail(themeAdmin)))

	// ---------- Theme mit E-Mail-Layout ----------
	choose("orange")
	page := adminPage()
	s.check(t, "Admin → Darstellung: eigenes E-Mail-Layout und seine Blöcke", "1|1|0",
		has(page, "eigenes Layout aktiv")+"|"+has(page, "<code>mail_color_accent</code>")+"|"+has(page, "E-Mail-Layout nicht geladen"))
	s.check(t, "Testmail in der Farbe des Themes", "1|0", look(sendTestMail(themeAdmin)))

	const email = "theme-mail@example.org"
	_, registered := themeSuite.registerLocally(t, "ThemeMail", email)
	s.check(t, "Vorbereitung: Konto angelegt", "303", registered.code())
	themeAnonymous.postWithHeader(t, "/account/forgot-password", formValues("email", email), "X-Forwarded-For", "203.0.113.77")
	var resetMail *mailtest.Message
	for deadline := time.Now().Add(5 * time.Second); resetMail == nil && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		for _, message := range fake.MessagesTo(email) {
			if strings.Contains(message.Text(), "/account/reset-password?token=") {
				resetMail = &message
			}
		}
	}
	if resetMail == nil {
		t.Fatalf("keine reset-mail")
	}
	links := submatches(resetMail.Text(), `(https?://\S+/account/reset-password\?token=[A-Za-z0-9_-]+)`)
	if len(links) != 1 {
		t.Fatalf("%d reset-links im text", len(links))
	}
	s.check(t, "Passwort vergessen: Link auch im HTML, im Aussehen des Themes", "1|1|1",
		has(resetMail.HTML(), `href="`+links[0]+`"`)+"|"+has(resetMail.HTML(), themeBorder)+"|"+
			has(resetMail.HTML(), "background-color:#ff4d00;"))

	restartedSuite, restartedLog := s.startThemeApp(t, themeDirectory)
	restartedAdmin := &client{suite: restartedSuite, httpClient: admin.httpClient}
	s.check(t, "… auch nach einem Neustart", "1|0", look(sendTestMail(restartedAdmin)))

	// ---------- Abgelehnte Layouts ----------
	writeLayout(colorLayout + `{{define "theme_pixel"}}<img src="https://tracker.example/p.png">{{end}}`)
	s.check(t, "Externe Ressource: Neu laden meldet Fehler", "1", has(reload().header("HX-Redirect"), appearanceURL))
	page = adminPage()
	s.check(t, "… Grund unter Darstellung", "1|1|0", has(page, "E-Mail-Layout nicht geladen")+"|"+
		has(page, "external resources")+"|"+has(page, "eigenes Layout aktiv"))
	brokenMail := sendTestMail(themeAdmin)
	s.check(t, "… Mail geht im eingebauten Aussehen raus", "0|1|0", look(brokenMail)+"|"+has(brokenMail, "tracker.example"))

	writeLayout(colorLayout)
	strayFile := filepath.Join(filepath.Dir(layoutFile), "password_reset.html")
	if err := os.WriteFile(strayFile, []byte("x"), 0o644); err != nil {
		t.Fatalf("fremde mail-datei schreiben: %v", err)
	}
	reload()
	s.check(t, "Andere Datei unter templates/mail: abgelehnt und benannt", "1",
		has(adminPage(), "templates/mail/password_reset.html"))
	if err := os.Remove(strayFile); err != nil {
		t.Fatalf("fremde mail-datei entfernen: %v", err)
	}

	// ---------- Scheitert erst beim Versenden ----------
	// Der Fehler hängt an der öffentlichen Adresse, die die Probe beim Laden nicht kennt
	writeLayout(colorLayout + `{{define "mail_layout"}}{{if eq .SiteURL "` + resetPublicURL + `"}}{{index .SiteTitle 1000}}{{end}}` +
		`{{.Content}}{{template "mail_footer_notice" .}}{{end}}`)
	reload()
	s.check(t, "Layout lädt (Fehler erst beim Versenden)", "1", has(adminPage(), "eigenes Layout aktiv"))
	failing := sendTestMail(themeAdmin)
	s.check(t, "Fehler beim Versenden: Mail im eingebauten Aussehen, als Rückfall gezählt", "1|1",
		has(failing, builtInBorder)+"|"+has(adminPage(), "E-Mail-Layout des Themes beim Versenden gescheitert"))

	// ---------- Zurück zum eingebauten Theme ----------
	writeLayout(colorLayout)
	reload()
	s.check(t, "Repariert und neu geladen", "1|0", look(sendTestMail(themeAdmin)))
	choose("")
	s.check(t, "Eingebautes Theme: eingebaute Farben", "0|1", look(sendTestMail(themeAdmin)))
	s.check(t, "… und im Admin", "0", has(adminPage(), "eigenes Layout aktiv"))

	for _, logLine := range strings.Split(themeLog.String()+restartedLog.String(), "\n") {
		if strings.Contains(logLine, "level=ERROR") && !strings.Contains(logLine, "theme mail layout not loaded") {
			t.Errorf("theme-app: %s", logLine)
		}
		if strings.Contains(logLine, "token=") {
			t.Errorf("theme-app protokolliert einen token: %s", logLine)
		}
	}
}
