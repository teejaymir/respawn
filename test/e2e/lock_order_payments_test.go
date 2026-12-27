//go:build e2e

// Sperrfolgen der Zahlungen (internal/payments). Wie zwei Vorgänge ineinanderlaufen, steht in lock_order_test.go.

package e2e

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/payments"
)

// testLocksPayments prüft die Sperrfolgen der Zahlungen.
func (s *suite) testLocksPayments(t *testing.T) {
	store := payments.NewStore(s.db)
	payer, first, second := s.lockUser(t, "SperrVersuch"), s.lockUser(t, "SperrVersuch1"), s.lockUser(t, "SperrVersuch2")
	eventID := s.lockEvent(t, "Sperre Zahlung", "registered", first, second)
	start := func(attendeeID int64) lockSide {
		return lockSide{"Zahlung beginnen", func(ctx context.Context) string {
			_, err := store.CreatePayment(ctx, payments.NewPayment{EventID: eventID, PayerUserID: payer, AttendeeUserIDs: []int64{attendeeID},
				EntryFeeCents: 2000, IsSandbox: true})
			return outcomeOf(err)
		}}
	}

	// Vier Versuche sind verbraucht. Zwei gleichzeitige für verschiedene Personen teilen sich keine Anmeldung, nur den Zahler:
	// Der fünfte geht durch, der sechste nicht
	s.exec(t, `INSERT INTO event_payments (event_id, payer_user_id, amount_cents, is_sandbox, status)
		SELECT $1, $2, 2000, true, 'expired' FROM generate_series(1, 4)`, eventID, payer)
	firstResult, secondResult := s.crossLocks(t, heldRow{"SELECT 1 FROM users WHERE id = $1 FOR UPDATE", []any{payer}}, start(first), start(second))
	results := []string{firstResult, secondResult}
	slices.Sort(results)
	s.check(t, "Zwei Starts bei vier Versuchen: genau einer geht durch", "ok|too many payment attempts", strings.Join(results, "|"))
	s.check(t, "… fünf Versuche in der Datenbank", "5", s.queryText(t, "SELECT count(*) FROM event_payments WHERE event_id = $1", eventID))

	// Das Konto des Zahlers verschwindet, während er startet
	leaving := s.lockUser(t, "SperrVersuchGeht")
	result := s.duringDeletion(t, "DELETE FROM users WHERE id = $1", leaving, lockSide{"Zahlung beginnen", func(ctx context.Context) string {
		_, err := store.CreatePayment(ctx, payments.NewPayment{EventID: eventID, PayerUserID: leaving, AttendeeUserIDs: []int64{second},
			EntryFeeCents: 2000, IsSandbox: true})
		return outcomeOf(err)
	}})
	s.check(t, "Zahlung beginnen, während das Konto gelöscht wird", "account of the payer not found", result)
	s.testLocksOwnRefund(t)
}

// testLocksOwnRefund löscht ein Konto, das sich selbst den Eintritt erstattet hat, während jemand alle Plätze des Events freigibt. Der Anteil
// nennt das Konto zweimal. Schriebe das Löschen ihn zweimal, prüfte PostgreSQL dabei auch den Verweis auf das Event: Das hält das
// Freigeben, und dieses will den Platz, den das Löschen schon entfernt hat.
func (s *suite) testLocksOwnRefund(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	guest, orga := s.lockUser(t, "SperrErstattetGast"), s.lockUser(t, "SperrErstattetSelbst")
	eventID := s.lockEvent(t, "Sperre Selbst erstattet", "orga", guest, orga)
	planID := s.lockSeatingPlan(t, eventID, "Erstattungskeller")
	for seatNumber, userID := range []int64{guest, orga} {
		s.exec(t, "INSERT INTO event_seats (event_id, seating_plan_id, seat_group, seat_number, user_id) VALUES ($1, $2, 'A', $3, $4)", eventID, planID, seatNumber+1, userID)
	}
	s.exec(t, `WITH payment AS (INSERT INTO event_payments (event_id, payer_user_id, amount_cents, is_sandbox, status, paypal_capture_id)
			VALUES ($1, $2, 2000, true, 'refunded', 'SELBSTCAPTURE') RETURNING id)
		INSERT INTO event_payment_shares (payment_id, event_id, user_id, amount_cents, status, paypal_refund_id, refunded_at, refunded_by_user_id, refunded_cents)
		SELECT id, $1, $2, 2000, 'refunded', 'SELBSTREFUND', now(), $2, 2000 FROM payment`, eventID, orga)
	deadlocksBefore := s.countDeadlocks(t, ctx, observer, 0)

	// Das Freigeben hält das Event und wartet auf den ersten Platz; das Löschen braucht das Event nicht und wird fertig
	seatRow := s.holdRow(t, ctx, heldRow{"SELECT 1 FROM event_seats WHERE event_id = $1 AND user_id = $2 FOR UPDATE", []any{eventID, guest}})
	clearDone := startSide(ctx, lockSide{"Alle Plätze freigeben", func(ctx context.Context) string {
		released, _, err := s.lockSeatService().ClearAll(ctx, eventID)
		return outcomeOf(err) + ":" + strconv.Itoa(len(released))
	}})
	clearPID := s.checkBlockedBy(t, ctx, observer, "Selbst erstattet: das Freigeben wartet auf den Platz", seatRow.pid, clearDone)
	deleteDone := startSide(ctx, s.deleteAccount(t, orga))
	s.check(t, "… das Löschen des Kontos wartet nicht auf das Freigeben", "true", strconv.FormatBool(waitBlockedBy(t, ctx, observer, clearPID, deleteDone) == 0))
	seatRow.release()
	s.check(t, "… beide enden, der Anteil bleibt mit Betrag und ohne Namen", "ok:1|/admin/users|refunded 2000 true", <-clearDone+"|"+<-deleteDone+"|"+
		s.queryText(t, `SELECT status || ' ' || refunded_cents || ' ' || (user_id IS NULL AND refunded_by_user_id IS NULL AND refunded_at IS NOT NULL)::text
			FROM event_payment_shares WHERE event_id = $1`, eventID))
	s.check(t, "… kein Deadlock", "0", strconv.FormatInt(s.countDeadlocks(t, ctx, observer, 0)-deadlocksBefore, 10))
	s.exec(t, "DELETE FROM events WHERE id = $1", eventID)
	s.exec(t, "DELETE FROM users WHERE id = $1", guest)
}
