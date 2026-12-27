package discord

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"respawn/internal/discord/discordtest"
	"respawn/web"
)

// Image hashes of the test guild (32 hexadecimal characters like Discord's).
const (
	testIconHash       = "0123456789abcdef0123456789abcdef"
	testOtherIconHash  = "fedcba9876543210fedcba9876543210"
	testBannerHash     = "a_0123456789abcdef0123456789abcdef"
	testVanityCode     = "respawn-lan"
	testInviteChannel  = testChannelID
	testCardMemberID   = int64(7)
	testCardMemberID2  = int64(8)
	testCardMemberID3  = int64(9)
	testRequestTimeout = 5 * time.Second
)

// newCardService returns a service on the fake with the connection usable and the card on,
// invite channel and CDN pointing at the fake.
func newCardService(t *testing.T, fake *discordtest.Server) *Service {
	t.Helper()
	service := newFakeService(t, fake)
	service.settings.IsEnabled = true
	service.settings.ClientSecret = discordtest.DefaultClientSecret
	service.publicURL = func() string { return "https://lan.example.org" }
	service.settings.IsServerCardEnabled = true
	service.settings.InviteChannelID = testInviteChannel
	service.SetCDNBaseURL(fake.CDNURL())
	return service
}

// countRequests returns how often the fake received method and path.
func countRequests(fake *discordtest.Server, method, pathPrefix string) int {
	count := 0
	for _, request := range fake.Requests() {
		if request.Method == method && strings.HasPrefix(request.Path, pathPrefix) {
			count++
		}
	}
	return count
}

// TestServerCardAction checks the button per visitor: the invite for guests, linking for members
// without a link, "open" for linked members on the server, linking again for those who left.
func TestServerCardAction(t *testing.T) {
	fake := newTestFake(t)
	fake.UpdateGuild(testGuildID, func(guild *discordtest.Guild) { guild.VanityURLCode = testVanityCode })
	service := newCardService(t, fake)
	service.RefreshServerCard(context.Background())
	service.linkedMembers.set(testCardMemberID2, true)
	service.linkedMembers.set(testCardMemberID3, false)

	tests := []struct {
		name       string
		viewer     *web.Viewer
		wantAction string
		wantURL    string
	}{
		{"guest", nil, web.DiscordCardJoin, "https://discord.gg/" + testVanityCode},
		{"not linked", &web.Viewer{ID: testCardMemberID}, web.DiscordCardConnect, ""},
		{"linked and on the server", &web.Viewer{ID: testCardMemberID2}, web.DiscordCardOpen, "https://discord.com/channels/" + testGuildID},
		{"linked, left the server", &web.Viewer{ID: testCardMemberID3}, web.DiscordCardReconnect, ""},
	}
	for _, test := range tests {
		card := service.ServerCard(test.viewer)
		if card == nil || card.Action != test.wantAction || card.ActionURL != test.wantURL {
			t.Errorf("%s: card = %+v, want action %q with %q", test.name, card, test.wantAction, test.wantURL)
		}
	}
}

// TestServerCardHeader checks what stands at the top of the card for every choice: the white or the
// blurple logo, the banner only when the server has one that was downloaded (otherwise the white
// logo, with a hint for the admin page), that a change of the choice takes effect without a refresh
// and that the banner route only answers in the banner mode.
func TestServerCardHeader(t *testing.T) {
	fake := newTestFake(t)
	fake.UpdateGuild(testGuildID, func(guild *discordtest.Guild) {
		guild.IconHash, guild.BannerHash, guild.VanityURLCode = testIconHash, testBannerHash, testVanityCode
	})
	service := newCardService(t, fake)
	service.RefreshServerCard(context.Background())
	mux := http.NewServeMux()
	NewServerCardHandler(service).Register(mux)
	bannerPath := "/discord/server-banner/" + testBannerHash
	bannerRouteStatus := func() int {
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, bannerPath, nil))
		return recorder.Code
	}

	// 1. The server has a banner: every choice, and a stored value that is no choice (never saved)
	tests := []struct {
		name            string
		chosenHeader    string
		wantHeader      string
		wantBannerURL   string
		wantBannerRoute int
	}{
		{"white logo", web.DiscordCardHeaderWhiteLogo, web.DiscordCardHeaderWhiteLogo, "", http.StatusNotFound},
		{"blurple logo", web.DiscordCardHeaderBlurpleLogo, web.DiscordCardHeaderBlurpleLogo, "", http.StatusNotFound},
		{"banner", web.DiscordCardHeaderBanner, web.DiscordCardHeaderBanner, bannerPath, http.StatusOK},
		{"empty counts as the white logo", "", web.DiscordCardHeaderWhiteLogo, "", http.StatusNotFound},
		{"unknown value counts as the white logo", "nonsense", web.DiscordCardHeaderWhiteLogo, "", http.StatusNotFound},
	}
	for _, test := range tests {
		service.settings.ServerCardHeader = test.chosenHeader // no refresh in between: the choice is read when the page is built
		card := service.ServerCard(nil)
		if card == nil || card.Header != test.wantHeader || card.BannerURL != test.wantBannerURL {
			t.Errorf("%s: card = %+v, want header %q with banner %q", test.name, card, test.wantHeader, test.wantBannerURL)
		}
		if got := bannerRouteStatus(); got != test.wantBannerRoute {
			t.Errorf("%s: banner route = %d, want %d", test.name, got, test.wantBannerRoute)
		}
		if got := service.ServerCardStatus().Problem; got != "" {
			t.Errorf("%s: problem = %q, want none (the server has a banner)", test.name, got)
		}
	}

	// 2. The server has no banner (any more): the banner choice shows the white logo and says why
	fake.UpdateGuild(testGuildID, func(guild *discordtest.Guild) { guild.BannerHash = "" })
	service.RefreshServerCard(context.Background())
	service.settings.ServerCardHeader = web.DiscordCardHeaderBanner
	card := service.ServerCard(nil)
	if card == nil || card.Header != web.DiscordCardHeaderWhiteLogo || card.BannerURL != "" {
		t.Errorf("banner chosen, server without banner: card = %+v, want the white logo", card)
	}
	if got := service.ServerCardStatus().Problem; got != ServerCardProblemNoBanner {
		t.Errorf("banner chosen, server without banner: problem = %q, want %q", got, ServerCardProblemNoBanner)
	}
	if got := bannerRouteStatus(); got != http.StatusNotFound {
		t.Errorf("banner route without a banner = %d, want 404", got)
	}
	// With a logo chosen the missing banner is no problem
	service.settings.ServerCardHeader = web.DiscordCardHeaderBlurpleLogo
	if got := service.ServerCardStatus().Problem; got != "" {
		t.Errorf("blurple logo chosen, server without banner: problem = %q, want none", got)
	}
}

// TestUpdateServerCardChecks checks what saving the card asks Discord before it would write: the
// channel must exist on the server, accept invites and be one the bot may create invites in.
func TestUpdateServerCardChecks(t *testing.T) {
	fake := newTestFake(t)
	service := newFakeService(t, fake)
	ctx := context.Background()
	voiceOnlyForBot := func() {
		fake.AddChannel(testGuildID, discordtest.Channel{ID: testVoiceID, Name: "voice", Type: ChannelTypeGuildVoice})
	}
	voiceOnlyForBot()

	tests := []struct {
		name      string
		channelID string
		wantError bool
	}{
		{"no channel", "", false},
		{"text channel", testChannelID, false},
		{"voice channel", testVoiceID, false},
		{"unknown channel", "499999999999999999", true},
	}
	for _, test := range tests {
		fieldErrors, err := service.checkInviteChannel(ctx, service.Current(), test.channelID)
		if err != nil || (len(fieldErrors) > 0) != test.wantError {
			t.Errorf("%s: field errors %v, error %v; want an error: %v", test.name, fieldErrors, err, test.wantError)
		}
	}

	// A category cannot take an invite
	fake.AddChannel(testGuildID, discordtest.Channel{ID: "400000000000000009", Name: "Kategorie", Type: 4})
	if fieldErrors, _ := service.checkInviteChannel(ctx, service.Current(), "400000000000000009"); len(fieldErrors) == 0 {
		t.Error("a category was accepted as invite channel")
	}

	// The bot may not create invites in a channel that denies it
	fake.AddChannel(testGuildID, discordtest.Channel{ID: "400000000000000008", Name: "gesperrt", Type: ChannelTypeGuildText,
		Overwrites: []discordtest.Overwrite{{ID: discordtest.DefaultApplicationID, Type: OverwriteTypeMember, Deny: uint64(PermissionCreateInstantInvite)}}})
	if fieldErrors, _ := service.checkInviteChannel(ctx, service.Current(), "400000000000000008"); len(fieldErrors) == 0 {
		t.Error("a channel that denies invites to the bot was accepted")
	}

	// Without a server nothing can be chosen
	service.settings.GuildID = ""
	if fieldErrors, _ := service.checkInviteChannel(ctx, service.Current(), testChannelID); len(fieldErrors) == 0 {
		t.Error("a channel was accepted without a server")
	}
}

// TestServerCardInputValidate checks the field validation of the form: the channel is an ID or empty,
// the top of the card is exactly one of the three choices.
func TestServerCardInputValidate(t *testing.T) {
	input := ServerCardInput{ServerCardHeader: web.DiscordCardHeaderBanner, InviteChannelID: " 400000000000000004 "}
	input.Normalize()
	if fieldErrors := input.Validate(); len(fieldErrors) != 0 {
		t.Errorf("a valid channel gave errors: %v", fieldErrors)
	}
	for _, bad := range []string{"abc", "12345", "400000000000000004x", "-1"} {
		input := ServerCardInput{ServerCardHeader: web.DiscordCardHeaderWhiteLogo, InviteChannelID: bad}
		if fieldErrors := input.Validate(); fieldErrors["invite_channel_id"] == "" {
			t.Errorf("channel %q passed validation", bad)
		}
	}
	if fieldErrors := (ServerCardInput{ServerCardHeader: web.DiscordCardHeaderWhiteLogo}).Validate(); len(fieldErrors) != 0 {
		t.Errorf("no channel gave errors: %v", fieldErrors)
	}

	// The three choices pass, anything else – also an empty value – is refused
	for _, header := range []string{web.DiscordCardHeaderWhiteLogo, web.DiscordCardHeaderBlurpleLogo, web.DiscordCardHeaderBanner} {
		if fieldErrors := (ServerCardInput{ServerCardHeader: header}).Validate(); len(fieldErrors) != 0 {
			t.Errorf("header %q gave errors: %v", header, fieldErrors)
		}
	}
	for _, bad := range []string{"", " banner", "banner ", "LOGO_WHITE", "logo_black", "../etc/passwd", "<script>"} {
		if fieldErrors := (ServerCardInput{ServerCardHeader: bad}).Validate(); fieldErrors["server_card_header"] == "" {
			t.Errorf("header %q passed validation", bad)
		}
	}
}

// TestServerCardWakeups checks that the wake-up channel holds at most one pending value and that
// a refresh takes a pending one (the settings it reads are newer than the wake-up).
func TestServerCardWakeups(t *testing.T) {
	fake := newTestFake(t)
	service := newCardService(t, fake)

	service.wakeServerCard()
	service.wakeServerCard() // the second one must not block or queue up
	select {
	case <-service.ServerCardWakeups():
	case <-time.After(testRequestTimeout):
		t.Fatal("no wake-up delivered")
	}
	select {
	case <-service.ServerCardWakeups():
		t.Fatal("a second wake-up was queued")
	default:
	}

	service.wakeServerCard()
	service.RefreshServerCard(context.Background())
	select {
	case <-service.ServerCardWakeups():
		t.Error("a refresh left the wake-up that came before it")
	default:
	}
}
