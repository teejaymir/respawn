//go:build e2e

package e2e

import (
	"strings"
	"testing"
)

// testSite prüft Admin → Darstellung: Seitentitel, Formate, öffentliche Adresse, Seitenbanner mit Alternativtext
// und Favicon (512×512 PNG, eine Datei für alle Fassungen, /favicon.ico), dazu Admin → AGPL (checkSourceLink).
func (s *suite) testSite(t *testing.T) {
	anonymous := s.anonymous
	admin := s.adminClient
	orga := s.orgaClient
	if admin == nil || orga == nil || s.landscapeMediaID == "" {
		t.Fatalf("sitzungen oder bilder fehlen – vorige bereiche fehlgeschlagen")
	}
	landscape := s.landscapeMediaID

	// ---------- Seitentitel ----------
	s.check(t, "Darstellung", "200", admin.get(t, "/admin/settings/appearance").code())
	s.check(t, "Orga: verboten", "403", orga.get(t, "/admin/settings/appearance").code())
	s.check(t, "Seitentitel", "/admin/settings/appearance", admin.postHTMX(t, "/admin/settings/appearance/title", formValues("title", "Respawn 33-Edition")).header("HX-Redirect"))
	s.check(t, "… im Tab", "1", has(anonymous.get(t, "/news").Body, "<title>News · Respawn 33-Edition</title>"))
	s.check(t, "… in der Fußleiste", "1", has(anonymous.get(t, "/news").Body, "Teeja · Respawn 33-Edition"))
	s.check(t, "Seitentitel leer abgelehnt", "422", admin.postHTMX(t, "/admin/settings/appearance/title", formValues("title", "")).code())
	s.check(t, "Seitentitel und Alternativtext mit Steuerzeichen abgelehnt", "422|422", admin.postHTMX(t, "/admin/settings/appearance/title", formValues("title", "a\x00b")).code()+"|"+
		admin.postHTMX(t, "/admin/settings/appearance/banner/alt-text", formValues("alt_text", "a\x00b")).code())
	admin.postHTMX(t, "/admin/settings/appearance/title", formValues("title", "Respawn"))

	// ---------- Datum und Zahlen ----------
	s.check(t, "Formate: Seite zeigt Auswahl", "1", has(admin.get(t, "/admin/settings/appearance").Body, `name="date_format"`))
	s.check(t, "Formate: ISO, 12 Stunden, Punkt", "/admin/settings/appearance", admin.postHTMX(t, "/admin/settings/appearance/formats",
		formValues("date_format", "iso", "time_format", "12_hour", "decimal_separator", "point")).header("HX-Redirect"))
	s.check(t, "… Datum ISO und 12 Stunden (News-Verwaltung)", "1", hasRegexp(admin.get(t, "/management/news").Body, `>\d{4}-\d{2}-\d{2}, \d{1,2}:\d{2}[\s\x{00a0}][AP]M<`))
	s.check(t, "… in der Auswahl gewählt", "1", has(admin.get(t, "/admin/settings/appearance").Body, `<option value="iso" selected>`))
	s.check(t, "Formate: unbekannter Wert abgelehnt", "422", admin.postHTMX(t, "/admin/settings/appearance/formats",
		formValues("date_format", "us", "time_format", "12_hour", "decimal_separator", "point")).code())
	admin.postHTMX(t, "/admin/settings/appearance/formats",
		formValues("date_format", "day_month_year", "time_format", "24_hour", "decimal_separator", "comma"))
	s.check(t, "Formate zurück: deutsches Datum und 24 Stunden", "1", hasRegexp(admin.get(t, "/management/news").Body, `>\d{2}\.\d{2}\.\d{4}, \d{2}:\d{2}[\s\x{00a0}]Uhr<`))
	s.check(t, "… keine Einträge für Standardwerte", "0", s.queryText(t, "SELECT count(*) FROM site_settings WHERE key LIKE 'format.%'"))

	// ---------- Öffentliche Adresse ----------
	const sitePublicURL = "https://lan-site-e2e.example.org/respawn"
	storedPublicURL := func() string {
		return s.queryText(t, "SELECT coalesce((SELECT value FROM site_settings WHERE key='site.public_url'), '')")
	}
	s.check(t, "Öffentliche Adresse: Feld auf der Seite, leer", "1|1",
		has(admin.get(t, "/admin/settings/appearance").Body, `name="public_url" type="url" value=""`)+"|"+has(admin.get(t, "/admin/settings/appearance").Body, "Links in E-Mails und Discord-Nachrichten"))
	s.check(t, "… Orga: POST verboten", "403", orga.postHTMX(t, "/admin/settings/appearance/public-url", formValues("public_url", sitePublicURL)).code())
	s.check(t, "… Anonym: POST → Login", "/login?return_to=%2F", anonymous.post(t, "/admin/settings/appearance/public-url", formValues("public_url", sitePublicURL)).redirectURL())
	s.check(t, "… nichts gespeichert", "", storedPublicURL())
	s.check(t, "Öffentliche Adresse speichern (Schrägstrich am Ende entfernt)", "/admin/settings/appearance|"+sitePublicURL,
		admin.postHTMX(t, "/admin/settings/appearance/public-url", formValues("public_url", " "+sitePublicURL+"/ ")).header("HX-Redirect")+"|"+storedPublicURL())
	s.check(t, "… im Feld", "1", has(admin.get(t, "/admin/settings/appearance").Body, `value="`+sitePublicURL+`"`))
	for _, invalidURL := range []string{sitePublicURL + "?a=b", sitePublicURL + "#anker", "javascript:alert(1)",
		"ftp://lan-site-e2e.example.org", "https://admin:pw@lan-site-e2e.example.org", "lan-site-e2e.example.org",
		"https://lan-site-e2e.example.org foo", `https://lan-site-e2e.example.org/"><script>alert(1)</script>`,
		"https://" + strings.Repeat("a", 200) + ".org"} {
		rejected := admin.postHTMX(t, "/admin/settings/appearance/public-url", formValues("public_url", invalidURL))
		s.check(t, "Ungültige Adresse abgelehnt: "+invalidURL, "422|0|"+sitePublicURL,
			rejected.code()+"|"+has(rejected.Body, "<script>")+"|"+storedPublicURL())
	}
	s.check(t, "Öffentliche Adresse leeren (ohne HTMX)", "303 /admin/settings/appearance|0",
		admin.post(t, "/admin/settings/appearance/public-url", formValues("public_url", "")).codeAndRedirect()+"|"+
			s.queryText(t, "SELECT count(*) FROM site_settings WHERE key='site.public_url'"))

	// ---------- Banner ----------
	s.check(t, "Banner wählen", "/admin/settings/appearance",
		admin.postHTMX(t, "/admin/settings/appearance/banner/select", formValues("media_id", landscape)).header("HX-Redirect"))
	s.check(t, "… im Layout", "1", has(anonymous.get(t, "/news").Body, `src="/media/`+landscape+`"`))
	s.check(t, "… Auto-Tag banner", "1", s.queryText(t, "SELECT count(*) FROM media_tags WHERE media_id=$1 AND tag='banner'", landscape))
	s.check(t, "Banner-Bildauswahl", "1", has(admin.getHTMX(t, "/admin/settings/appearance/banner/picker?q=landschaft").Body, "Aktuelles Banner"))
	admin.postHTMX(t, "/admin/settings/appearance/banner/alt-text", formValues("alt_text", "Respawn-Halle"))
	s.check(t, "Alternativtext", "1", has(anonymous.get(t, "/news").Body, `alt="Respawn-Halle"`))
	admin.deleteHTMX(t, "/admin/settings/appearance/banner")
	s.check(t, "Banner zurücksetzen", "0", has(anonymous.get(t, "/news").Body, `src="/media/`+landscape+`"`))

	// ---------- Favicon ----------
	s.check(t, "Favicon hochladen", "/admin/settings/appearance",
		admin.uploadHTMX(t, "/admin/settings/appearance/favicon/upload", "file", "portrait.jpg", nil).header("HX-Redirect"))
	faviconID := s.queryText(t, "SELECT id FROM media WHERE kind='favicon' LIMIT 1")
	s.check(t, "… 512×512 PNG", "512x512 image/png", s.queryText(t, "SELECT width||'x'||height||' '||content_type FROM media WHERE id=$1", faviconID))
	s.check(t, "… Tag favicon", "1", s.queryText(t, "SELECT count(*) FROM media_tags WHERE media_id=$1 AND tag='favicon' AND NOT is_auto", faviconID))
	s.check(t, "… im Layout", "1", has(anonymous.get(t, "/news").Body, "/media/"+faviconID+"/original"))
	s.check(t, "… /favicon.ico", "/media/"+faviconID+"/original", anonymous.get(t, "/favicon.ico").redirectURL())
	s.check(t, "normales Bild nicht als Favicon", "422",
		admin.postHTMX(t, "/admin/settings/appearance/favicon/select", formValues("media_id", landscape)).code())
	s.check(t, "Favicon: jede Fassung liefert die eine Datei", `"`+faviconID+`-original"`, anonymous.get(t, "/media/"+faviconID+"/thumbnail").header("ETag"))
	anonymous.get(t, "/media/"+faviconID)
	s.check(t, "Favicon-Abruf ändert andere Bilder nicht", `"`+landscape+`-web"`, anonymous.get(t, "/media/"+landscape).header("ETag"))
	admin.deleteHTMX(t, "/admin/settings/appearance/favicon")
	s.check(t, "Favicon zurücksetzen", "1", has(anonymous.get(t, "/news").Body, "/static/favicon.svg"))

	s.checkSourceLink(t)
}

// checkSourceLink prüft Admin → AGPL: den Link zum Quellcode in der Fußzeile jeder Seite, wer ihn ändern darf und was abgelehnt wird.
func (s *suite) checkSourceLink(t *testing.T) {
	t.Helper()
	admin, orga, anonymous := s.adminClient, s.orgaClient, s.anonymous
	const (
		agplURL       = "/admin/settings/agpl"
		defaultFooter = `<a class="source-link" href="https://github.com/teejaymir/respawn" target="_blank" rel="noopener noreferrer">GitHub<span`
		forkURL       = "https://git-e2e.example.org/fork"
		forkFooter    = `<a class="source-link" href="` + forkURL + `" target="_blank" rel="noopener noreferrer">Unsere Fassung<span`
		// Ohne Namen heißt nur der Link auf Respawn selbst „GitHub“, jede andere Adresse „Quellcode“
		unnamedForkFooter = `<a class="source-link" href="` + forkURL + `" target="_blank" rel="noopener noreferrer">Quellcode<span`
		emptyLabelField   = `name="label" type="text" maxlength="60" value=""`
	)
	storedLink := func() string {
		return s.queryText(t, "SELECT coalesce(string_agg(key||'='||value, ' ' ORDER BY key), '') FROM site_settings WHERE key LIKE 'source.%'")
	}

	// ---------- Standard, Zugriff und Menü ----------
	s.check(t, "Quellcode-Link: Standard für Gäste, auch auf Login und 404", "1|1|1",
		has(anonymous.get(t, "/news").Body, defaultFooter)+"|"+has(anonymous.get(t, "/login").Body, defaultFooter)+"|"+
			has(anonymous.get(t, "/gibt-es-nicht").Body, defaultFooter))
	s.check(t, "AGPL-Seite: Admin", "200|1", admin.get(t, agplURL).code()+"|"+has(admin.get(t, agplURL).Body, `value="https://github.com/teejaymir/respawn"`))
	s.check(t, "… Standardname steht nicht im Feld, sondern im Hinweis (sonst ginge er mit einer neuen Adresse mit)", "1|1",
		has(admin.get(t, agplURL).Body, emptyLabelField)+"|"+has(admin.get(t, agplURL).Body, "Leer: „GitHub“, bei einer eigenen Adresse „Quellcode“."))
	s.check(t, "… Orga verboten (Seite, Speichern)", "403|403", orga.get(t, agplURL).code()+"|"+orga.postHTMX(t, agplURL, formValues("url", forkURL)).code())
	s.check(t, "… Anonym → Login (Seite, Speichern)", "/login?return_to=%2Fadmin%2Fsettings%2Fagpl|/login?return_to=%2F",
		anonymous.get(t, agplURL).redirectURL()+"|"+anonymous.post(t, agplURL, formValues("url", forkURL)).redirectURL())
	s.check(t, "… Menüpunkt: Admin ja, Orga nein", "1|0",
		has(admin.get(t, "/admin").Body, `href="`+agplURL+`"`)+"|"+has(orga.get(t, "/admin").Body, `href="`+agplURL+`"`))

	// ---------- Nur site.manage: ansehen ja, ändern nein ----------
	manager := s.createSettingsManager(t, "LinkPflege", "link-manager@example.org", "site.manage")
	managerPage := manager.client.get(t, agplURL)
	s.check(t, "Nur site.manage: Menüpunkt, Seite mit Hinweis, gesperrt, ohne Knopf", "1|200|1|1|0",
		has(managerPage.Body, `href="`+agplURL+`"`)+"|"+managerPage.code()+"|"+has(managerPage.Body, "Den Link kann nur ein Administrator ändern.")+"|"+
			has(managerPage.Body, `<fieldset class="form__section" disabled>`)+"|"+has(managerPage.Body, ">Speichern</button>"))
	s.checkAdministratorsOnly(t, manager, agplURL, formValues("label", "Untergeschoben", "url", forkURL))
	s.deleteSettingsManager(t, manager)
	s.check(t, "… nichts gespeichert", "", storedLink())

	// ---------- Ändern ----------
	s.check(t, "Name und Adresse speichern", agplURL+"|source.label=Unsere Fassung source.url="+forkURL,
		admin.postHTMX(t, agplURL, formValues("label", " Unsere  Fassung ", "url", " "+forkURL+" ")).header("HX-Redirect")+"|"+storedLink())
	s.check(t, "… sofort in der Fußzeile, im Formular", "1|1",
		has(anonymous.get(t, "/news").Body, forkFooter)+"|"+has(admin.get(t, agplURL).Body, `value="`+forkURL+`"`))
	administratorID := s.queryText(t, "SELECT id FROM users WHERE email='chef@example.org'")
	s.check(t, "… Protokoll nennt, wer es war", "1",
		hasRegexp(appLog.String(), `(?m)msg="source link saved" by=`+administratorID+` label="Unsere Fassung" url=`+forkURL+`$`))

	// ---------- Ungültige Eingaben ----------
	unchanged := "source.label=Unsere Fassung source.url=" + forkURL
	for _, invalid := range []struct{ name, label, url, message string }{
		{"javascript:", "Fork", "javascript:alert(1)", "Bitte eine Adresse mit http:// oder https:// angeben."},
		{"ohne Schema", "Fork", "git-e2e.example.org/fork", "Bitte eine Adresse mit http:// oder https:// angeben."},
		{"Token in der Adresse", "Fork", "https://name:geheimer-token-e2e@git-e2e.example.org/fork.git", "Bitte eine Adresse ohne Anmeldedaten (name:passwort@) angeben"},
		{"Adresse zu lang", "Fork", "https://git-e2e.example.org/" + strings.Repeat("a", 500), "Die Adresse darf höchstens 500 Zeichen lang sein."},
		{"kaputtes UTF-8 in der Adresse", "Fork", "https://git-e2e.example.org/\xff", "Die Eingabe enthält ungültige Zeichen"},
		{"Name zu lang", strings.Repeat("n", 61), forkURL, "Der Name darf höchstens 60 Zeichen lang sein."},
		{"Steuerzeichen im Namen", "a\x00b", forkURL, "Die Eingabe enthält ungültige Zeichen"},
		{"unsichtbarer Name", "\u200b", forkURL, "Die Eingabe enthält ungültige Zeichen"},
	} {
		refused := admin.postHTMX(t, agplURL, formValues("label", invalid.label, "url", invalid.url))
		s.check(t, "Abgelehnt: "+invalid.name+" (Formular mit Meldung, nichts gespeichert)", "200||1|1|0|"+unchanged,
			strings.Join([]string{refused.code(), refused.header("HX-Redirect"), has(refused.Body, `<p class="field__error">`+invalid.message),
				has(refused.Body, `id="agpl-form"`), has(refused.Body, "<html"), storedLink()}, "|"))
	}
	s.check(t, "… der abgelehnte Token steht nicht im Log", "0", has(appLog.String(), "geheimer-token-e2e"))
	refusedPage := admin.post(t, agplURL, formValues("label", "Behalten", "url", "ftp://git-e2e.example.org"))
	s.check(t, "… ohne HTMX: ganze Seite mit 422, Eingabe bleibt stehen", "422|1|1|1", refusedPage.code()+"|"+has(refusedPage.Body, "<html")+"|"+
		has(refusedPage.Body, `value="Behalten"`)+"|"+has(refusedPage.Body, `value="ftp://git-e2e.example.org"`))

	// ---------- XSS ----------
	admin.postHTMX(t, agplURL, formValues("label", "<script>alert(1)</script>", "url", forkURL+`?a="><script>`))
	xssPage := anonymous.get(t, "/news").Body
	s.check(t, "Skript in Name und Adresse erscheint nur escaped", "0|0|1|1", has(xssPage, "<script>alert(1)")+"|"+has(xssPage, `"><script>`)+"|"+
		has(xssPage, "&lt;script&gt;alert(1)&lt;/script&gt;<span")+"|"+has(xssPage, `href="`+forkURL+`?a=%22%3e%3cscript%3e"`))

	// ---------- Zurück auf den Standard ----------
	s.check(t, "Nur der Name leer: Standardname, Adresse bleibt", "303 "+agplURL+"|source.url="+forkURL,
		admin.post(t, agplURL, formValues("label", "", "url", forkURL)).codeAndRedirect()+"|"+storedLink())
	s.check(t, "… eigene Adresse ohne Namen heißt „Quellcode“, Feld bleibt leer", "1|1",
		has(anonymous.get(t, "/news").Body, unnamedForkFooter)+"|"+has(admin.get(t, agplURL).Body, emptyLabelField))
	s.check(t, "„GitHub“ für eine eigene Adresse wird gespeichert und steht im Feld", agplURL+"|source.label=GitHub source.url="+forkURL+"|1",
		admin.postHTMX(t, agplURL, formValues("label", "GitHub", "url", forkURL)).header("HX-Redirect")+"|"+storedLink()+"|"+
			has(admin.get(t, agplURL).Body, `value="GitHub"`))
	s.check(t, "„Quellcode“ für die Standardadresse wird gespeichert und steht im Feld", agplURL+"|source.label=Quellcode|1",
		admin.postHTMX(t, agplURL, formValues("label", "Quellcode", "url", "")).header("HX-Redirect")+"|"+storedLink()+"|"+
			has(admin.get(t, agplURL).Body, `value="Quellcode"`))
	s.check(t, "Beide leer: Standard ohne Eintrag in der Datenbank", agplURL+"||1",
		admin.postHTMX(t, agplURL, formValues("label", "", "url", "")).header("HX-Redirect")+"|"+storedLink()+"|"+has(anonymous.get(t, "/news").Body, defaultFooter))
}
