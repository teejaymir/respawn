//go:build e2e

package e2e

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"respawn/internal/auth"
)

// Teil des Bereichs „Keycloak“: Anmeldungen und Änderungen, für die kein Platz fürs Hashen frei ist (#306). Keycloak hat das Passwort dann oft schon
// geprüft: Das falsche liest 503, das richtige kommt ohne Platz herein. Zählte das nicht, riete ohne Grenze, wer die Plätze voll hält.

const (
	// allowedBusyAnswers ist, wie oft ein Netz bei einer Adresse 503 liest, bevor es gesperrt ist.
	allowedBusyAnswers = 15
	// tooManyBusyMessage steht danach da, für jede Adresse gleich.
	tooManyBusyMessage = "Hier gab es gerade sehr viele Versuche, während der Server ausgelastet war."
)

// countAnswers führt send count-mal aus und fasst gleiche Antworten hintereinander zusammen: „15× 503|1“.
func countAnswers(count int, send func() string) string {
	var parts []string
	previous, repeated := "", 0
	for range count {
		answer := send()
		if repeated > 0 && answer != previous {
			parts = append(parts, fmt.Sprintf("%d× %s", repeated, previous))
			repeated = 0
		}
		previous, repeated = answer, repeated+1
	}
	return strings.Join(append(parts, fmt.Sprintf("%d× %s", repeated, previous)), ", ")
}

// whileOccupied führt action aus, während alle Plätze fürs Hashen belegt sind.
func whileOccupied(action func() string) string {
	release := auth.OccupyPasswordChecks(20 * time.Millisecond)
	defer release()
	return action()
}

// sendBusy meldet sich count-mal an, während kein Platz frei ist, und liefert die Antworten und wie oft Keycloak dabei ein Passwort geprüft hat:
// „15× 503|1|15“.
func (attempts *loginAttempts) sendBusy(t *testing.T, count int, message string) string {
	t.Helper()
	return attempts.interruption.checksDuring(func() string {
		return whileOccupied(func() string {
			return countAnswers(count, func() string { return codeAndMessage(attempts.send(t), message) })
		})
	})
}

// block verbraucht alle Versuche ohne Ergebnis.
func (attempts *loginAttempts) block(t *testing.T) {
	t.Helper()
	attempts.suite.check(t, "Vorbereitung: "+attempts.email+" 15-mal ohne Platz", fmt.Sprintf("%d× 503", allowedBusyAnswers), whileOccupied(func() string {
		return countAnswers(allowedBusyAnswers, func() string { return attempts.send(t).code() })
	}))
}

// rightPassword ist das Passwort, mit dem sich diese Art von Konto anmeldet, soweit es eins hat.
func (kind loginKind) rightPassword() string {
	if kind.name == "erster Administrator" {
		return "geheim123"
	}
	return "passwort123"
}

// testBusyLogins prüft die Grenze der Anmeldungen ohne freien Platz.
func (s *suite) testBusyLogins(t *testing.T, kinds []loginKind, attemptsOf func(email, password string) *loginAttempts) {
	s.testBusyLoginsCount(t, kinds, attemptsOf)
	s.testBusyLoginsCleared(t, attemptsOf)
	s.testBusyLoginsOfOthers(t, attemptsOf)
	s.testBusyLoginsShown(t, attemptsOf)
	s.testAbortedWhileWaiting(t, attemptsOf)
	s.testBusyWithoutKeycloak(t, kinds, attemptsOf)
}

// testBusyLoginsCount prüft für jede Art von Konto dieselben 15 Antworten mit 503 und danach dieselbe Sperre. Unterschieden sie sich, sähe man
// daran, wer ein Konto hat und wer zum Team gehört.
func (s *suite) testBusyLoginsCount(t *testing.T, kinds []loginKind, attemptsOf func(email, password string) *loginAttempts) {
	for _, kind := range kinds {
		attempts, askedCount := attemptsOf(kind.email, "falsch1234"), 0
		if kind.asksKeycloak {
			askedCount = allowedBusyAnswers
		}
		s.check(t, "Kein Platz, falsches Passwort, "+kind.name, fmt.Sprintf("%d× 503|1|%d", allowedBusyAnswers, askedCount),
			attempts.sendBusy(t, allowedBusyAnswers, passwordBusyMessage))
		attempts.password = kind.rightPassword()
		s.check(t, "… danach gesperrt, auch das richtige, ohne Frage an Keycloak", "2× 429|1|0", attempts.sendBusy(t, 2, tooManyBusyMessage))
		s.check(t, "… auch wenn wieder Plätze frei sind", "429|1", codeAndMessage(attempts.send(t), tooManyBusyMessage))
	}
}

// testBusyLoginsCleared ist die Gegenprobe: Wer vor der Sperre hineinkommt, fängt von vorn an.
func (s *suite) testBusyLoginsCleared(t *testing.T, attemptsOf func(email, password string) *loginAttempts) {
	for _, email := range []string{"kc-gleich-verknuepft@example.org", "kc-gleich-teilnehmer@example.org"} {
		attempts := attemptsOf(email, "passwort123")
		attempts.password = "falsch1234"
		attempts.sendBusy(t, allowedBusyAnswers-1, "")
		attempts.password = "passwort123"
		s.check(t, "14-mal kein Platz, dann angemeldet: "+email, "303", attempts.send(t).code())
		attempts.password = "falsch1234"
		s.check(t, "… und wieder 15-mal", "15× 503|1, 1× 429|0", whileOccupied(func() string {
			return countAnswers(allowedBusyAnswers+1, func() string { return codeAndMessage(attempts.send(t), passwordBusyMessage) })
		}))
	}
}

// testBusyLoginsOfOthers prüft, wen die Sperre nicht trifft: dieselbe Adresse aus einem anderen Netz, andere Konten und bekannte Geräte.
func (s *suite) testBusyLoginsOfOthers(t *testing.T, attemptsOf func(email, password string) *loginAttempts) {
	const email, password, passed = "kc-gleich-verknuepft@example.org", "passwort123", "303|0"
	knownDevice := s.newClient(t)
	attempts := attemptsOf(email, "falsch1234")
	s.check(t, "Vorbereitung: das Gerät ist bekannt", passed, knownDevice.loginFrom(t, attempts.address, email, password))
	attempts.block(t)
	s.check(t, "Gesperrt ohne freien Platz: neues Gerät", "429", attempts.send(t).code())
	s.check(t, "… bekanntes Gerät kommt hinein", passed, knownDevice.loginFrom(t, attempts.address, email, password))
	s.check(t, "… aus einem anderen Netz auch", passed, s.newClient(t).loginFrom(t, attemptsOf(email, password).address, email, password))
	s.check(t, "… ein anderes Konto auch", passed, s.newClient(t).loginFrom(t, attempts.address, "kc-gleich-teilnehmer@example.org", password))
}

// testBusyLoginsShown prüft die Sperre unter Admin → Sicherheit: eigene Zeile, ein Vorfall, und Aufheben wirkt.
func (s *suite) testBusyLoginsShown(t *testing.T, attemptsOf func(email, password string) *loginAttempts) {
	const limiterWords = "Anmeldung je E-Mail und Netz, Server ausgelastet"
	attempts := attemptsOf("kc-gleich-teilnehmer@example.org", "falsch1234")
	attempts.block(t)
	attempts.password = "passwort123"
	attempts.send(t)
	s.check(t, "Admin → Sicherheit: Zeile mit Adresse, Konto und Anzahl", "1", s.hasBlock(t, s.adminClient, attempts.address, limiterWords,
		attempts.email, "KcGleich-teilnehmer", "15 Versuche ohne Ergebnis"))
	s.check(t, "… genau ein Vorfall", "1|login_busy|"+attempts.email, s.incidentCount(t, "login_blocked", attempts.address)+"|"+
		s.queryText(t, "SELECT detail || '|' || subject FROM security_incidents WHERE kind = 'login_blocked' AND client_network = $1", attempts.address))
	page := s.adminClient.get(t, "/admin/security").Body
	s.check(t, "… die Rückfrage sagt, was dann wieder geht", "1", has(securityRow(page, attempts.address, limiterWords), "Von dort lassen sich dann sofort wieder Passwörter für diese Adresse probieren."))
	s.adminClient.postHTMX(t, s.unblockURL(t, s.adminClient, attempts.address, limiterWords), nil)
	s.check(t, "… aufgehoben: Anmeldung klappt", "0|303", s.hasBlock(t, s.adminClient, attempts.address, limiterWords)+"|"+attempts.send(t).code())
}

// testAbortedWhileWaiting legt auf, während die Anmeldung noch auf einen Platz wartet und niemand das Passwort geprüft hat. Das zählt nicht: Sonst
// sperrte sich aus, wer beim Ansturm die Seite neu lädt.
func (s *suite) testAbortedWhileWaiting(t *testing.T, attemptsOf func(email, password string) *loginAttempts) {
	attempts := attemptsOf("kc-gleich-teilnehmer@example.org", "passwort123")
	for range allowedBusyAnswers + 1 {
		s.abortWhileCheckingFrom(t, s.newClient(t), attempts.address, "/login", attempts.form())
	}
	s.check(t, "16-mal aufgelegt beim Warten: nicht gesperrt", "1× 503|1|0", attempts.sendBusy(t, 1, passwordBusyMessage))
	s.check(t, "… die Anmeldung gelingt", "303", attempts.send(t).code())
}

// testBusyWithoutKeycloak prüft dasselbe mit ausgeschalteter Anbindung. Dann sagt ein 503 nichts über das Passwort, und die Grenze könnte nur
// Leute aussperren.
func (s *suite) testBusyWithoutKeycloak(t *testing.T, kinds []loginKind, attemptsOf func(email, password string) *loginAttempts) {
	settings := formValues("issuer_url", s.queryText(t, "SELECT issuer_url FROM keycloak_settings"), "client_id", "respawn", "allows_new_users", "on")
	save := func(form url.Values) {
		s.check(t, "Keycloak-Einstellungen speichern", "/admin/settings/keycloak", s.adminClient.postHTMX(t, "/admin/settings/keycloak", form).header("HX-Redirect"))
	}
	save(settings)
	defer save(withValues(settings, "is_enabled", "on"))
	for _, kind := range kinds {
		s.check(t, "Keycloak ausgeschaltet, kein Platz: keine Sperre, "+kind.name, "16× 503|1|0", attemptsOf(kind.email, "falsch1234").sendBusy(t, allowedBusyAnswers+1, passwordBusyMessage))
	}
}

// ---------- Mein Konto ----------

// testBusyChanges prüft „Mein Konto“ für ein verknüpftes Konto mit lokaler Kopie. Nach dem Nein von Keycloak braucht nur das falsche aktuelle Passwort
// einen Platz, das richtige nicht: Auch hier zählt deshalb jedes 503, für alle Formulare zusammen.
func (logins *codeLogins) testBusyChanges(t *testing.T, area *secondFactorArea) {
	s := logins.suite
	owner := logins.owner(t, area, codeAccountState{password: codePassword}, true)
	owner.setUp(t)
	// changeAll schickt die drei Formulare mit password und code und liefert „Status|Meldung“ je Formular
	changeAll := func(password, code, message string) string {
		var answers []string
		for _, change := range []struct {
			path string
			form url.Values
		}{
			{"/account/email", emailChangeForm(password, "", logins.address())},
			{newRecoveryCodesPath, formValues("current_password", password, "second_factor_code", code)},
			{removeSecondFactorPath, formValues("current_password", password, "second_factor_code", code)},
		} {
			answers = append(answers, codeAndMessage(owner.browser.post(t, change.path, change.form), message))
		}
		return strings.Join(answers, " ")
	}
	s.check(t, "Mein Konto ohne freien Platz, falsches Passwort: Adresse, Ersatzcodes, Entfernen", "5× 503|1 503|1 503|1|15", logins.interruption.checksDuring(func() string {
		return whileOccupied(func() string {
			return countAnswers(allowedBusyAnswers/3, func() string { return changeAll("falsch1234", owner.wrongCode(), passwordBusyMessage) })
		})
	}))
	before := owner.state(t)
	s.check(t, "… danach gesperrt, auch mit dem richtigen", "429|1 429|1 429|1|0", logins.interruption.checksDuring(func() string {
		return changeAll(codePassword, owner.freshCode(t), tooManyBusyMessage)
	}))
	s.check(t, "… und nichts geändert", before+"|1", owner.state(t)+"|"+s.queryText(t, "SELECT count(*) FROM users WHERE email = $1", owner.email))

	const limiterWords = "Passwortabfrage im Konto, Server ausgelastet"
	s.check(t, "Admin → Sicherheit: Zeile mit Konto und Anzahl, ein Vorfall", "1|1", s.hasBlock(t, s.adminClient, limiterWords, owner.nickname, "15 Versuche ohne Ergebnis")+"|"+
		s.queryText(t, "SELECT count(*) FROM security_incidents WHERE kind = 'account_password_blocked' AND detail = 'account_password_busy' AND user_id = $1", owner.id))
	s.adminClient.postHTMX(t, s.unblockURL(t, s.adminClient, limiterWords, owner.nickname), nil)
	s.check(t, "… aufgehoben: Entfernen geht", "303", owner.browser.post(t, removeSecondFactorPath, owner.changeForm(owner.freshCode(t))).code())

	logins.testBusyPasswordChange(t)
	logins.testBusyLocalChange(t)
}

// testBusyPasswordChange prüft „Passwort ändern“: Das neue Passwort bekommt noch einen Platz, erst das falsche aktuelle keinen mehr.
func (logins *codeLogins) testBusyPasswordChange(t *testing.T) {
	s := logins.suite
	_, subject, member := logins.loggedInWithCopy(t, codeAccountState{password: codePassword})
	changeBusy := func() string {
		release := func() {}
		defer func() { release() }()
		logins.interruption.set("POST", keycloakTokenRoute, false, func() { release = auth.OccupyPasswordChecks(20 * time.Millisecond) })
		return codeAndMessage(member.post(t, "/account/password", passwordChangeForm("falsch1234", "", "neues12345")), passwordBusyMessage)
	}
	// Wer beim Warten auf den ersten Platz auflegt, dessen Passwort hat niemand geprüft: Danach sind es immer noch genau 15
	s.abortWhileChecking(t, member, "/account/password", passwordChangeForm("falsch1234", "", "neues12345"))
	s.check(t, "Passwort ändern, der zweite Platz fehlt", "15× 503|1|15", logins.interruption.checksDuring(func() string { return countAnswers(allowedBusyAnswers, changeBusy) }))
	s.check(t, "… danach gesperrt, auch mit dem richtigen", "429|1", codeAndMessage(member.post(t, "/account/password", passwordChangeForm(codePassword, "", "neues12345")), tooManyBusyMessage))
	user, _ := logins.fake.User(subject)
	s.check(t, "… Passwort unverändert", codePassword, user.Password)
}

// testBusyLocalChange ist die Gegenprobe: Prüft nur Respawn das Passwort, sagt ein 503 nichts darüber und zählt nicht.
func (logins *codeLogins) testBusyLocalChange(t *testing.T) {
	s, email := logins.suite, logins.address()
	s.registerPlayer(t, fmt.Sprintf("KcCode%d", logins.accountCount), email)
	member := s.loginPlayer(t, email)
	change := func() string {
		return codeAndMessage(member.post(t, "/account/password", passwordChangeForm(codePassword, "", "neues12345")), passwordBusyMessage)
	}
	s.check(t, "Nur in Respawn: 16-mal kein Platz, keine Sperre", "16× 503|1", whileOccupied(func() string { return countAnswers(allowedBusyAnswers+1, change) }))
	s.check(t, "… danach geht die Änderung", "303|0", change())
}
