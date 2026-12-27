package keycloak

import (
	"strings"
	"testing"

	"respawn/internal/messages"
)

// TestNormalize checks trimming and removal of trailing slashes.
func TestNormalize(t *testing.T) {
	input := SettingsInput{IssuerURL: "  https://id.example.org/realms/respawn/ ", InternalURL: "http://keycloak:8080/realms/respawn//",
		ClientID: " respawn ", ClientSecret: " keep spaces "}
	input.Normalize()
	if input.IssuerURL != "https://id.example.org/realms/respawn" || input.InternalURL != "http://keycloak:8080/realms/respawn" ||
		input.ClientID != "respawn" || input.ClientSecret != " keep spaces " {
		t.Errorf("normalized input = %+v", input)
	}
}

// TestValidate checks the field errors of the settings form.
func TestValidate(t *testing.T) {
	validInput := SettingsInput{IsEnabled: true, IssuerURL: "https://id.example.org/realms/respawn", ClientID: "respawn", ClientSecret: "secret"}
	modify := func(change func(input *SettingsInput)) SettingsInput {
		input := validInput
		change(&input)
		return input
	}
	cases := []struct {
		name            string
		input           SettingsInput
		hasStoredSecret bool
		wantFields      []string
	}{
		{"valid", validInput, false, nil},
		{"disabled and empty", SettingsInput{}, false, nil},
		{"enabled without issuer", modify(func(input *SettingsInput) { input.IssuerURL = "" }), false, []string{"issuer_url"}},
		{"issuer not a URL", modify(func(input *SettingsInput) { input.IssuerURL = "nicht-eine-url" }), false, []string{"issuer_url"}},
		{"issuer wrong scheme", modify(func(input *SettingsInput) { input.IssuerURL = "ftp://id.example.org/realms/x" }), false, []string{"issuer_url"}},
		{"issuer with query", modify(func(input *SettingsInput) { input.IssuerURL = "https://id.example.org/realms/x?a=b" }), false, []string{"issuer_url"}},
		{"issuer with fragment", modify(func(input *SettingsInput) { input.IssuerURL = "https://id.example.org/realms/x#a" }), false, []string{"issuer_url"}},
		{"issuer without host", modify(func(input *SettingsInput) { input.IssuerURL = "https:///realms/x" }), false, []string{"issuer_url"}},
		{"issuer too long", modify(func(input *SettingsInput) { input.IssuerURL = "https://id.example.org/" + strings.Repeat("a", 500) }), false, []string{"issuer_url"}},
		{"internal URL invalid", modify(func(input *SettingsInput) { input.InternalURL = "keycloak:8080" }), false, []string{"internal_url"}},
		{"internal URL valid", modify(func(input *SettingsInput) { input.InternalURL = "http://keycloak:8080/realms/respawn" }), false, nil},
		{"enabled without client id", modify(func(input *SettingsInput) { input.ClientID = "" }), false, []string{"client_id"}},
		{"client id too long", modify(func(input *SettingsInput) { input.ClientID = strings.Repeat("a", 256) }), false, []string{"client_id"}},
		{"enabled without any secret", modify(func(input *SettingsInput) { input.ClientSecret = "" }), false, []string{"client_secret"}},
		{"enabled with stored secret", modify(func(input *SettingsInput) { input.ClientSecret = "" }), true, nil},
		{"sync without group name", modify(func(input *SettingsInput) { input.IsAccountSyncEnabled = true }), false, []string{"group_parent_name"}},
		{"sync with group name", modify(func(input *SettingsInput) { input.IsAccountSyncEnabled, input.GroupParentName = true, "Respawn" }), false, nil},
		{"group name with slash", modify(func(input *SettingsInput) { input.GroupParentName = "A/B" }), false, []string{"group_parent_name"}},
		{"group name too long", modify(func(input *SettingsInput) { input.GroupParentName = strings.Repeat("a", 101) }), false, []string{"group_parent_name"}},
		{"group name of maximum length", modify(func(input *SettingsInput) { input.GroupParentName = strings.Repeat("a", 100) }), false, nil},
		{"secret too long", modify(func(input *SettingsInput) { input.ClientSecret = strings.Repeat("a", 1025) }), false, []string{"client_secret"}},
	}
	for _, testCase := range cases {
		fieldErrors := testCase.input.Validate(testCase.hasStoredSecret)
		if len(fieldErrors) != len(testCase.wantFields) {
			t.Errorf("%s: field errors = %v, want fields %v", testCase.name, fieldErrors, testCase.wantFields)
			continue
		}
		for _, field := range testCase.wantFields {
			if fieldErrors[field] == "" {
				t.Errorf("%s: missing error for %s (got %v)", testCase.name, field, fieldErrors)
			}
		}
	}
}

// TestValidateRefusesControlCharacters checks that every text field refuses characters PostgreSQL does not store or
// nobody can see, with the message at that field.
func TestValidateRefusesControlCharacters(t *testing.T) {
	fields := map[string]func(input *SettingsInput, character string){
		"issuer_url":        func(input *SettingsInput, character string) { input.IssuerURL += character + "x" },
		"internal_url":      func(input *SettingsInput, character string) { input.InternalURL = input.IssuerURL + character + "x" },
		"client_id":         func(input *SettingsInput, character string) { input.ClientID += character + "x" },
		"client_secret":     func(input *SettingsInput, character string) { input.ClientSecret += character + "x" },
		"group_parent_name": func(input *SettingsInput, character string) { input.GroupParentName += character + "x" },
	}
	for field, insert := range fields {
		for _, character := range []string{"\x00", "\xff", "\n", "\u2028"} {
			input := SettingsInput{IsEnabled: true, IssuerURL: "https://id.example.org/realms/respawn", ClientID: "respawn",
				ClientSecret: "secret", GroupParentName: "Respawn"}
			insert(&input, character)
			fieldErrors := input.Validate(false)
			if len(fieldErrors) != 1 || fieldErrors[field] != messages.Text("common.invalid_characters") {
				t.Errorf("%s with %q: field errors = %v", field, character, fieldErrors)
			}
		}
	}
}

// TestSettingsUsable checks when the connection counts as usable.
func TestSettingsUsable(t *testing.T) {
	usable := Settings{IsEnabled: true, IssuerURL: "https://x/realms/y", ClientID: "c", ClientSecret: "s"}
	if !usable.IsUsable() {
		t.Error("complete enabled settings must be usable")
	}
	for _, incomplete := range []Settings{
		{IssuerURL: usable.IssuerURL, ClientID: "c", ClientSecret: "s"},
		{IsEnabled: true, ClientID: "c", ClientSecret: "s"},
		{IsEnabled: true, IssuerURL: usable.IssuerURL, ClientSecret: "s"},
		{IsEnabled: true, IssuerURL: usable.IssuerURL, ClientID: "c"},
	} {
		if incomplete.IsUsable() {
			t.Errorf("%+v must not be usable", incomplete)
		}
	}
}

// TestKeepsStoredSecret checks that the stored client secret survives only while the
// connection (issuer URL, internal URL, client ID) stays the same.
func TestKeepsStoredSecret(t *testing.T) {
	current := Settings{IssuerURL: "https://id.example.org/realms/respawn", InternalURL: "http://keycloak:8080/realms/respawn",
		ClientID: "respawn", ClientSecret: "secret"}
	unchanged := SettingsInput{IssuerURL: current.IssuerURL, InternalURL: current.InternalURL, ClientID: current.ClientID,
		AllowsNewUsers: true, GroupParentName: "Respawn"}
	modify := func(change func(input *SettingsInput)) SettingsInput {
		input := unchanged
		change(&input)
		return input
	}
	cases := []struct {
		name  string
		input SettingsInput
		want  bool
	}{
		{"unchanged connection, other options changed", unchanged, true},
		{"issuer URL changed", modify(func(input *SettingsInput) { input.IssuerURL = "https://evil.example/realms/x" }), false},
		{"internal URL changed", modify(func(input *SettingsInput) { input.InternalURL = "http://evil:8080/realms/x" }), false},
		{"internal URL removed", modify(func(input *SettingsInput) { input.InternalURL = "" }), false},
		{"client ID changed", modify(func(input *SettingsInput) { input.ClientID = "other" }), false},
	}
	for _, testCase := range cases {
		if got := keepsStoredSecret(current, testCase.input); got != testCase.want {
			t.Errorf("%s: keepsStoredSecret = %v, want %v", testCase.name, got, testCase.want)
		}
	}
}
