// Refreshing the server card (server_card.go): asks Discord for the server, the invite and the images and
// publishes what it says.

package discord

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
)

// SetCDNBaseURL replaces the address of Discord's CDN (for the integration tests, which point it
// at the fake Discord); empty keeps the real one. Called once while the app is wired, before
// requests arrive.
func (s *Service) SetCDNBaseURL(cdnBaseURL string) {
	if cdnBaseURL == "" {
		return
	}
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.cdnBaseURL = cdnBaseURL
}

// ServerCardWakeups delivers a value whenever the settings were saved – cmd/server then runs
// RefreshServerCard at once instead of waiting for the next tick. Reading it is optional.
func (s *Service) ServerCardWakeups() <-chan struct{} {
	return s.serverCard.wakeups
}

// wakeServerCard queues one wake-up for the ticker; none more while one is pending.
func (s *Service) wakeServerCard() {
	select {
	case s.serverCard.wakeups <- struct{}{}:
	default:
	}
}

// RefreshServerCard asks Discord for the current state of the card and publishes it. Without a
// usable connection or with the card switched off it empties the card. Nothing returns an error:
// failures are logged and remembered as a problem for Admin → Discord, and a Discord that is
// not reachable leaves the last state in place (the counts age, the card stays). Runs never
// overlap. The ticker calls it every 10 minutes and after every save, the save of the card
// itself directly.
func (s *Service) RefreshServerCard(ctx context.Context) {
	if s == nil {
		return
	}
	memory := &s.serverCard
	memory.refreshMutex.Lock()
	defer memory.refreshMutex.Unlock()
	// A wake-up that arrived before this run is served by it (the settings are read below)
	select {
	case <-memory.wakeups:
	default:
	}

	// 1. Switched off, or the connection is not usable: nothing to show
	settings := s.Current()
	if !settings.IsUsable() || !settings.IsServerCardEnabled {
		memory.replace(nil, "")
		return
	}
	refreshContext, cancel := context.WithTimeout(ctx, serverCardRefreshTimeout)
	defer cancel()
	client := newClient(s.baseURL, settings.BotToken, s.httpClient)
	previous := memory.current()
	if previous != nil && previous.guildID != settings.GuildID {
		previous = nil // another server was chosen: nothing of the old one is reused
	}

	// 2. The links: one query, so the buttons follow the table even if a row was written around the
	//    service. Failing to read them keeps the states of before.
	s.reloadLinkedMembers(ctx)

	// 3. The server itself. A server the bot cannot see any more hides the card; Discord not
	//    being reachable keeps what is there.
	profile, err := client.GuildProfile(refreshContext, settings.GuildID)
	if err != nil {
		s.logServerCardFailure(ctx, "discord server card could not read the server", err)
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrForbidden) || errors.Is(err, ErrInvalidToken) {
			memory.replace(nil, ServerCardProblemServerUnavailable)
		} else {
			memory.replace(previous, ServerCardProblemUnreachable)
		}
		return
	}

	// 4. Invite and images; a failure of one does not hide the rest of the card
	inviteCode, problem := s.resolveInviteCode(refreshContext, client, settings, profile)
	snapshot := &serverCardSnapshot{guildID: settings.GuildID, name: profile.Name, memberCount: profile.MemberCount,
		onlineCount: profile.OnlineCount, iconHash: profile.IconHash, bannerHash: profile.BannerHash, refreshedAt: s.now()}
	if inviteCode != "" {
		snapshot.inviteURL = inviteLinkBaseURL + inviteCode
	}
	var previousIconHash, previousBannerHash string
	var previousIconPNG, previousBannerPNG []byte
	if previous != nil {
		previousIconHash, previousIconPNG = previous.iconHash, previous.iconPNG
		previousBannerHash, previousBannerPNG = previous.bannerHash, previous.bannerPNG
	}
	var isIconLoaded, isBannerLoaded bool
	snapshot.iconPNG, isIconLoaded = s.loadServerImage(refreshContext, client, profile.IconHash, previousIconHash, previousIconPNG,
		"icons", settings.GuildID, serverIconSize)
	snapshot.bannerPNG, isBannerLoaded = s.loadServerImage(refreshContext, client, profile.BannerHash, previousBannerHash, previousBannerPNG,
		"banners", settings.GuildID, serverBannerSize)
	if problem == "" && (!isIconLoaded || !isBannerLoaded) {
		problem = ServerCardProblemImages
	}

	// 5. Publish
	memory.replace(snapshot, problem)
}

// resolveInviteCode picks the invite the card links to and reports what is wrong, if anything:
//  1. the server's vanity URL, if it has one;
//  2. the invite the bot created before (remembered in settings.InviteCode), as long as Discord
//     still knows it and it leads to the chosen server;
//  3. a new permanent invite in the chosen channel, which is then remembered, so that a restart
//     or the next refresh does not create another.
//
// Without a vanity URL and without a channel there is no invite (ServerCardProblemNoInvite). Channel
// and code may still be those of a server that was managed before: choosing another one did not always
// clear them. As soon as Discord names the other server, such an invite is forgotten and no longer shown,
// and none is ever created there (ServerCardProblemInviteDenied) until someone chooses a channel again.
// Only an invite that was never checked stays visible while Discord does not answer: an outage must not
// take the button from every server.
func (s *Service) resolveInviteCode(ctx context.Context, client *Client, settings Settings, profile GuildProfile) (inviteCode, problem string) {
	// 1. Vanity URL
	if profile.VanityURLCode != "" {
		return profile.VanityURLCode, ""
	}
	if settings.InviteChannelID == "" {
		return "", ServerCardProblemNoInvite
	}

	// 2. The remembered invite: when Discord cannot say whether it is still valid, keep trusting it. One
	//    without a server proves nothing and is replaced – step 3 only creates invites of the chosen server
	if settings.InviteCode != "" {
		inviteGuildID, err := client.InviteGuildID(ctx, settings.InviteCode)
		switch {
		case errors.Is(err, ErrNotFound): // revoked
		case err != nil:
			s.logServerCardFailure(ctx, "discord server card could not check the invite", err)
			return settings.InviteCode, ServerCardProblemUnreachable
		case inviteGuildID == settings.GuildID:
			return settings.InviteCode, ""
		case inviteGuildID != "":
			s.log.Warn("discord server card remembers an invite of another server", "guild_id", settings.GuildID,
				"invite_guild_id", inviteGuildID)
			// Forget it, or the next refresh would trust it again if Discord does not answer then
			s.rememberInviteCode(ctx, settings.InviteChannelID, "")
			return "", ServerCardProblemInviteDenied
		}
	}

	// 3. A new one, only in a channel of the chosen server: the bot may still be on the former one
	createdCode, err := s.createInvite(ctx, client, settings)
	if err != nil {
		s.logServerCardFailure(ctx, "discord server card could not create an invite", err)
		if errors.Is(err, ErrForbidden) || errors.Is(err, ErrNotFound) {
			return "", ServerCardProblemInviteDenied
		}
		return "", ServerCardProblemUnreachable
	}
	s.rememberInviteCode(ctx, settings.InviteChannelID, createdCode)
	return createdCode, ""
}

// createInvite creates an invite in the stored channel after checking that the chosen server has it;
// ErrNotFound when it does not, so nothing is ever created on another server.
func (s *Service) createInvite(ctx context.Context, client *Client, settings Settings) (string, error) {
	channels, err := client.GuildChannels(ctx, settings.GuildID)
	if err != nil {
		return "", err
	}
	if !slices.ContainsFunc(channels, func(channel Channel) bool { return channel.ID == settings.InviteChannelID }) {
		return "", fmt.Errorf("%w: the server has no channel %s", ErrNotFound, settings.InviteChannelID)
	}
	return client.CreateChannelInvite(ctx, settings.InviteChannelID)
}

// rememberInviteCode stores the code of a created invite ("" = forget the remembered one), if the invite channel is still the one
// it was created in (an administrator may have chosen another while the request ran). A failed
// save only means the next refresh creates (or, thanks to unique=false, receives) one again.
func (s *Service) rememberInviteCode(ctx context.Context, inviteChannelID, inviteCode string) {
	if s.store == nil { // unit tests without a database
		s.updateRememberedInviteCode(inviteChannelID, inviteCode)
		return
	}
	isSaved, err := s.store.SaveInviteCode(ctx, inviteChannelID, inviteCode)
	if err != nil {
		s.log.Warn("discord invite code could not be saved", "error", err)
		return
	}
	if isSaved {
		s.updateRememberedInviteCode(inviteChannelID, inviteCode)
	}
}

// updateRememberedInviteCode puts the code into the settings in memory – without a reload: the
// code is no setting an administrator changes, so nothing has to wake up.
func (s *Service) updateRememberedInviteCode(inviteChannelID, inviteCode string) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.settings.InviteChannelID == inviteChannelID {
		s.settings.InviteCode = inviteCode
	}
}

// loadServerImage returns the PNG of an icon or banner: nothing when the server has none (hash
// ""), the one from the previous snapshot when the hash is unchanged, else a download from the
// CDN. folder is the CDN folder ("icons" or "banners"). The second result is false when the
// download failed – the card then shows without the image and the next refresh tries again.
func (s *Service) loadServerImage(ctx context.Context, client *Client, hash, previousHash string, previousPNG []byte,
	folder, guildID string, size int) ([]byte, bool) {
	if hash == "" {
		return nil, true
	}
	if hash == previousHash && previousPNG != nil {
		return previousPNG, true
	}
	s.mutex.RLock()
	cdnBaseURL := s.cdnBaseURL
	s.mutex.RUnlock()
	// Guild ID and hash were checked (IsSnowflake, imageHashPattern), so they are safe in a path
	imageURL := cdnBaseURL + "/" + folder + "/" + url.PathEscape(guildID) + "/" + url.PathEscape(hash) + ".png?size=" + strconv.Itoa(size)
	data, err := client.DownloadImage(ctx, imageURL)
	if err != nil {
		s.logServerCardFailure(ctx, "discord server card could not download an image", err)
		return nil, false
	}
	return data, true
}

// logServerCardFailure logs a failed request of a refresh as a warning – Discord being down is no
// error of Respawn – except while the app shuts down (ctx ended: the run was cut off).
func (s *Service) logServerCardFailure(ctx context.Context, message string, err error) {
	if ctx.Err() != nil {
		return
	}
	s.log.Warn(message, ErrorLogAttributes(err)...)
}
