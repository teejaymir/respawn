//go:build e2e

package e2e

import (
	"context"
	"testing"

	"respawn/internal/database"
)

// refundedAmountsSeed legt vier Zahlungen im Stand vor der Migration 0055 an: von Respawn erstattet, beim ersten Verbuchen schon in
// PayPal erstattet (ohne Refund-ID, Zeit und Person), bezahlt und abgelaufen.
const refundedAmountsSeed = `
INSERT INTO users (nickname, email, first_name, last_name, street, postal_code, city)
SELECT 'betrag' || n, 'betrag' || n || '@example.test', 'F', 'L', 'S', '12345', 'C' FROM generate_series(1, 4) n;
INSERT INTO events (name, starts_at, ends_at, max_participants, min_age, entry_fee_cents)
VALUES ('Betragsprobe', now() + interval '10 days', now() + interval '12 days', 50, 0, 2500);
INSERT INTO event_payments (event_id, payer_user_id, amount_cents, is_sandbox, paypal_order_id, paypal_capture_id, status) VALUES
 (1, 1, 2500, true, 'ORD-1', 'CAP-1', 'refunded'),
 (1, 2, 1800, true, 'ORD-2', 'CAP-2', 'refunded'),
 (1, 3, 2500, true, 'ORD-3', 'CAP-3', 'completed'),
 (1, 4, 2500, true, 'ORD-4', NULL, 'expired');
INSERT INTO event_payment_shares (payment_id, event_id, user_id, amount_cents, status, paypal_refund_id, refunded_at, refunded_by_user_id) VALUES
 (1, 1, 1, 2500, 'refunded', 'REF-1', now(), 4),
 (2, 1, 2, 1800, 'refunded', NULL, NULL, NULL),
 (3, 1, 3, 2500, 'completed', NULL, NULL, NULL),
 (4, 1, 4, 2500, 'expired', NULL, NULL, NULL);
`

// TestRefundedAmountsMigration prüft die Migration 0055 auf Bestand: Erstattete Anteile bekommen ihren vollen Betrag, alle anderen
// keinen, und danach gelten die neuen Regeln.
func TestRefundedAmountsMigration(t *testing.T) {
	ctx := context.Background()
	pool := newFreshDatabase(t)
	migrationPath := applyMigrationsBefore(t, pool, "0055")
	if _, err := pool.Exec(ctx, refundedAmountsSeed); err != nil {
		t.Fatalf("seeding the old rows: %v", err)
	}
	applyMigrationFile(t, pool, migrationPath)
	var amounts string
	if err := pool.QueryRow(ctx, `SELECT string_agg(COALESCE(refunded_cents::text, '-'), ',' ORDER BY id) FROM event_payment_shares`).Scan(&amounts); err != nil {
		t.Fatal(err)
	}
	if amounts != "2500,1800,-,-" {
		t.Errorf("refunded amounts %q, want the full amount for refunded shares only", amounts)
	}

	for _, testCase := range []struct{ name, change, constraint string }{
		{"refunded without an amount", "refunded_cents = NULL WHERE id = 1", "event_payment_shares_refunded_cents_check"},
		{"more than was paid", "refunded_cents = 2501 WHERE id = 1", "event_payment_shares_refunded_cents_check"},
		{"a negative amount", "refunded_cents = -1 WHERE id = 1", "event_payment_shares_refunded_cents_check"},
		{"an amount although paid", "refunded_cents = 2500 WHERE id = 3", "event_payment_shares_refunded_cents_check"},
		{"somebody recorded it, but no time", "refunded_by_user_id = 4 WHERE id = 2", "event_payment_shares_refunded_check"},
		{"nothing left for this person", "refunded_cents = 0 WHERE id = 1", ""},
		{"recorded with time and person", "refunded_at = now(), refunded_by_user_id = 4 WHERE id = 2", ""},
		{"recorded, account deleted since", "refunded_by_user_id = NULL WHERE id = 2", ""},
	} {
		_, err := pool.Exec(ctx, "UPDATE event_payment_shares SET "+testCase.change)
		if constraint := database.ViolatedConstraintName(err); constraint != testCase.constraint || (testCase.constraint == "" && err != nil) {
			t.Errorf("%s: %v, want the constraint %q", testCase.name, err, testCase.constraint)
		}
	}
}
