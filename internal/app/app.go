// Package app wires up Respawn: connect to the database, apply migrations, check the media
// directory, create sample data, build the services (services.go), parse the templates and build the
// HTTP handler from them. The tasks of the background (tickers, gateway) are methods of App.
//
// It is used by cmd/server (real server with signal handling, ticker and
// shutdown) and by the integration tests under test/e2e, which start the handler with
// httptest.NewServer – so both run through exactly the same wiring.
package app

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/activity"
	"respawn/internal/config"
	"respawn/internal/database"
	"respawn/internal/discordsync"
	"respawn/internal/mail"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/internal/sampledata"
	"respawn/internal/secrets"
	"respawn/internal/server"
	"respawn/web"
)

// App is the fully wired application: handler with all routes and the
// connection pool to the database (e.g. for the highscore ticker in main).
type App struct {
	Handler http.Handler
	// RoutePatterns are the patterns of all routes behind Handler, e.g. "GET /news/{id}"; the route
	// matrix in test/e2e checks each of them.
	RoutePatterns []string
	DB            *pgxpool.Pool

	// services are the same ones the handlers use; the background tasks below work on them.
	services server.Services
	// themeRoot is the opened theme folder (THEME_DIR); nil = none. Close closes it.
	themeRoot *os.Root
}

// New builds the application from the configuration. If a step fails,
// the database connection opened so far is closed again and the
// error is returned. The caller calls Close after use.
func New(ctx context.Context, appConfig config.Config, log *slog.Logger) (*App, error) {
	// 1. Connect to the database (waits until PostgreSQL is ready)
	db, err := database.Connect(ctx, appConfig.DatabaseURL)
	if err != nil {
		return nil, err
	}
	// 2. Open the theme folder (THEME_DIR). os.Root keeps every access inside it: neither ".."
	//    nor a symlink leads out, so a theme cannot deliver other files of the server.
	var themeRoot *os.Root
	var themeFolder fs.FS
	if appConfig.ThemeDirectory != "" {
		if themeRoot, err = os.OpenRoot(appConfig.ThemeDirectory); err != nil {
			db.Close()
			return nil, fmt.Errorf("opening theme directory (THEME_DIR): %w", err)
		}
		themeFolder = themeRoot.FS()
	}
	// 3. Everything else
	application, err := assemble(ctx, db, appConfig, themeFolder, log)
	if err != nil {
		db.Close()
		if themeRoot != nil {
			themeRoot.Close()
		}
		return nil, err
	}
	application.themeRoot = themeRoot
	return application, nil
}

// Close closes the database connection.
func (application *App) Close() {
	application.DB.Close()
	if application.themeRoot != nil {
		application.themeRoot.Close()
	}
}

// assemble performs all steps after connecting. Factored out so that New can close the
// connection in one place on any error.
//
// themeFolder is the opened theme folder (nil = none). The theme service looks for themes in it;
// the templates of the active one go to the renderer.
func assemble(ctx context.Context, db *pgxpool.Pool, appConfig config.Config, themeFolder fs.FS, log *slog.Logger) (*App, error) {
	mediaFiles, secretBox, err := prepareData(ctx, db, appConfig, log)
	if err != nil {
		return nil, err
	}
	activityWindow := activity.DefaultWindow
	if appConfig.ActivityWindowOverride != nil {
		activityWindow = *appConfig.ActivityWindowOverride
	}
	activityTracker := activity.NewTracker(activityWindow, activity.DefaultMaxEntries)
	services, err := buildServices(ctx, serviceParts{db: db, appConfig: appConfig, log: log, mediaFiles: mediaFiles,
		secretBox: secretBox, themeFolder: themeFolder, activityTracker: activityTracker})
	if err != nil {
		return nil, err
	}
	renderer, err := buildRenderer(appConfig, services, log)
	if err != nil {
		return nil, err
	}
	// As long as nobody has done the initial setup: the code for it, in the log. An error ends the start, because without the
	// code nobody could do the setup, and nothing would say why
	if err := services.Account.AnnounceSetup(ctx); err != nil {
		return nil, fmt.Errorf("checking for the initial setup: %w", err)
	}
	if !appConfig.IsDevelopment() {
		checkKnownCredentials(ctx, services.Security, services.Keycloak, db)
		checkSharedAddress(services.Security, appConfig.TrustedProxies, log)
	}
	handler, routePatterns := server.New(server.Dependencies{
		Log: log, DB: db, Config: appConfig, Renderer: renderer, ActivityTracker: activityTracker, Services: services,
	})
	return &App{Handler: handler, RoutePatterns: routePatterns, DB: db, services: services}, nil
}

// prepareData brings the database and the media directory into the state the services expect:
// migrations, directory, sample data. It returns the directory and the box that encrypts secrets.
func prepareData(ctx context.Context, db *pgxpool.Pool, appConfig config.Config, log *slog.Logger) (*media.Files, *secrets.Box, error) {
	if err := database.Migrate(ctx, db, log); err != nil {
		return nil, nil, err
	}
	// Created if needed, must be writable
	mediaFiles, err := media.NewFiles(appConfig.MediaDirectory)
	if err != nil {
		return nil, nil, err
	}
	secretBox, err := secrets.New(appConfig.SecretKey)
	if err != nil {
		return nil, nil, fmt.Errorf("APP_SECRET_KEY: %w", err)
	}

	// Dev system: on first start create test accounts and a sample event. Only together with
	// APP_ENV=development – production systems never get accounts with a known password.
	if appConfig.ShouldCreateSampleData {
		if !appConfig.IsDevelopment() {
			log.Warn("APP_SAMPLE_DATA ignored – sample data only with APP_ENV=development")
		} else if err := sampledata.Create(ctx, db, appConfig.DatabaseURL, appConfig.Location,
			sampledata.KeycloakSample{IssuerURL: appConfig.SampleKeycloakIssuerURL, InternalURL: appConfig.SampleKeycloakInternalURL, SecretBox: secretBox}, mediaFiles, log); err != nil {
			return nil, nil, err
		}
	}
	return mediaFiles, secretBox, nil
}

// buildRenderer parses messages and templates – errors in them show up already at startup – and
// connects the layout with the services it reads on every page. The templates of the tests,
// otherwise those of the active theme, also go to the mail service.
func buildRenderer(appConfig config.Config, services server.Services, log *slog.Logger) (*web.Renderer, error) {
	if err := messages.Check(); err != nil {
		return nil, fmt.Errorf("parsing messages: %w", err)
	}
	if err := mail.CheckTemplates(); err != nil {
		return nil, fmt.Errorf("parsing mail templates: %w", err)
	}
	// Templates of the theme: those of the tests, otherwise templates/ of the active theme
	templateOverrides := appConfig.TemplateOverrides
	if templateOverrides == nil {
		templateOverrides = services.Theme.ActiveTemplates()
	}
	siteSettings := services.Site
	renderer, err := web.NewRenderer(log, web.Options{
		Location:           appConfig.Location,
		IsRegistrationOpen: appConfig.IsRegistrationOpen,
		UseSecureCookies:   appConfig.UseSecureCookies,
		Banner: func() web.Banner {
			banner := siteSettings.Banner()
			return web.Banner{URL: banner.URL(), AltText: banner.AltText}
		},
		SiteTitle:     siteSettings.SiteTitle,
		Formats:       siteSettings.Formats,
		FaviconURL:    func() string { return siteSettings.Favicon().URL() },
		FaviconPNGURL: func() string { return siteSettings.Favicon().PNGURL() },
		ArticleLinks:  services.Articles.Links,
		SourceLink: func() web.Link {
			link := siteSettings.SourceLink()
			return web.Link{Title: link.Label, URL: link.URL}
		},
		Sponsors:    services.Sponsors.PublicSponsors,
		DiscordCard: services.Discord.ServerCard,
		Menus:       server.Menus(),
		Theme:       services.Theme.PageTheme,
		// Overrides and the data dump: only for the integration tests and the development system
		TemplateOverrides: templateOverrides,
		IsDataDumpEnabled: appConfig.IsDevelopment(),
	})
	if err != nil {
		return nil, err
	}
	// The mail layout of the same theme (templates/mail/); errors only keep it out
	services.Mail.SetTemplateOverrides(templateOverrides)
	return renderer, nil
}

// ---------- Highscore end ----------

// FinishExpiredHighscoreTournaments ends once all highscore tournaments whose
// end time has been reached and logs the result: the errors of the tournaments
// that failed (except during shutdown, when ctx has already ended) and, for at
// least one ended tournament, the count – both, since the others go on after an error. The ticker in cmd/server calls this every minute; the
// integration tests call it directly instead of waiting for the ticker.
func (application *App) FinishExpiredHighscoreTournaments(ctx context.Context, log *slog.Logger) {
	finishedCount, err := application.services.Tournaments.FinishExpiredHighscoreTournaments(ctx)
	if err != nil && ctx.Err() == nil {
		log.Error("ending highscore tournaments failed", "error", err)
	}
	if finishedCount > 0 {
		log.Info("highscore tournaments ended", "count", finishedCount)
	}
}

// ---------- Keycloak accounts ----------

// SynchronizeKeycloakAccounts runs the full synchronisation of groups, memberships, account
// status and names with Keycloak and logs a failure as a warning (Keycloak being down is no
// error of Respawn; nothing is logged during shutdown, when ctx has ended). The counts are
// logged by the service itself when something changed. The ticker in cmd/server calls it every few minutes; the
// integration tests call it directly.
func (application *App) SynchronizeKeycloakAccounts(ctx context.Context, log *slog.Logger) {
	synchronizeIfUsable(ctx, application.services.KeycloakSync.IsConnectionUsable, application.services.KeycloakSync.Synchronize,
		log, "keycloak account synchronisation failed")
}

// ---------- Discord members ----------

// SynchronizeDiscordMembers runs the full synchronisation of Discord roles and nicknames and
// logs a failure as a warning (Discord being down is no error of Respawn; nothing is logged
// during shutdown). Silent without an enabled connection. The ticker in cmd/server calls it
// every 10 minutes; the integration tests call it directly.
func (application *App) SynchronizeDiscordMembers(ctx context.Context, log *slog.Logger) {
	synchronizeIfUsable(ctx, application.services.DiscordSync.IsConnectionUsable, application.services.DiscordSync.Synchronize,
		log, "discord member synchronisation failed")
}

// RefreshDiscordServerCard reads the Discord server card anew (server profile, invite, icon and
// banner) so that the sidebar of the public pages shows current counts. Failures are logged by the
// service itself; nothing happens while the card is off. The ticker in cmd/server calls it every
// 10 minutes and whenever DiscordServerCardWakeups signals, the integration tests directly.
func (application *App) RefreshDiscordServerCard(ctx context.Context) {
	application.services.Discord.RefreshServerCard(ctx)
}

// DiscordServerCardWakeups signals that Admin → Discord was saved: cmd/server then runs
// RefreshDiscordServerCard at once instead of waiting for the next tick. Reading it is optional.
func (application *App) DiscordServerCardWakeups() <-chan struct{} {
	return application.services.Discord.ServerCardWakeups()
}

// RunDiscordGateway keeps the bot's gateway connection while the Discord connection is
// enabled and passes the events (members joining, changing, leaving) to the synchronisation of
// roles and nicknames; a save under Admin → Discord restarts or stops it. Blocks until ctx
// ends (shutdown: the bot goes offline). cmd/server runs it as a goroutine; the integration
// tests start it themselves.
func (application *App) RunDiscordGateway(ctx context.Context, log *slog.Logger) {
	application.services.Discord.RunGateway(ctx, discordsync.NewGatewayHandler(application.services.DiscordSync))
	log.Info("discord gateway runner stopped")
}

// ---------- Notifications ----------

// RunNotificationTasks runs one round of the notification core: look for tournament starts
// and next matches, queue their messages per channel, send the whole queue (what other
// areas queued included), delete old rows. Silent while no channel is switched on; one info line when
// something was queued, sent or dropped; failures as a warning (a channel or the database
// being down is not fatal – the next round carries on). Before that it deletes old tokens and
// sends of the e-mail confirmation and of the password reset and deletes accounts that never
// confirmed their address within seven days (also while no channel is on).
// The ticker in cmd/server calls it every minute and whenever NotificationTaskWakeups
// signals, the integration tests directly.
func (application *App) RunNotificationTasks(ctx context.Context, log *slog.Logger) {
	if err := application.services.EmailConfirmation.DeleteOldRows(ctx); err != nil && ctx.Err() == nil {
		log.Warn("deleting old e-mail confirmations failed", "error", err)
	}
	if err := application.services.PasswordReset.DeleteOldRows(ctx); err != nil && ctx.Err() == nil {
		log.Warn("deleting old password resets failed", "error", err)
	}
	deletedUserIDs, err := application.services.UserDeletion.DeleteExpiredUnconfirmedAccounts(ctx)
	if err != nil && ctx.Err() == nil {
		log.Warn("deleting unconfirmed accounts failed", "error", err)
	}
	if len(deletedUserIDs) > 0 {
		log.Info("unconfirmed accounts deleted", "user_ids", deletedUserIDs)
	}
	report, err := application.services.Notifications.RunOnce(ctx)
	if err != nil {
		if ctx.Err() == nil {
			log.Warn("notifications failed", "error", err)
		}
		return
	}
	if report.HasActivity() {
		log.Info("notifications", "baseline", report.IsBaselineApplied, "queued", report.Queued,
			"sent", report.Sent, "retried", report.Retried, "dropped", report.DroppedCount(),
			"dropped_by_reason", report.DroppedByReason, "waiting", report.Waiting, "rate_limited", report.IsRateLimited,
			"unavailable_channels", report.UnavailableChannels)
	}
}

// NotificationTaskWakeups signals that messages were queued (tickets, events, news, circulars): cmd/server then runs
// RunNotificationTasks at once instead of waiting for the next minute. Reading it is optional.
func (application *App) NotificationTaskWakeups() <-chan struct{} {
	return application.services.Notifications.Wakeups()
}

// ---------- Payments ----------

// RunPaymentTasks runs one round of the ticker for open payments of entry fees: completes
// approved orders whose payer never came back, takes over captures PayPal decided later, gives up
// stale payments and looks for late captures of payments that were not captured
// (payments.Service.RunOpenPaymentChecks). Silent while PayPal is not
// ready; one info line when something was completed or given up; failures as a warning (PayPal
// being down is no error of Respawn – the next round carries on). The ticker in cmd/server calls
// it every minute, the integration tests directly.
func (application *App) RunPaymentTasks(ctx context.Context, log *slog.Logger) {
	report, err := application.services.Payments.RunOpenPaymentChecks(ctx)
	if err != nil && ctx.Err() == nil {
		log.Warn("checking open payments failed", "error", err)
	}
	if report.HasActivity() {
		log.Info("open payments checked", "checked", report.Checked, "completed", report.Completed,
			"expired", report.Expired)
	}
}

// ---------- Security incidents ----------

// RunSecurityTasks stores how many security incidents were suppressed and deletes the ones that
// are too old (90 days) or too many; a failure is logged as a warning, the next round repeats it.
// The ticker in cmd/server calls it every minute, the integration tests directly.
func (application *App) RunSecurityTasks(ctx context.Context, log *slog.Logger) {
	if err := application.services.Security.RunTasks(ctx); err != nil && ctx.Err() == nil {
		log.Warn("cleaning up security incidents failed", "error", err)
	}
}
