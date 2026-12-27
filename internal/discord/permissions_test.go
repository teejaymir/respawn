package discord

import "testing"

// TestGuildPermissions checks owner, @everyone, member roles and Administrator.
func TestGuildPermissions(t *testing.T) {
	const guildID, ownerID, userID = "200000000000000002", "300000000000000003", "600000000000000006"
	roles := []Role{
		{ID: guildID, Permissions: PermissionViewChannel},
		{ID: "500000000000000001", Permissions: PermissionManageRoles},
		{ID: "500000000000000002", Permissions: PermissionAdministrator},
		{ID: "500000000000000003", Permissions: PermissionManageNicknames},
	}
	cases := []struct {
		name          string
		memberRoleIDs []string
		userID        string
		want          PermissionBits
	}{
		{"owner", nil, ownerID, AllPermissions},
		{"only everyone", nil, userID, PermissionViewChannel},
		{"one role", []string{"500000000000000001"}, userID, PermissionViewChannel | PermissionManageRoles},
		{"two roles", []string{"500000000000000001", "500000000000000003"}, userID,
			PermissionViewChannel | PermissionManageRoles | PermissionManageNicknames},
		{"administrator", []string{"500000000000000002"}, userID, AllPermissions},
		{"unknown role", []string{"599999999999999999"}, userID, PermissionViewChannel},
	}
	for _, testCase := range cases {
		if got := GuildPermissions(roles, testCase.memberRoleIDs, guildID, ownerID, testCase.userID); got != testCase.want {
			t.Errorf("%s: %b, want %b", testCase.name, got, testCase.want)
		}
	}
}

// TestChannelPermissions checks the order of the overwrites.
func TestChannelPermissions(t *testing.T) {
	const guildID, userID = "200000000000000002", "600000000000000006"
	const roleA, roleB, otherRole = "500000000000000001", "500000000000000002", "500000000000000009"
	base := PermissionViewChannel | PermissionSendMessages | PermissionEmbedLinks
	everyoneOverwrite := func(allow, deny PermissionBits) PermissionOverwrite {
		return PermissionOverwrite{ID: guildID, Type: OverwriteTypeRole, Allow: allow, Deny: deny}
	}
	roleOverwrite := func(roleID string, allow, deny PermissionBits) PermissionOverwrite {
		return PermissionOverwrite{ID: roleID, Type: OverwriteTypeRole, Allow: allow, Deny: deny}
	}
	memberOverwrite := func(allow, deny PermissionBits) PermissionOverwrite {
		return PermissionOverwrite{ID: userID, Type: OverwriteTypeMember, Allow: allow, Deny: deny}
	}
	cases := []struct {
		name       string
		base       PermissionBits
		overwrites []PermissionOverwrite
		want       PermissionBits
	}{
		{"no overwrites", base, nil, base},
		{"administrator ignores overwrites", PermissionAdministrator, []PermissionOverwrite{everyoneOverwrite(0, PermissionViewChannel)}, AllPermissions},
		{"everyone deny", base, []PermissionOverwrite{everyoneOverwrite(0, PermissionSendMessages)}, PermissionViewChannel | PermissionEmbedLinks},
		{"role allow beats everyone deny", base, []PermissionOverwrite{
			everyoneOverwrite(0, PermissionSendMessages), roleOverwrite(roleA, PermissionSendMessages, 0)}, base},
		{"role allow beats other role deny", base, []PermissionOverwrite{
			roleOverwrite(roleA, 0, PermissionSendMessages), roleOverwrite(roleB, PermissionSendMessages, 0)}, base},
		{"role deny", base, []PermissionOverwrite{roleOverwrite(roleA, 0, PermissionEmbedLinks)}, PermissionViewChannel | PermissionSendMessages},
		{"overwrite of a role the member lacks", base, []PermissionOverwrite{roleOverwrite(otherRole, 0, PermissionViewChannel)}, base},
		{"member deny beats role allow", base, []PermissionOverwrite{
			roleOverwrite(roleA, PermissionManageRoles, 0), memberOverwrite(0, PermissionManageRoles|PermissionViewChannel)},
			PermissionSendMessages | PermissionEmbedLinks},
		{"member allow beats everyone deny", PermissionViewChannel, []PermissionOverwrite{
			everyoneOverwrite(0, PermissionViewChannel), memberOverwrite(PermissionViewChannel, 0)}, PermissionViewChannel},
	}
	for _, testCase := range cases {
		channel := Channel{PermissionOverwrites: testCase.overwrites}
		if got := ChannelPermissions(testCase.base, channel, []string{roleA, roleB}, guildID, userID); got != testCase.want {
			t.Errorf("%s: %b, want %b", testCase.name, got, testCase.want)
		}
	}
}

// TestMissingPermissions checks the difference of two bitfields.
func TestMissingPermissions(t *testing.T) {
	have := PermissionViewChannel | PermissionSendMessages
	if got := MissingPermissions(have, RequiredPermissions); got != PermissionCreateInstantInvite|PermissionEmbedLinks|PermissionManageNicknames|PermissionManageRoles {
		t.Errorf("missing = %b", got)
	}
	if got := MissingPermissions(AllPermissions, RequiredPermissions); got != 0 {
		t.Errorf("missing with all permissions = %b", got)
	}
}
