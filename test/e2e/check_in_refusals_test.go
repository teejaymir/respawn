//go:build e2e

package e2e

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/auth"
	"respawn/internal/credentials"
	"respawn/internal/events"
	"respawn/internal/payments"
	"respawn/internal/seats"
	"respawn/internal/tournaments"
)

// Meldungen der Kasse, wenn etwas nicht geht.
const (
	deskClosed       = "409 Dieses Event ist vorbei, die Kasse ist geschlossen."
	attendeeGone     = "404 Diese Anmeldung gibt es nicht (mehr)."
	unknownStatus    = "422 Unbekannter Status."
	deskMoreRights   = "403 Dieses Konto hat Rechte, die du nicht hast"
	deskImpersonated = "403 Während einer Nutzer-Übernahme"
)

// testCheckInRefusals prüft, in welcher Reihenfolge die Kasse ablehnt, wenn mehreres zugleich nicht stimmt: erst das Event,
// dann sein Ende, dann der Status bzw. die Anmeldung, dann die Rechte am Konto, zuletzt die Eingaben. helper bedient die
// Kasse, registeredID ist zum Event angemeldet, strangerID nicht. isOver sagt, ob das Event vorbei ist.
func (s *suite) testCheckInRefusals(t *testing.T, helper *client, eventID, registeredID, strangerID string, isOver bool) {
	refusal := func(sender *client, method, address string, form ...string) string {
		var answer response
		switch method {
		case "GET":
			answer = sender.getHTMX(t, address)
		case "DELETE":
			answer = sender.deleteHTMX(t, address)
		default:
			answer = sender.postHTMX(t, address, formValues(form...))
		}
		return codeAndError(answer)
	}
	checkRefusal := func(name, want, got string) {
		t.Helper()
		s.check(t, "Kasse lehnt ab – "+name+": "+want, "1", boolText(strings.HasPrefix(got, want)))
		if !strings.HasPrefix(got, want) {
			t.Logf("bekommen: %s", got)
		}
	}
	invalidDetails := []string{"first_name", "", "last_name", ""}
	personActions := []struct {
		method, action string
		form           []string
	}{
		{"GET", "", nil}, {"POST", "/paid", nil}, {"POST", "/checked-in", nil}, {"DELETE", "/checked-in", nil},
		{"POST", "/profile", invalidDetails}, {"POST", "/internal-note", []string{"internal_note", strings.Repeat("x", 2001)}},
	}

	// 1. Kein Event: vor allem anderen, auch bei einer Adresse, die keine Zahl ist
	for _, address := range []string{"999999", "abc", "0", "-1"} {
		for _, path := range []string{"", "/counts", "/candidates?q=x"} {
			checkRefusal("Event "+address+path, eventGone, refusal(helper, "GET", checkInURL(address)+path))
		}
		checkRefusal("Event "+address+", Anmelden", eventGone, refusal(helper, "POST", checkInURL(address)+"/attendees", "status", "orga"))
		for _, person := range personActions {
			checkRefusal("Event "+address+", "+person.method+person.action, eventGone,
				refusal(helper, person.method, checkInURL(address)+"/attendees/abc"+person.action, person.form...))
		}
	}

	// 2. Event vorbei: vor Status, Person, Rechten und Eingaben. Sonst nennt die Kasse den ersten dieser Gründe
	desk := checkInURL(eventID)
	unlessOver := func(want string) string {
		if isOver {
			return deskClosed
		}
		return want
	}
	checkRefusal("unzulässiger Status und unbekanntes Konto", unlessOver(unknownStatus), refusal(helper, "POST", desk+"/attendees", "user_id", "999999", "status", "paid"))
	for _, userID := range []string{"", "abc", "-1", "999999"} {
		checkRefusal("Anmelden, Konto „"+userID+"“", unlessOver(accountGone), refusal(helper, "POST", desk+"/attendees", "user_id", userID, "status", "registered"))
	}
	for _, userID := range []string{"abc", "0", "999999", strangerID} {
		for _, person := range personActions {
			if userID == strangerID && person.method == "GET" {
				continue // das Panel zeigt auch, wer nicht angemeldet ist
			}
			checkRefusal("Person „"+userID+"“, "+person.method+person.action, unlessOver(attendeeGone),
				refusal(helper, person.method, desk+"/attendees/"+userID+person.action, person.form...))
		}
	}

	// 3. Rechte am Konto: vor den Eingaben, und die Übernahme vor den Rechten
	impersonating := s.adminClient
	impersonating.postHTMX(t, "/admin/users/"+s.queryText(t, "SELECT id FROM users WHERE email = 'kraft@kasse.example.org'")+"/impersonate", nil)
	s.exec(t, "INSERT INTO event_attendees (event_id, user_id, status) VALUES ($1, $2, 'orga')", eventID, s.chefID)
	for _, person := range personActions[4:] {
		checkRefusal("Administrator, "+person.action, unlessOver(deskMoreRights), refusal(helper, "POST", desk+"/attendees/"+s.chefID+person.action, person.form...))
		for _, userID := range []string{s.chefID, registeredID} {
			checkRefusal("Übernahme, "+person.action, unlessOver(deskImpersonated), refusal(impersonating, "POST", desk+"/attendees/"+userID+person.action, person.form...))
		}
		checkRefusal("Übernahme und nicht angemeldet, "+person.action, unlessOver(attendeeGone), refusal(impersonating, "POST", desk+"/attendees/"+strangerID+person.action, person.form...))
	}
	s.exec(t, "DELETE FROM event_attendees WHERE event_id = $1 AND user_id = $2", eventID, s.chefID)
	impersonating.post(t, "/impersonation/end", nil)
}

// testCheckInServiceEnded ruft die schreibenden Methoden des Dienstes direkt mit einem beendeten Event auf: Jede lehnt selbst
// ab, auch wenn keine Seite vorher geprüft hat. Mit laufendem Event würden alle diese Aufrufe speichern.
func (s *suite) testCheckInServiceEnded(t *testing.T, eventID, unpaidUserID, checkedInUserID, newcomerID string) {
	ctx, accounts := context.Background(), auth.NewStore(s.db)
	service := events.NewService(events.Dependencies{DB: s.db, Accounts: accounts,
		Credentials: credentials.NewService(accounts, nil, nil, nil, nil, s.appLogger),
		Payments:    payments.NewService(s.db, accounts, nil, nil, nil, s.appLogger), Tournaments: tournaments.NewService(s.db, s.appLogger),
		Seats: seats.NewService(s.db, s.appLogger), TimeZone: s.appConfig.Location, Log: s.appLogger})
	reportedCount := 0
	service.Registered.Add(func(context.Context, events.Registration) error {
		reportedCount++
		return nil
	})
	number := func(id string) int64 {
		parsed, err := strconv.ParseInt(id, 10, 64)
		if err != nil {
			t.Fatalf("id %q: %v", id, err)
		}
		return parsed
	}
	helper, err := accounts.GetUser(ctx, s.lockID(t, "SELECT id FROM users WHERE email = 'kraft@kasse.example.org'"))
	if err != nil {
		t.Fatalf("kassenkraft laden: %v", err)
	}
	actor := auth.NewCurrentUser(helper, nil, "")
	event, unpaid, checkedIn, newcomer := number(eventID), number(unpaidUserID), number(checkedInUserID), number(newcomerID)
	details := auth.IdentityDetails{FirstName: "Zu", LastName: "Spät", BirthDate: helper.BirthDate, LANCardID: "0004188888"}

	for _, write := range []struct {
		name string
		run  func() error
	}{
		{"RegisterAtDesk", func() error {
			_, err := service.RegisterAtDesk(ctx, actor, event, newcomer, "registered")
			return err
		}},
		{"MarkPaid", func() error { _, err := service.MarkPaid(ctx, event, unpaid); return err }},
		{"CheckIn", func() error { _, err := service.CheckIn(ctx, actor, event, unpaid); return err }},
		{"UndoCheckIn", func() error { _, err := service.UndoCheckIn(ctx, event, checkedIn); return err }},
		{"UpdateIdentityDetails", func() error {
			_, err := service.UpdateIdentityDetails(ctx, actor, event, unpaid, details)
			return err
		}},
		{"UpdateInternalNote", func() error {
			_, err := service.UpdateInternalNote(ctx, actor, event, unpaid, "zu spät")
			return err
		}},
	} {
		err := write.run()
		s.check(t, "Event vorbei – Dienst, "+write.name+": abgelehnt (bekommen: "+outcomeOf(err)+")", "1", boolText(errors.Is(err, events.ErrCheckInEventEnded)))
	}
	s.check(t, "Event vorbei – Dienst: keine Anmeldung gemeldet", "0", strconv.Itoa(reportedCount))
}
