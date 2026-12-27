package discord

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"respawn/internal/discord/discordtest"
)

// TestServerCardHandler checks the image routes: only the images of the shown card with their
// current hash, 404 for everything else, and the headers that let browsers keep them.
func TestServerCardHandler(t *testing.T) {
	fake := newTestFake(t)
	fake.UpdateGuild(testGuildID, func(guild *discordtest.Guild) {
		guild.IconHash, guild.VanityURLCode = testIconHash, testVanityCode // no banner
	})
	service := newCardService(t, fake)
	service.RefreshServerCard(context.Background())
	mux := http.NewServeMux()
	NewServerCardHandler(service).Register(mux)

	get := func(path string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		return recorder
	}

	icon := get("/discord/server-icon/" + testIconHash)
	if icon.Code != http.StatusOK || icon.Header().Get("Content-Type") != "image/png" ||
		!strings.Contains(icon.Header().Get("Cache-Control"), "immutable") || !slices.Equal(icon.Body.Bytes(), discordtest.IconPNG()) {
		t.Errorf("icon: status %d, type %q, cache %q, %d bytes", icon.Code, icon.Header().Get("Content-Type"),
			icon.Header().Get("Cache-Control"), icon.Body.Len())
	}
	for _, path := range []string{
		"/discord/server-icon/" + testOtherIconHash, // a hash that is not the current one
		"/discord/server-icon/..%2f..%2fetc%2fpasswd",
		"/discord/server-banner/" + testBannerHash, // the server has no banner
	} {
		if got := get(path).Code; got != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, got)
		}
	}

	// Switched off: even the current icon is gone
	service.settings.IsServerCardEnabled = false
	if got := get("/discord/server-icon/" + testIconHash).Code; got != http.StatusNotFound {
		t.Errorf("icon of a card that is off = %d, want 404", got)
	}
}
