//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Bereich „Pflicht zum zweiten Faktor“: Die beiden Schalter unter Admin → Zwei-Faktor-Anmeldung und was sie bewirken (#283). Hier steht die Regel, die
// Admin-Seite in second_factor_requirement_page_test.go, alle Routen in second_factor_required_routes_test.go, Codes aus Keycloak in
// second_factor_required_keycloak_test.go.

const (
	requirementPath         = "/admin/settings/second-factor"
	requirementAccountsPath = requirementPath + "/accounts"
	// Wohin die Pflicht führt, je Bereich
	toAdminSetup      = secondFactorPath + "?required=admin"
	toManagementSetup = secondFactorPath + "?required=management"
	// Was die Seite zum Einrichten dann sagt
	adminNeedsFactor      = "Für den Admin-Bereich brauchst du einen zweiten Faktor. Richte ihn hier ein, danach kommst du wieder hinein."
	managementNeedsFactor = "Für die Verwaltung brauchst du einen zweiten Faktor. Richte ihn hier ein, danach kommst du wieder hinein."
	elsewhereHint         = "Hast du in der gemeinsamen Anmeldung schon einen Code?"
	endImpersonationFirst = "Beende zuerst die Übernahme"
)

// requirementSwitch stellt die beiden Schalter über die Seite.
type requirementSwitch struct {
	suite *suite
	// administrator ist eine eigene Sitzung des ersten Administrators, hier ohne Code als belegt markiert: So lassen sich die Schalter auch dann wieder
	// ausschalten, wenn ein Test mittendrin abbricht.
	administrator *client
}

// newRequirementSwitch meldet den ersten Administrator an.
func (s *suite) newRequirementSwitch(t *testing.T) *requirementSwitch {
	t.Helper()
	administrator := s.newClient(t)
	administrator.post(t, "/login", formValues("email", "chef@example.org", "password", "geheim123"))
	s.exec(t, `UPDATE sessions SET second_factor = 'app_code' WHERE token_hash = (SELECT token_hash FROM sessions session
		JOIN users ON users.id = session.user_id WHERE users.email = 'chef@example.org' ORDER BY session.created_at DESC LIMIT 1)`)
	return &requirementSwitch{suite: s, administrator: administrator}
}

// requirementForm ist das Formular der Schalter ohne den Stand.
func requirementForm(isForAdmin, isForManagement bool) url.Values {
	form := url.Values{}
	if isForAdmin {
		form.Set("is_required_for_admin", "on")
	}
	if isForManagement {
		form.Set("is_required_for_management", "on")
	}
	return form
}

// set stellt beide Schalter und prüft, dass es geklappt hat.
func (requirement *requirementSwitch) set(t *testing.T, isForAdmin, isForManagement bool) {
	t.Helper()
	answer := requirement.administrator.saveLoaded(t, requirementPath, requirementForm(isForAdmin, isForManagement))
	if answer.Status == http.StatusConflict { // eine zweite App hat sie geändert; danach ist der Stand frisch
		answer = requirement.administrator.saveLoaded(t, requirementPath, requirementForm(isForAdmin, isForManagement))
	}
	requirement.suite.check(t, "Schalter gestellt", requirementPath+"|"+boolText(isForAdmin)+boolText(isForManagement), answer.header("HX-Redirect")+"|"+requirement.suite.storedRequirement(t))
}

// off schaltet beide aus. Mit defer aufrufen: Die nächsten Bereiche brauchen Admin und Verwaltung ohne Code.
func (requirement *requirementSwitch) off(t *testing.T) {
	t.Helper()
	requirement.set(t, false, false)
}

// storedRequirement liefert die beiden Schalter in der Datenbank: „10“ = nur Admin.
func (s *suite) storedRequirement(t *testing.T) string {
	t.Helper()
	return s.queryText(t, "SELECT is_required_for_admin::int || '' || is_required_for_management::int FROM second_factor_settings")
}

// reach ruft eine Seite gewöhnlich und über HTMX auf und liefert „Status Ziel|Status HX-Redirect“.
func (c *client) reach(t *testing.T, path string) string {
	t.Helper()
	htmxAnswer := c.getHTMX(t, path)
	return c.get(t, path).codeAndRedirect() + "|" + htmxAnswer.code() + " " + htmxAnswer.header("HX-Redirect")
}

// ledTo ist das Ergebnis von reach, wenn die Pflicht nach target führt, opened das einer offenen Seite.
func (s *suite) ledTo(target string) string { return "303 " + target + "|401 " + target }

const opened = "200 |200 "

// testRequiredSecondFactor läuft vor der Routen-Matrix und lässt beide Schalter aus.
func (s *suite) testRequiredSecondFactor(t *testing.T) {
	s.check(t, "Beide Schalter sind anfangs aus", "00", s.storedRequirement(t))
	area := s.newSecondFactorArea(t)
	defer area.remove(t)
	requirement := s.newRequirementSwitch(t)
	defer requirement.off(t)

	for _, part := range []struct {
		name string
		run  func(*testing.T, *secondFactorArea, *requirementSwitch)
	}{
		{"Regel", testRequirementRule},
		{"Einrichten", testRequiredSetUp},
		{"Code entfernt", testRequiredCodeRemoved},
		{"Übernahme", testRequiredDuringImpersonation},
		{"Speichern", testRequirementSave},
		{"Speichern, zugleich und abgebrochen", testRequirementSaveRaces},
		{"Ohne Schlüssel und Neustart", testRequirementOtherApp},
		{"Zahlen je Bereich", testRequirementAccounts},
		{"Alle Routen", testRequiredRoutes},
	} {
		t.Run(part.name, func(t *testing.T) {
			defer requirement.off(t) // auch nach t.Fatal
			part.run(t, area, requirement)
		})
	}
	area.checkNothingLogged(t)
}

// testRequirementRule prüft die Regel: je Schalter, belegt und nicht belegt, lesen und schreiben.
func testRequirementRule(t *testing.T, area *secondFactorArea, requirement *requirementSwitch) {
	unproven, proven := area.newOwner(t, area.administratorRoleID), area.newOwnerWithCode(t, area.administratorRoleID)
	participant := area.newOwner(t, "")
	const adminPage, managementPage = "/admin/users", "/management/support-categories"
	createRole := func(owner *codeOwner, name string) string {
		answer := owner.browser.post(t, "/admin/roles", formValues("name", name, "color", "#336699"))
		created := area.queryText(t, "SELECT count(*) FROM roles WHERE name = $1", name)
		area.exec(t, "DELETE FROM roles WHERE name = $1", name)
		return answer.code() + "|" + created
	}
	createCategory := func(owner *codeOwner, name string) string {
		answer := owner.browser.postHTMX(t, "/management/support-categories", formValues("name", name))
		created := area.queryText(t, "SELECT count(*) FROM support_categories WHERE name = $1", name)
		area.exec(t, "DELETE FROM support_categories WHERE name = $1", name)
		return answer.code() + "|" + created
	}
	for _, testCase := range []struct {
		name                        string
		isForAdmin, isForManagement bool
		wantAdmin, wantManagement   string // ohne Code
		wantRole, wantCategory      string // „Status|angelegt“, ohne Code
	}{
		{"beide aus", false, false, opened, opened, "303|1", "200|1"},
		{"nur Admin", true, false, area.ledTo(toAdminSetup), opened, "303|0", "200|1"},
		{"nur Verwaltung", false, true, opened, area.ledTo(toManagementSetup), "303|1", "401|0"},
		{"beide an", true, true, area.ledTo(toAdminSetup), area.ledTo(toManagementSetup), "303|0", "401|0"},
	} {
		requirement.set(t, testCase.isForAdmin, testCase.isForManagement)
		area.check(t, testCase.name+", nicht belegt: Admin", testCase.wantAdmin, unproven.browser.reach(t, adminPage))
		area.check(t, testCase.name+", nicht belegt: Verwaltung", testCase.wantManagement, unproven.browser.reach(t, managementPage))
		area.check(t, testCase.name+", nicht belegt: Rolle anlegen", testCase.wantRole, createRole(unproven, "Pflicht Rolle"))
		area.check(t, testCase.name+", nicht belegt: Kategorie anlegen (HTMX)", testCase.wantCategory, createCategory(unproven, "Pflicht Kategorie"))
		area.check(t, testCase.name+", belegt: beide Bereiche offen", opened+" "+opened, proven.browser.reach(t, adminPage)+" "+proven.browser.reach(t, managementPage))
		area.check(t, testCase.name+", belegt: beides anlegen", "303|1 200|1", createRole(proven, "Pflicht Rolle")+" "+createCategory(proven, "Pflicht Kategorie"))
		area.check(t, testCase.name+": ohne Recht 403, ohne Anmeldung zur Anmeldung", "403 |403  403 |403  1", participant.browser.reach(t, adminPage)+" "+
			participant.browser.reach(t, managementPage)+" "+has(area.anonymous.get(t, adminPage).redirectURL(), "/login"))
		area.check(t, testCase.name+", nicht belegt: der Rest der Seite bleibt offen", "200|200|200", unproven.browser.get(t, "/").code()+"|"+unproven.browser.get(t, "/account").code()+
			"|"+unproven.browser.get(t, "/events").code())
	}
	area.check(t, "Nur für Administratoren: erst der zweite Faktor, dann „nur Administratoren“", "303 "+toAdminSetup, unproven.browser.get(t, requirementPath).codeAndRedirect())
}

// testRequiredSetUp prüft die Seite zum Einrichten: der Hinweis je Bereich, nur wenn er stimmt, und der Weg zurück.
func testRequiredSetUp(t *testing.T, area *secondFactorArea, requirement *requirementSwitch) {
	owner := area.newOwner(t, area.adminRoleID)
	area.giveRole(t, owner.email, area.managementRoleID)
	hints := func(path string) string {
		page := owner.browser.get(t, path)
		return page.code() + "|" + has(page.Body, adminNeedsFactor) + "|" + has(page.Body, managementNeedsFactor) + "|" + has(page.Body, `name="required"`) + "|" + has(page.Body, elsewhereHint)
	}
	const noHint = "200|0|0|0|0"
	area.check(t, "Schalter aus: kein Hinweis, auch wenn die Adresse ihn verlangt", noHint+" "+noHint, hints(toAdminSetup)+" "+hints(toManagementSetup))
	requirement.set(t, true, false)
	area.check(t, "Admin verlangt ihn: Hinweis, nicht für die Verwaltung", "200|1|0|1|0 "+noHint, hints(toAdminSetup)+" "+hints(toManagementSetup))
	for _, value := range []string{"", "Admin", "admin ", "https://example.org", "//example.org", "%3Cscript%3Ealert(1)%3C/script%3E", "\\", "admin&required=x"} {
		want := noHint
		if value == "admin&required=x" { // der erste Wert gilt
			want = "200|1|0|1|0"
		}
		area.check(t, "Wert "+value, want, hints(secondFactorPath+"?required="+strings.ReplaceAll(value, " ", "%20")))
	}
	page := owner.browser.get(t, secondFactorPath+"?required=%3Cscript%3Epflicht%3C/script%3E")
	area.check(t, "Nichts aus der Adresse steht auf der Seite", "0", has(page.Body, "pflicht"))
	area.exec(t, "DELETE FROM user_roles WHERE user_id = $1 AND role_id = $2", owner.id, area.adminRoleID)
	area.check(t, "Wer nicht in den Bereich darf, liest den Hinweis nicht", noHint, hints(toAdminSetup))
	area.giveRole(t, owner.email, area.adminRoleID)

	// Ein falscher Code behält den Hinweis und den Weg zurück
	requirement.set(t, true, true)
	owner.openSetup(t)
	loaded := owner.browser.get(t, toManagementSetup)
	owner.readKey(t, loaded.Body)
	form := withValues(hiddenFieldsIn(t, loaded.Body, secondFactorPath), "new_code", owner.wrongCode(), "current_password", owner.password)
	refused := owner.browser.postHTMX(t, secondFactorPath, form)
	area.check(t, "Falscher Code: Hinweis bleibt", "200|1|1|1", refused.code()+"|"+has(refused.Body, wrongNewCode)+"|"+has(refused.Body, managementNeedsFactor)+"|"+
		has(refused.Body, `name="required" value="management"`))

	// Eingerichtet
	form.Set("new_code", owner.codeAt(0))
	done := owner.browser.postHTMX(t, secondFactorPath, form)
	area.check(t, "Eingerichtet: zehn Ersatzcodes und der Knopf in die Verwaltung, kein Hinweis mehr", "10|1|0|0", fmt.Sprintf("%d|%s|%s|%s", owner.readRecoveryCodes(done.Body),
		has(done.Body, `href="/management">Aufgeschrieben, weiter zur Verwaltung`), has(done.Body, `href="/admin">`), has(done.Body, managementNeedsFactor)))
	area.check(t, "… beide Bereiche sind offen", "200|403", owner.browser.get(t, "/admin/users").code()+"|"+owner.browser.get(t, "/management").code())
	area.check(t, "… und die Seite sagt nichts mehr von der Pflicht", noHint+"|0", hints(toManagementSetup)+"|"+has(owner.browser.get(t, toManagementSetup).Body, "verlangt einen zweiten Faktor"))

	admin := area.newOwner(t, area.adminRoleID)
	loaded = admin.browser.get(t, toAdminSetup)
	admin.readKey(t, loaded.Body)
	done = admin.browser.post(t, secondFactorPath, withValues(hiddenFieldsIn(t, loaded.Body, secondFactorPath), "new_code", admin.codeAt(0), "current_password", admin.password))
	area.check(t, "Ohne HTMX, vom Admin-Bereich: Knopf dorthin", "200|1|0|200", done.code()+"|"+has(done.Body, `href="/admin">Aufgeschrieben, weiter zum Admin-Bereich`)+"|"+
		has(done.Body, "Ich habe sie aufgeschrieben")+"|"+admin.browser.get(t, "/admin").code())
	plain := area.newOwner(t, area.adminRoleID)
	done = plain.browser.post(t, secondFactorPath, withValues(plain.openSetup(t), "required", "https://example.org"))
	area.check(t, "Erfundener Bereich im Formular: der gewöhnliche Knopf", "200|1|0", done.code()+"|"+has(done.Body, `href="/account">Ich habe sie aufgeschrieben`)+"|"+has(done.Body, `href="https://example.org`))

	// Kein Passwort: wie sonst auch
	withoutPassword := area.newOwner(t, area.adminRoleID)
	area.exec(t, "UPDATE users SET password_hash = NULL WHERE id = $1", withoutPassword.id)
	loaded = withoutPassword.browser.get(t, toAdminSetup)
	withoutPassword.readKey(t, loaded.Body)
	refused = withoutPassword.browser.post(t, secondFactorPath, withValues(hiddenFieldsIn(t, loaded.Body, secondFactorPath), "new_code", withoutPassword.codeAt(0), "current_password", codePassword))
	area.check(t, "Konto ohne Passwort: Verweis auf „Passwort vergessen?“, der Hinweis bleibt", "422|1|1", codeAndMessage(refused, "Passwort vergessen?")+"|"+has(refused.Body, adminNeedsFactor))
}

// testRequiredCodeRemoved prüft, dass der Bereich zu ist, sobald der Code weg ist.
func testRequiredCodeRemoved(t *testing.T, area *secondFactorArea, requirement *requirementSwitch) {
	owner := area.newOwnerWithCode(t, area.adminRoleID)
	requirement.set(t, true, false)
	area.check(t, "Mit eigenem Code offen", opened, owner.browser.reach(t, "/admin/users"))
	area.check(t, "Selbst entfernt: Sitzung nicht mehr belegt, Bereich zu", "303|0|0|nicht belegt|"+area.ledTo(toAdminSetup),
		owner.browser.post(t, removeSecondFactorPath, owner.changeForm(owner.freshCode(t))).code()+"|"+owner.state(t)+"|"+owner.browser.reach(t, "/admin/users"))
	owner.setUp(t)
	area.check(t, "… neu eingerichtet: wieder offen", opened, owner.browser.reach(t, "/admin/users"))

	area.check(t, "Durch die Orga entfernt: alle Sitzungen weg, zur Anmeldung", "303|0|0|keine|1", requirement.administrator.post(t, removeForOtherPath(owner.id), nil).code()+"|"+
		owner.state(t)+"|"+has(owner.browser.get(t, "/admin/users").redirectURL(), "/login"))
	owner.browser = area.loginPlayer(t, owner.email)
	area.check(t, "… angemeldet ohne Code: Seite zum Einrichten", area.ledTo(toAdminSetup), owner.browser.reach(t, "/admin/users"))

	// Eine Sitzung ohne Beleg trotz eigenem Code: Einrichten geht nicht noch einmal, also sagt die Seite, was hilft
	owner.giveCode(t)
	page := owner.browser.get(t, toAdminSetup)
	area.check(t, "Code vorhanden, Sitzung nicht belegt: ab- und wieder anmelden", "200|1|0", codeAndMessage(page,
		"Der Admin-Bereich verlangt einen zweiten Faktor. Deinen Code hast du schon eingerichtet, diese Anmeldung lief aber ohne ihn.")+"|"+has(page.Body, adminNeedsFactor))
	owner.browser = area.newClient(t)
	area.check(t, "… mit Code angemeldet: offen", "303|"+opened, owner.sendLogin(t, owner.browser, owner.password, owner.freshCode(t)).code()+"|"+owner.browser.reach(t, "/admin/users"))
}

// testRequiredDuringImpersonation prüft, dass während einer Übernahme die Person davor zählt und sie immer herauskommt.
func testRequiredDuringImpersonation(t *testing.T, area *secondFactorArea, requirement *requirementSwitch) {
	member := area.newOwner(t, area.managementRoleID)
	area.giveRole(t, member.email, area.adminRoleID)
	memberWithCode := area.newOwnerWithCode(t, area.adminRoleID)
	unproven, proven := area.newOwner(t, area.administratorRoleID), area.newOwnerWithCode(t, area.administratorRoleID)
	impersonate := func(administrator, other *codeOwner) string {
		return administrator.browser.postHTMX(t, "/admin/users/"+other.id+"/impersonate", nil).code()
	}
	area.check(t, "Beide übernehmen jemanden, solange die Schalter aus sind", "200|200|"+opened, impersonate(unproven, member)+"|"+impersonate(proven, member)+"|"+
		unproven.browser.reach(t, "/admin/users"))

	requirement.set(t, true, true)
	area.check(t, "Eingeschaltet, Person davor nicht belegt: zur Startseite", area.ledTo("/"), unproven.browser.reach(t, "/admin/users"))
	area.check(t, "… auch in der Verwaltung", area.ledTo("/"), unproven.browser.reach(t, "/management"))
	area.check(t, "… mit Hinweis", "1", has(unproven.browser.get(t, "/").Body, endImpersonationFirst))
	area.check(t, "… und schreiben geht nicht, obwohl das übernommene Konto es darf", "303 /|1|10|app_code", unproven.browser.post(t, removeForOtherPath(memberWithCode.id), nil).codeAndRedirect()+"|"+
		memberWithCode.state(t))
	area.check(t, "Person davor belegt: offen", opened, proven.browser.reach(t, "/admin/users"))

	area.check(t, "Beenden geht immer", "303 /admin/users/"+member.id+"|303 /admin/users/"+member.id, unproven.browser.post(t, "/impersonation/end", nil).codeAndRedirect()+"|"+
		proven.browser.post(t, "/impersonation/end", nil).codeAndRedirect())
	area.check(t, "… danach gilt die eigene Sitzung", area.ledTo(toAdminSetup)+" "+opened, unproven.browser.reach(t, "/admin/users")+" "+proven.browser.reach(t, "/admin/users"))
	area.check(t, "Ohne zweiten Faktor beginnt keine Übernahme", "401", impersonate(unproven, member))

	// Der Code des übernommenen Kontos zählt nicht
	requirement.off(t)
	impersonate(unproven, memberWithCode)
	requirement.set(t, true, false)
	area.check(t, "Übernommenes Konto hat einen Code, die Person davor nicht: zu", area.ledTo("/"), unproven.browser.reach(t, "/admin/users"))
	unproven.browser.post(t, "/impersonation/end", nil)
}
