//go:build e2e

package e2e

import (
	"bytes"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"respawn/internal/config"
	"respawn/internal/keycloak/keycloaktest"
	"respawn/internal/mail/mailtest"
	"respawn/internal/sampledata"
)

// Zwei der Hinweise unter Admin → Sicherheit; den dritten findet sampleAccountCount.
const (
	keycloakSecretNotice   = "Das Client-Secret für Keycloak ist das aus dem Entwicklungssystem."
	databasePasswordNotice = "Das Passwort der Datenbank stammt aus der Vorlage oder dem Entwicklungssystem."
)

// sampleCredentialsArea ist eine Entwicklungsdatenbank mit allen Beispieldaten, die jemand in den Betrieb übernimmt.
type sampleCredentialsArea struct {
	*suite
	config       config.Config // wie die App im Betrieb startet
	keycloakFake *keycloaktest.Server
}

// TestSampleCredentials prüft die Warnung vor veröffentlichten Zugangsdaten (Issue #284) und spielt die Anleitung aus dem Wiki durch.
// Der Test steht hier und nicht bei den anderen auf leerer Datenbank, aus demselben Grund wie TestRegistrationBeforeSetup: Er startet
// weitere Apps und muss deshalb nach TestRegression laufen.
func TestSampleCredentials(t *testing.T) {
	area := newSampleCredentialsArea(t)
	t.Run("Entwicklungssystem", area.testDevelopment)

	_, log := area.start(t, area.config)
	area.anonymous = &client{suite: area.suite, httpClient: newHTTPClient(nil)}
	area.adminClient = area.logIn(t, "admin@respawn.test", sampledata.SamplePassword)
	t.Run("Log", func(t *testing.T) { area.testLog(t, log.String()) })
	t.Run("Wer es sieht", area.testViewers)
	t.Run("Wer zählt", area.testCounting)
	t.Run("Erster Administrator", area.testFirstAdmin)
	t.Run("Übrige Testkonten", area.testOtherAccounts)
	t.Run("Client-Secret", area.testClientSecret)
	t.Run("Eigenes Keycloak", area.testOwnKeycloak)
	t.Run("Neuer Schlüssel", area.testNewSecretKey)
	t.Run("Datenbank-Passwort", area.testDatabasePassword)
}

// newSampleCredentialsArea legt die leere Datenbank an und füllt sie so wie der erste Start des Dev-Stacks, samt Keycloak.
func newSampleCredentialsArea(t *testing.T) *sampleCredentialsArea {
	t.Helper()
	s := *testSuite // eigene Adresse und Datenbank, sonst wie die laufende App
	s.section, s.db = "Bekannte Zugangsdaten", newFreshDatabase(t)
	fake := keycloaktest.NewServer()
	t.Cleanup(fake.Close)
	fake.SetClient(sampledata.SampleKeycloakClientID, sampledata.SampleKeycloakClientSecret)
	area := &sampleCredentialsArea{suite: &s, config: s.appConfig, keycloakFake: fake}
	area.config.DatabaseURL, area.config.MediaDirectory = s.db.Config().ConnString(), t.TempDir()
	area.config.Environment = "production"
	return area
}

// start startet eine App, auf der die Anfragen danach landen, und liefert Adresse und Log.
func (area *sampleCredentialsArea) start(t *testing.T, appConfig config.Config) (baseURL string, log *lockedBuffer) {
	t.Helper()
	area.baseURL, log = startAppWith(t, appConfig)
	return area.baseURL, log
}

// logIn meldet ein Konto in einem neuen Client an.
func (area *sampleCredentialsArea) logIn(t *testing.T, email, password string) *client {
	t.Helper()
	visitor := area.newClient(t)
	// Mit Testadresse: Ab drei Konten unter 127.0.0.1, dem vertrauten Proxy, warnte die Karte davor statt vor den Zugangsdaten
	area.check(t, "Anmelden: "+email, "303 /", visitor.postWithHeader(t, "/login", formValues("email", email, "password", password),
		"X-Forwarded-For", nextRegistrationAddress()).codeAndRedirect())
	return visitor
}

// sampleAccountCount findet die Zahl der Testkonten im Hinweis.
var sampleAccountCount = regexp.MustCompile(`(\S+) Testkont(?:o|en) des Entwicklungssystems`)

// findings liefert, was der Betrachter erfährt: „Testkonten|Client-Secret|Datenbank-Passwort|Zustand der Karte Sicherheit“. Ohne Hinweis
// auf Testkonten steht vorn „0“, bei einem „Ein“.
func (area *sampleCredentialsArea) findings(t *testing.T, viewer *client) string {
	t.Helper()
	page := viewer.get(t, "/admin/security")
	if page.code() != "200" {
		return "seite: " + page.code()
	}
	accountCount := "0"
	if match := sampleAccountCount.FindStringSubmatch(page.Body); match != nil {
		accountCount = match[1]
	}
	if cut := strings.LastIndex(accountCount, ">"); cut >= 0 {
		accountCount = accountCount[cut+1:]
	}
	card := overviewCard(viewer.get(t, "/admin").Body, "Sicherheit")
	state := submatches(card, `<span class="status (status--[a-z]+)">([^<]*)</span>`)
	return strings.Join([]string{accountCount, has(page.Body, keycloakSecretNotice), has(page.Body, databasePasswordNotice), strings.Join(state, " ")}, "|")
}

// Zustände der Karte, wie findings sie liefert.
const (
	cardRed    = "status--off"
	cardYellow = "status--scheduled"
	cardGreen  = "status--ok"
)

// testDevelopment prüft, dass das Entwicklungssystem vor nichts warnt, obwohl dort alles zutrifft. Dieser Start legt die Beispieldaten an.
func (area *sampleCredentialsArea) testDevelopment(t *testing.T) {
	developmentConfig := area.config
	developmentConfig.Environment, developmentConfig.ShouldCreateSampleData = "development", true
	developmentConfig.SampleKeycloakIssuerURL = area.keycloakFake.IssuerURL()
	developmentConfig.SampleKeycloakInternalURL = area.keycloakFake.IssuerURL()
	_, log := area.start(t, developmentConfig)
	admin := area.logIn(t, "admin@respawn.test", sampledata.SamplePassword)
	area.check(t, "Kein Hinweis, Karte grün", "0|0|0|"+cardGreen, area.findings(t, admin))
	area.check(t, "Keine Warnung im Log", "0", has(log.String(), "published source code"))
	area.check(t, "31 Testkonten, Keycloak eingerichtet", "31|true", area.queryText(t, "SELECT count(*) FROM users")+"|"+
		area.queryText(t, "SELECT is_enabled::text FROM keycloak_settings WHERE id = 1"))
}

// testLog prüft die drei Warnungen beim Start im Betrieb. Die Werte selbst stehen nicht darin.
func (area *sampleCredentialsArea) testLog(t *testing.T, log string) {
	var warnings []string
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, "published source code") {
			_, message, _ := strings.Cut(line, " level=")
			warnings = append(warnings, message)
		}
	}
	area.check(t, "Drei Warnungen mit dem Weg zur Anleitung", strings.Join([]string{
		`WARN msg="accounts of the sample data are active – their password is in the published source code" count=31 see=docs/betrieb/fehlersuche.md`,
		`WARN msg="the keycloak client secret is the one from the published source code" see=docs/betrieb/fehlersuche.md`,
		`WARN msg="the database password is one from the published source code" see=docs/betrieb/fehlersuche.md`,
	}, "\n"), strings.Join(warnings, "\n"))
	area.check(t, "Weder Passwort noch Client-Secret im Log", "0|0",
		has(log, sampledata.SamplePassword)+"|"+has(log, sampledata.SampleKeycloakClientSecret))
}

// testViewers prüft, dass nur Administratoren etwas erfahren, auch nicht über die Daten der Seite.
func (area *sampleCredentialsArea) testViewers(t *testing.T) {
	area.check(t, "Administrator: alle drei Hinweise, Karte rot", "31|1|1|"+cardRed, area.findings(t, area.adminClient))
	area.check(t, "Karte nennt den Grund", "1", has(overviewCard(area.adminClient.get(t, "/admin").Body, "Sicherheit"), ">bekannte Zugangsdaten<"))
	area.check(t, "Der Link führt zu den Testkonten", "200|1", area.adminClient.get(t, "/admin/users?q=%40respawn.test").code()+"|"+
		has(area.adminClient.get(t, "/admin/security").Body, `href="/admin/users?q=%40respawn.test"`))
	guard, _ := area.createAccountWithRole(t, "Nur Wache", "Nurwache", "nurwache@example.org", "admin.access", "security.manage")
	area.check(t, "Nur security.manage: kein Hinweis, Karte grün", "0|0|0|"+cardGreen, area.findings(t, guard))

	// Ein Layout, das alle Daten der Seite ausgibt: Auch dort steht für die Wache nichts
	dumpConfig := area.config
	dumpConfig.TemplateOverrides = fstest.MapFS{"layouts/dump.html": {Data: []byte(`{{define "base"}}<!doctype html>{{template "html_start" .}}` +
		`{{template "head_assets" .}}{{template "impersonation_bar" .}}<pre class="dump">{{printf "%+v" .Data}}</pre>{{template "site_main" .}}{{end}}`)}}
	normalURL := area.baseURL
	dumpURL, _ := area.start(t, dumpConfig)
	area.baseURL = normalURL
	dumpSuite := *area.suite
	dumpSuite.baseURL = dumpURL
	dataOf := func(viewer *client, path string) string {
		onDumpApp := &client{suite: &dumpSuite, httpClient: viewer.httpClient}
		return strings.Join(submatches(onDumpApp.get(t, path).Body, `(?s)<pre class="dump">(.*?)</pre>`), "")
	}
	const pagePath = "/admin/security"
	area.check(t, "Daten der Seite: Administrator ja, Wache nein", "1|1", has(dataOf(area.adminClient, pagePath),
		"KnownCredentials:{ActiveSampleAccounts:31 IsKeycloakSecretKnown:true IsDatabasePasswordKnown:true}")+"|"+has(dataOf(guard, pagePath),
		"KnownCredentials:{ActiveSampleAccounts:0 IsKeycloakSecretKnown:false IsDatabasePasswordKnown:false}"))
	area.check(t, "Daten der Übersicht ebenso", "1|0", has(dataOf(area.adminClient, "/admin"), "bekannte Zugangsdaten")+"|"+
		has(dataOf(guard, "/admin"), "bekannte Zugangsdaten"))
}

// testCounting prüft, welche Konten zählen.
func (area *sampleCredentialsArea) testCounting(t *testing.T) {
	countAfter := func(sql string, args ...any) string {
		area.exec(t, sql, args...)
		count, _, _ := strings.Cut(area.findings(t, area.adminClient), "|")
		return count
	}
	area.registerPlayer(t, "Scherz", "scherz@respawn.test")
	area.check(t, "Selbst registriertes @respawn.test zählt nicht", "scherz@respawn.test|31",
		area.queryText(t, "SELECT email FROM users WHERE nickname = 'Scherz'")+"|"+countAfter("SELECT 1"))
	area.check(t, "Bestätigte Adresse mit ähnlicher Endung zählt nicht", "31|31",
		countAfter("UPDATE users SET email = 'scherz@respawn.test.example.org', email_confirmed_at = now() WHERE nickname = 'Scherz'")+"|"+
			countAfter("UPDATE users SET email = 'scherz@nichtrespawn.test' WHERE nickname = 'Scherz'"))
	area.check(t, "Großbuchstaben zählen mit", "31", countAfter("UPDATE users SET email = 'ORGA01@RESPAWN.TEST' WHERE email = 'orga01@respawn.test'"))

	// Aus dem Beispiel-Realm: Das Konto entsteht erst mit dem ersten Login
	area.keycloakFake.AddUser(keycloaktest.User{Email: "keycloak01@respawn.test", Password: sampledata.SamplePassword, FirstName: "Kim", LastName: "Cloak",
		IsEnabled: true, IsEmailVerified: true})
	firstLogin := area.newClient(t).postWithHeader(t, "/login", formValues("email", "keycloak01@respawn.test", "password", sampledata.SamplePassword),
		"X-Forwarded-For", nextRegistrationAddress())
	area.check(t, "Erster Login aus dem Beispiel-Realm zählt", "303 /account/complete|32", firstLogin.codeAndRedirect()+"|"+countAfter("SELECT 1"))
}

// testFirstAdmin spielt den Teil der Anleitung für admin@respawn.test durch: erst das Passwort, dann die Adresse, ohne und mit
// Bestätigungspflicht.
func (area *sampleCredentialsArea) testFirstAdmin(t *testing.T) {
	const newPassword = "eigenes-passwort-1"
	adminID := area.queryText(t, "SELECT id FROM users WHERE is_first_admin")
	area.check(t, "Er lässt sich weder löschen noch sperren", "409|1", area.adminClient.deleteHTMX(t, "/admin/users/"+adminID).code()+"|"+
		area.queryText(t, "SELECT is_active::int FROM users WHERE is_first_admin"))
	changePassword := func(from, to string) string {
		return area.adminClient.postHTMX(t, "/account/password", formValues("current_password", from, "password", to, "password_confirm", to)).code()
	}
	changeEmail := func(email string) response {
		return area.adminClient.postHTMX(t, "/account/email", formValues("email", email, "email_confirm", email, "current_password", newPassword))
	}

	// ---------- Ohne Bestätigungspflicht ----------
	area.check(t, "1. Neues Passwort: Der Hinweis bleibt, solange die Adresse bleibt", "200|32|1|1|"+cardRed,
		changePassword(sampledata.SamplePassword, newPassword)+"|"+area.findings(t, area.adminClient))
	area.check(t, "… das veröffentlichte gilt nicht mehr", "401",
		area.newClient(t).post(t, "/login", formValues("email", "admin@respawn.test", "password", sampledata.SamplePassword)).code())
	area.check(t, "2. Eigene Adresse: ein Testkonto weniger", "200|31|1|1|"+cardRed, changeEmail("chef@example.org").code()+"|"+area.findings(t, area.adminClient))

	// ---------- Mit Bestätigungspflicht ----------
	area.exec(t, "UPDATE users SET email = 'admin@respawn.test', email_confirmed_at = now() WHERE is_first_admin")
	mails, err := mailtest.NewServer(mailtest.Options{})
	if err != nil {
		t.Fatalf("fake-smtp starten: %v", err)
	}
	defer mails.Close()
	confirmation := &emailChangeArea{suite: area.suite, mails: mails}
	confirmation.setPublicURL(t, confirmationPublicURL)
	confirmation.saveMailSettings(t, true, true)
	area.check(t, "Mit Pflicht nur vorgemerkt: Der Hinweis bleibt", "chef@example.org|32|1|1|"+cardRed,
		notedIn(changeEmail("chef@example.org").Body)+"|"+area.findings(t, area.adminClient))
	confirmation.confirm(t, area.anonymous, confirmation.latestToken(t, "chef@example.org"))
	area.adminClient = area.logIn(t, "chef@example.org", newPassword) // der Klick in einem anderen Browser meldet überall ab
	area.check(t, "… und verschwindet mit dem Klick", "chef@example.org|31",
		area.queryText(t, "SELECT email FROM users WHERE is_first_admin")+"|"+strings.SplitN(area.findings(t, area.adminClient), "|", 2)[0])
	confirmation.saveMailSettings(t, false, false)
}

// testOtherAccounts sperrt die übrigen Testkonten, auch wenn Keycloak nicht erreichbar ist. Löschen lassen sich verknüpfte dann nicht.
func (area *sampleCredentialsArea) testOtherAccounts(t *testing.T) {
	area.keycloakFake.SetUnavailable(true)
	defer area.keycloakFake.SetUnavailable(false)
	accountID := func(mailbox string) string {
		return area.queryText(t, "SELECT id FROM users WHERE email = $1", mailbox+"@respawn.test")
	}
	lock := func(mailbox string) string {
		id := accountID(mailbox)
		return has(area.adminClient.saveLoaded(t, "/admin/users/"+id, withValues(profileForm("Gesperrt"+id, mailbox+"@respawn.test"), "password", "")).
			header("HX-Trigger"), "gespeichert") + "|" + area.queryText(t, "SELECT is_active::int FROM users WHERE id = $1", id)
	}
	area.check(t, "Lokales Testkonto sperren", "1|0", lock("teilnehmer01"))
	area.check(t, "Verknüpftes löschen, Keycloak nicht erreichbar: abgelehnt", "503|1",
		area.adminClient.deleteHTMX(t, "/admin/users/"+accountID("orga06")).code()+"|"+area.queryText(t, "SELECT is_active::int FROM users WHERE email = 'orga06@respawn.test'"))
	area.check(t, "… sperren geht", "1|0", lock("orga06"))
	area.check(t, "Gesperrte zählen nicht", "29|1|1|"+cardRed, area.findings(t, area.adminClient))
	area.exec(t, "UPDATE users SET is_active = false WHERE lower(email) LIKE '%@respawn.test' AND lower(email) <> 'orga02@respawn.test'")
	area.check(t, "Eines übrig: Einzahl", "Ein|1|1|"+cardRed, area.findings(t, area.adminClient))
	lock("orga02")
	area.check(t, "Alle gesperrt: Der Satz ist ohne Neustart weg", "0|1|1|"+cardRed, area.findings(t, area.adminClient))
}

// testClientSecret prüft den Teil der Anleitung für Keycloak.
func (area *sampleCredentialsArea) testClientSecret(t *testing.T) {
	save := func(form url.Values) string {
		return area.adminClient.postHTMX(t, "/admin/settings/keycloak", form).header("HX-Redirect") + "|" + area.findings(t, area.adminClient)
	}
	const saved = "/admin/settings/keycloak|"
	connection := formValues("issuer_url", area.keycloakFake.IssuerURL(), "internal_url", area.keycloakFake.IssuerURL(), "client_id", sampledata.SampleKeycloakClientID,
		"is_account_sync_enabled", "on", "group_parent_name", "Respawn")
	area.check(t, "Anbindung ausschalten genügt nicht", saved+"0|1|1|"+cardRed, save(connection))

	area.keycloakFake.SetClient(sampledata.SampleKeycloakClientID, "eigenes-secret")
	area.check(t, "Neues Secret eintragen: Der Satz ist weg, nur das Datenbank-Passwort bleibt", saved+"0|0|1|"+cardYellow,
		save(withValues(connection, "is_enabled", "on", "client_secret", "eigenes-secret")))
	area.check(t, "… die Verbindung steht", "0", has(area.adminClient.postHTMX(t, "/admin/settings/keycloak/test", nil).Body, "nicht erreichbar"))

	area.check(t, "Wieder das veröffentlichte: Der Satz ist zurück", saved+"0|1|1|"+cardRed,
		save(withValues(connection, "is_enabled", "on", "client_secret", sampledata.SampleKeycloakClientSecret)))
	area.check(t, "Keycloak gibt es nicht mehr: Verbindung leeren genügt", saved+"0|0|1|"+cardYellow, save(formValues("issuer_url", "", "internal_url", "", "client_id", "")))
	area.check(t, "… Secret und interne Adresse sind auch aus der Datenbank weg", "|",
		area.queryText(t, "SELECT client_secret_encrypted || '|' || internal_url FROM keycloak_settings WHERE id = 1"))
}

// testOwnKeycloak trägt zuletzt das eigene Keycloak ein, nach dem Leeren der alten Verbindung. Vor dem Sperren legte der Abgleich dort jedes
// Testkonto mit Team-Rolle an, und dessen bekanntes Passwort öffnete auch andere Apps. Deshalb steht dieser Schritt in der Anleitung erst danach.
func (area *sampleCredentialsArea) testOwnKeycloak(t *testing.T) {
	var deletions []string
	for _, mailbox := range []string{"orga07", "orga08", "orga09", "orga10"} {
		id := area.queryText(t, "SELECT id FROM users WHERE email = $1 AND keycloak_subject IS NOT NULL", mailbox+"@respawn.test")
		deletions = append(deletions, area.adminClient.deleteHTMX(t, "/admin/users/"+id).header("HX-Redirect"))
	}
	area.check(t, "Ohne Anbindung lassen sich auch verknüpfte Testkonten löschen", strings.Repeat("/admin/users ", 4)+"|0",
		strings.Join(deletions, " ")+" |"+area.queryText(t, "SELECT count(*) FROM users WHERE keycloak_subject IS NOT NULL"))

	ownKeycloak := keycloaktest.NewServer()
	defer ownKeycloak.Close()
	ownKeycloak.SetClient("respawn", "eigenes-secret")
	area.adminClient.postHTMX(t, "/admin/settings/keycloak", formValues("is_enabled", "on", "issuer_url", ownKeycloak.IssuerURL(), "client_id", "respawn",
		"client_secret", "eigenes-secret", "is_account_sync_enabled", "on", "group_parent_name", "Respawn"))
	area.adminClient.postHTMX(t, "/admin/settings/keycloak/sync", nil)
	_, hasGroup := ownKeycloak.GroupByPath("/Respawn/Orga")
	area.check(t, "Der Abgleich lief, kein Testkonto kam ins eigene Keycloak", "true|0", fmt.Sprintf("%t|%d", hasGroup, len(ownKeycloak.Users())))
	area.check(t, "… und er meldet kein Problem", "0", has(overviewCard(area.adminClient.get(t, "/admin").Body, "Keycloak"), "Problem"))
}

// testNewSecretKey wechselt APP_SECRET_KEY wie in der Anleitung zum Entwicklungsschlüssel. Danach muss sich die Meldung „nicht lesbar“ auch für
// Verbindungen beseitigen lassen, die niemand mehr benutzt.
func (area *sampleCredentialsArea) testNewSecretKey(t *testing.T) {
	mailServer := formValues("host", "mail.example.org", "port", "587", "encryption", "starttls", "from_address", "lan@example.org", "from_name", "Respawn")
	paypalAccess := formValues("mode", "sandbox", "client_id", "eigene-client-id")
	area.adminClient.postHTMX(t, "/admin/settings/mail", withValues(mailServer, "username", "respawn", "password", "geheim"))
	area.adminClient.postHTMX(t, "/admin/settings/paypal", withValues(paypalAccess, "client_secret", "geheim"))
	unreadable := func() string { return overviewValue(area.adminClient.get(t, "/admin").Body, "System", "Zugangsdaten") }
	area.check(t, "Vorher ist alles lesbar", "", unreadable())

	area.config.SecretKey = bytes.Repeat([]byte{7}, 32)
	area.start(t, area.config)
	area.check(t, "Neuer Schlüssel: Die Karte nennt alle drei", "nicht lesbar: E-Mail, PayPal, Keycloak (APP_SECRET_KEY geändert?)", unreadable())
	area.adminClient.postHTMX(t, "/admin/settings/keycloak", formValues("issuer_url", "", "client_id", ""))
	area.check(t, "Keycloak geleert", "nicht lesbar: E-Mail, PayPal (APP_SECRET_KEY geändert?)", unreadable())
	mailPage, paypalPage := area.adminClient.get(t, "/admin/settings/mail").Body, area.adminClient.get(t, "/admin/settings/paypal").Body
	area.check(t, "Beide Formulare bieten das Entfernen an und sagen, warum", "1|1|1|1", has(mailPage, `name="should_remove_password"`)+"|"+
		has(paypalPage, `name="should_remove_client_secret"`)+"|"+has(mailPage, "gespeichert, aber nicht mehr lesbar")+"|"+has(paypalPage, "gespeichert, aber nicht mehr lesbar"))
	area.adminClient.postHTMX(t, "/admin/settings/mail", withValues(mailServer, "should_remove_password", "on"))
	area.adminClient.postHTMX(t, "/admin/settings/paypal", withValues(paypalAccess, "should_remove_client_secret", "on"))
	area.check(t, "Entfernt: keine Meldung mehr", "", unreadable())
}

// testDatabasePassword startet die App mit einem eigenen Datenbank-Benutzer neu: Danach ist nichts mehr zu melden.
func (area *sampleCredentialsArea) testDatabasePassword(t *testing.T) {
	databaseURL, err := url.Parse(area.config.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	roleName := strings.TrimPrefix(databaseURL.Path, "/") + "_owner"
	area.exec(t, fmt.Sprintf("CREATE ROLE %s LOGIN PASSWORD 'eigenes-passwort'", roleName))
	area.exec(t, fmt.Sprintf("GRANT %s TO %s", databaseURL.User.Username(), roleName))
	t.Cleanup(func() { area.exec(t, "DROP ROLE "+roleName) })
	databaseURL.User = url.UserPassword(roleName, "eigenes-passwort")
	ownConfig := area.config
	ownConfig.DatabaseURL = databaseURL.String()
	_, log := area.start(t, ownConfig)
	area.check(t, "Kein Hinweis mehr, Karte grün", "0|0|0|"+cardGreen, area.findings(t, area.adminClient))
	area.check(t, "… auch die Überschrift fehlt", "0", has(area.adminClient.get(t, "/admin/security").Body, "Bekannte Zugangsdaten"))
	area.check(t, "Keine Warnung im Log", "0", has(log.String(), "published source code"))
}
