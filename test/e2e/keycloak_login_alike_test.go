//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"respawn/internal/auth"
	"respawn/internal/keycloak/keycloaktest"
)

// Teil des Bereichs „Keycloak“: Eine abgelehnte Anmeldung sieht für jede Adresse gleich aus, ob es ein Konto gibt oder nicht und ob es
// zum Team gehört (#301). Sonst ließe sich eine Liste von Adressen durchprobieren.

// allowedFailures ist, wie viele Fehlversuche ein Netz bei einer Adresse hat.
const allowedFailures = 5

// loginKind ist eine Art von Konto, an der sich eine Ablehnung nicht unterscheiden lassen darf.
type loginKind struct {
	name, email string
	// asksKeycloak: Respawn fragt bei einem falschen Passwort Keycloak.
	asksKeycloak bool
}

// createLoginKinds legt zu jeder Art ein Konto mit dem Passwort passwort123 an. Die Adressen beginnen mit „kc-gleich“.
func (s *suite) createLoginKinds(t *testing.T, fake *keycloaktest.Server, teamRoleID string) []loginKind {
	t.Helper()
	address := func(name string) string { return "kc-gleich-" + name + "@example.org" }
	for _, name := range []string{"teilnehmer", "ohnepasswort", "gesperrt", "unbestaetigt", "teamlokal", "teamohne"} {
		s.registerPlayer(t, "KcGleich-"+name, address(name))
	}
	for _, name := range []string{"verknuepft", "kopie"} {
		s.check(t, "Vorbereitung: "+address(name), "303", s.adminClient.post(t, "/admin/users", withValues(profileForm("KcGleich-"+name, address(name)),
			"is_active", "on", "roles", teamRoleID, "password", "passwort123")).code())
	}
	s.giveRole(t, address("teamlokal"), teamRoleID)
	s.giveRole(t, address("teamohne"), teamRoleID)
	s.exec(t, "UPDATE users SET password_hash = NULL WHERE email IN ($1, $2)", address("ohnepasswort"), address("teamohne"))
	s.exec(t, "UPDATE users SET is_active = false WHERE email = $1", address("gesperrt"))
	s.exec(t, "UPDATE users SET requires_email_confirmation = true, email_confirmed_at = NULL WHERE email = $1", address("unbestaetigt"))
	s.exec(t, "UPDATE users SET password_hash = $2 WHERE email = $1", address("kopie"), returnerLocalHash())
	s.check(t, "Vorbereitung: unverknüpft|lokales Passwort bei verknüpft, Kopie, Team lokal, Team ohne", "false|false false|true true|true true|false",
		s.keycloakAccess(t, address("verknuepft"))+" "+s.keycloakAccess(t, address("kopie"))+" "+
			s.keycloakAccess(t, address("teamlokal"))+" "+s.keycloakAccess(t, address("teamohne")))
	return []loginKind{
		{"unbekannte Adresse", address("niemand"), true},
		{"Teilnehmer", address("teilnehmer"), false},
		{"Teilnehmer ohne Passwort", address("ohnepasswort"), false},
		{"gesperrt", address("gesperrt"), false},
		{"unbestätigt", address("unbestaetigt"), false},
		{"erster Administrator", s.queryText(t, "SELECT email FROM users WHERE is_first_admin"), false},
		{"Team, verknüpft", address("verknuepft"), true},
		{"Team, verknüpft mit lokaler Kopie", address("kopie"), true},
		{"Team, unverknüpft mit Passwort", address("teamlokal"), false},
		{"Team, unverknüpft ohne Passwort", address("teamohne"), true},
	}
}

// loginAttempts schickt Anmeldungen mit einer Adresse von einem eigenen Netz.
type loginAttempts struct {
	suite                    *suite
	interruption             *keycloakInterruption
	address, email, password string
	code                     string // leer = kein Code
}

// form ist das Formular der Anmeldung.
func (attempts *loginAttempts) form() url.Values {
	return formValues("email", attempts.email, "password", attempts.password, "code", attempts.code)
}

// send meldet sich an und wartet auf die Antwort.
func (attempts *loginAttempts) send(t *testing.T) response {
	t.Helper()
	return attempts.suite.newClient(t).postWithHeader(t, "/login",
		attempts.form(), "X-Forwarded-For", attempts.address)
}

// abort meldet sich an und bricht ab, sobald Keycloak nach dem Passwort gefragt wird. before läuft unmittelbar davor (nil = nichts). Liefert
// den Status, den niemand mehr liest, und wie oft Keycloak dabei ein Passwort geprüft hat: „abgebrochen 401|1“.
func (attempts *loginAttempts) abort(t *testing.T, before func()) string {
	t.Helper()
	return attempts.abortAt(t, "POST", "/token", before)
}

// abortAt ist abort in dem Moment, in dem Keycloak die Anfrage method …pathSuffix bekommt.
func (attempts *loginAttempts) abortAt(t *testing.T, method, pathSuffix string, before func()) string {
	t.Helper()
	return attempts.interruption.checksDuring(func() string {
		outcome := "nicht abgebrochen"
		status := attempts.suite.abortRequestFrom(attempts.suite.newClient(t), attempts.address, "/login",
			attempts.form(), func(abort func()) {
				attempts.interruption.set(method, pathSuffix, false, func() {
					if before != nil {
						before()
					}
					outcome = "abgebrochen"
					abort()
				})
			})
		return fmt.Sprintf("%s %d", outcome, status)
	})
}

// abortWithoutPlace ist abort, während jemand anderes alle Plätze fürs Hashen belegt, sobald Keycloak gefragt wird.
func (attempts *loginAttempts) abortWithoutPlace(t *testing.T) string {
	t.Helper()
	release := func() {}
	defer func() { release() }()
	return attempts.abort(t, func() { release = auth.HoldPasswordChecks() })
}

// testLoginsLookAlike prüft für jede Art von Konto, dass sich abgelehnte Anmeldungen nicht unterscheiden.
func (s *suite) testLoginsLookAlike(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	interruption, end := s.interruptKeycloak(t, fake, false)
	defer end()
	kinds := s.createLoginKinds(t, fake, teamRoleID)
	defer s.exec(t, "DELETE FROM users WHERE email LIKE 'kc-gleich%@example.org'")
	nextNetwork := 0
	attemptsOf := func(email, password string) *loginAttempts {
		nextNetwork++
		return &loginAttempts{suite: s, interruption: interruption, address: fmt.Sprintf("198.18.30.%d", nextNetwork), email: email, password: password}
	}

	s.testRefusalsLookAlike(t, kinds, attemptsOf)
	s.testLoginAnswerTime(t, kinds)
	s.testRefusedDespiteKeycloak(t, fake, teamRoleID, attemptsOf)
	s.testMissingCodeLooksAlike(t, fake, teamRoleID, attemptsOf)
	s.testOwnCodeLooksAlike(t, fake, teamRoleID, attemptsOf)
	s.testAbortedLoginsCount(t, kinds, attemptsOf)
	s.testAbortedWhileConnecting(t, kinds, attemptsOf)
	s.testAbortedWithoutAnswer(t, fake, attemptsOf)
	s.testBusyLogins(t, kinds, attemptsOf)
	s.testAbortedRightPassword(t, fake, teamRoleID, attemptsOf)
}

// wrongLoginText steht auf der Anmeldeseite, wenn Adresse oder Passwort falsch sind. Ist Keycloak eingeschaltet, geht der Satz weiter
// (testLoginPage).
const wrongLoginText = "E-Mail-Adresse oder Passwort ist falsch"

// testRefusalsLookAlike prüft ein falsches Passwort bei jeder Art von Konto: dieselbe Meldung, eine Prüfung in der Reihe der eingetippten
// Adresse und unter Volllast dieselbe Absage. Fehlte sie irgendwo, sähe man an der Dauer oder am 503, ob es das Konto gibt.
func (s *suite) testRefusalsLookAlike(t *testing.T, kinds []loginKind, attemptsOf func(email, password string) *loginAttempts) {
	for _, kind := range kinds {
		attempts := attemptsOf(kind.email, "falsch1234")
		s.check(t, "Falsches Passwort, "+kind.name+": Meldung", "401|1", codeAndMessage(attempts.send(t), wrongLoginText))
		attempts.checkTakesPlace(t, kind.name)
	}
}

// checkTakesPlace prüft, dass die abgelehnte Anmeldung genau einen Platz fürs Hashen braucht und ohne einen 503 liefert.
func (attempts *loginAttempts) checkTakesPlace(t *testing.T, name string) {
	t.Helper()
	line := fmt.Sprintf("%s|%s|typed %s → 401", attempts.address, attempts.address, strings.ToLower(attempts.email))
	attempts.suite.check(t, "… "+name+": braucht genau einen Platz, in der Reihe der Adresse", line, allLinesUntilAnswer(t, func() response { return attempts.send(t) }))
	attempts.suite.check(t, "… "+name+": unter Volllast 503", "503|1", whileBusy(func() response { return attempts.send(t) }))
}

// testLoginAnswerTime prüft an einer zweiten App mit der echten Einstellung, dass jede Ablehnung erst zur vollen Sekunde kommt. Schneller wäre
// sie sonst überall: Der Fake antwortet sofort, und der Hash braucht rund eine Viertelsekunde. Die Einzelheiten prüfen die Unit-Tests.
func (s *suite) testLoginAnswerTime(t *testing.T, kinds []loginKind) {
	appConfig := s.appConfig
	appConfig.LoginAnswerStepOverride = nil
	onSecondApp, _ := s.startSecondApp(t, appConfig)
	var logins sync.WaitGroup
	for number, kind := range kinds {
		logins.Go(func() {
			started := time.Now()
			answer := onSecondApp(s.newClient(t)).postWithHeader(t, "/login", formValues("email", kind.email, "password", "falsch1234"),
				"X-Forwarded-For", fmt.Sprintf("198.18.31.%d", number+1))
			s.check(t, "Antwort erst nach einer vollen Sekunde, "+kind.name, "401|true", answer.code()+"|"+fmt.Sprint(time.Since(started) >= time.Second))
		})
	}
	logins.Wait()
}

// testRefusedDespiteKeycloak prüft Anmeldungen, zu denen Keycloak ja sagt und Respawn trotzdem nein. Auch sie sehen aus wie ein falsches
// Passwort, sonst wüsste man, dass es in Keycloak stimmt.
func (s *suite) testRefusedDespiteKeycloak(t *testing.T, fake *keycloaktest.Server, teamRoleID string, attemptsOf func(email, password string) *loginAttempts) {
	const password = "passwort123"
	address := func(name string) string { return "kc-gleich-ja-" + name + "@example.org" }
	fake.AddUser(keycloaktest.User{Email: address("unbestaetigt"), Password: password, IsEnabled: true})
	// Der Benutzername bleibt nach einer Änderung die alte Adresse, und Keycloak nimmt sie weiter an
	fake.AddUser(keycloaktest.User{Username: address("alt"), Email: address("neu"), Password: password, IsEnabled: true, IsEmailVerified: true})
	fake.AddUser(keycloaktest.User{Email: address("fremdesid"), Password: password, IsEnabled: true, IsEmailVerified: true})
	fake.AddUser(keycloaktest.User{Email: address("kaehnlich"), Password: password, IsEnabled: true, IsEmailVerified: true})
	fake.AddUser(keycloaktest.User{Email: address("dazwischen"), Password: password, IsEnabled: true, IsEmailVerified: true})
	for _, name := range []string{"fremdesid", "kaehnlich", "dazwischen"} {
		s.registerPlayer(t, "KcGleich-ja-"+name, address(name))
		s.giveRole(t, address(name), teamRoleID)
		s.exec(t, "UPDATE users SET password_hash = NULL WHERE email = $1", address(name))
	}
	s.exec(t, "UPDATE users SET keycloak_subject = 'ein-anderes-konto' WHERE email = $1", address("fremdesid"))
	s.exec(t, "UPDATE users SET email = $2 WHERE email = $1", address("kaehnlich"), strings.Replace(address("kaehnlich"), "-k", "-\u212a", 1))

	check := func(name, email string) {
		attempts := attemptsOf(email, password)
		s.check(t, "Keycloak sagt ja, Respawn nein, "+name+": wie falsches Passwort", "401|1", codeAndMessage(attempts.send(t), wrongLoginText))
		attempts.checkTakesPlace(t, name)
	}
	check("Adresse dort unbestätigt", address("unbestaetigt"))
	check("Benutzername ist die alte Adresse", address("alt"))
	check("mit einem anderen Keycloak-Konto verknüpft", address("fremdesid"))
	check("nur ähnliche Adresse", address("kaehnlich"))

	linkedID := int64(mustAtoi(t, s.queryText(t, "SELECT id FROM users WHERE email = $1", address("dazwischen"))))
	s.check(t, "Keycloak sagt ja, inzwischen anders verknüpft: unter Volllast 503", "503|1",
		s.duringChange(t, "UPDATE users SET keycloak_subject = 'inzwischen-anders' WHERE id = $1", linkedID, lockSide{"Login", func(context.Context) string {
			return whileBusy(func() response { return attemptsOf(address("dazwischen"), password).send(t) })
		}}))

	saveSettings := func(options ...string) {
		form := withValues(formValues("issuer_url", s.queryText(t, "SELECT issuer_url FROM keycloak_settings"), "client_id", "respawn", "is_enabled", "on"), options...)
		s.check(t, "Keycloak-Einstellungen speichern", "/admin/settings/keycloak", s.adminClient.postHTMX(t, "/admin/settings/keycloak", form).header("HX-Redirect"))
	}
	saveSettings()
	defer saveSettings("allows_new_users", "on")
	fake.AddUser(keycloaktest.User{Email: address("neuling"), Password: password, IsEnabled: true, IsEmailVerified: true})
	check("neue Nutzer nicht erlaubt", address("neuling"))
}

// testAbortedLoginsCount prüft, dass ein Fehlversuch auch zählt, wenn der Browser abbricht, während Keycloak gefragt wird. Bei Konten, die nur
// hier geprüft werden, rechnet der Server zu Ende. Zählte der Abbruch bei den anderen nicht, läse nach fünf nur ein echtes Konto „zu viele
// Fehlversuche“, und bei Adressen ohne Konto griffe keine Grenze.
func (s *suite) testAbortedLoginsCount(t *testing.T, kinds []loginKind, attemptsOf func(email, password string) *loginAttempts) {
	for _, kind := range kinds {
		if !kind.asksKeycloak {
			continue
		}
		attempts := attemptsOf(kind.email, "falsch1234")
		for range allowedFailures {
			s.check(t, "Abbruch, während Keycloak gefragt wird, "+kind.name+": Keycloak bekommt die Frage", "abgebrochen 401|1", attempts.abort(t, nil))
		}
		s.check(t, "… alle fünf zählen, der sechste Versuch ist gesperrt", "429|1", codeAndMessage(attempts.send(t), "Zu viele Fehlversuche"))

		// Belegt jemand die Plätze erst, wenn Keycloak schon gefragt ist, darf auch das keinen Versuch ersparen
		attempts = attemptsOf(kind.email, "falsch1234")
		for range allowedFailures {
			s.check(t, "… ebenso ohne freien Platz fürs Hashen", "abgebrochen 401|1", attempts.abortWithoutPlace(t))
		}
		s.check(t, "… alle fünf zählen, der sechste Versuch ist gesperrt", "429|1", codeAndMessage(attempts.send(t), "Zu viele Fehlversuche"))
	}
}

// testAbortedWhileConnecting prüft den Abbruch, noch bevor Keycloak gefragt wird: Nach dem Start baut erst die erste Anmeldung die Verbindung
// auf. Jede Art von Konto bekommt deshalb eine eigene frische App. Auch dieser Versuch zählt, mit vier weiteren ist die Grenze erreicht.
func (s *suite) testAbortedWhileConnecting(t *testing.T, kinds []loginKind, attemptsOf func(email, password string) *loginAttempts) {
	for _, kind := range kinds {
		if !kind.asksKeycloak {
			continue
		}
		attempts := attemptsOf(kind.email, "falsch1234")
		onFreshApp, _ := s.startSecondApp(t, s.appConfig)
		attempts.suite = onFreshApp(s.anonymous).suite
		s.check(t, "Abbruch beim Verbinden mit Keycloak, "+kind.name+": Die Frage geht trotzdem hinaus", "abgebrochen 401|1",
			attempts.abortAt(t, "GET", "/.well-known/openid-configuration", nil))
		var codes []string
		for range allowedFailures {
			codes = append(codes, attempts.send(t).code())
		}
		s.check(t, "… und zählt", "401 401 401 401 429", strings.Join(codes, " "))
	}
}

// testAbortedWithoutAnswer prüft dasselbe, während Keycloak ausfällt oder die Eingabe nicht annimmt: Auch dann zählt jeder Abbruch, sobald
// Keycloak gefragt ist, ob danach die lokale Kopie geprüft wird oder niemand das Konto kennt.
func (s *suite) testAbortedWithoutAnswer(t *testing.T, fake *keycloaktest.Server, attemptsOf func(email, password string) *loginAttempts) {
	defer fake.AnswerTokenRequests(nil)
	for _, status := range []int{http.StatusBadGateway, http.StatusRequestEntityTooLarge} {
		fake.AnswerTokenRequests(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "proxy", status) })
		for name, email := range map[string]string{"unbekannte Adresse": "kc-gleich-niemand@example.org", "Team mit lokaler Kopie": "kc-gleich-kopie@example.org"} {
			attempts := attemptsOf(email, "falsch1234")
			for range allowedFailures {
				s.check(t, fmt.Sprintf("Keycloak antwortet %d, Abbruch ohne freien Platz, %s: Die Frage ging hinaus", status, name), "abgebrochen 401|1",
					attempts.abortWithoutPlace(t))
			}
			s.check(t, "… alle fünf zählen", "429|1", codeAndMessage(attempts.send(t), "Zu viele Fehlversuche"))
		}
	}
}

// testAbortedRightPassword ist die Gegenprobe: Wer mit dem richtigen Passwort abbricht, etwa mit einem Doppelklick, sammelt keine
// Fehlversuche, und im Log steht kein Fehler.
func (s *suite) testAbortedRightPassword(t *testing.T, fake *keycloaktest.Server, teamRoleID string, attemptsOf func(email, password string) *loginAttempts) {
	const linkedEmail, unmovedEmail, unlinkedEmail = "kc-gleich-verknuepft@example.org", "kc-gleich-ohnekeycloak@example.org", "kc-gleich-teamlokal@example.org"
	countFailedRequests := func() int { return strings.Count(appLog.String(), "request failed") }
	before := countFailedRequests()

	attempts := attemptsOf(linkedEmail, "passwort123")
	for range allowedFailures + 1 {
		s.check(t, "Abbruch mit richtigem Passwort: nur abgebrochen", "abgebrochen 503|1", attempts.abort(t, nil))
	}
	s.check(t, "… und zählt nicht", "303", attempts.send(t).code())

	// Das Passwort steht noch hier und fehlt in Keycloak: Erst die Prüfung hier sagt nach dem Nein von dort, dass es stimmt
	s.registerPlayer(t, "KcGleich-ohnekeycloak", unmovedEmail)
	s.giveRole(t, unmovedEmail, teamRoleID)
	subject := fake.AddUser(keycloaktest.User{Email: unmovedEmail, IsEnabled: true, IsEmailVerified: true})
	s.exec(t, "UPDATE users SET keycloak_subject = $2 WHERE email = $1", unmovedEmail, subject)
	attempts = attemptsOf(unmovedEmail, "passwort123")
	for range allowedFailures + 1 {
		s.check(t, "… Passwort noch nicht in Keycloak: nur abgebrochen", "abgebrochen 503|1", attempts.abort(t, nil))
	}
	s.check(t, "… und zählt nicht", "303", attempts.send(t).code())

	// Der Umzug nach Keycloak läuft auch nach einem Abbruch zu Ende, nur die Sitzung entsteht nicht mehr
	attempts = attemptsOf(unlinkedEmail, "passwort123")
	s.check(t, "Abbruch beim Umzug nach Keycloak: nur abgebrochen", "abgebrochen 503|0", attempts.abortAt(t, "POST", "/users", nil))
	s.check(t, "… das Konto ist umgezogen, und die Anmeldung gelingt", "false|false 303", s.keycloakAccess(t, unlinkedEmail)+" "+attempts.send(t).code())
	s.check(t, "… und kein „request failed“ im Log", fmt.Sprint(before), fmt.Sprint(countFailedRequests()))
}
