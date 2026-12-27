// The middleware around the routes: the order of the whole chain (applyMiddleware, accountMiddleware), the request
// log, the panic recovery and "no-store" for logged-in users. Security headers and body limits are in security.go,
// the counter "Gerade aktiv" is in activity.go and the gate of the restricted events in event_access.go.

package server

import (
	"log/slog"
	"net/http"
	"net/netip"
	"runtime/debug"
	"strings"
	"time"

	"respawn/internal/account"
	"respawn/internal/activity"
	"respawn/internal/auth"
	"respawn/internal/clientip"
	"respawn/internal/messages"
	"respawn/internal/webapp"
	"respawn/web"
)

// ---------- Order of the chain ----------

// applyMiddleware wraps the routes in the middleware chain. From outside to inside:
//
//	securityHeaders → CrossOriginProtection → clientip → limitRequestBody → logRequests → recoverPanics → Sessions → forbidStoring → countActivity → RequireCompleteProfile → gate of restricted events → routes
//
// The headers come first, so that even the 403 of the CSRF check and panics carry
// them; the CSRF check follows, so that foreign requests do not even reach the app;
// clientip determines the visitor's address (also behind a trusted proxy) before the
// request log needs it; recoverPanics sits inside logRequests, so a request that panicked
// still gets its line (status 500) in the request log – a panic in the few outer middlewares
// is caught by net/http itself.
//
// wrapWithAccount is the inner part from the sessions to the complete-profile check (accountMiddleware); it is a
// parameter so that the unit tests can check the order of the rest without a database. routes
// already has the gate of the restricted events in front (New).
func applyMiddleware(log *slog.Logger, routes http.Handler, wrapWithAccount func(http.Handler) http.Handler,
	trustedProxies []netip.Prefix) http.Handler {
	handler := wrapWithAccount(routes)
	handler = recoverPanics(log, handler)
	handler = logRequests(log, handler)
	handler = limitRequestBody(handler)
	handler = clientip.Middleware(trustedProxies)(handler)
	// CSRF protection: rejects unsafe requests from foreign origins
	// (Sec-Fetch-Site/Origin headers, see Go 1.25 net/http). Browsers send CSP
	// reports without a usable Origin, so that route is excluded; it only accepts
	// POST and does nothing but write a log line and a security incident (bounded per hour).
	crossOriginProtection := http.NewCrossOriginProtection()
	crossOriginProtection.AddInsecureBypassPattern("/csp-report")
	handler = crossOriginProtection.Handler(handler)
	handler = securityHeaders(handler)
	return handler
}

// accountMiddleware returns the part of the chain that depends on the account: the session middleware puts the
// logged-in user into the request context; forbidStoring marks every answer to a logged-in user as "no-store";
// countActivity (inside the sessions, so it knows the account) counts the visitors of the last minutes;
// RequireCompleteProfile sends users whose profile is still incomplete (accounts created from a
// Keycloak login) to /account/complete.
func accountMiddleware(sessions *auth.Sessions, tracker *activity.Tracker) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		withSession := sessions.Middleware(forbidStoring(isLoggedIn, countActivity(tracker, account.RequireCompleteProfile(next))))
		// The files of the installed app are the same for everybody and the browser fetches them in
		// the background (the worker file again and again): no session lookup for them, like /static/
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if webapp.IsAssetPath(r.URL.Path) {
				next.ServeHTTP(w, r)
				return
			}
			withSession.ServeHTTP(w, r)
		})
	}
}

// ---------- Request log ----------

// statusRecorder remembers the HTTP status of a response for the request log.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

// WriteHeader stores the status and passes it on to the real ResponseWriter.
func (recorder *statusRecorder) WriteHeader(status int) {
	recorder.status = status
	recorder.ResponseWriter.WriteHeader(status)
}

// Unwrap gives http.ResponseController access to the real ResponseWriter.
func (recorder *statusRecorder) Unwrap() http.ResponseWriter {
	return recorder.ResponseWriter
}

// logRequests writes one log line per request (method, path, status, duration,
// HTMX yes/no). Health checks, static files and the files of the installed app (worker,
// manifest, icons) are left out so that the log stays readable.
func logRequests(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" || strings.HasPrefix(r.URL.Path, "/static/") || webapp.IsAssetPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		startedAt := time.Now()
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(recorder, r)
		log.Info("request",
			"method", r.Method,
			"path", r.URL.Path,
			"client", clientip.From(r),
			"status", recorder.status,
			"duration", time.Since(startedAt).Round(time.Microsecond),
			"htmx", web.IsHTMX(r),
		)
	})
}

// ---------- Panics ----------

// recoverPanics catches panics in handlers and logs them with the stack trace (only in the
// log, never in the browser). If the handler has not written anything yet, it answers with a
// generic 500; if the response has already started, a second status would only append the
// error text to half a page ("superfluous WriteHeader"), so it just logs. It sits inside
// logRequests, so the aborted request still gets its line in the request log (status 500).
// http.ErrAbortHandler is passed on: net/http uses it to abort a response on purpose.
func recoverPanics(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recorder := &responseStartRecorder{ResponseWriter: w}
		defer func() {
			panicValue := recover()
			if panicValue == nil {
				return
			}
			if panicValue == http.ErrAbortHandler {
				panic(panicValue)
			}
			log.Error("panic", "value", panicValue, "method", r.Method, "path", r.URL.Path,
				"client", clientip.From(r), "has_started_response", recorder.hasStarted, "stack", string(debug.Stack()))
			if !recorder.hasStarted {
				http.Error(recorder, messages.Text("common.internal_error"), http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(recorder, r)
	})
}

// responseStartRecorder remembers whether a handler has already sent the status line (by
// WriteHeader or the first Write), so recoverPanics knows whether it may still answer.
type responseStartRecorder struct {
	http.ResponseWriter
	hasStarted bool
}

// WriteHeader marks the response as started and passes the status on.
func (recorder *responseStartRecorder) WriteHeader(status int) {
	recorder.hasStarted = true
	recorder.ResponseWriter.WriteHeader(status)
}

// Write marks the response as started (an implicit 200) and passes the bytes on.
func (recorder *responseStartRecorder) Write(content []byte) (int, error) {
	recorder.hasStarted = true
	return recorder.ResponseWriter.Write(content)
}

// Unwrap gives http.ResponseController access to the real ResponseWriter.
func (recorder *responseStartRecorder) Unwrap() http.ResponseWriter {
	return recorder.ResponseWriter
}

// ---------- Answers to logged-in users ----------

// forbidStoring marks every answer to a logged-in user as "Cache-Control: no-store": pages show personal
// data, and after logging out on a shared device "back" must not bring them up again. Guests get nothing
// new. It sits inside the session middleware, which has put the user into the request context; isLoggedIn
// (isLoggedIn below) is a parameter so that the unit test needs no session in the database.
//
// The header is set before the handler runs, so no route can forget it. A handler whose answer is the
// same for everybody and may be kept (images, theme files, favicon, Discord card) replaces it with its
// own Cache-Control; its 304 answers then carry that one as well.
func forbidStoring(isLoggedIn func(r *http.Request) bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isLoggedIn(r) {
			w.Header().Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// isLoggedIn reports whether the session middleware found a user for the request.
func isLoggedIn(r *http.Request) bool {
	return auth.CurrentUserFrom(r.Context()) != nil
}
