// Tests for the gate of the restricted events: which addresses it checks and what it lets
// through. Who may see an event is faked here (the rule is covered by the integration tests).

package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"respawn/internal/eventaccess"
	"respawn/web"
)

// TestGateEventRoutes runs requests through the gate. Event 5 is hidden from the viewer, event 6
// is not, event 7 cannot be looked up. The payer of the order "own" sees event 5, the payer of any
// other order does not, and "broken" cannot be looked up. Whose order it is and what this person sees
// decides payments (integration tests).
func TestGateEventRoutes(t *testing.T) {
	payer := eventaccess.Viewer{UserID: 1}
	lookupError := errors.New("database gone")
	var checkedIDs []int64

	isVisible := func(_ context.Context, eventID int64, viewer eventaccess.Viewer) (bool, error) {
		checkedIDs = append(checkedIDs, eventID)
		if eventID == 7 {
			return false, lookupError
		}
		return eventID == 6 || viewer == payer, nil
	}
	canOrderPayerSeeEvent := func(_ context.Context, eventID int64, orderID string) (bool, error) {
		if orderID == "broken" {
			return false, lookupError
		}
		return eventID == 5 && orderID == "own", nil
	}
	fail := func(w http.ResponseWriter, _ *http.Request, err error) {
		var userError *web.UserError
		if errors.As(err, &userError) {
			w.WriteHeader(userError.Status)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}
	// The routes behind the gate answer everything with 200
	gate := gateEventRoutes(isVisible, canOrderPayerSeeEvent, fail, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))

	testCases := []struct {
		method, address string
		wantStatus      int
		wantChecked     bool
	}{
		{"GET", "/events/6", http.StatusOK, true},
		{"GET", "/events/6/tournaments/1", http.StatusOK, true},
		{"GET", "/events/5", http.StatusNotFound, true},
		{"HEAD", "/events/5", http.StatusNotFound, true},
		{"POST", "/events/5/attendance", http.StatusNotFound, true},
		{"DELETE", "/events/5/seat", http.StatusNotFound, true},
		{"GET", "/events/5/a/route/nobody/wrote/yet", http.StatusNotFound, true},
		{"GET", "/events/5/", http.StatusNotFound, true},
		// Spellings the router reads as event 5 as well
		{"GET", "/events/%35", http.StatusNotFound, true},
		{"GET", "/events/+5", http.StatusNotFound, true},
		{"GET", "/events/005/shifts", http.StatusNotFound, true},
		{"GET", "/%65vents/5", http.StatusNotFound, true},
		// Not the address of one event: the routes decide
		{"GET", "/events", http.StatusOK, false},
		{"GET", "/events/abc", http.StatusOK, false},
		{"GET", "/management/events/5", http.StatusOK, false},
		{"GET", "/news", http.StatusOK, false},
		// The way back from PayPal: the payer of the order counts
		{"GET", "/events/5/payment/return?token=own", http.StatusOK, true},
		{"GET", "/events/5/payment/cancel?token=own", http.StatusOK, true},
		{"GET", "/events/5/payment/cancel?token=broken", http.StatusInternalServerError, true},
		{"GET", "/events/5/payment/return?token=unknown", http.StatusNotFound, true},
		{"GET", "/events/5/payment/cancel", http.StatusNotFound, true},
		// … and nowhere else
		{"GET", "/events/5?token=own", http.StatusNotFound, true},
		{"GET", "/events/5/payment/others?token=own", http.StatusNotFound, true},
		{"POST", "/events/5/payment/return?token=own", http.StatusNotFound, true},
		// A lookup that fails lets nobody through
		{"GET", "/events/7", http.StatusInternalServerError, true},
	}
	for _, testCase := range testCases {
		checkedIDs = nil
		recorder := httptest.NewRecorder()
		gate.ServeHTTP(recorder, httptest.NewRequest(testCase.method, testCase.address, nil))
		if recorder.Code != testCase.wantStatus {
			t.Errorf("%s %s: status %d, want %d", testCase.method, testCase.address, recorder.Code, testCase.wantStatus)
		}
		if isChecked := len(checkedIDs) > 0; isChecked != testCase.wantChecked {
			t.Errorf("%s %s: checked %v, want %v", testCase.method, testCase.address, isChecked, testCase.wantChecked)
		}
	}
}
