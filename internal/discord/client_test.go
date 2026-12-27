package discord

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"respawn/internal/discord/discordtest"
)

// IDs of the test guild.
const (
	testGuildID   = "200000000000000002"
	testOwnerID   = "300000000000000003"
	testChannelID = "400000000000000004"
	testVoiceID   = "400000000000000005"
	testRoleID    = "500000000000000005"
	testMemberID  = "600000000000000006"
)

// hugePermissions does not fit into a float64 without losing bits: it proves the
// bitfields travel as strings.
const hugePermissions = uint64(1)<<62 | uint64(PermissionManageRoles) | 1

// newTestFake starts a fake Discord with one guild: @everyone, one role with huge
// permissions, the bot and another member, a text and a voice channel.
func newTestFake(t *testing.T) *discordtest.Server {
	t.Helper()
	fake := discordtest.NewServer()
	t.Cleanup(fake.Close)
	fake.AddGuild(discordtest.Guild{
		ID: testGuildID, Name: "LAN", OwnerID: testOwnerID,
		Roles: []discordtest.Role{
			{ID: testGuildID, Name: "@everyone", Permissions: uint64(PermissionViewChannel)},
			{ID: testRoleID, Name: "Orga", Position: 3, Permissions: hugePermissions},
		},
		Members: []discordtest.Member{
			{UserID: discordtest.DefaultApplicationID, Username: "RespawnBot", IsBot: true, RoleIDs: []string{testRoleID}},
			{UserID: testMemberID, Username: "anna", Nick: "Anna"},
		},
		Channels: []discordtest.Channel{
			{ID: testChannelID, Name: "announcements", Type: ChannelTypeGuildText, Overwrites: []discordtest.Overwrite{
				{ID: testGuildID, Type: OverwriteTypeRole, Deny: uint64(PermissionSendMessages)},
				{ID: testMemberID, Type: OverwriteTypeMember, Allow: hugePermissions},
			}},
			{ID: testVoiceID, Name: "voice", Type: 2},
		},
	})
	return fake
}

// newFakeClient returns a client with the fake's bot token.
func newFakeClient(fake *discordtest.Server, botToken string) *Client {
	return NewClient(fake.URL(), botToken)
}

// TestClientBotAndApplication checks the bot user, the application and the request paths.
func TestClientBotAndApplication(t *testing.T) {
	fake := newTestFake(t)
	client := newFakeClient(fake, discordtest.DefaultBotToken)
	ctx := context.Background()

	user, err := client.CurrentUser(ctx)
	if err != nil || user.ID != discordtest.DefaultApplicationID || user.Username != "RespawnBot" || !user.IsBot {
		t.Fatalf("CurrentUser = %+v, %v", user, err)
	}
	application, err := client.CurrentApplication(ctx)
	if err != nil || application.ID != discordtest.DefaultApplicationID || !application.HasRedirectURIs {
		t.Fatalf("CurrentApplication = %+v, %v", application, err)
	}

	// Without redirect_uris in the answer the client must say so
	fake.SetApplication(discordtest.Application{ID: discordtest.DefaultApplicationID, Name: "Respawn-Test"})
	if application, err = client.CurrentApplication(ctx); err != nil || application.HasRedirectURIs {
		t.Errorf("CurrentApplication without redirects = %+v, %v", application, err)
	}

	paths := []string{}
	for _, request := range fake.Requests() {
		paths = append(paths, request.Method+" "+request.Path)
	}
	want := []string{"GET /api/v10/users/@me", "GET /api/v10/applications/@me", "GET /api/v10/applications/@me"}
	if !slices.Equal(paths, want) {
		t.Errorf("requests = %v, want %v", paths, want)
	}
}

// TestClientInvalidToken checks that 401 becomes ErrInvalidToken inside an *APIError.
func TestClientInvalidToken(t *testing.T) {
	fake := newTestFake(t)
	_, err := newFakeClient(fake, "wrong-token").CurrentUser(context.Background())
	var apiError *APIError
	if !errors.Is(err, ErrInvalidToken) || !errors.As(err, &apiError) || apiError.Status != http.StatusUnauthorized {
		t.Errorf("error = %v, want ErrInvalidToken with status 401", err)
	}

	// A new token on the fake: the old one stops working, the new one works
	fake.SetBot(discordtest.Bot{ID: discordtest.DefaultApplicationID, Username: "OtherBot", Token: "new-token"})
	if _, err := newFakeClient(fake, discordtest.DefaultBotToken).CurrentUser(context.Background()); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("old token: %v", err)
	}
	if user, err := newFakeClient(fake, "new-token").CurrentUser(context.Background()); err != nil || user.Username != "OtherBot" {
		t.Errorf("new token: %+v, %v", user, err)
	}
}

// TestClientNotFound checks 404 with Discord's error codes.
func TestClientNotFound(t *testing.T) {
	fake := newTestFake(t)
	client := newFakeClient(fake, discordtest.DefaultBotToken)

	_, err := client.Guild(context.Background(), "299999999999999999")
	var apiError *APIError
	if !errors.Is(err, ErrNotFound) || !errors.As(err, &apiError) || apiError.Code != 10004 {
		t.Errorf("unknown guild: %v", err)
	}
	if _, err := client.GuildMember(context.Background(), testGuildID, "699999999999999999"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown member: %v", err)
	}
}

// TestClientRateLimit checks one retry after a short wait and giving up on a long one.
func TestClientRateLimit(t *testing.T) {
	fake := newTestFake(t)
	client := newFakeClient(fake, discordtest.DefaultBotToken)

	fake.RateLimitNextRequest(20 * time.Millisecond)
	if _, err := client.BotGuilds(context.Background()); err != nil {
		t.Fatalf("short rate limit: %v", err)
	}
	if count := len(fake.Requests()); count != 2 {
		t.Errorf("requests after short rate limit = %d, want 2", count)
	}

	fake.RateLimitNextRequest(30 * time.Second)
	started := time.Now()
	_, err := client.BotGuilds(context.Background())
	if !errors.Is(err, ErrRateLimited) {
		t.Errorf("long rate limit: %v, want ErrRateLimited", err)
	}
	if time.Since(started) > 2*time.Second {
		t.Error("client waited for a long rate limit")
	}
	if count := len(fake.Requests()); count != 3 {
		t.Errorf("requests after long rate limit = %d, want 3", count)
	}
}

// TestEnableGuildMembersIntent checks that the other limited flags stay on and no
// non-editable flag is sent (the fake answers 400 to that).
func TestEnableGuildMembersIntent(t *testing.T) {
	fake := newTestFake(t)
	otherFlag := uint64(1) << 23 // APPLICATION_COMMAND_BADGE: set by Discord, not editable
	fake.SetApplication(discordtest.Application{ID: discordtest.DefaultApplicationID, Name: "Respawn-Test",
		Flags: ApplicationFlagGatewayPresenceLimited | ApplicationFlagGatewayMessageContentLimited | otherFlag})
	client := newFakeClient(fake, discordtest.DefaultBotToken)

	application, _ := client.CurrentApplication(context.Background())
	if HasGuildMembersIntent(application.Flags) {
		t.Fatal("intent reported before switching it on")
	}
	if err := client.EnableGuildMembersIntent(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := ApplicationFlagGatewayPresenceLimited | ApplicationFlagGatewayMessageContentLimited | otherFlag |
		ApplicationFlagGatewayGuildMembersLimited
	if flags := fake.Application().Flags; flags != want || !HasGuildMembersIntent(flags) {
		t.Errorf("flags = %b, want %b", flags, want)
	}
	if !HasGuildMembersIntent(ApplicationFlagGatewayGuildMembers) {
		t.Error("verified intent not recognised")
	}
}

// TestVerifyClientSecret checks the client-credentials request.
func TestVerifyClientSecret(t *testing.T) {
	fake := newTestFake(t)
	client := newFakeClient(fake, "")
	if err := client.VerifyClientSecret(context.Background(), discordtest.DefaultApplicationID, discordtest.DefaultClientSecret); err != nil {
		t.Errorf("valid secret: %v", err)
	}
	if err := client.VerifyClientSecret(context.Background(), discordtest.DefaultApplicationID, "wrong"); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("wrong secret: %v, want ErrInvalidToken", err)
	}
}

// ---------- Service against the fake (stops before the database) ----------

// newFakeService returns a service whose settings already hold the bot token and the guild.
func newFakeService(t *testing.T, fake *discordtest.Server) *Service {
	t.Helper()
	service := newTestService(t, fake.URL(), newTestBox(t))
	service.settings = Settings{BotToken: discordtest.DefaultBotToken, ApplicationID: discordtest.DefaultApplicationID,
		GuildID: testGuildID}
	return service
}

// TestServiceChecksWithDiscord checks the field errors that need Discord's answer.
func TestServiceChecksWithDiscord(t *testing.T) {
	fake := newTestFake(t)
	service := newFakeService(t, fake)
	ctx := context.Background()

	err := service.UpdateBot(ctx, testActor, BotInput{BotToken: "wrong-token"})
	if got := validationFields(t, err); !slices.Equal(got, []string{"bot_token"}) {
		t.Errorf("UpdateBot with rejected token: %v", got)
	}
	if got := validationFields(t, service.UpdateGuild(ctx, testActor, GuildInput{GuildID: "299999999999999999"})); !slices.Equal(got, []string{"guild_id"}) {
		t.Errorf("UpdateGuild with foreign guild: %v", got)
	}
	if got := validationFields(t, service.UpdateLogin(ctx, testActor, LoginInput{ClientSecret: "wrong"})); !slices.Equal(got, []string{"client_secret"}) {
		t.Errorf("UpdateLogin with rejected secret: %v", got)
	}
	for _, channelID := range []string{testVoiceID, "499999999999999999"} {
		if got := validationFields(t, service.UpdateOptions(ctx, testActor, Options{AnnouncementChannelID: channelID})); !slices.Equal(got, []string{"announcement_channel_id"}) {
			t.Errorf("UpdateOptions with channel %s: %v", channelID, got)
		}
	}
}
