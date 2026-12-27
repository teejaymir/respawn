// Tests for the input of an account (UserInput).

package auth

import (
	"slices"
	"strings"
	"testing"
)

// TestLANCardID checks that the LAN card is optional, stored in uppercase
// and only allows the usual characters of RFID readers.
func TestLANCardID(t *testing.T) {
	testCases := []struct {
		entered   string
		stored    string
		isInvalid bool
	}{
		{"", "", false},
		{" 04a1b2c3 ", "04A1B2C3", false},
		{"04:a1:b2:c3", "04:A1:B2:C3", false},
		{"0012345678", "0012345678", false},
		{"04 A1", "04 A1", true},
		{"<script>", "<SCRIPT>", true},
		{strings.Repeat("A", 65), strings.Repeat("A", 65), true},
	}
	for _, testCase := range testCases {
		input := UserInput{Profile: validProfile(), LANCardID: testCase.entered}
		input.Normalize()
		if input.LANCardID != testCase.stored {
			t.Errorf("%q stored as %q, want %q", testCase.entered, input.LANCardID, testCase.stored)
		}
		_, hasError := input.Validate(false)["lan_card_id"]
		if hasError != testCase.isInvalid {
			t.Errorf("%q: error %v, want %v", testCase.entered, hasError, testCase.isInvalid)
		}
	}
}

// TestIsImpersonating checks that IsImpersonating is nil-safe and only reports
// an impersonation when Impersonator is set.
func TestIsImpersonating(t *testing.T) {
	var noUser *CurrentUser
	if noUser.IsImpersonating() {
		t.Error("nil user reports impersonation")
	}
	if (&CurrentUser{}).IsImpersonating() {
		t.Error("user without impersonator reports impersonation")
	}
	if !(&CurrentUser{Impersonator: &User{ID: 1}}).IsImpersonating() {
		t.Error("impersonation not detected")
	}
}

// TestLogAttributes checks that a log line names the acting account and, during an impersonation,
// also the real user – by ID, never with a name or an address.
func TestLogAttributes(t *testing.T) {
	account := User{ID: 7, Profile: Profile{Nickname: "Lisa", Email: "lisa@example.org"}}
	testCases := []struct {
		description string
		currentUser *CurrentUser
		want        []any
	}{
		{"nobody logged in", nil, nil},
		{"own login", NewCurrentUser(account, nil, "hash"), []any{"by", int64(7)}},
		{"impersonation", NewCurrentUser(account, &User{ID: 1, Profile: Profile{Email: "admin@example.org"}}, "hash"),
			[]any{"by", int64(7), "impersonator", int64(1)}},
	}
	for _, testCase := range testCases {
		if got := testCase.currentUser.LogAttributes(); !slices.Equal(got, testCase.want) {
			t.Errorf("%s: LogAttributes = %v, want %v", testCase.description, got, testCase.want)
		}
	}
}

// TestUserSource checks the four states of where a password is checked.
func TestUserSource(t *testing.T) {
	testCases := []struct {
		user User
		want string
	}{
		{User{HasLocalPassword: true}, "local"},
		{User{KeycloakSubject: "abc"}, "keycloak"},
		{User{KeycloakSubject: "abc", HasLocalPassword: true}, "keycloak_with_local_copy"},
		{User{}, "none"},
	}
	for _, testCase := range testCases {
		if got := testCase.user.Source(); got != testCase.want {
			t.Errorf("Source() of %+v = %q, want %q", testCase.user, got, testCase.want)
		}
	}
}
