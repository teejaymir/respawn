//go:build e2e

package e2e

// Bereich „Sponsoren öffentlich“: die Sponsoren-Leiste auf den öffentlichen Seiten – wer darin
// erscheint (aktiv, nach Stufe und Name), was die Seite zeigt (Logo, Name, Link), wo sie fehlt
// (Verwaltung, Admin, Anmeldeseiten, Fehlerseiten) und dass jede Änderung unter
// Verwaltung → Sponsoren beim nächsten Seitenaufruf ankommt (Speicher-Cache wird neu geladen).

import (
	"regexp"
	"sort"
	"strings"
	"testing"
)

// sponsorSidebarPattern findet die Leiste in einer Seite; ohne Leiste bleibt der Treffer leer.
var sponsorSidebarPattern = regexp.MustCompile(`(?s)<aside class="sponsor-sidebar".*?</aside>`)

// sidebarOf liefert das Markup der Sponsoren-Leiste einer Seite (leer = keine Leiste).
func sidebarOf(page string) string {
	return sponsorSidebarPattern.FindString(page)
}

// orderInSidebar liefert die genannten Namen in der Reihenfolge, in der sie in der Leiste
// stehen, getrennt durch "|"; was nicht in der Leiste steht, fehlt.
func orderInSidebar(page string, names ...string) string {
	sidebar := sidebarOf(page)
	type placedName struct {
		name     string
		position int
	}
	var placed []placedName
	for _, name := range names {
		if position := strings.Index(sidebar, name); position >= 0 {
			placed = append(placed, placedName{name, position})
		}
	}
	sort.Slice(placed, func(i, j int) bool { return placed[i].position < placed[j].position })
	ordered := make([]string, len(placed))
	for i, entry := range placed {
		ordered[i] = entry.name
	}
	return strings.Join(ordered, "|")
}

// testSponsorSidebar legt Stufen und Sponsoren an und prüft die Leiste auf Startseite, News und
// Event-Seite, die Seiten ohne Leiste und die Änderungen, die sofort sichtbar werden müssen.
func (s *suite) testSponsorSidebar(t *testing.T) {
	anonymous, admin, orga, gast := s.anonymous, s.adminClient, s.orgaClient, s.gastClient
	if anonymous == nil || admin == nil || orga == nil || gast == nil || s.eventID == "" {
		t.Fatalf("sitzungen oder event fehlen – vorige bereiche fehlgeschlagen")
	}
	const (
		goldName     = "Sidebartest Goldsponsor"
		silverName   = "Sidebartest Silbersponsor"
		withoutLevel = "Sidebartest Ohnestufe"
		inactiveName = "Sidebartest Inaktiv"
		scriptName   = "Sidebartest " + xssPayloadScript
		// So steht der Name mit <script> im HTML der Leiste (html/template maskiert < und >)
		escapedScriptName = "Sidebartest &lt;script&gt;alert(1)&lt;/script&gt;"
	)
	eventPath := "/events/" + s.eventID
	publicPaths := []string{"/", "/news", eventPath}

	// ---------- Ausgangslage: ohne aktive Sponsoren keine Leiste ----------
	s.check(t, "Ausgangslage: keine aktiven Sponsoren", "0", s.queryText(t, "SELECT count(*) FROM sponsors WHERE is_active"))
	for _, path := range publicPaths {
		page := anonymous.get(t, path).Body
		s.check(t, "ohne Sponsoren keine Leiste: "+path, "0|1", has(page, "sponsor-sidebar")+"|"+has(page, `class="container site-body"`))
	}

	// ---------- Stufen und Sponsoren anlegen ----------
	orga.postHTMX(t, "/management/sponsor-levels", formValues("name", "Sidebartest Gold", "position", "1"))
	orga.postHTMX(t, "/management/sponsor-levels", formValues("name", "Sidebartest Silber", "position", "2"))
	goldLevelID := s.queryText(t, "SELECT id FROM sponsor_levels WHERE name='Sidebartest Gold'")
	silverLevelID := s.queryText(t, "SELECT id FROM sponsor_levels WHERE name='Sidebartest Silber'")
	requireID(t, "Sidebartest Gold", goldLevelID)
	requireID(t, "Sidebartest Silber", silverLevelID)

	// createSponsor legt einen aktiven Sponsor an (extra überschreibt/ergänzt Felder) und liefert seine ID
	createSponsor := func(name string, extra ...string) string {
		t.Helper()
		orga.postHTMX(t, "/management/sponsors", withValues(formValues("name", name, "is_active", "on"), extra...))
		sponsorID := s.queryText(t, "SELECT id FROM sponsors WHERE name=$1", name)
		requireID(t, name, sponsorID)
		return sponsorID
	}
	silverID := createSponsor(silverName, "level_id", silverLevelID, "website_url", "https://silber.example.org/?a=1&b=2")
	goldID := createSponsor(goldName, "level_id", goldLevelID, "website_url", "https://gold.example.org",
		"contact_person", "Sidebarkontakt Goldfrau", "email", "gold-geheim@example.org", "phone", "+49 541 7770001",
		"street", "Sidebargeheimweg 7", "postal_code", "49074", "city", "Sidebargeheimstadt",
		"info", "Infotext Sidebargeheim", "internal_notes", "Notiz Sidebargeheim")
	withoutLevelID := createSponsor(withoutLevel)
	scriptID := createSponsor(scriptName)
	// Inaktiv: Formular ohne is_active
	orga.postHTMX(t, "/management/sponsors", formValues("name", inactiveName, "level_id", goldLevelID, "website_url", "https://inaktiv.example.org"))
	requireID(t, inactiveName, s.queryText(t, "SELECT id FROM sponsors WHERE name=$1", inactiveName))
	logoMediaID := admin.uploadMedia(t, "landschaft.jpg")
	if logoMediaID == "" {
		t.Fatalf("setup kaputt: logo=%q", logoMediaID)
	}
	goldURL := "/management/sponsors/" + goldID
	orga.postHTMX(t, goldURL+"/logo/select", formValues("media_id", logoMediaID))

	// ---------- Leiste auf den öffentlichen Seiten ----------
	logoTag := `<img class="sponsor-sidebar__logo" src="/media/` + logoMediaID + `/thumbnail" alt="` + goldName + `"`
	for _, path := range publicPaths {
		page := anonymous.get(t, path).Body
		sidebar := sidebarOf(page)
		s.check(t, "Leiste: "+path, "1", has(page, `<aside class="sponsor-sidebar"`))
		s.check(t, "Reihenfolge nach Stufe, dann Name; ohne Stufe zuletzt: "+path, strings.Join([]string{goldName, silverName, escapedScriptName, withoutLevel}, "|"),
			orderInSidebar(page, goldName, silverName, withoutLevel, escapedScriptName))
		s.check(t, "Logo mit Namen als alt, Name ohne Logo als Text: "+path, "1|1|0",
			has(sidebar, logoTag)+"|"+has(sidebar, `<span class="sponsor-sidebar__tile">`+withoutLevel+`</span>`)+"|"+has(sidebar, `alt="`+withoutLevel+`"`))
		s.check(t, "Links in neuem Tab, rel=sponsored noopener: "+path, "1|1",
			has(sidebar, `href="https://gold.example.org" target="_blank" rel="sponsored noopener"`)+"|"+has(sidebar, `href="https://silber.example.org/?a=1&amp;b=2" target="_blank" rel="sponsored noopener"`))
		s.check(t, "Sponsor ohne Website: kein Link: "+path, "0", has(sidebar, `href="`+withoutLevel))
		s.check(t, "inaktiver Sponsor fehlt: "+path, "0|0", has(page, inactiveName)+"|"+has(page, "inaktiv.example.org"))
		// Kontaktdaten, Info-Text und interne Notizen erreichen nie eine öffentliche Seite
		var leaked []string
		for _, secret := range []string{"Sidebarkontakt Goldfrau", "gold-geheim@example.org", "+49 541 7770001", "Sidebargeheimweg", "Sidebargeheimstadt", "Infotext Sidebargeheim", "Notiz Sidebargeheim"} {
			leaked = append(leaked, has(page, secret))
		}
		s.check(t, "keine Kontaktdaten, kein Info-Text, keine Notizen: "+path, "0|0|0|0|0|0|0", strings.Join(leaked, "|"))
		// Name mit <script> nur maskiert
		s.checkNoRawPayload(t, "Sponsor-Leiste "+path, page)
		s.check(t, "Sponsor-Name mit <script> maskiert: "+path, "1", has(sidebar, escapedScriptName))
	}
	s.check(t, "auch eingeloggt: Mein Konto, Support", "1|1", has(orga.get(t, "/account").Body, `<aside class="sponsor-sidebar"`)+"|"+has(gast.get(t, "/support").Body, `<aside class="sponsor-sidebar"`))

	// ---------- Seiten ohne Leiste ----------
	noSidebar := map[string]string{
		"Login":                        anonymous.get(t, "/login").Body,
		"Registrierung":                anonymous.get(t, "/register").Body,
		"Passwort vergessen":           anonymous.get(t, "/account/forgot-password").Body,
		"Fehlerseite (404)":            anonymous.get(t, "/gibt-es-nicht").Body,
		"Admin: Start":                 admin.get(t, "/admin").Body,
		"Admin: Nutzer":                admin.get(t, "/admin/users").Body,
		"Admin: Fehlerseite":           admin.get(t, "/admin/gibt-es-nicht").Body,
		"Verwaltung: Sponsoren":        orga.get(t, "/management/sponsors").Body,
		"Verwaltung: Sponsor":          orga.get(t, goldURL).Body,
		"Verwaltung: Fehlerseite":      orga.get(t, "/management/gibt-es-nicht").Body,
		"Verwaltung: Events (Orga)":    orga.get(t, "/management/events").Body,
		"Verwaltung: Sponsoren-Stufen": orga.get(t, "/management/sponsor-levels").Body,
	}
	for name, page := range noSidebar {
		s.check(t, "keine Leiste: "+name, "0", has(page, `<aside class="sponsor-sidebar"`))
	}
	s.check(t, "Verwaltung: Seite sonst vollständig", "1", has(noSidebar["Verwaltung: Sponsoren"], `class="container site-body"`))

	// ---------- Änderungen kommen beim nächsten Aufruf an ----------
	news := func() string { return anonymous.get(t, "/news").Body }
	// Sponsor inaktiv setzen (Formular ohne is_active) und wieder aktivieren
	silverURL := "/management/sponsors/" + silverID
	silverForm := formValues("name", silverName, "level_id", silverLevelID, "website_url", "https://silber.example.org/?a=1&b=2")
	orga.saveSponsor(t, silverURL, silverForm)
	s.check(t, "inaktiv gesetzt: Sponsor verschwindet", "0", has(sidebarOf(news()), silverName))
	orga.saveSponsor(t, silverURL, withValues(silverForm, "is_active", "on"))
	s.check(t, "wieder aktiv: Sponsor ist zurück", "1", has(sidebarOf(news()), silverName))
	// Stufen tauschen: Silber nach vorn
	orga.postHTMX(t, "/management/sponsor-levels/"+goldLevelID, formValues("name", "Sidebartest Gold", "position", "5"))
	s.check(t, "Stufe verschoben: neue Reihenfolge", strings.Join([]string{silverName, goldName}, "|"), orderInSidebar(news(), goldName, silverName))
	// Logo entfernen: Name als Text statt Bild
	s.check(t, "vor dem Entfernen: Logo da", "1", has(sidebarOf(news()), logoTag))
	orga.deleteHTMX(t, goldURL+"/logo")
	// The gold sponsor has a website, so its tile is a link: the name stands in the link as text
	s.check(t, "Logo entfernt: kein Bild, Name als Text im Link", "0|1", has(sidebarOf(news()), `<img class="sponsor-sidebar__logo"`)+"|"+
		hasRegexp(sidebarOf(news()), `rel="sponsored noopener">\s*`+goldName+`<span class="visually-hidden">`))
	// Stufe löschen: ihre Sponsoren stehen ohne Stufe hinter denen mit Stufe
	orga.deleteHTMX(t, "/management/sponsor-levels/"+goldLevelID)
	s.check(t, "Stufe gelöscht: Sponsoren ohne Stufe zuletzt", strings.Join([]string{silverName, goldName, withoutLevel}, "|"), orderInSidebar(news(), goldName, silverName, withoutLevel))
	// Sponsor löschen
	orga.deleteHTMX(t, "/management/sponsors/"+withoutLevelID)
	s.check(t, "Sponsor gelöscht: verschwindet", "0", has(sidebarOf(news()), withoutLevel))

	// ---------- Aufräumen: ohne Sponsoren verschwindet die Leiste ----------
	for _, sponsorID := range []string{silverID, goldID, scriptID, s.queryText(t, "SELECT id FROM sponsors WHERE name=$1", inactiveName)} {
		orga.deleteHTMX(t, "/management/sponsors/"+sponsorID)
	}
	orga.deleteHTMX(t, "/management/sponsor-levels/"+silverLevelID)
	s.check(t, "alles gelöscht: Sponsoren und Stufen weg", "0|0",
		s.queryText(t, "SELECT count(*) FROM sponsors WHERE name LIKE 'Sidebartest%'")+"|"+s.queryText(t, "SELECT count(*) FROM sponsor_levels WHERE name LIKE 'Sidebartest%'"))
	s.check(t, "alles gelöscht: keine Leiste mehr", "0", has(news(), "sponsor-sidebar"))
}
