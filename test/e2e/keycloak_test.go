//go:build e2e

package e2e

// Bereich „Keycloak“: Einstellungen unter Admin → Keycloak (Rechte, Menü, Formularfehler),
// verschlüsselte Ablage des Client-Secrets, Verbindungstest und die transparente Anmeldung
// gegen einen Fake-Keycloak (nur Team-Mitglieder gehören nach Keycloak: Teilnehmer bleiben
// lokal, neue Nutzer, Wandern lokaler Konten, lokale Kopie, Mein Konto).

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"respawn/internal/auth"
	"respawn/internal/keycloak"
	"respawn/internal/keycloak/keycloaktest"
	"respawn/internal/secrets"
)

// blockAdminRequest hält im Fake alle Anfragen an die Admin-API mit dieser Methode auf, deren Pfad so endet, bis release aufgerufen
// wird. reached schließt sich, sobald die erste wartet. Danach mit FailAdminRequests(nil) aufräumen.
func blockAdminRequest(fake *keycloaktest.Server, method, pathSuffix string) (reached <-chan struct{}, release func()) {
	isReached, isReleased := make(chan struct{}), make(chan struct{})
	var reachedOnce, releaseOnce sync.Once
	fake.FailAdminRequests(func(requestMethod, apiPath string) int {
		if requestMethod == method && strings.HasSuffix(apiPath, pathSuffix) {
			reachedOnce.Do(func() { close(isReached) })
			<-isReleased
		}
		return 0
	})
	return isReached, func() { releaseOnce.Do(func() { close(isReleased) }) }
}

// testKeycloak prüft Zugriff, Menüpunkt, Validierung, die verschlüsselte Ablage des
// Secrets (nie im Klartext, nie in der Seite) und den Verbindungstest gegen einen
// Port, auf dem niemand lauscht.
func (s *suite) testKeycloak(t *testing.T) {
	admin, orga, anonymous := s.adminClient, s.orgaClient, s.anonymous
	if admin == nil || orga == nil || anonymous == nil {
		t.Fatalf("sitzungen fehlen – vorige bereiche fehlgeschlagen")
	}
	const secret = "super-geheim"

	// ---------- Zugriff und Menü ----------
	s.check(t, "Admin: Seite", "200", admin.get(t, "/admin/settings/keycloak").code())
	s.check(t, "Orga: Seite verboten", "403", orga.get(t, "/admin/settings/keycloak").code())
	s.check(t, "Orga: Speichern verboten", "403", orga.postHTMX(t, "/admin/settings/keycloak", formValues("issuer_url", "http://x/realms/y")).code())
	s.check(t, "Orga: Test verboten", "403", orga.postHTMX(t, "/admin/settings/keycloak/test", nil).code())
	s.check(t, "Anonym: Login-Weiterleitung", "/login?return_to=%2Fadmin%2Fsettings%2Fkeycloak", anonymous.get(t, "/admin/settings/keycloak").redirectURL())
	s.check(t, "Admin-Menü: Keycloak (Admin ja, Orga nein)", "1|0",
		has(admin.get(t, "/admin").Body, `href="/admin/settings/keycloak"`)+"|"+has(orga.get(t, "/admin").Body, `href="/admin/settings/keycloak"`))
	s.check(t, "Seite: Secret-Hinweis ohne Wert, kein Schlüssel-Alarm", "1|0",
		has(admin.get(t, "/admin/settings/keycloak").Body, "noch nicht gesetzt")+"|"+has(admin.get(t, "/admin/settings/keycloak").Body, "APP_SECRET_KEY</code> ist nicht gesetzt"))

	// ---------- Formularfehler ----------
	invalid := admin.postHTMX(t, "/admin/settings/keycloak", formValues("is_enabled", "on", "issuer_url", "nicht-eine-url"))
	s.check(t, "Ungültige Issuer-URL (HTMX 200, Fehlertext, Client-ID fehlt)", "200|1|1",
		invalid.code()+"|"+has(invalid.Body, "Bitte eine gültige Adresse")+"|"+has(invalid.Body, "Bitte die Client-ID angeben"))
	s.check(t, "… ohne HTMX 422", "422",
		admin.post(t, "/admin/settings/keycloak", formValues("is_enabled", "on", "issuer_url", "nicht-eine-url")).code())
	s.check(t, "… nichts gespeichert", "|false", s.queryText(t, "SELECT issuer_url||'|'||is_enabled FROM keycloak_settings WHERE id=1"))
	tooLong := admin.postHTMX(t, "/admin/settings/keycloak", formValues("issuer_url", "https://"+strings.Repeat("a", 500)+".example.org"))
	s.check(t, "Zu lange Issuer-URL", "1", has(tooLong.Body, "Höchstens 500 Zeichen"))
	enabledWithoutSecret := admin.postHTMX(t, "/admin/settings/keycloak", formValues("is_enabled", "on", "issuer_url", "http://127.0.0.1:9/realms/test", "client_id", "respawn"))
	s.check(t, "Aktivieren ohne Secret", "1", has(enabledWithoutSecret.Body, "Bitte das Client-Secret angeben"))

	// Zeichen, die PostgreSQL ablehnt oder die niemand sieht: Meldung am Feld statt 500
	for _, field := range []struct{ name, value string }{{"issuer_url", "http://127.0.0.1:9/realms/te%sst"}, {"internal_url", "http://127.0.0.1:9/realms/te%sst"},
		{"client_id", "res%spawn"}, {"client_secret", "geh%seim"}, {"group_parent_name", "Res%spawn"}} {
		for name, character := range map[string]string{"NUL": "\x00", "kaputtes UTF-8": "\xff", "Umbruch": "\n", "Zeilentrenner": "\u2028"} {
			form := formValues("issuer_url", "http://127.0.0.1:9/realms/test", "client_id", "respawn")
			form.Set(field.name, fmt.Sprintf(field.value, character))
			answer := admin.postHTMX(t, "/admin/settings/keycloak", form)
			s.check(t, field.name+" mit "+name+": Feldfehler", "200|1", answer.code()+"|"+
				strconv.Itoa(strings.Count(answer.Body, "Die Eingabe enthält ungültige Zeichen")))
		}
	}
	s.check(t, "… nichts gespeichert", "||", s.queryText(t, "SELECT issuer_url||'|'||client_id||'|'||client_secret_encrypted FROM keycloak_settings WHERE id=1"))

	// ---------- Speichern mit Secret (verschlüsselt) ----------
	valid := formValues("issuer_url", "http://127.0.0.1:9/realms/test/", "client_id", "respawn", "client_secret", secret, "allows_new_users", "on")
	s.check(t, "Speichern (ausgeschaltet) → HX-Redirect", "/admin/settings/keycloak", admin.postHTMX(t, "/admin/settings/keycloak", valid).header("HX-Redirect"))
	s.check(t, "… Issuer ohne Schrägstrich am Ende", "http://127.0.0.1:9/realms/test|respawn|false",
		s.queryText(t, "SELECT issuer_url||'|'||client_id||'|'||is_enabled FROM keycloak_settings WHERE id=1"))
	storedSecret := s.queryText(t, "SELECT client_secret_encrypted FROM keycloak_settings WHERE id=1")
	s.check(t, "… Secret verschlüsselt abgelegt", "1|0",
		boolText(storedSecret != "")+"|"+has(storedSecret, secret))
	page := admin.get(t, "/admin/settings/keycloak").Body
	s.check(t, "Seite: „gesetzt“, Secret nirgends", "1|0|0",
		has(page, "gesetzt – leer lassen")+"|"+has(page, secret)+"|"+has(page, storedSecret))
	s.check(t, "Protokoll: wer gespeichert hat, ohne Secret", "1|0", has(appLog.String(),
		`msg="keycloak settings saved" by=`+s.chefID+` is_enabled=false issuer_url=http://127.0.0.1:9/realms/test internal_url="" client_id=respawn is_secret_replaced=true`)+
		"|"+has(appLog.String(), secret))

	// ---------- Speichern ohne Secret behält es ----------
	keep := formValues("issuer_url", "http://127.0.0.1:9/realms/test", "client_id", "respawn")
	s.check(t, "Speichern ohne Secret", "/admin/settings/keycloak", admin.postHTMX(t, "/admin/settings/keycloak", keep).header("HX-Redirect"))
	s.check(t, "… Chiffrat unverändert, Option geändert", storedSecret+"|false",
		s.queryText(t, "SELECT client_secret_encrypted||'|'||allows_new_users::text FROM keycloak_settings WHERE id=1"))

	// ---------- Neue Verbindung verwirft das Secret ----------
	// Sonst ginge das gespeicherte Secret an einen Server, den jemand neu einträgt.
	otherClient := formValues("is_enabled", "on", "issuer_url", "http://127.0.0.1:9/realms/test", "client_id", "respawn-neu")
	s.check(t, "Client-ID geändert, aktiv ohne Secret: Feldfehler", "1",
		has(admin.postHTMX(t, "/admin/settings/keycloak", otherClient).Body, "Bitte das Client-Secret angeben"))
	s.check(t, "… nichts gespeichert", storedSecret+"|respawn",
		s.queryText(t, "SELECT client_secret_encrypted||'|'||client_id FROM keycloak_settings WHERE id=1"))
	otherIssuer := formValues("issuer_url", "http://127.0.0.2:9/realms/test", "client_id", "respawn")
	s.check(t, "Issuer-URL geändert (aus)", "/admin/settings/keycloak", admin.postHTMX(t, "/admin/settings/keycloak", otherIssuer).header("HX-Redirect"))
	s.check(t, "… Secret verworfen", "|http://127.0.0.2:9/realms/test",
		s.queryText(t, "SELECT client_secret_encrypted||'|'||issuer_url FROM keycloak_settings WHERE id=1"))
	s.check(t, "… im Log: Secret entfernt", "1", hasRegexp(appLog.String(),
		`(?m)msg="keycloak settings saved" by=`+s.chefID+` .*issuer_url=http://127.0.0.2:9/realms/test .*is_secret_replaced=false is_secret_removed=true`))
	s.check(t, "… Seite: „noch nicht gesetzt“", "1", has(admin.get(t, "/admin/settings/keycloak").Body, "noch nicht gesetzt"))
	s.check(t, "Secret neu eingeben", "/admin/settings/keycloak", admin.postHTMX(t, "/admin/settings/keycloak", valid).header("HX-Redirect"))
	s.check(t, "… wieder gesetzt", "1", boolText(s.queryText(t, "SELECT client_secret_encrypted FROM keycloak_settings WHERE id=1") != ""))

	// ---------- Gruppen- und Konten-Synchronisation: Einstellungen ----------
	s.check(t, "Seite: Checkbox und Feld für die Obergruppe", "1|1",
		has(admin.get(t, "/admin/settings/keycloak").Body, `name="is_account_sync_enabled"`)+"|"+has(admin.get(t, "/admin/settings/keycloak").Body, `name="group_parent_name"`))
	syncForm := formValues("issuer_url", "http://127.0.0.1:9/realms/test", "client_id", "respawn", "allows_new_users", "on",
		"is_account_sync_enabled", "on", "group_parent_name", " Respawn ")
	s.check(t, "Synchronisation speichern", "/admin/settings/keycloak", admin.postHTMX(t, "/admin/settings/keycloak", syncForm).header("HX-Redirect"))
	s.check(t, "… beides gespeichert (Name getrimmt), Gruppen-ID unberührt", "true|Respawn|",
		s.queryText(t, "SELECT is_account_sync_enabled::text||'|'||group_parent_name||'|'||group_parent_id FROM keycloak_settings WHERE id=1"))
	s.check(t, "Seite: Checkbox angehakt", "1", has(admin.get(t, "/admin/settings/keycloak").Body, `name="is_account_sync_enabled" checked`))
	slashForm := formValues("issuer_url", "http://127.0.0.1:9/realms/test", "client_id", "respawn",
		"is_account_sync_enabled", "on", "group_parent_name", "Respawn/Orga")
	slashResult := admin.postHTMX(t, "/admin/settings/keycloak", slashForm)
	s.check(t, "Name mit Schrägstrich: Feldfehler (HTMX, 200)", "200|1",
		slashResult.code()+"|"+has(slashResult.Body, "Der Name darf keinen Schrägstrich enthalten."))
	s.check(t, "… nichts geändert", "Respawn", s.queryText(t, "SELECT group_parent_name FROM keycloak_settings WHERE id=1"))
	emptyResult := admin.postHTMX(t, "/admin/settings/keycloak", formValues("issuer_url", "http://127.0.0.1:9/realms/test",
		"client_id", "respawn", "is_account_sync_enabled", "on"))
	s.check(t, "Synchronisation ohne Namen: Feldfehler", "1", has(emptyResult.Body, "Bitte einen Namen für die Obergruppe angeben."))
	s.check(t, "Orga: Speichern verboten", "403",
		orga.postHTMX(t, "/admin/settings/keycloak", syncForm).code())

	// Gruppen-ID der Obergruppe: Service und Store schreiben sie, das Formular lässt sie unberührt
	secretBox, err := secrets.New(testSecretKey)
	if err != nil {
		t.Fatal(err)
	}
	keycloakService, err := keycloak.Load(context.Background(), s.db, auth.NewStore(s.db), secretBox, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	s.check(t, "Service: Synchronisation noch nicht nutzbar (Anbindung aus)", "false|true",
		fmt.Sprint(keycloakService.IsAccountSyncEnabled())+"|"+fmt.Sprint(keycloakService.Current().IsAccountSyncEnabled))
	if err := keycloakService.SetGroupParentID(context.Background(), "group-parent-1"); err != nil {
		t.Fatal(err)
	}
	s.check(t, "Gruppen-ID der Obergruppe gespeichert", "group-parent-1|group-parent-1",
		s.queryText(t, "SELECT group_parent_id FROM keycloak_settings WHERE id=1")+"|"+keycloakService.Current().GroupParentID)
	admin.postHTMX(t, "/admin/settings/keycloak", syncForm)
	s.check(t, "… Formular lässt sie unberührt", "group-parent-1", s.queryText(t, "SELECT group_parent_id FROM keycloak_settings WHERE id=1"))
	if err := keycloakService.SetGroupParentID(context.Background(), ""); err != nil {
		t.Fatal(err)
	}

	// Keycloak-Gruppe einer Rolle: leer = NULL, doppelt vergeben = Fehler
	users := auth.NewStore(s.db)
	roleIDs := s.queryText(t, "SELECT string_agg(id::text, ',' ORDER BY id) FROM (SELECT id FROM roles ORDER BY id LIMIT 2) firstRoles")
	firstRoleID, secondRoleID := mustAtoi(t, strings.Split(roleIDs, ",")[0]), mustAtoi(t, strings.Split(roleIDs, ",")[1])
	if err := users.SetRoleKeycloakGroupID(context.Background(), int64(firstRoleID), "group-role-1"); err != nil {
		t.Fatal(err)
	}
	s.check(t, "Rolle: Keycloak-Gruppe gespeichert", "group-role-1",
		s.queryText(t, "SELECT keycloak_group_id FROM roles WHERE id=$1", firstRoleID))
	s.check(t, "Rolle: dieselbe Gruppe bei zweiter Rolle abgelehnt", "true",
		fmt.Sprint(errors.Is(users.SetRoleKeycloakGroupID(context.Background(), int64(secondRoleID), "group-role-1"), auth.ErrKeycloakGroupTaken)))
	if err := users.SetRoleKeycloakGroupID(context.Background(), int64(firstRoleID), ""); err != nil {
		t.Fatal(err)
	}
	s.check(t, "Rolle: leere Gruppe = NULL", "true",
		s.queryText(t, "SELECT (keycloak_group_id IS NULL)::text FROM roles WHERE id=$1", firstRoleID))

	// ---------- Aktivieren und testen ----------
	enable := formValues("is_enabled", "on", "issuer_url", "http://127.0.0.1:9/realms/test", "client_id", "respawn", "allows_new_users", "on")
	s.check(t, "Aktivieren", "/admin/settings/keycloak", admin.postHTMX(t, "/admin/settings/keycloak", enable).header("HX-Redirect"))
	s.check(t, "… aktiv", "true", s.queryText(t, "SELECT is_enabled::text FROM keycloak_settings WHERE id=1"))
	report := admin.postHTMX(t, "/admin/settings/keycloak/test", nil)
	s.check(t, "Test: Bericht „nicht erreichbar“ (HTMX-Fragment)", "200|1|1|0",
		report.code()+"|"+has(report.Body, "nicht erreichbar")+"|"+has(report.Body, `id="keycloak-report"`)+"|"+has(report.Body, "<html"))
	fullPage := admin.post(t, "/admin/settings/keycloak/test", nil)
	s.check(t, "Test ohne HTMX: ganze Seite mit Bericht", "200|1|1",
		fullPage.code()+"|"+has(fullPage.Body, "nicht erreichbar")+"|"+has(fullPage.Body, "<html"))

	// ---------- Wieder ausschalten ----------
	disable := formValues("issuer_url", "http://127.0.0.1:9/realms/test", "client_id", "respawn", "allows_new_users", "on")
	s.check(t, "Ausschalten", "/admin/settings/keycloak", admin.postHTMX(t, "/admin/settings/keycloak", disable).header("HX-Redirect"))
	s.check(t, "… aus, Secret bleibt", "false|true", s.queryText(t, "SELECT is_enabled||'|'||(client_secret_encrypted<>'') FROM keycloak_settings WHERE id=1"))
	notConfigured := admin.postHTMX(t, "/admin/settings/keycloak/test", nil)
	s.check(t, "Test bei ausgeschalteter Anbindung: „nicht eingerichtet“", "1", has(notConfigured.Body, "nicht eingerichtet"))

	// ---------- Anmeldung über einen Fake-Keycloak ----------
	s.testKeycloakLogin(t)
}

// ---------- Anmeldung über Keycloak (Fake-Server) ----------

// saveKeycloakSettings speichert die Einstellungen für den Fake-Keycloak über die Admin-Seite.
func (s *suite) saveKeycloakSettings(t *testing.T, fake *keycloaktest.Server, isEnabled, keepsLocalPasswords bool) {
	t.Helper()
	form := formValues("issuer_url", fake.IssuerURL(), "client_id", "respawn", "client_secret", "geheim", "allows_new_users", "on")
	if isEnabled {
		form.Set("is_enabled", "on")
	}
	if keepsLocalPasswords {
		form.Set("keeps_local_passwords", "on")
	}
	s.check(t, "Keycloak-Einstellungen speichern", "/admin/settings/keycloak", s.adminClient.postHTMX(t, "/admin/settings/keycloak", form).header("HX-Redirect"))
}

// registerLocally legt ein Konto über /register an (Passwort respawn123) und liefert dessen Client.
func (s *suite) registerLocally(t *testing.T, nickname, email string) (*client, response) {
	t.Helper()
	registering := s.newClient(t)
	result := registering.register(t,
		withValues(profileForm(nickname, email), "password", "respawn123", "password_confirm", "respawn123"))
	return registering, result
}

// createTeamRole legt eine Rolle mit der Eigenschaft „Team“ ohne Rechte an (auf Wunsch als
// Standardrolle) und liefert ihre ID. Nur Konten mit so einer Rolle gehören nach Keycloak.
func (s *suite) createTeamRole(t *testing.T, name string, isDefault bool) string {
	t.Helper()
	form := formValues("name", name, "color", "#336699", "is_team", "on")
	if isDefault {
		form.Set("is_default", "on")
	}
	s.adminClient.post(t, "/admin/roles", form)
	roleID := s.queryText(t, "SELECT id FROM roles WHERE name=$1", name)
	requireID(t, "Team-Rolle "+name, roleID)
	return roleID
}

// deleteRole löscht eine Rolle über die Admin-Seite.
func (s *suite) deleteRole(t *testing.T, roleID string) {
	t.Helper()
	s.check(t, "Rolle wieder löschen", "/admin/roles", s.adminClient.deleteHTMX(t, "/admin/roles/"+roleID).header("HX-Redirect"))
}

// giveRole gibt einem Konto direkt in der Datenbank eine zusätzliche Rolle.
func (s *suite) giveRole(t *testing.T, email, roleID string) {
	t.Helper()
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) SELECT id, $2::bigint FROM users WHERE email=$1", email, roleID)
}

// keycloakAccess beschreibt ein Konto als „unverknüpft|mit lokalem Passwort“.
func (s *suite) keycloakAccess(t *testing.T, email string) string {
	t.Helper()
	return s.queryText(t, "SELECT (keycloak_subject IS NULL)::text||'|'||(password_hash IS NOT NULL)::text FROM users WHERE email=$1", email)
}

// keycloakRequestsDuring führt action aus und liefert ihr Ergebnis und die Zahl der Anmeldungen, die dabei beim
// Fake-Keycloak ankamen: "401|0".
func (s *suite) keycloakRequestsDuring(fake *keycloaktest.Server, action func() string) string {
	before := fake.TokenRequests()
	result := action()
	return fmt.Sprintf("%s|%d", result, fake.TokenRequests()-before)
}

// isInFake sagt, ob der Fake-Keycloak einen Nutzer mit dieser Adresse kennt.
func isInFake(fake *keycloaktest.Server, email string) string {
	_, isFound := fakeUserByEmail(fake, email)
	return fmt.Sprint(isFound)
}

// fakeUserByEmail sucht einen Nutzer im Fake-Keycloak anhand der E-Mail-Adresse.
func fakeUserByEmail(fake *keycloaktest.Server, email string) (keycloaktest.User, bool) {
	for _, user := range fake.Users() {
		if strings.EqualFold(user.Email, email) {
			return user, true
		}
	}
	return keycloaktest.User{}, false
}

// testKeycloakLogin prüft die transparente Anmeldung über einen Fake-Keycloak: neue
// Keycloak-Nutzer, Profil vervollständigen, Wandern lokaler Konten, Übernahme-Fall,
// lokale Kopie, „Mein Konto“, Registrierung und Ausschalten. Es nutzt nur frische Konten.
func (s *suite) testKeycloakLogin(t *testing.T) {
	admin := s.adminClient
	fake := keycloaktest.NewServer()
	defer fake.Close()
	fake.SetClient("respawn", "geheim")

	// Team-Rolle ohne Rechte: Nur Konten mit ihr (oder Orga) haben mit Keycloak zu tun
	teamRoleID := s.createTeamRole(t, "KcTeam", false)

	// ---------- Vorbereitung: lokale Konten, solange Keycloak aus ist ----------
	_, registration := s.registerLocally(t, "KcLokal", "kc-lokal@example.org")
	s.check(t, "Vorbereitung: lokales Konto kc-lokal", "303", registration.code())
	_, registration = s.registerLocally(t, "KcOhne", "kc-ohne@example.org")
	s.check(t, "Vorbereitung: lokales Konto kc-ohne", "303", registration.code())
	_, registration = s.registerLocally(t, "KcFremd", "kc-fremd@example.org")
	s.check(t, "Vorbereitung: lokales Konto kc-fremd", "303", registration.code())
	for _, email := range []string{"kc-lokal@example.org", "kc-ohne@example.org", "kc-fremd@example.org"} {
		s.giveRole(t, email, teamRoleID)
	}
	// Teilnehmer ohne Team-Rolle, dazu ein Team-Mitglied ohne lokales Passwort
	for _, name := range []string{"Teil", "TeilGleich", "TeilOhne", "TeamOhne"} {
		_, registration = s.registerLocally(t, "Kc"+name, "kc-"+strings.ToLower(name)+"@example.org")
		s.check(t, "Vorbereitung: lokales Konto kc-"+strings.ToLower(name), "303", registration.code())
	}
	s.giveRole(t, "kc-teamohne@example.org", teamRoleID)
	s.exec(t, "UPDATE users SET email_confirmed_at=now() WHERE email='kc-teilgleich@example.org'")
	s.exec(t, "UPDATE users SET password_hash=NULL WHERE email IN ('kc-teilohne@example.org','kc-teamohne@example.org')")
	sameAddressID := fake.AddUser(keycloaktest.User{Email: "kc-teilgleich@example.org", IsEnabled: true, IsEmailVerified: true})
	withoutCopyID := fake.AddUser(keycloaktest.User{Email: "kc-teilohne@example.org", Password: "keycloak123", IsEnabled: true, IsEmailVerified: true})
	memberWithoutCopyID := fake.AddUser(keycloaktest.User{Email: "kc-teamohne@example.org", Password: "keycloak123", IsEnabled: true, IsEmailVerified: true})
	fremdID := fake.AddUser(keycloaktest.User{Email: "kc-fremd@example.org", IsEnabled: true, IsEmailVerified: true})
	newcomerID := fake.AddUser(keycloaktest.User{Email: "kc-neu@example.org", Password: "respawn123", FirstName: "Neele", LastName: "Neu", IsEnabled: true, IsEmailVerified: true})
	fake.AddUser(keycloaktest.User{Email: "kc-unbestaetigt@example.org", Password: "respawn123", IsEnabled: true})
	ohnePasswortID := fake.AddUser(keycloaktest.User{Email: "kc-ohne@example.org", FirstName: "Max", LastName: "Muster", IsEnabled: true, IsEmailVerified: true})

	// ---------- Einrichten und testen ----------
	s.saveKeycloakSettings(t, fake, true, false)
	report := admin.postHTMX(t, "/admin/settings/keycloak/test", nil)
	s.check(t, "Verbindungstest: drei Schritte in Ordnung", "3|1|0",
		countLines(report.Body, "status--ok")+"|"+has(report.Body, "Nutzer im Realm")+"|"+has(report.Body, "nicht erreichbar"))

	// ---------- 1. Unbekannter Keycloak-Nutzer ----------
	newcomer := s.newClient(t)
	s.check(t, "kc-neu: falsches Passwort", "401",
		newcomer.post(t, "/login", formValues("email", "kc-neu@example.org", "password", "falsch1234")).code())
	s.check(t, "kc-neu: kein Konto nach falschem Passwort", "0", s.queryText(t, "SELECT count(*) FROM users WHERE email='kc-neu@example.org'"))
	s.check(t, "kc-neu: Login → Profil vervollständigen", "303 /account/complete",
		newcomer.post(t, "/login", formValues("email", "kc-neu@example.org", "password", "respawn123")).codeAndRedirect())
	s.check(t, "kc-neu: /events → Profil vervollständigen", "303 /account/complete", newcomer.get(t, "/events").codeAndRedirect())
	htmxRedirect := newcomer.getHTMX(t, "/events")
	s.check(t, "kc-neu: HTMX → HX-Redirect", "401 /account/complete", htmxRedirect.code()+" "+htmxRedirect.header("HX-Redirect"))
	completionPage := newcomer.get(t, "/account/complete")
	s.check(t, "kc-neu: Formular mit Geburtsdatum", "200|1", completionPage.code()+"|"+has(completionPage.Body, `name="birth_date"`))
	fakeNewcomer, _ := fakeUserByEmail(fake, "kc-neu@example.org")
	s.check(t, "kc-neu: Konto unverknüpft, mit lokalem Passwort, ohne Geburtsdatum, Nickname abgeleitet", "true|true|true|kc-neu|Neele|Neu",
		s.queryText(t, "SELECT (keycloak_subject IS NULL)::text||'|'||(password_hash IS NOT NULL)::text||'|'||(birth_date IS NULL)::text||'|'||nickname||'|'||first_name||'|'||last_name FROM users WHERE email='kc-neu@example.org'"))
	s.check(t, "kc-neu: Rolle Teilnehmer", "Teilnehmer",
		s.queryText(t, "SELECT r.name FROM users u JOIN user_roles ur ON ur.user_id=u.id JOIN roles r ON r.id=ur.role_id WHERE u.email='kc-neu@example.org'"))
	s.check(t, "… kc-neu: Adresse gilt als bestätigt (email_verified), Login nicht gesperrt", "true|false",
		s.queryText(t, "SELECT (email_confirmed_at IS NOT NULL)::text||'|'||requires_email_confirmation::text FROM users WHERE email='kc-neu@example.org'"))
	s.check(t, "kc-neu: Keycloak-Nutzer unverändert", "Neele|respawn123|true", fakeNewcomer.FirstName+"|"+fakeNewcomer.Password+"|"+fmt.Sprint(fakeNewcomer.IsEnabled))
	s.check(t, "kc-neu: Mein Konto → Profil vervollständigen", "303", newcomer.get(t, "/account").code())
	s.check(t, "kc-neu: Abmelden bleibt möglich", "303 /", newcomer.post(t, "/logout", nil).codeAndRedirect())
	s.check(t, "kc-neu: erneut anmelden", "303 /account/complete",
		newcomer.post(t, "/login", formValues("email", "kc-neu@example.org", "password", "respawn123")).codeAndRedirect())
	s.check(t, "kc-neu: Profil unvollständig (Pflichtfelder fehlen) → 422", "422",
		newcomer.post(t, "/account/complete", formValues("nickname", "kc-neu", "first_name", "Neele", "last_name", "Neu")).code())
	completed := withValues(profileForm("KcNeu", "kc-neu@example.org"), "first_name", "Neele", "last_name", "Neu")
	s.check(t, "kc-neu: Profil speichern → Startseite", "303 /", newcomer.post(t, "/account/complete", completed).codeAndRedirect())
	s.check(t, "kc-neu: Geburtsdatum gespeichert", "true", s.queryText(t, "SELECT (birth_date IS NOT NULL)::text FROM users WHERE email='kc-neu@example.org'"))
	s.check(t, "kc-neu: /events danach erreichbar", "200", newcomer.get(t, "/events").code())
	s.check(t, "kc-neu: /account/complete danach → Mein Konto", "303 /account", newcomer.get(t, "/account/complete").codeAndRedirect())
	s.check(t, "Anonym: Profilseite → Login", "/login?return_to=%2Faccount%2Fcomplete", s.newClient(t).get(t, "/account/complete").redirectURL())

	// Das unverknüpfte Konto lebt für sich: Ein neues Passwort in Keycloak gilt in Respawn nicht,
	// eine Änderung in Respawn erreicht Keycloak nicht
	fake.SetPassword(newcomerID, "nur-in-keycloak1")
	s.check(t, "kc-neu: neues Keycloak-Passwort gilt nicht, das lokale weiter", "401|303",
		s.newClient(t).post(t, "/login", formValues("email", "kc-neu@example.org", "password", "nur-in-keycloak1")).code()+"|"+
			s.newClient(t).post(t, "/login", formValues("email", "kc-neu@example.org", "password", "respawn123")).code())
	changingNewcomer := s.newClient(t)
	changingNewcomer.post(t, "/login", formValues("email", "kc-neu@example.org", "password", "respawn123"))
	s.check(t, "kc-neu: Passwort in Mein Konto ändern", "303", changingNewcomer.post(t, "/account/password",
		formValues("current_password", "respawn123", "password", "lokalneu123", "password_confirm", "lokalneu123")).code())
	fakeNewcomer, _ = fakeUserByEmail(fake, "kc-neu@example.org")
	s.check(t, "… nur lokal, Keycloak unberührt", "303|nur-in-keycloak1|true|true",
		s.newClient(t).post(t, "/login", formValues("email", "kc-neu@example.org", "password", "lokalneu123")).code()+"|"+
			fakeNewcomer.Password+"|"+s.keycloakAccess(t, "kc-neu@example.org"))
	// Länger als bcrypt kann: Konto entsteht trotzdem, nur ohne lokales Passwort
	longPassword := strings.Repeat("lang", 20)
	fake.AddUser(keycloaktest.User{Email: "kc-lang@example.org", Password: longPassword, IsEnabled: true, IsEmailVerified: true})
	s.check(t, "Sehr langes Keycloak-Passwort: Konto unverknüpft ohne lokales Passwort", "303|true|false",
		s.newClient(t).post(t, "/login", formValues("email", "kc-lang@example.org", "password", longPassword)).code()+"|"+
			s.keycloakAccess(t, "kc-lang@example.org"))

	// Namen aus Keycloak werden bereinigt: PostgreSQL lehnte NUL ab, und unsichtbare Zeichen erlaubt kein Profil
	fake.AddUser(keycloaktest.User{Email: "kc-zeichen@example.org", Password: "respawn123",
		FirstName: "Ne\x00ele\nMaria", LastName: "Neu\u2028", IsEnabled: true, IsEmailVerified: true})
	s.check(t, "Namen mit NUL, Umbruch und unsichtbaren Zeichen: Konto entsteht mit bereinigten Namen", "303|kc-zeichen|Neele Maria|Neu",
		s.newClient(t).post(t, "/login", formValues("email", "kc-zeichen@example.org", "password", "respawn123")).code()+"|"+
			s.queryText(t, "SELECT nickname||'|'||first_name||'|'||last_name FROM users WHERE email='kc-zeichen@example.org'"))
	s.check(t, "Login mit NUL in der Adresse: wie unbekannt, Keycloak wird nicht gefragt", "401|0",
		s.keycloakRequestsDuring(fake, func() string {
			return s.newClient(t).post(t, "/login", formValues("email", "kc-neu\x00@example.org", "password", "respawn123")).code()
		}))

	// ---------- 2. Nicht bestätigte E-Mail-Adresse ----------
	s.check(t, "kc-unbestaetigt: abgelehnt", "401",
		s.newClient(t).post(t, "/login", formValues("email", "kc-unbestaetigt@example.org", "password", "respawn123")).code())
	s.check(t, "kc-unbestaetigt: kein Konto", "0", s.queryText(t, "SELECT count(*) FROM users WHERE email='kc-unbestaetigt@example.org'"))

	// ---------- 3. Lokales Konto wandert zu Keycloak ----------
	movedUser := s.newClient(t)
	s.check(t, "kc-lokal: erster Login", "303 /",
		movedUser.post(t, "/login", formValues("email", "kc-lokal@example.org", "password", "respawn123")).codeAndRedirect())
	s.check(t, "kc-lokal: verknüpft, lokales Passwort gelöscht", "true|true",
		s.queryText(t, "SELECT (keycloak_subject IS NOT NULL)::text||'|'||(password_hash IS NULL)::text FROM users WHERE email='kc-lokal@example.org'"))
	movedFake, hasMovedFake := fakeUserByEmail(fake, "kc-lokal@example.org")
	s.check(t, "kc-lokal: in Keycloak mit Passwort", "true|respawn123", fmt.Sprint(hasMovedFake)+"|"+movedFake.Password)
	movedSubject := s.queryText(t, "SELECT keycloak_subject FROM users WHERE email='kc-lokal@example.org'")
	s.check(t, "kc-lokal: Subject gespeichert", "1", boolText(movedSubject != ""))
	s.check(t, "kc-lokal: zweiter Login (Keycloak entscheidet)", "303",
		s.newClient(t).post(t, "/login", formValues("email", "kc-lokal@example.org", "password", "respawn123")).code())
	s.check(t, "kc-lokal: falsches Passwort", "401",
		s.newClient(t).post(t, "/login", formValues("email", "kc-lokal@example.org", "password", "falsch1234")).code())
	fake.SetPassword(movedSubject, "anders123")
	s.check(t, "kc-lokal: altes Passwort nach Änderung in Keycloak", "401",
		s.newClient(t).post(t, "/login", formValues("email", "kc-lokal@example.org", "password", "respawn123")).code())
	s.check(t, "kc-lokal: neues Passwort", "303",
		s.newClient(t).post(t, "/login", formValues("email", "kc-lokal@example.org", "password", "anders123")).code())

	// ---------- 3b. Bestehendes Keycloak-Konto, Adresse in Respawn nicht bestätigt ----------
	// Eine lokale Adresse lässt sich ohne Nachweis ändern – ohne Bestätigung in Respawn
	// darf das lokale Konto weder verknüpft werden noch sein Passwort in Keycloak setzen.
	s.check(t, "kc-fremd: Login lokal", "303",
		s.newClient(t).post(t, "/login", formValues("email", "kc-fremd@example.org", "password", "respawn123")).code())
	fremdFake, _ := fake.User(fremdID)
	s.check(t, "kc-fremd: nicht verknüpft, lokales Passwort bleibt, Keycloak ohne Passwort", "true|true|",
		s.queryText(t, "SELECT (keycloak_subject IS NULL)::text||'|'||(password_hash IS NOT NULL)::text FROM users WHERE email='kc-fremd@example.org'")+"|"+fremdFake.Password)
	s.exec(t, "UPDATE users SET email_confirmed_at=now() WHERE email='kc-fremd@example.org'")
	s.check(t, "kc-fremd bestätigt: Login", "303",
		s.newClient(t).post(t, "/login", formValues("email", "kc-fremd@example.org", "password", "respawn123")).code())
	fremdFake, _ = fake.User(fremdID)
	s.check(t, "kc-fremd bestätigt: verknüpft, Passwort in Keycloak", fremdID+"|respawn123",
		s.queryText(t, "SELECT keycloak_subject FROM users WHERE email='kc-fremd@example.org'")+"|"+fremdFake.Password)

	// ---------- 3c. Teilnehmer bleiben lokal ----------
	loginWith := func(email, password string) string {
		return s.newClient(t).post(t, "/login", formValues("email", email, "password", password)).code()
	}
	s.check(t, "Teilnehmer: Login, nicht verknüpft, Passwort bleibt lokal, nichts in Keycloak", "303|true|true|false",
		loginWith("kc-teil@example.org", "respawn123")+"|"+s.keycloakAccess(t, "kc-teil@example.org")+"|"+isInFake(fake, "kc-teil@example.org"))
	s.check(t, "Teilnehmer: falsches Passwort", "401", loginWith("kc-teil@example.org", "falsch1234"))
	s.check(t, "Teilnehmer mit bestätigtem Keycloak-Konto gleicher Adresse: Login, nicht verknüpft", "303|true|true",
		loginWith("kc-teilgleich@example.org", "respawn123")+"|"+s.keycloakAccess(t, "kc-teilgleich@example.org"))
	sameAddressUser, _ := fake.User(sameAddressID)
	s.check(t, "… sein Keycloak-Konto bekommt kein Passwort", "", sameAddressUser.Password)
	s.check(t, "Teilnehmer ohne lokales Passwort: Keycloak-Passwort verknüpft nicht und meldet nicht an", "401|true|false",
		loginWith("kc-teilohne@example.org", "keycloak123")+"|"+s.keycloakAccess(t, "kc-teilohne@example.org"))
	withoutCopyUser, _ := fake.User(withoutCopyID)
	s.check(t, "… Keycloak unverändert", "keycloak123|true", withoutCopyUser.Password+"|"+fmt.Sprint(withoutCopyUser.IsEnabled))
	s.check(t, "Team-Mitglied ohne lokales Passwort: wird wie bisher verknüpft", "303|"+memberWithoutCopyID,
		loginWith("kc-teamohne@example.org", "keycloak123")+"|"+
			s.queryText(t, "SELECT keycloak_subject FROM users WHERE email='kc-teamohne@example.org'"))

	// ---------- 4. Übernahme-Fall: verknüpft, in Keycloak noch ohne Passwort ----------
	s.exec(t, "UPDATE users SET keycloak_subject=$1 WHERE email='kc-ohne@example.org'", ohnePasswortID)
	s.check(t, "kc-ohne: Login", "303 /",
		s.newClient(t).post(t, "/login", formValues("email", "kc-ohne@example.org", "password", "respawn123")).codeAndRedirect())
	transferredUser, _ := fake.User(ohnePasswortID)
	s.check(t, "kc-ohne: Passwort jetzt in Keycloak", "respawn123", transferredUser.Password)
	s.check(t, "kc-ohne: lokales Passwort gelöscht", "true", s.queryText(t, "SELECT (password_hash IS NULL)::text FROM users WHERE email='kc-ohne@example.org'"))

	// ---------- 5. Lokale Kopie ----------
	s.saveKeycloakSettings(t, fake, true, true)
	s.check(t, "kc-lokal: Login mit Kopie", "303",
		s.newClient(t).post(t, "/login", formValues("email", "kc-lokal@example.org", "password", "anders123")).code())
	s.check(t, "kc-lokal: lokale Kopie angelegt", "true", s.queryText(t, "SELECT (password_hash IS NOT NULL)::text FROM users WHERE email='kc-lokal@example.org'"))
	fake.SetUnavailable(true)
	s.check(t, "Keycloak aus: kc-lokal kommt mit der Kopie hinein", "303",
		s.newClient(t).post(t, "/login", formValues("email", "kc-lokal@example.org", "password", "anders123")).code())
	s.check(t, "Keycloak aus: Teilnehmer kommen hinein", "303", loginWith("kc-teil@example.org", "respawn123"))
	unavailable := s.newClient(t).post(t, "/login", formValues("email", "kc-ohne@example.org", "password", "respawn123"))
	s.check(t, "Keycloak aus: kc-ohne ohne Kopie → 503 mit Hinweis", "503|1|0",
		unavailable.code()+"|"+has(unavailable.Body, "nicht möglich")+"|"+has(unavailable.Body, "Keycloak"))
	s.check(t, "Keycloak aus: erster Admin kommt hinein", "303",
		s.newClient(t).post(t, "/login", formValues("email", "chef@example.org", "password", "geheim123")).code())
	_, chefInFake := fakeUserByEmail(fake, "chef@example.org")
	s.check(t, "Erster Admin: nicht verknüpft, nicht in Keycloak", "true|false",
		s.queryText(t, "SELECT (keycloak_subject IS NULL)::text FROM users WHERE email='chef@example.org'")+"|"+fmt.Sprint(chefInFake))
	fake.SetUnavailable(false)
	s.saveKeycloakSettings(t, fake, true, false)
	s.testLoginDuringKeycloakOutage(t, fake, teamRoleID)
	s.testLoginDuringAdminOutage(t, fake, teamRoleID)
	s.testRefusedLoginInput(t, fake, teamRoleID)
	s.testOverlongPassword(t, fake, teamRoleID)
	s.testLoginsLookAlike(t, fake, teamRoleID)
	s.testKeycloakCodes(t, fake, teamRoleID)
	s.testOwnCodeLogin(t, fake, teamRoleID)
	s.testRequiredWithKeycloak(t, fake, teamRoleID)
	s.testOwnEmailChangeKeycloak(t, fake, teamRoleID)

	// ---------- 6. Mein Konto ----------
	account := s.newClient(t)
	s.check(t, "kc-lokal: Login (entfernt alte Kopie)", "303",
		account.post(t, "/login", formValues("email", "kc-lokal@example.org", "password", "anders123")).code())
	s.check(t, "kc-lokal: Kopie nach Abschalten entfernt", "true", s.queryText(t, "SELECT (password_hash IS NULL)::text FROM users WHERE email='kc-lokal@example.org'"))
	changePassword := func(current, next string) response {
		return account.post(t, "/account/password", formValues("current_password", current, "password", next, "password_confirm", next))
	}
	s.check(t, "Passwort ändern: aktuelles falsch", "422", changePassword("falsch1234", "neuespw123").code())
	s.check(t, "Passwort ändern", "303", changePassword("anders123", "neuespw123").code())
	changedUser, _ := fake.User(movedSubject)
	s.check(t, "Passwort ändern: in Keycloak gesetzt, lokal keine Kopie", "neuespw123|true",
		changedUser.Password+"|"+s.queryText(t, "SELECT (password_hash IS NULL)::text FROM users WHERE email='kc-lokal@example.org'"))
	s.check(t, "E-Mail ändern", "303", account.post(t, "/account/email",
		formValues("email", "kc-lokal2@example.org", "email_confirm", "kc-lokal2@example.org", "current_password", "neuespw123")).code())
	changedUser, _ = fake.User(movedSubject)
	s.check(t, "E-Mail ändern: in Keycloak und lokal", "kc-lokal2@example.org|kc-lokal2@example.org",
		changedUser.Email+"|"+s.queryText(t, "SELECT email FROM users WHERE keycloak_subject=$1", movedSubject))
	fake.SetMinimumPasswordLength(12)
	weakPassword := changePassword("neuespw123", "kurz12345")
	s.check(t, "Passwortrichtlinie: Feldfehler ohne Wort Keycloak", "422|1|0",
		weakPassword.code()+"|"+has(weakPassword.Body, "wird nicht akzeptiert")+"|"+has(weakPassword.Body, "Keycloak"))
	fake.SetMinimumPasswordLength(0)

	// ---------- Selbstheilung: Adresse in Keycloak geändert ----------
	fake.SetEmail(movedSubject, "kc-lokal3@example.org")
	s.check(t, "Adresse in Keycloak geändert: Login mit der neuen", "303",
		s.newClient(t).post(t, "/login", formValues("email", "kc-lokal3@example.org", "password", "neuespw123")).code())
	s.check(t, "… dasselbe Konto, neue Adresse, keine zweite Zeile", "kc-lokal3@example.org|1",
		s.queryText(t, "SELECT email||'|'||(SELECT count(*) FROM users WHERE keycloak_subject=$1) FROM users WHERE keycloak_subject=$1", movedSubject))

	// ---------- 7. Registrierung bei eingeschaltetem Keycloak ----------
	_, registration = s.registerLocally(t, "KcReg", "kc-reg@example.org")
	s.check(t, "Registrierung mit Keycloak", "303", registration.code())
	s.check(t, "… Teilnehmer: unverknüpft, mit lokalem Passwort, nichts in Keycloak", "true|true|false",
		s.keycloakAccess(t, "kc-reg@example.org")+"|"+isInFake(fake, "kc-reg@example.org"))
	s.check(t, "… Login: bleibt lokal", "303|true|true|false",
		loginWith("kc-reg@example.org", "respawn123")+"|"+s.keycloakAccess(t, "kc-reg@example.org")+"|"+isInFake(fake, "kc-reg@example.org"))
	_, duplicate := s.registerLocally(t, "KcReg2", "kc-reg@example.org")
	s.check(t, "Registrierung: Adresse doppelt", "422|1", duplicate.code()+"|"+has(duplicate.Body, "wird bereits verwendet"))
	fake.SetUnavailable(true)
	_, registration = s.registerLocally(t, "KcRegAus", "kc-reg-aus@example.org")
	fake.SetUnavailable(false)
	s.check(t, "Keycloak aus: Teilnehmer können sich registrieren", "303|true|true",
		registration.code()+"|"+s.keycloakAccess(t, "kc-reg-aus@example.org"))

	// Gehört eine Standardrolle zum Team, gehören neue Konten nach Keycloak
	defaultTeamRoleID := s.createTeamRole(t, "KcStandardTeam", true)
	_, registration = s.registerLocally(t, "KcRegTeam", "kc-reg-team@example.org")
	registeredFake, _ := fakeUserByEmail(fake, "kc-reg-team@example.org")
	s.check(t, "Team-Standardrolle: Registrierung in Keycloak mit Passwort, verknüpft ohne lokales", "303|respawn123|false|false",
		registration.code()+"|"+registeredFake.Password+"|"+s.keycloakAccess(t, "kc-reg-team@example.org"))
	_, duplicateNickname := s.registerLocally(t, "kcregteam", "kc-reg-team2@example.org")
	s.check(t, "Registrierung: Nickname doppelt, nichts in Keycloak", "422|false",
		duplicateNickname.code()+"|"+isInFake(fake, "kc-reg-team2@example.org"))
	unknownTeamID := fake.AddUser(keycloaktest.User{Email: "kc-neu-team@example.org", Password: "respawn123", IsEnabled: true, IsEmailVerified: true})
	s.check(t, "Team-Standardrolle: unbekannter Keycloak-Nutzer wird verknüpft angelegt", "303|"+unknownTeamID+"|true",
		loginWith("kc-neu-team@example.org", "respawn123")+"|"+
			s.queryText(t, "SELECT keycloak_subject||'|'||(password_hash IS NULL)::text FROM users WHERE email='kc-neu-team@example.org'"))
	s.deleteRole(t, defaultTeamRoleID)

	// ---------- 8. Nutzerverwaltung ----------
	s.testKeycloakUserManagement(t, fake, teamRoleID)
	s.testKeycloakPasswordChecksBusy(t, fake, teamRoleID)
	s.testReplacedKeycloakPassword(t, fake, teamRoleID)
	s.testAbortedKeycloakPasswordChange(t, fake, teamRoleID)
	s.testAbortedOwnPassword(t, fake, teamRoleID)
	s.testMoveDuringPasswordChange(t, fake, teamRoleID)
	s.testMoveOutcomes(t, fake, teamRoleID)
	s.testMoveDuringEmailChange(t, fake, teamRoleID)
	s.testPasswordWhileLinking(t, fake, teamRoleID)
	s.testOwnEmailWhileLinking(t, fake, teamRoleID)
	s.testTwoFirstLogins(t, fake, teamRoleID)
	s.testUnmovedPassword(t, fake, teamRoleID)
	s.testChangeAfterFirstLogin(t, fake, teamRoleID)
	s.testPasswordHookLast(t, fake, teamRoleID)
	s.testSessionsWithoutCopy(t, fake, teamRoleID)
	s.testNewPasswordOnLink(t, fake, teamRoleID)
	s.testNewPasswordLinkedLater(t, fake, teamRoleID)
	s.testOldKeycloakPasswordWins(t, fake, teamRoleID)
	s.testNewPasswordRefused(t, fake, teamRoleID)
	s.testNewPasswordHalfSaved(t, fake, teamRoleID)
	s.testKeycloakUserLinkFailures(t, fake, teamRoleID)
	s.testNewPasswordAccountDeleted(t, fake, teamRoleID)
	s.testNewPasswordHook(t, fake, teamRoleID)
	s.testNewPasswordWhileLinked(t, fake, teamRoleID)
	s.testNewPasswordOutdated(t, fake, teamRoleID)
	s.testNewPasswordKeepsKeycloak(t, fake, teamRoleID)

	// ---------- 9. Übertragen ----------
	s.testKeycloakTransfer(t, fake, teamRoleID)
	s.testLinkDuringEmailChange(t, fake, teamRoleID)
	s.testAbandonedLinkOwner(t, fake, teamRoleID)
	s.testSimilarAddress(t, fake, teamRoleID)

	// ---------- 9b. Gruppen und Konten synchronisieren ----------
	s.testKeycloakAccountSync(t, fake, teamRoleID)

	// ---------- 9c. Ein- und Austritt aus dem Team ----------
	s.testKeycloakTeamMembership(t, fake)
	s.testKeycloakOutdatedForm(t, fake, teamRoleID)
	s.testKeycloakNotFound(t, fake, teamRoleID)
	s.testKeycloakRefusedAccount(t, fake, teamRoleID)
	s.testKeycloakRefusals(t, fake, teamRoleID)
	s.testKeycloakDeletionWindow(t, fake, teamRoleID)
	s.testKeycloakVerifiedEmail(t, fake, teamRoleID)
	s.testReleaseDuringChange(t, fake, teamRoleID)
	s.testReleaseDuringPasswordChange(t, fake, teamRoleID)
	s.testLatestState(t, fake, teamRoleID)
	s.testNewAccountEmail(t, fake, teamRoleID)

	// ---------- 10. Ausschalten ----------
	s.saveKeycloakSettings(t, fake, false, false)
	s.check(t, "Ausgeschaltet: kc-lokal ohne lokales Passwort", "401",
		s.newClient(t).post(t, "/login", formValues("email", "kc-lokal3@example.org", "password", "neuespw123")).code())
	s.check(t, "Ausgeschaltet: erster Admin", "303",
		s.newClient(t).post(t, "/login", formValues("email", "chef@example.org", "password", "geheim123")).code())
	// Spätere Bereiche sollen keine zusätzlichen Team-Mitglieder sehen
	s.deleteRole(t, teamRoleID)
}

// ---------- Nutzerverwaltung mit Keycloak ----------

// testKeycloakUserManagement prüft Anlegen, Passwort setzen, E-Mail ändern, Richtlinie,
// Ausfall, Zugangs-Badges und -Filter, unvollständige Profile, Löschen und Sperren in der
// Nutzerverwaltung bei eingeschaltetem Fake-Keycloak (ohne lokale Kopien).
func (s *suite) testKeycloakUserManagement(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	admin := s.adminClient
	participantRoleID := s.queryText(t, "SELECT id FROM roles WHERE name='Teilnehmer'")
	orgaRoleID := s.queryText(t, "SELECT id FROM roles WHERE name='Orga'")
	login := func(email, password string) string {
		return s.newClient(t).post(t, "/login", formValues("email", email, "password", password)).code()
	}

	// ---------- Anlegen: Teilnehmer bleiben lokal ----------
	participantForm := withValues(profileForm("KcAdminTeil", "kc-admin-teil@example.org"), "password", "passwort123", "is_active", "on", "roles", participantRoleID)
	s.check(t, "Admin legt Teilnehmer an: lokal, nichts in Keycloak", "303|true|true|false",
		admin.post(t, "/admin/users", participantForm).code()+"|"+s.keycloakAccess(t, "kc-admin-teil@example.org")+"|"+isInFake(fake, "kc-admin-teil@example.org"))
	s.check(t, "… Anmeldung klappt, bleibt lokal", "303|false", login("kc-admin-teil@example.org", "passwort123")+"|"+isInFake(fake, "kc-admin-teil@example.org"))
	fake.SetUnavailable(true)
	duringOutage := admin.post(t, "/admin/users", withValues(profileForm("KcAdminTeilAus", "kc-admin-teil-aus@example.org"), "password", "passwort123", "is_active", "on"))
	fake.SetUnavailable(false)
	s.check(t, "Keycloak aus: Teilnehmer anlegen klappt", "303|true|true", duringOutage.code()+"|"+s.keycloakAccess(t, "kc-admin-teil-aus@example.org"))

	// ---------- Anlegen: Team-Mitglied ----------
	newUserForm := withValues(profileForm("KcAdminNeu", "kc-admin-neu@example.org"), "password", "passwort123", "is_active", "on",
		"roles", participantRoleID, "roles", teamRoleID)
	created := admin.post(t, "/admin/users", newUserForm)
	newUserID := s.queryText(t, "SELECT id FROM users WHERE email='kc-admin-neu@example.org'")
	s.check(t, "Admin legt Nutzer an → Weiterleitung auf die Nutzerseite", "303 /admin/users/"+newUserID, created.codeAndRedirect())
	s.check(t, "… verknüpft, ohne lokales Passwort", "true|true",
		s.queryText(t, "SELECT (keycloak_subject IS NOT NULL)::text||'|'||(password_hash IS NULL)::text FROM users WHERE email='kc-admin-neu@example.org'"))
	createdFake, hasCreatedFake := fakeUserByEmail(fake, "kc-admin-neu@example.org")
	s.check(t, "… in Keycloak mit Passwort", "true|passwort123", fmt.Sprint(hasCreatedFake)+"|"+createdFake.Password)
	s.check(t, "… Anmeldung klappt", "303", login("kc-admin-neu@example.org", "passwort123"))
	duplicate := admin.post(t, "/admin/users", withValues(profileForm("KcAdminNeu2", "kc-admin-neu@example.org"), "password", "passwort123", "is_active", "on", "roles", teamRoleID))
	s.check(t, "Anlegen: E-Mail doppelt → Feldfehler", "422|1", duplicate.code()+"|"+has(duplicate.Body, "wird bereits verwendet"))

	// ---------- Passwort setzen ----------
	editForm := func(email string, extra ...string) url.Values {
		return withValues(profileForm("KcAdminNeu", email), append([]string{"is_active", "on", "roles", participantRoleID, "roles", teamRoleID}, extra...)...)
	}
	s.check(t, "Passwort setzen", "303", admin.saveLoadedPage(t, "/admin/users/"+newUserID, editForm("kc-admin-neu@example.org", "password", "neues12345")).code())
	createdFake, _ = fakeUserByEmail(fake, "kc-admin-neu@example.org")
	s.check(t, "… in Keycloak geändert, neu geht, alt nicht", "neues12345|303|401",
		createdFake.Password+"|"+login("kc-admin-neu@example.org", "neues12345")+"|"+login("kc-admin-neu@example.org", "passwort123"))
	s.check(t, "… kein lokales Passwort entstanden", "true", s.queryText(t, "SELECT (password_hash IS NULL)::text FROM users WHERE email='kc-admin-neu@example.org'"))

	// ---------- E-Mail ändern ----------
	s.check(t, "E-Mail ändern", "303", admin.saveLoadedPage(t, "/admin/users/"+newUserID, editForm("kc-admin-neu2@example.org")).code())
	createdFake, _ = fakeUserByEmail(fake, "kc-admin-neu2@example.org")
	s.check(t, "… in Keycloak und lokal", "neues12345|kc-admin-neu2@example.org",
		createdFake.Password+"|"+s.queryText(t, "SELECT email FROM users WHERE id=$1", newUserID))
	takenEmail := admin.saveLoadedPage(t, "/admin/users/"+newUserID, editForm("kc-lokal3@example.org"))
	s.check(t, "E-Mail ändern: Adresse vergeben → Feldfehler, nichts geändert", "422|1|kc-admin-neu2@example.org",
		takenEmail.code()+"|"+has(takenEmail.Body, "wird bereits verwendet")+"|"+s.queryText(t, "SELECT email FROM users WHERE id=$1", newUserID))

	// Nickname oder LAN-Card vergeben: Keycloak bleibt unverändert, nicht erst das Passwort
	// und die Adresse ändern und dann am Nickname scheitern
	takenNickname := admin.saveLoadedPage(t, "/admin/users/"+newUserID, withValues(profileForm("KcLokal", "kc-admin-neu3@example.org"),
		"is_active", "on", "roles", participantRoleID, "roles", teamRoleID, "password", "anders12345"))
	createdFake, _ = fakeUserByEmail(fake, "kc-admin-neu2@example.org")
	s.check(t, "Nickname vergeben: Feldfehler, Passwort und Adresse in Keycloak unverändert", "422|1|neues12345|kc-admin-neu2@example.org",
		takenNickname.code()+"|"+has(takenNickname.Body, "Nickname ist bereits vergeben")+"|"+createdFake.Password+"|"+
			s.queryText(t, "SELECT email FROM users WHERE id=$1", newUserID))
	s.exec(t, "UPDATE users SET lan_card_id='KC0001' WHERE email='kc-lokal3@example.org'")
	takenCard := admin.saveLoadedPage(t, "/admin/users/"+newUserID, editForm("kc-admin-neu2@example.org", "password", "anders12345", "lan_card_id", "kc0001"))
	createdFake, _ = fakeUserByEmail(fake, "kc-admin-neu2@example.org")
	s.check(t, "LAN-Card vergeben: Feldfehler, Passwort in Keycloak unverändert", "422|1|neues12345",
		takenCard.code()+"|"+has(takenCard.Body, "bereits einem anderen Konto zugeordnet")+"|"+createdFake.Password)
	s.exec(t, "UPDATE users SET lan_card_id=NULL WHERE email='kc-lokal3@example.org'")

	// ---------- Passwortrichtlinie ----------
	fake.SetMinimumPasswordLength(12)
	weak := admin.saveLoadedPage(t, "/admin/users/"+newUserID, editForm("kc-admin-neu2@example.org", "password", "kurz12345"))
	s.check(t, "Richtlinie: Feldfehler „von Keycloak abgelehnt“", "422|1", weak.code()+"|"+has(weak.Body, "von Keycloak abgelehnt"))
	weakCreate := admin.post(t, "/admin/users", withValues(profileForm("KcSchwach", "kc-schwach@example.org"), "password", "kurz12345", "is_active", "on", "roles", teamRoleID))
	s.check(t, "Richtlinie beim Anlegen: abgelehnt, kein Konto", "422|1|0",
		weakCreate.code()+"|"+has(weakCreate.Body, "von Keycloak abgelehnt")+"|"+s.queryText(t, "SELECT count(*) FROM users WHERE email='kc-schwach@example.org'"))
	fake.SetMinimumPasswordLength(0)

	// ---------- Keycloak nicht erreichbar ----------
	fake.SetUnavailable(true)
	unreachable := admin.post(t, "/admin/users", withValues(profileForm("KcAus", "kc-aus@example.org"), "password", "passwort123", "is_active", "on", "roles", teamRoleID))
	s.check(t, "Keycloak aus: Anlegen → Formularfehler, kein Konto", "422|1|0",
		unreachable.code()+"|"+has(unreachable.Body, "nicht erreichbar")+"|"+s.queryText(t, "SELECT count(*) FROM users WHERE email='kc-aus@example.org'"))
	unreachablePassword := admin.saveLoadedPage(t, "/admin/users/"+newUserID, editForm("kc-admin-neu2@example.org", "password", "nochmal12345"))
	s.check(t, "Keycloak aus: Passwort setzen → Formularfehler", "422|1", unreachablePassword.code()+"|"+has(unreachablePassword.Body, "nicht erreichbar"))
	fake.SetUnavailable(false)

	// ---------- Badges und Filter ----------
	fake.AddUser(keycloaktest.User{Email: "kc-offen@example.org", Password: "respawn123", FirstName: "Olli", LastName: "Offen", IsEnabled: true, IsEmailVerified: true})
	s.check(t, "kc-offen: erster Login → Profil vervollständigen", "303 /account/complete",
		s.newClient(t).post(t, "/login", formValues("email", "kc-offen@example.org", "password", "respawn123")).codeAndRedirect())
	listed := func(source, nickname string) string {
		return has(admin.get(t, "/admin/users?source="+source+"&q="+nickname).Body, `class="table__link" href="/admin/users/`+s.queryText(t, "SELECT id FROM users WHERE nickname=$1", nickname)+`"`)
	}
	s.check(t, "Filter Keycloak: kc-admin-neu ja, chef nein", "1|0", listed("keycloak", "KcAdminNeu")+"|"+listed("keycloak", "Chef"))
	s.check(t, "Filter Lokal: chef ja, kc-admin-neu nein", "1|0", listed("local", "Chef")+"|"+listed("local", "KcAdminNeu"))
	s.check(t, "Filter Profil unvollständig: kc-offen ja, kc-admin-neu nein", "1|0", listed("incomplete", "kc-offen")+"|"+listed("incomplete", "KcAdminNeu"))
	s.check(t, "Filter Ohne Passwort: Keycloak-Konten ohne Kopie", "1|0", listed("no_password", "KcAdminNeu")+"|"+listed("no_password", "Chef"))
	s.check(t, "Unbekannter Filterwert zählt als „alle“", "1", listed("beliebig", "Chef"))
	allUsers := admin.get(t, "/admin/users?source=keycloak").Body
	s.check(t, "Liste: Badge Keycloak, Zugang gewählt", "1|1", has(allUsers, `<span class="badge">Keycloak</span>`)+"|"+has(allUsers, `value="keycloak" selected`))
	s.check(t, "Liste: Badge Profil unvollständig", "1", has(admin.get(t, "/admin/users?source=incomplete").Body, "Profil unvollständig</span>"))
	s.check(t, "Nutzerseite verknüpftes Konto: „in Keycloak gesetzt“", "1",
		has(admin.get(t, "/admin/users/"+newUserID).Body, "in Keycloak gesetzt"))
	chefID := s.queryText(t, "SELECT id FROM users WHERE email='chef@example.org'")
	chefPage := admin.get(t, "/admin/users/"+chefID).Body
	s.check(t, "Nutzerseite erster Admin: Lokal, nicht „in Keycloak gesetzt“", "1|0", has(chefPage, "Lokal")+"|"+has(chefPage, "in Keycloak gesetzt"))

	// ---------- Unvollständiges Profil bleibt bearbeitbar ----------
	openID := s.queryText(t, "SELECT id FROM users WHERE email='kc-offen@example.org'")
	openForm := formValues("nickname", s.queryText(t, "SELECT nickname FROM users WHERE id=$1", openID), "email", "kc-offen@example.org",
		"first_name", "Olli", "last_name", "Offen", "is_active", "on", "roles", participantRoleID, "roles", orgaRoleID)
	s.check(t, "Unvollständiges Profil unverändert + Rolle Orga → gespeichert", "303", admin.saveLoadedPage(t, "/admin/users/"+openID, openForm).code())
	s.check(t, "… Rolle gesetzt", "1", s.queryText(t, "SELECT count(*) FROM user_roles WHERE user_id=$1 AND role_id=$2", openID, orgaRoleID))
	// Zurücknehmen, damit der Übertragen-Test dieses Konto nicht mitzählt
	s.exec(t, "DELETE FROM user_roles WHERE user_id=$1 AND role_id=$2", openID, orgaRoleID)
	changedName := withValues(openForm, "first_name", "Anders")
	changedName.Set("first_name", "Anders")
	partial := admin.saveLoadedPage(t, "/admin/users/"+openID, changedName)
	s.check(t, "Geänderter Vorname ohne den Rest → Feldfehler, nichts gespeichert", "422|1|Olli",
		partial.code()+"|"+has(partial.Body, "field__error")+"|"+s.queryText(t, "SELECT first_name FROM users WHERE id=$1", openID))

	// ---------- Sperren trotz gültigem Keycloak-Passwort ----------
	lockedForm := profileForm("KcAdminNeu", "kc-admin-neu2@example.org")
	lockedForm.Set("roles", participantRoleID)
	lockedForm.Add("roles", teamRoleID)
	s.check(t, "Verknüpftes Konto sperren", "303", admin.saveLoadedPage(t, "/admin/users/"+newUserID, lockedForm).code())
	s.check(t, "… Anmeldung trotz richtigem Keycloak-Passwort abgelehnt", "401", login("kc-admin-neu2@example.org", "neues12345"))

	// ---------- Löschen: Keycloak-Konto wird gesperrt, nicht gelöscht ----------
	s.check(t, "Nutzerseite: Hinweis „wird deaktiviert“", "1", has(admin.get(t, "/admin/users/"+newUserID).Body, "in Keycloak wird deaktiviert, aber nicht gelöscht"))
	s.check(t, "Löschen → HX-Redirect", "/admin/users", admin.deleteHTMX(t, "/admin/users/"+newUserID).header("HX-Redirect"))
	deletedFake, stillInFake := fakeUserByEmail(fake, "kc-admin-neu2@example.org")
	s.check(t, "… in Keycloak deaktiviert", "false", fmt.Sprint(deletedFake.IsEnabled))
	s.check(t, "… Konto in Keycloak bleibt", "true", fmt.Sprint(stillInFake))
}

// ---------- Übertragen in beide Richtungen ----------

// reportCount liest eine Zahl aus dem Bericht-Fragment („<dt>Angelegt</dt><dd>3</dd>“); leer, wenn sie fehlt.
func reportCount(body, label string) string {
	match := regexp.MustCompile(`<dt>` + regexp.QuoteMeta(label) + `</dt>\s*<dd>(\d+)</dd>`).FindStringSubmatch(body)
	if match == nil {
		return ""
	}
	return match[1]
}

// Meldungen im Log zu den drei Übertragungs-Aktionen.
const (
	transferLogMessage = "users transferred to keycloak"
	importLogMessage   = "users imported from keycloak"
	copiesLogMessage   = "local password copies cleared"
)

// transferLogLine liefert, was seit logLengthBefore hinter der Meldung im Log steht; "0" ohne Zeile, alle Zeilen bei mehreren.
func (s *suite) transferLogLine(message string, logLengthBefore int) string {
	var lines []string
	for _, line := range strings.Split(appLog.String()[logLengthBefore:], "\n") {
		if _, attributes, isFound := strings.Cut(line, `msg="`+message+`" `); isFound {
			lines = append(lines, attributes)
		}
	}
	if len(lines) == 0 {
		return "0"
	}
	return strings.Join(lines, "\n")
}

// testKeycloakTransfer prüft die drei Übertragungs-Aktionen unter Admin → Keycloak: lokale
// Konten nach Keycloak, Keycloak-Nutzer übernehmen und lokale Passwort-Kopien löschen,
// jeweils mit Zugriffs-Gegenprobe, Ausfall und der Karte auf der Seite. Andere Bereiche
// haben schon lokale Konten angelegt, deshalb werden deren Zahlen relativ geprüft.
func (s *suite) testKeycloakTransfer(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	admin, orga := s.adminClient, s.orgaClient
	routes := []string{"/admin/settings/keycloak/transfer", "/admin/settings/keycloak/import", "/admin/settings/keycloak/local-passwords/clear"}

	// ---------- Zugriff ----------
	for _, route := range routes {
		s.check(t, "Orga: "+route+" verboten", "403", orga.postHTMX(t, route, nil).code())
		s.check(t, "Anonym: "+route+" abgelehnt", "303", s.newClient(t).post(t, route, nil).code())
	}

	// ---------- Recht keycloak.manage ohne Administrator: nur lesen und testen ----------
	// Wer die Adressen ändern dürfte, sähe jedes Passwort und signierte die Tokens selbst.
	s.saveKeycloakSettings(t, fake, true, false)
	admin.post(t, "/admin/roles", formValues("name", "Keycloak-Technik", "color", "#336699",
		"permissions", "admin.access", "permissions", "keycloak.manage"))
	technicianRoleID := s.queryText(t, "SELECT id FROM roles WHERE name='Keycloak-Technik'")
	requireID(t, "Rolle Keycloak-Technik", technicianRoleID)
	admin.post(t, "/admin/users", withValues(profileForm("KcTechnik", "kc-technik@example.org"),
		"password", "passwort123", "is_active", "on", "roles", technicianRoleID))
	technician := s.loginPlayer(t, "kc-technik@example.org")
	technicianPage := technician.get(t, "/admin/settings/keycloak")
	s.check(t, "Technik: Seite schreibgeschützt, ohne Speichern und ohne Übertragen", "200|1|0|0",
		technicianPage.code()+"|"+has(technicianPage.Body, "kann nur ein Administrator ändern")+"|"+
			has(technicianPage.Body, ">Speichern</button>")+"|"+has(technicianPage.Body, "Nutzer nach Keycloak übertragen"))
	evilForm := formValues("is_enabled", "on", "issuer_url", "https://evil.example/realms/x", "client_id", "respawn", "allows_new_users", "on")
	s.check(t, "Technik: Speichern → 403", "403", technician.postHTMX(t, "/admin/settings/keycloak", evilForm).code())
	s.check(t, "… Issuer unverändert", fake.IssuerURL(), s.queryText(t, "SELECT issuer_url FROM keycloak_settings WHERE id=1"))
	s.check(t, "Technik: Verbindung testen erlaubt", "200", technician.postHTMX(t, "/admin/settings/keycloak/test", nil).code())
	for _, route := range routes {
		s.check(t, "Technik: "+route+" → 403", "403", technician.postHTMX(t, route, nil).code())
	}
	s.check(t, "Admin: Seite mit Speichern", "1", has(admin.get(t, "/admin/settings/keycloak").Body, ">Speichern</button>"))

	// ---------- Karte nur bei nutzbarer Anbindung ----------
	s.saveKeycloakSettings(t, fake, false, false)
	s.check(t, "Seite ausgeschaltet: keine Karte „Nutzer übertragen“", "0", has(admin.get(t, "/admin/settings/keycloak").Body, "Nutzer übertragen"))
	logLengthBefore := len(appLog.String())
	for _, route := range routes {
		s.check(t, "Ausgeschaltet: "+route+" → 503", "503", admin.postHTMX(t, route, nil).code())
	}
	s.check(t, "… ohne Zeile im Log: niemand wurde übertragen", "0|0|0", s.transferLogLine(transferLogMessage, logLengthBefore)+"|"+
		s.transferLogLine(importLogMessage, logLengthBefore)+"|"+s.transferLogLine(copiesLogMessage, logLengthBefore))

	// ---------- 1. Vorbereitung ----------
	_, registration := s.registerLocally(t, "KcTransfer1", "kc-transfer1@example.org")
	s.check(t, "Vorbereitung: kc-transfer1", "303", registration.code())
	_, registration = s.registerLocally(t, "KcTransfer2", "kc-transfer2@example.org")
	s.check(t, "Vorbereitung: kc-transfer2", "303", registration.code())
	_, registration = s.registerLocally(t, "KcTransfer3", "kc-transfer3@example.org")
	s.check(t, "Vorbereitung: kc-transfer3", "303", registration.code())
	_, registration = s.registerLocally(t, "KcTransfer4", "kc-transfer4@example.org")
	s.check(t, "Vorbereitung: kc-transfer4", "303", registration.code())
	for number := 1; number <= 4; number++ {
		s.giveRole(t, fmt.Sprintf("kc-transfer%d@example.org", number), teamRoleID)
	}
	// Teilnehmer: kc-transfer5 ohne, kc-transfer6 mit bestätigtem Keycloak-Konto gleicher Adresse
	for _, number := range []string{"5", "6"} {
		_, registration = s.registerLocally(t, "KcTransfer"+number, "kc-transfer"+number+"@example.org")
		s.check(t, "Vorbereitung: kc-transfer"+number, "303", registration.code())
	}
	s.exec(t, "UPDATE users SET email_confirmed_at=now() WHERE email='kc-transfer6@example.org'")
	fake.AddUser(keycloaktest.User{Email: "kc-transfer6@example.org", IsEnabled: true, IsEmailVerified: true})
	// kc-transfer2 hat die Adresse in Respawn bestätigt, kc-transfer4 nicht
	s.exec(t, "UPDATE users SET email_confirmed_at=now() WHERE email='kc-transfer2@example.org'")
	fake.AddUser(keycloaktest.User{Email: "kc-transfer2@example.org", FirstName: "Zwei", IsEnabled: true, IsEmailVerified: true})
	fake.AddUser(keycloaktest.User{Email: "kc-transfer4@example.org", IsEnabled: true, IsEmailVerified: true})
	fake.AddUser(keycloaktest.User{Email: "kc-transfer3@example.org", IsEnabled: true})
	s.saveKeycloakSettings(t, fake, true, false)
	card := admin.get(t, "/admin/settings/keycloak").Body
	s.check(t, "Seite eingeschaltet: Karte mit den drei Aktionen", "1|1|1|1",
		has(card, "Nutzer übertragen")+"|"+has(card, "Nutzer nach Keycloak übertragen")+"|"+has(card, "Nutzer aus Keycloak übernehmen")+"|"+has(card, `id="keycloak-transfer-report"`))
	unlinkedBefore := s.queryText(t, `SELECT count(*) FROM users u WHERE u.keycloak_subject IS NULL AND NOT u.is_first_admin
		AND EXISTS (SELECT 1 FROM user_roles ur JOIN roles r ON r.id=ur.role_id WHERE ur.user_id=u.id AND r.is_team)`)
	s.check(t, "Seite: Anzahl der Team-Konten steht in der Bestätigung", "1", has(card, `hx-confirm="`+unlinkedBefore+` Team-Konten nach Keycloak übertragen?"`))

	// ---------- 2. Nach Keycloak übertragen ----------
	logLengthBefore = len(appLog.String())
	transfer := admin.postHTMX(t, "/admin/settings/keycloak/transfer", nil)
	expectedCreated := fmt.Sprint(mustAtoi(t, unlinkedBefore) - 3)
	s.check(t, "Übertragen: im Log, wer es war und was geschah", "by="+s.chefID+" created="+expectedCreated+" linked=1 skipped=2 failed=0 is_complete=true",
		s.transferLogLine(transferLogMessage, logLengthBefore))
	s.check(t, "Übertragen: Fragment, angelegt (alle außer drei), verknüpft 1, übersprungen 2, fehlgeschlagen 0",
		"200|1|"+expectedCreated+"|1|2|0|1|1|0",
		transfer.code()+"|"+has(transfer.Body, `id="keycloak-transfer-report"`)+"|"+reportCount(transfer.Body, "Angelegt")+"|"+
			reportCount(transfer.Body, "Verknüpft")+"|"+reportCount(transfer.Body, "Übersprungen")+"|"+reportCount(transfer.Body, "Fehlgeschlagen")+
			"|"+has(transfer.Body, "kc-transfer3@example.org – E-Mail-Adresse in Keycloak nicht bestätigt")+
			"|"+has(transfer.Body, "kc-transfer4@example.org – E-Mail-Adresse in Respawn nicht bestätigt")+"|"+has(transfer.Body, "<html"))
	s.check(t, "… Bericht nennt die Beschränkung auf Team-Mitglieder", "1", has(transfer.Body, "Übertragen werden nur Team-Mitglieder."))
	s.check(t, "… Teilnehmer übergangen: nicht verknüpft, nicht angelegt", "true|true|false|true|true",
		s.keycloakAccess(t, "kc-transfer5@example.org")+"|"+isInFake(fake, "kc-transfer5@example.org")+"|"+s.keycloakAccess(t, "kc-transfer6@example.org"))
	s.check(t, "… kc-transfer4 nicht verknüpft", "true",
		s.queryText(t, "SELECT (keycloak_subject IS NULL)::text FROM users WHERE email='kc-transfer4@example.org'"))
	s.check(t, "… kc-transfer1/2 verknüpft, lokales Passwort bleibt; kc-transfer3 nicht verknüpft", "true|true|true|true|false",
		s.queryText(t, "SELECT (SELECT (keycloak_subject IS NOT NULL AND password_hash IS NOT NULL)::text FROM users WHERE email='kc-transfer1@example.org')||'|'||"+
			"(SELECT (keycloak_subject IS NOT NULL AND password_hash IS NOT NULL)::text FROM users WHERE email='kc-transfer2@example.org')||'|'||"+
			"(SELECT (keycloak_subject IS NULL)::text FROM users WHERE email='kc-transfer3@example.org')||'|'||"+
			"(SELECT (keycloak_subject IS NULL AND password_hash IS NOT NULL)::text FROM users WHERE email='chef@example.org')||'|'||"+
			"(SELECT (keycloak_subject IS NOT NULL)::text FROM users WHERE email='chef@example.org')"))
	transferredFake, hasTransferredFake := fakeUserByEmail(fake, "kc-transfer1@example.org")
	_, chefInFake := fakeUserByEmail(fake, "chef@example.org")
	s.check(t, "… kc-transfer1 in Keycloak ohne Passwort, chef nicht", "true||false",
		fmt.Sprint(hasTransferredFake)+"|"+transferredFake.Password+"|"+fmt.Sprint(chefInFake))
	s.check(t, "kc-transfer1: Login mit lokalem Passwort", "303",
		s.newClient(t).post(t, "/login", formValues("email", "kc-transfer1@example.org", "password", "respawn123")).code())
	transferredFake, _ = fakeUserByEmail(fake, "kc-transfer1@example.org")
	s.check(t, "… Passwort jetzt in Keycloak", "respawn123", transferredFake.Password)
	again := admin.postHTMX(t, "/admin/settings/keycloak/transfer", nil)
	s.check(t, "Erneut übertragen: angelegt 0, verknüpft 0, übersprungen 2", "0|0|2",
		reportCount(again.Body, "Angelegt")+"|"+reportCount(again.Body, "Verknüpft")+"|"+reportCount(again.Body, "Übersprungen"))
	withoutHTMX := admin.post(t, "/admin/settings/keycloak/transfer", nil)
	s.check(t, "Ohne HTMX: Weiterleitung zur Seite", "303 /admin/settings/keycloak", withoutHTMX.codeAndRedirect())

	// ---------- 3. Aus Keycloak übernehmen ----------
	// Die Standardrolle Teilnehmer gehört nicht zum Team: Die Übernahme legt nichts an, sie
	// verknüpft nur bestehende Team-Konten. Ein erster Lauf liefert den Stand der früheren Bereiche
	baseline := admin.postHTMX(t, "/admin/settings/keycloak/import", nil)
	s.check(t, "Übernehmen vorab: nichts angelegt", "200|0", baseline.code()+"|"+reportCount(baseline.Body, "Angelegt"))
	_, registration = s.registerLocally(t, "KcImportAlt", "kc-importalt@example.org")
	s.check(t, "Vorbereitung: kc-importalt", "303", registration.code())
	s.giveRole(t, "kc-importalt@example.org", teamRoleID)
	s.exec(t, "UPDATE users SET email_confirmed_at=now() WHERE email='kc-importalt@example.org'")
	existingMemberSubject := fake.AddUser(keycloaktest.User{Email: "kc-importalt@example.org", IsEnabled: true, IsEmailVerified: true})
	fake.AddUser(keycloaktest.User{Email: "kc-import1@example.org", FirstName: "Imke", LastName: "Import", Password: "respawn123", IsEnabled: true, IsEmailVerified: true})
	fake.AddUser(keycloaktest.User{Email: "kc-import2@example.org", IsEnabled: true})
	fake.AddUser(keycloaktest.User{Email: "kc-import3@example.org", IsEnabled: false, IsEmailVerified: true})
	fake.AddUser(keycloaktest.User{Email: "kc-service@example.org", Username: "service-account-respawn", IsEnabled: true, IsEmailVerified: true})
	usersBefore := s.queryText(t, "SELECT count(*) FROM users")
	// Neu ohne Konto: kc-import1 bis 3
	withoutAccount := mustAtoi(t, reportCount(baseline.Body, "Ohne Respawn-Konto")) + 3
	logLengthBefore = len(appLog.String())
	imported := admin.postHTMX(t, "/admin/settings/keycloak/import", nil)
	s.check(t, "Übernehmen: im Log, wer es war und was geschah", "by="+s.chefID+" created=0 linked=1 skipped="+reportCount(imported.Body, "Übersprungen")+
		" failed=0 without_account="+fmt.Sprint(withoutAccount)+" is_complete=true", s.transferLogLine(importLogMessage, logLengthBefore))
	s.check(t, "Übernehmen: bestehende Teilnehmer bleiben lokal und stehen nicht im Bericht", "true|true|0|0",
		s.keycloakAccess(t, "kc-transfer6@example.org")+"|"+
			has(imported.Body, "kc-transfer6@")+"|"+has(imported.Body, "kc-teilgleich@"))
	s.check(t, "Übernehmen: kc-transfer4 (in Respawn unbestätigt) übersprungen, nicht verknüpft", "1|true",
		has(imported.Body, "kc-transfer4@example.org – E-Mail-Adresse in Respawn nicht bestätigt")+"|"+
			s.queryText(t, "SELECT (keycloak_subject IS NULL)::text FROM users WHERE email='kc-transfer4@example.org'"))
	s.check(t, "Übernehmen: bestehendes Team-Konto verknüpft", existingMemberSubject,
		s.queryText(t, "SELECT keycloak_subject FROM users WHERE email='kc-importalt@example.org'"))
	s.check(t, "Übernehmen: angelegt 0, verknüpft 1, fehlgeschlagen 0; ohne Konto nur gezählt", "200|0|1|0|"+fmt.Sprint(withoutAccount)+"|0|0|1",
		imported.code()+"|"+reportCount(imported.Body, "Angelegt")+"|"+reportCount(imported.Body, "Verknüpft")+"|"+reportCount(imported.Body, "Fehlgeschlagen")+
			"|"+reportCount(imported.Body, "Ohne Respawn-Konto")+"|"+has(imported.Body, "kc-import1@")+"|"+has(imported.Body, "kc-import2@")+
			"|"+has(imported.Body, "beim ersten Anmelden"))
	s.check(t, "… kein neues Konto", usersBefore, s.queryText(t, "SELECT count(*) FROM users"))
	s.check(t, "kc-import1: erste Anmeldung → Profil vervollständigen", "303 /account/complete",
		s.newClient(t).post(t, "/login", formValues("email", "kc-import1@example.org", "password", "respawn123")).codeAndRedirect())
	s.check(t, "… Konto unverknüpft mit lokalem Passwort, Rolle Teilnehmer", "true|true|Teilnehmer",
		s.keycloakAccess(t, "kc-import1@example.org")+"|"+
			s.queryText(t, "SELECT r.name FROM users u JOIN user_roles ur ON ur.user_id=u.id JOIN roles r ON r.id=ur.role_id WHERE u.email='kc-import1@example.org'"))
	importedFake, _ := fakeUserByEmail(fake, "kc-import1@example.org")
	s.check(t, "… in Keycloak unverändert", "true|respawn123", fmt.Sprint(importedFake.IsEnabled)+"|"+importedFake.Password)
	withoutHTMXImport := admin.post(t, "/admin/settings/keycloak/import", nil)
	s.check(t, "Übernehmen ohne HTMX: Weiterleitung zur Seite", "303 /admin/settings/keycloak", withoutHTMXImport.codeAndRedirect())

	// Mit einer Team-Standardrolle gehören neue Konten ins Team und werden verknüpft angelegt.
	// Die Konten werden danach wieder entfernt, damit die folgenden Prüfungen sie nicht sehen
	highestUserID := s.queryText(t, "SELECT max(id) FROM users")
	importTeamRoleID := s.createTeamRole(t, "KcImportTeam", true)
	fake.AddUser(keycloaktest.User{Email: "kc-import4@example.org", Username: "Kc\u200BImport\x00Vier", FirstName: "Imke\nMaria", LastName: "Import\x00",
		IsEnabled: true, IsEmailVerified: true})
	teamImport := admin.postHTMX(t, "/admin/settings/keycloak/import", nil)
	s.check(t, "Team-Standardrolle: Namen mit NUL, Umbruch und unsichtbaren Zeichen bereinigt übernommen", "KcImportVier|Imke Maria|Import",
		s.queryText(t, "SELECT nickname||'|'||first_name||'|'||last_name FROM users WHERE email='kc-import4@example.org'"))
	s.check(t, "Team-Standardrolle: unbestätigte Adresse übersprungen, niemand nur gezählt", "1|0",
		has(teamImport.Body, "kc-import2@example.org – E-Mail-Adresse in Keycloak nicht bestätigt")+"|"+reportCount(teamImport.Body, "Ohne Respawn-Konto"))
	s.check(t, "… kc-import3 verknüpft angelegt, gesperrt, ohne Passwort und Geburtsdatum, Nickname, Adresse bestätigt", "true|false|true|true|kc-import3|true",
		s.queryText(t, "SELECT (keycloak_subject IS NOT NULL)::text||'|'||is_active::text||'|'||(password_hash IS NULL)::text||'|'||(birth_date IS NULL)::text||'|'||nickname||'|'||(email_confirmed_at IS NOT NULL)::text FROM users WHERE email='kc-import3@example.org'"))
	s.check(t, "… kc-import2 und Service-Account ohne Konto", "0",
		s.queryText(t, "SELECT count(*) FROM users WHERE email IN ('kc-import2@example.org','kc-service@example.org')"))
	again = admin.postHTMX(t, "/admin/settings/keycloak/import", nil)
	s.check(t, "Zweites Übernehmen: angelegt 0", "0", reportCount(again.Body, "Angelegt"))
	s.exec(t, "DELETE FROM users WHERE id > $1::bigint", highestUserID)
	s.deleteRole(t, importTeamRoleID)

	// ---------- 4. Lokale Passwort-Kopien löschen ----------
	s.saveKeycloakSettings(t, fake, true, true)
	s.check(t, "kc-transfer1: Login mit Kopie", "303",
		s.newClient(t).post(t, "/login", formValues("email", "kc-transfer1@example.org", "password", "respawn123")).code())
	s.check(t, "… Kopie vorhanden", "true", s.queryText(t, "SELECT (password_hash IS NOT NULL)::text FROM users WHERE email='kc-transfer1@example.org'"))
	logLengthBefore = len(appLog.String())
	cleared := admin.postHTMX(t, "/admin/settings/keycloak/local-passwords/clear", nil)
	keptCopies, failedCopies := reportCount(cleared.Body, "Behalten"), reportCount(cleared.Body, "Fehlgeschlagen")
	s.check(t, "Kopien löschen: im Log, wer es war und was geschah", "by="+s.chefID+" cleared=1 kept="+keptCopies+" failed="+failedCopies+" is_complete=true",
		s.transferLogLine(copiesLogMessage, logLengthBefore))
	s.check(t, "Kopien löschen: gelöscht 1, behalten mindestens 1", "200|1|true",
		cleared.code()+"|"+reportCount(cleared.Body, "Gelöscht")+"|"+fmt.Sprint(reportCount(cleared.Body, "Behalten") != "" && reportCount(cleared.Body, "Behalten") != "0"))
	s.check(t, "… kc-transfer1 ohne Kopie, kc-transfer2 (kein Passwort in Keycloak) und chef behalten sie", "true|true|true",
		s.queryText(t, "SELECT (password_hash IS NULL)::text FROM users WHERE email='kc-transfer1@example.org'")+"|"+
			s.queryText(t, "SELECT (password_hash IS NOT NULL)::text FROM users WHERE email='kc-transfer2@example.org'")+"|"+
			s.queryText(t, "SELECT (password_hash IS NOT NULL)::text FROM users WHERE email='chef@example.org'"))
	// Ein einzelnes Konto, zu dem Keycloak 404 antwortet, bricht den Lauf nicht ab und behält seine Kopie
	fake.HideAdminPath("/users/" + s.queryText(t, `SELECT keycloak_subject FROM users WHERE email = 'kc-transfer2@example.org'`))
	logLengthBefore = len(appLog.String())
	withFailure := admin.postHTMX(t, "/admin/settings/keycloak/local-passwords/clear", nil)
	fake.HideAdminPath("")
	s.check(t, "Kopien löschen, 404 für ein Konto: läuft durch, das Konto steht im Bericht und behält seine Kopie", "200|1|true",
		withFailure.code()+"|"+has(withFailure.Body, "kc-transfer2@example.org – Fehler, Details stehen im Log")+"|"+
			s.queryText(t, "SELECT (password_hash IS NOT NULL)::text FROM users WHERE email='kc-transfer2@example.org'"))
	s.check(t, "… im Log als fehlgeschlagen", "by="+s.chefID+" cleared=0 kept="+fmt.Sprint(mustAtoi(t, keptCopies)-1)+" failed="+
		fmt.Sprint(mustAtoi(t, failedCopies)+1)+" is_complete=true", s.transferLogLine(copiesLogMessage, logLengthBefore))
	s.saveKeycloakSettings(t, fake, true, false)

	// ---------- 5. Keycloak nicht erreichbar ----------
	fake.SetAdminUnavailable(true)
	logLengthBefore = len(appLog.String())
	s.check(t, "Admin-API aus: Übertragen und Übernehmen → 503", "503|503", admin.postHTMX(t, "/admin/settings/keycloak/transfer", nil).code()+"|"+
		admin.postHTMX(t, "/admin/settings/keycloak/import", nil).code())
	fake.SetAdminUnavailable(false)
	s.check(t, "… im Log als abgebrochen", "by="+s.chefID+" created=0 linked=0 skipped=0 failed=0 is_complete=false|by="+
		s.chefID+" created=0 linked=0 skipped=0 failed=0 without_account=0 is_complete=false",
		s.transferLogLine(transferLogMessage, logLengthBefore)+"|"+s.transferLogLine(importLogMessage, logLengthBefore))
	fake.SetUnavailable(true)
	unlinkedDuringOutage := s.queryText(t, "SELECT count(*) FROM users WHERE keycloak_subject IS NULL")
	outage := admin.postHTMX(t, "/admin/settings/keycloak/transfer", nil)
	s.check(t, "Keycloak aus: Übertragen → 503 mit Hinweis, nichts geändert", "503|1|"+unlinkedDuringOutage,
		outage.code()+"|"+has(outage.Body, "nicht möglich")+"|"+s.queryText(t, "SELECT count(*) FROM users WHERE keycloak_subject IS NULL"))
	s.check(t, "Keycloak aus: Übernehmen → 503", "503", admin.postHTMX(t, "/admin/settings/keycloak/import", nil).code())
	fake.SetUnavailable(false)
}

// mustAtoi wandelt eine Zahl aus einer SQL-Abfrage um und bricht den Test bei einem Fehler ab.
func mustAtoi(t *testing.T, text string) int {
	t.Helper()
	var number int
	if _, err := fmt.Sscan(text, &number); err != nil {
		t.Fatalf("keine Zahl: %q", text)
	}
	return number
}

// ---------- Synchronisation Respawn → Keycloak ----------

// saveKeycloakSyncSettings speichert die Einstellungen für den Fake-Keycloak mit oder ohne
// Gruppen- und Konten-Synchronisation (Obergruppe „Respawn“). Das Speichern löst einen
// vollständigen Lauf aus, bevor die Antwort kommt.
func (s *suite) saveKeycloakSyncSettings(t *testing.T, fake *keycloaktest.Server, isSyncEnabled bool) {
	t.Helper()
	form := formValues("is_enabled", "on", "issuer_url", fake.IssuerURL(), "client_id", "respawn", "client_secret", "geheim",
		"allows_new_users", "on", "group_parent_name", "Respawn")
	if isSyncEnabled {
		form.Set("is_account_sync_enabled", "on")
	}
	s.check(t, "Synchronisations-Einstellungen speichern", "/admin/settings/keycloak", s.adminClient.postHTMX(t, "/admin/settings/keycloak", form).header("HX-Redirect"))
}

// testKeycloakAccountSync prüft die Synchronisation von Gruppen, Mitgliedschaften, Status und
// Namen nach Keycloak: Einschalten, Rollen vergeben, Sperren, Rollen anlegen/umbenennen/löschen,
// Namen, Löschen von Konten, Rückgängigmachen manueller Änderungen, Ausfall und Ausschalten.
func (s *suite) testKeycloakAccountSync(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	ctx := context.Background()
	admin, orga := s.adminClient, s.orgaClient
	participantRoleID := s.queryText(t, "SELECT id FROM roles WHERE name='Teilnehmer'")
	orgaRoleID := s.queryText(t, "SELECT id FROM roles WHERE name='Orga'")
	subjectOf := func(email string) string {
		return s.queryText(t, "SELECT keycloak_subject FROM users WHERE email=$1", email)
	}
	// isMember: ist der Keycloak-Nutzer Mitglied der Gruppe mit diesem Pfad?
	isMember := func(groupPath, subject string) string {
		group, found := fake.GroupByPath(groupPath)
		return fmt.Sprint(found && slices.Contains(group.MemberIDs, subject))
	}
	editForm := func(nickname, email string, extra ...string) url.Values {
		return withValues(profileForm(nickname, email), extra...)
	}

	// ---------- 1. Einschalten: Gruppen für alle Rollen ----------
	s.saveKeycloakSettings(t, fake, true, false)
	// createMember legt als Administrator ein Team-Mitglied an (Passwort respawn123)
	createMember := func(nickname, email string, extra ...string) {
		form := withValues(profileForm(nickname, email), append([]string{"password", "respawn123", "roles", participantRoleID, "roles", teamRoleID}, extra...)...)
		s.check(t, "Vorbereitung: "+email, "303", admin.post(t, "/admin/users", form).code())
	}
	createMember("KcSyncA", "kc-sync-a@example.org", "is_active", "on")
	createMember("KcSyncB", "kc-sync-b@example.org", "is_active", "on")
	// Gesperrt und verknüpft: aktiv anlegen, dann sperren (gesperrt angelegte bleiben lokal)
	createMember("KcSyncZu", "kc-sync-zu@example.org", "is_active", "on")
	s.check(t, "Vorbereitung: kc-sync-zu sperren", "303", admin.saveLoadedPage(t,
		"/admin/users/"+s.queryText(t, "SELECT id FROM users WHERE email='kc-sync-zu@example.org'"),
		editForm("KcSyncZu", "kc-sync-zu@example.org", "roles", participantRoleID, "roles", teamRoleID)).code())
	subjectA, subjectB := subjectOf("kc-sync-a@example.org"), subjectOf("kc-sync-b@example.org")
	s.check(t, "Vorher keine Gruppen in Keycloak", "false", fmt.Sprint(func() bool { _, found := fake.GroupByPath("/Respawn"); return found }()))

	s.saveKeycloakSyncSettings(t, fake, true)
	parentGroup, hasParent := fake.GroupByPath("/Respawn")
	var childNames []string
	for _, group := range fake.Groups() {
		if group.ParentID == parentGroup.ID {
			childNames = append(childNames, group.Name)
		}
	}
	slices.Sort(childNames)
	s.check(t, "Obergruppe /Respawn mit einer Untergruppe je Rolle (auch Administrator)", "true|"+s.queryText(t, "SELECT string_agg(name, ',' ORDER BY name COLLATE \"C\") FROM roles"),
		fmt.Sprint(hasParent)+"|"+strings.Join(childNames, ","))
	s.check(t, "… Gruppen-IDs in den Rollen, Obergruppe in den Einstellungen", "0|"+parentGroup.ID,
		s.queryText(t, "SELECT count(*) FROM roles WHERE keycloak_group_id IS NULL")+"|"+s.queryText(t, "SELECT group_parent_id FROM keycloak_settings WHERE id=1"))
	s.check(t, "Verknüpfte aktive Konten sind in der Gruppe Teilnehmer", "true|true", isMember("/Respawn/Teilnehmer", subjectA)+"|"+isMember("/Respawn/Teilnehmer", subjectB))
	s.check(t, "… ein gesperrtes verknüpftes Konto (kc-sync-zu) nicht", "false", isMember("/Respawn/Teilnehmer", subjectOf("kc-sync-zu@example.org")))
	_, chefInFake := fakeUserByEmail(fake, "chef@example.org")
	s.check(t, "Erster Admin: nicht verknüpft, nicht in Keycloak", "true|false",
		s.queryText(t, "SELECT (keycloak_subject IS NULL)::text FROM users WHERE email='chef@example.org'")+"|"+fmt.Sprint(chefInFake))

	// ---------- 2. Rolle vergeben und entfernen ----------
	idA := s.queryText(t, "SELECT id FROM users WHERE email='kc-sync-a@example.org'")
	withOrga := editForm("KcSyncA", "kc-sync-a@example.org", "is_active", "on", "roles", participantRoleID, "roles", teamRoleID, "roles", orgaRoleID)
	s.check(t, "Rolle Orga vergeben", "303", admin.saveLoadedPage(t, "/admin/users/"+idA, withOrga).code())
	s.check(t, "… sofort Mitglied von /Respawn/Orga und weiter von Teilnehmer", "true|true",
		isMember("/Respawn/Orga", subjectA)+"|"+isMember("/Respawn/Teilnehmer", subjectA))
	withoutOrga := editForm("KcSyncA", "kc-sync-a@example.org", "is_active", "on", "roles", participantRoleID, "roles", teamRoleID)
	s.check(t, "Rolle Orga entfernen", "303", admin.saveLoadedPage(t, "/admin/users/"+idA, withoutOrga).code())
	s.check(t, "… nicht mehr Mitglied von Orga", "false|true", isMember("/Respawn/Orga", subjectA)+"|"+isMember("/Respawn/Teilnehmer", subjectA))

	// ---------- 3. Sperren und Entsperren ----------
	locked := editForm("KcSyncA", "kc-sync-a@example.org", "roles", participantRoleID, "roles", teamRoleID)
	s.check(t, "Konto sperren", "303", admin.saveLoadedPage(t, "/admin/users/"+idA, locked).code())
	lockedFake, _ := fake.User(subjectA)
	s.check(t, "… in Keycloak deaktiviert und in keiner Gruppe", "false|false|false",
		fmt.Sprint(lockedFake.IsEnabled)+"|"+isMember("/Respawn/Teilnehmer", subjectA)+"|"+isMember("/Respawn/Orga", subjectA))
	s.check(t, "Konto entsperren", "303", admin.saveLoadedPage(t, "/admin/users/"+idA, withoutOrga).code())
	unlockedFake, _ := fake.User(subjectA)
	s.check(t, "… in Keycloak wieder aktiv und in der Gruppe", "true|true", fmt.Sprint(unlockedFake.IsEnabled)+"|"+isMember("/Respawn/Teilnehmer", subjectA))

	// ---------- 4. Rollen anlegen, umbenennen, löschen ----------
	created := admin.post(t, "/admin/roles", formValues("name", "SyncRolle", "color", "#336699"))
	syncRoleID := s.queryText(t, "SELECT id FROM roles WHERE name='SyncRolle'")
	s.check(t, "Rolle anlegen", "/admin/roles/"+syncRoleID, created.redirectURL())
	createdGroup, hasCreatedGroup := fake.GroupByPath("/Respawn/SyncRolle")
	s.check(t, "… Gruppe entsteht, ID in der Rolle", "true|"+createdGroup.ID,
		fmt.Sprint(hasCreatedGroup)+"|"+s.queryText(t, "SELECT keycloak_group_id FROM roles WHERE id=$1", syncRoleID))
	s.check(t, "Rolle umbenennen", "303", admin.saveLoadedPage(t, "/admin/roles/"+syncRoleID, formValues("name", "SyncRolle2", "color", "#336699")).code())
	renamedGroup, hasRenamedGroup := fake.GroupByPath("/Respawn/SyncRolle2")
	_, hasOldGroup := fake.GroupByPath("/Respawn/SyncRolle")
	s.check(t, "… Gruppe umbenannt, gleiche ID, alter Name weg", "true|"+createdGroup.ID+"|false",
		fmt.Sprint(hasRenamedGroup)+"|"+renamedGroup.ID+"|"+fmt.Sprint(hasOldGroup))
	s.check(t, "Rolle löschen", "/admin/roles", admin.deleteHTMX(t, "/admin/roles/"+syncRoleID).header("HX-Redirect"))
	_, hasDeletedGroup := fake.GroupByPath("/Respawn/SyncRolle2")
	s.check(t, "… Gruppe gelöscht", "false", fmt.Sprint(hasDeletedGroup))

	// ---------- 5. Namen in „Mein Konto“ ----------
	accountA := s.newClient(t)
	s.check(t, "kc-sync-a: Login", "303", accountA.post(t, "/login", formValues("email", "kc-sync-a@example.org", "password", "respawn123")).code())
	newNames := profileForm("KcSyncA", "kc-sync-a@example.org")
	newNames.Set("first_name", "Annika")
	newNames.Set("last_name", "Sync")
	s.check(t, "Name in Mein Konto ändern", "200", accountA.postHTMX(t, "/account/profile", newNames).code())
	renamedFake, _ := fake.User(subjectA)
	s.check(t, "… Namen in Keycloak", "Annika Sync", renamedFake.FirstName+" "+renamedFake.LastName)

	// ---------- 5a. Namen an der Kasse ----------
	deskEventID := s.queryText(t, `INSERT INTO events (name, starts_at, ends_at, max_participants, min_age)
		VALUES ('Kasse mit Keycloak', now() + interval '30 days', now() + interval '32 days', 50, 0) RETURNING id`)
	s.exec(t, "INSERT INTO event_attendees (event_id, user_id) VALUES ($1::bigint, $2::bigint)", deskEventID, idA)
	s.check(t, "Name an der Kasse ändern", "200", admin.postHTMX(t, checkInURL(deskEventID)+"/attendees/"+idA+"/profile",
		formValues("first_name", "Anneke", "last_name", "Kasse", "birth_date", "1990-01-31")).code())
	deskFake, _ := fake.User(subjectA)
	s.check(t, "… Namen in Keycloak, Konto und Gruppe unverändert", "Anneke Kasse|kc-sync-a@example.org|true|true",
		deskFake.FirstName+" "+deskFake.LastName+"|"+deskFake.Email+"|"+fmt.Sprint(deskFake.IsEnabled)+"|"+isMember("/Respawn/Teilnehmer", subjectA))
	s.exec(t, "DELETE FROM events WHERE id = $1::bigint", deskEventID)

	// ---------- 5b. Einzelabgleich während eines vollen Laufs ----------
	// Der volle Lauf hängt beim Lesen der ersten Gruppe. Das Speichern wartet nicht auf ihn; der
	// Lauf holt den Einzelabgleich am Ende nach – sonst fehlte die Orga-Gruppe, denn wer in welche
	// Gruppe gehört, hat der Lauf da schon aus der Datenbank gelesen.
	listReached, releaseList := blockAdminRequest(fake, http.MethodGet, "/members")
	safetyRelease := time.AfterFunc(30*time.Second, releaseList)
	fullRunDone := make(chan struct{})
	go func() {
		defer close(fullRunDone)
		s.application.SynchronizeKeycloakAccounts(ctx, s.appLogger)
	}()
	<-listReached
	savedAt := time.Now()
	s.check(t, "Rolle Orga vergeben, während der volle Lauf hängt", "303", admin.saveLoadedPage(t, "/admin/users/"+idA, withOrga).code())
	s.check(t, "… Speichern wartet nicht auf den Lauf", "true", fmt.Sprint(time.Since(savedAt) < 10*time.Second))
	s.check(t, "… noch nicht in Keycloak (Lauf läuft noch)", "false", isMember("/Respawn/Orga", subjectA))
	releaseList()
	safetyRelease.Stop()
	<-fullRunDone
	fake.FailAdminRequests(nil)
	s.check(t, "… nach dem Lauf nachgeholt", "true", isMember("/Respawn/Orga", subjectA))
	s.check(t, "Rolle Orga wieder entfernen", "303", admin.saveLoadedPage(t, "/admin/users/"+idA, withoutOrga).code())
	s.check(t, "… nicht mehr Mitglied von Orga", "false", isMember("/Respawn/Orga", subjectA))

	// ---------- 6. Konto löschen ----------
	for _, name := range []string{"Weg", "Bleibt"} {
		createMember("KcSync"+name, "kc-sync-"+strings.ToLower(name)+"@example.org", "is_active", "on")
	}
	subjectGone, subjectStays := subjectOf("kc-sync-weg@example.org"), subjectOf("kc-sync-bleibt@example.org")
	s.check(t, "Neu angelegtes Team-Mitglied ist sofort in der Gruppe Teilnehmer", "true", isMember("/Respawn/Teilnehmer", subjectGone))
	goneID := s.queryText(t, "SELECT id FROM users WHERE email='kc-sync-weg@example.org'")
	s.check(t, "Konto löschen", "/admin/users", admin.deleteHTMX(t, "/admin/users/"+goneID).header("HX-Redirect"))
	goneFake, stillExists := fake.User(subjectGone)
	s.check(t, "… in Keycloak deaktiviert, in keiner Gruppe, aber nicht gelöscht", "true|false|false|0",
		fmt.Sprint(stillExists)+"|"+fmt.Sprint(goneFake.IsEnabled)+"|"+isMember("/Respawn/Teilnehmer", subjectGone)+"|"+
			s.queryText(t, "SELECT count(*) FROM users WHERE id=$1", goneID))
	staysID := s.queryText(t, "SELECT id FROM users WHERE email='kc-sync-bleibt@example.org'")
	fake.SetUnavailable(true)
	refused := admin.deleteHTMX(t, "/admin/users/"+staysID)
	fake.SetUnavailable(false)
	staysFake, _ := fake.User(subjectStays)
	s.check(t, "Keycloak aus: Löschen → 503 mit Hinweis, Konto bleibt", "503|1|1|true|true",
		refused.code()+"|"+has(refused.Body, "kann gerade nicht gelöscht werden")+"|"+s.queryText(t, "SELECT count(*) FROM users WHERE id=$1", staysID)+"|"+
			fmt.Sprint(staysFake.IsEnabled)+"|"+isMember("/Respawn/Teilnehmer", subjectStays))

	// ---------- 7. Manuelle Änderungen in Keycloak werden zurückgenommen ----------
	orgaGroup, _ := fake.GroupByPath("/Respawn/Orga")
	participantGroup, _ := fake.GroupByPath("/Respawn/Teilnehmer")
	parentGroup, _ = fake.GroupByPath("/Respawn")
	unknownUserID := fake.AddUser(keycloaktest.User{Email: "kc-sync-fremd@example.org", IsEnabled: true, IsEmailVerified: true})
	foreignGroupID := fake.AddGroup("", "Fremd")
	fake.AddGroupMember(foreignGroupID, unknownUserID)
	fake.AddGroupMember(orgaGroup.ID, subjectB)
	fake.AddGroupMember(participantGroup.ID, unknownUserID)
	fake.AddGroup(parentGroup.ID, "Extra")
	fake.SetUserEnabled(subjectB, false)
	fake.SetUserNames(subjectB, "Falsch", "Name")
	s.application.SynchronizeKeycloakAccounts(ctx, s.appLogger)
	_, hasExtra := fake.GroupByPath("/Respawn/Extra")
	foreignGroup, hasForeign := fake.GroupByPath("/Fremd")
	repairedFake, _ := fake.User(subjectB)
	s.check(t, "Voller Lauf: fremdes Mitglied, unbekannter Nutzer und Extra-Untergruppe sind weg", "false|false|false",
		isMember("/Respawn/Orga", subjectB)+"|"+isMember("/Respawn/Teilnehmer", unknownUserID)+"|"+fmt.Sprint(hasExtra))
	s.check(t, "… Status und Namen zurückgesetzt", "true|Max Muster",
		fmt.Sprint(repairedFake.IsEnabled)+"|"+repairedFake.FirstName+" "+repairedFake.LastName)
	s.check(t, "… Gruppe außerhalb von /Respawn bleibt unberührt, mit ihrem Mitglied", "true|true",
		fmt.Sprint(hasForeign)+"|"+fmt.Sprint(slices.Contains(foreignGroup.MemberIDs, unknownUserID)))

	// ---------- 8. Keycloak nicht erreichbar bei Rollenänderung ----------
	idB := s.queryText(t, "SELECT id FROM users WHERE email='kc-sync-b@example.org'")
	fake.SetUnavailable(true)
	changedDuringOutage := admin.saveLoadedPage(t, "/admin/users/"+idB,
		editForm("KcSyncB", "kc-sync-b@example.org", "is_active", "on", "roles", participantRoleID, "roles", orgaRoleID))
	fake.SetUnavailable(false)
	s.check(t, "Keycloak aus: Rolle wird trotzdem lokal gespeichert", "303|1|false",
		changedDuringOutage.code()+"|"+s.queryText(t, "SELECT count(*) FROM user_roles WHERE user_id=$1 AND role_id=$2", idB, orgaRoleID)+"|"+isMember("/Respawn/Orga", subjectB))
	s.application.SynchronizeKeycloakAccounts(ctx, s.appLogger)
	s.check(t, "… der nächste volle Lauf holt die Mitgliedschaft nach", "true", isMember("/Respawn/Orga", subjectB))

	// ---------- 8b. Admin-Oberfläche des Abgleichs (Abgleich an) ----------
	s.check(t, "Sync: Orga → 403, anonym → 303", "403|303",
		orga.postHTMX(t, "/admin/settings/keycloak/sync", nil).code()+"|"+s.anonymous.post(t, "/admin/settings/keycloak/sync", nil).code())
	syncRun := admin.postHTMX(t, "/admin/settings/keycloak/sync", nil)
	s.check(t, "Sync: Admin bekommt das Fragment mit den Zählern", "200|1|1|1",
		syncRun.code()+"|"+has(syncRun.Body, `id="keycloak-sync-report"`)+"|"+has(syncRun.Body, "Letzter Lauf")+"|"+has(syncRun.Body, "Gruppen angelegt"))
	pageWithRun := admin.get(t, "/admin/settings/keycloak").Body
	s.check(t, "… die Seite zeigt Karte, Knopf und den letzten Lauf", "1|1|1|0",
		has(pageWithRun, "Abgleich mit Keycloak")+"|"+has(pageWithRun, "Jetzt abgleichen")+"|"+has(pageWithRun, "Letzter Lauf")+"|"+has(pageWithRun, "Noch kein Lauf"))
	s.check(t, "… im Log: wer ihn gestartet hat", "1", has(appLog.String(), `msg="keycloak sync started by hand" by=`+s.chefID+"\n"))
	s.check(t, "Sync ohne HTMX: Weiterleitung auf die Keycloak-Seite", "/admin/settings/keycloak", admin.post(t, "/admin/settings/keycloak/sync", nil).redirectURL())
	orgaRoleForm := admin.get(t, "/admin/roles/"+orgaRoleID).Body
	s.check(t, "Rollenformular zeigt den Gruppenpfad", "1", has(orgaRoleForm, "Gruppe in Keycloak: <code>/Respawn/Orga</code>"))
	linkedUserID := s.queryText(t, "SELECT id FROM users WHERE email='kc-sync-b@example.org'")
	linkedUserPage := admin.get(t, "/admin/users/"+linkedUserID).Body
	s.check(t, "Nutzerformular verknüpfter Konten: Gruppen, Sperr-Hinweis, Löschhinweis", "1|1|1|0",
		has(linkedUserPage, "Gruppen in Keycloak: Orga, Teilnehmer")+"|"+has(linkedUserPage, "Sperren deaktiviert das Konto auch in Keycloak")+"|"+
			has(linkedUserPage, "wird deaktiviert und aus allen Gruppen genommen")+"|"+has(linkedUserPage, "In Keycloak deaktiviert."))
	lockedUserID := s.queryText(t, "SELECT id FROM users WHERE email='kc-sync-zu@example.org'")
	s.check(t, "Gesperrtes verknüpftes Konto: „In Keycloak deaktiviert.“", "1", has(admin.get(t, "/admin/users/"+lockedUserID).Body, "In Keycloak deaktiviert."))
	firstAdminPage := admin.get(t, "/admin/users/"+s.queryText(t, "SELECT id FROM users WHERE is_first_admin")).Body
	s.check(t, "Erster Administrator: nichts davon", "0|0|0",
		has(firstAdminPage, "Gruppen in Keycloak")+"|"+has(firstAdminPage, "Sperren deaktiviert das Konto auch in Keycloak")+"|"+has(firstAdminPage, "aus allen Gruppen genommen"))
	fake.SetUnavailable(true)
	unavailableRun := admin.postHTMX(t, "/admin/settings/keycloak/sync", nil)
	fake.SetUnavailable(false)
	s.check(t, "Sync bei Keycloak-Ausfall: 503 mit Hinweis", "503|1", unavailableRun.code()+"|"+has(unavailableRun.Body, "nicht erreichbar"))

	// ---------- 9. Ausschalten ----------
	s.saveKeycloakSyncSettings(t, fake, false)
	_, hasParentAfterOff := fake.GroupByPath("/Respawn")
	_, hasChildAfterOff := fake.GroupByPath("/Respawn/Teilnehmer")
	_, hasForeignAfterOff := fake.GroupByPath("/Fremd")
	offFake, _ := fake.User(subjectA)
	s.check(t, "Ausgeschaltet: Obergruppe und Untergruppen gelöscht, fremde Gruppe bleibt", "false|false|true",
		fmt.Sprint(hasParentAfterOff)+"|"+fmt.Sprint(hasChildAfterOff)+"|"+fmt.Sprint(hasForeignAfterOff))
	s.check(t, "… alle Gruppen-IDs und die Obergruppen-ID geleert, Konto-Status bleibt", "0||true",
		s.queryText(t, "SELECT count(*) FROM roles WHERE keycloak_group_id IS NOT NULL")+"|"+s.queryText(t, "SELECT group_parent_id FROM keycloak_settings WHERE id=1")+"|"+fmt.Sprint(offFake.IsEnabled))
	s.application.SynchronizeKeycloakAccounts(ctx, s.appLogger)
	_, hasParentAfterRun := fake.GroupByPath("/Respawn")
	s.check(t, "… ein weiterer Lauf legt nichts wieder an", "false", fmt.Sprint(hasParentAfterRun))
	s.saveKeycloakSettings(t, fake, true, false)
	disabledRun := admin.postHTMX(t, "/admin/settings/keycloak/sync", nil)
	disabledPage := admin.get(t, "/admin/settings/keycloak").Body
	s.check(t, "Abgleich aus: Sync → 409 mit Hinweis, Karte ohne Knopf", "409|1|1|0",
		disabledRun.code()+"|"+has(disabledRun.Body, "Abgleich ist ausgeschaltet")+"|"+has(disabledPage, "Abgleich mit Keycloak")+"|"+has(disabledPage, "Jetzt abgleichen"))
	s.check(t, "Abgleich aus: Rollenformular ohne Gruppenpfad", "0", has(admin.get(t, "/admin/roles/"+orgaRoleID).Body, "Gruppe in Keycloak"))

	// ---------- 10. Zugriff ----------
	s.check(t, "Orga: Keycloak-Seite weiter verboten", "403", orga.get(t, "/admin/settings/keycloak").code())
}
