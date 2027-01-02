package web

import (
	"strings"
	"testing"

	"respawn/internal/auth"
)

// newTestViewer builds a viewer with one role that grants the given permissions.
func newTestViewer(permissions ...auth.Permission) *Viewer {
	role := auth.Role{ID: 1, Name: "Test", Permissions: permissions}
	return NewViewer(auth.NewCurrentUser(auth.User{ID: 7, Roles: []auth.Role{role}}, nil, ""))
}

// TestVisibleMenuLinks checks the permission rules of menu entries: all of RequiresAll, at least one of RequiresAny, only administrators
// for IsForAdministrators, nothing for guests behind a permission, and the current link.
func TestVisibleMenuLinks(t *testing.T) {
	entries := []MenuEntry{
		{Name: "news", URL: "/news"},
		{Name: "management", URL: "/management", RequiresAll: []auth.Permission{"management.access"},
			RequiresAny: []auth.Permission{"events.manage", "sponsors.manage"}},
		{Name: "admin", URL: "/admin", RequiresAll: []auth.Permission{"admin.access"}},
		{Name: "switches", URL: "/switches", RequiresAll: []auth.Permission{"security.manage"}, IsForAdministrators: true},
		{Name: "members", URL: "/members", IsForAdministrators: true},
	}
	administrator := NewViewer(auth.NewCurrentUser(auth.User{ID: 1, Roles: []auth.Role{{ID: 2, Name: "Boss", IsSuperuser: true}}}, nil, ""))
	testCases := []struct {
		name   string
		viewer *Viewer
		want   string
	}{
		{"guest", nil, "news"},
		{"access without feature permission", newTestViewer("management.access"), "news"},
		{"feature permission without access", newTestViewer("events.manage"), "news"},
		{"access and one feature permission", newTestViewer("management.access", "sponsors.manage"), "news management"},
		{"admin access", newTestViewer("admin.access"), "news admin"},
		{"permission of a page for administrators", newTestViewer("security.manage"), "news"},
		{"administrator", administrator, "news management admin switches members"},
	}
	for _, testCase := range testCases {
		var names []string
		for _, link := range visibleMenuLinks(entries, testCase.viewer, "admin") {
			names = append(names, link.Name)
			if link.IsCurrent != (link.Name == "admin") {
				t.Errorf("%s: %s IsCurrent = %v", testCase.name, link.Name, link.IsCurrent)
			}
		}
		if got := strings.Join(names, " "); got != testCase.want {
			t.Errorf("%s: links = %q, want %q", testCase.name, got, testCase.want)
		}
	}
}

// TestVisibleMenuGroups checks that groups without a visible link are left out.
func TestVisibleMenuGroups(t *testing.T) {
	sections := []MenuSection{
		{Heading: "Content", Entries: []MenuEntry{{Name: "dashboard"}}},
		{Heading: "Accounts", Entries: []MenuEntry{{Name: "users", RequiresAll: []auth.Permission{"users.view"}}}},
	}
	if groups := visibleMenuGroups(sections, newTestViewer(), ""); len(groups) != 1 || groups[0].Heading != "Content" {
		t.Errorf("without users.view: groups = %+v, want only Content", groups)
	}
	if groups := visibleMenuGroups(sections, newTestViewer("users.view"), "users"); len(groups) != 2 || !groups[1].Links[0].IsCurrent {
		t.Errorf("with users.view: groups = %+v, want both with users current", groups)
	}
}

// TestViewerHidesAccountDetails checks that the template view of the user keeps only the
// frame data: the dump of a viewer (what any template could print) holds neither LAN card,
// address, Keycloak link nor anything of the impersonator but the nickname.
func TestViewerHidesAccountDetails(t *testing.T) {
	user := auth.User{ID: 3, LANCardID: "CARD123", KeycloakSubject: "subject-123",
		Profile: auth.Profile{Nickname: "Neo", Email: "neo@example.org", Street: "Main Street 1", City: "Zion"}}
	impersonator := &auth.User{ID: 1, LANCardID: "CARD999", Profile: auth.Profile{Nickname: "Boss", Email: "boss@example.org"}}
	viewer := NewViewer(auth.NewCurrentUser(user, impersonator, "session-hash-abc"))

	if !viewer.IsImpersonating() || viewer.ImpersonatorNickname != "Boss" || viewer.Email != "neo@example.org" {
		t.Errorf("viewer = %+v, want impersonation by Boss for neo@example.org", viewer)
	}
	dump := dumpTemplateData(PageData{User: viewer})
	for _, secret := range []string{"CARD123", "CARD999", "subject-123", "Main Street", "Zion", "boss@example.org", "session-hash-abc"} {
		if strings.Contains(dump, secret) {
			t.Errorf("dump of the viewer contains %q:\n%s", secret, dump)
		}
	}

	var guest *Viewer
	if guest.Can("news.edit") || guest.IsImpersonating() || NewViewer(nil) != nil {
		t.Error("guest viewer must be nil and allow nothing")
	}
}
