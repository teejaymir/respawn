//go:build e2e

package e2e

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"respawn/internal/app"
)

// Meldungen am Feld „Einrichtungscode“.
const (
	setupCodeMissingMessage = "Bitte gib den Einrichtungscode aus dem Log ein."
	setupCodeWrongMessage   = "Dieser Einrichtungscode stimmt nicht. Es gilt der letzte im Log."
)

// setupCodePattern findet den Code in der Log-Zeile, mit der die App ohne Konto startet.
var setupCodePattern = regexp.MustCompile(`msg="no users yet – initial setup at /setup" setup_code=([A-Z2-7]{4}(?:-[A-Z2-7]{4}){3})\n`)

// readSetupCode liefert den Einrichtungscode aus dem Log einer App, bei mehreren Starts den letzten.
func readSetupCode(t *testing.T, logText string) string {
	t.Helper()
	matches := setupCodePattern.FindAllStringSubmatch(logText, -1)
	if matches == nil {
		t.Fatal("kein einrichtungscode im log")
	}
	return matches[len(matches)-1][1]
}

// testSetup prüft Ersteinrichtung (legt den Administrator chef@example.org an),
// Login, Logout, Rücksprung nach dem Login, Login-Sperre und die Umleitung
// anonymer Besucher aus dem Admin-Bereich.
func (s *suite) testSetup(t *testing.T) {
	anonymous := s.anonymous
	s.adminClient = s.newClient(t)
	admin := s.adminClient

	// ---------- Ersteinrichtung ----------
	s.check(t, "Setup-Formular", "200", anonymous.get(t, "/setup").code())
	setupCode := s.testSetupCode(t)
	created := admin.post(t, "/setup", setupForm(strings.ToLower(strings.ReplaceAll(setupCode, "-", " "))))
	s.check(t, "Setup legt Admin an, Code klein und ohne Bindestriche", "303 /admin", created.codeAndRedirect())
	s.check(t, "… und macht das Gerät bekannt", "1", boolText(knownDevicesCookiePattern.MatchString(setCookieOf(created, knownDevicesCookieName))))
	secondAdmin := withValues(profileForm("Zweiter Chef", "zweiter-chef@example.org"), "password", "geheim123", "password_confirm", "geheim123",
		"setup_code", setupCode)
	s.check(t, "Derselbe Code danach: Anmeldung, kein zweites Konto", "303 /login|1",
		anonymous.post(t, "/setup", secondAdmin).codeAndRedirect()+"|"+s.queryText(t, "SELECT count(*) FROM users"))
	s.check(t, "Setup danach gesperrt", "303", anonymous.get(t, "/setup").code())
	s.check(t, "Admin hat Superuser-Rolle", "Administrator",
		s.queryText(t, "SELECT r.name FROM users u JOIN user_roles ur ON ur.user_id=u.id JOIN roles r ON r.id=ur.role_id WHERE u.email='chef@example.org'"))
	s.check(t, "Admin-Bereich", "200", admin.get(t, "/admin").code())

	// ---------- Login und Logout ----------
	s.check(t, "Logout", "303", admin.post(t, "/logout", nil).code())
	s.check(t, "nach Logout → Login", "303", admin.get(t, "/admin").code())
	s.check(t, "falsches Passwort", "401",
		anonymous.post(t, "/login", formValues("email", "chef@example.org", "password", "falsch")).code())
	s.check(t, "Login mit E-Mail in Großschreibung", "303",
		admin.post(t, "/login", formValues("email", "CHEF@EXAMPLE.ORG", "password", "geheim123")).code())
	s.check(t, "Login ohne E-Mail (früher Benutzername) abgelehnt", "401",
		anonymous.post(t, "/login", formValues("email", "chef", "password", "geheim123")).code())
	s.check(t, "Login-Formular fragt E-Mail", "1", has(anonymous.get(t, "/login").Body, `name="email" type="email"`))
	s.check(t, "Rücksprung nach Login", "/management/news",
		anonymous.post(t, "/login", formValues("email", "chef@example.org", "password", "geheim123", "return_to", "/management/news")).redirectURL())
	s.check(t, "kein fremder Rücksprung", "/",
		anonymous.post(t, "/login", formValues("email", "chef@example.org", "password", "geheim123", "return_to", "//evil.example")).redirectURL())

	// ---------- Login-Sperre und anonyme Zugriffe ----------
	for i := 0; i < 5; i++ {
		anonymous.post(t, "/login", formValues("email", "sperre@example.org", "password", "x"))
	}
	s.check(t, "Login-Sperre nach 5 Fehlversuchen", "429",
		anonymous.post(t, "/login", formValues("email", "sperre@example.org", "password", "x")).code())
	// Die Sperre gilt je E-Mail und Client-Adresse: ein anderer Besucher (X-Forwarded-For
	// vom vertrauten Proxy 127.0.0.1) ist nicht gesperrt, die gesperrte Adresse weiter.
	s.check(t, "Login-Sperre gilt nicht für andere Client-Adresse", "401",
		anonymous.postWithHeader(t, "/login", formValues("email", "sperre@example.org", "password", "x"), "X-Forwarded-For", "203.0.113.20").code())
	s.check(t, "Login-Sperre bleibt für die gesperrte Adresse", "429",
		anonymous.post(t, "/login", formValues("email", "sperre@example.org", "password", "x")).code())
	anonymous.getWithHeader(t, "/", "X-Forwarded-For", "198.51.100.7")
	s.check(t, "Protokoll nennt die Client-Adresse", "1", has(appLog.String(), "client=198.51.100.7"))
	s.check(t, "Anonym: Admin → Login mit Rücksprung", "/login?return_to=%2Fadmin%2Fusers",
		anonymous.get(t, "/admin/users").redirectURL())
	s.check(t, "Anonym HTMX: HX-Redirect", "/login?return_to=%2F",
		anonymous.postHTMX(t, "/management/news", nil).header("HX-Redirect"))
}

// setupForm sind gültige Angaben für die Ersteinrichtung mit diesem Einrichtungscode.
func setupForm(setupCode string) url.Values {
	return withValues(profileForm("Chef", "chef@example.org"), "password", "geheim123", "password_confirm", "geheim123", "setup_code", setupCode)
}

// testSetupCode prüft, dass nur der Code aus dem Log der App das erste Konto anlegt: Sonst würde Administrator, wer eine neue
// Installation zuerst findet. Liefert den Code; danach gibt es noch kein Konto.
func (s *suite) testSetupCode(t *testing.T) string {
	anonymous := s.anonymous
	const wrongCode = "AAAA-BBBB-CCCC-DDDD"
	userCount := func() string { return s.queryText(t, "SELECT count(*) FROM users") }
	// submit schickt die Angaben ab und liefert "422|1|0": Status, ob die Meldung dasteht und wie viele Konten es gibt
	submit := func(form url.Values, message string) string {
		answer := anonymous.post(t, "/setup", form)
		return answer.code() + "|" + has(answer.Body, message) + "|" + userCount()
	}

	// ---------- Ohne den Code ----------
	// Steht vor dem Lesen des Logs: Ohne die Prüfung entstünde schon hier ein Administrator
	s.check(t, "Setup ohne Code → Feldfehler, kein Konto", "422|1|0", submit(setupForm(""), setupCodeMissingMessage))
	s.check(t, "Setup mit falschem Code → Feldfehler, kein Konto", "422|1|0", submit(setupForm(wrongCode), setupCodeWrongMessage))
	s.check(t, "… geprüft vor dem Hashen: auch unter Volllast kein 503", "422|0", whileBusy(func() response {
		return anonymous.post(t, "/setup", setupForm(wrongCode))
	}))
	s.check(t, "… Zeile im Log ohne die Eingabe", "1|0",
		has(appLog.String(), `level=WARN msg="initial setup refused" reason="wrong setup code"`)+"|"+has(appLog.String(), wrongCode))
	injected := anonymous.post(t, "/setup", setupForm(`"><script>alert(1)</script>`))
	s.check(t, "Setup: Markup im Code erscheint nur escaped", "422|0|1", injected.code()+"|"+has(injected.Body, "<script>alert(1)")+"|"+
		has(injected.Body, "&lt;script&gt;alert(1)"))
	s.check(t, "Setup: zu langer Code und ungültige Zeichen → Feldfehler", "422|1|0 422|1|0",
		submit(setupForm(strings.Repeat("A", 5000)), setupCodeWrongMessage)+" "+submit(setupForm("AAAA\x00\xff"), setupCodeWrongMessage))

	// ---------- Richtiger Code, andere Fehler ----------
	setupCode := readSetupCode(t, appLog.String())
	shortPassword, differentPassword := setupForm(setupCode), setupForm(setupCode)
	shortPassword.Set("password", "kurz")
	shortPassword.Set("password_confirm", "kurz")
	differentPassword.Set("password_confirm", "anders123")
	s.check(t, "Setup: Passwort zu kurz", "422|1|0", submit(shortPassword, "Das Passwort muss mindestens 8 Zeichen lang sein."))
	different := anonymous.post(t, "/setup", differentPassword)
	s.check(t, "Setup: Wiederholung falsch", "422|1|0", different.code()+"|"+has(different.Body, "stimmen nicht überein")+"|"+userCount())
	s.check(t, "… Code bleibt stehen, Passwort nicht, kein Zwischenspeicher", "1|0|no-store",
		has(different.Body, `value="`+setupCode+`"`)+"|"+has(different.Body, "geheim123")+"|"+different.header("Cache-Control"))
	return setupCode
}

// TestRegistrationBeforeSetup prüft die Registrierung, solange es noch kein Konto gibt: Sie führt zur Ersteinrichtung. Ein
// Konto ohne Administrator würde diese sonst für immer verschließen (/setup leitet dann zum Login), und niemand käme mehr
// in die Verwaltung.
//
// Der Test steht hier und nicht bei den anderen auf leerer Datenbank (fresh_database_test.go), weil er eine zweite App
// startet: Die Datumsformate der Seiten gelten je Prozess und kommen von der zuletzt gestarteten. Go führt die Tests nach
// Dateinamen aus, so läuft er nach TestRegression.
func TestRegistrationBeforeSetup(t *testing.T) {
	s := *testSuite // eigene Adresse und Datenbank, sonst wie die laufende App
	s.section, s.db = "Registrierung vor der Ersteinrichtung", newFreshDatabase(t)
	freshConfig := s.appConfig
	freshConfig.DatabaseURL, freshConfig.MediaDirectory = s.db.Config().ConnString(), t.TempDir()
	// start startet eine App auf dieser Datenbank und liefert Adresse und Log
	start := func() (baseURL string, log *lockedBuffer) {
		log = &lockedBuffer{}
		application, err := app.New(context.Background(), freshConfig, slog.New(slog.NewTextHandler(log, nil)))
		if err != nil {
			t.Fatalf("app auf leerer datenbank starten: %v", err)
		}
		t.Cleanup(application.Close)
		server := httptest.NewServer(application.Handler)
		t.Cleanup(server.Close)
		return server.URL, log
	}
	_, firstLog := start()
	baseURL, log := start()
	s.baseURL = baseURL
	visitor := s.newClient(t)
	form := withValues(profileForm("Erster", "erster@example.org"), "password", "passwort123", "password_confirm", "passwort123")

	s.check(t, "Kein Konto: Formular führt zur Ersteinrichtung", "303 /setup", visitor.get(t, "/register").codeAndRedirect())
	// Ohne Stempel und mit gefülltem Honeypot: Die Umleitung kommt vor den Fallen, es entsteht auch kein Vorfall
	s.check(t, "Kein Konto: Registrieren ebenso", "303 /setup|303 /setup", visitor.register(t, form).codeAndRedirect()+"|"+
		visitor.post(t, "/register", withValues(form, "website", "https://spam.example")).codeAndRedirect())
	s.check(t, "… weder Konto noch Vorfall", "0|0", s.queryText(t, "SELECT count(*) FROM users")+"|"+
		s.queryText(t, "SELECT count(*) FROM security_incidents"))

	// ---------- Der Code gilt für einen Start ----------
	oldCode, setupCode := readSetupCode(t, firstLog.String()), readSetupCode(t, log.String())
	refused := visitor.post(t, "/setup", withValues(form, "setup_code", oldCode))
	s.check(t, "Code eines früheren Starts gilt nicht mehr", "0|422|1|0", boolText(oldCode == setupCode)+"|"+refused.code()+"|"+
		has(refused.Body, setupCodeWrongMessage)+"|"+s.queryText(t, "SELECT count(*) FROM users"))
	s.check(t, "Ersteinrichtung geht mit dem neuen", "303 /admin", visitor.post(t, "/setup", withValues(form, "setup_code", setupCode)).codeAndRedirect())
	_, laterLog := start()
	s.check(t, "Start mit Konto schreibt keinen Code ins Log", "0|0", has(laterLog.String(), "setup_code")+"|"+has(laterLog.String(), "no users yet"))
	s.check(t, "… und die Registrierung ist offen", "200|303 /", s.newClient(t).get(t, "/register").code()+"|"+
		s.newClient(t).register(t, withValues(profileForm("Zweiter", "zweiter@example.org"), "password", "passwort123",
			"password_confirm", "passwort123")).codeAndRedirect())
}
