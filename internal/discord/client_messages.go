// The REST calls that post messages, into a channel of the server or as a direct message.

package discord

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
)

// CreateDirectMessageChannel opens the direct message channel with a Discord user
// (POST /users/@me/channels) and returns its ID. Discord returns the same channel every
// time, so callers remember it (discord_links.dm_channel_id) instead of asking again.
func (c *Client) CreateDirectMessageChannel(ctx context.Context, recipientUserID string) (string, error) {
	var channel struct {
		ID string `json:"id"`
	}
	if err := c.call(ctx, http.MethodPost, "/users/@me/channels", map[string]string{"recipient_id": recipientUserID}, &channel); err != nil {
		return "", err
	}
	if !IsSnowflake(channel.ID) {
		return "", fmt.Errorf("%w: direct message channel without valid ID", ErrUnavailable)
	}
	return channel.ID, nil
}

// SendMessage posts content into a channel (POST /channels/{id}/messages) – a server
// channel or a direct message channel. allowed_mentions is always sent with an empty parse
// list: whatever the text contains (@everyone, @here, role or user mentions from team or
// tournament names), Discord notifies nobody. Errors: ErrCannotMessageUser (the member
// does not take direct messages), ErrNotFound (unknown channel), ErrForbidden (the bot may
// not write there), ErrRateLimited, ErrUnavailable.
func (c *Client) SendMessage(ctx context.Context, channelID, content string) error {
	return c.sendMessage(ctx, channelID, content, map[string][]string{"parse": {}})
}

// SendMessageMentioningRole posts content like SendMessage, but lets Discord notify exactly
// one role (allowed_mentions {"parse": [], "roles": [roleID]}): the content mentions it with
// <@&roleID>; @everyone, @here, users and every other role in the text still notify nobody.
// Discord only notifies the role when it is mentionable or the bot has
// PermissionMentionEveryone. Errors as with SendMessage.
func (c *Client) SendMessageMentioningRole(ctx context.Context, channelID, content, roleID string) error {
	return c.sendMessage(ctx, channelID, content, map[string][]string{"parse": {}, "roles": {roleID}})
}

// sendMessage posts content with the given allowed_mentions (POST /channels/{id}/messages).
func (c *Client) sendMessage(ctx context.Context, channelID, content string, allowedMentions map[string][]string) error {
	request := map[string]any{"content": content, "allowed_mentions": allowedMentions}
	return c.call(ctx, http.MethodPost, "/channels/"+url.PathEscape(channelID)+"/messages", request, nil)
}
