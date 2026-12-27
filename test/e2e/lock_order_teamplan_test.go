//go:build e2e

// Sperrfolgen der Teamplanung (internal/teamplan). Wie zwei Vorgänge ineinanderlaufen, steht in lock_order_test.go.

package e2e

import (
	"context"
	"strconv"
	"testing"
	"time"

	"respawn/internal/attendance"
	"respawn/internal/auth"
	"respawn/internal/events"
	"respawn/internal/teamplan"
)

// testLocksTeamplan prüft die Sperrfolgen der Teamplanung.
func (s *suite) testLocksTeamplan(t *testing.T) {
	s.testLocksShiftTypeDeletion(t)
	s.testLocksOrgaStatusLost(t)
	s.testLocksShiftMove(t)
	s.testLocksPlanCreation(t)
}

// lockTeamplanService baut den Service der Teamplanung.
func (s *suite) lockTeamplanService() *teamplan.Service {
	return teamplan.NewService(s.db, auth.NewStore(s.db))
}

// lockTeamPlan legt die Teamplanung über die ganze Dauer des Events an und liefert den ersten Block.
func (s *suite) lockTeamPlan(t *testing.T, eventID int64) time.Time {
	t.Helper()
	s.exec(t, `INSERT INTO team_plans (event_id, presence_starts_at, presence_ends_at, block_hours)
		SELECT id, starts_at, ends_at, 2 FROM events WHERE id = $1`, eventID)
	var blockStart time.Time
	if err := s.db.QueryRow(context.Background(), "SELECT presence_starts_at FROM team_plans WHERE event_id = $1", eventID).Scan(&blockStart); err != nil {
		t.Fatalf("beginn der teamplanung: %v", err)
	}
	return blockStart
}

// takeOrgaStatus nimmt einer Person den Status Orga, wie die Orga in der Teilnehmerliste.
func (s *suite) takeOrgaStatus(eventID, userID int64) lockSide {
	return lockSide{"Status Orga entziehen", func(ctx context.Context) string {
		_, err := events.NewStore(s.db).UpdateAttendeeStatus(ctx, eventID, userID, attendance.StatusRegistered)
		return outcomeOf(err)
	}}
}

// testLocksShiftTypeDeletion löscht einen Schichttyp, während eine eingetragene Person den Status Orga
// verliert. Beide entfernen dieselben Einträge der Person.
func (s *suite) testLocksShiftTypeDeletion(t *testing.T) {
	helper := s.lockUser(t, "SperrSchicht")
	eventID := s.lockEvent(t, "Sperre Schichten", "orga", helper)
	s.lockTeamPlan(t, eventID)
	typeID := s.lockID(t, "INSERT INTO shift_types (event_id, name, duration_minutes, capacity) VALUES ($1, 'Einlass', 60, 2) RETURNING id", eventID)
	shiftIDs := make([]int64, 3)
	for i := range shiftIDs {
		shiftIDs[i] = s.lockID(t, `INSERT INTO shifts (shift_type_id, starts_at, ends_at, capacity)
			SELECT $1, starts_at + $3 * interval '1 hour', starts_at + ($3 + 1) * interval '1 hour', 2 FROM events WHERE id = $2 RETURNING id`, typeID, eventID, i)
	}
	// Eingetragen in umgekehrter Reihenfolge: Der Schichttyp geht die Schichten von vorn durch, der
	// Statuswechsel die Einträge so, wie sie gespeichert wurden
	for _, i := range []int{2, 1, 0} {
		s.exec(t, "INSERT INTO shift_assignments (shift_id, event_id, user_id) VALUES ($1, $2, $3)", shiftIDs[i], eventID, helper)
	}
	deleted, left := s.crossLocks(t,
		heldRow{"SELECT 1 FROM shift_assignments WHERE shift_id = $1 FOR UPDATE", []any{shiftIDs[1]}},
		lockSide{"Schichttyp löschen", func(ctx context.Context) string {
			return outcomeOf(s.lockTeamplanService().DeleteShiftType(ctx, eventID, typeID))
		}},
		s.takeOrgaStatus(eventID, helper))
	s.check(t, "Schichttyp löschen und Status Orga entziehen enden beide", "ok|ok", deleted+"|"+left)
	s.check(t, "… Schichttyp, Schichten und Einträge sind weg", "0|0|0", s.queryText(t, `
		SELECT (SELECT count(*) FROM shift_types WHERE event_id = $1) || '|' || (SELECT count(*) FROM shifts WHERE shift_type_id = $2)
		       || '|' || (SELECT count(*) FROM shift_assignments WHERE event_id = $1)`, eventID, typeID))
	s.check(t, "Unbekannter Schichttyp bleibt „nicht gefunden“", teamplan.ErrShiftTypeNotFound.Error(),
		outcomeOf(s.lockTeamplanService().DeleteShiftType(context.Background(), eventID, typeID)))
}

// testLocksOrgaStatusLost nimmt einer Person den Status Orga, während jemand anderes einen ihrer Blöcke hält. Solange die
// App darauf wartet, darf von außen nichts vom neuen Status zu sehen sein: Status, Anwesenheit und Schichten ändern sich zusammen.
func (s *suite) testLocksOrgaStatusLost(t *testing.T) {
	helper := s.lockUser(t, "SperrStatus")
	eventID := s.lockEvent(t, "Sperre Statuswechsel", "orga", helper)
	blockStart := s.lockTeamPlan(t, eventID)
	s.exec(t, "INSERT INTO team_presence (event_id, user_id, block_start) VALUES ($1, $2, $3)", eventID, helper, blockStart)
	statusAndBlocks := func() string {
		return s.queryText(t, `SELECT status || '|' || (SELECT count(*) FROM team_presence WHERE event_id = $1 AND user_id = $2)
			FROM event_attendees WHERE event_id = $1 AND user_id = $2`, eventID, helper)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	block := s.holdRow(t, ctx, heldRow{"SELECT 1 FROM team_presence WHERE event_id = $1 AND user_id = $2 FOR UPDATE", []any{eventID, helper}})
	statusURL := "/management/events/" + strconv.FormatInt(eventID, 10) + "/attendees/" + strconv.FormatInt(helper, 10) + "/status"
	done := startSide(ctx, lockSide{"Status ändern", func(context.Context) string {
		return s.adminClient.postHTMX(t, statusURL, formValues("status", "registered")).code()
	}})
	waiterPID := waitBlockedBy(t, ctx, observer, block.pid, done)
	s.check(t, "Status Orga entziehen wartet auf den gehaltenen Block", "1", boolText(waiterPID != 0))
	s.check(t, "… so lange ist die Person noch Orga und anwesend", "orga|1", statusAndBlocks())
	block.release()
	s.check(t, "… danach sind Status und Anwesenheit zusammen geändert", "200|registered|0", <-done+"|"+statusAndBlocks())
}

// lockShifts legt eine Person als Orga an, die in allen Blöcken anwesend ist, und je Name eine Schichtart mit einer Schicht
// von einer Stunde. Die erste beginnt mit dem Event, jede weitere eine Stunde nach der vorigen.
func (s *suite) lockShifts(t *testing.T, nickname string, typeNames ...string) (eventID, helper int64, shiftIDs []int64) {
	t.Helper()
	helper = s.lockUser(t, nickname)
	eventID = s.lockEvent(t, "Sperre "+nickname, "orga", helper)
	s.lockTeamPlan(t, eventID)
	s.exec(t, `INSERT INTO team_presence (event_id, user_id, block_start)
		SELECT event_id, $2, generate_series(presence_starts_at, presence_ends_at - interval '2 hours', '2 hours') FROM team_plans WHERE event_id = $1`, eventID, helper)
	for i, typeName := range typeNames {
		typeID := s.lockID(t, "INSERT INTO shift_types (event_id, name, duration_minutes, capacity) VALUES ($1, $2, 60, 2) RETURNING id", eventID, typeName)
		shiftIDs = append(shiftIDs, s.lockID(t, `INSERT INTO shifts (shift_type_id, starts_at, ends_at, capacity)
			SELECT $1, starts_at + $3 * interval '1 hour', starts_at + ($3 + 1) * interval '1 hour', 2 FROM events WHERE id = $2 RETURNING id`, typeID, eventID, i))
	}
	return eventID, helper, shiftIDs
}

// testLocksShiftMove verschiebt eine Schicht, während sich bei der eingetragenen Person etwas ändert. Beides wartet auf ihre
// Anmeldung; wer als Zweites dran ist, muss danach den neuen Stand sehen.
func (s *suite) testLocksShiftMove(t *testing.T) {
	service := s.lockTeamplanService()
	// moveBy verschiebt eine Schicht um Stunden nach hinten
	moveBy := func(eventID, shiftID int64, hours int) lockSide {
		var startsAt time.Time
		if err := s.db.QueryRow(context.Background(), "SELECT starts_at FROM shifts WHERE id = $1", shiftID).Scan(&startsAt); err != nil {
			t.Fatalf("beginn der schicht: %v", err)
		}
		return lockSide{"Schicht verschieben", func(ctx context.Context) string {
			return outcomeOf(service.UpdateShift(ctx, eventID, shiftID, startsAt.Add(time.Duration(hours)*time.Hour), 2))
		}}
	}
	assign := func(eventID, shiftID, userID int64) lockSide {
		return lockSide{"Eintragen", func(ctx context.Context) string {
			return outcomeOf(service.AssignMember(ctx, eventID, shiftID, userID))
		}}
	}
	signUp := func(eventID, shiftID, userID int64) {
		s.exec(t, "INSERT INTO shift_assignments (shift_id, event_id, user_id) VALUES ($1, $2, $3)", shiftID, eventID, userID)
	}
	overlapWith := func(typeName string) string {
		return (&teamplan.OverlapError{Shift: teamplan.Shift{TypeName: typeName}}).Error()
	}

	// Die Person verliert den Status Orga: Danach steht niemand mehr in der Schicht, das Verschieben hat nichts zu prüfen
	eventID, helper, shiftIDs := s.lockShifts(t, "SperrVerschieben1", "Theke")
	signUp(eventID, shiftIDs[0], helper)
	left, moved := s.crossLocks(t, heldAttendee(eventID, helper), s.takeOrgaStatus(eventID, helper), moveBy(eventID, shiftIDs[0], 1))
	s.check(t, "Status Orga entziehen und Schicht verschieben enden beide", "ok|ok", left+"|"+moved)

	// Die Person wird in eine Schicht eingetragen, auf deren Zeit die andere rückt – in beiden Reihenfolgen
	eventID, helper, shiftIDs = s.lockShifts(t, "SperrVerschieben2", "Theke", "Einlass")
	signUp(eventID, shiftIDs[0], helper)
	moved, assigned := s.crossLocks(t, heldAttendee(eventID, helper), moveBy(eventID, shiftIDs[0], 1), assign(eventID, shiftIDs[1], helper))
	s.check(t, "Verschieben vor Eintragen: Das Eintragen meldet die Überschneidung", "ok|"+overlapWith("Theke"), moved+"|"+assigned)

	eventID, helper, shiftIDs = s.lockShifts(t, "SperrVerschieben3", "Theke", "Einlass")
	signUp(eventID, shiftIDs[0], helper)
	assigned, moved = s.crossLocks(t, heldAttendee(eventID, helper), assign(eventID, shiftIDs[1], helper), moveBy(eventID, shiftIDs[0], 1))
	s.check(t, "Eintragen vor Verschieben: Das Verschieben meldet die Überschneidung", "ok|"+overlapWith("Einlass"), assigned+"|"+moved)

	// Zwei Schichten der Person rücken auf dieselbe freie Zeit
	eventID, helper, shiftIDs = s.lockShifts(t, "SperrVerschieben4", "Theke", "Einlass")
	signUp(eventID, shiftIDs[0], helper)
	signUp(eventID, shiftIDs[1], helper)
	first, second := s.crossLocks(t, heldAttendee(eventID, helper), moveBy(eventID, shiftIDs[0], 5), moveBy(eventID, shiftIDs[1], 4))
	s.check(t, "Zwei Schichten auf dieselbe Zeit verschieben: Die zweite meldet die Überschneidung", "ok|"+overlapWith("Theke"), first+"|"+second)
}

// testLocksPlanCreation legt die Teamplanung eines Events zweimal gleichzeitig an und einmal, während das Event gelöscht wird.
func (s *suite) testLocksPlanCreation(t *testing.T) {
	savePlan := func(eventID int64, blockHours int) lockSide {
		return lockSide{"Teamplanung anlegen", func(ctx context.Context) string {
			startsAt := time.Date(2030, 8, 9, 18, 0, 0, 0, time.UTC)
			endsAt := startsAt.Add(48 * time.Hour)
			return outcomeOf(s.lockTeamplanService().SavePlan(ctx, eventID, teamplan.PlanInput{StartsAt: &startsAt, EndsAt: &endsAt, BlockHours: &blockHours}))
		}}
	}
	eventID := s.lockEvent(t, "Sperre Teamplanung doppelt", "orga")
	first, second := s.crossLocks(t, heldRow{"SELECT 1 FROM events WHERE id = $1 FOR UPDATE", []any{eventID}}, savePlan(eventID, 2), savePlan(eventID, 4))
	s.check(t, "Teamplanung zweimal gleichzeitig anlegen: beide gespeichert", "ok|ok", first+"|"+second)
	s.check(t, "… der spätere Stand gilt", "4", s.queryText(t, "SELECT block_hours FROM team_plans WHERE event_id = $1", eventID))

	eventID = s.lockEvent(t, "Sperre Teamplanung ohne Event", "orga")
	s.check(t, "Teamplanung anlegen, während das Event gelöscht wird: Event nicht gefunden", teamplan.ErrEventNotFound.Error(),
		s.duringDeletion(t, "DELETE FROM events WHERE id = $1", eventID, savePlan(eventID, 2)))
	s.check(t, "Teamplanung für ein Event, das es nicht gibt: Event nicht gefunden", teamplan.ErrEventNotFound.Error(), savePlan(eventID, 2).run(context.Background()))
}
