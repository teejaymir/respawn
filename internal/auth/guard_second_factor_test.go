// Unit tests for the second factor at the two areas: what comes first, whose session counts and that everything else stays open.

package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestGuardSecondFactor checks the order of the checks for all three guards: login, permissions, second factor, administrator.
func TestGuardSecondFactor(t *testing.T) {
	bothAreas := Role{ID: 10, Permissions: []Permission{PermAdminAccess, PermManagementAccess, PermUsersView}}
	administratorRole := Role{ID: 1, IsSuperuser: true}
	session := func(role Role, impersonator *User, isProven bool) *CurrentUser {
		currentUser := NewCurrentUser(User{ID: 1, Roles: []Role{role}}, impersonator, "")
		currentUser.hasSecondFactor = isProven
		return currentUser
	}
	type guardFunction func(Guard) http.HandlerFunc
	page := func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("page")) }
	admin := func(guard Guard) http.HandlerFunc { return guard.RequireAdmin(page, PermUsersView) }
	administrator := func(guard Guard) http.HandlerFunc { return guard.RequireAdministrator(page, PermUsersView) }
	management := func(guard Guard) http.HandlerFunc { return guard.RequireManagement(page, PermUsersView) }
	other := func(guard Guard) http.HandlerFunc { return guard.Require(page, PermUsersView) }
	guardWith := func(requiredAreas ...Area) Guard {
		answer := func(text string) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(text)) }
		}
		return Guard{Forbidden: answer("forbidden"), AdministratorsOnly: answer("administrators only"),
			IsSecondFactorRequired: func(area Area) bool {
				for _, required := range requiredAreas {
					if area == required {
						return true
					}
				}
				return false
			},
			SecondFactorMissing: func(w http.ResponseWriter, r *http.Request, area Area) {
				_, _ = w.Write([]byte("missing for " + string(area)))
			}}
	}
	for _, testCase := range []struct {
		name        string
		guard       Guard
		route       guardFunction
		currentUser *CurrentUser
		want        string
	}{
		{"admin required, unproven", guardWith(AreaAdmin), admin, session(bothAreas, nil, false), "missing for admin"},
		{"admin required, proven", guardWith(AreaAdmin), admin, session(bothAreas, nil, true), "page"},
		{"admin required, management stays open", guardWith(AreaAdmin), management, session(bothAreas, nil, false), "page"},
		{"management required, unproven", guardWith(AreaManagement), management, session(bothAreas, nil, false), "missing for management"},
		{"management required, admin stays open", guardWith(AreaManagement), admin, session(bothAreas, nil, false), "page"},
		{"both required, a route outside stays open", guardWith(AreaAdmin, AreaManagement), other, session(bothAreas, nil, false), "page"},
		{"the permission comes first", guardWith(AreaAdmin), admin, session(Role{ID: 11}, nil, false), "forbidden"},
		{"before administrators only", guardWith(AreaAdmin), administrator, session(bothAreas, nil, false), "missing for admin"},
		{"administrators only after it", guardWith(AreaAdmin), administrator, session(bothAreas, nil, true), "administrators only"},
		{"administrator, unproven", guardWith(AreaAdmin), administrator, session(administratorRole, nil, false), "missing for admin"},
		{"administrator, proven", guardWith(AreaAdmin), administrator, session(administratorRole, nil, true), "page"},
		{"nobody logged in", guardWith(AreaAdmin), admin, nil, "<a href=\"/login?return_to=%2Fadmin\">See Other</a>.\n\n"},
		{"nothing wired", Guard{}, admin, session(bothAreas, nil, false), "page"},
	} {
		request := httptest.NewRequest(http.MethodGet, "/admin", nil)
		if testCase.currentUser != nil {
			request = request.WithContext(context.WithValue(request.Context(), currentUserKey{}, testCase.currentUser))
		}
		recorder := httptest.NewRecorder()
		testCase.route(testCase.guard)(recorder, request)
		if recorder.Body.String() != testCase.want {
			t.Errorf("%s: got %d %q, want %q", testCase.name, recorder.Code, recorder.Body.String(), testCase.want)
		}
	}
}
