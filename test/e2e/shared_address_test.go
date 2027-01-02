//go:build e2e

package e2e

import (
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"testing"

	"respawn/internal/config"
)

// sharedAddressArea ist eine eigene Installation im Betrieb mit genug Konten: Der Hinweis gilt nur dort und zählt alle Anmeldungen.
type sharedAddressArea struct {
	*suite
	config config.Config
	// guard darf Admin → Sicherheit sehen, ist aber kein Administrator: Denen meldet die Karte hier zuerst das bekannte Passwort der
	// Testdatenbank.
	guard *client
}

// sharedAccountCount ist, wie viele Teilnehmer es gibt; einer mehr, als der Hinweis ansieht (20).
const sharedAccountCount = 21

// Womit der Hinweis je nach Adresse beginnt.
const (
	ownAddressNotice      = "Das ist die eigene Adresse von Respawn."
	internalAddressNotice = "Das ist eine interne Adresse."
	publicAddressNotice   = "Das ist eine öffentliche Adresse."
	trustedAddressNotice  = "unter Adressen angemeldet, die unter <code>APP_TRUSTED_PROXIES</code> stehen"
)

// TestSharedAddress prüft den Hinweis, dass fast alle Anmeldungen von derselben Adresse kommen: wann er erscheint, welchen der
// Texte er zeigt, was die Karte auf der Übersicht sagt und dass er im Entwicklungssystem fehlt. Ebenso die rote Warnung, wenn unter
// einer vertrauten Adresse Gäste ankommen (testTrusted).
//
// Der Test steht nach TestRegression (Go führt die Tests nach Dateinamen aus), weil er eigene Apps startet, siehe
// TestRegistrationBeforeSetup.
func TestSharedAddress(t *testing.T) {
	s := *testSuite // eigene Adresse und Datenbank, sonst wie die laufende App
	s.section, s.db = "Gemeinsame Adresse", newFreshDatabase(t)
	area := &sharedAddressArea{suite: &s, config: s.appConfig}
	area.config.DatabaseURL, area.config.MediaDirectory = s.db.Config().ConnString(), t.TempDir()
	area.config.Environment = "production"
	area.anonymous = &client{suite: area.suite, httpClient: newHTTPClient(nil)}

	// 1. Administrator und Teilnehmer; ihre Sitzungen beginnen alle vor dem nächsten Start
	log := area.restart(t, area.config)
	area.adminClient = area.newClient(t)
	area.adminClient.post(t, "/setup", setupForm(readSetupCode(t, log.String())))
	for number := 1; number <= sharedAccountCount; number++ {
		area.registerPlayer(t, fmt.Sprintf("Halle%d", number), hallEmail(number))
	}
	area.registerPlayer(t, "Hallenwache", "hallenwache@example.org")
	roleID := area.queryText(t, "INSERT INTO roles (name) VALUES ('Wache') RETURNING id")
	area.exec(t, "INSERT INTO role_permissions (role_id, permission) VALUES ($1, 'admin.access'), ($1, 'security.manage')", roleID)
	area.exec(t, "INSERT INTO user_roles (user_id, role_id) SELECT id, $1 FROM users WHERE email = 'hallenwache@example.org'", roleID)
	area.guard = area.loginPlayer(t, "hallenwache@example.org")
	const hidden, routerAddress = "10.0.0.7", "192.168.5.1"
	area.logInFrom(t, hidden, 1, sharedAccountCount)

	// 2. Die Fälle, jeder mit frisch gestarteter App
	t.Run("Wann", func(t *testing.T) { area.testWhen(t, hidden, routerAddress) })
	t.Run("Welcher Text", area.testCauses)
	t.Run("Vertraute Adresse", area.testTrusted)
	t.Run("Richtige Proxys", area.testCorrectProxies)
	t.Run("Wer ihn sieht", func(t *testing.T) { area.testViewers(t, routerAddress) })
	t.Run("Welche Sitzungen", func(t *testing.T) { area.testSessions(t, routerAddress) })
	t.Run("Nur über HTTPS", area.testSecureCookies)
	t.Run("Entwicklungssystem", func(t *testing.T) {
		developmentConfig := area.config
		developmentConfig.Environment = "development"
		area.restart(t, developmentConfig)
		area.logInFrom(t, routerAddress, 1, 10)
		area.check(t, "Entwicklungssystem: kein Hinweis", noSharedAddress, area.notice(t, area.guard))
		area.logInWithoutHeader(t, 1, 10)
		area.check(t, "… auch nicht bei einer vertrauten Adresse", noSharedAddress, area.notice(t, area.guard))
	})
}

// hallEmail ist die Adresse eines Teilnehmers.
func hallEmail(number int) string { return fmt.Sprintf("halle%d@example.org", number) }

// restart startet die App neu; die Anfragen danach landen dort.
func (area *sharedAddressArea) restart(t *testing.T, appConfig config.Config) (log *lockedBuffer) {
	t.Helper()
	area.baseURL, log = startAppWith(t, appConfig)
	return log
}

// logInWithoutHeader meldet Teilnehmer so an, wie es ein Proxy tut, der nicht sagt, für wen er fragt: ohne X-Forwarded-For. Für die App
// kommen sie dann alle von 127.0.0.1, und das ist in den Tests der vertraute Proxy.
func (area *sharedAddressArea) logInWithoutHeader(t *testing.T, first, last int) {
	t.Helper()
	for number := first; number <= last; number++ {
		answer := area.newClient(t).post(t, "/login", formValues("email", hallEmail(number), "password", "passwort123"))
		if answer.code() != "303" {
			t.Errorf("anmeldung von %s: %s", hallEmail(number), answer.code())
		}
	}
}

// logInFrom meldet die Teilnehmer first bis last gleichzeitig von dieser Adresse an.
func (area *sharedAddressArea) logInFrom(t *testing.T, address string, first, last int) {
	t.Helper()
	var logins sync.WaitGroup
	for number := first; number <= last; number++ {
		logins.Go(func() {
			if result := area.anonymous.loginFrom(t, address, hallEmail(number), "passwort123"); result != "303|0" {
				t.Errorf("anmeldung von %s: %s", hallEmail(number), result)
			}
		})
	}
	logins.Wait()
}

// sharedAddressPattern findet die genannte Adresse.
var sharedAddressPattern = regexp.MustCompile(`(?:kommen von derselben Adresse|Am häufigsten): <strong>([^<]*)</strong>`)

// noSharedAddress, trustedProxyFound und yellowCard sind Ergebnisse von notice.
const (
	trustedProxyFound = "127.0.0.1|trusted|" + cardRed + " vertraute Adresse prüfen"
	noSharedAddress   = "||" + cardGreen + " keine Sperre"
	yellowCard        = "|" + cardYellow + " gemeinsame Adresse"
)

// notice liefert, was der Betrachter erfährt: „Adresse|welcher Text (own, internal, public, trusted)|Karte Sicherheit“.
func (area *sharedAddressArea) notice(t *testing.T, viewer *client) string {
	t.Helper()
	page := viewer.get(t, "/admin/security")
	if page.code() != "200" {
		return "seite: " + page.code()
	}
	address, cause := "", ""
	if match := sharedAddressPattern.FindStringSubmatch(page.Body); match != nil {
		address = match[1]
	}
	for name, text := range map[string]string{"own": ownAddressNotice, "internal": internalAddressNotice, "public": publicAddressNotice,
		"trusted": trustedAddressNotice} {
		if has(page.Body, text) == "1" {
			cause += name
		}
	}
	state := cardStatePattern.FindStringSubmatch(overviewCard(viewer.get(t, "/admin").Body, "Sicherheit"))
	if state == nil {
		return "karte ohne zustand"
	}
	return address + "|" + cause + "|" + state[1] + " " + state[2]
}

// cardStatePattern findet den Zustand einer Karte.
var cardStatePattern = regexp.MustCompile(`<span class="status (status--[a-z]+)">([^<]*)</span>`)

// testWhen prüft, ab wann der Hinweis erscheint und wann er wieder geht. hidden ist die gemeinsame Adresse vor dem Neustart.
func (area *sharedAddressArea) testWhen(t *testing.T, hidden, address string) {
	area.check(t, "Alle 21 von einer Adresse: Hinweis, Karte gelb", hidden+"|internal"+yellowCard, area.notice(t, area.guard))
	area.restart(t, area.config)
	area.check(t, "Nach dem Neustart: weg, alte Anmeldungen zählen nicht", noSharedAddress, area.notice(t, area.guard))
	area.logInFrom(t, address, 1, 9)
	area.logInFrom(t, address, 1, 5)
	area.check(t, "Neun Konten, manche mehrmals: noch keiner", noSharedAddress, area.notice(t, area.guard))
	area.logInFrom(t, address, 10, 10)
	area.check(t, "Das zehnte: Hinweis", address+"|internal"+yellowCard, area.notice(t, area.guard))
	area.logInFrom(t, "192.168.5.20", 11, 11)
	area.check(t, "Zehn von elf: bleibt", address+"|internal"+yellowCard, area.notice(t, area.guard))
	area.logInFrom(t, "192.168.5.21", 12, 12)
	area.check(t, "Zehn von zwölf: weg", noSharedAddress, area.notice(t, area.guard))
	area.logInFrom(t, address, 11, 12)
	area.check(t, "Es zählt die letzte Anmeldung jedes Kontos", address+"|internal"+yellowCard, area.notice(t, area.guard))
	// Von 21 Konten 18 von derselben Adresse sind zu wenige, von den letzten 20 aber genug
	for number := 1; number <= 3; number++ {
		area.logInFrom(t, "192.168.6."+strconv.Itoa(number), number, number)
	}
	area.check(t, "Neun von zwölf: weg", noSharedAddress, area.notice(t, area.guard))
	area.logInFrom(t, address, 4, sharedAccountCount)
	area.check(t, "Es zählen nur die letzten zwanzig Konten", address+"|internal"+yellowCard, area.notice(t, area.guard))
}

// testCauses prüft die Texte für eine Adresse, die nicht bei den vertrauten Proxys steht. Die Adresse der App selbst ist hier die des
// Rechners, auf dem der Test läuft.
func (area *sharedAddressArea) testCauses(t *testing.T) {
	ownAddress := ownNetworkAddress(t)
	for _, testCase := range []struct{ name, address, want, nextStep string }{
		// Bei den vertrauten Proxys kann noch eine alte Adresse der App stehen
		{"Eigene Adresse", ownAddress, ownAddress + "|own" + yellowCard, "<code>APP_TRUSTED_PROXIES</code> leeren"},
		{"Interne Adresse", "192.168.5.1", "192.168.5.1|internal" + yellowCard, "Einem Reverse Proxy vor Respawn"},
		{"Öffentliche Adresse: Hinweis nur auf der Seite", "203.0.113.120", "203.0.113.120|public|" + cardGreen + " keine Sperre",
			"Sie darf dann nie unter <code>APP_TRUSTED_PROXIES</code> stehen"},
	} {
		area.restart(t, area.config)
		area.logInFrom(t, testCase.address, 1, 10)
		area.check(t, testCase.name, testCase.want, area.notice(t, area.guard))
		area.check(t, "… mit dem nächsten Schritt", "1", has(area.guard.get(t, "/admin/security").Body, testCase.nextStep))
	}
	area.check(t, "Die Frage nach Leuten von zu Hause meint genau diese Adresse", "1",
		has(area.guard.get(t, "/admin/security").Body, "unter genau dieser Adresse an"))
}

// testTrusted prüft die rote Warnung: Kommen Gäste unter einer Adresse an, die bei den vertrauten Proxys steht, kann jeder von ihnen
// eine beliebige vortäuschen. Dafür genügen drei Konten, auch neben vielen anderen.
func (area *sharedAddressArea) testTrusted(t *testing.T) {
	area.restart(t, area.config)
	area.logInWithoutHeader(t, 1, 2)
	area.logInWithoutHeader(t, 1, 1)
	area.check(t, "Zwei Konten, eines zweimal: noch nichts", noSharedAddress, area.notice(t, area.guard))
	area.logInWithoutHeader(t, 3, 3)
	area.check(t, "Das dritte: Warnung, Karte rot", trustedProxyFound, area.notice(t, area.guard))
	page := area.guard.get(t, "/admin/security").Body
	area.check(t, "Sie sagt, wie man den Eintrag entfernt, ohne dass die App danach nicht mehr startet", "1|1",
		has(page, "die Zeile selbst muss stehen bleiben")+"|"+has(page, "podman compose up -d --force-recreate"))
	area.check(t, "Auf der Karte Vorrang vor dem Passwort der Datenbank", trustedProxyFound, area.notice(t, area.adminClient))
	for range 5 {
		area.anonymous.loginFrom(t, "192.168.5.1", hallEmail(4), "falsch1234")
	}
	area.check(t, "… und vor einer laufenden Sperre", trustedProxyFound, area.notice(t, area.guard))
	area.logInFrom(t, "192.168.5.1", 5, sharedAccountCount)
	area.check(t, "Drei von zwanzig: bleibt", trustedProxyFound, area.notice(t, area.guard))

	// Das Netz der Halle steht mit dort. Der Proxy sagt, für wen er fragt, die App überspringt es aber als vertraut
	hallConfig := area.config
	hallConfig.TrustedProxies = append(slices.Clone(hallConfig.TrustedProxies), netip.MustParsePrefix("192.168.0.0/16"))
	area.restart(t, hallConfig)
	for number := 1; number <= 3; number++ {
		area.logInFrom(t, "192.168.5."+strconv.Itoa(number), number, number)
	}
	area.check(t, "Eingetragenes Netz der Halle: Warnung nennt den Proxy", trustedProxyFound, area.notice(t, area.guard))
}

// testCorrectProxies prüft, dass bei richtig eingetragenen Proxys nichts erscheint, auch wenn Gäste selbst einen Header mitschicken.
func (area *sharedAddressArea) testCorrectProxies(t *testing.T) {
	area.restart(t, area.config)
	for number := 1; number <= 10; number++ {
		area.logInFrom(t, fmt.Sprintf("192.168.5.%d, 127.0.0.1", number), number, number)
	}
	area.check(t, "Zwei Proxys hintereinander: jeder Gast hat seine Adresse", noSharedAddress, area.notice(t, area.guard))
	area.restart(t, area.config)
	area.logInFrom(t, "127.0.0.1, 192.168.5.20", 1, 9)
	area.check(t, "Gäste geben sich als der Proxy aus: keine Warnung", noSharedAddress, area.notice(t, area.guard))
	area.logInFrom(t, "127.0.0.1, 192.168.5.20", 10, 10)
	area.check(t, "… gezählt wird ihre echte Adresse", "192.168.5.20|internal"+yellowCard, area.notice(t, area.guard))
}

// ownNetworkAddress liefert eine Adresse dieses Rechners, die nicht nur für ihn selbst gilt.
func ownNetworkAddress(t *testing.T) string {
	t.Helper()
	interfaceAddresses, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatalf("eigene adressen lesen: %v", err)
	}
	for _, interfaceAddress := range interfaceAddresses {
		if prefix, err := netip.ParsePrefix(interfaceAddress.String()); err == nil && prefix.Addr().Is4() && !prefix.Addr().IsLoopback() {
			return prefix.Addr().String()
		}
	}
	t.Skip("dieser rechner hat keine netzadresse")
	return ""
}

// testViewers prüft, wer den Hinweis sieht, und dass eine laufende Sperre auf der Karte Vorrang hat.
func (area *sharedAddressArea) testViewers(t *testing.T, address string) {
	area.restart(t, area.config)
	area.logInFrom(t, address, 1, 10)
	player := area.newClient(t)
	player.loginFrom(t, address, hallEmail(2), "passwort123")
	area.check(t, "Mit security.manage: Hinweis und Karte", address+"|internal"+yellowCard, area.notice(t, area.guard))
	area.check(t, "Administratoren: Hinweis, auf der Karte haben bekannte Zugangsdaten Vorrang", address+"|internal|"+cardYellow+" bekannte Zugangsdaten",
		area.notice(t, area.adminClient))
	area.check(t, "Ohne das Recht: keine Seite", "seite: 403", area.notice(t, player))
	for range 5 {
		area.anonymous.loginFrom(t, address, hallEmail(3), "falsch1234")
	}
	area.check(t, "Eine laufende Sperre hat auf der Karte Vorrang", address+"|internal|"+cardYellow+" Sperren aktiv", area.notice(t, area.guard))
}

// testSessions prüft, welche Sitzungen zählen: abgemeldete nicht mehr, und bei einer Übernahme die Adresse des echten Kontos.
func (area *sharedAddressArea) testSessions(t *testing.T, address string) {
	area.restart(t, area.config)
	area.logInFrom(t, address, 1, 9)
	tenth := area.newClient(t)
	tenth.loginFrom(t, address, hallEmail(10), "passwort123")
	area.check(t, "Zehn angemeldet: Hinweis", address+"|internal"+yellowCard, area.notice(t, area.guard))
	tenth.post(t, "/logout", nil)
	area.check(t, "Eine Person meldet sich ab: weg", noSharedAddress, area.notice(t, area.guard))

	// Zehn von zwölf sind zu wenige. Zählte die Übernahme für das übernommene Konto, wären es zehn von elf
	area.logInFrom(t, address, 10, 10)
	area.logInFrom(t, "192.168.5.20", 11, 11)
	administrator := area.newClient(t)
	administrator.loginFrom(t, "192.168.5.30", "chef@example.org", "geheim123")
	playerID := area.queryText(t, "SELECT id FROM users WHERE email = $1", hallEmail(11))
	area.check(t, "Übernahme beginnt", "303", administrator.post(t, "/admin/users/"+playerID+"/impersonate", nil).code())
	area.check(t, "… und zählt für das echte Konto", noSharedAddress, area.notice(t, area.guard))
}

// testSecureCookies prüft, dass APP_COOKIE_SECURE für beide Cookies der Anmeldung gilt.
func (area *sharedAddressArea) testSecureCookies(t *testing.T) {
	secureConfig := area.config
	secureConfig.UseSecureCookies = true
	area.restart(t, secureConfig)
	answer := area.newClient(t).post(t, "/login", formValues("email", hallEmail(1), "password", "passwort123"))
	for _, cookieName := range []string{"respawn_session", knownDevicesCookieName} {
		area.check(t, cookieName+" nur über HTTPS", "1", has(setCookieOf(answer, cookieName), "; Secure"))
	}
}
