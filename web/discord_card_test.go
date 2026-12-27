package web

import (
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// newDiscordCardTestRenderer builds a renderer with the given sponsor list and Discord server card.
func newDiscordCardTestRenderer(t *testing.T, sponsors func() []PublicSponsor, card func(*Viewer) *DiscordCard) *Renderer {
	t.Helper()
	renderer, err := NewRenderer(slog.New(slog.NewTextHandler(io.Discard, nil)),
		Options{Location: time.UTC, Sponsors: sponsors, DiscordCard: card})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	return renderer
}

// TestDiscordCardRendering checks the sidebar with the server card: every button, the escaping of
// the name, the order (card above the sponsors) and the pages that stay free of it.
func TestDiscordCardRendering(t *testing.T) {
	sponsors := func() []PublicSponsor { return []PublicSponsor{{Name: "Hauptsponsor GmbH"}} }
	card := &DiscordCard{Name: `<b>LAN</b> & Co`, IconURL: "/discord/server-icon/abc", BannerURL: "/discord/server-banner/def",
		MemberCount: 318, OnlineCount: 42}

	tests := []struct {
		name      string
		action    string
		actionURL string
		want      []string
		notWant   []string
	}{
		{"join", DiscordCardJoin, "https://discord.gg/abc", []string{
			`<a class="btn discord-card__button" href="https://discord.gg/abc" target="_blank" rel="noopener">Discord beitreten`}, []string{`<form action="/account/discord/connect"`}},
		{"open", DiscordCardOpen, "https://discord.com/channels/1", []string{`href="https://discord.com/channels/1"`, `Server öffnen`}, nil},
		{"connect", DiscordCardConnect, "", []string{`<form action="/account/discord/connect" method="post">`, `Mit Discord verknüpfen`}, []string{`target="_blank"`}},
		{"reconnect", DiscordCardReconnect, "", []string{`<form action="/account/discord/connect" method="post">`, `Erneut verknüpfen`}, nil},
		{"no button", "", "", nil, []string{`discord-card__button`}},
	}
	for _, test := range tests {
		shown := *card
		shown.Action, shown.ActionURL = test.action, test.actionURL
		renderer := newDiscordCardTestRenderer(t, sponsors, func(*Viewer) *DiscordCard { return &shown })
		page := renderPageAt(renderer, "/", "home", PageData{Title: "Start", MenuItem: "home"})

		for _, want := range append([]string{
			`<div class="site-sidebar">`, `class="discord-card"`,
			`<img class="discord-card__icon" src="/discord/server-icon/abc"`,
			`&lt;b&gt;LAN&lt;/b&gt; &amp; Co`, `42 online`, `318 Mitglieder`,
			// Discord's look: the logo (a static file of Respawn, not Discord's server) and the dots of the counts
			`<img class="discord-card__logo" src="/static/img/discord-logo-white.svg?v=`, `alt="Discord"`,
			`discord-card__dot--online`, `discord-card__dot--members`,
		}, test.want...) {
			if !strings.Contains(page, want) {
				t.Errorf("%s: %q is missing", test.name, want)
			}
		}
		// The button is Discord's blurple (from the card), never the house red of .btn--primary
		// Without Header "banner" the banner address (set here on purpose) is not shown
		for _, notWant := range append([]string{"<b>LAN</b>", "btn--primary", "discord.com/assets", "discord-card__banner"}, test.notWant...) {
			if strings.Contains(page, notWant) {
				t.Errorf("%s: %q appears", test.name, notWant)
			}
		}
		// The card stands above the sponsors
		if cardAt, sponsorsAt := strings.Index(page, `class="discord-card"`), strings.Index(page, `class="sponsor-sidebar"`); cardAt < 0 || sponsorsAt < cardAt {
			t.Errorf("%s: the card is not above the sponsors", test.name)
		}
	}
}

// TestDiscordCardHeader checks the top of the card: each choice renders exactly one top (the white
// or the blurple logo, or the banner), the banner only together with Header "banner" and an address,
// an empty Header counts as the white logo, and a logo never carries the banner.
func TestDiscordCardHeader(t *testing.T) {
	const whiteLogo = `src="/static/img/discord-logo-white.svg?v=`
	const blurpleLogo = `src="/static/img/discord-logo-blurple.svg?v=`
	const banner = `<img class="discord-card__banner" src="/discord/server-banner/def"`
	tests := []struct {
		name      string
		header    string
		bannerURL string
		want      []string
		notWant   []string
	}{
		{"white logo", DiscordCardHeaderWhiteLogo, "", []string{whiteLogo, `class="discord-card__brand"`}, []string{blurpleLogo, "discord-card__banner"}},
		{"blurple logo", DiscordCardHeaderBlurpleLogo, "", []string{blurpleLogo, `class="discord-card__brand"`}, []string{whiteLogo, "discord-card__banner"}},
		{"banner", DiscordCardHeaderBanner, "/discord/server-banner/def", []string{banner}, []string{whiteLogo, blurpleLogo, "discord-card__brand"}},
		{"empty header is the white logo", "", "", []string{whiteLogo}, []string{blurpleLogo, "discord-card__banner"}},
		{"banner without an address falls back to the white logo", DiscordCardHeaderBanner, "", []string{whiteLogo}, []string{"discord-card__banner"}},
		{"a logo never carries the banner", DiscordCardHeaderBlurpleLogo, "/discord/server-banner/def", []string{blurpleLogo}, []string{"discord-card__banner", "server-banner"}},
	}
	for _, test := range tests {
		card := &DiscordCard{Name: "LAN", MemberCount: 5, Header: test.header, BannerURL: test.bannerURL}
		renderer := newDiscordCardTestRenderer(t, nil, func(*Viewer) *DiscordCard { return card })
		page := renderPageAt(renderer, "/", "home", PageData{Title: "Start", MenuItem: "home"})
		for _, want := range test.want {
			if !strings.Contains(page, want) {
				t.Errorf("%s: %q is missing", test.name, want)
			}
		}
		for _, notWant := range test.notWant {
			if strings.Contains(page, notWant) {
				t.Errorf("%s: %q appears", test.name, notWant)
			}
		}
		// Exactly one top
		if tops := strings.Count(page, "discord-card__brand") + strings.Count(page, "discord-card__banner"); tops != 1 {
			t.Errorf("%s: %d tops rendered, want exactly one", test.name, tops)
		}
	}
}

// TestDiscordCardWithoutSponsors checks the sidebar with only one of the two: the card alone, the
// sponsors alone (as before), and nothing when neither exists.
func TestDiscordCardWithoutSponsors(t *testing.T) {
	card := func(*Viewer) *DiscordCard { return &DiscordCard{Name: "LAN", MemberCount: 1} }
	sponsors := func() []PublicSponsor { return []PublicSponsor{{Name: "Hauptsponsor GmbH"}} }
	home := func(renderer *Renderer) string {
		return renderPageAt(renderer, "/", "home", PageData{Title: "Start", MenuItem: "home"})
	}

	onlyCard := home(newDiscordCardTestRenderer(t, nil, card))
	if !strings.Contains(onlyCard, `class="site-sidebar"`) || !strings.Contains(onlyCard, `class="discord-card"`) ||
		strings.Contains(onlyCard, "sponsor-sidebar") {
		t.Error("only the card: expected the sidebar with the card and no sponsor list")
	}
	// One member, no one counted online: singular and no "online" part
	if !strings.Contains(onlyCard, "1 Mitglied<") || strings.Contains(onlyCard, "online") {
		t.Error("only the card: expected \"1 Mitglied\" without an online count")
	}
	if !strings.Contains(onlyCard, `<h2 id="discord-card-title" class="discord-card__title">LAN</h2>`) ||
		strings.Contains(onlyCard, "discord-card__banner") || strings.Contains(onlyCard, "discord-card__icon") {
		t.Error("only the card: expected the name without images")
	}

	onlySponsors := home(newDiscordCardTestRenderer(t, sponsors, nil))
	if !strings.Contains(onlySponsors, `class="sponsor-sidebar"`) || strings.Contains(onlySponsors, "discord-card") {
		t.Error("only sponsors: expected the sponsor list without a card")
	}

	neither := home(newDiscordCardTestRenderer(t, func() []PublicSponsor { return nil }, func(*Viewer) *DiscordCard { return nil }))
	if strings.Contains(neither, "site-sidebar") || strings.Contains(neither, "<aside") {
		t.Error("neither: the sidebar is rendered")
	}

	// Pages without a sidebar get no card either
	both := newDiscordCardTestRenderer(t, sponsors, card)
	for _, pageName := range []string{"login", "error"} {
		page := renderPageAt(both, "/"+pageName, pageName, PageData{Title: "x", Data: ErrorData{Status: 404}})
		if strings.Contains(page, "discord-card") {
			t.Errorf("%s page: shows the Discord card", pageName)
		}
	}
}

// TestDiscordCardViewerPassedToSource checks that the renderer hands the logged-in viewer (nil for
// a guest) to the card source, which picks the button by it.
func TestDiscordCardViewerPassedToSource(t *testing.T) {
	var gotViewer *Viewer
	calls := 0
	renderer := newDiscordCardTestRenderer(t, nil, func(viewer *Viewer) *DiscordCard {
		gotViewer = viewer
		calls++
		return &DiscordCard{Name: "LAN"}
	})
	renderPageAt(renderer, "/", "home", PageData{Title: "Start", MenuItem: "home"})
	if calls != 1 || gotViewer != nil {
		t.Errorf("source called %d times with viewer %v, want once with nil for a guest", calls, gotViewer)
	}
	// Admin pages never ask for the card
	calls = 0
	renderPageAt(renderer, "/admin/settings/discord", "admin_discord", PageData{Title: "Discord", MenuItem: "admin"})
	if calls != 0 {
		t.Errorf("the admin page asked for the card %d times", calls)
	}
}
