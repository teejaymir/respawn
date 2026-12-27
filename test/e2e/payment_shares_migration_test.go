//go:build e2e

package e2e

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// paymentSharesSeed legt Zahlungen und unversendete Nachrichten im Stand vor der Migration
// 0040 an (event_payments mit user_id und den Erstattungsspalten): eine Zahlung je Status,
// vier Gründe für „nicht abgebucht“, eine gestrandete Zahlung (abgelaufen mit Capture), eine
// Zahlung eines gelöschten Kontos, zwei erstattete Zahlungen (eine davon von einem gelöschten
// Konto erstattet).
const paymentSharesSeed = `
INSERT INTO users (nickname, email, first_name, last_name, street, postal_code, city)
SELECT 'migration' || n, 'migration' || n || '@example.test', 'F', 'L', 'S', '12345', 'C' FROM generate_series(1, 10) n;
INSERT INTO events (name, starts_at, ends_at, max_participants, min_age, entry_fee_cents)
VALUES ('Migrationsprobe', now() + interval '10 days', now() + interval '12 days', 50, 0, 2500);
INSERT INTO event_attendees (event_id, user_id, status) SELECT 1, id, 'registered' FROM users;
INSERT INTO event_payments (event_id, user_id, amount_cents, is_sandbox, paypal_order_id, paypal_capture_id, status, not_captured_reason) VALUES
 (1, 1, 2500, true, 'ORD-1', NULL, 'created', ''),
 (1, 2, 2500, true, 'ORD-2', 'CAP-2', 'pending', ''),
 (1, 3, 2500, true, 'ORD-3', 'CAP-3', 'completed', ''),
 (1, 4, 2000, true, 'ORD-4', 'CAP-4', 'completed', ''),
 (1, 5, 2500, true, 'ORD-5', NULL, 'declined', ''),
 (1, 6, 2500, true, 'ORD-6', NULL, 'not_captured', 'event_full'),
 (1, 6, 2500, true, 'ORD-7', NULL, 'not_captured', 'event_ended'),
 (1, 6, 2500, true, 'ORD-8', NULL, 'not_captured', 'not_registered'),
 (1, 6, 2500, true, 'ORD-9', NULL, 'not_captured', 'already_paid'),
 (1, 7, 2500, true, 'ORD-10', NULL, 'expired', ''),
 (1, 3, 2500, true, 'ORD-11', 'CAP-11', 'expired', ''),
 (1, 8, 2500, false, 'ORD-12', 'CAP-12', 'completed', '');
UPDATE event_payments SET status = 'refunded', paypal_refund_id = 'REF-4', refunded_at = now() - interval '1 day',
       refunded_by_user_id = 9 WHERE paypal_order_id = 'ORD-4';
INSERT INTO event_payments (event_id, user_id, amount_cents, is_sandbox, paypal_order_id, paypal_capture_id, paypal_refund_id,
                            status, refunded_at, refunded_by_user_id)
VALUES (1, 10, 2500, true, 'ORD-13', 'CAP-13', 'REF-13', 'refunded', now(), 10);
INSERT INTO notification_messages (channel, kind, recipient_user_id, event_id, expires_at, sent_at, dropped_reason) VALUES
 ('email', 'event_payment_completed', 3, 1, now() + interval '1 day', NULL, ''),
 ('email', 'event_payment_refunded', 4, 1, now() + interval '1 day', NULL, ''),
 ('email', 'event_payment_completed', 2, 1, now() + interval '1 day', NULL, ''),
 ('email', 'event_payment_completed', 5, 1, now() + interval '1 day', NULL, ''),
 ('email', 'event_payment_completed', 3, 1, now() + interval '1 day', now(), ''),
 ('email', 'event_payment_refunded', 10, 1, now() + interval '1 day', NULL, 'outdated'),
 ('email', 'event_registered', 3, 1, now() + interval '1 day', NULL, '');
DELETE FROM users WHERE id IN (8, 9);
`

// TestPaymentSharesMigration spielt alle Migrationen vor 0040 ein, legt Altzeilen an, spielt
// 0040 ein und prüft, dass jede Zahlung genau einen Anteil bekam (Teilnehmer, Betrag, Status,
// Erstattung, Erstattungsschlüssel = alter request_key), die Erstattungsspalten von der
// Zahlung verschwunden sind, die unversendeten Zahlungsmails ihren Anteil kennen und die neuen
// Regeln (ein bezahlter Anteil je Anmeldung, Grenzen, neue Nachrichtenarten) gelten.
func TestPaymentSharesMigration(t *testing.T) {
	ctx := context.Background()
	pool := newFreshDatabase(t)

	// 1. Alle Migrationen bis 0039
	sharesMigrationPath := applyMigrationsBefore(t, pool, "0040")

	// 2. Altzeilen, dann 0040
	if _, err := pool.Exec(ctx, paymentSharesSeed); err != nil {
		t.Fatalf("seeding the old rows: %v", err)
	}
	countRows := func(query string, arguments ...any) int {
		t.Helper()
		var count int
		if err := pool.QueryRow(ctx, query, arguments...).Scan(&count); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return count
	}
	paymentsBefore := countRows(`SELECT count(*) FROM event_payments`)
	applyMigrationFile(t, pool, sharesMigrationPath)

	// 3. Je Zahlung genau ein Anteil, Werte übernommen
	if paymentsAfter := countRows(`SELECT count(*) FROM event_payments`); paymentsAfter != paymentsBefore || paymentsBefore != 13 {
		t.Errorf("payments before %d, after %d, want 13 both", paymentsBefore, paymentsAfter)
	}
	if shares := countRows(`SELECT count(*) FROM event_payment_shares`); shares != 13 {
		t.Errorf("%d shares, want 13", shares)
	}
	if oddPayments := countRows(`SELECT count(*) FROM event_payments payment
		WHERE (SELECT count(*) FROM event_payment_shares WHERE payment_id = payment.id) <> 1`); oddPayments != 0 {
		t.Errorf("%d payments without exactly one share", oddPayments)
	}
	if wrongShares := countRows(`SELECT count(*) FROM event_payment_shares share
		JOIN event_payments payment ON payment.id = share.payment_id
		WHERE share.user_id IS DISTINCT FROM payment.payer_user_id OR share.amount_cents <> payment.amount_cents
		   OR share.event_id <> payment.event_id OR share.not_captured_reason <> payment.not_captured_reason
		   OR share.refund_request_key <> payment.request_key
		   OR share.status <> payment.status`); wrongShares != 0 {
		t.Errorf("%d shares differ from their payment (participant, amount, event, reason, refund key = request key, status)", wrongShares)
	}
	// Die Konten 8 und 9 sind gelöscht: Zahler und Teilnehmer sind NULL, der Datensatz bleibt
	if deletedAccount := countRows(`SELECT count(*) FROM event_payment_shares share
		JOIN event_payments payment ON payment.id = share.payment_id
		WHERE payment.paypal_order_id = 'ORD-12' AND share.user_id IS NULL AND payment.payer_user_id IS NULL
		  AND share.status = 'completed'`); deletedAccount != 1 {
		t.Errorf("payment of the deleted account: %d matching shares, want 1", deletedAccount)
	}
	// Erstattungen: Refund-ID, Zeit und Akteur wanderten in den Anteil (Akteur 9 war gelöscht: NULL)
	if refunds := countRows(`SELECT count(*) FROM event_payment_shares
		WHERE status = 'refunded' AND paypal_refund_id IN ('REF-4', 'REF-13') AND refunded_at IS NOT NULL`); refunds != 2 {
		t.Errorf("%d refunded shares with refund and time, want 2", refunds)
	}
	if actors := countRows(`SELECT count(*) FROM event_payment_shares WHERE paypal_refund_id = 'REF-13' AND refunded_by_user_id = 10`); actors != 1 {
		t.Errorf("refund actor kept for REF-13: %d, want 1", actors)
	}
	if columns := countRows(`SELECT count(*) FROM information_schema.columns WHERE table_name = 'event_payments'
		AND column_name IN ('user_id', 'paypal_refund_id', 'refunded_at', 'refunded_by_user_id')`); columns != 0 {
		t.Errorf("%d old columns still on event_payments", columns)
	}

	// 4. Nachrichten: unversendete Zahlungsmails kennen Zahlung und Anteil, die übrigen nicht
	if linked := countRows(`SELECT count(*) FROM notification_messages message
		JOIN event_payment_shares share ON share.id = message.event_payment_share_id
		WHERE message.event_payment_id = share.payment_id AND message.recipient_user_id = share.user_id
		  AND message.sent_at IS NULL AND message.dropped_reason = ''`); linked != 3 {
		t.Errorf("%d unsent payment messages linked to their share, want 3", linked)
	}
	if unlinked := countRows(`SELECT count(*) FROM notification_messages
		WHERE event_payment_id IS NULL AND event_payment_share_id IS NULL`); unlinked != 4 {
		t.Errorf("%d messages without a payment, want 4 (no captured share, sent, dropped, other kind)", unlinked)
	}

	// 5. Die neuen Regeln gelten
	mustFail := func(description, query string) {
		t.Helper()
		if _, err := pool.Exec(ctx, query); err == nil {
			t.Errorf("%s: accepted, want an error", description)
		}
	}
	mustFail("second paid share of one registration", `INSERT INTO event_payment_shares (payment_id, event_id, user_id, amount_cents, status)
		SELECT id, 1, 3, 2500, 'completed' FROM event_payments WHERE paypal_order_id = 'ORD-1'`)
	mustFail("second pending share of one registration", `INSERT INTO event_payment_shares (payment_id, event_id, user_id, amount_cents, status)
		SELECT id, 1, 2, 2500, 'pending' FROM event_payments WHERE paypal_order_id = 'ORD-1'`)
	mustFail("refunded share without a refund ID", `INSERT INTO event_payment_shares (payment_id, event_id, user_id, amount_cents, status)
		SELECT id, 1, 1, 100, 'refunded' FROM event_payments WHERE paypal_order_id = 'ORD-1'`)
	mustFail("share over the limit", `INSERT INTO event_payment_shares (payment_id, event_id, user_id, amount_cents)
		SELECT id, 1, 1, 100001 FROM event_payments WHERE paypal_order_id = 'ORD-1'`)
	mustFail("payment over the limit", `UPDATE event_payments SET amount_cents = 1000001 WHERE paypal_order_id = 'ORD-1'`)
	mustFail("reused refund key", `INSERT INTO event_payment_shares (payment_id, event_id, user_id, amount_cents, refund_request_key)
		SELECT id, 1, 1, 100, request_key FROM event_payments WHERE paypal_order_id = 'ORD-3'`)
	if _, err := pool.Exec(ctx, `UPDATE event_payments SET amount_cents = 1000000 WHERE paypal_order_id = 'ORD-1'`); err != nil {
		t.Errorf("payment of 10 shares of 1000 EUR: %v", err)
	}
	for _, kind := range []string{"event_payment_received", "event_payment_refunded_to_payer"} {
		if _, err := pool.Exec(ctx, `UPDATE notification_messages SET kind = $1 WHERE kind = 'event_registered'`, kind); err != nil {
			t.Errorf("message kind %s: %v", kind, err)
		}
	}
	// Eine Zahlung zu löschen nimmt ihren Anteil und die Nachrichten darüber mit
	if _, err := pool.Exec(ctx, `DELETE FROM event_payments WHERE paypal_order_id = 'ORD-3'`); err != nil {
		t.Fatal(err)
	}
	if left := countRows(`SELECT count(*) FROM event_payment_shares WHERE user_id = 3 AND status = 'completed'`); left != 0 {
		t.Errorf("share of a deleted payment still there")
	}
	if left := countRows(`SELECT count(*) FROM notification_messages WHERE event_payment_id IS NOT NULL AND recipient_user_id = 3`); left != 0 {
		t.Errorf("message of a deleted payment still there")
	}
}

// applyMigrationFile spielt eine Migrationsdatei in einer Transaktion ein (wie der Runner,
// aber ohne die Buchführung in schema_migrations).
func applyMigrationFile(t *testing.T, pool *pgxpool.Pool, migrationPath string) {
	t.Helper()
	statements, err := os.ReadFile(migrationPath)
	if err != nil {
		t.Fatal(err)
	}
	transaction, err := pool.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := transaction.Exec(context.Background(), string(statements)); err != nil {
		_ = transaction.Rollback(context.Background())
		t.Fatalf("migration %s: %v", filepath.Base(migrationPath), err)
	}
	if err := transaction.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
}
