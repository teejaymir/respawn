//go:build e2e

// Sperrfolgen der Plätze und Sitzpläne (internal/seats, internal/locations). Wie zwei Vorgänge ineinanderlaufen, steht in
// lock_order_test.go.

package e2e

import (
	"context"
	"strconv"
	"testing"

	"respawn/internal/events"
	"respawn/internal/locations"
	"respawn/internal/seats"
)

// testLocksSeats prüft die Sperrfolgen der Plätze und Sitzpläne.
func (s *suite) testLocksSeats(t *testing.T) {
	s.testLocksSeatingPlanChange(t)
	s.testLocksClearedSeats(t)
	s.testLocksSavedSeatingPlan(t)
	s.testLocksLocationDeletion(t)
}

// lockSeatService baut den Service der Plätze ohne Empfänger: Über einen geänderten Platz erfährt niemand etwas.
func (s *suite) lockSeatService() *seats.Service {
	return seats.NewService(s.db, s.appLogger)
}

// testLocksSeatingPlanChange belegt einen Platz, während der Sitzplan des Events wechselt oder das
// Event gelöscht wird.
func (s *suite) testLocksSeatingPlanChange(t *testing.T) {
	// Sitzplan wechseln: sperrt das Event und prüft dann die belegten und gesperrten Plätze. Die
	// Orga belegt gleichzeitig einen für das Event gesperrten Platz
	guest := s.lockUser(t, "SperrSitzer")
	eventID := s.lockEvent(t, "Sperre Sitzplan", "paid", guest)
	planID := s.lockSeatingPlan(t, eventID, "Sperrsaal", "A-01")
	otherPlanID := s.lockOtherSeatingPlan(t, planID)
	s.exec(t, "INSERT INTO event_lifted_plan_blocks (event_id, seating_plan_id, seat_group, seat_number) VALUES ($1, $2, 'A', 4)", eventID, planID)
	changed, reserved := s.crossLocks(t,
		heldRow{"SELECT 1 FROM event_lifted_plan_blocks WHERE event_id = $1 FOR UPDATE", []any{eventID}},
		s.changeSeatingPlan(t, eventID, otherPlanID), s.reserveSeat(eventID, guest, "A", 1))
	s.check(t, "Sitzplan wechseln und Platz belegen: Wechsel abgelehnt, Platz belegt", events.ErrSeatsReserved.Error()+"|ok", changed+"|"+reserved)
	s.check(t, "… der alte Plan gilt, die Sperre ist durch die Person ersetzt", "true|A1:true", s.queryText(t, `
		SELECT (seating_plan_id = $2)::text || '|' || (SELECT string_agg(seat_group || seat_number || ':' || (user_id = $3)::text, ',')
		FROM event_seats WHERE event_id = $1) FROM events WHERE id = $1`, eventID, planID, guest))

	// Event löschen: Wer gleichzeitig einen Platz wählt, findet das Event nicht mehr
	chooser, other := s.lockUser(t, "SperrWähler"), s.lockUser(t, "SperrWähler2")
	deletedEventID := s.lockEvent(t, "Sperre Platzwahl", "orga", chooser, other)
	s.lockSeatingPlan(t, deletedEventID, "Sperrloge")
	deleted, reserved := s.crossLocks(t, heldAttendee(deletedEventID, other),
		lockSide{"Event löschen", func(ctx context.Context) string {
			return outcomeOf(events.NewStore(s.db).Delete(ctx, deletedEventID))
		}}, s.reserveSeat(deletedEventID, chooser, "A", 2))
	s.check(t, "Event löschen und Platz belegen: gelöscht, Event nicht gefunden", "ok|"+seats.ErrEventNotFound.Error(), deleted+"|"+reserved)
}

// lockOtherSeatingPlan legt an der Location des Sitzplans einen zweiten, leeren an und liefert seine ID.
func (s *suite) lockOtherSeatingPlan(t *testing.T, planID int64) int64 {
	t.Helper()
	return s.lockID(t, `INSERT INTO seating_plans (location_id, name, width, height)
		SELECT location_id, name || ' neu', 5, 5 FROM seating_plans WHERE id = $1 RETURNING id`, planID)
}

// changeSeatingPlan gibt dem Event einen anderen Sitzplan derselben Location; sonst bleibt es, wie es ist.
func (s *suite) changeSeatingPlan(t *testing.T, eventID, newPlanID int64) lockSide {
	t.Helper()
	event, err := events.NewStore(s.db).Get(context.Background(), eventID, 0)
	if err != nil {
		t.Fatalf("event laden: %v", err)
	}
	input := events.Input{Name: event.Name, StartsAt: &event.StartsAt, EndsAt: &event.EndsAt, MaxParticipants: &event.MaxParticipants,
		MinAge: &event.MinAge, LocationID: event.LocationID, SeatingPlanID: &newPlanID, MaxTournamentTokens: &event.MaxTournamentTokens,
		EntryFeeCents: &event.EntryFeeCents}
	return lockSide{"Sitzplan wechseln", func(ctx context.Context) string {
		_, _, err := events.NewStore(s.db).Update(ctx, eventID, event.UpdatedAt, input)
		return outcomeOf(err)
	}}
}

// reserveSeat belegt als Orga einen Platz für ein Konto.
func (s *suite) reserveSeat(eventID, userID int64, group string, number int) lockSide {
	return lockSide{"Platz belegen", func(ctx context.Context) string {
		_, err := s.lockSeatService().Assign(ctx, eventID, userID, seats.Seat{Group: group, Number: number}, "")
		return outcomeOf(err)
	}}
}

// lockSeatingPlan gibt dem Event eine eigene Location mit Sitzplan (Plätze A-01 bis A-04), sperrt
// blockedSeats (z. B. "A-01") für das Event und liefert die ID des Plans.
func (s *suite) lockSeatingPlan(t *testing.T, eventID int64, name string, blockedSeats ...string) int64 {
	t.Helper()
	locationID, planText := s.createSeatingPlanInSQL(t, name, name, seatHallCells, seatHallGroups, 5)
	s.exec(t, "UPDATE events SET location_id = $1::bigint, seating_plan_id = $2::bigint WHERE id = $3", locationID, planText, eventID)
	planID, err := strconv.ParseInt(planText, 10, 64)
	if err != nil {
		t.Fatalf("sitzplan anlegen: %v", err)
	}
	for _, blockedSeat := range blockedSeats {
		s.exec(t, `INSERT INTO event_seats (event_id, seating_plan_id, seat_group, seat_number, block_note)
			SELECT $1, $2, split_part($3, '-', 1), split_part($3, '-', 2)::int, 'Technik'`, eventID, planID, blockedSeat)
	}
	return planID
}

// testLocksClearedSeats gibt alle Plätze frei, während die Orga eine Person von ihrem Platz auf
// einen gesperrten umsetzt. Beide ändern beide Plätze.
func (s *suite) testLocksClearedSeats(t *testing.T) {
	guest := s.lockUser(t, "SperrUmsetzer")
	eventID := s.lockEvent(t, "Sperre Freigabe", "paid", guest)
	planID := s.lockSeatingPlan(t, eventID, "Sperrkeller", "A-01", "A-02")
	s.exec(t, "INSERT INTO event_seats (event_id, seating_plan_id, seat_group, seat_number, user_id) VALUES ($1, $2, 'A', 3, $3)", eventID, planID, guest)
	cleared, reserved := s.crossLocks(t,
		heldRow{"SELECT 1 FROM event_seats WHERE event_id = $1 AND seat_number = 2 FOR UPDATE", []any{eventID}},
		lockSide{"Alle Plätze freigeben", func(ctx context.Context) string {
			released, blockCount, err := s.lockSeatService().ClearAll(ctx, eventID)
			return outcomeOf(err) + ":" + strconv.Itoa(len(released)) + ":" + strconv.Itoa(blockCount)
		}}, s.reserveSeat(eventID, guest, "A", 1))
	s.check(t, "Alle Plätze freigeben und umsetzen: eine Person, zwei Sperren frei, danach neuer Platz", "ok:1:2|ok", cleared+"|"+reserved)
	s.check(t, "… nur der neue Platz ist belegt", "A1:true", s.queryText(t, `
		SELECT string_agg(seat_group || seat_number || ':' || (user_id = $2)::text, ',') FROM event_seats WHERE event_id = $1`, eventID, guest))
}

// testLocksSavedSeatingPlan speichert einen Sitzplan im Editor, während die Orga alle Plätze eines Events
// freigibt oder das Event gelöscht wird. Beide Seiten löschen dieselben Aufhebungen: Der Plan sperrt keinen
// Platz, also räumt das Speichern alle weg. Der letzte Fall hält das Event selbst: Er zeigt, dass das Speichern auf
// das Event wartet, bevor es Aufhebungen löscht.
func (s *suite) testLocksSavedSeatingPlan(t *testing.T) {
	for _, other := range []struct {
		name string
		run  func(ctx context.Context, eventID int64) error
	}{
		{"Alle Plätze freigeben", func(ctx context.Context, eventID int64) error {
			_, _, err := s.lockSeatService().ClearAll(ctx, eventID)
			return err
		}},
		{"Event löschen", func(ctx context.Context, eventID int64) error { return events.NewStore(s.db).Delete(ctx, eventID) }},
	} {
		eventID := s.lockEvent(t, "Sperre Editor: "+other.name, "orga")
		planID := s.lockSeatingPlan(t, eventID, "Sperreditor: "+other.name)
		// absteigend eingetragen: Die Reihenfolge in der Tabelle ist dann eine andere als im Index
		s.exec(t, `INSERT INTO event_lifted_plan_blocks (event_id, seating_plan_id, seat_group, seat_number)
			SELECT $1, $2, 'A', number FROM generate_series(4, 1, -1) AS number`, eventID, planID)
		changed, saved := s.crossLocks(t,
			heldRow{"SELECT 1 FROM event_lifted_plan_blocks WHERE event_id = $1 AND seat_number = 2 FOR UPDATE", []any{eventID}},
			lockSide{other.name, func(ctx context.Context) string { return outcomeOf(other.run(ctx, eventID)) }}, s.saveSeatingPlan(t, planID))
		s.check(t, other.name+" und Sitzplan speichern: beides klappt, keine Aufhebung übrig", "ok|ok|0", changed+"|"+saved+"|"+
			s.queryText(t, "SELECT count(*) FROM event_lifted_plan_blocks WHERE seating_plan_id = $1", planID))
	}

	eventID := s.lockEvent(t, "Sperre Editor wartet", "orga")
	planID := s.lockSeatingPlan(t, eventID, "Sperreditor wartet")
	cleared, saved := s.crossLocks(t, heldEvent(eventID), lockSide{"Alle Plätze freigeben", func(ctx context.Context) string {
		_, _, err := s.lockSeatService().ClearAll(ctx, eventID)
		return outcomeOf(err)
	}}, s.saveSeatingPlan(t, planID))
	s.check(t, "Event gehalten: Freigeben und Speichern warten beide darauf", "ok|ok", cleared+"|"+saved)
}

// heldEvent hält das Event.
func heldEvent(eventID int64) heldRow {
	return heldRow{"SELECT 1 FROM events WHERE id = $1 FOR UPDATE", []any{eventID}}
}

// saveSeatingPlan speichert den Sitzplan unverändert, wie der Editor.
func (s *suite) saveSeatingPlan(t *testing.T, planID int64) lockSide {
	t.Helper()
	service := locations.NewService(s.db)
	locationID := s.lockID(t, "SELECT location_id FROM seating_plans WHERE id = $1", planID)
	plan, err := service.GetSeatingPlan(context.Background(), locationID, planID)
	if err != nil {
		t.Fatalf("sitzplan laden: %v", err)
	}
	return lockSide{"Sitzplan speichern", func(ctx context.Context) string {
		_, err := service.UpdateSeatingPlan(ctx, locationID, planID, plan.UpdatedAt,
			locations.SeatingPlanContent{Name: plan.Name, Width: plan.Width, Height: plan.Height, Cells: plan.Cells, SeatGroups: plan.SeatGroups})
		return outcomeOf(err)
	}}
}

// testLocksLocationDeletion löscht eine Location oder einen ihrer Sitzpläne, während ein Event von einem Plan der
// Location auf einen anderen wechselt, und ändert eine Location oder legt einen Sitzplan an, während sie gelöscht wird.
func (s *suite) testLocksLocationDeletion(t *testing.T) {
	service := locations.NewService(s.db)
	// Location löschen: Der Wechsel hält das Event und braucht den neuen Plan, das Löschen nimmt beide Pläne mit
	// und fragt nach den Events der Location
	eventID := s.lockEvent(t, "Sperre Location", "orga")
	planID := s.lockSeatingPlan(t, eventID, "Sperrhaus")
	otherPlanID := s.lockOtherSeatingPlan(t, planID)
	locationID := s.lockID(t, "SELECT location_id FROM seating_plans WHERE id = $1", planID)
	changed, deleted := s.crossLocks(t, heldEvent(eventID), s.changeSeatingPlan(t, eventID, otherPlanID),
		lockSide{"Location löschen", func(ctx context.Context) string { return outcomeOf(service.DeleteLocation(ctx, locationID)) }})
	s.check(t, "Sitzplan wechseln und Location löschen: gewechselt, Location wird benutzt", "ok|"+locations.ErrInUse.Error()+"|"+strconv.FormatInt(otherPlanID, 10),
		changed+"|"+deleted+"|"+s.queryText(t, "SELECT seating_plan_id FROM events WHERE id = $1", eventID))

	// Sitzplan löschen: Der Wechsel zurück braucht nur den neuen Plan, das Löschen des alten nur das Event
	changed, deleted = s.crossLocks(t, heldEvent(eventID), s.changeSeatingPlan(t, eventID, planID),
		lockSide{"Alten Sitzplan löschen", func(ctx context.Context) string {
			return outcomeOf(service.DeleteSeatingPlan(ctx, locationID, otherPlanID))
		}})
	s.check(t, "Sitzplan wechseln und den alten löschen: beides klappt", "ok|ok|0", changed+"|"+deleted+"|"+
		s.queryText(t, "SELECT count(*) FROM seating_plans WHERE id = $1", otherPlanID))

	// Sitzplan anlegen, während die Location gelöscht wird
	width, height := 5, 5
	doomedLocationID := s.lockID(t, "INSERT INTO locations (name, street, postal_code, city) VALUES ('Sperrabriss', 'Weg 1', '49074', 'Osnabrück') RETURNING id")
	created := s.duringDeletion(t, "DELETE FROM locations WHERE id = $1", doomedLocationID, lockSide{"Sitzplan anlegen", func(ctx context.Context) string {
		_, err := service.CreateSeatingPlan(ctx, doomedLocationID, locations.SeatingPlanInput{Name: "Zu spät", Width: &width, Height: &height})
		return outcomeOf(err)
	}})
	s.check(t, "Sitzplan anlegen, während die Location gelöscht wird: gibt es nicht", locations.ErrNotFound.Error(), created)

	// Location ändern, während sie gelöscht wird: Es fehlt die Zeile, nicht nur der geladene Stand
	doomedLocationID = s.lockID(t, "INSERT INTO locations (name, street, postal_code, city) VALUES ('Sperrumbau', 'Weg 1', '49074', 'Osnabrück') RETURNING id")
	doomed, err := service.GetLocation(context.Background(), doomedLocationID)
	if err != nil {
		t.Fatalf("location laden: %v", err)
	}
	updated := s.duringDeletion(t, "DELETE FROM locations WHERE id = $1", doomedLocationID, lockSide{"Location ändern", func(ctx context.Context) string {
		_, err := service.UpdateLocation(ctx, doomedLocationID, doomed.UpdatedAt,
			locations.LocationInput{Name: "Zu spät", Street: "Weg 2", PostalCode: "49074", City: "Osnabrück"})
		return outcomeOf(err)
	}})
	s.check(t, "Location ändern, während sie gelöscht wird: gibt es nicht", locations.ErrNotFound.Error(), updated)
}
