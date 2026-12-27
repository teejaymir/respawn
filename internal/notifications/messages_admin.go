// Admin pages "Discord-Nachrichten" (Admin → Discord → Nachrichten), "E-Mail-Nachrichten"
// (Admin → E-Mail → Nachrichten) and "Push-Nachrichten" (Admin → Web-Push → Nachrichten):
// counters and the newest rows of one channel of the common
// queue (tournament, ticket, event and news messages and circular mails), so the orga sees what went out and why
// something did not. All pages share one handler and the fragments in
// partials/notifications_admin.html; only the channel, permission, page, title and menu item
// differ. They live here and not in internal/discord or internal/mail because only the core
// knows the queue (same pattern as discordsync.Handler).

package notifications

import (
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/discord"
	"respawn/internal/mail"
	"respawn/internal/messages"
	"respawn/internal/webpush"
	"respawn/web"
)

// Addresses of the pages; the setup page /admin/settings/discord and the page /admin/settings/mail link to them.
const (
	messagesPageURL      = "/admin/settings/discord/messages"
	emailMessagesPageURL = "/admin/settings/mail/messages"
	pushMessagesPageURL  = "/admin/settings/push/messages"
)

// messagesPage describes one admin page of the queue: which channel it shows and how it is
// reached and labelled.
type messagesPage struct {
	channel    string          // ChannelDiscord, ChannelEmail or ChannelPush
	url        string          // route of the page
	permission auth.Permission // needed on top of admin.access
	pageName   string          // template under pages/
	title      string          // page title
	menuItem   string          // highlighted entry of the admin menu
	// isEnabled reports whether the channel is switched on (otherwise the page says nothing
	// is sent); read anew for every request.
	isEnabled func() bool
}

// MessagesPageHandler serves one admin page of the queue (see messagesPage).
type MessagesPageHandler struct {
	service *Service
	render  *web.Renderer
	guard   auth.Guard
	page    messagesPage
}

// NewDiscordMessagesHandler creates the handler of /admin/settings/discord/messages (permission
// discord.manage).
func NewDiscordMessagesHandler(service *Service, discordService *discord.Service, render *web.Renderer,
	guard auth.Guard) *MessagesPageHandler {
	return &MessagesPageHandler{service: service, render: render, guard: guard, page: messagesPage{
		channel:    ChannelDiscord,
		url:        messagesPageURL,
		permission: discord.PermManage,
		pageName:   "admin_discord_messages",
		title:      messages.Text("notifications.discord_admin_title"),
		menuItem:   "discord",
		isEnabled:  discordService.IsEnabled,
	}}
}

// NewEmailMessagesHandler creates the handler of /admin/settings/mail/messages (permission mail.manage).
func NewEmailMessagesHandler(service *Service, mailService *mail.Service, render *web.Renderer,
	guard auth.Guard) *MessagesPageHandler {
	return &MessagesPageHandler{service: service, render: render, guard: guard, page: messagesPage{
		channel:    ChannelEmail,
		url:        emailMessagesPageURL,
		permission: mail.PermManage,
		pageName:   "admin_mail_messages",
		title:      messages.Text("notifications.email_admin_title"),
		menuItem:   "mail",
		isEnabled:  mailService.IsEnabled,
	}}
}

// NewPushMessagesHandler creates the handler of /admin/settings/push/messages (permission push.manage).
func NewPushMessagesHandler(service *Service, pushService *webpush.Service, render *web.Renderer,
	guard auth.Guard) *MessagesPageHandler {
	return &MessagesPageHandler{service: service, render: render, guard: guard, page: messagesPage{
		channel:    ChannelPush,
		url:        pushMessagesPageURL,
		permission: webpush.PermManage,
		pageName:   "admin_push_messages",
		title:      messages.Text("notifications.push_admin_title"),
		menuItem:   "push",
		isEnabled:  pushService.IsEnabled,
	}}
}

// Register registers the route. It requires admin.access and the permission of the page and
// only reads.
func (h *MessagesPageHandler) Register(mux web.Router) {
	mux.HandleFunc("GET "+h.page.url, h.guard.RequireAdmin(h.showMessages, h.page.permission))
}

// ---------- Page data ----------

// messagesPageData feeds the pages admin_discord_messages, admin_mail_messages and admin_push_messages.
type messagesPageData struct {
	// Channel is ChannelDiscord, ChannelEmail or ChannelPush; the shared fragments pick the words of the
	// channel with it.
	Channel string
	MessagesPage
	IsEnabled bool // the channel is switched on (otherwise the page says nothing is sent)
}

// ---------- Handler ----------

// showMessages (GET /admin/settings/discord/messages, …/mail/messages, …/push/messages) shows the counters and
// the newest messagesPageRowCount rows of the page's channel; what they are about only appears to who may open that
// page (Service.LoadMessagesPage). A database error is a 500 (render.Fail).
func (h *MessagesPageHandler) showMessages(w http.ResponseWriter, r *http.Request) {
	page, err := h.service.LoadMessagesPage(r.Context(), auth.CurrentUserFrom(r.Context()), h.page.channel)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	data := messagesPageData{Channel: h.page.channel, MessagesPage: page, IsEnabled: h.page.isEnabled()}
	h.render.AdminPage(w, r, http.StatusOK, h.page.pageName, h.page.title, h.page.menuItem, data)
}
