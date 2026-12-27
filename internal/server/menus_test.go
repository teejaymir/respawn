package server

import (
	"slices"
	"testing"

	"respawn/internal/auth"
	"respawn/internal/management"
	"respawn/web"
)

// firstManagementPageURL returns where GET /management leads an account with the given permissions
// (empty = 403), with the pages New hands to the handler.
func firstManagementPageURL(permissions ...auth.Permission) string {
	role := auth.Role{ID: 1, Name: "Test", Permissions: append([]auth.Permission{auth.PermManagementAccess}, permissions...)}
	viewer := web.NewViewer(auth.NewCurrentUser(auth.User{ID: 7, Roles: []auth.Role{role}}, nil, ""))
	pageURL, _ := management.NewHandler(auth.Guard{}, managementPages()).FirstPageURL(viewer)
	return pageURL
}

// TestManagementPagesAreReachable checks that every page of the management menu can be reached through
// /management: whoever may open just this page is sent there. A page without permissions would open the
// area to everybody with management.access.
func TestManagementPagesAreReachable(t *testing.T) {
	sideMenu := Menus().Side["management"]
	entryCount := 0
	for _, section := range sideMenu {
		for _, entry := range section.Entries {
			entryCount++
			if len(entry.RequiresAll)+len(entry.RequiresAny) == 0 {
				t.Errorf("%s: no permission of its own", entry.Name)
			}
			// Each permission of RequiresAny opens the page on its own; without one RequiresAll decides
			permissionSets := [][]auth.Permission{entry.RequiresAll}
			if len(entry.RequiresAny) > 0 {
				permissionSets = nil
				for _, permission := range entry.RequiresAny {
					permissionSets = append(permissionSets, append(slices.Clone(entry.RequiresAll), permission))
				}
			}
			for _, permissions := range permissionSets {
				if pageURL := firstManagementPageURL(permissions...); pageURL != entry.URL {
					t.Errorf("%s with %v: /management leads to %q, want %q", entry.Name, permissions, pageURL, entry.URL)
				}
			}
		}
	}
	if entryCount == 0 {
		t.Error("the management menu is empty")
	}
}

// TestManagementPermissions checks the permissions that show the link "Verwaltung": each appears once and
// opens a page on its own, so that the link never leads to a 403.
func TestManagementPermissions(t *testing.T) {
	permissions := managementPermissions()
	for index, permission := range permissions {
		if slices.Contains(permissions[:index], permission) {
			t.Errorf("%s is listed twice", permission)
		}
		if firstManagementPageURL(permission) == "" {
			t.Errorf("%s shows the link but opens no page", permission)
		}
	}
	if pageURL := firstManagementPageURL(); pageURL != "" {
		t.Errorf("without a feature permission /management leads to %q, want 403", pageURL)
	}
}
