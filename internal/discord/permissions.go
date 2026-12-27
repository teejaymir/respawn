// Discord's permission calculation as pure functions: which permissions a member (the
// bot, in practice) has on a server and in a channel. The setup checklist uses them to
// tell which permissions the bot is missing. The algorithm follows Discord's documentation
// ("Permission Overwrites"): server permissions from @everyone and the member's roles,
// then the channel's overwrites in a fixed order.

package discord

import "slices"

// AllPermissions stands for "every permission" (server owner, Administrator).
const AllPermissions = ^PermissionBits(0)

// GuildPermissions computes a member's permissions on a server: the owner has all; else
// the permissions of @everyone (the role whose ID is the server's ID) combined with those
// of every role the member has; Administrator among them means all.
func GuildPermissions(roles []Role, memberRoleIDs []string, guildID, ownerID, userID string) PermissionBits {
	if userID == ownerID {
		return AllPermissions
	}
	var permissions PermissionBits
	for _, role := range roles {
		if role.ID == guildID || slices.Contains(memberRoleIDs, role.ID) {
			permissions |= role.Permissions
		}
	}
	if permissions&PermissionAdministrator != 0 {
		return AllPermissions
	}
	return permissions
}

// ChannelPermissions applies a channel's overwrites to the server permissions (base):
// Administrator keeps all; otherwise first the @everyone overwrite (deny, then allow),
// then the overwrites of all the member's roles together (all denies, then all allows),
// last the member's own overwrite (deny, then allow). The order matters: a role's allow
// beats @everyone's deny, and the member overwrite beats everything.
func ChannelPermissions(base PermissionBits, channel Channel, memberRoleIDs []string, guildID, userID string) PermissionBits {
	if base&PermissionAdministrator != 0 {
		return AllPermissions
	}
	permissions := base

	// 1. @everyone overwrite
	for _, overwrite := range channel.PermissionOverwrites {
		if overwrite.Type == OverwriteTypeRole && overwrite.ID == guildID {
			permissions = permissions&^overwrite.Deny | overwrite.Allow
		}
	}

	// 2. Role overwrites, aggregated
	var roleDeny, roleAllow PermissionBits
	for _, overwrite := range channel.PermissionOverwrites {
		if overwrite.Type == OverwriteTypeRole && overwrite.ID != guildID && slices.Contains(memberRoleIDs, overwrite.ID) {
			roleDeny |= overwrite.Deny
			roleAllow |= overwrite.Allow
		}
	}
	permissions = permissions&^roleDeny | roleAllow

	// 3. Member overwrite
	for _, overwrite := range channel.PermissionOverwrites {
		if overwrite.Type == OverwriteTypeMember && overwrite.ID == userID {
			permissions = permissions&^overwrite.Deny | overwrite.Allow
		}
	}
	return permissions
}

// MissingPermissions returns the bits of required that have lacks.
func MissingPermissions(have, required PermissionBits) PermissionBits {
	return required &^ have
}
