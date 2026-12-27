package web

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// newSponsorTestRenderer builds a renderer whose sponsor list is the given one.
func newSponsorTestRenderer(t *testing.T, sponsors func() []PublicSponsor) *Renderer {
	t.Helper()
	renderer, err := NewRenderer(slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Location: time.UTC, Sponsors: sponsors})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	return renderer
}

// renderPageAt renders a page for a request to path and returns the body.
func renderPageAt(renderer *Renderer, path, pageName string, data PageData) string {
	recorder := httptest.NewRecorder()
	renderer.Page(recorder, httptest.NewRequest(http.MethodGet, path, nil), http.StatusOK, pageName, data)
	return recorder.Body.String()
}

// TestShowsSponsorSidebar checks which pages get the sponsor sidebar: the public ones, but not
// the admin and management area (also not their error pages), not the sign-in pages and not the
// error page.
func TestShowsSponsorSidebar(t *testing.T) {
	tests := []struct {
		name     string
		path     string
		pageName string
		menuItem string
		want     bool
	}{
		{"home page", "/", "home", "", true},
		{"news", "/news", "news_index", "news", true},
		{"event page", "/events/1", "event_show", "events", true},
		{"my account", "/account", "account", "", true},
		{"support", "/support", "support_index", "", true},
		{"public path that only starts like the admin area", "/administration", "article_show", "", true},
		{"admin page", "/admin/users", "admin_users", "admin", false},
		{"management page", "/management/sponsors", "management_sponsors", "management", false},
		{"admin page of the media library (direct Page call)", "/admin/media", "admin_media", "admin", false},
		{"public page below the admin path", "/admin/unknown", "news_index", "", false},
		{"public page below the management path", "/management/unknown", "news_index", "", false},
		{"error page in the admin area", "/admin/unknown", "error", "", false},
		{"error page", "/news/99", "error", "", false},
		{"login", "/login", "login", "login", false},
		{"register", "/register", "register", "register", false},
		{"forgot password", "/account/forgot-password", "forgot_password", "login", false},
		{"reset password", "/account/reset-password", "reset_password", "login", false},
		{"confirm email", "/account/confirm-email", "confirm_email", "", false},
		{"initial setup", "/setup", "setup", "", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, test.path, nil)
			if got := showsSidebar(request, test.pageName, PageData{MenuItem: test.menuItem}); got != test.want {
				t.Errorf("showsSidebar(%s, %s, menu %q) = %v, want %v", test.path, test.pageName, test.menuItem, got, test.want)
			}
		})
	}
}

// TestPagesWithoutSponsorSidebarExist guards the list of excluded pages against typos and
// renamed pages: every name in it must be a page of the built-in templates.
func TestPagesWithoutSponsorSidebarExist(t *testing.T) {
	renderer := newSponsorTestRenderer(t, nil)
	for pageName := range pagesWithoutSidebar {
		if _, found := renderer.builtIn.pages[pageName]; !found {
			t.Errorf("pagesWithoutSidebar names %q, but there is no such page", pageName)
		}
	}
}

// TestSponsorSidebarRendering checks the markup of the sidebar: order, logo and name, links in a
// new tab, escaping, nothing without sponsors and nothing on the error page.
func TestSponsorSidebarRendering(t *testing.T) {
	sponsors := []PublicSponsor{
		{Name: "Hauptsponsor GmbH", WebsiteURL: "https://hauptsponsor.example.org", LogoURL: "/media/abc/thumbnail"},
		{Name: `<script>alert(1)</script>`, WebsiteURL: "https://example.org/?a=1&b=2"},
		{Name: "Nur Name"},
	}
	renderer := newSponsorTestRenderer(t, func() []PublicSponsor { return sponsors })

	// Sponsors are filled by Page itself – the caller only passes the page data
	page := renderPageAt(renderer, "/", "home", PageData{Title: "Start", MenuItem: "home"})
	for _, want := range []string{
		`class="sponsor-sidebar"`,
		`aria-labelledby="sponsor-sidebar-title"`,
		`<img class="sponsor-sidebar__logo" src="/media/abc/thumbnail" alt="Hauptsponsor GmbH"`,
		`href="https://hauptsponsor.example.org" target="_blank" rel="sponsored noopener"`,
		`(öffnet in einem neuen Tab)`,
		`&lt;script&gt;alert(1)&lt;/script&gt;`,
		`<span class="sponsor-sidebar__tile">Nur Name</span>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("home page: %q is missing", want)
		}
	}
	if strings.Contains(page, "<script>alert") {
		t.Error("home page: sponsor name was not escaped")
	}
	if first, last := strings.Index(page, "Hauptsponsor GmbH"), strings.Index(page, "Nur Name"); first < 0 || last < first {
		t.Error("home page: sponsors are not in the given order")
	}

	// Pages without a sidebar
	if page := renderPageAt(renderer, "/news/99", "error", PageData{Title: "Fehler", Data: ErrorData{Status: 404, Message: "weg"}}); strings.Contains(page, "sponsor-sidebar") {
		t.Error("error page: shows the sponsor sidebar")
	}
	// No active sponsor: no sidebar at all, the content keeps the full width
	empty := newSponsorTestRenderer(t, func() []PublicSponsor { return nil })
	if page := renderPageAt(empty, "/", "home", PageData{Title: "Start", MenuItem: "home"}); strings.Contains(page, "<aside") {
		t.Error("home page without sponsors: renders an aside")
	}
	// No sponsor source at all (tests, tools): same
	none := newSponsorTestRenderer(t, nil)
	if page := renderPageAt(none, "/", "home", PageData{Title: "Start", MenuItem: "home"}); strings.Contains(page, "<aside") {
		t.Error("home page without a sponsor source: renders an aside")
	}
}
