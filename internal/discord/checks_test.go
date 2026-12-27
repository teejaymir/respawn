package discord

import (
	"context"
	"slices"
	"testing"
	"time"

	"respawn/internal/discord/discordtest"
)

// checkStates returns "key=state" for each item, in order.
func checkStates(checks []Check) []string {
	states := make([]string, 0, len(checks))
	for _, check := range checks {
		states = append(states, check.Key+"="+check.State)
	}
	return states
}

// findCheck returns the item with key, or fails.
func findCheck(t *testing.T, checks []Check, key string) Check {
	t.Helper()
	index := slices.IndexFunc(checks, func(check Check) bool { return check.Key == key })
	if index < 0 {
		t.Fatalf("check %q missing in %v", key, checkStates(checks))
	}
	return checks[index]
}

// TestRunChecksWithoutSetup checks that an empty setup skips everything and asks nobody.
func TestRunChecksWithoutSetup(t *testing.T) {
	service := newTestService(t, "http://127.0.0.1:1", newTestBox(t))
	want := []string{"bot_token=skipped", "intent=skipped", "guild=skipped", "permissions=skipped", "role_hierarchy=skipped",
		"client_secret=skipped", "redirect_uri=skipped", "gateway=skipped"}
	if got := checkStates(service.RunChecks(context.Background())); !slices.Equal(got, want) {
		t.Errorf("checks = %v, want %v", got, want)
	}
}

// TestRunChecksComplete checks a fully working setup and the names reported.
func TestRunChecksComplete(t *testing.T) {
	fake := newTestFake(t)
	application := fake.Application()
	application.Flags = ApplicationFlagGatewayGuildMembersLimited
	application.RedirectURIs = []string{"https://lan.example.org/account/discord/callback"}
	fake.SetApplication(application)
	// The bot's role "Orga" has Manage Roles plus bit 0 and @everyone View Channel; add the rest
	fake.AddGuild(discordtest.Guild{
		ID: testGuildID, Name: "LAN", OwnerID: testOwnerID,
		Roles: []discordtest.Role{
			{ID: testGuildID, Name: "@everyone", Permissions: uint64(PermissionViewChannel)},
			{ID: testRoleID, Name: "Bot", Position: 3, Permissions: uint64(RequiredPermissions)},
		},
		Members: []discordtest.Member{
			{UserID: discordtest.DefaultApplicationID, Username: "RespawnBot", IsBot: true, RoleIDs: []string{testRoleID}},
		},
		Channels: []discordtest.Channel{{ID: testChannelID, Name: "ankuendigungen", Type: ChannelTypeGuildText}},
	})
	service := newFakeService(t, fake)
	service.settings.ClientSecret = discordtest.DefaultClientSecret
	service.publicURL = func() string { return "https://lan.example.org" }
	service.settings.AnnouncementChannelID = testChannelID

	checks := service.RunChecks(context.Background())
	want := []string{"bot_token=ok", "intent=ok", "guild=ok", "permissions=ok", "role_hierarchy=skipped", "client_secret=ok",
		"redirect_uri=ok", "channel=ok", "gateway=skipped"}
	if got := checkStates(checks); !slices.Equal(got, want) {
		t.Fatalf("checks = %v, want %v", got, want)
	}
	if got := findCheck(t, checks, CheckBotToken).Name; got != "RespawnBot" {
		t.Errorf("bot name = %q", got)
	}
	if got := findCheck(t, checks, CheckGuild).Name; got != "LAN" {
		t.Errorf("guild name = %q", got)
	}
	if got := findCheck(t, checks, CheckChannel).Name; got != "ankuendigungen" {
		t.Errorf("channel name = %q", got)
	}
}

// TestRunChecksProblems checks the failed items: intent off, missing permissions, wrong
// secret, redirect not entered and a channel the bot may not write into.
func TestRunChecksProblems(t *testing.T) {
	fake := newTestFake(t) // bot role: Manage Roles + Create Invite (+ bit 62); @everyone: View Channel
	application := fake.Application()
	application.Flags = ApplicationFlagGatewayPresenceLimited
	application.ClientSecret = "other-secret"
	fake.SetApplication(application) // RedirectURIs stays an empty list
	service := newFakeService(t, fake)
	service.settings.ClientSecret = discordtest.DefaultClientSecret
	service.publicURL = func() string { return "https://lan.example.org" }
	service.settings.AnnouncementChannelID = testChannelID // @everyone may not send there

	checks := service.RunChecks(context.Background())
	want := []string{"bot_token=ok", "intent=failed", "guild=ok", "permissions=failed", "role_hierarchy=skipped", "client_secret=failed",
		"redirect_uri=failed", "channel=failed", "gateway=skipped"}
	if got := checkStates(checks); !slices.Equal(got, want) {
		t.Fatalf("checks = %v, want %v", got, want)
	}
	if !findCheck(t, checks, CheckIntent).CanEnableIntent {
		t.Error("intent off but CanEnableIntent false")
	}
	if got := findCheck(t, checks, CheckPermissions).MissingPermissions; !slices.Equal(got,
		[]string{"send_messages", "embed_links", "manage_nicknames"}) {
		t.Errorf("missing guild permissions = %v", got)
	}
	if got := findCheck(t, checks, CheckChannel).MissingPermissions; !slices.Equal(got, []string{"send_messages", "embed_links"}) {
		t.Errorf("missing channel permissions = %v", got)
	}

	// Without the redirect field Discord's answer cannot tell: unknown
	application.RedirectURIs = nil
	fake.SetApplication(application)
	if got := findCheck(t, service.RunChecks(context.Background()), CheckRedirectURI).State; got != CheckUnknown {
		t.Errorf("redirect without field = %q, want unknown", got)
	}
}

// TestRunChecksBotProblems checks a rejected token (dependent items skipped), a server
// without the bot (failed) and a rate-limited Discord (unknown).
func TestRunChecksBotProblems(t *testing.T) {
	fake := newTestFake(t)
	service := newFakeService(t, fake)

	// Rejected token: the items that need the bot are skipped
	service.settings.BotToken = "revoked-token"
	want := []string{"bot_token=failed", "intent=skipped", "guild=skipped", "permissions=skipped", "role_hierarchy=skipped",
		"client_secret=skipped", "redirect_uri=skipped", "gateway=skipped"}
	if got := checkStates(service.RunChecks(context.Background())); !slices.Equal(got, want) {
		t.Errorf("revoked token: checks = %v, want %v", got, want)
	}

	// A server the bot is not on
	service.settings.BotToken = discordtest.DefaultBotToken
	service.settings.GuildID = "299999999999999999"
	checks := service.RunChecks(context.Background())
	if got := findCheck(t, checks, CheckGuild).State + "|" + findCheck(t, checks, CheckPermissions).State; got != "failed|skipped" {
		t.Errorf("foreign guild: guild|permissions = %s", got)
	}

	// Discord rate limits longer than the client waits: unknown, and so is everything after it
	fake.RateLimitNextRequest(time.Minute)
	checks = service.RunChecks(context.Background())
	if got := findCheck(t, checks, CheckBotToken).State + "|" + findCheck(t, checks, CheckGuild).State; got != "unknown|unknown" {
		t.Errorf("rate limited: bot|guild = %s", got)
	}
}

// TestMentionCheck checks the item for the role mentioned in ticket posts: gone → failed,
// mentionable or the bot may mention every role → ok, otherwise a warning.
func TestMentionCheck(t *testing.T) {
	guild := Guild{ID: "100000000000000001", Roles: []Role{
		{ID: "100000000000000001", Name: "@everyone"},
		{ID: "100000000000000002", Name: "Orga", IsMentionable: true},
		{ID: "100000000000000003", Name: "Support"},
	}}
	cases := []struct {
		name        string
		roleID      string
		memberState string
		permissions PermissionBits
		wantState   string
	}{
		{name: "mentionable", roleID: "100000000000000002", memberState: CheckOK, wantState: CheckOK},
		{name: "not mentionable", roleID: "100000000000000003", memberState: CheckOK, wantState: CheckWarning},
		{name: "bot may mention every role", roleID: "100000000000000003", memberState: CheckOK,
			permissions: PermissionMentionEveryone, wantState: CheckOK},
		{name: "role gone", roleID: "100000000000000009", memberState: CheckOK, wantState: CheckFailed},
		{name: "@everyone", roleID: "100000000000000001", memberState: CheckOK, wantState: CheckFailed},
		{name: "missing permissions do not hide the roles", roleID: "100000000000000002", memberState: CheckFailed, wantState: CheckOK},
		{name: "server unknown", roleID: "100000000000000002", memberState: CheckUnknown, wantState: CheckUnknown},
		{name: "no server", roleID: "100000000000000002", memberState: CheckSkipped, wantState: CheckSkipped},
	}
	for _, testCase := range cases {
		if got := mentionCheckFor(CheckNewsMention, testCase.roleID, guild, testCase.memberState, testCase.permissions); got.State != testCase.wantState || got.Key != CheckNewsMention {
			t.Errorf("%s: state %q key %q, want %q / %q", testCase.name, got.State, got.Key, testCase.wantState, CheckNewsMention)
		}
	}
}

// TestRunChecksInviteChannel checks the item of the server card's invite channel: absent while the
// card is off, ok in a channel where the bot may create invites, failed in one where it may not
// or that is gone.
func TestRunChecksInviteChannel(t *testing.T) {
	fake := newTestFake(t)
	service := newFakeService(t, fake)
	service.settings.InviteChannelID = testChannelID

	// 1. Card off: the invite channel is not looked at
	if checks := service.RunChecks(context.Background()); slices.ContainsFunc(checks, func(check Check) bool { return check.Key == CheckInviteChannel }) {
		t.Error("the invite channel is checked although the card is off")
	}

	// 2. Card on, the bot has "create invite" and "view channel" there
	service.settings.IsServerCardEnabled = true
	check := findCheck(t, service.RunChecks(context.Background()), CheckInviteChannel)
	if check.State != CheckOK || check.Name != "announcements" {
		t.Errorf("invite channel check = %+v, want ok", check)
	}

	// 3. The channel denies invites to the bot
	fake.AddChannel(testGuildID, discordtest.Channel{ID: testChannelID, Name: "announcements", Type: ChannelTypeGuildText,
		Overwrites: []discordtest.Overwrite{{ID: discordtest.DefaultApplicationID, Type: OverwriteTypeMember, Deny: uint64(PermissionCreateInstantInvite)}}})
	check = findCheck(t, service.RunChecks(context.Background()), CheckInviteChannel)
	if check.State != CheckFailed || !slices.Equal(check.MissingPermissions, []string{"create_instant_invite"}) {
		t.Errorf("invite channel check without permission = %+v", check)
	}

	// 4. The channel is gone
	service.settings.InviteChannelID = "499999999999999999"
	if check = findCheck(t, service.RunChecks(context.Background()), CheckInviteChannel); check.State != CheckFailed || len(check.MissingPermissions) != 0 {
		t.Errorf("invite channel check of a missing channel = %+v", check)
	}
}
