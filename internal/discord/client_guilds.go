// The REST calls about the server: channels with their permission overwrites, roles, and members with their
// roles and nicknames.

package discord

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

// ---------- Servers and channels ----------

// Discord channel types Respawn can post announcements in, or create invites for.
const (
	ChannelTypeGuildText         = 0
	ChannelTypeGuildVoice        = 2
	ChannelTypeGuildAnnouncement = 5
	ChannelTypeGuildStage        = 13
	ChannelTypeGuildForum        = 15
)

// parsePermissions reads a permission bitfield that Discord sends as a decimal string.
func parsePermissions(value string) (PermissionBits, error) {
	if value == "" {
		return 0, nil
	}
	bits, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: permission bitfield %q: %w", ErrUnavailable, value, err)
	}
	return PermissionBits(bits), nil
}

// GuildSummary is a server as listed in the bot's server list.
type GuildSummary struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// BotGuilds lists the servers the bot is on (GET /users/@me/guilds; up to 200, which is
// plenty – one bot serves one Respawn).
func (c *Client) BotGuilds(ctx context.Context) ([]GuildSummary, error) {
	var guilds []GuildSummary
	if err := c.call(ctx, http.MethodGet, "/users/@me/guilds", nil, &guilds); err != nil {
		return nil, err
	}
	return guilds, nil
}

// PermissionOverwrite changes the permissions of a role or member in one channel.
type PermissionOverwrite struct {
	ID    string // role or user ID
	Type  int    // OverwriteTypeRole or OverwriteTypeMember
	Allow PermissionBits
	Deny  PermissionBits
}

// The two kinds of permission overwrites.
const (
	OverwriteTypeRole   = 0
	OverwriteTypeMember = 1
)

// Channel is a channel of a server.
type Channel struct {
	ID                   string
	Name                 string
	Type                 int // ChannelTypeGuildText, ChannelTypeGuildAnnouncement, …
	Position             int
	PermissionOverwrites []PermissionOverwrite
}

// TakesMessages reports whether the bot can post into the channel: text and announcement
// channels (voice, category, forum and thread channels cannot be chosen).
func (channel Channel) TakesMessages() bool {
	return channel.Type == ChannelTypeGuildText || channel.Type == ChannelTypeGuildAnnouncement
}

// TakesInvites reports whether an invite can lead to the channel: text, voice, announcement,
// stage and forum channels (categories and threads cannot).
func (channel Channel) TakesInvites() bool {
	switch channel.Type {
	case ChannelTypeGuildText, ChannelTypeGuildVoice, ChannelTypeGuildAnnouncement, ChannelTypeGuildStage, ChannelTypeGuildForum:
		return true
	}
	return false
}

// GuildChannels lists the channels of a server (GET /guilds/{id}/channels).
func (c *Client) GuildChannels(ctx context.Context, guildID string) ([]Channel, error) {
	var answer []struct {
		ID                   string `json:"id"`
		Name                 string `json:"name"`
		Type                 int    `json:"type"`
		Position             int    `json:"position"`
		PermissionOverwrites []struct {
			ID    string `json:"id"`
			Type  int    `json:"type"`
			Allow string `json:"allow"`
			Deny  string `json:"deny"`
		} `json:"permission_overwrites"`
	}
	if err := c.call(ctx, http.MethodGet, "/guilds/"+url.PathEscape(guildID)+"/channels", nil, &answer); err != nil {
		return nil, err
	}
	channels := make([]Channel, 0, len(answer))
	for _, channelAnswer := range answer {
		channel := Channel{ID: channelAnswer.ID, Name: channelAnswer.Name, Type: channelAnswer.Type, Position: channelAnswer.Position}
		for _, overwriteAnswer := range channelAnswer.PermissionOverwrites {
			allow, err := parsePermissions(overwriteAnswer.Allow)
			if err != nil {
				return nil, err
			}
			deny, err := parsePermissions(overwriteAnswer.Deny)
			if err != nil {
				return nil, err
			}
			channel.PermissionOverwrites = append(channel.PermissionOverwrites,
				PermissionOverwrite{ID: overwriteAnswer.ID, Type: overwriteAnswer.Type, Allow: allow, Deny: deny})
		}
		channels = append(channels, channel)
	}
	return channels, nil
}

// ---------- Roles ----------

// Role is a role of a server. A higher Position is further up in the hierarchy; the bot
// can only assign roles below its own highest role. IsManaged roles belong to integrations
// (bots, boosts) and cannot be assigned at all.
type Role struct {
	ID          string
	Name        string
	Position    int
	Permissions PermissionBits
	IsManaged   bool
	// IsMentionable: everybody may mention the role; otherwise only members with
	// PermissionMentionEveryone (the ticket posts check that for the bot).
	IsMentionable bool
}

// roleAnswer is a role as Discord sends it (permissions as a string).
type roleAnswer struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Position    int    `json:"position"`
	Permissions string `json:"permissions"`
	IsManaged   bool   `json:"managed"`
	Mentionable bool   `json:"mentionable"`
}

// toRoles converts Discord's role list.
func toRoles(answers []roleAnswer) ([]Role, error) {
	roles := make([]Role, 0, len(answers))
	for _, answer := range answers {
		permissions, err := parsePermissions(answer.Permissions)
		if err != nil {
			return nil, err
		}
		roles = append(roles, Role{ID: answer.ID, Name: answer.Name, Position: answer.Position,
			Permissions: permissions, IsManaged: answer.IsManaged, IsMentionable: answer.Mentionable})
	}
	return roles, nil
}

// Guild is a server with its roles.
type Guild struct {
	ID      string
	Name    string
	OwnerID string // the owner has every permission
	Roles   []Role
}

// Guild returns a server with its roles (GET /guilds/{id}); ErrNotFound when the bot is not on it.
func (c *Client) Guild(ctx context.Context, guildID string) (Guild, error) {
	var answer struct {
		ID      string       `json:"id"`
		Name    string       `json:"name"`
		OwnerID string       `json:"owner_id"`
		Roles   []roleAnswer `json:"roles"`
	}
	if err := c.call(ctx, http.MethodGet, "/guilds/"+url.PathEscape(guildID), nil, &answer); err != nil {
		return Guild{}, err
	}
	roles, err := toRoles(answer.Roles)
	if err != nil {
		return Guild{}, err
	}
	return Guild{ID: answer.ID, Name: answer.Name, OwnerID: answer.OwnerID, Roles: roles}, nil
}

// GuildRoles lists the roles of a server (GET /guilds/{id}/roles).
func (c *Client) GuildRoles(ctx context.Context, guildID string) ([]Role, error) {
	var answer []roleAnswer
	if err := c.call(ctx, http.MethodGet, "/guilds/"+url.PathEscape(guildID)+"/roles", nil, &answer); err != nil {
		return nil, err
	}
	return toRoles(answer)
}

// CreateGuildRole creates a role without permissions that cannot be mentioned
// (POST /guilds/{id}/roles); Discord puts it at position 1, right above @everyone. The bot
// needs Manage Roles, otherwise ErrForbidden.
func (c *Client) CreateGuildRole(ctx context.Context, guildID, name string) (Role, error) {
	var answer roleAnswer
	request := map[string]any{"name": name, "permissions": "0", "mentionable": false}
	if err := c.call(ctx, http.MethodPost, "/guilds/"+url.PathEscape(guildID)+"/roles", request, &answer); err != nil {
		return Role{}, err
	}
	roles, err := toRoles([]roleAnswer{answer})
	if err != nil {
		return Role{}, err
	}
	if !IsSnowflake(roles[0].ID) {
		return Role{}, fmt.Errorf("%w: created role without a valid id", ErrUnavailable)
	}
	return roles[0], nil
}

// ---------- Members ----------

// Member is a member of a server.
type Member struct {
	UserID   string
	Username string
	IsBot    bool
	RoleIDs  []string // without @everyone, which every member has implicitly
	Nick     string   // server nickname; "" = none
}

// memberAnswer is a member as Discord sends it (the user nested, nick null without one).
type memberAnswer struct {
	User struct {
		ID       string `json:"id"`
		Username string `json:"username"`
		IsBot    bool   `json:"bot"`
	} `json:"user"`
	Roles []string `json:"roles"`
	Nick  *string  `json:"nick"` // null = no nickname
}

// toMember converts Discord's member object.
func (answer memberAnswer) toMember() Member {
	member := Member{UserID: answer.User.ID, Username: answer.User.Username, IsBot: answer.User.IsBot, RoleIDs: answer.Roles}
	if answer.Nick != nil {
		member.Nick = *answer.Nick
	}
	return member
}

// memberPath is the API path of one member of a server.
func memberPath(guildID, userID string) string {
	return "/guilds/" + url.PathEscape(guildID) + "/members/" + url.PathEscape(userID)
}

// GuildMember returns one member of a server (GET /guilds/{guild}/members/{user});
// ErrNotFound when the user is not on the server.
func (c *Client) GuildMember(ctx context.Context, guildID, userID string) (Member, error) {
	var answer memberAnswer
	if err := c.call(ctx, http.MethodGet, memberPath(guildID, userID), nil, &answer); err != nil {
		return Member{}, err
	}
	return answer.toMember(), nil
}

// Paging of the member list: Discord returns at most memberPageSize members per request,
// ordered by user ID; the next page starts after the last ID of the previous one.
// maxGuildMembers bounds the whole list, so a misbehaving answer cannot loop forever or
// fill the memory (a LAN party's server is far smaller).
const (
	memberPageSize  = 1000
	maxGuildMembers = 100_000
)

// ListGuildMembers returns all members of a server, bots included (GET
// /guilds/{id}/members?limit=1000&after=…, page by page). Needs the Server Members Intent;
// without it Discord answers 403 (ErrForbidden).
func (c *Client) ListGuildMembers(ctx context.Context, guildID string) ([]Member, error) {
	var members []Member
	afterUserID := "0"
	for {
		// 1. One page after the last user ID seen
		query := url.Values{"limit": {strconv.Itoa(memberPageSize)}, "after": {afterUserID}}.Encode()
		var page []memberAnswer
		if err := c.call(ctx, http.MethodGet, "/guilds/"+url.PathEscape(guildID)+"/members?"+query, nil, &page); err != nil {
			return nil, err
		}
		for _, answer := range page {
			members = append(members, answer.toMember())
		}

		// 2. A short page is the last one; a page that does not move on is broken
		if len(page) < memberPageSize {
			return members, nil
		}
		lastUserID := page[len(page)-1].User.ID
		if lastUserID == afterUserID || len(members) >= maxGuildMembers {
			return nil, fmt.Errorf("%w: member list of guild %s does not end", ErrUnavailable, guildID)
		}
		afterUserID = lastUserID
	}
}

// AddMemberRole gives a member a role (PUT /guilds/{guild}/members/{user}/roles/{role}).
// The bot needs Manage Roles and a highest role above the role; otherwise ErrForbidden.
// Unknown member or role: ErrNotFound.
func (c *Client) AddMemberRole(ctx context.Context, guildID, userID, roleID string) error {
	return c.call(ctx, http.MethodPut, memberPath(guildID, userID)+"/roles/"+url.PathEscape(roleID), nil, nil)
}

// RemoveMemberRole takes a role from a member (DELETE /guilds/{guild}/members/{user}/roles/{role});
// errors as with AddMemberRole.
func (c *Client) RemoveMemberRole(ctx context.Context, guildID, userID, roleID string) error {
	return c.call(ctx, http.MethodDelete, memberPath(guildID, userID)+"/roles/"+url.PathEscape(roleID), nil, nil)
}

// SetMemberNick changes a member's server nickname (PATCH /guilds/{guild}/members/{user}
// with only the field nick, so nothing else of the member changes). An empty nick is sent
// as null, which resets the nickname. The server owner and members whose highest role is
// not below the bot's cannot be renamed: ErrForbidden.
func (c *Client) SetMemberNick(ctx context.Context, guildID, userID, nick string) error {
	var nickValue *string // nil = JSON null
	if nick != "" {
		nickValue = &nick
	}
	return c.call(ctx, http.MethodPatch, memberPath(guildID, userID), map[string]*string{"nick": nickValue}, nil)
}
