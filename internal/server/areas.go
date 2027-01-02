// The routes of the feature packages, by topic. A new area is registered here, in the method of its
// topic; its menu entry goes into menus.go.

package server

import (
	"log/slog"
	"net/http"
	"slices"

	"respawn/internal/account"
	"respawn/internal/admin"
	"respawn/internal/articles"
	"respawn/internal/auth"
	"respawn/internal/circulars"
	"respawn/internal/config"
	"respawn/internal/credentials"
	"respawn/internal/dashboard"
	"respawn/internal/discord"
	"respawn/internal/discordsync"
	"respawn/internal/emailconfirm"
	"respawn/internal/events"
	"respawn/internal/gallery"
	"respawn/internal/home"
	"respawn/internal/keycloak"
	"respawn/internal/keycloaksync"
	"respawn/internal/locations"
	"respawn/internal/mail"
	"respawn/internal/management"
	"respawn/internal/media"
	"respawn/internal/news"
	"respawn/internal/notifications"
	"respawn/internal/passwordreset"
	"respawn/internal/payments"
	"respawn/internal/paypal"
	"respawn/internal/revisions"
	"respawn/internal/seats"
	"respawn/internal/secondfactor"
	"respawn/internal/security"
	"respawn/internal/site"
	"respawn/internal/sponsors"
	"respawn/internal/support"
	"respawn/internal/team"
	"respawn/internal/teamplan"
	"respawn/internal/theme"
	"respawn/internal/tournaments"
	"respawn/internal/webapp"
	"respawn/internal/webpush"
	"respawn/web"
)

// areaRoutes registers the routes of the feature packages. It holds what their handlers share.
type areaRoutes struct {
	mux       web.Router
	log       *slog.Logger
	appConfig config.Config
	renderer  *web.Renderer
	guard     auth.Guard
	sessions  *auth.Sessions
	services  Services
	// editorUpload is the image upload of the Markdown editors in the management area: each area mounts
	// it under its own address and with its own permissions (sponsors builds it from the library it has).
	editorUpload http.HandlerFunc
}

// newAreaRoutes collects what the handlers need; mux receives the routes.
func newAreaRoutes(mux web.Router, dependencies Dependencies, sessions *auth.Sessions) *areaRoutes {
	return &areaRoutes{
		mux:          mux,
		log:          dependencies.Log,
		appConfig:    dependencies.Config,
		renderer:     dependencies.Renderer,
		guard:        newGuard(dependencies.Renderer, dependencies.Services.RequiredSecondFactor),
		sessions:     sessions,
		services:     dependencies.Services,
		editorUpload: media.EditorUpload(dependencies.Services.Media, dependencies.Log),
	}
}

// registerAll registers the routes of all feature packages. The order of the topics does not matter:
// http.ServeMux picks the most specific pattern.
func (routes *areaRoutes) registerAll() {
	routes.registerContent()
	routes.registerEvents()
	routes.registerConnections()
	routes.registerAppearance()
	routes.registerAccounts()
}

// ---------- Content ----------

// registerContent registers what the orga writes and shows: media library, news, circular mails, articles,
// gallery, team and sponsors, and the home page.
func (routes *areaRoutes) registerContent() {
	mediaLibrary := routes.services.Media
	media.NewHandler(mediaLibrary, routes.renderer, routes.guard, routes.log).Register(routes.mux)
	// Versioning: shared by news and articles, they mount the routes themselves
	revisionHandler := revisions.NewHandler(routes.services.Revisions, routes.renderer, routes.guard)
	news.NewHandler(routes.services.News, revisionHandler, routes.editorUpload, routes.renderer, routes.guard, routes.log, routes.appConfig.Location).Register(routes.mux)
	articles.NewHandler(routes.services.Articles, revisionHandler, routes.renderer, routes.guard).Register(routes.mux)
	// Circular mails of the orga (Verwaltung → Rundmails)
	circularHandler := circulars.NewHandler(routes.services.Circulars, routes.editorUpload, routes.renderer, routes.guard, routes.log, routes.appConfig.Location)
	circularHandler.Register(routes.mux)
	// "Als Rundmail senden" in the news editor, for whoever may edit news
	circularHandler.RegisterNewsRoutes(routes.mux, news.PermEdit)
	gallery.NewHandler(routes.services.Gallery, mediaLibrary, routes.renderer, routes.guard, routes.log).Register(routes.mux)
	team.NewHandler(routes.services.Team, mediaLibrary, routes.renderer, routes.guard).Register(routes.mux)
	sponsors.NewHandler(routes.services.Sponsors, mediaLibrary, routes.renderer, routes.guard, routes.log).Register(routes.mux)
	// Home page: running and upcoming events plus news feed
	home.NewHandler(routes.services.Events.LoadUpcomingCards, routes.services.News, routes.renderer).Register(routes.mux)
}

// ---------- Events ----------

// registerEvents registers everything around an event: locations, team planning, seats, the event itself
// with check-in, payments and tournaments, the personal page and the support.
func (routes *areaRoutes) registerEvents() {
	location := routes.appConfig.Location
	locations.NewHandler(routes.services.Locations, routes.renderer, routes.guard).Register(routes.mux)
	// Team planning (attendance, shifts) hangs on the event: routes are registered by
	// teamplan itself, events includes via the handler the card in the admin and the
	// team area on the event page
	teamplanHandler := teamplan.NewHandler(routes.services.Teamplan, routes.renderer, routes.guard, location)
	teamplanHandler.Register(routes.mux)
	// Seat reservation: routes registered by seats, events includes the seat map on the event page
	seatHandler := seats.NewHandler(routes.services.Seats, routes.renderer, routes.guard, location)
	seatHandler.Register(routes.mux)
	events.NewHandler(routes.services.Events, teamplanHandler, routes.services.Payments, seatHandler, routes.renderer, routes.guard,
		location).Register(routes.mux)
	// Verwaltung → Check-in, the desk at the entrance
	otherManagementPermissions := slices.DeleteFunc(managementPermissions(),
		func(permission auth.Permission) bool { return permission == events.PermCheckIn })
	events.NewCheckInHandler(routes.services.Events, routes.renderer, routes.guard, location, otherManagementPermissions).Register(routes.mux)
	// Entry fees with PayPal: "Mit PayPal bezahlen" on the event card, return and cancel page,
	// and the list of the payments of an event (Verwaltung → Events, permission events.manage)
	payments.NewHandler(routes.services.Payments, routes.renderer, routes.guard, routes.log).Register(routes.mux, events.PermManage)
	tournaments.NewHandler(routes.services.Tournaments, routes.editorUpload, routes.renderer, routes.guard, location).Register(routes.mux)
	// "Meine LAN": the personal page of a participant, assembled from events, seats, tournaments,
	// team planning and support
	dashboard.NewHandler(routes.services.Dashboard, routes.renderer, routes.guard).Register(routes.mux)
	// Support tickets of the members (/support) and the orga (Verwaltung → Support)
	support.NewHandler(routes.services.Support, routes.renderer, routes.guard).Register(routes.mux)
}

// ---------- Connections ----------

// registerConnections registers the settings of the connections to other systems (Keycloak, Discord, mail
// server, Web-Push, PayPal), the buttons that synchronise with them and their message queues.
func (routes *areaRoutes) registerConnections() {
	keycloak.NewHandler(routes.services.Keycloak, routes.renderer, routes.guard).Register(routes.mux)
	credentials.NewTransferHandler(routes.services.Credentials, routes.renderer, routes.guard, routes.log).Register(routes.mux)
	keycloaksync.NewHandler(routes.services.KeycloakSync, routes.renderer, routes.guard).Register(routes.mux)
	discord.NewHandler(routes.services.Discord, routes.renderer, routes.guard, routes.log).Register(routes.mux)
	// The icon and banner of the Discord server card (public, only while the card is shown)
	discord.NewServerCardHandler(routes.services.Discord).Register(routes.mux)
	// Linking under Mein Konto and unlinking in the user management
	discord.NewLinkHandler(routes.services.Discord, routes.renderer, routes.guard, routes.appConfig.UseSecureCookies).Register(routes.mux)
	discordsync.NewHandler(routes.services.DiscordSync, routes.renderer, routes.guard).Register(routes.mux)
	// Admin → E-Mail: mail server settings and test mail
	mail.NewHandler(routes.services.Mail, routes.renderer, routes.guard, routes.log).Register(routes.mux)
	// Admin → Web-Push: switch, contact, keys and test message
	webpush.NewHandler(routes.services.Push, routes.renderer, routes.guard, routes.log).Register(routes.mux)
	// Admin → PayPal: connection settings and connection test
	paypal.NewHandler(routes.services.PayPal, routes.services.Site.PublicURL, routes.renderer, routes.guard, routes.log).Register(routes.mux)
	// "Nachrichten" under Admin → Discord, E-Mail and Web-Push: the rows of each channel in the notification queue
	notifications.NewDiscordMessagesHandler(routes.services.Notifications, routes.services.Discord, routes.renderer, routes.guard).Register(routes.mux)
	notifications.NewEmailMessagesHandler(routes.services.Notifications, routes.services.Mail, routes.renderer, routes.guard).Register(routes.mux)
	notifications.NewPushMessagesHandler(routes.services.Notifications, routes.services.Push, routes.renderer, routes.guard).Register(routes.mux)
}

// ---------- Appearance ----------

// registerAppearance registers Admin → Darstellung, the files of the theme and those of the installable app.
func (routes *areaRoutes) registerAppearance() {
	// The card "Theme-Ordner" and the files of the folder come from package theme
	themeHandler := theme.NewHandler(routes.services.Theme, routes.renderer, routes.services.Mail, routes.guard)
	themeHandler.Register(routes.mux)
	site.NewHandler(routes.services.Site, routes.services.Media, themeHandler.LoadFolderSection, routes.renderer, routes.guard, routes.log).Register(routes.mux)
	// The installable app: manifest, icons, service worker (/sw.js) and the offline page
	webapp.NewHandler(routes.services.Site, routes.services.Media, routes.renderer, routes.log).Register(routes.mux)
}

// ---------- Accounts and administration ----------

// registerAccounts registers login and "Mein Konto" with the links in mails, the user and role administration,
// Admin → Sicherheit and the start route of the management area.
func (routes *areaRoutes) registerAccounts() {
	// Confirmation of e-mail addresses: links in confirmation mails, registration, Mein Konto, Admin → Nutzer
	confirmationHandler := emailconfirm.NewHandler(routes.services.EmailConfirmation, routes.renderer, routes.guard)
	confirmationHandler.Register(routes.mux)
	// "Passwort vergessen?": reset mails and the page behind their link; sets the password
	// through credentials and confirms an unconfirmed address
	passwordResetHandler := passwordreset.NewHandler(routes.services.PasswordReset, routes.renderer)
	passwordResetHandler.Register(routes.mux)
	account.NewHandler(routes.services.Account, routes.sessions, routes.renderer, routes.guard, routes.appConfig.UseSecureCookies).Register(routes.mux)
	// Admin → Sicherheit: the counters that turn visitors away (the packages they belong to do not import security)
	securityService := routes.services.Security
	securityService.RegisterLimiters(routes.services.Account.Limiters()...)
	securityService.RegisterLimiters(confirmationHandler.Limiters()...)
	securityService.RegisterLimiters(passwordResetHandler.Limiters()...)
	securityService.RegisterLimiters(routes.services.Payments.Limiters()...)
	securityService.RegisterLimiters(routes.services.Tournaments.Limiters()...)
	securityService.RegisterLimiters(routes.services.SecondFactor.Limiters()...)
	security.NewHandler(securityService, routes.renderer, routes.guard).Register(routes.mux)
	// Admin → Zwei-Faktor-Anmeldung: which areas ask for a second factor, for whoever looks after the security
	secondfactor.NewHandler(routes.services.RequiredSecondFactor, routes.services.Keycloak, routes.renderer, routes.guard).Register(routes.mux, security.PermManage)
	admin.NewHandler(routes.services.Admin, routes.services.KeycloakSync, routes.services.Overview, routes.renderer, routes.guard).Register(routes.mux)
	// Verwaltung: GET /management forwards to the first page of the area the user may open
	management.NewHandler(routes.guard, managementPages()).Register(routes.mux)
}
