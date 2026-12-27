//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testColorMode prüft das Farbschema je Konto (Mein Konto → Farbschema) am eingebauten Aussehen und
// mit einem Theme für beide Modi: die Wahl Hell, Dunkel, System, das Attribut data-color-mode am
// <html> und die Browserfarbe, dazu die Gegenproben (ungültiger Wert, ohne Login, GET, zweites Konto,
// Übernahme), dass eine theme.css ohne beide Modi die Seite dunkel hält und dass ein Theme ohne
// theme.css die eingebauten Modi behält.
func (s *suite) testColorMode(t *testing.T) {
	admin, orga := s.adminClient, s.orgaClient
	if admin == nil || orga == nil || s.lisaID == "" {
		t.Fatalf("sitzungen oder konten fehlen – vorige bereiche fehlgeschlagen")
	}
	// s.chefID setzt erst ein späterer Bereich
	chefID := s.queryText(t, "SELECT id FROM users WHERE email='chef@example.org'")
	const (
		colorModeURL  = "/account/color-mode"
		appearanceURL = "/admin/settings/appearance"
		folderURL     = appearanceURL + "/theme-folder"
		forcedDark    = `<html lang="de" data-color-mode="dark">`
		forcedLight   = `<html lang="de" data-color-mode="light">`
		unforced      = `<html lang="de">`
		isRecognised  = "erkannt – Auswahl unter „Mein Konto“"
		darkColor     = `<meta name="theme-color" content="#101010">`
		lightColor    = `<meta name="theme-color" content="#f6f5f9">`
		systemColors  = `<meta name="theme-color" content="#f6f5f9" media="(prefers-color-scheme: light)">` +
			`<meta name="theme-color" content="#101010" media="(prefers-color-scheme: dark)">`
	)
	storedMode := func(userID string) string { return s.queryText(t, "SELECT color_mode FROM users WHERE id=$1", userID) }
	choose := func(user *client, colorMode string) response {
		return user.post(t, colorModeURL, formValues("color_mode", colorMode))
	}
	// Spätere Bereiche sollen wieder Konten ohne Wahl vorfinden
	t.Cleanup(func() { s.exec(t, "UPDATE users SET color_mode='system'") })

	s.check(t, "Bestehende Konten folgen dem System", "0", s.queryText(t, "SELECT count(*) FROM users WHERE color_mode<>'system'"))

	// ---------- Eingebautes Aussehen (ohne Theme-Ordner) ----------
	s.check(t, "Eingebaut: Karte, System gewählt", "1|1",
		has(orga.get(t, "/account").Body, `action="`+colorModeURL+`"`)+"|"+has(orga.get(t, "/account").Body, `value="system" checked`))
	home := orga.get(t, "/").Body
	s.check(t, "… ohne Wahl kein Attribut, Browserfarbe je Modus des Geräts", "1|0|1",
		has(home, unforced)+"|"+has(home, "data-color-mode")+"|"+has(home, systemColors))
	s.check(t, "… Dunkel speichern", "303 /account", choose(orga, "dark").codeAndRedirect())
	home = orga.get(t, "/").Body
	s.check(t, "… Attribut und Browserfarbe dunkel", "1|1", has(home, forcedDark)+"|"+has(home, darkColor))
	choose(orga, "light")
	home = orga.get(t, "/").Body
	s.check(t, "… hell gewählt: Attribut und Browserfarbe hell", "1|1", has(home, forcedLight)+"|"+has(home, lightColor))
	choose(orga, "system")

	// ---------- Mit einem Theme für beide Modi ----------
	themeDirectory := t.TempDir()
	if err := os.CopyFS(themeDirectory, os.DirFS("testdata/theme")); err != nil {
		t.Fatalf("beispiel-theme kopieren: %v", err)
	}
	themeSuite, themeLog := s.startThemeApp(t, themeDirectory)
	themeAnonymous := &client{suite: themeSuite, httpClient: s.anonymous.httpClient}
	themeAdmin := &client{suite: themeSuite, httpClient: admin.httpClient}
	themeOrga := &client{suite: themeSuite, httpClient: orga.httpClient}
	chooseTheme := func(themeName string) { themeAdmin.postHTMX(t, folderURL, formValues("active_theme", themeName)) }
	t.Cleanup(func() { s.exec(t, "DELETE FROM site_settings WHERE key='theme.active'") })
	chooseTheme("alpha")

	s.check(t, "Admin → Darstellung: Hell und dunkel erkannt", "1", has(themeAdmin.get(t, appearanceURL).Body, isRecognised))
	page := themeOrga.get(t, "/account").Body
	s.check(t, "Mein Konto: Karte, System gewählt", "1|1",
		has(page, `action="`+colorModeURL+`"`)+"|"+has(page, `value="system" checked`))
	s.check(t, "… ohne Wahl kein Attribut", "1|0", has(page, unforced)+"|"+has(page, "data-color-mode"))

	s.check(t, "Dunkel speichern", "303 /account", choose(themeOrga, "dark").codeAndRedirect())
	s.check(t, "… in der Datenbank", "dark", storedMode(s.lisaID))
	page = themeOrga.get(t, "/account").Body
	s.check(t, "… Meldung und gewählter Knopf", "1|1", has(page, "Farbschema gespeichert.")+"|"+has(page, `value="dark" checked`))
	s.check(t, "… Attribut auf jeder Seite", "1|1|1",
		has(page, forcedDark)+"|"+has(themeOrga.get(t, "/").Body, forcedDark)+"|"+has(themeOrga.get(t, "/news").Body, forcedDark))
	otherDevice := themeSuite.newClient(t)
	otherDevice.post(t, "/login", formValues("email", "lisa@example.org", "password", "passwort123"))
	s.check(t, "… auch nach Anmeldung auf einem anderen Gerät", "1", has(otherDevice.get(t, "/").Body, forcedDark))
	s.check(t, "… ein zweites Konto bleibt beim System", "system|0",
		storedMode(chefID)+"|"+has(themeAdmin.get(t, "/").Body, "data-color-mode"))

	saved := themeOrga.postHTMX(t, colorModeURL, formValues("color_mode", "light"))
	s.check(t, "Hell per HTMX: ganze Seite neu laden", "200|/account", saved.code()+"|"+saved.header("HX-Redirect"))
	s.check(t, "… Attribut hell", "1", has(themeOrga.get(t, "/").Body, forcedLight))
	choose(themeOrga, "system")
	s.check(t, "System: kein Attribut mehr", "system|1|0",
		storedMode(s.lisaID)+"|"+has(themeOrga.get(t, "/").Body, unforced)+"|"+has(themeOrga.get(t, "/").Body, "data-color-mode"))

	choose(themeAdmin, "dark")
	s.check(t, "Auch Admin-Seiten folgen der Wahl", "1", has(themeAdmin.get(t, appearanceURL).Body, forcedDark))
	choose(themeAdmin, "system")

	// ---------- Gegenproben ----------
	choose(themeOrga, "dark")
	s.check(t, "Ungültige Werte 422", "422|422|422",
		choose(themeOrga, "").code()+"|"+choose(themeOrga, "auto").code()+"|"+choose(themeOrga, `dark" onload="alert(1)`).code())
	s.check(t, "… nichts gespeichert", "dark", storedMode(s.lisaID))
	s.check(t, "Ohne Login: zum Login", "303 /login?return_to=%2F", choose(themeAnonymous, "light").codeAndRedirect())
	s.check(t, "Ohne Login per HTMX: 401", "401", themeAnonymous.postHTMX(t, colorModeURL, formValues("color_mode", "light")).code())
	s.check(t, "GET ändert nichts", "404|dark", themeOrga.get(t, colorModeURL+"?color_mode=light").code()+"|"+storedMode(s.lisaID))
	s.check(t, "… nur Lisa hat eine Wahl", "1", s.queryText(t, "SELECT count(*) FROM users WHERE color_mode<>'system'"))
	loginPage, offlinePage := themeAnonymous.get(t, "/login").Body, themeAnonymous.get(t, "/offline").Body
	s.check(t, "Abgemeldet: Anmeldung und Offline-Seite folgen dem System", "1|0|1|0",
		has(loginPage, unforced)+"|"+has(loginPage, "data-color-mode")+"|"+has(offlinePage, unforced)+"|"+has(offlinePage, "data-color-mode"))

	// ---------- Während einer Übernahme: Wahl des übernommenen Kontos ----------
	s.check(t, "Admin übernimmt Lisa", "/", themeAdmin.postHTMX(t, "/admin/users/"+s.lisaID+"/impersonate", nil).header("HX-Redirect"))
	s.check(t, "… Speichern erlaubt", "303 /account", choose(themeAdmin, "light").codeAndRedirect())
	s.check(t, "… gilt für das übernommene Konto", "light|system", storedMode(s.lisaID)+"|"+storedMode(chefID))
	s.check(t, "… die Seite zeigt es", "1", has(themeAdmin.get(t, "/").Body, forcedLight))
	themeAdmin.post(t, "/impersonation/end", nil)
	s.check(t, "… nach dem Ende wieder wie der Admin", "0", has(themeAdmin.get(t, "/").Body, "data-color-mode"))

	// ---------- Eingebautes Theme, Theme ohne beide Modi, Theme ohne theme.css ----------
	chooseTheme("")
	s.check(t, "Eingebautes Theme: Wahl gilt weiter", "1|1|light",
		has(themeOrga.get(t, "/account").Body, colorModeURL)+"|"+has(themeOrga.get(t, "/").Body, forcedLight)+"|"+storedMode(s.lisaID))
	chooseTheme("beta")
	s.check(t, "Theme ohne beide Modi wählen: sofort dunkel", "1|0",
		has(themeOrga.get(t, "/").Body, forcedDark)+"|"+has(themeOrga.get(t, "/account").Body, colorModeURL))
	chooseTheme("alpha")
	s.check(t, "… zurück: hell wie gewählt", "1", has(themeOrga.get(t, "/").Body, forcedLight))

	stylesheetFile := filepath.Join(themeDirectory, "alpha", "theme.css")
	originalStylesheet, err := os.ReadFile(stylesheetFile)
	if err != nil {
		t.Fatalf("theme.css lesen: %v", err)
	}
	reload := func() { themeAdmin.postHTMX(t, folderURL+"/reload", nil) }
	reloadWithStylesheet := func(css []byte) {
		if err := os.WriteFile(stylesheetFile, css, 0o644); err != nil {
			t.Fatalf("theme.css schreiben: %v", err)
		}
		reload()
	}
	reloadWithStylesheet([]byte("@media (prefers-color-scheme: dark) { :root { color-scheme: dark } }"))
	s.check(t, "theme.css ohne beide Modi: nicht erkannt, keine Karte", "1|0",
		has(themeAdmin.get(t, appearanceURL).Body, "nicht erkannt – die Seite bleibt dunkel")+"|"+
			has(themeOrga.get(t, "/account").Body, colorModeURL))
	home = themeOrga.get(t, "/").Body
	s.check(t, "… die Seite bleibt dunkel, auch bei Wahl hell und ohne Login", "1|1|1|light",
		has(home, forcedDark)+"|"+has(home, darkColor)+"|"+has(themeAnonymous.get(t, "/login").Body, forcedDark)+"|"+storedMode(s.lisaID))

	if err := os.Remove(stylesheetFile); err != nil {
		t.Fatalf("theme.css entfernen: %v", err)
	}
	reload()
	s.check(t, "Theme ohne theme.css: wie eingebaut, Karte und Wahl", "1|1|1",
		has(themeAdmin.get(t, appearanceURL).Body, "wie eingebaut")+"|"+
			has(themeOrga.get(t, "/account").Body, colorModeURL)+"|"+has(themeOrga.get(t, "/").Body, forcedLight))

	reloadWithStylesheet(originalStylesheet)
	s.check(t, "theme.css mit beiden Modi: wieder erkannt", "1|1",
		has(themeAdmin.get(t, appearanceURL).Body, isRecognised)+"|"+has(themeOrga.get(t, "/").Body, forcedLight))

	for _, logLine := range strings.Split(themeLog.String(), "\n") {
		if strings.Contains(logLine, "level=ERROR") {
			t.Errorf("theme-app: %s", logLine)
		}
	}
}
