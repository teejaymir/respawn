// Where the numbers of the cards come from: one function per card reads its services and hands the
// plain numbers to the builder of cards.go. NewService lists the cards in the order of the page and
// names the permission that goes with each.

package overview

import (
	"context"
	"log/slog"
	"time"

	"respawn/internal/activity"
	"respawn/internal/auth"
	"respawn/internal/buildinfo"
	"respawn/internal/discord"
	"respawn/internal/discord/gateway"
	"respawn/internal/keycloak"
	"respawn/internal/mail"
	"respawn/internal/messages"
	"respawn/internal/notifications"
	"respawn/internal/paypal"
	"respawn/internal/security"
	"respawn/internal/theme"
	"respawn/internal/webpush"
)

// Dependencies are the services the cards read.
type Dependencies struct {
	Log      *slog.Logger
	Location *time.Location // time zone of the dates on the cards

	Security      *security.Service
	Activity      *activity.Tracker
	Notifications *notifications.Service
	Discord       *discord.Service
	Push          *webpush.Service
	Mail          *mail.Service
	PayPal        *paypal.Service
	Keycloak      *keycloak.Service
	Accounts      *auth.Store
	Themes        *theme.Service
}

// NewService creates the service with the cards in this order: security, who is active, the
// connections, the accounts. (The card "System" always follows them, see Service.Cards.)
func NewService(dependencies Dependencies) *Service {
	reader := &reader{dependencies: dependencies}
	return &Service{
		location: dependencies.Location, log: dependencies.Log, now: time.Now,
		readSystem: reader.readSystem,
		sources: []source{
			{permissions: []auth.Permission{security.PermManage}, title: messages.Text("overview.title_security"), load: reader.loadSecurity},
			{title: messages.Text("overview.title_activity"), load: reader.loadActivity},
			{permissions: []auth.Permission{discord.PermManage}, title: messages.Text("overview.title_discord"), load: reader.loadDiscord},
			{permissions: []auth.Permission{webpush.PermManage}, title: messages.Text("overview.title_push"), load: reader.loadPush},
			{permissions: []auth.Permission{mail.PermManage}, title: messages.Text("overview.title_mail"), load: reader.loadMail},
			{permissions: []auth.Permission{paypal.PermManage}, title: messages.Text("overview.title_paypal"), load: reader.loadPayPal},
			{permissions: []auth.Permission{keycloak.PermManage}, title: messages.Text("overview.title_keycloak"), load: reader.loadKeycloak},
			{permissions: []auth.Permission{auth.PermUsersView}, title: messages.Text("overview.title_users"), load: reader.loadUsers},
		},
	}
}

// reader reads the services for the cards.
type reader struct {
	dependencies Dependencies
}

// loadSecurity reads the active blocks, the incidents of the last 24 hours, whether all visitors share an address and, for
// administrators, the published credentials in use.
func (r *reader) loadSecurity(ctx context.Context, viewer *auth.CurrentUser, now time.Time) (Card, error) {
	figures, err := r.dependencies.Security.OverviewFigures(ctx, now)
	if err != nil {
		return Card{}, err
	}
	knownCredentials, err := r.dependencies.Security.KnownCredentials(ctx, viewer)
	if err != nil {
		return Card{}, err
	}
	sharedAddress, err := r.dependencies.Security.SharedAddress(ctx)
	if err != nil {
		return Card{}, err
	}
	return buildSecurityCard(figures, knownCredentials, sharedAddress), nil
}

// loadActivity reads the counts of the tracker.
func (r *reader) loadActivity(_ context.Context, _ *auth.CurrentUser, _ time.Time) (Card, error) {
	var counts activity.Counts
	if r.dependencies.Activity != nil { // nil = no counting (see server.Dependencies.ActivityTracker)
		counts = r.dependencies.Activity.Counts()
	}
	return buildActivityCard(counts, activity.DefaultWindow), nil
}

// loadDiscord reads the settings, the session of the bot, the last run and the queue of the channel.
func (r *reader) loadDiscord(ctx context.Context, _ *auth.CurrentUser, now time.Time) (Card, error) {
	discordService := r.dependencies.Discord
	figures := discordFigures{IsEnabled: discordService.IsEnabled(), IsSecretUnreadable: discordService.IsSecretUnreadable()}
	if !figures.IsEnabled {
		return buildDiscordCard(figures, r.dependencies.Location), nil
	}
	if status, isRunning := discordService.GatewayStatus(); isRunning {
		figures.GatewayState, figures.ConnectedSince = status.State, status.Since
		figures.HasFatalClose = status.State == gateway.StateStopped && status.CloseCode != 0
	}
	if run, hasRun := discordService.LastSyncRun(); hasRun {
		figures.HasLastSync = true
		figures.LastSync = syncSummary{FinishedAt: run.FinishedAt, ProblemCount: len(run.Problems), IsFailed: run.IsFailed}
	}
	counters, err := r.dependencies.Notifications.ChannelCounters(ctx, notifications.ChannelDiscord, now)
	if err != nil {
		return Card{}, err
	}
	figures.Queue = queueFigures{Waiting: counters.Waiting, Dropped: counters.DroppedRecent}
	return buildDiscordCard(figures, r.dependencies.Location), nil
}

// loadPush reads the settings, the number of devices, the last failure and the queue of the channel.
func (r *reader) loadPush(ctx context.Context, _ *auth.CurrentUser, now time.Time) (Card, error) {
	pushService := r.dependencies.Push
	figures := pushFigures{IsEnabled: pushService.IsEnabled(), IsSecretUnreadable: pushService.IsSecretUnreadable()}
	if !figures.IsEnabled {
		return buildPushCard(figures, r.dependencies.Location), nil
	}
	lastError := pushService.LastError()
	figures.HasLastError, figures.LastErrorAt = lastError.IsSet(), lastError.OccurredAt
	var err error
	if figures.DeviceCount, err = pushService.CountDevices(ctx); err != nil {
		return Card{}, err
	}
	counters, err := r.dependencies.Notifications.ChannelCounters(ctx, notifications.ChannelPush, now)
	if err != nil {
		return Card{}, err
	}
	figures.Queue = queueFigures{Waiting: counters.Waiting, Dropped: counters.DroppedRecent}
	return buildPushCard(figures, r.dependencies.Location), nil
}

// loadMail reads the settings, the last failure and the queue of the e-mail channel.
func (r *reader) loadMail(ctx context.Context, _ *auth.CurrentUser, now time.Time) (Card, error) {
	mailService := r.dependencies.Mail
	figures := mailFigures{IsEnabled: mailService.IsEnabled(), IsSecretUnreadable: mailService.IsSecretUnreadable()}
	if !figures.IsEnabled {
		return buildMailCard(figures, r.dependencies.Location), nil
	}
	lastError := mailService.LastError()
	figures.HasLastError, figures.LastErrorAt = lastError.IsSet(), lastError.OccurredAt
	counters, err := r.dependencies.Notifications.ChannelCounters(ctx, notifications.ChannelEmail, now)
	if err != nil {
		return Card{}, err
	}
	figures.Queue = queueFigures{Waiting: counters.Waiting, Dropped: counters.DroppedRecent}
	return buildMailCard(figures, r.dependencies.Location), nil
}

// loadPayPal reads the settings and the last failure.
func (r *reader) loadPayPal(_ context.Context, _ *auth.CurrentUser, _ time.Time) (Card, error) {
	paypalService := r.dependencies.PayPal
	lastError := paypalService.LastError()
	return buildPayPalCard(paypalFigures{IsReady: paypalService.IsReady(), IsSandbox: paypalService.IsSandbox(),
		IsSecretUnreadable: paypalService.IsSecretUnreadable(), HasLastError: lastError.IsSet(), LastErrorAt: lastError.OccurredAt},
		r.dependencies.Location), nil
}

// loadKeycloak reads the settings and the last run.
func (r *reader) loadKeycloak(_ context.Context, _ *auth.CurrentUser, _ time.Time) (Card, error) {
	keycloakService := r.dependencies.Keycloak
	figures := keycloakFigures{IsEnabled: keycloakService.IsEnabled(), IsSecretUnreadable: keycloakService.IsSecretUnreadable(),
		IsAccountSyncOn: keycloakService.IsAccountSyncEnabled()}
	if run, hasRun := keycloakService.LastSyncRun(); hasRun {
		figures.HasLastSync = true
		figures.LastSync = syncSummary{FinishedAt: run.FinishedAt, ProblemCount: len(run.Problems), IsFailed: run.IsFailed}
	}
	return buildKeycloakCard(figures, r.dependencies.Location), nil
}

// loadUsers counts the accounts.
func (r *reader) loadUsers(ctx context.Context, _ *auth.CurrentUser, now time.Time) (Card, error) {
	figures, err := r.dependencies.Accounts.CountAccountFigures(ctx, now)
	if err != nil {
		return Card{}, err
	}
	return buildUsersCard(figures.CreatedRecently, figures.UnconfirmedEmail, figures.Deactivated), nil
}

// readSystem reads version, start and the chosen theme.
func (r *reader) readSystem() systemFigures {
	folder := r.dependencies.Themes.FolderStatus()
	return systemFigures{Version: buildinfo.Version(), StartedAt: buildinfo.StartedAt(),
		ThemeName: folder.ActiveTheme, IsThemeMissing: folder.IsActiveMissing}
}
