//go:build e2e

package e2e

// Bereich „Routen-Matrix“: ruft jede registrierte Route (App.RoutePatterns) als anonymer Besucher, als
// Teilnehmer und mit Teilrechten auf und beweist, dass sie abgewiesen wird, wo sie abgewiesen werden
// muss. Die Listen mit den Gründen stehen in route_matrix_rules_test.go, dort steht auch, wohin eine neue
// Route gehört. Eine, die fehlt, lässt den Bereich fehlschlagen – ebenso ein Eintrag, zu dem es keine
// Route mehr gibt.

import (
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"respawn/internal/auth"
)

// unknownObjectID ist eine ID, die es in keiner Tabelle gibt.
const unknownObjectID = "999999999"

// administratorsOnlyMessage ist die Meldung von Guard.RequireAdministrator (common.administrators_only).
const administratorsOnlyMessage = "Das dürfen nur Administratoren."

// ---------- Adressen aus Mustern ----------

// pathValues sind Werte für die Parameter eines Musters, z. B. "id" für {id}.
type pathValues map[string]string

// routeParameterPattern findet die Parameter eines Musters: {id}, {rest...}, {$}.
var routeParameterPattern = regexp.MustCompile(`\{([^}]+)\}`)

// exampleValues füllen Parameter, die keine Zahl sind; alle anderen bekommen unknownObjectID. So
// trifft auch eine ungeschützte Route nie einen echten Datensatz.
var exampleValues = pathValues{"$": "", "seat": "A-01", "slug": "gibt-es-nicht", "size": "192", "path": "gibt-es-nicht.css"}

// splitRoutePattern trennt "GET /news/{id}" in Methode und Pfad. Ein Muster ohne Methode gilt als GET; das
// darf nur die 404-Seite "/" sein (classifyRoutes).
func splitRoutePattern(pattern string) (method, path string) {
	method, path, hasMethod := strings.Cut(pattern, " ")
	if !hasMethod {
		return http.MethodGet, pattern
	}
	return method, path
}

// routeParameters liefert die Namen der Parameter eines Musters ohne {$}.
func routeParameters(pattern string) []string {
	var names []string
	for _, match := range routeParameterPattern.FindAllStringSubmatch(pattern, -1) {
		if match[1] != "$" {
			names = append(names, strings.TrimSuffix(match[1], "..."))
		}
	}
	return names
}

// routeAddress macht aus einem Muster eine Adresse: values, sonst exampleValues, sonst unknownObjectID.
func routeAddress(pattern string, values pathValues) string {
	_, path := splitRoutePattern(pattern)
	return routeParameterPattern.ReplaceAllStringFunc(path, func(parameter string) string {
		name := strings.TrimSuffix(strings.Trim(parameter, "{}"), "...")
		if value, isGiven := values[name]; isGiven {
			return value
		}
		if value, hasExample := exampleValues[name]; hasExample {
			return value
		}
		return unknownObjectID
	})
}

// callRoute ruft eine Route ohne HTMX auf (Fehler tragen dann ihren Status) und liefert Antwort und Adresse.
func (c *client) callRoute(t *testing.T, pattern string, values pathValues, form url.Values) (response, string) {
	t.Helper()
	method, _ := splitRoutePattern(pattern)
	address := routeAddress(pattern, values)
	return c.send(t, method, address, form, false), address
}

// ---------- Ablauf ----------

// testRouteMatrix prüft alle Routen; die Schritte stehen an den Funktionen.
func (s *suite) testRouteMatrix(t *testing.T) {
	if s.adminClient == nil || s.orgaClient == nil || s.anonymous == nil || s.paypalFake == nil {
		t.Fatalf("sitzungen oder fake fehlen – vorige bereiche fehlgeschlagen")
	}
	groups := s.classifyRoutes(t)
	fixtures := s.createRouteMatrixFixtures(t)
	defer s.removeRouteMatrixFixtures(t, fixtures)

	s.testSearchCharacters(t, fixtures)
	s.testRoutesAnonymously(t, groups, fixtures.open)
	s.testAreasWithoutPermissions(t, groups, fixtures.player.client)
	s.testAreasWithAccessOnly(t, groups)
	s.testAreasWithoutAccess(t, groups)
	s.testAdministratorRoutes(t)
	s.testNoStore(t, fixtures)
	s.testObjectProtection(t, fixtures)
}

// routeGroups sind die registrierten Routen nach ihrem Schutz.
type routeGroups struct {
	public, login, admin, management []string
}

// isBelow meldet, ob path der Bereich selbst ist oder darunter liegt (/admin, /admin/…).
func isBelow(path, area string) bool {
	return path == area || strings.HasPrefix(path, area+"/")
}

// classifyRoutes ordnet jede registrierte Route ein: zuerst die öffentliche Liste (alte Adressen wie
// GET /admin/events leiten ohne Anmeldung weiter), dann der Pfad, dann die Liste für Angemeldete.
// Eine Route ohne Einordnung und ein Eintrag ohne Route, ohne Grund oder ohne Wirkung sind Fehler.
func (s *suite) classifyRoutes(t *testing.T) routeGroups {
	t.Helper()
	publicPatterns, loginPatterns := s.patternsOf(t, "öffentlich", allPublicRoutes()), s.patternsOf(t, "angemeldet", loginRoutes)
	entryPatterns, administratorPatterns := s.patternsOf(t, "Einstiegsseiten", areaEntryRoutes), s.patternsOf(t, "nur Administratoren", administratorRoutes)

	// 1. Jede Route in genau eine Gruppe
	var groups routeGroups
	groupOf := map[string]string{}
	for _, pattern := range s.application.RoutePatterns {
		_, path := splitRoutePattern(pattern)
		if !strings.Contains(pattern, " ") && pattern != "/" {
			t.Errorf("FAIL [%s] Route %q ohne Methode: gälte auch für POST und DELETE, geprüft würde nur GET", s.section, pattern)
		}
		switch {
		case publicPatterns[pattern]:
			groups.public, groupOf[pattern] = append(groups.public, pattern), "öffentlich"
		case isBelow(path, "/admin"):
			groups.admin, groupOf[pattern] = append(groups.admin, pattern), "Admin"
		case isBelow(path, "/management"):
			groups.management, groupOf[pattern] = append(groups.management, pattern), "Verwaltung"
		case loginPatterns[pattern]:
			groups.login, groupOf[pattern] = append(groups.login, pattern), "angemeldet"
		default:
			t.Errorf("FAIL [%s] Route %q ist nicht eingeordnet: mit Grund in publicRoutes oder loginRoutes eintragen (route_matrix_rules_test.go)", s.section, pattern)
		}
	}

	// 2. Jeder Eintrag wirkt auf eine Route seiner Gruppe
	checkEffective := func(listName string, patterns map[string]bool, allowedGroups ...string) {
		for pattern := range patterns {
			group := groupOf[pattern]
			if group == "" {
				t.Errorf("FAIL [%s] Liste „%s“: Eintrag %q ohne Route", s.section, listName, pattern)
			} else if !slices.Contains(allowedGroups, group) {
				t.Errorf("FAIL [%s] Liste „%s“: Eintrag %q wirkt nicht, die Route zählt als „%s“", s.section, listName, pattern, group)
			}
		}
	}
	checkEffective("öffentlich", publicPatterns, "öffentlich")
	checkEffective("angemeldet", loginPatterns, "angemeldet")
	checkEffective("Einstiegsseiten", entryPatterns, "Admin", "Verwaltung")
	checkEffective("nur Administratoren", administratorPatterns, "Admin", "Verwaltung")

	t.Logf("Routen: %d öffentlich, %d angemeldet, %d Admin, %d Verwaltung, davon %d nur Administratoren",
		len(groups.public), len(groups.login), len(groups.admin), len(groups.management), len(administratorRoutes))
	s.check(t, "Matrix: jede Gruppe hat Routen", "1", boolText(
		len(groups.public) > 0 && len(groups.login) > 0 && len(groups.admin) > 0 && len(groups.management) > 0))
	return groups
}

// patternsOf liefert die Muster einer Liste als Menge; doppelte Einträge und fehlende Gründe sind Fehler.
func (s *suite) patternsOf(t *testing.T, listName string, routes []listedRoute) map[string]bool {
	t.Helper()
	patterns := map[string]bool{}
	for _, route := range routes {
		if patterns[route.pattern] || route.reason == "" {
			t.Errorf("FAIL [%s] Liste „%s“: Eintrag %q doppelt oder ohne Grund", s.section, listName, route.pattern)
		}
		patterns[route.pattern] = true
	}
	return patterns
}

// testRoutesAnonymously ruft jede nicht öffentliche Route ohne Anmeldung auf: Weiterleitung zur
// Anmeldung, 401 oder 403. Unter /events/{id} steht ein sichtbares Event, sonst antwortete die Sperre
// (event_access.go) vorher mit 404. Gegenprobe: Keine öffentliche GET-Route verlangt eine Anmeldung, und
// unter /admin und /management ist nur öffentlich, was wirklich bloß weiterleitet.
func (s *suite) testRoutesAnonymously(t *testing.T, groups routeGroups, event matrixEvent) {
	t.Helper()
	valuesFor := func(pattern string) pathValues {
		if _, path := splitRoutePattern(pattern); isBelow(path, "/events") {
			return event.values()
		}
		return nil
	}
	for _, patterns := range [][]string{groups.login, groups.admin, groups.management} {
		for _, pattern := range patterns {
			answer, address := s.anonymous.callRoute(t, pattern, valuesFor(pattern), nil)
			isLoginRedirect := answer.Status == http.StatusSeeOther && strings.HasPrefix(answer.redirectURL(), "/login")
			if !isLoginRedirect && answer.Status != http.StatusUnauthorized && answer.Status != http.StatusForbidden {
				t.Errorf("FAIL [%s] anonym: %q (%s) → %s, erwartet 303 /login…, 401 oder 403", s.section, pattern, address, answer.codeAndRedirect())
			}
		}
	}
	for _, pattern := range groups.public {
		method, path := splitRoutePattern(pattern)
		if isBelow(path, "/admin") || isBelow(path, "/management") {
			s.checkLegacyRedirect(t, pattern)
			continue
		}
		if method != http.MethodGet {
			continue
		}
		answer, address := s.anonymous.callRoute(t, pattern, valuesFor(pattern), nil)
		if answer.Status == http.StatusUnauthorized || answer.Status == http.StatusForbidden || strings.HasPrefix(answer.redirectURL(), "/login?return_to=") {
			t.Errorf("FAIL [%s] öffentliche Route %q (%s) verlangt eine Anmeldung: %s – gehört sie in loginRoutes?", s.section, pattern, address, answer.codeAndRedirect())
		}
	}
}

// checkLegacyRedirect prüft eine öffentliche Route unter /admin oder /management: Sie antwortet jedem mit
// 301 auf eine Adresse eines der Bereiche. Sonst wäre eine Seite ohne Schutz, die jemand dort wieder
// anlegt, durch den alten Eintrag gedeckt.
func (s *suite) checkLegacyRedirect(t *testing.T, pattern string) {
	t.Helper()
	answer, address := s.anonymous.callRoute(t, pattern, nil, nil)
	target := answer.redirectURL()
	if answer.Status != http.StatusMovedPermanently || !isBelow(target, "/management") && !isBelow(target, "/admin/settings") {
		t.Errorf("FAIL [%s] öffentliche Route %q (%s) → %s, erlaubt ist dort nur 301 nach /management/… oder /admin/settings/…",
			s.section, pattern, address, answer.codeAndRedirect())
	}
}

// checkForbidden ruft Routen auf und erwartet überall 403. Der Schutz der Bereiche steht vor jedem
// Laden, ein 404 hieße also, dass die Route ohne Recht schon nach dem Objekt sucht.
func (s *suite) checkForbidden(t *testing.T, viewerName string, viewer *client, patterns []string) {
	t.Helper()
	for _, pattern := range patterns {
		if answer, address := viewer.callRoute(t, pattern, nil, nil); answer.Status != http.StatusForbidden {
			t.Errorf("FAIL [%s] %s: %q (%s) → %s, erwartet 403", s.section, viewerName, pattern, address, answer.codeAndRedirect())
		}
	}
}

// testAreasWithoutPermissions ruft alle Routen von Admin und Verwaltung als Teilnehmer ohne Rechte auf.
func (s *suite) testAreasWithoutPermissions(t *testing.T, groups routeGroups, participant *client) {
	t.Helper()
	s.check(t, "Matrix: Teilnehmer ist angemeldet", "200", participant.get(t, "/account").code())
	s.checkForbidden(t, "Teilnehmer", participant, groups.admin)
	s.checkForbidden(t, "Teilnehmer", participant, groups.management)
}

// testAreasWithAccessOnly ruft alle Routen beider Bereiche mit nur einem Zugangsrecht auf. Erlaubt sind
// allein die Einstiegsseiten des eigenen Bereichs (areaEntryRoutes), und die müssen sich öffnen.
func (s *suite) testAreasWithAccessOnly(t *testing.T, groups routeGroups) {
	t.Helper()
	entryPatterns := s.patternsOf(t, "Einstiegsseiten", areaEntryRoutes)
	for _, access := range []struct{ permission, nickname, area string }{
		{"admin.access", "MatrixNurAdmin", "/admin"},
		{"management.access", "MatrixNurVerwaltung", "/management"},
	} {
		viewer, _ := s.createAccountWithRole(t, access.nickname, access.nickname, strings.ToLower(access.nickname)+"@example.org", access.permission)
		s.check(t, "Matrix: "+access.nickname+" ist angemeldet", "200", viewer.get(t, "/account").code())
		var forbiddenPatterns []string
		for _, pattern := range slices.Concat(groups.admin, groups.management) {
			_, path := splitRoutePattern(pattern)
			if !entryPatterns[pattern] || !isBelow(path, access.area) {
				forbiddenPatterns = append(forbiddenPatterns, pattern)
				continue
			}
			answer, _ := viewer.callRoute(t, pattern, nil, nil)
			s.check(t, "Matrix: "+access.permission+" öffnet "+pattern, "200", answer.code())
		}
		s.checkForbidden(t, "nur "+access.permission, viewer, forbiddenPatterns)
	}
}

// permissionsExcept liefert alle Rechte außer den genannten.
func permissionsExcept(excluded ...string) []string {
	var permissions []string
	for _, group := range auth.Groups() {
		for _, permission := range group.Permissions {
			if key := string(permission.Key); !slices.Contains(excluded, key) {
				permissions = append(permissions, key)
			}
		}
	}
	return permissions
}

// testAreasWithoutAccess ruft alle Routen eines Bereichs mit einem Konto auf, das jedes Recht hat außer
// dem Zugang zu diesem Bereich. Das fällt auf, wenn eine Route nur das Fachrecht prüft (Guard.Require statt
// RequireAdmin oder RequireManagement).
func (s *suite) testAreasWithoutAccess(t *testing.T, groups routeGroups) {
	t.Helper()
	for _, missing := range []struct {
		permission, nickname, otherPage string
		patterns                        []string
	}{
		{"admin.access", "MatrixOhneAdmin", "/management/events", groups.admin},
		{"management.access", "MatrixOhneVerwaltung", "/admin/users", groups.management},
	} {
		viewer, _ := s.createAccountWithRole(t, missing.nickname, missing.nickname, strings.ToLower(missing.nickname)+"@example.org",
			permissionsExcept(missing.permission)...)
		s.check(t, "Matrix: "+missing.nickname+" darf in den anderen Bereich", "200", viewer.get(t, missing.otherPage).code())
		s.checkForbidden(t, "alle Rechte außer "+missing.permission, viewer, missing.patterns)
	}
}

// administratorGuardPattern findet, wo eine Route mit Guard.RequireAdministrator registriert wird.
var administratorGuardPattern = regexp.MustCompile(`guard\.RequireAdministrator\(`)

// countAdministratorGuards zählt die Aufrufe von Guard.RequireAdministrator im Code unter internal/.
func countAdministratorGuards(t *testing.T) int {
	t.Helper()
	count := 0
	sourceFiles := os.DirFS("../../internal")
	err := fs.WalkDir(sourceFiles, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		source, err := fs.ReadFile(sourceFiles, path)
		count += len(administratorGuardPattern.FindAll(source, -1))
		return err
	})
	if err != nil {
		t.Fatalf("quelltext lesen: %v", err)
	}
	return count
}

// testAdministratorRoutes ruft die Routen nur für Administratoren mit einem Konto auf, das alle Rechte
// hat, aber keine Administrator-Rolle: 403 mit der eigenen Meldung, nicht mit der allgemeinen. Dass keine
// solche Route in der Liste fehlt, zeigt die Zahl der Stellen im Code.
func (s *suite) testAdministratorRoutes(t *testing.T) {
	t.Helper()
	if count := countAdministratorGuards(t); count != len(administratorRoutes) {
		t.Errorf("FAIL [%s] %d Routen nutzen Guard.RequireAdministrator, administratorRoutes nennt %d (route_matrix_rules_test.go)",
			s.section, count, len(administratorRoutes))
	}
	viewer, _ := s.createAccountWithRole(t, "MatrixAlleRechte", "MatrixAlleRechte", "matrixallerechte@example.org", permissionsExcept()...)
	s.check(t, "Matrix: alle Rechte wirken", "200|200|200", viewer.get(t, "/admin/settings/keycloak").code()+"|"+
		viewer.get(t, "/admin/roles").code()+"|"+viewer.get(t, "/management/events").code())
	for _, route := range administratorRoutes {
		answer, address := viewer.callRoute(t, route.pattern, nil, nil)
		if answer.Status != http.StatusForbidden || !strings.Contains(answer.Body, administratorsOnlyMessage) {
			t.Errorf("FAIL [%s] alle Rechte ohne Administrator-Rolle: %q (%s) → %s, erwartet 403 mit „%s“",
				s.section, route.pattern, address, answer.codeAndRedirect(), administratorsOnlyMessage)
		}
	}
}

// ---------- Objektschutz ----------

// testObjectProtection prüft für jede Route Angemeldeter mit einem Objekt in der Adresse fremde,
// verborgene und unbekannte Objekte samt Gegenprobe durch den Besitzer (runObjectCheck). Welche Routen
// das sind, sagt loginRoutes: Fehlt zu einer die Prüfung, schlägt der Bereich fehl.
func (s *suite) testObjectProtection(t *testing.T, fixtures *routeMatrixFixtures) {
	t.Helper()
	openChecks := slices.Concat(fixtures.accountObjectChecks(),
		fixtures.eventObjectChecks(fixtures.open, fixtures.hidden), fixtures.tournamentObjectChecks(fixtures.open, fixtures.hidden))
	hiddenChecks := slices.Concat(
		fixtures.eventObjectChecks(fixtures.hidden, fixtures.open), fixtures.tournamentObjectChecks(fixtures.hidden, fixtures.open))
	s.checkForeignAttempts(t, openChecks)
	for i := range hiddenChecks {
		hiddenChecks[i].foreign = []foreignAttempt{{name: "verborgenes Event", viewer: fixtures.player.client, code: "404"}}
	}

	// 1. Vollständig: jede Route mit Objekt hat eine Prüfung, jede Prüfung eine Route
	checkedPatterns := map[string]bool{}
	for _, check := range openChecks {
		checkedPatterns[check.pattern] = true
	}
	loginPatterns := map[string]bool{}
	for _, route := range loginRoutes {
		loginPatterns[route.pattern] = true
		if len(routeParameters(route.pattern)) > 0 && !checkedPatterns[route.pattern] {
			t.Errorf("FAIL [%s] Route %q nennt ein Objekt, aber keine Objektprüfung deckt sie ab: in accountObjectChecks, eventObjectChecks oder tournamentObjectChecks eintragen (route_matrix_rules_test.go)", s.section, route.pattern)
		}
	}
	for pattern := range checkedPatterns {
		if !loginPatterns[pattern] {
			t.Errorf("FAIL [%s] Objektprüfung für %q, aber loginRoutes kennt die Route nicht", s.section, pattern)
		}
	}

	// 2. Erst das offene, dann das verborgene Event
	for _, check := range slices.Concat(openChecks, hiddenChecks) {
		s.runObjectCheck(t, fixtures, check)
	}
	t.Logf("Objektschutz: %d Routen, %d Prüfungen", len(checkedPatterns), len(openChecks)+len(hiddenChecks))
}

// checkForeignAttempts prüft die Prüfungen selbst: Jede hat einen fremden Zugriff, und jeder Parameter nennt
// dabei mindestens einmal ein anderes, echtes Objekt (Schicht, Turnier, Team … eines anderen). Eine unbekannte ID
// allein bewiese nur, dass es das Objekt geben muss. Für {id} genügt ein anderes Konto: Das andere Event
// ist das verborgene, das alle Prüfungen noch einmal durchlaufen.
func (s *suite) checkForeignAttempts(t *testing.T, checks []objectCheck) {
	t.Helper()
	for _, check := range checks {
		if len(check.foreign) == 0 {
			t.Errorf("FAIL [%s] Objektprüfung für %q ohne fremden Zugriff", s.section, check.pattern)
		}
		for _, parameter := range routeParameters(check.pattern) {
			namesOtherObject := slices.ContainsFunc(check.foreign, func(foreign foreignAttempt) bool {
				value := foreign.values[parameter]
				return value != "" && value != check.values[parameter] && value != unknownObjectID
			})
			if parameter != "id" && !namesOtherObject {
				t.Errorf("FAIL [%s] Objektprüfung für %q: kein fremder Zugriff mit einem anderen Objekt als {%s}", s.section, check.pattern, parameter)
			}
		}
	}
}

// runObjectCheck führt eine Prüfung aus: Erst scheitern die fremden Zugriffe und die unbekannten IDs und
// lassen die Daten der Besitzer unverändert, dann hat der Besitzer mit denselben Werten Erfolg. Ohne
// diese Gegenprobe könnte eine Formularprüfung die Objektprüfung verdecken.
func (s *suite) runObjectCheck(t *testing.T, fixtures *routeMatrixFixtures, check objectCheck) {
	t.Helper()
	before := s.ownedData(t, fixtures)
	attempt := func(name string, viewer *client, values pathValues, form url.Values, wantCode string) response {
		t.Helper()
		answer, address := viewer.callRoute(t, check.pattern, values, form)
		if answer.code() != wantCode {
			t.Errorf("FAIL [%s] %s: %q (%s) → %s, erwartet %s", s.section, name, check.pattern, address, answer.codeAndRedirect(), wantCode)
		}
		return answer
	}

	// 1. Fremde Objekte
	for _, foreign := range check.foreign {
		values, form := check.values, check.form
		if foreign.values != nil {
			values = foreign.values
		}
		if foreign.form != nil {
			form = foreign.form
		}
		if foreign.code != "403" && foreign.code != "404" && foreign.reason == "" {
			t.Errorf("FAIL [%s] %s: %q erwartet %s ohne Grund", s.section, foreign.name, check.pattern, foreign.code)
		}
		answer := attempt(foreign.name, foreign.viewer, values, form, foreign.code)
		if !strings.HasPrefix(answer.redirectURL(), foreign.redirectPrefix) {
			t.Errorf("FAIL [%s] %s: %q leitet nach %q, erwartet %s…", s.section, foreign.name, check.pattern, answer.redirectURL(), foreign.redirectPrefix)
		}
		s.checkUnchanged(t, foreign.name+": "+check.pattern, before, s.ownedData(t, fixtures))
	}

	// 2. Unbekannte IDs: jeder Parameter einzeln, alles andere stimmt
	for _, parameter := range routeParameters(check.pattern) {
		values := maps.Clone(check.values)
		values[parameter] = unknownObjectID
		attempt("Besitzer, unbekannte "+parameter, check.owner, values, check.form, "404")
	}
	s.checkUnchanged(t, "unbekannte ID: "+check.pattern, before, s.ownedData(t, fixtures))

	// 3. Gegenprobe: der Besitzer mit denselben Werten
	attempt("Besitzer", check.owner, check.values, check.form, check.ownerCode)
	method, _ := splitRoutePattern(check.pattern)
	if method == http.MethodGet || check.changesNothingBecause != "" {
		s.checkUnchanged(t, "Besitzer liest nur: "+check.pattern, before, s.ownedData(t, fixtures))
	} else if before == s.ownedData(t, fixtures) {
		t.Errorf("FAIL [%s] Besitzer: %q ändert nichts – die Gegenprobe beweist so nichts", s.section, check.pattern)
	}
}

// checkUnchanged meldet die erste Tabelle, deren Zeilen sich geändert haben.
func (s *suite) checkUnchanged(t *testing.T, name, before, after string) {
	t.Helper()
	linesBefore, linesAfter := strings.Split(before, "\n"), strings.Split(after, "\n")
	for i := range linesBefore {
		if linesBefore[i] != linesAfter[i] {
			t.Errorf("FAIL [%s] %s: Daten der Besitzer geändert\nvorher  %s\nnachher %s", s.section, name, linesBefore[i], linesAfter[i])
			return
		}
	}
}
