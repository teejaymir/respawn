// Unit tests for the redirects from old addresses (legacy_redirects.go).

package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestLegacyRedirects checks path and query of the redirects, that every prefix only covers
// whole path segments and that other methods are not redirected.
func TestLegacyRedirects(t *testing.T) {
	mux := http.NewServeMux()
	registerLegacyRedirects(mux)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNotFound) })

	testCases := []struct {
		method, path string
		wantStatus   int
		wantLocation string
	}{
		{http.MethodGet, "/admin/news", http.StatusMovedPermanently, "/management/news"},
		{http.MethodGet, "/admin/news/5/versions/2?x=1", http.StatusMovedPermanently, "/management/news/5/versions/2?x=1"},
		{http.MethodGet, "/admin/events", http.StatusMovedPermanently, "/management/events"},
		{http.MethodGet, "/admin/events/7?x=1&tab=a%20b", http.StatusMovedPermanently, "/management/events/7?x=1&tab=a%20b"},
		{http.MethodGet, "/admin/discord/messages?page=2", http.StatusMovedPermanently, "/admin/settings/discord/messages?page=2"},
		{http.MethodGet, "/admin/events/7/tournaments/3/matches/9", http.StatusMovedPermanently, "/management/events/7/tournaments/3/matches/9"},
		{http.MethodGet, "/admin/support/12", http.StatusMovedPermanently, "/management/support/12"},
		{http.MethodGet, "/admin/support-categories", http.StatusMovedPermanently, "/management/support-categories"},
		{http.MethodGet, "/admin/sponsor-levels", http.StatusMovedPermanently, "/management/sponsor-levels"},
		{http.MethodGet, "/admin/sponsors/4/edit", http.StatusMovedPermanently, "/management/sponsors/4/edit"},
		{http.MethodGet, "/admin/tournament-templates/2", http.StatusMovedPermanently, "/management/tournament-templates/2"},
		{http.MethodGet, "/admin/locations/1/seating-plans/5", http.StatusMovedPermanently, "/management/locations/1/seating-plans/5"},
		// Only whole segments: no row for these
		{http.MethodGet, "/admin/eventsx", http.StatusNotFound, ""},
		{http.MethodGet, "/admin/supporting", http.StatusNotFound, ""},
		// Only GET is redirected
		{http.MethodPost, "/admin/news", http.StatusNotFound, ""},
		{http.MethodDelete, "/admin/news/5", http.StatusNotFound, ""},
		{http.MethodPost, "/admin/events/7", http.StatusNotFound, ""},
	}
	for _, testCase := range testCases {
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(testCase.method, testCase.path, nil))
		if recorder.Code != testCase.wantStatus {
			t.Errorf("%s %s: status = %d, want %d", testCase.method, testCase.path, recorder.Code, testCase.wantStatus)
		}
		if location := recorder.Header().Get("Location"); location != testCase.wantLocation {
			t.Errorf("%s %s: Location = %q, want %q", testCase.method, testCase.path, location, testCase.wantLocation)
		}
	}
}
