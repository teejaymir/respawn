// Unit tests for the pure logic of the gallery: album input, alternative
// texts and the filter of the public overview. The order logic (Reorder, Move,
// AddItems, RemoveItem) runs in SQL and belongs to test/e2e/gallery_test.go.

package gallery

import (
	"strings"
	"testing"
)

// TestAlbumInputNormalize checks that surrounding spaces disappear, so that a
// title made of spaces only counts as missing.
func TestAlbumInputNormalize(t *testing.T) {
	input := AlbumInput{Title: "  Sommer-LAN  ", Description: "\n Fotos \t", EventDate: " 2026-07-04 "}
	input.Normalize()
	if input.Title != "Sommer-LAN" || input.Description != "Fotos" || input.EventDate != "2026-07-04" {
		t.Errorf("Normalize() = %+v", input)
	}

	blankTitle := AlbumInput{Title: "   "}
	blankTitle.Normalize()
	if fieldErrors := blankTitle.Validate(); fieldErrors["title"] == "" {
		t.Error("a title of spaces only should be rejected after Normalize")
	}
}

// TestAlbumInputValidate checks the limits of title and description and the
// date format of <input type="date">.
func TestAlbumInputValidate(t *testing.T) {
	cases := []struct {
		name         string
		input        AlbumInput
		invalidField string // empty = valid
	}{
		{"valid without date", AlbumInput{Title: "Sommer-LAN"}, ""},
		{"valid with date", AlbumInput{Title: "Sommer-LAN", EventDate: "2026-07-04"}, ""},
		{"title at the limit (characters)", AlbumInput{Title: strings.Repeat("ü", maxTitleLength)}, ""},
		{"title too long", AlbumInput{Title: strings.Repeat("x", maxTitleLength+1)}, "title"},
		{"title missing", AlbumInput{}, "title"},
		{"description at the limit", AlbumInput{Title: "A", Description: strings.Repeat("ä", maxDescriptionLength)}, ""},
		{"description too long", AlbumInput{Title: "A", Description: strings.Repeat("x", maxDescriptionLength+1)}, "description"},
		{"day does not exist", AlbumInput{Title: "A", EventDate: "2026-02-30"}, "event_date"},
		{"German date format", AlbumInput{Title: "A", EventDate: "13.11.2026"}, "event_date"},
		{"no date at all", AlbumInput{Title: "A", EventDate: "bald"}, "event_date"},
	}
	for _, testCase := range cases {
		fieldErrors := testCase.input.Validate()
		if testCase.invalidField == "" {
			if len(fieldErrors) != 0 {
				t.Errorf("%s: unexpected errors %v", testCase.name, fieldErrors)
			}
			continue
		}
		if fieldErrors[testCase.invalidField] == "" || len(fieldErrors) != 1 {
			t.Errorf("%s: want exactly an error for %q, got %v", testCase.name, testCase.invalidField, fieldErrors)
		}
	}
}

// TestParseEventDate checks that an empty field means "no date" and a valid one
// becomes the day at midnight UTC.
func TestParseEventDate(t *testing.T) {
	eventDate, err := AlbumInput{}.parseEventDate()
	if eventDate != nil || err != nil {
		t.Errorf("empty date: got %v, %v; want nil, nil", eventDate, err)
	}
	eventDate, err = AlbumInput{EventDate: "2026-11-13"}.parseEventDate()
	if err != nil || eventDate == nil || eventDate.Format("2006-01-02 15:04") != "2026-11-13 00:00" {
		t.Errorf("valid date: got %v, %v", eventDate, err)
	}
}

// TestItemAltText checks that the caption wins over the text from the file name.
func TestItemAltText(t *testing.T) {
	withCaption := Item{Filename: "sieger_2025-final.jpg", Caption: "Siegerehrung"}
	if got := withCaption.AltText(); got != "Siegerehrung" {
		t.Errorf("with caption: AltText() = %q", got)
	}
	withoutCaption := Item{Filename: "sieger_2025-final.jpg"}
	if got := withoutCaption.AltText(); got != "sieger 2025 final" {
		t.Errorf("without caption: AltText() = %q", got)
	}
}
