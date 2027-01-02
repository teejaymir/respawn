//go:build e2e

package e2e

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

// Teil des Bereichs „Pflicht zum zweiten Faktor“: Die Pflicht gilt für jede Route unter /admin und /management, je Schalter einzeln. Eine Route, die an den
// Wächtern vorbeigeht, fällt hier auf. Ausgenommen sind nur die alten Adressen (legacyRedirectPrefixes), die bloß weiterleiten.

// anyPermissionRoutes genügt eines von mehreren Fachrechten. Das prüft Guard.RequireAny erst nach dem Zugang zum Bereich und damit nach der Pflicht: Wer keins
// davon hat, richtet erst den Code ein, den der Bereich ohnehin verlangt, und bekommt danach 403.
var anyPermissionRoutes = []string{"GET /management/news", "POST /management/news/preview", "GET /management/circulars", "GET /management/circulars/{id}"}

// testRequiredRoutes ruft alle Routen beider Bereiche mit jedem Schalter auf.
func testRequiredRoutes(t *testing.T, area *secondFactorArea, requirement *requirementSwitch) {
	groups := area.classifyRoutes(t)
	unproven, proven := area.newOwner(t, area.administratorRoleID), area.newOwnerWithCode(t, area.administratorRoleID)
	participant := area.newOwner(t, "")
	// Nur die Zugangsrechte: Mit ihnen bleiben fast alle Routen verboten, die Prüfung der Rechte kommt also zuerst
	accessOnly := area.newOwner(t, area.managementRoleID)
	entryRoleID := area.queryText(t, "INSERT INTO roles (name) VALUES ('Zweitcode Zugang') RETURNING id")
	defer area.exec(t, "DELETE FROM roles WHERE id = $1", entryRoleID)
	area.exec(t, "INSERT INTO role_permissions (role_id, permission) VALUES ($1, 'admin.access')", entryRoleID)
	area.giveRole(t, accessOnly.email, entryRoleID)

	// 1. Ausgangslage mit ausgeschalteten Schaltern. Als Administrator nur lesen: Schreiben ohne Formular würde Einstellungen leeren
	readable := func(patterns []string) (readable []string) {
		for _, pattern := range patterns {
			if method, _ := splitRoutePattern(pattern); method == http.MethodGet {
				readable = append(readable, pattern)
			}
		}
		return readable
	}
	answerTo := func(owner *codeOwner, pattern string) string {
		answer, _ := owner.browser.callRoute(t, pattern, nil, nil)
		return answer.codeAndRedirect()
	}
	before := map[string]string{}
	for _, pattern := range readable(slices.Concat(groups.admin, groups.management)) {
		before[pattern] = answerTo(unproven, pattern)
	}

	// 2. Je Schalter: der eigene Bereich zu, der andere wie vorher
	for _, required := range []struct {
		name, target string
		isAdmin      bool
		closed, open []string
	}{
		{"Admin", toAdminSetup, true, groups.admin, groups.management},
		{"Verwaltung", toManagementSetup, false, groups.management, groups.admin},
	} {
		requirement.set(t, required.isAdmin, !required.isAdmin)
		for _, pattern := range required.closed {
			method, _ := splitRoutePattern(pattern)
			answer, address := unproven.browser.callRoute(t, pattern, nil, nil)
			htmxAnswer := unproven.browser.send(t, method, address, nil, true)
			if answer.codeAndRedirect() != "303 "+required.target || htmxAnswer.code()+" "+htmxAnswer.header("HX-Redirect") != "401 "+required.target {
				t.Errorf("FAIL [%s] Pflicht für %s, nicht belegt: %q (%s) → %s, HTMX %s %s, erwartet %s", area.section, required.name, pattern, address, answer.codeAndRedirect(),
					htmxAnswer.code(), htmxAnswer.header("HX-Redirect"), required.target)
			}
			if anonymous, _ := area.anonymous.callRoute(t, pattern, nil, nil); !strings.HasPrefix(anonymous.redirectURL(), "/login") {
				t.Errorf("FAIL [%s] Pflicht für %s, ohne Anmeldung: %q → %s, erwartet die Anmeldung", area.section, required.name, pattern, anonymous.codeAndRedirect())
			}
			want := "403 "
			if pattern == "GET /admin" || pattern == "GET /management" || slices.Contains(anyPermissionRoutes, pattern) {
				want = "303 " + required.target
			}
			if got := answerTo(accessOnly, pattern); got != want {
				t.Errorf("FAIL [%s] Pflicht für %s, nur Zugangsrechte: %q → %s, erwartet %s", area.section, required.name, pattern, got, want)
			}
		}
		area.checkForbidden(t, "Pflicht für "+required.name+", Teilnehmer", participant.browser, required.closed)
		for _, pattern := range readable(required.closed) {
			area.check(t, "Pflicht für "+required.name+", belegt: "+pattern+" wie vorher", before[pattern], answerTo(proven, pattern))
		}
		for _, pattern := range readable(required.open) {
			area.check(t, "Pflicht für "+required.name+", nicht belegt: "+pattern+" im anderen Bereich wie vorher", before[pattern], answerTo(unproven, pattern))
		}
	}
	area.check(t, "Geprüft: viele Routen, darunter solche, die sich öffnen", "1|1", boolText(len(before) > 60)+"|"+boolText(before["GET /admin"] == "200 "))
}
