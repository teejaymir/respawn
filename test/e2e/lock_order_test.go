//go:build e2e

package e2e

// Sperrfolgen (Issue #200): Zwei Vorgänge, die dieselben Zeilen brauchen, dürfen sich nie
// gegenseitig blockieren. Jeder Fall stellt die ungünstigste Reihenfolge her (crossLocks) und
// prüft danach, dass beide Seiten geordnet enden und die Datenbank stimmt.

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/articles"
	"respawn/internal/auth"
	"respawn/internal/emailconfirm"
	"respawn/internal/eventaccess"
	"respawn/internal/events"
	"respawn/internal/gallery"
	"respawn/internal/linktoken"
	"respawn/internal/mail"
	"respawn/internal/notifications"
	"respawn/internal/payments"
	"respawn/internal/secrets"
	"respawn/internal/support"
	"respawn/internal/team"
	"respawn/internal/teamplan"
	"respawn/internal/tournaments"
)

const (
	// lockWaitTimeout begrenzt das Warten darauf, dass eine Seite auf eine Sperre wartet.
	lockWaitTimeout = 10 * time.Second
	// lockSideTimeout begrenzt jede Seite, damit ein Fehler den Lauf nie anhält.
	lockSideTimeout = 30 * time.Second
	// lockUnchangedTimeout begrenzt Vorgänge, die auf keine Sperre warten dürfen.
	lockUnchangedTimeout = 5 * time.Second
	// lockPollInterval ist der Abstand zwischen zwei Blicken in pg_stat_activity.
	lockPollInterval = 5 * time.Millisecond
)

// ---------- Helfer ----------

// lockSide ist einer der beiden Vorgänge, die sich überkreuzen. run liefert das Ergebnis als
// Text (bei Stores über outcomeOf) und läuft in einer eigenen Goroutine.
type lockSide struct {
	name string
	run  func(ctx context.Context) string
}

// heldRow ist die Zeile, die eine dritte Transaktion hält, bis beide Seiten warten.
type heldRow struct {
	sql  string // SELECT … FOR UPDATE
	args []any
}

// outcomeOf macht aus dem Fehler eines Stores einen Text für s.check; "ok" ohne Fehler.
func outcomeOf(err error) string {
	if err == nil {
		return "ok"
	}
	return err.Error()
}

// crossLocks lässt zwei Vorgänge ineinanderlaufen und liefert ihre Ergebnisse: Eine dritte
// Transaktion hält die Zeile held, zuerst läuft first, bis er auf eine Sperre wartet, dann
// second, bis beide warten. Erst dann gibt die dritte Transaktion die Zeile frei. Das Warten
// steht in pg_stat_activity, feste Pausen gibt es keine. Danach darf PostgreSQL keinen Deadlock
// gezählt haben – auch keinen, den eine Wiederholung in der App verdeckt hätte.
func (s *suite) crossLocks(t *testing.T, held heldRow, first, second lockSide) (firstResult, secondResult string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()

	// 1. Zwei eigene Verbindungen neben dem Pool der App: Eine beobachtet, eine hält die Zeile. In
	//    einer offenen Transaktion zeigt pg_stat_activity immer denselben Stand, deshalb zwei
	observer, holder := s.connectForLocks(t, ctx), s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	defer holder.Close(context.Background())
	deadlocksBefore := s.countDeadlocks(t, ctx, observer, 1)
	holding, err := holder.Begin(ctx)
	if err != nil {
		t.Fatalf("dritte transaktion beginnen: %v", err)
	}
	result, err := holding.Exec(ctx, held.sql, held.args...)
	if err != nil || result.RowsAffected() == 0 {
		t.Fatalf("zeile halten: %v, %d zeilen", err, result.RowsAffected())
	}

	// 2. Beide Seiten nacheinander starten, jede bis sie wartet
	firstDone := startSide(ctx, first)
	s.waitForLockWaiters(t, ctx, observer, 1, first.name, firstDone)
	secondDone := startSide(ctx, second)
	s.waitForLockWaiters(t, ctx, observer, 2, second.name, secondDone)

	// 3. Freigeben und beide Ergebnisse abholen
	if err := holding.Rollback(ctx); err != nil {
		t.Fatalf("zeile freigeben: %v", err)
	}
	firstResult, secondResult = <-firstDone, <-secondDone
	s.check(t, "kein Deadlock zwischen „"+first.name+"“ und „"+second.name+"“", "0",
		strconv.FormatInt(s.countDeadlocks(t, ctx, observer, 1)-deadlocksBefore, 10))
	return firstResult, secondResult
}

// duringDeletion startet action, während eine andere Transaktion die Zeile id schon gelöscht, aber noch nicht bestätigt
// hat. Erst wenn action darauf wartet, wird das Löschen bestätigt; geliefert wird das Ergebnis von action. So sieht sie
// die Zeile noch beim Laden und findet sie beim Schreiben nicht mehr. deletion ist das DELETE mit der ID als $1.
func (s *suite) duringDeletion(t *testing.T, deletion string, id int64, action lockSide) string {
	t.Helper()
	return s.duringChange(t, deletion, id, action)
}

// duringChange ist duringDeletion für jede Änderung einer Zeile: action lädt noch den alten Stand und wartet beim Schreiben,
// bis die Änderung bestätigt ist. change ist die Anweisung mit der ID als $1.
func (s *suite) duringChange(t *testing.T, change string, id int64, action lockSide) string {
	t.Helper()
	return s.duringChangeAnd(t, change, id, func() {}, action)
}

// duringChangeAnd ist duringChange mit einem Schritt dazwischen: beforeCommit läuft, sobald action wartet und bevor die
// Änderung bestätigt ist – etwa die Änderung desselben Passworts im Fake von Keycloak, das action davor schon gefragt hat.
func (s *suite) duringChangeAnd(t *testing.T, change string, id int64, beforeCommit func(), action lockSide) string {
	t.Helper()
	return s.whileHeld(t, heldRow{change, []any{id}}, beforeCommit, action)
}

// whileHeld ist duringChangeAnd für eine beliebige Anweisung, die etwas sperrt, worauf action wartet.
func (s *suite) whileHeld(t *testing.T, held heldRow, beforeCommit func(), action lockSide) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	observer, changer := s.connectForLocks(t, ctx), s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	defer changer.Close(context.Background())
	changing, err := changer.Begin(ctx)
	if err != nil {
		t.Fatalf("transaktion beginnen: %v", err)
	}
	if _, err := changing.Exec(ctx, held.sql, held.args...); err != nil {
		t.Fatalf("zeile ändern: %v", err)
	}
	done := startSide(ctx, action)
	s.checkBlockedBy(t, ctx, observer, action.name+": wartet auf die andere Änderung", changer.PgConn().PID(), done)
	beforeCommit()
	if err := changing.Commit(ctx); err != nil {
		t.Fatalf("änderung bestätigen: %v", err)
	}
	select {
	case result := <-done:
		return result
	case <-ctx.Done():
		t.Fatalf("%s: endet nicht", action.name)
		return ""
	}
}

// deletedBeforeRead löscht die Zeile id, nachdem action gespeichert hat und bevor sie zum Antworten die Tabelle table liest:
// held hält das Speichern auf, bis die Tabelle gesperrt ist. table darf action erst nach dem Speichern brauchen, davor nur in
// einer eigenen, beendeten Transaktion – sonst warten beide bis zum Zeitlimit aufeinander. Ohne held.sql speichert action nichts und wartet gleich auf die Tabelle. deletion ist das DELETE mit
// der ID als $1.
func (s *suite) deletedBeforeRead(t *testing.T, held heldRow, table, deletion string, id int64, action lockSide) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	observer, deleter := s.connectForLocks(t, ctx), s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	defer deleter.Close(context.Background())
	deleting, err := deleter.Begin(ctx)
	if err != nil {
		t.Fatalf("transaktion beginnen: %v", err)
	}
	lockTable := func() {
		if _, err := deleting.Exec(ctx, "LOCK TABLE "+table+" IN ACCESS EXCLUSIVE MODE"); err != nil {
			t.Fatalf("tabelle sperren: %v", err)
		}
	}

	// 1. Die Tabelle erst sperren, wenn action vor dem Speichern steht – davor liest sie sie vielleicht auch
	var done chan string
	if held.sql == "" {
		lockTable()
		done = startSide(ctx, action)
	} else {
		holder := s.holdRow(t, ctx, held)
		done = startSide(ctx, action)
		s.checkBlockedBy(t, ctx, observer, action.name+": wartet mit dem Speichern", holder.pid, done)
		lockTable()
		holder.release()
	}

	// 2. Gespeichert ist, sobald action auf die Tabelle wartet
	s.checkBlockedBy(t, ctx, observer, action.name+": wartet mit dem Lesen", deleter.PgConn().PID(), done)
	if _, err := deleting.Exec(ctx, deletion, id); err != nil {
		t.Fatalf("zeile löschen: %v", err)
	}
	if err := deleting.Commit(ctx); err != nil {
		t.Fatalf("löschen bestätigen: %v", err)
	}
	select {
	case result := <-done:
		return result
	case <-ctx.Done():
		t.Fatalf("%s: endet nicht", action.name)
		return ""
	}
}

// connectForLocks öffnet eine Verbindung zur Test-Datenbank neben dem Pool der App.
func (s *suite) connectForLocks(t *testing.T, ctx context.Context) *pgx.Conn {
	t.Helper()
	connection, err := pgx.Connect(ctx, s.appConfig.DatabaseURL)
	if err != nil {
		t.Fatalf("verbindung zur test-datenbank: %v", err)
	}
	return connection
}

// startSide startet eine Seite; der Kanal liefert ihr Ergebnis genau einmal.
func startSide(ctx context.Context, side lockSide) chan string {
	done := make(chan string, 1)
	go func() {
		sideCtx, cancel := context.WithTimeout(ctx, lockSideTimeout)
		defer cancel()
		done <- side.run(sideCtx)
	}()
	return done
}

// waitForLockWaiters wartet, bis wantCount Verbindungen der Test-Datenbank auf eine Sperre
// warten. Endet die Seite vorher, hat sie die nötige Sperre gar nicht gebraucht – dann meldet der
// Test das und macht mit ihrem Ergebnis weiter.
func (s *suite) waitForLockWaiters(t *testing.T, ctx context.Context, observer *pgx.Conn, wantCount int, sideName string, done chan string) {
	t.Helper()
	deadline := time.Now().Add(lockWaitTimeout)
	for time.Now().Before(deadline) {
		var waiterCount int
		if err := observer.QueryRow(ctx, `SELECT count(*)::int FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiterCount); err != nil {
			t.Fatalf("wartende verbindungen zählen: %v", err)
		}
		if waiterCount >= wantCount {
			return
		}
		select {
		case result := <-done:
			t.Errorf("FAIL [%s] „%s“ endet mit %q, ohne auf eine Sperre zu warten", s.section, sideName, result)
			done <- result
			return
		case <-time.After(lockPollInterval):
		}
	}
	t.Errorf("FAIL [%s] „%s“ wartet nach %s nicht auf eine Sperre", s.section, sideName, lockWaitTimeout)
}

// rowHolder hält eine Zeile in einer eigenen Transaktion bis release.
type rowHolder struct {
	pid     uint32 // Prozess bei PostgreSQL, für waitBlockedBy
	release func()
}

// holdRow hält eine Zeile – für Fälle, die mehr als eine Zeile nacheinander freigeben (crossLocks
// hält genau eine).
func (s *suite) holdRow(t *testing.T, ctx context.Context, held heldRow) rowHolder {
	t.Helper()
	connection := s.connectForLocks(t, ctx)
	t.Cleanup(func() { _ = connection.Close(context.Background()) })
	if _, err := connection.Exec(ctx, "BEGIN"); err != nil {
		t.Fatalf("transaktion beginnen: %v", err)
	}
	result, err := connection.Exec(ctx, held.sql, held.args...)
	if err != nil || result.RowsAffected() == 0 {
		t.Fatalf("zeile halten: %v, %d zeilen", err, result.RowsAffected())
	}
	return rowHolder{pid: connection.PgConn().PID(), release: func() {
		if err := connection.Close(ctx); err != nil {
			t.Errorf("zeile freigeben: %v", err)
		}
	}}
}

// waitBlockedBy wartet, bis eine Verbindung auf eine Sperre der Verbindung blockerPID wartet, und
// liefert deren Prozess. Endet die Seite vorher, liefert es 0; ihr Ergebnis bleibt im Kanal.
func waitBlockedBy(t *testing.T, ctx context.Context, observer *pgx.Conn, blockerPID uint32, done chan string) uint32 {
	t.Helper()
	deadline := time.Now().Add(lockWaitTimeout)
	for time.Now().Before(deadline) {
		var waiterPID uint32
		if err := observer.QueryRow(ctx, `SELECT COALESCE((SELECT pid FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock' AND $1::bigint = ANY(pg_blocking_pids(pid)) LIMIT 1), 0)::bigint`,
			int64(blockerPID)).Scan(&waiterPID); err != nil {
			t.Fatalf("wartende verbindung suchen: %v", err)
		}
		if waiterPID != 0 {
			return waiterPID
		}
		select {
		case result := <-done:
			done <- result
			return 0
		case <-time.After(lockPollInterval):
		}
	}
	t.Errorf("nach %s wartet niemand auf Prozess %d", lockWaitTimeout, blockerPID)
	return 0
}

// checkBlockedBy ist waitBlockedBy mit der Prüfung, dass wirklich jemand wartet: Ohne sie bliebe ein Test grün, dessen Moment nie kam.
func (s *suite) checkBlockedBy(t *testing.T, ctx context.Context, observer *pgx.Conn, name string, blockerPID uint32, done chan string) uint32 {
	t.Helper()
	waiterPID := waitBlockedBy(t, ctx, observer, blockerPID, done)
	s.check(t, name, "1", boolText(waiterPID != 0))
	return waiterPID
}

// countDeadlocks liefert, wie viele Deadlocks PostgreSQL in der Test-Datenbank gezählt hat. Eine
// Verbindung meldet ihre Zahlen spätestens beim Schließen, deshalb schließt der Helfer zuerst die
// des Pools (er baut sie bei Bedarf neu auf) und wartet, bis neben observer nur noch ownCount
// eigene Verbindungen des Tests offen sind.
func (s *suite) countDeadlocks(t *testing.T, ctx context.Context, observer *pgx.Conn, ownCount int) int64 {
	t.Helper()
	deadline := time.Now().Add(lockWaitTimeout)
	for {
		s.db.Reset()
		var otherCount int
		if err := observer.QueryRow(ctx, `SELECT count(*)::int FROM pg_stat_activity
			WHERE datname = current_database() AND backend_type = 'client backend' AND pid <> pg_backend_pid()`).Scan(&otherCount); err != nil {
			t.Fatalf("offene verbindungen zählen: %v", err)
		}
		if otherCount <= ownCount {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("nach %s sind noch %d verbindungen zur test-datenbank offen", lockWaitTimeout, otherCount)
		}
		time.Sleep(lockPollInterval)
	}
	var deadlockCount int64
	if err := observer.QueryRow(ctx, "SELECT deadlocks FROM pg_stat_database WHERE datname = current_database()").Scan(&deadlockCount); err != nil {
		t.Fatalf("deadlocks zählen: %v", err)
	}
	return deadlockCount
}

// lockUser legt ein Konto mit bestätigter E-Mail-Adresse an und liefert seine ID.
func (s *suite) lockUser(t *testing.T, nickname string) int64 {
	t.Helper()
	return s.lockID(t, `INSERT INTO users (nickname, email, first_name, last_name, street, postal_code, city, birth_date, email_confirmed_at)
		VALUES ($1, lower($1) || '@sperren.example.org', 'Sperr', 'Folge', 'Weg 1', '49074', 'Osnabrück', '1990-01-01', now())
		RETURNING id`, nickname)
}

// lockEvent legt ein kommendes Event mit Eintritt an, dessen Orga auch an Turnieren teilnehmen
// darf, und meldet die Konten mit dem Status an. Die Zeilen liegen in der Reihenfolge der Konten.
func (s *suite) lockEvent(t *testing.T, name, status string, userIDs ...int64) int64 {
	t.Helper()
	eventID := s.lockID(t, `INSERT INTO events (name, starts_at, ends_at, max_participants, min_age, entry_fee_cents, can_orga_join_tournaments, max_tournament_tokens)
		VALUES ($1, date_trunc('hour', now()) + interval '30 days', date_trunc('hour', now()) + interval '32 days', 50, 0, 2000, true, 100)
		RETURNING id`, name)
	for _, userID := range userIDs {
		s.exec(t, "INSERT INTO event_attendees (event_id, user_id, status) VALUES ($1, $2, $3)", eventID, userID, status)
	}
	return eventID
}

// lockID führt ein INSERT … RETURNING id aus.
func (s *suite) lockID(t *testing.T, sql string, args ...any) int64 {
	t.Helper()
	id, err := strconv.ParseInt(s.queryText(t, sql, args...), 10, 64)
	if err != nil {
		t.Fatalf("keine ID von %q: %v", sql, err)
	}
	return id
}

// heldAttendee hält die Anmeldung eines Kontos.
func heldAttendee(eventID, userID int64) heldRow {
	return heldRow{"SELECT 1 FROM event_attendees WHERE event_id = $1 AND user_id = $2 FOR UPDATE", []any{eventID, userID}}
}

// ---------- Fälle ----------

// testLockOrder prüft die Sperrfolgen der Vorgänge, die sich nach Issue #200 blockieren konnten.
func (s *suite) testLockOrder(t *testing.T) {
	if s.adminClient == nil {
		t.Fatalf("admin-sitzung fehlt – bereich Setup & Login fehlgeschlagen")
	}
	s.testLocksEventDeletion(t)
	s.testLocksSeats(t)
	s.testLocksAccountDeletion(t)
	s.testLocksEmailConfirmation(t)
	s.testLocksReordering(t)
	s.testLocksTeamplan(t)
	s.testLocksCirculars(t)
	s.testLocksCircularSource(t)
	s.testLocksTournaments(t)
	s.testLocksLateRows(t)
	s.testLocksNotifications(t)
	s.testTeamChangeQueue(t)
	s.testLocksNotificationQueue(t)
	s.testLocksNews(t)
	s.testLocksMediaUsages(t)
	s.testLocksArticles(t)
	s.testLocksSite(t)
	s.testLocksSponsors(t)
	s.testLocksTeam(t)
	s.testLocksPayments(t)
	s.testLocksEvents(t)
	s.testLocksFreeEvents(t)
	s.testLocksAccounts(t)
	s.testLocksDeletedAccounts(t)
	s.testLocksNewSession(t)
}

// testLocksEventDeletion löscht ein Event, während Zahlung, Turnier und Teamplanung darin arbeiten.
func (s *suite) testLocksEventDeletion(t *testing.T) {
	deletion := func(eventID int64) lockSide {
		return lockSide{"Event löschen", func(ctx context.Context) string {
			return outcomeOf(events.NewStore(s.db).Delete(ctx, eventID))
		}}
	}
	eventCount := func(eventID int64) string {
		return s.queryText(t, "SELECT count(*) FROM events WHERE id=$1", eventID)
	}

	// Zahlung starten: sperrt die Anmeldungen und hängt dann die Zahlung an das Event
	payer, guest := s.lockUser(t, "SperrZahler"), s.lockUser(t, "SperrGast")
	paymentEventID := s.lockEvent(t, "Sperre Zahlung", "registered", payer, guest)
	started, deleted := s.crossLocks(t, heldAttendee(paymentEventID, guest),
		lockSide{"Zahlung starten", func(ctx context.Context) string {
			_, err := payments.NewStore(s.db).CreatePayment(ctx, payments.NewPayment{EventID: paymentEventID, PayerUserID: payer,
				AttendeeUserIDs: []int64{payer, guest}, EntryFeeCents: 2000, IsSandbox: true})
			return outcomeOf(err)
		}}, deletion(paymentEventID))
	s.check(t, "Zahlung und Event löschen enden beide", "ok|ok", started+"|"+deleted)
	s.check(t, "… das Event ist samt Zahlung weg", "0|0", eventCount(paymentEventID)+"|"+
		s.queryText(t, "SELECT count(*) FROM event_payments WHERE event_id=$1", paymentEventID))

	// Gegenrichtung: Das Löschen ist zuerst da, die Zahlung findet das Event nicht mehr
	payer, guest = s.lockUser(t, "SperrZahler2"), s.lockUser(t, "SperrGast2")
	paymentEventID = s.lockEvent(t, "Sperre Zahlung 2", "registered", payer, guest)
	deleted, started = s.crossLocks(t, heldAttendee(paymentEventID, guest), deletion(paymentEventID),
		lockSide{"Zahlung starten", func(ctx context.Context) string {
			_, err := payments.NewStore(s.db).CreatePayment(ctx, payments.NewPayment{EventID: paymentEventID, PayerUserID: payer,
				AttendeeUserIDs: []int64{payer, guest}, EntryFeeCents: 2000, IsSandbox: true})
			return strconv.FormatBool(errors.Is(err, payments.ErrEventNotFound))
		}})
	s.check(t, "Event löschen vor Zahlung: gelöscht, Event nicht gefunden", "ok|true", deleted+"|"+started)

	// Turnier-Anmeldung: sperrt das Turnier und dann die Anmeldung zum Event
	player, other := s.lockUser(t, "SperrSpieler"), s.lockUser(t, "SperrSpieler2")
	tournamentEventID := s.lockEvent(t, "Sperre Turnier", "orga", player, other)
	tournamentID := s.lockTournament(t, tournamentEventID, "Sperrturnier", 1)
	deleted, registered := s.crossLocks(t, heldAttendee(tournamentEventID, other), deletion(tournamentEventID),
		lockSide{"Turnier-Anmeldung", func(ctx context.Context) string {
			return strconv.FormatBool(errors.Is(tournaments.NewService(s.db, s.appLogger).Register(ctx, tournamentID, player), tournaments.ErrTournamentNotFound))
		}})
	s.check(t, "Event löschen und Turnier-Anmeldung: gelöscht, Turnier nicht gefunden", "ok|true", deleted+"|"+registered)
	s.check(t, "… das Event ist weg", "0", eventCount(tournamentEventID))

	// Teamplanung: sperrt die Planung und dann die Anmeldung zum Event
	helper, colleague := s.lockUser(t, "SperrHelfer"), s.lockUser(t, "SperrHelfer2")
	planEventID := s.lockEvent(t, "Sperre Teamplanung", "orga", helper, colleague)
	blockStart := s.lockTeamPlan(t, planEventID)
	deleted, ticked := s.crossLocks(t, heldAttendee(planEventID, colleague), deletion(planEventID),
		lockSide{"Anwesenheit eintragen", func(ctx context.Context) string {
			err := s.lockTeamplanService().SetPresence(ctx, planEventID, helper, blockStart, true)
			return strconv.FormatBool(errors.Is(err, teamplan.ErrPlanNotFound))
		}})
	s.check(t, "Event löschen und Anwesenheit: gelöscht, Planung nicht gefunden", "ok|true", deleted+"|"+ticked)
	s.check(t, "… das Event ist weg", "0", eventCount(planEventID))

	// Ticket: Beim Anlegen gibt es das Event noch, beim Speichern nicht mehr
	author, visitor := s.lockUser(t, "SperrMelder"), s.lockUser(t, "SperrBesucher")
	ticketEventID := s.lockEvent(t, "Sperre Ticket", "orga", visitor)
	deleted, created := s.crossLocks(t, heldAttendee(ticketEventID, visitor), deletion(ticketEventID),
		lockSide{"Ticket anlegen", func(ctx context.Context) string {
			_, err := s.lockSupport().CreateTicket(ctx, eventaccess.Viewer{UserID: author},
				support.TicketInput{Subject: "Sperrfolge", Body: "Frage zum Event", EventID: &ticketEventID})
			return outcomeOf(err)
		}})
	s.check(t, "Event löschen und Ticket anlegen: gelöscht, Event nicht gefunden", "ok|"+support.ErrEventNotFound.Error(), deleted+"|"+created)
	s.check(t, "… das Event ist weg, kein Ticket bleibt", "0|0", eventCount(ticketEventID)+"|"+
		s.queryText(t, "SELECT count(*) FROM support_tickets WHERE author_user_id=$1", author))
	s.exec(t, "DELETE FROM users WHERE id = ANY($1)", []int64{author, visitor})
}

// lockTournament legt ein Turnier in der Anmeldephase an, mit eigener Vorlage der Teamgröße.
func (s *suite) lockTournament(t *testing.T, eventID int64, name string, teamSize int) int64 {
	t.Helper()
	return s.lockID(t, `WITH template AS (INSERT INTO tournament_templates DEFAULT VALUES RETURNING id),
		template_version AS (
			INSERT INTO tournament_template_versions (template_id, version, name, rules, team_size, round_minutes)
			SELECT id, 1, $2, '', $3, 30 FROM template RETURNING id)
		INSERT INTO tournaments (event_id, template_version_id, name, starts_at, max_teams, token_cost)
		SELECT events.id, template_version.id, $2, events.starts_at + interval '2 hours', 16, 1
		FROM events, template_version WHERE events.id = $1
		RETURNING id`, eventID, name, teamSize)
}

// testLocksAccountDeletion löscht ein Konto, während es selbst noch etwas tut.
func (s *suite) testLocksAccountDeletion(t *testing.T) {
	// Support: Eine Antwort sperrt das Ticket und dann das Konto (Grenze der Antworten je Stunde)
	author := s.lockUser(t, "SperrFrager")
	ticketID := s.lockID(t, "INSERT INTO support_tickets (author_user_id, subject) VALUES ($1, 'Sperrfolge') RETURNING id", author)
	deleted, replied := s.crossLocks(t, s.heldRole(t, author), s.deleteAccount(t, author),
		lockSide{"Im Ticket antworten", func(ctx context.Context) string {
			_, err := s.lockSupport().AddPost(ctx, ticketID, author, support.PostByMember, "Noch eine Frage")
			return outcomeOf(err)
		}})
	s.check(t, "Konto löschen und Antwort im Ticket: gelöscht, Ticket nicht gefunden", "/admin/users|"+support.ErrNotFound.Error(), deleted+"|"+replied)
	s.check(t, "… Konto und Ticket sind weg", "0|0", s.countUser(t, author)+"|"+
		s.queryText(t, "SELECT count(*) FROM support_tickets WHERE id=$1", ticketID))

	s.testLocksReassignedTicket(t)
	s.testLocksTicketCategory(t)
	s.testLocksTicketDetails(t)

	// Zahlung: sperrt die Anmeldung und dann das Konto des Zahlers (Fremdschlüssel der Zahlung)
	payer := s.lockUser(t, "SperrBezahler")
	eventID := s.lockEvent(t, "Sperre Kontolöschung", "registered", payer)
	deleted, started := s.crossLocks(t, s.heldRole(t, payer), s.deleteAccount(t, payer),
		lockSide{"Zahlung starten", func(ctx context.Context) string {
			_, err := payments.NewStore(s.db).CreatePayment(ctx, payments.NewPayment{EventID: eventID, PayerUserID: payer,
				AttendeeUserIDs: []int64{payer}, EntryFeeCents: 2000, IsSandbox: true})
			return outcomeOf(err)
		}})
	s.check(t, "Konto löschen und Zahlung: gelöscht, nicht angemeldet", "/admin/users|"+payments.ErrNotRegistered.Error(), deleted+"|"+started)
	s.check(t, "… Konto weg, keine Zahlung", "0|0", s.countUser(t, payer)+"|"+
		s.queryText(t, "SELECT count(*) FROM event_payments WHERE event_id=$1", eventID))
}

// testLocksReassignedTicket löscht ein Konto, während ihm jemand ein Ticket wieder zuweist, das es sich früher selbst
// zugewiesen hatte. Im Verlauf steht es dann in einer Zeile doppelt (wer und an wen): Das Löschen schreibt die Zeile
// zweimal, und beim zweiten Mal prüft PostgreSQL auch ihren Verweis auf das Ticket – das hält das Zuweisen schon.
func (s *suite) testLocksReassignedTicket(t *testing.T) {
	author, former, current := s.lockUser(t, "SperrTicketAutorin"), s.lockUser(t, "SperrFruehererHelfer"), s.lockUser(t, "SperrTicketNachfolger")
	held := s.heldRole(t, former)
	s.exec(t, `INSERT INTO role_permissions (role_id, permission)
		SELECT role_id, unnest(ARRAY['management.access', 'support.manage']) FROM user_roles WHERE user_id = $1`, former)
	ticketID := s.lockID(t, "INSERT INTO support_tickets (author_user_id, subject, assignee_user_id) VALUES ($1, 'Sperre Zuweisung', $2) RETURNING id", author, current)
	s.exec(t, "INSERT INTO support_ticket_events (ticket_id, actor_user_id, action, assignee_user_id) VALUES ($1, $2, 'assigned', $2), ($1, $2, 'assigned', $3)",
		ticketID, former, current)
	deleted, assigned := s.crossLocks(t, held, s.deleteAccount(t, former),
		lockSide{"Ticket wieder zuweisen", func(ctx context.Context) string {
			_, err := s.lockSupport().SetAssignee(ctx, ticketID, current, &former)
			return outcomeOf(err)
		}})
	s.check(t, "Ticket einem gerade gelöschten Konto zuweisen: nicht zuweisbar", support.ErrAssigneeNotAllowed.Error(), assigned)
	s.check(t, "Konto löschen und Ticket wieder zuweisen: gelöscht, Ticket bleibt beim Nachfolger", "/admin/users|0|"+strconv.FormatInt(current, 10),
		deleted+"|"+s.countUser(t, former)+"|"+s.queryText(t, "SELECT assignee_user_id FROM support_tickets WHERE id=$1", ticketID))
}

// testLocksTicketCategory schreibt ein Ticket mit einer Kategorie, die gerade gelöscht wird: Das Formular meldet sie
// wie eine Kategorie, die es nicht gibt, statt mit 500.
func (s *suite) testLocksTicketCategory(t *testing.T) {
	author := s.lockUser(t, "SperrTicketKategorie")
	categoryID := s.lockID(t, "INSERT INTO support_categories (name, sort_order) VALUES ('Sperre Kategorie', 999) RETURNING id")
	created := s.duringDeletion(t, "DELETE FROM support_categories WHERE id = $1", categoryID, lockSide{"Ticket mit Kategorie", func(ctx context.Context) string {
		_, err := s.lockSupport().CreateTicket(ctx, eventaccess.Viewer{UserID: author}, support.TicketInput{Subject: "Sperre Kategorie", Body: "Hilfe", CategoryID: &categoryID})
		return outcomeOf(err)
	}})
	s.check(t, "Ticket mit gerade gelöschter Kategorie: gibt es nicht", support.ErrCategoryNotFound.Error(), created)
	s.exec(t, "DELETE FROM users WHERE id = $1", author)
}

// testLocksTicketDetails ordnet ein Ticket neu ein (Kategorie und Event zugleich), während das Konto der Autorin gesperrt
// ist. Damit hat die Einordnung nichts zu tun, sie wartet also nicht darauf. Schriebe sie das Ticket zweimal, prüfte
// PostgreSQL beim zweiten Mal auch den Verweis auf die Autorin, und zwar während das handelnde Konto schon gehalten wird: So
// verklemmte sie sich mit dem Löschen dieses Kontos und des Events.
func (s *suite) testLocksTicketDetails(t *testing.T) {
	author, actor := s.lockUser(t, "SperrEinordnungAutorin"), s.lockUser(t, "SperrEinordnungOrga")
	eventID := s.lockEvent(t, "Sperre Einordnung", "registered")
	categoryID := s.lockID(t, "INSERT INTO support_categories (name, sort_order) VALUES ('Sperre Einordnung', 999) RETURNING id")
	ticketID := s.lockID(t, "INSERT INTO support_tickets (author_user_id, subject) VALUES ($1, 'Sperre Einordnung') RETURNING id", author)

	ctx, cancel := context.WithTimeout(context.Background(), lockWaitTimeout)
	defer cancel()
	holder := s.connectForLocks(t, ctx)
	defer holder.Close(context.Background())
	holding, err := holder.Begin(ctx)
	if err != nil {
		t.Fatalf("transaktion beginnen: %v", err)
	}
	if _, err := holding.Exec(ctx, "SELECT 1 FROM users WHERE id = $1 FOR UPDATE", author); err != nil {
		t.Fatalf("konto sperren: %v", err)
	}
	_, err = s.lockSupport().SetDetails(ctx, ticketID, actor, &categoryID, &eventID)
	s.check(t, "Ticket einordnen wartet nicht auf das Konto der Autorin", "ok", outcomeOf(err))
	if err := holder.Close(context.Background()); err != nil {
		t.Fatalf("konto freigeben: %v", err)
	}
	s.check(t, "… Kategorie und Event stehen am Ticket und im Verlauf", "true|category_changed,event_changed", s.queryText(t, `
		SELECT (category_id = $2 AND event_id = $3)::text || '|' || (SELECT string_agg(action, ',' ORDER BY id) FROM support_ticket_events WHERE ticket_id = $1)
		FROM support_tickets WHERE id = $1`, ticketID, categoryID, eventID))
	s.exec(t, "DELETE FROM events WHERE id = $1", eventID)
	s.exec(t, "DELETE FROM support_categories WHERE id = $1", categoryID)
	s.exec(t, "DELETE FROM users WHERE id = ANY($1)", []int64{author, actor})
}

// deleteAccount löscht ein Konto wie Admin → Nutzer und liefert das Ziel der Weiterleitung.
func (s *suite) deleteAccount(t *testing.T, userID int64) lockSide {
	return lockSide{"Konto löschen", func(context.Context) string {
		return s.adminClient.deleteHTMX(t, "/admin/users/"+strconv.FormatInt(userID, 10)).header("HX-Redirect")
	}}
}

// countUser zählt die Konten mit dieser ID.
func (s *suite) countUser(t *testing.T, userID int64) string {
	t.Helper()
	return s.queryText(t, "SELECT count(*) FROM users WHERE id=$1", userID)
}

// heldRole gibt dem Konto eine Rolle und hält deren Zuordnung. Sie ist das Erste, was die Kaskade
// beim Löschen des Kontos entfernt: Wer darauf wartet, hat das Konto schon gesperrt.
func (s *suite) heldRole(t *testing.T, userID int64) heldRow {
	t.Helper()
	roleID := s.lockID(t, "INSERT INTO roles (name) SELECT 'Sperrrolle ' || nickname FROM users WHERE id = $1 RETURNING id", userID)
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", userID, roleID)
	return heldRow{"SELECT 1 FROM user_roles WHERE user_id = $1 FOR UPDATE", []any{userID}}
}

// testLocksEmailConfirmation öffnet den Bestätigungslink, während ein Administrator die Adresse
// von Hand bestätigt. Beide brauchen das Konto und seine Links.
func (s *suite) testLocksEmailConfirmation(t *testing.T) {
	userID := s.lockUser(t, "SperrPost")
	s.exec(t, "UPDATE users SET email_confirmed_at = NULL WHERE id = $1", userID)
	token, tokenHash, err := linktoken.New()
	if err != nil {
		t.Fatalf("token erzeugen: %v", err)
	}
	s.exec(t, `INSERT INTO email_confirmation_tokens (token_hash, user_id, email, purpose, expires_at)
		SELECT $1, id, email, 'notifications', now() + interval '1 hour' FROM users WHERE id = $2`, tokenHash, userID)
	service := emailconfirm.NewService(s.db, auth.NewStore(s.db), nil, s.appLogger)
	marked, confirmed := s.crossLocks(t, heldRow{"SELECT 1 FROM users WHERE id = $1 FOR UPDATE", []any{userID}},
		lockSide{"Von Hand bestätigen", func(ctx context.Context) string {
			_, err := service.MarkConfirmed(ctx, userID, "sperrpost@sperren.example.org")
			return outcomeOf(err)
		}},
		lockSide{"Link öffnen", func(ctx context.Context) string {
			_, err := service.Confirm(ctx, token, "")
			return outcomeOf(err)
		}})
	s.check(t, "Von Hand bestätigen und Link öffnen: bestätigt, Link verbraucht", "ok|"+emailconfirm.ErrTokenUsed.Error(), marked+"|"+confirmed)
	s.check(t, "… Adresse bestätigt, kein offener Link", "true|0", s.queryText(t, `
		SELECT (email_confirmed_at IS NOT NULL)::text || '|' || (SELECT count(*) FROM email_confirmation_tokens WHERE user_id = $1 AND used_at IS NULL)
		FROM users WHERE id = $1`, userID))
}

// testLocksReordering sortiert Artikel und Bilder eines Albums zweimal gleichzeitig um, mit
// entgegengesetztem Anfang der Liste.
func (s *suite) testLocksReordering(t *testing.T) {
	// Artikel: Jede Seite schreibt zuerst den genannten und dann alle übrigen
	articleIDs := make([]int64, 3)
	for i := range articleIDs {
		articleIDs[i] = s.lockID(t, "INSERT INTO articles (slug, title, position) VALUES ('sperre-' || $1::int, 'Sperrartikel', 1000 + $1::int) RETURNING id", i+1)
	}
	articleOrder := func(firstID int64) lockSide {
		return lockSide{"Artikel sortieren", func(ctx context.Context) string {
			return outcomeOf(articles.NewService(s.db, s.appLogger).Reorder(ctx, []int64{firstID}))
		}}
	}
	first, second := s.crossLocks(t, heldRow{"SELECT 1 FROM articles WHERE id = $1 FOR UPDATE", []any{articleIDs[1]}},
		articleOrder(articleIDs[0]), articleOrder(articleIDs[2]))
	s.check(t, "Artikel zweimal sortieren: beide gespeichert", "ok|ok", first+"|"+second)
	s.check(t, "… die zweite Reihenfolge gilt, ohne doppelte Position", "1|true", s.queryText(t,
		"SELECT (SELECT position FROM articles WHERE id = $1) || '|' || (count(*) = count(DISTINCT position))::text FROM articles", articleIDs[2]))
	s.exec(t, "DELETE FROM articles WHERE id = ANY($1)", articleIDs)

	// Galerie: dasselbe mit den Bildern eines Albums
	albumID, mediaIDs := s.lockAlbum(t, "Sperralbum", 1, 2, 3)
	imageOrder := func(firstID string) lockSide {
		return lockSide{"Bilder sortieren", func(ctx context.Context) string {
			return outcomeOf(gallery.NewService(s.db).Reorder(ctx, albumID, []string{firstID}))
		}}
	}
	first, second = s.crossLocks(t, heldRow{"SELECT 1 FROM gallery_items WHERE album_id = $1 AND media_id = $2 FOR UPDATE", []any{albumID, mediaIDs[1]}},
		imageOrder(mediaIDs[0]), imageOrder(mediaIDs[2]))
	s.check(t, "Bilder zweimal sortieren: beide gespeichert", "ok|ok", first+"|"+second)
	s.check(t, "… die zweite Reihenfolge gilt", "3,1,2", s.queryText(t,
		"SELECT string_agg(right(media_id::text, 1), ',' ORDER BY position) FROM gallery_items WHERE album_id = $1", albumID))
	s.exec(t, "DELETE FROM gallery_albums WHERE id = $1", albumID)
	s.exec(t, "DELETE FROM media WHERE id::text = ANY($1)", mediaIDs)

	s.testLocksTeamOrder(t)
	s.testLocksAlbumDeletion(t)
}

// testLocksTeamOrder sortiert die Teammitglieder zweimal gleichzeitig, mit entgegengesetzter Liste.
func (s *suite) testLocksTeamOrder(t *testing.T) {
	restoreTeamOrder := s.keepTeamOrder(t)
	roleID := s.lockID(t, "INSERT INTO roles (name, is_team) VALUES ('Sperrteam', true) RETURNING id")
	memberIDs := []int64{s.lockUser(t, "SperrTeam1"), s.lockUser(t, "SperrTeam2"), s.lockUser(t, "SperrTeam3")}
	for _, memberID := range memberIDs {
		s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", memberID, roleID)
	}
	for _, memberID := range memberIDs[:2] { // das dritte Mitglied hat noch keine Zeile
		s.exec(t, "INSERT INTO team_profiles (user_id) VALUES ($1)", memberID)
	}
	teamOrder := func(orderedIDs ...int64) lockSide {
		return lockSide{"Team sortieren", func(ctx context.Context) string {
			return outcomeOf(team.NewService(s.db).Reorder(ctx, orderedIDs))
		}}
	}
	first, second := s.crossLocks(t, heldRow{"SELECT 1 FROM team_profiles WHERE user_id = $1 FOR UPDATE", []any{memberIDs[1]}},
		teamOrder(memberIDs[0], memberIDs[1], memberIDs[2]), teamOrder(memberIDs[2], memberIDs[1], memberIDs[0]))
	s.check(t, "Team zweimal sortieren: beide gespeichert", "ok|ok", first+"|"+second)
	s.check(t, "… die zweite Reihenfolge gilt, auch für das Mitglied ohne Zeile", "3,2,1", s.queryText(t, `
		SELECT string_agg(right(nickname, 1), ',' ORDER BY position) FROM team_profiles JOIN users ON id = user_id WHERE user_id = ANY($1)`, memberIDs))

	s.exec(t, "DELETE FROM users WHERE id = ANY($1)", memberIDs)
	s.exec(t, "DELETE FROM roles WHERE id = $1", roleID)
	restoreTeamOrder()
}

// testLocksAlbumDeletion löscht ein Album, während jemand seine Bilder sortiert. Die Bilder sind in
// umgekehrter Reihenfolge gespeichert: Das Löschen geht sie so durch, das Sortieren nach ihrer ID.
func (s *suite) testLocksAlbumDeletion(t *testing.T) {
	albumID, mediaIDs := s.lockAlbum(t, "Sperralbum weg", 3, 2, 1)
	deleted, sorted := s.crossLocks(t,
		heldRow{"SELECT 1 FROM gallery_items WHERE album_id = $1 AND right(media_id::text, 1) = '2' FOR UPDATE", []any{albumID}},
		lockSide{"Album löschen", func(ctx context.Context) string {
			return outcomeOf(gallery.NewService(s.db).Delete(ctx, albumID))
		}},
		lockSide{"Bilder sortieren", func(context.Context) string {
			return s.adminClient.postHTMX(t, "/admin/gallery/"+strconv.FormatInt(albumID, 10)+"/order", url.Values{"order": mediaIDs}).code()
		}})
	s.check(t, "Album löschen und Bilder sortieren: gelöscht, Album nicht gefunden", "ok|404", deleted+"|"+sorted)
	s.check(t, "… Album und Zuordnungen sind weg", "0|0", s.queryText(t, `
		SELECT (SELECT count(*) FROM gallery_albums WHERE id = $1) || '|' || (SELECT count(*) FROM gallery_items WHERE album_id = $1)`, albumID))
	s.exec(t, "DELETE FROM gallery_albums WHERE id = $1", albumID)
	s.exec(t, "DELETE FROM media WHERE id::text = ANY($1)", mediaIDs)

	s.testLocksAlbumImages(t)
	s.testLocksAlbumCover(t)
	s.testLocksAlbumSaving(t)
}

// testLocksAlbumImages entfernt ein Bild aus einem Album und fügt eines hinzu, während das Album
// gelöscht wird. Beide ändern die Zuordnung und das Album selbst.
func (s *suite) testLocksAlbumImages(t *testing.T) {
	albumDeletion := func(albumID int64) lockSide {
		return lockSide{"Album löschen", func(ctx context.Context) string {
			return outcomeOf(gallery.NewService(s.db).Delete(ctx, albumID))
		}}
	}
	heldImage := func(albumID int64, mediaID string) heldRow {
		return heldRow{"SELECT 1 FROM gallery_items WHERE album_id = $1 AND media_id = $2 FOR UPDATE", []any{albumID, mediaID}}
	}
	albumCount := func(albumID int64) string {
		return s.queryText(t, "SELECT count(*) FROM gallery_albums WHERE id = $1", albumID)
	}

	// Entfernen: Es wartet zuerst auf das Bild, das Löschen des Albums stellt sich dahinter an
	albumID, mediaIDs := s.lockAlbum(t, "Sperralbum Entfernen", 1, 2)
	removed, deleted := s.crossLocks(t, heldImage(albumID, mediaIDs[0]),
		lockSide{"Bild entfernen", func(ctx context.Context) string {
			return outcomeOf(gallery.NewService(s.db).RemoveItem(ctx, albumID, mediaIDs[0]))
		}}, albumDeletion(albumID))
	s.check(t, "Bild entfernen und Album löschen: beides gespeichert", "ok|ok", removed+"|"+deleted)
	s.check(t, "… das Album ist weg", "0", albumCount(albumID))
	s.exec(t, "DELETE FROM gallery_albums WHERE id = $1", albumID)
	s.exec(t, "DELETE FROM media WHERE id::text = ANY($1)", mediaIDs)

	// Hinzufügen: Das Album ist schon so gut wie gelöscht
	albumID, mediaIDs = s.lockAlbum(t, "Sperralbum Hinzufügen", 1, 2)
	s.exec(t, "DELETE FROM gallery_items WHERE album_id = $1 AND media_id = $2", albumID, mediaIDs[1])
	deleted, added := s.crossLocks(t, heldImage(albumID, mediaIDs[0]), albumDeletion(albumID),
		lockSide{"Bild hinzufügen", func(context.Context) string {
			return s.adminClient.postHTMX(t, "/admin/gallery/"+strconv.FormatInt(albumID, 10)+"/items", url.Values{"media_id": {mediaIDs[1]}}).code()
		}})
	s.check(t, "Album löschen und Bild hinzufügen: gelöscht, Album nicht gefunden", "ok|404", deleted+"|"+added)
	s.check(t, "… das Album ist weg", "0", albumCount(albumID))
	s.exec(t, "DELETE FROM gallery_albums WHERE id = $1", albumID)
	s.exec(t, "DELETE FROM media WHERE id::text = ANY($1)", mediaIDs)
}

// lockAlbum legt ein Album mit einem Bild je Nummer an, gespeichert in dieser Reihenfolge, und
// liefert die IDs; die Nummer ist die letzte Stelle der Bild-ID.
func (s *suite) lockAlbum(t *testing.T, title string, numbers ...int) (albumID int64, mediaIDs []string) {
	t.Helper()
	albumID = s.lockID(t, "INSERT INTO gallery_albums (title) VALUES ($1) RETURNING id", title)
	for i, number := range numbers {
		mediaID := "00000000-0000-4000-8000-00000000020" + strconv.Itoa(number)
		s.exec(t, `INSERT INTO media (id, filename, content_type, size, width, height, web_content_type, web_size, thumbnail_content_type, thumbnail_size, sha256)
			VALUES ($1, 'sperre.png', 'image/png', 1, 1, 1, 'image/webp', 1, 'image/webp', 1, md5($2) || md5($2))`, mediaID, mediaID)
		s.exec(t, "INSERT INTO gallery_items (album_id, media_id, position) VALUES ($1, $2, $3)", albumID, mediaID, i+1)
		mediaIDs = append(mediaIDs, mediaID)
	}
	return albumID, mediaIDs
}

// testLocksNotifications reiht Benachrichtigungen an ein Konto ein, das gerade gelöscht wird. Das
// Löschen hält den Gegenstand der Nachricht und braucht danach das Konto, die neue Zeile verweist
// auf beide. Die Anmeldung zum Event hält das Löschen zwischen Gegenstand und Konto an.
func (s *suite) testLocksNotifications(t *testing.T) {
	service := s.lockMailNotifications(t)
	messageCount := func(subjectColumn string, subjectID int64) string {
		return s.queryText(t, "SELECT count(*) FROM notification_messages WHERE "+subjectColumn+" = $1", subjectID)
	}

	// Turnier: Das Konto ist neuer Captain eines Teams
	captain := s.lockUser(t, "SperrNachricht1")
	s.exec(t, "INSERT INTO notification_preferences (user_id, topic, channel, is_enabled) VALUES ($1, 'tournaments', 'email', true)", captain)
	eventID := s.lockEvent(t, "Sperre Nachricht Turnier", "paid", captain)
	tournamentID := s.lockTournament(t, eventID, "Sperre Nachricht", 2)
	teamID := s.lockID(t, "INSERT INTO tournament_teams (tournament_id, name, captain_user_id, join_password) VALUES ($1, 'Nachricht', $2, 'geheim') RETURNING id", tournamentID, captain)
	s.exec(t, "INSERT INTO tournament_entries (tournament_id, team_id, event_id, user_id, tokens_paid) VALUES ($1, $2, $3, $4, 1)", tournamentID, teamID, eventID, captain)
	teamChange := func(kind tournaments.TeamChangeKind, tournamentID, teamID int64, userIDs ...int64) lockSide {
		return lockSide{"Turnier-Benachrichtigung", func(ctx context.Context) string {
			return outcomeOf(service.QueueTournamentTeamChange(ctx, tournaments.TeamChange{Kind: kind,
				TournamentID: tournamentID, TeamID: teamID, TeamName: "Nachricht", AffectedUserIDs: userIDs, ChangedAt: time.Now()}))
		}}
	}
	deleted, queued := s.crossLocks(t, heldAttendee(eventID, captain), s.deleteAccount(t, captain),
		teamChange(tournaments.TeamChangeCaptainAssigned, tournamentID, teamID, captain))
	s.check(t, "Konto löschen und Turnier-Benachrichtigung: gelöscht, Empfänger übersprungen", "/admin/users|ok", deleted+"|"+queued)
	s.check(t, "… keine Nachricht bleibt", "0", messageCount("tournament_id", tournamentID))
	s.testLocksReplacedMessage(t, teamChange)

	// Ticket: Das Konto bekommt eine Antwort der Orga
	author := s.lockUser(t, "SperrNachricht2")
	eventID = s.lockEvent(t, "Sperre Nachricht Ticket", "paid", author)
	ticketID := s.lockID(t, "INSERT INTO support_tickets (author_user_id, subject) VALUES ($1, 'Nachricht') RETURNING id", author)
	postID := s.lockID(t, "INSERT INTO support_ticket_posts (ticket_id, body) VALUES ($1, 'Antwort') RETURNING id", ticketID)
	deleted, _ = s.crossLocks(t, heldAttendee(eventID, author), s.deleteAccount(t, author),
		lockSide{"Ticket-Benachrichtigung", func(ctx context.Context) string {
			service.QueueTicketMessages(ctx, support.TicketChange{Kind: support.ChangeStaffReplied,
				Ticket: support.Ticket{ID: ticketID, AuthorUserID: author}, Post: &support.Post{ID: postID}})
			return "" // Fehler stehen nur im Log
		}})
	s.check(t, "Konto löschen und Ticket-Benachrichtigung: gelöscht, keine Nachricht bleibt", "/admin/users|0", deleted+"|"+messageCount("ticket_id", ticketID))

	// Zahlung: Das Konto hat den Eintritt bezahlt
	payer := s.lockUser(t, "SperrNachricht3")
	eventID = s.lockEvent(t, "Sperre Nachricht Zahlung", "paid", payer)
	paymentID := s.lockID(t, `INSERT INTO event_payments (event_id, payer_user_id, amount_cents, is_sandbox, status, paypal_order_id, paypal_capture_id, completed_at)
		VALUES ($1, $2, 2000, true, 'completed', 'SPERRORDER1', 'SPERRCAPTURE1', now()) RETURNING id`, eventID, payer)
	s.exec(t, "INSERT INTO event_payment_shares (payment_id, event_id, user_id, amount_cents, status) VALUES ($1, $2, $3, 2000, 'completed')", paymentID, eventID, payer)
	deleted, _ = s.crossLocks(t, heldAttendee(eventID, payer), s.deleteAccount(t, payer),
		lockSide{"Zahlungs-Benachrichtigung", func(ctx context.Context) string {
			service.QueueEventPayment(ctx, payments.PaymentChange{Kind: payments.ChangeCompleted, EventID: eventID, PaymentID: paymentID, PayerUserID: payer})
			return ""
		}})
	s.check(t, "Konto löschen und Zahlungs-Benachrichtigung: gelöscht, keine Nachricht bleibt", "/admin/users|0", deleted+"|"+messageCount("event_id", eventID))
}

// testLocksReplacedMessage reiht eine Team-Änderung an ein Konto ein, das schon eine wartende Nachricht zu diesem Turnier
// hat, aber nicht mehr eingetragen ist: Das Löschen des Kontos hält das Turnier dann nicht vorher fest. Es nimmt das Konto
// und per Kaskade die alte Nachricht, das Einreihen ersetzt die alte Nachricht und verweist mit der neuen auf das Konto.
// Danach ist jeweils etwas, worauf die Nachricht verweist, beim Einreihen schon weg.
func (s *suite) testLocksReplacedMessage(t *testing.T,
	teamChange func(kind tournaments.TeamChangeKind, tournamentID, teamID int64, userIDs ...int64) lockSide) {
	captain, former := s.teamChangeAccount(t, "SperrErsetzen1"), s.teamChangeAccount(t, "SperrErsetzen2")
	eventID := s.lockEvent(t, "Sperre Nachricht ersetzen", "paid", captain)
	tournamentID := s.lockTournament(t, eventID, "Sperre ersetzen", 2)
	newTeam := func(name string) int64 {
		return s.lockID(t, "INSERT INTO tournament_teams (tournament_id, name, captain_user_id, join_password) VALUES ($1, $2, $3, 'geheim') RETURNING id", tournamentID, name, captain)
	}
	teamID := newTeam("Ersetzen")
	waitingID := s.lockID(t, `INSERT INTO notification_messages (channel, kind, recipient_user_id, tournament_id, team_id, team_name, created_at, expires_at)
		VALUES ('email', 'tournament_member_removed', $1, $2, $3, 'Ersetzen', now() - interval '1 minute', now() + interval '1 hour') RETURNING id`, former, tournamentID, teamID)
	recipients := func() string {
		return s.queryText(t, "SELECT string_agg(recipient_user_id::text, ',') FROM notification_messages WHERE tournament_id = $1", tournamentID)
	}
	queued, deleted := s.crossLocks(t, heldRow{"SELECT 1 FROM notification_messages WHERE id = $1 FOR UPDATE", []any{waitingID}},
		teamChange(tournaments.TeamChangeCaptainAssigned, tournamentID, teamID, former), s.deleteAccount(t, former))
	s.check(t, "Team-Änderung einreihen und Konto löschen enden beide, keine Nachricht bleibt", "ok|/admin/users|", queued+"|"+deleted+"|"+recipients())

	// Einer von zwei Empfängern verschwindet beim Einreihen: Der andere erfährt es trotzdem
	gone := s.teamChangeAccount(t, "SperrErsetzen3")
	s.check(t, "Empfänger beim Einreihen gelöscht: übersprungen", "ok",
		s.duringDeletion(t, "DELETE FROM users WHERE id = $1", gone, teamChange(tournaments.TeamChangeCaptainAssigned, tournamentID, teamID, gone, captain)))
	s.check(t, "… der andere bekommt seine Nachricht", strconv.FormatInt(captain, 10), recipients())

	// Das Team wird aufgelöst (wie im Store unter der Sperre des Turniers), bevor die Nachricht eingereiht ist: Wer entfernt
	// wurde, erfährt es trotzdem (die neue Nachricht ersetzt die wartende), einen neuen Kapitän gibt es ohne Team nicht
	oneMessage := strconv.FormatInt(captain, 10)
	for _, gone := range []struct {
		kind             tournaments.TeamChangeKind
		wantRecipients   string
		wantDroppedCount string
	}{
		{tournaments.TeamChangeMemberRemoved, oneMessage + "," + oneMessage, "1"},
		{tournaments.TeamChangeCaptainAssigned, oneMessage + "," + oneMessage, "1"}, // unverändert: nichts Neues
	} {
		goneTeamID := newTeam(string(gone.kind))
		s.check(t, "Team beim Einreihen aufgelöst ("+string(gone.kind)+"): kein Fehler", "ok",
			s.duringDeletion(t, deleteTeamSQL, goneTeamID, teamChange(gone.kind, tournamentID, goneTeamID, captain)))
		s.check(t, "… Nachrichten und davon ersetzte", gone.wantRecipients+"|"+gone.wantDroppedCount, recipients()+"|"+
			s.queryText(t, "SELECT count(*) FROM notification_messages WHERE tournament_id = $1 AND dropped_reason <> ''", tournamentID))
	}

	// Das ganze Turnier ist weg
	s.check(t, "Turnier beim Einreihen gelöscht: kein Fehler", "ok", s.duringDeletion(t, "DELETE FROM tournaments WHERE id = $1", tournamentID,
		teamChange(tournaments.TeamChangeDissolved, tournamentID, teamID, captain)))
	s.check(t, "… und keine Nachricht", "", recipients())
}

// lockMailNotifications baut den Kern der Benachrichtigungen mit eingeschaltetem E-Mail-Kanal, dessen
// Mailserver es nicht gibt: Er reiht nur ein.
func (s *suite) lockMailNotifications(t *testing.T) *notifications.Service {
	t.Helper()
	return s.lockMailNotificationsAt(t, "mail.sperren.example.org", 25)
}

// lockMailNotificationsAt ist lockMailNotifications mit dem Mailserver unter dieser Adresse (ohne Verschlüsselung
// und Anmeldung). Der Mailserver der laufenden App bleibt, wie er ist: Die Einstellung steht nur kurz in der
// Datenbank, bis der eigene Dienst sie gelesen hat.
func (s *suite) lockMailNotificationsAt(t *testing.T, host string, port int) *notifications.Service {
	t.Helper()
	const columns = "is_enabled, host, port, encryption, username, password_encrypted, from_address"
	s.exec(t, "CREATE TABLE lock_mail_settings AS SELECT "+columns+" FROM mail_settings WHERE id = 1")
	s.exec(t, `UPDATE mail_settings SET is_enabled = true, host = $1, port = $2, encryption = 'none', username = '', password_encrypted = '',
		from_address = 'respawn@sperren.example.org' WHERE id = 1`, host, port)
	mailService, err := mail.Load(context.Background(), s.db, s.lockSecretBox(t), mail.Site{PublicURL: lockMailServer{}.PublicURL}, s.appLogger)
	s.exec(t, "UPDATE mail_settings SET ("+columns+") = (SELECT "+columns+" FROM lock_mail_settings) WHERE id = 1")
	s.exec(t, "DROP TABLE lock_mail_settings")
	if err != nil {
		t.Fatalf("mailserver laden: %v", err)
	}
	service, _ := s.lockNotifications()
	service.UseEmail(mailService)
	return service
}

// lockSecretBox liefert den Schlüsselkasten, mit dem auch die App ihre Einstellungen verschlüsselt.
func (s *suite) lockSecretBox(t *testing.T) *secrets.Box {
	t.Helper()
	box, err := secrets.New(testSecretKey)
	if err != nil {
		t.Fatalf("schlüssel: %v", err)
	}
	return box
}
