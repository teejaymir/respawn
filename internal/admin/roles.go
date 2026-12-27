// Role management: list, create, edit (permission matrix), delete.

package admin

import (
	"errors"
	"fmt"
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// listRoles (GET /admin/roles) shows all roles with their permission and user counts.
func (h *Handler) listRoles(w http.ResponseWriter, r *http.Request) {
	roles, err := h.service.ListRoles(r.Context())
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.AdminPage(w, r, http.StatusOK, "admin_roles", messages.Text("admin.roles_title"), "roles", roles)
}

// ---------- Form ----------

// permissionOption is a permission checkbox in the permission matrix.
type permissionOption struct {
	auth.PermissionInfo
	IsChecked  bool
	IsDisabled bool
}

// permissionGroup is a section of the permission matrix (e.g. "News").
type permissionGroup struct {
	Name        string
	Permissions []permissionOption
}

// roleFormData feeds the role form (fragment admin_role_form).
type roleFormData struct {
	IsNew      bool
	Role       auth.Role // existing role (empty when IsNew)
	Values     auth.RoleInput
	Groups     []permissionGroup
	Errors     map[string]string
	IsReadOnly bool
	// IsAdminOnly: the role is read-only because only administrators may change it
	// (otherwise IsReadOnly means it holds permissions the editor lacks).
	IsAdminOnly bool
	// IsTeamLocked and IsDefaultLocked: the checkboxes keep their stored state, only administrators
	// may change them (see keepTeamProperties).
	IsTeamLocked    bool
	IsDefaultLocked bool
	CanDelete       bool
	// IsKeycloakSyncOn shows the Keycloak group line for an existing role; KeycloakGroupPath is
	// empty while the role has no group yet (the next run creates it).
	IsKeycloakSyncOn  bool
	KeycloakGroupPath string
	// FormVersion is the state of the role the form was loaded with (web.FormatFormVersion); "" when IsNew.
	FormVersion string
}

// newRoleFormData assembles the data for the role form. Permissions the
// user does not hold themselves are locked; a role with permissions the user lacks
// (including the administrator role) is read-only for them.
func (h *Handler) newRoleFormData(currentUser *auth.CurrentUser, role *auth.Role, values auth.RoleInput, fieldErrors map[string]string) roleFormData {
	data := roleFormData{IsNew: role == nil, Values: values, Errors: fieldErrors, IsTeamLocked: !currentUser.IsSuperuser()}
	if role != nil {
		data.Role = *role
		data.FormVersion = web.FormatFormVersion(role.UpdatedAt)
		// Same rule as for deleting: only a role whose permissions the user holds
		// themselves may be changed – otherwise e.g. ticking "default role" would hand
		// those permissions to every new account, including a second one of the user.
		data.IsReadOnly = !currentUser.CanAssign(*role)
		data.IsAdminOnly = data.IsReadOnly && role.IsSuperuser
		data.IsDefaultLocked = isTeamRoleLocked(currentUser, *role)
		data.CanDelete = !role.IsSystem && currentUser.CanAssign(*role) && !isTeamRoleLocked(currentUser, *role)
		data.IsKeycloakSyncOn = h.keycloakSync.IsAccountSyncEnabled()
		if data.IsKeycloakSyncOn && role.KeycloakGroupID != "" {
			data.KeycloakGroupPath = h.keycloakSync.GroupPath(role.Name)
		}
	}

	isChecked := map[auth.Permission]bool{}
	for _, permission := range values.Permissions {
		isChecked[permission] = true
	}
	for _, group := range auth.Groups() {
		formGroup := permissionGroup{Name: group.Name}
		for _, info := range group.Permissions {
			formGroup.Permissions = append(formGroup.Permissions, permissionOption{
				PermissionInfo: info,
				IsChecked:      isChecked[info.Key],
				IsDisabled:     data.IsReadOnly || !currentUser.Can(info.Key),
			})
		}
		data.Groups = append(data.Groups, formGroup)
	}
	return data
}

// readRoleForm reads the role form as it was sent.
func readRoleForm(r *http.Request) RoleForm {
	form := RoleForm{
		Name:        r.PostFormValue("name"),
		Description: r.PostFormValue("description"),
		Color:       r.PostFormValue("color"),
		IsDefault:   r.PostFormValue("is_default") == "on",
		IsTeam:      r.PostFormValue("is_team") == "on",
		Permissions: map[auth.Permission]bool{},
	}
	for _, key := range r.PostForm["permissions"] {
		form.Permissions[auth.Permission(key)] = true
	}
	return form
}

// inputFromRole copies the stored values of a role into the form.
func inputFromRole(role auth.Role) auth.RoleInput {
	return auth.RoleInput{
		Name:        role.Name,
		Description: role.Description,
		Color:       role.Color,
		IsDefault:   role.IsDefault,
		IsTeam:      role.IsTeam,
		Permissions: role.Permissions,
	}
}

// ---------- Create ----------

// showNewRoleForm (GET /admin/roles/new) shows the empty role form.
func (h *Handler) showNewRoleForm(w http.ResponseWriter, r *http.Request) {
	currentUser := auth.CurrentUserFrom(r.Context())
	h.render.AdminPage(w, r, http.StatusOK, "admin_role", messages.Text("admin.role_new_title"), "roles",
		h.newRoleFormData(currentUser, nil, auth.RoleInput{Color: auth.DefaultRoleColor}, nil))
}

// createRole (POST /admin/roles) creates a role and redirects to its edit page.
func (h *Handler) createRole(w http.ResponseWriter, r *http.Request) {
	currentUser := auth.CurrentUserFrom(r.Context())
	form := readRoleForm(r)
	role, err := h.service.CreateRole(r.Context(), currentUser, form)
	var fieldErrors web.FieldErrors
	if errors.As(err, &fieldErrors) {
		h.renderForm(w, r, http.StatusUnprocessableEntity, "admin_role", "admin_role_form", messages.Text("admin.role_new_title"), "roles",
			h.newRoleFormData(currentUser, nil, applyRoleForm(currentUser, auth.Role{}, form), fieldErrors))
		return
	}
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.TextWith("admin.role_created", role.Name))
	web.Redirect(w, r, fmt.Sprintf("/admin/roles/%d", role.ID))
}

// ---------- Edit & delete ----------

// showRole (GET /admin/roles/{id}) shows the form of a role.
func (h *Handler) showRole(w http.ResponseWriter, r *http.Request) {
	role, found := web.LoadByPathID(h.render, w, r, "id", errNotFound, h.service.GetRole)
	if !found {
		return
	}
	currentUser := auth.CurrentUserFrom(r.Context())
	h.render.AdminPage(w, r, http.StatusOK, "admin_role", role.Name, "roles", h.newRoleFormData(currentUser, &role, inputFromRole(role), nil))
}

// updateRole (POST /admin/roles/{id}) saves a role. A role with permissions the
// user does not hold themselves (the administrator role for non-administrators)
// is read-only: 403, like deleteRole. Otherwise permissions the user lacks and, for
// non-administrators, the property "team" keep their current state (see applyRoleForm).
// If somebody has saved the role since the form was loaded, nothing is saved and 409 asks to reload.
func (h *Handler) updateRole(w http.ResponseWriter, r *http.Request) {
	roleID, isValid := h.pathID(w, r)
	if !isValid {
		return
	}
	currentUser := auth.CurrentUserFrom(r.Context())
	form := readRoleForm(r)
	savedRole, err := h.service.UpdateRole(r.Context(), currentUser, roleID, form, web.ReadFormVersion(r))
	var fieldErrors web.FieldErrors
	if errors.As(err, &fieldErrors) {
		h.renderRoleErrors(w, r, currentUser, form, fieldErrors)
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.respondSaved(w, r, messages.Text("admin.role_saved"), fmt.Sprintf("/admin/roles/%d", roleID), "admin_role_form",
		func() (any, error) {
			return h.newRoleFormData(currentUser, &savedRole, inputFromRole(savedRole), nil), nil
		})
}

// renderRoleErrors shows the form of an existing role again with what was entered.
func (h *Handler) renderRoleErrors(w http.ResponseWriter, r *http.Request, currentUser *auth.CurrentUser, form RoleForm, fieldErrors web.FieldErrors) {
	role, found := web.LoadByPathID(h.render, w, r, "id", errNotFound, h.service.GetRole)
	if !found {
		return
	}
	data := h.newRoleFormData(currentUser, &role, applyRoleForm(currentUser, role, form), fieldErrors)
	// With the current state the next attempt would overwrite what somebody saved meanwhile
	data.FormVersion = web.FormatFormVersion(web.ReadFormVersion(r))
	h.renderForm(w, r, http.StatusUnprocessableEntity, "admin_role", "admin_role_form", role.Name, "roles", data)
}

// deleteRole (DELETE /admin/roles/{id}) deletes a role; it is removed from all users. System roles and roles
// with foreign permissions are protected, team roles belong to administrators (see Service.DeleteRole).
func (h *Handler) deleteRole(w http.ResponseWriter, r *http.Request) {
	roleID, isValid := h.pathID(w, r)
	if !isValid {
		return
	}
	role, err := h.service.DeleteRole(r.Context(), auth.CurrentUserFrom(r.Context()), roleID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.TextWith("admin.role_deleted", role.Name))
	web.Redirect(w, r, "/admin/roles")
}
