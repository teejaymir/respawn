//go:build e2e

// Sperrfolgen der Events und Anmeldungen (internal/events). Wie zwei Vorgänge ineinanderlaufen, steht in lock_order_test.go.

package e2e

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"respawn/internal/auth"
	"respawn/internal/events"
)

// Meldungen für etwas, das es nicht mehr gibt.
const (
	eventGone   = "404 Dieses Event gibt es nicht (mehr)."
	accountGone = "404 Dieses Konto gibt es nicht (mehr)."
)

// testLocksEvents prüft die Sperrfolgen der Events und Anmeldungen.
func (s *suite) testLocksEvents(t *testing.T) {
	s.testLocksDeskDetails(t)
	s.testLocksEventReferences(t)
	s.testLocksEventSaving(t)
	s.testLocksAttendeeReferences(t)
	s.testLocksVisibleRoles(t)
	s.testReadsAfterCommitOfEvents(t)
	s.testReadsAfterCommitOfTickets(t)
	s.testReadsForAnswer(t)
}

// ---------- Kasse ----------

// deskPost sendet eine Aktion der Kasse zu einer Person und liefert den Status und die Meldung bei einem Fehler.
func (s *suite) deskPost(t *testing.T, name string, eventID, userID int64, action string, form url.Values) lockSide {
	address := checkInURL(strconv.FormatInt(eventID, 10)) + "/attendees/" + strconv.FormatInt(userID, 10) + "/" + action
	return lockSide{name, func(context.Context) string { return codeAndError(s.adminClient.postHTMX(t, address, form)) }}
}

// codeAndError liefert den Status, bei einem Fehler mit der Meldung dahinter.
func codeAndError(answer response) string {
	if answer.Status < 400 {
		return answer.code()
	}
	return answer.code() + " " + strings.TrimSpace(answer.Body)
}

// testLocksDeskDetails korrigiert an der Kasse die Angaben eines Kontos, während jemand anderes es sperrt, umbenennt oder
// löscht. Die Kasse schreibt nur ihre vier Felder: Die Sperre bleibt, und ein gelöschtes Konto gibt es nicht mehr.
func (s *suite) testLocksDeskDetails(t *testing.T) {
	person := s.lockUser(t, "SperrKasse")
	eventID := s.lockEvent(t, "Sperre Kasse", "paid", person)
	details := formValues("first_name", "Karla", "last_name", "Korrektur", "birth_date", "1991-02-03", "lan_card_id", "ab:cd:77")

	saved := s.duringChange(t, `UPDATE users SET is_active = false, nickname = 'SperrKasseNeu', clan = 'Neuclan', city = 'Bremen' WHERE id = $1`, person,
		s.deskPost(t, "Angaben an der Kasse", eventID, person, "profile", details))
	s.check(t, "Angaben an der Kasse, während das Konto gesperrt wird: gespeichert", "200", saved)
	s.check(t, "… die Sperre und die übrigen Angaben bleiben, die vier Felder sind neu",
		"false|SperrKasseNeu|Neuclan|Bremen|Karla|Korrektur|1991-02-03|AB:CD:77", s.queryText(t, `
			SELECT concat_ws('|', is_active::text, nickname, clan, city, first_name, last_name, birth_date, lan_card_id) FROM users WHERE id = $1`, person))

	s.check(t, "Angaben an der Kasse, während das Konto gelöscht wird: gibt es nicht", accountGone,
		s.duringDeletion(t, "DELETE FROM users WHERE id = $1", person, s.deskPost(t, "Angaben an der Kasse", eventID, person, "profile", details)))
	person = s.lockUser(t, "SperrKassennotiz")
	s.exec(t, "INSERT INTO event_attendees (event_id, user_id, status) VALUES ($1, $2, 'paid')", eventID, person)
	s.check(t, "Notiz an der Kasse, während das Konto gelöscht wird: gibt es nicht", accountGone,
		s.duringDeletion(t, "DELETE FROM users WHERE id = $1", person,
			s.deskPost(t, "Notiz an der Kasse", eventID, person, "internal-note", formValues("internal_note", "zu spät"))))
	s.exec(t, "DELETE FROM events WHERE id = $1", eventID)
}

// ---------- Was beim Speichern gerade gelöscht wird ----------

// testLocksEventReferences speichert ein Event mit einer Location oder einem Sitzplan, die gerade gelöscht werden: Das
// Formular meldet sie am Feld, wie wenn es sie schon beim Laden nicht mehr gegeben hätte.
func (s *suite) testLocksEventReferences(t *testing.T) {
	eventID := s.lockEvent(t, "Sperre Verweis", "registered")
	editAddress := "/management/events/" + strconv.FormatInt(eventID, 10)
	loadedVersion := s.adminClient.formVersion(t, editAddress+"/edit") // beim Anlegen ohne Bedeutung
	form := func(name, locationID, planID string) url.Values {
		return formValues("name", name, "starts_at", "2030-08-10T18:00", "ends_at", "2030-08-12T14:00", "max_participants", "50",
			"min_age", "0", "max_tournament_tokens", "100", "has_entry_fee", "1", "entry_fee", "25", "location_id", locationID, "seating_plan_id", planID,
			"form_version", loadedVersion)
	}
	const locationGone, planGone = "Diese Location gibt es nicht (mehr).", "Dieser Sitzplan gehört nicht zur gewählten Location."
	save := func(name, address string, values url.Values, message string) lockSide {
		return lockSide{name, func(context.Context) string {
			answer := s.adminClient.postHTMX(t, address, values)
			return answer.code() + "|" + has(answer.Body, `<p class="field__error">`+message+`</p>`)
		}}
	}
	for _, target := range []struct{ name, address, eventName string }{
		{"Event anlegen", "/management/events", "Sperre Verweis neu"},
		{"Event ändern", editAddress, "Sperre Verweis geändert"},
	} {
		locationID, planID := s.createSeatingPlanInSQL(t, "Sperrverweis "+target.name, "Sperrverweis", seatHallCells, seatHallGroups, 5)
		planNumber := s.lockID(t, "SELECT id FROM seating_plans WHERE id = $1::bigint", planID)
		locationNumber := s.lockID(t, "SELECT id FROM locations WHERE id = $1::bigint", locationID)
		s.check(t, target.name+", während der Sitzplan gelöscht wird: Feldfehler", "200|1", s.duringDeletion(t, "DELETE FROM seating_plans WHERE id = $1", planNumber,
			save(target.name, target.address, form(target.eventName, locationID, planID), planGone)))
		s.check(t, target.name+", während die Location gelöscht wird: Feldfehler", "200|1", s.duringDeletion(t, "DELETE FROM locations WHERE id = $1", locationNumber,
			save(target.name, target.address, form(target.eventName, locationID, ""), locationGone)))
		s.check(t, "… nichts gespeichert", "0", s.queryText(t, "SELECT count(*) FROM events WHERE name = $1", target.eventName))
	}
	s.exec(t, "DELETE FROM events WHERE id = $1", eventID)
}

// testLocksAttendeeReferences meldet jemanden an oder checkt ihn ein, während das Event oder eines der Konten gelöscht
// wird: Die Antwort heißt dann „gibt es nicht“.
func (s *suite) testLocksAttendeeReferences(t *testing.T) {
	post := func(name string, actor *client, address string, form url.Values) lockSide {
		return lockSide{name, func(context.Context) string { return codeAndError(actor.postHTMX(t, address, form)) }}
	}
	const deleteEvent, deleteUser = "DELETE FROM events WHERE id = $1", "DELETE FROM users WHERE id = $1"
	eventID := s.lockEvent(t, "Sperre Anmeldung", "registered")

	// Die Orga in der Verwaltung und die Kasse melden jemanden an
	for _, target := range []struct{ name, listURL string }{{"Anmelden durch die Orga", "/management/events/"}, {"Anmelden an der Kasse", "/management/check-in/"}} {
		register := func(eventID, userID int64) lockSide {
			return post(target.name, s.adminClient, target.listURL+strconv.FormatInt(eventID, 10)+"/attendees",
				formValues("user_id", strconv.FormatInt(userID, 10), "status", "registered"))
		}
		guest := s.lockUser(t, "SperrAnmeldung")
		doomedEventID := s.lockEvent(t, "Sperre Absage", "registered")
		s.check(t, target.name+", während das Event gelöscht wird: gibt es nicht", eventGone,
			s.duringDeletion(t, deleteEvent, doomedEventID, register(doomedEventID, guest)))
		s.check(t, target.name+", während das Konto gelöscht wird: gibt es nicht", accountGone,
			s.duringDeletion(t, deleteUser, guest, register(eventID, guest)))
	}

	// Sich selbst anmelden
	createClient := func(nickname, mailbox string) (*client, int64) {
		email := mailbox + "@sperren.example.org"
		s.registerPlayer(t, nickname, email)
		return s.loginPlayer(t, email), s.lockID(t, "SELECT id FROM users WHERE email = $1", email)
	}
	member, memberID := createClient("SperrSelbst", "selbst")
	attend := func(eventID int64) lockSide {
		return post("Selbst anmelden", member, "/events/"+strconv.FormatInt(eventID, 10)+"/attendance", nil)
	}
	doomedEventID := s.lockEvent(t, "Sperre Absage", "registered")
	s.check(t, "Selbst anmelden, während das Event gelöscht wird: gibt es nicht", eventGone, s.duringDeletion(t, deleteEvent, doomedEventID, attend(doomedEventID)))
	s.check(t, "Selbst anmelden, während das eigene Konto gelöscht wird: gibt es nicht", accountGone, s.duringDeletion(t, deleteUser, memberID, attend(eventID)))

	// Einchecken: Die Kassenkraft steht an der Anmeldung
	helper, helperID := createClient("SperrKassenkraft", "kassenkraft")
	roleID := s.lockID(t, "INSERT INTO roles (name) VALUES ('Sperrkasse') RETURNING id")
	s.exec(t, "INSERT INTO role_permissions (role_id, permission) SELECT $1, unnest(ARRAY['management.access', 'events.check_in'])", roleID)
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", helperID, roleID)
	visitor := s.lockUser(t, "SperrEinlass")
	s.exec(t, "INSERT INTO event_attendees (event_id, user_id, status) VALUES ($1, $2, 'paid')", eventID, visitor)
	checkIn := post("Einchecken", helper, checkInURL(strconv.FormatInt(eventID, 10))+"/attendees/"+strconv.FormatInt(visitor, 10)+"/checked-in", nil)
	s.check(t, "Einchecken, während das Konto der Kassenkraft gelöscht wird: gibt es nicht", accountGone, s.duringDeletion(t, deleteUser, helperID, checkIn))
	s.check(t, "… nicht eingecheckt", "true", s.queryText(t, "SELECT (checked_in_at IS NULL)::text FROM event_attendees WHERE event_id = $1 AND user_id = $2", eventID, visitor))

	s.exec(t, "DELETE FROM events WHERE id = $1", eventID)
	s.exec(t, "DELETE FROM users WHERE id = $1", visitor)
	s.exec(t, "DELETE FROM roles WHERE id = $1", roleID)
}

// ---------- Rollen eines eingeschränkten Events ----------

// eventInput ist die Eingabe, die das Event unverändert speichert.
func (s *suite) eventInput(t *testing.T, eventID int64) events.Input {
	t.Helper()
	event, err := events.NewStore(s.db).Get(context.Background(), eventID, 0)
	if err != nil {
		t.Fatalf("event laden: %v", err)
	}
	return events.Input{Name: event.Name, StartsAt: &event.StartsAt, EndsAt: &event.EndsAt, MaxParticipants: &event.MaxParticipants,
		MinAge: &event.MinAge, MaxTournamentTokens: &event.MaxTournamentTokens, EntryFeeCents: &event.EntryFeeCents}
}

// eventUpdatedAt ist der Stand, den ein jetzt geladenes Formular des Events mitschickt.
func (s *suite) eventUpdatedAt(t *testing.T, eventID int64) time.Time {
	t.Helper()
	event, err := events.NewStore(s.db).Get(context.Background(), eventID, 0)
	if err != nil {
		t.Fatalf("event laden: %v", err)
	}
	return event.UpdatedAt
}

// testLocksEventSaving speichert denselben Stand eines Events zweimal gleichzeitig: Der zweite Vorgang wartet auf den
// ersten und sieht dann dessen Stand, überschreibt also nichts. Ein Event, das beim Speichern gerade gelöscht wird, ist
// weg und nicht „geändert“.
func (s *suite) testLocksEventSaving(t *testing.T) {
	eventID := s.lockEvent(t, "Sperre Stand", "registered")
	loadedUpdatedAt := s.eventUpdatedAt(t, eventID)
	save := func(name string) lockSide {
		input := s.eventInput(t, eventID)
		input.Name = name
		return lockSide{name, func(ctx context.Context) string {
			_, _, err := events.NewStore(s.db).Update(ctx, eventID, loadedUpdatedAt, input)
			switch {
			case errors.Is(err, events.ErrChanged):
				return "geändert"
			case errors.Is(err, events.ErrNotFound):
				return "weg"
			}
			return outcomeOf(err)
		}}
	}
	first, second := s.crossLocks(t, heldEvent(eventID), save("Sperre Stand eins"), save("Sperre Stand zwei"))
	s.check(t, "Derselbe Stand zweimal gleichzeitig: nur der erste speichert", "ok|geändert|Sperre Stand eins",
		first+"|"+second+"|"+s.queryText(t, "SELECT name FROM events WHERE id = $1", eventID))
	loadedUpdatedAt = s.eventUpdatedAt(t, eventID)
	s.check(t, "Event wird beim Speichern gelöscht: weg", "weg",
		s.duringDeletion(t, "DELETE FROM events WHERE id = $1", eventID, save("Sperre Stand drei")))
}

// testLocksVisibleRoles speichert ein eingeschränktes Event, während eine seiner Rollen gelöscht wird. Beide Seiten
// brauchen die Rolle und ihre Zuordnung zum Event. Die gelöschte Rolle fällt still weg.
func (s *suite) testLocksVisibleRoles(t *testing.T) {
	createRole := func(name string) int64 { return s.lockID(t, "INSERT INTO roles (name) VALUES ($1) RETURNING id", name) }
	store := events.NewStore(s.db)
	eventID := s.lockEvent(t, "Sperre Sichtbarkeit", "registered")
	stayingRoleID := createRole("Sperrsicht bleibt")
	restrictedTo := func(roleIDs ...int64) events.Input {
		input := s.eventInput(t, eventID)
		input.IsRestricted, input.VisibleRoleIDs = true, roleIDs
		return input
	}
	saveEvent := func(roleIDs ...int64) lockSide {
		input, loadedUpdatedAt := restrictedTo(roleIDs...), s.eventUpdatedAt(t, eventID)
		return lockSide{"Event speichern", func(ctx context.Context) string {
			_, _, err := store.Update(ctx, eventID, loadedUpdatedAt, input)
			return outcomeOf(err)
		}}
	}
	deleteRole := func(roleID int64) lockSide {
		return lockSide{"Rolle löschen", func(ctx context.Context) string { return outcomeOfRoleDeletion(ctx, auth.NewStore(s.db), roleID) }}
	}
	visibleRoles := func(eventID int64) string {
		return s.queryText(t, `SELECT is_restricted::text || '|' || (SELECT string_agg(name, ',' ORDER BY name) FROM event_visible_roles
			JOIN roles ON roles.id = role_id WHERE event_id = events.id) FROM events WHERE id = $1`, eventID)
	}

	// Die Rolle steht schon am Event: Das Speichern löscht ihre Zuordnung und legt sie neu an, das Löschen der Rolle nimmt sie mit
	for _, isSaveFirst := range []bool{true, false} {
		roleID := createRole("Sperrsicht geht " + strconv.FormatBool(isSaveFirst))
		s.exec(t, "UPDATE events SET is_restricted = true WHERE id = $1", eventID)
		s.exec(t, "DELETE FROM event_visible_roles WHERE event_id = $1", eventID)
		s.exec(t, "INSERT INTO event_visible_roles (event_id, role_id) VALUES ($1, $2)", eventID, roleID)
		held := heldRow{"SELECT 1 FROM event_visible_roles WHERE event_id = $1 AND role_id = $2 FOR UPDATE", []any{eventID, roleID}}
		first, second := saveEvent(roleID, stayingRoleID), deleteRole(roleID)
		if !isSaveFirst {
			first, second = second, first
		}
		firstResult, secondResult := s.crossLocks(t, held, first, second)
		s.check(t, first.name+" und "+second.name+": beides klappt, nur die andere Rolle bleibt", "ok|ok|true|Sperrsicht bleibt",
			firstResult+"|"+secondResult+"|"+visibleRoles(eventID))
	}

	// Die Rolle ist neu gewählt und wird gerade gelöscht
	const deletion = "DELETE FROM roles WHERE id = $1"
	roleID := createRole("Sperrsicht geht beim Speichern")
	s.check(t, "Event speichern, während eine neu gewählte Rolle gelöscht wird: gespeichert ohne sie", "ok|true|Sperrsicht bleibt",
		s.duringDeletion(t, deletion, roleID, saveEvent(roleID, stayingRoleID))+"|"+visibleRoles(eventID))
	roleID = createRole("Sperrsicht geht beim Anlegen")
	input := restrictedTo(roleID, stayingRoleID)
	input.Name = "Sperre Sichtbarkeit neu"
	created := s.duringDeletion(t, deletion, roleID, lockSide{"Event anlegen", func(ctx context.Context) string {
		_, err := store.Create(ctx, input)
		return outcomeOf(err)
	}})
	s.check(t, "Event anlegen, während eine gewählte Rolle gelöscht wird: angelegt ohne sie", "ok|true|Sperrsicht bleibt",
		created+"|"+s.queryText(t, `SELECT is_restricted::text || '|' || (SELECT string_agg(name, ',') FROM event_visible_roles
			JOIN roles ON roles.id = role_id WHERE event_id = events.id) FROM events WHERE name = $1`, input.Name))

	s.exec(t, "DELETE FROM events WHERE name LIKE 'Sperre Sichtbarkeit%'")
	s.exec(t, "DELETE FROM roles WHERE name LIKE 'Sperrsicht%'")
}
