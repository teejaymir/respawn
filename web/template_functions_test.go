// Tests for the functions the templates can call.

package web

import (
	"html/template"
	"testing"
	"time"
)

// TestTemplateFunctionsAreDefinedOnce checks that no layout function silently replaces a general one
// of the same name when both groups are put together.
func TestTemplateFunctionsAreDefinedOnce(t *testing.T) {
	options := Options{Location: time.UTC}
	layoutFunctions := newLayoutFunctions(options)
	for name := range newGeneralFunctions(options) {
		if _, exists := layoutFunctions[name]; exists {
			t.Errorf("template function %q is defined twice", name)
		}
	}
}

// TestSplitTitle checks where the title of the banner placeholder changes its colour.
func TestSplitTitle(t *testing.T) {
	for title, expected := range map[string]TitleParts{
		"Respawn":     {Main: "Respawn"},
		"LAN-Party":   {Main: "LAN", Rest: "-Party"},
		"LAN-Party-1": {Main: "LAN", Rest: "-Party-1"},
		"-Party":      {Main: "-Party"},
	} {
		if parts := splitTitle(title); parts != expected {
			t.Errorf("splitTitle(%q) = %+v, want %+v", title, parts, expected)
		}
	}
}

// TestEmailFunction checks that an address gets a break point before the @ and stays escaped.
func TestEmailFunction(t *testing.T) {
	formatEmail := newTemplateFunctions(Options{Location: time.UTC})["email"].(func(string) template.HTML)
	for address, expected := range map[string]template.HTML{
		"admin@respawn.test": "admin<wbr>@respawn.test",
		"<b>@<i>":            "&lt;b&gt;<wbr>@&lt;i&gt;",
		"<b>":                "&lt;b&gt;",
	} {
		if formatted := formatEmail(address); formatted != expected {
			t.Errorf("email(%q) = %q, want %q", address, formatted, expected)
		}
	}
}
