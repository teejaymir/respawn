//go:build e2e

// Regeln eines Turniers: Nur die Seiten, die sie zeigen, bekommen sie (Aufruf in testTournaments).

package e2e

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/tournaments"
)

// testTournamentRules prüft mit dem Dump der Template-Daten, dass die Regeln, die bis zu 100 KB lang sind, nur dort geladen
// werden, wo sie stehen: auf der Turnierseite die der Version des Turniers, auf den Seiten der Vorlage die der gezeigten Version.
// Listen, Event-Seite, „Meine LAN“ und der Bereich „Teilnahme“ kommen ohne sie aus.
func (s *suite) testTournamentRules(t *testing.T) {
	const usedMark, newestMark = "REGELMARKEEINS", "REGELMARKEZWEI"
	orga := s.orgaClient

	// 1. Eine Vorlage mit zwei Versionen, das Turnier nutzt die ältere; ein Spieler ist eingetragen
	eventID := s.createEvent(t, "Regelparty", "max_participants=50&min_age=0&max_tournament_tokens=20")
	requireID(t, "Regelparty", eventID)
	templateURL := orga.postHTMX(t, tournamentTemplatesURL, templateRulesForm("Regelvorlage", usedMark+" **fair**")).header("HX-Redirect")
	tournamentID := s.createTournament(t, eventID, s.templateVersionID(t, "Regelvorlage"), "Regel Cup", "2030-08-11T12:00", "8", "0")
	orga.saveTemplate(t, templateURL, templateRulesForm("Regelvorlage", newestMark+" **neu**"))
	s.registerPlayer(t, "Regelspieler", "regelspieler@example.org")
	player := s.loginPlayer(t, "regelspieler@example.org")
	s.addAttendee(t, eventID, s.queryText(t, "SELECT id FROM users WHERE email = 'regelspieler@example.org'"), "paid")
	tournamentURL := publicTournamentsURL(eventID) + "/" + tournamentID
	managementURL := managementTournamentsURL(eventID) + "/" + tournamentID
	onDumpApp, dumpLog := s.startDumpApp(t)

	// 2. Der Bereich „Teilnahme“, den eine Anmeldung neu liefert
	registration := onDumpApp(player).postHTMX(t, tournamentURL+"/registration", nil)
	s.check(t, "Regeln: Teilnahme nach dem Anmelden hat Turnier und keine Regeln", "200|1|0|0",
		registration.code()+"|"+has(registration.Body, "Regel Cup")+"|"+has(registration.Body, usedMark)+"|"+has(registration.Body, newestMark))

	// 3. Seiten ohne Regeln: Der Dump nennt Turnier oder Vorlage, aber keine Regeln
	for _, page := range []struct {
		name, path, content string
		viewer              *client
	}{
		{"Event-Seite", "/events/" + eventID, "Regel Cup", player},
		{"Meine LAN", "/dashboard", "Regel Cup", player},
		{"Event in der Verwaltung", "/management/events/" + eventID, "Regel Cup", orga},
		{"Turnier in der Verwaltung", managementURL, "Regel Cup", orga},
		{"Turnierformular", managementURL + "/edit", "Regelvorlage", orga},
		{"Neues Turnier", managementTournamentsURL(eventID) + "/new", "Regelvorlage", orga},
		{"Liste der Vorlagen", tournamentTemplatesURL, "Regelvorlage", orga},
	} {
		dump := onDumpApp(page.viewer).get(t, page.path)
		s.check(t, "Regeln: "+page.name+" bekommt keine", "200|1|0|0",
			dump.code()+"|"+has(dump.Body, page.content)+"|"+has(dump.Body, usedMark)+"|"+has(dump.Body, newestMark))
	}

	// 4. Seiten mit Regeln: jeweils die der gezeigten Version
	for _, page := range []struct {
		name, path, used, newest string
		viewer                   *client
	}{
		{"Turnierseite (Version des Turniers)", tournamentURL, "1", "0", s.anonymous},
		{"Seite der Vorlage (neueste)", templateURL, "0", "1", orga},
		{"alte Version", templateURL + "/versions/1", "1", "0", orga},
		{"neueste Version", templateURL + "/versions/2", "0", "1", orga},
	} {
		body := page.viewer.get(t, page.path).Body
		s.check(t, "Regeln: "+page.name, page.used+"|"+page.newest,
			has(body, "<p>"+usedMark+" <strong>fair</strong></p>")+"|"+has(body, "<p>"+newestMark+" <strong>neu</strong></p>"))
	}
	s.check(t, "Regeln: Formular der Vorlage zeigt die neuesten", "1", has(orga.get(t, templateURL+"/edit").Body, newestMark+" **neu**"))
	s.check(t, "Regeln: Turnierseite nach einem Fehler (422)", "422|1",
		func() string {
			answer := player.post(t, tournamentURL+"/teams", url.Values{"name": {""}})
			return answer.code() + "|" + has(answer.Body, usedMark)
		}())

	// 5. Ein Theme erreicht die Regeln auf der Turnierseite weiter (.Tournament.Version.RulesHTML), die Seite der Vorlage
	//    lädt nur die neuesten, nicht die der Turniere in ihrer Liste
	publicDump, templateDump := onDumpApp(s.anonymous).get(t, tournamentURL).Body, onDumpApp(orga).get(t, templateURL).Body
	s.check(t, "Regeln: Dump der Turnierseite", "1|1", has(publicDump, "RulesHTML")+"|"+has(publicDump, usedMark))
	s.check(t, "Regeln: Dump der Seite der Vorlage", "1|0|1", has(templateDump, "Regel Cup")+"|"+has(templateDump, usedMark)+"|"+has(templateDump, newestMark))
	for _, logLine := range strings.Split(dumpLog.String(), "\n") {
		if strings.Contains(logLine, "level=ERROR") {
			t.Errorf("dump-app: %s", logLine)
		}
	}

	s.testRulesOfReadTournament(t, tournamentID, usedMark)
	s.exec(t, "DELETE FROM events WHERE id = $1", eventID)
	orga.deleteHTMX(t, templateURL)
}

// testRulesOfReadTournament wechselt die Vorlage des Turniers, nachdem die Seite es gelesen hat und bevor sie die Regeln liest: Name,
// Version und Regeln bleiben die gelesenen. Ist die Vorlage danach auch gelöscht, gibt es das Turnier in diesem Stand nicht mehr.
func (s *suite) testRulesOfReadTournament(t *testing.T, tournamentID, usedMark string) {
	service, ctx := tournaments.NewService(s.db, s.appLogger), context.Background()
	numericID, err := strconv.ParseInt(tournamentID, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	doomedID := s.queryText(t, "INSERT INTO tournament_templates DEFAULT VALUES RETURNING id")
	doomedVersionID := s.queryText(t, `INSERT INTO tournament_template_versions (template_id, version, name, rules, team_size, round_minutes)
		VALUES ($1, 1, 'Andere Vorlage', 'andere', 1, 30) RETURNING id`, doomedID)
	usedVersionID := s.queryText(t, "SELECT template_version_id FROM tournaments WHERE id = $1", tournamentID)
	const switchVersion = "UPDATE tournaments SET template_version_id = $2 WHERE id = $1"
	readTournament := func() tournaments.Tournament {
		tournament, err := service.GetTournament(ctx, numericID)
		if err != nil {
			t.Fatalf("turnier lesen: %v", err)
		}
		return tournament
	}

	beforeSwitch := readTournament()
	s.exec(t, switchVersion, tournamentID, doomedVersionID)
	version, err := service.GetTournamentRules(ctx, beforeSwitch)
	s.check(t, "Regeln, während die Vorlage wechselt: weiter Name und Regeln des gelesenen Stands", "ok|Regelvorlage|"+usedMark+" **fair**",
		outcomeOf(err)+"|"+version.Name+"|"+version.Rules)

	beforeDeletion := readTournament()
	s.exec(t, switchVersion, tournamentID, usedVersionID)
	s.exec(t, "DELETE FROM tournament_templates WHERE id = $1", doomedID)
	_, err = service.GetTournamentRules(ctx, beforeDeletion)
	s.check(t, "Regeln, während die Vorlage gewechselt und gelöscht wird: Turnier gibt es so nicht mehr", tournaments.ErrTournamentNotFound.Error(), outcomeOf(err))
}
