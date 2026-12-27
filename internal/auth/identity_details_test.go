package auth

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"respawn/internal/messages"
)

// TestIdentityDetailsNormalize checks that names lose surrounding spaces and the card is stored in uppercase.
func TestIdentityDetailsNormalize(t *testing.T) {
	details := IdentityDetails{FirstName: " Anna ", LastName: "Muster\n", LANCardID: " ab:cd "}
	details.Normalize()
	if want := (IdentityDetails{FirstName: "Anna", LastName: "Muster", LANCardID: "AB:CD"}); details != want {
		t.Errorf("normalized to %+v, want %+v", details, want)
	}
}

// TestIdentityDetailsValidate checks the message at every field, and that a valid input has none.
func TestIdentityDetailsValidate(t *testing.T) {
	tooLong, invalidCharacters := messages.TextWith("auth.max_length", maxNameLength), messages.Text("common.invalid_characters")
	cases := []struct {
		name    string
		change  func(details *IdentityDetails)
		field   string // "" = valid
		message string
	}{
		{"complete", func(*IdentityDetails) {}, "", ""},
		{"no card", func(details *IdentityDetails) { details.LANCardID = "" }, "", ""},
		{"longest name", func(details *IdentityDetails) { details.FirstName = strings.Repeat("ä", maxNameLength) }, "", ""},
		{"first name missing", func(details *IdentityDetails) { details.FirstName = "" }, "first_name", messages.Text("auth.first_name_required")},
		{"first name too long", func(details *IdentityDetails) { details.FirstName = strings.Repeat("ä", maxNameLength+1) }, "first_name", tooLong},
		{"NUL in the first name", func(details *IdentityDetails) { details.FirstName = "An\x00na" }, "first_name", invalidCharacters},
		{"last name missing", func(details *IdentityDetails) { details.LastName = "" }, "last_name", messages.Text("auth.last_name_required")},
		{"line break in the last name", func(details *IdentityDetails) { details.LastName = "Mus\nter" }, "last_name", invalidCharacters},
		{"broken UTF-8 in the last name", func(details *IdentityDetails) { details.LastName = "Mus\xffter" }, "last_name", invalidCharacters},
		{"birth date missing", func(details *IdentityDetails) { details.BirthDate = time.Time{} }, "birth_date", messages.Text("auth.birth_date_required")},
		{"birth date in the future", func(details *IdentityDetails) { details.BirthDate = time.Now().AddDate(0, 0, 2) }, "birth_date", messages.Text("auth.birth_date_future")},
		{"birth date before 1900", func(details *IdentityDetails) { details.BirthDate = time.Date(1899, 12, 31, 0, 0, 0, 0, time.UTC) }, "birth_date", messages.Text("auth.birth_date_invalid")},
		{"no card number", func(details *IdentityDetails) { details.LANCardID = "NO CARD!" }, "lan_card_id", messages.Text("auth.lan_card_id_invalid")},
	}
	for _, testCase := range cases {
		details := IdentityDetails{FirstName: "Anna", LastName: "Muster", BirthDate: time.Date(1995, 4, 12, 0, 0, 0, 0, time.UTC), LANCardID: "AB:CD"}
		testCase.change(&details)
		want := map[string]string{}
		if testCase.field != "" {
			want[testCase.field] = testCase.message
		}
		if got := details.Validate(); !maps.Equal(got, want) {
			t.Errorf("%s: errors %v, want %v", testCase.name, got, want)
		}
	}

	// Every field is reported at once, as the form shows them together
	got := slices.Sorted(maps.Keys(IdentityDetails{LANCardID: "no card!"}.Validate()))
	if want := []string{"birth_date", "first_name", "lan_card_id", "last_name"}; !slices.Equal(got, want) {
		t.Errorf("fields with an error: %v, want %v", got, want)
	}
}
