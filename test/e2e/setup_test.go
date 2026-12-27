//go:build e2e

package e2e

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"testing"

	"respawn/internal/app"
)

// testSetup prüft Ersteinrichtung (legt den Administrator chef@example.org an),
// Login, Logout, Rücksprung nach dem Login, Login-Sperre und die Umleitung
// anonymer Besucher aus dem Admin-Bereich.
func (s *suite) testSetup(t *testing.T) {
	anonymous := s.anonymous
	s.adminClient = s.newClient(t)
	admin := s.adminClient

	// ---------- Ersteinrichtung ----------
	s.check(t, "Setup-Formular", "200", anonymous.get(t, "/setup").code())
	s.check(t, "Setup: Passwort zu kurz", "422",
		anonymous.post(t, "/setup", formValues("password", "kurz", "password_confirm", "kurz")).code())
	s.check(t, "Setup: Wiederholung falsch", "1",
		has(anonymous.post(t, "/setup", formValues("password", "geheim123", "password_confirm", "anders123")).Body, "stimmen nicht überein"))
	s.check(t, "Setup legt Admin an", "303 /admin",
		admin.post(t, "/setup", withValues(profileForm("Chef", "chef@example.org"), "password", "geheim123", "password_confirm", "geheim123")).codeAndRedirect())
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
	application, err := app.New(context.Background(), freshConfig, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("app auf leerer datenbank starten: %v", err)
	}
	defer application.Close()
	server := httptest.NewServer(application.Handler)
	defer server.Close()
	s.baseURL = server.URL
	visitor := s.newClient(t)
	form := withValues(profileForm("Erster", "erster@example.org"), "password", "passwort123", "password_confirm", "passwort123")

	s.check(t, "Kein Konto: Formular führt zur Ersteinrichtung", "303 /setup", visitor.get(t, "/register").codeAndRedirect())
	// Ohne Stempel und mit gefülltem Honeypot: Die Umleitung kommt vor den Fallen, es entsteht auch kein Vorfall
	s.check(t, "Kein Konto: Registrieren ebenso", "303 /setup|303 /setup", visitor.register(t, form).codeAndRedirect()+"|"+
		visitor.post(t, "/register", withValues(form, "website", "https://spam.example")).codeAndRedirect())
	s.check(t, "… weder Konto noch Vorfall", "0|0", s.queryText(t, "SELECT count(*) FROM users")+"|"+
		s.queryText(t, "SELECT count(*) FROM security_incidents"))

	s.check(t, "Ersteinrichtung geht danach", "303 /admin", visitor.post(t, "/setup", form).codeAndRedirect())
	s.check(t, "… und die Registrierung ist offen", "200|303 /", s.newClient(t).get(t, "/register").code()+"|"+
		s.newClient(t).register(t, withValues(profileForm("Zweiter", "zweiter@example.org"), "password", "passwort123",
			"password_confirm", "passwort123")).codeAndRedirect())
}
