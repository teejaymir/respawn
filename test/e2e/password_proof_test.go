//go:build e2e

package e2e

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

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
	loginRefusedMessage         = "E-Mail-Adresse oder Passwort ist falsch."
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
			}})+"|"+has(answer.Body, currentPasswordWrongMessage)+"|"+s.queryText(t, "SELECT email FROM users WHERE id = $1", accounts.id)+"|"+inKeycloak())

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
