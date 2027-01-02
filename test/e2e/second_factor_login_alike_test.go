//go:build e2e

package e2e

import (
	"fmt"
	"strings"
	"testing"

	"respawn/internal/keycloak/keycloaktest"
)

// Teil des Bereichs „Keycloak“: Ob das Passwort stimmt, zeigt bei einem Konto mit eigenem Code erst der zweite Schritt. Mit falschem Passwort sieht
// die Anmeldung aus wie jede andere, dauert so lange und zählt genauso, auch nach dem Auflegen.

// testOwnCodeLooksAlike prüft je ein Konto, dessen Passwort Respawn, Keycloak oder nach dessen Nein wieder Respawn prüft.
func (s *suite) testOwnCodeLooksAlike(t *testing.T, fake *keycloaktest.Server, teamRoleID string, attemptsOf func(email, password string) *loginAttempts) {
	area := s.newSecondFactorArea(t)
	defer area.remove(t)
	for _, kind := range []struct {
		name, email, passwordThere string // passwordThere leer = Keycloak hat keins
		isLinked, hasLocalPassword bool
		// busyMissing und busyWrong sind die Antworten ohne freien Platz fürs Hashen, ohne Code und mit falschem. Sagt Keycloak ja, braucht es keinen
		busyMissing, busyWrong string
		// wrongCodeCount ist, was bei der Grenze für Codes zählt: zwei Antworten und fünf aufgelegte, unter Volllast nur, wer den Code noch prüft.
		wrongCodeCount int
	}{
		{"Teilnehmer", "kc-gleich-eigen-lokal@example.org", "", false, true, "503|0", "503|0", 0},
		{"Team, verknüpft", "kc-gleich-eigen-verknuepft@example.org", codePassword, true, false, "200|Code", "401|Code falsch", 7},
		{"Team, verknüpft, Passwort nur hier", "kc-gleich-eigen-kopie@example.org", "", true, true, "503|0", "503|0", 6},
	} {
		s.registerPlayer(t, "KcGleich-eigen-"+kind.name, kind.email)
		owner := &codeOwner{area: area, nickname: "KcGleich-eigen-" + kind.name, email: kind.email, password: codePassword, id: s.queryText(t, "SELECT id FROM users WHERE email = $1", kind.email)}
		if kind.isLinked {
			s.giveRole(t, kind.email, teamRoleID)
			subject := fake.AddUser(keycloaktest.User{Email: kind.email, Password: kind.passwordThere, IsEnabled: true, IsEmailVerified: true})
			s.exec(t, "UPDATE users SET keycloak_subject = $2, password_hash = CASE WHEN $3 THEN password_hash END WHERE email = $1", kind.email, subject, kind.hasLocalPassword)
		}
		owner.giveCode(t)
		before := owner.storedValues(t)
		const unknown = "kc-gleich-niemand@example.org"
		pageWithoutAccount := strings.ReplaceAll(attemptsOf(unknown, "falsch1234").send(t).Body, unknown, "ADRESSE")
		for _, code := range []string{"", owner.wrongCode(), owner.codeAt(0)} {
			attempts := attemptsOf(kind.email, "falsch1234")
			attempts.code = code
			answer := attempts.send(t)
			s.check(t, kind.name+", eigener Code, falsches Passwort: Meldung wie überall, dieselbe Seite wie ohne Konto", "401|1|true",
				codeAndMessage(answer, wrongLoginText)+"|"+fmt.Sprint(strings.ReplaceAll(answer.Body, kind.email, "ADRESSE") == pageWithoutAccount))
			attempts.checkTakesPlace(t, kind.name+", eigener Code")
		}
		for _, typed := range []struct{ name, code, want, wantBusy string }{{"kein Code", "", "200|Code", kind.busyMissing}, {"falscher Code", owner.wrongCode(), "401|Code falsch", kind.busyWrong}} {
			attempts := attemptsOf(kind.email, codePassword)
			attempts.code = typed.code
			answer := attempts.send(t)
			s.check(t, kind.name+", eigener Code, "+typed.name+": der zweite Schritt", typed.want, answer.code()+"|"+loginPage(answer))
			var busy response
			whileBusy(func() response { busy = attempts.send(t); return busy })
			s.check(t, "… unter Volllast", typed.wantBusy, busy.code()+"|"+loginPage(busy))
		}
		if kind.isLinked {
			owner.testAbortedCounts(t, kind.name, kind.passwordThere != "", attemptsOf)
			// Zuletzt, denn danach ist gesperrt
			s.check(t, "… bei der Grenze für Codes zählen genau die falschen", fmt.Sprint(kind.wrongCodeCount), fmt.Sprint(owner.countedCodes(t, s.newClient(t))))
		}
		s.check(t, kind.name+", eigener Code: nichts hat sich geändert", "nichts", owner.changesSince(t, before))
	}
}

// testAbortedCounts legt auf, während Keycloak nach dem Passwort gefragt wird: ohne Code, mit falschem Code und ohne freien Platz fürs Hashen. Ohne
// Code zählt der Versuch nur, wenn er in Keycloak ein Fehlversuch war (isThere = false: Das Passwort liegt nur hier).
func (owner *codeOwner) testAbortedCounts(t *testing.T, name string, isThere bool, attemptsOf func(email, password string) *loginAttempts) {
	t.Helper()
	withoutPlace := "abgebrochen 401|1" // niemand hat gesehen, dass das Passwort stimmt
	if isThere {
		withoutPlace = "abgebrochen 200|1"
	}
	for _, testCase := range []struct {
		name, code string
		abort      func(attempts *loginAttempts) string
		want       string
		isCounted  bool
	}{
		{"ohne Code", "", func(attempts *loginAttempts) string { return attempts.abort(t, nil) }, "abgebrochen 200|1", !isThere},
		{"ohne Code und ohne freien Platz", "", func(attempts *loginAttempts) string { return attempts.abortWithoutPlace(t) }, withoutPlace, !isThere},
		{"mit falschem Code", owner.wrongCode(), func(attempts *loginAttempts) string { return attempts.abort(t, nil) }, "abgebrochen 401|1", true},
	} {
		attempts := attemptsOf(owner.email, owner.password)
		attempts.code = testCase.code
		for range allowedFailures {
			owner.area.check(t, "Aufgelegt "+testCase.name+", "+name+": eine Frage", testCase.want, testCase.abort(attempts))
		}
		if testCase.isCounted {
			owner.area.check(t, "… alle fünf zählen", "429|1", codeAndMessage(attempts.send(t), tooManyAttempts))
			continue
		}
		answer := attempts.send(t)
		owner.area.check(t, "… keiner zählt", "200|Code", answer.code()+"|"+loginPage(answer))
	}
}
