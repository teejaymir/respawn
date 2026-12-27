//go:build e2e

// Sperrfolgen laufender Turniere (Aufruf in testLocksTournaments): Die Orga greift ein oder ein Captain meldet, während das
// eigene Konto gelöscht wird. Protokoll, Meldung und Einreichung verweisen auf dieses Konto.

package e2e

import (
	"context"
	"testing"
	"time"

	"respawn/internal/tournaments"
)

// testLocksRunningTournaments prüft die Sperrfolgen der Eingriffe in laufende Turniere.
func (s *suite) testLocksRunningTournaments(t *testing.T) {
	s.testLocksMatchInterventions(t)
	s.testLocksHighscoreReview(t)
	s.testLocksOrgaEntry(t)
	s.testLocksLogWriters(t)
	s.testLocksPlanWriters(t)
	s.testLocksOrgaEntersOthers(t)
	s.testLocksReport(t)
	s.testLocksUnchanged(t)
}

// runningCase ist ein Eingriff, während das Konto der Orga gelöscht wird.
type runningCase struct {
	name      string
	appear    func(team lateMember) // legt die Verbindung des Kontos zum Turnier an, siehe duringDeletionAfter
	action    lateAction
	logAction string // Eintrag im Protokoll, den der Eingriff schreibt
	state     string // Abfrage mit dem Turnier als $1
	want      string // Ergebnis von state
}

// checkRunningCases lässt jeden Fall laufen: Der Eingriff gelingt, das Konto ist weg, und das Protokoll nennt niemanden.
func (s *suite) checkRunningCases(t *testing.T, cases []runningCase) {
	t.Helper()
	for _, running := range cases {
		team, result := s.duringDeletionAfter(t, running.name, running.appear, running.action)
		s.check(t, running.name+" und gelöscht werden: gespeichert, Protokoll ohne Namen", "ok|/admin/users|1|"+running.want, result+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE tournament_id = $1 AND action = $2 AND actor_user_id IS NULL",
				team.tournamentID, running.logAction)+"|"+s.queryText(t, running.state, team.tournamentID))
		s.removeLateMembers(t, running.name)
	}
}

// reportedMatch startet das Turnier und legt ein Spiel gegen ein zweites Team an, dessen Ergebnis 1:0 das Mitglied gemeldet hat.
func (s *suite) reportedMatch(t *testing.T) func(team lateMember) {
	return func(team lateMember) {
		opponentID := s.lockTeam(t, team.tournamentID, "Gegner", team.other)
		s.exec(t, "UPDATE tournaments SET status = 'running' WHERE id = $1", team.tournamentID)
		s.exec(t, `INSERT INTO tournament_matches (tournament_id, round, position, time_slot, team1_id, team2_id, score1, score2, status, reported_by_user_id, reported_at)
			VALUES ($1, 1, 0, 1, $2, $3, 1, 0, 'reported', $4, now())`, team.tournamentID, team.teamID, opponentID, team.member)
	}
}

// matchOfTeam liefert die ID des ersten Spiels des Turniers.
func (s *suite) matchOfTeam(t *testing.T, team lateMember) int64 {
	t.Helper()
	return s.lockID(t, "SELECT id FROM tournament_matches WHERE tournament_id = $1 ORDER BY position LIMIT 1", team.tournamentID)
}

// interventionOf liefert den Eingriff des Mitglieds in das erste Spiel mit dessen aktueller Paarung, wie die Seite sie zeigt.
func (s *suite) interventionOf(t *testing.T, team lateMember) tournaments.MatchIntervention {
	t.Helper()
	matchID := s.matchOfTeam(t, team)
	team1ID := s.lockID(t, "SELECT team1_id FROM tournament_matches WHERE id = $1", matchID)
	team2ID := s.lockID(t, "SELECT team2_id FROM tournament_matches WHERE id = $1", matchID)
	return tournaments.MatchIntervention{TournamentID: team.tournamentID, MatchID: matchID, ActorUserID: team.member,
		ExpectedTeams: tournaments.ExpectedTeams{Team1ID: &team1ID, Team2ID: &team2ID, IsGiven: true}}
}

// testLocksMatchInterventions greift in ein Spiel ein, dessen Ergebnis die Orga selbst gemeldet hat. Das Löschen ihres Kontos leert
// diese Meldung; der Eingriff findet danach ein Spiel ohne Namen vor und gilt trotzdem.
func (s *suite) testLocksMatchInterventions(t *testing.T) {
	const matchState = `SELECT status || '|' || COALESCE(score1::text, '-') || ':' || COALESCE(score2::text, '-') || '|' || (reported_by_user_id IS NULL)::text || '|' || note
		FROM tournament_matches WHERE tournament_id = $1 ORDER BY position LIMIT 1`
	twoPoints, onePoint, noPoints := 2, 1, 0
	s.checkRunningCases(t, []runningCase{
		{"Bestätigen", s.reportedMatch(t), func(ctx context.Context, service *tournaments.Service, team lateMember) error {
			_, err := service.ConfirmScore(ctx, s.interventionOf(t, team), tournaments.ScoreInput{Score1: &onePoint, Score2: &noPoints})
			return err
		}, "score_confirmed", matchState, "confirmed|1:0|true|"},
		{"Eintragen", s.reportedMatch(t), func(ctx context.Context, service *tournaments.Service, team lateMember) error {
			_, err := service.SaveScore(ctx, s.interventionOf(t, team), tournaments.ScoreInput{Score1: &noPoints, Score2: &twoPoints})
			return err
		}, "score_entered", matchState, "confirmed|0:2|true|"},
		{"Kampflos", s.reportedMatch(t), func(ctx context.Context, service *tournaments.Service, team lateMember) error {
			_, err := service.SetWalkover(ctx, s.interventionOf(t, team), team.teamID)
			return err
		}, "walkover", matchState, "walkover|-:-|true|"},
		{"Spiel zurücksetzen", s.reportedMatch(t), func(ctx context.Context, service *tournaments.Service, team lateMember) error {
			return service.ResetMatch(ctx, s.interventionOf(t, team))
		}, "match_reset", matchState, "pending|-:-|true|"},
		{"Hinweis", s.reportedMatch(t), func(ctx context.Context, service *tournaments.Service, team lateMember) error {
			return service.SaveMatchNote(ctx, team.tournamentID, s.matchOfTeam(t, team), "Tisch 4", team.member)
		}, "note_saved", matchState, "reported|1:0|true|Tisch 4"},
		// Ein zweites Spiel ohne Meldung; getauscht wird zwischen beiden, die Meldung des ersten verfällt dabei
		{"Paarungen tauschen", func(team lateMember) {
			s.reportedMatch(t)(team)
			third := s.lockID(t, "INSERT INTO tournament_teams (tournament_id, name, captain_user_id, join_password) VALUES ($1, 'Dritte', $2, 'geheim') RETURNING id", team.tournamentID, team.other)
			fourth := s.lockID(t, "INSERT INTO tournament_teams (tournament_id, name, captain_user_id, join_password) VALUES ($1, 'Vierte', $2, 'geheim') RETURNING id", team.tournamentID, team.other)
			s.exec(t, "INSERT INTO tournament_matches (tournament_id, round, position, time_slot, team1_id, team2_id) VALUES ($1, 1, 1, 1, $2, $3)", team.tournamentID, third, fourth)
		}, func(ctx context.Context, service *tournaments.Service, team lateMember) error {
			return service.SwapTeams(ctx, team.tournamentID, team.teamID,
				s.lockID(t, "SELECT id FROM tournament_teams WHERE tournament_id = $1 AND name = 'Dritte'", team.tournamentID), team.member)
		}, "pairings_swapped", matchState, "pending|-:-|true|"},
	})
}

// highscoreRunning macht aus dem Turnier ein laufendes Highscore-Turnier und legt eine Einreichung des Teams an, vom Mitglied eingereicht.
func (s *suite) highscoreRunning(t *testing.T, name string) func(team lateMember) {
	return func(team lateMember) {
		s.exec(t, "UPDATE tournament_template_versions SET format = 'highscore', submission_minutes = 60 WHERE name = $1", "Sperre "+name)
		s.exec(t, "UPDATE tournaments SET status = 'running', submissions_end_at = starts_at + interval '1 hour' WHERE id = $1", team.tournamentID)
		s.exec(t, "INSERT INTO tournament_highscore_entries (tournament_id, team_id, submitted_by_user_id, value) VALUES ($1, $2, $3, 100)",
			team.tournamentID, team.teamID, team.member)
	}
}

// testLocksHighscoreReview prüft und trägt Highscores ein, während das eigene Konto gelöscht wird.
func (s *suite) testLocksHighscoreReview(t *testing.T) {
	const entryState = `SELECT string_agg(value || ' ' || status || ' ' || (submitted_by_user_id IS NULL AND reviewed_by_user_id IS NULL)::text, ',' ORDER BY id)
		FROM tournament_highscore_entries WHERE tournament_id = $1`
	entryID := func(team lateMember) int64 {
		return s.lockID(t, "SELECT id FROM tournament_highscore_entries WHERE tournament_id = $1", team.tournamentID)
	}
	s.checkRunningCases(t, []runningCase{
		{"Highscore bestätigen", s.highscoreRunning(t, "Highscore bestätigen"), func(ctx context.Context, service *tournaments.Service, team lateMember) error {
			return service.ConfirmHighscore(ctx, team.tournamentID, entryID(team), team.member)
		}, "highscore_confirmed", entryState, "100 confirmed true"},
		{"Highscore ablehnen", s.highscoreRunning(t, "Highscore ablehnen"), func(ctx context.Context, service *tournaments.Service, team lateMember) error {
			_, err := service.RejectHighscore(ctx, team.tournamentID, entryID(team), "", team.member)
			return err
		}, "highscore_rejected", entryState, "100 rejected true"},
		{"Highscore eintragen", s.highscoreRunning(t, "Highscore eintragen"), func(ctx context.Context, service *tournaments.Service, team lateMember) error {
			return service.EnterHighscore(ctx, team.tournamentID, team.teamID, tournaments.HighscoreInput{Score: "200"}, team.member)
		}, "highscore_entered", entryState, "100 submitted true,200 confirmed true"},
	})
}

// testLocksOrgaEntry trägt als Orga sich selbst ein, während das eigene Konto gelöscht wird. Das Löschen hält die Anmeldung zu diesem
// Event und wartet auf die zu einem zweiten: Hielte das Eintragen das Konto vor der Anmeldung, warteten beide aufeinander.
func (s *suite) testLocksOrgaEntry(t *testing.T) {
	for _, entry := range []struct {
		name     string
		teamSize int
		run      func(ctx context.Context, service *tournaments.Service, tournamentID, orga int64) error
	}{
		{"Teilnehmer eintragen", 1, func(ctx context.Context, service *tournaments.Service, tournamentID, orga int64) error {
			return service.EnterParticipant(ctx, tournamentID, orga, orga)
		}},
		{"Team anlegen", 2, func(ctx context.Context, service *tournaments.Service, tournamentID, orga int64) error {
			_, err := service.CreateTeam(ctx, tournamentID, orga, "Selbst", orga)
			return err
		}},
		{"Mitglied aufnehmen", 2, func(ctx context.Context, service *tournaments.Service, tournamentID, orga int64) error {
			teamID := s.lockID(t, "SELECT id FROM tournament_teams WHERE tournament_id = $1", tournamentID)
			return service.AddMember(ctx, tournamentID, teamID, orga, orga)
		}},
	} {
		orga, captain := s.lockUser(t, "SperrEintragOrga"), s.lockUser(t, "SperrEintragCaptain")
		eventID, laterEventID := s.lockEvent(t, "Sperre Eintrag", "paid", orga, captain), s.lockEvent(t, "Sperre Eintrag 2", "paid", orga)
		tournamentID := s.lockTournament(t, eventID, "Sperre "+entry.name, entry.teamSize)
		if entry.name == "Mitglied aufnehmen" {
			s.lockTeam(t, tournamentID, "Aufnahme", captain)
		}
		deleted, entered := s.crossLocks(t, heldAttendee(laterEventID, orga), s.deleteAccount(t, orga), lockSide{entry.name, func(ctx context.Context) string {
			return outcomeOf(entry.run(ctx, tournaments.NewService(s.db, s.appLogger), tournamentID, orga))
		}})
		s.check(t, entry.name+" (sich selbst) und gelöscht werden: nicht berechtigt", "/admin/users|"+tournaments.ErrNotEligible.Error(), deleted+"|"+entered)
		s.exec(t, "DELETE FROM events WHERE id = ANY($1)", []int64{eventID, laterEventID})
		s.exec(t, "DELETE FROM users WHERE id = $1", captain)
		s.exec(t, "DELETE FROM roles WHERE name = 'Sperrrolle SperrEintragOrga'")
	}
}

// testLocksLogWriters nimmt Eingriffe vor, die außer dem Protokoll nichts mit dem gelöschten Konto verbindet. Ohne Sperre des Kontos
// vor dem Schreiben scheitern sie am Fremdschlüssel des Protokolls.
func (s *suite) testLocksLogWriters(t *testing.T) {
	nothing := func(lateMember) {}
	// withTimeSlot gibt dem Turnier einen Status und das erste Zeitfenster
	withTimeSlot := func(status string) func(team lateMember) {
		return func(team lateMember) {
			s.exec(t, "UPDATE tournaments SET status = $2 WHERE id = $1", team.tournamentID, status)
			s.exec(t, "INSERT INTO tournament_time_slots (tournament_id, time_slot, starts_at) SELECT id, 1, starts_at FROM tournaments WHERE id = $1", team.tournamentID)
		}
	}
	const statusState = "SELECT status FROM tournaments WHERE id = $1"
	fiveMinutes := 5
	s.checkRunningCases(t, []runningCase{
		{"Umbenennen", nothing, func(ctx context.Context, service *tournaments.Service, team lateMember) error {
			return service.RenameTeam(ctx, team.tournamentID, team.teamID, "Umbenannt", team.member)
		}, "team_renamed", "SELECT name FROM tournament_teams WHERE tournament_id = $1", "Umbenannt"},
		{"Disqualifikation aufheben", func(team lateMember) {
			withTimeSlot("running")(team)
			s.exec(t, "UPDATE tournament_teams SET is_disqualified = true WHERE id = $1", team.teamID)
		}, func(ctx context.Context, service *tournaments.Service, team lateMember) error {
			return service.LiftDisqualification(ctx, team.tournamentID, team.teamID, team.member)
		}, "disqualification_lifted", "SELECT is_disqualified::text FROM tournament_teams WHERE tournament_id = $1", "false"},
		{"Zeitplan verschieben", withTimeSlot("running"), func(ctx context.Context, service *tournaments.Service, team lateMember) error {
			return service.ShiftSchedule(ctx, team.tournamentID, 1, 10, team.member)
		}, "schedule_shifted", statusState, "running"},
		{"Rundenzeit", nothing, func(ctx context.Context, service *tournaments.Service, team lateMember) error {
			return service.SaveScheduleSettings(ctx, team.tournamentID, tournaments.ScheduleSettingsInput{ChangeoverMinutes: &fiveMinutes}, team.member)
		}, "schedule_settings_changed", "SELECT changeover_minutes FROM tournaments WHERE id = $1", "5"},
		{"Rundenbeginn", withTimeSlot("drawn"), func(ctx context.Context, service *tournaments.Service, team lateMember) error {
			tournament, err := service.GetTournament(ctx, team.tournamentID)
			if err != nil {
				return err
			}
			return service.SaveTimeSlotStarts(ctx, team.tournamentID, map[int]time.Time{1: tournament.StartsAt.Add(time.Hour)}, team.member)
		}, "time_slots_set", statusState, "drawn"},
		{"Ausgelostes starten", withTimeSlot("drawn"), func(ctx context.Context, service *tournaments.Service, team lateMember) error {
			return service.Start(ctx, team.tournamentID, team.member)
		}, "started", statusState, "running"},
		{"Turnier bearbeiten", nothing, func(ctx context.Context, service *tournaments.Service, team lateMember) error {
			return service.UpdateTournament(ctx, team.tournamentID, s.tournamentInput(t, team.tournamentID, 9), team.member)
		}, "edited", "SELECT max_teams FROM tournaments WHERE id = $1", "9"},
	})
}

// testLocksPlanWriters ändert Pausen, Vorlagenversion und Runden, während das eigene Konto gelöscht wird. Auch hier verweist nur das
// Protokoll auf das Konto.
func (s *suite) testLocksPlanWriters(t *testing.T) {
	// afterRound macht aus dem Turnier ein laufendes im Modus format mit zwei Teams, deren einziges Spiel der Vorrunde entschieden ist
	afterRound := func(name, format, stage string) func(team lateMember) {
		return func(team lateMember) {
			s.exec(t, "UPDATE tournament_template_versions SET format = $2 WHERE name = $1", "Sperre "+name, format)
			opponentID := s.lockTeam(t, team.tournamentID, "Gegner", team.other)
			s.exec(t, "UPDATE tournament_teams SET group_number = 1, seed = CASE WHEN id = $2 THEN 1 ELSE 2 END WHERE tournament_id = $1", team.tournamentID, team.teamID)
			s.exec(t, "UPDATE tournaments SET status = 'running', swiss_round_count = 2 WHERE id = $1", team.tournamentID)
			s.exec(t, "INSERT INTO tournament_time_slots (tournament_id, time_slot, starts_at) SELECT id, 1, starts_at FROM tournaments WHERE id = $1", team.tournamentID)
			s.exec(t, `INSERT INTO tournament_matches (tournament_id, stage, group_number, round, position, time_slot, team1_id, team2_id, score1, score2, winner_team_id, status)
				VALUES ($1, $2, CASE WHEN $2 = 'group' THEN 1 ELSE 0 END, 1, 0, 1, $3, $4, 1, 0, $3, 'confirmed')`, team.tournamentID, stage, team.teamID, opponentID)
		}
	}
	const breakState = "SELECT count(*) FROM tournament_breaks WHERE tournament_id = $1"
	s.checkRunningCases(t, []runningCase{
		{"Pause anlegen", func(lateMember) {}, func(ctx context.Context, service *tournaments.Service, team lateMember) error {
			tournament, err := service.GetTournament(ctx, team.tournamentID)
			if err != nil {
				return err
			}
			startsAt, endsAt := tournament.StartsAt.Add(time.Hour), tournament.StartsAt.Add(2*time.Hour)
			return service.AddBreak(ctx, team.tournamentID, tournaments.BreakInput{Name: "Essen", StartsAt: &startsAt, EndsAt: &endsAt}, team.member)
		}, "break_added", breakState, "1"},
		{"Pause entfernen", func(team lateMember) {
			s.exec(t, "INSERT INTO tournament_breaks (tournament_id, starts_at, ends_at) SELECT id, starts_at, starts_at + interval '1 hour' FROM tournaments WHERE id = $1", team.tournamentID)
		}, func(ctx context.Context, service *tournaments.Service, team lateMember) error {
			return service.RemoveBreak(ctx, team.tournamentID, s.lockID(t, "SELECT id FROM tournament_breaks WHERE tournament_id = $1", team.tournamentID), team.member)
		}, "break_removed", breakState, "0"},
		{"Vorlagenversion wechseln", func(team lateMember) { s.newerVersion(t, team.tournamentID) }, func(ctx context.Context, service *tournaments.Service, team lateMember) error {
			_, err := service.UpgradeTournament(ctx, team.tournamentID, team.member)
			return err
		}, "version_upgraded", "SELECT version FROM tournament_template_versions v JOIN tournaments ON tournaments.template_version_id = v.id WHERE tournaments.id = $1", "2"},
		{"K.-o.-Runde starten", afterRound("K.-o.-Runde starten", "groups", "group"), func(ctx context.Context, service *tournaments.Service, team lateMember) error {
			return service.StartPlayoff(ctx, team.tournamentID, team.member)
		}, "playoff_started", "SELECT count(*) FROM tournament_matches WHERE tournament_id = $1 AND stage = 'playoff'", "1"},
		{"Nächste Schweizer Runde", afterRound("Nächste Schweizer Runde", "swiss", "swiss"), func(ctx context.Context, service *tournaments.Service, team lateMember) error {
			return service.DrawNextSwissRound(ctx, team.tournamentID, team.member)
		}, "swiss_round_drawn", "SELECT max(round) || ' ' || count(*) FROM tournament_matches WHERE tournament_id = $1 AND stage = 'swiss'", "2 2"},
	})
}

// testLocksOrgaEntersOthers trägt als Orga jemand anderen ein, während das eigene Konto gelöscht wird: Der Eintrag gilt, das Protokoll
// nennt niemanden. Sich selbst eintragen prüft testLocksOrgaEntry.
func (s *suite) testLocksOrgaEntersOthers(t *testing.T) {
	const entered = `SELECT string_agg(users.nickname, ',' ORDER BY users.id) FROM tournament_entries JOIN users ON users.id = tournament_entries.user_id WHERE tournament_id = $1`
	s.checkRunningCases(t, []runningCase{
		{"Anderen eintragen", func(lateMember) {
			s.exec(t, "UPDATE tournament_template_versions SET team_size = 1 WHERE name = 'Sperre Anderen eintragen'")
		}, func(ctx context.Context, service *tournaments.Service, team lateMember) error {
			return service.EnterParticipant(ctx, team.tournamentID, team.other, team.member)
		}, "team_created", entered, "Anderen eintragenCaptain,Anderen eintragenErsatz"},
		{"Team für andere anlegen", func(lateMember) {}, func(ctx context.Context, service *tournaments.Service, team lateMember) error {
			_, err := service.CreateTeam(ctx, team.tournamentID, team.other, "Fremd", team.member)
			return err
		}, "team_created", entered, "Team für andere anlegenCaptain,Team für andere anlegenErsatz"},
		{"Anderen aufnehmen", func(lateMember) {}, func(ctx context.Context, service *tournaments.Service, team lateMember) error {
			return service.AddMember(ctx, team.tournamentID, team.teamID, team.other, team.member)
		}, "member_added", entered, "Anderen aufnehmenCaptain,Anderen aufnehmenErsatz"},
	})
}

// testLocksReport meldet ein Ergebnis, während das Konto des Captains gelöscht wird. Das Team hat sonst niemanden, es behält also
// seinen Captain ohne Konto: Wer die Anfrage noch als Captain gestellt hat, darf nicht mehr melden.
func (s *suite) testLocksReport(t *testing.T) {
	captain, opponent := s.lockUser(t, "SperrMelden"), s.lockUser(t, "SperrMeldenGegner")
	eventID := s.lockEvent(t, "Sperre Melden", "paid", captain, opponent)
	team := lateMember{tournamentID: s.lockTournament(t, eventID, "Sperre Melden", 1), captain: captain}
	firstTeamID, secondTeamID := s.lockTeam(t, team.tournamentID, "", captain), s.lockTeam(t, team.tournamentID, "", opponent)
	s.exec(t, "UPDATE tournaments SET status = 'running' WHERE id = $1", team.tournamentID)
	s.exec(t, "INSERT INTO tournament_matches (tournament_id, round, position, time_slot, team1_id, team2_id) VALUES ($1, 1, 0, 1, $2, $3)",
		team.tournamentID, firstTeamID, secondTeamID)
	matchID, onePoint, noPoints := s.matchOfTeam(t, team), 1, 0
	deleted, reported := s.crossLocks(t, s.heldRole(t, captain), s.deleteAccount(t, captain), lockSide{"Ergebnis melden", func(ctx context.Context) string {
		return outcomeOf(tournaments.NewService(s.db, s.appLogger).ReportScore(ctx, team.tournamentID, matchID, captain,
			tournaments.ExpectedTeams{Team1ID: &firstTeamID, Team2ID: &secondTeamID, IsGiven: true},
			tournaments.ReportInput{OwnScore: &onePoint, OpponentScore: &noPoints}))
	}})
	s.check(t, "Als Captain melden und gelöscht werden: nicht mehr im Spiel, nichts gespeichert", "/admin/users|"+tournaments.ErrNotInMatch.Error()+"|pending",
		deleted+"|"+reported+"|"+s.queryText(t, "SELECT status FROM tournament_matches WHERE id = $1", matchID))
	s.exec(t, "DELETE FROM events WHERE id = $1", eventID)
	s.exec(t, "DELETE FROM users WHERE id = $1", opponent)
	s.exec(t, "DELETE FROM roles WHERE name = 'Sperrrolle SperrMelden'")
}

// testLocksUnchanged speichert denselben Hinweis und denselben Teamnamen noch einmal, während jemand das Konto der Orga hält. Es ändert
// sich nichts, also wartet auch nichts darauf – sonst hielte die Orga das Turnier, auf das das Löschen ihres Kontos warten kann.
func (s *suite) testLocksUnchanged(t *testing.T) {
	orga, captain := s.lockUser(t, "SperrGleich"), s.lockUser(t, "SperrGleichCaptain")
	eventID := s.lockEvent(t, "Sperre Gleich", "paid", captain)
	team := lateMember{tournamentID: s.lockTournament(t, eventID, "Sperre Gleich", 2)}
	team.teamID = s.lockTeam(t, team.tournamentID, "Gleich", captain)
	s.exec(t, "UPDATE tournaments SET status = 'running' WHERE id = $1", team.tournamentID)
	s.exec(t, "INSERT INTO tournament_matches (tournament_id, round, position, time_slot, team1_id, note) VALUES ($1, 1, 0, 1, $2, 'Tisch 4')", team.tournamentID, team.teamID)
	service := tournaments.NewService(s.db, s.appLogger)
	ctx, cancel := context.WithTimeout(context.Background(), lockUnchangedTimeout)
	defer cancel()
	orgaRow := s.holdRow(t, ctx, heldRow{"SELECT 1 FROM users WHERE id = $1 FOR UPDATE", []any{orga}})
	s.check(t, "Unveränderter Hinweis und Teamname warten nicht auf das Konto, ohne Protokoll", "ok|ok|0",
		outcomeOf(service.SaveMatchNote(ctx, team.tournamentID, s.matchOfTeam(t, team), "Tisch 4", orga))+"|"+
			outcomeOf(service.RenameTeam(ctx, team.tournamentID, team.teamID, "Gleich", orga))+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE tournament_id = $1", team.tournamentID))
	orgaRow.release()
	s.exec(t, "DELETE FROM events WHERE id = $1", eventID)
	s.exec(t, "DELETE FROM users WHERE id = ANY($1)", []int64{orga, captain})
}
