// The checklist of Admin → Discord: asks Discord, read-only, whether each part of the
// stored setup works (token, intent, server, permissions, role hierarchy, client secret,
// redirect, channel) and reports one Check per item; the last item is the status of the
// gateway session, which needs no request. The page shows it on top and loads it
// separately, so a slow Discord never delays the page itself.

package discord

import (
	"context"
	"errors"
	"slices"
	"time"

	"respawn/internal/discord/gateway"
)

// checksTimeout limits the whole checklist: the admin waits for it, and a Discord that
// does not answer must end up as "unknown" quickly instead of hanging the fragment.
const checksTimeout = 5 * time.Second

// The states of a checklist item.
const (
	CheckOK      = "ok"      // works
	CheckFailed  = "failed"  // Discord says it does not work; the page tells what to do
	CheckUnknown = "unknown" // Discord could not be asked (unreachable, rate limited, timeout)
	CheckSkipped = "skipped" // the precondition is missing (e.g. no token yet)
	CheckWarning = "warning" // works, but not as intended (the mentioned role is not notified)
)

// The keys of the checklist items, in the order RunChecks returns them.
const (
	CheckBotToken    = "bot_token"
	CheckIntent      = "intent"
	CheckGuild       = "guild"
	CheckPermissions = "permissions"
	// CheckRoleHierarchy: the bot's highest role is above every mapped Discord role.
	CheckRoleHierarchy = "role_hierarchy"
	CheckClientSecret  = "client_secret"
	CheckRedirectURI   = "redirect_uri"
	CheckChannel       = "channel"
	// CheckTicketChannel: the bot can write into the channel for ticket posts (like CheckChannel).
	CheckTicketChannel = "ticket_channel"
	// CheckTicketMention: the role mentioned in ticket posts exists and Discord will notify it
	// (the role is mentionable or the bot may mention every role); otherwise a warning.
	CheckTicketMention = "ticket_mention"
	// CheckNewsChannel: the bot can write into the channel for news posts (like CheckChannel).
	CheckNewsChannel = "news_channel"
	// CheckNewsMention: the role mentioned in news posts exists and Discord will notify it
	// (like CheckTicketMention).
	CheckNewsMention = "news_mention"
	// CheckInviteChannel: the bot can see the channel of the server card's invite and create an
	// invite in it (only while the card is switched on and a channel is chosen).
	CheckInviteChannel = "invite_channel"
	// CheckGateway: the bot's gateway session is connected (no request – the runner's status).
	CheckGateway = "gateway"
)

// Check is one item of the checklist. The template picks the German label and hint by Key
// and State.
type Check struct {
	Key   string
	State string // CheckOK, CheckFailed, CheckUnknown, CheckSkipped or CheckWarning
	// Name is what Discord calls the checked thing (bot, server or channel name) – shown
	// only through html/template, it comes from Discord.
	Name string
	// MissingPermissions lists the keys of missing Discord permissions (permissionKeys),
	// for the items "permissions" and "channel".
	MissingPermissions []string
	// CanEnableIntent: the intent is off and the button "Einschalten" may be offered.
	CanEnableIntent bool
	// RoleNames are the mapped Discord roles at or above the bot's highest role (item
	// "role_hierarchy") – names from Discord, shown only through html/template.
	RoleNames []string
	// ConnectedSince (item "gateway", state ok) is when the session connected; CloseCode
	// (state failed) is the close code that stopped it, e.g. 4004 or 4014.
	ConnectedSince time.Time
	CloseCode      int
}

// permissionKeys names the Discord permissions the checklist can report as missing, in a
// fixed order; the template turns each key into a German name.
var permissionKeys = []struct {
	bit PermissionBits
	key string
}{
	{PermissionViewChannel, "view_channel"},
	{PermissionSendMessages, "send_messages"},
	{PermissionEmbedLinks, "embed_links"},
	{PermissionManageRoles, "manage_roles"},
	{PermissionManageNicknames, "manage_nicknames"},
	{PermissionCreateInstantInvite, "create_instant_invite"},
}

// channelRequiredPermissions is what the bot needs in the announcement channel.
const channelRequiredPermissions = PermissionViewChannel | PermissionSendMessages | PermissionEmbedLinks

// inviteChannelRequiredPermissions is what the bot needs in the channel of the server card's
// invite: see the channel and create an invite in it.
const inviteChannelRequiredPermissions = PermissionViewChannel | PermissionCreateInstantInvite

// permissionNames returns the keys of the set bits, in the order of permissionKeys.
func permissionNames(bits PermissionBits) []string {
	var names []string
	for _, permission := range permissionKeys {
		if bits&permission.bit != 0 {
			names = append(names, permission.key)
		}
	}
	return names
}

// checkRun is one run of the checklist: what the items found out so far, because later items build on it.
// The items must run in the order of RunChecks.
type checkRun struct {
	service  *Service
	client   *Client
	settings Settings

	// botUser and botState come from the item "bot_token", guild and guildState from "guild".
	botUser    User
	botState   string
	guild      Guild
	guildState string
	// application and applicationState come from the request of the item "intent". The state is that of the
	// request, not of the item: the intent may be off although Discord sent the application.
	application      Application
	applicationState string
	// botMember, guildPermissions and memberState come from the item "permissions".
	botMember        Member
	guildPermissions PermissionBits
	memberState      string
}

// RunChecks asks Discord about the stored setup and returns the checklist in a fixed
// order (the channel item only when a channel is set). Only read-only calls; everything
// together takes at most checksTimeout. An item whose precondition failed is "skipped",
// one whose precondition could not be checked is "unknown".
func (s *Service) RunChecks(ctx context.Context) []Check {
	ctx, cancel := context.WithTimeout(ctx, checksTimeout)
	defer cancel()
	settings := s.Current()
	run := &checkRun{service: s, client: newClient(s.baseURL, settings.BotToken, s.httpClient), settings: settings}

	checks := []Check{
		run.checkBotToken(ctx),
		run.checkIntent(ctx),
		run.checkGuild(ctx),
		run.checkPermissions(ctx),
		run.checkRoleHierarchy(ctx),
		run.checkClientSecret(ctx),
		run.checkRedirectURI(),
	}
	checks = append(checks, run.checkChannels(ctx)...)
	checks = append(checks, run.checkMentions()...)
	return append(checks, s.checkGateway(settings))
}

// checkBotToken asks who the bot is; skipped without a token.
func (run *checkRun) checkBotToken(ctx context.Context) Check {
	botCheck := Check{Key: CheckBotToken, State: CheckSkipped}
	if run.settings.HasBotToken() {
		var err error
		run.botUser, err = run.client.CurrentUser(ctx)
		botCheck.State = run.service.stateOf(CheckBotToken, err, ErrInvalidToken)
		botCheck.Name = run.botUser.Username
	}
	run.botState = botCheck.State
	return botCheck
}

// checkIntent loads the application – its flags for the intent, its redirects for the redirect item – and
// checks that the Server Members Intent is on.
func (run *checkRun) checkIntent(ctx context.Context) Check {
	intentCheck := Check{Key: CheckIntent, State: dependentState(run.botState)}
	run.applicationState = intentCheck.State
	if run.botState == CheckOK {
		var err error
		run.application, err = run.client.CurrentApplication(ctx)
		run.applicationState = run.service.stateOf(CheckIntent, err)
		intentCheck.State = run.applicationState
		if run.applicationState == CheckOK && !HasGuildMembersIntent(run.application.Flags) {
			intentCheck.State, intentCheck.CanEnableIntent = CheckFailed, true
		}
	}
	return intentCheck
}

// checkGuild checks that the bot is on the chosen server; skipped when none is chosen.
func (run *checkRun) checkGuild(ctx context.Context) Check {
	guildCheck := Check{Key: CheckGuild, State: dependentState(run.botState)}
	if run.settings.GuildID == "" {
		guildCheck.State = CheckSkipped
	} else if run.botState == CheckOK {
		var err error
		run.guild, err = run.client.Guild(ctx, run.settings.GuildID)
		guildCheck.State = run.service.stateOf(CheckGuild, err, ErrNotFound, ErrForbidden)
		guildCheck.Name = run.guild.Name
	}
	run.guildState = guildCheck.State
	return guildCheck
}

// checkPermissions checks the permissions of the bot on the server; the hierarchy, channel and mention
// items reuse the bot's member data.
func (run *checkRun) checkPermissions(ctx context.Context) Check {
	permissionsCheck := Check{Key: CheckPermissions, State: dependentState(run.guildState)}
	if run.guildState == CheckOK {
		var err error
		run.botMember, err = run.client.GuildMember(ctx, run.guild.ID, run.botUser.ID)
		permissionsCheck.State = run.service.stateOf(CheckPermissions, err)
		if permissionsCheck.State == CheckOK {
			run.guildPermissions = GuildPermissions(run.guild.Roles, run.botMember.RoleIDs, run.guild.ID, run.guild.OwnerID, run.botUser.ID)
			if missing := MissingPermissions(run.guildPermissions, RequiredPermissions); missing != 0 {
				permissionsCheck.State, permissionsCheck.MissingPermissions = CheckFailed, permissionNames(missing)
			}
		}
	}
	run.memberState = permissionsCheck.State
	return permissionsCheck
}

// checkRoleHierarchy checks that every mapped Discord role is below the bot's highest
// role. Skipped without mappings; run.memberState is the state of the permissions item, which
// loaded the bot's roles – without them the hierarchy is as unknown (or skipped) as that.
func (run *checkRun) checkRoleHierarchy(ctx context.Context) Check {
	hierarchyCheck := Check{Key: CheckRoleHierarchy, State: CheckSkipped}
	if run.service.store == nil { // unit tests without a database have no mappings
		return hierarchyCheck
	}
	mappings, err := run.service.store.ListRoleMappings(ctx)
	if err != nil {
		run.service.log.Warn("discord check could not read the role mapping", "check", CheckRoleHierarchy, "error", err)
		hierarchyCheck.State = CheckUnknown
		return hierarchyCheck
	}
	if len(mappings) == 0 {
		return hierarchyCheck
	}
	return hierarchyCheckFor(mappings, run.guild, run.memberState, run.botMember)
}

// checkClientSecret checks the client secret. It needs the application ID, not a working bot token.
func (run *checkRun) checkClientSecret(ctx context.Context) Check {
	secretCheck := Check{Key: CheckClientSecret, State: CheckSkipped}
	if run.settings.HasClientSecret() && run.settings.ApplicationID != "" {
		err := run.client.VerifyClientSecret(ctx, run.settings.ApplicationID, run.settings.ClientSecret)
		secretCheck.State = run.service.stateOf(CheckClientSecret, err, ErrInvalidToken)
	}
	return secretCheck
}

// checkRedirectURI checks that the redirect address is entered in the developer portal; only checkable when
// Discord sends the redirects at all.
func (run *checkRun) checkRedirectURI() Check {
	redirectCheck := Check{Key: CheckRedirectURI, State: run.applicationState}
	switch {
	case run.settings.PublicURL == "":
		redirectCheck.State = CheckSkipped
	case run.applicationState != CheckOK:
		// state of the application request (skipped or unknown)
	case !run.application.HasRedirectURIs:
		redirectCheck.State = CheckUnknown
	case slices.Contains(run.application.RedirectURIs, run.settings.RedirectURL()):
		redirectCheck.State = CheckOK
	default:
		redirectCheck.State = CheckFailed
	}
	return redirectCheck
}

// checkChannels checks the announcement, ticket and news channel and the invite channel of the server card,
// each only when one is set; all are looked up in one channel list (loaded only when the bot's member
// data is there to check them).
func (run *checkRun) checkChannels(ctx context.Context) []Check {
	// 1. The chosen channels
	type chosenChannel struct {
		checkKey, channelID string
		requiredPermissions PermissionBits
	}
	chosenChannels := []chosenChannel{
		{CheckChannel, run.settings.AnnouncementChannelID, channelRequiredPermissions},
		{CheckTicketChannel, run.settings.TicketChannelID, channelRequiredPermissions},
		{CheckNewsChannel, run.settings.NewsChannelID, channelRequiredPermissions},
	}
	if run.settings.IsServerCardEnabled {
		chosenChannels = append(chosenChannels, chosenChannel{CheckInviteChannel, run.settings.InviteChannelID, inviteChannelRequiredPermissions})
	}
	chosenChannels = slices.DeleteFunc(chosenChannels, func(channel chosenChannel) bool { return channel.channelID == "" })
	if len(chosenChannels) == 0 {
		return nil
	}

	// 2. One list for all of them
	var channels []Channel
	var channelsErr error
	if isChannelCheckable(run.memberState) {
		channels, channelsErr = run.client.GuildChannels(ctx, run.guild.ID)
	}
	checks := make([]Check, 0, len(chosenChannels))
	for _, channel := range chosenChannels {
		checks = append(checks, run.checkChannel(channel.checkKey, channel.channelID, channel.requiredPermissions, channels, channelsErr))
	}
	return checks
}

// checkChannel checks that the bot has requiredPermissions in a channel (announcement or ticket
// channel: see it and write into it with link previews; invite channel: see it and create
// invites; item checkKey). channels and channelsErr are the result
// of the one GuildChannels call checkChannels made for all items. run.memberState is the state of
// the permissions item, which loaded the bot's member data: without them the channel
// permissions cannot be computed.
func (run *checkRun) checkChannel(checkKey, channelID string, requiredPermissions PermissionBits, channels []Channel, channelsErr error) Check {
	channelCheck := Check{Key: checkKey}
	if !isChannelCheckable(run.memberState) {
		channelCheck.State = run.memberState
		return channelCheck
	}
	if channelCheck.State = run.service.stateOf(checkKey, channelsErr); channelCheck.State != CheckOK {
		return channelCheck
	}
	index := slices.IndexFunc(channels, func(channel Channel) bool { return channel.ID == channelID })
	if index < 0 {
		channelCheck.State = CheckFailed
		return channelCheck
	}
	channel := channels[index]
	channelCheck.Name = channel.Name
	permissions := ChannelPermissions(run.guildPermissions, channel, run.botMember.RoleIDs, run.guild.ID, run.botUser.ID)
	if missing := MissingPermissions(permissions, requiredPermissions); missing != 0 {
		channelCheck.State, channelCheck.MissingPermissions = CheckFailed, permissionNames(missing)
	}
	return channelCheck
}

// checkMentions checks the roles mentioned in ticket and news posts, each only when one is set.
func (run *checkRun) checkMentions() []Check {
	var checks []Check
	if run.settings.TicketMentionRoleID != "" {
		checks = append(checks, mentionCheckFor(CheckTicketMention, run.settings.TicketMentionRoleID, run.guild, run.memberState, run.guildPermissions))
	}
	if run.settings.NewsMentionRoleID != "" {
		checks = append(checks, mentionCheckFor(CheckNewsMention, run.settings.NewsMentionRoleID, run.guild, run.memberState, run.guildPermissions))
	}
	return checks
}

// checkGateway reports the gateway session: skipped while the connection is off, ok when
// connected, failed when a fatal close code stopped it, unknown while it connects (or the
// runner has not started yet).
func (s *Service) checkGateway(settings Settings) Check {
	gatewayCheck := Check{Key: CheckGateway, State: CheckSkipped}
	if !settings.IsUsable() {
		return gatewayCheck
	}
	status, isRunning := s.GatewayStatus()
	switch {
	case isRunning && status.State == gateway.StateConnected:
		gatewayCheck.State, gatewayCheck.ConnectedSince = CheckOK, status.Since
	case isRunning && status.State == gateway.StateStopped && status.CloseCode != 0:
		gatewayCheck.State, gatewayCheck.CloseCode = CheckFailed, status.CloseCode
	default:
		gatewayCheck.State = CheckUnknown
	}
	return gatewayCheck
}

// hierarchyCheckFor is the pure part of checkRoleHierarchy for existing mappings.
func hierarchyCheckFor(mappings []RoleMapping, guild Guild, memberState string, botMember Member) Check {
	hierarchyCheck := Check{Key: CheckRoleHierarchy, State: dependentState(memberState)}
	if memberState == CheckFailed { // missing permissions do not hide the bot's roles
		hierarchyCheck.State = CheckOK
	}
	if hierarchyCheck.State != CheckOK {
		return hierarchyCheck
	}
	if names := rolesAboveBot(mappings, guild.Roles, BotTopRolePosition(guild.Roles, botMember.RoleIDs)); len(names) > 0 {
		hierarchyCheck.State, hierarchyCheck.RoleNames = CheckFailed, names
	}
	return hierarchyCheck
}

// isChannelCheckable reports whether the channel items can be checked: the permissions item
// (memberState) loaded the bot's member data – it did when it passed or found missing
// permissions.
func isChannelCheckable(memberState string) bool {
	return memberState == CheckOK || memberState == CheckFailed
}

// mentionCheckFor checks the role mentioned in ticket or news posts (checkKey says which): it must still exist on the
// server (failed otherwise), and Discord only notifies it when the role is mentionable or
// the bot has PermissionMentionEveryone on the server – otherwise the post goes out, but
// nobody is notified (warning). memberState is the state of the permissions item, which
// loaded the server and the bot's permissions. Channel overwrites of that permission are
// not considered: they are rare, and the warning is only a hint.
func mentionCheckFor(checkKey, roleID string, guild Guild, memberState string, guildPermissions PermissionBits) Check {
	mentionCheck := Check{Key: checkKey, State: dependentState(memberState)}
	if memberState == CheckFailed { // missing permissions do not hide the roles
		mentionCheck.State = CheckOK
	}
	if mentionCheck.State != CheckOK {
		return mentionCheck
	}
	role, isFound := findRole(guild.Roles, roleID)
	switch {
	case !isFound || roleID == guild.ID:
		mentionCheck.State = CheckFailed
	case role.IsMentionable || guildPermissions&PermissionMentionEveryone != 0:
		mentionCheck.Name = role.Name
	default:
		mentionCheck.State, mentionCheck.Name = CheckWarning, role.Name
	}
	return mentionCheck
}

// dependentState is the state of an item whose precondition has precondition's state:
// unknown stays unknown (it may work), anything but ok means skipped.
func dependentState(precondition string) string {
	switch precondition {
	case CheckOK:
		return CheckOK
	case CheckUnknown:
		return CheckUnknown
	default:
		return CheckSkipped
	}
}

// stateOf turns the error of a check request into a state: nil is ok, one of failedErrors
// (Discord's clear "no") is failed, anything else – unreachable, rate limited, timeout –
// unknown, logged as a warning so an administrator can find the reason.
func (s *Service) stateOf(checkKey string, err error, failedErrors ...error) string {
	if err == nil {
		return CheckOK
	}
	for _, failedError := range failedErrors {
		if errors.Is(err, failedError) {
			return CheckFailed
		}
	}
	s.log.Warn("discord check could not be completed", "check", checkKey, "error", err)
	return CheckUnknown
}
