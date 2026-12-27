package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"respawn/internal/activity"
	"respawn/internal/auth"
)

// newActivityRequest builds a request from the given address with a browser name.
func newActivityRequest(path, remoteAddress, userAgent string) *http.Request {
	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.RemoteAddr = remoteAddress
	request.Header.Set("User-Agent", userAgent)
	return request
}

// TestCountActivity checks what the middleware counts: pages answered without an error, guests by
// address and browser; not files, the health check, CSP reports or error responses.
func TestCountActivity(t *testing.T) {
	tracker := activity.NewTracker(activity.DefaultWindow, 100)
	answerWith := func(status int) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) })
	}
	serve := func(status int, path, remoteAddress, userAgent string) {
		countActivity(tracker, answerWith(status)).ServeHTTP(httptest.NewRecorder(), newActivityRequest(path, remoteAddress, userAgent))
	}

	serve(http.StatusOK, "/", "203.0.113.5:4000", "Firefox")
	serve(http.StatusOK, "/events", "203.0.113.5:4001", "Firefox")         // same guest (the port does not matter)
	serve(http.StatusSeeOther, "/login", "203.0.113.6:4000", "Firefox")    // a redirect is a visit
	serve(http.StatusNotFound, "/wp-login.php", "203.0.113.7:4000", "Bot") // a scanner
	serve(http.StatusOK, "/static/css/main.css", "203.0.113.8:4000", "Firefox")
	serve(http.StatusOK, "/theme/assets/font.woff2", "203.0.113.8:4000", "Firefox")
	serve(http.StatusOK, "/sw.js", "203.0.113.8:4000", "Firefox")
	serve(http.StatusOK, "/healthz", "203.0.113.8:4000", "kube-probe")
	serve(http.StatusNoContent, "/csp-report", "203.0.113.8:4000", "Firefox")
	if got := tracker.Counts(); got != (activity.Counts{Members: 0, Guests: 2}) {
		t.Errorf("counts = %+v, want the two guests and nothing else", got)
	}
}

// TestCountActivityWithoutTracker: a nil tracker (as in tests that build the server by hand) is
// harmless.
func TestCountActivityWithoutTracker(t *testing.T) {
	called := false
	handler := countActivity(nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	handler.ServeHTTP(httptest.NewRecorder(), newActivityRequest("/", "203.0.113.5:4000", "Firefox"))
	if !called {
		t.Errorf("the next handler was not called")
	}
}

// TestRecordVisit: an account counts by its ID, a taken-over account counts as the real person,
// without an account the visit is a guest.
func TestRecordVisit(t *testing.T) {
	tracker := activity.NewTracker(activity.DefaultWindow, 100)
	request := newActivityRequest("/", "203.0.113.5:4000", "Firefox")
	recordVisit(tracker, auth.NewCurrentUser(auth.User{ID: 10}, nil, ""), request)
	recordVisit(tracker, auth.NewCurrentUser(auth.User{ID: 10}, nil, ""), request)
	recordVisit(tracker, auth.NewCurrentUser(auth.User{ID: 20}, &auth.User{ID: 99}, ""), request) // 99 acts as 20
	recordVisit(tracker, auth.NewCurrentUser(auth.User{ID: 21}, &auth.User{ID: 99}, ""), request) // still 99
	recordVisit(tracker, nil, request)
	if got := tracker.Counts(); got != (activity.Counts{Members: 2, Guests: 1}) {
		t.Errorf("counts = %+v, want accounts 10 and 99 and one guest", got)
	}
}
