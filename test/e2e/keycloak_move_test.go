//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"respawn/internal/credentials"
	"respawn/internal/keycloak/keycloaktest"
)

// Teil des Bereichs „Keycloak“: der Umzug eines lokalen Team-Mitglieds beim Login, während jemand sein Passwort ersetzt. Das
// getippte Passwort darf erst nach Keycloak, wenn das Konto verknüpft ist. Vorher könnte es niemand mehr zurückholen: Jeder
// Abgleich verknüpft das Keycloak-Konto später, und dann gälte dort das alte Passwort.

// keycloakInterruption steht zwischen der App und dem Fake: Sie führt genau einmal etwas aus, wenn eine bestimmte Anfrage kommt
// (oder ihre Antwort), und lässt sonst alles durch.
type keycloakInterruption struct {
	mutex              sync.Mutex
	method, pathSuffix string
	isAfterAnswer      bool
	losesAnswer        bool
	action             func()
	passwordChecks     int // Anfragen, die ein Passwort prüfen
}

// set führt action bei der nächsten Anfrage method …pathSuffix aus: davor oder, mit isAfterAnswer, zwischen ihr und der Antwort.
func (interruption *keycloakInterruption) set(method, pathSuffix string, isAfterAnswer bool, action func()) {
	interruption.mutex.Lock()
	defer interruption.mutex.Unlock()
	interruption.method, interruption.pathSuffix, interruption.isAfterAnswer, interruption.action = method, pathSuffix, isAfterAnswer, action
	interruption.losesAnswer = false
}

// loseAnswer lässt Keycloak die nächste Anfrage method …pathSuffix ausführen, aber die Verbindung bricht vor der Antwort ab.
func (interruption *keycloakInterruption) loseAnswer(method, pathSuffix string) {
	interruption.set(method, pathSuffix, true, func() {})
	interruption.mutex.Lock()
	defer interruption.mutex.Unlock()
	interruption.losesAnswer = true
}

// abortRequest schickt sender mit einem Formular los, und der Browser bricht ab, sobald Keycloak die Anfrage method …pathSuffix bekommt (oder,
// mit isAfterAnswer, beantwortet hat): ohne Netz an die App, damit der Context der Anfrage sofort endet (wie testAbortedKeycloakPasswordChange).
func (interruption *keycloakInterruption) abortRequest(s *suite, method, pathSuffix string, isAfterAnswer bool, sender *client, path string, form url.Values) {
	s.abortRequestWhen(sender, path, form, func(abort func()) { interruption.set(method, pathSuffix, isAfterAnswer, abort) })
}

// abortRequestWhen ist abortRequest für einen Moment, den arm selbst einrichtet: Der Browser bricht ab, sobald es abort aufruft.
func (s *suite) abortRequestWhen(sender *client, path string, form url.Values, arm func(abort func())) {
	s.abortRequestFrom(sender, nextRegistrationAddress(), path, form, arm)
}

// abortRequestFrom wie abortRequestWhen, aber von der angegebenen Testadresse (für die Tests der Grenzen je Netz). Liefert den Status, den
// die App noch geschrieben hat. header sind weitere Header, je Name und Wert.
func (s *suite) abortRequestFrom(sender *client, address, path string, form url.Values, arm func(abort func()), header ...string) int {
	requestContext, abort := context.WithCancel(context.Background())
	defer abort()
	request := httptest.NewRequestWithContext(requestContext, http.MethodPost, s.baseURL+path, strings.NewReader(form.Encode()))
	request.RemoteAddr = net.JoinHostPort(address, "1234")
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for index := 0; index+1 < len(header); index += 2 {
		request.Header.Set(header[index], header[index+1])
	}
	if sender.httpClient.Jar != nil { // s.anonymous hat keinen
		for _, cookie := range sender.httpClient.Jar.Cookies(request.URL) {
			request.AddCookie(cookie)
		}
	}
	arm(abort)
	recorder := httptest.NewRecorder()
	s.application.Handler.ServeHTTP(recorder, request)
	return recorder.Code
}

// checksDuring liefert das Ergebnis von action und wie oft Keycloak dabei ein Passwort geprüft hat: „401|2“.
func (interruption *keycloakInterruption) checksDuring(action func() string) string {
	read := func() int {
		interruption.mutex.Lock()
		defer interruption.mutex.Unlock()
		return interruption.passwordChecks
	}
	before := read()
	result := action()
	return fmt.Sprintf("%s|%d", result, read()-before)
}

// countPasswordCheck zählt die Anfrage, wenn sie ein Passwort prüft, und lässt ihren Inhalt für den Fake übrig.
func (interruption *keycloakInterruption) countPasswordCheck(r *http.Request) {
	if !strings.HasSuffix(r.URL.Path, "/token") {
		return
	}
	body, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	if strings.Contains(string(body), "grant_type=password") {
		interruption.mutex.Lock()
		interruption.passwordChecks++
		interruption.mutex.Unlock()
	}
}

// run führt die Unterbrechung aus, wenn sie zu dieser Anfrage gehört, und sagt, ob die Antwort verloren geht. Sie ist danach
// verbraucht, auch für Anfragen, die sie selbst auslöst.
func (interruption *keycloakInterruption) run(r *http.Request, isAfterAnswer bool) (isAnswerLost bool) {
	interruption.mutex.Lock()
	var action func()
	if interruption.action != nil && interruption.isAfterAnswer == isAfterAnswer && r.Method == interruption.method && strings.HasSuffix(r.URL.Path, interruption.pathSuffix) {
		action, interruption.action = interruption.action, nil
		isAnswerLost = interruption.losesAnswer
	}
	interruption.mutex.Unlock()
	if action != nil {
		action()
	}
	return isAnswerLost
}

// interruptKeycloak schaltet eine Unterbrechung vor den Fake; end stellt die direkte Verbindung wieder her (ohne lokale Kopien).
func (s *suite) interruptKeycloak(t *testing.T, fake *keycloaktest.Server, keepsLocalPasswords bool) (interruption *keycloakInterruption, end func()) {
	t.Helper()
	if keepsLocalPasswords {
		return s.interruptKeycloakWith(t, fake, "keeps_local_passwords", "on")
	}
	return s.interruptKeycloakWith(t, fake)
}

// interruptKeycloakWith ist interruptKeycloak mit weiteren Feldern des Formulars; end schaltet auch sie wieder aus.
func (s *suite) interruptKeycloakWith(t *testing.T, fake *keycloaktest.Server, fields ...string) (interruption *keycloakInterruption, end func()) {
	t.Helper()
	fakeURL, err := url.Parse(strings.TrimSuffix(fake.IssuerURL(), "/realms/"+keycloaktest.RealmName))
	if err != nil {
		t.Fatal(err)
	}
	interruption = &keycloakInterruption{}
	proxy := httputil.NewSingleHostReverseProxy(fakeURL)
	proxy.ModifyResponse = func(answer *http.Response) error {
		if interruption.run(answer.Request, true) {
			panic(http.ErrAbortHandler)
		}
		return nil
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		interruption.countPasswordCheck(r)
		interruption.run(r, false)
		proxy.ServeHTTP(w, r)
	}))
	issuerURL := server.URL + "/realms/" + keycloaktest.RealmName
	fake.SetAdvertisedIssuer(issuerURL)
	form := withValues(formValues("issuer_url", issuerURL, "client_id", "respawn", "client_secret", "geheim", "allows_new_users", "on", "is_enabled", "on"), fields...)
	s.check(t, "Keycloak-Einstellungen mit Unterbrechung speichern", "/admin/settings/keycloak",
		s.adminClient.postHTMX(t, "/admin/settings/keycloak", form).header("HX-Redirect"))
	return interruption, func() {
		fake.SetAdvertisedIssuer("")
		s.saveKeycloakSettings(t, fake, true, false)
		server.Close()
	}
}

// movingMember ist ein lokales Team-Mitglied mit dem Passwort passwort123, das beim nächsten Login umzieht.
type movingMember struct {
	suite                       *suite
	fake                        *keycloaktest.Server
	id                          int64
	nickname, email, teamRoleID string
}

// newMovingMember registriert das Mitglied; seine Adresse ist auf Wunsch bestätigt.
func (s *suite) newMovingMember(t *testing.T, fake *keycloaktest.Server, teamRoleID, nickname string, isConfirmed bool) *movingMember {
	t.Helper()
	email := strings.ToLower(nickname) + "@example.org"
	s.registerPlayer(t, nickname, email)
	s.giveRole(t, email, teamRoleID)
	if isConfirmed {
		s.exec(t, "UPDATE users SET email_confirmed_at = now() WHERE email = $1", email)
	}
	return &movingMember{suite: s, fake: fake, nickname: nickname, email: email, teamRoleID: teamRoleID,
		id: s.lockID(t, "SELECT id FROM users WHERE email = $1", email)}
}

// login meldet das Mitglied an und liefert den Status. Jedes Konto hat eine eigene Adresse, damit sich Fehlversuche nicht addieren.
func (member *movingMember) login(t *testing.T, password string) string {
	return member.suite.newClient(t).postWithHeader(t, "/login", formValues("email", member.email, "password", password),
		"X-Forwarded-For", "203.0.113."+strconv.FormatInt(100+member.id%100, 10)).code()
}

// setPassword setzt das Passwort neuespw123 über das Formular der Nutzerverwaltung.
func (member *movingMember) setPassword(t *testing.T) { member.saveAsAdmin(t, "neuespw123") }

// saveAsAdmin speichert das Formular der Nutzerverwaltung, auf Wunsch mit neuem Passwort. Danach gleicht die App das Konto mit Keycloak ab.
// Der Status allein genügt nicht: 200 kommt mit HTMX auch bei einem Feldfehler.
func (member *movingMember) saveAsAdmin(t *testing.T, password string) {
	saved := member.suite.adminClient.saveLoaded(t, "/admin/users/"+strconv.FormatInt(member.id, 10), withValues(profileForm(member.nickname, member.email),
		"is_active", "on", "roles", member.teamRoleID, "password", password))
	member.suite.check(t, member.nickname+": Admin speichert das Konto", "200|1", saved.code()+"|"+has(saved.header("HX-Trigger"), "gespeichert"))
}

// state liefert „verknüpft|mit lokalem Passwort|Passwort in Keycloak|dort eingeschaltet“.
func (member *movingMember) state(t *testing.T) string {
	keycloakUser, _ := fakeUserByEmail(member.fake, member.email)
	return member.suite.queryText(t, "SELECT (keycloak_subject IS NOT NULL)::text || '|' || (password_hash IS NOT NULL)::text FROM users WHERE id = $1", member.id) +
		fmt.Sprintf("|%s|%t", keycloakUser.Password, keycloakUser.IsEnabled)
}

// testMoveDuringPasswordChange ersetzt das Passwort mitten im Umzug. Danach gilt nur das neue, auch nach jedem Abgleich, und es
// zieht beim nächsten Login selbst um.
func (s *suite) testMoveDuringPasswordChange(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	interruption, end := s.interruptKeycloak(t, fake, false)
	defer end()
	defer s.exec(t, "DELETE FROM users WHERE email LIKE 'kcumzug%@example.org'")
	const oldPassword, newPassword = "passwort123", "neuespw123"

	// ---------- Der Abgleich verknüpft das Konto sofort ----------
	existing := s.newMovingMember(t, fake, teamRoleID, "KcUmzugBekannt", true)
	fake.AddUser(keycloaktest.User{Email: existing.email, IsEnabled: true, IsEmailVerified: true})
	interruption.set(http.MethodGet, "/credentials", false, func() { existing.setPassword(t) })
	s.check(t, "Umzug zu einem Keycloak-Konto ohne Passwort, Admin setzt ein neues: altes abgelehnt, nie in Keycloak", "401|true|true||true",
		existing.login(t, oldPassword)+"|"+existing.state(t))
	s.check(t, "… auch danach abgelehnt, das neue gilt und zieht um", "401|303|true|false|"+newPassword+"|true",
		existing.login(t, oldPassword)+"|"+existing.login(t, newPassword)+"|"+existing.state(t))

	created := s.newMovingMember(t, fake, teamRoleID, "KcUmzugNeu", true)
	interruption.set(http.MethodPost, "/users", true, func() { created.setPassword(t) })
	s.check(t, "Umzug ohne Keycloak-Konto, Admin setzt ein neues Passwort: altes abgelehnt, nie in Keycloak", "401|true|true||true",
		created.login(t, oldPassword)+"|"+created.state(t))
	s.check(t, "… auch danach abgelehnt, das neue gilt und zieht um", "401|303|true|false|"+newPassword+"|true",
		created.login(t, oldPassword)+"|"+created.login(t, newPassword)+"|"+created.state(t))

	// ---------- Ein späterer Abgleich verknüpft es ----------
	later := s.newMovingMember(t, fake, teamRoleID, "KcUmzugSpaeter", false)
	interruption.set(http.MethodPost, "/users", true, func() { later.setPassword(t) })
	s.check(t, "Umzug mit unbestätigter Adresse, Admin setzt ein neues Passwort: altes abgelehnt, nicht verknüpft", "401|false|true||true",
		later.login(t, oldPassword)+"|"+later.state(t))
	fake.SetEmailVerified(fake.UserIDByEmail(later.email), true) // unbestätigt angelegt, also auch in Keycloak von Hand
	s.check(t, "… Admin bestätigt die Adresse, in Keycloak ist sie es schon", "/admin/users/"+strconv.FormatInt(later.id, 10),
		s.markEmailConfirmed(t, strconv.FormatInt(later.id, 10)).header("HX-Redirect"))
	later.saveAsAdmin(t, "")
	s.check(t, "… verknüpft, das alte Passwort gilt weiter nicht, das neue zieht um", "401|303|true|false|"+newPassword+"|true",
		later.login(t, oldPassword)+"|"+later.login(t, newPassword)+"|"+later.state(t))
}

// testMoveOutcomes prüft den Umzug selbst und was mit dem Keycloak-Konto geschieht, wenn das Verknüpfen scheitert.
func (s *suite) testMoveOutcomes(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	interruption, end := s.interruptKeycloak(t, fake, false)
	defer end()
	defer s.exec(t, "DELETE FROM users WHERE email LIKE 'kcumzug%@example.org'")
	const password = "passwort123"
	const newPassword = "neuespw123"
	replacePassword := "UPDATE users SET password_hash = (SELECT password_hash FROM users WHERE nickname = 'KcUmzugVorlage') WHERE id = $1"
	s.anonymous.register(t, withValues(profileForm("KcUmzugVorlage", "kcumzug-vorlage@example.org"), "password", newPassword, "password_confirm", newPassword))

	// ---------- Richtlinie: verknüpft, aber das Passwort bleibt vorerst hier ----------
	short := s.newMovingMember(t, fake, teamRoleID, "KcUmzugKurz", false)
	fake.SetMinimumPasswordLength(20)
	s.check(t, "Keycloak lehnt das Passwort ab: Login klappt, verknüpft, Passwort bleibt lokal", "303|true|true||true", short.login(t, password)+"|"+short.state(t))
	s.check(t, "… der nächste Login klappt auch", "303|true|true||true", short.login(t, password)+"|"+short.state(t))
	fake.SetMinimumPasswordLength(0)
	s.check(t, "… und zieht um, sobald Keycloak es nimmt", "303|true|false|"+password+"|true", short.login(t, password)+"|"+short.state(t))

	// ---------- Gesperrtes Keycloak-Konto ohne Passwort ----------
	disabled := s.newMovingMember(t, fake, teamRoleID, "KcUmzugGesperrt", true)
	disabledSubject := fake.AddUser(keycloaktest.User{Email: disabled.email, IsEmailVerified: true})
	interruption.set(http.MethodPut, "/"+disabledSubject, true, func() { s.exec(t, replacePassword, disabled.id) })
	s.check(t, "Keycloak-Konto fürs Verknüpfen eingeschaltet, Passwort wechselt: wieder gesperrt, ohne Passwort", "401|false|true||false",
		disabled.login(t, password)+"|"+disabled.state(t))
	s.check(t, "… der nächste Login schaltet es ein und zieht um", "303|true|false|"+newPassword+"|true", disabled.login(t, newPassword)+"|"+disabled.state(t))

	// ---------- Jemand setzt während des Verknüpfens ein Passwort in Keycloak ----------
	raced := s.newMovingMember(t, fake, teamRoleID, "KcUmzugZweiteFrage", true)
	racedSubject := fake.AddUser(keycloaktest.User{Email: raced.email, IsEnabled: true, IsEmailVerified: true})
	interruption.set(http.MethodGet, "/credentials", true, func() {
		interruption.set(http.MethodGet, "/credentials", false, func() { fake.SetPassword(racedSubject, "in-keycloak1") })
	})
	s.check(t, "Passwort in Keycloak gesetzt, bevor nach dem Verknüpfen noch einmal gefragt wird: Es bleibt", "303|true|true|in-keycloak1|true",
		raced.login(t, password)+"|"+raced.state(t))
	s.check(t, "… ab dann gilt nur dieses", "401|303", raced.login(t, password)+"|"+raced.login(t, "in-keycloak1"))

	// ---------- Konto währenddessen gelöscht ----------
	deleted := s.newMovingMember(t, fake, teamRoleID, "KcUmzugGeloescht", true)
	interruption.set(http.MethodPost, "/users", true, func() { s.exec(t, "DELETE FROM users WHERE id = $1", deleted.id) })
	code := deleted.login(t, password)
	left, _ := fakeUserByEmail(fake, deleted.email)
	s.check(t, "Konto beim Umzug gelöscht: abgelehnt, das neue Keycloak-Konto ist gesperrt und ohne Passwort", "401||false",
		fmt.Sprintf("%s|%s|%t", code, left.Password, left.IsEnabled))

	// ---------- Keycloak-Konto eines anderen Respawn-Kontos ----------
	owner := s.newMovingMember(t, fake, teamRoleID, "KcUmzugBesitzer", true)
	stranger := s.newMovingMember(t, fake, teamRoleID, "KcUmzugFremd", true)
	foreignSubject := fake.AddUser(keycloaktest.User{Email: stranger.email, IsEmailVerified: true})
	s.exec(t, "UPDATE users SET keycloak_subject = '"+foreignSubject+"' WHERE id = $1", owner.id)
	s.check(t, "Keycloak-Konto gehört jemand anderem: Login klappt lokal, dort ändert sich nichts", "303|false|true||false", stranger.login(t, password)+"|"+stranger.state(t))
	fake.SetUserEnabled(foreignSubject, true)
	s.check(t, "… auch nicht, wenn es eingeschaltet ist", "303|false|true||true", stranger.login(t, password)+"|"+stranger.state(t))
}

// testMoveDuringEmailChange ändert beim ersten Login mit der alten Adresse die Adresse des Kontos. Es darf dann nicht mehr mit dem
// Keycloak-Konto der alten verknüpft werden: Dort könnte sich sonst jemand anmelden, dem nur noch das alte Postfach gehört.
func (s *suite) testMoveDuringEmailChange(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	interruption, end := s.interruptKeycloak(t, fake, false)
	defer end()
	defer s.exec(t, "DELETE FROM users WHERE email LIKE '%kcwechsel%@example.org'")
	const password = "passwort123"
	const changeEmailSQL = "UPDATE users SET email = 'neu-' || email WHERE id = $1"
	// result führt login mit der alten Adresse aus und liefert „Login|verknüpft mit|Keycloak-Konto der alten Adresse: Passwort|eingeschaltet“
	result := func(member *movingMember, login func() string) string {
		oldEmail := member.email
		code := login()
		member.email = s.queryText(t, "SELECT email FROM users WHERE id = $1", member.id)
		linkedUser, _ := fake.User(s.queryText(t, "SELECT coalesce(keycloak_subject, '') FROM users WHERE id = $1", member.id))
		oldUser, _ := fakeUserByEmail(fake, oldEmail)
		return fmt.Sprintf("%s|%s|%s|%t", code, linkedUser.Email, oldUser.Password, oldUser.IsEnabled)
	}
	login := func(member *movingMember) func() string { return func() string { return member.login(t, password) } }
	changeEmail := func(member *movingMember) func() { return func() { s.exec(t, changeEmailSQL, member.id) } }

	disabled := s.newMovingMember(t, fake, teamRoleID, "KcWechselGesperrt", true)
	disabledSubject := fake.AddUser(keycloaktest.User{Email: disabled.email, IsEmailVerified: true})
	interruption.set(http.MethodPut, "/"+disabledSubject, true, changeEmail(disabled))
	s.check(t, "Adresse wechselt, als das Keycloak-Konto der alten eingeschaltet ist: nicht verknüpft, wieder gesperrt", "303|||false", result(disabled, login(disabled)))

	created := s.newMovingMember(t, fake, teamRoleID, "KcWechselNeu", true)
	interruption.set(http.MethodPost, "/users", true, changeEmail(created))
	s.check(t, "Adresse wechselt, als das Keycloak-Konto der alten angelegt ist: nicht verknüpft, gesperrt", "303|||false", result(created, login(created)))
	s.check(t, "… Login mit der neuen zieht um", "303|true|false|"+password+"|true", created.login(t, password)+"|"+created.state(t))

	managed := s.newMovingMember(t, fake, teamRoleID, "KcWechselAdmin", true)
	newEmail := "kcwechsel-admin-neu@example.org"
	interruption.set(http.MethodPost, "/users", true, func() {
		s.check(t, "Admin ändert die Adresse, der Abgleich verknüpft das Konto", "200", s.adminClient.saveLoaded(t, "/admin/users/"+strconv.FormatInt(managed.id, 10),
			withValues(profileForm(managed.nickname, newEmail), "is_active", "on", "roles", teamRoleID)).code())
	})
	s.check(t, "… die frische Verknüpfung bleibt, das Keycloak-Konto der alten ist gesperrt", "303|"+newEmail+"||false", result(managed, login(managed)))

	// ---------- Ohne lokales Passwort: Keycloak prüft es und verknüpft ----------
	remote := s.newMovingMember(t, fake, teamRoleID, "KcWechselOhne", true)
	s.exec(t, "UPDATE users SET password_hash = NULL WHERE id = $1", remote.id)
	fake.AddUser(keycloaktest.User{Email: remote.email, Password: password, IsEnabled: true, IsEmailVerified: true})
	s.check(t, "Adresse wechselt, nachdem Keycloak das Passwort zur alten geprüft hat: neu gefragt, das Konto wird nicht verknüpft",
		"303||"+password+"|true", result(remote, func() string {
			return s.duringChange(t, changeEmailSQL, remote.id, lockSide{"Login mit der alten Adresse", func(context.Context) string { return remote.login(t, password) }})
		}))
	s.check(t, "… angemeldet ist ein neues Konto mit der alten Adresse", "1",
		s.queryText(t, "SELECT count(*) FROM users WHERE email = 'kcwechselohne@example.org'"))
}

// newLinkingMember registriert ein lokales Mitglied und meldet es an, bevor es die Team-Rolle hat. link verknüpft es wie der Login auf einem
// anderen Gerät: Keycloak hat das Passwort passwort123. Mit isCopyGone ist das lokale danach weg.
func (s *suite) newLinkingMember(t *testing.T, fake *keycloaktest.Server, teamRoleID, nickname string, isCopyGone bool) (member *movingMember, session *client, link string) {
	t.Helper()
	email := strings.ToLower(nickname) + "@example.org"
	s.registerPlayer(t, nickname, email)
	session = s.loginPlayer(t, email)
	s.giveRole(t, email, teamRoleID)
	member = &movingMember{suite: s, fake: fake, nickname: nickname, email: email, teamRoleID: teamRoleID,
		id: s.lockID(t, "SELECT id FROM users WHERE email = $1", email)}
	subject := fake.AddUser(keycloaktest.User{Email: email, Password: "passwort123", IsEnabled: true, IsEmailVerified: true})
	link = "UPDATE users SET keycloak_subject = '" + subject + "'"
	if isCopyGone {
		link += ", password_hash = NULL"
	}
	return member, session, link + " WHERE id = $1"
}

// testPasswordWhileLinking setzt ein neues Passwort für ein lokales Konto, das währenddessen verknüpft wird. Es muss nach
// Keycloak: Dort entscheidet sich ab dann die Anmeldung, und hier läge es nur neben dem alten.
func (s *suite) testPasswordWhileLinking(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	s.saveKeycloakSettings(t, fake, true, true)
	defer s.saveKeycloakSettings(t, fake, true, false)
	defer s.exec(t, "DELETE FROM users WHERE email LIKE 'kcverknuepft%@example.org'")
	const oldPassword, newPassword = "passwort123", "neuespw123"

	for _, isCopyGone := range []bool{false, true} {
		name := fmt.Sprintf("lokale Kopie weg: %t", isCopyGone)
		member, session, link := s.newLinkingMember(t, fake, teamRoleID, fmt.Sprintf("KcVerknuepftEigen%t", isCopyGone), isCopyGone)
		s.check(t, "Eigenes Passwort ändern, während das Konto verknüpft wird ("+name+"): gilt in Keycloak", "303|true|true|"+newPassword+"|true",
			s.duringChange(t, link, member.id, lockSide{"Passwort ändern", func(context.Context) string {
				return session.post(t, "/account/password", newPasswordForm(oldPassword, newPassword)).code()
			}})+"|"+member.state(t))
		s.check(t, "… Login", "401|303", member.login(t, oldPassword)+"|"+member.login(t, newPassword))
	}

	member, _, link := s.newLinkingMember(t, fake, teamRoleID, "KcVerknuepftLink", false)
	token := s.openResetLink(t, strconv.FormatInt(member.id, 10), "", member.email)
	s.check(t, "Passwort-Link einlösen, während das Konto verknüpft wird: gilt in Keycloak", "200|true|true|"+newPassword+"|true",
		s.duringChange(t, link, member.id, lockSide{"Link einlösen", func(context.Context) string { return s.redeemLink(t, token, newPassword) }})+
			"|"+member.state(t))
	s.check(t, "… Login", "401|303", member.login(t, oldPassword)+"|"+member.login(t, newPassword))

	member, _, link = s.newLinkingMember(t, fake, teamRoleID, "KcVerknuepftAdmin", false)
	var answer response
	form := withValues(profileForm(member.nickname, member.email), "is_active", "on", "roles", teamRoleID, "password", newPassword)
	s.check(t, "Nutzerverwaltung setzt ein Passwort, während das Konto verknüpft wird: inzwischen geändert, altes gilt", "409|1|true|true|"+oldPassword+"|true",
		s.duringChange(t, link, member.id, lockSide{"Konto speichern", func(context.Context) string {
			answer = s.adminClient.saveLoaded(t, "/admin/users/"+strconv.FormatInt(member.id, 10), form)
			return codeAndOutdated(answer)
		}})+"|"+member.state(t))
	s.check(t, "… Login", "303|401", member.login(t, oldPassword)+"|"+member.login(t, newPassword))
}

// testOwnEmailWhileLinking ändert die eigene Adresse eines lokalen Kontos, das währenddessen verknüpft wird. Die neue muss auch nach Keycloak:
// Sonst nimmt der nächste Login mit der alten sie zurück, denn ein verknüpftes Konto folgt der Adresse dort.
func (s *suite) testOwnEmailWhileLinking(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	interruption, end := s.interruptKeycloak(t, fake, true)
	defer end()
	defer s.exec(t, "DELETE FROM users WHERE email LIKE 'kcadressweg%@example.org'")
	const password = "passwort123"
	for _, isCopyGone := range []bool{false, true} {
		name := fmt.Sprintf(" (lokale Kopie weg: %t)", isCopyGone)
		member, session, link := s.newLinkingMember(t, fake, teamRoleID, fmt.Sprintf("KcAdressweg%t", isCopyGone), isCopyGone)
		oldEmail, newEmail := member.email, fmt.Sprintf("kcadressweg-neu%t@example.org", isCopyGone)
		// emails liefert „Adresse in Respawn|Adresse in Keycloak“
		emails := func() string {
			keycloakUser, _ := fake.User(s.queryText(t, "SELECT keycloak_subject FROM users WHERE id = $1", member.id))
			return s.queryText(t, "SELECT email FROM users WHERE id = $1", member.id) + "|" + keycloakUser.Email
		}
		loginWith := func(email string) string {
			member.email = email
			return member.login(t, password)
		}
		s.check(t, "Eigene Adresse ändern, während das Konto verknüpft wird"+name+": hier und in Keycloak neu", "303|"+newEmail+"|"+newEmail,
			s.duringChange(t, link, member.id, lockSide{"Eigene Adresse ändern", func(context.Context) string {
				return session.post(t, "/account/email", formValues("current_password", password, "email", newEmail, "email_confirm", newEmail)).code()
			}})+"|"+emails())
		s.check(t, "… Login mit der alten Adresse abgelehnt, sie kommt nicht zurück", "401|"+newEmail+"|"+newEmail, loginWith(oldEmail)+"|"+emails())
		s.check(t, "… Login mit der neuen", "303|"+newEmail+"|"+newEmail, loginWith(newEmail)+"|"+emails())
	}

	// ---------- Umgekehrt: gelöst, als Keycloak die neue Adresse schon hat ----------
	released, session, link := s.newLinkingMember(t, fake, teamRoleID, "KcAdresswegGeloest", false)
	s.exec(t, link, released.id)
	subject := s.queryText(t, "SELECT keycloak_subject FROM users WHERE id = $1", released.id)
	interruption.set(http.MethodPut, "/"+subject, true, func() {
		s.exec(t, "UPDATE users SET keycloak_subject = NULL WHERE id = $1", released.id)
	})
	const newEmail = "kcadressweg-geloest-neu@example.org"
	code := session.post(t, "/account/email", formValues("current_password", password, "email", newEmail, "email_confirm", newEmail)).code()
	keycloakUser, _ := fake.User(subject)
	s.check(t, "Konto gelöst, während Keycloak die neue Adresse nimmt: hier neu, dort wieder die alte", "303|"+newEmail+"|"+released.email+"|true",
		fmt.Sprintf("%s|%s|%s|%t", code, s.queryText(t, "SELECT email FROM users WHERE id = $1", released.id), keycloakUser.Email, keycloakUser.IsEmailVerified))
}

// testTwoFirstLogins meldet ein verknüpftes Konto, dessen Passwort noch nicht in Keycloak ist, zweimal zugleich an: Der eine Login gibt es
// dort ab, während der andere schon ein Nein bekommen hat. Der fragt dann genau einmal neu; jede weitere Frage zählte bei Keycloak als Fehlversuch.
func (s *suite) testTwoFirstLogins(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	const password, keycloakPassword = "passwort123", "in-keycloak1"
	defer s.exec(t, "DELETE FROM users WHERE email LIKE 'kczwei%@example.org'")
	for _, keepsLocalPasswords := range []bool{false, true} {
		interruption, end := s.interruptKeycloak(t, fake, keepsLocalPasswords)
		name := fmt.Sprintf(" (lokale Kopien: %t)", keepsLocalPasswords)
		for number, moment := range []struct {
			name, method, pathSuffix string
			isAfterAnswer            bool
		}{
			{"nach dem Nein", http.MethodPost, "/token", true},
			{"vor der Frage nach einem Passwort", http.MethodGet, "/credentials", false},
		} {
			member := s.newMovingMember(t, fake, teamRoleID, fmt.Sprintf("KcZwei%d%t", number, keepsLocalPasswords), true)
			subject := fake.AddUser(keycloaktest.User{Email: member.email, IsEnabled: true, IsEmailVerified: true})
			s.exec(t, "UPDATE users SET keycloak_subject = '"+subject+"' WHERE id = $1", member.id)
			other := ""
			interruption.set(moment.method, moment.pathSuffix, moment.isAfterAnswer, func() { other = member.login(t, password) })
			first := member.login(t, password)
			s.check(t, "Zwei erste Logins, der zweite "+moment.name+name+": beide gelten", fmt.Sprintf("303|303|true|%t|%s|true", keepsLocalPasswords, password),
				first+"|"+other+"|"+member.state(t))
		}

		stale := s.newMovingMember(t, fake, teamRoleID, fmt.Sprintf("KcZweiAlt%t", keepsLocalPasswords), true)
		subject := fake.AddUser(keycloaktest.User{Email: stale.email, Password: keycloakPassword, IsEnabled: true, IsEmailVerified: true})
		s.exec(t, "UPDATE users SET keycloak_subject = '"+subject+"' WHERE id = $1", stale.id)
		s.check(t, "Veraltetes lokales Passwort"+name+": Keycloak genau einmal neu gefragt, abgelehnt", "401|2",
			interruption.checksDuring(func() string { return stale.login(t, password) }))
		s.check(t, "Falsches Passwort"+name+": einmal gefragt", "401|1", interruption.checksDuring(func() string { return stale.login(t, "falsch1234") }))
		s.check(t, "… das Passwort aus Keycloak gilt", "303", stale.login(t, keycloakPassword))
		end()
	}
}

// testPasswordHookLast prüft, dass die Meldung über ein neues Passwort erst kommt, wenn lokale Kopie und Sitzungen fertig sind: Ein
// Empfänger darf Minuten brauchen, und so lange gälten sonst noch die alten Sitzungen.
func (s *suite) testPasswordHookLast(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	s.saveKeycloakSettings(t, fake, true, true)
	defer s.saveKeycloakSettings(t, fake, true, false)
	const email, password = "kchook@example.org", "passwort123"
	s.check(t, "Vorbereitung: "+email, "303", s.adminClient.post(t, "/admin/users",
		withValues(profileForm("KcHook", email), "password", password, "is_active", "on", "roles", teamRoleID)).code())
	userID := s.lockID(t, "SELECT id FROM users WHERE email = $1", email)
	defer s.exec(t, "DELETE FROM users WHERE id = $1", userID)
	s.loginPlayer(t, email)
	hashBefore := s.queryText(t, "SELECT password_hash FROM users WHERE id = $1", userID)

	changer := s.newOwnEmailChanger(t)
	seen := ""
	changer.service.PasswordChanged.Add(func(context.Context, credentials.PasswordChange) error {
		seen += s.queryText(t, `SELECT (SELECT count(*) FROM sessions WHERE user_id = $1) || '|' || (password_hash <> $2)::text
			FROM users WHERE id = $1`, userID, hashBefore)
		return nil
	})
	user, err := changer.accounts.GetUser(context.Background(), userID)
	if err != nil {
		t.Fatalf("konto laden: %v", err)
	}
	s.check(t, "Passwort in Keycloak geändert: Beim Melden sind die Sitzungen beendet und die Kopie ist neu", "ok|0|true",
		outcomeOf(changer.service.ChangePassword(context.Background(), user, credentials.CurrentPassword{Password: password}, "neuespw123", ""))+"|"+seen)
}
