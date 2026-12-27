package management

import (
	"testing"

	"respawn/internal/auth"
	"respawn/web"
)

// TestFirstPageURL checks which page GET /management forwards to: the first one of the list whose
// permissions the user has – every one of RequiresAll and at least one of RequiresAny.
func TestFirstPageURL(t *testing.T) {
	handler := NewHandler(auth.Guard{}, []web.MenuEntry{
		{Name: "news", URL: "/management/news", RequiresAny: []auth.Permission{"news.create", "news.edit"}},
		// Only RequiresAll: must stay closed to everybody without this permission
		{Name: "events", URL: "/management/events", RequiresAll: []auth.Permission{"events.manage"}},
		{Name: "vault", URL: "/management/vault", RequiresAll: []auth.Permission{"vault.open", "vault.enter"},
			RequiresAny: []auth.Permission{"vault.read", "vault.write"}},
	})
	testCases := []struct {
		name        string
		permissions []auth.Permission
		want        string // empty = no page, the answer is 403
	}{
		{"access only", nil, ""},
		{"permission of another area", []auth.Permission{"users.view"}, ""},
		{"one of several permissions", []auth.Permission{"news.edit"}, "/management/news"},
		{"page that only has RequiresAll", []auth.Permission{"events.manage"}, "/management/events"},
		{"first page wins", []auth.Permission{"events.manage", "news.create"}, "/management/news"},
		{"one of RequiresAll missing", []auth.Permission{"vault.open", "vault.read"}, ""},
		{"none of RequiresAny", []auth.Permission{"vault.open", "vault.enter"}, ""},
		{"RequiresAll and one of RequiresAny", []auth.Permission{"vault.open", "vault.enter", "vault.write"}, "/management/vault"},
	}
	for _, testCase := range testCases {
		role := auth.Role{ID: 1, Name: "Test", Permissions: append([]auth.Permission{auth.PermManagementAccess}, testCase.permissions...)}
		viewer := web.NewViewer(auth.NewCurrentUser(auth.User{ID: 7, Roles: []auth.Role{role}}, nil, ""))
		pageURL, hasPage := handler.FirstPageURL(viewer)
		if pageURL != testCase.want || hasPage != (testCase.want != "") {
			t.Errorf("%s: first page = %q (%v), want %q", testCase.name, pageURL, hasPage, testCase.want)
		}
	}
	if pageURL, hasPage := handler.FirstPageURL(nil); hasPage {
		t.Errorf("guest: first page = %q, want none", pageURL)
	}
}
