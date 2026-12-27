package discord

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"respawn/internal/discord/discordtest"
	"respawn/web"
)

// TestRefreshServerCardInvite checks which invite the card uses: the vanity URL first, else the
// invite the bot created – once, reused until Discord does not know it any more.
func TestRefreshServerCardInvite(t *testing.T) {
	fake := newTestFake(t)
	service := newCardService(t, fake)
	ctx := context.Background()

	// 1. No vanity URL: the bot creates one invite and reuses it
	service.RefreshServerCard(ctx)
	status := service.ServerCardStatus()
	if !status.IsShown || status.Problem != "" || !strings.HasPrefix(status.InviteURL, "https://discord.gg/fakeInvite") {
		t.Fatalf("status after the first refresh = %+v", status)
	}
	if service.settings.InviteCode == "" {
		t.Error("the created invite is not remembered in the settings")
	}
	service.RefreshServerCard(ctx)
	if got := countRequests(fake, http.MethodPost, "/api/v10/channels/"+testChannelID+"/invites"); got != 1 {
		t.Errorf("invites created after two refreshes = %d, want 1", got)
	}
	if got := service.ServerCardStatus().InviteURL; got != status.InviteURL {
		t.Errorf("invite changed from %q to %q", status.InviteURL, got)
	}

	// 2. The invite was revoked in Discord: a new one
	fake.DeleteInvite(service.settings.InviteCode)
	service.RefreshServerCard(ctx)
	if got := service.ServerCardStatus().InviteURL; got == status.InviteURL || got == "" {
		t.Errorf("invite after revoking = %q, want a new one", got)
	}

	// 3. A vanity URL wins, no further invite is created
	createdBefore := countRequests(fake, http.MethodPost, "/api/v10/channels/")
	fake.UpdateGuild(testGuildID, func(guild *discordtest.Guild) { guild.VanityURLCode = testVanityCode })
	service.RefreshServerCard(ctx)
	if got := service.ServerCardStatus().InviteURL; got != "https://discord.gg/"+testVanityCode {
		t.Errorf("invite with a vanity URL = %q", got)
	}
	if got := countRequests(fake, http.MethodPost, "/api/v10/channels/"); got != createdBefore {
		t.Errorf("an invite was created although the vanity URL exists")
	}
}

// TestRefreshServerCardInviteProblems checks the cases without an invite: no channel and no
// vanity URL, a channel the bot may not create invites in.
func TestRefreshServerCardInviteProblems(t *testing.T) {
	fake := newTestFake(t)
	service := newCardService(t, fake)
	ctx := context.Background()

	service.settings.InviteChannelID = ""
	service.RefreshServerCard(ctx)
	status := service.ServerCardStatus()
	if !status.IsShown || status.InviteURL != "" || status.Problem != ServerCardProblemNoInvite {
		t.Errorf("status without channel = %+v, want shown without invite and problem %q", status, ServerCardProblemNoInvite)
	}
	// Guests get no button then, members still get theirs
	if card := service.ServerCard(nil); card == nil || card.Action != "" {
		t.Errorf("guest card without invite = %+v, want a card without button", card)
	}

	service.settings.InviteChannelID = testInviteChannel
	fake.AddRole(testGuildID, discordtest.Role{ID: testRoleID, Name: "Orga", Position: 3, Permissions: uint64(PermissionManageRoles)})
	service.RefreshServerCard(ctx)
	status = service.ServerCardStatus()
	if !status.IsShown || status.InviteURL != "" || status.Problem != ServerCardProblemInviteDenied {
		t.Errorf("status without permission = %+v, want shown without invite and problem %q", status, ServerCardProblemInviteDenied)
	}
}

// The server that was managed before, with its channel and the invite the bot created there.
const (
	testFormerGuildID    = "210000000000000001"
	testFormerChannelID  = "410000000000000001"
	testFormerInviteCode = "formerInvite"
)

// newFormerServerCard returns a card service whose settings still hold channel and invite of the server
// that was managed before – what installations that changed the server before the fix have stored.
func newFormerServerCard(t *testing.T) (*discordtest.Server, *Service) {
	t.Helper()
	fake := newTestFake(t)
	// The bot is still on the former server and may create invites there
	fake.AddGuild(discordtest.Guild{ID: testFormerGuildID, Name: "Former", OwnerID: testOwnerID,
		Roles:    []discordtest.Role{{ID: testFormerGuildID, Name: "@everyone", Permissions: 1}},
		Members:  []discordtest.Member{{UserID: discordtest.DefaultApplicationID, Username: "RespawnBot", IsBot: true}},
		Channels: []discordtest.Channel{{ID: testFormerChannelID, Name: "former"}}})
	fake.AddInvite(discordtest.Invite{Code: testFormerInviteCode, GuildID: testFormerGuildID, ChannelID: testFormerChannelID})
	service := newCardService(t, fake)
	service.settings.InviteChannelID, service.settings.InviteCode = testFormerChannelID, testFormerInviteCode
	return fake, service
}

// TestRefreshServerCardFormerServer checks a card that remembers the invite of another server: guests
// get no button, and the bot never creates an invite over there, not even when the old one is gone.
func TestRefreshServerCardFormerServer(t *testing.T) {
	fake, service := newFormerServerCard(t)
	for _, step := range []string{"invite still exists", "invite deleted"} {
		if step == "invite deleted" {
			fake.DeleteInvite(testFormerInviteCode)
		}
		service.RefreshServerCard(context.Background())
		status := service.ServerCardStatus()
		if !status.IsShown || status.InviteURL != "" || status.Problem != ServerCardProblemInviteDenied {
			t.Errorf("%s: status = %+v, want shown without invite and problem %q", step, status, ServerCardProblemInviteDenied)
		}
		if card := service.ServerCard(nil); card == nil || card.Action != "" {
			t.Errorf("%s: guest card = %+v, want a card without button", step, card)
		}
		if got := countRequests(fake, http.MethodPost, "/api/v10/channels/"); got != 0 {
			t.Errorf("%s: %d requests for a new invite on the former server, want none", step, got)
		}
	}
}

// TestForeignInviteIsForgotten checks an invite Discord once named as one of another server: it stays
// away even when Discord does not answer the next time.
func TestForeignInviteIsForgotten(t *testing.T) {
	fake, service := newFormerServerCard(t)
	ctx := context.Background()
	client := newFakeClient(fake, discordtest.DefaultBotToken)

	code, problem := service.resolveInviteCode(ctx, client, service.settings, GuildProfile{})
	if code != "" || problem != ServerCardProblemInviteDenied || service.settings.InviteCode != "" {
		t.Errorf("foreign invite: %q, %q, remembered %q; want none, %q and nothing remembered",
			code, problem, service.settings.InviteCode, ServerCardProblemInviteDenied)
	}
	fake.RateLimitNextRequest(time.Hour)
	code, problem = service.resolveInviteCode(ctx, client, service.settings, GuildProfile{})
	if code != "" || problem != ServerCardProblemUnreachable {
		t.Errorf("Discord does not answer afterwards: %q, %q; want no invite and %q", code, problem, ServerCardProblemUnreachable)
	}
}

// TestResolveInviteCodeUncertain checks the invites Discord says nothing certain about: one that was never
// checked stays while Discord does not answer, even though it may lead to a former server (an outage must
// not take the button from everybody; the first answer decides, see TestForeignInviteIsForgotten); an
// invite without a server is replaced by one from the chosen server.
func TestResolveInviteCodeUncertain(t *testing.T) {
	fake, service := newFormerServerCard(t)
	ctx := context.Background()
	client := newFakeClient(fake, discordtest.DefaultBotToken)

	fake.RateLimitNextRequest(time.Hour)
	code, problem := service.resolveInviteCode(ctx, client, service.settings, GuildProfile{})
	if code != testFormerInviteCode || problem != ServerCardProblemUnreachable {
		t.Errorf("Discord does not answer, invite never checked: %q, %q; want the remembered invite and %q", code, problem, ServerCardProblemUnreachable)
	}

	fake.AddInvite(discordtest.Invite{Code: "withoutServer", ChannelID: "420000000000000001"})
	service.settings.InviteChannelID, service.settings.InviteCode = testInviteChannel, "withoutServer"
	code, problem = service.resolveInviteCode(ctx, client, service.settings, GuildProfile{})
	if !strings.HasPrefix(code, "fakeInvite") || problem != "" || service.settings.InviteCode != code {
		t.Errorf("invite without a server: %q, %q, remembered %q; want a new one from the chosen server", code, problem, service.settings.InviteCode)
	}
}

// TestRefreshServerCardImages checks the images: downloaded once per hash, served only with the
// current hash, dropped when the server has none.
func TestRefreshServerCardImages(t *testing.T) {
	fake := newTestFake(t)
	fake.UpdateGuild(testGuildID, func(guild *discordtest.Guild) {
		guild.IconHash, guild.BannerHash, guild.VanityURLCode = testIconHash, testBannerHash, testVanityCode
		guild.MemberCount, guild.OnlineCount = 318, 42
	})
	service := newCardService(t, fake)
	service.settings.ServerCardHeader = web.DiscordCardHeaderBanner // the banner address only comes with this choice
	ctx := context.Background()

	service.RefreshServerCard(ctx)
	service.RefreshServerCard(ctx)
	if got := countRequests(fake, http.MethodGet, "/cdn/icons/"); got != 1 {
		t.Errorf("icon downloaded %d times for two refreshes, want 1", got)
	}
	card := service.ServerCard(nil)
	if card == nil || card.Name != "LAN" || card.MemberCount != 318 || card.OnlineCount != 42 ||
		card.IconURL != "/discord/server-icon/"+testIconHash || card.BannerURL != "/discord/server-banner/"+testBannerHash ||
		card.Action != web.DiscordCardJoin || card.ActionURL != "https://discord.gg/"+testVanityCode {
		t.Fatalf("card = %+v", card)
	}

	// A new icon is downloaded again, a banner that is gone disappears
	fake.UpdateGuild(testGuildID, func(guild *discordtest.Guild) { guild.IconHash, guild.BannerHash = testOtherIconHash, "" })
	service.RefreshServerCard(ctx)
	if got := countRequests(fake, http.MethodGet, "/cdn/icons/"); got != 2 {
		t.Errorf("icon downloaded %d times after a new icon, want 2", got)
	}
	card = service.ServerCard(nil)
	if card == nil || card.IconURL != "/discord/server-icon/"+testOtherIconHash || card.BannerURL != "" {
		t.Errorf("card after the images changed = %+v", card)
	}

	// An image that cannot be downloaded: the card shows without it and says so
	fake.UpdateGuild(testGuildID, func(guild *discordtest.Guild) { guild.IconHash = testIconHash })
	service.SetCDNBaseURL(fake.URL() + "/nowhere")
	service.RefreshServerCard(ctx)
	if card = service.ServerCard(nil); card == nil || card.IconURL != "" {
		t.Errorf("card with a failing icon download = %+v, want a card without icon", card)
	}
	if got := service.ServerCardStatus().Problem; got != ServerCardProblemImages {
		t.Errorf("problem = %q, want %q", got, ServerCardProblemImages)
	}
}

// TestRefreshServerCardFailures checks what a refresh does when Discord does not answer (the last
// state stays), when the bot cannot see the server any more (the card goes) and when the card or
// the connection is switched off (the card goes at once, without a refresh).
func TestRefreshServerCardFailures(t *testing.T) {
	fake := newTestFake(t)
	fake.UpdateGuild(testGuildID, func(guild *discordtest.Guild) { guild.VanityURLCode = testVanityCode })
	service := newCardService(t, fake)
	ctx := context.Background()

	service.RefreshServerCard(ctx)
	if service.ServerCard(nil) == nil {
		t.Fatal("no card after the first refresh")
	}

	// 1. Discord rate limits: the card stays with the old state, the status reports it
	fake.RateLimitNextRequest(time.Hour)
	service.RefreshServerCard(ctx)
	if service.ServerCard(nil) == nil || service.ServerCardStatus().Problem != ServerCardProblemUnreachable {
		t.Errorf("after an unreachable Discord: card %v, problem %q", service.ServerCard(nil), service.ServerCardStatus().Problem)
	}

	// 2. Switched off: gone at once, before any refresh
	service.settings.IsServerCardEnabled = false
	if service.ServerCard(nil) != nil {
		t.Error("the card shows although it is switched off")
	}
	service.settings.IsServerCardEnabled = true
	service.settings.IsEnabled = false
	if service.ServerCard(nil) != nil {
		t.Error("the card shows although the connection is off")
	}
	service.settings.IsEnabled = true

	// 3. Another server chosen: nothing of the old one
	service.settings.GuildID = "299999999999999999"
	if service.ServerCard(nil) != nil {
		t.Error("the card of the old server shows after choosing another one")
	}
	service.settings.GuildID = testGuildID

	// 4. The bot does not see the server any more (here: a rejected token): the card is dropped
	service.settings.BotToken = "revoked-token"
	service.RefreshServerCard(ctx)
	if service.ServerCard(nil) != nil || service.ServerCardStatus().Problem != ServerCardProblemServerUnavailable {
		t.Errorf("after losing the server: card %v, problem %q", service.ServerCard(nil), service.ServerCardStatus().Problem)
	}
}
