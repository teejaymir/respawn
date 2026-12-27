//go:build e2e

package e2e

import (
	"regexp"
	"testing"
)

// testStart prüft den frischen Server ohne Nutzer: Gesundheitsprüfung, Startseite,
// 404-Seite, statische Dateien (versionierte Adressen, ein gebündeltes Stylesheet), Favicon und die
// Umleitung zur Ersteinrichtung.
func (s *suite) testStart(t *testing.T) {
	s.check(t, "healthz", "ok", s.anonymous.get(t, "/healthz").Body)
	s.check(t, "Startseite", "200", s.anonymous.get(t, "/").code())
	s.check(t, "Startseite zeigt News", "1", has(s.anonymous.get(t, "/").Body, "news-card"))
	s.check(t, "unbekannte Seite 404", "404", s.anonymous.get(t, "/gibt-es-nicht").code())
	s.check(t, "404 als HTML-Seite", "1", has(s.anonymous.get(t, "/gibt-es-nicht").Body, "Diese Seite gibt es nicht."))
	s.check(t, "statisches CSS", "200", s.anonymous.get(t, "/static/css/main.css").code())
	s.check(t, "htmx lokal", "200", s.anonymous.get(t, "/static/js/htmx.min.js").code())
	s.testStaticFiles(t)
	s.check(t, "Favicon SVG", "200", s.anonymous.get(t, "/static/favicon.svg").code())
	s.check(t, "/favicon.ico → PNG", "302 /static/favicon.png", s.anonymous.get(t, "/favicon.ico").codeAndRedirect())
	s.check(t, "Login ohne Nutzer → Setup", "303 /setup", s.anonymous.get(t, "/login").codeAndRedirect())
}

// testStaticFiles prüft die Auslieferung der statischen Dateien: Die Seite verweist mit Version auf
// Stylesheet und Skripte, diese Adressen sind ein Jahr cachebar, Adressen ohne Version werden bei
// jeder Nutzung nachgefragt (304), und main.css kommt gebündelt – ohne @import, mit dem Inhalt der
// Seiten-Stylesheets.
func (s *suite) testStaticFiles(t *testing.T) {
	page := s.anonymous.get(t, "/").Body
	s.check(t, "Seite verweist mit Version auf CSS, htmx und app.js", "1|1|1",
		hasRegexp(page, `href="/static/css/main\.css\?v=[0-9a-f]{16}"`)+"|"+
			hasRegexp(page, `src="/static/js/htmx\.min\.js\?v=[0-9a-f]{16}"`)+"|"+
			hasRegexp(page, `src="/static/js/app\.js\?v=[0-9a-f]{16}"`))

	// 1. Versionierte Adresse: ein Jahr cachebar, Inhalt gebündelt
	stylesheetURL := regexp.MustCompile(`href="(/static/css/main\.css\?v=[0-9a-f]{16})"`).FindStringSubmatch(page)
	if stylesheetURL == nil {
		t.Fatal("kein versioniertes Stylesheet auf der Startseite")
	}
	stylesheet := s.anonymous.get(t, stylesheetURL[1])
	s.check(t, "Stylesheet mit Version: CSS, ein Jahr cachebar", "200|text/css; charset=utf-8|public, max-age=31536000, immutable",
		stylesheet.code()+"|"+stylesheet.header("Content-Type")+"|"+stylesheet.header("Cache-Control"))
	s.check(t, "Stylesheet gebündelt: kein @import, Ebenenliste, Regeln der Seiten-Stylesheets", "0|1|1|1",
		has(stylesheet.Body, "@import")+"|"+has(stylesheet.Body, "@layer reset, tokens, base, layout, components, pages, utilities;")+"|"+
			has(stylesheet.Body, "@layer pages {")+"|"+has(stylesheet.Body, `value="highscore"]:checked) .tournament-template-form__highscore`))

	// 2. Ohne oder mit alter Version: nachfragen, und mit dem ETag kommt 304 ohne Inhalt
	unversioned := s.anonymous.get(t, "/static/css/main.css")
	s.check(t, "Stylesheet ohne Version: nachfragen, mit ETag", "200|no-cache|1",
		unversioned.code()+"|"+unversioned.header("Cache-Control")+"|"+hasRegexp(unversioned.header("ETag"), `^"[0-9a-f]{32}"$`))
	s.check(t, "… alte Version: ebenfalls nachfragen", "no-cache", s.anonymous.get(t, "/static/css/main.css?v=0000000000000000").header("Cache-Control"))
	revalidated := s.anonymous.getWithHeader(t, "/static/css/main.css", "If-None-Match", unversioned.header("ETag"))
	s.check(t, "… mit ETag: 304 ohne Inhalt", "304|0", revalidated.code()+"|"+has(revalidated.Body, "{"))

	// 3. Die Einzeldateien bleiben erreichbar, Unbekanntes und Verzeichnisse nicht
	s.check(t, "Einzelnes Stylesheet und Skript weiter erreichbar", "200|200",
		s.anonymous.get(t, "/static/css/pages/news.css").code()+"|"+s.anonymous.get(t, "/static/js/app.js").code())
	s.check(t, "Unbekannte Datei und Verzeichnis: 404", "404|404",
		s.anonymous.get(t, "/static/css/gibt-es-nicht.css").code()+"|"+s.anonymous.get(t, "/static/css/pages").code())
}
