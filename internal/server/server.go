// Package server wires up routes and middleware: here all feature packages
// are registered and supplemented with sessions, logging, panic recovery and
// CSRF protection.
//
// Files: server.go puts the handler together, areas.go registers the routes of the feature packages by
// topic, routes.go those that belong to none, legacy_redirects.go the old addresses, menus.go defines the
// menus, middleware.go holds the middleware and its order, security.go headers and limits, activity.go
// the counter of the visitors, event_access.go the gate of the restricted events, services.go the services
// internal/app hands over.
package server

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/account"
	"respawn/internal/activity"
	"respawn/internal/auth"
	"respawn/internal/config"
	"respawn/internal/eventaccess"
	"respawn/internal/messages"
	"respawn/internal/secondfactor"
	"respawn/web"
)

// Dependencies are the long-lived parts internal/app builds before the routes. New only builds what
// belongs to the routes on top of them: handlers, sessions and middleware.
type Dependencies struct {
	Log      *slog.Logger
	DB       *pgxpool.Pool
	Config   config.Config
	Renderer *web.Renderer
	// ActivityTracker counts the accounts and guests seen in the last minutes (middleware in
	// activity.go, shown in Admin → Übersicht); nil = no counting.
	ActivityTracker *activity.Tracker
	// Services are built and wired in internal/app, so that each exists once (services.go).
	Services Services
}

// New creates the complete HTTP handler: all routes of the feature packages (areas.go) plus
// middleware (middleware.go, the order is described at applyMiddleware).
//
// routePatterns are the patterns of all registered routes ("GET /news/{id}"), for the tests that
// check every route.
func New(dependencies Dependencies) (handler http.Handler, routePatterns []string) {
	log := dependencies.Log
	db := dependencies.DB
	appConfig := dependencies.Config
	renderer := dependencies.Renderer
	services := dependencies.Services

	// 1. Routes: the feature packages by topic, then what belongs to none of them
	mux := &routeRecorder{ServeMux: http.NewServeMux()}
	sessions := auth.NewSessions(auth.NewStore(db), appConfig.UseSecureCookies, log)
	newAreaRoutes(mux, dependencies, sessions).registerAll()
	// Old addresses of moved areas (/admin/events → /management/events …), GET only
	registerLegacyRedirects(mux)
	// Static files, health check, CSP reports and the 404 page
	registerSystemRoutes(mux, log, db, renderer, services.Security.RecordCSPViolation)

	// 2. Restricted events: no address below /events/{id} reaches its route for somebody who must
	//    not know of the event (see event_access.go)
	routes := gateEventRoutes(func(ctx context.Context, eventID int64, viewer eventaccess.Viewer) (bool, error) {
		return eventaccess.IsVisible(ctx, db, eventID, viewer)
	}, services.Payments.CanOrderPayerSeeEvent, renderer.Fail, mux)

	// 3. Middleware around everything
	handler = applyMiddleware(log, routes, accountMiddleware(sessions, dependencies.ActivityTracker), appConfig.TrustedProxies)
	return handler, mux.patterns
}

// newGuard builds the guard that protects the routes by permission and the two areas by a second factor, if requirement asks for one. Without
// a permission the answer is an error page, without a second factor the way to set one up.
func newGuard(renderer *web.Renderer, requirement *secondfactor.Requirement) auth.Guard {
	return auth.Guard{
		IsSecondFactorRequired: requirement.IsRequired,
		SecondFactorMissing:    account.AskForSecondFactor,
		Forbidden: func(w http.ResponseWriter, r *http.Request) {
			renderer.Error(w, r, http.StatusForbidden, messages.Text("server.forbidden"))
		},
		AdministratorsOnly: func(w http.ResponseWriter, r *http.Request) {
			renderer.Error(w, r, http.StatusForbidden, messages.Text("common.administrators_only"))
		},
	}
}
