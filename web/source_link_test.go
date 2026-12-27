package web

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// renderWithSourceLink renders the error page of a renderer with this link (nil = option not set) and theme files.
func renderWithSourceLink(t *testing.T, sourceLink func() Link, overrides fstest.MapFS, isFullScreen bool) string {
	t.Helper()
	options := Options{Location: time.UTC, SourceLink: sourceLink}
	if overrides != nil {
		options.TemplateOverrides = overrides
	}
	renderer, err := NewRenderer(slog.New(slog.NewTextHandler(io.Discard, nil)), options)
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	if status := renderer.TemplateOverrideStatus(); overrides != nil && !status.IsLoaded {
		t.Fatalf("theme not loaded: %+v", status)
	}
	recorder := httptest.NewRecorder()
	renderer.Page(recorder, httptest.NewRequest(http.MethodGet, "/", nil), http.StatusOK, "error",
		PageData{Data: ErrorData{Status: 404, Message: "Gone"}, IsFullScreen: isFullScreen})
	return recorder.Body.String()
}

// TestSourceLinkInFooter checks where the link to the source code stands, that name and address are escaped, and
// that a page without the option or without a footer has none.
func TestSourceLinkInFooter(t *testing.T) {
	link := func() Link { return Link{Title: "<script>Fork", URL: `https://git.example.org/?a="b"&c`} }
	page := renderWithSourceLink(t, link, nil, false)
	want := ` Teeja · Respawn<a class="source-link" href="https://git.example.org/?a=%22b%22&amp;c" target="_blank" rel="noopener noreferrer">&lt;script&gt;Fork<span`
	if !strings.Contains(page, want) {
		t.Errorf("footer lacks %q in %q", want, page[strings.Index(page, "<footer"):])
	}
	if page := renderWithSourceLink(t, nil, nil, false); strings.Contains(page, "source-link") || !strings.Contains(page, "<footer") {
		t.Error("without the option the footer has to stay, without a link")
	}
	if page := renderWithSourceLink(t, link, nil, true); strings.Contains(page, "source-link") {
		t.Error("a full screen page has no footer and no link")
	}
}

// TestSourceLinkInTheme checks that a theme with a footer of its own can call the block.
func TestSourceLinkInTheme(t *testing.T) {
	link := func() Link { return Link{Title: "Fork", URL: "https://git.example.org/fork"} }
	overrides := fstest.MapFS{"layouts/theme.html": {Data: []byte(`{{define "site_footer"}}<footer>THEMED {{template "source_link" .}}</footer>{{end}}`)}}
	page := renderWithSourceLink(t, link, overrides, false)
	if !strings.Contains(page, `<footer>THEMED <a class="source-link" href="https://git.example.org/fork"`) {
		t.Errorf("themed footer without the link: %q", page)
	}
}
