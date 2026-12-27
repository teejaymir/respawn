package web

import (
	"slices"
	"sort"
	"strings"
	"testing"
	"testing/fstest"
	"text/template/parse"

	"respawn/internal/templaterules"
)

// leakingPayload returns a block text that ends the place described by escapingContext (the part
// of the called block's name after "$") and goes on inside a place of the same kind, so that
// html/template accepts it and only the check of the call contexts can refuse it. It is empty for
// a context this test knows no payload for.
func leakingPayload(escapingContext string) string {
	switch {
	case strings.Contains(escapingContext, "stateAttr_delimDoubleQuote"):
		return `x" y="z`
	case strings.Contains(escapingContext, "stateAttr_delimSingleQuote"):
		return `x' y='z`
	case strings.Contains(escapingContext, "stateAttr_delimSpaceOrTagEnd"):
		return `x y=z`
	}
	return ""
}

// builtInCallSite is a place in the built-in templates where one block calls another outside the
// text of a page, e.g. title="{{template "seat_map_title" .}}".
type builtInCallSite struct {
	caller          string
	callee          string
	escapingContext string // what html/template appended to the name after "$"
}

// TestTemplateOverridesCoverEveryBuiltInCallSite makes sure no built-in call of a block inside an
// attribute value (or <style>, <title>, a comment) can be used to leave that place (#135): it
// escapes the built-in sets the way the loader does, collects every such call, and for every
// block that is called there and that a theme may replace, loads a theme replacing it with a
// block that ends every place – which must be rejected. A call site added to the built-in
// templates later is covered by this test without a change.
func TestTemplateOverridesCoverEveryBuiltInCallSite(t *testing.T) {
	renderer := newTestRenderer(t, nil, false)
	catalog := renderer.overrides.catalog

	// 1. Escape the built-in sets and find the calls with a context
	builtIn := renderer.builtIn
	if err := escapeRoots(renderRoots(builtIn, catalog)); err != nil {
		t.Fatalf("escaping the built-in templates: %v", err)
	}
	callSites := map[builtInCallSite]bool{}
	for _, set := range builtIn.all() {
		for _, caller := range set.Templates() {
			if caller.Tree == nil || strings.Contains(caller.Name(), "$") {
				continue
			}
			templaterules.WalkTree(caller.Tree.Root, func(node parse.Node) {
				if call, isCall := node.(*parse.TemplateNode); isCall {
					if callee, escapingContext, isOutsideText := strings.Cut(call.Name, "$"); isOutsideText {
						callSites[builtInCallSite{caller.Name(), callee, escapingContext}] = true
					}
				}
			})
		}
	}
	if len(callSites) == 0 {
		t.Fatal("no built-in call site with a context found: the test finds nothing to cover")
	}

	// 2. The blocks called there, split into those a theme may replace and the others
	calledBlocks := map[string][]builtInCallSite{}
	for callSite := range callSites {
		calledBlocks[callSite.callee] = append(calledBlocks[callSite.callee], callSite)
	}
	var overridable, skipped []string
	for callee := range calledBlocks {
		switch {
		case slices.Contains(protectedBlocks, callee) || catalog.lockedBlocks[callee]:
			skipped = append(skipped, callee)
		case catalog.layoutBlocks[callee] || catalog.publicBlocks[callee]:
			overridable = append(overridable, callee)
		default:
			t.Errorf("the block %q is called inside an attribute but is not a known built-in block", callee)
		}
	}
	sort.Strings(overridable)
	sort.Strings(skipped)

	// 3. A theme replacing each of them with a block that leaves the place must be rejected
	rejectedCount := 0
	for _, callee := range overridable {
		file := "partials/theme.html"
		if catalog.layoutBlocks[callee] {
			file = "layouts/theme.html"
		}
		for _, callSite := range calledBlocks[callee] {
			payload := leakingPayload(callSite.escapingContext)
			if payload == "" {
				t.Errorf("no payload for the context %q of %v: add one to leakingPayload", callSite.escapingContext, callSite)
				continue
			}
			status := renderer.SetTemplateOverrides(fstest.MapFS{file: {Data: []byte(`{{define "` + callee + `"}}` + payload + `{{end}}`)}})
			if status.IsLoaded || !strings.Contains(status.LoadError, `"`+callee+`"`) || !strings.Contains(status.LoadError, "must not contain") {
				t.Errorf("a theme replacing %q (called at %v) with %q: status %+v, want it rejected, the block named and the reason given",
					callee, callSite, payload, status)
			}
			rejectedCount++
		}
	}
	t.Logf("%d call sites inside attribute values or similar places, %d blocks %v, %d replacements rejected",
		len(callSites), len(overridable), overridable, rejectedCount)
	t.Logf("skipped, because a theme cannot replace them (locked or protected): %v", skipped)
}
