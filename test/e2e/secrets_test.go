//go:build e2e

// Bereich Geheimnisse: gespeicherte Zugangsdaten (Mail-Passwort, Keycloak-, Discord- und
// PayPal-Secret), die nach einem geänderten APP_SECRET_KEY nicht mehr lesbar sind. Dafür
// startet der Test eine zweite App auf derselben Datenbank, aber mit anderem Schlüssel.

package e2e

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/app"
	"respawn/internal/mail"
	"respawn/internal/secrets"
)

// unreadableSecretHint ist der Anfang des Hinweises aus den Fragmenten secret_unreadable_alert und
// secret_unreadable_notice.
const unreadableSecretHint = "lässt sich nicht entschlüsseln"

// secretColumns sind die Spalten mit verschlüsselten Geheimnissen (Tabelle, Spalte).
var secretColumns = [][2]string{
	{"mail_settings", "password_encrypted"},
	{"keycloak_settings", "client_secret_encrypted"},
	{"discord_settings", "client_secret_encrypted"},
	{"paypal_settings", "client_secret_encrypted"},
	{"push_settings", "private_key_encrypted"},
}

// testUnreadableSecrets prüft den Hinweis „neu eintragen“ unter Admin → E-Mail, Keycloak,
// Discord und PayPal, wenn ein Geheimnis mit einem anderen Schlüssel verschlüsselt wurde. Wer dort nichts
// ändern darf, liest stattdessen, dass das nur ein Administrator kann.
func (s *suite) testUnreadableSecrets(t *testing.T) {
	admin := s.adminClient
	if admin == nil {
		t.Fatalf("admin-sitzung fehlt – vorige bereiche fehlgeschlagen")
	}
	ctx := context.Background()

	// 1. Alte Werte merken und am Ende zurückschreiben – die laufende App hat sie im Speicher
	storedValues := map[[2]string]string{}
	for _, column := range secretColumns {
		storedValues[column] = s.queryText(t, "SELECT "+column[1]+" FROM "+column[0]+" WHERE id = 1")
	}
	defer func() {
		for _, column := range secretColumns {
			s.exec(t, "UPDATE "+column[0]+" SET "+column[1]+" = $1 WHERE id = 1", storedValues[column])
		}
	}()

	// 2. Jedes Geheimnis mit dem Testschlüssel verschlüsseln
	testBox, err := secrets.New(testSecretKey)
	if err != nil {
		t.Fatal(err)
	}
	encryptedSecret, err := testBox.Encrypt("altes-geheimnis")
	if err != nil {
		t.Fatal(err)
	}
	for _, column := range secretColumns {
		s.exec(t, "UPDATE "+column[0]+" SET "+column[1]+" = $1 WHERE id = 1", encryptedSecret)
	}

	// 3. Laufende App (gleicher Schlüssel): kein Hinweis
	for _, path := range []string{"/admin/settings/mail", "/admin/settings/keycloak", "/admin/settings/discord", "/admin/settings/paypal",
		"/admin/settings/push"} {
		s.check(t, "Gleicher Schlüssel: kein Hinweis auf "+path, "0", has(admin.get(t, path).Body, unreadableSecretHint))
	}

	// 4. Zweite App mit anderem Schlüssel auf derselben Datenbank; die Sitzung des Admins gilt
	//    dort auch (Sitzungen liegen in der Datenbank, das Cookie-Jar ignoriert den Port)
	otherKey := bytes.Repeat([]byte{0x42}, 32)
	otherSuite, stopOtherApp := s.startOtherApp(t, otherKey)
	defer stopOtherApp()
	otherAdmin := &client{suite: otherSuite, httpClient: admin.httpClient}

	const managerRoleName = "E2E Anbindungen"
	manager, managerID := s.createAccountWithRole(t, managerRoleName, "AnbindungsManager", "anbindungen@example.org",
		"admin.access", "mail.manage", "keycloak.manage", "discord.manage", "paypal.manage")
	defer s.deleteSettingsManager(t, settingsManager{userID: managerID, roleName: managerRoleName})
	otherManager := &client{suite: otherSuite, httpClient: manager.httpClient}

	for path, subject := range map[string]string{
		"/admin/settings/mail":     "Das gespeicherte Passwort",
		"/admin/settings/keycloak": "Das gespeicherte Client-Secret",
		"/admin/settings/discord":  "Der gespeicherte Bot-Token oder das Client Secret",
		"/admin/settings/paypal":   "Das gespeicherte Secret",
	} {
		page := otherAdmin.get(t, path)
		s.check(t, "Anderer Schlüssel: Hinweis auf "+path, "200|1|1",
			page.code()+"|"+has(page.Body, subject+" "+unreadableSecretHint)+"|"+has(page.Body, "Bitte neu eintragen."))
		managerPage := otherManager.get(t, path)
		s.check(t, "… nur Fachrecht: verweist auf einen Administrator", "200|1|1|0",
			managerPage.code()+"|"+has(managerPage.Body, subject+" "+unreadableSecretHint)+"|"+
				has(managerPage.Body, "Neu eintragen kann das nur ein Administrator.")+"|"+has(managerPage.Body, "Bitte neu eintragen."))
	}
	// Push: ein Schlüsselpaar trägt man nicht neu ein, man erzeugt es neu – anderer Hinweis
	pushPage := otherAdmin.get(t, "/admin/settings/push")
	s.check(t, "Anderer Schlüssel: Hinweis auf /admin/settings/push", "200|1|1|0",
		pushPage.code()+"|"+has(pushPage.Body, "Der gespeicherte private Schlüssel "+unreadableSecretHint)+"|"+
			has(pushPage.Body, "unten neue Schlüssel erzeugen")+"|"+has(pushPage.Body, "Bitte neu eintragen."))

	// Die Übersicht nennt die Anbindungen mit nicht lesbarem Geheimnis (Karte System und je eine Karte)
	overviewPage := otherAdmin.get(t, "/admin").Body
	systemSecrets := overviewValue(overviewPage, "System", "Zugangsdaten")
	s.check(t, "Anderer Schlüssel: Übersicht nennt jede Anbindung", "1|1|1|1|1|1",
		has(systemSecrets, "nicht lesbar")+"|"+has(systemSecrets, "Discord")+"|"+has(systemSecrets, "E-Mail")+"|"+
			has(systemSecrets, "PayPal")+"|"+has(systemSecrets, "Keycloak")+"|"+has(systemSecrets, "Web-Push"))
	s.check(t, "Anderer Schlüssel: Karte der Anbindung zeigt es", "1|1",
		has(overviewCard(overviewPage, "E-Mail"), "Zugangsdaten nicht lesbar")+"|"+has(overviewCard(overviewPage, "PayPal"), "Zugangsdaten nicht lesbar"))
	s.check(t, "Gleicher Schlüssel: Übersicht ohne diese Zeile", "",
		overviewValue(admin.get(t, "/admin").Body, "System", "Zugangsdaten"))

	// 5. Ein neu eingetragenes Passwort beseitigt den Hinweis (Service mit dem anderen Schlüssel)
	otherBox, err := secrets.New(otherKey)
	if err != nil {
		t.Fatal(err)
	}
	mailService, err := mail.Load(ctx, s.db, otherBox, mail.Site{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	current := mailService.Current()
	input := mail.SettingsInput{IsEnabled: current.IsEnabled, Host: current.Host, Port: strconv.Itoa(current.Port),
		Encryption: current.Encryption, Username: current.Username, Password: "neues-passwort",
		FromAddress: current.FromAddress, FromName: current.FromName, ReplyToAddress: current.ReplyToAddress,
		RequiresRegistrationConfirmation: current.RequiresRegistrationConfirmation}
	s.check(t, "Mail-Service: Hinweis vor dem Speichern", "1", boolText(mailService.IsSecretUnreadable()))
	if _, _, err := mailService.Update(ctx, input); err != nil {
		t.Fatalf("neues passwort speichern: %v", err)
	}
	s.check(t, "Mail-Service: nach neuem Passwort kein Hinweis, Passwort lesbar", "0|neues-passwort",
		boolText(mailService.IsSecretUnreadable())+"|"+mailService.Current().Password)

	s.testDeletionWithUnreadableSecret(t, otherKey)
}

// startOtherApp startet eine zweite App mit eigenem Schlüssel auf derselben Datenbank. Sie liest die Einstellungen so, wie sie
// jetzt gespeichert sind. Sitzungen gelten auch dort.
func (s *suite) startOtherApp(t *testing.T, secretKey []byte) (otherSuite *suite, stop func()) {
	t.Helper()
	otherConfig := s.appConfig
	otherConfig.SecretKey = secretKey
	otherApplication, err := app.New(context.Background(), otherConfig, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("zweite app starten: %v", err)
	}
	otherServer := httptest.NewServer(otherApplication.Handler)
	copied := *s
	copied.baseURL = otherServer.URL
	return &copied, func() {
		otherServer.Close()
		otherApplication.Close()
	}
}

// testDeletionWithUnreadableSecret prüft das Löschen verknüpfter Konten, wenn die Anbindung an Keycloak an ist, ihr Secret
// aber nicht mehr lesbar: Respawn kann das Konto dort nicht sperren und löscht es deshalb auch hier nicht. Ist die Anbindung
// bewusst aus, geht es. Das Secret ist beim Aufruf schon mit einem anderen Schlüssel als otherKey verschlüsselt.
func (s *suite) testDeletionWithUnreadableSecret(t *testing.T, otherKey []byte) {
	const linkedEmail, localEmail = "geheim-verknuepft@example.org", "geheim-lokal@example.org"
	s.registerPlayer(t, "GeheimVerknuepft", linkedEmail)
	s.registerPlayer(t, "GeheimLokal", localEmail)
	s.exec(t, "UPDATE users SET keycloak_subject = 'geheim-subject' WHERE email = $1", linkedEmail)
	const connectionSQL = "SELECT is_enabled || '|' || issuer_url || '|' || client_id FROM keycloak_settings WHERE id = 1"
	stored := strings.Split(s.queryText(t, connectionSQL), "|")
	defer s.exec(t, "UPDATE keycloak_settings SET is_enabled = $1::boolean, issuer_url = $2, client_id = $3 WHERE id = 1", stored[0], stored[1], stored[2])
	// deleteAccount löscht das Konto in einer App mit anderem Schlüssel: „Status|Ziel|Meldung|noch vorhanden“
	deleteAccount := func(isEnabled bool, email string) string {
		s.exec(t, "UPDATE keycloak_settings SET is_enabled = $1, issuer_url = 'http://127.0.0.1:9/realms/test', client_id = 'respawn' WHERE id = 1", isEnabled)
		otherSuite, stop := s.startOtherApp(t, otherKey)
		defer stop()
		otherAdmin := &client{suite: otherSuite, httpClient: s.adminClient.httpClient}
		answer := otherAdmin.deleteHTMX(t, "/admin/users/"+s.queryText(t, "SELECT id FROM users WHERE email = $1", email))
		return answer.code() + "|" + answer.header("HX-Redirect") + "|" +
			has(answer.Body, "Keycloak ist nicht erreichbar, nicht vollständig eingerichtet oder lehnt das Sperren ab (Details im Log) – "+deletionRefusedMessage) + "|" +
			s.queryText(t, "SELECT count(*) FROM users WHERE email = $1", email)
	}
	s.check(t, "Anbindung an, Secret nicht lesbar: verknüpftes Konto → 503, bleibt", "503||1|1", deleteAccount(true, linkedEmail))
	s.check(t, "… nicht verknüpftes Konto lässt sich löschen", "200|/admin/users|0|0", deleteAccount(true, localEmail))
	s.check(t, "Anbindung aus: verknüpftes Konto lässt sich löschen", "200|/admin/users|0|0", deleteAccount(false, linkedEmail))
}
