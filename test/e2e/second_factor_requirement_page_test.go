//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	"respawn/internal/auth"
	"respawn/internal/config"
)

// Teil des Bereichs „Pflicht zum zweiten Faktor“: die Admin-Seite mit den Schaltern und den Zahlen, wie viele einen Code haben. Konten mit Codes aus Keycloak prüft
// second_factor_required_keycloak_test.go.

const (
	requirementSaved        = "Gespeichert. Die Änderung gilt sofort."
	ownFactorMissing        = "Nichts gespeichert: Deine Sitzung hat keinen zweiten Faktor."
	requirementKeyMissing   = "Einschalten geht nicht: Auf dem Server fehlt APP_SECRET_KEY"
	requirementHasNoEffect  = "Die Pflicht ist eingeschaltet, gilt aber gerade nicht"
	requirementLockedByUser = "Während einer Übernahme kannst du die Pflicht nicht ändern."
	formIsOutdated          = "Der Eintrag wurde inzwischen geändert"
)

// testRequirementSave prüft, wer die Schalter stellen darf und dass sonst nichts gespeichert wird.
func testRequirementSave(t *testing.T, area *secondFactorArea, requirement *requirementSwitch) {
	proven, unproven := area.newOwnerWithCode(t, area.administratorRoleID), area.newOwner(t, area.administratorRoleID)
	bothOn := requirementForm(true, true)

	// ---------- Erlaubt ----------
	page := proven.browser.get(t, requirementPath)
	area.check(t, "Seite: beide Schalter, Warnung, Kasse, Speichern", "200|0|1|1|1", page.code()+"|"+has(page.Body, " checked>")+"|"+has(page.Body, "Lass zuerst alle ihren Code einrichten")+"|"+
		has(page.Body, "Check-in-Kasse")+"|"+has(page.Body, `type="submit">Speichern`))
	logBefore := len(appLog.String())
	answer := proven.browser.saveLoaded(t, requirementPath, requirementForm(false, true))
	area.check(t, "Mit HTMX gespeichert: Seite neu laden", "200|"+requirementPath+"|01", answer.code()+"|"+answer.header("HX-Redirect")+"|"+area.storedRequirement(t))
	page = proven.browser.get(t, requirementPath)
	area.check(t, "… Meldung, Haken bei der Verwaltung", "1|0|1", has(page.Body, requirementSaved)+"|"+
		boolText(regexp.MustCompile(`name="is_required_for_admin"[^>]* checked>`).MatchString(page.Body))+"|"+
		boolText(regexp.MustCompile(`name="is_required_for_management"[^>]* checked>`).MatchString(page.Body)))
	area.check(t, "… im Log: wer und was", "1", has(appLog.String()[logBefore:], `msg="second factor requirement saved" by=`+proven.id+` is_required_for_admin=false is_required_for_management=true`))
	area.check(t, "Ohne HTMX gespeichert", "303 "+requirementPath+"|10", proven.browser.saveLoadedPage(t, requirementPath, requirementForm(true, false)).codeAndRedirect()+"|"+area.storedRequirement(t))
	area.check(t, "… wieder ausgeschaltet, beides", "303 "+requirementPath+"|00", proven.browser.saveLoadedPage(t, requirementPath, requirementForm(false, false)).codeAndRedirect()+"|"+area.storedRequirement(t))

	// ---------- Alter Stand ----------
	oldVersion := proven.browser.formVersion(t, requirementPath)
	requirement.set(t, false, true)
	for name, version := range map[string]string{"alter Stand": oldVersion, "kein Stand": "", "Unsinn": "abc"} {
		area.check(t, "Speichern, "+name+": abgelehnt, nichts geändert", "409|1|409|01", codeAndMessage(proven.browser.post(t, requirementPath, withValues(bothOn, "form_version", version)), formIsOutdated)+
			"|"+proven.browser.postHTMX(t, requirementPath, withValues(bothOn, "form_version", version)).code()+"|"+area.storedRequirement(t))
	}

	// ---------- Ohne Beleg ----------
	unprovenPage := unproven.browser.get(t, requirementPath)
	area.check(t, "Nicht belegt: Schalter gesperrt, Verweis auf den eigenen Code, kein Speichern", "200|1|1|0", unprovenPage.code()+"|"+has(unprovenPage.Body, `<fieldset class="form__section" disabled>`)+"|"+
		has(unprovenPage.Body, `<a href="/account/second-factor">Richte zuerst deinen Code ein</a>`)+"|"+has(unprovenPage.Body, `type="submit">Speichern`))
	for name, form := range map[string]bool{"einschalten": true, "ausschalten": false} {
		area.check(t, "Nicht belegt, "+name+": 403 mit Text, nichts geändert", "403|1|403|1|01", codeAndMessage(unproven.browser.saveLoadedPage(t, requirementPath, requirementForm(form, form)), ownFactorMissing)+
			"|"+codeAndMessage(unproven.browser.saveLoaded(t, requirementPath, requirementForm(form, form)), ownFactorMissing)+"|"+area.storedRequirement(t))
	}

	// ---------- Kein Administrator ----------
	manager := area.newOwnerWithCode(t, area.adminRoleID)
	area.exec(t, "INSERT INTO role_permissions (role_id, permission) VALUES ($1, 'security.manage')", area.adminRoleID)
	defer area.exec(t, "DELETE FROM role_permissions WHERE role_id = $1 AND permission = 'security.manage'", area.adminRoleID)
	area.check(t, "Mit dem Recht, aber kein Administrator: Seite, Zahlen und Speichern verboten", "403|1|403|1|403|1|01", codeAndMessage(manager.browser.get(t, requirementPath), administratorsOnlyMessage)+"|"+
		codeAndMessage(manager.browser.get(t, requirementAccountsPath), administratorsOnlyMessage)+"|"+
		codeAndMessage(manager.browser.post(t, requirementPath, withValues(requirementForm(false, false), "form_version", proven.browser.formVersion(t, requirementPath))), administratorsOnlyMessage)+
		"|"+area.storedRequirement(t))
	menuLink := `href="` + requirementPath + `"`
	area.check(t, "… und kein Menüpunkt, der dorthin führt, anders als bei Administratoren", "200|0|200|1",
		codeAndMessage(manager.browser.get(t, "/admin"), menuLink)+"|"+codeAndMessage(proven.browser.get(t, "/admin"), menuLink))

	// ---------- Übernahme ----------
	version := proven.browser.formVersion(t, requirementPath)
	proven.browser.postHTMX(t, "/admin/users/"+unproven.id+"/impersonate", nil)
	impersonatedPage := proven.browser.get(t, requirementPath)
	area.check(t, "Übernahme eines Administrators: Schalter gesperrt, keine Zahlen", "200|1|1|0|0", impersonatedPage.code()+"|"+has(impersonatedPage.Body, "Während einer Übernahme kannst du das nicht ändern.")+"|"+
		has(impersonatedPage.Body, "Während einer Übernahme zeigt Respawn nicht, wie viele einen Code haben.")+"|"+has(impersonatedPage.Body, requirementAccountsPath)+"|"+has(impersonatedPage.Body, `type="submit">Speichern`))
	area.check(t, "… Speichern abgelehnt, auch mit belegter Sitzung", "403|1|01", codeAndMessage(proven.browser.post(t, requirementPath, withValues(bothOn, "form_version", version)), requirementLockedByUser)+
		"|"+area.storedRequirement(t))
	area.check(t, "… Zahlen abgelehnt", "403|1|0", codeAndMessage(proven.browser.get(t, requirementAccountsPath), "Während einer Übernahme zeigt Respawn nicht, wie viele einen Code haben.")+"|"+
		has(proven.browser.getHTMX(t, requirementAccountsPath).Body, "Admin-Bereich:"))
	proven.browser.post(t, "/impersonation/end", nil)
}

// testRequirementSaveRaces prüft zwei Administratoren zugleich und einen, dessen Browser beim Speichern verschwindet.
func testRequirementSaveRaces(t *testing.T, area *secondFactorArea, requirement *requirementSwitch) {
	first, second := area.newOwnerWithCode(t, area.administratorRoleID), area.newOwnerWithCode(t, area.administratorRoleID)
	// saving liefert einen Klick auf Speichern mit dem jetzt geladenen Stand
	saving := func(owner *codeOwner, isForAdmin, isForManagement bool) lockSide {
		form := withValues(requirementForm(isForAdmin, isForManagement), "form_version", owner.browser.formVersion(t, requirementPath))
		return posting(t, owner.nickname, owner.browser, requirementPath, form, formIsOutdated)
	}
	const settingsRow = "SELECT id FROM second_factor_settings WHERE id = 1 FOR UPDATE"

	// 1. Beide haben denselben Stand geladen: Nur der erste speichert, und im Speicher gilt, was in der Datenbank steht
	secondClick := saving(second, false, true)
	secondDone := make(chan string, 1)
	firstResult := area.whileHeld(t, heldRow{settingsRow, nil}, func() { go func() { secondDone <- secondClick.run(context.Background()) }() }, saving(first, true, false))
	area.check(t, "Zwei zugleich: der erste speichert, der zweite erfährt es", "303|0|409|1|10", firstResult+"|"+<-secondDone+"|"+area.storedRequirement(t))
	unproven := area.newOwner(t, area.adminRoleID)
	area.giveRole(t, unproven.email, area.managementRoleID)
	area.check(t, "… und so gilt es auch", area.ledTo(toAdminSetup)+" 403", unproven.browser.reach(t, "/admin/users")+" "+unproven.browser.get(t, "/management").code())

	// 2. Der Browser verschwindet, während die Datenbank wartet: Gespeichert ist gespeichert, und es gilt sofort
	form := withValues(requirementForm(false, true), "form_version", first.browser.formVersion(t, requirementPath))
	var abort func()
	area.whileHeld(t, heldRow{settingsRow, nil}, func() { abort() }, lockSide{name: "Speichern und auflegen", run: func(context.Context) string {
		area.abortRequestWhen(first.browser, requirementPath, form, func(abortRequest func()) { abort = abortRequest })
		return ""
	}})
	area.check(t, "Aufgelegt: in der Datenbank und im Speicher dasselbe", "01|"+opened+" 303 "+toManagementSetup, area.storedRequirement(t)+"|"+unproven.browser.reach(t, "/admin/users")+" "+
		unproven.browser.get(t, "/management").codeAndRedirect())

	// 3. Jemand hat die Zeile von Hand geändert (psql), ohne neu zu starten: Das erste Speichern lehnt ab und liest den Stand neu
	area.exec(t, "UPDATE second_factor_settings SET is_required_for_management = false, updated_at = now()")
	area.check(t, "Von Hand geändert: erst abgelehnt, dann gilt der neue Stand", "409|403|303 "+requirementPath, first.browser.saveLoadedPage(t, requirementPath, requirementForm(false, true)).code()+"|"+
		unproven.browser.get(t, "/management").code()+"|"+first.browser.saveLoadedPage(t, requirementPath, requirementForm(false, false)).codeAndRedirect())
}

// testRequirementOtherApp prüft einen Neustart, mit und ohne APP_SECRET_KEY.
func testRequirementOtherApp(t *testing.T, area *secondFactorArea, requirement *requirementSwitch) {
	unproven, proven := area.newOwner(t, area.administratorRoleID), area.newOwnerWithCode(t, area.administratorRoleID)
	restart := func(change func(*config.Config)) (*client, *client, *lockedBuffer) {
		appConfig := area.appConfig
		change(&appConfig)
		onOtherApp, log := area.startSecondApp(t, appConfig)
		return onOtherApp(unproven.browser), onOtherApp(proven.browser), log
	}
	const warning = "but APP_SECRET_KEY is not set"
	withoutKey := func(appConfig *config.Config) { appConfig.SecretKey = nil }

	// 1. Neustart mit Schlüssel: Die Schalter bleiben
	requirement.set(t, false, true)
	unprovenThere, provenThere, log := restart(func(*config.Config) {})
	area.check(t, "Neustart: die Pflicht gilt weiter, keine Warnung", area.ledTo(toManagementSetup)+" "+opened+"|0", unprovenThere.reach(t, "/management/support-categories")+" "+
		provenThere.reach(t, "/management/support-categories")+"|"+has(log.String(), warning))

	// 2. Ohne Schlüssel gilt sie nicht, und das steht im Log und auf der Seite
	unprovenThere, provenThere, log = restart(withoutKey)
	area.check(t, "Ohne Schlüssel: offen, Warnung beim Start", opened+"|1", unprovenThere.reach(t, "/management/support-categories")+"|"+has(log.String(), "level=WARN msg=\"a second factor is required for an area, "+warning))
	page := provenThere.get(t, requirementPath).Body
	area.check(t, "… roter Hinweis auf der Seite", "1", boolText(regexp.MustCompile(`(?s)alert--error" role="alert">\s*`+requirementHasNoEffect).MatchString(page)))
	area.check(t, "… kein Hinweis beim Einrichten", "0", has(unprovenThere.get(t, toManagementSetup).Body, managementNeedsFactor))
	refused := provenThere.saveLoaded(t, requirementPath, requirementForm(true, true))
	area.check(t, "… einen weiteren einschalten: abgelehnt, die Haken bleiben", "200|1|1|01", codeAndMessage(refused, requirementKeyMissing)+"|"+
		boolText(regexp.MustCompile(`name="is_required_for_admin" checked>`).MatchString(refused.Body))+"|"+area.storedRequirement(t))
	refused = provenThere.saveLoadedPage(t, requirementPath, requirementForm(true, true))
	area.check(t, "… ohne HTMX 422", "422|1|01", codeAndMessage(refused, requirementKeyMissing)+"|"+area.storedRequirement(t))
	warningsBefore := strings.Count(log.String(), warning)
	area.check(t, "… unverändert speichern geht, mit Warnung", "303|01|1", provenThere.saveLoadedPage(t, requirementPath, requirementForm(false, true)).code()+"|"+area.storedRequirement(t)+"|"+
		boolText(strings.Count(log.String(), warning) == warningsBefore+1))
	area.check(t, "… ausschalten geht, ohne Warnung", "303|00|1", provenThere.saveLoadedPage(t, requirementPath, requirementForm(false, false)).code()+"|"+area.storedRequirement(t)+"|"+
		boolText(strings.Count(log.String(), warning) == warningsBefore+1))
	page = provenThere.get(t, requirementPath).Body
	area.check(t, "… danach nur noch der blaue Hinweis", "0|1", has(page, requirementHasNoEffect)+"|"+has(page, "die Pflicht lässt sich nicht einschalten"))
	area.check(t, "… wieder einschalten nicht", "422|00", provenThere.saveLoadedPage(t, requirementPath, requirementForm(true, false)).code()+"|"+area.storedRequirement(t))
	area.check(t, "Kein Fehler im Log", "0", has(log.String(), "level=ERROR"))
}

// areaSummaries liest die Zeile je Bereich: Admin, dann Verwaltung.
func areaSummaries(page string) []string {
	var summaries []string
	for _, match := range regexp.MustCompile(`(?s)<li>\s*<strong>([^<]*)</strong>(.*?)</li>`).FindAllStringSubmatch(page, -1) {
		summaries = append(summaries, match[1]+strings.Join(strings.Fields(match[2]), " "))
	}
	return summaries
}

// abortNumbersWhen ruft die Zahlen ab wie ein Browser, der auflegt, sobald das, was arm einrichtet, abort aufruft. Meldet, ob es dazu kam.
func (s *suite) abortNumbersWhen(sender *client, arm func(abort func())) bool {
	requestContext, abort := context.WithCancel(context.Background())
	defer abort()
	request := httptest.NewRequestWithContext(requestContext, http.MethodGet, s.baseURL+requirementAccountsPath, nil)
	for _, cookie := range sender.httpClient.Jar.Cookies(request.URL) {
		request.AddCookie(cookie)
	}
	arm(abort)
	s.application.Handler.ServeHTTP(httptest.NewRecorder(), request)
	return requestContext.Err() != nil
}

// testRequirementAccounts prüft die Zahlen ohne Keycloak: wer zählt, was je Bereich dasteht und dass niemand genannt wird.
func testRequirementAccounts(t *testing.T, area *secondFactorArea, requirement *requirementSwitch) {
	administrator := area.newOwnerWithCode(t, area.administratorRoleID)
	locked, participant := area.newOwner(t, area.adminRoleID), area.newOwner(t, "")
	area.exec(t, "UPDATE users SET is_active = false WHERE id = $1", locked.id)
	adminOnly, managementOnly := area.newOwner(t, area.adminRoleID), area.newOwnerWithCode(t, area.managementRoleID)

	loading := administrator.browser.get(t, requirementPath).Body
	area.check(t, "Die Seite lädt die Zahlen nach und zeigt ohne HTMX einen Link", "1|1|0", has(loading, `hx-get="`+requirementAccountsPath+`" hx-trigger="load"`)+"|"+
		has(loading, `<a href="`+requirementAccountsPath+`">Zahlen laden</a>`)+"|"+fmt.Sprint(len(areaSummaries(loading))))
	fragment, page := administrator.browser.getHTMX(t, requirementAccountsPath), administrator.browser.get(t, requirementAccountsPath)
	area.check(t, "HTMX bekommt nur die Zahlen, sonst die ganze Seite", "200|0|200|1|true", fragment.code()+"|"+has(fragment.Body, "<h1")+"|"+page.code()+"|"+has(page.Body, "<h1")+"|"+
		fmt.Sprint(slices.Equal(areaSummaries(page.Body), areaSummaries(fragment.Body))))
	for name, owner := range map[string]*codeOwner{"ohne Code": adminOnly, "mit Code": managementOnly, "gesperrt": locked, "Teilnehmer": participant} {
		area.check(t, "Niemand wird genannt, "+name+": Name, Adresse, Link", "0|0|0", has(page.Body, owner.nickname)+"|"+has(page.Body, owner.email)+"|"+has(page.Body, "/admin/users/"+owner.id))
	}
	area.check(t, "… auch der Administrator selbst nicht, und kein Link auf irgendein Konto", "0|0|0", has(fragment.Body, administrator.nickname)+"|"+has(fragment.Body, administrator.email)+"|"+has(fragment.Body, "href="))

	// Reicht die Grenze nicht für alle, fehlen zuerst gesperrte. Das gesperrte Konto ist älter als die beiden danach, nach der Kennung stünde es vor ihnen
	countLocked := func(limit int) (locked, listed int) {
		accounts, _, err := auth.NewStore(area.db).ListAreaAccounts(t.Context(), limit)
		if err != nil {
			t.Fatal(err)
		}
		for _, account := range accounts {
			if !account.IsActive {
				locked++
			}
		}
		return locked, len(accounts)
	}
	lockedCount, allCount := countLocked(10_000)
	lockedWithinLimit, _ := countLocked(allCount - lockedCount)
	area.check(t, "Gesperrte verdrängen kein aktives Konto", "true|0", fmt.Sprintf("%t|%d", lockedCount > 0, lockedWithinLimit))

	// Gezählt wird nur, was nicht gesperrt ist
	count := func(permission, condition string) string {
		return area.queryText(t, `SELECT count(*) FROM users WHERE is_active AND EXISTS (SELECT 1 FROM user_roles JOIN roles ON roles.id = role_id
			LEFT JOIN role_permissions rp ON rp.role_id = roles.id AND rp.permission = $1 WHERE user_id = users.id AND (roles.is_superuser OR rp.permission IS NOT NULL))`+condition, permission)
	}
	const withoutCode = " AND NOT EXISTS (SELECT 1 FROM user_second_factors WHERE user_id = users.id)"
	wantSummaries := func(wording string) string {
		return "Admin-Bereich:" + count("admin.access", withoutCode) + " von " + count("admin.access", "") + " Konten " + wording + "\n" +
			"Verwaltung:" + count("management.access", withoutCode) + " von " + count("management.access", "") + " Konten " + wording
	}
	summaries := func() string {
		return strings.Join(areaSummaries(administrator.browser.getHTMX(t, requirementAccountsPath).Body), "\n")
	}
	const wouldStayOutside = "kämen nach dem Einschalten nicht mehr hinein."
	before := wantSummaries(wouldStayOutside)
	area.check(t, "Zeile je Bereich, ausgeschaltet", before, strings.Join(areaSummaries(fragment.Body), "\n"))
	area.exec(t, "UPDATE users SET is_active = true WHERE id = $1", locked.id)
	area.check(t, "… entsperrt zählt das Konto mit", "true|"+wantSummaries(wouldStayOutside), fmt.Sprint(wantSummaries(wouldStayOutside) != before)+"|"+summaries())
	requirement.set(t, true, true)
	area.check(t, "Zeile je Bereich, eingeschaltet", wantSummaries("kommen gerade nicht hinein."), summaries())
	area.check(t, "Nur Lesen: POST auf die Zahlen gibt es nicht", "404", administrator.browser.post(t, requirementAccountsPath, nil).code())
	area.check(t, "Nichts davon bleibt im Browser liegen", "no-store", administrator.browser.get(t, requirementAccountsPath).header("Cache-Control"))

	// Aufgelegt, während die Datenbank liest: kein Fehler im Log
	logBefore, abortNow := len(appLog.String()), make(chan func(), 1)
	isAborted := area.whileHeld(t, heldRow{"LOCK TABLE user_second_factors IN ACCESS EXCLUSIVE MODE", nil}, func() { (<-abortNow)() }, lockSide{name: "Zahlen laden", run: func(context.Context) string {
		return boolText(area.abortNumbersWhen(administrator.browser, func(abort func()) { abortNow <- abort }))
	}})
	area.check(t, "Aufgelegt beim Laden: kein Fehler im Log", "1|0", isAborted+"|"+has(appLog.String()[logBefore:], "level=ERROR"))
}
