// Tests for who counts as which viewer. The rule itself lives in SQL, so its combinations are
// covered by the integration tests (test/e2e/event_visibility_test.go).

package eventaccess

import (
	"testing"

	"respawn/internal/auth"
)

// TestViewerOf checks that only managing or checking in events lets a viewer see every event,
// and that without login nobody is anybody.
func TestViewerOf(t *testing.T) {
	userWith := func(role auth.Role) *auth.CurrentUser {
		return auth.NewCurrentUser(auth.User{ID: 7, Roles: []auth.Role{role}}, nil, "")
	}
	testCases := []struct {
		description string
		currentUser *auth.CurrentUser
		want        Viewer
	}{
		{"not logged in", nil, Viewer{}},
		{"no permission", userWith(auth.Role{}), Viewer{UserID: 7}},
		{"other permission", userWith(auth.Role{Permissions: []auth.Permission{"tournaments.manage"}}), Viewer{UserID: 7}},
		{"manages events", userWith(auth.Role{Permissions: []auth.Permission{ManagePermissionKey}}), Viewer{UserID: 7, SeesAll: true}},
		{"checks in", userWith(auth.Role{Permissions: []auth.Permission{CheckInPermissionKey}}), Viewer{UserID: 7, SeesAll: true}},
		{"administrator", userWith(auth.Role{IsSuperuser: true}), Viewer{UserID: 7, SeesAll: true}},
	}
	for _, testCase := range testCases {
		if got := ViewerOf(testCase.currentUser); got != testCase.want {
			t.Errorf("%s: ViewerOf = %+v, want %+v", testCase.description, got, testCase.want)
		}
	}
}
