//go:build e2e

package e2e

import (
	"context"
	"testing"

	"respawn/internal/database"
)

// TestConfirmedAddressChangeMigration prüft die Migration 0056: Der Schalter behält unter dem neuen Namen seinen Wert, offene Links bleiben,
// und nur Links für eine neue Adresse nennen die alte.
func TestConfirmedAddressChangeMigration(t *testing.T) {
	ctx := context.Background()
	pool := newFreshDatabase(t)
	migrationPath := applyMigrationsBefore(t, pool, "0056")

	// 1. Alter Stand: Schalter an, ein Konto mit einem offenen Link je Zweck
	readText := func(sql string) string {
		t.Helper()
		var text string
		if err := pool.QueryRow(ctx, sql).Scan(&text); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return text
	}
	userID := readText(`INSERT INTO users (nickname, email, first_name, last_name, street, postal_code, city, birth_date)
		VALUES ('Alt', 'alt@example.org', 'Al', 'Tes', 'Weg 1', '49074', 'Osnabrück', '1990-01-01') RETURNING id::text`)
	if _, err := pool.Exec(ctx, "UPDATE mail_settings SET requires_registration_confirmation = true WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	insertOldLink := func(hashDigit, purpose string) error {
		_, err := pool.Exec(ctx, `INSERT INTO email_confirmation_tokens (token_hash, user_id, email, purpose, expires_at)
			VALUES (repeat($1, 64), $2, 'alt@example.org', $3, now() + interval '1 hour')`, hashDigit, userID, purpose)
		return err
	}
	for hashDigit, purpose := range map[string]string{"1": "registration", "2": "notifications"} {
		if err := insertOldLink(hashDigit, purpose); err != nil {
			t.Fatalf("old link %s: %v", purpose, err)
		}
	}
	const purposeCheck, changeCheck = "email_confirmation_tokens_purpose_check", "email_confirmation_tokens_change_check"
	if constraint := database.ViolatedConstraintName(insertOldLink("3", "change")); constraint != purposeCheck {
		t.Errorf("purpose change before the migration: refused by %q, want %q", constraint, purposeCheck)
	}
	const oldLinksQuery = `SELECT string_agg(concat_ws('|', token_hash, user_id, email, purpose, created_at, expires_at, used_at IS NULL), E'\n' ORDER BY token_hash)
		FROM email_confirmation_tokens`
	linksBefore := readText(oldLinksQuery)

	// 2. Migration: Schalter und Links wie vorher
	applyMigrationFile(t, pool, migrationPath)
	if isOn := readText("SELECT requires_confirmed_addresses::text FROM mail_settings WHERE id = 1"); isOn != "true" {
		t.Errorf("switch after the migration: %s, want true", isOn)
	}
	if linksAfter := readText(oldLinksQuery); linksAfter != linksBefore {
		t.Errorf("links changed:\nbefore %s\nafter  %s", linksBefore, linksAfter)
	}

	// 3. Neue Links: die alte Adresse genau beim Zweck change
	for _, link := range []struct {
		name, hashDigit, purpose string
		oldEmail                 any
		wantConstraint           string
	}{
		{"new address with the old one", "4", "change", "alt@example.org", ""},
		{"new address without the old one", "5", "change", nil, changeCheck},
		{"registration", "6", "registration", nil, ""},
		{"registration with an old address", "7", "registration", "alt@example.org", changeCheck},
		{"made-up purpose", "8", "made_up", nil, purposeCheck},
	} {
		_, err := pool.Exec(ctx, `INSERT INTO email_confirmation_tokens (token_hash, user_id, email, purpose, old_email, expires_at)
			VALUES (repeat($1, 64), $2, 'neu@example.org', $3, $4, now() + interval '1 hour')`, link.hashDigit, userID, link.purpose, link.oldEmail)
		if constraint := database.ViolatedConstraintName(err); constraint != link.wantConstraint || (err != nil) != (link.wantConstraint != "") {
			t.Errorf("%s after the migration: %v, want violated constraint %q", link.name, err, link.wantConstraint)
		}
	}
}
