// Role mapping (table discord_role_mappings): which Discord role each Respawn role stands
// for. Admin → Discord, step 6, maintains it; internal/discordsync gives and takes the
// mapped roles. The use cases are in service_roles.go, the SQL in store_roles.go. Rules (see also
// docs/orga/discord.md):
//   - Only roles the bot may touch are offered: never @everyone and never roles of
//     integrations (managed). Mapped roles belong to Respawn, all others stay untouched.
//   - Several Respawn roles may point at the same Discord role (members get the union).
//   - The bot can only assign roles below its own highest role – the page warns, the
//     checklist reports it.
//   - A Discord role with administrative permissions is handed out by whoever may assign the
//     Respawn role, so only Respawn administrators may map one (ErrAdministrativeRoleRestricted);
//     the page warns about every such mapping. Otherwise an admin with discord.manage could
//     make a role they hold into Discord administrators – no way to more rights, in Discord
//     neither.

package discord

import (
	"cmp"
	"errors"
	"slices"
	"strconv"
	"strings"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// maxDiscordRoleNameLength is Discord's limit for role names; "In Discord anlegen" cuts
// longer Respawn role names.
const maxDiscordRoleNameLength = 100

// administrativePermissions are the permissions for which Discord itself can demand two-factor
// authentication from moderators, plus timeouts and nicknames, which act on other members without being on
// that list. A mapped role with one of them gets a warning: assigning the Respawn role then hands out
// these rights in Discord. Left out on purpose:
//   - "mention everyone": servers often give it to ordinary roles;
//   - muting, deafening and moving members in voice channels: works only while somebody is in one.
const administrativePermissions = PermissionAdministrator | PermissionManageGuild | PermissionManageRoles |
	PermissionManageChannels | PermissionKickMembers | PermissionBanMembers | PermissionManageMessages |
	PermissionManageWebhooks | PermissionManageExpressions | PermissionManageThreads |
	PermissionModerateMembers | PermissionManageNicknames

// roleFieldPrefix starts the form field of a Respawn role in step 6: discord_role_id_<role ID>.
const roleFieldPrefix = "discord_role_id_"

// ErrAdministrativeRoleRestricted: someone who is no Respawn administrator tried to map a
// Discord role with administrative permissions (see addsAdministrativeMapping).
var ErrAdministrativeRoleRestricted = errors.New("discord: only administrators may map a role with administrative permissions")

// ErrRoleAlreadyMapped: "In Discord anlegen" for a Respawn role that already has a mapping
// (e.g. the button clicked twice) – no second Discord role is created.
var ErrRoleAlreadyMapped = errors.New("discord: respawn role already mapped")

// RoleMapping assigns a Discord role to a Respawn role.
type RoleMapping struct {
	RoleID        int64
	DiscordRoleID string
}

// RoleFieldName is the form field (and field error key) of a Respawn role in step 6.
func RoleFieldName(roleID int64) string {
	return roleFieldPrefix + strconv.FormatInt(roleID, 10)
}

// ---------- Rules on Discord's role list ----------

// isAssignableRole reports whether a role of a server may be chosen – for the mapping
// (step 6) and for the ticket posts (step 5): not @everyone (its ID is the server's; it
// cannot be given and is mentioned differently, reaching everybody) and not a role of an
// integration (Discord manages it itself; a bot's own role mentions nobody useful).
func isAssignableRole(role Role, guildID string) bool {
	return role.ID != guildID && !role.IsManaged
}

// AssignableDiscordRoles returns the roles of a server that may be chosen (isAssignableRole),
// highest position first – the order of Discord's role list.
func AssignableDiscordRoles(guildRoles []Role, guildID string) []Role {
	var assignable []Role
	for _, role := range guildRoles {
		if isAssignableRole(role, guildID) {
			assignable = append(assignable, role)
		}
	}
	slices.SortStableFunc(assignable, func(first, second Role) int { return cmp.Compare(second.Position, first.Position) })
	return assignable
}

// BotTopRolePosition is the position of the bot's highest role (0 when it has none but
// @everyone). The bot can only assign roles strictly below it.
func BotTopRolePosition(guildRoles []Role, botRoleIDs []string) int {
	highest := 0
	for _, role := range guildRoles {
		if slices.Contains(botRoleIDs, role.ID) && role.Position > highest {
			highest = role.Position
		}
	}
	return highest
}

// IsAboveBot reports whether the bot cannot assign a role because it is at or above the
// bot's highest role (botTopPosition from BotTopRolePosition).
func IsAboveBot(role Role, botTopPosition int) bool {
	return role.Position >= botTopPosition
}

// HasAdministrativePermissions reports whether a role carries one of the
// administrativePermissions.
func HasAdministrativePermissions(role Role) bool {
	return role.HasAdministrativePermissions()
}

// HasAdministrativePermissions reports whether the role carries one of the
// administrativePermissions (the method lets templates ask it).
func (role Role) HasAdministrativePermissions() bool {
	return role.Permissions&administrativePermissions != 0
}

// addsAdministrativeMapping reports whether mappings point a Respawn role at a Discord role
// with administrative permissions that stored did not already map it to. Keeping or removing
// such a mapping is not adding one: a non-administrator may still save step 6 while an
// administrator's mapping stands. Roles missing from guildRoles count as harmless – they
// cannot be chosen anyway.
func addsAdministrativeMapping(stored, mappings []RoleMapping, guildRoles []Role) bool {
	for _, mapping := range mappings {
		isUnchanged := slices.Contains(stored, mapping)
		discordRole, isFound := findRole(guildRoles, mapping.DiscordRoleID)
		if !isUnchanged && isFound && discordRole.HasAdministrativePermissions() {
			return true
		}
	}
	return false
}

// findRole returns the role with an ID from a list.
func findRole(roles []Role, roleID string) (Role, bool) {
	index := slices.IndexFunc(roles, func(role Role) bool { return role.ID == roleID })
	if index < 0 {
		return Role{}, false
	}
	return roles[index], true
}

// rolesAboveBot returns the names of the mapped Discord roles the bot cannot assign
// (each once, in the order of the mappings). Mappings to roles Discord no longer has are
// left out – there is nothing to move.
func rolesAboveBot(mappings []RoleMapping, guildRoles []Role, botTopPosition int) []string {
	var names []string
	var seenRoleIDs []string
	for _, mapping := range mappings {
		role, isFound := findRole(guildRoles, mapping.DiscordRoleID)
		if !isFound || slices.Contains(seenRoleIDs, role.ID) || !IsAboveBot(role, botTopPosition) {
			continue
		}
		seenRoleIDs = append(seenRoleIDs, role.ID)
		names = append(names, role.Name)
	}
	return names
}

// removedDiscordRoleIDs returns the Discord role IDs of before that no mapping of after
// uses any more (each once, sorted) – the roles Respawn gives up after a change.
func removedDiscordRoleIDs(before, after []RoleMapping) []string {
	removed := []string{}
	for _, mapping := range before {
		isStillMapped := slices.ContainsFunc(after, func(other RoleMapping) bool { return other.DiscordRoleID == mapping.DiscordRoleID })
		if !isStillMapped && !slices.Contains(removed, mapping.DiscordRoleID) {
			removed = append(removed, mapping.DiscordRoleID)
		}
	}
	slices.Sort(removed)
	return removed
}

// ---------- Form of step 6 ----------

// RoleMappingInput is step 6: the Discord role chosen per Respawn role ("" = not
// transferred). Only Respawn roles that were in the form are listed; the others keep
// their stored mapping.
type RoleMappingInput struct {
	DiscordRoleIDs map[int64]string
}

// Normalize trims spaces around the IDs.
func (input *RoleMappingInput) Normalize() {
	for roleID, discordRoleID := range input.DiscordRoleIDs {
		input.DiscordRoleIDs[roleID] = strings.TrimSpace(discordRoleID)
	}
}

// validate checks the chosen Discord roles of the Respawn roles there are: each must be one of
// assignableRoles. The errors belong to the fields of the Respawn roles (RoleFieldName).
func (input RoleMappingInput) validate(respawnRoles []auth.Role, assignableRoles []Role) web.FieldErrors {
	fieldErrors := web.FieldErrors{}
	for _, role := range respawnRoles {
		discordRoleID := input.DiscordRoleIDs[role.ID]
		if discordRoleID == "" {
			continue
		}
		if _, isAssignable := findRole(assignableRoles, discordRoleID); !IsSnowflake(discordRoleID) || !isAssignable {
			fieldErrors[RoleFieldName(role.ID)] = messages.Text("discord.role_unknown")
		}
	}
	return fieldErrors
}

// applyTo returns the mapping to save: the stored one, overridden by what the form sent. Role IDs
// Respawn does not have are left out.
func (input RoleMappingInput) applyTo(stored []RoleMapping, respawnRoles []auth.Role) []RoleMapping {
	var mappings []RoleMapping
	for _, role := range respawnRoles {
		discordRoleID, isInForm := input.DiscordRoleIDs[role.ID]
		if !isInForm {
			if storedMapping := slices.IndexFunc(stored, func(mapping RoleMapping) bool { return mapping.RoleID == role.ID }); storedMapping >= 0 {
				discordRoleID = stored[storedMapping].DiscordRoleID
			}
		}
		if discordRoleID != "" {
			mappings = append(mappings, RoleMapping{RoleID: role.ID, DiscordRoleID: discordRoleID})
		}
	}
	return mappings
}
