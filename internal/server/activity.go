// The middleware that feeds the counter "Gerade aktiv" of Admin → Übersicht (internal/activity).

package server

import (
	"net/http"
	"strings"

	"respawn/internal/activity"
	"respawn/internal/auth"
	"respawn/internal/clientip"
	"respawn/internal/webapp"
)

// isActivityPath reports whether a request for this path says nothing about a person being on the
// site: static files, files of the theme folder, the files of the installed app, the health check
// of the container and the reports of the browser's Content Security Policy.
func isActivityPath(requestPath string) bool {
	return strings.HasPrefix(requestPath, "/static/") || strings.HasPrefix(requestPath, "/theme/assets/") ||
		webapp.IsAssetPath(requestPath) || requestPath == "/healthz" || requestPath == "/csp-report"
}

// countActivity notes every visit in the tracker: a logged-in account by its ID – when somebody has
// taken over an account, by the ID of the real person –, everybody else as a guest (hash of client
// address and User-Agent). Only requests that were answered without an error (status below 400) count, so that
// a scanner that asks for hundreds of addresses that do not exist is not a crowd of visitors. It sits
// inside the session middleware, which has put the account into the request context. A nil tracker
// turns it off.
func countActivity(tracker *activity.Tracker, next http.Handler) http.Handler {
	if tracker == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isActivityPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(recorder, r)
		if recorder.status >= http.StatusBadRequest {
			return
		}
		recordVisit(tracker, auth.CurrentUserFrom(r.Context()), r)
	})
}

// recordVisit notes one visit: the account of currentUser, or – without one – a guest. During an
// impersonation the real person counts, not the account they have taken over.
func recordVisit(tracker *activity.Tracker, currentUser *auth.CurrentUser, r *http.Request) {
	switch {
	case currentUser == nil:
		tracker.RecordGuest(clientip.From(r), r.UserAgent())
	case currentUser.IsImpersonating():
		tracker.RecordMember(currentUser.Impersonator.ID)
	default:
		tracker.RecordMember(currentUser.ID)
	}
}
