// Security part of the sample data: two incidents of the last hours, so that the card "Sicherheit" on
// Admin → Übersicht and the list under Admin → Sicherheit show something on a fresh dev system.
// Only kinds that need no running block (a refused bot registration, a violation of the Content
// Security Policy): a "login blocked" would suggest a block that is not in force.

package sampledata

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

// createSampleSecurityIncidents stores the sample incidents. The addresses are from the ranges
// reserved for documentation (RFC 5737).
func createSampleSecurityIncidents(ctx context.Context, db *pgxpool.Pool) error {
	_, err := db.Exec(ctx, `
		INSERT INTO security_incidents (occurred_at, kind, client_network, subject, detail) VALUES
		  (now() - interval '3 hours', 'registration_bot_rejected', '198.51.100.23', 'angebote@example.com', 'honeypot'),
		  (now() - interval '1 hour', 'csp_violation', '203.0.113.45', 'https://lan.example.org/news',
		   'script-src-elem https://example.net/addon.js')`)
	return err
}
