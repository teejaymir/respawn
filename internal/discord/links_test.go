package discord

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"respawn/internal/database"
)

// TestStateCookie checks that a state only matches its own cookie and account.
func TestStateCookie(t *testing.T) {
	cookieValue, state, err := newStateCookieValue(42)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(cookieValue, "42.") || len(state) != 43 { // 32 bytes in base64url without padding
		t.Fatalf("cookie %q, state %q", cookieValue, state)
	}
	_, otherState, _ := newStateCookieValue(42)
	if state == otherState {
		t.Error("two states are equal")
	}
	cases := []struct {
		name        string
		cookieValue string
		userID      int64
		state       string
		isValid     bool
	}{
		{"matching", cookieValue, 42, state, true},
		{"other account", cookieValue, 43, state, false},
		{"wrong state", cookieValue, 42, otherState, false},
		{"empty state", "42.", 42, "", false},
		{"no cookie", "", 42, state, false},
		{"cookie without separator", "42" + state, 42, state, false},
		{"user id prefix only", "4." + state, 42, state, false},
	}
	for _, testCase := range cases {
		if got := isValidState(testCase.cookieValue, testCase.userID, testCase.state); got != testCase.isValid {
			t.Errorf("%s: isValidState = %v", testCase.name, got)
		}
	}
}

// TestLinkNames checks the shortening of names from Discord and ShownName.
func TestLinkNames(t *testing.T) {
	username, displayName := linkNames(User{Username: strings.Repeat("ä", 70), GlobalName: "Anna"})
	if len([]rune(username)) != maxLinkNameLength || displayName != "Anna" {
		t.Errorf("linkNames = %q, %q", username, displayName)
	}
	if got := (Link{Username: "anna", DisplayName: "Anna"}).ShownName(); got != "Anna" {
		t.Errorf("ShownName with display name = %q", got)
	}
	if got := (Link{Username: "anna"}).ShownName(); got != "anna" {
		t.Errorf("ShownName without display name = %q", got)
	}
}

// TestErrNotLinked checks that a missing link and Discord's 404 are never taken for each other: only
// the first may become a "not found" of Respawn (web.TranslateStoreError).
func TestErrNotLinked(t *testing.T) {
	discordNotFound := newAPIError(http.StatusNotFound, []byte(`{"code": 10007, "message": "Unknown Member"}`))
	if !errors.Is(ErrNotLinked, database.ErrNotFound) || errors.Is(ErrNotLinked, ErrNotFound) {
		t.Error("ErrNotLinked must be a database.ErrNotFound and no ErrNotFound of Discord")
	}
	if !errors.Is(discordNotFound, ErrNotFound) || errors.Is(discordNotFound, database.ErrNotFound) || errors.Is(discordNotFound, ErrNotLinked) {
		t.Error("a 404 of Discord must be ErrNotFound only")
	}
	var service *Service
	if _, err := service.GetLink(context.Background(), 1); !errors.Is(err, ErrNotLinked) {
		t.Errorf("GetLink of a nil service: %v, want ErrNotLinked", err)
	}
}
