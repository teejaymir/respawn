// Tests for the manifest, the icons and the paths of the installed app. The routes that need the
// database (title, favicon, theme) are covered by the integration tests in test/e2e/app_test.go.

package webapp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"respawn/internal/media"
)

// TestBuildManifest checks the fields a browser needs to offer the installation.
func TestBuildManifest(t *testing.T) {
	built := buildManifest("Respawn LAN", "#101010")
	body, err := json.Marshal(built)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatal(err)
	}
	wantStrings := map[string]string{
		"id": "/", "name": "Respawn LAN", "short_name": "Respawn LAN", "lang": "de", "start_url": "/dashboard",
		"scope": "/", "display": "standalone", "background_color": "#101010", "theme_color": "#101010",
	}
	for field, want := range wantStrings {
		if got := decoded[field]; got != want {
			t.Errorf("%s = %v, want %q", field, got, want)
		}
	}

	// The two sizes browsers want, both PNG, none "maskable"
	icons, _ := decoded["icons"].([]any)
	if len(icons) != 2 {
		t.Fatalf("%d icons, want 2", len(icons))
	}
	for index, wantSize := range []string{"192x192", "512x512"} {
		icon := icons[index].(map[string]any)
		if icon["sizes"] != wantSize || icon["type"] != "image/png" || !strings.HasPrefix(icon["src"].(string), "/app-icon/") {
			t.Errorf("icon %d = %v", index, icon)
		}
		if _, hasPurpose := icon["purpose"]; hasPurpose {
			t.Errorf("icon %d has a purpose; the favicon has no safety margin for maskable icons", index)
		}
	}
}

// TestBuildManifestShortensLongTitles checks the short name for the home screen: cut by
// characters, so umlauts are not split.
func TestBuildManifestShortensLongTitles(t *testing.T) {
	built := buildManifest("Große Lanparty der Überflieger", "#000000")
	if built.Name != "Große Lanparty der Überflieger" {
		t.Errorf("name = %q, want the whole title", built.Name)
	}
	if built.ShortName != "Große Lanpar" {
		t.Errorf("short name = %q, want %q", built.ShortName, "Große Lanpar")
	}
}

// TestIsAssetPath checks which paths skip the session lookup and the request log.
func TestIsAssetPath(t *testing.T) {
	for requestPath, want := range map[string]bool{
		"/sw.js":                 true,
		"/manifest.webmanifest":  true,
		"/app-icon/192":          true,
		"/app-icon/":             false, // nothing behind the prefix
		"/offline":               false, // a page, rendered with the menu of the viewer
		"/dashboard":             false,
		"/sw.js.map":             false,
		"/manifest.webmanifest/": false,
		"/":                      false,
	} {
		if got := IsAssetPath(requestPath); got != want {
			t.Errorf("IsAssetPath(%q) = %v, want %v", requestPath, got, want)
		}
	}
}

// TestShowIconRejectsUnknownSizes checks that only the sizes in iconSizes are answered; the check
// comes before anything is loaded, so a handler without settings is enough.
func TestShowIconRejectsUnknownSizes(t *testing.T) {
	handler := &Handler{log: slog.New(slog.DiscardHandler)}
	for _, size := range []string{"100", "0", "-192", "abc", "193", "1024", "192.0", ""} {
		request := httptest.NewRequest(http.MethodGet, "/app-icon/"+size, nil)
		request.SetPathValue("size", size)
		response := httptest.NewRecorder()
		handler.showIcon(response, request)
		if response.Code != http.StatusNotFound {
			t.Errorf("size %q: status %d, want 404", size, response.Code)
		}
	}
}

// TestRenderDefaultIcon checks the icon used without a favicon in every size the route answers.
func TestRenderDefaultIcon(t *testing.T) {
	handler := &Handler{log: slog.New(slog.DiscardHandler)}
	entityTags := map[string]bool{}
	for _, size := range iconSizes {
		icon, _, err := handler.renderIcon(t.Context(), "", size)
		if err != nil {
			t.Fatalf("size %d: %v", size, err)
		}
		decoded, err := png.Decode(bytes.NewReader(icon.png))
		if err != nil {
			t.Fatalf("size %d: %v", size, err)
		}
		if bounds := decoded.Bounds(); bounds.Dx() != size || bounds.Dy() != size {
			t.Errorf("size %d: image is %v", size, bounds)
		}
		if !strings.HasPrefix(icon.entityTag, `"`) || !strings.HasSuffix(icon.entityTag, `"`) {
			t.Errorf("size %d: ETag %q is not quoted", size, icon.entityTag)
		}
		entityTags[icon.entityTag] = true
	}
	if len(entityTags) != len(iconSizes) {
		t.Error("different sizes share an ETag")
	}
}

// TestIconCacheHoldsOneFavicon checks that the cache answers for the favicon it was filled with and
// forgets everything when another one comes.
func TestIconCacheHoldsOneFavicon(t *testing.T) {
	var cache iconCache
	if _, isCached := cache.get("", 192); isCached {
		t.Fatal("an empty cache answered")
	}
	cache.put("", 192, renderedIcon{entityTag: `"default-192"`})
	cache.put("", 512, renderedIcon{entityTag: `"default-512"`})
	if icon, isCached := cache.get("", 512); !isCached || icon.entityTag != `"default-512"` {
		t.Errorf("default 512: %v %v", icon, isCached)
	}
	if _, isCached := cache.get("0f0f0f0f-0000-4000-8000-000000000001", 192); isCached {
		t.Error("another favicon found an icon of the default")
	}

	cache.put("0f0f0f0f-0000-4000-8000-000000000001", 192, renderedIcon{entityTag: `"own-192"`})
	if _, isCached := cache.get("", 192); isCached {
		t.Error("the default icon survived a new favicon")
	}
	if _, isCached := cache.get("0f0f0f0f-0000-4000-8000-000000000001", 512); isCached {
		t.Error("a size that was never rendered for the new favicon was found")
	}
}

// TestLoadIconAfterFailure checks which failures keep the default icon in the cache: a lost favicon does, a
// database that did not answer or a phone that stopped waiting does not.
func TestLoadIconAfterFailure(t *testing.T) {
	const mediaID = "0f0f0f0f-0000-4000-8000-000000000001"
	ownIcon := []byte("own icon")
	for _, test := range []struct {
		name          string
		failure       error
		wantsOwnAfter bool
	}{
		{"image deleted", media.ErrNotFound, false},
		{"file lost", fmt.Errorf("open: %w", fs.ErrNotExist), false},
		{"database down", errors.New("connection refused"), true},
	} {
		t.Run(test.name, func(t *testing.T) {
			failure := test.failure
			handler := &Handler{log: slog.New(slog.DiscardHandler), squarePNG: func(context.Context, string, int) ([]byte, error) {
				return ownIcon, failure
			}}
			if icon, err := handler.loadIcon(t.Context(), mediaID, 192); err != nil || bytes.Equal(icon.png, ownIcon) {
				t.Errorf("during the failure: own icon = %v, err = %v, want the default icon", bytes.Equal(icon.png, ownIcon), err)
			}
			failure = nil
			if icon, err := handler.loadIcon(t.Context(), mediaID, 192); err != nil || bytes.Equal(icon.png, ownIcon) != test.wantsOwnAfter {
				t.Errorf("after the failure: own icon = %v, err = %v, want %v", bytes.Equal(icon.png, ownIcon), err, test.wantsOwnAfter)
			}
		})
	}

	// The request is over, the rendering goes on
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	handler := &Handler{log: slog.New(slog.DiscardHandler), squarePNG: func(ctx context.Context, _ string, _ int) ([]byte, error) {
		return ownIcon, ctx.Err()
	}}
	if icon, err := handler.loadIcon(cancelled, mediaID, 192); err != nil || !bytes.Equal(icon.png, ownIcon) {
		t.Errorf("cancelled request: own icon = %v, err = %v", bytes.Equal(icon.png, ownIcon), err)
	}
}
