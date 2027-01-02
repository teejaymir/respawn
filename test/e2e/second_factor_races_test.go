//go:build e2e

package e2e

import (
	"context"
	"net/url"
	"testing"

	"respawn/internal/auth"
)

// Teil des Bereichs „Zwei-Faktor-Anmeldung“: Was geschieht, wenn zwei Änderungen am selben Konto zusammentreffen. Jede sperrt zuerst das Konto. Die
// gehaltene Sperre ist deshalb FOR NO KEY UPDATE: Auf sie wartet kein Fremdschlüssel, also nur, wer das Konto wirklich selbst sperrt.

// heldAccount hält die Zeile des Kontos.
func (owner *codeOwner) heldAccount() heldRow {
	return heldRow{"SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE", []any{owner.id}}
}

// posting ist das Absenden eines Formulars als eine der beiden Seiten; das Ergebnis ist „Status|Meldung“.
func posting(t *testing.T, name string, sender *client, path string, form url.Values, message string) lockSide {
	return lockSide{name, func(context.Context) string { return codeAndMessage(sender.post(t, path, form), message) }}
}

// numericID ist die Kennung des Kontos als Zahl, für duringChange.
func (owner *codeOwner) numericID(t *testing.T) int64 {
	t.Helper()
	return owner.area.lockID(t, "SELECT id FROM users WHERE id = $1", owner.id)
}

// secondBrowser meldet das Konto mit einem Code der App in einem weiteren Browser an.
func (owner *codeOwner) secondBrowser(t *testing.T) *client {
	t.Helper()
	browser := owner.area.newClient(t)
	owner.area.check(t, "Vorbereitung: zweiter Browser angemeldet", "303", owner.sendLogin(t, browser, owner.password, owner.freshCode(t)).code())
	return browser
}

// testRaces lässt je zwei Änderungen ineinanderlaufen.
func (area *secondFactorArea) testRaces(t *testing.T) {
	// ---------- Einrichten ----------
	owner := area.newOwner(t, area.managementRoleID)
	otherTab := owner.openSetup(t)
	thisTab := owner.openSetup(t)
	first, second := area.crossLocks(t, owner.heldAccount(), posting(t, "Einrichten im ersten Tab", owner.browser, secondFactorPath, thisTab, "Deine Ersatzcodes"),
		posting(t, "Einrichten im zweiten Tab", owner.browser, secondFactorPath, otherTab, secondFactorExists))
	area.check(t, "Zwei Tabs richten ein: genau einer, der andere liest „schon eingerichtet“", "200|1 409|1|1|10|app_code", first+" "+second+"|"+owner.state(t))

	// ---------- Derselbe Code zweimal ----------
	owner = area.newOwnerWithCode(t, area.managementRoleID)
	browser, form := owner.secondBrowser(t), owner.changeForm(owner.freshCode(t))
	first, second = area.crossLocks(t, owner.heldAccount(), posting(t, "Neue Ersatzcodes", owner.browser, newRecoveryCodesPath, form, "Deine Ersatzcodes"),
		posting(t, "Neue Ersatzcodes mit demselben Code", browser, newRecoveryCodesPath, form, secondFactorChanged))
	area.check(t, "Derselbe Code für zweimal neue Ersatzcodes: einer", "200|1 409|1", first+" "+second)
	form = owner.changeForm(owner.freshCode(t))
	first, second = area.crossLocks(t, owner.heldAccount(), posting(t, "Entfernen", owner.browser, removeSecondFactorPath, form, ""),
		posting(t, "Entfernen mit demselben Code", browser, removeSecondFactorPath, form, secondFactorMissing))
	area.check(t, "Zweimal Entfernen mit demselben Code: einer, der andere liest, dass keiner eingerichtet ist", "303|1 409|1|0|0", first+" "+second+"|"+owner.stored(t))

	area.testRacesWithOrga(t)
	area.testSessionsEndedMeanwhile(t)
	area.testChangedWhileWaiting(t)
	area.testPasswordReplacedMeanwhile(t)
}

// testRacesWithOrga lässt die Orga den Code entfernen, während die Person ihn benutzt, in beiden Reihenfolgen.
func (area *secondFactorArea) testRacesWithOrga(t *testing.T) {
	for name, path := range map[string]string{"neue Ersatzcodes": newRecoveryCodesPath, "Entfernen": removeSecondFactorPath} {
		owner := area.newOwnerWithCode(t, area.managementRoleID)
		byOrga := posting(t, "Orga entfernt", area.adminClient, removeForOtherPath(owner.id), nil, "")
		first, second := area.crossLocks(t, owner.heldAccount(), byOrga, posting(t, name, owner.browser, path, owner.changeForm(owner.freshCode(t)), secondFactorMissing))
		area.check(t, "Orga entfernt vor: "+name+": Meldung, keine Codes ohne Faktor", "303|1 409|1|0|0|keine", first+" "+second+"|"+owner.state(t))
	}
	owner := area.newOwnerWithCode(t, area.managementRoleID)
	first, second := area.crossLocks(t, owner.heldAccount(), posting(t, "Neue Ersatzcodes", owner.browser, newRecoveryCodesPath, owner.changeForm(owner.freshCode(t)), "Deine Ersatzcodes"),
		posting(t, "Orga entfernt", area.adminClient, removeForOtherPath(owner.id), nil, ""))
	area.check(t, "Orga entfernt nach: neue Ersatzcodes", "200|1 303|1|0|0|keine", first+" "+second+"|"+owner.state(t))
	area.check(t, "Keine Ersatzcodes ohne Faktor", "0", area.queryText(t, "SELECT count(*) FROM user_recovery_codes WHERE factor_id NOT IN (SELECT id FROM user_second_factors)"))
}

// testSessionsEndedMeanwhile richtet ein, während ein anderer Browser desselben Kontos alle übrigen Sitzungen beendet („überall abmelden“, neues
// Passwort in Keycloak). Jeder behält genau die Sitzung, die der andere löscht. Sperrte nicht auch das Beenden zuerst das Konto, warteten beide
// aufeinander: das Beenden hielte die Sitzung, die das Einrichten noch belegen will, und wartete auf die nächste.
func (area *secondFactorArea) testSessionsEndedMeanwhile(t *testing.T) {
	owner := area.newOwner(t, area.managementRoleID)
	const kept, third = "zweitcode-behalten", "zweitcode-dritte"
	for _, token := range []string{third, kept} { // nach der des Browsers, in dieser Reihenfolge werden sie gelöscht
		area.exec(t, "INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, now() + interval '1 hour')", token, owner.id)
	}
	id := owner.numericID(t)
	first, second := area.crossLocks(t, heldRow{"SELECT 1 FROM sessions WHERE token_hash = $1 FOR UPDATE", []any{third}},
		posting(t, "Einrichten", owner.browser, secondFactorPath, owner.openSetup(t), setUpDone),
		lockSide{"alle anderen Sitzungen beenden", func(ctx context.Context) string {
			return outcomeOf(auth.NewStore(area.db).DeleteUserSessions(ctx, id, kept))
		}})
	area.check(t, "Einrichten, während ein anderer Browser alle übrigen Sitzungen beendet: eingerichtet, danach ist niemand mehr angemeldet",
		"200|1 ok|1|10|keine", first+" "+second+"|"+owner.state(t))
}

// testChangedWhileWaiting ändert den Faktor, während die geprüfte Änderung auf das Konto wartet: Was geprüft wurde, gilt dann nicht mehr.
func (area *secondFactorArea) testChangedWhileWaiting(t *testing.T) {
	const holdAccount = "UPDATE users SET updated_at = updated_at WHERE id = $1"
	for _, testCase := range []struct {
		name, meanwhile string
		isRecoveryCode  bool
		left            string
	}{
		{"eine andere Anfrage benutzt denselben Code", "UPDATE user_second_factors SET last_used_step = 99999999999 WHERE user_id = $1", false, "1|10"},
		{"der Code wird entfernt", "DELETE FROM user_second_factors WHERE user_id = $1", false, "0|0"},
		{"jemand verbraucht denselben Ersatzcode", "DELETE FROM user_recovery_codes WHERE factor_id = (SELECT id FROM user_second_factors WHERE user_id = $1)", true, "1|0"},
	} {
		for change, path := range map[string]string{"neue Ersatzcodes": newRecoveryCodesPath, "Entfernen": removeSecondFactorPath} {
			owner := area.newOwnerWithCode(t, area.managementRoleID)
			code, message := owner.freshCode(t), secondFactorChanged
			if testCase.isRecoveryCode {
				code = owner.recoveryCodes[0]
			}
			if testCase.left == "0|0" {
				message = secondFactorMissing
			}
			result := area.duringChangeAnd(t, holdAccount, owner.numericID(t), func() { area.exec(t, testCase.meanwhile, owner.id) },
				posting(t, change, owner.browser, path, owner.changeForm(code), message))
			area.check(t, change+", währenddessen: "+testCase.name, "409|1|"+testCase.left+"|app_code", result+"|"+owner.state(t))
		}
	}

	// Ein neuer Faktor mit anderer Kennung: Der Code des alten passt nicht auf ihn, auch wenn sein Schritt neuer ist
	for change, path := range map[string]string{"neue Ersatzcodes": newRecoveryCodesPath, "Entfernen": removeSecondFactorPath} {
		owner := area.newOwnerWithCode(t, area.managementRoleID)
		result := area.duringChangeAnd(t, holdAccount, owner.numericID(t), func() {
			area.exec(t, "DELETE FROM user_second_factors WHERE user_id = $1", owner.id)
			area.exec(t, "INSERT INTO user_second_factors (user_id, secret_ciphertext, last_used_step) VALUES ($1, 'neu', 0)", owner.id)
		}, posting(t, change, owner.browser, path, owner.changeForm(owner.freshCode(t)), secondFactorChanged))
		area.check(t, change+", während ein neuer eingerichtet wurde: der neue bleibt, wie er ist", "409|1|1|0|app_code|0",
			result+"|"+owner.state(t)+"|"+area.queryText(t, "SELECT last_used_step FROM user_second_factors WHERE user_id = $1", owner.id))
	}
}

// testPasswordReplacedMeanwhile ersetzt das Passwort, während das geprüfte auf das Konto wartet: Es ist dann so viel wert wie ein falsches.
func (area *secondFactorArea) testPasswordReplacedMeanwhile(t *testing.T) {
	accounts := area.newPasswordProofAccounts(t, "ZweitcodeNachweis", "zweitcode-nachweis@example.org", func(nickname, email string) {
		area.registerPlayer(t, nickname, email)
		area.giveRole(t, email, area.managementRoleID)
	})
	defer accounts.remove(t)
	owner := &codeOwner{area: area, id: area.queryText(t, "SELECT id FROM users WHERE email = $1", accounts.email), nickname: "ZweitcodeNachweis", email: accounts.email, password: codePassword,
		browser: area.loginPlayer(t, accounts.email)}
	const replacePassword = `UPDATE users SET password_hash = (SELECT password_hash FROM users WHERE email = 'nachweis-vorlage-neu@example.org') WHERE id = $1`
	area.exec(t, "DELETE FROM sessions WHERE user_id = $1 AND created_at < (SELECT max(created_at) FROM sessions WHERE user_id = $1)", owner.id)

	area.check(t, "Einrichten, während jemand das Passwort ersetzt: falsches Passwort, nichts gespeichert", "422|1|0|0|nicht belegt",
		area.duringChange(t, replacePassword, accounts.id, posting(t, "Einrichten", owner.browser, secondFactorPath, owner.openSetup(t), currentPasswordWrongMessage))+"|"+owner.state(t))
	area.exec(t, accounts.sameWithNewSalt, accounts.id)
	owner.setUp(t)
	for name, path := range map[string]string{"Neue Ersatzcodes": newRecoveryCodesPath, "Entfernen": removeSecondFactorPath} {
		area.check(t, name+", während jemand das Passwort ersetzt: falsch, nichts geändert", "422|1|1|10|app_code",
			area.duringChange(t, replacePassword, accounts.id, posting(t, name, owner.browser, path, owner.changeForm(owner.freshCode(t)), wrongPasswordOrFactor))+"|"+owner.state(t))
		area.exec(t, accounts.sameWithNewSalt, accounts.id)
	}
}

// testDeletedMeanwhile löscht das Konto, während eine Änderung darauf wartet.
func (area *secondFactorArea) testDeletedMeanwhile(t *testing.T) {
	const deletion = "DELETE FROM users WHERE id = $1"
	owner := area.newOwner(t, area.managementRoleID)
	area.check(t, "Einrichten, Konto währenddessen gelöscht", "404|1|0|0|keine", area.duringDeletion(t, deletion, owner.numericID(t),
		posting(t, "Einrichten", owner.browser, secondFactorPath, owner.openSetup(t), accountIsGone))+"|"+owner.state(t))
	for name, path := range map[string]string{"Neue Ersatzcodes": newRecoveryCodesPath, "Entfernen": removeSecondFactorPath} {
		owner = area.newOwnerWithCode(t, area.managementRoleID)
		area.check(t, name+", Konto währenddessen gelöscht", "404|1|0|0|keine", area.duringDeletion(t, deletion, owner.numericID(t),
			posting(t, name, owner.browser, path, owner.changeForm(owner.freshCode(t)), accountIsGone))+"|"+owner.state(t))
	}
	owner = area.newOwnerWithCode(t, area.managementRoleID)
	area.check(t, "Orga entfernt den Code, Konto währenddessen gelöscht", "404|0|0|keine", area.duringDeletion(t, deletion, owner.numericID(t),
		lockSide{"Orga entfernt", func(context.Context) string {
			return area.adminClient.post(t, removeForOtherPath(owner.id), nil).code()
		}})+"|"+owner.state(t))
}
