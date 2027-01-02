//go:build e2e

package e2e

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"respawn/internal/auth"
	"respawn/internal/keycloak/keycloaktest"
)

// Ein geprüftes Passwort gilt nur, solange es das Passwort des Kontos ist: Zwischen der Prüfung und dem Speichern liegen
// unter Volllast bis zu 15 Sekunden. Wechselt es in dieser Zeit, ist die Anfrage so viel wert wie eine mit falschem Passwort.
// Sonst bekäme jemand mit dem alten Passwort eine Sitzung, nachdem der Wechsel alle beendet hat.

// passwordProofAccounts sind die Konten eines dieser Tests. Aus den Vorlagen kommen fertige Hashes: Ein UPDATE neben der App
// her braucht einen echten.
type passwordProofAccounts struct {
	suite *suite
	id    int64
	email string
	// replacePassword setzt den Hash des Passworts neuespw123 und beendet alle Sitzungen, wie jeder Wechsel. sameWithNewSalt
	// setzt noch einmal passwort123 mit anderem Salt, wie eine andere Anmeldung, die die lokale Kopie auffrischt.
	replacePassword, sameWithNewSalt string
}

// newPasswordProofAccounts legt das Konto email mit dem Passwort passwort123 und die beiden Vorlagen an; create legt eines an.
func (s *suite) newPasswordProofAccounts(t *testing.T, nickname, email string, create func(nickname, email string)) *passwordProofAccounts {
	t.Helper()
	const newPasswordEmail, sameEmail = "nachweis-vorlage-neu@example.org", "nachweis-vorlage-gleich@example.org"
	create(nickname, email)
	s.anonymous.register(t, withValues(profileForm("NachweisVorlageNeu", newPasswordEmail), "password", "neuespw123", "password_confirm", "neuespw123"))
	s.registerPlayer(t, "NachweisVorlageGleich", sameEmail)
	hashOf := func(templateEmail string) string {
		return "(SELECT password_hash FROM users WHERE email = '" + templateEmail + "')"
	}
	return &passwordProofAccounts{suite: s, email: email, id: s.lockID(t, "SELECT id FROM users WHERE email = $1", email),
		replacePassword: "WITH ended AS (DELETE FROM sessions WHERE user_id = $1) UPDATE users SET password_hash = " + hashOf(newPasswordEmail) + " WHERE id = $1",
		sameWithNewSalt: "UPDATE users SET password_hash = " + hashOf(sameEmail) + " WHERE id = $1"}
}

// remove löscht das Konto und die Vorlagen.
func (accounts *passwordProofAccounts) remove(t *testing.T) {
	t.Helper()
	accounts.suite.exec(t, "DELETE FROM users WHERE id = $1 OR email LIKE 'nachweis-vorlage-%'", accounts.id)
}

// sessionCount liefert die Zahl der Sitzungen des Kontos.
func (accounts *passwordProofAccounts) sessionCount(t *testing.T) string {
	t.Helper()
	return accounts.suite.queryText(t, "SELECT count(*) FROM sessions WHERE user_id = $1", accounts.id)
}

// storedPassword sagt, wessen Hash das Konto hat: „neu“, „gleich“ (anderes Salt), „keins“ oder „anderes“.
func (accounts *passwordProofAccounts) storedPassword(t *testing.T) string {
	t.Helper()
	return accounts.suite.queryText(t, `SELECT CASE account.password_hash WHEN replaced.password_hash THEN 'neu' WHEN same.password_hash THEN 'gleich'
			ELSE CASE WHEN account.password_hash IS NULL THEN 'keins' ELSE 'anderes' END END
		FROM users account, users replaced, users same
		WHERE account.id = $1 AND replaced.email = 'nachweis-vorlage-neu@example.org' AND same.email = 'nachweis-vorlage-gleich@example.org'`, accounts.id)
}

// login meldet das Konto von clientAddress an; answer bekommt die Antwort. Eine eigene Adresse je Test hält die Fehlversuche getrennt.
func (accounts *passwordProofAccounts) login(t *testing.T, clientAddress, password string, answer *response) lockSide {
	return lockSide{"Anmelden", func(context.Context) string {
		*answer = accounts.suite.newClient(t).postWithHeader(t, "/login", formValues("email", accounts.email, "password", password),
			"X-Forwarded-For", clientAddress)
		return answer.code()
	}}
}

const (
	loginRefusedMessage         = wrongLoginText
	currentPasswordWrongMessage = "Das aktuelle Passwort ist falsch."
)

// testReplacedPassword prüft lokale Konten: Anmelden, „Passwort ändern“ und „E-Mail ändern“, während jemand das Passwort
// ersetzt oder das Konto sperrt.
func (s *suite) testReplacedPassword(t *testing.T) {
	accounts := s.newPasswordProofAccounts(t, "Nachweis", "nachweis@example.org", func(nickname, email string) { s.registerPlayer(t, nickname, email) })
	defer accounts.remove(t)
	const clientAddress, otherAddress, password = "203.0.113.71", "203.0.113.72", "passwort123"
	var answer, wrong response

	// ---------- Anmelden ----------
	s.check(t, "Login, während ein anderer das Konto mit demselben Passwort und neuem Salt auffrischt", "303|1",
		s.duringChange(t, accounts.sameWithNewSalt, accounts.id, accounts.login(t, clientAddress, password, &answer))+"|"+
			boolText(accounts.sessionCount(t) != "0"))
	s.check(t, "Login mit altem Passwort, während es jemand ersetzt: abgelehnt, keine Sitzung", "401|1|0",
		s.duringChange(t, accounts.replacePassword, accounts.id, accounts.login(t, clientAddress, password, &answer))+"|"+
			has(answer.Body, loginRefusedMessage)+"|"+accounts.sessionCount(t))
	attempt := accounts.login(t, clientAddress, "falsch1234", &wrong)
	attempt.run(context.Background())
	s.check(t, "… Antwort wie bei falschem Passwort", "401|true", wrong.code()+"|"+strconv.FormatBool(wrong.Body == answer.Body))
	for range 3 {
		attempt.run(context.Background())
	}
	accounts.login(t, clientAddress, "neuespw123", &answer).run(context.Background())
	s.check(t, "… zählt wie einer: nach vier weiteren falschen ist gesperrt", "401|429", wrong.code()+"|"+answer.code())
	accounts.login(t, otherAddress, "neuespw123", &answer).run(context.Background())
	s.check(t, "… von anderswo geht das neue Passwort", "303|neu", answer.code()+"|"+accounts.storedPassword(t))
	s.check(t, "Login, während jemand das Konto sperrt: gesperrt, keine Sitzung", "401|1|0",
		s.duringChange(t, "WITH ended AS (DELETE FROM sessions WHERE user_id = $1) UPDATE users SET is_active = false WHERE id = $1", accounts.id,
			accounts.login(t, otherAddress, "neuespw123", &answer))+"|"+has(answer.Body, "gesperrt")+"|"+accounts.sessionCount(t))
	s.exec(t, "UPDATE users SET is_active = true WHERE id = $1", accounts.id)

	// ---------- Mein Konto ----------
	for _, change := range []struct {
		name, path string
		newValues  []string
	}{
		{"Eigenes Passwort ändern", "/account/password", []string{"password", "drittespw123", "password_confirm", "drittespw123"}},
		{"Eigene Adresse ändern", "/account/email", []string{"email", "nachweis-anders@example.org", "email_confirm", "nachweis-anders@example.org"}},
	} {
		s.exec(t, accounts.sameWithNewSalt, accounts.id)
		player := s.loginPlayer(t, accounts.email)
		form := withValues(formValues("current_password", password), change.newValues...)
		s.check(t, change.name+" mit altem Passwort, während es jemand ersetzt: abgelehnt, nichts geändert", "422|1|neu|"+accounts.email,
			s.duringChange(t, strings.Replace(accounts.replacePassword, "DELETE FROM sessions WHERE user_id = $1", "SELECT 1", 1), accounts.id,
				lockSide{change.name, func(context.Context) string {
					answer = player.post(t, change.path, form)
					return answer.code()
				}})+"|"+has(answer.Body, currentPasswordWrongMessage)+"|"+accounts.storedPassword(t)+"|"+
				s.queryText(t, "SELECT email FROM users WHERE id = $1", accounts.id))
	}
}

// testReplacedKeycloakPassword prüft dasselbe für verknüpfte Konten mit lokaler Kopie und für zwei Logins, von denen einer
// das Konto nach Keycloak umzieht. Keycloak hat das alte Passwort dann schon bestätigt, deshalb wechselt es im Fake erst, wenn die Anfrage wartet.
func (s *suite) testReplacedKeycloakPassword(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	s.saveKeycloakSettings(t, fake, true, true)
	defer s.saveKeycloakSettings(t, fake, true, false)
	const clientAddress, password = "203.0.113.73", "passwort123"
	accounts := s.newPasswordProofAccounts(t, "KcNachweis", "kc-nachweis@example.org", func(nickname, email string) {
		s.check(t, "Vorbereitung: "+email, "303", s.adminClient.post(t, "/admin/users",
			withValues(profileForm(nickname, email), "password", password, "is_active", "on", "roles", teamRoleID)).code())
	})
	defer accounts.remove(t)
	subject := s.queryText(t, "SELECT keycloak_subject FROM users WHERE id = $1", accounts.id)
	inKeycloak := func() string {
		user, _ := fake.User(subject)
		return user.Email + "|" + user.Password
	}
	var answer response

	// ---------- Verknüpft mit Kopie ----------
	s.exec(t, "UPDATE users SET password_hash = NULL WHERE id = $1", accounts.id)
	s.check(t, "Verknüpft ohne Kopie: vier gleichzeitige Logins legen sie an und gelten alle", strings.Repeat("303 ", 4)+"|anderes",
		s.logInTogether(t, accounts.email, password, 4)+"|"+accounts.storedPassword(t))
	hashBefore := s.queryText(t, "SELECT password_hash FROM users WHERE id = $1", accounts.id)
	accounts.login(t, clientAddress, password, &answer).run(context.Background())
	s.check(t, "Verknüpft mit passender Kopie: Login schreibt sie nicht neu", "303|true", answer.code()+"|"+
		strconv.FormatBool(hashBefore == s.queryText(t, "SELECT password_hash FROM users WHERE id = $1", accounts.id)))
	s.check(t, "Verknüpft: Login mit altem Passwort, während es jemand ersetzt: abgelehnt, keine Sitzung, Kopie bleibt", "401|1|0|neu",
		s.duringChangeAnd(t, accounts.replacePassword, accounts.id, func() { fake.SetPassword(subject, "neuespw123") },
			accounts.login(t, clientAddress, password, &answer))+"|"+has(answer.Body, loginRefusedMessage)+"|"+accounts.sessionCount(t)+"|"+accounts.storedPassword(t))
	fake.SetPassword(subject, password)
	s.exec(t, accounts.sameWithNewSalt, accounts.id)
	member := s.loginPlayer(t, accounts.email)
	const newEmail = "kc-nachweis-anders@example.org"
	s.check(t, "Verknüpft: eigene Adresse mit altem Passwort, während es jemand ersetzt: abgelehnt, auch in Keycloak die alte",
		"422|1|"+accounts.email+"|"+accounts.email+"|neuespw123",
		s.duringChangeAnd(t, strings.Replace(accounts.replacePassword, "DELETE FROM sessions WHERE user_id = $1", "SELECT 1", 1), accounts.id,
			func() { fake.SetPassword(subject, "neuespw123") }, lockSide{"Eigene Adresse ändern", func(context.Context) string {
				answer = member.post(t, "/account/email", formValues("current_password", password, "email", newEmail, "email_confirm", newEmail))
				return answer.code()
			}})+"|"+has(answer.Body, wrongPasswordOrCodeText)+"|"+s.queryText(t, "SELECT email FROM users WHERE id = $1", accounts.id)+"|"+inKeycloak())

	// ---------- Umzug nach Keycloak (mehr dazu in keycloak_move_test.go) ----------
	s.saveKeycloakSettings(t, fake, true, false)
	// Zwei gleichzeitige Anmeldungen: Eine zieht das Konto um und löscht den lokalen Hash, die andere hat ihn schon geprüft
	const bothEmail = "kc-nachweis-beide@example.org"
	s.registerPlayer(t, "KcNachweisBeide", bothEmail)
	s.giveRole(t, bothEmail, teamRoleID)
	both := *accounts
	both.email, both.id = bothEmail, s.lockID(t, "SELECT id FROM users WHERE email = $1", bothEmail)
	bothSubject := fake.AddUser(keycloaktest.User{Email: bothEmail, Password: password, IsEnabled: true, IsEmailVerified: true})
	s.check(t, "Login, während ein anderer Login das Konto nach Keycloak umzieht: beide gelten", "303|false|false",
		s.duringChange(t, "UPDATE users SET password_hash = NULL, keycloak_subject = '"+bothSubject+"' WHERE id = $1", both.id,
			both.login(t, clientAddress, password, &answer))+"|"+s.keycloakAccess(t, bothEmail))
	s.exec(t, "DELETE FROM users WHERE id = $1", both.id)
}

// logInTogether meldet ein Konto count-mal gleichzeitig an und liefert die Statuscodes, jeweils mit einem Leerzeichen dahinter.
func (s *suite) logInTogether(t *testing.T, email, password string, count int) string {
	t.Helper()
	codes := make([]string, count)
	var running sync.WaitGroup
	for number := range count {
		running.Go(func() {
			codes[number] = s.newClient(t).post(t, "/login", formValues("email", email, "password", password)).code() + " "
		})
	}
	running.Wait()
	return strings.Join(codes, "")
}

// testAbortedKeycloakPasswordChange bricht die Anfrage ab, während Keycloak das neue Passwort annimmt: Es gilt dann schon, also
// müssen auch die lokale Kopie und die anderen Sitzungen folgen. Sonst öffnete das alte Passwort bei einem Ausfall von Keycloak noch das Konto.
func (s *suite) testAbortedKeycloakPasswordChange(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	s.saveKeycloakSettings(t, fake, true, true)
	defer s.saveKeycloakSettings(t, fake, true, false)
	const email, password = "kc-abbruch@example.org", "passwort123"
	s.check(t, "Vorbereitung: "+email, "303", s.adminClient.post(t, "/admin/users",
		withValues(profileForm("KcAbbruch", email), "password", password, "is_active", "on", "roles", teamRoleID)).code())
	userID := s.lockID(t, "SELECT id FROM users WHERE email = $1", email)
	defer s.exec(t, "DELETE FROM users WHERE id = $1", userID)
	member := s.loginPlayer(t, email)
	s.loginPlayer(t, email) // ein zweites Gerät
	s.check(t, "Vor dem Wechsel: zwei Sitzungen", "2", s.queryText(t, "SELECT count(*) FROM sessions WHERE user_id = $1", userID))
	hashBefore := s.queryText(t, "SELECT password_hash FROM users WHERE id = $1", userID)

	// Ohne Netz an die App: So ist der Context der Anfrage mit abort() sofort beendet (wie in testDiscordLinkRaces)
	requestContext, abort := context.WithCancel(context.Background())
	defer abort()
	form := formValues("current_password", password, "password", "neuespw123", "password_confirm", "neuespw123")
	request := httptest.NewRequestWithContext(requestContext, http.MethodPost, s.baseURL+"/account/password", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, cookie := range member.httpClient.Jar.Cookies(request.URL) {
		request.AddCookie(cookie)
	}
	fake.BeforePasswordReset(abort)
	s.application.Handler.ServeHTTP(httptest.NewRecorder(), request)
	fake.BeforePasswordReset(nil)

	keycloakUser, _ := fake.User(s.queryText(t, "SELECT keycloak_subject FROM users WHERE id = $1", userID))
	s.check(t, "Browser bricht beim Passwortwechsel ab: neu in Keycloak, Kopie neu, nur die eigene Sitzung bleibt", "neuespw123|1|true",
		keycloakUser.Password+"|"+s.queryText(t, `SELECT (SELECT count(*) FROM sessions WHERE user_id = $1) || '|' || (password_hash <> $2)::text
			FROM users WHERE id = $1`, userID, hashBefore))
}

// testAbortedOwnPassword bricht „Mein Konto“ ab, während Respawn Keycloak nach dem aktuellen Passwort fragt. Ein Abbruch ist kein Ausfall:
// Sonst entschiede die lokale Kopie, und die kennt nach einem Wechsel direkt in Keycloak noch das alte Passwort. Den Status liest niemand
// mehr, deshalb zählen hier die Fragen an Keycloak, der Stand danach auf beiden Seiten und die Fehlversuche.
func (s *suite) testAbortedOwnPassword(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	const email, otherEmail, oldPassword, newPassword = "kc-aufgelegt@example.org", "kc-aufgelegt-neu@example.org", "passwort123", "neues12345"
	interruption, end := s.interruptKeycloak(t, fake, true)
	defer end()
	s.check(t, "Vorbereitung: "+email, "303", s.adminClient.post(t, "/admin/users",
		withValues(profileForm("KcAufgelegt", email), "password", oldPassword, "is_active", "on", "roles", teamRoleID)).code())
	defer s.exec(t, "DELETE FROM users WHERE nickname = 'KcAufgelegt'")
	member := s.loginPlayer(t, email)
	subject := s.queryText(t, "SELECT keycloak_subject FROM users WHERE email = $1 AND password_hash IS NOT NULL", email)
	fake.SetPassword(subject, newPassword)
	stored := func() string {
		user, _ := fake.User(subject)
		return user.Password + "|" + user.Email + "|" + s.queryText(t, "SELECT email || '|' || password_hash FROM users WHERE nickname = 'KcAufgelegt'")
	}
	before := stored()

	forms := map[string]func(password string) url.Values{
		"/account/password": func(password string) url.Values {
			return formValues("current_password", password, "password", "ganzanders1", "password_confirm", "ganzanders1")
		},
		"/account/email": func(password string) url.Values {
			return formValues("current_password", password, "email", otherEmail, "email_confirm", otherEmail)
		},
	}
	// abortAt schickt das Formular wie der Browser mit HTMX an die App von on und legt auf, sobald Keycloak die Anfrage …pathSuffix bekommt. Liefert, wie oft Keycloak
	// ein Passwort geprüft hat: „|1“
	abortAt := func(on *suite, method, pathSuffix, path, password string, isWithoutPlace bool) string {
		release := func() {}
		defer func() { release() }()
		return interruption.checksDuring(func() string {
			on.abortRequestFrom(member, nextRegistrationAddress(), path, forms[path](password), func(abort func()) {
				interruption.set(method, pathSuffix, false, func() {
					if isWithoutPlace {
						release = auth.HoldPasswordChecks()
					}
					abort()
				})
			}, "HX-Request", "true")
			return ""
		})
	}
	startFreshApp := func() *suite {
		onFreshApp, _ := s.startSecondApp(t, s.appConfig)
		return onFreshApp(member).suite
	}
	// countFailures versucht es normal weiter: Von fünf erlaubten Fehlversuchen sind schon used verbraucht
	countFailures := func(on *suite, used int) {
		t.Helper()
		var codes, want []string
		for number := used; number <= allowedFailures; number++ {
			codes = append(codes, (&client{suite: on, httpClient: member.httpClient}).post(t, "/account/password", forms["/account/password"]("falsch1234")).code())
			want = append(want, map[bool]string{true: "422", false: "429"}[number < allowedFailures])
		}
		s.check(t, "… Fehlversuche bisher: "+strconv.Itoa(used), strings.Join(want, " "), strings.Join(codes, " "))
	}

	// ---------- Das alte Passwort, das die Kopie noch kennt: nichts ändert sich ----------
	for path := range forms {
		s.check(t, "Aufgelegt mit altem Passwort, "+path+": Keycloak antwortet trotzdem", "|1", abortAt(s, "POST", "/token", path, oldPassword, false))
		// Nach dem Start baut erst die erste Frage die Verbindung zu Keycloak auf
		s.check(t, "… ebenso schon beim Verbinden mit Keycloak", "|1",
			abortAt(startFreshApp(), "GET", "/.well-known/openid-configuration", path, oldPassword, false))
	}
	s.check(t, "… auf beiden Seiten nichts geändert", before, stored())

	// ---------- Das richtige: Wer auflegt und noch einmal absendet, soll nicht „falsch“ lesen ----------
	for path := range forms {
		s.check(t, "Aufgelegt mit richtigem Passwort, "+path, "|1", abortAt(s, "POST", "/token", path, newPassword, false))
	}
	s.check(t, "… auf beiden Seiten nichts geändert", before, stored())

	// ---------- Ein falsches Passwort zählt, auch ohne freien Platz fürs Hashen ----------
	for path := range forms {
		s.check(t, "Aufgelegt mit falschem Passwort, "+path, "|1", abortAt(s, "POST", "/token", path, "falsch1234", false))
		s.check(t, "… ebenso ohne freien Platz", "|1", abortAt(s, "POST", "/token", path, "falsch1234", true))
	}
	countFailures(s, 4)

	// Ist Keycloak wirklich ausgefallen, entscheidet die Kopie, und auch dann zählt es
	fake.AnswerTokenRequests(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "proxy", http.StatusBadGateway) })
	defer fake.AnswerTokenRequests(nil)
	duringOutage := startFreshApp()
	s.check(t, "Aufgelegt bei einem Ausfall, falsches Passwort ohne freien Platz", "|1",
		abortAt(duringOutage, "POST", "/token", "/account/password", "falsch1234", true))
	countFailures(duringOutage, 1)
	s.check(t, "… auf beiden Seiten nichts geändert", before, stored())
}
