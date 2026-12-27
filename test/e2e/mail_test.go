//go:build e2e

package e2e

// Bereich „E-Mail“: Mailserver unter Admin → E-Mail (Rechte, Menü, Formularfehler, Schutz
// vor Header-Injection), verschlüsselte Ablage des Passworts (nie im HTML, bleibt bei leerem
// Feld), Baseline beim Einschalten und die Testmail gegen einen Fake-SMTP-Server im Prozess
// (Erfolg mit Absender, Empfänger, Betreff und beiden Teilen; Fehler wird als letzter Fehler
// gespeichert). Nie ein echter Mailserver.

import (
	"net/url"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/mail/mailtest"
)

// settingsManager ist ein Konto, das den Admin-Bereich öffnen darf und genau ein Fachrecht hat, aber
// kein Administrator ist: Es sieht die Einstellungsseite, ändert aber nichts daran.
type settingsManager struct {
	client   *client
	userID   string
	roleName string
}

// createSettingsManager legt ein Konto mit admin.access und dem genannten Recht an (Passwort passwort123).
// deleteSettingsManager räumt es wieder weg, damit spätere Bereiche nichts Zusätzliches zählen.
func (s *suite) createSettingsManager(t *testing.T, nickname, email, permission string) settingsManager {
	t.Helper()
	roleName := "E2E " + permission
	managerClient, userID := s.createAccountWithRole(t, roleName, nickname, email, "admin.access", permission)
	return settingsManager{client: managerClient, userID: userID, roleName: roleName}
}

// deleteSettingsManager löscht Konto und Rolle von createSettingsManager.
func (s *suite) deleteSettingsManager(t *testing.T, manager settingsManager) {
	t.Helper()
	s.exec(t, "DELETE FROM users WHERE id=$1", manager.userID)
	s.exec(t, "DELETE FROM roles WHERE name=$1", manager.roleName)
}

// checkAdministratorsOnly prüft, dass das Fachrecht zum Speichern unter path nicht reicht: 403 mit Meldung
// (HTMX zeigt sie als Toast), 403 ohne HTMX und 403 für einen Administrator, der das Konto übernommen hat.
// Ob in der Datenbank wirklich nichts anders ist, prüft der Aufrufer.
func (s *suite) checkAdministratorsOnly(t *testing.T, manager settingsManager, path string, form url.Values) {
	t.Helper()
	refused := manager.client.postHTMX(t, path, form)
	s.check(t, "Nur Fachrecht: POST "+path+" → 403 mit Meldung", "403|1",
		refused.code()+"|"+has(refused.Body, "Das dürfen nur Administratoren."))
	s.check(t, "… ohne HTMX ebenso 403", "403", manager.client.post(t, path, form).code())
	impersonator := s.newClient(t)
	impersonator.post(t, "/login", formValues("email", "chef@example.org", "password", "geheim123"))
	s.check(t, "… Administrator übernimmt das Konto", "/",
		impersonator.postHTMX(t, "/admin/users/"+manager.userID+"/impersonate", nil).header("HX-Redirect"))
	s.check(t, "… und bekommt während der Übernahme 403", "403", impersonator.postHTMX(t, path, form).code())
}

// testMail prüft Admin → E-Mail und die Testmail.
func (s *suite) testMail(t *testing.T) {
	admin, orga, anonymous := s.adminClient, s.orgaClient, s.anonymous
	if admin == nil || orga == nil || anonymous == nil {
		t.Fatalf("sitzungen fehlen – vorige bereiche fehlgeschlagen")
	}
	const password = "mail-passwort-geheim"
	const adminAddress = "chef@example.org"

	fake, err := mailtest.NewServer(mailtest.Options{})
	if err != nil {
		t.Fatalf("fake-smtp starten: %v", err)
	}
	defer fake.Close()
	fakePort := strconv.Itoa(fake.Port())

	// mailForm ist ein vollständiges Formular, das auf den Fake zeigt (ohne Anmeldung); die
	// Paare ersetzen gleichnamige Grundwerte.
	mailForm := func(keyValuePairs ...string) url.Values {
		form := formValues("host", fake.Host(), "port", fakePort, "encryption", "none",
			"from_address", "respawn@respawn.test", "from_name", "Respawn E2E")
		for i := 0; i+1 < len(keyValuePairs); i += 2 {
			form.Set(keyValuePairs[i], keyValuePairs[i+1])
		}
		return form
	}

	// ---------- Zugriff und Menü ----------
	s.check(t, "Admin: Seite", "200", admin.get(t, "/admin/settings/mail").code())
	s.check(t, "Orga: Seite verboten", "403", orga.get(t, "/admin/settings/mail").code())
	s.check(t, "Orga: Speichern verboten", "403", orga.postHTMX(t, "/admin/settings/mail", mailForm()).code())
	s.check(t, "Orga: Testmail verboten", "403", orga.postHTMX(t, "/admin/settings/mail/test", nil).code())
	s.check(t, "Anonym: Login-Weiterleitung", "/login?return_to=%2Fadmin%2Fsettings%2Fmail", anonymous.get(t, "/admin/settings/mail").redirectURL())
	s.check(t, "Anonym: Testmail → Login", "1", has(anonymous.post(t, "/admin/settings/mail/test", nil).redirectURL(), "/login"))
	s.check(t, "Admin-Menü: E-Mail (Admin ja, Orga nein)", "1|0",
		has(admin.get(t, "/admin").Body, `href="/admin/settings/mail"`)+"|"+has(orga.get(t, "/admin").Body, `href="/admin/settings/mail"`))
	s.check(t, "Recht mail.manage keiner Rolle zugewiesen", "0",
		s.queryText(t, "SELECT count(*) FROM role_permissions WHERE permission = 'mail.manage'"))
	page := admin.get(t, "/admin/settings/mail").Body
	s.check(t, "Seite: Passwort nicht gespeichert, kein Schlüssel-Alarm, Testmail aus", "1|0|1",
		has(page, "nicht gespeichert")+"|"+has(page, "APP_SECRET_KEY</code> ist nicht gesetzt")+"|"+
			has(page, `type="submit" disabled>Testmail an mich senden`))

	// ---------- Formularfehler ----------
	invalid := admin.postHTMX(t, "/admin/settings/mail", formValues("is_enabled", "on", "encryption", "starttls"))
	s.check(t, "Aktivieren ohne Server und Absender (HTMX 200, beide Fehler)", "200|1|1",
		invalid.code()+"|"+has(invalid.Body, "Bitte den Mailserver angeben.")+"|"+has(invalid.Body, "Bitte die Absender-Adresse angeben."))
	s.check(t, "… ohne HTMX 422", "422", admin.post(t, "/admin/settings/mail", formValues("is_enabled", "on", "encryption", "starttls")).code())
	s.check(t, "… nichts gespeichert", "|false", s.queryText(t, "SELECT host||'|'||is_enabled FROM mail_settings WHERE id=1"))
	s.check(t, "Port außerhalb 1–65535", "1",
		has(admin.postHTMX(t, "/admin/settings/mail", mailForm("port", "70000")).Body, "Bitte einen Port von 1 bis 65535 angeben."))
	s.check(t, "Unbekannte Verschlüsselung", "1",
		has(admin.postHTMX(t, "/admin/settings/mail", mailForm("encryption", "ssl2")).Body, "Bitte eine Verschlüsselung auswählen."))
	s.check(t, "Server mit Port im Namen", "1",
		has(admin.postHTMX(t, "/admin/settings/mail", mailForm("host", "smtp.example.org:25")).Body, "Bitte einen gültigen Hostnamen"))
	s.check(t, "Ungültige Absender-Adresse", "1",
		has(admin.postHTMX(t, "/admin/settings/mail", mailForm("from_address", "kein-at")).Body, "Bitte eine gültige E-Mail-Adresse"))
	s.check(t, "Zu langer Absender-Name", "1",
		has(admin.postHTMX(t, "/admin/settings/mail", mailForm("from_name", strings.Repeat("n", 101))).Body, "Höchstens 100 Zeichen"))
	s.check(t, "Benutzername ohne Passwort", "1",
		has(admin.postHTMX(t, "/admin/settings/mail", mailForm("username", "respawn")).Body, "Mit Benutzername braucht es auch ein Passwort."))

	// ---------- Header-Injection ----------
	injectedName := admin.postHTMX(t, "/admin/settings/mail", mailForm("from_name", "Respawn\r\nBcc: boese@example.org"))
	s.check(t, "Zeilenumbruch im Absender-Namen abgelehnt", "200|1", injectedName.code()+"|"+has(injectedName.Body, "Zeilenumbrüche sind hier nicht erlaubt."))
	injectedAddress := admin.postHTMX(t, "/admin/settings/mail", mailForm("from_address", "respawn@respawn.test\r\nBcc: boese@example.org"))
	s.check(t, "Zeilenumbruch in der Absender-Adresse abgelehnt", "1", has(injectedAddress.Body, "Bitte eine gültige E-Mail-Adresse"))
	injectedReplyTo := admin.postHTMX(t, "/admin/settings/mail", mailForm("reply_to_address", "orga@example.org\nBcc: boese@example.org"))
	s.check(t, "Zeilenumbruch in Antwort-an abgelehnt", "1", has(injectedReplyTo.Body, "Bitte eine gültige E-Mail-Adresse"))
	s.check(t, "… nichts gespeichert", "", s.queryText(t, "SELECT host FROM mail_settings WHERE id=1"))

	// ---------- Speichern mit Passwort (verschlüsselt, nie im HTML) ----------
	s.check(t, "Speichern (aus) mit Passwort → HX-Redirect", "/admin/settings/mail",
		admin.postHTMX(t, "/admin/settings/mail", mailForm("username", "respawn", "password", password)).header("HX-Redirect"))
	s.check(t, "… gespeichert", fake.Host()+"|"+fakePort+"|none|respawn|respawn@respawn.test|Respawn E2E|false",
		s.queryText(t, "SELECT host||'|'||port||'|'||encryption||'|'||username||'|'||from_address||'|'||from_name||'|'||is_enabled FROM mail_settings WHERE id=1"))
	storedPassword := s.queryText(t, "SELECT password_encrypted FROM mail_settings WHERE id=1")
	s.check(t, "… Passwort verschlüsselt abgelegt", "1|0", boolText(storedPassword != "")+"|"+has(storedPassword, password))
	page = admin.get(t, "/admin/settings/mail").Body
	s.check(t, "Seite: „gespeichert“ und Entfernen-Haken, Passwort nirgends", "1|1|0|0",
		has(page, "gespeichert – leer lassen")+"|"+has(page, `name="should_remove_password"`)+"|"+has(page, password)+"|"+has(page, storedPassword))
	failedSave := admin.postHTMX(t, "/admin/settings/mail", mailForm("username", "respawn", "password", password, "port", "0"))
	s.check(t, "Formularfehler zeigt das eingegebene Passwort nicht", "1|0",
		has(failedSave.Body, "Bitte einen Port")+"|"+has(failedSave.Body, password))

	s.check(t, "Speichern ohne Passwort behält es", "/admin/settings/mail",
		admin.postHTMX(t, "/admin/settings/mail", mailForm("username", "respawn", "from_name", "Respawn Zwei")).header("HX-Redirect"))
	s.check(t, "… Chiffrat unverändert, Name neu", storedPassword+"|Respawn Zwei",
		s.queryText(t, "SELECT password_encrypted||'|'||from_name FROM mail_settings WHERE id=1"))

	// ---------- Anderer Server verwirft das Passwort ----------
	// Sonst ginge das gespeicherte Passwort an einen Server, den jemand neu einträgt.
	otherHost := admin.postHTMX(t, "/admin/settings/mail", mailForm("username", "respawn", "host", "smtp.anders.example"))
	s.check(t, "Anderer Server mit Benutzername ohne Passwort: Feldfehler", "1",
		has(otherHost.Body, "Mit Benutzername braucht es auch ein Passwort."))
	s.check(t, "… nichts gespeichert", storedPassword+"|"+fake.Host(),
		s.queryText(t, "SELECT password_encrypted||'|'||host FROM mail_settings WHERE id=1"))
	s.check(t, "Anderer Server ohne Benutzername", "/admin/settings/mail",
		admin.postHTMX(t, "/admin/settings/mail", mailForm("host", "smtp.anders.example")).header("HX-Redirect"))
	s.check(t, "… Passwort verworfen", "|smtp.anders.example",
		s.queryText(t, "SELECT password_encrypted||'|'||host FROM mail_settings WHERE id=1"))
	s.check(t, "Zurück mit neu eingegebenem Passwort", "/admin/settings/mail",
		admin.postHTMX(t, "/admin/settings/mail", mailForm("username", "respawn", "password", password, "from_name", "Respawn Zwei")).header("HX-Redirect"))

	// ---------- Anderer Port oder andere Verschlüsselung verwirft das Passwort ebenso ----------
	// Auf demselben Rechner kann unter einem anderen Port ein fremder Dienst lauschen; ohne
	// Verschlüsselung ginge das Passwort lesbar durchs Netz.
	storedPassword = s.queryText(t, "SELECT password_encrypted FROM mail_settings WHERE id=1")
	for description, changedField := range map[string][2]string{
		"Anderer Port": {"port", "2525"}, "Andere Verschlüsselung": {"encryption", "starttls"},
	} {
		changed := admin.postHTMX(t, "/admin/settings/mail", mailForm("username", "respawn", "from_name", "Respawn Zwei", changedField[0], changedField[1]))
		s.check(t, description+" mit Benutzername ohne Passwort: Feldfehler", "1",
			has(changed.Body, "Mit Benutzername braucht es auch ein Passwort."))
		s.check(t, "… nichts gespeichert", storedPassword+"|"+fakePort+"|none",
			s.queryText(t, "SELECT password_encrypted||'|'||port||'|'||encryption FROM mail_settings WHERE id=1"))
	}
	s.check(t, "Hinweis am Passwortfeld nennt Server, Port und Verschlüsselung", "1",
		has(admin.get(t, "/admin/settings/mail").Body, "nach einer Änderung von Server, Port oder Verschlüsselung neu eingeben"))

	// ---------- Einschalten verschiebt die Baseline ----------
	baselineBefore := s.queryText(t, "SELECT coalesce(enabled_at::text, '') FROM notification_settings WHERE id=1")
	s.check(t, "Einschalten", "/admin/settings/mail",
		admin.postHTMX(t, "/admin/settings/mail", mailForm("is_enabled", "on", "username", "respawn")).header("HX-Redirect"))
	s.check(t, "… aktiv, Baseline verschoben", "true|1",
		s.queryText(t, "SELECT is_enabled::text FROM mail_settings WHERE id=1")+"|"+
			boolText(s.queryText(t, "SELECT coalesce(enabled_at::text, '') FROM notification_settings WHERE id=1") != baselineBefore))
	baselineEnabled := s.queryText(t, "SELECT enabled_at::text FROM notification_settings WHERE id=1")
	admin.postHTMX(t, "/admin/settings/mail", mailForm("is_enabled", "on", "username", "respawn", "from_name", "Respawn E2E"))
	s.check(t, "Erneut speichern (schon aktiv): Baseline bleibt", baselineEnabled,
		s.queryText(t, "SELECT enabled_at::text FROM notification_settings WHERE id=1"))
	page = admin.get(t, "/admin/settings/mail").Body
	s.check(t, "Seite: aktiv, Testmail an die eigene Adresse", "1|1|0",
		has(page, `status--ok">Aktiv`)+"|"+has(page, "an "+adminAddress)+"|"+has(page, `type="submit" disabled>Testmail`))

	// ---------- Testmail: Erfolg (Passwort aus der Datenbank, Anmeldung beim Fake) ----------
	// Der erste Fake verlangt keine Anmeldung, die App meldet sich aber an, sobald ein
	// Benutzername gesetzt ist – deshalb ein zweiter Fake mit Benutzer und Passwort
	authFake, err := mailtest.NewServer(mailtest.Options{Username: "respawn", Password: password})
	if err != nil {
		t.Fatalf("fake-smtp mit anmeldung starten: %v", err)
	}
	defer authFake.Close()
	admin.postHTMX(t, "/admin/settings/mail", mailForm("is_enabled", "on", "username", "respawn", "password", password,
		"port", strconv.Itoa(authFake.Port()), "reply_to_address", "orga@example.org"))
	// Links und EHLO-Name kommen aus der öffentlichen Adresse unter Darstellung; danach wieder die aus Discord
	const mailPublicURL = "https://lan-mail-e2e.example.org/lan"
	admin.postHTMX(t, "/admin/settings/appearance/public-url", formValues("public_url", mailPublicURL))
	sent := admin.postHTMX(t, "/admin/settings/mail/test", nil)
	admin.postHTMX(t, "/admin/settings/appearance/public-url", formValues("public_url", discordPublicURL))
	s.check(t, "Testmail (HTMX 200, Toast, Status-Fragment)", "200|1|1",
		sent.code()+"|"+has(sent.header("HX-Trigger"), "Testmail an "+adminAddress+" gesendet")+"|"+has(sent.Body, `id="mail-status"`))
	received := authFake.MessagesTo(adminAddress)
	s.check(t, "… genau eine Mail beim Fake", "1", strconv.Itoa(len(received)))
	if len(received) == 1 {
		message := received[0]
		s.check(t, "… Umschlag und Anmeldung", "respawn@respawn.test|"+adminAddress+"|respawn",
			message.From+"|"+strings.Join(message.Recipients, ",")+"|"+message.Username)
		s.check(t, "… Kopfzeilen", `"Respawn E2E" <respawn@respawn.test>|<`+adminAddress+`>|<orga@example.org>|auto-generated|1.0`,
			message.Header("From")+"|"+message.Header("To")+"|"+message.Header("Reply-To")+"|"+message.Header("Auto-Submitted")+"|"+message.Header("MIME-Version"))
		s.check(t, "… Betreff, Message-ID, Date", "1|1|1",
			has(message.Header("Subject"), "Testmail von ")+"|"+hasRegexp(message.Header("Message-ID"), `^<[0-9a-f]{32}@respawn\.test>$`)+"|"+
				boolText(message.Header("Date") != ""))
		s.check(t, "… multipart/alternative mit Text und HTML", "1|1|1|1",
			has(message.Header("Content-Type"), "multipart/alternative")+"|"+has(message.Text(), "Wenn du sie liest, ist der Mailserver richtig eingerichtet.")+"|"+
				has(message.HTML(), "<p style=")+"|"+has(message.HTML(), "Mein Konto → Benachrichtigungen"))
		s.check(t, "… Farbschema hell und dunkel, nichts in den Stilen verworfen", "1|1|1|0",
			has(message.HTML(), `<meta name="color-scheme" content="light dark">`)+"|"+
				has(message.HTML(), "@media (prefers-color-scheme: dark)")+"|"+
				has(message.HTML(), `class="mail-card"`)+"|"+has(message.HTML(), "ZgotmplZ"))
		s.check(t, "… Passwort nicht in der Mail", "0", has(message.Data, password))
		s.check(t, "… Fußzeile und EHLO mit der öffentlichen Adresse", "1|1|1|lan-mail-e2e.example.org",
			has(message.HTML(), `href="`+mailPublicURL+`"`)+"|"+has(message.HTML(), `href="`+mailPublicURL+`/account#notifications"`)+"|"+
				has(message.Text(), mailPublicURL+"/account#notifications")+"|"+message.EHLOName)
	}
	s.check(t, "… kein letzter Fehler", "|true", s.queryText(t, "SELECT last_error||'|'||(last_error_at IS NULL)::text FROM mail_settings WHERE id=1"))

	// ---------- Nur mail.manage: ansehen und testen, nicht ändern ----------
	// Wer den Mailserver umstellt, liest die Links aus „Passwort vergessen“ mit.
	const managerAddress = "mail-manager@example.org"
	manager := s.createSettingsManager(t, "MailManager", managerAddress, "mail.manage")
	managerPage := manager.client.get(t, "/admin/settings/mail")
	s.check(t, "Nur mail.manage: Seite gesperrt mit Hinweis, ohne Speichern", "200|1|1|0",
		managerPage.code()+"|"+has(managerPage.Body, "kann nur ein Administrator ändern")+"|"+
			has(managerPage.Body, `<fieldset class="form__section" disabled>`)+"|"+has(managerPage.Body, ">Speichern</button>"))
	s.check(t, "Administrator: ohne Hinweis, mit Speichern", "0|1",
		has(admin.get(t, "/admin/settings/mail").Body, "kann nur ein Administrator ändern")+"|"+
			has(admin.get(t, "/admin/settings/mail").Body, ">Speichern</button>"))
	const allMailSettings = "SELECT row_to_json(mail_settings)::text FROM mail_settings WHERE id=1"
	settingsBefore := s.queryText(t, allMailSettings)
	redirectedForm := mailForm("is_enabled", "on", "host", "smtp.anders.example", "port", "2525")
	s.checkAdministratorsOnly(t, manager, "/admin/settings/mail", redirectedForm)
	s.check(t, "… nichts gespeichert", settingsBefore, s.queryText(t, allMailSettings))
	// Die Testmail nimmt nur die gespeicherten Werte: Mitgeschickte Felder ändern das Ziel nicht
	managerTest := manager.client.postHTMX(t, "/admin/settings/mail/test", redirectedForm)
	s.check(t, "… Testmail weiter möglich, über den gespeicherten Server", "200|1|1",
		managerTest.code()+"|"+has(managerTest.header("HX-Trigger"), "Testmail an "+managerAddress+" gesendet")+"|"+
			strconv.Itoa(len(authFake.MessagesTo(managerAddress))))
	s.check(t, "… danach immer noch nichts geändert", settingsBefore, s.queryText(t, allMailSettings))
	s.deleteSettingsManager(t, manager)
	logText := appLog.String()
	s.check(t, "Protokoll: wer was geändert hat, nie das Passwort", "1|0",
		hasRegexp(logText, `(?m)msg="mail settings saved" by=`+s.chefID+` changed="?\[[^\]]*\bport\b`)+"|"+has(logText, password))

	// ---------- Testmail: Fehler wird gespeichert ----------
	authFake.FailRecipient(adminAddress)
	failed := admin.postHTMX(t, "/admin/settings/mail/test", nil)
	s.check(t, "Abgelehnter Empfänger (HTMX 200, Fehler-Toast, Fragment mit Fehler)", "200|1|1|1",
		failed.code()+"|"+has(failed.header("HX-Trigger"), "Testmail konnte nicht gesendet werden")+"|"+
			has(failed.header("HX-Trigger"), `"kind":"error"`)+"|"+has(failed.Body, "Letzter Fehler"))
	s.check(t, "… letzter Fehler mit Zeit gespeichert", "1|false",
		has(s.queryText(t, "SELECT last_error FROM mail_settings WHERE id=1"), "550")+"|"+
			s.queryText(t, "SELECT (last_error_at IS NULL)::text FROM mail_settings WHERE id=1"))
	s.check(t, "… Seite zeigt den Fehler, Passwort nirgends", "1|0",
		has(admin.get(t, "/admin/settings/mail").Body, "mailbox unavailable")+"|"+has(admin.get(t, "/admin/settings/mail").Body, password))
	authFake.Reset()
	authFake.FailLogin()
	s.check(t, "Abgelehnte Anmeldung: Fehler-Toast ohne Passwort", "1|0",
		has(admin.postHTMX(t, "/admin/settings/mail/test", nil).header("HX-Trigger"), "Testmail konnte nicht gesendet werden")+"|"+
			has(s.queryText(t, "SELECT last_error FROM mail_settings WHERE id=1"), password))
	authFake.Reset()
	withoutHTMX := admin.post(t, "/admin/settings/mail/test", nil)
	s.check(t, "Testmail ohne HTMX → Weiterleitung, Fehler gelöscht", "/admin/settings/mail||true",
		withoutHTMX.redirectURL()+"|"+s.queryText(t, "SELECT last_error||'|'||(last_error_at IS NULL)::text FROM mail_settings WHERE id=1"))
	s.check(t, "… Mail angekommen (nach Reset die einzige)", "1", strconv.Itoa(len(authFake.MessagesTo(adminAddress))))

	// ---------- Passwort entfernen, nicht erreichbarer Server ----------
	s.check(t, "Passwort entfernen (ohne Benutzername)", "/admin/settings/mail",
		admin.postHTMX(t, "/admin/settings/mail", mailForm("is_enabled", "on", "should_remove_password", "on")).header("HX-Redirect"))
	s.check(t, "… Chiffrat leer, Seite „nicht gespeichert“", "|1",
		s.queryText(t, "SELECT password_encrypted FROM mail_settings WHERE id=1")+"|"+has(admin.get(t, "/admin/settings/mail").Body, "nicht gespeichert"))
	fake.Close()
	unreachable := admin.postHTMX(t, "/admin/settings/mail/test", nil)
	s.check(t, "Fake gestoppt: Fehler-Toast, letzter Fehler gesetzt", "1|1",
		has(unreachable.header("HX-Trigger"), "Testmail konnte nicht gesendet werden")+"|"+
			boolText(s.queryText(t, "SELECT last_error FROM mail_settings WHERE id=1") != ""))

	// ---------- Aufräumen: Mailserver aus, damit spätere Bereiche keine Mails versuchen ----------
	s.check(t, "Ausschalten", "/admin/settings/mail", admin.postHTMX(t, "/admin/settings/mail", mailForm()).header("HX-Redirect"))
	s.check(t, "… aus", "false", s.queryText(t, "SELECT is_enabled::text FROM mail_settings WHERE id=1"))
}
