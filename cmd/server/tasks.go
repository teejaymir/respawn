// The background tasks and their schedule.

package main

import (
	"context"
	"log/slog"
	"time"

	"respawn/internal/app"
)

// syncStartDelay is the pause before the first synchronisation (Keycloak and Discord): a
// Keycloak container that starts together with the app needs a moment before it answers.
const syncStartDelay = time.Minute

// syncInterval is the pause between two full synchronisations (Keycloak and Discord) and between two
// updates of the Discord server card.
const syncInterval = 10 * time.Minute

// startBackgroundTasks starts the eight tasks that run next to the web server and returns them, so that
// app.Serve can stop them. Each run (logging and error handling included) is a method in internal/app; the
// integration tests call the same methods directly.
func startBackgroundTasks(application *app.App, log *slog.Logger) *app.BackgroundTasks {
	tasks := app.NewBackgroundTasks()

	// 1. End highscore tournaments as soon as their end time has been reached: immediately on
	//    start (expired while the server was off) and then every minute. The pages check the
	//    time themselves, the ticker only sets the status and writes the winner into the log.
	tasks.RunPeriodically(0, time.Minute, nil, func(ctx context.Context) {
		application.FinishExpiredHighscoreTournaments(ctx, log)
	})

	// 2. The Keycloak account synchronisation repairs whatever single updates missed (Keycloak
	//    was down, someone changed groups there). It does nothing without a Keycloak connection.
	tasks.RunPeriodically(syncStartDelay, syncInterval, nil, func(ctx context.Context) {
		application.SynchronizeKeycloakAccounts(ctx, log)
	})

	// 3. The Discord synchronisation repairs whatever single updates missed (Discord was down,
	//    someone changed roles there). It does nothing while the connection is switched off.
	tasks.RunPeriodically(syncStartDelay, syncInterval, nil, func(ctx context.Context) {
		application.SynchronizeDiscordMembers(ctx, log)
	})

	// 4. The Discord server card in the sidebar reads the server's name, counts, invite and images:
	//    immediately, every 10 minutes and at once after a save under Admin → Discord (wakeup). It
	//    does nothing while the card is off.
	tasks.RunPeriodically(0, syncInterval, application.DiscordServerCardWakeups(), func(ctx context.Context) {
		application.RefreshDiscordServerCard(ctx)
	})

	// 5. The notification core looks for tournament starts and next matches and sends the queue:
	//    immediately, every minute and at once when messages were queued (wakeup). While no
	//    channel is switched on it only deletes old tokens and accounts that were never confirmed.
	tasks.RunPeriodically(0, time.Minute, application.NotificationTaskWakeups(), func(ctx context.Context) {
		application.RunNotificationTasks(ctx, log)
	})

	// 6. The payment ticker completes approved PayPal orders whose payer never came back and
	//    looks at pending captures and for late captures of payments that were not captured,
	//    immediately and every minute. It does nothing while PayPal is not ready.
	tasks.RunPeriodically(0, time.Minute, nil, func(ctx context.Context) {
		application.RunPaymentTasks(ctx, log)
	})

	// 7. Security incidents: count the suppressed ones and delete what is too old or too many,
	//    immediately and every minute.
	tasks.RunPeriodically(0, time.Minute, nil, func(ctx context.Context) {
		application.RunSecurityTasks(ctx, log)
	})

	// 8. The Discord gateway keeps the bot online while the connection is enabled; on shutdown it
	//    closes the connection itself.
	tasks.Go(func(ctx context.Context) {
		application.RunDiscordGateway(ctx, log)
	})
	return tasks
}
