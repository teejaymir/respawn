// The Discord server card: a box above the sponsors in the sidebar of the public pages with
// the server's name, icon, member counts and a button – the invite for guests,
// "Mit Discord verknüpfen" for logged-in members without a link, "Server öffnen" for linked
// members on the server. At the top it shows what an administrator chose (ServerCardHeader): the
// white or the blurple Discord logo, or the server's banner image.
//
// Everything the card shows comes from Discord through the bot (RefreshServerCard: server
// profile, invite, icon and banner) and is kept in memory – like the sponsors of the sidebar the
// renderer asks for it on every page, so a page view never waits for Discord or the database.
// A ticker refreshes it every 10 minutes and a save under Admin → Discord wakes it at once
// (ServerCardWakeups). The images are downloaded once and served from Respawn's own address
// (ServerCardHandler): visitors never contact Discord, and the Content-Security-Policy needs
// no exception.
//
// Which button a member gets depends on their link, which is why the service also keeps the
// links' server membership in memory (linkedMemberStates in linked_members.go).
//
// This file holds the state in memory and what is read from it; server_card_refresh.go refreshes it and
// server_card_handler.go serves the images.

package discord

import (
	"sync"
	"time"

	"respawn/web"
)

// Fixed addresses and sizes of the server card.
const (
	// defaultCDNBaseURL is where Discord keeps server icons and banners. Service.SetCDNBaseURL
	// replaces it in the integration tests (fake Discord).
	defaultCDNBaseURL = "https://cdn.discordapp.com"
	// inviteLinkBaseURL is the address of invites; always the real Discord, because the
	// visitor's browser opens it (like inviteBaseURL).
	inviteLinkBaseURL = "https://discord.gg/"
	// openServerBaseURL opens the server in Discord (…/channels/<server>), for linked members.
	openServerBaseURL = "https://discord.com/channels/"
	// The routes that serve the downloaded images; the hash is part of the address, so browsers
	// may keep an image for good – a new image has a new address.
	serverIconRoute   = "/discord/server-icon/"
	serverBannerRoute = "/discord/server-banner/"
	// Pixel sizes requested from the CDN: the icon is shown small, the banner across the card.
	serverIconSize   = 128
	serverBannerSize = 512
	// serverCardRefreshTimeout limits one refresh with everything in it (profile, invite, two
	// images); every single request has its own shorter limit in the client.
	serverCardRefreshTimeout = 30 * time.Second
)

// The problems Admin → Discord reports about the card (ServerCardStatus.Problem); the template
// turns each key into a German hint. "" = everything works. All but ServerCardProblemNoBanner come
// from the last refresh.
const (
	// ServerCardProblemServerUnavailable: Discord says the bot cannot see the server (any more) –
	// the card is not shown.
	ServerCardProblemServerUnavailable = "server_unavailable"
	// ServerCardProblemUnreachable: Discord could not be asked this time; the last known state
	// stays.
	ServerCardProblemUnreachable = "unreachable"
	// ServerCardProblemNoInvite: neither a vanity URL nor an invite channel – guests get no button.
	ServerCardProblemNoInvite = "no_invite"
	// ServerCardProblemInviteDenied: the bot may not create an invite in the stored channel, or the
	// chosen server has no such channel (deleted, or left over from another server).
	ServerCardProblemInviteDenied = "invite_denied"
	// ServerCardProblemImages: icon or banner could not be downloaded; the card shows without them.
	ServerCardProblemImages = "images"
	// ServerCardProblemNoBanner: the banner is chosen for the top of the card, but the server has none
	// (Discord gives servers one from boost level 2) – the card shows the white logo instead. Worked
	// out when the status is read, so it follows a change of the choice at once.
	ServerCardProblemNoBanner = "no_banner"
)

// ---------- State in memory ----------

// serverCardSnapshot is one complete state of the card. It is never modified after it was
// published – a refresh builds a new one – so readers need no lock beyond fetching the pointer.
type serverCardSnapshot struct {
	guildID     string // the server the snapshot belongs to; a different chosen server hides it
	name        string
	memberCount int
	onlineCount int
	inviteURL   string // "" = no invite
	// The hashes name the images; iconPNG/bannerPNG are nil when the server has none or the
	// download failed (then the hash is "" or the next refresh tries again).
	iconHash    string
	iconPNG     []byte
	bannerHash  string
	bannerPNG   []byte
	refreshedAt time.Time
}

// serverCardMemory holds the current snapshot and the problem of the last refresh.
type serverCardMemory struct {
	mutex    sync.RWMutex
	snapshot *serverCardSnapshot // nil = nothing to show
	problem  string              // one of the ServerCardProblem… keys, "" = none

	// refreshMutex lets one refresh run at a time: the ticker, a wake-up and a save of
	// Admin → Discord may overlap, and two runs would both create an invite.
	refreshMutex sync.Mutex
	// wakeups holds at most one pending wake-up for the ticker (see ServerCardWakeups).
	wakeups chan struct{}
}

// current returns the snapshot (nil = none).
func (memory *serverCardMemory) current() *serverCardSnapshot {
	memory.mutex.RLock()
	defer memory.mutex.RUnlock()
	return memory.snapshot
}

// problemOfLastRefresh returns the problem key of the last refresh.
func (memory *serverCardMemory) problemOfLastRefresh() string {
	memory.mutex.RLock()
	defer memory.mutex.RUnlock()
	return memory.problem
}

// replace publishes a new snapshot (nil = nothing to show) with the problem of the refresh.
func (memory *serverCardMemory) replace(snapshot *serverCardSnapshot, problem string) {
	memory.mutex.Lock()
	defer memory.mutex.Unlock()
	memory.snapshot, memory.problem = snapshot, problem
}

// ---------- Reading ----------

// shownServerCard returns the snapshot the public pages may show right now: the card is
// switched on, the connection usable and the snapshot belongs to the chosen server. Settings are
// checked here, not only at refresh time, so switching the card off or choosing another server
// takes effect at once and not with the next refresh. nil = show nothing. Nil-safe.
func (s *Service) shownServerCard() *serverCardSnapshot {
	if s == nil {
		return nil
	}
	settings := s.Current()
	if !settings.IsUsable() || !settings.IsServerCardEnabled {
		return nil
	}
	snapshot := s.serverCard.current()
	if snapshot == nil || snapshot.guildID != settings.GuildID {
		return nil
	}
	return snapshot
}

// ServerCard returns the card for a page view: only what the public sidebar may show (see
// web.DiscordCard), with the button that fits the viewer (nil = a guest). nil = no card. It
// reads memory only. A taken-over account (administrator impersonating) gets the guests' button:
// linking is locked during a takeover.
func (s *Service) ServerCard(viewer *web.Viewer) *web.DiscordCard {
	snapshot := s.shownServerCard()
	if snapshot == nil {
		return nil
	}
	card := &web.DiscordCard{Name: snapshot.name, MemberCount: snapshot.memberCount, OnlineCount: snapshot.onlineCount}
	if snapshot.iconPNG != nil {
		card.IconURL = serverIconRoute + snapshot.iconHash
	}
	card.Header, card.BannerURL = s.serverCardHeader(snapshot)
	card.Action, card.ActionURL = s.serverCardAction(viewer, snapshot)
	return card
}

// serverCardHeader picks what stands at the top of the card: the choice of Admin → Discord, read
// from the settings now (so a change takes effect at once, without a refresh). The banner only
// counts when the server has one and it was downloaded – otherwise, and for anything unknown, the
// white logo stands there, so the top of the card is never empty. The banner address (second result)
// is only given with the banner, so nothing hands out an image that is not shown.
func (s *Service) serverCardHeader(snapshot *serverCardSnapshot) (header, bannerURL string) {
	switch chosenHeader := s.Current().ServerCardHeader; {
	case chosenHeader == web.DiscordCardHeaderBlurpleLogo:
		return web.DiscordCardHeaderBlurpleLogo, ""
	case chosenHeader == web.DiscordCardHeaderBanner && snapshot.bannerPNG != nil:
		return web.DiscordCardHeaderBanner, serverBannerRoute + snapshot.bannerHash
	default:
		return web.DiscordCardHeaderWhiteLogo, ""
	}
}

// serverCardAction picks the button of the card:
//   - guest, or an account taken over by an administrator: the invite (no button without one);
//   - logged in without a link: link the account (it joins the server by itself);
//   - linked and on the server: open the server;
//   - linked, but not on the server: link again (that adds the account to the server).
func (s *Service) serverCardAction(viewer *web.Viewer, snapshot *serverCardSnapshot) (action, actionURL string) {
	if viewer == nil || viewer.IsImpersonating() {
		if snapshot.inviteURL == "" {
			return "", ""
		}
		return web.DiscordCardJoin, snapshot.inviteURL
	}
	isGuildMember, isLinked := s.linkedMembers.get(viewer.ID)
	switch {
	case !isLinked:
		return web.DiscordCardConnect, ""
	case isGuildMember:
		return web.DiscordCardOpen, openServerBaseURL + snapshot.guildID
	default:
		return web.DiscordCardReconnect, ""
	}
}

// ServerCardStatus is what Admin → Discord shows about the card.
type ServerCardStatus struct {
	// IsSwitchedOn: the card is switched on in the settings; IsConnectionUsable: the Discord
	// connection is switched on and complete – the card needs both to show.
	IsSwitchedOn       bool
	IsConnectionUsable bool
	// IsShown: the card appears on the public pages right now.
	IsShown bool
	// The rest comes from the last refresh and is empty before the first one (or while the
	// card is off).
	Name        string
	InviteURL   string
	MemberCount int
	OnlineCount int
	RefreshedAt time.Time
	// Problem is one of the ServerCardProblem… keys, "" = none.
	Problem string
}

// ServerCardStatus returns the state of the card for the admin page. Nil-safe.
func (s *Service) ServerCardStatus() ServerCardStatus {
	if s == nil {
		return ServerCardStatus{}
	}
	settings := s.Current()
	status := ServerCardStatus{IsSwitchedOn: settings.IsServerCardEnabled, IsConnectionUsable: settings.IsUsable(),
		Problem: s.serverCard.problemOfLastRefresh()}
	snapshot := s.serverCard.current()
	if snapshot == nil || snapshot.guildID != settings.GuildID {
		return status // nothing yet, or still the server that was managed before
	}
	status.Name, status.InviteURL, status.MemberCount, status.OnlineCount, status.RefreshedAt =
		snapshot.name, snapshot.inviteURL, snapshot.memberCount, snapshot.onlineCount, snapshot.refreshedAt
	status.IsShown = s.shownServerCard() != nil
	// The banner is chosen but the server has none: say so, unless a refresh problem is more urgent
	if status.Problem == "" && settings.ServerCardHeader == web.DiscordCardHeaderBanner && snapshot.bannerHash == "" {
		status.Problem = ServerCardProblemNoBanner
	}
	return status
}
