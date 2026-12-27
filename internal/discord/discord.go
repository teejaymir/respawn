// Package discord connects Respawn to a Discord server through a bot (optional). This
// package holds the settings (maintained under Admin → Discord; bot token and client
// secret are stored encrypted with internal/secrets, key APP_SECRET_KEY, and only live
// in memory in plain text), the Service that keeps them cached for the rest of the app,
// and the REST client (client.go and client_….go) that talks to Discord's HTTP API.
//
// Terminology: a "snowflake" is a Discord ID – a 64-bit number that Discord sends as a
// string and that Respawn keeps as a string (it does not fit losslessly into a float64).
// A "guild" is what the Discord interface calls a server; Respawn manages exactly one.
// The "application" is the entry in Discord's developer portal; its bot user carries the
// same ID as the application.
//
// Members link their Respawn account with their Discord account under Mein Konto via OAuth2
// (account.go, service_linking.go, table discord_links in store_links.go); the bot then adds them to the server.
// Admin → Discord maps Respawn roles to Discord roles (roles.go, table discord_role_mappings in store_roles.go).
//
// Other packages build on it without being imported here: internal/discordsync transfers
// roles and nicknames, the notification core internal/notifications sends tournament and
// ticket messages. They hear of changes through the hooks of Service (SettingsChanged,
// LinkChanged, RoleMappingChanged) and SetNotificationsSwitchedOnListener, which internal/app
// wires, so the dependency points from them to this package and never back.
package discord

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// PermManage allows setting up the Discord connection, mapping roles, running the sync and
// unlinking other members' accounts. No role gets it by migration – whoever maps roles
// decides about Discord permissions, so only administrators (who have every permission) do.
var PermManage = auth.Define("discord.manage", messages.Text("discord.permission_group"),
	messages.Text("discord.permission_manage_label"), messages.Text("discord.permission_manage_description"))

// ---------- Errors ----------

// Errors that the callers translate into messages for the user. Errors of the REST client
// wrap them inside an *APIError, so errors.Is works on both.
var (
	// ErrNotConfigured: the connection lacks what the call needs (bot token, server …).
	ErrNotConfigured = errors.New("discord: not configured")
	// ErrUnavailable: Discord is not reachable or answered unexpectedly (5xx, broken JSON).
	ErrUnavailable = errors.New("discord: unavailable")
	// ErrInvalidToken: Discord rejects the bot token or the client secret (401).
	ErrInvalidToken = errors.New("discord: invalid token")
	// ErrForbidden: the bot lacks a permission for the call (403).
	ErrForbidden = errors.New("discord: forbidden")
	// ErrNotFound: Discord does not know the server, member, channel or role (404). A missing link is
	// ErrNotLinked.
	ErrNotFound = errors.New("discord: not found")
	// ErrRateLimited: Discord asks to wait longer than the client is willing to (429).
	ErrRateLimited = errors.New("discord: rate limited")
	// ErrInvalidGrant: Discord does not accept an authorization code from linking (expired,
	// used twice or issued for another redirect address).
	ErrInvalidGrant = errors.New("discord: authorization code rejected")
	// ErrSecretUnreadable: a stored secret cannot be decrypted (APP_SECRET_KEY changed).
	ErrSecretUnreadable = errors.New("discord: stored secret cannot be decrypted")
	// ErrCannotMessageUser: Discord refuses a direct message to the member (code 50007) –
	// the member blocks direct messages from server members or shares no server with the bot.
	ErrCannotMessageUser = errors.New("discord: cannot send messages to this user")
)

// ---------- Discord permission bits ----------

// PermissionBits is Discord's permission bitfield (a role's or channel overwrite's
// permissions). Not to be confused with Respawn permissions like PermManage.
type PermissionBits uint64

// The Discord permissions Respawn cares about (bit positions from Discord's documentation).
const (
	PermissionCreateInstantInvite PermissionBits = 1 << 0
	PermissionKickMembers         PermissionBits = 1 << 1
	PermissionBanMembers          PermissionBits = 1 << 2
	PermissionAdministrator       PermissionBits = 1 << 3
	PermissionManageChannels      PermissionBits = 1 << 4
	PermissionManageGuild         PermissionBits = 1 << 5
	PermissionViewChannel         PermissionBits = 1 << 10
	PermissionSendMessages        PermissionBits = 1 << 11
	PermissionManageMessages      PermissionBits = 1 << 13
	PermissionEmbedLinks          PermissionBits = 1 << 14
	PermissionMentionEveryone     PermissionBits = 1 << 17 // "Alle Rollen erwähnen": mention roles that are not mentionable
	PermissionManageNicknames     PermissionBits = 1 << 27
	PermissionManageRoles         PermissionBits = 1 << 28
	PermissionManageWebhooks      PermissionBits = 1 << 29
	PermissionManageExpressions   PermissionBits = 1 << 30 // emojis, stickers and sounds
	PermissionManageThreads       PermissionBits = 1 << 34
	PermissionModerateMembers     PermissionBits = 1 << 40 // timeouts
)

// RequiredPermissions is what the bot needs on the server and what the invite link asks
// for: create invites (to add linked members), see channels, send messages with link
// previews, change nicknames and assign roles.
const RequiredPermissions = PermissionCreateInstantInvite | PermissionViewChannel | PermissionSendMessages |
	PermissionEmbedLinks | PermissionManageNicknames | PermissionManageRoles

// ---------- Settings ----------

// Maximum lengths of the settings in characters.
const (
	maxBotTokenLength     = 200
	maxClientSecretLength = 200
	maxBotNameLength      = 100 // like the column bot_name
)

// redirectPath is the route Discord sends members back to after "Mit Discord verknüpfen".
const redirectPath = "/account/discord/callback"

// inviteBaseURL is where the invite link points. Always the real Discord: the admin's
// browser opens it, so the configurable base URL (fake Discord in tests) does not apply.
const inviteBaseURL = "https://discord.com/oauth2/authorize"

// Settings is the connection as the app uses it. BotToken and ClientSecret are the
// decrypted values and live only in memory – never in templates, never in logs.
type Settings struct {
	IsEnabled     bool
	ApplicationID string // snowflake, taken over from Discord when the token is saved
	BotName       string // username of the bot, taken over with the token
	BotToken      string
	ClientSecret  string
	GuildID       string // the managed server; "" = not chosen yet
	// PublicURL is Respawn's own address without trailing slash ("" = not set). It is not
	// stored with the Discord settings: Service.Current copies it from the site settings
	// (Admin → Darstellung), so IsComplete, RedirectURL and the checklist always see the
	// current one.
	PublicURL string
	// The options of step 5 (see Options; Settings.Options returns them as one value). Kept
	// as plain fields rather than an embedded Options: other packages build Settings with
	// these fields in composite literals, which promoted fields only allow from Go 1.27 on.
	AnnouncementChannelID        string // "" = no channel announcement
	IsNicknameSyncEnabled        bool
	NotifiesTournamentStart      bool
	NotifiesNextMatch            bool
	TicketChannelID              string // "" = no ticket posts
	TicketMentionRoleID          string // "" = no mention
	NotifiesTicketCreated        bool
	NotifiesTicketUserReply      bool
	NotifiesTicketDirectMessages bool
	NewsChannelID                string // "" = no news posts
	NewsMentionRoleID            string // "" = no mention
	NotifiesNewsPublished        bool
	// The Discord server card in the sidebar (see ServerCardInput and server_card.go).
	// InviteCode is not entered by anyone: the bot creates the invite in InviteChannelID and
	// Service.RefreshServerCard remembers its code.
	IsServerCardEnabled bool
	InviteChannelID     string // "" = none chosen
	InviteCode          string // "" = no invite created yet
	// ServerCardHeader is what the card shows at the top: one of web.DiscordCardHeader… (stored in
	// discord_settings.server_card_header, migration 0027).
	ServerCardHeader string
}

// Options returns the options of step 5 as one value (the form of the page starts from it).
func (settings Settings) Options() Options {
	return Options{
		AnnouncementChannelID: settings.AnnouncementChannelID, IsNicknameSyncEnabled: settings.IsNicknameSyncEnabled,
		NotifiesTournamentStart: settings.NotifiesTournamentStart, NotifiesNextMatch: settings.NotifiesNextMatch,
		TicketChannelID: settings.TicketChannelID, TicketMentionRoleID: settings.TicketMentionRoleID,
		NotifiesTicketCreated: settings.NotifiesTicketCreated, NotifiesTicketUserReply: settings.NotifiesTicketUserReply,
		NotifiesTicketDirectMessages: settings.NotifiesTicketDirectMessages,
		NewsChannelID:                settings.NewsChannelID, NewsMentionRoleID: settings.NewsMentionRoleID,
		NotifiesNewsPublished: settings.NotifiesNewsPublished,
	}
}

// HasBotToken reports whether a bot token is stored.
func (settings Settings) HasBotToken() bool {
	return settings.BotToken != ""
}

// HasClientSecret reports whether a client secret is stored.
func (settings Settings) HasClientSecret() bool {
	return settings.ClientSecret != ""
}

// IsComplete reports whether every step of the setup is done: bot token (with the
// application ID taken from it), server, Respawn address and client secret.
func (settings Settings) IsComplete() bool {
	return settings.HasBotToken() && settings.ApplicationID != "" && settings.GuildID != "" &&
		settings.PublicURL != "" && settings.HasClientSecret()
}

// IsUsable reports whether the connection is switched on and complete.
func (settings Settings) IsUsable() bool {
	return settings.IsEnabled && settings.IsComplete()
}

// RedirectURL is the address Discord sends members back to after linking; the admin enters
// it in the developer portal. Empty as long as no Respawn address is set.
func (settings Settings) RedirectURL() string {
	if settings.PublicURL == "" {
		return ""
	}
	return settings.PublicURL + redirectPath
}

// InviteURL is the link that adds the bot to a server with exactly RequiredPermissions.
// With a chosen server Discord preselects it. Empty as long as no application ID is known.
func (settings Settings) InviteURL() string {
	if settings.ApplicationID == "" {
		return ""
	}
	inviteURL := inviteBaseURL + "?client_id=" + url.QueryEscape(settings.ApplicationID) +
		"&scope=bot&permissions=" + strconv.FormatUint(uint64(RequiredPermissions), 10)
	if settings.GuildID != "" {
		inviteURL += "&guild_id=" + url.QueryEscape(settings.GuildID)
	}
	return inviteURL
}

// IsSnowflake reports whether value looks like a Discord ID: 17 to 20 digits.
func IsSnowflake(value string) bool {
	if len(value) < 17 || len(value) > 20 {
		return false
	}
	for _, character := range value {
		if character < '0' || character > '9' {
			return false
		}
	}
	return true
}

// ---------- Section inputs ----------

// The setup page has one form per step; each form has its own input type.

// BotInput is step 1: the bot token from the developer portal.
type BotInput struct {
	BotToken string
}

// Normalize trims spaces around the token (copy and paste often adds some).
func (input *BotInput) Normalize() {
	input.BotToken = strings.TrimSpace(input.BotToken)
}

// Validate checks the (normalized) input and returns messages per form field (bot_token).
func (input BotInput) Validate() map[string]string {
	fieldErrors := map[string]string{}
	switch checkSecret(input.BotToken, maxBotTokenLength, true) {
	case secretIsMissing:
		fieldErrors["bot_token"] = messages.Text("discord.bot_token_required")
	case secretIsTooLong:
		fieldErrors["bot_token"] = messages.TextWith("discord.too_long", maxBotTokenLength)
	case secretIsMalformed:
		fieldErrors["bot_token"] = messages.Text("discord.bot_token_invalid")
	}
	return fieldErrors
}

// GuildInput is step 3: the server chosen from the bot's server list.
type GuildInput struct {
	GuildID string
}

// Normalize trims spaces around the ID.
func (input *GuildInput) Normalize() {
	input.GuildID = strings.TrimSpace(input.GuildID)
}

// Validate checks the (normalized) input and returns messages per form field (guild_id).
func (input GuildInput) Validate() map[string]string {
	fieldErrors := map[string]string{}
	switch {
	case input.GuildID == "":
		fieldErrors["guild_id"] = messages.Text("discord.guild_required")
	case !IsSnowflake(input.GuildID):
		fieldErrors["guild_id"] = messages.Text("discord.guild_invalid")
	}
	return fieldErrors
}

// LoginInput is step 4: the client secret for "Mit Discord verknüpfen". An empty
// ClientSecret keeps the stored one. Respawn's address belongs to step 4 as well, but it is
// maintained under Admin → Darstellung (see Settings.PublicURL).
type LoginInput struct {
	ClientSecret string
}

// Normalize trims spaces around the secret (copy and paste often adds some).
func (input *LoginInput) Normalize() {
	input.ClientSecret = strings.TrimSpace(input.ClientSecret)
}

// Validate checks the (normalized) input and returns messages per form field
// (client_secret). hasStoredSecret tells whether a secret is already stored, so the form
// can be saved without entering it again.
func (input LoginInput) Validate(hasStoredSecret bool) map[string]string {
	fieldErrors := map[string]string{}
	switch checkSecret(input.ClientSecret, maxClientSecretLength, !hasStoredSecret) {
	case secretIsMissing:
		fieldErrors["client_secret"] = messages.Text("discord.client_secret_required")
	case secretIsTooLong:
		fieldErrors["client_secret"] = messages.TextWith("discord.too_long", maxClientSecretLength)
	case secretIsMalformed:
		fieldErrors["client_secret"] = messages.Text("discord.client_secret_invalid")
	}
	return fieldErrors
}

// Options is step 5: announcement channel, ticket channel and news channel, each with the
// mentioned role, and the switches for nicknames and messages. One type for the form input, the form values of the
// page (embedded) and the store; Settings holds the same fields (see Settings.Options).
type Options struct {
	AnnouncementChannelID string // "" = no channel announcement
	IsNicknameSyncEnabled bool
	// NotifiesTournamentStart and NotifiesNextMatch switch the two kinds of tournament messages.
	NotifiesTournamentStart bool
	NotifiesNextMatch       bool
	// TicketChannelID is the channel for posts about support tickets ("" = no posts);
	// TicketMentionRoleID the role those posts mention ("" = none).
	TicketChannelID     string
	TicketMentionRoleID string
	// NotifiesTicketCreated, NotifiesTicketUserReply and NotifiesTicketDirectMessages switch
	// the channel post on a new ticket, the channel post on an answer of the author and the
	// direct messages about tickets.
	NotifiesTicketCreated        bool
	NotifiesTicketUserReply      bool
	NotifiesTicketDirectMessages bool
	// NewsChannelID is the channel for posts about published news ("" = no posts);
	// NewsMentionRoleID the role those posts mention ("" = none). NotifiesNewsPublished
	// switches the channel post on a newly published news post.
	NewsChannelID         string
	NewsMentionRoleID     string
	NotifiesNewsPublished bool
}

// Normalize trims spaces around the IDs.
func (input *Options) Normalize() {
	input.AnnouncementChannelID = strings.TrimSpace(input.AnnouncementChannelID)
	input.TicketChannelID = strings.TrimSpace(input.TicketChannelID)
	input.TicketMentionRoleID = strings.TrimSpace(input.TicketMentionRoleID)
	input.NewsChannelID = strings.TrimSpace(input.NewsChannelID)
	input.NewsMentionRoleID = strings.TrimSpace(input.NewsMentionRoleID)
}

// Validate checks the (normalized) input and returns messages per form field
// (announcement_channel_id, ticket_channel_id, ticket_mention_role_id, news_channel_id,
// news_mention_role_id). Whether channels and
// role exist is checked by the service.
func (input Options) Validate() map[string]string {
	fieldErrors := map[string]string{}
	if input.AnnouncementChannelID != "" && !IsSnowflake(input.AnnouncementChannelID) {
		fieldErrors["announcement_channel_id"] = messages.Text("discord.announcement_channel_invalid")
	}
	if input.TicketChannelID != "" && !IsSnowflake(input.TicketChannelID) {
		fieldErrors["ticket_channel_id"] = messages.Text("discord.ticket_channel_invalid")
	}
	if input.TicketMentionRoleID != "" && !IsSnowflake(input.TicketMentionRoleID) {
		fieldErrors["ticket_mention_role_id"] = messages.Text("discord.ticket_mention_role_invalid")
	}
	if input.NewsChannelID != "" && !IsSnowflake(input.NewsChannelID) {
		fieldErrors["news_channel_id"] = messages.Text("discord.news_channel_invalid")
	}
	if input.NewsMentionRoleID != "" && !IsSnowflake(input.NewsMentionRoleID) {
		fieldErrors["news_mention_role_id"] = messages.Text("discord.news_mention_role_invalid")
	}
	return fieldErrors
}

// ServerCardInput is the form of the Discord server card: the switch, what stands at the top of
// the card and the channel the bot creates the invite in. The server card itself (name, images,
// counts) always comes from Discord, nothing of it is entered here.
type ServerCardInput struct {
	IsServerCardEnabled bool
	// ServerCardHeader is one of web.DiscordCardHeader…; anything else is a field error (the form
	// always sends one of the three, so an empty value is not "keep it" but a faulty request).
	ServerCardHeader string
	InviteChannelID  string // "" = none chosen
}

// isKnownServerCardHeader reports whether header is one of the three choices of the card's top.
func isKnownServerCardHeader(header string) bool {
	switch header {
	case web.DiscordCardHeaderWhiteLogo, web.DiscordCardHeaderBlurpleLogo, web.DiscordCardHeaderBanner:
		return true
	}
	return false
}

// Normalize trims spaces around the ID.
func (input *ServerCardInput) Normalize() {
	input.InviteChannelID = strings.TrimSpace(input.InviteChannelID)
}

// Validate checks the (normalized) input and returns messages per form field
// (server_card_header, invite_channel_id). Whether the channel exists and the bot may create
// invites in it is checked by the service.
func (input ServerCardInput) Validate() map[string]string {
	fieldErrors := map[string]string{}
	if !isKnownServerCardHeader(input.ServerCardHeader) {
		fieldErrors["server_card_header"] = messages.Text("discord.server_card_header_invalid")
	}
	if input.InviteChannelID != "" && !IsSnowflake(input.InviteChannelID) {
		fieldErrors["invite_channel_id"] = messages.Text("discord.invite_channel_invalid")
	}
	return fieldErrors
}

// secretProblem is what is wrong with a token or secret field (see checkSecret).
type secretProblem int

// The outcomes of checkSecret.
const (
	secretIsFine secretProblem = iota
	secretIsMissing
	secretIsTooLong
	secretIsMalformed
)

// checkSecret checks a token or secret: at most maxLength characters and no whitespace
// (Discord's tokens and secrets have none – whitespace means a broken copy). An empty value
// is only a problem when isRequired. The callers pick the message, because the message
// key check needs the keys as string literals.
func checkSecret(value string, maxLength int, isRequired bool) secretProblem {
	switch {
	case value == "":
		if isRequired {
			return secretIsMissing
		}
	case utf8.RuneCountInString(value) > maxLength:
		return secretIsTooLong
	case strings.ContainsFunc(value, unicode.IsSpace):
		return secretIsMalformed
	}
	return secretIsFine
}
