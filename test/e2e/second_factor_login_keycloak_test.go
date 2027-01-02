//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"respawn/internal/keycloak/keycloaktest"
)

// Teil des Bereichs „Keycloak“: Die Anmeldung verlangt den eigenen Code auch, wenn Keycloak das Passwort prüft, es sei denn, dort wurde schon einer
// geprüft. Der eigene kommt vor allen Folgen: Ohne ihn ändert sich weder hier noch dort etwas.

// codeCase ist eine Anmeldung mit dem richtigen Passwort und was sie bewirkt.
type codeCase struct {
	name, code string
	// want ist das Ergebnis von logInThere; „CODE“ steht darin für code.
	want string
}

// codeOwnerThere legt ein verknüpftes Konto mit eigenem Code an (siehe owner).
func (logins *codeLogins) codeOwnerThere(t *testing.T, area *secondFactorArea, state codeAccountState, hasLocalPassword bool) *linkedOwner {
	t.Helper()
	owner := logins.owner(t, area, state, hasLocalPassword)
	owner.giveCode(t)
	return owner
}

// logInThere meldet sich an und liefert logIn, dann „|Codes, die Keycloak bekam|Fehlversuche dort“ und, wenn es sich geändert hat, das Passwort dort.
func (owner *linkedOwner) logInThere(t *testing.T, code string) string {
	t.Helper()
	before, _ := owner.logins.fake.User(owner.subject)
	outcome := owner.logins.during(owner.subject, func() string { return owner.logIn(t, code) })
	after, _ := owner.logins.fake.User(owner.subject)
	if before.Password != after.Password {
		outcome += "|dort jetzt " + after.Password
	}
	return outcome
}

// checkCases prüft Anmeldungen nacheinander an einem Konto.
func (owner *linkedOwner) checkCases(t *testing.T, situation string, cases ...codeCase) {
	t.Helper()
	for _, testCase := range cases {
		owner.area.check(t, situation+", "+testCase.name, strings.ReplaceAll(testCase.want, "CODE", testCase.code), owner.logInThere(t, testCase.code))
	}
}

// logInThereBySteps ist logInThere über beide Seiten (logInBySteps).
func (owner *linkedOwner) logInThereBySteps(t *testing.T, code string) string {
	t.Helper()
	return owner.logins.during(owner.subject, func() string { return owner.logInBySteps(t, code) })
}

// loginText meldet sich mit dem richtigen Passwort an und liefert „Status|loginPage|text steht da“.
func (owner *linkedOwner) loginText(t *testing.T, code, text string) string {
	t.Helper()
	answer := owner.sendLogin(t, owner.area.newClient(t), owner.password, code)
	return answer.code() + "|" + loginPage(answer) + "|" + has(answer.Body, text)
}

const (
	// loginText ohne Code und mit einem falschen
	onlyMissing = "200|Code|0"
	onlyWrong   = "401|Code falsch|0"
	// codeMissing und codeWrong, wenn Keycloak das Passwort geprüft hat: Der zweite Schritt verrät ohnehin, dass es stimmt, also rechnet Respawn nicht
	codeMissingThere = "200|Code|0|nichts"
	codeWrongThere   = "401|Code falsch|0|nichts"
	accountLocked    = "Dieses Konto ist gesperrt."
	unconfirmedLogin = "Bitte bestätige zuerst deine E-Mail-Adresse"
)

// testOwnCodeLogin prüft die Zeilen der Anmelderegel, in denen Keycloak das Passwort prüft.
func (s *suite) testOwnCodeLogin(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	interruption, end := s.interruptKeycloak(t, fake, false)
	logins := &codeLogins{suite: s, fake: fake, interruption: interruption, teamRoleID: teamRoleID}
	area := s.newSecondFactorArea(t)
	defer area.remove(t)
	defer logins.removeAccounts(t)
	fake.SetMethodsClaim(keycloaktest.MethodsClaim)
	defer fake.SetMethodsClaim(nil)

	logins.testOwnCodeLinked(t, area)
	logins.testOwnCodeBySteps(t, area)
	logins.testStepStaysWithKeycloak(t, area)
	logins.testOwnCodeAndTheirs(t, area)
	logins.testOwnCodeWithCopy(t, area)
	logins.testOwnCodeKeepsPasswordHere(t, area)
	logins.testProofFromKeycloak(t, area)
	logins.testOwnCodeOutage(t, area)
	logins.testOwnCodeRefusedThere(t, area)
	logins.testOwnCodeNewAddress(t, area)
	logins.testOwnCodeUnlinked(t, area)
	logins.testOwnCodeBeforeMove(t, area)
	logins.testOwnCodeChangedMeanwhile(t, area)
	logins.testSetUpBeforeSession(t, area)
	logins.testOwnCodeReset(t, area)
	end()
	logins.testOwnCodeKeepsCopy(t, area)
	area.checkNothingLogged(t)
}

// testOwnCodeBySteps geht den Weg über beide Seiten: Keycloak wird zweimal gefragt. Ein Fehlversuch ist das dort nur, wenn das Passwort nicht dort
// liegt.
func (logins *codeLogins) testOwnCodeBySteps(t *testing.T, area *secondFactorArea) {
	there := logins.codeOwnerThere(t, area, codeAccountState{password: codePassword}, false)
	area.check(t, "Beide Schritte, Passwort dort", codeMissingThere+` → 303|0|0|Sitzung app_code, Schritt, Anmeldezeit|["" "CODE"]|0`, there.logInThereWithAppCode(t))
	here := logins.codeOwnerThere(t, area, codeAccountState{}, true)
	area.check(t, "Beide Schritte, Passwort nur hier: zieht im zweiten um", codeMissing+` → 303|0|1|Sitzung app_code, Schritt, Anmeldezeit, lokales Passwort|["" "CODE"]|2`,
		here.logInThereWithAppCode(t))
	area.check(t, "… danach liegt es dort", codeMissingThere+` → 303|0|0|Sitzung recovery_code, Ersatzcodes 10→9, Anmeldezeit|["" ""]|0`, here.logInThereBySteps(t, here.recoveryCodes[0]))
	both := logins.codeOwnerThere(t, area, codeAccountState{codePassword, []string{"111111"}}, false)
	area.check(t, "Code hier und dort: kein zweiter Schritt, Keycloak lehnt schon ab", loginRefused+`|[""]|1`, both.logInThereBySteps(t, both.codeAt(0)))

	// Was die Anmeldung hier zählt: nur, was auch dort ein Fehlversuch war
	outdated := logins.codeOwnerThere(t, area, codeAccountState{password: "anders12345"}, true)
	onlyHere := logins.codeOwnerThere(t, area, codeAccountState{}, true)
	for _, testCase := range []struct {
		name         string
		owner        *linkedOwner
		want         string
		failureCount int
	}{{"Passwort dort", there, "200|Code", 0}, {"Passwort nur hier", onlyHere, "200|Code", 1}, {"veraltete Kopie", outdated, "401|1", 1}, {"Code hier und dort", both, "401|1", 1}} {
		address := area.loginNetwork()
		answer := testCase.owner.sendLoginFrom(t, area.newClient(t), address, codePassword, "")
		area.check(t, "Ohne Code, "+testCase.name+": Antwort und Fehlversuche", fmt.Sprintf("%s|%d", testCase.want, testCase.failureCount),
			answer.code()+"|"+loginPage(answer)+"|"+fmt.Sprint(testCase.owner.countedFailures(t, address)))
	}
}

// testStepStaysWithKeycloak prüft, dass der zweite Schritt stehen bleibt, wenn es nur an Keycloak oder an einer Änderung gerade eben liegt. Danach geht es
// mit demselben Formular weiter.
func (logins *codeLogins) testStepStaysWithKeycloak(t *testing.T, area *secondFactorArea) {
	owner := logins.codeOwnerThere(t, area, codeAccountState{password: codePassword}, false)
	form := owner.openStep(t)
	logins.fake.AnswerTokenRequests(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "proxy", http.StatusBadGateway) })
	answer := area.sendStep(t, area.newClient(t), area.loginNetwork(), form, owner.codeAt(0))
	logins.fake.AnswerTokenRequests(nil)
	area.check(t, "Keycloak fällt zwischen den Schritten aus: bleibt", "503|Code|1", answer.code()+"|"+loginPage(answer)+"|"+has(answer.Body, "Die Anmeldung ist gerade nicht möglich"))
	area.check(t, "… danach derselbe Code: hinein", "303", area.sendStep(t, area.newClient(t), area.loginNetwork(), form, owner.codeAt(0)).code())

	owner = logins.codeOwnerThere(t, area, codeAccountState{password: codePassword}, true)
	form = owner.openStep(t)
	logins.interruption.set(http.MethodPost, keycloakTokenRoute, true, func() {
		area.exec(t, "UPDATE users SET password_hash = (SELECT password_hash FROM users WHERE is_first_admin) WHERE id = $1", owner.id)
	})
	answer = area.sendStep(t, area.newClient(t), area.loginNetwork(), form, owner.codeAt(0))
	area.check(t, "Das Konto ändert sich, als der Code schon bei Keycloak ist: bleibt", "409|Code|1", answer.code()+"|"+loginPage(answer)+"|"+has(answer.Body, "Dein Konto wurde gerade geändert."))
	area.check(t, "… mit dem nächsten Code: hinein", "303", area.sendStep(t, area.newClient(t), area.loginNetwork(), form, owner.codeAt(1)).code())
}

// logInThereWithAppCode meldet in zwei Schritten mit dem jetzigen Code der App an und ersetzt ihn im Ergebnis durch „CODE“, wie in
// codeCase. Der Code wird nur einmal berechnet: Springt das Zeitfenster während der Anmeldung um, wäre der zweite ein anderer.
func (owner *linkedOwner) logInThereWithAppCode(t *testing.T) string {
	t.Helper()
	code := owner.codeAt(0)
	return strings.ReplaceAll(owner.logInThereBySteps(t, code), code, "CODE")
}

// testOwnCodeLinked prüft ein verknüpftes Konto ohne lokales Passwort und ohne Code dort. Nach dem Ja von Keycloak rechnet Respawn nicht mehr.
func (logins *codeLogins) testOwnCodeLinked(t *testing.T, area *secondFactorArea) {
	owner := logins.codeOwnerThere(t, area, codeAccountState{password: codePassword}, false)
	owner.checkCases(t, "Verknüpft, eigener Code",
		codeCase{"kein Code", "", codeMissingThere + `|[""]|0`},
		codeCase{"Unsinn", "abcdef", codeWrongThere + `|[""]|0`},
		codeCase{"falscher Code", owner.wrongCode(), codeWrongThere + `|["CODE"]|0`},
		codeCase{"Code der App", owner.codeAt(0), `303|0|0|Sitzung app_code, Schritt, Anmeldezeit|["CODE"]|0`},
		codeCase{"derselbe noch einmal", owner.codeAt(0), codeWrongThere + `|["CODE"]|0`},
		codeCase{"Ersatzcode", owner.recoveryCodes[2], `303|0|0|Sitzung recovery_code, Ersatzcodes 10→9, Anmeldezeit|[""]|0`},
		codeCase{"derselbe Ersatzcode noch einmal", owner.recoveryCodes[2], codeWrongThere + `|[""]|0`})
	area.check(t, "Verknüpft, falsches Passwort mit eigenem Code", loginRefused, owner.logInWith(t, "falsch1234", owner.freshCode(t)))

	locked := logins.codeOwnerThere(t, area, codeAccountState{password: codePassword}, false)
	area.exec(t, "UPDATE users SET is_active = false WHERE id = $1", locked.id)
	waiting := logins.codeOwnerThere(t, area, codeAccountState{password: codePassword}, false)
	area.exec(t, "UPDATE users SET requires_email_confirmation = true, email_confirmed_at = NULL WHERE id = $1", waiting.id)
	for _, testCase := range []struct {
		name, text, want string
		owner            *linkedOwner
	}{{"hier gesperrt", accountLocked, "401|0|1", locked}, {"hier nicht bestätigt", unconfirmedLogin, "403|0|1", waiting}} {
		before := testCase.owner.storedValues(t)
		area.check(t, "Verknüpft, "+testCase.name+": der Text erst mit dem Code, nichts geändert", onlyMissing+" "+onlyWrong+" "+testCase.want+"|nichts", testCase.owner.loginText(t, "", testCase.text)+" "+
			testCase.owner.loginText(t, testCase.owner.wrongCode(), testCase.text)+" "+testCase.owner.loginText(t, testCase.owner.codeAt(0), testCase.text)+"|"+testCase.owner.changesSince(t, before))
	}
}

// testOwnCodeAndTheirs prüft ein Konto mit Codes auf beiden Seiten: Sagt Keycloak, dass es einen geprüft hat, genügt der. Sagt es das nicht, passt
// kein Code für beide, und die Person ist ausgesperrt (docs/betrieb/keycloak.md).
func (logins *codeLogins) testOwnCodeAndTheirs(t *testing.T, area *secondFactorArea) {
	owner := logins.codeOwnerThere(t, area, codeAccountState{codePassword, []string{"111111", "222222"}}, false)
	owner.checkCases(t, "Code hier und dort",
		codeCase{"der von dort: genügt, der eigene bleibt", "111111", `303|0|0|Sitzung keycloak, Anmeldezeit|["CODE"]|0`},
		codeCase{"kein Code", "", loginRefused + `|[""]|1`},
		codeCase{"der eigene: Keycloak lehnt ihn ab", owner.codeAt(0), loginRefused + `|["CODE"]|1`},
		codeCase{"ein Ersatzcode: geht nicht hinaus", owner.recoveryCodes[0], loginRefused + `|[""]|1`})
	logins.fake.SetMethodsClaim(nil)
	defer logins.fake.SetMethodsClaim(keycloaktest.MethodsClaim)
	owner.checkCases(t, "Code hier und dort, Keycloak nennt ihn nicht",
		codeCase{"der von dort: dort angenommen, hier abgelehnt", "222222", codeWrongThere + `|["CODE"]|0`},
		codeCase{"der eigene", owner.codeAt(0), loginRefused + `|["CODE"]|1`})
	area.exec(t, "DELETE FROM user_second_factors WHERE user_id = $1", owner.id)
	logins.fake.SetUpCode(owner.subject, "333333")
	owner.checkCases(t, "… der eigene ist entfernt: der von dort genügt wieder", codeCase{"Code", "333333", `303|0|0|Sitzung nicht belegt, Anmeldezeit|["CODE"]|0`})
}

// testOwnCodeWithCopy prüft das lokale Passwort nach einem Nein von Keycloak. Der zweite Schritt kommt nur, wenn dort keins liegt: Sonst passt das
// getippte vielleicht nur zu einer veralteten Kopie, und das darf niemand erfahren.
func (logins *codeLogins) testOwnCodeWithCopy(t *testing.T, area *secondFactorArea) {
	fake := logins.fake
	owner := logins.codeOwnerThere(t, area, codeAccountState{}, true)
	owner.checkCases(t, "Passwort nur hier",
		codeCase{"kein Code: es bleibt hier", "", codeMissing + `|[""]|1`},
		codeCase{"falscher Code: es bleibt hier", owner.wrongCode(), codeWrong + `|["CODE"]|1`},
		codeCase{"Code der App: zieht um", owner.codeAt(0), `303|0|1|Sitzung app_code, Schritt, Anmeldezeit, lokales Passwort|["CODE"]|1|dort jetzt passwort123`})

	owner = logins.codeOwnerThere(t, area, codeAccountState{}, true)
	fake.SetAdminUnavailable(true)
	area.check(t, "Dort nicht abfragbar: Das 503 verrät erst mit dem Code, dass das Passwort stimmt", loginRefused+" "+loginRefused+" 503|0|1|nichts",
		owner.logIn(t, "")+" "+owner.logIn(t, owner.wrongCode())+" "+owner.logIn(t, owner.codeAt(0)))
	fake.SetAdminUnavailable(false)

	owner = logins.codeOwnerThere(t, area, codeAccountState{password: "anders12345"}, true)
	owner.checkCases(t, "Dort ein anderes Passwort",
		codeCase{"kein Code: keine zweite Frage", "", loginRefused + `|[""]|1`},
		codeCase{"falscher Code: ebenso", owner.wrongCode(), loginRefused + `|["CODE"]|1`},
		codeCase{"Code der App: die zweite Frage ohne ihn", owner.codeAt(0), loginRefused + `|["CODE" ""]|2`})

	// Ein anderer Login bringt das Passwort gerade nach Keycloak. isTidy: Die Kopie hier ist auch schon weg
	for _, testCase := range []struct {
		name   string
		isTidy bool
		// wantWithout ist das Ergebnis mit falschem Code, wantWith das mit richtigem
		wantWithout, wantWith string
	}{
		{"Kopie noch da", false, `401|1|1|nichts|["CODE"]|1|dort jetzt passwort123`, `303|0|1|Sitzung app_code, Schritt, Anmeldezeit, lokales Passwort|["CODE" ""]|1|dort jetzt passwort123`},
		{"Kopie schon weg", true, `401|Code falsch|1|lokales Passwort|["CODE" ""]|1|dort jetzt passwort123`, `303|0|1|Sitzung app_code, Schritt, Anmeldezeit, lokales Passwort|["CODE" ""]|1|dort jetzt passwort123`},
	} {
		for _, isRight := range []bool{false, true} {
			owner := logins.codeOwnerThere(t, area, codeAccountState{}, true)
			logins.interruption.set(http.MethodPost, keycloakTokenRoute, true, func() {
				fake.SetPassword(owner.subject, codePassword)
				if testCase.isTidy {
					area.exec(t, "UPDATE users SET password_hash = NULL WHERE id = $1", owner.id)
				}
			})
			code, want := owner.wrongCode(), testCase.wantWithout
			if isRight {
				code, want = owner.codeAt(0), testCase.wantWith
			}
			owner.checkCases(t, "Inzwischen umgezogen, "+testCase.name, codeCase{fmt.Sprintf("Code richtig: %t", isRight), code, want})
		}
	}
}

// testOwnCodeKeepsPasswordHere prüft Konten, die hier Passwort und Code haben und in Keycloak nur einen Code. Zöge das Passwort um, verlangten danach beide
// Seiten ihren Code, und die Person wäre nach einer gelungenen Anmeldung ausgesperrt.
func (logins *codeLogins) testOwnCodeKeepsPasswordHere(t *testing.T, area *secondFactorArea) {
	const inLog = "the account has a one-time code there and another one here, keeping the password here"
	noticesBefore := strings.Count(appLog.String(), inLog)
	owner := logins.codeOwnerThere(t, area, codeAccountState{"", []string{"111111"}}, true)
	owner.checkCases(t, "Passwort nur hier, Code hier und dort",
		codeCase{"kein Code", "", codeMissing + `|[""]|1`},
		codeCase{"der eigene: das Passwort bleibt hier", owner.codeAt(0), loggedInWithApp + `|["CODE"]|1`},
		codeCase{"noch einmal mit dem nächsten", owner.codeAt(1), loggedInWithApp + `|["CODE"]|1`},
		codeCase{"und mit einem Ersatzcode", owner.recoveryCodes[0], loggedInWithRecovery + `|[""]|1`})
	area.check(t, "… im Log steht dreimal, warum", "3", fmt.Sprint(strings.Count(appLog.String(), inLog)-noticesBefore))

	withoutOwn := logins.owner(t, area, codeAccountState{"", []string{"111111"}}, true)
	withoutOwn.checkCases(t, "Passwort nur hier, Code nur dort",
		codeCase{"zieht um", "", `303|0|1|Sitzung nicht belegt, Anmeldezeit, lokales Passwort|[""]|1|dort jetzt passwort123`})

	// Beim ersten Verknüpfen kommt der Code dort dazu, nachdem Respawn danach gefragt hat
	linking := logins.codeOwnerThere(t, area, codeAccountState{}, true)
	area.exec(t, "UPDATE users SET keycloak_subject = NULL WHERE id = $1", linking.id)
	logins.interruption.set(http.MethodGet, "/credentials", true, func() { logins.fake.SetUpCode(linking.subject, "111111") })
	linking.checkCases(t, "Erster Login, inzwischen dort ein Code",
		codeCase{"verknüpft, das Passwort bleibt hier", linking.codeAt(0), loggedInWithApp + `, Verknüpfung|[]|0`},
		codeCase{"danach mit dem nächsten", linking.codeAt(1), loggedInWithApp + `|["CODE"]|1`})
}

// testOwnCodeOutage prüft einen Ausfall: Die lokale Kopie genügt nur mit dem eigenen Code.
func (logins *codeLogins) testOwnCodeOutage(t *testing.T, area *secondFactorArea) {
	withCopy, without := logins.codeOwnerThere(t, area, codeAccountState{password: codePassword}, true), logins.codeOwnerThere(t, area, codeAccountState{password: codePassword}, false)
	logins.fake.AnswerTokenRequests(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "proxy", http.StatusBadGateway) })
	defer logins.fake.AnswerTokenRequests(nil)
	withCopy.checkCases(t, "Keycloak fällt aus, lokale Kopie",
		codeCase{"kein Code", "", codeMissing + `|[""]|0`},
		codeCase{"falscher Code", withCopy.wrongCode(), codeWrong + `|["CODE"]|0`},
		codeCase{"Code der App", withCopy.codeAt(0), loggedInWithApp + `|["CODE"]|0`},
		codeCase{"Ersatzcode", withCopy.recoveryCodes[0], loggedInWithRecovery + `|[""]|0`})
	without.checkCases(t, "Keycloak fällt aus, keine Kopie: Niemand hat das Passwort geprüft", codeCase{"kein Code", "", `503|0|0|nichts|[""]|0`})
}

// testOwnCodeRefusedThere prüft Konten, die Keycloak nach dem richtigen Passwort nicht hineinlässt, verknüpft und nicht verknüpft.
func (logins *codeLogins) testOwnCodeRefusedThere(t *testing.T, area *secondFactorArea) {
	for _, isLinked := range []bool{true, false} {
		disabled, waiting := logins.codeOwnerThere(t, area, codeAccountState{password: codePassword}, false), logins.codeOwnerThere(t, area, codeAccountState{password: codePassword}, false)
		logins.fake.SetUserEnabled(disabled.subject, false)
		logins.fake.RemoveUser(waiting.subject)
		waiting.subject = logins.fake.AddUser(keycloaktest.User{Email: waiting.email, Password: codePassword, IsEnabled: true, IsEmailVerified: true, RequiredActions: []string{"CONFIGURE_TOTP"}})
		area.exec(t, "UPDATE users SET keycloak_subject = $2 WHERE id = $1", waiting.id, waiting.subject)
		if !isLinked {
			area.exec(t, "UPDATE users SET keycloak_subject = NULL WHERE id = ANY(ARRAY[$1, $2]::bigint[])", disabled.id, waiting.id)
		}
		for _, testCase := range []struct {
			name, text, want string
			owner            *linkedOwner
		}{{"dort gesperrt", accountLocked, "401|0|1", disabled}, {"dort nicht fertig eingerichtet", accountNotReady, "403|0|1", waiting}} {
			before := testCase.owner.storedValues(t)
			area.check(t, fmt.Sprintf("%s, verknüpft %t: der Text erst mit dem Code, nichts geändert", testCase.name, isLinked), onlyMissing+" "+onlyWrong+" "+testCase.want+"|nichts",
				testCase.owner.loginText(t, "", testCase.text)+" "+testCase.owner.loginText(t, testCase.owner.wrongCode(), testCase.text)+" "+
					testCase.owner.loginText(t, testCase.owner.codeAt(0), testCase.text)+"|"+testCase.owner.changesSince(t, before))
			area.check(t, "… mit falschem Passwort steht nichts davon da, und gerechnet wird genau einmal", loginRefused, testCase.owner.logInWith(t, "falsch1234", testCase.owner.codeAt(0)))
		}
	}
}

// testOwnCodeNewAddress ändert die Adresse in Keycloak: Respawn übernimmt sie erst mit dem Code.
func (logins *codeLogins) testOwnCodeNewAddress(t *testing.T, area *secondFactorArea) {
	owner := logins.codeOwnerThere(t, area, codeAccountState{password: codePassword}, false)
	owner.email = logins.address()
	logins.fake.SetEmail(owner.subject, owner.email)
	owner.checkCases(t, "Adresse dort geändert",
		codeCase{"kein Code: nicht übernommen", "", codeMissingThere + `|[""]|0`},
		codeCase{"falscher Code: nicht übernommen", owner.wrongCode(), codeWrongThere + `|["CODE"]|0`},
		codeCase{"Code der App: übernommen", owner.codeAt(0), `303|0|0|Sitzung app_code, Schritt, Anmeldezeit, Adresse|["CODE"]|0`})

	locked := logins.codeOwnerThere(t, area, codeAccountState{password: codePassword}, false)
	area.exec(t, "UPDATE users SET is_active = false WHERE id = $1", locked.id)
	locked.email = logins.address()
	logins.fake.SetEmail(locked.subject, locked.email)
	area.check(t, "Adresse dort geändert, hier gesperrt: der Text erst mit dem Code", onlyMissing+" 401|0|1", locked.loginText(t, "", accountLocked)+" "+locked.loginText(t, locked.codeAt(0), accountLocked))
}

// testOwnCodeUnlinked prüft ein Team-Mitglied ohne lokales Passwort: Verknüpft wird es erst mit dem Code.
func (logins *codeLogins) testOwnCodeUnlinked(t *testing.T, area *secondFactorArea) {
	owner := logins.codeOwnerThere(t, area, codeAccountState{password: codePassword}, false)
	area.exec(t, "UPDATE users SET keycloak_subject = NULL WHERE id = $1", owner.id)
	owner.checkCases(t, "Team ohne lokales Passwort",
		codeCase{"kein Code: nicht verknüpft", "", codeMissingThere + `|[""]|0`},
		codeCase{"falscher Code: nicht verknüpft", owner.wrongCode(), codeWrongThere + `|["CODE"]|0`},
		codeCase{"Code der App: verknüpft", owner.codeAt(0), `303|0|0|Sitzung app_code, Schritt, Anmeldezeit, Verknüpfung|["CODE"]|0`})

	theirs := logins.codeOwnerThere(t, area, codeAccountState{codePassword, []string{"111111"}}, false)
	area.exec(t, "UPDATE users SET keycloak_subject = NULL WHERE id = $1", theirs.id)
	theirs.checkCases(t, "Team ohne lokales Passwort, Code auch dort", codeCase{"der von dort genügt", "111111", `303|0|0|Sitzung keycloak, Anmeldezeit, Verknüpfung|["CODE"]|0`})
}

// testOwnCodeBeforeMove prüft das erste Verknüpfen eines Kontos mit lokalem Passwort. Vor dem eigenen Code hört Keycloak nichts davon.
func (logins *codeLogins) testOwnCodeBeforeMove(t *testing.T, area *secondFactorArea) {
	const stays, moves = loggedInWithApp, "303|0|1|Sitzung app_code, Schritt, Anmeldezeit, lokales Passwort, Verknüpfung"
	for _, testCase := range []struct {
		name  string
		state codeAccountState
		want  string
	}{
		{"dort dasselbe Passwort: Frage ohne Code, verknüpft", codeAccountState{password: codePassword}, moves + `|[""]|0`},
		{"dort ein anderes Passwort: Frage ohne Code, nicht verknüpft", codeAccountState{password: "anders12345"}, stays + `|[""]|1`},
		{"dort dasselbe Passwort und ein Code: keine Frage, nicht verknüpft", codeAccountState{codePassword, []string{"111111"}}, stays + `|[]|0`},
		{"dort nur ein Code: nicht verknüpft, sonst wäre die Person ausgesperrt", codeAccountState{"", []string{"111111"}}, stays + `|[]|0`},
		{"dort weder noch: zieht um", codeAccountState{}, moves + `|[]|0|dort jetzt passwort123`},
	} {
		owner := logins.codeOwnerThere(t, area, testCase.state, true)
		area.exec(t, "UPDATE users SET keycloak_subject = NULL WHERE id = $1", owner.id)
		owner.checkCases(t, "Erster Login, "+testCase.name,
			codeCase{"kein Code", "", codeMissing + `|[]|0`},
			codeCase{"falscher Code", owner.wrongCode(), codeWrong + `|[]|0`},
			codeCase{"Code der App", owner.codeAt(0), testCase.want})
	}
	area.check(t, "… im Log steht, warum nicht verknüpft", "1", has(appLog.String(), "the account has a one-time code there and another one here, not linking"))

	owner := logins.codeOwnerThere(t, area, codeAccountState{}, true)
	area.exec(t, "UPDATE users SET keycloak_subject = NULL WHERE id = $1", owner.id)
	logins.fake.RemoveUser(owner.subject)
	isThere := func() string { return isInFake(logins.fake, owner.email) }
	area.check(t, "Dort noch kein Konto: angelegt erst mit dem Code", codeMissing+"|false "+moves+"|true", owner.logIn(t, "")+"|"+isThere()+" "+owner.logIn(t, owner.codeAt(0))+"|"+isThere())
}

// testOwnCodeChangedMeanwhile ändert den eigenen Code, während die Anmeldung auf das Konto wartet. Ging er schon an Keycloak, endet sie.
func (logins *codeLogins) testOwnCodeChangedMeanwhile(t *testing.T, area *secondFactorArea) {
	const changedText = "Dein Konto wurde gerade geändert. Bitte versuche es mit dem nächsten Code noch einmal."
	for _, testCase := range []struct {
		name, want string
		isRecovery bool
	}{
		{"Code der App, der auch an Keycloak ging: ein Durchgang", `409|1|["CODE"]|0`, false},
		{"Ersatzcode, der hier blieb: noch ein Durchgang", `401|0|["" ""]|0`, true},
	} {
		owner := logins.codeOwnerThere(t, area, codeAccountState{password: codePassword}, false)
		code := owner.codeAt(0)
		if testCase.isRecovery {
			code = owner.recoveryCodes[0]
		}
		before := owner.storedValues(t)
		result := logins.during(owner.subject, func() string {
			return area.duringChangeAnd(t, "UPDATE users SET updated_at = updated_at WHERE id = $1", owner.numericID(t), func() {
				area.exec(t, "UPDATE user_second_factors SET last_used_step = 99999999999 WHERE user_id = $1", owner.id)
				area.exec(t, "DELETE FROM user_recovery_codes WHERE factor_id = (SELECT id FROM user_second_factors WHERE user_id = $1)", owner.id)
			}, lockSide{"Anmelden", func(context.Context) string {
				return codeAndMessage(owner.sendLogin(t, area.newClient(t), owner.password, code), changedText)
			}})
		})
		area.check(t, "Verknüpft, inzwischen benutzt, "+testCase.name, strings.ReplaceAll(testCase.want, "CODE", code)+"|"+before[0], result+"|"+owner.storedValues(t)[0])
	}
}

// testSetUpBeforeSession richtet einen Code ein, wenn die Anmeldung schon vermerkt ist und nur noch die Sitzung fehlt. Das Einrichten ist da noch
// nicht bestätigt: Nur weil die Anmeldung auf das Konto wartet, sieht sie ihn. Angehalten wird sie bei der Frage, ob Keycloak das Passwort kennt.
func (logins *codeLogins) testSetUpBeforeSession(t *testing.T, area *secondFactorArea) {
	owner := logins.owner(t, area, codeAccountState{password: "anders12345"}, true)
	area.exec(t, "UPDATE users SET keycloak_subject = NULL WHERE id = $1", owner.id)
	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	observer, changer := area.connectForLocks(t, ctx), area.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	defer changer.Close(context.Background())
	hasStarted := make(chan error, 1)
	logins.interruption.set(http.MethodPost, keycloakTokenRoute, true, func() {
		_, err := changer.Exec(ctx, "BEGIN")
		if err == nil {
			_, err = changer.Exec(ctx, "SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE", owner.id)
		}
		if err == nil {
			_, err = changer.Exec(ctx, "INSERT INTO user_second_factors (user_id, secret_ciphertext, last_used_step) VALUES ($1, 'neu', 0)", owner.id)
		}
		hasStarted <- err
	})
	before := owner.storedValues(t)
	done := startSide(ctx, owner.loggingIn(t, "Anmelden", ""))
	if err := <-hasStarted; err != nil {
		t.Fatalf("einrichten beginnen: %v", err)
	}
	area.checkBlockedBy(t, ctx, observer, "Die Sitzung wartet auf das Einrichten", changer.PgConn().PID(), done)
	if _, err := changer.Exec(ctx, "COMMIT"); err != nil {
		t.Fatalf("einrichten bestätigen: %v", err)
	}
	area.check(t, "Eingerichtet unmittelbar vor der Sitzung: der zweite Schritt, keine Sitzung", "200|Code|"+before[0], <-done+"|"+owner.storedValues(t)[0])
}

// testOwnCodeReset setzt ein neues Passwort über einen Link aus der Zeit vor der Verknüpfung: Das Konto wird verknüpft, ohne nach dem Code zu fragen,
// denn angemeldet wird dabei niemand. Der Code bleibt und wird danach verlangt.
func (logins *codeLogins) testOwnCodeReset(t *testing.T, area *secondFactorArea) {
	owner := logins.codeOwnerThere(t, area, codeAccountState{password: "anders12345"}, false)
	area.exec(t, "UPDATE users SET keycloak_subject = NULL WHERE id = $1", owner.id)
	before := owner.storedValues(t)
	area.check(t, "Passwort vergessen: verknüpft, der Code bleibt", "200|Sitzung 1→0, Verknüpfung", area.redeemLink(t, area.openResetLink(t, "", owner.subject, owner.email), codePassword)+"|"+
		owner.changesSince(t, before))
	owner.checkCases(t, "… danach", codeCase{"kein Code", "", codeMissingThere + `|[""]|0`}, codeCase{"Code der App", owner.codeAt(0), `303|0|0|Sitzung app_code, Schritt, Anmeldezeit|["CODE"]|0`})
}

// testOwnCodeKeepsCopy schaltet die lokalen Kopien ein: Eine veraltete frischt erst eine Anmeldung mit dem Code auf.
func (logins *codeLogins) testOwnCodeKeepsCopy(t *testing.T, area *secondFactorArea) {
	s := logins.suite
	s.saveKeycloakSettings(t, logins.fake, true, true)
	defer s.saveKeycloakSettings(t, logins.fake, true, false)
	owner := logins.codeOwnerThere(t, area, codeAccountState{password: codePassword}, false)
	owner.checkCases(t, "Lokale Kopie fehlt",
		codeCase{"kein Code: bleibt so", "", codeMissingThere + `|[""]|0`},
		codeCase{"Code der App: angelegt", owner.codeAt(0), `303|0|1|Sitzung app_code, Schritt, Anmeldezeit, lokales Passwort|["CODE"]|0`})
	// Das Passwort wird dort geändert, die Kopie hier ist veraltet und passt noch zum alten
	logins.fake.SetPassword(owner.subject, "neues12345")
	owner.checkCases(t, "Altes Passwort, veraltete Kopie: sieht aus wie jedes falsche",
		codeCase{"kein Code", "", loginRefused + `|[""]|1`},
		codeCase{"falscher Code", owner.wrongCode(), loginRefused + `|["CODE"]|1`},
		codeCase{"Code der App", owner.codeAt(1), loginRefused + `|["CODE" ""]|2`})
}
