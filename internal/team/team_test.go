package team

import (
	"slices"
	"strings"
	"testing"
)

func TestInitials(t *testing.T) {
	tests := map[string]string{
		"Max Mustermann":       "MM",
		"Teeja":                "T",
		"anna-lena von Berg":   "AV",
		"  Jörg   Übel  extra": "JÜ",
		"!!!":                  "?",
		"":                     "?",
	}
	for nickname, want := range tests {
		if got := (Member{Nickname: nickname}).Initials(); got != want {
			t.Errorf("Initials(%q) = %q, want %q", nickname, got, want)
		}
	}
}

func TestNormalizeMotto(t *testing.T) {
	motto, err := NormalizeMotto("  Netzwerk   &  Strom ")
	if err != nil || motto != "Netzwerk & Strom" {
		t.Errorf("cleaned: %q, %v", motto, err)
	}
	if _, err := NormalizeMotto(strings.Repeat("ä", 120)); err != nil {
		t.Errorf("120 characters (umlauts count as one) should pass: %v", err)
	}
	if _, err := NormalizeMotto(strings.Repeat("x", 121)); err == nil {
		t.Error("121 characters should be rejected")
	}
}

func TestPhotoURL(t *testing.T) {
	if (Member{}).PhotoURL() != "" {
		t.Error("without photo the address should be empty")
	}
	member := Member{PhotoMediaID: "0b0e1d3c-0000-4000-8000-000000000000"}
	if got := member.PhotoURL(); got != "/media/"+member.PhotoMediaID+"/thumbnail" {
		t.Errorf("thumbnail expected, got %q", got)
	}
}

func TestGroupPhoto(t *testing.T) {
	if (GroupPhoto{}).URL() != "" {
		t.Error("without team photo the address should be empty")
	}
	groupPhoto := GroupPhoto{MediaID: "0b0e1d3c-0000-4000-8000-000000000000"}
	if got := groupPhoto.URL(); got != "/media/"+groupPhoto.MediaID {
		t.Errorf("web view expected, got %q", got)
	}
	if caption, err := NormalizeCaption("  Respawn   2025 "); err != nil || caption != "Respawn 2025" {
		t.Errorf("caption cleaned: %q, %v", caption, err)
	}
	if _, err := NormalizeCaption(strings.Repeat("x", 121)); err == nil {
		t.Error("121 characters should be rejected")
	}
}

// TestOrderMembers checks what happens to a requested order that does not match the team.
func TestOrderMembers(t *testing.T) {
	current := []int64{1, 2, 3}
	for _, test := range []struct {
		name            string
		requested, want []int64
	}{
		{"all", []int64{3, 1, 2}, []int64{3, 1, 2}},
		{"nothing requested", nil, []int64{1, 2, 3}},
		{"somebody not named follows", []int64{3}, []int64{3, 1, 2}},
		{"strangers and duplicates do not count", []int64{9, 2, 2, 9, 1}, []int64{2, 1, 3}},
	} {
		if got := orderMembers(current, test.requested); !slices.Equal(got, test.want) {
			t.Errorf("%s: %v, want %v", test.name, got, test.want)
		}
	}
}
