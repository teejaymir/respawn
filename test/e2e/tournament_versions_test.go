//go:build e2e

// Vorlagenversionen, während sich Turnier, Vorlage oder Event ändern (Aufruf in testLocksTournaments).

package e2e

import (
	"context"
	"strconv"
	"testing"
	"time"

	"respawn/internal/tournaments"
)

// testTournamentVersions prüft das Wechseln der Version und gelöschte Vorlagen und Events.
func (s *suite) testTournamentVersions(t *testing.T) {
	s.testVersionUpgrade(t)
	s.testVersionDeletion(t)
	s.testDeletedReferences(t)
	s.testSimultaneousTemplateSaves(t)
}

// testSimultaneousTemplateSaves speichert dieselbe Vorlage zweimal gleichzeitig mit demselben Stand: Der zweite wartet auf den ersten und
// muss danach vergleichen. Verglichen vor der Tabellensperre fänden beide ihren Stand aktuell.
func (s *suite) testSimultaneousTemplateSaves(t *testing.T) {
	service := tournaments.NewService(s.db, s.appLogger)
	teamSize, roundMinutes := 1, 30
	input := func(rules string) tournaments.TemplateInput {
		return tournaments.TemplateInput{Name: "Sperre Vorlage", Rules: rules, TeamSize: &teamSize, RoundMinutes: &roundMinutes, Format: "single_elimination"}
	}
	templateID, err := service.CreateTemplate(context.Background(), input("Anfang"), 0)
	if err != nil {
		t.Fatalf("vorlage anlegen: %v", err)
	}
	loaded, err := service.GetTemplate(context.Background(), templateID)
	if err != nil {
		t.Fatalf("vorlage laden: %v", err)
	}
	save := func(rules string) lockSide {
		return lockSide{"Vorlage speichern: " + rules, func(ctx context.Context) string {
			_, err := service.SaveTemplateVersion(ctx, templateID, loaded.Latest.CreatedAt, input(rules), 0)
			return outcomeOf(err)
		}}
	}
	// Der erste hält die Tabelle und wartet für seine neue Version auf die Zeile der Vorlage, der zweite wartet auf die Tabelle
	first, second := s.crossLocks(t, heldRow{"SELECT 1 FROM tournament_templates WHERE id = $1 FOR UPDATE", []any{templateID}}, save("Eins"), save("Zwei"))
	s.check(t, "Vorlage zweimal gleichzeitig gespeichert: einer angenommen, der andere veraltet", "ok|"+tournaments.ErrTemplateChanged.Error()+"|1 Anfang, 2 Eins",
		first+"|"+second+"|"+s.queryText(t, "SELECT string_agg(version || ' ' || rules, ', ' ORDER BY version) FROM tournament_template_versions WHERE template_id = $1", templateID))
	s.exec(t, "DELETE FROM tournament_templates WHERE id = $1", templateID)
}

// upgradeSide klickt auf der Turnierseite „Auf Version N aktualisieren“.
func (s *suite) upgradeSide(t *testing.T, eventID, tournamentID int64) lockSide {
	address := managementTournamentsURL(strconv.FormatInt(eventID, 10)) + "/" + strconv.FormatInt(tournamentID, 10) + "/upgrade"
	return lockSide{"Version aktualisieren", func(context.Context) string { return s.adminClient.postHTMX(t, address, nil).bodyAndCode() }}
}

// versionState liefert Version, Name und Höchstzahl der Teams eines Turniers und wie oft das Protokoll den Wechsel nennt.
func (s *suite) versionState(t *testing.T, tournamentID int64) string {
	t.Helper()
	return s.queryText(t, `SELECT v.version || '|' || t.name || '|' || t.max_teams || '|' ||
		(SELECT string_agg(action, ',') FROM tournament_log_entries WHERE tournament_id = t.id)
		FROM tournaments t JOIN tournament_template_versions v ON v.id = t.template_version_id WHERE t.id = $1`, tournamentID)
}

// testVersionUpgrade aktualisiert die Version, während jemand anderes das Turnier ändert.
func (s *suite) testVersionUpgrade(t *testing.T) {
	eventID := s.lockEvent(t, "Versionen", "paid")

	// Ein geänderter Name und eine geänderte Höchstzahl bleiben
	tournamentID := s.lockTournament(t, eventID, "Version Alt", 1)
	s.newerVersion(t, tournamentID)
	result := s.duringChange(t, "UPDATE tournaments SET name = 'Version Neu', max_teams = 12 WHERE id = $1", tournamentID, s.upgradeSide(t, eventID, tournamentID))
	s.check(t, "Version aktualisieren, während jemand das Turnier umbenennt: nur die Version ändert sich", " 200|2|Version Neu|12|version_upgraded",
		result+"|"+s.versionState(t, tournamentID))

	// Zwei Klicks gleichzeitig: Der zweite findet keine neuere Version mehr
	tournamentID = s.lockTournament(t, eventID, "Version Doppelt", 1)
	s.newerVersion(t, tournamentID)
	first, second := s.crossLocks(t, heldTournament(tournamentID), s.upgradeSide(t, eventID, tournamentID), s.upgradeSide(t, eventID, tournamentID))
	s.check(t, "Zweimal gleichzeitig aktualisieren: der zweite Klick bekommt 409", " 200|1|2|Version Doppelt|16|version_upgraded",
		first+"|"+has(second, " 409")+"|"+s.versionState(t, tournamentID))

	// Andere Teamgröße mit Anmeldungen, zu lange Einreichungen: weiter abgelehnt
	player := s.lockUser(t, "VersionSpieler")
	tournamentID = s.lockTournament(t, eventID, "Version Teamgröße", 1)
	s.lockTeam(t, tournamentID, "", player)
	s.exec(t, "UPDATE tournament_template_versions SET team_size = 2 WHERE id = $1", s.newerVersion(t, tournamentID))
	s.check(t, "Turnierseite: neuere Version mit ihrer anderen Teamgröße", "1", has(s.adminClient.get(t,
		managementTournamentsURL(strconv.FormatInt(eventID, 10))+"/"+strconv.FormatInt(tournamentID, 10)).Body, "neuere Version (2, 2er-Teams)."))
	s.check(t, "Version mit anderer Teamgröße: abgelehnt", "1", has(s.upgradeSide(t, eventID, tournamentID).run(context.Background()), "anderer Teamgröße"))
	tournamentID = s.lockTournament(t, eventID, "Version Highscore", 1)
	s.exec(t, "UPDATE tournament_template_versions SET format = 'highscore', score_kind = 'points', submission_minutes = 4320 WHERE id = $1", s.newerVersion(t, tournamentID))
	s.check(t, "Version mit Einreichungen über das Event hinaus: abgelehnt", "409",
		s.adminClient.postHTMX(t, managementTournamentsURL(strconv.FormatInt(eventID, 10))+"/"+strconv.FormatInt(tournamentID, 10)+"/upgrade", nil).code())
	s.exec(t, "UPDATE tournaments SET status = 'running' WHERE id = $1", tournamentID)
	s.check(t, "Version im laufenden Turnier: abgelehnt", "1", has(s.upgradeSide(t, eventID, tournamentID).run(context.Background()), " 409"))
	s.exec(t, "DELETE FROM events WHERE id = $1", eventID)
	s.exec(t, "DELETE FROM users WHERE id = $1", player)
}

// testVersionDeletion löscht eine Vorlage, während ein Turnier auf ihre neue Version wechselt: Das Löschen hielt die
// Versionen und wartete auf das Turnier, das Wechseln umgekehrt.
func (s *suite) testVersionDeletion(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	eventID := s.lockEvent(t, "Vorlage weg", "paid")
	tournamentID := s.lockTournament(t, eventID, "Vorlage weg", 1)
	versionID := s.newerVersion(t, tournamentID)
	templateID := s.lockID(t, "SELECT template_id FROM tournament_template_versions WHERE id = $1", versionID)
	deadlocksBefore := s.countDeadlocks(t, ctx, observer, 0)

	tournamentRow := s.holdRow(t, ctx, heldTournament(tournamentID))
	upgradeDone := startSide(ctx, s.upgradeSide(t, eventID, tournamentID))
	upgradePID := waitBlockedBy(t, ctx, observer, tournamentRow.pid, upgradeDone)
	deleteDone := startSide(ctx, lockSide{"Vorlage löschen", func(ctx context.Context) string {
		return outcomeOf(tournaments.NewService(s.db, s.appLogger).DeleteTemplate(ctx, templateID))
	}})
	waitBlockedBy(t, ctx, observer, upgradePID, deleteDone)
	tournamentRow.release()
	s.check(t, "Vorlage löschen und Version wechseln: gewechselt, Vorlage in Benutzung, kein Deadlock", " 200|"+tournaments.ErrTemplateInUse.Error()+"|0",
		<-upgradeDone+"|"+<-deleteDone+"|"+strconv.FormatInt(s.countDeadlocks(t, ctx, observer, 0)-deadlocksBefore, 10))
	s.exec(t, "DELETE FROM events WHERE id = $1", eventID)
	s.check(t, "Vorlage ohne Turniere löschen, danach noch einmal", "ok|"+tournaments.ErrTemplateNotFound.Error(),
		outcomeOf(tournaments.NewService(s.db, s.appLogger).DeleteTemplate(ctx, templateID))+"|"+
			outcomeOf(tournaments.NewService(s.db, s.appLogger).DeleteTemplate(ctx, templateID)))
}

// testDeletedReferences speichert ein Turnier, während das Event oder die gewählte Vorlage gelöscht wird.
func (s *suite) testDeletedReferences(t *testing.T) {
	service := tournaments.NewService(s.db, s.appLogger)
	eventID := s.lockEvent(t, "Verweise", "paid")
	tournamentID := s.lockTournament(t, eventID, "Verweise", 1)
	// newVersion legt eine Vorlage ohne Turnier an
	newVersion := func(name string) (templateID, versionID int64) {
		templateID = s.lockID(t, "INSERT INTO tournament_templates DEFAULT VALUES RETURNING id")
		return templateID, s.lockID(t, `INSERT INTO tournament_template_versions (template_id, version, name, rules, team_size, round_minutes)
			VALUES ($1, 1, $2, '', 1, 30) RETURNING id`, templateID, name)
	}
	create := func(eventID int64, input tournaments.TournamentInput) lockSide {
		return lockSide{"Turnier anlegen", func(ctx context.Context) string {
			_, err := service.CreateTournament(ctx, eventID, input)
			return outcomeOf(err)
		}}
	}
	const deleteTemplate = "DELETE FROM tournament_templates WHERE id = $1"

	doomedEventID := s.lockEvent(t, "Verweise weg", "paid")
	s.check(t, "Turnier anlegen, während das Event gelöscht wird: das Event gibt es nicht", tournaments.ErrEventNotFound.Error(),
		s.duringDeletion(t, "DELETE FROM events WHERE id = $1", doomedEventID, create(doomedEventID, s.tournamentInput(t, tournamentID, 8))))

	templateID, versionID := newVersion("Verweis 1")
	input := s.tournamentInput(t, tournamentID, 8)
	input.TemplateVersionID = versionID
	s.check(t, "Turnier anlegen, während die Vorlage gelöscht wird: die Version gibt es nicht", tournaments.ErrTemplateVersionNotFound.Error(),
		s.duringDeletion(t, deleteTemplate, templateID, create(eventID, input)))

	templateID, input.TemplateVersionID = newVersion("Verweis 2")
	startsAt := input.StartsAt.Add(time.Hour)
	input.StartsAt = &startsAt
	s.check(t, "Turnier speichern, während die neue Vorlage gelöscht wird: die Version gibt es nicht", tournaments.ErrTemplateVersionNotFound.Error(),
		s.duringDeletion(t, deleteTemplate, templateID, lockSide{"Turnier speichern", func(ctx context.Context) string {
			return outcomeOf(service.UpdateTournament(ctx, tournamentID, input, 0))
		}}))
	s.exec(t, "DELETE FROM events WHERE id = $1", eventID)
}
