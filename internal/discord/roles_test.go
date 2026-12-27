package discord

import (
	"context"
	"errors"
	"slices"
	"testing"

	"respawn/internal/auth"
)

// Roles of the hierarchy tests: the bot's role at position 5, one role below and one above.
const (
	testBotRoleID   = "510000000000000001"
	testLowRoleID   = "510000000000000002"
	testHighRoleID  = "510000000000000003"
	testAdminRoleID = "510000000000000004"
	testBoostRoleID = "510000000000000005"
)

// hierarchyRoles is a server's role list in no particular order.
func hierarchyRoles() []Role {
	return []Role{
		{ID: testGuildID, Name: "@everyone", Position: 0},
		{ID: testLowRoleID, Name: "Teilnehmer", Position: 2},
		{ID: testBotRoleID, Name: "RespawnBot", Position: 5, IsManaged: true, Permissions: PermissionManageRoles},
		{ID: testHighRoleID, Name: "Chef", Position: 7},
		{ID: testAdminRoleID, Name: "Admins", Position: 3, Permissions: PermissionAdministrator},
		{ID: testBoostRoleID, Name: "Booster", Position: 1, IsManaged: true},
	}
}

// TestAssignableDiscordRoles checks that @everyone and managed roles are left out and the
// rest comes highest first.
func TestAssignableDiscordRoles(t *testing.T) {
	var ids []string
	for _, role := range AssignableDiscordRoles(hierarchyRoles(), testGuildID) {
		ids = append(ids, role.ID)
	}
	if want := []string{testHighRoleID, testAdminRoleID, testLowRoleID}; !slices.Equal(ids, want) {
		t.Errorf("assignable = %v, want %v", ids, want)
	}
}

// TestRoleWarnings checks the bot's top position and both warnings.
func TestRoleWarnings(t *testing.T) {
	roles := hierarchyRoles()
	if got := BotTopRolePosition(roles, []string{testLowRoleID, testBotRoleID}); got != 5 {
		t.Errorf("bot top position = %d, want 5", got)
	}
	if got := BotTopRolePosition(roles, nil); got != 0 {
		t.Errorf("bot without roles = %d, want 0", got)
	}
	tests := []struct {
		role                     Role
		isAboveBot, isAdminLevel bool
	}{
		{roles[1], false, false},
		{roles[2], true, true}, // its own role: equal position cannot be assigned either
		{roles[3], true, false},
		{roles[4], false, true},
		{Role{Permissions: PermissionManageNicknames}, false, true},
		{Role{Permissions: PermissionSendMessages | PermissionViewChannel}, false, false},
	}
	for _, test := range tests {
		if got := IsAboveBot(test.role, 5); got != test.isAboveBot {
			t.Errorf("IsAboveBot(%s) = %v", test.role.Name, got)
		}
		if got := HasAdministrativePermissions(test.role); got != test.isAdminLevel {
			t.Errorf("HasAdministrativePermissions(%s, %b) = %v", test.role.Name, test.role.Permissions, got)
		}
	}
}

// TestAdministrativePermissions checks every permission on its own, with the bit positions of Discord's
// documentation: whatever Discord itself asks two-factor authentication for, timeouts and nicknames.
func TestAdministrativePermissions(t *testing.T) {
	for _, test := range []struct {
		name string
		bit  uint
		want bool
	}{
		{"kick members", 1, true}, {"ban members", 2, true}, {"administrator", 3, true}, {"manage channels", 4, true},
		{"manage server", 5, true}, {"manage messages", 13, true}, {"manage nicknames", 27, true}, {"manage roles", 28, true},
		{"manage webhooks", 29, true}, {"manage expressions", 30, true}, {"manage threads", 34, true}, {"moderate members", 40, true},
		{"create invite", 0, false}, {"view channel", 10, false}, {"send messages", 11, false}, {"mention everyone", 17, false},
		{"use external emojis", 18, false}, {"send messages in threads", 38, false},
	} {
		if got := HasAdministrativePermissions(Role{Permissions: PermissionBits(1) << test.bit}); got != test.want {
			t.Errorf("%s (bit %d): administrative = %t, want %t", test.name, test.bit, got, test.want)
		}
	}
}

// TestRemovedDiscordRoleIDs checks which Discord roles drop out after a change.
func TestRemovedDiscordRoleIDs(t *testing.T) {
	before := []RoleMapping{{1, testHighRoleID}, {2, testLowRoleID}, {3, testLowRoleID}, {4, testAdminRoleID}}
	after := []RoleMapping{{2, testLowRoleID}, {4, testHighRoleID}}
	if got := removedDiscordRoleIDs(before, after); !slices.Equal(got, []string{testAdminRoleID}) {
		t.Errorf("removed = %v", got)
	}
	if got := removedDiscordRoleIDs(nil, after); got == nil || len(got) != 0 {
		t.Errorf("nothing before: removed = %#v, want an empty list", got)
	}
}

// TestHierarchyCheck checks the checklist item: names of the roles above the bot, each once,
// and the states taken over from the permissions item.
func TestHierarchyCheck(t *testing.T) {
	guild := Guild{ID: testGuildID, Roles: hierarchyRoles()}
	bot := Member{RoleIDs: []string{testBotRoleID}}
	mappings := []RoleMapping{{1, testHighRoleID}, {2, testLowRoleID}, {3, testHighRoleID}, {4, "519999999999999999"}}

	check := hierarchyCheckFor(mappings, guild, CheckOK, bot)
	if check.State != CheckFailed || !slices.Equal(check.RoleNames, []string{"Chef"}) {
		t.Errorf("check = %+v", check)
	}
	if check := hierarchyCheckFor(mappings, guild, CheckFailed, bot); check.State != CheckFailed {
		t.Errorf("with missing permissions: %+v", check)
	}
	if check := hierarchyCheckFor(mappings[1:2], guild, CheckOK, bot); check.State != CheckOK {
		t.Errorf("only a role below the bot: %+v", check)
	}
	for _, state := range []string{CheckUnknown, CheckSkipped} {
		if check := hierarchyCheckFor(mappings, guild, state, bot); check.State != state {
			t.Errorf("permissions %s: %+v", state, check)
		}
	}
}

// TestRoleFieldName checks the form field of a Respawn role.
func TestRoleFieldName(t *testing.T) {
	if got := RoleFieldName(42); got != "discord_role_id_42" {
		t.Errorf("field = %q", got)
	}
}

// TestRoleMappingChangedHook checks that the receiver gets the removed IDs.
func TestRoleMappingChangedHook(t *testing.T) {
	service := newTestService(t, "http://127.0.0.1:1", newTestBox(t))
	var heard [][]string
	service.RoleMappingChanged.Add(func(_ context.Context, removed []string) error {
		heard = append(heard, removed)
		return nil
	})
	for _, removedDiscordRoleIDs := range [][]string{{testLowRoleID}, {}} {
		service.updateMutex.Lock()
		service.markRoleMappingChanged(removedDiscordRoleIDs)
		service.unlockUpdate(context.Background())
	}
	if len(heard) != 2 || !slices.Equal(heard[0], []string{testLowRoleID}) || len(heard[1]) != 0 {
		t.Errorf("heard = %v", heard)
	}
}

// TestRoleMappingInputValidation checks the field errors of step 6: an unknown ID, @everyone, a managed
// role and a non-snowflake; unknown Respawn roles are ignored.
func TestRoleMappingInputValidation(t *testing.T) {
	assignableRoles := AssignableDiscordRoles(hierarchyRoles(), testGuildID)
	respawnRoles := []auth.Role{{ID: 1, Name: "Administrator"}, {ID: 2, Name: "Orga"}, {ID: 3, Name: "Teilnehmer"}}

	input := RoleMappingInput{DiscordRoleIDs: map[int64]string{
		1:  "519999999999999999", // unknown
		2:  testGuildID,          // @everyone
		3:  " " + testBotRoleID,  // managed
		99: "not-a-snowflake",    // no such Respawn role: ignored
	}}
	input.Normalize()
	got := validationFields(t, input.validate(respawnRoles, assignableRoles))
	if want := []string{"discord_role_id_1", "discord_role_id_2", "discord_role_id_3"}; !slices.Equal(got, want) {
		t.Errorf("fields = %v, want %v", got, want)
	}
	got = validationFields(t, RoleMappingInput{DiscordRoleIDs: map[int64]string{2: "abc"}}.validate(respawnRoles, assignableRoles))
	if !slices.Equal(got, []string{"discord_role_id_2"}) {
		t.Errorf("non-snowflake: %v", got)
	}
}

// TestRoleMappingInputAppliesToStored checks the mapping that is saved: a chosen role replaces the stored
// one, "" removes it, a Respawn role that was not in the form keeps it, and one that does not exist is
// left out.
func TestRoleMappingInputAppliesToStored(t *testing.T) {
	respawnRoles := []auth.Role{{ID: 1}, {ID: 2}, {ID: 3}, {ID: 4}}
	stored := []RoleMapping{{RoleID: 1, DiscordRoleID: "11"}, {RoleID: 2, DiscordRoleID: "22"}, {RoleID: 3, DiscordRoleID: "33"}}
	input := RoleMappingInput{DiscordRoleIDs: map[int64]string{1: "12", 2: "", 99: "99"}}
	want := []RoleMapping{{RoleID: 1, DiscordRoleID: "12"}, {RoleID: 3, DiscordRoleID: "33"}}
	if got := input.applyTo(stored, respawnRoles); !slices.Equal(got, want) {
		t.Errorf("mappings = %v, want %v", got, want)
	}
}

// TestRoleMappingWithoutServer checks that nothing is asked at all as long as no server is stored.
func TestRoleMappingWithoutServer(t *testing.T) {
	service := newFakeService(t, newHierarchyFake(t))
	service.settings.GuildID = ""
	ctx := context.Background()
	if err := service.UpdateRoleMappings(ctx, testActor, RoleMappingInput{}); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("save without server: %v", err)
	}
	if _, err := service.CreateDiscordRole(ctx, testActor, 2); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("create without server: %v", err)
	}
}

// TestAddsAdministrativeMapping checks the rule for non-administrators: a new or changed
// mapping to a role with administrative permissions counts, keeping or removing one does
// not, and harmless or unknown roles never count.
func TestAddsAdministrativeMapping(t *testing.T) {
	guildRoles := []Role{
		{ID: "700000000000000001", Name: "Admins", Permissions: PermissionAdministrator},
		{ID: "700000000000000002", Name: "Mods", Permissions: PermissionManageRoles},
		{ID: "700000000000000003", Name: "Gäste"},
	}
	adminMapping := RoleMapping{RoleID: 1, DiscordRoleID: "700000000000000001"}
	harmlessMapping := RoleMapping{RoleID: 2, DiscordRoleID: "700000000000000003"}
	for _, test := range []struct {
		name             string
		stored, mappings []RoleMapping
		want             bool
	}{
		{"new administrator mapping", nil, []RoleMapping{adminMapping}, true},
		{"manage roles counts too", nil, []RoleMapping{{RoleID: 2, DiscordRoleID: "700000000000000002"}}, true},
		{"other respawn role on the same discord role", []RoleMapping{adminMapping},
			[]RoleMapping{adminMapping, {RoleID: 2, DiscordRoleID: "700000000000000001"}}, true},
		{"kept", []RoleMapping{adminMapping}, []RoleMapping{adminMapping, harmlessMapping}, false},
		{"removed", []RoleMapping{adminMapping}, []RoleMapping{harmlessMapping}, false},
		{"harmless only", nil, []RoleMapping{harmlessMapping}, false},
		{"unknown role", nil, []RoleMapping{{RoleID: 3, DiscordRoleID: "700000000000000009"}}, false},
	} {
		if got := addsAdministrativeMapping(test.stored, test.mappings, guildRoles); got != test.want {
			t.Errorf("%s: got %t, want %t", test.name, got, test.want)
		}
	}
}
