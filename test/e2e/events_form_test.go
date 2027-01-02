//go:build e2e

package e2e

import (
	"net/url"
	"testing"
)

// testEventNameCharacters prüft Zeichen im Namen, die PostgreSQL ablehnt: Feldfehler statt 500, beim Anlegen wie beim Ändern.
func (s *suite) testEventNameCharacters(t *testing.T) {
	const fields = "max_participants=10&max_tournament_tokens=10&min_age=0"
	eventID := s.createEvent(t, "Zeichenparty", fields)
	requireID(t, "zeichenparty", eventID)
	form := withEntryFee(curlForm(t, fields+"&starts_at=2030-08-10T18:00&ends_at=2030-08-12T14:00"))
	s.checkInvalidCharacters(t, s.orgaClient, "/management/events", "name", "", form)
	s.checkInvalidCharacters(t, s.orgaClient, "/management/events/"+eventID, "name", "", form)
	s.check(t, "… nichts gespeichert", "1|0", s.queryText(t, "SELECT count(*) FILTER (WHERE name = 'Zeichenparty'), count(*) FILTER (WHERE name LIKE 'Kaputt%') FROM events"))
	s.exec(t, "DELETE FROM events WHERE id=$1", eventID)
}

// withEntryFee ergänzt ein Event-Formular um die Auswahl „Kostet Eintritt“ oder „Eintritt frei“, wie sie zu entry_fee passt: leer oder
// 0 ist frei. Fehlt auch der Betrag, kostet das Event 25 €. So müssen Tests den Eintritt nur nennen, wenn er für sie zählt.
func withEntryFee(form url.Values) url.Values {
	if form.Has("has_entry_fee") {
		return form
	}
	if !form.Has("entry_fee") {
		return withValues(form, "has_entry_fee", "1", "entry_fee", "25")
	}
	if entryFee := form.Get("entry_fee"); entryFee == "" || entryFee == "0" {
		return withValues(form, "has_entry_fee", "0")
	}
	return withValues(form, "has_entry_fee", "1")
}

// saveEvent speichert ein bestehendes Event wie der Browser: lädt das Formular und sendet form samt dessen Stand (HTMX),
// beim Eintritt ergänzt wie in createEvent.
func (c *client) saveEvent(t *testing.T, eventID string, form url.Values) response {
	t.Helper()
	address := "/management/events/" + eventID
	return c.postHTMX(t, address, withValues(withEntryFee(form), "form_version", c.formVersion(t, address+"/edit")))
}

// testEventForm prüft das Formular eines Events: zwei Tabs, fehlender und unlesbarer Stand, das Korrigieren nach einem
// Feldfehler, ein gelöschtes Event und das doppelte Absenden.
func (s *suite) testEventForm(t *testing.T) {
	orga := s.orgaClient
	eventID := s.createEvent(t, "Formularparty", "max_participants=10&max_tournament_tokens=10&min_age=0")
	requireID(t, "formularparty", eventID)
	eventURL := "/management/events/" + eventID
	const period = "&starts_at=2030-08-10T18:00&ends_at=2030-08-12T14:00&max_tournament_tokens=10&min_age=0"
	form := func(name, maxParticipants string) url.Values {
		return withEntryFee(curlForm(t, "name="+name+"&max_participants="+maxParticipants+period))
	}
	saved := func() string {
		return s.queryText(t, "SELECT name||'|'||max_participants FROM events WHERE id=$1", eventID)
	}

	// ---------- Zwei Tabs ----------
	staleVersion := orga.formVersion(t, eventURL+"/edit")
	s.check(t, "Formular trägt den Stand auf die Mikrosekunde", staleVersion,
		s.queryText(t, "SELECT (extract(epoch FROM updated_at) * 1000000)::bigint FROM events WHERE id=$1", eventID))
	s.check(t, "Neues Formular: kein Stand", "0", has(orga.get(t, "/management/events/new").Body, `name="form_version"`))
	saveStale := func(maxParticipants string) response {
		return orga.postHTMX(t, eventURL, withValues(form("Veraltet", maxParticipants), "form_version", staleVersion))
	}
	s.check(t, "Anderer Tab speichert", eventURL, orga.saveEvent(t, eventID, form("Formularparty", "20")).header("HX-Redirect"))
	outdated := saveStale("30")
	s.check(t, "Veralteter Stand: 409 mit Meldung, nichts überschrieben", "409|1|Formularparty|20",
		outdated.code()+"|"+has(outdated.Body, staleFormMessage)+"|"+saved())
	s.check(t, "Veralteter Stand mit Feldfehler: Das Formular behält den abgeschickten Stand", staleVersion, formVersionIn(saveStale("0").Body))

	// ---------- Fehlender oder unlesbarer Stand ----------
	s.check(t, "Ohne Stand: 409, nichts überschrieben", "409|409|Formularparty|20",
		orga.postHTMX(t, eventURL, form("Ohne Stand", "30")).code()+"|"+orga.post(t, eventURL, form("Ohne Stand", "30")).code()+"|"+saved())
	for _, invalidVersion := range invalidFormVersions {
		s.check(t, "Stand „"+invalidVersion+"“: 409, nichts überschrieben", "409|Formularparty|20",
			orga.postHTMX(t, eventURL, withValues(form("Kaputter Stand", "30"), "form_version", invalidVersion)).code()+"|"+saved())
	}

	// ---------- Nach einem Feldfehler korrigiert speichern ----------
	faulty := orga.saveEvent(t, eventID, form("Formularparty", "0"))
	s.check(t, "Feldfehler: Formular mit Meldung, nichts gespeichert", "200|1|Formularparty|20",
		faulty.code()+"|"+has(faulty.Body, "Teilnehmerzahl von 1 bis 10000")+"|"+saved())
	s.check(t, "… korrigiert aus demselben Formular: gespeichert", eventURL+"|Formularparty|25",
		orga.postHTMX(t, eventURL, withValues(form("Formularparty", "25"), "form_version", formVersionIn(faulty.Body))).header("HX-Redirect")+"|"+saved())

	// ---------- Was daneben geschieht, macht das offene Formular nicht alt ----------
	openVersion := orga.formVersion(t, eventURL+"/edit")
	s.addAttendee(t, eventID, s.lisaID, "registered")
	orga.postHTMX(t, eventURL+"/attendees/"+s.lisaID+"/status", formValues("status", "paid"))
	orga.deleteHTMX(t, eventURL+"/attendees/"+s.lisaID)
	s.check(t, "Anmeldung, Status und Abmeldung: Der Stand bleibt", openVersion, orga.formVersion(t, eventURL+"/edit"))

	// ---------- Doppeltes Absenden ----------
	s.checkSubmitLocked(t, "Event anlegen", `id="event-form"`, orga.get(t, "/management/events/new").Body)
	page := orga.get(t, eventURL+"/edit").Body
	s.checkSubmitLocked(t, "Event bearbeiten", `id="event-form"`, page)
	s.check(t, "… die Wahl der Location sperrt den Knopf nicht", "1", has(page, `hx-disabled-elt="unset"`))

	// ---------- Gelöschtes Event ----------
	orga.deleteHTMX(t, eventURL)
	gone := orga.postHTMX(t, eventURL, withValues(form("Formularparty", "30"), "form_version", openVersion))
	s.check(t, "Gelöschtes Event: 404 statt „geändert“", "404|1", gone.code()+"|"+has(gone.Body, "Dieses Event gibt es nicht (mehr)."))
}
