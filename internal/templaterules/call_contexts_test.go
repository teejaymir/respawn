package templaterules

import (
	"html/template"
	"strings"
	"testing"
)

// parseEscaped parses the source into a set and escapes the given entry blocks, the way the
// renderers do before CheckCallContexts.
func parseEscaped(t *testing.T, source string, entryBlocks ...string) *template.Template {
	t.Helper()
	set, err := template.New("set").Parse(source)
	if err != nil {
		t.Fatalf("parsing %q: %v", source, err)
	}
	for _, block := range entryBlocks {
		if err := EscapeBlock(set, block); err != nil {
			t.Fatalf("escaping %q: %v", block, err)
		}
	}
	return set
}

// TestCheckCallContexts: a block called outside the text of a page must not contain what ends
// that place, whatever the context, however deep it is called and whichever branch it sits in.
func TestCheckCallContexts(t *testing.T) {
	testCases := map[string]struct {
		source      string
		themeBlocks map[string]bool
		wantError   string // empty = accepted
	}{
		"double quoted value left": {
			source:    `{{define "caller"}}<div class="{{template "helper"}}">x</div>{{end}}{{define "helper"}}a" title="b{{end}}`,
			wantError: `"helper"`,
		},
		"single quoted value left": {
			source:    `{{define "caller"}}<div class='{{template "helper"}}'>x</div>{{end}}{{define "helper"}}a' title='b{{end}}`,
			wantError: `"helper"`,
		},
		"unquoted value left by white space": {
			source:    `{{define "caller"}}<div title=x{{template "helper"}}>x</div>{{end}}{{define "helper"}}a title=b{{end}}`,
			wantError: `"helper"`,
		},
		"unquoted value left by tag end": {
			source:    `{{define "caller"}}<div title=x{{template "helper"}}>x</div>{{end}}{{define "helper"}}a>b{{end}}`,
			wantError: `"helper"`,
		},
		"style element left": {
			source:    `{{define "caller"}}<style>a { {{template "helper"}} }</style>{{end}}{{define "helper"}}}</style><p>{{end}}`,
			wantError: `"helper"`,
		},
		"comment left": {
			source:    `{{define "caller"}}<!-- {{template "helper"}} -->{{end}}{{define "helper"}}--><p>{{end}}`,
			wantError: `"helper"`,
		},
		"through a nested call": {
			source: `{{define "caller"}}<div class="{{template "helper"}}">x</div>{{end}}` +
				`{{define "helper"}}a {{template "inner"}}{{end}}{{define "inner"}}" title="b{{end}}`,
			wantError: `"inner"`,
		},
		"in a branch": {
			source: `{{define "caller"}}<div class="{{template "helper" .}}">x</div>{{end}}` +
				`{{define "helper"}}a{{if .}}" title="b{{end}}{{end}}`,
			wantError: `"helper"`,
		},
		"harmless value": {
			source: `{{define "caller"}}<div class="{{template "helper"}}">x</div>{{end}}{{define "helper"}}card card--wide{{end}}`,
		},
		"quote allowed in an unquoted value of another kind": {
			source: `{{define "caller"}}<div class='{{template "helper"}}'>x</div>{{end}}{{define "helper"}}say "hi"{{end}}`,
		},
		"call in the text of the page": {
			source: `{{define "caller"}}<div>{{template "helper"}}</div>{{end}}{{define "helper"}}a" title="b <b>{{end}}`,
		},
	}
	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			set := parseEscaped(t, testCase.source, "caller")
			err := CheckCallContexts(set, nil)
			if testCase.wantError == "" {
				if err != nil {
					t.Fatalf("expected the set to be accepted, got %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), testCase.wantError) {
				t.Fatalf("expected an error naming %s, got %v", testCase.wantError, err)
			}
		})
	}
}

// TestCheckCallContextsOnlyThemeBlocks: with a list of theme blocks, a call between two built-in
// blocks is trusted, a call where the caller or the called block is a theme block is not, and
// whatever a checked call reaches is checked whoever wrote it.
func TestCheckCallContextsOnlyThemeBlocks(t *testing.T) {
	source := `{{define "caller"}}<div class="{{template "helper"}}">x</div>{{end}}{{define "helper"}}a" title="b{{end}}`
	set := parseEscaped(t, source, "caller")

	if err := CheckCallContexts(set, map[string]bool{}); err != nil {
		t.Errorf("built-in text calling built-in text is trusted, got %v", err)
	}
	if err := CheckCallContexts(set, map[string]bool{"helper": true}); err == nil {
		t.Error("a theme block called inside an attribute must be checked")
	}
	if err := CheckCallContexts(set, map[string]bool{"caller": true}); err == nil {
		t.Error("a theme block calling inside an attribute must be checked")
	}

	nested := `{{define "caller"}}<div class="{{template "helper"}}">x</div>{{end}}` +
		`{{define "helper"}}a {{template "inner"}}{{end}}{{define "inner"}}" title="b{{end}}`
	nestedSet := parseEscaped(t, nested, "caller")
	if err := CheckCallContexts(nestedSet, map[string]bool{"helper": true}); err == nil {
		t.Error("what a checked call reaches must be checked, theme block or not")
	}

	// Built-in text calling a theme block calls it where the built-in text is called, so a
	// built-in block between the attribute and the theme block does not hide it
	hidden := `{{define "caller"}}<div class="{{template "middle"}}">x</div>{{end}}` +
		`{{define "middle"}}<b>{{template "themed"}}</b>{{end}}{{define "themed"}}a" title="b{{end}}`
	hiddenSet := parseEscaped(t, hidden, "caller", "middle")
	if err := CheckCallContexts(hiddenSet, map[string]bool{"themed": true}); err == nil {
		t.Error("a theme block reached through a built-in block must be checked")
	}
	if err := CheckCallContexts(hiddenSet, map[string]bool{}); err != nil {
		t.Errorf("without a theme block nothing is checked, got %v", err)
	}
}
