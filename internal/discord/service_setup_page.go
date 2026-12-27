// What Admin → Discord shows: the stored setup without its secrets, and the servers, channels and roles
// as Discord lists them right now.

package discord

import (
	"cmp"
	"context"
	"slices"
	"time"

	"respawn/internal/auth"
	"respawn/web"
)

// listTimeout limits loading the server and channel lists while the page is rendered: a
// slow Discord leaves a hint on the page instead of keeping the admin waiting.
const listTimeout = 5 * time.Second

// SetupState is the stored setup as the templates see it: everything but the secrets,
// which they only know as "set" or "not set".
type SetupState struct {
	HasBotToken     bool
	BotName         string
	ApplicationID   string
	InviteURL       string
	GuildID         string
	PublicURL       string // from the site settings (Admin → Darstellung); shown read-only
	RedirectURL     string
	HasClientSecret bool
	IsEnabled       bool
	IsComplete      bool
}

// SetupValues are the values shown in the forms: the stored ones, or after a validation
// error what the admin entered.
type SetupValues struct {
	GuildID string
	// Options are the fields of step 5 (embedded: the template reads .Values.TicketChannelID & Co.; the news fields likewise).
	Options
	// DiscordRoleIDs is the chosen Discord role per Respawn role ID (step 6).
	DiscordRoleIDs map[int64]string
	// The fields of the card "Discord-Banner" (see ServerCardInput).
	IsServerCardEnabled bool
	ServerCardHeader    string
	InviteChannelID     string
}

// SetupPage is what Admin → Discord shows: the stored settings without their secrets and the lists of
// the server as Discord has them right now.
type SetupPage struct {
	Setup        SetupState
	Values       SetupValues
	HasSecretKey bool
	// IsSecretUnreadable: a stored secret could not be decrypted (APP_SECRET_KEY changed).
	IsSecretUnreadable bool
	// IsAdministrator: the viewer is a Respawn administrator. Only then steps 1, 3, 4 and 5 can
	// be saved, step 4 links to Admin → Darstellung (Respawn's address is for administrators too)
	// and step 6 offers Discord roles with administrative permissions as new choices (see
	// UpdateRoleMappings).
	IsAdministrator bool
	// Guilds are the servers the bot is on; IsGuildListMissing: Discord could not be asked.
	Guilds             []GuildSummary
	GuildName          string // name of the stored server, if it is in the list
	IsGuildListMissing bool
	// Channels are the text and announcement channels of the stored server, by position;
	// IsChannelListMissing: Discord could not be asked.
	Channels             []Channel
	IsChannelListMissing bool
	// InviteChannels are the channels of the stored server an invite can lead to (text, voice,
	// announcement …), by position – the choice of the card "Discord-Banner".
	InviteChannels []Channel
	// ServerCard is the state of the Discord server card; ServerCardPreview the card as a guest
	// sees it (nil while it is not shown).
	ServerCard        ServerCardStatus
	ServerCardPreview *web.DiscordCard
	// Step 6: the Respawn roles, the roles of the stored server as Discord sent them and the
	// position of the bot's highest role there; IsRoleListMissing: Discord (or the database)
	// could not be asked, the page shows a hint instead of the mapping.
	RespawnRoles      []auth.Role
	GuildRoles        []Role
	BotTopPosition    int
	IsRoleListMissing bool
	// LastSyncRun is the last full synchronisation of roles and nicknames (nil = none since
	// the start); the card "Abgleich" shows it while the connection is enabled.
	LastSyncRun *SyncRun
}

// MentionRoles are the roles step 5 offers for the ticket posts: the same roles step 6 may
// map (every role but @everyone and the roles of integrations), the highest first.
func (page SetupPage) MentionRoles() []Role {
	return page.AssignableRoles()
}

// AssignableRoles are the Discord roles the selects offer (step 6).
func (page SetupPage) AssignableRoles() []Role {
	return AssignableDiscordRoles(page.GuildRoles, page.Setup.GuildID)
}

// LoadSetup returns what the page shows to viewer: the stored settings and the lists of servers,
// channels and roles from Discord (at most listTimeout together). Failures are logged and only leave a
// hint on the page.
func (s *Service) LoadSetup(ctx context.Context, viewer *auth.CurrentUser) SetupPage {
	// 1. Stored settings without secrets
	settings := s.Current()
	page := SetupPage{
		Setup: SetupState{
			HasBotToken: settings.HasBotToken(), BotName: settings.BotName, ApplicationID: settings.ApplicationID,
			InviteURL: settings.InviteURL(), GuildID: settings.GuildID, PublicURL: settings.PublicURL,
			RedirectURL: settings.RedirectURL(), HasClientSecret: settings.HasClientSecret(),
			IsEnabled: settings.IsEnabled, IsComplete: settings.IsComplete(),
		},
		Values: SetupValues{GuildID: settings.GuildID, Options: settings.Options(),
			IsServerCardEnabled: settings.IsServerCardEnabled, ServerCardHeader: settings.ServerCardHeader,
			InviteChannelID: settings.InviteChannelID},
		ServerCard:         s.ServerCardStatus(),
		ServerCardPreview:  s.ServerCard(nil),
		HasSecretKey:       s.HasSecretKey(),
		IsSecretUnreadable: s.IsSecretUnreadable(),
		IsAdministrator:    viewer.IsSuperuser(),
	}
	if run, hasRun := s.LastSyncRun(); hasRun {
		page.LastSyncRun = &run
	}

	// 2. Lists from Discord, only when there is a bot to ask
	client, err := s.Client()
	if err != nil {
		return page
	}
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	s.loadGuilds(ctx, client, &page)
	if settings.GuildID != "" {
		s.loadChannels(ctx, client, settings.GuildID, &page)
		s.loadRoles(ctx, client, settings, &page)
	}
	return page
}

// loadRoles fills step 6: the Respawn roles with their stored mapping, the roles of the
// server and the bot's highest position there (from the bot's member data – the bot user
// has the application's ID).
func (s *Service) loadRoles(ctx context.Context, client *Client, settings Settings, page *SetupPage) {
	// 1. Respawn side
	respawnRoles, err := s.accounts.ListRoles(ctx)
	if err != nil {
		s.log.Error("loading roles for the discord mapping failed", "error", err)
		page.IsRoleListMissing = true
		return
	}
	mappings, err := s.ListRoleMappings(ctx)
	if err != nil {
		s.log.Error("loading the discord role mapping failed", "error", err)
		page.IsRoleListMissing = true
		return
	}
	page.RespawnRoles = respawnRoles
	page.Values.DiscordRoleIDs = map[int64]string{}
	for _, mapping := range mappings {
		page.Values.DiscordRoleIDs[mapping.RoleID] = mapping.DiscordRoleID
	}

	// 2. Discord side
	guild, err := client.Guild(ctx, settings.GuildID)
	if err == nil {
		var botMember Member
		botMember, err = client.GuildMember(ctx, settings.GuildID, settings.ApplicationID)
		page.BotTopPosition = BotTopRolePosition(guild.Roles, botMember.RoleIDs)
	}
	if err != nil {
		s.log.Warn("loading discord roles failed", "error", err)
		page.IsRoleListMissing = true
		return
	}
	page.GuildRoles = guild.Roles
}

// loadGuilds fills the server list; exactly one server and none stored → preselected.
func (s *Service) loadGuilds(ctx context.Context, client *Client, page *SetupPage) {
	guilds, err := client.BotGuilds(ctx)
	if err != nil {
		s.log.Warn("loading discord servers failed", "error", err)
		page.IsGuildListMissing = true
		return
	}
	page.Guilds = guilds
	for _, guild := range guilds {
		if guild.ID == page.Setup.GuildID {
			page.GuildName = guild.Name
		}
	}
	if len(guilds) == 1 && page.Values.GuildID == "" {
		page.Values.GuildID = guilds[0].ID
	}
}

// loadChannels fills the channel list with the text and announcement channels of the
// server, ordered as in Discord.
func (s *Service) loadChannels(ctx context.Context, client *Client, guildID string, page *SetupPage) {
	channels, err := client.GuildChannels(ctx, guildID)
	if err != nil {
		s.log.Warn("loading discord channels failed", "error", err)
		page.IsChannelListMissing = true
		return
	}
	for _, channel := range channels {
		if channel.TakesMessages() {
			page.Channels = append(page.Channels, channel)
		}
		if channel.TakesInvites() {
			page.InviteChannels = append(page.InviteChannels, channel)
		}
	}
	byPosition := func(first, second Channel) int { return cmp.Compare(first.Position, second.Position) }
	slices.SortStableFunc(page.Channels, byPosition)
	slices.SortStableFunc(page.InviteChannels, byPosition)
}
