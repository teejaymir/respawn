package articles

import (
	"strings"
	"testing"

	"respawn/internal/messages"
)

func TestSlugify(t *testing.T) {
	tests := map[string]string{
		"Impressum":                       "impressum",
		"Datenschutzerklärung":            "datenschutzerklaerung",
		"Allgemeine Geschäftsbedingungen": "allgemeine-geschaeftsbedingungen",
		"F.A.Q.":                          "f-a-q",
		"  Größe & Maße – 2026!  ":        "groesse-masse-2026",
		"---":                             "",
		"Ünïcödé":                         "uenicoede", // rewrite umlauts ("ü", "ö"), remove accents ("ï", "é")
		"Café Crème":                      "cafe-creme",
	}
	for text, want := range tests {
		if got := Slugify(text); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", text, got, want)
		}
	}
	if got := Slugify(strings.Repeat("abc ", 40)); len(got) > maxSlugLength || strings.HasSuffix(got, "-") {
		t.Errorf("too long or ending with a hyphen: %q (%d)", got, len(got))
	}
}

func TestValidate(t *testing.T) {
	input := Input{Title: "Datenschutzerklärung", Body: ""}
	input.Normalize()
	if input.Slug != "datenschutzerklaerung" {
		t.Errorf("short address from title: %q", input.Slug)
	}
	if fieldErrors := input.Validate(); len(fieldErrors) != 0 {
		t.Errorf("draft without text should be valid: %v", fieldErrors)
	}
	input.IsPublished = true
	if fieldErrors := input.Validate(); fieldErrors["body"] == "" {
		t.Error("published article without text should be rejected")
	}
	input.Body = strings.Repeat("ä", maxBodyLength)
	if fieldErrors := input.Validate(); fieldErrors["body"] != "" {
		t.Errorf("text at the limit (counted in characters) should be valid: %v", fieldErrors)
	}
	input.Body += "x"
	if fieldErrors := input.Validate(); fieldErrors["body"] == "" {
		t.Error("text over the limit should be rejected")
	}
	for _, isPublished := range []bool{true, false} {
		input.IsPublished, input.Body = isPublished, strings.Repeat(">", 101) // beyond the limits of internal/markdown
		if fieldErrors := input.Validate(); fieldErrors["body"] != messages.Text("common.text_too_complex") {
			t.Errorf("too complex text, published %t: %v", isPublished, fieldErrors)
		}
	}
	invalidInput := Input{Title: "", Slug: "Nicht Gültig!"}
	if fieldErrors := invalidInput.Validate(); fieldErrors["title"] == "" || fieldErrors["slug"] == "" {
		t.Errorf("error expected: %v", fieldErrors)
	}
}

// TestValidateCharacters checks that what the database refuses is reported at title and text, also for
// a draft, and that the text keeps its line breaks.
func TestValidateCharacters(t *testing.T) {
	invalid := messages.Text("common.invalid_characters")
	for _, test := range []struct{ name, title, body, titleError, bodyError string }{
		{"line breaks and tabs", "Erste\r\nzweite\tdritte", "a\r\n\tb", "", ""},
		{"NUL", "a\x00b", "a\x00b", invalid, invalid},
		{"broken UTF-8", "a\xffb", "a\xc3", invalid, invalid},
		{"escape character", "a\x1bb", "a\x1bb", invalid, ""},
	} {
		input := Input{Title: test.title, Body: test.body}
		input.Normalize()
		if fieldErrors := input.Validate(); fieldErrors["title"] != test.titleError || fieldErrors["body"] != test.bodyError {
			t.Errorf("%s: %v", test.name, fieldErrors)
		}
	}
}

func TestPlacement(t *testing.T) {
	input := Input{Title: "Impressum"}
	input.Normalize()
	if input.Placement != PlacementNone {
		t.Errorf("unset: %q, want %q", input.Placement, PlacementNone)
	}
	for _, placement := range []string{PlacementNone, PlacementFooter, PlacementInfoMenu} {
		input.Placement = placement
		if _, isInvalid := input.Validate()["placement"]; isInvalid {
			t.Errorf("%q should be valid", placement)
		}
	}
	input.Placement = "sidebar"
	if _, isInvalid := input.Validate()["placement"]; !isInvalid {
		t.Error("unknown link should be rejected")
	}
}

func TestRevisionSnapshot(t *testing.T) {
	snapshot := revisionSnapshot(Input{Title: "FAQ", Slug: "faq", IsPublished: true, Placement: PlacementInfoMenu})
	want := map[string]string{settingStatus: "published", settingAddress: "/articles/faq", settingPlacement: PlacementInfoMenu}
	if len(snapshot.Settings) != len(want) {
		t.Fatalf("settings: %v", snapshot.Settings)
	}
	for name, value := range want {
		if snapshot.Settings[name] != value {
			t.Errorf("%s = %q, want %q", name, snapshot.Settings[name], value)
		}
	}
	if _, linked := revisionSnapshot(Input{Slug: "x", Placement: PlacementNone}).Settings[settingPlacement]; linked {
		t.Error("unlinked articles should have no placement setting")
	}
}

// TestDescribeRevisionSetting checks the readable labels of the version list.
func TestDescribeRevisionSetting(t *testing.T) {
	tests := []struct{ name, value, wantLabel, wantValue string }{
		{settingStatus, "published", "Status", "Veröffentlicht"},
		{settingStatus, "draft", "Status", "Entwurf"},
		{settingAddress, "/articles/faq", "Adresse", "/articles/faq"},
		{settingPlacement, PlacementInfoMenu, "Verlinkung", "Menü „Infos“"},
	}
	for _, test := range tests {
		label, value := describeRevisionSetting(test.name, test.value)
		if label != test.wantLabel || value != test.wantValue {
			t.Errorf("%s=%s: %q/%q, want %q/%q", test.name, test.value, label, value, test.wantLabel, test.wantValue)
		}
	}
}
