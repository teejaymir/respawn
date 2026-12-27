// Unit tests for the area guards: RequireManagement lets management.access through without
// admin.access, RequireAdmin does not accept management.access instead, and RequireAdministrator
// only lets administrators through.

package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestRequireManagement checks the management guard against users with different permissions.
func TestRequireManagement(t *testing.T) {
	eventHelperRole := Role{ID: 10, Permissions: []Permission{PermManagementAccess, PermUsersView}}
	adminOnlyRole := Role{ID: 11, Permissions: []Permission{PermAdminAccess, PermUsersView}}
	testCases := []struct {
		description string
		roles       []Role
		guardFor    func(Guard, http.HandlerFunc) http.HandlerFunc
		wantStatus  int
	}{
		{"management access passes management guard", []Role{eventHelperRole},
			func(guard Guard, next http.HandlerFunc) http.HandlerFunc {
				return guard.RequireManagement(next, PermUsersView)
			}, http.StatusOK},
		{"admin access does not pass management guard", []Role{adminOnlyRole},
			func(guard Guard, next http.HandlerFunc) http.HandlerFunc {
				return guard.RequireManagement(next, PermUsersView)
			}, http.StatusForbidden},
		{"management access does not pass admin guard", []Role{eventHelperRole},
			func(guard Guard, next http.HandlerFunc) http.HandlerFunc {
				return guard.RequireAdmin(next, PermUsersView)
			}, http.StatusForbidden},
		{"missing feature permission is forbidden", []Role{{ID: 12, Permissions: []Permission{PermManagementAccess}}},
			func(guard Guard, next http.HandlerFunc) http.HandlerFunc {
				return guard.RequireManagement(next, PermUsersView)
			}, http.StatusForbidden},
	}
	guard := Guard{Forbidden: func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) }}
	for _, testCase := range testCases {
		currentUser := NewCurrentUser(User{ID: 1, Roles: testCase.roles}, nil, "")
		request := httptest.NewRequest(http.MethodGet, "/management/events", nil)
		request = request.WithContext(context.WithValue(request.Context(), currentUserKey{}, currentUser))
		recorder := httptest.NewRecorder()
		testCase.guardFor(guard, func(w http.ResponseWriter, r *http.Request) {})(recorder, request)
		if recorder.Code != testCase.wantStatus {
			t.Errorf("%s: status = %d, want %d", testCase.description, recorder.Code, testCase.wantStatus)
		}
	}
}

// TestRequireAdministrator checks that permissions do not replace the administrator role and which
// of the two refusals somebody gets.
func TestRequireAdministrator(t *testing.T) {
	permittedRole := Role{ID: 10, Permissions: []Permission{PermAdminAccess, PermUsersView}}
	administratorRole := Role{ID: 1, IsSuperuser: true}
	administrator := &User{ID: 2, Roles: []Role{administratorRole}}
	testCases := []struct {
		description  string
		currentUser  *CurrentUser
		wantStatus   int
		wantResponse string
	}{
		{"administrator passes", NewCurrentUser(*administrator, nil, ""), http.StatusOK, "page"},
		{"all permissions are not enough", NewCurrentUser(User{ID: 1, Roles: []Role{permittedRole}}, nil, ""),
			http.StatusForbidden, "administrators only"},
		{"missing permission is reported as such", NewCurrentUser(User{ID: 1}, nil, ""), http.StatusForbidden, "forbidden"},
		{"impersonated account counts, not the administrator behind it",
			NewCurrentUser(User{ID: 1, Roles: []Role{permittedRole}}, administrator, ""), http.StatusForbidden, "administrators only"},
		{"anonymous goes to the login", nil, http.StatusSeeOther, ""},
	}
	guard := Guard{
		Forbidden: func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("forbidden"))
		},
		AdministratorsOnly: func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("administrators only"))
		},
	}
	handler := guard.RequireAdministrator(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("page")) }, PermUsersView)
	for _, testCase := range testCases {
		request := httptest.NewRequest(http.MethodPost, "/admin/settings/mail", nil)
		if testCase.currentUser != nil {
			request = request.WithContext(context.WithValue(request.Context(), currentUserKey{}, testCase.currentUser))
		}
		recorder := httptest.NewRecorder()
		handler(recorder, request)
		if recorder.Code != testCase.wantStatus || recorder.Body.String() != testCase.wantResponse {
			t.Errorf("%s: got %d %q, want %d %q", testCase.description, recorder.Code, recorder.Body.String(),
				testCase.wantStatus, testCase.wantResponse)
		}
	}
}
