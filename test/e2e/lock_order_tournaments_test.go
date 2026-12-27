//go:build e2e

// Sperrfolgen der Turniere (Aufruf in testLockOrder): Captains, Einträge und Vorlagen gegen das Löschen
// von Konten und gegeneinander.

package e2e

import (
	"context"
	"strconv"
	"testing"

	"respawn/internal/tournaments"
)

// testLocksTournaments prüft die Sperrfolgen der Turniere.
func (s *suite) testLocksTournaments(t *testing.T) {
	s.testLocksCaptainDeletion(t)
	s.testLocksLateOrga(t)
	s.testLocksLateRefund(t)
	s.testLocksLateDraw(t)
	s.testLocksRunningTournaments(t)
	s.testLocksTournamentRow(t)
	s.testLocksLeavingAsCaptain(t)
	s.testLocksSwissDraw(t)
	s.testTournamentReset(t)
	s.testTournamentVersions(t)
	s.testTournamentDeletedAfterSaving(t)
}

// testLocksCaptainDeletion löscht ein Konto, während sein Team einen neuen Captain bekommt.
func (s *suite) testLocksCaptainDeletion(t *testing.T) {
	// prepareTeam legt ein Turnier mit einem Team aus Captain und Mitglied an
	prepareTeam := func(name string, captain, member int64) (tournamentID, teamID int64) {
		eventID := s.lockEvent(t, name, "paid", captain, member)
		tournamentID = s.lockTournament(t, eventID, name, 2)
		teamID = s.lockID(t, "INSERT INTO tournament_teams (tournament_id, name, captain_user_id, join_password) VALUES ($1, $2, $3, 'geheim') RETURNING id", tournamentID, name, captain)
		for _, userID := range []int64{captain, member} {
			s.exec(t, "INSERT INTO tournament_entries (tournament_id, team_id, event_id, user_id, tokens_paid) VALUES ($1, $2, $3, $4, 1)", tournamentID, teamID, eventID, userID)
		}
		return tournamentID, teamID
	}
	handOver := func(tournamentID, teamID, captain, member int64) lockSide {
		return lockSide{"Captain übergeben", func(ctx context.Context) string {
			return outcomeOf(tournaments.NewService(s.db, s.appLogger).HandOverCaptain(ctx, tournamentID, teamID, captain, member))
		}}
	}
	// Kein Team der Datenbank darf einen Captain haben, dessen Konto es nicht gibt
	teamsWithoutCaptain := func(tournamentID int64) string {
		return s.queryText(t, `SELECT count(*) FROM tournament_teams
			WHERE tournament_id = $1 AND NOT EXISTS (SELECT 1 FROM users WHERE id = captain_user_id)`, tournamentID)
	}

	// Der Captain selbst: Das Übergeben sperrt das Turnier und dann sein Konto (Protokoll)
	captain, member := s.lockUser(t, "SperrCaptain"), s.lockUser(t, "SperrMitglied")
	tournamentID, teamID := prepareTeam("Sperre Captain", captain, member)
	deleted, handedOver := s.crossLocks(t, s.heldRole(t, captain), s.deleteAccount(t, captain), handOver(tournamentID, teamID, captain, member))
	s.check(t, "Konto des Captains löschen und übergeben: gelöscht, Team aufgelöst", "/admin/users|"+tournaments.ErrTeamNotFound.Error(), deleted+"|"+handedOver)
	s.check(t, "… kein Team und keine Anmeldung bleiben", "0|0", s.queryText(t, `SELECT (SELECT count(*) FROM tournament_teams WHERE tournament_id = $1)
		|| '|' || (SELECT count(*) FROM tournament_entries WHERE tournament_id = $1)`, tournamentID))

	// Der neue Captain: Sein Konto wird gelöscht, während das Übergeben noch nicht gespeichert ist
	captain, member = s.lockUser(t, "SperrCaptain2"), s.lockUser(t, "SperrMitglied2")
	tournamentID, teamID = prepareTeam("Sperre Nachfolge", captain, member)
	handedOver, deleted = s.crossLocks(t, heldRow{"SELECT 1 FROM users WHERE id = $1 FOR UPDATE", []any{captain}},
		handOver(tournamentID, teamID, captain, member), s.deleteAccount(t, member))
	s.check(t, "Captain übergeben und Konto des neuen löschen enden beide", "ok|/admin/users", handedOver+"|"+deleted)
	s.check(t, "… kein Team hat einen gelöschten Captain", "0", teamsWithoutCaptain(tournamentID))

	// Wer schon Captain ist, bleibt es: Beides ändert nichts und wartet auf kein Konto, das gerade
	// gelöscht wird – es hielte sonst das Turnier, auf das das Löschen warten kann
	captain, member = s.lockUser(t, "SperrCaptain5"), s.lockUser(t, "SperrMitglied5")
	tournamentID, teamID = prepareTeam("Sperre Unverändert", captain, member)
	ctx, cancel := context.WithTimeout(context.Background(), lockUnchangedTimeout)
	defer cancel()
	captainRow := s.holdRow(t, ctx, heldRow{"SELECT 1 FROM users WHERE id = $1 FOR UPDATE", []any{captain}})
	s.check(t, "Captain an sich selbst übergeben und erneut auswählen warten nicht auf das Konto", "ok|ok",
		handOver(tournamentID, teamID, captain, captain).run(ctx)+"|"+
			outcomeOf(tournaments.NewService(s.db, s.appLogger).ChangeCaptain(ctx, tournamentID, teamID, captain, captain)))
	captainRow.release()

	s.testLocksLateCaptain(t, prepareTeam, teamsWithoutCaptain)
}

// testLocksLateCaptain macht jemanden zum Captain, der dem Team erst beigetreten ist, nachdem das
// Löschen seines Kontos die Turniere schon gesperrt hatte – dieses Turnier fehlt ihm also bis zum
// zweiten Blick.
func (s *suite) testLocksLateCaptain(t *testing.T, prepareTeam func(name string, captain, member int64) (int64, int64), teamsWithoutCaptain func(int64) string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	// prepareLate nimmt das Mitglied wieder aus dem Team; join trägt es später ein
	prepareLate := func(name string, captain, member int64) (tournamentID, teamID int64, join func()) {
		tournamentID, teamID = prepareTeam(name, captain, member)
		s.exec(t, "DELETE FROM tournament_entries WHERE team_id = $1 AND user_id = $2", teamID, member)
		return tournamentID, teamID, func() {
			s.exec(t, `INSERT INTO tournament_entries (tournament_id, team_id, event_id, user_id, tokens_paid)
				SELECT id, $2, event_id, $3, 1 FROM tournaments WHERE id = $1`, tournamentID, teamID, member)
		}
	}
	heldMember := func(tournamentID, member int64) heldRow {
		return heldRow{`SELECT 1 FROM event_attendees WHERE event_id = (SELECT event_id FROM tournaments WHERE id = $1)
			AND user_id = $2 FOR UPDATE`, []any{tournamentID, member}}
	}

	// Der Captain übergibt: Das Übergeben wartet vor dem Speichern, das Löschen darf es nicht überholen
	// (es sperrt beide Konten aufsteigend; das Mitglied hat die kleinere ID, ist also schon gehalten, wenn es auf den Captain wartet)
	member := s.lockUser(t, "SperrMitglied3")
	captain := s.lockUser(t, "SperrCaptain3")
	tournamentID, teamID, join := prepareLate("Sperre Nachzügler", captain, member)
	deadlocksBefore := s.countDeadlocks(t, ctx, observer, 0)
	memberRow := s.holdRow(t, ctx, heldMember(tournamentID, member))
	captainRow := s.holdRow(t, ctx, heldRow{"SELECT 1 FROM users WHERE id = $1 FOR UPDATE", []any{captain}})
	deleteDone := startSide(ctx, s.deleteAccount(t, member))
	waitBlockedBy(t, ctx, observer, memberRow.pid, deleteDone)
	join()
	handOverDone := startSide(ctx, lockSide{"Captain übergeben", func(ctx context.Context) string {
		return outcomeOf(tournaments.NewService(s.db, s.appLogger).HandOverCaptain(ctx, tournamentID, teamID, captain, member))
	}})
	handOverPID := waitBlockedBy(t, ctx, observer, captainRow.pid, handOverDone)
	memberRow.release()
	waitBlockedBy(t, ctx, observer, handOverPID, deleteDone)
	captainRow.release()
	s.check(t, "Spät beigetreten, Captain geworden und gelöscht: beide enden", "ok|/admin/users", <-handOverDone+"|"+<-deleteDone)
	s.check(t, "… kein Team hat einen gelöschten Captain, kein Deadlock", "0|0", teamsWithoutCaptain(tournamentID)+"|"+
		strconv.FormatInt(s.countDeadlocks(t, ctx, observer, 0)-deadlocksBefore, 10))

	s.exec(t, "DELETE FROM events WHERE name = 'Sperre Nachzügler'")
	s.exec(t, "DELETE FROM users WHERE nickname = 'SperrCaptain3'")
}

// lateMember ist der Aufbau von duringLateDeletion: member ist Mitglied im Team von captain, other nur im Event angemeldet.
type lateMember struct {
	tournamentID, teamID   int64
	captain, member, other int64
}

// lateAction ist, was die Orga in duringLateDeletion tut.
type lateAction func(ctx context.Context, service *tournaments.Service, team lateMember) error

// duringLateDeletion lässt die Orga als Mitglied eines Teams handeln, während ihr Konto gelöscht wird. Dem Team ist sie erst
// beigetreten, nachdem das Löschen die Turniere schon gesperrt hatte. Liefert den Aufbau und die Ergebnisse von action und vom Löschen.
func (s *suite) duringLateDeletion(t *testing.T, name string, action lateAction) (team lateMember, result string) {
	t.Helper()
	return s.duringDeletionAfter(t, name, s.joinLate(t), action)
}

// joinLate trägt das Mitglied in das Team ein.
func (s *suite) joinLate(t *testing.T) func(team lateMember) {
	return func(team lateMember) {
		s.exec(t, `INSERT INTO tournament_entries (tournament_id, team_id, event_id, user_id, tokens_paid)
			SELECT id, $2, event_id, $3, 1 FROM tournaments WHERE id = $1`, team.tournamentID, team.teamID, team.member)
	}
}

// joinRunning ist joinLate in einem Turnier, das inzwischen läuft.
func (s *suite) joinRunning(t *testing.T) func(team lateMember) {
	return func(team lateMember) {
		s.joinLate(t)(team)
		s.exec(t, "UPDATE tournaments SET status = 'running' WHERE id = $1", team.tournamentID)
	}
}

// duringDeletionAfter ist duringLateDeletion mit eigener Verbindung zum Turnier: appear legt sie an, nachdem das Löschen die
// Turniere gesperrt hat, z. B. eine Zeile im Protokoll statt der Mitgliedschaft.
//
// Seit #237 sieht das Löschen noch einmal nach, sobald es das Konto hält. Legt appear eine Verbindung an, hält es dann auch das Turnier,
// und action wartet schon darauf: Geprüft wird, was action danach vorfindet. Legt appear nichts an, wartet action erst auf das
// Konto, und die Reihenfolge ihrer eigenen Sperren zählt weiter.
func (s *suite) duringDeletionAfter(t *testing.T, name string, appear func(team lateMember), action lateAction) (team lateMember, result string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	team = lateMember{captain: s.lockUser(t, name+"Captain"), member: s.lockUser(t, name+"Mitglied"), other: s.lockUser(t, name+"Ersatz")}
	eventID := s.lockEvent(t, "Sperre "+name, "paid", team.captain, team.member, team.other)
	team.tournamentID = s.lockTournament(t, eventID, "Sperre "+name, 2)
	team.teamID = s.lockTeam(t, team.tournamentID, name, team.captain)
	role := s.heldRole(t, team.member)
	deadlocksBefore := s.countDeadlocks(t, ctx, observer, 0)

	// 1. Das Löschen hat die Turniere gesperrt und wartet auf die Anmeldung; jetzt erst taucht das Konto im Turnier auf
	attendeeRow, roleRow := s.holdRow(t, ctx, heldAttendee(eventID, team.member)), s.holdRow(t, ctx, role)
	deleteDone := startSide(ctx, s.deleteAccount(t, team.member))
	s.checkBlockedBy(t, ctx, observer, name+": das Löschen wartet auf die Anmeldung", attendeeRow.pid, deleteDone)
	appear(team)

	// 2. Das Löschen hält das Konto, action wartet auf das Löschen; dann laufen beide weiter
	attendeeRow.release()
	deletePID := s.checkBlockedBy(t, ctx, observer, name+": das Löschen hält das Konto und wartet auf die Rolle", roleRow.pid, deleteDone)
	actionDone := startSide(ctx, lockSide{name, func(ctx context.Context) string {
		return outcomeOf(action(ctx, tournaments.NewService(s.db, s.appLogger), team))
	}})
	s.checkBlockedBy(t, ctx, observer, name+": der Eingriff wartet auf das Löschen", deletePID, actionDone)
	roleRow.release()
	result = <-actionDone + "|" + <-deleteDone
	s.check(t, name+" und das eigene Konto löschen: kein Deadlock", "0", strconv.FormatInt(s.countDeadlocks(t, ctx, observer, 0)-deadlocksBefore, 10))
	return team, result
}

// removeLateMembers löscht die Events, Konten und Rollen von duringLateDeletion.
func (s *suite) removeLateMembers(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		s.exec(t, "DELETE FROM events WHERE name = $1", "Sperre "+name)
		s.exec(t, "DELETE FROM users WHERE nickname = ANY($1)", []string{name + "Captain", name + "Mitglied", name + "Ersatz"})
		s.exec(t, "DELETE FROM roles WHERE name = $1", "Sperrrolle "+name+"Mitglied")
	}
}

// testLocksLateOrga ändert als Orga das eigene Team, während das eigene Konto gelöscht wird: Protokoll und Eintrag brauchen
// beide das gelöschte Konto.
func (s *suite) testLocksLateOrga(t *testing.T) {
	teamState := func(team lateMember) string {
		return s.queryText(t, `SELECT (SELECT count(*) FROM tournament_teams WHERE id = $1 AND captain_user_id = $2) || '|' ||
			(SELECT count(*) FROM tournament_entries WHERE team_id = $1)`, team.teamID, team.captain)
	}
	notEntered := tournaments.ErrNotEntered.Error() + "|/admin/users"

	team, result := s.duringLateDeletion(t, "Selbst", func(ctx context.Context, service *tournaments.Service, team lateMember) error {
		return service.ChangeCaptain(ctx, team.tournamentID, team.teamID, team.member, team.member)
	})
	s.check(t, "Sich selbst zum Captain machen und gelöscht werden: nicht im Team, der alte Captain bleibt", notEntered+"|1|1", result+"|"+teamState(team))

	team, result = s.duringLateDeletion(t, "Austausch", func(ctx context.Context, service *tournaments.Service, team lateMember) error {
		return service.ReplaceMember(ctx, team.tournamentID, team.teamID, team.member, team.other, team.member)
	})
	s.check(t, "Sich selbst austauschen und gelöscht werden: nicht im Team, niemand rückt nach", notEntered+"|1|1", result+"|"+teamState(team))

	team, result = s.duringLateDeletion(t, "Austragen", func(ctx context.Context, service *tournaments.Service, team lateMember) error {
		return service.RemoveEntry(ctx, team.tournamentID, team.member, team.member)
	})
	s.check(t, "Sich selbst austragen und gelöscht werden: nicht im Turnier", notEntered+"|1|1", result+"|"+teamState(team))

	team, result = s.duringLateDeletion(t, "Teamweg", func(ctx context.Context, service *tournaments.Service, team lateMember) error {
		return service.RemoveTeam(ctx, team.tournamentID, team.teamID, team.member)
	})
	s.check(t, "Das eigene Team entfernen und gelöscht werden: entfernt, Protokoll ohne Namen", "ok|/admin/users|0|0|1", result+"|"+teamState(team)+"|"+
		s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE tournament_id = $1 AND action = 'team_removed' AND actor_user_id IS NULL", team.tournamentID))

	team, result = s.duringDeletionAfter(t, "Zurücksetzen", s.joinRunning(t), func(ctx context.Context, service *tournaments.Service, team lateMember) error {
		return service.ResetTournament(ctx, team.tournamentID, "", team.member)
	})
	s.check(t, "Das eigene Turnier zurücksetzen und gelöscht werden: zurückgesetzt, Protokoll ohne Namen", "ok|/admin/users|1|1|1", result+"|"+teamState(team)+"|"+
		s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE tournament_id = $1 AND action = 'tournament_reset' AND actor_user_id IS NULL", team.tournamentID))
	s.removeLateMembers(t, "Selbst", "Austausch", "Austragen", "Teamweg", "Zurücksetzen")
}

// testLocksLateRefund erstattet als Orga dem eigenen Team die Tokens, während das eigene Konto gelöscht wird.
func (s *suite) testLocksLateRefund(t *testing.T) {
	// state liefert Status, Zahl der disqualifizierten Teams, noch bezahlte Tokens und Protokollzeilen der Aktion ohne Person
	state := func(team lateMember, action string) string {
		return s.queryText(t, `SELECT status || '|' || (SELECT count(*) FROM tournament_teams WHERE tournament_id = $1 AND is_disqualified) || '|' ||
			(SELECT sum(tokens_paid) FROM tournament_entries WHERE tournament_id = $1) || '|' ||
			(SELECT count(*) FROM tournament_log_entries WHERE tournament_id = $1 AND action = $2 AND actor_user_id IS NULL)
			FROM tournaments WHERE id = $1`, team.tournamentID, action)
	}

	team, result := s.duringDeletionAfter(t, "Abbruch", s.joinRunning(t), func(ctx context.Context, service *tournaments.Service, team lateMember) error {
		return service.CancelTournament(ctx, team.tournamentID, true, "", team.member)
	})
	s.check(t, "Turnier mit Erstattung abbrechen und gelöscht werden: abgebrochen, Protokoll ohne Namen", "ok|/admin/users|cancelled|0|0|1",
		result+"|"+state(team, "tournament_cancelled"))

	// Das Mitglied hat auch das Ergebnis des laufenden Spiels gemeldet
	team, result = s.duringDeletionAfter(t, "Ausschluss", func(team lateMember) {
		s.joinLate(t)(team)
		opponentID := s.lockTeam(t, team.tournamentID, "Gegner", team.other)
		s.exec(t, "UPDATE tournaments SET status = 'running' WHERE id = $1", team.tournamentID)
		s.exec(t, `INSERT INTO tournament_matches (tournament_id, round, position, time_slot, team1_id, team2_id, score1, score2, status, reported_by_user_id, reported_at)
			VALUES ($1, 1, 0, 1, $2, $3, 1, 0, 'reported', $4, now())`, team.tournamentID, team.teamID, opponentID, team.member)
	}, func(ctx context.Context, service *tournaments.Service, team lateMember) error {
		_, err := service.DisqualifyTeam(ctx, team.tournamentID, team.teamID, true, "", team.member)
		return err
	})
	s.check(t, "Das eigene Team mit Erstattung disqualifizieren und gelöscht werden: disqualifiziert, Protokoll ohne Namen", "ok|/admin/users|finished|1|1|1",
		result+"|"+state(team, "team_disqualified"))
	s.removeLateMembers(t, "Abbruch", "Ausschluss")
}

// testLocksLateDraw lost als Orga aus, während das eigene Konto gelöscht wird. Mitglied ist sie nirgends: Es genügt ihre Zeile im
// Protokoll zu einem unvollständigen Team, das dabei wegfällt.
func (s *suite) testLocksLateDraw(t *testing.T) {
	var players []int64
	for i := 1; i <= 4; i++ {
		players = append(players, s.lockUser(t, "SperrLos"+strconv.Itoa(i)))
	}
	// appear legt zwei vollständige Teams an; das vorhandene hat nur seinen Captain
	appear := func(team lateMember) {
		s.lockTeam(t, team.tournamentID, "Voll 1", players[0], players[1])
		s.lockTeam(t, team.tournamentID, "Voll 2", players[2], players[3])
		s.exec(t, `INSERT INTO tournament_log_entries (tournament_id, team_id, actor_user_id, action, details) VALUES ($1, $2, $3, 'team_renamed', '{}')`,
			team.tournamentID, team.teamID, team.member)
	}
	for _, draw := range []struct {
		name, format, want string
		action             lateAction
	}{
		{"Auslosung", "single_elimination", "drawn|2|1", func(ctx context.Context, service *tournaments.Service, team lateMember) error {
			return service.Draw(ctx, team.tournamentID, team.member)
		}},
		{"Direktstart", "single_elimination", "running|2|1", func(ctx context.Context, service *tournaments.Service, team lateMember) error {
			return service.Start(ctx, team.tournamentID, team.member)
		}},
		{"Highscorestart", "highscore", "running|2|1", func(ctx context.Context, service *tournaments.Service, team lateMember) error {
			return service.Start(ctx, team.tournamentID, team.member)
		}},
	} {
		team, result := s.duringDeletionAfter(t, draw.name, func(team lateMember) {
			s.exec(t, "UPDATE tournament_template_versions SET format = $2, submission_minutes = 60 WHERE name = $1", "Sperre "+draw.name, draw.format)
			appear(team)
		}, draw.action)
		s.check(t, draw.name+" und gelöscht werden: ohne das unvollständige Team, Protokoll ohne Namen", "ok|/admin/users|"+draw.want, result+"|"+
			s.queryText(t, `SELECT status || '|' || (SELECT count(*) FROM tournament_teams WHERE tournament_id = $1) || '|' ||
				(SELECT count(*) FROM tournament_log_entries WHERE tournament_id = $1 AND action IN ('drawn', 'started') AND actor_user_id IS NULL)
				FROM tournaments WHERE id = $1`, team.tournamentID))
		s.removeLateMembers(t, draw.name)
	}
	s.exec(t, "DELETE FROM users WHERE id = ANY($1)", players)
}

// ---------- Stand nach dem Warten auf das Turnier ----------

// lockTeam legt in einem Turnier ein Team an und trägt die Konten ein, das erste als Captain.
func (s *suite) lockTeam(t *testing.T, tournamentID int64, name string, userIDs ...int64) int64 {
	t.Helper()
	teamID := s.lockID(t, "INSERT INTO tournament_teams (tournament_id, name, captain_user_id, join_password) VALUES ($1, $2, $3, 'geheim') RETURNING id",
		tournamentID, name, userIDs[0])
	for _, userID := range userIDs {
		s.exec(t, `INSERT INTO tournament_entries (tournament_id, team_id, event_id, user_id, tokens_paid)
			SELECT id, $2, event_id, $3, 1 FROM tournaments WHERE id = $1`, tournamentID, teamID, userID)
	}
	return teamID
}

// heldTournament hält die Zeile eines Turniers.
func heldTournament(tournamentID int64) heldRow {
	return heldRow{"SELECT 1 FROM tournaments WHERE id = $1 FOR UPDATE", []any{tournamentID}}
}

// newerVersion legt zur Vorlage des Turniers eine neue Version an und liefert ihre ID.
func (s *suite) newerVersion(t *testing.T, tournamentID int64) int64 {
	t.Helper()
	return s.lockID(t, `INSERT INTO tournament_template_versions (template_id, version, name, rules, team_size, round_minutes)
		SELECT v.template_id, v.version + 1, v.name, 'neu', v.team_size, v.round_minutes
		FROM tournaments JOIN tournament_template_versions v ON v.id = tournaments.template_version_id WHERE tournaments.id = $1 RETURNING id`, tournamentID)
}

// tournamentInput liefert die gespeicherten Angaben eines Turniers als Eingabe des Formulars, mit anderer Höchstzahl an Teams.
func (s *suite) tournamentInput(t *testing.T, tournamentID int64, maxTeams int) tournaments.TournamentInput {
	t.Helper()
	tournament, err := tournaments.NewService(s.db, s.appLogger).GetTournament(context.Background(), tournamentID)
	if err != nil {
		t.Fatalf("turnier lesen: %v", err)
	}
	return tournaments.TournamentInput{TemplateVersionID: tournament.Version.ID, Name: tournament.Name, StartsAt: &tournament.StartsAt,
		MaxTeams: &maxTeams, TokenCost: &tournament.TokenCost}
}

// testLocksTournamentRow prüft, dass eine Anmeldung nach dem Warten auf das Turnier den neuen Stand sieht: Zahl der Teams,
// Vorlagenversion und ob das Konto inzwischen gesperrt ist.
func (s *suite) testLocksTournamentRow(t *testing.T) {
	service := tournaments.NewService(s.db, s.appLogger)
	first, second, third := s.lockUser(t, "SperrPlatz1"), s.lockUser(t, "SperrPlatz2"), s.lockUser(t, "SperrPlatz3")
	eventID := s.lockEvent(t, "Sperre Plätze", "paid", first, second, third)
	register := func(tournamentID, userID int64) lockSide {
		return lockSide{"Zum Turnier anmelden", func(ctx context.Context) string {
			return outcomeOf(service.Register(ctx, tournamentID, userID))
		}}
	}
	countTeams := func(tournamentID int64) string {
		return s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE tournament_id = $1", tournamentID)
	}

	// Höchstzahl an Teams senken, während sich noch jemand anmeldet
	tournamentID := s.lockTournament(t, eventID, "Sperre Senken", 1)
	s.lockTeam(t, tournamentID, "", first)
	s.lockTeam(t, tournamentID, "", third)
	input := s.tournamentInput(t, tournamentID, 2)
	registered, lowered := s.crossLocks(t, heldTournament(tournamentID), register(tournamentID, second),
		lockSide{"Höchstzahl der Teams senken", func(ctx context.Context) string {
			return outcomeOf(service.UpdateTournament(ctx, tournamentID, input, first))
		}})
	s.check(t, "Anmelden und Höchstzahl unter die Zahl der Teams senken: abgelehnt", "ok|"+tournaments.ErrMaxTeamsBelowTeamCount.Error()+"|3",
		registered+"|"+lowered+"|"+countTeams(tournamentID))

	// Die Orga wechselt die Vorlagenversion, während sich jemand anmeldet
	tournamentID = s.lockTournament(t, eventID, "Sperre Version", 1)
	s.newerVersion(t, tournamentID)
	s.check(t, "Anmelden, während die Version wechselt: angemeldet", "ok", s.duringChange(t, `UPDATE tournaments SET template_version_id =
		(SELECT newer.id FROM tournament_template_versions newer JOIN tournament_template_versions used USING (template_id)
			WHERE used.id = tournaments.template_version_id AND newer.id <> used.id) WHERE id = $1`, tournamentID, register(tournamentID, first)))

	// Das Konto wird gesperrt, während die Anmeldung auf den Platz im Event wartet
	s.check(t, "Anmelden, während das Konto gesperrt wird: nicht berechtigt", tournaments.ErrNotEligible.Error()+"|1",
		s.duringChange(t, `WITH blocked AS (UPDATE users SET is_active = false WHERE id = $1)
			UPDATE event_attendees SET status = status WHERE user_id = $1`, second, register(tournamentID, second))+"|"+countTeams(tournamentID))
	s.exec(t, "DELETE FROM events WHERE id = $1", eventID)
	s.exec(t, "DELETE FROM users WHERE id = ANY($1)", []int64{first, second, third})
}

// testLocksLeavingAsCaptain übergibt das Amt an ein Mitglied, das im selben Moment „Team verlassen“ klickt: Das Team darf sich nicht auflösen.
func (s *suite) testLocksLeavingAsCaptain(t *testing.T) {
	captain := s.lockUser(t, "SperrÜbergabe")
	s.registerPlayer(t, "SperrGehen", "gehen@sperren.example.org")
	memberClient := s.loginPlayer(t, "gehen@sperren.example.org")
	member := s.lockID(t, "SELECT id FROM users WHERE email = 'gehen@sperren.example.org'")
	eventID := s.lockEvent(t, "Sperre Verlassen", "paid", captain, member)
	tournamentID := s.lockTournament(t, eventID, "Sperre Verlassen", 2)
	teamID := s.lockTeam(t, tournamentID, "Gehen", captain, member)
	leaveURL := publicTournamentsURL(strconv.FormatInt(eventID, 10)) + "/" + strconv.FormatInt(tournamentID, 10) + "/teams/" +
		strconv.FormatInt(teamID, 10) + "/members/" + strconv.FormatInt(member, 10) + "?expected_role=member"
	handedOver, left := s.crossLocks(t, heldTournament(tournamentID), lockSide{"Captain übergeben", func(ctx context.Context) string {
		return outcomeOf(tournaments.NewService(s.db, s.appLogger).HandOverCaptain(ctx, tournamentID, teamID, captain, member))
	}}, lockSide{"Team verlassen", func(context.Context) string { return memberClient.deleteHTMX(t, leaveURL).code() }})
	s.check(t, "Captain geworden, während man das Team verlässt: 409, das Team bleibt", "ok|409|2", handedOver+"|"+left+"|"+
		s.queryText(t, "SELECT count(*) FROM tournament_entries WHERE team_id = $1", teamID))
	s.exec(t, "DELETE FROM events WHERE id = $1", eventID)
	s.exec(t, "DELETE FROM users WHERE id = ANY($1)", []int64{captain, member})
}

// testLocksSwissDraw lost ein Turnier im Schweizer System aus und startet ein zweites direkt, während jemand das Event speichert. Schriebe das
// Auslosen die Zeile des Turniers zweimal, prüfte PostgreSQL ihren Verweis auf das Event neu und wartete darauf.
func (s *suite) testLocksSwissDraw(t *testing.T) {
	var users []int64
	for i := 1; i <= 4; i++ {
		users = append(users, s.lockUser(t, "SperrSchweizer"+strconv.Itoa(i)))
	}
	eventID := s.lockEvent(t, "Sperre Schweizer System", "paid", users...)
	prepareSwiss := func(name string) int64 {
		tournamentID := s.lockTournament(t, eventID, name, 1)
		s.exec(t, "UPDATE tournament_template_versions SET format = 'swiss', swiss_round_count = 3 WHERE name = $1", name)
		for _, userID := range users {
			s.lockTeam(t, tournamentID, "", userID)
		}
		return tournamentID
	}
	drawnID, startedID := prepareSwiss("Sperre Auslosen"), prepareSwiss("Sperre Starten")
	service := tournaments.NewService(s.db, s.appLogger)
	for _, action := range []lockSide{
		{"auslosen", func(ctx context.Context) string { return outcomeOf(service.Draw(ctx, drawnID, users[0])) }},
		{"starten", func(ctx context.Context) string { return outcomeOf(service.Start(ctx, startedID, users[0])) }},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), lockUnchangedTimeout)
		eventRow := s.holdRow(t, ctx, heldRow{"SELECT 1 FROM events WHERE id = $1 FOR UPDATE", []any{eventID}})
		s.check(t, "Schweizer System "+action.name+" wartet nicht auf das Event", "ok", action.run(ctx))
		eventRow.release()
		cancel()
	}
	s.check(t, "… Status und Zahl der Runden gespeichert", "drawn|3,running|3", s.queryText(t, `SELECT string_agg(status || '|' || swiss_round_count, ',' ORDER BY id)
		FROM tournaments WHERE event_id = $1`, eventID))
	s.exec(t, "DELETE FROM events WHERE id = $1", eventID)
	s.exec(t, "DELETE FROM users WHERE id = ANY($1)", users)
}
