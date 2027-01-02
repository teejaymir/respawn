package auth

import (
	"strings"
	"testing"
)

// TestBelongsInKeycloak checks the rule who gets a Keycloak account: only accounts with a team
// role, never the first administrator, locked team members included.
func TestBelongsInKeycloak(t *testing.T) {
	participantRole := Role{Name: "participant"}
	teamRole := Role{Name: "crew", IsTeam: true}
	administratorRole := Role{Name: "administrator", IsSuperuser: true}

	testCases := []struct {
		name string
		user User
		want bool
	}{
		{"no roles", User{IsActive: true}, false},
		{"participant", User{IsActive: true, Roles: []Role{participantRole}}, false},
		{"administrator without team role", User{IsActive: true, Roles: []Role{administratorRole}}, false},
		{"team member", User{IsActive: true, Roles: []Role{participantRole, teamRole}}, true},
		{"locked team member", User{Roles: []Role{teamRole}}, true},
		{"first administrator in the team", User{IsActive: true, IsFirstAdmin: true, Roles: []Role{administratorRole, teamRole}}, false},
	}
	for _, testCase := range testCases {
		if got := testCase.user.BelongsInKeycloak(); got != testCase.want {
			t.Errorf("%s: BelongsInKeycloak = %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

// TestCanHashPassword checks what a password taken over from Keycloak must meet: bcrypt's 72 bytes and no NUL byte. The rules for new passwords (minimum length) do not apply to it.
func TestCanHashPassword(t *testing.T) {
	testCases := []struct {
		name     string
		password string
		want     bool
	}{
		{"short password Keycloak accepts", "abc", true},
		{"72 bytes", strings.Repeat("a", 72), true},
		{"73 bytes", strings.Repeat("a", 73), false},
		{"37 two-byte characters", strings.Repeat("ä", 37), false},
		{"NUL byte in between", "passwort123\x00passwort123", false},
		{"other control characters", "passwort\t123\x01", true},
		{"empty", "", false},
	}
	for _, testCase := range testCases {
		if got := CanHashPassword(testCase.password); got != testCase.want {
			t.Errorf("%s: CanHashPassword = %v, want %v", testCase.name, got, testCase.want)
		}
	}
}
