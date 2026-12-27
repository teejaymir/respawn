package server

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestForbidStoring checks who gets "no-store": every answer to a logged-in user, whatever its status,
// unless the handler sets its own Cache-Control – that one also stays on a 304. Guests get nothing.
func TestForbidStoring(t *testing.T) {
	const fileCache = "public, max-age=31536000, immutable"
	routes := http.NewServeMux()
	routes.HandleFunc("GET /page", func(w http.ResponseWriter, r *http.Request) {})
	routes.HandleFunc("GET /error", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "broken", http.StatusInternalServerError) })
	routes.HandleFunc("GET /file", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", fileCache)
		w.Header().Set("ETag", `"1"`)
		http.ServeContent(w, r, "file.css", time.Time{}, bytes.NewReader([]byte("body{}")))
	})

	testCases := []struct {
		name, path, entityTag string
		isLoggedIn            bool
		wantStatus            int
		wantCacheControl      string
	}{
		{name: "guest", path: "/page", wantStatus: http.StatusOK},
		{name: "logged in", path: "/page", isLoggedIn: true, wantStatus: http.StatusOK, wantCacheControl: "no-store"},
		{name: "logged in, error", path: "/error", isLoggedIn: true, wantStatus: http.StatusInternalServerError, wantCacheControl: "no-store"},
		{name: "logged in, unknown address", path: "/unknown", isLoggedIn: true, wantStatus: http.StatusNotFound, wantCacheControl: "no-store"},
		{name: "logged in, file", path: "/file", isLoggedIn: true, wantStatus: http.StatusOK, wantCacheControl: fileCache},
		{name: "logged in, unchanged file", path: "/file", entityTag: `"1"`, isLoggedIn: true, wantStatus: http.StatusNotModified, wantCacheControl: fileCache},
		{name: "guest, file", path: "/file", wantStatus: http.StatusOK, wantCacheControl: fileCache},
	}
	for _, testCase := range testCases {
		request := httptest.NewRequest(http.MethodGet, testCase.path, nil)
		if testCase.entityTag != "" {
			request.Header.Set("If-None-Match", testCase.entityTag)
		}
		response := httptest.NewRecorder()
		forbidStoring(func(*http.Request) bool { return testCase.isLoggedIn }, routes).ServeHTTP(response, request)
		if response.Code != testCase.wantStatus || response.Header().Get("Cache-Control") != testCase.wantCacheControl {
			t.Errorf("%s: status %d, Cache-Control %q, want %d and %q", testCase.name, response.Code,
				response.Header().Get("Cache-Control"), testCase.wantStatus, testCase.wantCacheControl)
		}
	}

	// A request without a session belongs to nobody
	if isLoggedIn(httptest.NewRequest(http.MethodGet, "/page", nil)) {
		t.Error("isLoggedIn = true for a request without a session")
	}
}
