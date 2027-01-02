//go:build e2e

package e2e

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"respawn/internal/seats"
)

// seatHallCells ist der Sitzplan „Sitzreihe“ der Platzwahl-Tests (8 × 5): eine Wand oben, ein
// Tisch, die Plätze A-01 bis A-04 und ein Platz ohne Gruppe.
const seatHallCells = `[{"x":0,"y":0,"type":"wall"},{"x":1,"y":0,"type":"wall"},{"x":2,"y":0,"type":"door"},` +
	`{"x":1,"y":2,"type":"seat","group":"A","number":1},{"x":2,"y":2,"type":"seat","group":"A","number":2},` +
	`{"x":3,"y":2,"type":"seat","group":"A","number":3},{"x":4,"y":2,"type":"seat","group":"A","number":4},` +
	`{"x":5,"y":2,"type":"seat"},{"x":1,"y":3,"type":"table"}]`

// seatHallGroups sind die Gruppen des Sitzplans „Sitzreihe“.
const seatHallGroups = `[{"name":"A","numbering":"rows"}]`

// invalidLineCharacters sind Gründe, die in keine Zeile gehören: PostgreSQL lehnt die ersten beiden ab, das
// dritte ist ein Steuerzeichen. Alle beginnen lesbar mit „Tür“.
var invalidLineCharacters = []struct{ name, text string }{
	{"NUL", "Tür\x00nah"}, {"kaputtem UTF-8", "Tür\xffnah"}, {"Steuerzeichen", "Tür\x1bnah"},
}

// createSeatingPlanInSQL legt eine Location mit einem Sitzplan per SQL an und liefert beide IDs –
// für Bereiche, die nur einen fertigen Plan brauchen (der Editor ist im Bereich Locations geprüft).
func (s *suite) createSeatingPlanInSQL(t *testing.T, locationName, planName, cells, groups string, seatCount int) (locationID, planID string) {
	t.Helper()
	locationID = s.queryText(t, `INSERT INTO locations (name, street, postal_code, city)
		VALUES ($1, 'Hallenweg 1', '49074', 'Osnabrück') RETURNING id`, locationName)
	planID = s.queryText(t, `INSERT INTO seating_plans (location_id, name, width, height, cells, seat_groups, seat_count)
		VALUES ($1, $2, 8, 5, $3, $4, $5) RETURNING id`, locationID, planName, cells, groups, seatCount)
	return locationID, planID
}

// testSeats prüft die Platzwahl (Issue #65): Zeitfenster im Event-Formular, wer wählen darf,
// belegte und ungültige Plätze, Wechseln und Freigeben, zwei gleichzeitige Anfragen auf
// denselben Platz, die Freigabe bei Statuswechsel und Entfernen, den gesperrten Sitzplanwechsel
// und den Schutz reservierter Plätze im Sitzplan-Editor.
func (s *suite) testSeats(t *testing.T) {
	anonymous := s.anonymous
	gast := s.gastClient
	orga := s.orgaClient
	if gast == nil || orga == nil || s.gastID == "" {
		t.Fatalf("sitzungen fehlen – vorige bereiche fehlgeschlagen")
	}

	// ---------- Aufbau: Location, Plan, Event, Teilnehmer ----------
	locationID, planID := s.createSeatingPlanInSQL(t, "Platzhalle", "Sitzreihe", seatHallCells, seatHallGroups, 5)
	otherPlanID := s.queryText(t, `INSERT INTO seating_plans (location_id, name, width, height) VALUES ($1, 'Leer', 5, 5) RETURNING id`, locationID)
	eventID := s.createEvent(t, "Platzparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&location_id="+locationID+"&seating_plan_id="+planID)
	if eventID == "" || planID == "" {
		t.Fatalf("event oder sitzplan fehlt")
	}
	eventURL := "/events/" + eventID
	seatURL := eventURL + "/seat"
	// eventForm liefert das Event-Formular mit Location und Plan und den Feldern der Platzwahl
	eventForm := func(planID, opensAt, closesAt string) url.Values {
		return formValues("name", "Platzparty 2030", "starts_at", "2030-08-10T18:00", "ends_at", "2030-08-12T14:00",
			"max_participants", "10", "min_age", "0", "max_tournament_tokens", "0", "location_id", locationID,
			"seating_plan_id", planID, "seat_reservation_opens_at", opensAt, "seat_reservation_closes_at", closesAt)
	}
	saveWindow := func(opensAt, closesAt string) response {
		return orga.saveEvent(t, eventID, eventForm(planID, opensAt, closesAt))
	}
	// Sitzer1 und Sitzer2 bezahlt, Sitzer3 angemeldet, Sitzer4 Orga, Sitzer5 (Nickname mit HTML) bezahlt
	nicknames := []string{"Sitzer1", "Sitzer2", "Sitzer3", "Sitzer4", "<b>Sitzer5</b>"}
	statuses := []string{"paid", "paid", "registered", "orga", "paid"}
	players := make([]*client, len(nicknames))
	playerIDs := make([]string, len(nicknames))
	for i, nickname := range nicknames {
		email := "sitzer" + string(rune('1'+i)) + "@example.org"
		s.registerPlayer(t, nickname, email)
		players[i] = s.loginPlayer(t, email)
		playerIDs[i] = s.queryText(t, "SELECT id FROM users WHERE email=$1", email)
		s.addAttendee(t, eventID, playerIDs[i], statuses[i])
	}
	first, second, unpaid, orgaMember, htmlPlayer := players[0], players[1], players[2], players[3], players[4]
	seatOf := func(userID string) string {
		return s.queryText(t, "SELECT seat_group || '-' || lpad(seat_number::text, 2, '0') FROM event_seats WHERE event_id=$1 AND user_id=$2", eventID, userID)
	}
	choose := func(player *client, seat string) response {
		return player.post(t, seatURL, formValues("seat", seat))
	}

	// ---------- Formular: Zeitfenster ----------
	page := orga.get(t, "/management/events/"+eventID+"/edit").Body
	s.check(t, "Formular: Felder Platzwahl", "1|1", has(page, `name="seat_reservation_opens_at"`)+"|"+has(page, `name="seat_reservation_closes_at"`))
	s.check(t, "Formular: Platzwahl ohne Sitzplan → 422", "422|1", func() string {
		withoutPlan := orga.post(t, "/management/events/"+eventID, withEntryFee(eventForm("", "2020-01-01T10:00", "")))
		return withoutPlan.code() + "|" + has(withoutPlan.Body, "Die Platzwahl braucht einen Sitzplan")
	}())
	s.check(t, "Formular: Ende vor Beginn (HTMX 200)", "200|1", func() string {
		wrongOrder := saveWindow("2030-08-01T10:00", "2030-07-01T10:00")
		return wrongOrder.code() + "|" + has(wrongOrder.Body, "Das Ende der Platzwahl muss nach ihrem Beginn liegen")
	}())
	s.check(t, "Formular: bis ohne ab", "1", has(saveWindow("", "2030-07-01T10:00").Body, "Bitte auch „Platzwahl ab“ angeben"))
	s.check(t, "Formular: bis nach dem Event-Ende", "1", has(saveWindow("2030-08-01T10:00", "2030-08-13T10:00").Body, "höchstens bis zum Ende des Events"))
	s.check(t, "Formular: ungültiger Zeitpunkt", "1", has(saveWindow("kaputt", "").Body, "Bitte einen gültigen Zeitpunkt"))
	s.check(t, "Datenbank: Fenster noch leer", "|", s.queryText(t, "SELECT seat_reservation_opens_at, seat_reservation_closes_at FROM events WHERE id=$1", eventID))

	// ---------- Platzwahl aus ----------
	s.check(t, "Aus: kein Abschnitt Sitzplan", "0", has(first.get(t, eventURL).Body, `id="event-seats"`))
	s.check(t, "Aus: Wählen → 409", "409|1", func() string {
		refused := choose(first, "A-01")
		return refused.code() + "|" + has(refused.Body, "Die Plätze vergibt die Orga")
	}())

	// ---------- Platzwahl noch nicht offen ----------
	s.check(t, "Fenster in der Zukunft speichern", "/management/events/"+eventID, saveWindow("2030-08-01T10:00", "").header("HX-Redirect"))
	page = first.get(t, eventURL).Body
	s.check(t, "Bald: Abschnitt mit „Platzwahl ab“, keine Knöpfe", "1|1|0", has(page, `id="event-seats"`)+"|"+
		has(page, "Platzwahl ab 01.08.2030, 10:00 Uhr")+"|"+has(page, `name="seat" value="A-01"`))
	s.check(t, "Verwaltung: Fakten Platzwahl", "1", has(orga.get(t, "/management/events/"+eventID).Body, "ab 01.08.2030, 10:00 Uhr"))
	s.check(t, "Bald: Wählen → 409", "409|1", func() string {
		refused := choose(first, "A-01")
		return refused.code() + "|" + has(refused.Body, "Die Platzwahl beginnt am 01.08.2030, 10:00 Uhr")
	}())

	// ---------- Platzwahl offen: wer darf ----------
	saveWindow("2020-01-01T10:00", "")
	page = first.get(t, eventURL).Body
	s.check(t, "Offen: Knöpfe, Liste, Legende, Wand-Linie, Tür", "1|1|1|1|1", has(page, `name="seat" value="A-01"`)+"|"+
		has(page, `<option value="A-04">A-04</option>`)+"|"+has(page, "seat-map-legend")+"|"+
		has(page, `<path d="M6 6H12"`)+"|"+has(page, "seating-cell__door"))
	s.check(t, "Offen: Karte und Liste fragen vorher, der Dialog dafür steht einmal auf der Seite", "1|1|1", has(page, `hx-post="`+seatURL+`"
            hx-confirm="Platz A-01 nehmen?"`)+"|"+has(page, `hx-confirm="Den gewählten Platz nehmen?"`)+"|"+countText(page, "<dialog class=\"confirm-dialog\" data-confirm-dialog"))
	s.check(t, "Offen: Karte ersetzt selbst den Abschnitt (auch in einem Theme mit eigenem event_seats)", "1",
		has(page[strings.Index(page, "seat-map__grid"):][:200], `hx-target="#event-seats" hx-swap="outerHTML"`))
	s.check(t, "Offen: Karte behält Scroll-Position über Swaps (id + data-keep-scroll)", "1", has(page, `<div id="seat-map" data-keep-scroll class="seat-map">`))
	s.check(t, "Offen: Platz ohne Gruppe nicht wählbar", "1", has(page, "Platz ohne Nummer"))
	s.check(t, "Ohne Login → Login", "1", has(anonymous.post(t, seatURL, formValues("seat", "A-01")).redirectURL(), "/login"))
	s.check(t, "Nicht angemeldet → 403", "403|1", func() string {
		refused := choose(gast, "A-01")
		return refused.code() + "|" + has(refused.Body, "nicht angemeldet")
	}())
	s.check(t, "Unbezahlt → 403, Hinweis auf der Seite", "403|1|0", choose(unpaid, "A-01").code()+"|"+
		has(unpaid.get(t, eventURL).Body, "sobald du bezahlt hast")+"|"+has(unpaid.get(t, eventURL).Body, `name="seat" value="A-01"`))
	s.check(t, "Orga → 403, Hinweis auf der Seite", "403|1", choose(orgaMember, "A-01").code()+"|"+
		has(orgaMember.get(t, eventURL).Body, "Als Orga bekommst du deinen Platz von der Orga"))
	s.check(t, "Ungültige Bezeichnung → 422", "422|422|422", choose(first, "A-1").code()+"|"+choose(first, "").code()+"|"+choose(first, "A-01'--").code())
	s.check(t, "Platz nicht im Plan → 404", "404|404|1", choose(first, "A-09").code()+"|"+choose(first, "Z-01").code()+"|"+
		has(choose(first, "A-09").Body, "Den Platz A-09 gibt es im Sitzplan nicht"))
	s.check(t, "Unbekanntes Event → 404", "404", first.post(t, "/events/999999/seat", formValues("seat", "A-01")).code())
	s.check(t, "Nach den Fehlern kein Platz vergeben", "0", s.queryText(t, "SELECT count(*) FROM event_seats WHERE event_id=$1", eventID))

	// ---------- Wählen, belegt, wechseln ----------
	s.check(t, "Wählen ohne HTMX → Event-Seite", "303 "+eventURL, choose(first, "A-01").codeAndRedirect())
	s.check(t, "… Platz gespeichert", "A-01", seatOf(playerIDs[0]))
	s.check(t, "Belegt → 409", "409|1", func() string {
		refused := choose(second, "A-01")
		return refused.code() + "|" + has(refused.Body, "Der Platz A-01 ist schon vergeben")
	}())
	takenHTMX := second.postHTMX(t, seatURL, formValues("seat", "A-01"))
	s.check(t, "Belegt mit HTMX: 200, Fehler-Toast, aktueller Plan", "200|1|1|1", takenHTMX.code()+"|"+
		has(takenHTMX.header("HX-Trigger"), `"error"`)+"|"+has(takenHTMX.Body, `id="event-seats"`)+"|"+
		has(takenHTMX.Body, `title="A-01 – Sitzer1"`))
	changed := first.postHTMX(t, seatURL, formValues("seat", "A-02"))
	s.check(t, "Wechseln mit HTMX: 200, Toast, Karte per OOB", "200|1|1", changed.code()+"|"+
		has(changed.header("HX-Trigger"), "Platz gewechselt: von A-01 auf A-02.")+"|"+
		has(changed.Body, `id="event-`+eventID+`-seat" class="event-card__seat" hx-swap-oob="true">Platz <strong class="event-card__seat-label">A-02</strong></span>`))
	s.check(t, "… ein Platz je Person, A-01 frei", "A-02|1", seatOf(playerIDs[0])+"|"+s.queryText(t, "SELECT count(*) FROM event_seats WHERE event_id=$1", eventID))
	s.check(t, "Gleicher Platz noch einmal: nichts ändert sich", "303|A-02", choose(first, "A-02").code()+"|"+seatOf(playerIDs[0]))
	page = first.get(t, eventURL).Body
	s.check(t, "Seite: eigener Platz in Karte und Abschnitt", "1|1|1", has(page, `Platz <strong class="event-card__seat-label">A-02</strong></span>`)+"|"+
		has(page, "Dein Platz: <strong>A-02</strong>")+"|"+has(page, "seat-map__seat--own"))
	s.check(t, "Seite: Beim Wechseln nennt die Frage beide Plätze", "1|1", has(page, `hx-confirm="Von Platz A-02 auf A-01 wechseln? A-02 wird dann frei."`)+"|"+
		has(page, `hx-confirm="Den gewählten Platz nehmen? A-02 wird dann frei."`))

	// ---------- Wer sitzt wo: nur Nickname, nur angemeldet, escaped ----------
	s.check(t, "Sitzer5 wählt A-04", "303", choose(htmlPlayer, "A-04").code())
	page = gast.get(t, eventURL).Body
	s.check(t, "Angemeldet: Nicknames, HTML escaped", "1|1|0", has(page, `title="A-02 – Sitzer1"`)+"|"+
		has(page, "&lt;b&gt;Sitzer5&lt;/b&gt;")+"|"+has(page, "<b>Sitzer5</b>"))
	page = anonymous.get(t, eventURL).Body
	s.check(t, "Gast: Plan ja, Nicknames nein, Einloggen", "1|0|0|1|1", has(page, `id="event-seats"`)+"|"+has(page, "Sitzer1")+"|"+
		has(page, "Wer sitzt wo")+"|"+has(page, `title="A-02 – belegt"`)+"|"+has(page, "/login?return_to=/events/"+eventID))

	// ---------- Zwei gleichzeitige Anfragen auf denselben Platz ----------
	var waitGroup sync.WaitGroup
	raceCodes := make([]string, 2)
	for i, player := range []*client{second, htmlPlayer} {
		waitGroup.Go(func() { raceCodes[i] = choose(player, "A-03").code() })
	}
	waitGroup.Wait()
	slices.Sort(raceCodes)
	s.check(t, "Gleichzeitig: einer bekommt den Platz, einer 409", "303|409|1", strings.Join(raceCodes, "|")+"|"+
		s.queryText(t, "SELECT count(*) FROM event_seats WHERE event_id=$1 AND seat_group='A' AND seat_number=3", eventID))

	// ---------- Freigeben ----------
	released := first.deleteHTMX(t, seatURL)
	s.check(t, "Freigeben: 200, Toast, Karte leer", "200|1|1|", released.code()+"|"+
		has(released.header("HX-Trigger"), "Platz A-02 freigegeben.")+"|"+
		has(released.Body, `class="event-card__seat" hx-swap-oob="true"></span>`)+"|"+seatOf(playerIDs[0]))
	s.check(t, "Freigeben ohne Platz: Hinweis", "1", has(first.deleteHTMX(t, seatURL).header("HX-Trigger"), "Du hast keinen Platz."))
	s.check(t, "Freigeben als Orga → 403 (Toast)", "1", has(orgaMember.deleteHTMX(t, seatURL).header("HX-Trigger"), `"error"`))

	// ---------- Platzwahl vorbei ----------
	choose(first, "A-01")
	s.check(t, "Fenster mit Ende in der Vergangenheit", "/management/events/"+eventID, saveWindow("2020-01-01T10:00", "2020-01-02T10:00").header("HX-Redirect"))
	s.check(t, "Vorbei: Wählen → 409, Seite ohne Knöpfe", "409|1|0", choose(second, "A-02").code()+"|"+
		has(first.get(t, eventURL).Body, "Die Platzwahl ist vorbei")+"|"+has(first.get(t, eventURL).Body, `name="seat" value="A-02"`))
	s.check(t, "Vorbei: Freigeben geht nicht", "A-01", func() string { first.deleteHTMX(t, seatURL); return seatOf(playerIDs[0]) }())
	saveWindow("2020-01-01T10:00", "")

	// ---------- Freigabe bei Statuswechsel und Entfernen ----------
	statusURL := "/management/events/" + eventID + "/attendees/" + playerIDs[0] + "/status"
	toOrga := orga.postHTMX(t, statusURL, formValues("status", "orga"))
	s.check(t, "Bezahlt → Orga: Platz bleibt", "200|A-01|0", toOrga.code()+"|"+seatOf(playerIDs[0])+"|"+has(toOrga.header("HX-Trigger"), "freigegeben"))
	toRegistered := orga.postHTMX(t, statusURL, formValues("status", "registered"))
	s.check(t, "Orga → angemeldet: Platz frei, Toast", "200||1", toRegistered.code()+"|"+seatOf(playerIDs[0])+"|"+
		has(toRegistered.header("HX-Trigger"), "Platz A-01 freigegeben."))
	orga.postHTMX(t, statusURL, formValues("status", "paid"))
	choose(first, "A-01")
	reAdded := orga.postHTMX(t, "/management/events/"+eventID+"/attendees", formValues("user_id", playerIDs[0], "status", "registered"))
	s.check(t, "Erneut anmelden als angemeldet: Platz frei", "200||1", reAdded.code()+"|"+seatOf(playerIDs[0])+"|"+
		has(reAdded.header("HX-Trigger"), "Platz A-01 freigegeben."))
	orga.postHTMX(t, statusURL, formValues("status", "paid"))
	// Sitzer5 sitzt auf A-04 oder – wenn er das Rennen gewonnen hat – auf A-03
	s.check(t, "Sitzer5 entfernen: Platz frei", "1|", boolText(seatOf(playerIDs[4]) != "")+"|"+func() string {
		orga.deleteHTMX(t, "/management/events/"+eventID+"/attendees/"+playerIDs[4])
		return seatOf(playerIDs[4])
	}())

	// ---------- Sitzplan wechseln gesperrt ----------
	choose(first, "A-01")
	switched := orga.saveEvent(t, eventID, eventForm(otherPlanID, "2020-01-01T10:00", ""))
	s.check(t, "Planwechsel mit Reservierungen: Fehler, Plan bleibt", "200|1|"+planID, switched.code()+"|"+
		has(switched.Body, "Plätze reserviert oder gesperrt")+"|"+s.queryText(t, "SELECT seating_plan_id FROM events WHERE id=$1", eventID))
	removed := orga.saveEvent(t, eventID, formValues("name", "Platzparty 2030", "starts_at", "2030-08-10T18:00",
		"ends_at", "2030-08-12T14:00", "max_participants", "10", "min_age", "0", "max_tournament_tokens", "0"))
	s.check(t, "Location entfernen mit Reservierungen: Fehler", "1|"+planID, has(removed.Body, "Plätze reserviert oder gesperrt")+"|"+
		s.queryText(t, "SELECT seating_plan_id FROM events WHERE id=$1", eventID))

	// ---------- Sitzplan-Editor: reservierte Plätze bleiben ----------
	planURL := "/management/locations/" + locationID + "/seating-plans/" + planID
	planVersion := func() string {
		return s.queryText(t, "SELECT (extract(epoch FROM updated_at) * 1000000)::bigint FROM seating_plans WHERE id=$1", planID)
	}
	savePlan := func(cells string) response {
		return orga.postHTMX(t, planURL, formValues("name", "Sitzreihe", "width", "8", "height", "5", "cells", cells,
			"groups", seatHallGroups, "version", planVersion()))
	}
	withoutFirstSeat := strings.Replace(seatHallCells, `{"x":1,"y":2,"type":"seat","group":"A","number":1},`, "", 1)
	refusedSave := savePlan(withoutFirstSeat)
	s.check(t, "Editor: reservierten Platz entfernen → 409", "409|1|1", refusedSave.code()+"|"+
		has(refusedSave.Body, "„Platzparty 2030“ hat den Platz A-01 reserviert oder gesperrt")+"|"+
		s.queryText(t, `SELECT count(*) FROM seating_plans WHERE id=$1 AND cells @> '[{"group":"A","number":1}]'`, planID))
	renumbered := strings.Replace(seatHallCells, `"group":"A","number":1}`, `"group":"A","number":9}`, 1)
	s.check(t, "Editor: reservierten Platz umnummerieren → 409", "409", savePlan(renumbered).code())
	s.check(t, "Editor: Plätze behalten, Tisch dazu → 200", "200", savePlan(strings.Replace(seatHallCells, "]", `,{"x":2,"y":3,"type":"table"}]`, 1)).code())
	// Vergangene Events halten den Plan nicht: Reservierung eines alten Events auf A-04
	pastEventID := s.queryText(t, `INSERT INTO events (name, starts_at, ends_at, max_participants, min_age, entry_fee_cents, location_id, seating_plan_id)
		VALUES ('Altparty 2020', '2020-05-01 18:00+02', '2020-05-03 14:00+02', 10, 0, 2500, $1, $2) RETURNING id`, locationID, planID)
	s.addAttendee(t, pastEventID, playerIDs[1], "paid")
	s.exec(t, `INSERT INTO event_seats (event_id, seating_plan_id, seat_group, seat_number, user_id) VALUES ($1, $2, 'A', 4, $3)`,
		pastEventID, planID, playerIDs[1])
	withoutFourthSeat := strings.Replace(seatHallCells, `{"x":4,"y":2,"type":"seat","group":"A","number":4},`, "", 1)
	s.check(t, "Editor: Platz eines vergangenen Events entfernen → 200", "200", savePlan(withoutFourthSeat).code())
	s.check(t, "Event-Seite des vergangenen Events: Plan ohne A-04, Liste mit A-04", "0|1", func() string {
		pastPage := gast.get(t, "/events/"+pastEventID).Body
		return has(pastPage, `title="A-04`) + "|" + has(pastPage, `<span class="event-seats__label">A-04</span>`)
	}())
	s.check(t, "Sitzplan löschen: weiterhin 409", "409", orga.deleteHTMX(t, planURL).code())

	// ---------- Platzvergabe der Orga: Zugriff ----------
	// A-04 gibt es nach dem Editor-Test nicht mehr; Sitzer2 hat evtl. A-03 aus dem Rennen
	s.exec(t, "DELETE FROM event_seats WHERE event_id=$1 AND user_id=$2", eventID, playerIDs[1])
	assignmentURL := "/management/events/" + eventID + "/seats"
	pickAssignURL := assignmentURL + "/assign"
	pickBlockURL := assignmentURL + "/blocks/new"
	s.check(t, "Platzvergabe: ohne Login → Login, Teilnehmer 403 (Seite und beide Wählseiten)", "1|1|1|403|403|403", has(anonymous.get(t, assignmentURL).redirectURL(), "/login")+"|"+
		has(anonymous.get(t, pickAssignURL+"?user_id="+playerIDs[3]).redirectURL(), "/login")+"|"+has(anonymous.get(t, pickBlockURL).redirectURL(), "/login")+"|"+
		gast.get(t, assignmentURL).code()+"|"+gast.get(t, pickAssignURL+"?user_id="+playerIDs[3]).code()+"|"+gast.get(t, pickBlockURL).code())
	page = orga.get(t, assignmentURL).Body
	s.check(t, "Platzvergabe: Seite mit Plan (nur zum Ansehen), Nicknames, Zuweisen-Links, Knopf „Platz sperren“, ohne Formulare und Auswahllisten", "1|1|1|1|0|0|0|0|1", has(page, "<h1 class=\"page-title\">Platzvergabe</h1>")+"|"+
		has(page, `title="A-01 – Sitzer1"`)+"|"+has(page, `href="/management/events/`+eventID+`/seats/assign?user_id=`+playerIDs[3]+`"`)+"|"+
		has(page, `href="/management/events/`+eventID+`/seats/blocks/new"`)+"|"+has(page, `name="user_id"`)+"|"+has(page, `id="seat-assign-person"`)+"|"+
		has(page, `id="seat-block-seat"`)+"|"+has(page, `name="seat" value=`)+"|"+has(page, "Noch kein Platz gesperrt."))
	s.check(t, "Platzvergabe: Legende ohne „dein Platz“", "0", has(page, "dein Platz"))
	page = orga.get(t, "/management/events/"+eventID).Body
	s.check(t, "Event-Seite der Verwaltung: Karte, Link, Spalte Platz", "1|1|1", has(page, "1 von 3 Plätzen vergeben")+"|"+
		has(page, `href="/management/events/`+eventID+`/seats"`)+"|"+has(page, "<th>Platz</th>"))
	s.check(t, "Event ohne Sitzplan: keine Karte, Platzvergabe 404", "0|404", has(orga.get(t, "/management/events/"+s.smallEventID).Body, "Platzvergabe")+"|"+
		orga.get(t, "/management/events/"+s.smallEventID+"/seats").code())
	s.check(t, "Unbekanntes Event: 404", "404", orga.get(t, "/management/events/999999/seats").code())
	orgaRoleSQL := "(SELECT id FROM roles WHERE name='Orga')"
	s.exec(t, "DELETE FROM role_permissions WHERE permission='seats.manage' AND role_id="+orgaRoleSQL)
	s.check(t, "Ohne seats.manage: 403 (auch beide Wählseiten und Klick ohne HTMX), Karte ohne Link", "403|403|403|403|403|1|0", orga.get(t, assignmentURL).code()+"|"+
		orga.postHTMX(t, assignmentURL, formValues("user_id", playerIDs[3], "seat", "A-02")).code()+"|"+
		orga.post(t, assignmentURL, formValues("user_id", playerIDs[3], "seat", "A-02")).code()+"|"+
		orga.get(t, pickAssignURL+"?user_id="+playerIDs[3]).code()+"|"+orga.get(t, pickBlockURL).code()+"|"+
		has(orga.get(t, "/management/events/"+eventID).Body, "Plätzen vergeben")+"|"+
		has(orga.get(t, "/management/events/"+eventID).Body, `href="/management/events/`+eventID+`/seats"`))
	s.exec(t, "INSERT INTO role_permissions (role_id, permission) SELECT "+orgaRoleSQL+", 'seats.manage'")

	// ---------- Platzvergabe: zuweisen, umsetzen, freigeben ----------
	assign := func(userID, seat string) response {
		return orga.postHTMX(t, assignmentURL, formValues("user_id", userID, "seat", seat))
	}
	s.check(t, "Zuweisen: unbezahlt 422, unbekannt 404, Platz ungültig 422, nicht im Plan 404", "422|1|404|422|404",
		assign(playerIDs[2], "A-02").code()+"|"+has(assign(playerIDs[2], "A-02").Body, "Plätze bekommen nur bezahlte Teilnehmer und die Orga")+"|"+
			assign("999999", "A-02").code()+"|"+assign(playerIDs[3], "A2").code()+"|"+assign(playerIDs[3], "A-04").code())
	assigned := assign(playerIDs[3], "A-02")
	s.check(t, "Orga-Mitglied zuweisen (außerhalb der Platzwahl egal)", "200|1|A-02|1", assigned.code()+"|"+
		has(assigned.header("HX-Trigger"), "Sitzer4 sitzt jetzt auf Platz A-02.")+"|"+seatOf(playerIDs[3])+"|"+
		has(assigned.Body, `id="seat-assignment"`))
	s.check(t, "Zuweisen auf belegten Platz → 409", "409", assign(playerIDs[3], "A-01").code())
	s.check(t, "Umsetzen", "1|A-03", has(assign(playerIDs[3], "A-03").header("HX-Trigger"), "Sitzer4 umgesetzt: von A-02 auf A-03.")+"|"+seatOf(playerIDs[3]))
	s.check(t, "Ohne HTMX: Weiterleitung mit Filter", "303 "+assignmentURL+"?q=Sitzer", orga.post(t, assignmentURL+"?q=Sitzer",
		formValues("user_id", playerIDs[3], "seat", "A-03")).codeAndRedirect())
	s.check(t, "Liste: mit/ohne Platz", "1|0|0|1", func() string {
		withSeat := orga.getHTMX(t, assignmentURL+"?seat=with").Body
		withoutSeat := orga.getHTMX(t, assignmentURL+"?seat=without").Body
		return has(withSeat, "Sitzer1") + "|" + has(withSeat, "Sitzer2") + "|" + has(withoutSeat, "Sitzer1") + "|" + has(withoutSeat, "Sitzer2")
	}())
	s.check(t, "Liste: Suche, nur Ergebnisliste", "1|0|0", func() string {
		found := orga.getHTMX(t, assignmentURL+"?q=Sitzer4").Body
		return has(found, "Sitzer4") + "|" + has(found, "Sitzer1") + "|" + has(found, `id="seat-assignment"`)
	}())
	releasedByOrga := orga.deleteHTMX(t, assignmentURL+"/"+playerIDs[3])
	s.check(t, "Freigeben durch die Orga", "200|1|", releasedByOrga.code()+"|"+
		has(releasedByOrga.header("HX-Trigger"), "Platz A-03 von Sitzer4 freigegeben.")+"|"+seatOf(playerIDs[3]))
	s.check(t, "Freigeben ohne Platz → 404", "404", orga.deleteHTMX(t, assignmentURL+"/"+playerIDs[3]).code())

	// ---------- Platzvergabe: Platz für eine Person auf der eigenen Seite wählen ----------
	// Stand: Sitzer1 sitzt auf A-01, A-02 und A-03 sind frei, Sitzer4 (Orga) und Sitzer3 (nur angemeldet) ohne Platz
	assignPage := orga.get(t, pickAssignURL+"?user_id="+playerIDs[3]).Body
	s.check(t, "Wählseite Zuweisen: Titel, Hinweis, freie Plätze als Knöpfe, Feld „Grund“, genau eine Karte", "1|1|1|1|1|1", has(assignPage, "<h1 class=\"page-title\">Platz für Sitzer4 wählen</h1>")+"|"+
		has(assignPage, "Noch kein Platz")+"|"+has(assignPage, `name="seat" value="A-02"`)+"|"+has(assignPage, `name="user_id" value="`+playerIDs[3]+`"`)+"|"+
		has(assignPage, `name="reason"`)+"|"+boolText(strings.Count(assignPage, `id="seat-map"`) == 1))
	s.check(t, "Wählseite Zuweisen: ein Klick genügt der Orga, ohne Frage", "0|0|0", has(assignPage, "hx-confirm")+"|"+has(assignPage, "hx-post")+"|"+
		has(assignPage, `hx-target="#event-seats"`))
	s.check(t, "Wählseite Zuweisen: nur der Plan – keine Personenliste, keine Sperren, kein „Alle freigeben“", "0|0|0|0", has(assignPage, "seat-holders")+"|"+
		has(assignPage, "Gesperrte Plätze")+"|"+has(assignPage, "Alle freigeben")+"|"+has(assignPage, `name="note"`))
	s.check(t, "Wählseite Zuweisen: belegter Platz ist kein Knopf, steht aber mit Nickname im Titel", "0|1", has(assignPage, `name="seat" value="A-01"`)+"|"+
		has(assignPage, `title="A-01 – Sitzer1"`))
	s.check(t, "Wählseite Zuweisen: erster Knopf des Formulars ist der gesperrte Blindknopf (Enter weist nichts zu)", "1",
		appearsBefore(assignPage, `<button type="submit" disabled hidden`, `name="seat" value="A-02"`))
	s.check(t, "Wählseite Zuweisen: Formular postet an die Platzvergabe, Abbrechen und Rückweg zeigen auf die Liste, Legende „jetziger Platz“", "1|2|1", has(assignPage, `action="/management/events/`+eventID+`/seats"`)+"|"+
		strconv.Itoa(strings.Count(assignPage, `href="/management/events/`+eventID+`/seats"`))+"|"+has(assignPage, "jetziger Platz"))
	umsetzenPage := orga.get(t, pickAssignURL+"?user_id="+playerIDs[0]).Body
	s.check(t, "Wählseite Umsetzen: jetziger Platz markiert und nicht wählbar", "1|1|0|1", has(umsetzenPage, "Jetziger Platz: <strong>A-01</strong>")+"|"+
		has(umsetzenPage, "seat-map__seat--current")+"|"+has(umsetzenPage, `name="seat" value="A-01"`)+"|"+has(umsetzenPage, `name="seat" value="A-03"`))
	s.check(t, "Liste: „Zuweisen“ ohne Platz, „Umsetzen“ mit Platz", "1|1", has(orga.getHTMX(t, assignmentURL+"?q=Sitzer4").Body, ">Zuweisen</a>")+"|"+
		has(orga.getHTMX(t, assignmentURL+"?q=Sitzer1").Body, ">Umsetzen</a>"))
	s.check(t, "Liste: Link zur Wählseite behält Suche und Filter", "1", has(orga.get(t, assignmentURL+"?q=Sitzer&seat=without").Body,
		`href="/management/events/`+eventID+`/seats/assign?q=Sitzer&amp;seat=without&amp;user_id=`+playerIDs[3]+`"`))
	s.check(t, "Wählseite behält Suche, Filter und Seite für Formular und Rückweg", "1|1", func() string {
		filtered := orga.get(t, pickAssignURL+"?q=Sitzer&seat=with&page=2&user_id="+playerIDs[3]).Body
		return has(filtered, `action="/management/events/`+eventID+`/seats?page=2&amp;q=Sitzer&amp;seat=with"`) + "|" +
			has(filtered, `href="/management/events/`+eventID+`/seats?page=2&amp;q=Sitzer&amp;seat=with"`)
	}())
	// Fehler: unbekannte Person, kaputte oder fehlende Angabe, kein Zahlstatus, kein Plan, unbekanntes Event
	s.check(t, "Wählseite Zuweisen: unbekannt 404, kaputt 404, fehlt 404, nur angemeldet 422, Event ohne Plan 404, unbekanntes Event 404", "404|404|404|422|404|404", strings.Join([]string{
		orga.get(t, pickAssignURL+"?user_id=999999").code(), orga.get(t, pickAssignURL+"?user_id=abc").code(), orga.get(t, pickAssignURL).code(),
		orga.get(t, pickAssignURL+"?user_id="+playerIDs[2]).code(),
		orga.get(t, "/management/events/"+s.smallEventID+"/seats/assign?user_id="+playerIDs[3]).code(),
		orga.get(t, "/management/events/999999/seats/assign?user_id="+playerIDs[3]).code()}, "|"))
	s.check(t, "Wählseite Sperren: Event ohne Plan 404, unbekanntes Event 404", "404|404", orga.get(t, "/management/events/"+s.smallEventID+"/seats/blocks/new").code()+"|"+
		orga.get(t, "/management/events/999999/seats/blocks/new").code())
	s.check(t, "Die Kartenroute gibt es nicht mehr", "0", boolText(orga.getHTMX(t, assignmentURL+"/map?assign="+playerIDs[3]).code() == "200"))
	// Nickname mit HTML erscheint nur maskiert
	s.addAttendee(t, eventID, playerIDs[4], "paid")
	htmlAssignPage := orga.get(t, pickAssignURL+"?user_id="+playerIDs[4]).Body
	s.check(t, "Wählseite Zuweisen: Nickname mit HTML nur maskiert", "1|0", has(htmlAssignPage, "Platz für &lt;b&gt;Sitzer5&lt;/b&gt; wählen")+"|"+has(htmlAssignPage, "<b>Sitzer5</b>"))
	s.exec(t, "DELETE FROM event_attendees WHERE event_id=$1 AND user_id=$2", eventID, playerIDs[4])

	// Der Klick auf den Plan: ein normales Formular (ohne HTMX) mit user_id und seat an die bestehende Route
	clicked := orga.post(t, assignmentURL+"?q=Sitzer&page=1", formValues("user_id", playerIDs[3], "seat", "A-02", "reason", "Nahe am Eingang"))
	s.check(t, "Klick auf freien Platz: zugewiesen, zurück zur Liste mit Suche", "303 "+assignmentURL+"?q=Sitzer|A-02", clicked.codeAndRedirect()+"|"+seatOf(playerIDs[3]))
	s.check(t, "Nach dem Klick: Meldung auf der Liste", "1", has(orga.get(t, assignmentURL+"?q=Sitzer").Body, "Sitzer4 sitzt jetzt auf Platz A-02."))
	orga.deleteHTMX(t, assignmentURL+"/"+playerIDs[3])

	// Ein Klick, der nicht klappt, zeigt die Wählseite mit Meldung, frischer Karte und dem getippten Grund
	takenClick := orga.post(t, assignmentURL, formValues("user_id", playerIDs[3], "seat", "A-01", "reason", "<i>Tür</i>"))
	s.check(t, "Klick auf belegten Platz: 409, Wählseite mit Meldung, Grund bleibt (maskiert), eine Karte", "409|1|1|1|0|1", takenClick.code()+"|"+
		has(takenClick.Body, "Der Platz A-01 ist schon vergeben.")+"|"+has(takenClick.Body, "Platz für Sitzer4 wählen")+"|"+
		has(takenClick.Body, `value="&lt;i&gt;Tür&lt;/i&gt;"`)+"|"+has(takenClick.Body, "<i>Tür</i>")+"|"+boolText(strings.Count(takenClick.Body, `id="seat-map"`) == 1))
	s.check(t, "Klick auf belegten Platz: nichts geändert", "", seatOf(playerIDs[3]))
	s.check(t, "Klick auf Platz außerhalb des Plans: 404 mit Wählseite", "404|1|1", func() string {
		outsidePlan := orga.post(t, assignmentURL, formValues("user_id", playerIDs[3], "seat", "A-04"))
		return outsidePlan.code() + "|" + has(outsidePlan.Body, "Den Platz A-04 gibt es im Sitzplan nicht.") + "|" + has(outsidePlan.Body, "Platz für Sitzer4 wählen")
	}())
	s.check(t, "Klick mit ungültigem Platz: 422 mit Wählseite", "422|1", func() string {
		invalidSeat := orga.post(t, assignmentURL, formValues("user_id", playerIDs[3], "seat", "A2"))
		return invalidSeat.code() + "|" + has(invalidSeat.Body, "Platz für Sitzer4 wählen")
	}())
	s.check(t, "Klick mit zu langem Grund: 422 mit Wählseite, nichts geändert", "422|1|1|", func() string {
		longReason := orga.post(t, assignmentURL, formValues("user_id", playerIDs[3], "seat", "A-02", "reason", strings.Repeat("x", 101)))
		return longReason.code() + "|" + has(longReason.Body, "Der Grund für den Platz darf höchstens") + "|" + has(longReason.Body, "Platz für Sitzer4 wählen") + "|" + seatOf(playerIDs[3])
	}())
	for _, invalid := range invalidLineCharacters {
		s.check(t, "Klick mit "+invalid.name+" im Grund: 422 mit Wählseite, getippter Grund bleibt, nichts geändert", "422|1|1|1|", func() string {
			invalidReason := orga.post(t, assignmentURL, formValues("user_id", playerIDs[3], "seat", "A-02", "reason", invalid.text))
			return invalidReason.code() + "|" + has(invalidReason.Body, `role="alert">`+invalidCharactersMessage) + "|" +
				has(invalidReason.Body, "Platz für Sitzer4 wählen") + "|" + has(invalidReason.Body, `value="Tür`) + "|" + seatOf(playerIDs[3])
		}())
	}
	s.check(t, "Klick für Person ohne Anspruch 422, für Unbekannte 404 (Fehlerseite)", "422|1|404", func() string {
		notEligible := orga.post(t, assignmentURL, formValues("user_id", playerIDs[2], "seat", "A-02"))
		return notEligible.code() + "|" + has(notEligible.Body, "Plätze bekommen nur bezahlte Teilnehmer und die Orga") + "|" +
			orga.post(t, assignmentURL, formValues("user_id", "999999", "seat", "A-02")).code()
	}())

	// ---------- Platzvergabe: sperren ----------
	blockPage := orga.get(t, pickBlockURL+"?q=Sitzer").Body
	s.check(t, "Wählseite Sperren: Titel, freie Plätze als Knöpfe, belegter nicht, Feld „Grund“ (note), keine Person, eine Karte", "1|1|0|1|0|1", has(blockPage, "<h1 class=\"page-title\">Platz sperren</h1>")+"|"+
		has(blockPage, `name="seat" value="A-02"`)+"|"+has(blockPage, `name="seat" value="A-01"`)+"|"+has(blockPage, `name="note"`)+"|"+has(blockPage, `name="user_id"`)+"|"+
		boolText(strings.Count(blockPage, `id="seat-map"`) == 1))
	s.check(t, "Wählseite Sperren: Formular postet an …/seats/blocks mit Suche, Legende ohne „dein Platz“ und „jetziger Platz“, nur der Plan", "1|0|0|0|0", has(blockPage, `action="/management/events/`+eventID+`/seats/blocks?q=Sitzer"`)+"|"+
		has(blockPage, "dein Platz")+"|"+has(blockPage, "jetziger Platz")+"|"+has(blockPage, "seat-holders")+"|"+has(blockPage, "Alle freigeben"))
	s.check(t, "Wählseite Sperren: erster Knopf des Formulars ist der Blindknopf", "1", appearsBefore(blockPage, `<button type="submit" disabled hidden`, `name="seat" value="A-02"`))
	// Kein Dropdown, kein Formular mehr in der Platzvergabe; die Karte „Gesperrte Plätze“ trägt den Knopf
	s.check(t, "Platzvergabe: kein Sperr-Formular, Knopf „Platz sperren“ als Link", "0|1", has(orga.get(t, assignmentURL).Body, `/seats/blocks?`)+"|"+
		has(orga.get(t, assignmentURL+"?q=Sitzer").Body, `href="/management/events/`+eventID+`/seats/blocks/new?q=Sitzer"`))
	block := func(seat, note string) response {
		return orga.postHTMX(t, assignmentURL+"/blocks", formValues("seat", seat, "note", note))
	}
	s.check(t, "Sperren: belegt 409, Grund zu lang 422", "409|422", block("A-01", "").code()+"|"+block("A-02", strings.Repeat("x", 101)).code())
	// Klick ohne HTMX, der nicht klappt: Wählseite mit Meldung, Grund bleibt, nichts gesperrt
	s.check(t, "Sperren ohne HTMX: belegt 409, zu lang 422, außerhalb 404, ungültig 422 – jeweils die Wählseite mit Meldung", "409|1|1|1|422|1|404|1|422|1", func() string {
		taken := orga.post(t, assignmentURL+"/blocks", formValues("seat", "A-01", "note", "<i>Grund</i>"))
		tooLong := orga.post(t, assignmentURL+"/blocks", formValues("seat", "A-02", "note", strings.Repeat("x", 101)))
		outsidePlan := orga.post(t, assignmentURL+"/blocks", formValues("seat", "A-04", "note", ""))
		invalidSeat := orga.post(t, assignmentURL+"/blocks", formValues("seat", "kaputt", "note", ""))
		return taken.code() + "|" + has(taken.Body, "Der Platz A-01 ist schon vergeben.") + "|" +
			boolText(strings.Contains(taken.Body, `value="&lt;i&gt;Grund&lt;/i&gt;"`) && !strings.Contains(taken.Body, "<i>Grund</i>")) + "|" +
			has(taken.Body, "<h1 class=\"page-title\">Platz sperren</h1>") + "|" +
			tooLong.code() + "|" + has(tooLong.Body, "Der Grund darf höchstens") + "|" +
			outsidePlan.code() + "|" + has(outsidePlan.Body, "Den Platz A-04 gibt es im Sitzplan nicht.") + "|" +
			invalidSeat.code() + "|" + has(invalidSeat.Body, "<h1 class=\"page-title\">Platz sperren</h1>")
	}())
	for _, invalid := range invalidLineCharacters {
		s.check(t, "Sperren mit "+invalid.name+" im Grund: 422 mit Wählseite, getippter Grund bleibt", "422|1|1|1", func() string {
			invalidNote := orga.post(t, assignmentURL+"/blocks", formValues("seat", "A-02", "note", invalid.text))
			return invalidNote.code() + "|" + has(invalidNote.Body, `role="alert">`+invalidCharactersMessage) + "|" +
				has(invalidNote.Body, "<h1 class=\"page-title\">Platz sperren</h1>") + "|" + has(invalidNote.Body, `value="Tür`)
		}())
	}
	s.check(t, "Nach den Fehlern ist nichts gesperrt", "0", s.queryText(t, "SELECT count(*) FROM event_seats WHERE event_id=$1 AND user_id IS NULL", eventID))
	clickedBlock := orga.post(t, assignmentURL+"/blocks?q=Sitzer", formValues("seat", "A-03", "note", ""))
	s.check(t, "Sperren per Klick ohne Grund: zurück zur Liste mit Suche, ohne Grund gespeichert", "303 "+assignmentURL+"?q=Sitzer|1|1", clickedBlock.codeAndRedirect()+"|"+
		has(orga.get(t, assignmentURL+"?q=Sitzer").Body, "Platz A-03 gesperrt.")+"|"+
		s.queryText(t, "SELECT count(*) FROM event_seats WHERE event_id=$1 AND seat_group='A' AND seat_number=3 AND user_id IS NULL AND block_note=''", eventID))
	s.check(t, "Wählseite Sperren: gesperrter Platz ist kein Knopf mehr", "0|1", has(orga.get(t, pickBlockURL).Body, `name="seat" value="A-03"`)+"|"+
		has(orga.get(t, pickBlockURL).Body, `name="seat" value="A-02"`))
	s.check(t, "Entsperren des Test-Platzes A-03", "200", orga.deleteHTMX(t, assignmentURL+"/blocks/A-03").code())
	blocked := block("A-02", "<i>Technik</i>")
	s.check(t, "Sperren", "200|1|1", blocked.code()+"|"+has(blocked.header("HX-Trigger"), "Platz A-02 gesperrt.")+"|"+
		s.queryText(t, "SELECT count(*) FROM event_seats WHERE event_id=$1 AND seat_group='A' AND seat_number=2 AND user_id IS NULL AND block_note='<i>Technik</i>'", eventID))
	blockedList := orga.get(t, assignmentURL).Body
	s.check(t, "Platzvergabe: gesperrter Platz in der Tabelle, Grund maskiert, Herkunft „im Event“, Entsperren-Knopf", "1|1|0|1|1", has(blockedList, `<span class="event-seats__label">A-02</span>`)+"|"+
		has(blockedList, "&lt;i&gt;Technik&lt;/i&gt;")+"|"+has(blockedList, "<i>Technik</i>")+"|"+has(blockedList, `class="tag">im Event`)+"|"+
		has(blockedList, `hx-delete="/management/events/`+eventID+`/seats/blocks/A-02?`))
	s.check(t, "Platzvergabe: Wählseite Zuweisen bietet den gesperrten Platz als Knopf an (Orga darf)", "1", has(orga.get(t, pickAssignURL+"?user_id="+playerIDs[3]).Body, `name="seat" value="A-02"`))
	s.check(t, "Gesperrt: Teilnehmer wählen 409, doppelt sperren 409", "409|409", choose(second, "A-02").code()+"|"+block("A-02", "").code())
	page = gast.get(t, eventURL).Body
	s.check(t, "Gesperrt auf der Event-Seite, Grund escaped", "1|1|0", has(page, "seat-map__seat--blocked")+"|"+
		has(page, "gesperrt – &lt;i&gt;Technik&lt;/i&gt;")+"|"+has(page, "<i>Technik</i>"))
	page = anonymous.get(t, eventURL).Body
	s.check(t, "Gesperrt ohne Login: Platz ist gesperrt, der Grund steht nirgends", "1|1|0", strconv.Itoa(strings.Count(page, "seat-map__seat--blocked"))+"|"+
		has(page, `title="A-02 – gesperrt"`)+"|"+strconv.Itoa(strings.Count(page, "Technik")))
	s.check(t, "Planwechsel bei nur einer Sperre: weiterhin gesperrt", "1", func() string {
		s.exec(t, "DELETE FROM event_seats WHERE event_id=$1 AND user_id IS NOT NULL", eventID)
		refused := orga.saveEvent(t, eventID, eventForm(otherPlanID, "2020-01-01T10:00", ""))
		choose(first, "A-01")
		return has(refused.Body, "Plätze reserviert oder gesperrt")
	}())
	unblocked := orga.deleteHTMX(t, assignmentURL+"/blocks/A-02")
	s.check(t, "Entsperren; nochmal 404; ungültig 422", "200|1|404|422", unblocked.code()+"|"+has(unblocked.header("HX-Trigger"), "Platz A-02 entsperrt.")+"|"+
		orga.deleteHTMX(t, assignmentURL+"/blocks/A-02").code()+"|"+orga.deleteHTMX(t, assignmentURL+"/blocks/kaputt").code())
	s.check(t, "Entsperren eines belegten Platzes → 404, Platz bleibt", "404|A-01", orga.deleteHTMX(t, assignmentURL+"/blocks/A-01").code()+"|"+seatOf(playerIDs[0]))

	// ---------- Alle freigeben, danach Planwechsel ----------
	block("A-03", "Orga")
	cleared := orga.deleteHTMX(t, assignmentURL)
	s.check(t, "Alle freigeben", "200|1|0", cleared.code()+"|"+has(cleared.header("HX-Trigger"), "freigegeben: 1 Reservierung, 1 Sperre.")+"|"+
		s.queryText(t, "SELECT count(*) FROM event_seats WHERE event_id=$1", eventID))
	s.check(t, "Danach Planwechsel möglich", "/management/events/"+eventID+"|"+otherPlanID, orga.saveEvent(t, eventID,
		eventForm(otherPlanID, "2020-01-01T10:00", "")).header("HX-Redirect")+"|"+s.queryText(t, "SELECT seating_plan_id FROM events WHERE id=$1", eventID))

	// ---------- Wem der Service geänderte Plätze meldet ----------
	s.checkSeatChangedHook(t, locationID, planID, playerIDs[0], playerIDs[3])

	// ---------- Event löschen nimmt die Plätze mit ----------
	s.exec(t, "DELETE FROM events WHERE id=$1", pastEventID)
	s.check(t, "Plätze des gelöschten Events weg", "0", s.queryText(t, "SELECT count(*) FROM event_seats WHERE event_id=$1", pastEventID))
}

// checkSeatChangedHook prüft am Service, wann er SeatChanged meldet: je Person nach einer Änderung der Orga (mit
// Grund, falls es einen gibt), nicht bei eigener Wahl, bei Sperren und wenn sich nichts geändert hat. Der Sitzplan
// hat die Plätze A-01 bis A-03; paidUserID nimmt als bezahlt teil, orgaUserID als Orga.
func (s *suite) checkSeatChangedHook(t *testing.T, locationID, planID, paidUserID, orgaUserID string) {
	t.Helper()
	ctx := context.Background()

	// 1. Event mit offener Platzwahl und ein Service, der die Meldungen nur sammelt
	eventText := s.queryText(t, `INSERT INTO events (name, starts_at, ends_at, max_participants, min_age, entry_fee_cents, location_id, seating_plan_id, seat_reservation_opens_at)
		VALUES ('Meldeparty 2030', '2030-05-01 18:00+02', '2030-05-03 14:00+02', 10, 0, 2500, $1, $2, '2020-01-01 10:00+01') RETURNING id`, locationID, planID)
	s.addAttendee(t, eventText, paidUserID, "paid")
	s.addAttendee(t, eventText, orgaUserID, "orga")
	eventID, eventErr := strconv.ParseInt(eventText, 10, 64)
	guest, guestErr := strconv.ParseInt(paidUserID, 10, 64)
	member, memberErr := strconv.ParseInt(orgaUserID, 10, 64)
	if eventErr != nil || guestErr != nil || memberErr != nil {
		t.Fatalf("setup kaputt: event=%q gast=%q orga=%q", eventText, paidUserID, orgaUserID)
	}
	names := map[int64]string{guest: "Gast", member: "Orga"}
	var reported []string
	service := seats.NewService(s.db, s.appLogger)
	service.SeatChanged.Add(func(_ context.Context, change seats.SeatChange) error {
		reported = append(reported, names[change.UserID]+":"+change.Reason+":"+boolText(change.EventID == eventID))
		return nil
	})
	seat := func(number int) seats.Seat { return seats.Seat{Group: "A", Number: number} }

	// 2. Die Schritte bauen aufeinander auf; Erwartung: Ergebnis|Meldungen (Person:Grund:richtiges Event)
	steps := []struct {
		name, want string
		run        func() error
	}{
		{"Zuweisen mit Grund", "ok|Gast:Nahe der Tür:1", func() error { _, err := service.Assign(ctx, eventID, guest, seat(1), "Nahe der Tür"); return err }},
		{"derselbe Platz noch einmal", "ok|", func() error { _, err := service.Assign(ctx, eventID, guest, seat(1), "Nahe der Tür"); return err }},
		{"Umsetzen ohne Grund", "ok|Gast::1", func() error { _, err := service.Assign(ctx, eventID, guest, seat(2), ""); return err }},
		{"belegter Platz", seats.ErrSeatTaken.Error() + "|", func() error { _, err := service.Assign(ctx, eventID, member, seat(2), ""); return err }},
		{"Sperren", "ok|", func() error { return service.Block(ctx, eventID, seat(3), "Technik") }},
		{"Entsperren", "ok|", func() error { _, err := service.Unblock(ctx, eventID, seat(3)); return err }},
		{"noch einmal sperren", "ok|", func() error { return service.Block(ctx, eventID, seat(3), "Technik") }},
		{"Umsetzen auf den gesperrten Platz", "ok|Gast:Am Rand:1", func() error { _, err := service.Assign(ctx, eventID, guest, seat(3), "Am Rand"); return err }},
		{"abgelehnter Grund", invalidCharactersMessage + "|", func() error {
			_, err := service.Assign(ctx, eventID, guest, seat(1), "Tür\x1bnah")
			currentSeat, loadErr := service.GetSeatOf(ctx, eventID, guest)
			if loadErr != nil || currentSeat == nil || *currentSeat != seat(3) {
				return fmt.Errorf("platz geändert: %v (%v)", currentSeat, loadErr)
			}
			if err != nil && strings.HasPrefix(err.Error(), invalidCharactersMessage) {
				return errors.New(invalidCharactersMessage)
			}
			return err
		}},
		{"Freigeben", "ok|Gast::1", func() error { _, err := service.Release(ctx, eventID, guest); return err }},
		{"Freigeben ohne Platz", "ok|", func() error { _, err := service.Release(ctx, eventID, guest); return err }},
		{"eigene Wahl", "ok|", func() error { _, err := service.Choose(ctx, eventID, guest, seat(1)); return err }},
		{"eigener Wechsel", "ok|", func() error { _, err := service.Choose(ctx, eventID, guest, seat(2)); return err }},
		{"selbst freigeben", "ok|", func() error { _, err := service.ReleaseOwn(ctx, eventID, guest); return err }},
		{"wieder selbst wählen", "ok|", func() error { _, err := service.Choose(ctx, eventID, guest, seat(1)); return err }},
		{"Orga-Mitglied zuweisen", "ok|Orga::1", func() error { _, err := service.Assign(ctx, eventID, member, seat(2), ""); return err }},
		{"dritten Platz sperren", "ok|", func() error { return service.Block(ctx, eventID, seat(3), "") }},
		{"Alle freigeben: je Person, nicht für die Sperre", "ok|Gast::1,Orga::1", func() error { _, _, err := service.ClearAll(ctx, eventID); return err }},
		{"Alle freigeben ohne Plätze", "ok|", func() error { _, _, err := service.ClearAll(ctx, eventID); return err }},
	}
	for _, step := range steps {
		reported = nil
		outcome := outcomeOf(step.run())
		slices.Sort(reported)
		s.check(t, "Meldung über geänderte Plätze: "+step.name, step.want, outcome+"|"+strings.Join(reported, ","))
	}
	s.exec(t, "DELETE FROM events WHERE id=$1", eventID)
}
