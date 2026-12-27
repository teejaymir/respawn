// Single updates after a change in Respawn: one account, a Discord account that is no longer linked, and Discord
// roles no Respawn role is mapped to any more. Best effort.

package discordsync

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"respawn/internal/discord"
)

// singleUpdateTimeout limits one queued single update; each Discord request has its own,
// shorter limit in the client, this one only stops an update with many requests
// (RemoveDiscordRoles walks all members).
const singleUpdateTimeout = 2 * time.Minute

// singleUpdate is a queued single update: exactly one of the fields is set. Comparable, so
// equal updates queued during a full run are applied once.
type singleUpdate struct {
	userID                int64  // SyncUser
	clearedDiscordUserID  string // RemoveMember
	removedDiscordRoleIDs string // RemoveDiscordRoles, comma-separated (snowflakes have no commas)
}

// applySingleUpdate carries out one queued single update; the gate is held.
func (s *Service) applySingleUpdate(ctx context.Context, update singleUpdate) {
	// The connection may have been switched off while the update waited
	if !s.IsConnectionUsable() {
		return
	}
	switch {
	case update.userID != 0:
		s.syncUser(ctx, update.userID)
	case update.clearedDiscordUserID != "":
		s.removeMember(ctx, update.clearedDiscordUserID)
	case update.removedDiscordRoleIDs != "":
		s.removeDiscordRoles(ctx, strings.Split(update.removedDiscordRoleIDs, ","))
	}
}

// SyncUser brings the Discord member of one account in line: mapped roles and nickname.
// Nothing happens when the connection is off or the account is not linked; a member that
// is not on the server only updates is_guild_member. Failures are warnings only (rule 7).
// Called from requests, so it never waits for a full run: during one it is queued (Service).
func (s *Service) SyncUser(ctx context.Context, userID int64) {
	if !s.IsConnectionUsable() {
		return
	}
	s.gate.Submit(ctx, singleUpdate{userID: userID})
}

// syncUser is the body of SyncUser; the gate is held.
func (s *Service) syncUser(ctx context.Context, userID int64) {
	// 1. Link and account
	link, err := s.discord.GetLink(ctx, userID)
	if errors.Is(err, discord.ErrNotLinked) {
		return
	}
	if err != nil {
		s.log.Warn("discord sync: loading the link failed", "user_id", userID, "error", err)
		return
	}
	user, err := s.users.GetUser(ctx, userID)
	if err != nil {
		s.log.Warn("discord sync: loading the account failed", "user_id", userID, "error", err)
		return
	}

	// 2. The member as Discord has it now
	run, err := s.prepare(ctx)
	if err != nil {
		s.log.Warn("discord sync: preparing failed", append([]any{"user_id", userID}, discord.ErrorLogAttributes(err)...)...)
		return
	}
	member, err := run.client.GuildMember(ctx, run.settings.GuildID, link.DiscordUserID)
	if errors.Is(err, discord.ErrNotFound) {
		s.recordGuildMembership(ctx, link, false)
		return
	}
	if err != nil {
		s.log.Warn("discord sync: loading the member failed",
			append([]any{"user_id", userID, "discord_user_id", link.DiscordUserID}, discord.ErrorLogAttributes(err)...)...)
		return
	}

	// 3. Compare and change
	if err := s.syncMember(ctx, run, member, run.accountStateFor(user), &Report{}, true); err != nil {
		s.log.Warn("discord sync: updating the member failed",
			append([]any{"user_id", userID, "discord_user_id", link.DiscordUserID}, discord.ErrorLogAttributes(err)...)...)
	}
	s.recordGuildMembership(ctx, link, true)
}

// RemoveMember takes everything Respawn gave a Discord member: all mapped roles it holds and
// – with nickname sync on, unless it owns the server – the nickname. Used when a link is
// removed or replaced and before a linked account is deleted. A member that is not on the
// server needs nothing. Best effort and never waiting, like SyncUser – it needs only the
// Discord account, so it may also run after the Respawn account is gone.
func (s *Service) RemoveMember(ctx context.Context, discordUserID string) {
	if !s.IsConnectionUsable() || discordUserID == "" {
		return
	}
	s.gate.Submit(ctx, singleUpdate{clearedDiscordUserID: discordUserID})
}

// removeMember is the body of RemoveMember; the gate is held.
func (s *Service) removeMember(ctx context.Context, discordUserID string) {
	run, err := s.prepare(ctx)
	if err != nil {
		s.log.Warn("discord sync: preparing failed", append([]any{"discord_user_id", discordUserID}, discord.ErrorLogAttributes(err)...)...)
		return
	}
	member, err := run.client.GuildMember(ctx, run.settings.GuildID, discordUserID)
	if errors.Is(err, discord.ErrNotFound) {
		return
	}
	if err != nil {
		s.log.Warn("discord sync: loading the member failed", append([]any{"discord_user_id", discordUserID}, discord.ErrorLogAttributes(err)...)...)
		return
	}
	// "Linked but locked" is exactly what is wanted: no mapped roles, nickname reset
	if err := s.syncMember(ctx, run, member, accountState{IsLinked: true}, &Report{}, true); err != nil {
		s.log.Warn("discord sync: clearing the member failed", append([]any{"discord_user_id", discordUserID}, discord.ErrorLogAttributes(err)...)...)
	}
}

// RemoveDiscordRoles takes Discord roles that no Respawn role is mapped to any more from
// every member who has them (rule 5). The full run would not do it: unmapped roles are no
// longer Respawn's. Best effort and never waiting, like SyncUser.
func (s *Service) RemoveDiscordRoles(ctx context.Context, discordRoleIDs []string) {
	if !s.IsConnectionUsable() || len(discordRoleIDs) == 0 {
		return
	}
	s.gate.Submit(ctx, singleUpdate{removedDiscordRoleIDs: strings.Join(discordRoleIDs, ",")})
}

// removeDiscordRoles is the body of RemoveDiscordRoles; the gate is held. Nobody makes up for what is left when it
// stops early, so the last line in the log names the roles for whoever takes them away by hand.
func (s *Service) removeDiscordRoles(ctx context.Context, discordRoleIDs []string) {
	if err := s.takeRolesFromEverybody(ctx, discordRoleIDs); err != nil {
		s.log.Warn("discord sync: stopped removing unmapped roles, some members may still have them",
			append([]any{"discord_role_ids", strings.Join(discordRoleIDs, ",")}, discord.ErrorLogAttributes(err)...)...)
	}
}

// takeRolesFromEverybody removes the roles from every member who has one. A member it fails for is in the log and does not
// stop the others; the error says why it ended before it was through.
func (s *Service) takeRolesFromEverybody(ctx context.Context, discordRoleIDs []string) error {
	// 1. All members
	settings := s.discord.Current()
	client, err := s.discord.Client()
	if err != nil {
		return err
	}
	members, err := client.ListGuildMembers(ctx, settings.GuildID)
	if err != nil {
		return err
	}

	// 2. Remove from everybody who has one of them (bots too: the role was Respawn's)
	for _, member := range members {
		for _, roleID := range member.RoleIDs {
			if !slices.Contains(discordRoleIDs, roleID) {
				continue
			}
			err := client.RemoveMemberRole(ctx, settings.GuildID, member.UserID, roleID)
			if err == nil {
				continue
			}
			s.log.Warn("discord sync: removing an unmapped role failed",
				append([]any{"discord_user_id", member.UserID, "discord_role_id", roleID}, discord.ErrorLogAttributes(err)...)...)
			if !isMemberProblem(err) && hasDiscordFailed(ctx, client, settings.GuildID, err) {
				return err
			}
		}
	}
	return nil
}

// HandleRoleDeleted is called after a Respawn role was deleted; discordRoleID is the Discord
// role it was mapped to (read before the deletion – the cascade removed the mapping). If no
// other Respawn role uses that Discord role, everybody loses it; otherwise a full run takes
// it from the members who only had it through the deleted role.
func (s *Service) HandleRoleDeleted(ctx context.Context, discordRoleID string) {
	if !s.IsConnectionUsable() || discordRoleID == "" {
		return
	}
	mappings, err := s.discord.ListRoleMappings(ctx)
	if err != nil {
		s.log.Warn("discord sync: loading the role mapping failed", "error", err)
		return
	}
	if !slices.ContainsFunc(mappings, func(mapping discord.RoleMapping) bool { return mapping.DiscordRoleID == discordRoleID }) {
		s.RemoveDiscordRoles(ctx, []string{discordRoleID})
		return
	}
	if _, err := s.Synchronize(ctx); err != nil {
		s.log.Warn("discord sync after a deleted role failed", "error", err)
	}
}
