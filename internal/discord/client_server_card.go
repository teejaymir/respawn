// The REST calls of the Discord server card (server_card.go): the public profile of the server,
// its invites and the images from Discord's CDN.

package discord

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"

	"respawn/web"
)

// imageHashPattern is what Discord's image hashes look like: 32 hexadecimal characters, with
// the prefix "a_" for animated images. A hash is checked before it goes into a CDN path.
var imageHashPattern = regexp.MustCompile(`^(a_)?[0-9a-f]{32}$`)

// invitePattern is what an invite code looks like: letters, digits and hyphens. Vanity URLs
// are lowercase words with hyphens, generated invites are 7 to 10 characters of letters and digits.
var invitePattern = regexp.MustCompile(`^[A-Za-z0-9-]{1,32}$`)

// maxGuildNameRunes is the longest server name Discord allows.
const maxGuildNameRunes = 100

// GuildProfile is what the server card shows of the server: name, the hashes of icon and
// banner (the images come from the CDN, see DownloadImage) and the approximate counts of
// members and members online.
type GuildProfile struct {
	ID   string
	Name string
	// IconHash and BannerHash are checked against imageHashPattern; "" = the server has none
	// (a banner needs boost level 2).
	IconHash   string
	BannerHash string
	// VanityURLCode is the code of the server's own invite address (discord.gg/<code>); ""
	// = none (communities and boosted servers can have one).
	VanityURLCode string
	// MemberCount and OnlineCount are Discord's approximate_member_count and
	// approximate_presence_count; the latter is 0 when the server does not share presences.
	MemberCount int
	OnlineCount int
}

// GuildProfile returns the public face of a server (GET /guilds/{id}?with_counts=true);
// ErrNotFound when the bot is not on it. Hashes and codes that do not look as expected are
// dropped instead of failing the call: the card then simply shows no image or builds no
// vanity link.
func (c *Client) GuildProfile(ctx context.Context, guildID string) (GuildProfile, error) {
	var answer struct {
		ID                       string  `json:"id"`
		Name                     string  `json:"name"`
		Icon                     *string `json:"icon"`
		Banner                   *string `json:"banner"`
		VanityURLCode            *string `json:"vanity_url_code"`
		ApproximateMemberCount   int     `json:"approximate_member_count"`
		ApproximatePresenceCount int     `json:"approximate_presence_count"`
	}
	if err := c.call(ctx, http.MethodGet, "/guilds/"+url.PathEscape(guildID)+"?with_counts=true", nil, &answer); err != nil {
		return GuildProfile{}, err
	}
	if !IsSnowflake(answer.ID) || answer.Name == "" {
		return GuildProfile{}, fmt.Errorf("%w: server without valid ID or name", ErrUnavailable)
	}
	profile := GuildProfile{ID: answer.ID, Name: web.TruncateRunes(answer.Name, maxGuildNameRunes),
		MemberCount: max(answer.ApproximateMemberCount, 0), OnlineCount: max(answer.ApproximatePresenceCount, 0)}
	if answer.Icon != nil && imageHashPattern.MatchString(*answer.Icon) {
		profile.IconHash = *answer.Icon
	}
	if answer.Banner != nil && imageHashPattern.MatchString(*answer.Banner) {
		profile.BannerHash = *answer.Banner
	}
	if answer.VanityURLCode != nil && invitePattern.MatchString(*answer.VanityURLCode) {
		profile.VanityURLCode = *answer.VanityURLCode
	}
	return profile, nil
}

// CreateChannelInvite creates a permanent invite in a channel (POST /channels/{id}/invites)
// and returns its code. unique=false lets Discord hand back an existing invite with the same
// settings instead of creating one more. Errors: ErrNotFound (unknown channel), ErrForbidden
// (the bot may not create invites there), ErrRateLimited, ErrUnavailable.
func (c *Client) CreateChannelInvite(ctx context.Context, channelID string) (string, error) {
	request := map[string]any{"max_age": 0, "max_uses": 0, "temporary": false, "unique": false}
	var answer struct {
		Code string `json:"code"`
	}
	if err := c.call(ctx, http.MethodPost, "/channels/"+url.PathEscape(channelID)+"/invites", request, &answer); err != nil {
		return "", err
	}
	if !invitePattern.MatchString(answer.Code) {
		return "", fmt.Errorf("%w: invite without valid code", ErrUnavailable)
	}
	return answer.Code, nil
}

// InviteGuildID returns the server an invite leads to (GET /invites/{code}); ErrNotFound when it was
// revoked or deleted. "" when Discord does not name a server: the field is optional in its answer,
// although an invite to a channel of a server always has one.
func (c *Client) InviteGuildID(ctx context.Context, inviteCode string) (string, error) {
	var answer struct {
		Guild struct {
			ID string `json:"id"`
		} `json:"guild"`
	}
	if err := c.call(ctx, http.MethodGet, "/invites/"+url.PathEscape(inviteCode), nil, &answer); err != nil {
		return "", err
	}
	return answer.Guild.ID, nil
}

// maxServerImageBytes limits one downloaded server image (icon or banner): Discord's images
// are a few ten kilobytes at the requested size, a larger answer is not what was asked for.
const maxServerImageBytes = 2 << 20

// DownloadImage fetches a PNG image from Discord's CDN (imageURL is the full address; no
// bot token is sent there) and returns its bytes. It is limited to maxServerImageBytes, and
// the content must really be a PNG – the bytes are later served from Respawn's own address,
// so only what is checked here may be served. Errors: ErrNotFound (no such image),
// ErrUnavailable (not reachable, too large, not a PNG).
func (c *Client) DownloadImage(ctx context.Context, imageURL string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, imageURL, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	request.Header.Set("User-Agent", userAgent)
	response, err := c.httpClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, unwrapURLError(err))
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: image answered %d", ErrUnavailable, response.StatusCode)
	}
	// One byte more than the limit tells "exactly at the limit" from "larger"
	data, err := io.ReadAll(io.LimitReader(response.Body, maxServerImageBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: reading image: %w", ErrUnavailable, err)
	}
	if len(data) > maxServerImageBytes {
		return nil, fmt.Errorf("%w: image larger than %d bytes", ErrUnavailable, maxServerImageBytes)
	}
	if http.DetectContentType(data) != "image/png" {
		return nil, fmt.Errorf("%w: image is not a PNG", ErrUnavailable)
	}
	return data, nil
}
