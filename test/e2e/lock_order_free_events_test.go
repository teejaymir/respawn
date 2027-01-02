//go:build e2e

// Sperrfolgen rund um den Eintritt eines Events: Ob ein Status für Platz und Turniere genügt, hängt am Event. Jeder Weg, der einen Status
// ändert, hält deshalb das Event, und „Event speichern“ räumt auf, was niemandem mehr zusteht. Wie zwei Vorgänge ineinanderlaufen,
// steht in lock_order_test.go.

package e2e

import (
	"context"
	"strconv"
	"testing"

	"respawn/internal/events"
	"respawn/internal/payments"
	"respawn/internal/seats"
	"respawn/internal/tournaments"
)

// testLocksFreeEvents prüft die Sperrfolgen beim Umstellen eines freien Events und beim Anmelden.
func (s *suite) testLocksFreeEvents(t *testing.T) {
	s.testLocksStatusWhileStartingToCost(t)
	s.testLocksSeatWhileStartingToCost(t)
	s.testLocksEntryWhileStartingToCost(t)
	s.testLocksAccountWhileStartingToCost(t)
	s.testLocksRegistrationsWhileSaving(t)
}

// lockFreeEvent ist lockEvent ohne Eintritt.
func (s *suite) lockFreeEvent(t *testing.T, name, status string, userIDs ...int64) int64 {
	t.Helper()
	eventID := s.lockEvent(t, name, status, userIDs...)
	s.exec(t, "UPDATE events SET entry_fee_cents = 0 WHERE id = $1", eventID)
	return eventID
}

// startToCost speichert das Event mit 10 € Eintritt. Das Ergebnis nennt, wie viele Plätze dabei frei wurden: „ok:1“.
func (s *suite) startToCost(t *testing.T, eventID int64) lockSide {
	t.Helper()
	event, input := s.unchangedInput(t, eventID)
	entryFee := 1000
	input.EntryFeeCents = &entryFee
	return lockSide{"Eintritt einführen", func(ctx context.Context) string {
		_, releasedSeats, err := events.NewStore(s.db).Update(ctx, eventID, event.UpdatedAt, input)
		return outcomeOf(err) + ":" + strconv.Itoa(len(releasedSeats))
	}}
}

// heldSeat hält den Platz eines Kontos.
func heldSeat(eventID, userID int64) heldRow {
	return heldRow{"SELECT 1 FROM event_seats WHERE event_id = $1 AND user_id = $2 FOR UPDATE", []any{eventID, userID}}
}

// seatInSQL belegt einen Platz der Gruppe A.
func (s *suite) seatInSQL(t *testing.T, eventID, planID, userID int64, number int) {
	t.Helper()
	s.exec(t, "INSERT INTO event_seats (event_id, seating_plan_id, seat_group, seat_number, user_id) VALUES ($1, $2, 'A', $3, $4)", eventID, planID, number, userID)
}

// seatCount zählt die belegten Plätze eines Events.
func (s *suite) seatCount(t *testing.T, eventID int64) string {
	t.Helper()
	return s.queryText(t, "SELECT count(*) FROM event_seats WHERE event_id = $1", eventID)
}

// ---------- Status ändern ----------

// testLocksStatusWhileStartingToCost macht aus einer Orga „angemeldet“, während das Event einen Eintritt bekommt. Läse jede Seite den Stand
// von vor der anderen, behielte die Person ihren Platz: Für den Statuswechsel wäre das Event noch frei, für das Speichern die Person noch Orga.
func (s *suite) testLocksStatusWhileStartingToCost(t *testing.T) {
	for _, isStatusFirst := range []bool{true, false} {
		helper, guest := s.lockUser(t, "SperrFreiOrga"), s.lockUser(t, "SperrFreiGast")
		eventID := s.lockFreeEvent(t, "Sperre Frei Status", "orga", helper)
		s.exec(t, "INSERT INTO event_attendees (event_id, user_id, status) VALUES ($1, $2, 'registered')", eventID, guest)
		planID := s.lockSeatingPlan(t, eventID, "Freisperrsaal "+strconv.FormatBool(isStatusFirst))
		s.seatInSQL(t, eventID, planID, helper, 1)
		s.seatInSQL(t, eventID, planID, guest, 2)
		blockStart := s.lockTeamPlan(t, eventID)
		s.exec(t, "INSERT INTO team_presence (event_id, user_id, block_start) VALUES ($1, $2, $3)", eventID, helper, blockStart)

		// Der Statuswechsel hält am Schluss die Anwesenheit, das Speichern die Plätze: So steht jede Seite nach ihrem Blick auf die andere
		if isStatusFirst {
			changed, saved := s.crossLocks(t, heldRow{"SELECT 1 FROM team_presence WHERE event_id = $1 AND user_id = $2 FOR UPDATE", []any{eventID, helper}},
				s.takeOrgaStatus(eventID, helper), s.startToCost(t, eventID))
			s.check(t, "Erst der Status, dann der Eintritt: Das Speichern gibt beide Plätze frei", "ok|ok:2|0", changed+"|"+saved+"|"+s.seatCount(t, eventID))
		} else {
			saved, changed := s.crossLocks(t, heldSeat(eventID, guest), s.startToCost(t, eventID), s.takeOrgaStatus(eventID, helper))
			s.check(t, "Erst der Eintritt, dann der Status: Der Statuswechsel gibt den Platz frei", "ok:1|ok|0", saved+"|"+changed+"|"+s.seatCount(t, eventID))
		}
		s.exec(t, "DELETE FROM events WHERE id = $1", eventID)
		s.exec(t, "DELETE FROM users WHERE id = ANY($1)", []int64{helper, guest})
	}

	// Dasselbe über „Anmelden mit Status“: Die Person ist schon angemeldet, und die Orga trägt sie noch einmal ein
	helper, guest := s.lockUser(t, "SperrFreiOrga"), s.lockUser(t, "SperrFreiGast")
	eventID := s.lockFreeEvent(t, "Sperre Frei Anmelden", "orga", helper)
	s.exec(t, "INSERT INTO event_attendees (event_id, user_id, status) VALUES ($1, $2, 'registered')", eventID, guest)
	planID := s.lockSeatingPlan(t, eventID, "Freisperrloge")
	s.seatInSQL(t, eventID, planID, helper, 1)
	s.seatInSQL(t, eventID, planID, guest, 2)
	saved, registered := s.crossLocks(t, heldSeat(eventID, guest), s.startToCost(t, eventID), lockSide{"Anmelden mit Status", func(ctx context.Context) string {
		_, err := events.NewStore(s.db).AddAttendeeWithStatus(ctx, eventID, helper, "registered")
		return outcomeOf(err)
	}})
	s.check(t, "Erst der Eintritt, dann „Anmelden mit Status“: kein Platz bleibt", "ok:1|ok|0", saved+"|"+registered+"|"+s.seatCount(t, eventID))

	// Das Event verschwindet unter dem Statuswechsel: gemeldet wie eine fehlende Anmeldung
	s.check(t, "Status ändern, während das Event gelöscht wird", events.ErrAttendeeNotFound.Error(),
		s.duringDeletion(t, "DELETE FROM events WHERE id = $1", eventID, s.takeOrgaStatus(eventID, helper)))
	s.exec(t, "DELETE FROM users WHERE id = ANY($1)", []int64{helper, guest})
}

// ---------- Platz wählen, ins Turnier gehen ----------

// testLocksSeatWhileStartingToCost wählt als „angemeldet“ einen Platz, während das Event einen Eintritt bekommt.
func (s *suite) testLocksSeatWhileStartingToCost(t *testing.T) {
	chooser, guest := s.lockUser(t, "SperrFreiWahl"), s.lockUser(t, "SperrFreiSitzt")
	prepare := func(name string) (eventID, planID int64) {
		eventID = s.lockFreeEvent(t, name, "registered", chooser, guest)
		planID = s.lockSeatingPlan(t, eventID, name)
		s.exec(t, "UPDATE events SET seat_reservation_opens_at = now() - interval '1 hour' WHERE id = $1", eventID)
		s.seatInSQL(t, eventID, planID, guest, 1)
		return eventID, planID
	}
	choose := func(eventID int64) lockSide {
		return lockSide{"Platz wählen", func(ctx context.Context) string {
			_, err := s.lockSeatService().Choose(ctx, eventID, chooser, seats.Seat{Group: "A", Number: 2})
			return outcomeOf(err)
		}}
	}

	eventID, planID := prepare("Sperre Frei Wahl zuerst")
	chosen, saved := s.crossLocks(t, heldRow{"SELECT 1 FROM seating_plans WHERE id = $1 FOR UPDATE", []any{planID}}, choose(eventID), s.startToCost(t, eventID))
	s.check(t, "Erst die Wahl, dann der Eintritt: gewählt und gleich wieder frei", "ok|ok:2|0", chosen+"|"+saved+"|"+s.seatCount(t, eventID))
	laterID, _ := prepare("Sperre Frei Eintritt zuerst")
	saved, chosen = s.crossLocks(t, heldSeat(laterID, guest), s.startToCost(t, laterID), choose(laterID))
	s.check(t, "Erst der Eintritt, dann die Wahl: abgelehnt", "ok:1|"+seats.ErrNotEligible.Error()+"|0", saved+"|"+chosen+"|"+s.seatCount(t, laterID))
	s.exec(t, "DELETE FROM events WHERE id = ANY($1)", []int64{eventID, laterID})
	s.exec(t, "DELETE FROM users WHERE id = ANY($1)", []int64{chooser, guest})
}

// testLocksEntryWhileStartingToCost meldet sich als „angemeldet“ zu einem Turnier an, während das Event einen Eintritt bekommt. Der Eintrag hat
// das Event schon als frei gelesen und hält das Turnier; das Aufräumen wartet darauf und nimmt ihn wieder heraus.
func (s *suite) testLocksEntryWhileStartingToCost(t *testing.T) {
	player := s.lockUser(t, "SperrFreiSpiel")
	eventID := s.lockFreeEvent(t, "Sperre Frei Turnier", "registered", player)
	tournamentID := s.lockTournament(t, eventID, "Sperre Frei Turnier", 1)
	event, input := s.unchangedInput(t, eventID)
	entryFee := 1000
	input.EntryFeeCents = &entryFee
	entered, saved := s.crossLocks(t, heldAttendee(eventID, player),
		lockSide{"Ins Turnier gehen", func(ctx context.Context) string {
			return outcomeOf(tournaments.NewService(s.db, s.appLogger).Register(ctx, tournamentID, player))
		}},
		lockSide{"Eintritt einführen", func(ctx context.Context) string {
			result, err := s.ownEventService(t).Update(ctx, eventID, event.UpdatedAt, input)
			return outcomeOf(err) + ":" + strconv.Itoa(result.RemovedEntryCount)
		}})
	s.check(t, "Erst der Eintrag, dann der Eintritt: eingetragen und gleich wieder draußen", "ok|ok:1|0", entered+"|"+saved+"|"+
		s.queryText(t, "SELECT count(*) FROM tournament_entries WHERE tournament_id = $1", tournamentID))
	s.exec(t, "DELETE FROM events WHERE id = $1", eventID)
	s.exec(t, "DELETE FROM users WHERE id = $1", player)
	s.exec(t, "DELETE FROM tournament_templates WHERE id IN (SELECT template_id FROM tournament_template_versions WHERE name = 'Sperre Frei Turnier')")
}

// ---------- Konto löschen ----------

// testLocksAccountWhileStartingToCost löscht ein Konto mit Platz, während das Event einen Eintritt bekommt. Beide entfernen denselben Platz.
func (s *suite) testLocksAccountWhileStartingToCost(t *testing.T) {
	for _, isSaveFirst := range []bool{true, false} {
		leaving, guest := s.lockUser(t, "SperrFreiGeht"), s.lockUser(t, "SperrFreiBleibt")
		eventID := s.lockFreeEvent(t, "Sperre Frei Konto", "registered", leaving, guest)
		planID := s.lockSeatingPlan(t, eventID, "Freisperrkonto "+strconv.FormatBool(isSaveFirst))
		s.seatInSQL(t, eventID, planID, leaving, 1)
		s.seatInSQL(t, eventID, planID, guest, 2)
		if isSaveFirst {
			saved, deleted := s.crossLocks(t, heldSeat(eventID, leaving), s.startToCost(t, eventID), s.deleteAccount(t, leaving))
			s.check(t, "Erst der Eintritt, dann das Konto löschen: beides klappt", "ok:2|/admin/users|0|0", saved+"|"+deleted+"|"+s.seatCount(t, eventID)+"|"+s.countUser(t, leaving))
		} else {
			deleted, saved := s.crossLocks(t, heldSeat(eventID, leaving), s.deleteAccount(t, leaving), s.startToCost(t, eventID))
			s.check(t, "Erst das Konto löschen, dann der Eintritt: beides klappt", "/admin/users|ok:1|0|0", deleted+"|"+saved+"|"+s.seatCount(t, eventID)+"|"+s.countUser(t, leaving))
		}
		s.exec(t, "DELETE FROM events WHERE id = $1", eventID)
		s.exec(t, "DELETE FROM users WHERE id = ANY($1)", []int64{leaving, guest})
	}
}

// ---------- Anmelden ----------

// testLocksRegistrationsWhileSaving meldet zwei Leute zu einem freien Event an, während „Event speichern“ schon auf das Event wartet. Das Anmelden verstärkt
// seine Sperre auf das Event. Die zweite Anmeldung tut das, wenn das Speichern bereits ansteht: Stellte sie sich dahinter an, warteten beide aufeinander.
func (s *suite) testLocksRegistrationsWhileSaving(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	first, second := s.lockUser(t, "SperrFreiErst"), s.lockUser(t, "SperrFreiZweit")
	eventID := s.lockFreeEvent(t, "Sperre Frei Anmeldungen", "registered")
	register := func(userID int64) lockSide {
		return lockSide{"Anmelden", func(ctx context.Context) string {
			_, err := events.NewStore(s.db).AddAttendee(ctx, eventID, userID)
			return outcomeOf(err)
		}}
	}
	save := s.startToCost(t, eventID)
	deadlocksBefore := s.countDeadlocks(t, ctx, observer, 0)

	account := s.holdRow(t, ctx, heldRow{"SELECT 1 FROM users WHERE id = $1 FOR UPDATE", []any{first}})
	firstDone := startSide(ctx, register(first))
	s.waitForLockWaiters(t, ctx, observer, 1, "Erste Anmeldung", firstDone)
	saveDone := startSide(ctx, save)
	s.waitForLockWaiters(t, ctx, observer, 2, save.name, saveDone)
	secondDone := startSide(ctx, register(second))
	s.waitForLockWaiters(t, ctx, observer, 3, "Zweite Anmeldung", secondDone)
	account.release()
	s.check(t, "Zwei Anmeldungen und dazwischen „Event speichern“: alle drei gelingen", "ok|ok|ok:0|2", <-firstDone+"|"+<-secondDone+"|"+<-saveDone+"|"+
		s.queryText(t, "SELECT count(*) FROM event_attendees WHERE event_id = $1", eventID))
	s.check(t, "… kein Deadlock", "0", strconv.FormatInt(s.countDeadlocks(t, ctx, observer, 0)-deadlocksBefore, 10))
	s.exec(t, "DELETE FROM events WHERE id = $1", eventID)
	s.exec(t, "DELETE FROM users WHERE id = ANY($1)", []int64{first, second})
}

// ---------- Erstatten ----------

// testRefundWhileStartingToCost erstattet jemandem den Eintritt, den das Event früher hatte, während es wieder einen bekommt. Bezahlt war die Person
// und sitzt auf einem Platz. Danach ist sie „angemeldet“, und der Platz ist frei, egal wer zuerst kam. Läuft im Bereich der Zahlungen, weil
// es PayPal braucht.
func (s *suite) testRefundWhileStartingToCost(t *testing.T) {
	for _, isRefundFirst := range []bool{true, false} {
		name := "Eintritt zurück " + strconv.FormatBool(isRefundFirst)
		eventText := s.createEvent(t, name, "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=25")
		requireID(t, name, eventText)
		eventID := numericID(t, eventText)
		member, guest, refunder := s.newPayer(t, "Zurueck"+strconv.FormatBool(isRefundFirst)), s.lockUser(t, "SperrZurueckGast"), s.lockUser(t, "SperrZurueckOrga")
		s.payWithPayPal(t, member, eventText)
		memberID := numericID(t, member.userID)
		s.exec(t, "UPDATE events SET entry_fee_cents = 0 WHERE id = $1", eventID)
		s.exec(t, "INSERT INTO event_attendees (event_id, user_id, status) VALUES ($1, $2, 'registered')", eventID, guest)
		planID := s.lockSeatingPlan(t, eventID, name)
		s.seatInSQL(t, eventID, planID, memberID, 1)
		s.seatInSQL(t, eventID, planID, guest, 2)
		service, actor := s.ownPaymentService(t, s.appLogger), s.actorOf(t, refunder)
		refund := lockSide{"Erstatten", func(ctx context.Context) string {
			_, err := service.Refund(ctx, actor, eventID, memberID)
			return outcomeOf(err)
		}}
		state := func() string {
			return s.queryText(t, "SELECT status FROM event_attendees WHERE event_id = $1 AND user_id = $2", eventID, memberID) + "|" +
				s.queryText(t, "SELECT status FROM event_payment_shares WHERE event_id = $1", eventID) + "|" + s.seatCount(t, eventID)
		}

		// Das Erstatten wartet auf das Konto, das erstattet; da hat PayPal das Geld schon zurückgegeben
		if isRefundFirst {
			refunded, saved := s.crossLocks(t, heldRow{"SELECT 1 FROM users WHERE id = $1 FOR UPDATE", []any{refunder}}, refund, s.startToCost(t, eventID))
			s.check(t, "Erst erstatten, dann der Eintritt: Das Speichern gibt beide Plätze frei", "ok|ok:2|registered|"+payments.StatusRefunded+"|0", refunded+"|"+saved+"|"+state())
		} else {
			saved, refunded := s.crossLocks(t, heldSeat(eventID, guest), s.startToCost(t, eventID), refund)
			s.check(t, "Erst der Eintritt, dann erstatten: Das Erstatten gibt den Platz frei", "ok:1|ok|registered|"+payments.StatusRefunded+"|0", saved+"|"+refunded+"|"+state())
		}
		s.exec(t, "DELETE FROM users WHERE id = ANY($1)", []int64{guest, refunder})
	}

	s.testRefundOfFreeEvent(t)
}

// testRefundOfFreeEvent erstattet jemandem den Eintritt, nachdem das Event frei wurde, auf beiden Wegen: mit „Erstatten“ und als
// Eintrag, dass das Geld direkt in PayPal zurückging. Danach ist die Person „angemeldet“ und behält Platz und Turnier.
func (s *suite) testRefundOfFreeEvent(t *testing.T) {
	for _, way := range []struct {
		name     string
		nickname string
		refund   func(eventID, orderID, memberID string) string
	}{
		{"Erstatten", "ZurueckFrei", func(eventID, _, memberID string) string {
			return s.adminClient.postHTMX(t, "/management/events/"+eventID+"/attendees/"+memberID+"/refund", nil).code()
		}},
		{"In PayPal erstattet", "ZurueckFreiPayPal", func(_, orderID, memberID string) string {
			s.refundOutside(t, orderID, "25.00")
			return s.recordEverything(t, orderID, memberID).code()
		}},
	} {
		name := "Frei, dann " + way.name
		eventText := s.createEvent(t, name, "max_participants=10&min_age=0&max_tournament_tokens=10&entry_fee=25")
		requireID(t, name, eventText)
		eventID, member := numericID(t, eventText), s.newPayer(t, way.nickname)
		orderID := s.payWithPayPal(t, member, eventText)
		s.exec(t, "UPDATE events SET entry_fee_cents = 0 WHERE id = $1", eventID)
		s.seatInSQL(t, eventID, s.lockSeatingPlan(t, eventID, name), numericID(t, member.userID), 1)
		cupID := s.createTournament(t, eventText, s.tournament.duelVersionID, name, "2030-08-11T12:00", "8", "1")
		s.addSoloTeam(t, cupID, eventText, member.userID, "1")
		s.check(t, way.name+" bei einem inzwischen freien Event: angemeldet, Platz und Turnier bleiben", "200|registered|1|"+way.nickname,
			way.refund(eventText, orderID, member.userID)+"|"+
				s.queryText(t, "SELECT status FROM event_attendees WHERE event_id = $1 AND user_id = $2", eventID, member.userID)+"|"+
				s.seatCount(t, eventID)+"|"+s.enteredPlayers(t, cupID))
	}
}
