package web

// Tests for loading the record of a route and for the shared store errors.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"respawn/internal/database"
)

// errTestNotFound is the message of the area in these tests.
var errTestNotFound = &UserError{Status: http.StatusNotFound, Message: "no such record"}

// TestLoadByPathID checks the answers for a found, missing and unreadable record and for invalid IDs,
// which never reach the store.
func TestLoadByPathID(t *testing.T) {
	renderer := newTestRenderer(t, nil, false)
	for _, test := range []struct {
		name       string
		pathID     string
		loadErr    error
		wantFound  bool
		wantLoaded bool
		wantStatus int
		wantBody   string
	}{
		{"found", "7", nil, true, true, http.StatusOK, ""},
		{"missing", "7", fmt.Errorf("news post: %w", database.ErrNotFound), false, true, http.StatusNotFound, "no such record"},
		{"database down", "7", errors.New("connection refused"), false, true, http.StatusInternalServerError, ""},
		{"no number", "abc", nil, false, false, http.StatusNotFound, "no such record"},
		{"negative", "-7", nil, false, false, http.StatusNotFound, "no such record"},
		{"too large", "99999999999999999999", nil, false, false, http.StatusNotFound, "no such record"},
	} {
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		request.SetPathValue("id", test.pathID)
		request.Header.Set("HX-Request", "true") // plain text instead of the error page
		recorder := httptest.NewRecorder()
		isLoaded := false
		record, found := LoadByPathID(renderer, recorder, request, "id", errTestNotFound, func(_ context.Context, id int64) (int64, error) {
			isLoaded = true
			return id, test.loadErr
		})
		if found != test.wantFound || isLoaded != test.wantLoaded || recorder.Code != test.wantStatus {
			t.Errorf("%s: found %v, loaded %v, status %d", test.name, found, isLoaded, recorder.Code)
		}
		if test.wantFound && record != 7 || !test.wantFound && record != 0 {
			t.Errorf("%s: record = %d", test.name, record)
		}
		if !strings.Contains(recorder.Body.String(), test.wantBody) || strings.Contains(recorder.Body.String(), "connection refused") {
			t.Errorf("%s: body %q", test.name, recorder.Body)
		}
	}
}

// TestTranslateStoreError checks the mapping of the shared errors, also when an area wraps them.
func TestTranslateStoreError(t *testing.T) {
	otherError := errors.New("other")
	for _, test := range []struct{ err, want error }{
		{nil, nil},
		{otherError, otherError},
		{database.ErrNotFound, errTestNotFound},
		{fmt.Errorf("news post: %w", database.ErrNotFound), errTestNotFound},
		{fmt.Errorf("news post: %w", database.ErrChanged), ErrFormOutdated},
	} {
		if got := TranslateStoreError(test.err, errTestNotFound); got != test.want {
			t.Errorf("TranslateStoreError(%v) = %v, want %v", test.err, got, test.want)
		}
	}
}
