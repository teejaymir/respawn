// The linked accounts in the service: what "Mein Konto" shows, linking (OAuth2) and unlinking as use cases, and
// below them reading and changing single links with the hook LinkChanged.

package discord

import (
	"context"
	"errors"
	"net/http"
	"time"

	"respawn/internal/auth"
	"respawn/internal/detach"
	"respawn/internal/messages"
	"respawn/web"
)

// ---------- Account page section ----------

// AccountSection is what "Mein Konto" shows about Discord (template discord_account_section).
type AccountSection struct {
	IsLinked bool
	Link     Link
	// IsImpersonating: linking and unlinking are locked (the routes answer 403 as well).
	IsImpersonating bool
}

// LoadAccountSection returns the Discord section of the account page, or nil when the
// connection is off (then the page has no Discord section at all). A nil service is off.
func (s *Service) LoadAccountSection(ctx context.Context, currentUser *auth.CurrentUser) (*AccountSection, error) {
	if !s.IsEnabled() {
		return nil, nil
	}
	section := &AccountSection{IsImpersonating: currentUser.IsImpersonating()}
	link, err := s.GetLink(ctx, currentUser.ID)
	switch {
	case err == nil:
		section.IsLinked, section.Link = true, link
	case !errors.Is(err, ErrNotLinked):
		return nil, err
	}
	return section, nil
}

// ---------- Linking ----------

// What the use cases below refuse with; the handler passes it on (render.Fail).
var (
	errLinkingLocked    = &web.UserError{Status: http.StatusForbidden, Message: messages.Text("discord.link_locked_during_impersonation")}
	errLinkingOff       = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("discord.link_disabled")}
	errLinkCode         = &web.UserError{Status: http.StatusBadRequest, Message: messages.Text("discord.link_code_rejected")}
	errLinkTaken        = &web.UserError{Status: http.StatusConflict, Message: messages.Text("discord.link_taken")}
	errLinkMissing      = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("discord.link_missing")}
	errLinkUserNotFound = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("discord.user_not_found")}
	errLinkDiscord      = &web.UserError{Status: http.StatusServiceUnavailable, Message: messages.Text("discord.link_unavailable")}
)

// CheckLinking tells whether actor may link a Discord account right now. Impersonation: errLinkingLocked –
// whoever takes over an account must not tie it to their own Discord account. Connection off or incomplete:
// errLinkingOff. StartLinking and LinkAccount check it themselves; the way back from Discord also asks
// before it touches the state cookie.
func (s *Service) CheckLinking(actor *auth.CurrentUser) error {
	if actor.IsImpersonating() {
		return errLinkingLocked
	}
	if !s.IsEnabled() {
		return errLinkingOff
	}
	return nil
}

// StartLinking begins the OAuth2 flow for actor: it returns the value for the state cookie, which ties the
// flow to the account, and the address on Discord to send the browser to. Refused as in CheckLinking.
func (s *Service) StartLinking(actor *auth.CurrentUser) (stateCookieValue, authorizeURL string, err error) {
	if err := s.CheckLinking(actor); err != nil {
		return "", "", err
	}
	stateCookieValue, state, err := newStateCookieValue(actor.ID)
	if err != nil {
		return "", "", err
	}
	return stateCookieValue, s.Current().AuthorizeURL(state), nil
}

// LinkAccount links actor with the Discord account that confirmed the flow: code is what Discord sent back,
// the caller has checked the state. Afterwards the member is put on the server; isGuildMember tells whether
// that worked, a failure keeps the link. Refused as in CheckLinking; code not accepted: errLinkCode; Discord
// unreachable: errLinkDiscord; Discord account linked with another account: errLinkTaken; account deleted
// meanwhile: web.ErrAccountNotFound. Code and access token only go to Discord, never into an error or the log.
func (s *Service) LinkAccount(ctx context.Context, actor *auth.CurrentUser, code string) (isGuildMember bool, err error) {
	if err := s.CheckLinking(actor); err != nil {
		return false, err
	}

	// 1. Code → access token → Discord user
	settings := s.Current()
	client, err := s.Client()
	if err != nil {
		return false, s.linkDiscordError("discord linking not possible", err)
	}
	accessToken, err := client.ExchangeCode(ctx, settings, code)
	if errors.Is(err, ErrInvalidGrant) {
		s.log.Warn("discord rejected the authorization code", "user_id", actor.ID, "error", err)
		return false, errLinkCode
	}
	if err != nil {
		return false, s.linkDiscordError("discord token exchange failed", err)
	}
	discordUser, err := client.CurrentUserWithAccessToken(ctx, accessToken)
	if err != nil {
		return false, s.linkDiscordError("reading the discord user failed", err)
	}

	// 2. Save the link (one Discord account per Respawn account and vice versa)
	previousDiscordUserID, err := s.SaveLink(ctx, actor.ID, discordUser)
	if errors.Is(err, ErrDiscordAccountTaken) {
		return false, errLinkTaken
	}
	if err != nil {
		return false, web.TranslateStoreError(err, web.ErrAccountNotFound)
	}
	s.log.Info("discord account linked", "user_id", actor.ID, "discord_user_id", discordUser.ID,
		"previous_discord_user_id", previousDiscordUserID)

	// 3. Put the member on the server; a failure (banned, bot without permission, Discord
	//    down) keeps the link – the member sees a hint and can try again. The link is saved, so
	//    LinkChanged must fire in any case: it takes roles and nickname from the previous Discord
	//    account. Every step therefore outlives the request (a closed browser), each with a limit
	//    of its own
	isGuildMember = s.joinGuild(ctx, client, settings.GuildID, actor.ID, discordUser.ID, accessToken)
	err = s.SetGuildMember(ctx, actor.ID, discordUser.ID, isGuildMember)
	// ErrNotLinked: unlinked or linked with another Discord account in a second browser meanwhile.
	// The later one wins, and that is no failure of this one
	if err != nil && !errors.Is(err, ErrNotLinked) {
		s.log.Warn("storing the server membership of a new discord link failed", "user_id", actor.ID, "error", err)
	}
	s.NotifyLinked(ctx, actor.ID, previousDiscordUserID, discordUser.ID)
	return isGuildMember, nil
}

// linkDiscordError logs a failed call to Discord as a warning (ErrorLogAttributes – never a
// token) and returns errLinkDiscord, which does not contain Discord's text.
func (s *Service) linkDiscordError(logMessage string, err error) error {
	s.log.Warn(logMessage, ErrorLogAttributes(err)...)
	return errLinkDiscord
}

// joinTimeout limits the join as a whole. It leaves room for the slowest join that can still succeed: two
// attempts with requestTimeout each and maxRateLimitWait between them.
const joinTimeout = 2*requestTimeout + maxRateLimitWait + 5*time.Second

// joinGuild adds the member to the server with the access token and reports whether the
// member is on it now. It does not end with the request, but with joinTimeout. Failures are logged as
// warnings (ErrorLogAttributes – never the token).
func (s *Service) joinGuild(ctx context.Context, client *Client, guildID string, userID int64, discordUserID, accessToken string) bool {
	joinContext, cancel := detach.FromRequest(ctx, joinTimeout)
	defer cancel()
	wasAdded, err := client.AddGuildMember(joinContext, guildID, discordUserID, accessToken)
	if err != nil {
		s.log.Warn("adding the linked member to the discord server failed",
			append([]any{"user_id", userID, "discord_user_id", discordUserID}, ErrorLogAttributes(err)...)...)
		return false
	}
	s.log.Info("linked member on the discord server", "user_id", userID, "discord_user_id", discordUserID, "was_added", wasAdded)
	return true
}

// ---------- Unlinking ----------

// UnlinkOwn removes the link of actor and logs it. Impersonation: errLinkingLocked; no link: errLinkMissing. It
// also works while the connection is off.
func (s *Service) UnlinkOwn(ctx context.Context, actor *auth.CurrentUser) error {
	if actor.IsImpersonating() {
		return errLinkingLocked
	}
	if err := s.Unlink(ctx, actor.ID); err != nil {
		return unlinkError(err)
	}
	s.log.Info("discord link removed", append([]any{"user_id", actor.ID}, actor.LogAttributes()...)...)
	return nil
}

// UnlinkMember removes the link of any account in the name of actor (user management) and logs it.
// errLinkUserNotFound without such an account, errLinkMissing without a link.
func (s *Service) UnlinkMember(ctx context.Context, actor *auth.CurrentUser, userID int64) error {
	if _, err := s.accounts.GetUser(ctx, userID); err != nil {
		return unlinkError(err)
	}
	if err := s.Unlink(ctx, userID); err != nil {
		return unlinkError(err)
	}
	s.log.Info("discord link removed by an administrator", append([]any{"user_id", userID}, actor.LogAttributes()...)...)
	return nil
}

// unlinkError translates why a link could not be removed: no link and no account are both 404, each
// with its own message. Everything else, also nil, passes through.
func unlinkError(err error) error {
	switch {
	case errors.Is(err, ErrNotLinked):
		return errLinkMissing
	case errors.Is(err, auth.ErrNotFound):
		return errLinkUserNotFound
	}
	return err
}

// ---------- Single links ----------

// GetLink returns the link of an account; ErrNotLinked when it has none (and from a nil
// service, so handlers can hold one when the feature is not wired).
func (s *Service) GetLink(ctx context.Context, userID int64) (Link, error) {
	if s == nil {
		return Link{}, ErrNotLinked
	}
	return s.store.GetLink(ctx, userID)
}

// GetLinkByDiscordUserID returns the link of a Discord account; ErrNotLinked when none (the
// gateway events of internal/discordsync start from the Discord side).
func (s *Service) GetLinkByDiscordUserID(ctx context.Context, discordUserID string) (Link, error) {
	return s.store.GetLinkByDiscordUserID(ctx, discordUserID)
}

// ListLinks returns all links (internal/discordsync compares them with the server's members).
func (s *Service) ListLinks(ctx context.Context) ([]Link, error) {
	return s.store.ListLinks(ctx)
}

// linkSaveTimeout ends a write to discord_links that hangs, so that it holds up neither the request nor
// the shutdown. The writes do not end with the request (detach.FromRequest): if the browser is gone while
// PostgreSQL commits, the caller would see an error although the link is saved, and LinkChanged would stay out.
const linkSaveTimeout = 10 * time.Second

// SaveLink links an account with a Discord user (see Store.SaveLink) and returns the
// previous Discord user ID ("" = none). LinkChanged fires with NotifyLinked: the caller calls it
// in any case, but first tries to put the member on the server.
func (s *Service) SaveLink(ctx context.Context, userID int64, discordUser User) (string, error) {
	saveContext, cancel := detach.FromRequest(ctx, linkSaveTimeout)
	defer cancel()
	previousDiscordUserID, err := s.store.SaveLink(saveContext, userID, discordUser)
	if err != nil {
		return "", err
	}
	// Server membership survives linking the same Discord account again, a new one starts over
	// (like the SQL of Store.SaveLink)
	isGuildMember, _ := s.linkedMembers.get(userID)
	s.linkedMembers.set(userID, isGuildMember && previousDiscordUserID == discordUser.ID)
	return previousDiscordUserID, nil
}

// NotifyLinked fires LinkChanged: an account is now linked with currentDiscordUserID
// (previousDiscordUserID "" = it was not linked before, or the same ID = linked again).
func (s *Service) NotifyLinked(ctx context.Context, userID int64, previousDiscordUserID, currentDiscordUserID string) {
	s.LinkChanged.Fire(ctx, LinkChange{UserID: userID, PreviousDiscordUserID: previousDiscordUserID,
		CurrentDiscordUserID: currentDiscordUserID})
}

// Unlink removes the link of an account and fires LinkChanged; ErrNotLinked without a link.
func (s *Service) Unlink(ctx context.Context, userID int64) error {
	saveContext, cancel := detach.FromRequest(ctx, linkSaveTimeout)
	defer cancel()
	discordUserID, err := s.store.DeleteLink(saveContext, userID)
	if err != nil {
		return err
	}
	s.linkedMembers.remove(userID)
	s.LinkChanged.Fire(ctx, LinkChange{UserID: userID, PreviousDiscordUserID: discordUserID})
	return nil
}

// SetGuildMember records whether the linked Discord account is on the server; ErrNotLinked when the
// account is not (or no longer) linked with it.
func (s *Service) SetGuildMember(ctx context.Context, userID int64, discordUserID string, isGuildMember bool) error {
	saveContext, cancel := detach.FromRequest(ctx, linkSaveTimeout)
	defer cancel()
	if err := s.store.SetGuildMember(saveContext, userID, discordUserID, isGuildMember); err != nil {
		return err
	}
	s.linkedMembers.set(userID, isGuildMember)
	return nil
}

// SetDirectMessageChannel remembers the direct message channel of a linked Discord account;
// ErrNotLinked like SetGuildMember.
func (s *Service) SetDirectMessageChannel(ctx context.Context, userID int64, discordUserID, channelID string) error {
	return s.store.SetDirectMessageChannel(ctx, userID, discordUserID, channelID)
}

// SetBlockedDirectMessages records whether Discord refuses direct messages to the linked Discord
// account (Mein Konto shows a hint while it is true); ErrNotLinked like SetGuildMember.
func (s *Service) SetBlockedDirectMessages(ctx context.Context, userID int64, discordUserID string, hasBlockedDirectMessages bool) error {
	return s.store.SetBlockedDirectMessages(ctx, userID, discordUserID, hasBlockedDirectMessages)
}

// ListNotificationRecipients returns the links of the given accounts by account ID
// (accounts without a link are missing).
func (s *Service) ListNotificationRecipients(ctx context.Context, userIDs []int64) (map[int64]NotificationRecipient, error) {
	recipients, err := s.store.ListNotificationRecipients(ctx, userIDs)
	if err != nil {
		return nil, err
	}
	recipientsByUserID := make(map[int64]NotificationRecipient, len(recipients))
	for _, recipient := range recipients {
		recipientsByUserID[recipient.UserID] = recipient
	}
	return recipientsByUserID, nil
}
