//go:build e2e

package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/png"
	"strconv"
	"strings"
	"testing"
)

// testInstallableApp prüft die installierbare App: Service Worker unter /sw.js (JavaScript, ohne Cache,
// ETag), Manifest (Titel, Kurzname, Startseite, Farbe des eingebauten Aussehens), Icons in 180, 192 und 512 px
// (unbekannte Größen → 404, eigenes Favicon, Rückfall auf das Standard-Icon), Offline-Seite (ohne
// Login, ohne persönliche Teile), die Verweise im Seitenkopf, die CSP-Direktiven, den Neu-laden-Knopf
// im Kopf jeder Seite und den Installieren-Knopf auf „Meine LAN“.
func (s *suite) testInstallableApp(t *testing.T) {
	anonymous, admin, orga := s.anonymous, s.adminClient, s.orgaClient
	if admin == nil || orga == nil {
		t.Fatalf("sitzungen fehlen – vorige bereiche fehlgeschlagen")
	}

	// manifestOf liest das Manifest als Map.
	manifestOf := func(client *client) map[string]any {
		var manifest map[string]any
		if err := json.Unmarshal([]byte(client.get(t, "/manifest.webmanifest").Body), &manifest); err != nil {
			t.Fatalf("manifest ist kein json: %v", err)
		}
		return manifest
	}

	// pngSize liefert „BreitexHöhe“ eines PNG oder „kein PNG“.
	pngSize := func(body string) string {
		decoded, err := png.Decode(bytes.NewReader([]byte(body)))
		if err != nil {
			return "kein PNG"
		}
		return fmt.Sprintf("%dx%d", decoded.Bounds().Dx(), decoded.Bounds().Dy())
	}

	// ---------- Service Worker ----------
	worker := anonymous.get(t, "/sw.js")
	s.check(t, "Service Worker: 200, JavaScript, immer nachfragen, ETag", "200|1|no-cache|1", worker.code()+"|"+
		has(worker.header("Content-Type"), "javascript")+"|"+worker.header("Cache-Control")+"|"+has(worker.header("ETag"), `"`))
	s.check(t, "… Inhalt: Cache, Offline-Seite, nur versionierte Dateien", "1|1|1", has(worker.Body, "respawn-app-v1")+"|"+
		has(worker.Body, `"/offline"`)+"|"+has(worker.Body, `searchParams.has("v")`))
	s.check(t, "… gleicher ETag → 304", "304", anonymous.getWithHeader(t, "/sw.js", "If-None-Match", worker.header("ETag")).code())
	s.check(t, "… auch mit Login erreichbar (öffentlich)", "200", orga.get(t, "/sw.js").code())
	s.check(t, "… nur lesend: POST findet keine Route (404 der Fangroute)", "404", anonymous.post(t, "/sw.js", nil).code())

	// ---------- Manifest ----------
	manifestResponse := anonymous.get(t, "/manifest.webmanifest")
	manifest := manifestOf(anonymous)
	s.check(t, "Manifest: 200, Typ, immer nachfragen", "200|application/manifest+json|no-cache",
		manifestResponse.code()+"|"+manifestResponse.header("Content-Type")+"|"+manifestResponse.header("Cache-Control"))
	s.check(t, "… Name, Startseite, Anzeige, Umfang, Sprache", "Respawn|/dashboard|standalone|/|de",
		strings.Join([]string{manifest["name"].(string), manifest["start_url"].(string), manifest["display"].(string),
			manifest["scope"].(string), manifest["lang"].(string)}, "|"))
	s.check(t, "… Farben des eingebauten Aussehens", "#101010|#101010", manifest["background_color"].(string)+"|"+manifest["theme_color"].(string))
	icons := manifest["icons"].([]any)
	var iconDescriptions []string
	for _, icon := range icons {
		fields := icon.(map[string]any)
		iconDescriptions = append(iconDescriptions, fields["src"].(string)+" "+fields["sizes"].(string)+" "+fields["type"].(string))
	}
	s.check(t, "… Icons 192 und 512 als PNG", "/app-icon/192 192x192 image/png|/app-icon/512 512x512 image/png", strings.Join(iconDescriptions, "|"))

	// Seitentitel → Name und Kurzname (12 Zeichen)
	admin.postHTMX(t, "/admin/settings/appearance/title", formValues("title", "Respawn 33-Edition"))
	manifest = manifestOf(anonymous)
	s.check(t, "Manifest folgt dem Seitentitel (Kurzname auf 12 Zeichen)", "Respawn 33-Edition|Respawn 33-E",
		manifest["name"].(string)+"|"+manifest["short_name"].(string))
	admin.postHTMX(t, "/admin/settings/appearance/title", formValues("title", "Respawn"))

	// ---------- Icons ----------
	var defaultTags []string
	for _, size := range []string{"180", "192", "512"} {
		icon := anonymous.get(t, "/app-icon/"+size)
		s.check(t, "Icon "+size+": PNG in der Größe, immer nachfragen, ETag", "200|image/png|"+size+"x"+size+"|no-cache|1",
			icon.code()+"|"+icon.header("Content-Type")+"|"+pngSize(icon.Body)+"|"+icon.header("Cache-Control")+"|"+has(icon.header("ETag"), `"`))
		defaultTags = append(defaultTags, icon.header("ETag"))
		s.check(t, "… gleicher ETag → 304", "304", anonymous.getWithHeader(t, "/app-icon/"+size, "If-None-Match", icon.header("ETag")).code())
	}
	for _, invalidSize := range []string{"100", "0", "-192", "513", "abc", "192.0", "192/extra", "1024"} {
		s.check(t, "Icon-Größe "+invalidSize+" → 404", "404", anonymous.get(t, "/app-icon/"+invalidSize).code())
	}

	// Eigenes Favicon: das 512-px-Icon ist das hochgeladene Bild, danach wieder das Standard-Icon
	admin.uploadHTMX(t, "/admin/settings/appearance/favicon/upload", "file", "portrait.jpg", nil)
	ownIcon := anonymous.get(t, "/app-icon/512")
	s.check(t, "Eigenes Favicon: 512×512, andere Datei als das Standard-Icon", "200|512x512|"+strconv.FormatBool(true),
		ownIcon.code()+"|"+pngSize(ownIcon.Body)+"|"+strconv.FormatBool(ownIcon.header("ETag") != defaultTags[2]))
	admin.deleteHTMX(t, "/admin/settings/appearance/favicon")
	s.check(t, "Favicon zurückgesetzt: wieder das Standard-Icon", defaultTags[2], anonymous.get(t, "/app-icon/512").header("ETag"))

	// ---------- Offline-Seite ----------
	offline := anonymous.get(t, "/offline")
	s.check(t, "Offline-Seite: öffentlich, Titel, Knopf zurück", "200|1|1|1", offline.code()+"|"+
		has(offline.Body, "<title>Keine Verbindung · Respawn</title>")+"|"+has(offline.Body, "Der Server ist gerade nicht erreichbar")+"|"+
		has(offline.Body, `href="/dashboard">Erneut versuchen</a>`))
	s.check(t, "… ohne Login: nichts Persönliches (kein Abmelden, kein Konto)", "0|0", has(offline.Body, `action="/logout"`)+"|"+has(offline.Body, `href="/account"`))
	s.check(t, "… keine Seitenleiste (Sponsoren, Discord)", "0|0", has(offline.Body, "site-sidebar")+"|"+has(offline.Body, "discord-card"))
	s.check(t, "… mit Login ebenfalls erreichbar", "200", orga.get(t, "/offline").code())
	s.check(t, "… nur lesend: POST findet keine Route (404 der Fangroute)", "404", anonymous.post(t, "/offline", nil).code())

	// ---------- Seitenkopf und CSP ----------
	newsPage := anonymous.get(t, "/news")
	s.check(t, "Seitenkopf: Manifest, Theme-Farbe, großes Apple-Icon", "1|1|1", has(newsPage.Body, `<link rel="manifest" href="/manifest.webmanifest">`)+"|"+
		has(newsPage.Body, `<meta name="theme-color" content="#f6f5f9" media="(prefers-color-scheme: light)">`+
			`<meta name="theme-color" content="#101010" media="(prefers-color-scheme: dark)">`)+"|"+
		has(newsPage.Body, `<link rel="apple-touch-icon" href="/app-icon/180">`))
	s.check(t, "… Service Worker und Installieren nur über die Datei app.js, kein Inline-Skript dafür", "0|0",
		has(newsPage.Body, "serviceWorker")+"|"+has(newsPage.Body, "beforeinstallprompt"))
	s.check(t, "CSP: Worker und Manifest nur von der eigenen Herkunft", "1|1",
		has(newsPage.header("Content-Security-Policy"), "worker-src 'self'")+"|"+has(newsPage.header("Content-Security-Policy"), "manifest-src 'self'"))
	s.check(t, "CSP auch auf dem Service Worker und dem Manifest", "1|1",
		has(worker.header("Content-Security-Policy"), "worker-src 'self'")+"|"+has(manifestResponse.header("Content-Security-Policy"), "manifest-src 'self'"))
	// Der Neu-laden-Knopf steht in jedem Seitenkopf (sichtbar macht ihn erst das CSS in der installierten App)
	for _, headerPage := range []struct {
		viewer  string
		session *client
		path    string
	}{
		{"anonym", anonymous, "/news"},
		{"Orga", orga, "/account"},
		{"Orga", orga, "/management/events"},
		{"Admin", admin, "/admin/roles"},
	} {
		page := headerPage.session.get(t, headerPage.path)
		s.check(t, "Neu-laden-Knopf mit Namen auf "+headerPage.path+" ("+headerPage.viewer+")", "200|1|1",
			page.code()+"|"+has(page.Body, "data-reload-page")+"|"+has(page.Body, `<span class="visually-hidden">Seite neu laden</span>`))
	}

	// ---------- Installieren-Knopf auf „Meine LAN“ ----------
	dashboardPage := orga.get(t, "/dashboard").Body
	s.check(t, "Meine LAN: Installieren-Knopf (erst per Skript sichtbar), nicht im sich erneuernden Teil", "1|1|0",
		has(dashboardPage, `data-install-app>App installieren</button>`)+"|"+has(dashboardPage, `class="dashboard-install"`)+"|"+
			has(orga.getHTMX(t, "/dashboard").Body, "data-install-app"))
	s.check(t, "Weitere Seiten haben keinen Installieren-Knopf", "0", has(anonymous.get(t, "/news").Body, "data-install-app"))
}
