//go:build e2e

package e2e

import (
	"slices"
	"testing"
)

// TestSecondFactorMigration prüft die Migration 0059 (eigene Codes): Vorfälle aller bisherigen Arten bleiben, die neue Art gilt erst danach.
func TestSecondFactorMigration(t *testing.T) {
	checkSecurityKindMigration(t, "0059", append(slices.Clone(firstSecurityKinds), "account_password_blocked", "team_changes_blocked"), "second_factor_blocked")
}
