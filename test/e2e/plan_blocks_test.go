//go:build e2e

package e2e

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// planBlocksCells baut die Felder des Sitzplans „Sperrreihe“ (8 × 5): Plätze A-01 bis A-05 und ein
// Tisch. blocks sperrt Plätze im Plan: Platznummer → Grund („“ = ohne Grund).
func planBlocksCells(t *testing.T, blocks map[int]string) string {
	t.Helper()
	var cells []string
	for number := 1; number <= 5; number++ {
		cell := `{"x":` + strconv.Itoa(number) + `,"y":2,"type":"seat","group":"A","number":` + strconv.Itoa(number)
		if reason, isBlocked := blocks[number]; isBlocked {
			cell += `,"blocked":true`
			if reason != "" {
				quotedReason, err := json.Marshal(reason)
				if err != nil {
					t.Fatalf("grund kodieren: %v", err)
				}
				cell += `,"blockNote":` + string(quotedReason)
			}
		}
		cells = append(cells, cell+"}")
	}
	return "[" + strings.Join(append(cells, `{"x":1,"y":3,"type":"table"}`), ",") + "]"
}

// testPlanBlocks prüft die Sperren im Sitzplan (Issue #173): der Editor sperrt Plätze mit Grund, die
// Sperre gilt sofort in laufenden und kommenden Events (nicht in vergangenen), Teilnehmer bekommen
// den Platz nie, die Orga vergibt ihn und hebt die Sperre damit nur für dieses Event auf, wer den
// Platz schon hat, behält ihn, „Entsperren“ und „Alle freigeben“, was mit einer Aufhebung passiert, wenn
// der Editor die Sperre wegnimmt, und der Planwechsel des Events.
func (s *suite) testPlanBlocks(t *testing.T) {
	anonymous := s.anonymous
	gast := s.gastClient
	orga := s.orgaClient
	if gast == nil || orga == nil {
		t.Fatalf("sitzungen fehlen – vorige bereiche fehlgeschlagen")
	}

	// ---------- Aufbau: Plan, drei Events (läuft, kommt, vorbei), Teilnehmer ----------
	locationID, planID := s.createSeatingPlanInSQL(t, "Sperrhalle", "Sperrreihe", planBlocksCells(t, nil), seatHallGroups, 5)
	otherPlanID := s.queryText(t, `INSERT INTO seating_plans (location_id, name, width, height) VALUES ($1, 'Leer', 5, 5) RETURNING id`, locationID)
	runningEventID := s.queryText(t, `INSERT INTO events (name, starts_at, ends_at, max_participants, min_age, entry_fee_cents, location_id, seating_plan_id, seat_reservation_opens_at)
		VALUES ('Sperrparty läuft', '2020-01-01 10:00+01', '2099-01-01 10:00+01', 10, 0, 2500, $1, $2, '2020-01-01 10:00+01') RETURNING id`, locationID, planID)
	upcomingEventID := s.createEvent(t, "Sperrparty kommt", "max_participants=10&min_age=0&max_tournament_tokens=0&location_id="+locationID+"&seating_plan_id="+planID)
	s.exec(t, "UPDATE events SET seat_reservation_opens_at = '2020-01-01 10:00+01' WHERE id=$1", upcomingEventID)
	pastEventID := s.queryText(t, `INSERT INTO events (name, starts_at, ends_at, max_participants, min_age, entry_fee_cents, location_id, seating_plan_id)
		VALUES ('Sperrparty war', '2020-05-01 18:00+02', '2020-05-03 14:00+02', 10, 0, 2500, $1, $2) RETURNING id`, locationID, planID)
	if runningEventID == "" || upcomingEventID == "" || pastEventID == "" {
		t.Fatalf("events fehlen")
	}
	nicknames := []string{"Sperrer1", "Sperrer2", "Sperrer3"}
	players := make([]*client, len(nicknames))
	playerIDs := make([]string, len(nicknames))
	for i, nickname := range nicknames {
		email := "sperrer" + strconv.Itoa(i+1) + "@example.org"
		s.registerPlayer(t, nickname, email)
		players[i] = s.loginPlayer(t, email)
		playerIDs[i] = s.queryText(t, "SELECT id FROM users WHERE email=$1", email)
		s.addAttendee(t, runningEventID, playerIDs[i], "paid")
	}
	first, second, third := players[0], players[1], players[2]
	s.addAttendee(t, upcomingEventID, playerIDs[0], "paid")
	s.addAttendee(t, pastEventID, playerIDs[2], "paid")
	choose := func(player *client, eventID, seat string) response {
		return player.post(t, "/events/"+eventID+"/seat", formValues("seat", seat))
	}
	seatOf := func(eventID, userID string) string {
		return s.queryText(t, "SELECT seat_group || '-' || lpad(seat_number::text, 2, '0') FROM event_seats WHERE event_id=$1 AND user_id=$2", eventID, userID)
	}
	// blockedSeatsOnPage zählt die gesperrten Plätze auf der Karte der Event-Seite
	blockedSeatsOnPage := func(eventID string) string {
		return strconv.Itoa(strings.Count(first.get(t, "/events/"+eventID).Body, "seat-map__seat--blocked"))
	}
	liftedCount := func(eventID string) string {
		return s.queryText(t, "SELECT count(*) FROM event_lifted_plan_blocks WHERE event_id=$1", eventID)
	}
	runningAssignmentURL := "/management/events/" + runningEventID + "/seats"
	assign := func(eventID, userID, seat string) response {
		return orga.postHTMX(t, "/management/events/"+eventID+"/seats", formValues("user_id", userID, "seat", seat))
	}

	// ---------- Editor: Sperren setzen, prüfen, Rechte ----------
	planURL := "/management/locations/" + locationID + "/seating-plans/" + planID
	planVersion := func() string {
		return s.queryText(t, "SELECT (extract(epoch FROM updated_at) * 1000000)::bigint FROM seating_plans WHERE id=$1", planID)
	}
	saveCells := func(cells string) response {
		return orga.postHTMX(t, planURL, formValues("name", "Sperrreihe", "width", "8", "height", "5", "cells", cells,
			"groups", seatHallGroups, "version", planVersion()))
	}
	savePlan := func(blocks map[int]string) response { return saveCells(planBlocksCells(t, blocks)) }
	saved := savePlan(map[int]string{2: "Orga-Tisch", 3: "<b>Technik</b>"})
	s.check(t, "Editor: zwei Plätze sperren", "200|1|0|1|1", saved.code()+"|"+has(saved.Body, "Sitzplan gespeichert.")+"|"+has(saved.Body, "Schon vergeben")+"|"+
		s.queryText(t, `SELECT count(*) FROM seating_plans WHERE id=$1 AND cells @> '[{"group":"A","number":2,"blocked":true,"blockNote":"Orga-Tisch"}]'`, planID)+"|"+
		s.queryText(t, `SELECT count(*) FROM seating_plans WHERE id=$1 AND cells @> '[{"group":"A","number":3,"blocked":true}]'`, planID))
	withTableCell := func(cell string) string {
		return strings.Replace(planBlocksCells(t, nil), `{"x":1,"y":3,"type":"table"}`, cell, 1)
	}
	for _, invalid := range []struct{ description, cell string }{
		{"Sperre auf einem Tisch", `{"x":1,"y":3,"type":"table","blocked":true}`},
		{"Grund ohne Sperre", `{"x":1,"y":3,"type":"seat","blockNote":"Grund"}`},
		{"Grund zu lang", `{"x":1,"y":3,"type":"seat","blocked":true,"blockNote":"` + strings.Repeat("x", 101) + `"}`},
		{"Grund mit Leerzeichen am Rand", `{"x":1,"y":3,"type":"seat","blocked":true,"blockNote":" Grund"}`},
	} {
		refused := saveCells(withTableCell(invalid.cell))
		s.check(t, "Editor: "+invalid.description+" → 422", "422|1", refused.code()+"|"+has(refused.Body, "Eine Sperre gibt es nur bei Plätzen"))
	}
	s.check(t, "Editor: ohne Login → Login, Teilnehmer 403", "1|403", has(anonymous.post(t, planURL, formValues()).redirectURL(), "/login")+"|"+
		gast.postHTMX(t, planURL, formValues()).code())
	s.check(t, "Editor: Plan nach den Fehlern unverändert", "1", s.queryText(t, `SELECT count(*) FROM seating_plans WHERE id=$1 AND cells @> '[{"group":"A","number":2,"blocked":true}]'`, planID))

	// ---------- Die Sperre gilt in laufenden und kommenden Events, nicht in vergangenen ----------
	s.exec(t, `INSERT INTO event_seats (event_id, seating_plan_id, seat_group, seat_number, user_id) VALUES ($1, $2, 'A', 2, $3)`,
		pastEventID, planID, playerIDs[2]) // das vergangene Event hat A-02 vergeben, damit seine Seite einen Plan zeigt
	runningPage := second.get(t, "/events/"+runningEventID).Body
	s.check(t, "Laufendes Event: zwei gesperrte Plätze, Grund escaped, nicht wählbar", "2|1|0|1|0", blockedSeatsOnPage(runningEventID)+"|"+
		has(runningPage, "gesperrt – Orga-Tisch")+"|"+has(runningPage, "<b>Technik</b>")+"|"+has(runningPage, "gesperrt – &lt;b&gt;Technik&lt;/b&gt;")+"|"+
		has(runningPage, `name="seat" value="A-02"`))
	s.check(t, "Kommendes Event: zwei gesperrte Plätze", "2", blockedSeatsOnPage(upcomingEventID))
	s.check(t, "Vergangenes Event: keine Sperre aus dem Plan", "0", blockedSeatsOnPage(pastEventID))
	s.check(t, "Gast sieht die gesperrten Plätze auf der Karte", "2", strconv.Itoa(strings.Count(anonymous.get(t, "/events/"+runningEventID).Body, "seat-map__seat--blocked")))
	s.check(t, "Verwaltung: Karte zählt Sperren aus dem Sitzplan", "1", has(orga.get(t, "/management/events/"+runningEventID).Body, "2 gesperrt (davon 2 aus dem Sitzplan)"))
	assignmentPage := orga.get(t, runningAssignmentURL).Body
	s.check(t, "Platzvergabe: Liste mit Herkunft und Grund, Kennzahl, Rückfrage beim Entsperren", "1|1|2|2|1", has(assignmentPage, "Gesperrte Plätze")+"|"+
		has(assignmentPage, "Orga-Tisch")+"|"+strconv.Itoa(strings.Count(assignmentPage, `class="tag">im Sitzplan`))+"|"+
		strconv.Itoa(strings.Count(assignmentPage, "nur für dieses Event entsperren"))+"|"+has(assignmentPage, "(davon 2 aus dem Sitzplan)"))

	// ---------- Teilnehmer bekommen den Platz nie ----------
	s.check(t, "Wählen: gesperrter Platz 409, Plan-Sperre ohne Grund 409, freier Platz 303", "409|409|303", choose(first, runningEventID, "A-02").code()+"|"+
		choose(first, runningEventID, "A-03").code()+"|"+choose(first, runningEventID, "A-01").code())
	s.check(t, "Wählen im kommenden Event: gesperrt 409", "409", choose(first, upcomingEventID, "A-02").code())
	s.check(t, "Nach den Fehlern nur der freie Platz", "A-01", seatOf(runningEventID, playerIDs[0]))

	// ---------- Die Orga vergibt einen gesperrten Platz: Sperre nur für dieses Event aufgehoben ----------
	assignPage := orga.get(t, runningAssignmentURL+"/assign?user_id="+playerIDs[1]).Body
	s.check(t, "Wählseite Zuweisen: gesperrte Plätze sind Knöpfe mit Hinweis und Herkunft, genau eine Karte", "1|1|1|1", has(assignPage, `name="seat" value="A-02"`)+"|"+
		has(assignPage, "Auch gesperrte Plätze (schraffiert) lassen sich wählen")+"|"+has(assignPage, "gesperrt (Orga-Tisch), im Sitzplan – wählen hebt die Sperre auf")+"|"+
		boolText(strings.Count(assignPage, `id="seat-map"`) == 1))
	assigned := assign(runningEventID, playerIDs[1], "A-02")
	s.check(t, "Zuweisen auf gesperrten Platz: Sperre aufgehoben, nur hier", "200|1|A-02|1|0", assigned.code()+"|"+
		has(assigned.header("HX-Trigger"), "Sperrer2 sitzt jetzt auf Platz A-02. Die Sperre des Platzes ist f")+"|"+
		seatOf(runningEventID, playerIDs[1])+"|"+liftedCount(runningEventID)+"|"+liftedCount(upcomingEventID))
	s.check(t, "Kommendes Event: A-02 bleibt gesperrt", "409|2", choose(first, upcomingEventID, "A-02").code()+"|"+blockedSeatsOnPage(upcomingEventID))
	s.check(t, "Laufendes Event: nur A-03 noch gesperrt", "1", blockedSeatsOnPage(runningEventID))
	moved := assign(runningEventID, playerIDs[1], "A-04")
	s.check(t, "Umsetzen auf einen freien Platz meldet keine Aufhebung", "1|0", has(moved.header("HX-Trigger"), "Sperrer2 umgesetzt: von A-02 auf A-04.")+"|"+
		has(moved.header("HX-Trigger"), "Sperre des Platzes"))
	released := orga.deleteHTMX(t, runningAssignmentURL+"/"+playerIDs[1])
	s.check(t, "Freigeben, dann wählt ein Teilnehmer A-02: die Sperre kommt nicht zurück", "200|303|A-02", released.code()+"|"+
		choose(third, runningEventID, "A-02").code()+"|"+seatOf(runningEventID, playerIDs[2]))
	s.check(t, "Vergangenes Event: Orga setzt auf gesperrten Platz, keine Aufhebung, keine Meldung", "200|0|0", func() string {
		moveInPast := assign(pastEventID, playerIDs[2], "A-03")
		return moveInPast.code() + "|" + liftedCount(pastEventID) + "|" + has(moveInPast.header("HX-Trigger"), "Sperre des Platzes")
	}())
	s.exec(t, "DELETE FROM event_seats WHERE event_id=$1", pastEventID)

	// ---------- Der Editor ändert später: für freie Plätze gilt der neue Stand sofort ----------
	savePlan(map[int]string{2: "Orga-Tisch", 4: "Notausgang"})
	s.check(t, "Editor später: A-04 gesperrt (frei) 409, A-03 wieder frei 303", "409|303", choose(second, runningEventID, "A-04").code()+"|"+choose(second, runningEventID, "A-03").code())
	s.check(t, "Aufgehobene Sperre bleibt aufgehoben, Sperrer3 sitzt weiter auf A-02", "A-02|1", seatOf(runningEventID, playerIDs[2])+"|"+blockedSeatsOnPage(runningEventID))
	s.check(t, "Kommendes Event: Plan-Sperren A-02 und A-04", "2", blockedSeatsOnPage(upcomingEventID))

	// ---------- Wer den Platz schon hat, behält ihn ----------
	s.check(t, "Sperrer1 wählt A-05 (frei)", "303|A-05", choose(first, runningEventID, "A-05").code()+"|"+seatOf(runningEventID, playerIDs[0]))
	held := savePlan(map[int]string{2: "Orga-Tisch", 4: "Notausgang", 5: "kaputt"})
	s.check(t, "Editor: A-05 gesperrt, aber vergeben – der Hinweis nennt ihn", "200|1|1|A-05", held.code()+"|"+has(held.Body, "Schon vergeben ist der Platz A-05")+"|"+
		has(held.Body, "erst nach der Freigabe gesperrt")+"|"+seatOf(runningEventID, playerIDs[0]))
	s.check(t, "Editor: nochmal speichern wiederholt den Hinweis nicht", "0", has(savePlan(map[int]string{2: "Orga-Tisch", 4: "Notausgang", 5: "kaputt"}).Body, "Schon vergeben"))
	s.check(t, "Gehaltener Platz erscheint als vergeben, nicht als gesperrt", "1", blockedSeatsOnPage(runningEventID))
	s.check(t, "Wer ihn hat, wählt ihn nochmal ohne Fehler", "303", choose(first, runningEventID, "A-05").code())
	freed := first.deleteHTMX(t, "/events/"+runningEventID+"/seat")
	s.check(t, "Nach der Freigabe ist A-05 gesperrt", "200|409|2", freed.code()+"|"+choose(second, runningEventID, "A-05").code()+"|"+blockedSeatsOnPage(runningEventID))

	// ---------- Entsperren und Sperren in der Platzvergabe ----------
	unblocked := orga.deleteHTMX(t, runningAssignmentURL+"/blocks/A-04")
	s.check(t, "Entsperren einer Plan-Sperre: nur für dieses Event", "200|1|1|0|0", unblocked.code()+"|"+
		has(unblocked.header("HX-Trigger"), "Platz A-04 entsperrt. Die Sperre aus dem Sitzplan ist nur f")+"|"+
		s.queryText(t, "SELECT count(*) FROM event_lifted_plan_blocks WHERE event_id=$1 AND seat_group='A' AND seat_number=4", runningEventID)+"|"+
		s.queryText(t, "SELECT count(*) FROM event_seats WHERE event_id=$1 AND user_id IS NULL", runningEventID)+"|"+liftedCount(upcomingEventID))
	s.check(t, "Nochmal entsperren → 404, freier Platz → 404", "404|404", orga.deleteHTMX(t, runningAssignmentURL+"/blocks/A-04").code()+"|"+
		orga.deleteHTMX(t, runningAssignmentURL+"/blocks/A-01").code())
	s.check(t, "Kommendes Event: A-04 bleibt gesperrt", "409", choose(first, upcomingEventID, "A-04").code())
	planBlockedAgain := orga.postHTMX(t, runningAssignmentURL+"/blocks", formValues("seat", "A-05", "note", "doppelt"))
	eventBlocked := orga.postHTMX(t, runningAssignmentURL+"/blocks", formValues("seat", "A-04", "note", "Technik"))
	s.check(t, "Sperren: Plan-Sperre (A-05) schon gesperrt 409, aufgehobene (A-04) 200 mit Sperre des Events", "409|200|1", planBlockedAgain.code()+"|"+eventBlocked.code()+"|"+
		s.queryText(t, "SELECT count(*) FROM event_seats WHERE event_id=$1 AND seat_group='A' AND seat_number=4 AND user_id IS NULL AND block_note='Technik'", runningEventID))
	unblockedEvent := orga.deleteHTMX(t, runningAssignmentURL+"/blocks/A-04")
	s.check(t, "Entsperren einer Sperre des Events: keine Aufhebung dazu", "200|0|2", unblockedEvent.code()+"|"+
		has(unblockedEvent.header("HX-Trigger"), "Sperre aus dem Sitzplan")+"|"+liftedCount(runningEventID))
	orgaRoleSQL := "(SELECT id FROM roles WHERE name='Orga')"
	s.exec(t, "DELETE FROM role_permissions WHERE permission='seats.manage' AND role_id="+orgaRoleSQL)
	s.check(t, "Ohne seats.manage: Entsperren und Zuweisen 403", "403|403", orga.deleteHTMX(t, runningAssignmentURL+"/blocks/A-05").code()+"|"+
		assign(runningEventID, playerIDs[1], "A-05").code())
	s.exec(t, "INSERT INTO role_permissions (role_id, permission) SELECT "+orgaRoleSQL+", 'seats.manage'")

	// ---------- Alle freigeben bringt die Sperren aus dem Sitzplan zurück ----------
	// Stand: Sperrer3 sitzt auf A-02, Sperrer2 auf A-03; die Sperren auf A-02 und A-04 sind aufgehoben
	clearPage := orga.get(t, runningAssignmentURL).Body
	s.check(t, "Vor dem Freigeben: Karte mit zwei aufgehobenen Sperren", "1|1", has(clearPage, "Alle Plätze freigeben")+"|"+
		has(clearPage, "2 aufgehobene Sperren aus dem Sitzplan gelten danach wieder."))
	cleared := orga.deleteHTMX(t, runningAssignmentURL)
	s.check(t, "Alle freigeben: Aufhebungen weg, Sperren des Plans wieder da (A-02, A-04, A-05)", "200|1|0|0|3", cleared.code()+"|"+
		has(cleared.header("HX-Trigger"), "freigegeben: 2 Reservierungen, 0 Sperren.")+"|"+liftedCount(runningEventID)+"|"+
		s.queryText(t, "SELECT count(*) FROM event_seats WHERE event_id=$1", runningEventID)+"|"+blockedSeatsOnPage(runningEventID))

	// ---------- Der Editor nimmt eine Sperre weg und setzt sie neu: sie gilt wieder, auch wo sie aufgehoben war ----------
	// Stand: A-02, A-04 und A-05 sind im Plan gesperrt, nichts ist aufgehoben, alle Plätze sind frei
	orga.deleteHTMX(t, runningAssignmentURL+"/blocks/A-04")
	s.check(t, "A-04 im Event entsperrt: eine Aufhebung", "1", liftedCount(runningEventID))
	savePlan(map[int]string{2: "Orga-Tisch", 5: "kaputt"})
	s.check(t, "Editor nimmt die Sperre A-04 weg: die Aufhebung geht mit", "0", liftedCount(runningEventID))
	savePlan(map[int]string{2: "Orga-Tisch", 4: "Notausgang", 5: "kaputt"})
	s.check(t, "Editor sperrt A-04 wieder: Teilnehmer bekommt ihn nicht", "409|", choose(second, runningEventID, "A-04").code()+"|"+seatOf(runningEventID, playerIDs[1]))

	// Eine Aufhebung auf einem Platz, den der Plan gerade nicht sperrt, darf eine spätere Sperre nicht aushebeln
	liftInSQL := func(seatNumber int) {
		s.exec(t, "INSERT INTO event_lifted_plan_blocks (event_id, seating_plan_id, seat_group, seat_number) VALUES ($1, $2, 'A', $3)", runningEventID, planID, seatNumber)
	}
	liftInSQL(1)
	savePlan(map[int]string{1: "Technik", 2: "Orga-Tisch", 4: "Notausgang", 5: "kaputt"})
	s.check(t, "Übrig gebliebene Aufhebung auf A-01, dann im Editor gesperrt: Teilnehmer bekommt ihn nicht", "409||0", choose(second, runningEventID, "A-01").code()+"|"+
		seatOf(runningEventID, playerIDs[1])+"|"+liftedCount(runningEventID))

	// Gegenprobe: Wer nur eine Wand zeichnet, lässt die Aufhebung auf einem weiter gesperrten Platz stehen, eine übrig gebliebene geht
	savePlan(map[int]string{2: "Orga-Tisch", 4: "Notausgang", 5: "kaputt"})
	orga.deleteHTMX(t, runningAssignmentURL+"/blocks/A-04")
	liftInSQL(3)
	withWall := saveCells(strings.Replace(planBlocksCells(t, map[int]string{2: "Orga-Tisch", 4: "Notausgang", 5: "kaputt"}), "[", `[{"x":7,"y":0,"type":"wall"},`, 1))
	s.check(t, "Nur eine Wand geändert: die Aufhebung auf A-04 bleibt, die übrige auf A-03 geht", "200|A4|303", withWall.code()+"|"+
		s.queryText(t, "SELECT string_agg(seat_group || seat_number, ',' ORDER BY seat_number) FROM event_lifted_plan_blocks WHERE event_id=$1", runningEventID)+"|"+
		choose(second, runningEventID, "A-04").code())
	orga.deleteHTMX(t, runningAssignmentURL)
	savePlan(map[int]string{2: "Orga-Tisch", 4: "Notausgang", 5: "kaputt"})
	s.check(t, "Danach wieder drei gesperrte Plätze, keine Aufhebung", "3|0", blockedSeatsOnPage(runningEventID)+"|"+liftedCount(runningEventID))

	// ---------- Planwechsel des Events nimmt die Aufhebungen des alten Plans mit ----------
	assign(upcomingEventID, playerIDs[0], "A-02")
	orga.deleteHTMX(t, "/management/events/"+upcomingEventID+"/seats/"+playerIDs[0])
	s.check(t, "Kommendes Event: A-02 aufgehoben", "1", liftedCount(upcomingEventID))
	eventForm := func(planID string) url.Values {
		return formValues("name", "Sperrparty kommt", "starts_at", "2030-08-10T18:00", "ends_at", "2030-08-12T14:00", "max_participants", "10",
			"min_age", "0", "max_tournament_tokens", "0", "location_id", locationID, "seating_plan_id", planID, "seat_reservation_opens_at", "2020-01-01T10:00")
	}
	changePlan := orga.saveEvent(t, upcomingEventID, eventForm(otherPlanID))
	s.check(t, "Planwechsel mit aufgehobener Sperre klappt, Aufhebung weg", "/management/events/"+upcomingEventID+"|"+otherPlanID+"|0", changePlan.header("HX-Redirect")+"|"+
		s.queryText(t, "SELECT seating_plan_id FROM events WHERE id=$1", upcomingEventID)+"|"+liftedCount(upcomingEventID))
	s.exec(t, "INSERT INTO event_seats (event_id, seating_plan_id, seat_group, seat_number, block_note) VALUES ($1, $2, 'B', 1, 'x')", upcomingEventID, otherPlanID)
	s.check(t, "Planwechsel verhindert weiter der Schutz reservierter Plätze", "1|"+otherPlanID, has(orga.saveEvent(t, upcomingEventID,
		eventForm(planID)).Body, "Plätze reserviert oder gesperrt")+"|"+s.queryText(t, "SELECT seating_plan_id FROM events WHERE id=$1", upcomingEventID))

	// ---------- Aufräumen: die Events laufen sonst bis 2099 durch die späteren Bereiche ----------
	s.exec(t, "DELETE FROM events WHERE id = ANY ($1::bigint[])", []int64{mustParseID(t, runningEventID), mustParseID(t, upcomingEventID), mustParseID(t, pastEventID)})
	s.check(t, "Events gelöscht: Plätze und Aufhebungen weg", "0|0", s.queryText(t, "SELECT count(*) FROM event_seats WHERE seating_plan_id=$1 OR seating_plan_id=$2", planID, otherPlanID)+"|"+
		s.queryText(t, "SELECT count(*) FROM event_lifted_plan_blocks WHERE event_id=$1", runningEventID))
}

// mustParseID liest die ID eines Datensatzes aus dem Text einer Abfrage.
func mustParseID(t *testing.T, id string) int64 {
	t.Helper()
	parsedID, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		t.Fatalf("id %q: %v", id, err)
	}
	return parsedID
}
