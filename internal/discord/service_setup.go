// The setup steps of Admin → Discord: check with Discord, save, reload. The role mapping (step 6) is in
// service_roles.go. Every step names in actor who acts, for the log line of a saved change (logChange).

package discord

import (
	"context"
	"errors"
	"slices"

	"respawn/internal/auth"
	"respawn/internal/detach"
	"respawn/internal/messages"
	"respawn/internal/secrets"
	"respawn/web"
)

// saveStep is how every setup step ends: it runs save, writes the log line (logChange) and takes the saved settings
// over into memory; unlockUpdate then fires SettingsChanged. The caller holds updateMutex. The end of ctx
// stops none of this, only saveTimeout does: if the browser is gone while PostgreSQL commits, memory would keep the old
// value, and a connection switched off in an emergency would go on. Requests to Discord therefore belong before it.
//
// After an error of save it is not certain what the database holds, because the time limit may pass in the
// middle of the commit. Memory is read back in that case too, and the hook only fires if something changed.
func (s *Service) saveStep(ctx context.Context, actor *auth.CurrentUser, save func(ctx context.Context) error, logMessage string, attributes ...any) error {
	// 1. Save
	previous := s.Current()
	saveContext, cancel := detach.FromRequest(ctx, saveTimeout)
	defer cancel()
	saveError := save(saveContext)
	if saveError == nil {
		s.logChange(actor, logMessage, attributes...)
	}

	// 2. Take over
	reloadError := s.reload(ctx)
	if saveError == nil {
		return reloadError
	}
	if reloadError != nil {
		s.log.Warn("reading the discord settings back after a failed save failed as well", "error", reloadError)
	} else if s.Current() == previous {
		s.dueHooks.isSettingsChanged = false
	}
	return saveError
}

// logChange writes the log line of a saved change: who made it and the given attributes, never a token
// or secret. It comes right after saving, so a change is logged even if reading the settings
// back fails afterwards. The attributes are the values of the step itself, not Current: somebody else
// may have saved in the meantime.
func (s *Service) logChange(actor *auth.CurrentUser, logMessage string, attributes ...any) {
	s.log.Info(logMessage, append(actor.LogAttributes(), attributes...)...)
}

// UpdateBot is step 1: it checks the token with Discord (GET /users/@me and
// GET /applications/@me) and stores it together with the application ID and the bot's
// name. A token of another application than the stored one resets client secret, server,
// channels, mentioned role, the invite of the server card and role mapping in the same transaction
// (they belonged to the old application). Invalid input or a token Discord rejects: web.FieldErrors (field bot_token);
// no APP_SECRET_KEY: secrets.ErrNoKey; Discord unreachable: ErrUnavailable.
func (s *Service) UpdateBot(ctx context.Context, actor *auth.CurrentUser, input BotInput) error {
	s.updateMutex.Lock()
	defer s.unlockUpdate(ctx)

	// 1. Validate; without a key the token could not be stored, so do not even ask Discord
	input.Normalize()
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		return web.FieldErrors(fieldErrors)
	}
	if !s.box.IsAvailable() {
		return secrets.ErrNoKey
	}

	// 2. Ask Discord who the token belongs to
	client := newClient(s.baseURL, input.BotToken, s.httpClient)
	botUser, err := client.CurrentUser(ctx)
	if err != nil {
		return botTokenError(err)
	}
	application, err := client.CurrentApplication(ctx)
	if err != nil {
		return botTokenError(err)
	}

	// 3. Save and activate; a token of another application drops its client secret, server,
	//    channels and role mapping (see Store.SaveBot)
	current := s.Current()
	isNewApplication := current.ApplicationID != "" && current.ApplicationID != application.ID
	return s.saveStep(ctx, actor, func(ctx context.Context) error {
		return s.store.SaveBot(ctx, s.box, input.BotToken, application.ID,
			web.TruncateRunes(botUser.Username, maxBotNameLength), isNewApplication)
	}, "discord bot saved", "application_id", application.ID)
}

// botTokenError turns Discord's rejection of a token into a field error; other errors
// (Discord unreachable) pass through.
func botTokenError(err error) error {
	if errors.Is(err, ErrInvalidToken) {
		return web.FieldErrors{"bot_token": messages.Text("discord.bot_token_rejected")}
	}
	return err
}

// UpdateGuild is step 3: it stores the chosen server, which must be in the bot's server
// list (GET /users/@me/guilds) – otherwise web.FieldErrors (field guild_id). Another server
// than the stored one resets channels, mentioned role, the invite of the server card and role
// mapping in the same transaction. Without a bot token: ErrNotConfigured.
func (s *Service) UpdateGuild(ctx context.Context, actor *auth.CurrentUser, input GuildInput) error {
	s.updateMutex.Lock()
	defer s.unlockUpdate(ctx)

	// 1. Validate
	input.Normalize()
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		return web.FieldErrors(fieldErrors)
	}

	// 2. Only a server the bot is on can be chosen
	client, err := s.Client()
	if err != nil {
		return err
	}
	botGuilds, err := client.BotGuilds(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(botGuilds, func(guild GuildSummary) bool { return guild.ID == input.GuildID }) {
		return web.FieldErrors{"guild_id": messages.Text("discord.guild_unknown")}
	}

	// 3. Save and activate; another server drops channels, mentioned role and role mapping
	//    (see Store.SaveGuild)
	current := s.Current()
	isNewGuild := current.GuildID != "" && current.GuildID != input.GuildID
	return s.saveStep(ctx, actor, func(ctx context.Context) error {
		return s.store.SaveGuild(ctx, input.GuildID, isNewGuild)
	}, "discord server saved", "guild_id", input.GuildID)
}

// UpdateLogin is step 4: the client secret (Respawn's address comes from the site
// settings, see Settings.PublicURL). An entered secret is
// checked with a client-credentials request first; a rejected one is a web.FieldErrors
// (field client_secret), like entering one before the bot token (no application ID yet).
// An empty secret keeps the stored one. No APP_SECRET_KEY: secrets.ErrNoKey.
func (s *Service) UpdateLogin(ctx context.Context, actor *auth.CurrentUser, input LoginInput) error {
	s.updateMutex.Lock()
	defer s.unlockUpdate(ctx)

	// 1. Validate
	input.Normalize()
	current := s.Current()
	if fieldErrors := input.Validate(current.HasClientSecret()); len(fieldErrors) > 0 {
		return web.FieldErrors(fieldErrors)
	}

	// 2. Check a new secret with Discord
	shouldReplaceSecret := input.ClientSecret != ""
	if shouldReplaceSecret {
		if !s.box.IsAvailable() {
			return secrets.ErrNoKey
		}
		if current.ApplicationID == "" {
			return web.FieldErrors{"client_secret": messages.Text("discord.bot_required")}
		}
		client := newClient(s.baseURL, current.BotToken, s.httpClient)
		if err := client.VerifyClientSecret(ctx, current.ApplicationID, input.ClientSecret); err != nil {
			if errors.Is(err, ErrInvalidToken) {
				return web.FieldErrors{"client_secret": messages.Text("discord.client_secret_rejected")}
			}
			return err
		}
	}

	// 3. Save and activate
	if !shouldReplaceSecret {
		return nil // nothing to save: the stored secret stays
	}
	return s.saveStep(ctx, actor, func(ctx context.Context) error {
		return s.store.SaveClientSecret(ctx, s.box, input.ClientSecret)
	}, "discord client secret saved")
}

// UpdateOptions is step 5: channels, mentioned roles and switches. Each channel must be a
// text or announcement channel of the chosen server (GET /guilds/{id}/channels), the role
// a role of that server other than @everyone (GET /guilds/{id}/roles), otherwise
// web.FieldErrors (fields announcement_channel_id, ticket_channel_id,
// ticket_mention_role_id, news_channel_id, news_mention_role_id). Switching a kind of
// tournament notification or the news post on moves the baseline to now, so matches that
// began or news published meanwhile are not announced late (ticket messages need no
// baseline: they are queued when the ticket changes). The log names the channels, they decide
// who reads along.
func (s *Service) UpdateOptions(ctx context.Context, actor *auth.CurrentUser, input Options) error {
	s.updateMutex.Lock()
	defer s.unlockUpdate(ctx)

	// 1. Validate
	input.Normalize()
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		return web.FieldErrors(fieldErrors)
	}
	current := s.Current()

	// 2. Channels and role must exist on the chosen server
	if fieldErrors, err := s.checkOptionsOnGuild(ctx, current.GuildID, input); err != nil {
		return err
	} else if len(fieldErrors) > 0 {
		return web.FieldErrors(fieldErrors)
	}

	// 3. New baseline when a kind of notification goes from off to on
	if (input.NotifiesTournamentStart && !current.NotifiesTournamentStart) ||
		(input.NotifiesNextMatch && !current.NotifiesNextMatch) ||
		(input.NotifiesNewsPublished && !current.NotifiesNewsPublished) {
		if err := s.notifySwitchedOn(ctx); err != nil {
			return err
		}
	}

	// 4. Save and activate
	return s.saveStep(ctx, actor, func(ctx context.Context) error {
		return s.store.SaveOptions(ctx, input)
	}, "discord options saved", "announcement_channel_id", input.AnnouncementChannelID,
		"ticket_channel_id", input.TicketChannelID, "news_channel_id", input.NewsChannelID)
}

// checkOptionsOnGuild asks Discord whether the chosen channels are text or announcement
// channels of the server (they take messages) and the chosen role is one of its roles
// (see isAssignableRole). It returns
// field errors; the error is for Discord being unreachable. Nothing chosen: no request.
func (s *Service) checkOptionsOnGuild(ctx context.Context, guildID string, input Options) (map[string]string, error) {
	fieldErrors := map[string]string{}
	if input.AnnouncementChannelID == "" && input.TicketChannelID == "" && input.TicketMentionRoleID == "" &&
		input.NewsChannelID == "" && input.NewsMentionRoleID == "" {
		return fieldErrors, nil
	}
	// 1. Without a server nothing can be chosen
	if guildID == "" {
		for field, value := range map[string]string{"announcement_channel_id": input.AnnouncementChannelID,
			"ticket_channel_id": input.TicketChannelID, "ticket_mention_role_id": input.TicketMentionRoleID,
			"news_channel_id": input.NewsChannelID, "news_mention_role_id": input.NewsMentionRoleID} {
			if value != "" {
				fieldErrors[field] = messages.Text("discord.guild_required_first")
			}
		}
		return fieldErrors, nil
	}
	client, err := s.Client()
	if err != nil {
		return nil, err
	}

	// 2. Channels
	if input.AnnouncementChannelID != "" || input.TicketChannelID != "" || input.NewsChannelID != "" {
		channels, err := client.GuildChannels(ctx, guildID)
		if err != nil {
			return nil, err
		}
		takesMessages := func(channelID string) bool {
			return slices.ContainsFunc(channels, func(channel Channel) bool {
				return channel.ID == channelID && channel.TakesMessages()
			})
		}
		if input.AnnouncementChannelID != "" && !takesMessages(input.AnnouncementChannelID) {
			fieldErrors["announcement_channel_id"] = messages.Text("discord.announcement_channel_unknown")
		}
		if input.TicketChannelID != "" && !takesMessages(input.TicketChannelID) {
			fieldErrors["ticket_channel_id"] = messages.Text("discord.ticket_channel_unknown")
		}
		if input.NewsChannelID != "" && !takesMessages(input.NewsChannelID) {
			fieldErrors["news_channel_id"] = messages.Text("discord.news_channel_unknown")
		}
	}

	// 3. Roles (one request for both)
	if input.TicketMentionRoleID != "" || input.NewsMentionRoleID != "" {
		roles, err := client.GuildRoles(ctx, guildID)
		if err != nil {
			return nil, err
		}
		isRoleOfGuild := func(roleID string) bool {
			return slices.ContainsFunc(roles, func(role Role) bool {
				return role.ID == roleID && isAssignableRole(role, guildID)
			})
		}
		if input.TicketMentionRoleID != "" && !isRoleOfGuild(input.TicketMentionRoleID) {
			fieldErrors["ticket_mention_role_id"] = messages.Text("discord.ticket_mention_role_unknown")
		}
		if input.NewsMentionRoleID != "" && !isRoleOfGuild(input.NewsMentionRoleID) {
			fieldErrors["news_mention_role_id"] = messages.Text("discord.news_mention_role_unknown")
		}
	}
	return fieldErrors, nil
}

// UpdateServerCard saves the Discord server card: the switch and the channel the bot creates
// the invite in. The channel must exist on the chosen server and the bot must see it and be allowed
// to create invites there, otherwise web.FieldErrors (field invite_channel_id). The card is
// refreshed afterwards, so the page already shows what Discord answered.
func (s *Service) UpdateServerCard(ctx context.Context, actor *auth.CurrentUser, input ServerCardInput) error {
	if err := s.saveServerCard(ctx, actor, input); err != nil {
		return err
	}
	// The save is done: with the context of a request that is over, the refresh would only report Discord as
	// unreachable until the next tick. Twice the limit, because it may first wait for a running refresh, and a
	// refresh that reaches its own limit is only logged while this context is still alive.
	refreshContext, cancel := detach.FromRequest(ctx, 2*serverCardRefreshTimeout)
	defer cancel()
	s.RefreshServerCard(refreshContext)
	return nil
}

// saveServerCard is the part of UpdateServerCard that holds updateMutex: it checks and saves. Only the
// card is affected, so unlike the other steps this does not start a full synchronisation of
// roles and nicknames.
func (s *Service) saveServerCard(ctx context.Context, actor *auth.CurrentUser, input ServerCardInput) error {
	s.updateMutex.Lock()
	defer s.unlockUpdate(ctx)

	// 1. Validate
	input.Normalize()
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		return web.FieldErrors(fieldErrors)
	}

	// 2. The channel must be one the bot can create invites in
	if fieldErrors, err := s.checkInviteChannel(ctx, s.Current(), input.InviteChannelID); err != nil {
		return err
	} else if len(fieldErrors) > 0 {
		return web.FieldErrors(fieldErrors)
	}

	// 3. Save and activate; nothing about roles changed, so no hook
	err := s.saveStep(ctx, actor, func(ctx context.Context) error {
		return s.store.SaveServerCard(ctx, input)
	}, "discord server card saved", "is_enabled", input.IsServerCardEnabled,
		"header", input.ServerCardHeader, "invite_channel_id", input.InviteChannelID)
	s.dueHooks.isSettingsChanged = false
	return err
}

// checkInviteChannel asks Discord whether channelID is a channel of the server that can take an
// invite (TakesInvites) and in which the bot may look and create invites. It returns field
// errors; the error is for Discord being unreachable. No channel chosen: no request.
func (s *Service) checkInviteChannel(ctx context.Context, current Settings, channelID string) (map[string]string, error) {
	fieldErrors := map[string]string{}
	if channelID == "" {
		return fieldErrors, nil
	}
	// 1. Without a server nothing can be chosen
	if current.GuildID == "" {
		fieldErrors["invite_channel_id"] = messages.Text("discord.guild_required_first")
		return fieldErrors, nil
	}
	client, err := s.Client()
	if err != nil {
		return nil, err
	}

	// 2. The channel exists on the server
	channels, err := client.GuildChannels(ctx, current.GuildID)
	if err != nil {
		return nil, err
	}
	channelIndex := slices.IndexFunc(channels, func(channel Channel) bool { return channel.ID == channelID && channel.TakesInvites() })
	if channelIndex < 0 {
		fieldErrors["invite_channel_id"] = messages.Text("discord.invite_channel_unknown")
		return fieldErrors, nil
	}

	// 3. The bot's permissions there (the bot user has the application's ID)
	guild, err := client.Guild(ctx, current.GuildID)
	if err != nil {
		return nil, err
	}
	botMember, err := client.GuildMember(ctx, current.GuildID, current.ApplicationID)
	if err != nil {
		return nil, err
	}
	guildPermissions := GuildPermissions(guild.Roles, botMember.RoleIDs, guild.ID, guild.OwnerID, current.ApplicationID)
	channelPermissions := ChannelPermissions(guildPermissions, channels[channelIndex], botMember.RoleIDs, guild.ID, current.ApplicationID)
	if MissingPermissions(channelPermissions, inviteChannelRequiredPermissions) != 0 {
		fieldErrors["invite_channel_id"] = messages.Text("discord.invite_channel_forbidden")
	}
	return fieldErrors, nil
}

// SetEnabled is step 7: it switches the connection on or off. Switching on needs a complete
// setup (otherwise web.FieldErrors on field is_enabled) and moves the notification
// baseline to now – what already runs in the event is not announced afterwards.
func (s *Service) SetEnabled(ctx context.Context, actor *auth.CurrentUser, isEnabled bool) error {
	s.updateMutex.Lock()
	defer s.unlockUpdate(ctx)

	// 1. Only a complete setup can be switched on
	current := s.Current()
	if isEnabled && !current.IsComplete() {
		return web.FieldErrors{"is_enabled": messages.Text("discord.enable_incomplete")}
	}

	// 2. New baseline when switching on
	if isEnabled && !current.IsEnabled {
		if err := s.notifySwitchedOn(ctx); err != nil {
			return err
		}
	}

	// 3. Save and activate
	return s.saveStep(ctx, actor, func(ctx context.Context) error {
		return s.store.SaveActivation(ctx, isEnabled)
	}, "discord connection switched", "is_enabled", isEnabled)
}

// EnableGuildMembersIntent switches the Server Members Intent on with Discord (PATCH
// /applications/@me) and wakes the gateway runner: a session that Discord ended with 4014
// (intent missing) waits for a signal, so without it the bot would stay offline until the
// next save. Nothing is saved – the intent lives at Discord – so SettingsChanged (full
// synchronisation) does not fire. Without a bot token: ErrNotConfigured.
func (s *Service) EnableGuildMembersIntent(ctx context.Context, actor *auth.CurrentUser) error {
	client, err := s.Client()
	if err != nil {
		return err
	}
	if err := client.EnableGuildMembersIntent(ctx); err != nil {
		return err
	}
	s.logChange(actor, "discord server members intent switched on")
	s.wakeGatewayRunner()
	return nil
}
