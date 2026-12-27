package discord

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"respawn/internal/discord/discordtest"
)

// TestClientGuildProfile checks the server profile: counts only with with_counts, hashes and
// codes that look wrong are dropped, a server the bot is not on is ErrNotFound.
func TestClientGuildProfile(t *testing.T) {
	fake := newTestFake(t)
	client := newFakeClient(fake, discordtest.DefaultBotToken)
	ctx := context.Background()
	fake.UpdateGuild(testGuildID, func(guild *discordtest.Guild) {
		guild.IconHash, guild.BannerHash, guild.VanityURLCode = testIconHash, testBannerHash, testVanityCode
		guild.MemberCount, guild.OnlineCount = 318, 42
	})

	profile, err := client.GuildProfile(ctx, testGuildID)
	if err != nil {
		t.Fatal(err)
	}
	want := GuildProfile{ID: testGuildID, Name: "LAN", IconHash: testIconHash, BannerHash: testBannerHash,
		VanityURLCode: testVanityCode, MemberCount: 318, OnlineCount: 42}
	if profile != want {
		t.Errorf("GuildProfile = %+v, want %+v", profile, want)
	}
	// The counts need ?with_counts=true
	var hasCountsQuery bool
	for _, request := range fake.Requests() {
		if request.Path == "/api/v10/guilds/"+testGuildID && request.Query == "with_counts=true" {
			hasCountsQuery = true
		}
	}
	if !hasCountsQuery {
		t.Error("GuildProfile did not ask for with_counts=true")
	}

	// A hash that is no hash must never reach a CDN path
	fake.UpdateGuild(testGuildID, func(guild *discordtest.Guild) {
		guild.IconHash, guild.BannerHash, guild.VanityURLCode = "../../etc/passwd", "XYZ", "bad code!"
	})
	profile, err = client.GuildProfile(ctx, testGuildID)
	if err != nil || profile.IconHash != "" || profile.BannerHash != "" || profile.VanityURLCode != "" {
		t.Errorf("GuildProfile with odd values = %+v, %v; want them dropped", profile, err)
	}

	if _, err := client.GuildProfile(ctx, "299999999999999999"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GuildProfile of a foreign server: %v, want ErrNotFound", err)
	}
}

// TestClientInvites checks creating an invite (unique=false returns the existing one), asking
// whether it still exists and the bot lacking the permission.
func TestClientInvites(t *testing.T) {
	fake := newTestFake(t)
	client := newFakeClient(fake, discordtest.DefaultBotToken)
	ctx := context.Background()

	first, err := client.CreateChannelInvite(ctx, testChannelID)
	if err != nil || first == "" {
		t.Fatalf("CreateChannelInvite = %q, %v", first, err)
	}
	if second, err := client.CreateChannelInvite(ctx, testChannelID); err != nil || second != first {
		t.Errorf("second CreateChannelInvite = %q, %v; want the existing %q", second, err, first)
	}
	if got := len(fake.Invites(testGuildID)); got != 1 {
		t.Errorf("%d invites after asking twice, want 1", got)
	}

	if guildID, err := client.InviteGuildID(ctx, first); err != nil || guildID != testGuildID {
		t.Errorf("InviteGuildID = %q, %v; want %q", guildID, err, testGuildID)
	}
	fake.DeleteInvite(first)
	if _, err := client.InviteGuildID(ctx, first); !errors.Is(err, ErrNotFound) {
		t.Errorf("InviteGuildID after revoking: %v, want ErrNotFound", err)
	}

	if _, err := client.CreateChannelInvite(ctx, "499999999999999999"); !errors.Is(err, ErrNotFound) {
		t.Errorf("CreateChannelInvite in an unknown channel: %v, want ErrNotFound", err)
	}
	// A role without "create invite" (bit 0)
	fake.AddRole(testGuildID, discordtest.Role{ID: testRoleID, Name: "Orga", Position: 3, Permissions: uint64(PermissionManageRoles)})
	if _, err := client.CreateChannelInvite(ctx, testChannelID); !errors.Is(err, ErrForbidden) {
		t.Errorf("CreateChannelInvite without permission: %v, want ErrForbidden", err)
	}
}

// TestClientDownloadImage checks the CDN download: a PNG passes, a missing image is
// ErrNotFound, anything that is not a PNG and anything too large is refused.
func TestClientDownloadImage(t *testing.T) {
	fake := newTestFake(t)
	fake.UpdateGuild(testGuildID, func(guild *discordtest.Guild) { guild.IconHash = testIconHash })
	client := newFakeClient(fake, discordtest.DefaultBotToken)
	ctx := context.Background()

	data, err := client.DownloadImage(ctx, fake.CDNURL()+"/icons/"+testGuildID+"/"+testIconHash+".png?size=128")
	if err != nil || !slices.Equal(data, discordtest.IconPNG()) {
		t.Errorf("DownloadImage = %d bytes, %v; want the fake's icon", len(data), err)
	}
	if _, err := client.DownloadImage(ctx, fake.CDNURL()+"/icons/"+testGuildID+"/"+testOtherIconHash+".png"); !errors.Is(err, ErrNotFound) {
		t.Errorf("DownloadImage of an unknown image: %v, want ErrNotFound", err)
	}

	// Content that is no PNG, and content over the limit
	notPNG := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html>not an image</html>"))
	}))
	defer notPNG.Close()
	if _, err := client.DownloadImage(ctx, notPNG.URL); !errors.Is(err, ErrUnavailable) {
		t.Errorf("DownloadImage of a page: %v, want ErrUnavailable", err)
	}
	tooLarge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(discordtest.IconPNG())
		_, _ = w.Write(make([]byte, maxServerImageBytes))
	}))
	defer tooLarge.Close()
	if _, err := client.DownloadImage(ctx, tooLarge.URL); !errors.Is(err, ErrUnavailable) {
		t.Errorf("DownloadImage over the limit: %v, want ErrUnavailable", err)
	}
}
