// Program respawn: starts the web server of Respawn.
//
// Configuration comes exclusively from environment variables (see internal/config
// and README). On start the database migrations are applied automatically.
//
// Eight background tasks run next to the web server; tasks.go starts them and says when each runs:
//   - the highscore ticker ends expired highscore tournaments,
//   - the Keycloak synchronisation repairs groups, memberships, account status and names,
//   - the Discord synchronisation repairs roles and nicknames of the server members,
//   - the Discord server card in the sidebar gets its current counts and images,
//   - the notification core finds what is due (tournament starts, next matches, planned circular
//     mails …) and sends the queue by e-mail, push and Discord; it also deletes old tokens and
//     accounts that were never confirmed,
//   - the payment ticker completes PayPal payments of entry fees whose payer never came back,
//   - the security ticker counts suppressed incidents and deletes old ones,
//   - the Discord gateway is the bot's permanent connection: online status and immediate reactions
//     to members joining, changing and leaving.
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // embed the time zone database (distroless image)

	"respawn/internal/app"
	"respawn/internal/config"
)

// main sets up logging and ends the program with exit code 1 if
// run reports an error.
func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("server stopped", "err", err)
		os.Exit(1)
	}
}

// run builds the application step by step and blocks until the server
// is stopped (Ctrl+C or SIGTERM from Podman) or fails. Then it shuts down cleanly:
// running requests may still finish for up to 10 seconds, the background tasks get
// another 5 seconds, and only then the database pool is closed.
func run(log *slog.Logger) error {
	// 1. Read the configuration from environment variables
	appConfig, err := config.Load()
	if err != nil {
		return err
	}

	// ctx is cancelled on Ctrl+C / SIGTERM → triggers the shutdown
	ctx, stopListening := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopListening()

	// 2. Wire up the application: database, migrations, media directory,
	//    sample data, site settings, article links, templates and routes
	//    (see internal/app – the integration tests use the same wiring)
	application, err := app.New(ctx, appConfig, log)
	if err != nil {
		return err
	}
	defer application.Close()

	// 3. HTTP server with all routes; ReadHeaderTimeout protects against connections
	//    that deliberately send headers extremely slowly (Slowloris)
	httpServer := &http.Server{
		Addr:              appConfig.ListenAddress,
		Handler:           application.Handler,
		ReadHeaderTimeout: 10 * time.Second,
		// Read/Write are generous because one upload request may carry 501 MB and
		// originals of up to 50 MB are served; Idle is short so that parked
		// keep-alive connections do not pile up.
		ReadTimeout:  15 * time.Minute,
		WriteTimeout: 15 * time.Minute,
		IdleTimeout:  2 * time.Minute,
	}

	// 4. Background tasks with their schedule (tasks.go)
	tasks := startBackgroundTasks(application, log)

	// 5. Serve until an error or a stop signal, then shut down in order: running requests
	//    finish, the background tasks stop (a run in progress may complete its writes), and only
	//    then the deferred Close ends the database pool (see app.Serve)
	log.Info("server started", "addr", appConfig.ListenAddress, "env", appConfig.Environment)
	return app.Serve(ctx, httpServer, tasks, log)
}
