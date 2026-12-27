//go:build e2e

package e2e

// Bereich „PayPal“: Zugang unter Admin → PayPal (Rechte, Menü, Formularfehler), verschlüsselte
// Ablage des Secrets (nie im HTML, bleibt bei leerem Feld, lässt sich entfernen), Warnungen
// (öffentliche Adresse, Sandbox), „Verbindung prüfen“ gegen den Fake-PayPal im Prozess (Erfolg,
// falsches Secret mit letztem Fehler, PayPal nicht erreichbar) und die CSP mit den Hosts von
// PayPal und Discord in form-action. Nie echtes PayPal.

import (
	"strings"
	"testing"

	"respawn/internal/paypal/paypaltest"
)

// testPayPal prüft Admin → PayPal und die Verbindungsprüfung.
func (s *suite) testPayPal(t *testing.T) {
	admin, orga, anonymous, fake := s.adminClient, s.orgaClient, s.anonymous, s.paypalFake
	if admin == nil || orga == nil || anonymous == nil || fake == nil {
		t.Fatalf("sitzungen oder fake fehlen – vorige bereiche fehlgeschlagen")
	}

	// ---------- Zugriff und Menü ----------
	s.check(t, "Admin: Seite", "200", admin.get(t, "/admin/settings/paypal").code())
	s.check(t, "Orga: Seite verboten", "403", orga.get(t, "/admin/settings/paypal").code())
	s.check(t, "Orga: Speichern verboten", "403", orga.postHTMX(t, "/admin/settings/paypal",
		formValues("mode", "sandbox", "client_id", "x")).code())
	s.check(t, "Orga: Prüfen verboten", "403", orga.postHTMX(t, "/admin/settings/paypal/test", nil).code())
	s.check(t, "Anonym: Login-Weiterleitung", "/login?return_to=%2Fadmin%2Fsettings%2Fpaypal", anonymous.get(t, "/admin/settings/paypal").redirectURL())
	s.check(t, "Anonym: Speichern → Login", "1", has(anonymous.post(t, "/admin/settings/paypal", formValues("mode", "live")).redirectURL(), "/login"))
	s.check(t, "Anonym: Prüfen → Login", "1", has(anonymous.post(t, "/admin/settings/paypal/test", nil).redirectURL(), "/login"))
	s.check(t, "Admin-Menü: PayPal (Admin ja, Orga nein)", "1|0",
		has(admin.get(t, "/admin").Body, `href="/admin/settings/paypal"`)+"|"+has(orga.get(t, "/admin").Body, `href="/admin/settings/paypal"`))
	s.check(t, "Recht paypal.manage keiner Rolle zugewiesen", "0",
		s.queryText(t, "SELECT count(*) FROM role_permissions WHERE permission = 'paypal.manage'"))
	page := admin.get(t, "/admin/settings/paypal").Body
	s.check(t, "Seite: Secret nicht gespeichert, Sandbox vorgewählt und Hinweis, Prüfen aus", "1|1|1|1",
		has(page, "nicht gespeichert")+"|"+has(page, `value="sandbox" checked`)+"|"+
			has(page, "Zahlungen sind nicht echt")+"|"+has(page, `type="submit" disabled>Verbindung prüfen`))
	s.check(t, "Seite: keine Warnung zur öffentlichen Adresse (gesetzt)", "0", has(page, "öffentliche Adresse der Seite ist noch nicht gesetzt"))

	// ---------- CSP: form-action erlaubt die Weiterleitung zu PayPal und Discord ----------
	policy := admin.get(t, "/admin/settings/paypal").header("Content-Security-Policy")
	s.check(t, "CSP form-action mit PayPal und Discord", "1",
		has(policy, "form-action 'self' https://www.paypal.com https://www.sandbox.paypal.com https://discord.com"))

	// ---------- Formularfehler ----------
	invalid := admin.postHTMX(t, "/admin/settings/paypal", formValues("is_enabled", "on", "mode", "sandbox"))
	s.check(t, "Einschalten ohne Client-ID und Secret (HTMX 200, beide Fehler)", "200|1|1",
		invalid.code()+"|"+has(invalid.Body, "Zum Einschalten wird die Client-ID gebraucht.")+"|"+
			has(invalid.Body, "Zum Einschalten wird das Secret gebraucht."))
	s.check(t, "… ohne HTMX 422", "422", admin.post(t, "/admin/settings/paypal", formValues("is_enabled", "on", "mode", "sandbox")).code())
	s.check(t, "Unbekannter Modus", "1",
		has(admin.postHTMX(t, "/admin/settings/paypal", formValues("mode", "production")).Body, "Bitte Sandbox oder Live auswählen."))
	s.check(t, "Client-ID mit Zeilenumbruch", "1",
		has(admin.postHTMX(t, "/admin/settings/paypal", formValues("mode", "sandbox", "client_id", "abc\r\nX-Evil: 1")).Body,
			"keine Leer- oder Steuerzeichen"))
	s.check(t, "Zu lange Client-ID", "1",
		has(admin.postHTMX(t, "/admin/settings/paypal", formValues("mode", "sandbox", "client_id", strings.Repeat("a", 201))).Body,
			"Höchstens 200 Zeichen"))
	s.check(t, "… nichts gespeichert", "|false|true",
		s.queryText(t, "SELECT client_id||'|'||is_enabled||'|'||is_sandbox FROM paypal_settings WHERE id=1"))

	// ---------- Speichern mit Secret (verschlüsselt, nie im HTML) ----------
	s.check(t, "Speichern (aus) mit Secret → HX-Redirect", "/admin/settings/paypal",
		admin.postHTMX(t, "/admin/settings/paypal", formValues("mode", "sandbox", "client_id", paypaltest.ClientID,
			"client_secret", paypaltest.ClientSecret)).header("HX-Redirect"))
	s.check(t, "… gespeichert", paypaltest.ClientID+"|false|true",
		s.queryText(t, "SELECT client_id||'|'||is_enabled||'|'||is_sandbox FROM paypal_settings WHERE id=1"))
	storedSecret := s.queryText(t, "SELECT client_secret_encrypted FROM paypal_settings WHERE id=1")
	s.check(t, "… Secret verschlüsselt abgelegt", "1|0", boolText(storedSecret != "")+"|"+has(storedSecret, paypaltest.ClientSecret))
	page = admin.get(t, "/admin/settings/paypal").Body
	s.check(t, "Seite: „gespeichert“, Entfernen-Haken, Prüfen an, Secret nirgends", "1|1|1|0|0",
		has(page, "gespeichert – leer lassen")+"|"+has(page, `name="should_remove_client_secret"`)+"|"+
			has(page, `type="submit">Verbindung prüfen`)+"|"+has(page, paypaltest.ClientSecret)+"|"+has(page, storedSecret))
	failedSave := admin.postHTMX(t, "/admin/settings/paypal", formValues("mode", "nonsense", "client_id", paypaltest.ClientID,
		"client_secret", paypaltest.ClientSecret))
	s.check(t, "Formularfehler zeigt das eingegebene Secret nicht", "1|0",
		has(failedSave.Body, "Bitte Sandbox oder Live")+"|"+has(failedSave.Body, paypaltest.ClientSecret))

	// ---------- Verbindung prüfen ----------
	tokensBefore := fake.TokenRequestCount()
	tested := admin.postHTMX(t, "/admin/settings/paypal/test", nil)
	s.check(t, "Prüfen gegen den Fake (HTMX 200, Toast, Status-Fragment, ein Token)", "200|1|1|1",
		tested.code()+"|"+has(tested.header("HX-Trigger"), "Verbindung zu PayPal funktioniert.")+"|"+
			has(tested.Body, `id="paypal-status"`)+"|"+boolText(fake.TokenRequestCount() == tokensBefore+1))
	s.check(t, "… kein letzter Fehler", "", s.queryText(t, "SELECT last_error FROM paypal_settings WHERE id=1"))

	fake.SetUnavailable(true)
	unavailable := admin.postHTMX(t, "/admin/settings/paypal/test", nil)
	fake.SetUnavailable(false)
	s.check(t, "PayPal nicht erreichbar: Meldung und letzter Fehler", "1|1",
		has(unavailable.header("HX-Trigger"), "PayPal ist gerade nicht erreichbar.")+"|"+
			has(s.queryText(t, "SELECT last_error FROM paypal_settings WHERE id=1"), "503"))
	cleared := admin.postHTMX(t, "/admin/settings/paypal/test", nil)
	s.check(t, "Erfolg löscht den letzten Fehler", "1||true",
		has(cleared.header("HX-Trigger"), "funktioniert")+"|"+
			s.queryText(t, "SELECT last_error||'|'||(last_error_at IS NULL) FROM paypal_settings WHERE id=1"))

	// ---------- Einschalten; Secret bleibt bei leerem Feld ----------
	s.check(t, "Einschalten ohne neues Secret", "/admin/settings/paypal",
		admin.postHTMX(t, "/admin/settings/paypal", formValues("is_enabled", "on", "mode", "sandbox", "client_id", paypaltest.ClientID)).header("HX-Redirect"))
	s.check(t, "… aktiv, Chiffrat unverändert", "true|"+storedSecret,
		s.queryText(t, "SELECT is_enabled||'|'||client_secret_encrypted FROM paypal_settings WHERE id=1"))
	s.check(t, "Seite: aktiv", "1", has(admin.get(t, "/admin/settings/paypal").Body, `status--ok">Aktiv`))

	// ---------- Nur paypal.manage: ansehen und prüfen, nicht ändern ----------
	// Mit anderen Zugangsdaten ginge der Eintritt an ein anderes PayPal-Konto.
	manager := s.createSettingsManager(t, "PayPalManager", "paypal-manager@example.org", "paypal.manage")
	managerPage := manager.client.get(t, "/admin/settings/paypal")
	s.check(t, "Nur paypal.manage: Seite gesperrt mit Hinweis, ohne Speichern", "200|1|1|0",
		managerPage.code()+"|"+has(managerPage.Body, "kann nur ein Administrator ändern")+"|"+
			has(managerPage.Body, `<fieldset class="form__section" disabled>`)+"|"+has(managerPage.Body, ">Speichern</button>"))
	const allPayPalSettings = "SELECT row_to_json(paypal_settings)::text FROM paypal_settings WHERE id=1"
	settingsBefore := s.queryText(t, allPayPalSettings)
	otherAccountForm := formValues("is_enabled", "on", "mode", "sandbox", "client_id", "anderes-konto", "client_secret", "anderes-secret")
	s.checkAdministratorsOnly(t, manager, "/admin/settings/paypal", otherAccountForm)
	s.check(t, "… nichts gespeichert", settingsBefore, s.queryText(t, allPayPalSettings))
	// Geprüft wird nur mit den gespeicherten Zugangsdaten: Mit den mitgeschickten schlüge die Prüfung fehl
	managerTest := manager.client.postHTMX(t, "/admin/settings/paypal/test", otherAccountForm)
	s.check(t, "… Verbindung prüfen weiter möglich, mit den gespeicherten Daten", "200|1",
		managerTest.code()+"|"+has(managerTest.header("HX-Trigger"), "Verbindung zu PayPal funktioniert."))
	s.check(t, "… danach immer noch nichts geändert", settingsBefore, s.queryText(t, allPayPalSettings))
	logText := appLog.String()
	s.check(t, "Protokoll: wer gespeichert hat, nie das Secret", "1|0",
		hasRegexp(logText, `(?m)msg="paypal settings saved" by=`+s.chefID+` is_enabled=true mode=sandbox`)+"|"+has(logText, paypaltest.ClientSecret))

	// ---------- Falsches Secret: PayPal lehnt ab ----------
	admin.postHTMX(t, "/admin/settings/paypal", formValues("is_enabled", "on", "mode", "sandbox", "client_id", paypaltest.ClientID,
		"client_secret", "falsches-secret"))
	refused := admin.postHTMX(t, "/admin/settings/paypal/test", nil)
	s.check(t, "Falsches Secret: Toast und letzter Fehler im Status", "1|1|1",
		has(refused.header("HX-Trigger"), "PayPal lehnt Client-ID oder Secret ab.")+"|"+
			has(refused.Body, "Letzter Fehler")+"|"+has(refused.Body, "invalid_client"))
	s.check(t, "… Prüfen ohne HTMX: Weiterleitung", "/admin/settings/paypal", admin.post(t, "/admin/settings/paypal/test", nil).redirectURL())

	// ---------- Live-Modus: kein Sandbox-Hinweis ----------
	admin.postHTMX(t, "/admin/settings/paypal", formValues("mode", "live", "client_id", paypaltest.ClientID))
	page = admin.get(t, "/admin/settings/paypal").Body
	s.check(t, "Live: kein Sandbox-Hinweis, Live vorgewählt", "0|1",
		has(page, "Zahlungen sind nicht echt")+"|"+has(page, `value="live" checked`))

	// ---------- Ohne öffentliche Adresse: Warnung ----------
	admin.postHTMX(t, "/admin/settings/appearance/public-url", formValues("public_url", ""))
	page = admin.get(t, "/admin/settings/paypal").Body
	s.check(t, "Warnung ohne öffentliche Adresse mit Link zur Darstellung", "1|1",
		has(page, "öffentliche Adresse der Seite ist noch nicht gesetzt")+"|"+has(page, `<a href="/admin/settings/appearance">Unter Darstellung eintragen`))
	s.check(t, "… ohne Administrator-Rolle: Hinweis statt Link", "1|0",
		has(manager.client.get(t, "/admin/settings/paypal").Body, "Bitte einen Administrator fragen.")+"|"+
			has(manager.client.get(t, "/admin/settings/paypal").Body, "Unter Darstellung eintragen"))
	s.deleteSettingsManager(t, manager)
	admin.postHTMX(t, "/admin/settings/appearance/public-url", formValues("public_url", discordPublicURL))

	// ---------- Secret entfernen, Ausgangszustand für spätere Bereiche ----------
	s.check(t, "Secret entfernen (aus)", "/admin/settings/paypal",
		admin.postHTMX(t, "/admin/settings/paypal", formValues("mode", "sandbox", "client_id", paypaltest.ClientID,
			"client_secret", "   ", "should_remove_client_secret", "on")).header("HX-Redirect"))
	s.check(t, "… entfernt, aus", "|false",
		s.queryText(t, "SELECT client_secret_encrypted||'|'||is_enabled FROM paypal_settings WHERE id=1"))
	s.check(t, "… Protokoll: entfernt, Leerzeichen zählen nicht als neues Secret", "1",
		hasRegexp(appLog.String(), `(?m)msg="paypal settings saved" by=`+s.chefID+` is_enabled=false .*is_secret_replaced=false is_secret_removed=true`))
}
