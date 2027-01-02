//go:build e2e

// Lesen in der Transaktion: Was ein Store angelegt oder geändert hat, liefert er auch dann zurück, wenn es jemand gleich nach
// dem Speichern löscht. Läse er den Datensatz erst nach dem Commit, hieße die Antwort „gibt es nicht“, obwohl gespeichert wurde.

package e2e

import (
	"context"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/eventaccess"
	"respawn/internal/events"
	"respawn/internal/support"
)

// deletedAfterCommit ruft action mit einem eigenen Pool auf und löscht den Datensatz direkt nach ihrem Commit: Der Pool hat
// nur eine Verbindung, und bevor sie nach der Transaktion wieder frei ist, läuft auf ihr deletion. Eine weitere Abfrage von
// action käme also immer zu spät. Geliefert wird das Ergebnis von action, bei einem Fehler dessen Text.
//
// Das Löschen läuft bei jeder Freigabe der Verbindung. action darf davor also nichts außerhalb ihrer Transaktion tun; deshalb
// rufen die Tests den Store direkt auf.
func (s *suite) deletedAfterCommit(t *testing.T, name string, action func(ctx context.Context, db *pgxpool.Pool) (string, error), deletion string, argument any) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), lockSideTimeout)
	defer cancel()
	poolConfig, err := pgxpool.ParseConfig(s.appConfig.DatabaseURL)
	if err != nil {
		t.Fatalf("adresse der test-datenbank: %v", err)
	}
	var deletedCount atomic.Int64
	poolConfig.MaxConns = 1
	poolConfig.AfterRelease = func(connection *pgx.Conn) bool {
		result, err := connection.Exec(ctx, deletion, argument)
		if err != nil {
			t.Errorf("FAIL [%s] %s: nach dem Speichern löschen: %v", s.section, name, err)
		}
		deletedCount.Add(result.RowsAffected())
		return true
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		t.Fatalf("eigenen pool öffnen: %v", err)
	}
	saved, err := action(ctx, pool)
	pool.Close() // wartet, bis das Löschen durch ist
	s.check(t, name+": gleich danach gelöscht", "1", strconv.FormatInt(deletedCount.Load(), 10))
	if err != nil {
		return err.Error()
	}
	return saved
}

// testReadsAfterCommitOfEvents legt ein Event an und ändert eines; beide verschwinden gleich nach dem Speichern.
func (s *suite) testReadsAfterCommitOfEvents(t *testing.T) {
	eventID := s.lockEvent(t, "Sperre Lesen", "registered")
	input := s.eventInput(t, eventID)
	input.Name = "Sperre Lesen neu"
	s.check(t, "Event anlegen: liefert das Event, auch wenn es gleich danach gelöscht wird", input.Name,
		s.deletedAfterCommit(t, "Event anlegen", func(ctx context.Context, db *pgxpool.Pool) (string, error) {
			event, err := events.NewStore(db).Create(ctx, input)
			return event.Name, err
		}, "DELETE FROM events WHERE name = $1", input.Name))
	input.Name = "Sperre Lesen geändert"
	loadedUpdatedAt := s.eventUpdatedAt(t, eventID)
	s.check(t, "Event ändern: liefert das Event, auch wenn es gleich danach gelöscht wird", input.Name,
		s.deletedAfterCommit(t, "Event ändern", func(ctx context.Context, db *pgxpool.Pool) (string, error) {
			event, _, err := events.NewStore(db).Update(ctx, eventID, loadedUpdatedAt, input)
			return event.Name, err
		}, "DELETE FROM events WHERE id = $1", eventID))
}

// testReadsAfterCommitOfTickets schreibt und ändert Tickets, die gleich nach dem Speichern gelöscht werden.
func (s *suite) testReadsAfterCommitOfTickets(t *testing.T) {
	author, assignee := s.lockUser(t, "SperrLesenAutorin"), s.lockUser(t, "SperrLesenOrga")
	member := eventaccess.Viewer{UserID: author}
	categoryID := s.lockID(t, "INSERT INTO support_categories (name, sort_order) VALUES ('Sperre Lesen', 999) RETURNING id")

	s.check(t, "Ticket anlegen: liefert Ticket und Beitrag, auch wenn es gleich danach gelöscht wird", "Sperre Lesen|Frage",
		s.deletedAfterCommit(t, "Ticket anlegen", func(ctx context.Context, db *pgxpool.Pool) (string, error) {
			ticket, post, err := support.NewStore(db).CreateTicket(ctx, member, support.TicketInput{Subject: "Sperre Lesen", Body: "Frage"})
			return ticket.Subject + "|" + post.Body, err
		}, "DELETE FROM support_tickets WHERE author_user_id = $1", author))

	for _, change := range []struct {
		name, want string
		run        func(ctx context.Context, store *support.Store, ticketID int64) (string, error)
	}{
		{"Im Ticket antworten", "SperrLesenAutorin|Antwort", func(ctx context.Context, store *support.Store, ticketID int64) (string, error) {
			ticket, post, err := store.AddPost(ctx, ticketID, author, support.PostByMember, "Antwort")
			return ticket.AuthorNickname + "|" + post.Body, err
		}},
		{"Status setzen", support.StatusWaiting, func(ctx context.Context, store *support.Store, ticketID int64) (string, error) {
			ticket, err := store.SetStatus(ctx, ticketID, assignee, support.StatusWaiting)
			return ticket.Status, err
		}},
		{"Eigenes Ticket schließen", support.StatusClosed, func(ctx context.Context, store *support.Store, ticketID int64) (string, error) {
			ticket, err := store.CloseOwnTicket(ctx, member, ticketID)
			return ticket.Status, err
		}},
		{"Ticket zuweisen", "SperrLesenOrga|true", func(ctx context.Context, store *support.Store, ticketID int64) (string, error) {
			ticket, isChanged, err := store.SetAssignee(ctx, ticketID, assignee, &assignee)
			return ticket.AssigneeNickname + "|" + strconv.FormatBool(isChanged), err
		}},
		{"Ticket einordnen", "Sperre Lesen", func(ctx context.Context, store *support.Store, ticketID int64) (string, error) {
			ticket, err := store.SetDetails(ctx, ticketID, assignee, &categoryID, nil)
			return ticket.CategoryName, err
		}},
	} {
		ticketID := s.lockID(t, "INSERT INTO support_tickets (author_user_id, subject) VALUES ($1, 'Sperre Lesen') RETURNING id", author)
		s.check(t, change.name+": liefert das Ticket, auch wenn es gleich danach gelöscht wird", change.want,
			s.deletedAfterCommit(t, change.name, func(ctx context.Context, db *pgxpool.Pool) (string, error) {
				return change.run(ctx, support.NewStore(db), ticketID)
			}, "DELETE FROM support_tickets WHERE id = $1", ticketID))
	}
	s.exec(t, "DELETE FROM support_categories WHERE id = $1", categoryID)
	s.exec(t, "DELETE FROM users WHERE id = ANY($1)", []int64{author, assignee})
}

// testReadsForAnswer löscht das Event oder das Konto, nachdem eine Seite gespeichert hat, aber bevor sie für ihre Antwort
// neu liest: Die Antwort heißt „gibt es nicht“ und nicht „etwas ist schiefgelaufen“.
func (s *suite) testReadsForAnswer(t *testing.T) {
	const deleteEvent, deleteUser = "DELETE FROM events WHERE id = $1", "DELETE FROM users WHERE id = $1"
	const email = "lesen@sperren.example.org"
	s.registerPlayer(t, "SperrLesenMitglied", email)
	member, memberID := s.loginPlayer(t, email), s.lockID(t, "SELECT id FROM users WHERE email = $1", email)
	memberPath := "/attendees/" + strconv.FormatInt(memberID, 10)

	// Alle diese Seiten laden nach dem Speichern das Event neu, mit dem Namen seiner Location
	for _, change := range []struct {
		name string
		send func(eventID string) response
	}{
		{"Selbst abmelden", func(eventID string) response { return member.deleteHTMX(t, "/events/"+eventID+"/attendance") }},
		{"Status durch die Orga", func(eventID string) response {
			return s.adminClient.postHTMX(t, "/management/events/"+eventID+memberPath+"/status", formValues("status", "paid"))
		}},
		{"Abmelden durch die Orga", func(eventID string) response {
			return s.adminClient.deleteHTMX(t, "/management/events/"+eventID+memberPath)
		}},
		{"Bezahlen an der Kasse", func(eventID string) response {
			return s.adminClient.postHTMX(t, checkInURL(eventID)+memberPath+"/paid", nil)
		}},
	} {
		eventID := s.lockEvent(t, "Sperre Antwort", "registered", memberID)
		s.check(t, change.name+", danach wird das Event gelöscht: gibt es nicht", eventGone,
			s.deletedBeforeRead(t, heldAttendee(eventID, memberID), "locations", deleteEvent, eventID,
				lockSide{change.name, func(context.Context) string { return codeAndError(change.send(strconv.FormatInt(eventID, 10))) }}))
	}

	// Seiten, die nur lesen: Nach dem Event kommt etwas anderes, danach laden die Sitzplätze das Event noch einmal
	for _, page := range []struct{ name, address, table string }{
		{"Seite des Events", "/events/", "tournaments"},
		{"Verwaltung des Events", "/management/events/", "team_plans"},
	} {
		eventID := s.lockEvent(t, "Sperre Antwort", "registered", memberID)
		s.check(t, page.name+", während das Event gelöscht wird: gibt es nicht", "404|1",
			s.deletedBeforeRead(t, heldRow{}, page.table, deleteEvent, eventID, lockSide{page.name, func(context.Context) string {
				answer := s.adminClient.get(t, page.address+strconv.FormatInt(eventID, 10))
				return answer.code() + "|" + has(answer.Body, strings.TrimPrefix(eventGone, "404 "))
			}}))
	}

	// Die Karte an der Kasse lädt erst das Konto mit seinen Rollen und dann die Notiz
	eventID := s.lockEvent(t, "Sperre Antwort", "registered", memberID)
	s.check(t, "Notiz an der Kasse, danach wird das Konto gelöscht: gibt es nicht", accountGone,
		s.deletedBeforeRead(t, heldRow{"SELECT 1 FROM users WHERE id = $1 FOR UPDATE", []any{memberID}}, "roles", deleteUser, memberID,
			s.deskPost(t, "Notiz an der Kasse", eventID, memberID, "internal-note", formValues("internal_note", "Hausverbot"))))
	s.exec(t, "DELETE FROM events WHERE id = $1", eventID)

	// Die Seite eines Kontos lädt erst das Konto mit seinen Rollen und danach die interne Notiz
	pageAndError := func(answer response) string { return answer.code() + "|" + has(answer.Body, "Nicht gefunden.") }
	memberID = s.lockUser(t, "SperrLesenKonto")
	s.check(t, "Seite eines Kontos, während es gelöscht wird: gibt es nicht", "404|1",
		s.deletedOnSecondRead(t, "roles", deleteUser, memberID, lockSide{"Seite eines Kontos", func(context.Context) string {
			return pageAndError(s.adminClient.get(t, "/admin/users/"+strconv.FormatInt(memberID, 10)))
		}}))
	memberID = s.lockUser(t, "SperrLesenKonto")
	userPath := "/admin/users/" + strconv.FormatInt(memberID, 10)
	takenNickname := withValues(profileForm("Chef", "sperrlesenkonto@sperren.example.org"), "is_active", "on", "form_version", s.adminClient.formVersion(t, userPath))
	s.check(t, "Konto speichern, Nickname vergeben, danach wird es gelöscht: gibt es nicht", "404|1",
		s.deletedBeforeRead(t, heldRow{"SELECT 1 FROM users WHERE id = $1 FOR UPDATE", []any{memberID}}, "roles", deleteUser, memberID,
			lockSide{"Konto speichern", func(context.Context) string { return pageAndError(s.adminClient.post(t, userPath, takenNickname)) }}))
}

// deletedOnSecondRead löscht die Zeile id, wenn action die Tabelle table zum zweiten Mal liest: Jede Seite lädt zuerst das angemeldete Konto
// mit seinen Rollen, erst danach ihr eigenes. Eine Sperre hält das erste Lesen auf, bis die zweite dahinter ansteht; die bekommt die
// Tabelle gleich danach, und das zweite Lesen wartet auf sie.
func (s *suite) deletedOnSecondRead(t *testing.T, table, deletion string, id int64, action lockSide) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	observer, first, second := s.connectForLocks(t, ctx), s.connectForLocks(t, ctx), s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	defer first.Close(context.Background())
	defer second.Close(context.Background())
	lockTable := "LOCK TABLE " + table + " IN ACCESS EXCLUSIVE MODE"
	begin := func(connection *pgx.Conn) pgx.Tx {
		tx, err := connection.Begin(ctx)
		if err != nil {
			t.Fatalf("transaktion beginnen: %v", err)
		}
		return tx
	}

	// 1. Das erste Lesen wartet
	firstTx := begin(first)
	if _, err := firstTx.Exec(ctx, lockTable); err != nil {
		t.Fatalf("tabelle sperren: %v", err)
	}
	done := startSide(ctx, action)
	s.check(t, action.name+": wartet mit dem ersten Lesen", "1", boolText(waitBlockedBy(t, ctx, observer, first.PgConn().PID(), done) != 0))

	// 2. Die zweite Sperre steht dahinter an und bekommt die Tabelle nach dem ersten Lesen
	secondTx := begin(second)
	secondPID := second.PgConn().PID()
	locked := startSide(ctx, lockSide{"Tabelle sperren", func(ctx context.Context) string {
		_, err := secondTx.Exec(ctx, lockTable)
		return outcomeOf(err)
	}})
	s.waitForLockWaiters(t, ctx, observer, 2, "Tabelle sperren", locked)
	if err := firstTx.Rollback(ctx); err != nil {
		t.Fatalf("tabelle freigeben: %v", err)
	}
	s.check(t, action.name+": Tabelle nach dem ersten Lesen gesperrt", "ok", <-locked)
	s.check(t, action.name+": wartet mit dem zweiten Lesen", "1", boolText(waitBlockedBy(t, ctx, observer, secondPID, done) != 0))

	// 3. Löschen und das Ergebnis abholen
	if _, err := secondTx.Exec(ctx, deletion, id); err != nil {
		t.Fatalf("zeile löschen: %v", err)
	}
	if err := secondTx.Commit(ctx); err != nil {
		t.Fatalf("löschen bestätigen: %v", err)
	}
	return <-done
}
