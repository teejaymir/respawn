package theme

import (
	"strings"
	"testing"

	"respawn/web"
)

// TestBuiltInBackgroundMatchesTokensCSS keeps the colours of the browser's surfaces in step with the
// page backgrounds of web/static/css/tokens.css: each constant stands in the rule of its mode.
func TestBuiltInBackgroundMatchesTokensCSS(t *testing.T) {
	content, err := web.StaticFileContent("css/tokens.css")
	if err != nil {
		t.Fatalf("reading tokens.css: %v", err)
	}
	css := cssCommentPattern.ReplaceAllString(string(content), "")
	backgrounds := map[string]string{
		`color-scheme: light;`: BuiltInLightBackgroundColor,
		`color-scheme: dark;`:  BuiltInDarkBackgroundColor,
	}
	for colorScheme, backgroundColor := range backgrounds {
		_, rule, found := strings.Cut(css, colorScheme)
		rule, _, _ = strings.Cut(rule, "}")
		if declaration := "--color-background: " + backgroundColor + ";"; !found || !strings.Contains(rule, declaration) {
			t.Errorf("the rule with %q in tokens.css lacks %q", colorScheme, declaration)
		}
	}
}
