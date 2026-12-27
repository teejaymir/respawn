//go:build e2e

package e2e

import (
	"strings"
	"testing"
)

// testCheckInEventEnded prüft, dass die Kasse mit dem Ende des Events schließt: Jede ihrer Adressen antwortet mit 409 und
// verweist auf die Teilnehmerliste, der Zähler lässt die offene Seite dazu neu laden, und keine Aktion ändert noch etwas.
// Verlängert die Orga das Event, geht die Kasse wieder. helper bedient die Kasse; upcomingEventID ist ein kommendes Event,
// und gerade darf keines laufen (sonst leitet die Auswahl weiter).
func (s *suite) testCheckInEventEnded(t *testing.T, helper *client, upcomingEventID string) {
	eventID := s.createEvent(t, "Kassenschluss", "max_participants=20&min_age=0&max_tournament_tokens=0&entry_fee=25")
	requireID(t, "Kassenschluss", eventID)
	createAccount := func(nickname, mailbox string) string {
		s.registerPlayer(t, nickname, mailbox+"@kasse.example.org")
		userID := s.queryText(t, "SELECT id FROM users WHERE email=$1", mailbox+"@kasse.example.org")
		requireID(t, "Kassen-Konto "+mailbox, userID)
		return userID
	}
	unpaidUserID := createAccount("Spätzahlerin", "spaet")
	checkedInUserID := createAccount("Nachzügler", "nachzug")
	newcomerID := createAccount("Zuspätkommer", "zuspaet")
	s.addAttendee(t, eventID, unpaidUserID, "registered")
	s.addAttendee(t, eventID, checkedInUserID, "paid")
	s.exec(t, "UPDATE event_attendees SET checked_in_at = now() WHERE event_id=$1 AND user_id=$2", eventID, checkedInUserID)

	desk := checkInURL(eventID)
	unpaid, checkedIn := desk+"/attendees/"+unpaidUserID, desk+"/attendees/"+checkedInUserID
	stored := func() string {
		return s.queryText(t, `SELECT string_agg(concat_ws(':', status, checked_in_at IS NOT NULL, first_name, lan_card_id, internal_note), ', ' ORDER BY users.id)
			FROM event_attendees JOIN users ON users.id = user_id WHERE event_id = $1`, eventID)
	}
	before := stored()
	s.exec(t, "UPDATE events SET starts_at = now() - interval '2 days', ends_at = now() - interval '1 minute' WHERE id=$1", eventID)

	// Der Dienst selbst, vor jeder Seite
	s.testCheckInServiceEnded(t, eventID, unpaidUserID, checkedInUserID, newcomerID)

	// Alle zehn Adressen mit Event, mit Eingaben, die vor dem Ende geklappt hätten
	routes := []struct {
		name    string
		answer  response
		reloads string
	}{
		{name: "Seite", answer: helper.get(t, desk)},
		{name: "Zähler", answer: helper.getHTMX(t, desk+"/counts"), reloads: "true"},
		{name: "Suche vor Ort", answer: helper.getHTMX(t, desk+"/candidates?q=Zusp")},
		{name: "Person", answer: helper.getHTMX(t, unpaid)},
		{name: "Anmelden", answer: helper.postHTMX(t, desk+"/attendees", formValues("user_id", newcomerID, "status", "registered"))},
		{name: "Bezahlt", answer: helper.postHTMX(t, unpaid+"/paid", nil)},
		{name: "Einchecken", answer: helper.postHTMX(t, unpaid+"/checked-in", nil)},
		{name: "Rückgängig", answer: helper.deleteHTMX(t, checkedIn+"/checked-in")},
		{name: "Angaben", answer: helper.postHTMX(t, unpaid+"/profile",
			formValues("first_name", "Zu", "last_name", "Spät", "birth_date", "1990-01-31", "lan_card_id", "0004199999"))},
		{name: "Interne Notiz", answer: helper.postHTMX(t, unpaid+"/internal-note", formValues("internal_note", "zu spät"))},
	}
	for _, route := range routes {
		s.check(t, "Event vorbei – "+route.name+": 409 mit Hinweis auf die Teilnehmerliste", "409|1|"+route.reloads,
			route.answer.code()+"|"+has(route.answer.Body, "die Kasse ist geschlossen")+"|"+route.answer.header("HX-Refresh"))
	}
	s.testCheckInRefusals(t, helper, eventID, unpaidUserID, newcomerID, true)
	s.check(t, "Event vorbei: nichts geändert", before, stored())
	choice := helper.get(t, "/management/check-in")
	s.check(t, "Event vorbei: fehlt in der Auswahl", "200|0|1",
		choice.code()+"|"+has(choice.Body, `"`+desk+`"`)+"|"+has(choice.Body, `"`+checkInURL(upcomingEventID)+`"`))

	// Verlängert: Die Kasse geht wieder
	s.exec(t, "UPDATE events SET ends_at = now() + interval '1 day' WHERE id=$1", eventID)
	s.check(t, "Event verlängert: Kasse, Zähler und Aktion gehen wieder", "200|200||200|paid", strings.Join([]string{
		helper.get(t, desk).code(), helper.getHTMX(t, desk+"/counts").code(), helper.getHTMX(t, desk+"/counts").header("HX-Refresh"),
		helper.postHTMX(t, unpaid+"/paid", nil).code(),
		s.queryText(t, "SELECT status FROM event_attendees WHERE event_id=$1 AND user_id=$2", eventID, unpaidUserID)}, "|"))
	s.testCheckInRefusals(t, helper, eventID, unpaidUserID, newcomerID, false)
	s.exec(t, "DELETE FROM events WHERE id=$1", eventID)
}
