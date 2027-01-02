//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"respawn/internal/keycloak/keycloaktest"
)

// Teil des Bereichs „Keycloak“: einen eigenen Code in Respawn einrichten, wenn das Konto verknüpft ist. Das Passwort zählt nur mit einem echten Ja von
// Keycloak ohne Code. Hätte das Konto auf beiden Seiten einen, käme es an der Anmeldung nicht vorbei.

const (
	codeElsewhere      = "Das Passwort ist falsch, oder dein Konto hat schon einen Code in der gemeinsamen Anmeldung. Dann ist es schon geschützt, und du musst hier nichts einrichten."
	changeNotPossible  = "Die Änderung ist gerade nicht möglich."
	accountNotReady    = "Dein Konto braucht noch einen Schritt, der hier nicht geht."
	setUpDone          = "Deine Ersatzcodes"
	keycloakTokenRoute = "/token"
)

// linkedOwner ist ein verknüpftes Konto mit Zugang zur Verwaltung, dessen Sitzung ohne Keycloak entstanden ist.
type linkedOwner struct {
	*codeOwner
	logins  *codeLogins
	subject string
}

// owner legt ein verknüpftes Konto an. Es hat hier passwort123 als lokale Kopie, wenn hasLocalPassword, und dort, was state sagt.
func (logins *codeLogins) owner(t *testing.T, area *secondFactorArea, state codeAccountState, hasLocalPassword bool) *linkedOwner {
	t.Helper()
	email, subject, member := logins.loggedInWithCopy(t, state)
	area.giveRole(t, email, area.managementRoleID)
	if !hasLocalPassword {
		area.exec(t, "UPDATE users SET password_hash = NULL WHERE email = $1", email)
	}
	id := area.queryText(t, "SELECT id FROM users WHERE email = $1", email)
	area.exec(t, "DELETE FROM sessions WHERE user_id = $1 AND created_at < (SELECT max(created_at) FROM sessions WHERE user_id = $1)", id)
	return &linkedOwner{&codeOwner{area: area, id: id, nickname: fmt.Sprintf("KcCode%d", logins.accountCount), email: email, password: codePassword, browser: member}, logins, subject}
}

// setUpWith richtet mit dem Passwort ein und liefert „Status|Meldung|Codes, die Keycloak bekam|Fehlversuche dort|Faktor|Ersatzcodes“.
func (owner *linkedOwner) setUpWith(t *testing.T, password, message string) string {
	t.Helper()
	form := owner.openSetup(t)
	form.Set("current_password", password)
	outcome := owner.logins.during(owner.subject, func() string {
		answer := owner.browser.post(t, secondFactorPath, form)
		owner.readRecoveryCodes(answer.Body)
		return codeAndMessage(answer, message)
	})
	return outcome + "|" + owner.stored(t)
}

// testOwnCodes prüft jede Zeile von „Wer kann einrichten?“ für verknüpfte Konten.
func (logins *codeLogins) testOwnCodes(t *testing.T) {
	s, fake := logins.suite, logins.fake
	area := s.newSecondFactorArea(t)
	defer area.remove(t)
	for _, testCase := range []struct {
		name                    string
		state                   codeAccountState
		hasLocalPassword        bool
		password, message, want string
		counts                  bool
	}{
		{"nimmt an", codeAccountState{password: codePassword}, false, codePassword, setUpDone, `200|1|[""]|0|1|10`, false},
		{"Passwort und Code dort, Passwort richtig", codeAccountState{codePassword, []string{"111111"}}, true, codePassword, codeElsewhere, `422|1|[""]|1|0|0`, true},
		{"Passwort und Code dort, Passwort falsch", codeAccountState{codePassword, []string{"111111"}}, false, "falsch1234", codeElsewhere, `422|1|[""]|1|0|0`, true},
		{"nur ein Code dort, lokales Passwort richtig", codeAccountState{"", []string{"111111"}}, true, codePassword, codeElsewhere, `422|1|[""]|1|0|0`, true},
		{"Passwort dort, falsch", codeAccountState{password: codePassword}, false, "falsch1234", currentPasswordWrongMessage, `422|1|[""]|1|0|0`, true},
		{"Passwort dort, getippt ist die lokale Kopie", codeAccountState{password: "anders12345"}, true, codePassword, currentPasswordWrongMessage, `422|1|[""]|1|0|0`, true},
		{"weder noch dort, lokales falsch", codeAccountState{}, true, "falsch1234", currentPasswordWrongMessage, `422|1|[""]|1|0|0`, true},
		{"weder noch dort, lokales richtig", codeAccountState{}, true, codePassword, setUpDone, `200|1|[""]|1|1|10`, false},
	} {
		owner := logins.owner(t, area, testCase.state, testCase.hasLocalPassword)
		s.check(t, "Einrichten, verknüpft, "+testCase.name, testCase.want, owner.setUpWith(t, testCase.password, testCase.message))
		if testCase.counts {
			owner.checkCounted(t, testCase.name, testCase.password)
		}
	}

	// Keycloak sagt Nein, und was dort eingerichtet ist, lässt sich nicht abfragen. Es zählt, sonst ließe sich dann ohne Grenze raten
	owner := logins.owner(t, area, codeAccountState{password: codePassword}, true)
	fake.SetAdminUnavailable(true)
	s.check(t, "Einrichten, Nein ohne Auskunft: gerade nicht möglich", `503|1|[""]|1|0|0`, owner.setUpWith(t, "falsch1234", changeNotPossible))
	owner.checkCounted(t, "Nein ohne Auskunft", "falsch1234")
	fake.SetAdminUnavailable(false)

	// Keycloak antwortet gar nicht: Das zählt nicht, und auch die lokale Kopie hilft nicht
	owner = logins.owner(t, area, codeAccountState{password: codePassword}, true)
	fake.SetUnavailable(true)
	for range allowedFailures + 1 {
		s.check(t, "Einrichten, Keycloak antwortet nicht: gerade nicht möglich, zählt nicht", `503|1|[]|0|0|0`, owner.setUpWith(t, codePassword, changeNotPossible))
	}
	fake.SetUnavailable(false)
	s.check(t, "… danach geht es", `200|1|[""]|0|1|10`, owner.setUpWith(t, codePassword, setUpDone))

	logins.testOwnCodesOfRefusedAccounts(t, area)
	logins.testOwnCodeChanges(t, area)
	logins.testBusyChanges(t, area)
	logins.testOwnCodeRaces(t, area)
	logins.testOwnCodeExists(t, area)
	logins.testAbortedOwnCode(t, area)

	// Der erste Administrator bleibt lokal
	asked := len(fake.LoginCodes())
	area.testSetUpFirstAdmin(t)
	s.check(t, "Erster Administrator: keine Frage an Keycloak", "0", fmt.Sprint(len(fake.LoginCodes())-asked))
	area.checkNothingLogged(t)
}

// checkCounted versucht es noch viermal mit demselben Ergebnis und prüft, dass danach gesperrt ist: Der erste hat also gezählt.
func (owner *linkedOwner) checkCounted(t *testing.T, name, password string) {
	t.Helper()
	for range allowedFailures - 1 {
		owner.setUpWith(t, password, "")
	}
	owner.area.check(t, "… zählt als Fehlversuch: "+name, `429|1|[]|0|0|0`, owner.setUpWith(t, password, tooManyAttempts))
}

// testOwnCodesOfRefusedAccounts prüft Konten, die Keycloak nicht hineinlässt oder nicht kennt.
func (logins *codeLogins) testOwnCodesOfRefusedAccounts(t *testing.T, area *secondFactorArea) {
	s, fake := logins.suite, logins.fake
	disabled := logins.owner(t, area, codeAccountState{password: codePassword}, true)
	fake.SetUserEnabled(disabled.subject, false)
	s.check(t, "Einrichten, dort gesperrt: wie beim Ändern des Passworts", "422|1", codeAndMessage(disabled.browser.post(t, "/account/password",
		passwordChangeForm(codePassword, "", "neues12345")), "Das aktuelle Passwort ist falsch"))
	s.check(t, "… falsches Passwort", `422|1|[""]|0|0|0`, disabled.setUpWith(t, codePassword, currentPasswordWrongMessage))

	waiting := logins.owner(t, area, codeAccountState{password: codePassword}, true)
	fake.RemoveUser(waiting.subject)
	waiting.subject = fake.AddUser(keycloaktest.User{Username: waiting.email, Email: waiting.email, Password: codePassword, IsEnabled: true, RequiredActions: []string{"CONFIGURE_TOTP"}})
	s.exec(t, "UPDATE users SET keycloak_subject = $2 WHERE id = $1", waiting.id, waiting.subject)
	for range allowedFailures + 1 {
		s.check(t, "Einrichten, dort nicht fertig eingerichtet: Hinweis, zählt nicht", `403|1|[""]|0|0|0`, waiting.setUpWith(t, codePassword, accountNotReady))
	}

	moved := logins.owner(t, area, codeAccountState{password: codePassword}, true)
	s.exec(t, "UPDATE users SET keycloak_subject = 'jemand-anderes' WHERE id = $1", moved.id)
	s.check(t, "Einrichten, die Adresse gehört dort jemand anderem", `422|1|[""]|0|0|0`, moved.setUpWith(t, codePassword, currentPasswordWrongMessage))
}

// testOwnCodeChanges holt neue Ersatzcodes und entfernt den Code eines verknüpften Kontos, das inzwischen auch in Keycloak einen hat.
func (logins *codeLogins) testOwnCodeChanges(t *testing.T, area *secondFactorArea) {
	s, fake := logins.suite, logins.fake
	owner := logins.owner(t, area, codeAccountState{password: codePassword}, false)
	owner.setUp(t)
	page := owner.browser.get(t, secondFactorPath).Body
	s.check(t, "Verknüpft: beide Formulare haben auch das Feld für den Code von Keycloak", "1|1", has(page, `id="replace-one-time-code"`)+"|"+has(page, `id="remove-one-time-code"`))
	fake.SetUpCode(owner.subject, "111111", "222222")
	// send schickt beide Codes und liefert, was Keycloak davon bekam
	send := func(path, keycloakCode, ownCode, message string) string {
		return logins.during(owner.subject, func() string {
			return codeAndMessage(owner.browser.post(t, path, withValues(owner.changeForm(ownCode), "code", keycloakCode)), message)
		})
	}
	s.check(t, "Neue Ersatzcodes ohne den Code von Keycloak: eine Meldung für alles", `422|1|[""]|1`, send(newRecoveryCodesPath, "", owner.freshCode(t), wrongPasswordOrFactor))
	s.check(t, "Neue Ersatzcodes mit beiden Codes", `200|1|["111111"]|0`, send(newRecoveryCodesPath, "111111", owner.freshCode(t), setUpDone))
	s.check(t, "Entfernen, der eigene Code falsch: Keycloak wurde schon gefragt", `422|1|["222222"]|0`, send(removeSecondFactorPath, "222222", owner.wrongCode(), wrongPasswordOrFactor))
	s.check(t, "… der Code dort ist damit verbraucht", `422|1|["222222"]|1`, send(removeSecondFactorPath, "222222", owner.freshCode(t), wrongPasswordOrFactor))
	fake.SetUpCode(owner.subject, "333333")
	s.check(t, "Entfernen mit beiden Codes", `303|1|["333333"]|0|0|0|nicht belegt`, send(removeSecondFactorPath, "333333", owner.freshCode(t), "")+"|"+owner.state(t))

	// Hier genügt die lokale Kopie, wenn Keycloak ausfällt: Der eigene Code kommt ja dazu
	withCopy := logins.owner(t, area, codeAccountState{password: codePassword}, true)
	withCopy.setUp(t)
	fake.SetUnavailable(true)
	removed := withCopy.browser.post(t, removeSecondFactorPath, withCopy.changeForm(withCopy.freshCode(t)))
	fake.SetUnavailable(false)
	s.check(t, "Entfernen mit lokaler Kopie, Keycloak antwortet nicht", "303|0|0|nicht belegt", removed.code()+"|"+withCopy.state(t))
}

// testOwnCodeRaces verknüpft das Konto, während die Prüfung mit dem alten Stand auf seine Zeile wartet: Sie läuft dann noch einmal mit dem neuen.
func (logins *codeLogins) testOwnCodeRaces(t *testing.T, area *secondFactorArea) {
	s := logins.suite
	for _, testCase := range []struct {
		name          string
		state         codeAccountState
		message, want string
	}{
		{"dort dasselbe Passwort ohne Code: eingerichtet", codeAccountState{password: codePassword}, setUpDone, `200|1|[""]|0|1|10`},
		{"dort ein Code: abgelehnt", codeAccountState{codePassword, []string{"111111"}}, codeElsewhere, `422|1|[""]|1|0|0`},
		{"dort ein anderes Passwort: abgelehnt", codeAccountState{password: "anders12345"}, currentPasswordWrongMessage, `422|1|[""]|1|0|0`},
	} {
		owner := logins.owner(t, area, testCase.state, true)
		s.exec(t, "UPDATE users SET keycloak_subject = NULL WHERE id = $1", owner.id)
		form := owner.openSetup(t)
		result := logins.during(owner.subject, func() string {
			return s.duringChange(t, "UPDATE users SET keycloak_subject = '"+owner.subject+"' WHERE id = $1", owner.numericID(t),
				posting(t, "Einrichten", owner.browser, secondFactorPath, form, testCase.message))
		})
		s.check(t, "Einrichten, währenddessen verknüpft, "+testCase.name, testCase.want, result+"|"+owner.stored(t))
	}

	// Wer währenddessen den Code entfernt, dessen Konto gerade verknüpft wird
	owner := logins.owner(t, area, codeAccountState{password: codePassword}, true)
	s.exec(t, "UPDATE users SET keycloak_subject = NULL WHERE id = $1", owner.id)
	owner.setUp(t)
	result := logins.during(owner.subject, func() string {
		return s.duringChange(t, "UPDATE users SET keycloak_subject = '"+owner.subject+"' WHERE id = $1", owner.numericID(t),
			posting(t, "Entfernen", owner.browser, removeSecondFactorPath, owner.changeForm(owner.freshCode(t)), ""))
	})
	s.check(t, "Entfernen, währenddessen verknüpft: noch einmal mit Keycloak geprüft", `303|1|[""]|0|0|0|nicht belegt`, result+"|"+owner.state(t))
}

// testOwnCodeExists schickt ein altes Formular noch einmal: Ist schon ein Code eingerichtet, wird das Passwort gar nicht erst geprüft.
func (logins *codeLogins) testOwnCodeExists(t *testing.T, area *secondFactorArea) {
	owner := logins.owner(t, area, codeAccountState{password: codePassword}, true)
	form := owner.openSetup(t)
	owner.readRecoveryCodes(owner.browser.post(t, secondFactorPath, form).Body)
	form.Set("current_password", "falsch1234")
	for range allowedFailures + 1 {
		form.Set("new_code", owner.codeAt(0))
		area.check(t, "Schon eingerichtet, falsches Passwort: keine Frage an Keycloak", `409|1|[]|0|1|10`, logins.during(owner.subject, func() string {
			return codeAndMessage(owner.browser.post(t, secondFactorPath, form), secondFactorExists)
		})+"|"+owner.stored(t))
	}
	area.check(t, "… und kein Fehlversuch", replaced, owner.replace(t, codePassword, owner.freshCode(t)))
}

// abortSetUp richtet mit dem Passwort ein und legt auf, sobald Keycloak danach gefragt wird. Es liefert „|Codes, die Keycloak bekam|Fehlversuche dort“.
func (owner *linkedOwner) abortSetUp(t *testing.T, password string) string {
	t.Helper()
	form := owner.openSetup(t)
	form.Set("current_password", password)
	return owner.logins.during(owner.subject, func() string {
		owner.logins.suite.abortRequestFrom(owner.browser, nextRegistrationAddress(), secondFactorPath, form, func(abort func()) {
			owner.logins.interruption.set(http.MethodPost, keycloakTokenRoute, false, abort)
		}, "HX-Request", "true")
		return ""
	})
}

// testAbortedOwnCode legt auf, während Keycloak das Passwort prüft: Kein Fehlversuch wird gespart, und gespeichert wird nichts, was niemand mehr erfährt.
// Wer auflegt, hinterlässt auch keinen Fehler im Log.
func (logins *codeLogins) testAbortedOwnCode(t *testing.T, area *secondFactorArea) {
	s := logins.suite
	logBefore := len(appLog.String())
	owner := logins.owner(t, area, codeAccountState{password: codePassword}, true)
	s.check(t, "Aufgelegt mit richtigem Passwort: nichts gespeichert", `|[""]|0|0|0|nicht belegt`, owner.abortSetUp(t, codePassword)+"|"+owner.state(t))
	for range allowedFailures {
		s.check(t, "Aufgelegt mit falschem Passwort", `|[""]|1`, owner.abortSetUp(t, "falsch1234"))
	}
	s.check(t, "… alle fünf zählen", `429|1|[]|0|0|0`, owner.setUpWith(t, codePassword, tooManyAttempts))

	// Erst was dort eingerichtet ist, zeigt hier, dass das lokale Passwort gilt. Auch danach fragt Respawn zu Ende, sonst wäre das richtige ein Fehlversuch
	local := logins.owner(t, area, codeAccountState{}, true)
	for range allowedFailures + 1 {
		s.check(t, "Aufgelegt mit richtigem lokalen Passwort: nichts gespeichert", `|[""]|1|0|0|nicht belegt`, local.abortSetUp(t, codePassword)+"|"+local.state(t))
	}
	s.check(t, "… es zählt nicht, danach geht es", `200|1|[""]|1|1|10`, local.setUpWith(t, codePassword, setUpDone))

	// Der eigene Code: Nach dem Auflegen wird nichts geändert, der Code gilt noch
	changing := logins.owner(t, area, codeAccountState{password: codePassword}, true)
	changing.setUp(t)
	form := changing.changeForm(changing.freshCode(t))
	for _, path := range []string{newRecoveryCodesPath, removeSecondFactorPath} {
		s.abortRequestFrom(changing.browser, nextRegistrationAddress(), path, form, func(abort func()) {
			logins.interruption.set(http.MethodPost, keycloakTokenRoute, false, abort)
		}, "HX-Request", "true")
		s.check(t, "Aufgelegt bei "+path+": nichts geändert", "1|10|app_code", changing.state(t))
	}
	s.check(t, "… der Code gilt noch", replaced, changing.replace(t, codePassword, form.Get("second_factor_code")))
	s.check(t, "Aufgelegt: kein Fehler im Log", "0", fmt.Sprint(strings.Count(appLog.String()[logBefore:], "level=ERROR")))
}
