// The setup steps of the admin area "Discord": read the form, call the service, show the step again or go back to
// the page.

package discord

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/internal/secrets"
	"respawn/web"
)

// saveBot (POST /admin/settings/discord/bot, field bot_token, administrators only) is step 1:
// check the token with Discord and store it with the application ID and the bot's name. The
// token is never shown again, not even after a validation error.
func (h *Handler) saveBot(w http.ResponseWriter, r *http.Request) {
	err := h.service.UpdateBot(r.Context(), auth.CurrentUserFrom(r.Context()), BotInput{BotToken: r.PostFormValue("bot_token")})
	h.finishStep(w, r, err, messages.Text("discord.bot_saved"), "discord_step_bot", nil)
}

// saveGuild (POST /admin/settings/discord/server, field guild_id, administrators only) is step 3:
// store the server, which must be one the bot is on.
func (h *Handler) saveGuild(w http.ResponseWriter, r *http.Request) {
	input := GuildInput{GuildID: r.PostFormValue("guild_id")}
	err := h.service.UpdateGuild(r.Context(), auth.CurrentUserFrom(r.Context()), input)
	h.finishStep(w, r, err, messages.Text("discord.guild_saved"), "discord_step_server", func(values *SetupValues) {
		input.Normalize()
		values.GuildID = input.GuildID
	})
}

// saveLogin (POST /admin/settings/discord/login, field client_secret, administrators only) is step 4:
// the client secret (empty = keep the stored one). Respawn's address is shown in step 4 but saved
// under Admin → Darstellung.
func (h *Handler) saveLogin(w http.ResponseWriter, r *http.Request) {
	input := LoginInput{ClientSecret: r.PostFormValue("client_secret")}
	err := h.service.UpdateLogin(r.Context(), auth.CurrentUserFrom(r.Context()), input)
	h.finishStep(w, r, err, messages.Text("discord.login_saved"), "discord_step_login", nil)
}

// readOptionsForm reads the fields of step 5 (announcement_channel_id,
// is_nickname_sync_enabled, notifies_tournament_start, notifies_next_match,
// ticket_channel_id, ticket_mention_role_id, notifies_ticket_created,
// notifies_ticket_user_reply, notifies_ticket_direct_messages, news_channel_id,
// news_mention_role_id, notifies_news_published); a checkbox counts as on
// when it is sent at all.
func readOptionsForm(r *http.Request) Options {
	return Options{
		AnnouncementChannelID:        r.PostFormValue("announcement_channel_id"),
		IsNicknameSyncEnabled:        r.PostFormValue("is_nickname_sync_enabled") != "",
		NotifiesTournamentStart:      r.PostFormValue("notifies_tournament_start") != "",
		NotifiesNextMatch:            r.PostFormValue("notifies_next_match") != "",
		TicketChannelID:              r.PostFormValue("ticket_channel_id"),
		TicketMentionRoleID:          r.PostFormValue("ticket_mention_role_id"),
		NotifiesTicketCreated:        r.PostFormValue("notifies_ticket_created") != "",
		NotifiesTicketUserReply:      r.PostFormValue("notifies_ticket_user_reply") != "",
		NotifiesTicketDirectMessages: r.PostFormValue("notifies_ticket_direct_messages") != "",
		NewsChannelID:                r.PostFormValue("news_channel_id"),
		NewsMentionRoleID:            r.PostFormValue("news_mention_role_id"),
		NotifiesNewsPublished:        r.PostFormValue("notifies_news_published") != "",
	}
}

// saveOptions (POST /admin/settings/discord/options, the fields of readOptionsForm, administrators
// only) is step 5.
func (h *Handler) saveOptions(w http.ResponseWriter, r *http.Request) {
	input := readOptionsForm(r)
	err := h.service.UpdateOptions(r.Context(), auth.CurrentUserFrom(r.Context()), input)
	h.finishStep(w, r, err, messages.Text("discord.options_saved"), "discord_step_options", func(values *SetupValues) {
		input.Normalize()
		values.Options = input
	})
}

// saveServerCard (POST /admin/settings/discord/server-card, fields is_server_card_enabled,
// server_card_header and invite_channel_id) saves the card "Discord-Banner". The header must be
// one of the three choices and the channel one the bot can create invites in (field error
// otherwise).
func (h *Handler) saveServerCard(w http.ResponseWriter, r *http.Request) {
	input := ServerCardInput{IsServerCardEnabled: r.PostFormValue("is_server_card_enabled") != "",
		ServerCardHeader: r.PostFormValue("server_card_header"), InviteChannelID: r.PostFormValue("invite_channel_id")}
	err := h.service.UpdateServerCard(r.Context(), auth.CurrentUserFrom(r.Context()), input)
	h.finishStep(w, r, err, messages.Text("discord.server_card_saved"), "discord_step_server_card", func(values *SetupValues) {
		input.Normalize()
		values.IsServerCardEnabled, values.InviteChannelID = input.IsServerCardEnabled, input.InviteChannelID
		// After a rejected header the form keeps what was sent, but never an unknown value in a radio group:
		// the stored choice stays selected then (the field error says what went wrong)
		if isKnownServerCardHeader(input.ServerCardHeader) {
			values.ServerCardHeader = input.ServerCardHeader
		}
	})
}

// saveActivation (POST /admin/settings/discord/activation, field is_enabled) is step 7: switch the
// connection on (needs a complete setup) or off.
func (h *Handler) saveActivation(w http.ResponseWriter, r *http.Request) {
	isEnabled := r.PostFormValue("is_enabled") != ""
	err := h.service.SetEnabled(r.Context(), auth.CurrentUserFrom(r.Context()), isEnabled)
	successMessage := messages.Text("discord.disabled")
	if isEnabled {
		successMessage = messages.Text("discord.enabled")
	}
	h.finishStep(w, r, err, successMessage, "discord_step_activation", nil)
}

// ---------- Step 6: roles ----------

// readRoleMappingForm reads the fields discord_role_id_<role ID> of step 6 ("" = not transferred). Other
// field names are ignored, and which of the role IDs exist is up to the service.
func readRoleMappingForm(r *http.Request) (RoleMappingInput, error) {
	input := RoleMappingInput{DiscordRoleIDs: map[int64]string{}}
	if err := r.ParseForm(); err != nil {
		return input, &web.UserError{Status: http.StatusBadRequest, Message: messages.Text("discord.form_invalid")}
	}
	for fieldName, values := range r.PostForm {
		roleID, err := strconv.ParseInt(strings.TrimPrefix(fieldName, roleFieldPrefix), 10, 64)
		// Only the name the page uses: "+2" or "02" would be a second field for the same role
		if err == nil && fieldName == RoleFieldName(roleID) {
			input.DiscordRoleIDs[roleID] = values[0]
		}
	}
	return input, nil
}

// saveRoleMappings (POST /admin/settings/discord/roles, the fields of readRoleMappingForm) is step 6.
// Each chosen Discord role must be assignable on the server right now (field error otherwise); a new
// mapping to a Discord role with administrative permissions needs a Respawn administrator (403 with a
// message otherwise, nothing saved). Success: flash and redirect; field errors: the step again (HTMX
// 200, without HTMX the page with 422).
func (h *Handler) saveRoleMappings(w http.ResponseWriter, r *http.Request) {
	input, err := readRoleMappingForm(r)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	err = h.service.UpdateRoleMappings(r.Context(), auth.CurrentUserFrom(r.Context()), input)
	h.finishStep(w, r, h.roleStepError(err), messages.Text("discord.roles_saved"), "discord_step_roles", func(values *SetupValues) {
		input.Normalize()
		if values.DiscordRoleIDs == nil {
			values.DiscordRoleIDs = map[int64]string{}
		}
		for roleID, discordRoleID := range input.DiscordRoleIDs {
			values.DiscordRoleIDs[roleID] = discordRoleID
		}
	})
}

// errRoleNotFound answers a Respawn role in the path that does not exist (404).
var errRoleNotFound = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("discord.role_not_found")}

// createDiscordRole (POST /admin/settings/discord/roles/{id}/create) creates a Discord role named
// like the Respawn role and maps the Respawn role to it. No server stored yet: 409; unknown Respawn
// role: 404; already mapped: 409 (no second Discord role); the bot without Manage Roles: 409 with a hint;
// Discord unreachable or rate limited: 503, the stored token rejected: 409 (userFacingError).
// Success: flash and redirect to the page.
func (h *Handler) createDiscordRole(w http.ResponseWriter, r *http.Request) {
	roleID, isValidID := web.PathID(r, "id")
	if !isValidID {
		h.render.Fail(w, r, errRoleNotFound)
		return
	}
	roleName, err := h.service.CreateDiscordRole(r.Context(), auth.CurrentUserFrom(r.Context()), roleID)
	switch {
	case errors.Is(err, ErrRoleAlreadyMapped):
		h.render.Fail(w, r, &web.UserError{Status: http.StatusConflict, Message: messages.Text("discord.role_already_mapped")})
	case errors.Is(err, auth.ErrNotFound): // unknown, or deleted meanwhile
		h.render.Fail(w, r, errRoleNotFound)
	case err != nil:
		// Discord unreachable, rate limited or the token revoked: a message, not a 500
		h.render.Fail(w, r, h.userFacingError(h.roleStepError(err)))
	default:
		web.SetFlash(w, web.KindSuccess, messages.TextWith("discord.role_created", roleName))
		web.Redirect(w, r, adminURL)
	}
}

// roleStepError turns Discord refusing a role request (403: the bot lacks Manage Roles)
// into a hint for the admin (409) and a non-administrator mapping a Discord role with
// administrative permissions into 403; everything else passes on to finishStep or
// userFacingError.
func (h *Handler) roleStepError(err error) error {
	if errors.Is(err, ErrAdministrativeRoleRestricted) {
		return &web.UserError{Status: http.StatusForbidden, Message: messages.Text("discord.administrative_role_restricted")}
	}
	if errors.Is(err, ErrForbidden) {
		h.log.Warn("discord refused a role request", "error", err)
		return &web.UserError{Status: http.StatusConflict, Message: messages.Text("discord.roles_forbidden")}
	}
	return err
}

// finishStep answers a setup step. Success: flash with successMessage and a
// redirect to the page. web.FieldErrors: the step again with field errors and the entered
// values (applied by keepValues, may be nil) – with HTMX only the step's fragment
// partialName with status 200 (HTMX does not swap 4xx), without HTMX the whole page with
// 422. Anything else: an error message (see userFacingError).
func (h *Handler) finishStep(w http.ResponseWriter, r *http.Request, err error, successMessage, partialName string,
	keepValues func(values *SetupValues)) {
	// 1. Saved
	var fieldErrors web.FieldErrors
	if err == nil {
		web.SetFlash(w, web.KindSuccess, successMessage)
		web.Redirect(w, r, adminURL)
		return
	}
	if !errors.As(err, &fieldErrors) {
		h.render.Fail(w, r, h.userFacingError(err))
		return
	}

	// 2. Field errors: show the step again
	data := h.loadPage(r)
	if keepValues != nil {
		keepValues(&data.Values)
	}
	data.Errors = fieldErrors
	if web.IsPartial(r) {
		h.render.Partial(w, http.StatusOK, partialName, data)
		return
	}
	h.renderPage(w, r, http.StatusUnprocessableEntity, data)
}

// userFacingError translates the errors of a step into messages for the admin. Discord's
// own error texts never reach the browser; the log keeps them (warning, not error: Discord
// being down is no fault of Respawn). Unknown errors pass through and become a 500.
func (h *Handler) userFacingError(err error) error {
	var userError *web.UserError
	switch {
	case errors.Is(err, secrets.ErrNoKey):
		userError = &web.UserError{Status: http.StatusConflict, Message: messages.Text("discord.secret_key_missing")}
	case errors.Is(err, ErrNotConfigured):
		userError = &web.UserError{Status: http.StatusConflict, Message: messages.Text("discord.not_configured")}
	case errors.Is(err, ErrUnavailable), errors.Is(err, ErrRateLimited):
		userError = &web.UserError{Status: http.StatusServiceUnavailable, Message: messages.Text("discord.unavailable")}
	case errors.Is(err, ErrInvalidToken):
		userError = &web.UserError{Status: http.StatusConflict, Message: messages.Text("discord.stored_token_rejected")}
	case errors.Is(err, ErrForbidden), errors.Is(err, ErrNotFound):
		userError = &web.UserError{Status: http.StatusConflict, Message: messages.Text("discord.request_refused")}
	default:
		return err
	}
	h.log.Warn("discord setup step failed", "error", err)
	return userError
}
