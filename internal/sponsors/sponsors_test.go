// Tests for the validation of the sponsor details.

package sponsors

import (
	"strings"
	"testing"
)

// TestSponsorInputValidate checks required field, lengths and formats (email,
// website, phone, postal code) – empty optional details are always valid.
func TestSponsorInputValidate(t *testing.T) {
	validInput := SponsorInput{Name: "Pizzeria Luigi"}
	testCases := []struct {
		description   string
		change        func(input *SponsorInput)
		expectedField string // "" = valid
	}{
		{"nur Name", func(input *SponsorInput) {}, ""},
		{"alles ausgefüllt", func(input *SponsorInput) {
			input.WebsiteURL = "https://example.org/sponsor"
			input.Email = "info@example.org"
			input.Phone = "+49 (0541) 123-45/6"
			input.Street, input.PostalCode, input.City = "Hauptstraße 1", "49074", "Osnabrück"
			input.ContactPerson = "Luigi"
			input.InternalNotes = "Zeile 1\nZeile 2"
		}, ""},
		{"Name fehlt", func(input *SponsorInput) { input.Name = "" }, "name"},
		{"Name zu lang", func(input *SponsorInput) { input.Name = strings.Repeat("ä", 101) }, "name"},
		{"Name genau 100", func(input *SponsorInput) { input.Name = strings.Repeat("ä", 100) }, ""},
		{"E-Mail ungültig", func(input *SponsorInput) { input.Email = "kein-at" }, "email"},
		{"E-Mail mit Namen", func(input *SponsorInput) { input.Email = "Luigi <info@example.org>" }, "email"},
		{"Website ohne Schema", func(input *SponsorInput) { input.WebsiteURL = "example.org" }, "website_url"},
		{"Website javascript", func(input *SponsorInput) { input.WebsiteURL = "javascript:alert(1)" }, "website_url"},
		{"Website ftp", func(input *SponsorInput) { input.WebsiteURL = "ftp://example.org" }, "website_url"},
		{"Website http", func(input *SponsorInput) { input.WebsiteURL = "http://example.org" }, ""},
		{"Telefon mit Buchstaben", func(input *SponsorInput) { input.Phone = "0541 abc" }, "phone"},
		{"Telefon ohne Ziffer", func(input *SponsorInput) { input.Phone = "+ - /" }, "phone"},
		{"Telefon zu lang", func(input *SponsorInput) { input.Phone = strings.Repeat("1", 41) }, "phone"},
		{"PLZ ungültig", func(input *SponsorInput) { input.PostalCode = "4!" }, "postal_code"},
		{"Ort zu lang", func(input *SponsorInput) { input.City = strings.Repeat("o", 101) }, "city"},
		{"Kontaktperson zu lang", func(input *SponsorInput) { input.ContactPerson = strings.Repeat("k", 101) }, "contact_person"},
		{"Notizen zu lang", func(input *SponsorInput) { input.InternalNotes = strings.Repeat("n", 2001) }, "internal_notes"},
		{"Info zu lang", func(input *SponsorInput) { input.Info = strings.Repeat("i", 20001) }, "info"},
		{"Info zu aufwendig", func(input *SponsorInput) { input.Info = strings.Repeat(">", 101) }, "info"}, // beyond the limits of internal/markdown
	}
	for _, testCase := range testCases {
		input := validInput
		testCase.change(&input)
		fieldErrors := input.Validate()
		if testCase.expectedField == "" {
			if len(fieldErrors) > 0 {
				t.Errorf("%s: unexpected errors %v", testCase.description, fieldErrors)
			}
			continue
		}
		if _, hasError := fieldErrors[testCase.expectedField]; !hasError || len(fieldErrors) != 1 {
			t.Errorf("%s: expected errors only for %q, got %v", testCase.description, testCase.expectedField, fieldErrors)
		}
	}
}

// TestSponsorPhoneLink checks that the tel: link contains only "+" and digits.
func TestSponsorPhoneLink(t *testing.T) {
	sponsor := Sponsor{Phone: "+49 (0541) 123-45/6"}
	if link := sponsor.PhoneLink(); string(link) != "tel:+490541123456" {
		t.Errorf("PhoneLink = %q", link)
	}
}

// TestLevelInputValidate checks name (1–60 characters) and order (0–999, required).
func TestLevelInputValidate(t *testing.T) {
	position := func(value int) *int { return &value }
	cases := []struct {
		description string
		input       LevelInput
		wantFields  []string
	}{
		{"gültig", LevelInput{Name: "Gold", Position: position(2)}, nil},
		{"Grenzen gültig", LevelInput{Name: strings.Repeat("ä", 60), Position: position(999)}, nil},
		{"Reihenfolge 0", LevelInput{Name: "Partner", Position: position(0)}, nil},
		{"Name fehlt", LevelInput{Position: position(1)}, []string{"name"}},
		{"Name zu lang", LevelInput{Name: strings.Repeat("a", 61), Position: position(1)}, []string{"name"}},
		{"Reihenfolge fehlt", LevelInput{Name: "Gold"}, []string{"position"}},
		{"Reihenfolge negativ", LevelInput{Name: "Gold", Position: position(-1)}, []string{"position"}},
		{"Reihenfolge zu groß", LevelInput{Name: "Gold", Position: position(1000)}, []string{"position"}},
	}
	for _, testCase := range cases {
		fieldErrors := testCase.input.Validate()
		if len(fieldErrors) != len(testCase.wantFields) {
			t.Errorf("%s: error %v, want fields %v", testCase.description, fieldErrors, testCase.wantFields)
			continue
		}
		for _, field := range testCase.wantFields {
			if fieldErrors[field] == "" {
				t.Errorf("%s: no error for %s", testCase.description, field)
			}
		}
	}
}
