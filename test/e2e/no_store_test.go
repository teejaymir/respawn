//go:build e2e

package e2e

// Teil der Routen-Matrix: Antworten an Angemeldete behält kein Browser und kein Proxy („no-store“), damit
// nach dem Abmelden niemand am selben Rechner über „Zurück“ persönliche Daten sieht. Der Header kommt aus
// einer Middleware (forbidStoring in internal/server/middleware.go); hier steht, welche Adressen davon ausgenommen sind.

import (
	"net/http"
	"strings"
	"testing"
)

// storableRoutes sind die GET-Routen ohne Platzhalter, deren Antwort der Browser auch bei Angemeldeten
// behalten darf: Dateien, die für alle gleich sind. GET /theme/theme.css steht nicht darin: Ohne gewähltes Theme ist
// sie ein 404 mit no-store; dass sie sonst ihren eigenen Header behält, prüft der Bereich „Theme-Ordner“.
var storableRoutes = []listedRoute{
	{"GET /static/", "CSS und JavaScript, ohne Sitzung ausgeliefert"},
	{"GET /favicon.ico", "Weiterleitung auf das Favicon, für alle gleich"},
	{"GET /manifest.webmanifest", "Manifest der App, ohne Sitzung ausgeliefert"},
	{"GET /sw.js", "Service Worker, ohne Sitzung ausgeliefert"},
}

// longCache ist der Header der Dateien, deren Inhalt sich unter ihrer Adresse nie ändert.
const longCache = "public, max-age=31536000, immutable"

// testNoStore ruft als Administrator jede GET-Route ohne Platzhalter und ausgewählte Objektseiten auf: Alle tragen
// „no-store“, außer storableRoutes. Gegenprobe: Gäste bekommen den Header nicht, Dateien behalten für Angemeldete ihren.
func (s *suite) testNoStore(t *testing.T, fixtures *routeMatrixFixtures) {
	t.Helper()
	admin := s.adminClient
	s.check(t, "no-store: Administrator ist angemeldet", "200", admin.get(t, "/admin").code())

	// 1. Jede Route ohne Platzhalter
	storablePatterns, checkedCount := s.patternsOf(t, "darf der Browser behalten", storableRoutes), 0
	seenPatterns := map[string]bool{}
	for _, pattern := range s.application.RoutePatterns {
		if method, _ := splitRoutePattern(pattern); method != http.MethodGet || len(routeParameters(pattern)) > 0 {
			continue
		}
		answer, address := admin.callRoute(t, pattern, nil, nil)
		seenPatterns[pattern] = true
		checkedCount++
		isNoStore := answer.header("Cache-Control") == "no-store"
		if !isNoStore && !storablePatterns[pattern] {
			t.Errorf("FAIL [%s] angemeldet: %q (%s) → %s mit Cache-Control %q, erwartet no-store", s.section, pattern, address,
				answer.code(), answer.header("Cache-Control"))
		}
		if isNoStore && storablePatterns[pattern] {
			t.Errorf("FAIL [%s] storableRoutes: Eintrag %q wirkt nicht, die Antwort trägt no-store", s.section, pattern)
		}
	}
	for pattern := range storablePatterns {
		if !seenPatterns[pattern] {
			t.Errorf("FAIL [%s] storableRoutes: Eintrag %q ohne Route", s.section, pattern)
		}
	}
	t.Logf("no-store: %d Routen ohne Platzhalter", checkedCount)
	s.check(t, "no-store: es gibt Routen zu prüfen", "1", boolText(checkedCount > 50))

	// 2. Seiten eines Objekts; sie laufen durch dieselbe Middleware
	captain := fixtures.captain.client
	for _, page := range []struct {
		viewer  *client
		address string
	}{
		{admin, "/events/" + fixtures.open.id},
		{captain, "/support/" + fixtures.ticketID},
		{admin, "/management/events/" + fixtures.open.id},
		{admin, "/admin/users/" + fixtures.captain.userID},
	} {
		answer := page.viewer.get(t, page.address)
		s.check(t, "no-store: "+page.address, "200 no-store", answer.code()+" "+answer.header("Cache-Control"))
	}
	missing := admin.get(t, "/admin/users/"+unknownObjectID)
	s.check(t, "no-store: auch eine Fehlerseite", "404 no-store", missing.code()+" "+missing.header("Cache-Control"))

	// 3. Gegenprobe ohne Anmeldung
	guestPage := s.anonymous.get(t, "/")
	s.check(t, "Gast: Startseite ohne no-store", "200 ", guestPage.code()+" "+guestPage.header("Cache-Control"))

	// 4. Dateien behalten ihren Header, auch in der Antwort „unverändert“
	mediaID := s.queryText(t, "SELECT id FROM media ORDER BY created_at LIMIT 1")
	stylesheetURL := s.stylesheetURL(t, guestPage.Body)
	for _, file := range []struct{ name, address, cacheControl string }{
		{"Bild", "/media/" + mediaID, longCache},
		{"Stylesheet mit Version", stylesheetURL, longCache},
		{"Stylesheet ohne Version", "/static/css/main.css", "no-cache"},
		{"Symbol der App", "/app-icon/192", "no-cache"},
	} {
		answer := admin.get(t, file.address)
		s.check(t, "Datei für Angemeldete: "+file.name, "200 "+file.cacheControl, answer.code()+" "+answer.header("Cache-Control"))
		unchanged := admin.getWithHeader(t, file.address, "If-None-Match", answer.header("ETag"))
		s.check(t, "… unverändert: "+file.name, "304 "+file.cacheControl, unchanged.code()+" "+unchanged.header("Cache-Control"))
	}
}

// stylesheetURL liefert die Adresse des Stylesheets samt Version aus einer Seite.
func (s *suite) stylesheetURL(t *testing.T, page string) string {
	t.Helper()
	const start = "/static/css/main.css?v="
	_, rest, isFound := strings.Cut(page, start)
	version, _, isClosed := strings.Cut(rest, `"`)
	if !isFound || !isClosed {
		t.Fatalf("stylesheet fehlt auf der seite")
	}
	return start + version
}
