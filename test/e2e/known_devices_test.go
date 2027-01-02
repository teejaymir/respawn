//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
)

const (
	// knownDevicesCookieName ist das Cookie mit den Kennzeichen der Konten, die sich auf dem Gerät schon angemeldet haben.
	knownDevicesCookieName = "respawn_known_devices"
	// loginBlockedMessage ist die Meldung der Login-Sperre.
	loginBlockedMessage = "Zu viele Fehlversuche."
)

// knownDevicesCookiePattern ist das ganze Cookie mit einem Kennzeichen: kein Klartext, nicht für Skripte lesbar, 400 Tage.
var knownDevicesCookiePattern = regexp.MustCompile(`^respawn_known_devices=[0-9a-f]{32}; Path=/; Max-Age=34560000; HttpOnly; SameSite=Lax$`)

// setCookieOf liefert die Kopfzeile, mit der die Antwort das Cookie setzt ("" = gar nicht).
func setCookieOf(answer response, cookieName string) string {
	for _, line := range answer.Header.Values("Set-Cookie") {
		if strings.HasPrefix(line, cookieName+"=") {
			return line
		}
	}
	return ""
}

// clientWithCookie ist ein neuer Browser, der nur dieses eine Cookie hat.
func (s *suite) clientWithCookie(t *testing.T, name, value string) *client {
	t.Helper()
	visitor := s.newClient(t)
	siteURL, err := url.Parse(s.baseURL)
	if err != nil {
		t.Fatalf("adresse der app lesen: %v", err)
	}
	visitor.httpClient.Jar.SetCookies(siteURL, []*http.Cookie{{Name: name, Value: value, Path: "/"}})
	return visitor
}

// loginFrom schickt das Login-Formular von einer Testadresse ab und liefert „Status|1, wenn die Meldung der Sperre dasteht“.
func (c *client) loginFrom(t *testing.T, address, email, password string) string {
	t.Helper()
	answer := c.postWithHeader(t, "/login", formValues("email", email, "password", password), "X-Forwarded-For", address)
	return answer.code() + "|" + has(answer.Body, loginBlockedMessage)
}

// blockNetworkLogins sperrt die Anmeldung einer Adresse für alle: 50 falsche Passwörter, jedes für ein anderes Konto.
func (s *suite) blockNetworkLogins(t *testing.T, address string) {
	t.Helper()
	guesser := &client{suite: s, httpClient: newHTTPClient(nil)} // s.anonymous fragt immer die erste App
	var guesses sync.WaitGroup
	for number := range 50 {
		guesses.Go(func() {
			guesser.loginFrom(t, address, fmt.Sprintf("raten-%d@example.org", number), "falsch1234")
		})
	}
	guesses.Wait()
}

// testKnownDevices prüft, dass ein Gerät, auf dem sich ein Konto schon einmal angemeldet hat, auch dann hineinkommt, wenn
// jemand anderes hinter derselben Adresse die Anmeldung gesperrt hat. Ohne das genügen 5 bzw. 50 falsche Passwörter ohne
// eigenes Konto, um alle auszusperren, wenn Respawn alle Gäste unter einer Adresse sieht.
func (s *suite) testKnownDevices(t *testing.T) {
	const memberEmail, otherEmail, password = "geraet-bekannt@example.org", "geraet-fremd@example.org", "passwort123"
	const blocked, passed = "429|1", "303|0"
	s.registerPlayer(t, "GeraetBekannt", memberEmail)
	s.registerPlayer(t, "GeraetFremd", otherEmail)

	// ---------- Das Kennzeichen ----------
	const homeAddress = "203.0.113.110"
	knownDevice := s.newClient(t)
	failed := knownDevice.postWithHeader(t, "/login", formValues("email", memberEmail, "password", "falsch1234"), "X-Forwarded-For", homeAddress)
	s.check(t, "Falsches Passwort: kein Kennzeichen", "401|", failed.code()+"|"+setCookieOf(failed, knownDevicesCookieName))
	loggedIn := knownDevice.postWithHeader(t, "/login", formValues("email", memberEmail, "password", password), "X-Forwarded-For", homeAddress)
	cookie := setCookieOf(loggedIn, knownDevicesCookieName)
	s.check(t, "Anmeldung: Kennzeichen ohne Klartext, für Skripte unsichtbar", "303|1", loggedIn.code()+"|"+boolText(knownDevicesCookiePattern.MatchString(cookie)))
	for name, change := range map[string]string{"401 gesperrtes Konto": "is_active = false", "403 unbestätigte Adresse": "requires_email_confirmation = true"} {
		s.exec(t, "UPDATE users SET "+change+" WHERE email = $1", otherEmail)
		refused := s.newClient(t).postWithHeader(t, "/login", formValues("email", otherEmail, "password", password), "X-Forwarded-For", homeAddress)
		s.exec(t, "UPDATE users SET is_active = true, requires_email_confirmation = false WHERE email = $1", otherEmail)
		s.check(t, "Richtiges Passwort, aber "+name+": kein Kennzeichen", name[:3]+"|", refused.code()+"|"+setCookieOf(refused, knownDevicesCookieName))
	}
	loggedOut := knownDevice.post(t, "/logout", nil)
	s.check(t, "Abmelden: Kennzeichen bleibt", "303|", loggedOut.code()+"|"+setCookieOf(loggedOut, knownDevicesCookieName))

	// ---------- Ein einzelnes Konto gesperrt ----------
	const accountHall = "203.0.113.111"
	for range 5 {
		s.anonymous.loginFrom(t, accountHall, memberEmail, "falsch1234")
	}
	s.check(t, "Konto gesperrt: neues Gerät kommt nicht hinein", blocked, s.newClient(t).loginFrom(t, accountHall, memberEmail, password))
	s.check(t, "… bekanntes schon, auch mit Großbuchstaben", passed+" "+passed, knownDevice.loginFrom(t, accountHall, memberEmail, password)+" "+
		knownDevice.loginFrom(t, accountHall, strings.ToUpper(memberEmail), password))
	s.check(t, "… die Sperre für andere bleibt", blocked, s.newClient(t).loginFrom(t, accountHall, memberEmail, password))

	// ---------- Alle hinter einer Adresse gesperrt ----------
	const hall = "203.0.113.112"
	s.blockNetworkLogins(t, hall)
	s.check(t, "Adresse gesperrt: neues Gerät kommt nicht hinein", blocked, s.newClient(t).loginFrom(t, hall, memberEmail, password))
	s.check(t, "… bekanntes schon", passed, knownDevice.loginFrom(t, hall, memberEmail, password))
	s.check(t, "… das Kennzeichen gilt nicht für ein anderes Konto", blocked, knownDevice.loginFrom(t, hall, otherEmail, password))
	mark, _, _ := strings.Cut(strings.TrimPrefix(cookie, knownDevicesCookieName+"="), ";")
	changedMark := strings.Repeat("a", len(mark))
	for name, value := range map[string]string{"leeres": "", "erfundenes": changedMark, "abgeschnittenes": mark[:max(len(mark)-1, 0)],
		"überlanges": strings.Repeat(changedMark+".", 200) + mark, "sechstes": strings.Repeat(changedMark+".", 5) + mark} {
		s.check(t, "… "+name+" Kennzeichen zählt nicht", blocked, s.clientWithCookie(t, knownDevicesCookieName, value).loginFrom(t, hall, memberEmail, password))
	}
	s.check(t, "… das fünfte zählt noch", passed, s.clientWithCookie(t, knownDevicesCookieName, strings.Repeat(changedMark+".", 4)+mark).
		loginFrom(t, hall, memberEmail, password))

	// ---------- Mehrere Konten auf einem Gerät ----------
	knownDevice.loginFrom(t, homeAddress, otherEmail, password)
	s.check(t, "Zweites Konto auf dem Gerät: beide kommen hinein", passed+" "+passed, knownDevice.loginFrom(t, hall, memberEmail, password)+" "+
		knownDevice.loginFrom(t, hall, otherEmail, password))
	registered := s.newClient(t)
	registered.register(t, withValues(profileForm("GeraetNeu", "geraet-neu@example.org"), "password", password, "password_confirm", password))
	s.check(t, "Registrieren macht das Gerät ebenfalls bekannt", passed, registered.loginFrom(t, hall, "geraet-neu@example.org", password))

	// ---------- Raten auf dem bekannten Gerät ----------
	s.testGuessingOnKnownDevice(t, knownDevice, memberEmail, password)

	// ---------- Neustart ----------
	otherSuite, stop := s.startOtherApp(t, nil)
	defer stop()
	otherSuite.blockNetworkLogins(t, hall)
	afterRestart := &client{suite: otherSuite, httpClient: knownDevice.httpClient}
	s.check(t, "Nach einem Neustart, auch mit anderem Schlüssel: neues Gerät gesperrt, bekanntes nicht", blocked+" "+passed,
		otherSuite.newClient(t).loginFrom(t, hall, memberEmail, password)+" "+afterRestart.loginFrom(t, hall, memberEmail, password))
	s.exec(t, "DELETE FROM users WHERE email LIKE 'geraet-%@example.org'")
}

// testGuessingOnKnownDevice prüft, was ein Kennzeichen erlaubt: fünf Fehlversuche für das eine Konto, egal aus welchem Netz. Sind
// sie verbraucht, gilt für das Gerät dasselbe wie für jedes andere, nicht weniger: Sonst könnte jemand mit einem alten Kennzeichen
// die Geräte des Kontos aussperren.
func (s *suite) testGuessingOnKnownDevice(t *testing.T, knownDevice *client, email, password string) {
	const guessAddress, otherAddress = "203.0.113.113", "203.0.113.114"
	var codes []string
	for range 11 {
		codes = append(codes, knownDevice.loginFrom(t, guessAddress, email, "falsch1234"))
	}
	s.check(t, "Bekanntes Gerät rät: fünf eigene Versuche, dann die fünf jedes Geräts", strings.TrimSpace(strings.Repeat("401|0 ", 10))+" 429|1",
		strings.Join(codes, " "))
	s.check(t, "… eine Sperre des Kontos in diesem Netz, ein Vorfall", "1|1", s.hasBlock(t, s.adminClient, guessAddress, "Anmeldung je E-Mail und Netz")+"|"+
		s.incidentCount(t, "login_blocked", guessAddress))
	s.check(t, "… auch das richtige Passwort kommt dort nicht durch, aus einem anderen Netz schon", "429|1 303|0",
		knownDevice.loginFrom(t, guessAddress, email, password)+" "+s.newClient(t).loginFrom(t, otherAddress, email, password))
	s.adminClient.postHTMX(t, s.unblockURL(t, s.adminClient, guessAddress), nil)
	for range 5 {
		s.anonymous.loginFrom(t, otherAddress, email, "falsch1234")
	}
	s.check(t, "… nach dem Entsperren geht es sofort wieder, die eigenen Versuche sind noch verbraucht", "303|0 429|1",
		knownDevice.loginFrom(t, guessAddress, email, password)+" "+knownDevice.loginFrom(t, otherAddress, email, password))
}
