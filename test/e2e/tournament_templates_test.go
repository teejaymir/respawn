//go:build e2e

package e2e

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// saveTemplate speichert eine Vorlage wie der Browser, siehe saveLoaded; das Formular liegt unter …/edit, gesendet wird an die Vorlage.
func (c *client) saveTemplate(t *testing.T, templateURL string, form url.Values) response {
	t.Helper()
	return c.postHTMX(t, templateURL, withValues(form, "form_version", c.formVersion(t, templateURL+"/edit")))
}

// testStaleTemplateForm speichert dieselbe Vorlage aus zwei Tabs: Der zweite überschreibt die Version des ersten nicht, auch nicht nach
// einem Feldfehler.
func (s *suite) testStaleTemplateForm(t *testing.T, templateURL string) {
	loadedVersion := s.orgaClient.formVersion(t, templateURL+"/edit")
	form := func(rules string) url.Values {
		return withValues(templateRulesForm("CS2", rules), "form_version", loadedVersion)
	}
	latest := func() string {
		return s.queryText(t, "SELECT version||'|'||rules FROM tournament_template_versions WHERE name='CS2' ORDER BY version DESC LIMIT 1")
	}
	s.check(t, "Vorlage in Tab 1 gespeichert", templateURL+"|3|Tab 1", s.orgaClient.postHTMX(t, templateURL, form("Tab 1")).header("HX-Redirect")+"|"+latest())
	stale := s.orgaClient.postHTMX(t, templateURL, form("Tab 2"))
	s.check(t, "Tab 2 danach: 409 mit Hinweis, Version von Tab 1 bleibt", "409|1|3|Tab 1", stale.code()+"|"+has(stale.Body, "inzwischen geändert")+"|"+latest())
	faulty := s.orgaClient.postHTMX(t, templateURL, form(""))
	s.check(t, "Tab 2 mit Feldfehler: zeigt weiter den alten Stand", "1|true", has(faulty.Body, "Bitte die Regeln")+"|"+
		strconv.FormatBool(loadedVersion != "" && formVersionIn(faulty.Body) == loadedVersion))
	s.check(t, "Vorlage ohne Stand speichern: 409", "409|3|Tab 1", s.orgaClient.postHTMX(t, templateURL, templateRulesForm("CS2", "ohne Stand")).code()+"|"+latest())
	s.check(t, "Neue Vorlage: Formular ohne Stand", "", s.orgaClient.formVersion(t, tournamentTemplatesURL+"/new"))
}

// testTournamentTemplates prüft die Turniervorlagen: Rechte, Formularfehler,
// Anlegen, Liste und Seite, Versionen beim Bearbeiten, Vorschau und Löschen.
func (s *suite) testTournamentTemplates(t *testing.T) {
	gast, orga := s.gastClient, s.orgaClient
	templateForm := curlForm(t, "name=CS2&rules=%23%23 Regeln%0A%0A**fair** spielen&team_size=5&round_minutes=45&format=single_elimination") // $TPL

	// ---------- Rechte und Formularfehler ----------
	s.check(t, "Vorlagen: Orga", "200", orga.get(t, tournamentTemplatesURL).code())
	s.check(t, "Vorlagen: Teilnehmer verboten", "403", gast.get(t, tournamentTemplatesURL).code())
	s.check(t, "Vorlagen: Teilnehmer anlegen verboten", "403", gast.postHTMX(t, tournamentTemplatesURL, templateForm).code())
	s.check(t, "Verwaltungsmenü: Turniere", "1", has(orga.get(t, "/management/events").Body, `href="/management/tournament-templates"`))
	s.check(t, "Formular neu", "200", orga.get(t, tournamentTemplatesURL+"/new").code())
	result := orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=&rules=&team_size=0&round_minutes=601&format=single_elimination"))
	s.check(t, "Pflichtfelder/Grenzen (HTMX 200)", "1|1|1|1|1", strings.Join([]string{
		has(result.Body, "Bitte die Regeln"), has(result.Body, "zwischen 1 und 10"), has(result.Body, "zwischen 5 und 600"),
		has(result.Body, "has-error"), result.hasStatus(http.StatusOK)}, "|"))
	s.check(t, "Fehler ohne HTMX 422", "422",
		orga.post(t, tournamentTemplatesURL, curlForm(t, "name=X&rules=&team_size=abc&round_minutes=30&format=single_elimination")).code())
	s.check(t, "Rundenzeit zu kurz", "1",
		has(orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=X&rules=r&team_size=1&round_minutes=4&format=single_elimination")).Body, "zwischen 5 und 600"))
	s.checkTooComplexText(t, orga, tournamentTemplatesURL, "rules", curlForm(t, "name=Aufwendig&team_size=1&round_minutes=30&format=single_elimination"),
		"SELECT count(*) FROM tournament_template_versions WHERE name='Aufwendig'")

	// ---------- Anlegen, Liste, Seite ----------
	createRedirect := orga.postHTMX(t, tournamentTemplatesURL, templateForm).header("HX-Redirect")
	templateID := s.queryText(t, "SELECT template_id FROM tournament_template_versions WHERE name='CS2'") // $TID
	templateURL := tournamentTemplatesURL + "/" + templateID
	s.check(t, "anlegen → Seite", templateURL, createRedirect)
	s.check(t, "… Version 1 in der DB", "1|5|45",
		s.queryText(t, "SELECT version||'|'||team_size||'|'||round_minutes FROM tournament_template_versions WHERE template_id=$1", templateID))
	s.check(t, "doppelter Name (Groß/Klein)", "1",
		has(orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=cs2&rules=r&team_size=1&round_minutes=30&format=single_elimination")).Body, "gibt es schon"))
	page := orga.get(t, tournamentTemplatesURL).Body
	s.check(t, "Liste: Name, 5er-Teams, Rundenzeit", "1|1|1", has(page, ">CS2</a>")+"|"+has(page, "5er-Teams")+"|"+has(page, "45 Min."))
	page = orga.get(t, templateURL).Body
	s.check(t, "Seite: Regeln gerendert, Version 1", "1|1|1",
		has(page, "<strong>fair</strong>")+"|"+has(page, `versions/1">Version 1`)+"|"+has(page, "Single Elimination"))

	// ---------- Bearbeiten und Versionen ----------
	s.check(t, "Bearbeiten-Formular", "1", has(orga.get(t, templateURL+"/edit").Body, `value="CS2"`))
	s.check(t, "Vorschau", "1", has(orga.postHTMX(t, tournamentTemplatesURL+"/preview", formValues("rules", "**x**")).Body, "<strong>x</strong>"))
	s.check(t, "Vorschau: Teilnehmer verboten", "403", gast.postHTMX(t, tournamentTemplatesURL+"/preview", formValues("rules", "x")).code())
	changedForm := curlForm(t, "name=CS2&rules=neu&team_size=5&round_minutes=40&format=single_elimination")
	s.check(t, "bearbeiten → Seite", templateURL, orga.saveTemplate(t, templateURL, changedForm).header("HX-Redirect"))
	s.check(t, "… Version 2 (SQL)", "2|40|neu",
		s.queryText(t, "SELECT version||'|'||round_minutes||'|'||rules FROM tournament_template_versions WHERE template_id=$1 ORDER BY version DESC LIMIT 1", templateID))
	orga.saveTemplate(t, templateURL, changedForm)
	s.check(t, "gleiches Speichern → keine neue Version", "2", s.queryText(t, "SELECT count(*) FROM tournament_template_versions WHERE template_id=$1", templateID))
	s.check(t, "… Meldung Keine Änderung", "1", has(orga.get(t, templateURL).Body, "Keine Änderung"))
	page = orga.get(t, templateURL+"/versions/1").Body
	s.check(t, "Version 1 ansehen", "1|1|1", has(page, "Version 1")+"|"+has(page, "45 Minuten")+"|"+has(page, "ältere Fassung"))
	s.check(t, "Version 99 → 404", "404", orga.get(t, templateURL+"/versions/99").code())
	s.check(t, "unbekannte Vorlage → 404", "404", orga.get(t, tournamentTemplatesURL+"/999999").code())
	s.check(t, "Bearbeiten-Fehler (HTMX 200)", "1",
		has(orga.saveTemplate(t, templateURL, curlForm(t, "name=CS2&rules=&team_size=5&round_minutes=40&format=single_elimination")).Body, "Bitte die Regeln"))

	s.testStaleTemplateForm(t, templateURL)

	// ---------- Löschen ----------
	s.check(t, "Teilnehmer: löschen verboten", "403", gast.deleteHTMX(t, templateURL).code())
	s.check(t, "löschen ohne Turnier → Liste", "/management/tournament-templates", orga.deleteHTMX(t, templateURL+"?from=page").header("HX-Redirect"))
	s.check(t, "… weg", "0", s.queryText(t, "SELECT count(*) FROM tournament_templates WHERE id=$1", templateID))

	s.testTournamentTemplateImages(t)
}
