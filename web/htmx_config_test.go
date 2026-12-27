package web

import (
	"encoding/json"
	"regexp"
	"testing"

	"respawn/web/templates"
)

// htmxConfigPattern finds the configuration of htmx in the head of the base layout.
var htmxConfigPattern = regexp.MustCompile(`<meta name="htmx-config" content='([^']*)'>`)

// TestHTMXConfig checks the settings of htmx that protect something: without them htmx would use its
// defaults, and nothing on the page would show the difference.
func TestHTMXConfig(t *testing.T) {
	layout, err := templates.Files.ReadFile("layouts/base.html")
	if err != nil {
		t.Fatal(err)
	}
	configTags := htmxConfigPattern.FindAllSubmatch(layout, -1)
	if len(configTags) != 1 {
		t.Fatalf("found %d htmx-config tags in base.html, want exactly 1", len(configTags))
	}
	var settings map[string]any
	if err := json.Unmarshal(configTags[0][1], &settings); err != nil {
		t.Fatalf("htmx-config is no JSON (htmx would then ignore all of it): %v", err)
	}
	for name, want := range map[string]any{
		// No copy of a page in the sessionStorage: after logging out "back" would show it again
		"historyCacheSize": 0.0,
		// The Content-Security-Policy forbids both
		"allowEval":              false,
		"includeIndicatorStyles": false,
	} {
		if got, isSet := settings[name]; !isSet || got != want {
			t.Errorf("htmx-config: %s = %v (set: %v), want %v", name, got, isSet, want)
		}
	}
}
