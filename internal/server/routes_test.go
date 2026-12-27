package server

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

// TestRouteRecorder checks that both ways of registering a route reach the mux and the list.
func TestRouteRecorder(t *testing.T) {
	recorder := &routeRecorder{ServeMux: http.NewServeMux()}
	answer := func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) }
	recorder.Handle("GET /handled/{id}", http.HandlerFunc(answer))
	recorder.HandleFunc("POST /function", answer)

	if want := []string{"GET /handled/{id}", "POST /function"}; !slices.Equal(recorder.patterns, want) {
		t.Errorf("patterns = %v, want %v", recorder.patterns, want)
	}
	for _, request := range []*http.Request{
		httptest.NewRequest(http.MethodGet, "/handled/1", nil),
		httptest.NewRequest(http.MethodPost, "/function", nil),
	} {
		response := httptest.NewRecorder()
		recorder.ServeHTTP(response, request)
		if response.Code != http.StatusTeapot {
			t.Errorf("%s %s: status = %d, want the registered handler", request.Method, request.URL.Path, response.Code)
		}
	}
}
