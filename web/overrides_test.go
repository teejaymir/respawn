package web

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"respawn/internal/auth"
)

// themedBase is a layout of a theme: it calls the protected blocks as required and the built-in
// user menu (with the logout form a theme may not write itself).
const themedBase = `{{define "base"}}{{template "html_start" .}}<head>{{template "head_assets" .}}</head><body>{{template "impersonation_bar" .}}` +
	`THEMED {{range .MainMenu}}[{{.Label}}]{{end}}{{range .AreaMenu}}[{{.Label}}]{{end}} {{dump .Title}}` +
	`{{template "user_menu" .}}{{template "site_main" .}}</body></html>{{end}}`

// newTestRenderer builds a renderer with the given theme files.
func newTestRenderer(t testing.TB, overrides fstest.MapFS, isDataDumpEnabled bool) *Renderer {
	t.Helper()
	menus := Menus{
		Main:  []MenuEntry{{Name: "news", Label: "News", URL: "/news"}},
		Areas: []MenuEntry{{Name: "admin", Label: "Admin", URL: "/admin", RequiresAll: []auth.Permission{"admin.access"}}},
	}
	options := Options{Location: time.UTC, Menus: menus, IsDataDumpEnabled: isDataDumpEnabled}
	if overrides != nil {
		options.TemplateOverrides = overrides
	}
	renderer, err := NewRenderer(slog.New(slog.NewTextHandler(io.Discard, nil)), options)
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	return renderer
}

// renderErrorPage renders the page "error" and the fragment "pagination" and returns both bodies.
func renderErrorPage(renderer *Renderer) string {
	recorder := httptest.NewRecorder()
	renderer.Page(recorder, httptest.NewRequest(http.MethodGet, "/", nil), http.StatusOK, "error",
		PageData{Title: "Hello", Data: ErrorData{Status: 404, Message: "Gone"}})
	partialRecorder := httptest.NewRecorder()
	renderer.Partial(partialRecorder, http.StatusOK, "pagination", Pagination{Page: 1, Pages: 2})
	return recorder.Body.String() + "|" + partialRecorder.Body.String()
}

// TestTemplateOverrides checks that a theme's files replace blocks in pages and fragments,
// that dump only works when enabled, that the menus reach the templates already filtered,
// and that a page file replaces only its own page.
func TestTemplateOverrides(t *testing.T) {
	overrides := fstest.MapFS{
		"layouts/theme.html":  {Data: []byte(themedBase)},
		"partials/theme.html": {Data: []byte(`{{define "pagination"}}THEMED PAGINATION{{end}}`)},
		"pages/error.html":    {Data: []byte(`{{define "content"}}THEMED ERROR {{.Data.Message}}{{end}}`)},
	}
	renderer := newTestRenderer(t, overrides, true)
	got := renderErrorPage(renderer)
	for _, want := range []string{`THEMED [News] &#34;Hello&#34;`, `class="container site-body"`, "THEMED ERROR Gone",
		`href="/static/css/main.css?v=`, `href="/login"`, "|THEMED PAGINATION"} {
		if !strings.Contains(got, want) {
			t.Errorf("with dump: %q missing in %q", want, got)
		}
	}
	status := renderer.TemplateOverrideStatus()
	if !status.IsLoaded || strings.Join(status.OverriddenBlocks, ",") != "base,pagination" || strings.Join(status.OverriddenPages, ",") != "error" {
		t.Errorf("status = %+v", status)
	}
	if got := renderErrorPage(newTestRenderer(t, overrides, false)); !strings.Contains(got, "THEMED [News] ") || strings.Contains(got, "&#34;Hello&#34;") {
		t.Errorf("without dump: got %q", got)
	}

	// Another theme replaces the first completely, none brings the built-in templates back
	status = renderer.SetTemplateOverrides(fstest.MapFS{
		"pages/error.html": {Data: []byte(`{{define "content"}}OTHER ERROR{{end}}`)},
	})
	if got := renderErrorPage(renderer); !status.IsLoaded || !strings.Contains(got, "OTHER ERROR") || strings.Contains(got, "THEMED") {
		t.Errorf("other theme: status %+v, got %q", status, got)
	}
	status = renderer.SetTemplateOverrides(nil)
	if got := renderErrorPage(renderer); status.IsLoaded || status.IsConfigured || len(status.OverriddenPages) != 0 ||
		strings.Contains(got, "THEMED") || strings.Contains(got, "OTHER") {
		t.Errorf("no theme: status %+v, got %q", status, got)
	}
}

// TestTemplateOverridesLockAdminArea checks that admin and management pages get the theme's layout
// but none of its fragments, and that their HTMX fragments come from the built-in templates.
func TestTemplateOverridesLockAdminArea(t *testing.T) {
	renderer := newTestRenderer(t, fstest.MapFS{
		"layouts/theme.html":  {Data: []byte(themedBase)},
		"partials/theme.html": {Data: []byte(`{{define "pagination"}}THEMED PAGINATION{{end}}`)},
	}, false)
	sets := renderer.overrides.activeSets()
	if sets == nil {
		t.Fatalf("theme not loaded: %+v", renderer.TemplateOverrideStatus())
	}
	render := func(set string, name string) string {
		pageSet := sets.pages[set]
		buffer, err := executeToBuffer(pageSet, name, Pagination{Page: 1, Pages: 2})
		if err != nil {
			t.Fatalf("%s/%s: %v", set, name, err)
		}
		return buffer.String()
	}
	if got := render("news_index", "pagination"); got != "THEMED PAGINATION" {
		t.Errorf("public page: pagination = %q, want the theme's", got)
	}
	if got := render("admin_users", "pagination"); strings.Contains(got, "THEMED") {
		t.Errorf("admin page: pagination = %q, want the built-in one", got)
	}
	if sets.pages["admin_users"].Lookup("base").Tree.Root.String() != sets.pages["news_index"].Lookup("base").Tree.Root.String() {
		t.Error("admin page: the theme's layout is missing")
	}
	if !renderer.overrides.isLockedFragment("admin_nav") || !renderer.overrides.isLockedFragment("admin_tournament_match_actions") ||
		renderer.overrides.isLockedFragment("tournament_bracket") || renderer.overrides.isLockedFragment("team_card") {
		t.Error("locked fragments: admin_nav and admin_tournament_match_actions locked, tournament_bracket and team_card public")
	}
}

// TestTemplateOverridesRejected checks that a theme which hides the impersonation bar, touches the
// admin area, writes form markup – also hidden behind actions – or does not parse is not loaded at
// all: the built-in templates stay.
func TestTemplateOverridesRejected(t *testing.T) {
	baseWith := func(calls string) string { return `{{define "base"}}` + calls + `{{end}}` }
	testCases := map[string]fstest.MapFS{
		// Protected blocks and the place of blocks
		"protected block replaced": {"layouts/theme.html": {Data: []byte(`{{define "impersonation_bar"}}{{end}}`)}},
		"head replaced":            {"layouts/theme.html": {Data: []byte(`{{define "head_assets"}}{{end}}`)}},
		"html tag replaced":        {"layouts/theme.html": {Data: []byte(`{{define "html_start"}}<html>{{end}}`)}},
		"base without html_start":  {"layouts/theme.html": {Data: []byte(baseWith(`<html>{{template "head_assets" .}}{{template "impersonation_bar" .}}{{template "site_main" .}}`))}},
		"base without the bar":     {"layouts/theme.html": {Data: []byte(baseWith(`{{template "html_start" .}}{{template "head_assets" .}}{{template "site_main" .}}`))}},
		"base without site_main":   {"layouts/theme.html": {Data: []byte(baseWith(`{{template "html_start" .}}{{template "head_assets" .}}{{template "impersonation_bar" .}}{{template "content" .}}`))}},
		"protected block in page":  {"pages/error.html": {Data: []byte(`{{define "impersonation_bar"}}{{end}}`)}},
		"content in partials":      {"partials/theme.html": {Data: []byte(`{{define "content"}}THEMED{{end}}`)}},
		"layout block in partials": {"partials/theme.html": {Data: []byte(`{{define "site_header"}}THEMED{{end}}`)}},
		"fragment in layouts":      {"layouts/theme.html": {Data: []byte(`{{define "pagination"}}THEMED{{end}}`)}},
		"unknown page":             {"pages/nope.html": {Data: []byte(`{{define "content"}}THEMED{{end}}`)}},
		// Admin and management area
		"admin page":            {"pages/admin_users.html": {Data: []byte(`{{define "content"}}THEMED{{end}}`)}},
		"management page":       {"pages/management_events.html": {Data: []byte(`{{define "content"}}THEMED{{end}}`)}},
		"admin fragment":        {"partials/theme.html": {Data: []byte(`{{define "admin_nav"}}THEMED{{end}}`)}},
		"admin fragment called": {"partials/theme.html": {Data: []byte(`{{define "pagination"}}THEMED{{template "admin_tournament_match_actions" .}}{{end}}`)}},
		"admin page block":      {"partials/theme.html": {Data: []byte(`{{define "admin_user_form"}}THEMED{{end}}`)}},
		"orga actions replaced": {"partials/theme.html": {Data: []byte(`{{define "admin_tournament_match_actions"}}THEMED{{end}}`)}},
		// Form markup
		"form":                       {"partials/theme.html": {Data: []byte(`{{define "pagination"}}THEMED<form method="post"></form>{{end}}`)}},
		"hidden input":               {"partials/theme.html": {Data: []byte(`{{define "role_badge"}}THEMED<input type="hidden" name="role_ids" value="1">{{end}}`)}},
		"button":                     {"partials/theme.html": {Data: []byte(`{{define "pagination"}}THEMED<BUTTON form="delete">OK</BUTTON>{{end}}`)}},
		"hx-post":                    {"partials/theme.html": {Data: []byte(`{{define "pagination"}}<a hx-post="/admin/users/1/roles">THEMED</a>{{end}}`)}},
		"data-hx-delete":             {"partials/theme.html": {Data: []byte(`{{define "pagination"}}<div data-hx-delete="/admin/users/1">THEMED</div>{{end}}`)}},
		"script":                     {"partials/theme.html": {Data: []byte(`{{define "pagination"}}THEMED<script src="/static/js/app.js"></script>{{end}}`)}},
		"tag split by an action":     {"partials/theme.html": {Data: []byte(`{{define "pagination"}}THEMED<inp{{""}}ut type="hidden">{{end}}`)}},
		"tag name from an action":    {"partials/theme.html": {Data: []byte(`{{define "pagination"}}THEMED<{{"input"}} type="hidden" name="role_ids">{{end}}`)}},
		"attribute from an action":   {"partials/theme.html": {Data: []byte(`{{define "pagination"}}<div hx-{{"post"}}="/admin/users/1">THEMED</div>{{end}}`)}},
		"half attribute from action": {"partials/theme.html": {Data: []byte(`{{define "pagination"}}<div {{"hx"}}-post="/admin/users/1">THEMED</div>{{end}}`)}},
		// Switching off app.js while htmx goes on: a policy of the theme's own
		"own content policy":       {"partials/theme.html": {Data: []byte(`{{define "pagination"}}THEMED<meta HTTP-EQUIV="Content-Security-Policy" content="script-src *:*/static/js/htmx.min.js">{{end}}`)}},
		"own policy, split":        {"partials/theme.html": {Data: []byte(`{{define "pagination"}}THEMED<meta http-{{"equiv"}}="Content-Security-Policy" content="script-src x">{{end}}`)}},
		"own policy, entity value": {"partials/theme.html": {Data: []byte(`{{define "pagination"}}THEMED<meta http-equiv="Content-Security&#45;Policy" content="script-src x">{{end}}`)}},
		// htmx hands these down to the forms of the admin area
		"values for other forms":       themedPagination(`<div hx-vals='{"roles":"1"}'>x</div>`),
		"fields of other forms":        themedPagination(`<div data-HX-Params="not roles">x</div>`),
		"word split by a branch":       themedPagination(`<div hx-p{{if .Page}}{{else}}z{{end}}ost="/admin/x">x</div>`),
		"word split by two branches":   themedPagination(`<div h{{if .Page}}{{else}}z{{end}}x-v{{with .Page}}{{else}}z{{end}}als="{}">x</div>`),
		"word split before the equals": themedPagination(`<div hx-vals{{if .Page}} {{else}}z{{end}}="{}">x</div>`),
		"word built by a loop":         themedPagination(`<div {{range $i, $x := .X}}{{if eq $i 0}}hx-{{else if eq $i 1}}po{{else}}st{{end}}{{end}}="/admin/x">x</div>`),
		"word left by a break":         themedPagination(`<div {{range .X}}hx-{{if .Y}}{{break}}{{end}}zz{{end}}post="/admin/x">x</div>`),
		"htmx in the layout":           themedLayout(`<div hx-get="/admin/users/2" hx-trigger="load" hx-select=".option-grid" hx-target=".option-grid"></div>`),
		"htmx switched off":            themedLayout(`<div hx-disable>x</div>`),
		"tag left open by a block": {"layouts/theme.html": {Data: []byte(strings.Replace(themedBase, `{{template "site_main" .}}`, `{{template "theme_open"}}ost="/admin/x" title="load"></div>{{template "site_main" .}}`, 1) +
			`{{define "theme_open"}}<div hx-p{{end}}`)}},
		"tag left open in a page": {"pages/article_index.html": {Data: []byte(`{{define "content"}}THEMED{{template "theme_open"}}ost="/admin/x"></div>{{end}}{{define "theme_open"}}<div hx-p{{end}}`)}},
		"tag left open around a block named block": {"layouts/theme.html": {Data: []byte(strings.Replace(themedBase, `{{template "site_main" .}}`, `{{template "theme_open"}}">x</a>{{template "theme_open"}}" h{{"x"}}-p{{"o"}}st="/admin/x">x</a>{{template "site_main" .}}`, 1) +
			`{{define "theme_open"}}<a title="x>{{template "block"}}{{end}}{{define "block"}}x{{end}}`)}},
		"loops without end":      themedPagination(strings.Repeat(`{{range .X}}`, 30) + "x" + strings.Repeat(`{{end}}`, 30)),
		"text outside of blocks": {"partials/theme.html": {Data: []byte(`<div h{{"x"}}-p{{"o"}}st="/admin/x"></div>{{define "pagination"}}THEMED{{template "theme.html"}}{{end}}`)}},
		"dollar in a block name": {"partials/theme.html": {Data: []byte(`{{define "a$b"}}<div {{"hx-post"}}="/admin/x">x</div>{{end}}{{define "pagination"}}THEMED{{template "a$b"}}{{end}}`)}},
		"ping of a link":         themedPagination(`<a href="/news" ping="/admin/users/5/impersonate">x</a>`),
		"noscript":               themedPagination(`<noscript><a title="</noscript><div {{"hx-post"}}='/admin/x'></div>"></a></noscript>`),
		"doctype hides a value":  themedPagination(`<!doctype <a title="><div h{{"x"}}-vals='{}'>"></a>`),
		"block called inside a tag": {"partials/theme.html": {Data: []byte(`{{define "theme_attributes"}}title="x"{{end}}` +
			`{{define "pagination"}}<div {{template "theme_attributes"}}>THEMED</div>{{end}}`)}},
		// Blocks that leave the place they are called in (#135): the quote ends the value and an
		// action then writes an attribute name, which the fixed text alone cannot show
		"attribute value left":           attributeLeak(`<div class="{{template "theme_class"}}">next</div>`, `a" hx-{{"post"}}="/admin/x" hx-trigger="load`),
		"single quoted value left":       attributeLeak(`<div class='{{template "theme_class"}}'>next</div>`, `a' hx-{{"post"}}='/admin/x' hx-trigger='load`),
		"unquoted value left":            attributeLeak(`<div title=x{{template "theme_class"}}>next</div>`, `a hx-{{"post"}}=/admin/x hx-trigger=load`),
		"unquoted value left by tag end": attributeLeak(`<div title=x{{template "theme_class"}}>next</div>`, `a><img src=x onerror=y>{{"x"}}`),
		"quote in a branch":              attributeLeak(`<div class="{{template "theme_class" .}}">next</div>`, `a{{if .Page}}" hx-{{"post"}}="/admin/x{{end}}`),
		"style element left":             attributeLeak(`<style>.a { {{template "theme_class"}} }</style>`, `}</style><p hx-{{"post"}}="/admin/x">`),
		"comment left":                   attributeLeak(`<!-- {{template "theme_class"}} -->`, `--><p hx-{{"post"}}="/admin/x">`),
		"through a second theme block": {"partials/theme.html": {Data: []byte(`{{define "theme_inner"}}" hx-{{"post"}}="/admin/x" hx-trigger="load{{end}}` +
			`{{define "theme_class"}}a {{template "theme_inner"}}{{end}}` +
			`{{define "pagination"}}<div class="{{template "theme_class"}}">next</div>{{end}}`)}},
		// A built-in fragment calls the replaced block inside an attribute: title="{{template "seat_map_title" .}}"
		"built-in attribute value left":  {"partials/theme.html": {Data: []byte(`{{define "seat_map_title"}}x" hx-{{"post"}}="/admin/x" hx-trigger="load{{end}}`)}},
		"built-in quote in a branch":     {"partials/theme.html": {Data: []byte(`{{define "seat_map_title"}}x{{if .IsSeat}}" hx-{{"post"}}="/admin/x{{end}}{{end}}`)}},
		"built-in through a theme block": {"partials/theme.html": {Data: []byte(`{{define "theme_leak"}}" hx-{{"post"}}="/admin/x{{end}}{{define "seat_map_title"}}x {{template "theme_leak"}}{{end}}`)}},
		// Broken files
		"parse error":      {"layouts/theme.html": {Data: []byte(`{{define "base"}}{{if}}{{end}}`)}},
		"unknown function": {"partials/theme.html": {Data: []byte(`{{define "pagination"}}{{secret}}{{end}}`)}},
	}
	for name, overrides := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			renderer := newTestRenderer(t, overrides, false)
			status := renderer.TemplateOverrideStatus()
			if status.IsLoaded || status.LoadError == "" {
				t.Errorf("status = %+v, want a load error", status)
			}
			t.Log(status.LoadError)
			if got := renderErrorPage(renderer); strings.Contains(got, "THEMED") {
				t.Error("theme used")
			}
		})
	}
}

// attributeLeak is a theme whose fragment "pagination" calls the helper block "theme_class" at
// place (an attribute value, <style>, a comment) and whose helper block writes helper.
func attributeLeak(place, helper string) fstest.MapFS {
	return fstest.MapFS{"partials/theme.html": {Data: []byte(`{{define "theme_class"}}` + helper + `{{end}}` +
		`{{define "pagination"}}` + place + `{{end}}`)}}
}

// themedLayout is a theme whose "base" has markup in front of the content.
func themedLayout(markup string) fstest.MapFS {
	return fstest.MapFS{"layouts/theme.html": {Data: []byte(strings.Replace(themedBase, `{{template "site_main" .}}`, markup+`{{template "site_main" .}}`, 1))}}
}

// themedPagination is a theme that replaces the block "pagination" by markup.
func themedPagination(markup string) fstest.MapFS {
	return fstest.MapFS{"partials/theme.html": {Data: []byte(`{{define "pagination"}}THEMED` + markup + `{{end}}`)}}
}

// TestTemplateOverridesRejectedNamesTheBlock checks that the error shown under Admin → Darstellung
// names the block that leaves its place and why, for the theme's own helper block as well as for
// a replaced built-in one.
func TestTemplateOverridesRejectedNamesTheBlock(t *testing.T) {
	testCases := map[string]struct {
		overrides fstest.MapFS
		wantBlock string
	}{
		"helper block": {attributeLeak(`<div class="{{template "theme_class"}}">next</div>`, `a" hx-{{"post"}}="/admin/x" hx-trigger="load`), `"theme_class"`},
		"replaced built-in block": {fstest.MapFS{"partials/theme.html": {Data: []byte(
			`{{define "seat_map_title"}}x" hx-{{"post"}}="/admin/x" hx-trigger="load{{end}}`)}}, `"seat_map_title"`},
	}
	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			status := newTestRenderer(t, testCase.overrides, false).TemplateOverrideStatus()
			if status.IsLoaded || !strings.Contains(status.LoadError, testCase.wantBlock) || !strings.Contains(status.LoadError, "must not contain") {
				t.Errorf("status = %+v, want a load error naming %s and the reason", status, testCase.wantBlock)
			}
		})
	}
}

// TestTemplateOverridesAttributeLeakIsClosed renders the two themes of #135 after they were
// rejected and checks that no attribute of theirs reaches the page: the built-in templates answer.
func TestTemplateOverridesAttributeLeakIsClosed(t *testing.T) {
	for _, overrides := range []fstest.MapFS{
		attributeLeak(`<div class="{{template "theme_class"}}">next</div>`, `a" hx-{{"post"}}="/admin/x" hx-trigger="load`),
		{"partials/theme.html": {Data: []byte(`{{define "seat_map_title"}}x" hx-{{"post"}}="/admin/x" hx-trigger="load{{end}}`)}},
	} {
		renderer := newTestRenderer(t, overrides, false)
		recorder := httptest.NewRecorder()
		renderer.Partial(recorder, http.StatusOK, "pagination", Pagination{Page: 1, Pages: 2})
		if strings.Contains(recorder.Body.String(), "hx-post") {
			t.Errorf("a rejected theme reached the page: %s", recorder.Body.String())
		}
	}
}

// TestTemplateOverridesAllowed checks that the rules leave ordinary presentation alone: links,
// conditional attributes, a "<" in text, values in quoted attributes, blocks in attribute values
// and new blocks of the theme.
func TestTemplateOverridesAllowed(t *testing.T) {
	renderer := newTestRenderer(t, fstest.MapFS{
		"layouts/theme.html": {Data: []byte(themedBase + `{{define "theme_logo"}}<img src="/theme/assets/logo.png" alt="">{{end}}`)},
		"partials/theme.html": {Data: []byte("\uFEFF" + `{{define "theme_class"}}theme-link{{end}}{{define "block"}}x{{end}}` +
			`{{define "pagination"}}THEMED <a class="{{template "theme_class"}}" href="{{.NextURL}}"{{if .NextURL}} rel="next"{{end}} title="page {{.Page}}">next</a> 1 < 2<i class="{{template "block"}}"></i>` +
			`<a class="btn{{if .NextURL}} is-active{{else}} is-off{{end}}" hx-get="{{.NextURL}}" hx-target="#list" hx-swap="outerHTML" hx-push-url="true">` +
			`page{{if .NextURL}}s{{end}}</a>{{end}}`)},
	}, false)
	if status := renderer.TemplateOverrideStatus(); !status.IsLoaded {
		t.Fatalf("theme rejected: %s", status.LoadError)
	}
	if got := renderErrorPage(renderer); !strings.Contains(got, `THEMED <a class="theme-link"`) || !strings.Contains(got, "1 &lt; 2") && !strings.Contains(got, "1 < 2") {
		t.Errorf("got %q", got)
	}
}

// TestTemplateOverridesAllowedInsideAttributes checks that blocks called inside attribute values
// keep working as long as they stay inside: a helper block of the theme in single quoted, unquoted
// and <style> places, and a replaced built-in block (seat_map_title) without a quote.
func TestTemplateOverridesAllowedInsideAttributes(t *testing.T) {
	renderer := newTestRenderer(t, fstest.MapFS{
		"partials/theme.html": {Data: []byte(`{{define "theme_class"}}theme-link {{if .Page}}theme-link--paged{{end}}{{end}}` +
			`{{define "theme_quoted"}}say "hi"{{end}}` +
			`{{define "seat_map_title"}}Platz {{.SeatLabel}}{{if .BlockNote}} ({{.BlockNote}}){{end}}{{end}}` +
			`{{define "pagination"}}THEMED <a class='{{template "theme_class" .}}' title="{{template "theme_class" .}}">next</a>` +
			`<i title='{{template "theme_quoted"}}'></i>{{end}}`)},
	}, false)
	if status := renderer.TemplateOverrideStatus(); !status.IsLoaded {
		t.Fatalf("theme rejected: %s", status.LoadError)
	}
	recorder := httptest.NewRecorder()
	renderer.Partial(recorder, http.StatusOK, "pagination", Pagination{Page: 1, Pages: 2})
	if !strings.Contains(recorder.Body.String(), `class='theme-link theme-link--paged'`) {
		t.Errorf("pagination: %q", recorder.Body.String())
	}
	seatRecorder := httptest.NewRecorder()
	renderer.Partial(seatRecorder, http.StatusOK, "seat_map", map[string]any{
		"Width": 1, "Height": 1, "Cells": []any{map[string]any{
			"IsSelectable": false, "IsSeat": true, "Type": "seat", "Direction": "", "GroupColor": "", "State": "free",
			"Column": 1, "Row": 1, "SeatNumber": "", "SeatLabel": "A-01", "HasIcon": false, "Text": "", "BlockNote": "",
		}},
	})
	if !strings.Contains(seatRecorder.Body.String(), `title="Platz A-01"`) {
		t.Errorf("seat_map: %q", seatRecorder.Body.String())
	}
}

// TestExampleThemeTemplatesLoad checks that the templates folder of the example theme Signal passes
// the rules for page templates too (it brings mail layouts only, so no page template is replaced).
func TestExampleThemeTemplatesLoad(t *testing.T) {
	renderer := newTestRenderer(t, nil, false)
	status := renderer.SetTemplateOverrides(os.DirFS("../deploy/themes/signal/templates"))
	if !status.IsConfigured || status.LoadError != "" {
		t.Errorf("status = %+v, want the example theme accepted without an error", status)
	}
}

// TestTemplateOverrideFallback checks that a theme template failing at render time (a field
// that no longer exists after an update) does not break the page: the answer comes from the
// built-in templates and Admin → Darstellung sees the error.
func TestTemplateOverrideFallback(t *testing.T) {
	renderer := newTestRenderer(t, fstest.MapFS{
		"partials/theme.html": {Data: []byte(`{{define "pagination"}}THEMED {{.RemovedField}}{{end}}`)},
	}, false)
	recorder := httptest.NewRecorder()
	renderer.Partial(recorder, http.StatusOK, "pagination", Pagination{Page: 1, Pages: 2})
	if recorder.Code != http.StatusOK || strings.Contains(recorder.Body.String(), "THEMED") {
		t.Errorf("fallback: %d %q", recorder.Code, recorder.Body.String())
	}
	if status := renderer.TemplateOverrideStatus(); status.FallbackCount != 1 || !strings.Contains(status.LastFallback, "fragment pagination") {
		t.Errorf("status = %+v, want one fallback of the fragment pagination", status)
	}
}
