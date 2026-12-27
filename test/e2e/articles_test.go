//go:build e2e

package e2e

import (
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// articleLink findet Artikel-Adressen in einem Seitenausschnitt.
var articleLink = regexp.MustCompile(`href="/articles/([a-z-]*)"`)

// articleSlugsIn liefert die Kurzadressen der Artikel-Links in text, in ihrer
// Reihenfolge und durch Leerzeichen getrennt.
func articleSlugsIn(text string) string {
	var slugs []string
	for _, match := range articleLink.FindAllStringSubmatch(text, -1) {
		slugs = append(slugs, match[1])
	}
	return strings.Join(slugs, " ")
}

// menuArticleSlugs liefert die Artikel im Kopf der Seite (Menü „Infos“), also alles vor <main.
func menuArticleSlugs(page string) string {
	header, _, _ := strings.Cut(page, "<main")
	return articleSlugsIn(header)
}

// infoArticleSlugs liefert die Artikel im Hauptbereich einer Seite (Inhalt zwischen <main
// und <footer) – auf /info die Übersicht, unter Admin → Artikel die Liste.
func infoArticleSlugs(page string) string {
	_, mainAndFooter, _ := strings.Cut(page, "<main")
	mainContent, _, _ := strings.Cut(mainAndFooter, "<footer")
	return articleSlugsIn(mainContent)
}

// footerArticleLink findet Artikel-Adressen in der Fußleiste (wie grep -o 'articles/[a-z]*').
var footerArticleLink = regexp.MustCompile(`articles/([a-z]*)`)

// footerArticleSlugs liefert die Kurzadressen der Artikel-Links in der Fußleiste,
// durch Leerzeichen getrennt – wie sed -n '/<footer/,/<\/footer>/p' | grep -o … in der Bash-Suite.
func footerArticleSlugs(page string) string {
	var slugs []string
	isInFooter := false
	for _, line := range strings.Split(page, "\n") {
		if strings.Contains(line, "<footer") {
			isInFooter = true
		}
		if isInFooter {
			for _, match := range footerArticleLink.FindAllStringSubmatch(line, -1) {
				slugs = append(slugs, match[1])
			}
		}
		if isInFooter && strings.Contains(line, "</footer>") {
			isInFooter = false
		}
	}
	return strings.Join(slugs, " ")
}

// testArticles prüft die Artikel ohne Datum: Standardartikel, Verlinkung in Menü
// „Infos“ und Fußleiste, Bearbeiten mit Bild, Kurzadressen, Validierung, Versionen,
// Löschen – und dass die Orga ohne articles.edit keinen Zugriff hat.
func (s *suite) testArticles(t *testing.T) {
	anonymous := s.anonymous
	admin := s.adminClient
	if admin == nil || s.graphicMediaID == "" {
		t.Fatalf("admin-sitzung oder grafik fehlt – vorige bereiche fehlgeschlagen")
	}
	graphic := s.graphicMediaID

	// ---------- Standardartikel und Verlinkung ----------
	s.check(t, "Standardartikel veröffentlicht", "agb:footer datenschutz:footer disclaimer:footer faq:info_menu impressum:footer",
		s.queryText(t, "SELECT string_agg(slug||':'||placement, ' ' ORDER BY slug) FROM articles WHERE is_published"))
	s.check(t, "AGBs-Titel", "AGBs", s.queryText(t, "SELECT title FROM articles WHERE slug='agb'"))
	newsPage := anonymous.get(t, "/news").Body
	s.check(t, "Menü: Infos", "1", has(newsPage, `href="/info"`))
	s.check(t, "Dropdown: FAQ", "1", has(newsPage, `href="/articles/faq">FAQ</a>`))
	s.check(t, "Fußleiste: Impressum", "1", has(newsPage, `href="/articles/impressum">Impressum</a>`))
	s.check(t, "Fußleiste: Reihenfolge der Startartikel", "agb datenschutz disclaimer impressum", footerArticleSlugs(newsPage))
	s.check(t, "Menü: Reihenfolge der Startartikel", "faq", menuArticleSlugs(newsPage))
	s.check(t, "/info", "1", has(anonymous.get(t, "/info").Body, `href="/articles/faq"`))
	s.check(t, "Artikelseite", "200", anonymous.get(t, "/articles/impressum").code())
	s.check(t, "Artikel: Infos aktiv", "1", has(anonymous.get(t, "/articles/impressum").Body, `href="/info" aria-current="page"`))

	// ---------- Bearbeiten mit Bild ----------
	imprintID := s.queryText(t, "SELECT id FROM articles WHERE slug='impressum'")
	imprintURL := "/admin/articles/" + imprintID
	saveResponse := admin.saveLoaded(t, imprintURL, formValues("title", "Impressum", "body", "Teeja ![Bild](/media/"+graphic+")",
		"slug", "impressum", "status", "published", "placement", "footer"))
	s.check(t, "Artikel speichern (Toast)", "1", countLines(saveResponse.header("HX-Trigger"), "toast"))
	s.check(t, "Auto-Tag Artikel", "1", s.queryText(t, "SELECT count(*) FROM media_tags WHERE media_id=$1 AND tag='article' AND is_auto", graphic))
	s.check(t, "Artikel-Editor", "200", admin.get(t, imprintURL).code())
	s.check(t, "Artikel anlegen (Formular)", "200", admin.get(t, "/admin/articles/new").code())
	s.check(t, "Verwendung Artikel", "Impressum", s.queryText(t, "SELECT title FROM media_usages WHERE media_id=$1", graphic))

	// ---------- Anlegen, Kurzadressen, Validierung ----------
	createRedirect := admin.postHTMX(t, "/admin/articles", formValues("title", "Anreise & Parken", "slug", "", "body", "Weg",
		"status", "published", "placement", "info_menu")).header("HX-Redirect")
	arrivalArticleID := s.queryText(t, "SELECT id FROM articles WHERE slug='anreise-parken'")
	s.check(t, "Artikel anlegen, Kurzadresse aus Titel", "/admin/articles/"+arrivalArticleID, createRedirect)
	s.check(t, "… im Dropdown", "1", has(anonymous.get(t, "/news").Body, `href="/articles/anreise-parken"`))
	s.check(t, "Kurzadresse doppelt", "1",
		has(admin.postHTMX(t, "/admin/articles", formValues("title", "X", "slug", "faq", "status", "draft", "placement", "none")).Body, "schon von einem anderen Artikel"))
	admin.postHTMX(t, "/admin/articles", formValues("title", "Größe & Übersicht", "slug", "", "status", "draft", "placement", "none"))
	s.check(t, "Umlaute in Kurzadresse", "1", s.queryText(t, "SELECT count(*) FROM articles WHERE slug='groesse-uebersicht'"))
	s.check(t, "veröffentlicht ohne Text abgelehnt", "1",
		has(admin.postHTMX(t, "/admin/articles", formValues("title", "Leer", "slug", "leer", "body", "", "status", "published", "placement", "none")).Body, "braucht Text"))
	s.checkTooComplexText(t, admin, "/admin/articles", "body", formValues("title", "Zu aufwendig", "slug", "zu-aufwendig", "status", "draft", "placement", "none"),
		"SELECT count(*) FROM articles WHERE slug='zu-aufwendig'")
	s.check(t, "Verlinkung ungültig", "1",
		has(admin.postHTMX(t, "/admin/articles", formValues("title", "X", "slug", "x", "status", "draft", "placement", "sidebar")).Body, "gültige Verlinkung"))
	s.check(t, "Entwurf anonym 404", "404", anonymous.get(t, "/articles/groesse-uebersicht").code())

	// ---------- Reihenfolge ----------
	articleOrder := func() string {
		return s.queryText(t, "SELECT string_agg(slug, ' ' ORDER BY position, id) FROM articles")
	}
	s.check(t, "Bestand alphabetisch, neue Artikel am Ende", "agb datenschutz disclaimer faq impressum anreise-parken groesse-uebersicht", articleOrder())
	s.check(t, "Menü: neuer Artikel hinten", "faq anreise-parken", menuArticleSlugs(anonymous.get(t, "/news").Body))

	// Per Drag & Drop (fetch): genannte Artikel vorn, unbekannte/ungültige IDs ignoriert,
	// fehlende (datenschutz, groesse-uebersicht) dahinter in ihrer bisherigen Reihenfolge
	slugID := func(slug string) string { return s.queryText(t, "SELECT id FROM articles WHERE slug=$1", slug) }
	orderResponse := admin.post(t, "/admin/articles/order", url.Values{"order": {
		slugID("impressum"), slugID("anreise-parken"), "x", slugID("disclaimer"), "999999", "-3", slugID("agb"), slugID("impressum"), slugID("faq")}})
	s.check(t, "Reihenfolge speichern", "200", orderResponse.code())
	s.check(t, "… liefert die neue Liste", "1", has(orderResponse.Body, `id="article-list"`))
	s.check(t, "… gespeichert", "impressum anreise-parken disclaimer agb faq datenschutz groesse-uebersicht", articleOrder())
	newsPage = anonymous.get(t, "/news").Body
	s.check(t, "… Fußleiste", "impressum disclaimer agb datenschutz", footerArticleSlugs(newsPage))
	s.check(t, "… Menü Infos", "anreise-parken faq", menuArticleSlugs(newsPage))
	s.check(t, "… Übersicht /info", "impressum anreise-parken disclaimer agb faq datenschutz", infoArticleSlugs(anonymous.get(t, "/info").Body))
	s.check(t, "… Admin-Liste", "impressum anreise-parken disclaimer agb faq datenschutz groesse-uebersicht",
		infoArticleSlugs(admin.get(t, "/admin/articles").Body))

	// Pfeile: mit HTMX die neue Liste, ohne JavaScript Weiterleitung zurück zur Liste
	moveFAQ := "/admin/articles/" + slugID("faq") + "/move?direction=up"
	s.check(t, "Nach oben (HTMX)", "1", has(admin.postHTMX(t, moveFAQ, nil).Body, `id="article-list"`))
	s.check(t, "Nach oben (ohne JavaScript)", "303 /admin/articles", admin.post(t, moveFAQ, nil).codeAndRedirect())
	s.check(t, "… gespeichert", "impressum anreise-parken faq disclaimer agb datenschutz groesse-uebersicht", articleOrder())
	s.check(t, "… Menü Infos", "anreise-parken faq", menuArticleSlugs(anonymous.get(t, "/news").Body))
	admin.postHTMX(t, moveFAQ, nil)
	s.check(t, "… Menü Infos umgedreht", "faq anreise-parken", menuArticleSlugs(anonymous.get(t, "/news").Body))
	admin.postHTMX(t, "/admin/articles/"+slugID("impressum")+"/move?direction=up", nil)
	admin.postHTMX(t, "/admin/articles/"+slugID("groesse-uebersicht")+"/move?direction=down", nil)
	s.check(t, "Ganz oben/unten: unverändert", "impressum faq anreise-parken disclaimer agb datenschutz groesse-uebersicht", articleOrder())
	s.check(t, "Unbekannter Artikel verschieben", "404", admin.postHTMX(t, "/admin/articles/999999/move?direction=up", nil).code())

	// Ohne Login keine Änderung
	s.check(t, "Reihenfolge ohne Login", "303", anonymous.post(t, "/admin/articles/order", url.Values{"order": {slugID("faq")}}).code())
	s.check(t, "Verschieben ohne Login", "303", anonymous.post(t, moveFAQ, nil).code())
	s.check(t, "… unverändert", "impressum faq anreise-parken disclaimer agb datenschutz groesse-uebersicht", articleOrder())

	// ---------- Versionen, Liste, Löschen ----------
	s.check(t, "Artikel-Versionen", "1", has(admin.getHTMX(t, imprintURL+"/versions").Body, "Version"))
	s.check(t, "Artikel-Versionsvergleich", "1", has(admin.get(t, imprintURL+"/versions/2").Body, "Teeja"))
	s.check(t, "Artikelliste", "1", has(admin.get(t, "/admin/articles").Body, "Impressum"))
	s.check(t, "Artikel löschen", "/admin/articles", admin.deleteHTMX(t, "/admin/articles/"+arrivalArticleID).header("HX-Redirect"))
	s.check(t, "… aus dem Menü", "0", has(anonymous.get(t, "/news").Body, "anreise-parken"))

	// Die erste Orga-Sitzung endete beim Sperren (Nutzer & Rollen); wie die Bash-Suite
	// (curl -c $D/orga) meldet sich Lisa neu an – Team und spätere Bereiche nutzen diese Sitzung
	s.orgaClient = s.newClient(t)
	s.orgaClient.post(t, "/login", formValues("email", "lisa@example.org", "password", "passwort123"))
	s.check(t, "Orga ohne articles.edit: verboten", "403", s.orgaClient.get(t, "/admin/articles").code())
	s.check(t, "Orga ohne articles.edit: Reihenfolge verboten", "403",
		s.orgaClient.post(t, "/admin/articles/order", url.Values{"order": {imprintID}}).code())
	s.check(t, "Orga ohne articles.edit: Verschieben verboten", "403",
		s.orgaClient.postHTMX(t, "/admin/articles/"+imprintID+"/move?direction=down", nil).code())

	s.testArticleStaleForm(t)
	s.testArticleCharacters(t)
	s.checkSubmitLocked(t, "Artikel anlegen", `class="content-editor"`, admin.get(t, "/admin/articles/new").Body)
	s.checkSubmitLocked(t, "Artikel bearbeiten", `class="content-editor"`, admin.get(t, imprintURL).Body)
}

// testArticleStaleForm prüft zwei Tabs mit demselben Artikel (wie testNewsStaleForm): alter, fehlender
// oder ungültiger Stand → 409 und nichts gespeichert; die vergebene Kurzadresse behält den Stand.
func (s *suite) testArticleStaleForm(t *testing.T) {
	admin := s.adminClient
	fields := formValues("title", "Zwei Tabs", "slug", "zwei-tabs", "placement", "none")
	articleURL := admin.postHTMX(t, "/admin/articles", withValues(fields, "body", "Erster Text", "status", "published")).header("HX-Redirect")
	articleID := trailingNumber(articleURL)
	requireID(t, "artikel Zwei Tabs", articleID)
	state := func() string {
		return s.queryText(t, "SELECT slug, body, is_published, (SELECT count(*) FROM revisions WHERE kind='article' AND entity_id=articles.id) FROM articles WHERE id=$1", articleID)
	}

	// 1. Der zweite Tab zieht den Artikel zurück, der erste speichert danach seinen alten Stand
	staleVersion := admin.formVersion(t, articleURL)
	withdrawn := admin.saveLoaded(t, articleURL, withValues(fields, "body", "Zweiter Text", "status", "draft"))
	s.check(t, "Zweiter Tab zieht den Artikel zurück", "200|zwei-tabs|Zweiter Text|f|2", withdrawn.code()+"|"+state())
	refused := admin.postHTMX(t, articleURL, withValues(fields, "body", "Erster Text", "status", "published", "form_version", staleVersion))
	s.check(t, "Alter Tab veröffentlicht nicht wieder: 409 mit Meldung", "409|1", refused.code()+"|"+has(refused.Body, staleFormMessage))
	s.check(t, "Speichern ohne Stand → 409", "409", admin.postHTMX(t, articleURL, withValues(fields, "body", "x", "status", "published")).code())
	for _, version := range invalidFormVersions {
		s.check(t, "Speichern mit Stand "+version+" → 409", "409",
			admin.postHTMX(t, articleURL, withValues(fields, "body", "x", "status", "published", "form_version", version)).code())
	}
	s.check(t, "… nichts gespeichert, keine Version", "zwei-tabs|Zweiter Text|f|2", state())
	s.check(t, "… anonym weiter 404", "404", s.anonymous.get(t, "/articles/zwei-tabs").code())

	// 2. Vergebene Kurzadresse: Das Formular behält den abgeschickten Stand
	currentVersion := formVersionIn(withdrawn.Body)
	takenSlug := formValues("title", "Zwei Tabs", "slug", "impressum", "placement", "none", "body", "x", "status", "draft", "form_version", currentVersion)
	taken := admin.postHTMX(t, articleURL, takenSlug)
	s.check(t, "Kurzadresse vergeben: Feldfehler, Stand bleibt", "200|1|"+currentVersion,
		taken.code()+"|"+has(taken.Body, "schon von einem anderen Artikel")+"|"+formVersionIn(taken.Body))
	s.check(t, "… nichts gespeichert, keine Version", "zwei-tabs|Zweiter Text|f|2", state())
	invalid := admin.postHTMX(t, articleURL, formValues("title", "", "slug", "zwei-tabs", "placement", "none", "status", "draft", "form_version", staleVersion))
	s.check(t, "Feldfehler vor 409, Formular behält den alten Stand", "200|1|"+staleVersion,
		invalid.code()+"|"+has(invalid.Body, "Bitte einen Titel angeben")+"|"+formVersionIn(invalid.Body))

	// 3. Sortieren ändert den Stand nicht
	admin.postHTMX(t, articleURL+"/move?direction=up", nil)
	admin.postHTMX(t, articleURL+"/move?direction=down", nil)
	saved := admin.postHTMX(t, articleURL, withValues(fields, "body", "Dritter Text", "status", "draft", "form_version", currentVersion))
	s.check(t, "Nach dem Sortieren gilt das offene Formular noch", "200|zwei-tabs|Dritter Text|f|3", saved.code()+"|"+state())

	// 4. Wiederherstellen mit altem, fehlendem und aktuellem Stand
	restoreURL := articleURL + "/versions/1/restore"
	s.check(t, "Wiederherstellen mit altem oder ohne Stand → 409", "409|409",
		admin.postHTMX(t, restoreURL, formValues("form_version", currentVersion)).code()+"|"+admin.postHTMX(t, restoreURL, nil).code())
	s.check(t, "… nichts wiederhergestellt", "zwei-tabs|Dritter Text|f|3", state())
	s.check(t, "Wiederherstellen mit aktuellem Stand", articleURL+"|zwei-tabs|Erster Text|f|4",
		admin.restoreVersion(t, articleURL+"/versions/1").header("HX-Redirect")+"|"+state())
	admin.deleteHTMX(t, articleURL)
	s.check(t, "Gelöschter Artikel: offener Editor → 404", "404",
		admin.postHTMX(t, articleURL, withValues(fields, "body", "x", "status", "draft", "form_version", currentVersion)).code())
}

// testArticleCharacters prüft ungültige Zeichen in Titel und Text eines Artikels und das Bereinigen des
// Titels beim Wiederherstellen einer alten Version.
func (s *suite) testArticleCharacters(t *testing.T) {
	admin := s.adminClient
	articleCount := func() string { return s.queryText(t, "SELECT count(*) FROM articles") }
	countBefore := articleCount()
	s.checkInvalidCharacters(t, admin, "/admin/articles", "title", "body", formValues("slug", "zeichen", "status", "draft", "placement", "none"))
	s.check(t, "… nichts angelegt", countBefore, articleCount())
	articleURL := admin.postHTMX(t, "/admin/articles", formValues("title", "Zeichen", "slug", "zeichen", "body", "Text", "status", "draft", "placement", "none")).header("HX-Redirect")
	articleID := trailingNumber(articleURL)
	requireID(t, "artikel Zeichen", articleID)
	s.exec(t, "UPDATE revisions SET title=E'Alter\nTitel' WHERE kind='article' AND entity_id=$1 AND version=1", articleID)
	admin.saveLoaded(t, articleURL, formValues("title", "Zeichen", "slug", "zeichen", "body", "Neu", "status", "draft", "placement", "none"))
	admin.restoreVersion(t, articleURL+"/versions/1")
	s.check(t, "Wiederherstellen bereinigt den Titel", "Alter Titel|zeichen|Text", s.queryText(t, "SELECT title, slug, body FROM articles WHERE id=$1", articleID))
	admin.deleteHTMX(t, articleURL)

	for _, path := range []string{"/articles/%00", "/articles/%ff", "/articles/faq%00"} {
		s.check(t, "Ungültige Zeichen in der Adresse: "+path+" → 404", "404|404", s.anonymous.get(t, path).code()+"|"+admin.get(t, path).code())
	}
}
