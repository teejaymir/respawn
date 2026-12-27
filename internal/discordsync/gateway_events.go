// Events of the Discord gateway: members who join, change or leave the server are corrected at once. Best effort.

package discordsync

import (
	"context"
	"errors"

	"respawn/internal/auth"
	"respawn/internal/discord"
	"respawn/internal/discord/gateway"
)

// CorrectMember brings a member in line as a gateway event (GUILD_MEMBER_ADD or
// GUILD_MEMBER_UPDATE) carries it – no extra request for the member (rule 9). Linked members
// get their roles and nickname and count as on the server; unlinked ones lose mapped roles.
// Respawn's own changes come back as such events and then find nothing to do, so there is no
// loop. Failures are warnings only. Called by the gateway runner, not a request: it waits for
// a running full run (the event carries the member as it is now, it cannot be queued by key).
func (s *Service) CorrectMember(ctx context.Context, member discord.Member) {
	if !s.IsConnectionUsable() || member.UserID == "" {
		return
	}
	s.gate.Run(ctx, func() { s.correctMember(ctx, member) })
}

// correctMember is the body of CorrectMember; the gate is held.
func (s *Service) correctMember(ctx context.Context, member discord.Member) {
	// 1. The linked account, if any
	link, err := s.discord.GetLinkByDiscordUserID(ctx, member.UserID)
	isLinked := err == nil
	if err != nil && !errors.Is(err, discord.ErrNotLinked) {
		s.log.Warn("discord sync: loading the link failed", "discord_user_id", member.UserID, "error", err)
		return
	}
	var user auth.User
	if isLinked {
		user, err = s.users.GetUser(ctx, link.UserID)
		if errors.Is(err, auth.ErrNotFound) {
			isLinked = false // deleted meanwhile; the cascade removed the link as well
		} else if err != nil {
			s.log.Warn("discord sync: loading the account failed", "user_id", link.UserID, "error", err)
			return
		}
	}

	// 2. Compare and change
	run, err := s.prepare(ctx)
	if err != nil {
		s.log.Warn("discord sync: preparing failed", append([]any{"discord_user_id", member.UserID}, discord.ErrorLogAttributes(err)...)...)
		return
	}
	var account accountState
	if isLinked {
		account = run.accountStateFor(user)
	}
	if err := s.syncMember(ctx, run, member, account, &Report{}, true); err != nil {
		s.log.Warn("discord sync: correcting the member failed",
			append([]any{"discord_user_id", member.UserID}, discord.ErrorLogAttributes(err)...)...)
	}
	if isLinked {
		s.recordGuildMembership(ctx, link, true)
	}
}

// MemberLeft records that a Discord account left the server (GUILD_MEMBER_REMOVE): a linked
// account is no longer on the server. Best effort; like CorrectMember it waits for a running
// full run.
func (s *Service) MemberLeft(ctx context.Context, discordUserID string) {
	if !s.IsConnectionUsable() || discordUserID == "" {
		return
	}
	s.gate.Run(ctx, func() { s.recordMemberLeft(ctx, discordUserID) })
}

// recordMemberLeft is the body of MemberLeft; the gate is held.
func (s *Service) recordMemberLeft(ctx context.Context, discordUserID string) {
	link, err := s.discord.GetLinkByDiscordUserID(ctx, discordUserID)
	if errors.Is(err, discord.ErrNotLinked) {
		return
	}
	if err != nil {
		s.log.Warn("discord sync: loading the link failed", "discord_user_id", discordUserID, "error", err)
		return
	}
	s.recordGuildMembership(ctx, link, false)
}

// GatewayHandler passes the events of the gateway (internal/discord/gateway) to the
// synchronisation; internal/app hands it to discord.Service.RunGateway. Only events of the
// configured server count – the bot may be on others.
type GatewayHandler struct {
	service *Service
}

// NewGatewayHandler creates the handler for service.
func NewGatewayHandler(service *Service) *GatewayHandler {
	return &GatewayHandler{service: service}
}

// isConfiguredGuild reports whether an event belongs to the managed server.
func (h *GatewayHandler) isConfiguredGuild(guildID string) bool {
	return guildID != "" && guildID == h.service.discord.Current().GuildID
}

// OnReady runs a full synchronisation: events may have been missed while the bot was offline.
func (h *GatewayHandler) OnReady(ctx context.Context) {
	if !h.service.IsConnectionUsable() {
		return
	}
	if _, err := h.service.Synchronize(ctx); err != nil && ctx.Err() == nil {
		h.service.log.Warn("discord sync after gateway ready failed", "error", err)
	}
}

// OnMemberAdd corrects a member who joined the server.
func (h *GatewayHandler) OnMemberAdd(ctx context.Context, member gateway.Member) {
	if h.isConfiguredGuild(member.GuildID) {
		h.service.CorrectMember(ctx, toDiscordMember(member))
	}
}

// OnMemberUpdate corrects a member whose roles or nickname changed.
func (h *GatewayHandler) OnMemberUpdate(ctx context.Context, member gateway.Member) {
	if h.isConfiguredGuild(member.GuildID) {
		h.service.CorrectMember(ctx, toDiscordMember(member))
	}
}

// OnMemberRemove records a member who left the server.
func (h *GatewayHandler) OnMemberRemove(ctx context.Context, guildID, userID string) {
	if h.isConfiguredGuild(guildID) {
		h.service.MemberLeft(ctx, userID)
	}
}

// toDiscordMember converts the member of an event.
func toDiscordMember(member gateway.Member) discord.Member {
	return discord.Member{UserID: member.UserID, Username: member.Username, IsBot: member.IsBot,
		RoleIDs: member.RoleIDs, Nick: member.Nick}
}
