package discord

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"respawn/internal/discord/discordtest"
)

// TestClientGuildData checks servers, roles, members and channels, permissions as exact strings.
func TestClientGuildData(t *testing.T) {
	fake := newTestFake(t)
	client := newFakeClient(fake, discordtest.DefaultBotToken)
	ctx := context.Background()

	guilds, err := client.BotGuilds(ctx)
	if err != nil || !slices.Equal(guilds, []GuildSummary{{ID: testGuildID, Name: "LAN"}}) {
		t.Errorf("BotGuilds = %+v, %v", guilds, err)
	}

	guild, err := client.Guild(ctx, testGuildID)
	if err != nil || guild.OwnerID != testOwnerID || len(guild.Roles) != 2 {
		t.Fatalf("Guild = %+v, %v", guild, err)
	}
	roles, err := client.GuildRoles(ctx, testGuildID)
	if err != nil || len(roles) != 2 || roles[1].Permissions != PermissionBits(hugePermissions) || roles[1].Position != 3 {
		t.Errorf("GuildRoles = %+v, %v", roles, err)
	}

	member, err := client.GuildMember(ctx, testGuildID, testMemberID)
	if err != nil || member.UserID != testMemberID || member.Nick != "Anna" || len(member.RoleIDs) != 0 {
		t.Errorf("GuildMember = %+v, %v", member, err)
	}
	bot, err := client.GuildMember(ctx, testGuildID, discordtest.DefaultApplicationID)
	if err != nil || bot.Nick != "" || !slices.Equal(bot.RoleIDs, []string{testRoleID}) {
		t.Errorf("bot member = %+v, %v", bot, err)
	}

	channels, err := client.GuildChannels(ctx, testGuildID)
	if err != nil || len(channels) != 2 {
		t.Fatalf("GuildChannels = %+v, %v", channels, err)
	}
	overwrites := channels[0].PermissionOverwrites
	if len(overwrites) != 2 || overwrites[0].Deny != PermissionSendMessages || overwrites[1].Allow != PermissionBits(hugePermissions) ||
		overwrites[1].Type != OverwriteTypeMember {
		t.Errorf("overwrites = %+v", overwrites)
	}
}

// newHierarchyFake starts a fake whose test guild has the roles of hierarchyRoles, the bot
// with its managed role (Manage Roles + Manage Nicknames) and three members.
func newHierarchyFake(t *testing.T) *discordtest.Server {
	t.Helper()
	fake := newTestFake(t)
	var roles []discordtest.Role
	for _, role := range hierarchyRoles() {
		roles = append(roles, discordtest.Role{ID: role.ID, Name: role.Name, Position: role.Position,
			Permissions: uint64(role.Permissions), IsManaged: role.IsManaged})
	}
	roles[2].Permissions = uint64(PermissionManageRoles | PermissionManageNicknames)
	fake.AddGuild(discordtest.Guild{ID: testGuildID, Name: "LAN", OwnerID: testOwnerID, Roles: roles,
		Members: []discordtest.Member{
			{UserID: discordtest.DefaultApplicationID, Username: "RespawnBot", IsBot: true, RoleIDs: []string{testBotRoleID}},
			{UserID: testMemberID, Username: "anna", RoleIDs: []string{testLowRoleID}},
			{UserID: testOwnerID, Username: "owner"},
		}})
	fake.AddMember(testGuildID, discordtest.Member{UserID: "600000000000000007", Username: "chef", RoleIDs: []string{testHighRoleID}})
	return fake
}

// TestClientCreateGuildRole checks the request body and that the new role lands at position 1.
func TestClientCreateGuildRole(t *testing.T) {
	fake := newHierarchyFake(t)
	client := newFakeClient(fake, discordtest.DefaultBotToken)

	role, err := client.CreateGuildRole(context.Background(), testGuildID, "Orga")
	if err != nil || !IsSnowflake(role.ID) || role.Name != "Orga" || role.Position != 1 || role.Permissions != 0 || role.IsManaged {
		t.Fatalf("CreateGuildRole = %+v, %v", role, err)
	}
	requests := fake.Requests()
	if last := requests[len(requests)-1]; last.Method != "POST" || last.Body != `{"mentionable":false,"name":"Orga","permissions":"0"}` {
		t.Errorf("request = %+v", last)
	}
	positions := map[string]int{}
	for _, fakeRole := range fake.GuildRoles(testGuildID) {
		positions[fakeRole.ID] = fakeRole.Position
	}
	if positions[testGuildID] != 0 || positions[testBoostRoleID] != 2 || positions[testBotRoleID] != 6 || positions[role.ID] != 1 {
		t.Errorf("positions after create = %v", positions)
	}

	// Without Manage Roles: 403
	fake.AddRole(testGuildID, discordtest.Role{ID: testBotRoleID, Name: "RespawnBot", Position: 6, IsManaged: true})
	if _, err := client.CreateGuildRole(context.Background(), testGuildID, "Orga"); !errors.Is(err, ErrForbidden) {
		t.Errorf("without Manage Roles: %v", err)
	}
}

// TestClientListGuildMembers checks paging over more than 1000 members.
func TestClientListGuildMembers(t *testing.T) {
	fake := newHierarchyFake(t) // bot, anna, owner, chef
	for i := range 1500 {
		fake.AddMember(testGuildID, discordtest.Member{UserID: fmt.Sprintf("61%016d", i), Username: fmt.Sprintf("member%d", i)})
	}
	client := newFakeClient(fake, discordtest.DefaultBotToken)

	members, err := client.ListGuildMembers(context.Background(), testGuildID)
	if err != nil || len(members) != 1504 {
		t.Fatalf("ListGuildMembers = %d members, %v", len(members), err)
	}
	seen := map[string]bool{}
	for _, member := range members {
		seen[member.UserID] = true
	}
	if len(seen) != 1504 {
		t.Errorf("distinct members = %d", len(seen))
	}
	if members[0].UserID != discordtest.DefaultApplicationID || !members[0].IsBot || members[0].Username != "RespawnBot" {
		t.Errorf("first member = %+v", members[0])
	}
	var pages int
	for _, request := range fake.Requests() {
		if request.Method == "GET" && request.Path == "/api/v10/guilds/"+testGuildID+"/members" {
			pages++
		}
	}
	if pages != 2 {
		t.Errorf("pages requested = %d, want 2", pages)
	}
}

// TestClientMemberRoles checks giving and taking roles with Discord's hierarchy rules.
func TestClientMemberRoles(t *testing.T) {
	fake := newHierarchyFake(t)
	client := newFakeClient(fake, discordtest.DefaultBotToken)
	ctx := context.Background()

	if err := client.AddMemberRole(ctx, testGuildID, testMemberID, testAdminRoleID); err != nil {
		t.Fatalf("add below the bot: %v", err)
	}
	if member, _ := fake.GuildMember(testGuildID, testMemberID); !slices.Equal(member.RoleIDs, []string{testLowRoleID, testAdminRoleID}) {
		t.Errorf("roles after add = %v", member.RoleIDs)
	}
	if err := client.RemoveMemberRole(ctx, testGuildID, testMemberID, testLowRoleID); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if member, _ := fake.GuildMember(testGuildID, testMemberID); !slices.Equal(member.RoleIDs, []string{testAdminRoleID}) {
		t.Errorf("roles after remove = %v", member.RoleIDs)
	}

	// Above or at the bot's role, managed, unknown role or member
	for _, roleID := range []string{testHighRoleID, testBotRoleID, testBoostRoleID} {
		var apiError *APIError
		if err := client.AddMemberRole(ctx, testGuildID, testMemberID, roleID); !errors.Is(err, ErrForbidden) ||
			!errors.As(err, &apiError) || apiError.Code != 50013 {
			t.Errorf("add %s: %v, want 403 code 50013", roleID, err)
		}
	}
	// Dragged below the bot in Discord, the role can be given; roles set by hand can be taken
	fake.SetRolePosition(testGuildID, testHighRoleID, 4)
	if err := client.AddMemberRole(ctx, testGuildID, testMemberID, testHighRoleID); err != nil {
		t.Errorf("add after moving the role below the bot: %v", err)
	}
	fake.SetMemberRoles(testGuildID, testMemberID, []string{testLowRoleID})
	if err := client.RemoveMemberRole(ctx, testGuildID, testMemberID, testLowRoleID); err != nil {
		t.Errorf("remove a role set by hand: %v", err)
	}
	if member, _ := fake.GuildMember(testGuildID, testMemberID); len(member.RoleIDs) != 0 {
		t.Errorf("roles after removing the hand-set role = %v", member.RoleIDs)
	}
	if err := client.RemoveMemberRole(ctx, testGuildID, testMemberID, "519999999999999999"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown role: %v", err)
	}
	if err := client.AddMemberRole(ctx, testGuildID, "699999999999999999", testLowRoleID); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown member: %v", err)
	}

	// The bot loses Manage Roles: nothing goes any more
	fake.AddRole(testGuildID, discordtest.Role{ID: testBotRoleID, Name: "RespawnBot", Position: 5, IsManaged: true})
	if err := client.AddMemberRole(ctx, testGuildID, testMemberID, testLowRoleID); !errors.Is(err, ErrForbidden) {
		t.Errorf("without Manage Roles: %v", err)
	}
}

// TestClientSetMemberNick checks setting and resetting (null) and the members the bot may
// not rename.
func TestClientSetMemberNick(t *testing.T) {
	fake := newHierarchyFake(t)
	client := newFakeClient(fake, discordtest.DefaultBotToken)
	ctx := context.Background()

	if err := client.SetMemberNick(ctx, testGuildID, testMemberID, "Anna"); err != nil {
		t.Fatal(err)
	}
	if member, _ := fake.GuildMember(testGuildID, testMemberID); member.Nick != "Anna" {
		t.Errorf("nick = %q", member.Nick)
	}
	if err := client.SetMemberNick(ctx, testGuildID, testMemberID, ""); err != nil {
		t.Fatal(err)
	}
	requests := fake.Requests()
	if last := requests[len(requests)-1]; last.Method != "PATCH" || last.Body != `{"nick":null}` {
		t.Errorf("reset request = %+v", last)
	}
	if member, _ := fake.GuildMember(testGuildID, testMemberID); member.Nick != "" {
		t.Errorf("nick after reset = %q", member.Nick)
	}

	// The owner and a member above the bot cannot be renamed; an unknown member is 404
	for _, userID := range []string{testOwnerID, "600000000000000007"} {
		if err := client.SetMemberNick(ctx, testGuildID, userID, "X"); !errors.Is(err, ErrForbidden) {
			t.Errorf("rename %s: %v, want ErrForbidden", userID, err)
		}
	}
	if err := client.SetMemberNick(ctx, testGuildID, "699999999999999999", "X"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown member: %v", err)
	}
}
