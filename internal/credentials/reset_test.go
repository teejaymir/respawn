package credentials

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	"respawn/internal/keycloak"
)

// TestIsResettableKeycloakUser only lets enabled Keycloak users with a verified, matching
// address reset their password.
func TestIsResettableKeycloakUser(t *testing.T) {
	resettable := keycloak.AdminUser{ID: "subject-1", Email: "Anna@Example.org", IsEnabled: true, IsEmailVerified: true}
	disabled := resettable
	disabled.IsEnabled = false
	unverified := resettable
	unverified.IsEmailVerified = false
	withoutEmail := resettable
	withoutEmail.Email = ""

	testCases := []struct {
		name         string
		keycloakUser keycloak.AdminUser
		email        string
		want         bool
	}{
		{"same address", resettable, "Anna@Example.org", true},
		{"address in other case", resettable, "anna@example.org", true},
		{"other address", resettable, "bert@example.org", false},
		{"disabled", disabled, "anna@example.org", false},
		{"unverified", unverified, "anna@example.org", false},
		{"without address", withoutEmail, "", false},
	}
	for _, testCase := range testCases {
		if got := isResettableKeycloakUser(testCase.keycloakUser, testCase.email); got != testCase.want {
			t.Errorf("%s: isResettableKeycloakUser = %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

// TestIdentityFromKeycloakUser checks that every field the account resolution reads is taken over.
func TestIdentityFromKeycloakUser(t *testing.T) {
	keycloakUser := keycloak.AdminUser{ID: "subject-1", Email: "anna@example.org", IsEmailVerified: true,
		Username: "anna", FirstName: "Anna", LastName: "Muster", IsEnabled: true}
	want := keycloak.Identity{Subject: "subject-1", Email: "anna@example.org", IsEmailVerified: true,
		PreferredUsername: "anna", GivenName: "Anna", FamilyName: "Muster"}
	if got := identityFromKeycloakUser(keycloakUser); got != want {
		t.Errorf("identityFromKeycloakUser = %+v, want %+v", got, want)
	}
}

// TestPasswordChangeLogFields checks that the log names an account only if one is known.
func TestPasswordChangeLogFields(t *testing.T) {
	for _, test := range []struct {
		change PasswordChange
		want   string
	}{
		{PasswordChange{UserID: 7, KeycloakSubject: "subject-1"}, "[user_id 7 subject subject-1]"},
		{PasswordChange{KeycloakSubject: "subject-1"}, "[subject subject-1]"},
	} {
		if got := fmt.Sprint(test.change.logFields()); got != test.want {
			t.Errorf("logFields(%+v) = %s, want %s", test.change, got, test.want)
		}
	}
}

// TestResetWithoutKeycloak checks that nothing is found and nothing is reset while Keycloak is
// switched off (no Keycloak service at all); neither method touches the database then.
func TestResetWithoutKeycloak(t *testing.T) {
	service := NewService(nil, nil, nil, nil, nil, slog.New(slog.DiscardHandler))
	ctx := context.Background()

	subject, address, isFound, err := service.FindKeycloakUserForReset(ctx, "anna@example.org")
	if subject != "" || address != "" || isFound || err != nil {
		t.Errorf("FindKeycloakUserForReset = (%q, %q, %v, %v), want nothing found", subject, address, isFound, err)
	}
	if _, err := service.ResetPasswordOfKeycloakUser(ctx, "subject-1", "anna@example.org", "new-password"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("ResetPasswordOfKeycloakUser error = %v, want ErrUnavailable", err)
	}
}
