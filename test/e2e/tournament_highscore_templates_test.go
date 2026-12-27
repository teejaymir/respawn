//go:build e2e

package e2e

import (
	"net/http"
	"testing"
)

// testHighscoreTemplates prüft die Grundlagen des Modus Highscore: Vorlagen nach
// Punkten und Zeit, Feldfehler, die Einreichzeit beim Anlegen im Event und den
// Start ohne Spiele. Merkt sich Zeit-Vorlage und Event „Highscoreparty“ für B5.
func (s *suite) testHighscoreTemplates(t *testing.T) {
	anonymous, orga := s.anonymous, s.orgaClient
	state := &s.tournament

	// ---------- Vorlagen nach Punkten und nach Zeit ----------
	page := orga.get(t, tournamentTemplatesURL+"/new").Body
	s.check(t, "HS: Formular mit Modus Highscore, Wertung, Dauer; CSS blendet ein", "1|1|1|1",
		has(page, `value="highscore"`)+"|"+has(page, `name="score_kind" value="time"`)+"|"+has(page, `name="submission_minutes"`)+"|"+
			has(anonymous.get(t, "/static/css/pages/tournaments.css").Body, `value="highscore"]:checked) .tournament-template-form__highscore`))
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=Hochpunkt Jagd&"+formatTemplateRules+"&format=highscore&score_kind=points&submission_minutes=90&group_size=4&advancing_per_group=2&swiss_round_count=0&playoff_team_count=0"))
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=Zeitjagd Regression&"+formatTemplateRules+"&format=highscore&score_kind=time&submission_minutes=120"))
	// highscoreSettings liest Modus, Wertung und Einreichzeit einer Vorlage per Name
	highscoreSettings := func(name string) string {
		return s.queryText(t, "SELECT format||'|'||score_kind||'|'||submission_minutes FROM tournament_template_versions WHERE name=$1", name)
	}
	s.check(t, "HS: Vorlagen Punkte und Zeit (SQL)", "highscore|points|90|highscore|time|120",
		highscoreSettings("Hochpunkt Jagd")+"|"+highscoreSettings("Zeitjagd Regression"))
	s.check(t, "HS: andere Modi behalten Standardwerte (SQL)", "points|60",
		s.queryText(t, "SELECT score_kind||'|'||submission_minutes FROM tournament_template_versions WHERE name='ModusGR'"))

	// ---------- Feldfehler ----------
	result := orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=HSFehler&"+formatTemplateRules+"&format=highscore&score_kind=points&submission_minutes=4321"))
	s.check(t, "HS: Dauer 4321 → Feldfehler (HTMX 200)", "1|1", has(result.Body, "zwischen 5 und 4320 Minuten")+"|"+result.hasStatus(http.StatusOK))
	result = orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=HSFehler&"+formatTemplateRules+"&format=highscore&score_kind=quatsch&submission_minutes=60"))
	s.check(t, "HS: Wertung quatsch → Feldfehler (HTMX 200)", "1|1", has(result.Body, "Bitte die Wertung wählen")+"|"+result.hasStatus(http.StatusOK))
	s.check(t, "HS: Fehler ohne HTMX 422, nichts angelegt", "422|0",
		orga.post(t, tournamentTemplatesURL, curlForm(t, "name=HSFehler&"+formatTemplateRules+"&format=highscore&submission_minutes=60")).code()+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_template_versions WHERE name='HSFehler'"))
	timeTemplateID := s.queryText(t, "SELECT template_id FROM tournament_template_versions WHERE name='Zeitjagd Regression'") // $HST
	requireID(t, "HST", timeTemplateID)
	state.highscoreTimeVersionID = s.queryText(t, "SELECT id FROM tournament_template_versions WHERE name='Zeitjagd Regression'")
	requireID(t, "HSV", state.highscoreTimeVersionID)
	page = orga.get(t, tournamentTemplatesURL+"/"+timeTemplateID).Body
	s.check(t, "HS: Vorlagenseite nennt Modus und Wertung", "1|1",
		has(page, "<dd>Highscore <span")+"|"+has(page, "Highscore nach Zeit (kürzer ist besser), 120 Minuten Einreichzeit, bester bestätigter Wert zählt."))
	orga.saveTemplate(t, tournamentTemplatesURL+"/"+timeTemplateID,
		curlForm(t, "name=Zeitjagd Regression&"+formatTemplateRules+"&format=highscore&score_kind=time&submission_minutes=120&group_size=7"))
	s.check(t, "HS: Speichern ohne Änderung → keine neue Version", "1",
		s.queryText(t, "SELECT count(*) FROM tournament_template_versions WHERE template_id=$1", timeTemplateID))

	// ---------- Turnier im Event: Einreichzeit muss ins Event passen ----------
	state.highscoreEventID = s.createEvent(t, "Highscoreparty", "max_participants=50&min_age=0&max_tournament_tokens=20")
	requireID(t, "TEVHS", state.highscoreEventID)
	highscoreEventID := state.highscoreEventID
	highscoreTournamentsURL := managementTournamentsURL(highscoreEventID) // $TBHS
	lateForm := tournamentForm(t, state.highscoreTimeVersionID, "Zeitjagd Spaet", "2030-08-12T13:00", "8", "0")
	result = orga.postHTMX(t, highscoreTournamentsURL, lateForm)
	s.check(t, "HS: Ende nach Event-Ende → Feldfehler am Start (HTMX 200), nichts angelegt", "1|1|0",
		has(result.Body, "Das Einreichen würde erst nach dem Ende des Events enden")+"|"+result.hasStatus(http.StatusOK)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournaments WHERE name='Zeitjagd Spaet'"))
	s.check(t, "HS: … ohne HTMX 422", "422", orga.post(t, highscoreTournamentsURL, lateForm).code())
	highscoreCupID := trailingNumber(orga.postHTMX(t, highscoreTournamentsURL,
		tournamentForm(t, state.highscoreTimeVersionID, "Zeitjagd Cup", "2030-08-11T12:00", "8", "0")).header("HX-Redirect")) // $THS
	requireID(t, "THS", highscoreCupID)

	// ---------- Start mit zwei Teams: keine Spiele, Ende = Start + Einreichzeit ----------
	firstTwoUserIDs := s.listIDs(t, "SELECT id FROM users ORDER BY id LIMIT 2") // $HSU
	if len(firstTwoUserIDs) != 2 {
		t.Fatalf("setup kaputt: HSU=%v", firstTwoUserIDs)
	}
	for _, userID := range firstTwoUserIDs {
		s.addAttendee(t, highscoreEventID, userID, "paid")
		requireID(t, "HSTEAM", s.addSoloTeam(t, highscoreCupID, highscoreEventID, userID, "0"))
	}
	highscoreCupURL := highscoreTournamentsURL + "/" + highscoreCupID
	s.check(t, "HS: Start → Seite", "/management/events/"+highscoreEventID+"/tournaments/"+highscoreCupID,
		orga.postHTMX(t, highscoreCupURL+"/start", nil).header("HX-Redirect"))
	s.check(t, "HS: läuft, Ende = Start + 120 min, keine Spiele, Zeitfenster 1 (SQL)", "running|true|0|1",
		s.queryText(t, "SELECT status||'|'||(submissions_end_at = starts_at + interval '120 minutes') FROM tournaments WHERE id=$1", highscoreCupID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1", highscoreCupID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_time_slots WHERE tournament_id=$1 AND time_slot=1 AND starts_at=(SELECT starts_at FROM tournaments WHERE id=$1)", highscoreCupID))
	s.check(t, "HS: Admin- und öffentliche Seite laufen (200, leere Bestenliste)", "200|200|1",
		orga.get(t, highscoreCupURL).code()+"|"+orga.get(t, publicTournamentsURL(highscoreEventID)+"/"+highscoreCupID).code()+"|"+
			has(orga.get(t, highscoreCupURL).Body, "Noch kein bestätigter Wert."))
}
