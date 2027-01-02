//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"respawn/internal/keycloak/keycloaktest"
)

// Teil des Bereichs „Keycloak“: Wer dort einen Code eingerichtet hat, tippt ihn bei der Anmeldung ein (#283). Jeder Code gilt einmal, und ein
// fehlender zählt dort als Fehlversuch. Deshalb zählt hier überall genau mit, welche Codes hinausgehen und was Keycloak als Fehlversuch zählt.

// codeLogins sind Anmeldungen mit und ohne Code am Passwort passwort123.
type codeLogins struct {
	suite                 *suite
	fake                  *keycloaktest.Server
	interruption          *keycloakInterruption
	teamRoleID            string
	accountCount, network int
}

const codePassword = "passwort123"

// codeAccountState ist, was ein Konto in Keycloak hat. codes sind die dort gültigen; nil = kein Code eingerichtet.
type codeAccountState struct {
	password string
	codes    []string
}

// address liefert die nächste freie Adresse. Alle beginnen mit „kc-code“.
func (logins *codeLogins) address() string {
	logins.accountCount++
	return fmt.Sprintf("kc-code-%d@example.org", logins.accountCount)
}

// removeAccounts entfernt alle Konten hier und dort. Bliebe dort eines liegen, träfe der nächste Teil mit derselben Adresse darauf.
func (logins *codeLogins) removeAccounts(t *testing.T) {
	t.Helper()
	logins.suite.exec(t, "DELETE FROM users WHERE email LIKE 'kc-code%@example.org'")
	for ; logins.accountCount > 0; logins.accountCount-- {
		email := fmt.Sprintf("kc-code-%d@example.org", logins.accountCount)
		for subject := logins.fake.UserIDByEmail(email); subject != ""; subject = logins.fake.UserIDByEmail(email) {
			logins.fake.RemoveUser(subject)
		}
	}
}

// inKeycloak legt nur dort ein Konto an.
func (logins *codeLogins) inKeycloak(email string, state codeAccountState) (subject string) {
	subject = logins.fake.AddUser(keycloaktest.User{Email: email, Password: state.password, IsEnabled: true, IsEmailVerified: true})
	if state.codes != nil {
		logins.fake.SetUpCode(subject, state.codes...)
	}
	return subject
}

// unlinked legt auf beiden Seiten ein Konto mit derselben bestätigten Adresse an. Hier gehört es zum Team, hat das Passwort und ist nicht verknüpft.
func (logins *codeLogins) unlinked(t *testing.T, state codeAccountState) (email, subject string) {
	t.Helper()
	email = logins.address()
	logins.suite.registerPlayer(t, fmt.Sprintf("KcCode%d", logins.accountCount), email)
	logins.suite.giveRole(t, email, logins.teamRoleID)
	logins.suite.exec(t, "UPDATE users SET email_confirmed_at = now() WHERE email = $1", email)
	return email, logins.inKeycloak(email, state)
}

// linked verknüpft so ein Konto. Das lokale Passwort bleibt nur mit hasLocalPassword.
func (logins *codeLogins) linked(t *testing.T, state codeAccountState, hasLocalPassword bool) (email, subject string) {
	t.Helper()
	email, subject = logins.unlinked(t, state)
	logins.suite.exec(t, "UPDATE users SET keycloak_subject = $2, password_hash = CASE WHEN $3 THEN password_hash END WHERE email = $1",
		email, subject, hasLocalPassword)
	return email, subject
}

// loginNetwork liefert ein Netz, das noch keine Fehlversuche hat.
func (logins *codeLogins) loginNetwork() string {
	logins.network++
	return fmt.Sprintf("198.18.%d.%d", 40+logins.network/250, logins.network%250+1)
}

// login meldet sich an und liefert „Status|Codes, die Keycloak bekam|Fehlversuche dort|Beleg der neuen Sitzung“, z. B. „303|["111111"]|0|keycloak“.
func (logins *codeLogins) login(t *testing.T, email, password, code string) string {
	t.Helper()
	_, outcome := logins.loginAnswer(t, email, password, code)
	return outcome
}

// loginAnswer ist login mit der Antwort dazu.
func (logins *codeLogins) loginAnswer(t *testing.T, email, password, code string) (response, string) {
	t.Helper()
	var answer response
	outcome := logins.during(logins.fake.UserIDByEmail(email), func() string {
		answer = logins.suite.newClient(t).postWithHeader(t, "/login", formValues("email", email, "password", password, "code", code),
			"X-Forwarded-For", logins.loginNetwork())
		return answer.code()
	})
	if answer.code() != "303" {
		return answer, outcome + "|-"
	}
	return answer, outcome + "|" + logins.suite.queryText(t, `SELECT coalesce(session.second_factor, 'nicht belegt') FROM sessions session
		JOIN users ON users.id = session.user_id WHERE users.email = $1 ORDER BY session.created_at DESC LIMIT 1`, email)
}

// during liefert das Ergebnis von action, die Codes, die Keycloak dabei bekam, und die Fehlversuche, die es für subject gezählt hat.
func (logins *codeLogins) during(subject string, action func() string) string {
	codesBefore, failuresBefore := len(logins.fake.LoginCodes()), logins.fake.FailedLogins(subject)
	result := action()
	return fmt.Sprintf("%s|%q|%d", result, logins.fake.LoginCodes()[codesBefore:], logins.fake.FailedLogins(subject)-failuresBefore)
}

// testKeycloakCodes prüft die Anmeldung mit einem Code aus Keycloak, „Mein Konto“ und das Einrichten eines eigenen Codes in Respawn.
func (s *suite) testKeycloakCodes(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	interruption, end := s.interruptKeycloak(t, fake, false)
	logins := &codeLogins{suite: s, fake: fake, interruption: interruption, teamRoleID: teamRoleID}
	defer logins.removeAccounts(t)
	fake.SetMethodsClaim(keycloaktest.MethodsClaim)
	defer fake.SetMethodsClaim(nil)

	logins.testLinked(t)
	logins.testWhatKeycloakSays(t)
	logins.testTypedCodes(t)
	logins.testLinkedByLogin(t)
	logins.testOnlyInKeycloak(t)
	logins.testAfterRefusal(t)
	logins.testPasswordInDirectory(t)
	logins.testMovedMeanwhile(t)
	logins.testChangedMeanwhile(t)
	logins.testOutage(t)
	logins.testLoginPage(t)
	logins.testAbortedLogin(t)
	logins.testUnderAccount(t)
	logins.testAbortedChange(t)
	logins.testOwnCodes(t)
	end()
	logins.testSwitchedOff(t)
}

// testLinked prüft ein verknüpftes Konto ohne lokales Passwort: eine Frage, mit dem Code, wenn einer eingetippt ist.
func (logins *codeLogins) testLinked(t *testing.T) {
	s := logins.suite
	email, _ := logins.linked(t, codeAccountState{password: codePassword}, false)
	s.check(t, "Kein Code eingerichtet, keiner eingetippt", `303|[""]|0|nicht belegt`, logins.login(t, email, codePassword, ""))
	s.check(t, "Kein Code eingerichtet, einer eingetippt: zählt nicht als Beleg", `303|["111111"]|0|nicht belegt`, logins.login(t, email, codePassword, "111111"))
	s.check(t, "Kein Code eingerichtet, Passwort falsch", `401|["111111"]|1|-`, logins.login(t, email, "falsch1234", "111111"))

	email, _ = logins.linked(t, codeAccountState{codePassword, []string{"111111", "222222"}}, false)
	s.check(t, "Code eingerichtet, keiner eingetippt", `401|[""]|1|-`, logins.login(t, email, codePassword, ""))
	s.check(t, "Code eingerichtet, falscher Code", `401|["999999"]|1|-`, logins.login(t, email, codePassword, "999999"))
	s.check(t, "Code eingerichtet, falsches Passwort", `401|["111111"]|1|-`, logins.login(t, email, "falsch1234", "111111"))
	s.check(t, "… der Code gilt danach noch", `303|["111111"]|0|keycloak`, logins.login(t, email, codePassword, "111111"))
	s.check(t, "… aber kein zweites Mal", `401|["111111"]|1|-`, logins.login(t, email, codePassword, "111111"))
	s.check(t, "… der nächste schon", `303|["222222"]|0|keycloak`, logins.login(t, email, codePassword, "222222"))
}

// testWhatKeycloakSays prüft, wann die Sitzung als belegt gilt und was bei einem Konto geschieht, das Keycloak aus einem anderen Grund nicht hineinlässt.
func (logins *codeLogins) testWhatKeycloakSays(t *testing.T) {
	s, fake := logins.suite, logins.fake
	defer fake.SetMethodsClaim(keycloaktest.MethodsClaim)
	email, subject := logins.linked(t, codeAccountState{codePassword, []string{"111111", "222222", "333333"}}, false)
	fake.SetMethodsClaim(nil)
	s.check(t, "Code geprüft, aber Keycloak sagt es nicht: angemeldet, nicht belegt", `303|["111111"]|0|nicht belegt`, logins.login(t, email, codePassword, "111111"))
	fake.SetMethodsClaim(func(bool) any { return 7 })
	s.check(t, "Unerwartete Angabe: angemeldet, nicht belegt", `303|["222222"]|0|nicht belegt`, logins.login(t, email, codePassword, "222222"))
	fake.SetMethodsClaim(func(bool) any { return "otp" })
	s.check(t, "Angabe als einzelner Text: belegt", `303|["333333"]|0|keycloak`, logins.login(t, email, codePassword, "333333"))

	// Die Werte an den Schritten „Password“ und „OTP“ vertauscht: Keycloak nennt den Code, sobald das Passwort stimmt
	fake.SetMethodsClaim(func(bool) any { return []string{"otp"} })
	withoutCode, _ := logins.linked(t, codeAccountState{password: codePassword}, false)
	s.check(t, "Keycloak nennt einen Code, obwohl keiner mitging: nicht belegt", `303|[""]|0|nicht belegt`, logins.login(t, withoutCode, codePassword, ""))
	s.check(t, "… auch nicht mit Unsinn, der nicht hinausgeht", `303|[""]|0|nicht belegt`, logins.login(t, withoutCode, codePassword, "abcdef"))
	s.check(t, "… mit sechs Ziffern auch nicht: Dort ist kein Code eingerichtet", `303|["999999"]|0|nicht belegt`, logins.login(t, withoutCode, codePassword, "999999"))
	unlinked, _ := logins.unlinked(t, codeAccountState{password: codePassword})
	s.check(t, "… erster Login ohne Code: nicht belegt", `303|[""]|0|nicht belegt`, logins.login(t, unlinked, codePassword, ""))
	fake.SetMethodsClaim(keycloaktest.MethodsClaim)

	fake.SetAsksCodeOnlyInBrowser(true)
	s.check(t, "Keycloak fragt nur im Browser nach dem Code: ohne hinein", `303|[""]|0|nicht belegt`, logins.login(t, email, codePassword, ""))
	s.check(t, "… mit irgendeinem auch, nicht belegt", `303|["999999"]|0|nicht belegt`, logins.login(t, email, codePassword, "999999"))
	fake.SetAsksCodeOnlyInBrowser(false)

	fake.SetUserEnabled(subject, false)
	answer, outcome := logins.loginAnswer(t, email, codePassword, "444444")
	s.check(t, "Dort von Hand deaktiviert: gesperrt", `401|["444444"]|0|-|1`, outcome+"|"+has(answer.Body, "Dieses Konto ist gesperrt."))

	const notReady = "Dein Konto braucht noch einen Schritt, der hier nicht geht. Frag bitte die Orga."
	for name, email := range map[string]string{"verknüpft": logins.waitingForSetup(t, true), "nur in Keycloak": logins.waitingForSetup(t, false)} {
		answer, outcome := logins.loginAnswer(t, email, codePassword, "")
		s.check(t, "Code dort erst einzurichten, "+name+": eigener Hinweis", `403|[""]|0|-|1`, outcome+"|"+has(answer.Body, notReady))
		answer, outcome = logins.loginAnswer(t, email, "falsch1234", "")
		s.check(t, "… mit falschem Passwort verrät es nichts", `401|[""]|1|-|1|0`, outcome+"|"+has(answer.Body, wrongLoginText)+"|"+has(answer.Body, notReady))
	}
}

// waitingForSetup legt ein Konto an, für das Keycloak zuerst einen Code eingerichtet haben will, und liefert die Adresse.
func (logins *codeLogins) waitingForSetup(t *testing.T, isLinked bool) string {
	t.Helper()
	email := logins.address()
	if isLinked {
		logins.suite.registerPlayer(t, fmt.Sprintf("KcCode%d", logins.accountCount), email)
		logins.suite.giveRole(t, email, logins.teamRoleID)
	}
	subject := logins.fake.AddUser(keycloaktest.User{Email: email, Password: codePassword, IsEnabled: true, IsEmailVerified: true, RequiredActions: []string{"CONFIGURE_TOTP"}})
	logins.suite.exec(t, "UPDATE users SET keycloak_subject = $2, password_hash = NULL WHERE email = $1", email, subject)
	return email
}

// testTypedCodes prüft, was von der Eingabe zu Keycloak geht: sechs oder acht Ziffern, sonst nichts.
func (logins *codeLogins) testTypedCodes(t *testing.T) {
	s := logins.suite
	email, _ := logins.linked(t, codeAccountState{codePassword, []string{"111111", "22222222"}}, false)
	for name, typed := range map[string]string{"Buchstaben": "abcdef", "sieben Ziffern": "1111111", "arabische Ziffern": "١١١١١١",
		"1 MB": strings.Repeat("1", 1_000_000), "weiteres Feld": "111111&totp=111111", "nur Leerzeichen": "   "} {
		s.check(t, "Eingetippt: "+name+": wie ohne Code", `401|[""]|1|-`, logins.login(t, email, codePassword, typed))
	}
	s.check(t, "Mit Leerzeichen und Bindestrich", `303|["111111"]|0|keycloak`, logins.login(t, email, codePassword, " 11 11-11 "))
	s.check(t, "Acht Ziffern", `303|["22222222"]|0|keycloak`, logins.login(t, email, codePassword, "2222 2222"))
}

// testLinkedByLogin prüft ein Team-Mitglied, das erst dieser Login verknüpft. Hier stimmt das Passwort immer, es kommt also immer hinein.
func (logins *codeLogins) testLinkedByLogin(t *testing.T) {
	s := logins.suite
	for _, testCase := range []struct {
		name  string
		state codeAccountState
		typed string
		want  string // login und dann „unverknüpft|mit lokalem Passwort“
	}{
		{"dort dasselbe Passwort ohne Code", codeAccountState{password: codePassword}, "", `303|[""]|0|nicht belegt|false|false`},
		{"dort dasselbe Passwort ohne Code, einer eingetippt", codeAccountState{password: codePassword}, "111111", `303|["111111"]|0|nicht belegt|false|false`},
		{"dort mit Code, keiner eingetippt: keine Frage, nicht verknüpft", codeAccountState{codePassword, []string{"111111"}}, "", `303|[]|0|nicht belegt|true|true`},
		{"dort mit Code, Unsinn eingetippt: keine Frage, nicht verknüpft", codeAccountState{codePassword, []string{"111111"}}, "abcdef", `303|[]|0|nicht belegt|true|true`},
		{"dort mit Code, falscher eingetippt", codeAccountState{codePassword, []string{"111111"}}, "999999", `303|["999999"]|1|nicht belegt|true|true`},
		{"dort mit Code, richtiger eingetippt: verknüpft und belegt", codeAccountState{codePassword, []string{"111111"}}, "111111", `303|["111111"]|0|keycloak|false|false`},
		{"dort anderes Passwort mit Code", codeAccountState{"anders12345", []string{"111111"}}, "111111", `303|["111111"]|1|nicht belegt|true|true`},
		{"dort Code, aber kein Passwort: zieht um", codeAccountState{"", []string{"111111"}}, "111111", `303|[]|0|nicht belegt|false|false`},
	} {
		email, _ := logins.unlinked(t, testCase.state)
		s.check(t, "Erster Login, "+testCase.name, testCase.want, logins.login(t, email, codePassword, testCase.typed)+"|"+s.keycloakAccess(t, email))
	}
	s.check(t, "… im Log steht, warum nicht verknüpft", "1", has(appLog.String(), "the account needs a one-time code and none was typed, not linking"))
}

// testOnlyInKeycloak prüft Konten, deren Passwort nur Keycloak kennt: ein unbekannter Nutzer und ein Team-Mitglied ohne lokales Passwort.
func (logins *codeLogins) testOnlyInKeycloak(t *testing.T) {
	s := logins.suite
	unknown := logins.address()
	logins.inKeycloak(unknown, codeAccountState{codePassword, []string{"111111"}})
	member, _ := logins.unlinked(t, codeAccountState{codePassword, []string{"111111"}})
	s.exec(t, "UPDATE users SET password_hash = NULL WHERE email = $1", member)
	for name, email := range map[string]string{"unbekannter Keycloak-Nutzer": unknown, "Team ohne lokales Passwort": member} {
		s.check(t, name+", kein Code eingetippt", `401|[""]|1|-`, logins.login(t, email, codePassword, ""))
		s.check(t, name+", falscher Code", `401|["999999"]|1|-`, logins.login(t, email, codePassword, "999999"))
		s.check(t, name+", richtiger Code", `303|["111111"]|0|keycloak`, logins.login(t, email, codePassword, "111111"))
	}
	s.check(t, "… das Team-Mitglied ist verknüpft", "false|false", s.keycloakAccess(t, member))
	nobody := logins.address()
	s.check(t, "Adresse, die niemand kennt", `401|["111111"]|0|-`, logins.login(t, nobody, codePassword, "111111"))
}

// testAfterRefusal prüft jede Zeile der Tabelle nach einem Nein von Keycloak: Hier gibt es ein lokales Passwort, und es stimmt.
func (logins *codeLogins) testAfterRefusal(t *testing.T) {
	s, fake := logins.suite, logins.fake
	for _, typed := range []string{"", "111111"} {
		asked := fmt.Sprintf("%q", typed)
		check := func(name string, state codeAccountState, want string) {
			t.Helper()
			email, _ := logins.linked(t, state, true)
			s.check(t, "Nach dem Nein von Keycloak, eingetippt "+asked+", "+name, want, logins.login(t, email, codePassword, typed)+"|"+s.keycloakAccess(t, email))
		}
		check("dort weder Passwort noch Code: zieht um", codeAccountState{}, `303|[`+asked+`]|1|nicht belegt|false|false`)
		check("dort nur ein Code: zieht um, nicht belegt", codeAccountState{"", []string{"111111"}}, `303|[`+asked+`]|1|nicht belegt|false|false`)
		check("dort ein anderes Passwort: eine zweite Frage, ohne Code", codeAccountState{password: "anders12345"}, `401|[`+asked+` ""]|2|-|false|true`)
		check("dort ein anderes Passwort und ein Code: das erste Nein gilt", codeAccountState{"anders12345", []string{"111111"}}, `401|[`+asked+`]|1|-|false|true`)
		check("dort dasselbe Passwort und ein anderer Code: das erste Nein gilt", codeAccountState{codePassword, []string{"222222"}}, `401|[`+asked+`]|1|-|false|true`)
		fake.SetAdminUnavailable(true)
		check("dort nicht abfragbar", codeAccountState{codePassword, []string{"222222"}}, `503|[`+asked+`]|1|-|false|true`)
		fake.SetAdminUnavailable(false)
	}
}

// testMovedMeanwhile prüft, was geschieht, wenn ein anderer Login das Passwort nach Keycloak bringt, nachdem es gerade nein gesagt hat.
func (logins *codeLogins) testMovedMeanwhile(t *testing.T) {
	s, fake := logins.suite, logins.fake
	for _, testCase := range []struct {
		name    string
		codes   []string
		isTidy  bool // die Kopie hier ist auch schon weg
		isDown  bool // Keycloak lässt sich danach nicht mehr abfragen
		outcome string
	}{
		{"kein Code: eine zweite Frage ohne Code", nil, false, false, `303|["111111" ""]|1|nicht belegt`},
		{"kein Code, Kopie schon weg", nil, true, false, `303|["111111" ""]|1|nicht belegt`},
		{"Code eingerichtet: keine zweite Frage", []string{"222222"}, false, false, `401|["111111"]|1|-`},
		{"Code eingerichtet, Kopie schon weg", []string{"222222"}, true, false, `401|["111111"]|1|-`},
		{"Kopie schon weg, nicht abfragbar: zählt als falsch", nil, true, true, `401|["111111"]|1|-`},
	} {
		email, subject := logins.linked(t, codeAccountState{"", testCase.codes}, true)
		logins.interruption.set(http.MethodPost, "/token", true, func() {
			fake.SetPassword(subject, codePassword)
			if testCase.isTidy {
				s.exec(t, "UPDATE users SET password_hash = NULL WHERE email = $1", email)
			}
			fake.SetAdminUnavailable(testCase.isDown)
		})
		s.check(t, "Inzwischen umgezogen, "+testCase.name, testCase.outcome, logins.login(t, email, codePassword, "111111"))
		fake.SetAdminUnavailable(false)
	}
}

// testChangedMeanwhile ändert das Konto, während die Anmeldung läuft. Ohne Code prüft sie noch einmal, nach einem Code nicht: Er ist verbraucht.
func (logins *codeLogins) testChangedMeanwhile(t *testing.T) {
	s := logins.suite
	const changedText = "Dein Konto wurde gerade geändert. Bitte versuche es mit dem nächsten Code noch einmal."
	otherHash := s.queryText(t, "SELECT password_hash FROM users WHERE is_first_admin")
	replaceHash := func(email string) func() {
		return func() { s.exec(t, "UPDATE users SET password_hash = $2 WHERE email = $1", email, otherHash) }
	}
	hasText := func(answer response, outcome string) string { return outcome + "|" + has(answer.Body, changedText) }

	// 1. Verknüpft: Der lokale Hash ändert sich, nachdem Keycloak geantwortet hat
	email, _ := logins.linked(t, codeAccountState{password: codePassword}, true)
	logins.interruption.set(http.MethodPost, "/token", true, replaceHash(email))
	s.check(t, "Geändert während der Anmeldung ohne Code: noch ein Durchgang", `303|["" ""]|0|nicht belegt|0`, hasText(logins.loginAnswer(t, email, codePassword, "")))
	email, _ = logins.linked(t, codeAccountState{codePassword, []string{"111111", "222222"}}, true)
	logins.interruption.set(http.MethodPost, "/token", true, replaceHash(email))
	s.check(t, "Geändert während der Anmeldung mit Code: ein Durchgang, eigener Hinweis", `409|["111111"]|0|-|1`, hasText(logins.loginAnswer(t, email, codePassword, "111111")))
	s.check(t, "… mit dem nächsten Code geht es", `303|["222222"]|0|keycloak`, logins.login(t, email, codePassword, "222222"))

	// 2. Noch nicht verknüpft: Die Prüfung ist schon zu Ende, erst die Sitzung entsteht nicht
	email, _ = logins.unlinked(t, codeAccountState{codePassword, []string{"111111"}})
	logins.interruption.set(http.MethodPost, "/token", true, replaceHash(email))
	s.check(t, "Geändert vor der Sitzung, mit Code: ein Durchgang, eigener Hinweis", `409|["111111"]|0|-|1`, hasText(logins.loginAnswer(t, email, codePassword, "111111")))
	email, _ = logins.unlinked(t, codeAccountState{password: codePassword})
	logins.interruption.set(http.MethodPost, "/token", true, replaceHash(email))
	s.check(t, "… ohne Code prüft der zweite Durchgang das Passwort von jetzt", `401|[""]|0|-|0`, hasText(logins.loginAnswer(t, email, codePassword, "")))

	// 3. Gelöscht: wie eine unbekannte Adresse, und der Code geht kein zweites Mal hinaus
	email, _ = logins.linked(t, codeAccountState{codePassword, []string{"111111"}}, true)
	logins.interruption.set(http.MethodPost, "/token", true, func() { s.exec(t, "DELETE FROM users WHERE email = $1", email) })
	answer, outcome := logins.loginAnswer(t, email, codePassword, "111111")
	s.check(t, "Gelöscht während der Anmeldung mit Code", `401|["111111"]|0|-|1`, outcome+"|"+has(answer.Body, wrongLoginText))
}

// testOutage prüft, dass bei einem Ausfall die lokale Kopie entscheidet und der Code nichts belegt, auch wenn er stimmt.
func (logins *codeLogins) testOutage(t *testing.T) {
	s, fake := logins.suite, logins.fake
	email, _ := logins.linked(t, codeAccountState{codePassword, []string{"111111"}}, true)
	fake.AnswerTokenRequests(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "proxy", http.StatusBadGateway) })
	s.check(t, "Keycloak antwortet nicht: lokale Kopie, nicht belegt", `303|["111111"]|0|nicht belegt`, logins.login(t, email, codePassword, "111111"))
	s.check(t, "… falsches Passwort", `401|["111111"]|0|-`, logins.login(t, email, "falsch1234", "111111"))
	fake.AnswerTokenRequests(nil)

	// Ein Teilnehmer: Sein Passwort und sein Code gehen nie hinaus
	participant := logins.address()
	s.registerPlayer(t, fmt.Sprintf("KcCode%d", logins.accountCount), participant)
	s.check(t, "Teilnehmer mit irgendeinem Code", `303|[]|0|nicht belegt`, logins.login(t, participant, codePassword, "111111"))
}

// testSwitchedOff prüft dasselbe ohne die Anbindung: Hier entscheidet das lokale Passwort, und der Code bleibt hier.
func (logins *codeLogins) testSwitchedOff(t *testing.T) {
	s := logins.suite
	email, _ := logins.linked(t, codeAccountState{codePassword, []string{"111111"}}, true)
	s.saveKeycloakSettings(t, logins.fake, false, false)
	defer s.saveKeycloakSettings(t, logins.fake, true, false)
	s.check(t, "Keycloak ausgeschaltet: lokale Kopie, nicht belegt", `303|[]|0|nicht belegt`, logins.login(t, email, codePassword, "111111"))
	s.check(t, "… kein Code-Feld unter Mein Konto", "0", has(s.loginPlayer(t, email).get(t, "/account").Body, `name="code"`))
}

// testLoginPage prüft das Feld für den Code aus Keycloak: Es fehlt, bis eine Anmeldung scheitert. Danach steht es für alle gleich da, woran auch immer es
// lag, und der Code kommt nie zurück.
func (logins *codeLogins) testLoginPage(t *testing.T) {
	s := logins.suite
	const closed, open = `<details class="auth-card__code">`, `<details class="auth-card__code" open>`
	describe := func(answer response) string {
		return answer.code() + "|" + has(answer.Body, closed) + has(answer.Body, open) + "|" + has(answer.Body, `name="code"`) + "|" + has(answer.Body, "987654")
	}
	s.check(t, "Anmeldeseite: kein Code-Feld", "200|00|0|0", describe(s.anonymous.get(t, "/login")))
	locked, _ := logins.linked(t, codeAccountState{password: codePassword}, false)
	s.exec(t, "UPDATE users SET is_active = false WHERE email = $1", locked)
	needsCode, _ := logins.linked(t, codeAccountState{codePassword, []string{"111111"}}, false)
	participant := logins.address()
	s.registerPlayer(t, fmt.Sprintf("KcCode%d", logins.accountCount), participant)
	send := func(email, password string) response {
		return s.newClient(t).postWithHeader(t, "/login", formValues("email", email, "password", password, "code", "987654"), "X-Forwarded-For", logins.loginNetwork())
	}
	unknown := send(logins.address(), codePassword)
	s.check(t, "Gescheiterte Anmeldung: Feld zugeklappt, ohne den Code", "401|10|1|0", describe(unknown))
	s.check(t, "… die Meldung nennt ihn, das Feld ist mit seinem Hinweis verbunden", "1|1|1|1", has(unknown.Body, wrongLoginText+", oder es fehlt der Code aus der gemeinsamen Anmeldung.</p>")+"|"+
		has(unknown.Body, "<summary>Code aus der gemeinsamen Anmeldung</summary>")+"|"+has(unknown.Body, `aria-describedby="one-time-code-hint"`)+"|"+has(unknown.Body, `id="one-time-code-hint"`))
	// pageWithout ist die Seite ohne die getippte Adresse
	pageWithout := func(answer response, email string) string { return strings.ReplaceAll(answer.Body, email, "ADRESSE") }
	first := logins.address()
	want := pageWithout(send(first, codePassword), first)
	for name, login := range map[string]struct{ email, password string }{"Code dort, falscher Code": {needsCode, codePassword}, "Code dort, falsches Passwort": {needsCode, "falsch1234"},
		"Teilnehmer, falsches Passwort": {participant, "falsch1234"}, "gesperrt, falsches Passwort": {locked, "falsch1234"}} {
		answer := send(login.email, login.password)
		s.check(t, "… "+name+": dieselbe Seite wie ohne Konto", "401|true", answer.code()+"|"+fmt.Sprint(pageWithout(answer, login.email) == want))
	}
	s.check(t, "… auch nach einer anderen Meldung: gesperrt, richtiges Passwort", "401|10|1|0", describe(send(locked, codePassword)))

	// Ohne freien Platz fürs Hashen liest auch 503, wer seinen Code aus Keycloak noch nicht getippt hat. Mit ihm kommt die Person hinein
	var busy response
	whileBusy(func() response {
		busy = s.newClient(t).postWithHeader(t, "/login", formValues("email", needsCode, "password", codePassword), "X-Forwarded-For", logins.loginNetwork())
		return busy
	})
	s.check(t, "… unter Volllast: das Feld steht da", "503|10|1|0", describe(busy))
	whileBusy(func() response {
		busy = s.newClient(t).postWithHeader(t, "/login", withValues(hiddenFieldsIn(t, busy.Body, "/login"), "email", needsCode, "password", codePassword, "code", "111111"),
			"X-Forwarded-For", logins.loginNetwork())
		return busy
	})
	s.check(t, "… und mit dem Code hinein, ohne einen Platz", "303", busy.code())
}

// testAbortedLogin legt auf, während Keycloak gefragt wird: Der Code ist dort verbraucht, niemand ist angemeldet, und nichts zählt.
func (logins *codeLogins) testAbortedLogin(t *testing.T) {
	s := logins.suite
	email, subject := logins.linked(t, codeAccountState{codePassword, []string{"111111", "222222"}}, false)
	attempts := &loginAttempts{suite: s, interruption: logins.interruption, address: logins.loginNetwork(), email: email, password: codePassword, code: "111111"}
	countSessions := func() string {
		return s.queryText(t, "SELECT count(*) FROM sessions JOIN users ON users.id = sessions.user_id WHERE users.email = $1", email)
	}
	sessionsBefore := countSessions()
	s.check(t, "Aufgelegt mit richtigem Code: Keycloak hat ihn bekommen, keine neue Sitzung", `["111111"]|0|`+sessionsBefore, strings.TrimPrefix(logins.during(subject, func() string {
		attempts.abort(t, nil)
		return ""
	}), "|")+"|"+countSessions())
	s.check(t, "… der Code ist verbraucht, der nächste gilt", `401|["111111"]|1|- 303|["222222"]|0|keycloak`,
		logins.login(t, email, codePassword, "111111")+" "+logins.login(t, email, codePassword, "222222"))

	// Mit lokaler Kopie, die stimmt: Ob ein Code fehlt, wird auch nach dem Auflegen noch gefragt. Sonst zählte der Versuch nicht
	for _, testCase := range []struct {
		name             string
		state            codeAccountState
		codes, sixthCode string
	}{
		{"kein Passwort dort: es stimmt, zählt also nicht", codeAccountState{}, `[""]|1`, "303"},
		{"anderes Passwort dort: keine zweite Frage, die niemand mehr liest", codeAccountState{password: "anders12345"}, `[""]|1`, "401"},
		{"Code dort: zählt", codeAccountState{codePassword, []string{"111111"}}, `[""]|1`, "429"},
	} {
		email, subject = logins.linked(t, testCase.state, true)
		attempts = &loginAttempts{suite: s, interruption: logins.interruption, address: logins.loginNetwork(), email: email, password: codePassword}
		for range allowedFailures {
			s.check(t, "Aufgelegt mit lokaler Kopie, "+testCase.name, testCase.codes, strings.TrimPrefix(logins.during(subject, func() string {
				attempts.abort(t, nil)
				return ""
			}), "|"))
		}
		s.check(t, "… danach", testCase.sixthCode, attempts.send(t).code())
	}
}
