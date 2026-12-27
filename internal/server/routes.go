// The router of the app: the mux that notes every registered pattern, and the few routes that
// belong to no feature package.

package server

import (
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/messages"
	"respawn/internal/security"
	"respawn/web"
)

// routeRecorder is the http.ServeMux of the app plus a list of the patterns registered on it
// (http.ServeMux cannot list them). New returns the list, and the route matrix in test/e2e checks
// that every route turns away whoever must not use it.
type routeRecorder struct {
	*http.ServeMux
	patterns []string
}

// Handle notes the pattern and registers the handler.
func (recorder *routeRecorder) Handle(pattern string, handler http.Handler) {
	recorder.patterns = append(recorder.patterns, pattern)
	recorder.ServeMux.Handle(pattern, handler)
}

// HandleFunc notes the pattern and registers the function. It must not be left to the embedded
// mux: its HandleFunc would bypass the list.
func (recorder *routeRecorder) HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request)) {
	recorder.patterns = append(recorder.patterns, pattern)
	recorder.ServeMux.HandleFunc(pattern, handler)
}

// registerSystemRoutes registers what belongs to no feature package: static files, health check,
// reports of the Content Security Policy and the 404 page. All of them are public.
func registerSystemRoutes(mux web.Router, log *slog.Logger, db *pgxpool.Pool, renderer *web.Renderer,
	recordViolation func(security.CSPViolation)) {
	// Static files (CSS, JS): versioned addresses are cached for a year, others are revalidated
	// (see web.Static); the same in development, where a changed file gets a new version
	mux.Handle("GET /static/", http.StripPrefix("/static/", web.Static()))

	// Health check for monitoring/containers: also checks the database connection
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := db.Ping(r.Context()); err != nil {
			http.Error(w, "db unavailable", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok"))
	})

	// Violation reports of the Content Security Policy (see security.go)
	mux.HandleFunc("POST /csp-report", handleCSPReport(log, recordViolation))

	// Everything that matches no route: own 404 page instead of Go's default text
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		renderer.Error(w, r, http.StatusNotFound, messages.Text("common.page_not_found"))
	})
}
