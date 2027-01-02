//go:build e2e

package e2e

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

// Teil des Bereichs „Zwei-Faktor-Anmeldung“: neue Ersatzcodes, entfernen und die Grenze gegen Raten.

// testChanges prüft beide Formulare mit einem Code der App und mit einem Ersatzcode. Jeder gilt einmal.
func (area *secondFactorArea) testChanges(t *testing.T) {
	owner := area.newOwnerWithCode(t, area.managementRoleID)
	page := owner.browser.get(t, secondFactorPath).Body
	area.check(t, "Verwalten: beide Formulare, ohne Feld für einen Code von Keycloak", "1|1|0", has(page, `action="`+newRecoveryCodesPath+`"`)+"|"+
		has(page, `action="`+removeSecondFactorPath+`"`)+"|"+has(page, `name="code"`))

	// ---------- Code der App ----------
	setupCodes := owner.recoveryCodes
	code := owner.freshCode(t)
	area.check(t, "Neue Ersatzcodes mit Code der App, mit Leerzeichen", replaced+"|1|10|app_code", owner.replace(t, owner.password, " "+code[:3]+" "+code[3:])+"|"+owner.state(t))
	area.check(t, "… derselbe Code noch einmal", replaceRefused, owner.replace(t, owner.password, code))
	area.check(t, "… der nächste geht", replaced, owner.replace(t, owner.password, owner.codeAt(1)))
	area.check(t, "… danach auch der jetzige nicht mehr", replaceRefused, owner.replace(t, owner.password, owner.codeAt(0)))
	area.check(t, "… die ersten Ersatzcodes gelten nicht mehr", replaceRefused+" "+replaceRefused, owner.replace(t, owner.password, setupCodes[0])+" "+
		owner.replace(t, owner.password, setupCodes[9]))

	// ---------- Ersatzcode ----------
	recoveryCode := owner.recoveryCodes[3]
	stepBefore := area.queryText(t, "SELECT last_used_step FROM user_second_factors WHERE user_id = $1", owner.id)
	area.check(t, "Neue Ersatzcodes mit Ersatzcode, klein und ohne Striche", replaced+"|1|10|app_code",
		owner.replace(t, owner.password, strings.ToLower(strings.ReplaceAll(recoveryCode, "-", " ")))+"|"+owner.state(t))
	area.check(t, "… der Schritt der App bleibt", stepBefore, area.queryText(t, "SELECT last_used_step FROM user_second_factors WHERE user_id = $1", owner.id))
	area.check(t, "… derselbe Ersatzcode noch einmal", replaceRefused, owner.replace(t, owner.password, recoveryCode))
	partial := owner.browser.postHTMX(t, newRecoveryCodesPath, owner.changeForm(owner.freshCode(t)))
	area.check(t, "Mit HTMX nur der Inhalt, mit den neuen Codes", "200|10|0", fmt.Sprintf("%s|%d|%s", partial.code(), owner.readRecoveryCodes(partial.Body), has(partial.Body, "<html")))
	refused := owner.browser.postHTMX(t, newRecoveryCodesPath, owner.changeForm(owner.wrongCode()))
	area.check(t, "… falscher Code: Meldung mit 200", "200|1", codeAndMessage(refused, wrongPasswordOrFactor))

	// ---------- Letzter Ersatzcode ----------
	area.exec(t, `DELETE FROM user_recovery_codes WHERE ctid NOT IN (SELECT ctid FROM user_recovery_codes WHERE factor_id = (SELECT id FROM user_second_factors WHERE user_id = $1) LIMIT 1)
		AND factor_id = (SELECT id FROM user_second_factors WHERE user_id = $1)`, owner.id)
	area.check(t, "Ein Ersatzcode übrig", "1", has(owner.browser.get(t, secondFactorPath).Body, "Noch 1 Ersatzcode übrig."))
	area.exec(t, "DELETE FROM user_recovery_codes WHERE factor_id = (SELECT id FROM user_second_factors WHERE user_id = $1)", owner.id)
	area.check(t, "Keiner übrig: Warnung auf der Seite und unter „Mein Konto“", "1|1", has(owner.browser.get(t, secondFactorPath).Body, "Du hast keinen Ersatzcode mehr.")+"|"+
		has(owner.browser.get(t, "/account").Body, "Du hast keinen Ersatzcode mehr."))

	area.testRemove(t, owner)
	area.testRemoveWithRecoveryCode(t)
	area.testAbortedRemove(t)
}

// testRemove entfernt den Code mit der App und richtet ihn neu ein.
func (area *secondFactorArea) testRemove(t *testing.T, owner *codeOwner) {
	refused := owner.browser.post(t, removeSecondFactorPath, owner.changeForm(owner.wrongCode()))
	area.check(t, "Entfernen mit falschem Code", "422|1|1|0|app_code", codeAndMessage(refused, wrongPasswordOrFactor)+"|"+owner.state(t))
	otherBrowser := owner.secondBrowser(t)
	removed := owner.browser.post(t, removeSecondFactorPath, owner.changeForm(owner.freshCode(t)))
	area.check(t, "Entfernt: zurück auf die Seite, nur die eigene Sitzung bleibt, ohne Beleg", "303 "+secondFactorPath+"|0|0|nicht belegt", removed.codeAndRedirect()+"|"+owner.state(t))
	page := owner.browser.get(t, secondFactorPath).Body
	area.check(t, "… Meldung und neuer QR-Code, das andere Gerät ist abgemeldet", "1|true|303", has(page, "Zwei-Faktor-Anmeldung entfernt.")+"|"+
		fmt.Sprint(setupKeyPattern.MatchString(page))+"|"+otherBrowser.get(t, "/account").code())
	area.check(t, "Noch einmal entfernen: keiner eingerichtet", "409|1", codeAndMessage(owner.browser.post(t, removeSecondFactorPath, owner.changeForm(owner.codeAt(1))), secondFactorMissing))
	area.check(t, "Ersatzcodes ohne eingerichteten Code", "409|1", codeAndMessage(owner.browser.post(t, newRecoveryCodesPath, owner.changeForm(owner.codeAt(1))), secondFactorMissing))

	// Neu eingerichtet: Nichts vom alten gilt noch
	oldRecoveryCode, oldSecret := owner.recoveryCodes[0], owner.secret
	owner.setUp(t)
	current := owner.secret
	owner.secret = oldSecret
	oldCode := owner.freshCode(t)
	owner.secret = current
	area.check(t, "Neu eingerichtet: Code und Ersatzcode von vorher gelten nicht", replaceRefused+" "+replaceRefused, owner.replace(t, owner.password, oldCode)+" "+
		owner.replace(t, owner.password, oldRecoveryCode))
	area.check(t, "… der neue schon", replaced, owner.replace(t, owner.password, owner.freshCode(t)))
}

// testRemoveWithRecoveryCode entfernt mit einem Ersatzcode, auch ohne Zugang zu Admin und Verwaltung.
func (area *secondFactorArea) testRemoveWithRecoveryCode(t *testing.T) {
	owner := area.newOwnerWithCode(t, area.managementRoleID)
	area.exec(t, "DELETE FROM user_roles WHERE user_id = $1", owner.id)
	page := owner.browser.get(t, secondFactorPath)
	area.check(t, "Kein Zugang mehr, Code noch da: Karte und Seite bleiben", "1|200|1", has(owner.browser.get(t, "/account").Body, `href="`+secondFactorPath+`"`)+"|"+
		codeAndMessage(page, "eingerichtet am "))
	area.check(t, "… einrichten geht nicht mehr", "403|1", codeAndMessage(owner.browser.post(t, secondFactorPath, formValues("setup_token", "x")), secondFactorNotOffered))
	removed := owner.browser.postHTMX(t, removeSecondFactorPath, owner.changeForm(owner.recoveryCodes[7]))
	area.check(t, "… entfernen mit Ersatzcode: zurück zu „Mein Konto“", "200|/account|0|0|nicht belegt", removed.code()+"|"+removed.header("HX-Redirect")+"|"+owner.state(t))
	area.check(t, "… danach gibt es weder Karte noch Seite", "0|403|1", has(owner.browser.get(t, "/account").Body, `href="`+secondFactorPath+`"`)+"|"+
		codeAndMessage(owner.browser.get(t, secondFactorPath), secondFactorNotOffered))
}

// testAbortedRemove legt auf, während das Passwort auf seinen Platz zum Prüfen wartet.
func (area *secondFactorArea) testAbortedRemove(t *testing.T) {
	owner := area.newOwnerWithCode(t, area.managementRoleID)
	form := owner.changeForm(owner.freshCode(t))
	for _, path := range []string{removeSecondFactorPath, newRecoveryCodesPath} {
		area.abortWhileChecking(t, owner.browser, path, form)
	}
	area.check(t, "Aufgelegt: nichts geändert, der Code gilt noch", "1|10|app_code|"+replaced, owner.state(t)+"|"+owner.replace(t, owner.password, form.Get("second_factor_code")))
}

// testWrongCodes prüft alles, was kein gültiger Code ist. Jeder falsche zählt wie ein falsches Passwort.
func (area *secondFactorArea) testWrongCodes(t *testing.T) {
	owner, stranger := area.newOwnerWithCode(t, area.managementRoleID), area.newOwnerWithCode(t, area.managementRoleID)
	// Mehr als 64 Zeichen sieht sich Respawn nicht an, auch wenn der Ersatzcode darin stimmt
	area.check(t, "Richtiger Ersatzcode mit viel Leerraum: falsch", replaceRefused+"|1|10|app_code", owner.replace(t, owner.password, owner.recoveryCodes[0]+strings.Repeat(" ", 100))+"|"+owner.state(t))
	area.check(t, "… mit wenig geht er", replaced, owner.replace(t, owner.password, owner.recoveryCodes[0]+strings.Repeat(" ", 10)))
	code := owner.freshCode(t)
	for _, wrong := range []struct{ name, password, code string }{
		{"Ersatzcode eines anderen Kontos", owner.password, stranger.recoveryCodes[0]},
		{"Code eines anderen Kontos", owner.password, stranger.freshCode(t)},
		{"leer", owner.password, ""},
		{"fünf Ziffern", owner.password, code[:5]},
		{"sieben Ziffern", owner.password, code + "1"},
		{"Ersatzcode ohne die letzte Gruppe", owner.password, owner.recoveryCodes[0][:14]},
		{"1 MB", owner.password, strings.Repeat(code, 1<<17)},
		{"richtiger Code mit viel Leerraum", owner.password, code + strings.Repeat(" ", 100)},
		{"falsches Passwort, richtiger Code", "falsch1234", code},
		{"ohne Passwort", "", code},
	} {
		area.exec(t, "UPDATE user_second_factors SET last_used_step = 0 WHERE user_id = $1", owner.id) // sonst wäre code schon deshalb falsch
		area.check(t, "Falsch: "+wrong.name+", eine Meldung für beides", replaceRefused+"|1|10|app_code", owner.replace(t, wrong.password, wrong.code)+"|"+owner.state(t))
		// Ein Erfolg löscht die Fehlversuche beim Passwort, sonst wäre nach fünf Schluss. Bei der Code-Grenze bleiben sie
		area.check(t, "… der richtige geht noch", replaced, owner.replace(t, owner.password, owner.freshCode(t)))
	}
	area.check(t, "Der Fremde hat seinen Ersatzcode noch", "1|10|app_code", stranger.state(t))

	for range allowedFailures {
		area.check(t, "Fünf falsche Codes", replaceRefused, owner.replaceWrong(t))
	}
	blocked := owner.browser.post(t, removeSecondFactorPath, owner.changeForm(owner.freshCode(t)))
	area.check(t, "… zählen wie falsche Passwörter: gesperrt", "429|1|1|10|app_code", codeAndMessage(blocked, tooManyAttempts)+"|"+owner.state(t))
}

// replaceWrong ist replace mit richtigem Passwort und falschem Code.
func (owner *codeOwner) replaceWrong(t *testing.T) string {
	t.Helper()
	return owner.replace(t, owner.password, owner.wrongCode())
}

// testCodeLimit prüft die Grenze: zehn falsche Codes je Stunde, danach ist jeder falsch. Weder ein richtiger Code noch ein falsches Passwort ändern sie.
func (area *secondFactorArea) testCodeLimit(t *testing.T) {
	owner := area.newOwnerWithCode(t, area.managementRoleID)
	incidentCount := func() string {
		return area.queryText(t, "SELECT count(*) FROM security_incidents WHERE kind = 'second_factor_blocked' AND user_id = $1", owner.id)
	}
	const limiterName = knownDeviceCodes // wer angemeldet ist, sitzt an einem bekannten Gerät
	// Der richtige Code dazwischen löscht nur die Fehlversuche beim Passwort (fünf), nicht die beim Code
	for range 3 {
		for range 4 {
			area.check(t, "Falsches Passwort mit falschem Code", replaceRefused, owner.replace(t, "falsch1234", owner.wrongCode()))
		}
		area.check(t, "… zählt nicht als falscher Code", replaced, owner.replace(t, owner.password, owner.freshCode(t)))
	}
	for _, wrongCount := range []int{4, 4} {
		for range wrongCount {
			area.check(t, "Falscher Code", replaceRefused, owner.replaceWrong(t))
		}
		area.check(t, "… der richtige geht noch", replaced, owner.replace(t, owner.password, owner.freshCode(t)))
	}
	area.check(t, "Der neunte falsche", replaceRefused, owner.replaceWrong(t))
	area.check(t, "… noch keine Sperre", "0|0", area.hasBlock(t, area.adminClient, limiterName, owner.nickname)+"|"+incidentCount())
	area.check(t, "Der zehnte falsche", replaceRefused, owner.replaceWrong(t))
	area.check(t, "Danach gilt auch der richtige als falsch, ohne ein Wort dazu, ebenso ein Ersatzcode", replaceRefused+" "+replaceRefused,
		owner.replace(t, owner.password, owner.freshCode(t))+" "+owner.replace(t, owner.password, owner.recoveryCodes[0]))
	area.check(t, "Admin → Sicherheit: Sperre mit Konto und ein Vorfall", "1|1|1", area.hasBlock(t, area.adminClient, limiterName, "10 falsche Codes", owner.nickname)+"|"+
		incidentCount()+"|"+boolText(securityRow(area.adminClient.get(t, "/admin/security").Body, "Codes gesperrt", owner.nickname) != ""))
	page := area.adminClient.get(t, "/admin/security").Body
	area.check(t, "… die Rückfrage nennt die Folge", "1", has(page, "Sperre für das Konto „"+owner.nickname+"“ aufheben? Wer das Passwort kennt"))
	unblocked := area.adminClient.postHTMX(t, area.unblockURL(t, area.adminClient, limiterName, owner.nickname), nil)
	area.check(t, "Aufgehoben: Der richtige geht wieder", "200|0|"+replaced, unblocked.code()+"|"+area.hasBlock(t, area.adminClient, limiterName, owner.nickname)+"|"+
		owner.replace(t, owner.password, owner.freshCode(t)))
}

// testOtherSecretKey prüft einen anderen und einen fehlenden APP_SECRET_KEY: Codes der App gehen nicht mehr, Ersatzcodes schon.
func (area *secondFactorArea) testOtherSecretKey(t *testing.T) {
	for name, key := range map[string][]byte{"anderer Schlüssel": bytes.Repeat([]byte{0x42}, 32), "kein Schlüssel": nil} {
		owner, newcomer := area.newOwnerWithCode(t, area.managementRoleID), area.newOwner(t, area.managementRoleID)
		otherConfig := area.appConfig
		otherConfig.SecretKey = key
		onOtherApp, log := area.startSecondApp(t, otherConfig)
		normalBrowser := owner.browser
		owner.browser = onOtherApp(normalBrowser)
		area.check(t, name+": Code der App ist falsch", replaceRefused, owner.replace(t, owner.password, owner.freshCode(t)))
		area.check(t, "… Warnung im Log mit dem Konto, kein Fehler", "1|1|0", has(log.String(), "the secret of a one-time code cannot be decrypted")+"|"+
			has(log.String(), "user_id="+owner.id+" ")+"|"+has(log.String(), "level=ERROR"))
		area.check(t, "… ein Ersatzcode geht", replaced, owner.replace(t, owner.password, owner.recoveryCodes[0]))
		area.check(t, "… auch zum Entfernen", "303|0|0|nicht belegt", owner.browser.post(t, removeSecondFactorPath, owner.changeForm(owner.recoveryCodes[0])).code()+"|"+owner.state(t))
		form := newcomer.openSetup(t)
		page, refused := onOtherApp(newcomer.browser).get(t, secondFactorPath), onOtherApp(newcomer.browser).post(t, secondFactorPath, form)
		canSetUp := boolText(key != nil)
		area.check(t, name+": Einrichten nur mit Schlüssel, sonst ein Hinweis", "200|"+canSetUp+"|"+map[string]string{"1": "0", "0": "1"}[canSetUp],
			page.code()+"|"+boolText(setupKeyPattern.MatchString(page.Body))+"|"+has(page.Body, "Einrichten geht gerade nicht"))
		area.check(t, "… der Formularwert vom alten Schlüssel gilt nicht", "422|0|0|nicht belegt", refused.code()+"|"+newcomer.state(t))
	}
}
