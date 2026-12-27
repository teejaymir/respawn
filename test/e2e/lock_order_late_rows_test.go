//go:build e2e

// Sperrfolgen beim Löschen, wenn noch etwas dazukommt (Aufruf in testLockOrder, Issue #237): Ein Konto oder Event sperrt zuerst alles,
// worin es vorkommt, und dann sich selbst. Was dazwischen entsteht, fehlt in der ersten Runde.

package e2e

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/events"
	"respawn/internal/tournaments"
)

// testLocksLateRows löscht Konten und Events, zu denen nach der ersten Runde der Sperren noch etwas dazukommt.
func (s *suite) testLocksLateRows(t *testing.T) {
	s.testLocksCaptainElsewhere(t)
	s.testLocksBusyTournament(t)
	s.testLocksLateHighscore(t)
	s.testLocksLateTicket(t)
	s.testLocksLateTournament(t)
	s.testLocksBusyEvent(t)
}

// keyShared hält ein Konto oder Event so, wie es ein Fremdschlüssel tut: Das Löschen wartet, neue Zeilen dazu gehen durch.
func keyShared(table string, id int64) heldRow {
	return heldRow{"SELECT 1 FROM " + pgx.Identifier{table}.Sanitize() + " WHERE id = $1 FOR KEY SHARE", []any{id}}
}

// waitRestarted wartet, bis das Löschen des Kontos oder Events (Zeile id in table) auf blockerPID wartet und diese Zeile dabei nicht mehr
// hält: Es hat von vorn begonnen. Dass es wartet, genügt nicht, das täte es auch mit der Zeile in der Hand. Die Reihenfolge der beiden
// Blicke zählt: Vor dem ersten Warten ist die Zeile ebenfalls frei. Liefert false, wenn es dazu nicht kommt.
func waitRestarted(t *testing.T, ctx context.Context, observer *pgx.Conn, blockerPID uint32, table string, id int64, deleteDone chan string) bool {
	t.Helper()
	deadline := time.Now().Add(lockWaitTimeout)
	for time.Now().Before(deadline) {
		if waitBlockedBy(t, ctx, observer, blockerPID, deleteDone) == 0 {
			return false
		}
		if _, err := observer.Exec(ctx, keyShared(table, id).sql+" NOWAIT", id); err == nil {
			return true
		}
		time.Sleep(lockPollInterval)
	}
	return false
}

// testLocksCaptainElsewhere macht das Konto in einem weiteren Turnier zum Captain, nachdem das Löschen die Turniere schon gesperrt hat.
// Danach ändert dasselbe Konto dort als Orga ein anderes Team: Diese Änderung hält das Turnier und braucht das Konto.
func (s *suite) testLocksCaptainElsewhere(t *testing.T) {
	team, result := s.duringDeletionAfter(t, "Spätkapitän", func(team lateMember) {
		s.lockTeam(t, team.tournamentID, "Spät", team.member)
	}, func(ctx context.Context, service *tournaments.Service, team lateMember) error {
		return service.RenameTeam(ctx, team.tournamentID, team.teamID, "Umbenannt", team.member)
	})
	s.check(t, "Spät Captain geworden, dann umbenannt und gelöscht: gespeichert, das eigene Team ist aufgelöst", "ok|/admin/users|Umbenannt",
		result+"|"+s.queryText(t, "SELECT string_agg(name, ',') FROM tournament_teams WHERE tournament_id = $1", team.tournamentID))
	s.removeLateMembers(t, "Spätkapitän")
}

// testLocksBusyTournament ist testLocksCaptainElsewhere mit einem Turnier, das beim zweiten Blick des Löschens schon jemand hält: Die Orga
// macht dort jemanden zum Captain und wartet auf dessen Konto, bevor sie ihr eigenes sperrt (aufsteigend, der neue hat die kleinere ID).
func (s *suite) testLocksBusyTournament(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	successor, captain, orga := s.lockUser(t, "SperrBelegtNachfolge"), s.lockUser(t, "SperrBelegtCaptain"), s.lockUser(t, "SperrBelegtOrga")
	eventID := s.lockEvent(t, "Sperre Belegt", "paid", successor, captain, orga)
	tournamentID := s.lockTournament(t, eventID, "Sperre Belegt", 2)
	teamID := s.lockTeam(t, tournamentID, "Belegt", captain, successor)
	deadlocksBefore := s.countDeadlocks(t, ctx, observer, 0)

	// 1. Das Löschen hat die Turniere gesperrt und wartet auf die Anmeldung; jetzt wird das Konto Captain eines eigenen Teams
	attendeeRow, successorRow := s.holdRow(t, ctx, heldAttendee(eventID, orga)), s.holdRow(t, ctx, heldRow{"SELECT 1 FROM users WHERE id = $1 FOR UPDATE", []any{successor}})
	deleteDone := startSide(ctx, s.deleteAccount(t, orga))
	s.checkBlockedBy(t, ctx, observer, "Belegtes Turnier: das Löschen wartet auf die Anmeldung", attendeeRow.pid, deleteDone)
	s.lockTeam(t, tournamentID, "Spät", orga)

	// 2. Die Orga hält das Turnier, erst dann kommt das Löschen dort an
	changeDone := startSide(ctx, lockSide{"Captain wechseln", func(ctx context.Context) string {
		return outcomeOf(tournaments.NewService(s.db, s.appLogger).ChangeCaptain(ctx, tournamentID, teamID, successor, orga))
	}})
	changePID := s.checkBlockedBy(t, ctx, observer, "… der Wechsel hält das Turnier und wartet auf den neuen Captain", successorRow.pid, changeDone)
	attendeeRow.release()
	s.check(t, "… es gibt das Konto wieder frei und wartet auf das Turnier", "true", strconv.FormatBool(waitRestarted(t, ctx, observer, changePID, "users", orga, deleteDone)))
	successorRow.release()
	s.check(t, "… beide enden, der Wechsel gilt, das eigene Team ist aufgelöst", "ok|/admin/users|Belegt:SperrBelegtNachfolge", <-changeDone+"|"+<-deleteDone+"|"+
		s.queryText(t, `SELECT string_agg(name || ':' || COALESCE(nickname, '-'), ',') FROM tournament_teams
			LEFT JOIN users ON users.id = captain_user_id WHERE tournament_id = $1`, tournamentID))
	s.check(t, "… kein Deadlock", "0", strconv.FormatInt(s.countDeadlocks(t, ctx, observer, 0)-deadlocksBefore, 10))
	s.exec(t, "DELETE FROM events WHERE id = $1", eventID)
	s.exec(t, "DELETE FROM users WHERE id = ANY($1)", []int64{successor, captain})
}

// testLocksLateHighscore trägt als Orga einen Highscore ein, während das Löschen des eigenen Kontos nur noch auf das Konto wartet, und handelt
// gleich noch einmal im selben Turnier. Der Eintrag nennt das Konto zweimal: Das Löschen schreibt ihn zweimal, und beim zweiten Mal prüft
// PostgreSQL auch den Verweis auf das Turnier, das die zweite Aktion hält.
func (s *suite) testLocksLateHighscore(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	const name = "Später Highscore"
	team := lateMember{captain: s.lockUser(t, name+"Captain"), member: s.lockUser(t, name+"Mitglied")}
	eventID := s.lockEvent(t, "Sperre "+name, "paid", team.captain)
	team.tournamentID = s.lockTournament(t, eventID, "Sperre "+name, 1)
	team.teamID = s.lockTeam(t, team.tournamentID, "", team.captain)
	s.exec(t, "UPDATE tournament_template_versions SET format = 'highscore', submission_minutes = 60 WHERE name = $1", "Sperre "+name)
	s.exec(t, "UPDATE tournaments SET status = 'running', submissions_end_at = starts_at + interval '1 hour' WHERE id = $1", team.tournamentID)
	service, role := tournaments.NewService(s.db, s.appLogger), s.heldRole(t, team.member)
	enter := func(ctx context.Context, score string) string {
		return outcomeOf(service.EnterHighscore(ctx, team.tournamentID, team.teamID, tournaments.HighscoreInput{Score: score}, team.member))
	}
	deadlocksBefore := s.countDeadlocks(t, ctx, observer, 0)

	// 1. Das Löschen hat alles andere gesperrt und wartet auf das Konto; der Highscore geht noch durch
	accountRow, roleRow := s.holdRow(t, ctx, keyShared("users", team.member)), s.holdRow(t, ctx, role)
	deleteDone := startSide(ctx, s.deleteAccount(t, team.member))
	s.checkBlockedBy(t, ctx, observer, name+": das Löschen wartet auf das Konto", accountRow.pid, deleteDone)
	s.check(t, "… der Eintrag geht noch durch", "ok", enter(ctx, "100"))

	// 2. Das Löschen hält das Konto, die zweite Aktion wartet darauf; dann laufen beide weiter
	accountRow.release()
	deletePID := s.checkBlockedBy(t, ctx, observer, "… das Löschen hält das Konto und wartet auf die Rolle", roleRow.pid, deleteDone)
	enterDone := startSide(ctx, lockSide{"Highscore eintragen", func(ctx context.Context) string { return enter(ctx, "200") }})
	s.checkBlockedBy(t, ctx, observer, "… der zweite Eintrag wartet auf das Löschen", deletePID, enterDone)
	roleRow.release()
	s.check(t, "… beide enden, die Einträge bleiben ohne Namen", "ok|/admin/users|100:true,200:true", <-enterDone+"|"+<-deleteDone+"|"+
		s.queryText(t, `SELECT string_agg(value || ':' || (submitted_by_user_id IS NULL AND reviewed_by_user_id IS NULL)::text, ',' ORDER BY id)
			FROM tournament_highscore_entries WHERE tournament_id = $1`, team.tournamentID))
	s.check(t, "… kein Deadlock", "0", strconv.FormatInt(s.countDeadlocks(t, ctx, observer, 0)-deadlocksBefore, 10))
	s.removeLateMembers(t, name)
}

// testLocksLateTicket weist einem Konto ein Ticket zu, nachdem dessen Löschen die Tickets schon gesperrt hat, und löscht dann das Event des
// Tickets: „Event löschen“ hält das Ticket und wartet auf die Anmeldung, die das Löschen des Kontos hält.
func (s *suite) testLocksLateTicket(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	author, helper := s.lockUser(t, "SperrSpaetFragt"), s.lockUser(t, "SperrSpaetHilft")
	s.heldRole(t, helper)
	s.exec(t, `INSERT INTO role_permissions (role_id, permission)
		SELECT role_id, unnest(ARRAY['management.access', 'support.manage']) FROM user_roles WHERE user_id = $1`, helper)
	eventID, laterEventID := s.lockEvent(t, "Sperre Spätes Ticket", "orga", helper), s.lockEvent(t, "Sperre Spätes Ticket 2", "orga", helper)
	ticketID := s.lockID(t, "INSERT INTO support_tickets (author_user_id, subject, event_id) VALUES ($1, 'Spät zugewiesen', $2) RETURNING id", author, eventID)
	deadlocksBefore := s.countDeadlocks(t, ctx, observer, 0)

	// 1. Das Löschen hält die Anmeldung zum ersten Event und wartet auf die zum zweiten; jetzt erst kommt das Ticket
	laterRow := s.holdRow(t, ctx, heldAttendee(laterEventID, helper))
	deleteDone := startSide(ctx, s.deleteAccount(t, helper))
	deletePID := s.checkBlockedBy(t, ctx, observer, "Spätes Ticket: das Löschen wartet auf die zweite Anmeldung", laterRow.pid, deleteDone)
	_, err := s.lockSupport().SetAssignee(ctx, ticketID, author, &helper)
	s.check(t, "… das Ticket wird noch zugewiesen", "ok", outcomeOf(err))

	// 2. „Event löschen“ hält das Ticket und wartet auf die erste Anmeldung; dann läuft das Löschen des Kontos weiter
	eventDone := startSide(ctx, lockSide{"Event löschen", func(ctx context.Context) string {
		return outcomeOf(events.NewStore(s.db).Delete(ctx, eventID))
	}})
	s.checkBlockedBy(t, ctx, observer, "… „Event löschen“ wartet auf das Löschen des Kontos", deletePID, eventDone)
	laterRow.release()
	s.check(t, "… beide enden, das Ticket bleibt ohne Bearbeiter und Event", "ok|/admin/users|true|true", <-eventDone+"|"+<-deleteDone+"|"+
		s.queryText(t, "SELECT (assignee_user_id IS NULL)::text || '|' || (event_id IS NULL)::text FROM support_tickets WHERE id = $1", ticketID))
	s.check(t, "… kein Deadlock", "0", strconv.FormatInt(s.countDeadlocks(t, ctx, observer, 0)-deadlocksBefore, 10))
	s.exec(t, "DELETE FROM events WHERE id = $1", laterEventID)
	s.exec(t, "DELETE FROM users WHERE id = $1", author)
	s.exec(t, "DELETE FROM roles WHERE name = 'Sperrrolle SperrSpaetHilft'")
}

// testLocksLateTournament legt ein Turnier an, während „Event löschen“ nur noch auf das Event wartet, und setzt es gleich darauf zurück: Das
// hält das Turnier und braucht das Event.
func (s *suite) testLocksLateTournament(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	player := s.lockUser(t, "SperrSpaetSpielt")
	eventID := s.lockEvent(t, "Sperre Spätes Turnier", "orga", player)
	deadlocksBefore := s.countDeadlocks(t, ctx, observer, 0)

	// 1. „Event löschen“ hat alles andere gesperrt und wartet auf das Event; jetzt erst kommt das Turnier
	eventRow, attendeeRow := s.holdRow(t, ctx, keyShared("events", eventID)), s.holdRow(t, ctx, heldAttendee(eventID, player))
	eventDone := startSide(ctx, lockSide{"Event löschen", func(ctx context.Context) string {
		return outcomeOf(events.NewStore(s.db).Delete(ctx, eventID))
	}})
	s.checkBlockedBy(t, ctx, observer, "Spätes Turnier: „Event löschen“ wartet auf das Event", eventRow.pid, eventDone)
	tournamentID := s.lockTournament(t, eventID, "Sperre Spätes Turnier", 1)
	s.exec(t, "UPDATE tournaments SET status = 'running' WHERE id = $1", tournamentID)

	// 2. „Event löschen“ hält das Event, das Zurücksetzen wartet darauf; dann laufen beide weiter
	eventRow.release()
	deletePID := s.checkBlockedBy(t, ctx, observer, "… „Event löschen“ hält das Event und wartet auf die Anmeldung", attendeeRow.pid, eventDone)
	resetDone := startSide(ctx, lockSide{"Turnier zurücksetzen", func(ctx context.Context) string {
		return outcomeOf(tournaments.NewService(s.db, s.appLogger).ResetTournament(ctx, tournamentID, "", player))
	}})
	s.checkBlockedBy(t, ctx, observer, "… das Zurücksetzen wartet auf „Event löschen“", deletePID, resetDone)
	attendeeRow.release()
	s.check(t, "… das Event ist weg, das Turnier nicht gefunden", "ok|"+tournaments.ErrTournamentNotFound.Error()+"|0", <-eventDone+"|"+<-resetDone+"|"+
		s.queryText(t, "SELECT count(*) FROM events WHERE id = $1", eventID))
	s.check(t, "… kein Deadlock", "0", strconv.FormatInt(s.countDeadlocks(t, ctx, observer, 0)-deadlocksBefore, 10))
	s.exec(t, "DELETE FROM users WHERE id = $1", player)
}

// testLocksBusyEvent ist testLocksLateTournament mit einem Turnier, das beim zweiten Blick schon jemand hält: Die Orga benennt dort ein Team
// um und wartet auf ihr eigenes Konto. Das Event braucht sie nicht, sonst käme „Event löschen“ gar nicht bis zum zweiten Blick.
func (s *suite) testLocksBusyEvent(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	orga, captain := s.lockUser(t, "SperrBelegtBenennt"), s.lockUser(t, "SperrBelegtSpielt")
	eventID := s.lockEvent(t, "Sperre Belegtes Event", "orga", captain)
	deadlocksBefore := s.countDeadlocks(t, ctx, observer, 0)

	// 1. „Event löschen“ hat alles andere gesperrt und wartet auf das Event; jetzt erst kommt das Turnier, und die Orga hält es gleich
	eventRow, orgaRow := s.holdRow(t, ctx, keyShared("events", eventID)), s.holdRow(t, ctx, heldRow{"SELECT 1 FROM users WHERE id = $1 FOR UPDATE", []any{orga}})
	eventDone := startSide(ctx, lockSide{"Event löschen", func(ctx context.Context) string {
		return outcomeOf(events.NewStore(s.db).Delete(ctx, eventID))
	}})
	s.checkBlockedBy(t, ctx, observer, "Belegtes Event: „Event löschen“ wartet auf das Event", eventRow.pid, eventDone)
	tournamentID := s.lockTournament(t, eventID, "Sperre Belegtes Event", 2)
	teamID := s.lockTeam(t, tournamentID, "Belegt", captain)
	renameDone := startSide(ctx, lockSide{"Team umbenennen", func(ctx context.Context) string {
		return outcomeOf(tournaments.NewService(s.db, s.appLogger).RenameTeam(ctx, tournamentID, teamID, "Umbenannt", orga))
	}})
	renamePID := s.checkBlockedBy(t, ctx, observer, "… das Umbenennen hält das Turnier und wartet auf das Konto", orgaRow.pid, renameDone)

	// 2. Beim zweiten Blick ist das Turnier belegt
	eventRow.release()
	s.check(t, "… „Event löschen“ gibt das Event wieder frei und wartet auf das Turnier", "true",
		strconv.FormatBool(waitRestarted(t, ctx, observer, renamePID, "events", eventID, eventDone)))
	orgaRow.release()
	s.check(t, "… beide enden, das Event ist weg", "ok|ok|0", <-renameDone+"|"+<-eventDone+"|"+s.queryText(t, "SELECT count(*) FROM events WHERE id = $1", eventID))
	s.check(t, "… kein Deadlock", "0", strconv.FormatInt(s.countDeadlocks(t, ctx, observer, 0)-deadlocksBefore, 10))
	s.exec(t, "DELETE FROM users WHERE id = ANY($1)", []int64{orga, captain})
}
