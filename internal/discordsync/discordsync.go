// Package discordsync keeps the roles and server nicknames of the Discord server in line
// with Respawn. Respawn decides, Discord follows: Respawn → Discord, one way. Manual changes
// to mapped roles in Discord are reverted by the next full run.
//
// The rules (they apply while discord.Service.IsEnabled() is true; switched off nothing
// happens at all – the roles and nicknames in Discord stay as they are):
//  1. Mapped Discord roles (all roles in discord_role_mappings) belong to Respawn. Roles
//     without a mapping, @everyone and roles of integrations are never touched.
//  2. The wanted mapped roles of a server member: linked and the account active → the
//     mapped Discord roles of all its Respawn roles (several Respawn roles may point at the
//     same Discord role); otherwise none. Bots are skipped.
//  3. Nickname (when the nickname sync of setup step 5 is on, Settings.IsNicknameSyncEnabled):
//     linked and active → the Respawn nickname, cut to Discord's 32 characters; linked but
//     locked → reset. Unlinked members and the server owner are left alone.
//     Known limit: on unlinking or relinking RemoveMember resets the nickname of the old
//     Discord account once (best effort). If that fails (Discord down, connection switched
//     off), the Respawn nickname stays on that account: the full run cannot tell it from a
//     nickname the member chose, because Respawn no longer knows the old account. Roles are
//     repaired (rule 2), the nickname is not; fixing it would need Respawn to remember
//     unlinked accounts (a schema change, left for a later feature).
//  4. Changes only with PUT/DELETE per role, never PATCH with the whole role list (that would
//     overwrite foreign roles); the nickname only by PATCH {nick} and only when it differs.
//  5. Single updates: SyncUser after roles, lock or nickname changed and after linking;
//     RemoveMember on unlinking, relinking to another Discord account and before an account
//     is deleted; RemoveDiscordRoles and HandleRoleDeleted when a Discord role is mapped by
//     no Respawn role any more – everybody who has it loses it.
//  6. The full run (Synchronize) compares all members of the server with Respawn, sets
//     discord_links.is_guild_member and reports counts and problems. It runs every 10
//     minutes (cmd/server), after the settings or the mapping changed and on "Jetzt abgleichen".
//  7. Never blocking: Respawn saves first, Discord is best effort (warnings in the log), the
//     full run repairs what was missed. The full run and single updates never interleave
//     (package syncgate); a single update from a request never waits for a running full run –
//     it is queued and the run applies it when done.
//  8. The bot can only give roles below its own highest role and cannot rename the owner or
//     members ranked at or above it: Discord refuses (403), the full run reports a problem.
//  9. Gateway events (GatewayHandler, only for the managed server): GUILD_MEMBER_ADD and
//     GUILD_MEMBER_UPDATE are corrected at once with the member from the event (CorrectMember,
//     no extra request for the member); Respawn's own changes come back as events and then find
//     nothing to do – no loop. GUILD_MEMBER_REMOVE sets is_guild_member false (MemberLeft),
//     READY starts a full run.
//
// Who calls it: internal/credentials (roles and lock after UpdateUser), internal/account
// (nickname), internal/admin (deleting accounts and roles), internal/app (hooks of
// discord.Service: link, mapping and settings changed; the ticker in cmd/server runs
// Synchronize; the gateway runner of discord.Service calls GatewayHandler). Import
// direction: discordsync imports auth, discord and discord/gateway; none of them imports it –
// discord.Service only offers hooks and RunGateway, which internal/app points here.
package discordsync

import (
	"errors"
	"slices"
	"strings"
)

// ErrUnavailable: Discord cannot be used right now (switched off, incomplete, unreachable,
// rate limited or it refused the member list). The cause is logged by the caller.
var ErrUnavailable = errors.New("discordsync: discord unavailable")

// maxReportedProblems caps the problem list of a report so the log and pages stay readable.
const maxReportedProblems = 50

// maxNickLength is Discord's limit for server nicknames (characters).
const maxNickLength = 32

// ---------- Report ----------

// Report counts what a full run checked and changed. Problems are ready-to-show texts
// (capped at maxReportedProblems); ProblemCount is the real number.
type Report struct {
	MembersChecked   int
	RolesAdded       int
	RolesRemoved     int
	NicknamesChanged int
	ProblemCount     int
	Problems         []string
}

// addProblem counts a problem and remembers its text while there is room.
func (report *Report) addProblem(text string) {
	report.ProblemCount++
	if len(report.Problems) < maxReportedProblems {
		report.Problems = append(report.Problems, text)
	}
}

// hasChanges reports whether the run changed anything in Discord.
func (report Report) hasChanges() bool {
	return report.RolesAdded+report.RolesRemoved+report.NicknamesChanged > 0
}

// ---------- Planner ----------

// memberState is a server member as Discord has it.
type memberState struct {
	RoleIDs      []string
	Nick         string // "" = no server nickname
	IsBot        bool
	IsGuildOwner bool
}

// accountState is what Respawn knows about the member: whether a Respawn account is linked
// with it, whether that account is active, the Discord roles its Respawn roles are mapped to
// and its Respawn nickname.
type accountState struct {
	IsLinked       bool
	IsActive       bool
	DesiredRoleIDs []string
	Nickname       string
}

// memberChanges is what has to be sent to Discord for one member. ShouldChangeNick with
// an empty Nick resets the nickname (JSON null).
type memberChanges struct {
	RoleIDsToAdd     []string
	RoleIDsToRemove  []string
	ShouldChangeNick bool
	Nick             string
}

// isEmpty reports whether nothing has to be sent.
func (changes memberChanges) isEmpty() bool {
	return len(changes.RoleIDsToAdd) == 0 && len(changes.RoleIDsToRemove) == 0 && !changes.ShouldChangeNick
}

// planMemberChanges compares a member with Respawn's wishes (rules 1–3) and returns what to
// change. Only managed roles (managedRoleIDs) are ever added or removed. Pure function, no
// Discord calls; the added roles come out sorted, the removed ones in the member's order.
func planMemberChanges(member memberState, account accountState, managedRoleIDs map[string]bool, isNicknameSyncEnabled bool) memberChanges {
	var changes memberChanges
	if member.IsBot {
		return changes
	}

	// 1. Roles: wanted are the mapped roles of a linked, active account – nothing otherwise
	isWanted := map[string]bool{}
	if account.IsLinked && account.IsActive {
		for _, roleID := range account.DesiredRoleIDs {
			if managedRoleIDs[roleID] {
				isWanted[roleID] = true
			}
		}
	}
	for roleID := range isWanted {
		if !slices.Contains(member.RoleIDs, roleID) {
			changes.RoleIDsToAdd = append(changes.RoleIDsToAdd, roleID)
		}
	}
	slices.Sort(changes.RoleIDsToAdd)
	for _, roleID := range member.RoleIDs {
		if managedRoleIDs[roleID] && !isWanted[roleID] && !slices.Contains(changes.RoleIDsToRemove, roleID) {
			changes.RoleIDsToRemove = append(changes.RoleIDsToRemove, roleID)
		}
	}

	// 2. Nickname: only linked members, never the owner (Discord refuses renaming the owner)
	if !isNicknameSyncEnabled || member.IsGuildOwner || !account.IsLinked {
		return changes
	}
	wantedNick := ""
	if account.IsActive {
		wantedNick = nickFor(account.Nickname)
	}
	if member.Nick != wantedNick {
		changes.ShouldChangeNick, changes.Nick = true, wantedNick
	}
	return changes
}

// nickFor cuts a Respawn nickname to Discord's limit. Spaces at the cut end are dropped:
// Discord trims them, and the nickname would otherwise differ (and be sent) on every run.
func nickFor(nickname string) string {
	runes := []rune(strings.TrimSpace(nickname))
	if len(runes) > maxNickLength {
		runes = runes[:maxNickLength]
	}
	return strings.TrimSpace(string(runes))
}
