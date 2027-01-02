// Building the services. Every service of the application is built here, exactly once, and wired with
// the others; internal/server then builds the handlers on top of them.
//
// What an area tells others after a change goes through the hooks of its service (internal/hooks):
// the area only offers the hook, and wireServices adds the receivers. So the area does not have to
// know who is interested.

package app

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/account"
	"respawn/internal/activity"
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
	"respawn/internal/keycloak"
	"respawn/internal/keycloaksync"
	"respawn/internal/locations"
	"respawn/internal/mail"
	"respawn/internal/media"
	"respawn/internal/news"
	"respawn/internal/notifications"
	"respawn/internal/overview"
	"respawn/internal/passwordreset"
	"respawn/internal/payments"
	"respawn/internal/paypal"
	"respawn/internal/ratelimit"
	"respawn/internal/revisions"
	"respawn/internal/seats"
	"respawn/internal/secondfactor"
	"respawn/internal/secrets"
	"respawn/internal/security"
	"respawn/internal/server"
	"respawn/internal/site"
	"respawn/internal/sponsors"
	"respawn/internal/support"
	"respawn/internal/team"
	"respawn/internal/teamplan"
	"respawn/internal/theme"
	"respawn/internal/tournaments"
	"respawn/internal/userdeletion"
	"respawn/internal/webpush"
)

// serviceParts is what the services are built from.
type serviceParts struct {
	db        *pgxpool.Pool
	appConfig config.Config
	log       *slog.Logger

	mediaFiles *media.Files // the checked media directory
	secretBox  *secrets.Box // nil without APP_SECRET_KEY
	// themeFolder is the opened theme folder (nil = none); the theme service looks for themes in it.
	themeFolder fs.FS
	// activityTracker counts the visitors (middleware of internal/server); the overview shows them.
	activityTracker *activity.Tracker
}

// buildServices builds and wires all services. The database is migrated and holds the sample data
// already, because some of them load their settings right away. No other system is contacted, so the
// app starts even when Keycloak, Discord, the mail server or PayPal is down.
//
// The order counts: every step uses what the ones before it put into services, and a field that is
// not set yet would be handed on as nil. wireServices comes last: the receivers would keep the old
// service if a field were replaced afterwards.
func buildServices(ctx context.Context, parts serviceParts) (server.Services, error) {
	var services server.Services
	if err := loadLayoutCaches(ctx, parts, &services); err != nil {
		return server.Services{}, err
	}
	if err := loadConnections(ctx, parts, &services); err != nil {
		return server.Services{}, err
	}
	if err := buildAccountServices(ctx, parts, &services); err != nil {
		return server.Services{}, err
	}
	knownDeviceKey, err := auth.NewStore(parts.db).LoadKnownDeviceKey(ctx)
	if err != nil {
		return server.Services{}, err
	}
	buildAreaServices(parts, knownDeviceKey, &services)
	wireServices(&services, parts.log)
	return services, nil
}

// loadLayoutCaches loads once what the layout needs on every page and then comes from memory: the site
// settings (title, banner, favicon), the active theme, the linked articles (menu "Infos", footer) and
// the sponsors of the sidebar.
func loadLayoutCaches(ctx context.Context, parts serviceParts, services *server.Services) (err error) {
	if services.Site, err = site.Load(ctx, parts.db, parts.log); err != nil {
		return err
	}
	if services.Theme, err = theme.Load(ctx, parts.db, parts.log, parts.themeFolder); err != nil {
		return err
	}
	services.Articles = articles.NewService(parts.db, parts.log)
	if err := services.Articles.ReloadLinks(ctx); err != nil {
		return err
	}
	services.Sponsors = sponsors.NewService(parts.db, parts.log)
	return services.Sponsors.ReloadSidebar(ctx)
}

// loadConnections loads the settings of the connections to other systems; nobody is contacted. Broken
// tables and unreadable secrets (APP_SECRET_KEY changed) show up here, at startup. Addresses other than
// the real ones come from the configuration of the integration tests, which run fakes.
func loadConnections(ctx context.Context, parts serviceParts, services *server.Services) (err error) {
	accounts := auth.NewStore(parts.db)
	if services.Keycloak, err = keycloak.Load(ctx, parts.db, accounts, parts.secretBox, parts.log); err != nil {
		return err
	}
	// Respawn's public address (OAuth redirect, links) comes from the site settings
	if services.Discord, err = discord.Load(ctx, parts.db, accounts, parts.secretBox, parts.appConfig.DiscordBaseURL,
		services.Site.PublicURL, parts.log); err != nil {
		return err
	}
	services.Discord.SetCDNBaseURL(parts.appConfig.DiscordCDNBaseURL)
	// Links in mails and the EHLO name use the public address
	if services.Mail, err = mail.Load(ctx, parts.db, parts.secretBox,
		mail.Site{Title: services.Site.SiteTitle, PublicURL: services.Site.PublicURL}, parts.log); err != nil {
		return err
	}
	pushOptions := webpush.Options{}
	if len(parts.appConfig.WebPushTestHosts) > 0 {
		pushOptions = webpush.Options{AllowedHosts: parts.appConfig.WebPushTestHosts, AreInsecureEndpointsAllowed: true}
	}
	if services.Push, err = webpush.Load(ctx, parts.db, parts.secretBox, pushOptions, parts.log); err != nil {
		return err
	}
	services.PayPal, err = paypal.Load(ctx, parts.db, parts.secretBox, parts.appConfig.PayPalBaseURL, parts.log)
	return err
}

// buildAccountServices builds what changes accounts here and in the connected systems at once, and loads which areas ask for a second factor.
func buildAccountServices(ctx context.Context, parts serviceParts, services *server.Services) (err error) {
	accounts := auth.NewStore(parts.db)
	services.KeycloakSync = keycloaksync.NewService(accounts, services.Keycloak, parts.log)
	services.DiscordSync = discordsync.NewService(accounts, services.Discord, parts.log)
	services.SecondFactor = secondfactor.NewService(accounts, parts.secretBox, services.Mail, services.Site.SiteTitle, parts.log)
	if services.RequiredSecondFactor, err = secondfactor.LoadRequirement(ctx, parts.db, services.SecondFactor, parts.log); err != nil {
		return err
	}
	services.Credentials = credentials.NewService(accounts, services.SecondFactor, services.Keycloak, services.KeycloakSync,
		services.DiscordSync, parts.log)
	services.EmailConfirmation = emailconfirm.NewService(parts.db, accounts, services.Mail, parts.log)
	services.PasswordReset = passwordreset.NewService(parts.db, accounts, services.Credentials, services.EmailConfirmation,
		services.Mail, parts.log)
	services.UserDeletion = userdeletion.NewService(parts.db, accounts, services.KeycloakSync, services.DiscordSync, services.Discord, parts.log)
	services.Admin = admin.NewService(admin.Dependencies{Accounts: accounts, Credentials: services.Credentials,
		KeycloakSync: services.KeycloakSync, DiscordSync: services.DiscordSync, Discord: services.Discord,
		Confirmation: services.EmailConfirmation, SecondFactor: services.SecondFactor, UserDeletion: services.UserDeletion, Log: parts.log})
	return nil
}

// buildAreaServices builds the services of the feature areas. The notification core comes after the
// areas it reports on. The news ask it when a post was announced and the circular mails go out through
// it, so both reach it by a second way: the news when they ask, the circular mails through UseQueue.
// knownDeviceKey is for the login (internal/account).
func buildAreaServices(parts serviceParts, knownDeviceKey []byte, services *server.Services) {
	accounts := auth.NewStore(parts.db)
	services.Media = media.NewLibrary(media.NewStore(parts.db), parts.mediaFiles)
	services.Gallery = gallery.NewService(parts.db)
	services.Team = team.NewService(parts.db)
	services.Revisions = revisions.NewService(parts.db)
	services.Locations = locations.NewService(parts.db)
	services.Seats = seats.NewService(parts.db, parts.log)
	services.Teamplan = teamplan.NewService(parts.db, accounts)
	services.Tournaments = tournaments.NewService(parts.db, parts.log)
	services.Support = support.NewService(parts.db, accounts, parts.log)
	services.Circulars = circulars.NewService(parts.db, accounts, services.Mail, parts.log)
	// Return and cancel address from the public address, PayPal's page shows the site title
	services.Payments = payments.NewService(parts.db, accounts, services.PayPal, services.Site.PublicURL,
		services.Site.SiteTitle, parts.log)
	services.Events = events.NewService(events.Dependencies{DB: parts.db, Accounts: accounts,
		Credentials: services.Credentials, Locations: services.Locations, Seats: services.Seats,
		Teamplan: services.Teamplan, Payments: services.Payments, Tournaments: services.Tournaments,
		TimeZone: parts.appConfig.Location, Log: parts.log})
	services.Dashboard = dashboard.NewService(dashboard.Dependencies{Events: services.Events, Tournaments: services.Tournaments,
		Teamplan: services.Teamplan, Support: services.Support, TimeZone: parts.appConfig.Location})
	// The core does not exist yet, so the function reads it from services when somebody asks
	services.News = news.NewService(parts.db, func(ctx context.Context, postID int64) (*time.Time, error) {
		return services.Notifications.NewsAnnouncedAt(ctx, postID)
	}, parts.log)
	services.Notifications = notifications.NewService(notifications.Dependencies{DB: parts.db,
		Tournaments: services.Tournaments, Support: services.Support, Events: services.Events,
		Payments: services.Payments, Seats: services.Seats, Circulars: services.Circulars, News: services.News,
		Accounts: accounts, PublicURL: services.Site.PublicURL, TimeZone: parts.appConfig.Location, Log: parts.log})
	services.Notifications.UseDiscord(services.Discord)
	services.Notifications.UseEmail(services.Mail)
	services.Notifications.UseWebPush(services.Push)
	services.Circulars.UseQueue(services.Notifications)
	services.Security = security.NewService(parts.db, ratelimit.NewRegistry(), parts.log)
	// "Mein Konto" shows the switches of the notifications, so it comes after them
	services.Account = account.NewService(account.Dependencies{Users: accounts, Credentials: services.Credentials, SecondFactor: services.SecondFactor,
		KeycloakSync: services.KeycloakSync, DiscordSync: services.DiscordSync, Discord: services.Discord,
		Notifications: services.Notifications, Push: services.Push, Confirmation: services.EmailConfirmation,
		Registration: account.RegistrationOptions{IsOpen: parts.appConfig.IsRegistrationOpen,
			MinimumFillTimeOverride: parts.appConfig.RegistrationFillTimeOverride,
			StampKey:                secrets.DeriveKey(parts.appConfig.SecretKey, "registration form stamp")},
		LoginStepKey:   secrets.DeriveKey(parts.appConfig.SecretKey, "login code step"),
		KnownDeviceKey: knownDeviceKey, LoginAnswerStepOverride: parts.appConfig.LoginAnswerStepOverride, Log: parts.log})
	services.Overview = overview.NewService(overview.Dependencies{Log: parts.log, Location: parts.appConfig.Location,
		Security: services.Security, Activity: parts.activityTracker, Notifications: services.Notifications,
		Discord: services.Discord, Push: services.Push, Mail: services.Mail, PayPal: services.PayPal,
		Keycloak: services.Keycloak, Accounts: accounts, Themes: services.Theme})
}

// ---------- Wiring ----------

// wireServices connects the services that must not import each other. Receivers of a hook run after the
// change is saved and log their own failures: another system being down is no error of Respawn.
func wireServices(services *server.Services, log *slog.Logger) {
	// 1. Keycloak and Discord follow changed settings with a full run at once; the tickers repeat it.
	//    Keycloak also runs while switched off: the run is recorded and shown on its admin page.
	services.Keycloak.SettingsChanged.Add(func(ctx context.Context, _ struct{}) error {
		if _, err := services.KeycloakSync.Synchronize(ctx); err != nil {
			log.Warn("keycloak sync after changed settings failed", "error", err)
		}
		return nil
	})
	wireDiscordSync(services.Discord, services.DiscordSync, log)
	// The address is part of a complete Discord setup: a change counts like a save under Admin → Discord
	services.Site.PublicURLChanged.Add(func(ctx context.Context, _ struct{}) error {
		services.Discord.PublicURLChanged(ctx)
		return nil
	})

	// 2. The notification core queues messages about registrations, tickets, payments, seats and teams and announces news
	services.Events.Registered.Add(func(ctx context.Context, registration events.Registration) error {
		services.Notifications.QueueEventRegistration(ctx, registration)
		return nil
	})
	services.Support.TicketChanged.Add(func(ctx context.Context, change support.TicketChange) error {
		services.Notifications.QueueTicketMessages(ctx, change)
		return nil
	})
	services.Payments.PaymentChanged.Add(func(ctx context.Context, change payments.PaymentChange) error {
		services.Notifications.QueueEventPayment(ctx, change)
		return nil
	})
	services.Seats.SeatChanged.Add(func(ctx context.Context, change seats.SeatChange) error {
		services.Notifications.QueueEventSeatChange(ctx, change)
		return nil
	})
	// A captain dissolved the team, removed a member or handed over the captaincy: the others are told
	services.Tournaments.TeamChanged.Add(services.Notifications.QueueTournamentTeamChange)
	services.News.Published.Add(func(context.Context, news.Post) error {
		services.Notifications.RequestRun()
		return nil
	})

	// 3. A new password ends the open links "Passwort vergessen?" and drops a noted new address
	services.Credentials.PasswordChanged.Add(services.PasswordReset.InvalidateLinks)
	services.Credentials.PasswordChanged.Add(func(ctx context.Context, change credentials.PasswordChange) error {
		return services.EmailConfirmation.EndAddressChange(ctx, change.UserID, change.KeycloakSubject)
	})
	// and an address replaced by its owner is told so
	services.Credentials.EmailChanged.Add(func(ctx context.Context, change credentials.EmailChange) error {
		services.EmailConfirmation.NotifyAddressChanged(ctx, change.UserID, change.OldEmail)
		return nil
	})

	// 4. Registrations refused as automated appear under Admin → Sicherheit (security and account do not
	//    import each other)
	services.Account.BotRejected.Add(func(_ context.Context, rejection account.BotRejection) error {
		services.Security.RecordBotRejection(rejection.ClientNetwork, rejection.Email, rejection.Reason)
		return nil
	})

	// 5. No hooks, because the answer counts: switching a channel on first moves the baseline of the
	//    core and fails with it, a confirmed address enables the linked Keycloak account, and a confirmed new address
	//    replaces the old one there and here
	services.Discord.SetNotificationsSwitchedOnListener(services.Notifications.MoveBaseline)
	services.Mail.SetSwitchedOnListener(services.Notifications.MoveBaseline)
	services.Push.SetSwitchedOnListener(services.Notifications.MoveBaseline)
	services.EmailConfirmation.SetConfirmedListener(services.Credentials.ConfirmEmailInKeycloak)
	services.EmailConfirmation.SetAddressChanger(services.Credentials.ReplaceWithConfirmedEmail)
}

// wireDiscordSync adds the synchronisation to the hooks of the Discord service:
//   - link changed: the previous Discord account (relinked or unlinked) loses what Respawn
//     gave it, the current one gets roles and nickname;
//   - mapping changed: Discord roles no Respawn role uses any more are taken from everybody,
//     then a full run gives the new ones;
//   - settings changed: a full run while the connection is enabled (switched on, nickname
//     option changed); switched off nothing happens.
func wireDiscordSync(discordService *discord.Service, discordSync *discordsync.Service, log *slog.Logger) {
	discordService.LinkChanged.Add(func(ctx context.Context, change discord.LinkChange) error {
		if change.PreviousDiscordUserID != "" && change.PreviousDiscordUserID != change.CurrentDiscordUserID {
			discordSync.RemoveMember(ctx, change.PreviousDiscordUserID)
		}
		if change.CurrentDiscordUserID != "" {
			discordSync.SyncUser(ctx, change.UserID)
		}
		return nil
	})
	discordService.RoleMappingChanged.Add(func(ctx context.Context, removedDiscordRoleIDs []string) error {
		discordSync.RemoveDiscordRoles(ctx, removedDiscordRoleIDs)
		synchronizeIfUsable(ctx, discordSync.IsConnectionUsable, discordSync.Synchronize, log,
			"discord sync after a changed role mapping failed")
		return nil
	})
	discordService.SettingsChanged.Add(func(ctx context.Context, _ struct{}) error {
		synchronizeIfUsable(ctx, discordSync.IsConnectionUsable, discordSync.Synchronize, log,
			"discord sync after changed settings failed")
		return nil
	})
}

// synchronizeIfUsable runs one full synchronisation (Keycloak or Discord) while its connection
// is usable and logs a failure as a warning: the other system being down is no error of
// Respawn. Without a usable connection there is nothing to compare, and staying silent keeps
// the log of installations without that connection clean. Nothing is logged once ctx was
// cancelled (shutdown) – the run was cut off, it did not fail; a run that took too long (the time
// limit of a hook) did. The report is not needed here; the services log their counts themselves
// when something changed.
func synchronizeIfUsable[Report any](ctx context.Context, isConnectionUsable func() bool,
	synchronize func(context.Context) (Report, error), log *slog.Logger, failureMessage string) {
	if !isConnectionUsable() {
		return
	}
	if _, err := synchronize(ctx); err != nil && !errors.Is(ctx.Err(), context.Canceled) {
		log.Warn(failureMessage, "error", err)
	}
}
