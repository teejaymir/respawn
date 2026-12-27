//go:build e2e

package e2e

import (
	"net/http"
	"strings"
	"testing"
)

// formatTemplateRules sind Regeln, Teamgröße und Rundenzeit der Modus-Vorlagen ($MRULES).
const formatTemplateRules = "rules=fair&team_size=1&round_minutes=30"

// testTournamentFormatTemplates prüft Modus und Parameter der Vorlagen: das
// Formular mit vier Modi, Standardwerte für nicht genutzte Felder, Feldfehler,
// die Beschreibung je Modus, Versionen beim Bearbeiten und ein Gruppenturnier,
// das ohne Teams nicht startet. Merkt sich die Vorlage „ModusDE“ für B5.
func (s *suite) testTournamentFormatTemplates(t *testing.T) {
	anonymous, orga := s.anonymous, s.orgaClient
	state := &s.tournament
	tournamentsURL := managementTournamentsURL(state.eventID)
	// formatForm baut das Vorlagenformular mit Namen, den Regeln und weiteren Feldern
	formatForm := func(name, fields string) string { return "name=" + name + "&" + formatTemplateRules + "&" + fields }
	// formatSettings liest Modus und alle Parameter einer Vorlage per Name
	formatSettings := func(name string) string {
		return s.queryText(t, "SELECT format||'|'||allows_draws||'|'||group_size||'|'||advancing_per_group||'|'||swiss_round_count||'|'||playoff_team_count FROM tournament_template_versions WHERE name=$1", name)
	}

	// ---------- Formular und Standardwerte je Modus ----------
	page := orga.get(t, tournamentTemplatesURL+"/new").Body
	s.check(t, "Modi: Formular zeigt vier Modi, Single Elimination vorgewählt", "1|1|1|1|1", strings.Join([]string{
		has(page, `value="single_elimination" required checked`), has(page, `value="double_elimination"`), has(page, `value="swiss"`),
		has(page, `value="groups"`), has(page, `name="allows_draws"`)}, "|"))
	s.check(t, "Modi: CSS blendet Felder per :has() ein", "1",
		has(anonymous.get(t, "/static/css/pages/tournaments.css").Body, `value="groups"]:checked) .tournament-template-form__groups`))
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, formatForm("ModusSE", "format=single_elimination&allows_draws=1&group_size=6&advancing_per_group=3&swiss_round_count=4&playoff_team_count=8")))
	s.check(t, "Modi: Single Elimination setzt übrige Werte auf Standard (SQL)", "single_elimination|false|4|2|0|0", formatSettings("ModusSE"))
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, formatForm("ModusDE", "format=double_elimination&allows_draws=1&group_size=4&advancing_per_group=2&swiss_round_count=0&playoff_team_count=0")))
	s.check(t, "Modi: Double Elimination (SQL, ohne Unentschieden)", "double_elimination|false",
		s.queryText(t, "SELECT format||'|'||allows_draws FROM tournament_template_versions WHERE name='ModusDE'"))
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, formatForm("ModusSW", "format=swiss&allows_draws=1&group_size=7&advancing_per_group=2&swiss_round_count=3&playoff_team_count=8")))
	s.check(t, "Modi: Schweizer System (SQL, Gruppenwerte Standard)", "swiss|true|4|2|3|8", formatSettings("ModusSW"))
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, formatForm("ModusGR", "format=groups&allows_draws=1&group_size=4&advancing_per_group=2&swiss_round_count=5&playoff_team_count=16")))
	s.check(t, "Modi: Gruppenmodus (SQL, Schweizer Werte Standard)", "groups|true|4|2|0|0", formatSettings("ModusGR"))
	singleEliminationTemplateID := s.queryText(t, "SELECT template_id FROM tournament_template_versions WHERE name='ModusSE'") // $MSE
	requireID(t, "MSE", singleEliminationTemplateID)
	state.doubleEliminationTemplateID = s.queryText(t, "SELECT template_id FROM tournament_template_versions WHERE name='ModusDE'")
	requireID(t, "MDE", state.doubleEliminationTemplateID)
	swissTemplateID := s.queryText(t, "SELECT template_id FROM tournament_template_versions WHERE name='ModusSW'") // $MSW
	requireID(t, "MSW", swissTemplateID)
	groupsTemplateID := s.queryText(t, "SELECT template_id FROM tournament_template_versions WHERE name='ModusGR'") // $MGR
	requireID(t, "MGR", groupsTemplateID)

	// ---------- Feldfehler ----------
	result := orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, formatForm("ModusF1", "format=groups&group_size=9&advancing_per_group=2&swiss_round_count=0&playoff_team_count=0")))
	s.check(t, "Modi: Gruppe 9 → Feldfehler (HTMX 200)", "1|1", has(result.Body, "3 bis 8 Teams")+"|"+result.hasStatus(http.StatusOK))
	s.check(t, "Modi: 4 von 4 weiter → Feldfehler", "1",
		has(orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, formatForm("ModusF1", "format=groups&group_size=4&advancing_per_group=4&swiss_round_count=0&playoff_team_count=0"))).Body, "weniger als die Gruppe Teams hat"))
	s.check(t, "Modi: K.-o. mit 1 Team → Feldfehler", "1",
		has(orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, formatForm("ModusF1", "format=swiss&group_size=4&advancing_per_group=2&swiss_round_count=0&playoff_team_count=1"))).Body, "2 bis 64 Teams"))
	s.check(t, "Modi: unbekannter Modus → Feldfehler", "1",
		has(orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, formatForm("ModusF1", "format=quatsch"))).Body, "Bitte einen Modus wählen"))
	s.check(t, "Modi: Fehler ohne HTMX 422, nichts angelegt", "422|0",
		orga.post(t, tournamentTemplatesURL, curlForm(t, formatForm("ModusF1", "format=groups&group_size=9&advancing_per_group=2"))).code()+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_template_versions WHERE name='ModusF1'"))

	// ---------- Beschreibung je Modus ----------
	page = orga.get(t, tournamentTemplatesURL+"/"+singleEliminationTemplateID).Body
	s.check(t, "Modi: Seite Single Elimination", "1|1", has(page, "Single Elimination (K.-o.)")+"|"+has(page, "Wer verliert, scheidet aus."))
	page = orga.get(t, tournamentTemplatesURL+"/"+state.doubleEliminationTemplateID).Body
	s.check(t, "Modi: Seite Double Elimination", "1|0", has(page, "Großes Finale mit Rückspiel")+"|"+has(page, "Unentschieden erlaubt"))
	page = orga.get(t, tournamentTemplatesURL+"/"+swissTemplateID).Body
	s.check(t, "Modi: Seite Schweizer System", "1|1", has(page, "3 Runden, danach Top 8 im K.-o.")+"|"+has(page, "Unentschieden erlaubt"))
	s.check(t, "Modi: Seite Gruppenmodus", "1",
		has(orga.get(t, tournamentTemplatesURL+"/"+groupsTemplateID).Body, "Gruppen à 4, die besten 2 kommen weiter, danach K.-o. Spiel um Platz 3 gleichzeitig mit dem Finale. Unentschieden erlaubt."))

	// ---------- Bearbeiten: Werte vorbelegt, Versionen ----------
	swissTemplateURL := tournamentTemplatesURL + "/" + swissTemplateID
	page = orga.get(t, swissTemplateURL+"/edit").Body
	s.check(t, "Modi: Bearbeiten belegt Werte der Version vor", "1|1|1|1", strings.Join([]string{
		has(page, `value="swiss" required checked`), has(page, `name="allows_draws" value="1" checked`),
		has(page, `name="swiss_round_count" type="number" min="0" max="10" value="3"`),
		has(page, `name="playoff_team_count" type="number" min="0" max="64" value="8"`)}, "|"))
	orga.saveTemplate(t, swissTemplateURL, curlForm(t, formatForm("ModusSW", "format=swiss&allows_draws=1&group_size=5&advancing_per_group=3&swiss_round_count=3&playoff_team_count=8")))
	s.check(t, "Modi: Speichern ohne Änderung (nur versteckte Werte) → keine neue Version", "1",
		s.queryText(t, "SELECT count(*) FROM tournament_template_versions WHERE template_id=$1", swissTemplateID))
	orga.saveTemplate(t, swissTemplateURL, curlForm(t, formatForm("ModusSW", "format=swiss&swiss_round_count=0&playoff_team_count=0")))
	s.check(t, "Modi: Änderung → Version 2, nur Endtabelle", "2|1",
		s.queryText(t, "SELECT count(*) FROM tournament_template_versions WHERE template_id=$1", swissTemplateID)+"|"+
			has(orga.get(t, swissTemplateURL).Body, "Runden automatisch (⌈log₂ Teams⌉), nur Endtabelle."))

	// ---------- Gruppenturnier im Event ----------
	groupsVersionID := s.queryText(t, "SELECT id FROM tournament_template_versions WHERE template_id=$1", groupsTemplateID) // $MGRV
	requireID(t, "MGRV", groupsVersionID)
	s.check(t, "Modi: Turnierformular nennt Modus", "1", has(orga.get(t, tournamentsURL+"/new").Body, "ModusGR (Version 1, Gruppenmodus,"))
	orga.postHTMX(t, tournamentsURL, tournamentForm(t, groupsVersionID, "ModusTurnier", "2030-08-11T12:00", "8", "0"))
	groupsTournamentID := s.queryText(t, "SELECT id FROM tournaments WHERE name='ModusTurnier'") // $MT
	requireID(t, "MT", groupsTournamentID)
	groupsTournamentURL := tournamentsURL + "/" + groupsTournamentID
	s.check(t, "Modi: Admin-Turnierseite und Event-Karte zeigen Modus", "1|1",
		has(orga.get(t, groupsTournamentURL).Body, "<dt>Modus</dt><dd>Gruppenmodus</dd>")+"|"+
			has(orga.get(t, "/management/events/"+state.eventID).Body, "1 Spieler · Gruppenmodus"))
	result = orga.postHTMX(t, groupsTournamentURL+"/start", nil)
	s.check(t, "Modi: Gruppenturnier ohne Teams starten → 409", "1|1|registration",
		has(result.Body, "mindestens 2 vollständige Teams")+"|"+result.hasStatus(http.StatusConflict)+"|"+
			s.queryText(t, "SELECT status FROM tournaments WHERE id=$1", groupsTournamentID))
	orga.deleteHTMX(t, groupsTournamentURL)
	s.check(t, "Modi: Gruppenturnier wieder löschen", "0", s.queryText(t, "SELECT count(*) FROM tournaments WHERE id=$1", groupsTournamentID))
}
