//go:build e2e

package e2e

// Bereich „Sponsoren“: Sponsoren anlegen, suchen, filtern, bearbeiten und löschen,
// Sponsor-Stufen mit Reihenfolge sowie Logo und Info-Text mit Meldung an die Mediathek.

import (
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// testSponsors prüft Rechte, Formularfehler, Liste mit Suche und Statusfilter,
// die Sponsor-Seite, die Stufen und das Logo aus der Mediathek.
func (s *suite) testSponsors(t *testing.T) {
	admin, gast, orga := s.adminClient, s.gastClient, s.orgaClient
	if admin == nil || gast == nil || orga == nil || s.portraitMediaID == "" {
		t.Fatalf("sitzungen oder bilder fehlen – vorige bereiche fehlgeschlagen")
	}
	// Stammdaten des Sponsors wie $SPONSORBASE der Bash-Suite
	sponsorBase := curlForm(t, "website_url=https://example.org/pizza&street=Pizzaweg 3&postal_code=49074&city=Sponsorstadt&contact_person=Luigi Sponsorkontakt&email=luigi@example.org&phone=%2B49 (0541) 12-34&is_active=on")
	requireID := func(name, value string) string {
		t.Helper()
		if !regexp.MustCompile(`^[0-9]+$`).MatchString(value) {
			t.Fatalf("Setup kaputt: %s=%q", name, value)
		}
		return value
	}

	// ---------- Rechte, Liste leer, Formularfehler ----------
	s.check(t, "Teilnehmer: Liste verboten", "403", gast.get(t, "/management/sponsors").code())
	s.check(t, "Teilnehmer: Anlegen verboten", "403", gast.postHTMX(t, "/management/sponsors", formValues("name", "Verboten")).code())
	s.check(t, "Orga: Liste", "200", orga.get(t, "/management/sponsors").code())
	s.check(t, "Orga: Liste leer mit Hinweis", "1", has(orga.get(t, "/management/sponsors").Body, "noch keine Sponsoren"))
	s.check(t, "Orga: Verwaltungsmenü Sponsoren", "1", has(orga.get(t, "/management/events").Body, `href="/management/sponsors"`))
	s.check(t, "Orga: Formular", "200", orga.get(t, "/management/sponsors/new").code())
	emptyName := formValues("name", "")
	s.check(t, "Anlegen: Name fehlt (HTMX 200)", "1|200",
		has(orga.postHTMX(t, "/management/sponsors", emptyName).Body, "Bitte einen Namen angeben")+"|"+orga.postHTMX(t, "/management/sponsors", emptyName).code())
	s.check(t, "Anlegen: Name fehlt ohne HTMX 422", "422", orga.post(t, "/management/sponsors", emptyName).code())
	page := orga.postHTMX(t, "/management/sponsors", formValues("name", "Falsch Sponsortest", "email", "kaputt", "website_url", "example.org", "phone", "0541 abc")).Body
	s.check(t, "Anlegen: E-Mail, Website, Telefon falsch", "1|1|1",
		has(page, "Ungültige E-Mail-Adresse")+"|"+has(page, "mit http:// oder https://")+"|"+has(page, "Nur Ziffern, Leerzeichen"))
	s.check(t, "… nicht angelegt", "0", s.queryText(t, "SELECT count(*) FROM sponsors WHERE name='Falsch Sponsortest'"))
	s.checkTooComplexText(t, orga, "/management/sponsors", "info", formValues("name", "Aufwendig Sponsortest"),
		"SELECT count(*) FROM sponsors WHERE name='Aufwendig Sponsortest'")

	// ---------- Anlegen ----------
	redirect := orga.postHTMX(t, "/management/sponsors", withValues(sponsorBase, "name", "Pizzeria Sponsortest", "info", "## Willkommen", "internal_notes", "Zeile eins\nZeile zwei")).header("HX-Redirect")
	sponsorID := requireID("SP", s.queryText(t, "SELECT id FROM sponsors WHERE name='Pizzeria Sponsortest'"))
	sponsorURL := "/management/sponsors/" + sponsorID
	s.check(t, "Anlegen → Seite (HX-Redirect)", sponsorURL, redirect)
	s.check(t, "… gespeichert", "Pizzaweg 3|49074|Sponsorstadt|luigi@example.org|+49 (0541) 12-34|true",
		s.queryText(t, "SELECT street||'|'||postal_code||'|'||city||'|'||email||'|'||phone||'|'||is_active FROM sponsors WHERE id=$1", sponsorID))
	s.check(t, "Anlegen ohne HTMX → 303", "303 /management/sponsors/",
		regexp.MustCompile(`[0-9]*$`).ReplaceAllString(orga.post(t, "/management/sponsors", formValues("name", "Netzwerk Sponsortest GmbH", "city", "Kabelhausen", "is_active", "on")).codeAndRedirect(), ""))
	networkSponsorID := requireID("SP2", s.queryText(t, "SELECT id FROM sponsors WHERE name='Netzwerk Sponsortest GmbH'"))
	networkSponsorURL := "/management/sponsors/" + networkSponsorID
	s.check(t, "Anlegen: doppelter Name (Groß/klein egal)", "1", has(orga.postHTMX(t, "/management/sponsors", formValues("name", "PIZZERIA sponsortest")).Body, "Diesen Sponsor gibt es schon"))
	s.check(t, "… nicht angelegt", "1", s.queryText(t, "SELECT count(*) FROM sponsors WHERE lower(name)='pizzeria sponsortest'"))

	// ---------- Liste, Suche ----------
	page = orga.get(t, "/management/sponsors").Body
	s.check(t, "Liste: beide aktiv, Ort, Kontaktperson", "1|1|1|1", strings.Join([]string{
		has(page, `href="`+sponsorURL+`">Pizzeria Sponsortest`), has(page, `href="`+networkSponsorURL+`">Netzwerk Sponsortest GmbH`),
		has(page, "Sponsorstadt"), has(page, "Luigi Sponsorkontakt")}, "|"))
	s.check(t, "Liste: Name sortiert", "Netzwerk Sponsortest GmbH Pizzeria Sponsortest",
		strings.Join(submatches(page, `table__link" href="/management/sponsors/[0-9]*">([^<]*)`), " "))
	searchCity := func() string { return orga.getHTMX(t, "/management/sponsors?q=kabelhausen").Body }
	s.check(t, "Suche Ort (HTMX nur Tabelle)", "1|0|0",
		has(searchCity(), networkSponsorURL+`"`)+"|"+has(searchCity(), sponsorURL+`"`)+"|"+has(searchCity(), "sponsor-tabs"))
	s.check(t, "Suche Kontaktperson", "1", has(orga.get(t, "/management/sponsors?q=sponsorkontakt").Body, sponsorURL+`"`))
	s.check(t, "Suche ohne Treffer", "1", has(orga.get(t, "/management/sponsors?q=gibtsnichtxyz").Body, "Keine Sponsoren gefunden"))

	// ---------- Seite, Bearbeiten, Statusfilter ----------
	s.check(t, "Teilnehmer: Seite verboten", "403", gast.get(t, sponsorURL).code())
	page = orga.get(t, sponsorURL).Body
	s.check(t, "Seite: Website, mailto, tel, Info, Notizen, Löschen", "1|1|1|1|1|1", strings.Join([]string{
		has(page, `href="https://example.org/pizza" target="_blank" rel="noopener noreferrer"`), has(page, `href="mailto:luigi@example.org"`),
		has(page, `href="tel:&#43;4905411234"`),
		boolText(strings.Contains(page, "<h2>Willkommen</h2>") || strings.Contains(page, `<h2 id="willkommen">Willkommen</h2>`)),
		has(page, "sponsor-notes\">Zeile eins\nZeile zwei"), has(page, `hx-delete="`+sponsorURL+`?from=page"`)}, "|"))
	s.check(t, "Seite: unbekannt 404", "404", orga.get(t, "/management/sponsors/999999").code())
	s.check(t, "Bearbeiten-Formular vorbelegt", "1", has(orga.get(t, sponsorURL+"/edit").Body, `value="Luigi Sponsorkontakt"`))
	s.check(t, "Bearbeiten: doppelter Name", "1", has(orga.saveSponsor(t, sponsorURL, formValues("name", "netzwerk sponsortest gmbh")).Body, "Diesen Sponsor gibt es schon"))
	s.check(t, "Bearbeiten: Fehler ohne HTMX 422", "422", orga.post(t, sponsorURL, emptyName).code())
	s.check(t, "Bearbeiten: inaktiv → Seite", networkSponsorURL,
		orga.saveSponsor(t, networkSponsorURL, formValues("name", "Netzwerk Sponsortest GmbH", "city", "Kabelhausen")).header("HX-Redirect"))
	s.check(t, "… inaktiv gespeichert", "f", s.queryText(t, "SELECT is_active FROM sponsors WHERE id=$1", networkSponsorID))
	s.check(t, "Filter: Aktiv ohne, Inaktiv mit, Alle mit", "0|1|1",
		has(orga.get(t, "/management/sponsors").Body, networkSponsorURL+`"`)+"|"+has(orga.get(t, "/management/sponsors?status=inactive").Body, networkSponsorURL+`"`)+"|"+
			has(orga.get(t, "/management/sponsors?status=all").Body, networkSponsorURL+`"`))
	s.check(t, "Filter: Inaktiv ohne aktive, Tag inaktiv", "0|1",
		has(orga.get(t, "/management/sponsors?status=inactive").Body, sponsorURL+`"`)+"|"+has(orga.get(t, "/management/sponsors?status=inactive").Body, `class="tag">inaktiv`))

	// ---------- Stufen ----------
	s.check(t, "Stufe: Formular ohne Stufen nur „keine“", "1", has(orga.get(t, "/management/sponsors/new").Body, "– keine –"))
	s.check(t, "Teilnehmer: Stufen verboten", "403|403",
		gast.get(t, "/management/sponsor-levels").code()+"|"+gast.postHTMX(t, "/management/sponsor-levels", formValues("name", "Verboten", "position", "1")).code())
	s.check(t, "Stufen: Seite, Link aus der Liste", "200|1",
		orga.get(t, "/management/sponsor-levels").code()+"|"+has(orga.get(t, "/management/sponsors").Body, `href="/management/sponsor-levels"`))
	emptyLevel := formValues("name", "", "position", "1")
	s.check(t, "Stufe anlegen: Name fehlt (HTMX 200)", "1|200",
		has(orga.postHTMX(t, "/management/sponsor-levels", emptyLevel).Body, "Bitte einen Namen angeben")+"|"+orga.postHTMX(t, "/management/sponsor-levels", emptyLevel).code())
	s.check(t, "Stufe anlegen: Fehler ohne HTMX 422", "422", orga.post(t, "/management/sponsor-levels", emptyLevel).code())
	s.check(t, "Stufe anlegen: Reihenfolge ungültig", "1",
		has(orga.postHTMX(t, "/management/sponsor-levels", formValues("name", "Stufentest Kaputt", "position", "abc")).Body, "ganze Zahl von 0 bis 999"))
	s.check(t, "Stufe anlegen (HTMX, Toast)", "1",
		countLines(orga.postHTMX(t, "/management/sponsor-levels", formValues("name", "Stufentest Gold", "position", "1")).header("HX-Trigger"), "Stufentest Gold"))
	s.check(t, "Stufe anlegen ohne HTMX → 303", "303 /management/sponsor-levels",
		orga.post(t, "/management/sponsor-levels", formValues("name", "Stufentest Silber", "position", "2")).codeAndRedirect())
	goldLevelID := requireID("L1", s.queryText(t, "SELECT id FROM sponsor_levels WHERE name='Stufentest Gold'"))
	silverLevelID := requireID("L2", s.queryText(t, "SELECT id FROM sponsor_levels WHERE name='Stufentest Silber'"))
	s.check(t, "Stufe anlegen: doppelt (Groß/klein egal)", "1|1",
		has(orga.postHTMX(t, "/management/sponsor-levels", formValues("name", "STUFENTEST gold", "position", "3")).Body, "Diese Stufe gibt es schon")+"|"+
			s.queryText(t, "SELECT count(*) FROM sponsor_levels WHERE lower(name)='stufentest gold'"))
	s.check(t, "Sponsor-Formular bietet neue Stufe an", "1", has(orga.get(t, "/management/sponsors/new").Body, `value="`+goldLevelID+`">Stufentest Gold`))
	orga.postHTMX(t, "/management/sponsors", formValues("name", "Aaa Stufentest Sponsor", "is_active", "on", "level_id", silverLevelID))
	orga.postHTMX(t, "/management/sponsors", formValues("name", "Zzz Stufentest Sponsor", "is_active", "on", "level_id", goldLevelID))
	silverSponsorID := requireID("SP3", s.queryText(t, "SELECT id FROM sponsors WHERE name='Aaa Stufentest Sponsor' AND level_id=$1", silverLevelID))
	goldSponsorID := requireID("SP4", s.queryText(t, "SELECT id FROM sponsors WHERE name='Zzz Stufentest Sponsor' AND level_id=$1", goldLevelID))
	// Reihenfolge der Stufentest-Sponsoren in der Liste (stufenorder() der Bash-Suite)
	levelSponsorOrder := func() string {
		names := submatches(orga.get(t, "/management/sponsors").Body, `table__link" href="/management/sponsors/[0-9]*">([^<]*Stufentest[^<]*)`)
		for i := range names {
			names[i] = strings.Replace(names[i], " Stufentest Sponsor", "", 1)
		}
		return strings.Join(names, " ")
	}
	s.check(t, "Liste: nach Stufe sortiert", "Zzz Aaa", levelSponsorOrder())
	page = orga.get(t, "/management/sponsor-levels").Body
	s.check(t, "Stufen: sortiert, Zahl der Sponsoren", "Stufentest Gold Stufentest Silber|1|1",
		strings.Join(submatches(page, `value="(Stufentest [A-Za-z]*)"`), " ")+"|"+
			has(lineRange(page, `id="sponsor-level-`+goldLevelID+`"`, "</tr>"), "Sponsoren: </span>1</td>")+"|"+has(page, "nur die Stufe entfällt"))
	goldLevelURL, silverLevelURL := "/management/sponsor-levels/"+goldLevelID, "/management/sponsor-levels/"+silverLevelID
	s.check(t, "Stufe umbenennen und umsortieren (Toast)", "1|Stufentest Platin|5",
		countLines(orga.postHTMX(t, goldLevelURL, formValues("name", "Stufentest Platin", "position", "5")).header("HX-Trigger"), "Stufentest Platin")+"|"+
			s.queryText(t, "SELECT name||'|'||position FROM sponsor_levels WHERE id=$1", goldLevelID))
	s.check(t, "Liste: neue Reihenfolge", "Aaa Zzz", levelSponsorOrder())
	page = orga.postHTMX(t, silverLevelURL, formValues("name", "stufentest PLATIN", "position", "2")).Body
	s.check(t, "Stufe umbenennen: doppelt, Eingabe bleibt", "1|1|Stufentest Silber",
		has(page, "Diese Stufe gibt es schon")+"|"+has(page, `value="stufentest PLATIN"`)+"|"+s.queryText(t, "SELECT name FROM sponsor_levels WHERE id=$1", silverLevelID))
	s.check(t, "Stufe umbenennen: Fehler ohne HTMX 422, unbekannt 404", "422|404",
		orga.post(t, silverLevelURL, formValues("name", "", "position", "2")).code()+"|"+
			orga.postHTMX(t, "/management/sponsor-levels/999999", formValues("name", "Stufentest Nix", "position", "2")).code())
	s.check(t, "Teilnehmer: Stufe ändern/löschen verboten", "403|403",
		gast.postHTMX(t, silverLevelURL, formValues("name", "X", "position", "1")).code()+"|"+gast.deleteHTMX(t, silverLevelURL).code())
	s.check(t, "Stufe löschen (Toast), Sponsor bleibt ohne Stufe", "1|0|1|", strings.Join([]string{
		countLines(orga.deleteHTMX(t, silverLevelURL).header("HX-Trigger"), "Stufentest Silber"),
		s.queryText(t, "SELECT count(*) FROM sponsor_levels WHERE id=$1", silverLevelID),
		s.queryText(t, "SELECT count(*) FROM sponsors WHERE id=$1", silverSponsorID),
		s.queryText(t, "SELECT COALESCE(level_id::text,'') FROM sponsors WHERE id=$1", silverSponsorID)}, "|"))
	s.check(t, "Stufe löschen: unbekannt 404, falscher Pfad 404", "404|404",
		orga.deleteHTMX(t, "/management/sponsor-levels/999999").code()+"|"+orga.deleteHTMX(t, "/management/sponsors/"+silverSponsorID+"/gibtsnicht").code())
	orga.deleteHTMX(t, "/management/sponsors/"+silverSponsorID)
	orga.deleteHTMX(t, "/management/sponsors/"+goldSponsorID)

	// ---------- Logo und Info-Text ----------
	logoMediaID := admin.uploadMedia(t, "landschaft.jpg")
	if logoMediaID == "" {
		t.Fatalf("Setup kaputt: LOGO=%q", logoMediaID)
	}
	s.check(t, "Logo-Auswahl auf der Seite", "1", has(orga.get(t, sponsorURL).Body, `id="logo-picker-results"`))
	s.check(t, "Logo-Auswahl: Fragment", "200", orga.getHTMX(t, sponsorURL+"/picker").code())
	selectLogo := formValues("media_id", logoMediaID)
	s.check(t, "Logo setzen → Seite", sponsorURL, orga.postHTMX(t, sponsorURL+"/logo/select", selectLogo).header("HX-Redirect"))
	s.check(t, "… gespeichert, Verwendung in der Mediathek", logoMediaID+"|Pizzeria Sponsortest|"+sponsorURL,
		s.queryText(t, "SELECT logo_media_id FROM sponsors WHERE id=$1", sponsorID)+"|"+
			s.queryText(t, "SELECT title||'|'||url FROM media_usages WHERE media_id=$1 AND source_type='sponsors' AND source_id=$2", logoMediaID, sponsorID))
	s.check(t, "Liste: Vorschaubild", "1", has(orga.get(t, "/management/sponsors").Body, `src="/media/`+logoMediaID))
	orga.saveSponsor(t, sponsorURL, withValues(sponsorBase, "name", "Pizzeria Sponsortest", "info", "![Bild](/media/"+s.portraitMediaID+")"))
	s.check(t, "Logo bleibt beim Bearbeiten, Bild im Info-Text gemeldet", logoMediaID+"|2",
		s.queryText(t, "SELECT logo_media_id FROM sponsors WHERE id=$1", sponsorID)+"|"+
			s.queryText(t, "SELECT count(*) FROM media_usages WHERE source_type='sponsors' AND source_id=$1", sponsorID))
	s.check(t, "Vorschau Info-Text", "1", has(orga.postHTMX(t, "/management/sponsors/preview", formValues("info", "**fett**")).Body, "<strong>fett</strong>"))
	s.check(t, "Teilnehmer: Logo setzen verboten", "403", gast.postHTMX(t, sponsorURL+"/logo/select", selectLogo).code())
	orga.deleteHTMX(t, sponsorURL+"/logo")
	s.check(t, "Logo entfernen", "|1",
		s.queryText(t, "SELECT COALESCE(logo_media_id::text,'') FROM sponsors WHERE id=$1", sponsorID)+"|"+
			s.queryText(t, "SELECT count(*) FROM media_usages WHERE source_type='sponsors' AND source_id=$1", sponsorID))
	orga.postHTMX(t, sponsorURL+"/logo/select", selectLogo)

	s.testSponsorStaleForm(t)
	s.testSponsorCharacters(t)

	// ---------- Löschen ----------
	s.check(t, "Teilnehmer: Löschen verboten", "403", gast.deleteHTMX(t, sponsorURL).code())
	s.check(t, "Löschen von der Seite → Liste", "/management/sponsors", orga.deleteHTMX(t, sponsorURL+"?from=page").header("HX-Redirect"))
	s.check(t, "… Sponsor und Verwendungen weg", "0|0",
		s.queryText(t, "SELECT count(*) FROM sponsors WHERE id=$1", sponsorID)+"|"+
			s.queryText(t, "SELECT count(*) FROM media_usages WHERE source_type='sponsors' AND source_id=$1", sponsorID))
	s.check(t, "Löschen aus der Liste (Toast)", "1|0",
		countLines(orga.deleteHTMX(t, networkSponsorURL).header("HX-Trigger"), "Sponsortest")+"|"+
			s.queryText(t, "SELECT count(*) FROM sponsors WHERE id=$1", networkSponsorID))
}

// saveSponsor speichert einen Sponsor wie der Browser: mit dem Stand, den das Formular unter …/edit gerade trägt.
func (c *client) saveSponsor(t *testing.T, sponsorURL string, form url.Values) response {
	t.Helper()
	return c.postHTMX(t, sponsorURL, withValues(form, "form_version", c.formVersion(t, sponsorURL+"/edit")))
}

// testSponsorStaleForm prüft zwei Tabs mit demselben Sponsor (wie testArticleStaleForm): alter, fehlender oder
// ungültiger Stand → 409 und nichts gespeichert. Das Logo steht auf einer anderen Seite und macht das Formular nicht ungültig.
func (s *suite) testSponsorStaleForm(t *testing.T) {
	orga := s.orgaClient
	sponsorURL := orga.postHTMX(t, "/management/sponsors", formValues("name", "Zwei Tabs Sponsor", "is_active", "on")).header("HX-Redirect")
	sponsorID := trailingNumber(sponsorURL)
	requireID(t, "sponsor Zwei Tabs", sponsorID)
	state := func() string { return s.queryText(t, "SELECT city, is_active FROM sponsors WHERE id=$1", sponsorID) }

	s.checkSubmitLocked(t, "Sponsor anlegen", `id="sponsor-form"`, orga.get(t, "/management/sponsors/new").Body)
	s.checkSubmitLocked(t, "Sponsor bearbeiten", `id="sponsor-form"`, orga.get(t, sponsorURL+"/edit").Body)

	// 1. Der zweite Tab setzt den Sponsor auf inaktiv, der erste speichert danach seinen alten Stand
	staleVersion := orga.formVersion(t, sponsorURL+"/edit")
	saved := orga.saveSponsor(t, sponsorURL, formValues("name", "Zwei Tabs Sponsor", "city", "Neu"))
	s.check(t, "Zweiter Tab setzt den Sponsor auf inaktiv", "200|Neu|f", saved.code()+"|"+state())
	stale := formValues("name", "Zwei Tabs Sponsor", "city", "Alt", "is_active", "on")
	refused := orga.postHTMX(t, sponsorURL, withValues(stale, "form_version", staleVersion))
	s.check(t, "Alter Tab macht ihn nicht wieder aktiv: 409 mit Meldung", "409|1", refused.code()+"|"+has(refused.Body, staleFormMessage))
	s.check(t, "Sponsor ohne Stand speichern → 409", "409", orga.postHTMX(t, sponsorURL, stale).code())
	for _, version := range invalidFormVersions {
		s.check(t, "Sponsor mit Stand "+version+" → 409", "409", orga.postHTMX(t, sponsorURL, withValues(stale, "form_version", version)).code())
	}
	s.check(t, "… nichts gespeichert, nicht in der Leiste", "Neu|f|0", state()+"|"+has(s.anonymous.get(t, "/news").Body, "Zwei Tabs Sponsor"))

	// 2. Feldfehler: Das Formular behält den abgeschickten Stand
	answer := orga.postHTMX(t, sponsorURL, formValues("name", "", "form_version", staleVersion))
	s.check(t, "Feldfehler vor 409, Formular behält den alten Stand", "200|1|"+staleVersion,
		answer.code()+"|"+has(answer.Body, "Bitte einen Namen angeben")+"|"+formVersionIn(answer.Body))

	// 3. Ein neues Logo lässt das offene Formular gelten
	currentVersion := orga.formVersion(t, sponsorURL+"/edit")
	s.check(t, "Logo wählen", "200", orga.postHTMX(t, sponsorURL+"/logo/select", formValues("media_id", s.landscapeMediaID)).code())
	s.check(t, "Nach einem neuen Logo gilt das offene Formular noch", "200|Alt|t",
		orga.postHTMX(t, sponsorURL, withValues(stale, "form_version", currentVersion)).code()+"|"+state())
	orga.deleteHTMX(t, sponsorURL)
	s.check(t, "Gelöschter Sponsor: offenes Formular → 404", "404", orga.postHTMX(t, sponsorURL, withValues(stale, "form_version", currentVersion)).code())
}

// testSponsorCharacters schickt Zeichen, die PostgreSQL ablehnt: Meldung am Feld statt 500, nichts angelegt.
func (s *suite) testSponsorCharacters(t *testing.T) {
	for _, field := range []string{"name", "info", "street", "postal_code", "city", "contact_person", "email", "phone", "website_url", "internal_notes"} {
		form := formValues("name", "Zeichen Sponsortest")
		form.Set(field, "https://a\x00b")
		answer := s.orgaClient.postHTMX(t, "/management/sponsors", form)
		s.check(t, "Sponsor: NUL in "+field+" → Feldfehler", "200|1", answer.code()+"|"+has(answer.Body, "field__error"))
	}
	answer := s.orgaClient.postHTMX(t, "/management/sponsor-levels", formValues("name", "Stufe\x00", "position", "1"))
	s.check(t, "Stufe: NUL im Namen → Feldfehler", "200|1", answer.code()+"|"+has(answer.Body, "field__error"))
	s.check(t, "… nichts angelegt", "0", s.queryText(t, "SELECT count(*) FROM sponsors WHERE name LIKE 'Zeichen Sponsortest%'"))
}

// lineRange liefert die Zeilen ab der ersten mit startText bis einschließlich der
// nächsten folgenden Zeile mit endText (wie sed -n "/start/,/ende/p"); danach
// beginnt ein neuer Bereich bei der nächsten Zeile mit startText.
func lineRange(text, startText, endText string) string {
	var selectedLines []string
	isInside := false
	for _, line := range strings.Split(text, "\n") {
		switch {
		case isInside:
			selectedLines = append(selectedLines, line)
			isInside = !strings.Contains(line, endText)
		case strings.Contains(line, startText):
			selectedLines = append(selectedLines, line)
			isInside = true
		}
	}
	return strings.Join(selectedLines, "\n")
}
