// Package auth implements users, roles, permissions and sessions.
//
// Permissions are defined in code: each feature package calls Define in a
// var block. Which role has which permission is stored in the database
// maintained in the admin area (Admin → Rollen & Rechte).
package auth

import "respawn/internal/messages"

// Permission is the unique key of a permission, e.g. "news.create".
type Permission string

// PermissionInfo describes a permission for display under Admin → Rollen & Rechte.
type PermissionInfo struct {
	Key         Permission
	Group       string
	Label       string
	Description string
}

// PermissionGroup groups the permissions of an area (e.g. "News") for the permission matrix.
type PermissionGroup struct {
	Name        string
	Permissions []PermissionInfo
}

// definedPermissions contains all permissions registered via Define, in definition order.
var definedPermissions []PermissionInfo

// Define registers a permission. Call it only during package initialization,
// so that all permissions are known at startup.
func Define(key, group, label, description string) Permission {
	permission := Permission(key)
	if IsKnown(permission) {
		panic("auth: permission defined twice: " + key)
	}
	definedPermissions = append(definedPermissions, PermissionInfo{Key: permission, Group: group, Label: label, Description: description})
	return permission
}

// IsKnown reports whether a permission is defined in code. Permissions that only still exist in the
// database (e.g. after removing a feature) are thus ignored.
func IsKnown(permission Permission) bool {
	for _, info := range definedPermissions {
		if info.Key == permission {
			return true
		}
	}
	return false
}

// Groups returns all permissions, grouped in definition order.
func Groups() []PermissionGroup {
	var groups []PermissionGroup
	groupIndex := map[string]int{}
	for _, info := range definedPermissions {
		index, exists := groupIndex[info.Group]
		if !exists {
			index = len(groups)
			groupIndex[info.Group] = index
			groups = append(groups, PermissionGroup{Name: info.Group})
		}
		groups[index].Permissions = append(groups[index].Permissions, info)
	}
	return groups
}

var (
	// Permissions of the admin area. Feature packages define their own permissions
	// (e.g. news.PermCreate) – all appear automatically in the permission matrix.
	PermAdminAccess = Define("admin.access", messages.Text("auth.permission_group_admin"), messages.Text("auth.permission_admin_access"),
		messages.Text("auth.permission_admin_access_description"))
	// PermManagementAccess opens the management area (events, tournaments, locations,
	// support, sponsors) – the counterpart of PermAdminAccess for the organisation's daily work.
	PermManagementAccess = Define("management.access", messages.Text("auth.permission_group_admin"), messages.Text("auth.permission_management_access"),
		messages.Text("auth.permission_management_access_description"))
	PermUsersView = Define("users.view", messages.Text("auth.permission_group_users"), messages.Text("auth.permission_users_view"),
		messages.Text("auth.permission_users_view_description"))
	PermUsersManage = Define("users.manage", messages.Text("auth.permission_group_users"), messages.Text("auth.permission_users_manage"),
		messages.Text("auth.permission_users_manage_description"))
	PermUsersRoles = Define("users.roles", messages.Text("auth.permission_group_users"), messages.Text("auth.permission_users_roles"),
		messages.Text("auth.permission_users_roles_description"))
	PermUsersImpersonate = Define("users.impersonate", messages.Text("auth.permission_group_users"), messages.Text("auth.permission_users_impersonate"),
		messages.Text("auth.permission_users_impersonate_description"))
	PermRolesManage = Define("roles.manage", messages.Text("auth.permission_group_roles"), messages.Text("auth.permission_roles_manage"),
		messages.Text("auth.permission_roles_manage_description"))
)
