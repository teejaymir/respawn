// Block "Benachrichtigungen" on Mein Konto: a small table topic × channel (internal/notifications)
// where members switch which notifications they get on which channel. The block appears while
// at least one channel is active (Discord connection, mail server or Web Push), each column only
// while its channel is. Only the cells the account is offered can be switched (notifications.IsCellOffered;
// a topic without any offered cell has no row, a missing cell shows "–"). Discord can only be
// switched when the account is linked; otherwise the cell shows a hint to the Discord section.
// E-mail can always be switched; mails only go to a confirmed address, so switching an e-mail
// cell on while the address is unconfirmed sends the confirmation mail (double opt-in through
// internal/emailconfirm). Push can always be switched; it only reaches the devices the member
// added (service_push.go).

package account

import (
	"context"
	"errors"
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/discord"
	"respawn/internal/emailconfirm"
	"respawn/internal/messages"
	"respawn/internal/notifications"
	"respawn/internal/support"
	"respawn/web"
)

// notificationCell is one switch of the table: a topic on a channel.
type notificationCell struct {
	Channel   string
	FieldName string // is_enabled_<topic>_<channel>
	IsEnabled bool
	// IsOffered: the account may switch this topic on this channel (notifications.IsCellOffered);
	// otherwise the template shows "–" and saving ignores the field.
	IsOffered bool
	// IsAvailable: the channel can be used by the account (Discord: linked); otherwise the
	// template shows a hint instead of the checkbox and saving ignores the field.
	IsAvailable bool
}

// notificationRow is one topic with a cell per channel.
type notificationRow struct {
	Topic string
	Cells []notificationCell
}

// notificationsSection feeds the template account_notifications.
type notificationsSection struct {
	Channels []string
	Rows     []notificationRow
	// HasSwitchableCell decides whether the form has a save button.
	HasSwitchableCell bool
	// IsEmailShown: the e-mail column is there (mail server active); IsEmailConfirmed then
	// chooses the status line "Adresse bestätigt" or "Bestätigung ausstehend – erneut senden".
	IsEmailShown     bool
	IsEmailConfirmed bool
	// Push is the block of devices; nil while Web Push is off.
	Push *pushSection
}

// notificationFieldName is the form field of a switch, built from the fixed names of topic
// and channel (never from input).
func notificationFieldName(topic, channel string) string {
	return "is_enabled_" + topic + "_" + channel
}

// notificationChannels returns the columns of the block (channels that are active right now)
// and which of them the account can switch. Discord counts while the connection is on
// (discordSection is nil while it is off) and is switchable when the account is linked; e-mail
// counts while the mail server is on and is always switchable; push counts while Web Push is on
// and is always switchable (what matters is the list of devices).
func (s *Service) notificationChannels(discordSection *discord.AccountSection) ([]string, map[string]bool) {
	var shownChannels []string
	isAvailable := map[string]bool{}
	if discordSection != nil {
		shownChannels = append(shownChannels, notifications.ChannelDiscord)
		isAvailable[notifications.ChannelDiscord] = discordSection.IsLinked
	}
	if s.confirmation.IsAvailable() {
		shownChannels = append(shownChannels, notifications.ChannelEmail)
		isAvailable[notifications.ChannelEmail] = true
	}
	if s.push.IsEnabled() {
		shownChannels = append(shownChannels, notifications.ChannelPush)
		isAvailable[notifications.ChannelPush] = true
	}
	return shownChannels, isAvailable
}

// loadNotificationsSection builds the block from the stored preferences. nil while no channel
// is active (Discord, mail server and Web Push off) – the page then has no block.
func (s *Service) loadNotificationsSection(ctx context.Context, currentUser *auth.CurrentUser, discordSection *discord.AccountSection) (*notificationsSection, error) {
	shownChannels, isAvailable := s.notificationChannels(discordSection)
	if len(shownChannels) == 0 {
		return nil, nil
	}
	preferences, err := s.notifications.LoadPreferences(ctx, currentUser.ID)
	if err != nil {
		return nil, err
	}
	canManageSupport := currentUser.Can(support.PermManage)
	section := &notificationsSection{Channels: shownChannels, IsEmailShown: isAvailable[notifications.ChannelEmail],
		IsEmailConfirmed: currentUser.IsEmailConfirmed()}
	if section.Push, err = s.loadPushSection(ctx, currentUser); err != nil {
		return nil, err
	}
	for _, topic := range notifications.Topics {
		row := notificationRow{Topic: topic}
		hasOfferedCell := false
		for _, channel := range shownChannels {
			isOffered := notifications.IsCellOffered(topic, channel, canManageSupport)
			hasOfferedCell = hasOfferedCell || isOffered
			section.HasSwitchableCell = section.HasSwitchableCell || (isOffered && isAvailable[channel])
			row.Cells = append(row.Cells, notificationCell{Channel: channel, FieldName: notificationFieldName(topic, channel),
				IsEnabled: preferences.IsEnabled(topic, channel), IsOffered: isOffered, IsAvailable: isAvailable[channel]})
		}
		if hasOfferedCell {
			section.Rows = append(section.Rows, row)
		}
	}
	return section, nil
}

// notificationsConfirmation tells what became of the confirmation mail after an e-mail cell was switched on
// while the address was unconfirmed. Both empty: none was needed.
type notificationsConfirmation struct {
	SentTo  string
	Failure string // why the mail did not go out, for the user
}

// SaveNotifications stores the switches of every offered cell of the active channels currentUser can use;
// isSwitchedOn says what the form has for a cell, and other cells and channels are never asked. Like the other
// personal settings it also works while impersonating (it changes no credentials) – but then no confirmation
// mail is sent for the impersonated account. No usable channel: web.UserError 404; account deleted meanwhile:
// web.ErrAccountNotFound. An e-mail cell switched on (off before) while the address is unconfirmed sends the
// confirmation mail; if that fails, the preferences stay saved.
func (s *Service) SaveNotifications(ctx context.Context, currentUser *auth.CurrentUser, isSwitchedOn func(topic, channel string) bool) (notificationsConfirmation, error) {
	// 1. Which channels may be switched
	discordSection, err := s.discord.LoadAccountSection(ctx, currentUser)
	if err != nil {
		return notificationsConfirmation{}, err
	}
	shownChannels, isAvailable := s.notificationChannels(discordSection)
	hasAvailableChannel := false
	for _, channel := range shownChannels {
		hasAvailableChannel = hasAvailableChannel || isAvailable[channel]
	}
	if !hasAvailableChannel {
		return notificationsConfirmation{}, &web.UserError{Status: http.StatusNotFound, Message: messages.Text("account.notifications_unavailable")}
	}
	previousPreferences, err := s.notifications.LoadPreferences(ctx, currentUser.ID)
	if err != nil {
		return notificationsConfirmation{}, err
	}

	// 2. Save every offered switch of those channels together
	canManageSupport := currentUser.Can(support.PermManage)
	isEmailSwitchedOn := false
	choices := notifications.Preferences{}
	for _, topic := range notifications.Topics {
		for _, channel := range shownChannels {
			if !isAvailable[channel] || !notifications.IsCellOffered(topic, channel, canManageSupport) {
				continue
			}
			isEnabled := isSwitchedOn(topic, channel)
			if channel == notifications.ChannelEmail && isEnabled && !previousPreferences.IsEnabled(topic, channel) {
				isEmailSwitchedOn = true
			}
			choices[notifications.Preference{Topic: topic, Channel: channel}] = isEnabled
		}
	}
	if err := s.notifications.SavePreferences(ctx, currentUser.ID, choices); err != nil {
		return notificationsConfirmation{}, web.TranslateStoreError(err, web.ErrAccountNotFound)
	}

	// 3. Double opt-in: an e-mail switch turned on needs a confirmed address
	if isEmailSwitchedOn && !currentUser.IsEmailConfirmed() && !currentUser.IsImpersonating() {
		return s.requestNotificationsConfirmation(ctx, currentUser), nil
	}
	return notificationsConfirmation{}, nil
}

// requestNotificationsConfirmation sends the confirmation mail after an e-mail switch was turned
// on: sent, or the reason why not (limits, mail server, public address, delivery). Internal errors are logged
// and described generically.
func (s *Service) requestNotificationsConfirmation(ctx context.Context, currentUser *auth.CurrentUser) notificationsConfirmation {
	err := s.confirmation.RequestNotificationsConfirmation(ctx, currentUser.User)
	if err == nil {
		return notificationsConfirmation{SentTo: currentUser.Email}
	}
	var userError *web.UserError
	if errors.As(emailconfirm.UserErrorFor(err), &userError) {
		return notificationsConfirmation{Failure: userError.Message}
	}
	s.log.Warn("confirmation mail for notifications failed", "user_id", currentUser.ID, "error", err)
	return notificationsConfirmation{Failure: messages.Text("account.change_unavailable")}
}
