// The rules against privilege escalation in the user and role administration: who may do what to which
// account and which roles and properties a form may change. Pure functions without database.

package admin

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// ---------- Accounts ----------

// userRights describes what the logged-in user may change on an account.
type userRights struct {
	canEditProfile bool
	canEditRoles   bool
	canDelete      bool
	isSelf         bool
}

// rightsFor determines the rights on the target account (target nil = new user).
// Rules: accounts with more permissions than one's own are read-only; one's own
// roles and one's own account (lock, delete) cannot be changed by oneself.
func rightsFor(currentUser *auth.CurrentUser, target *auth.User) userRights {
	if target == nil {
		return userRights{
			canEditProfile: currentUser.Can(auth.PermUsersManage),
			canEditRoles:   currentUser.Can(auth.PermUsersRoles),
		}
	}
	isSelf := currentUser.ID == target.ID
	hasAtLeastSameRights := currentUser.CanManage(*target)
	return userRights{
		canEditProfile: currentUser.Can(auth.PermUsersManage) && hasAtLeastSameRights,
		canEditRoles:   currentUser.Can(auth.PermUsersRoles) && hasAtLeastSameRights && !isSelf,
		canDelete:      currentUser.Can(auth.PermUsersManage) && hasAtLeastSameRights && !isSelf && !target.IsFirstAdmin,
		isSelf:         isSelf,
	}
}

// mergeRoles takes over from the form only the roles the user may assign;
// all others keep their current state – even if the
// form was tampered with.
func mergeRoles(currentUser *auth.CurrentUser, roles []auth.Role, currentRoleIDs []int64, submittedRoleIDs map[int64]bool) []int64 {
	var roleIDs []int64
	for _, role := range roles {
		hasRole := slices.Contains(currentRoleIDs, role.ID)
		if currentUser.CanAssign(role) {
			hasRole = submittedRoleIDs[role.ID]
		}
		if hasRole {
			roleIDs = append(roleIDs, role.ID)
		}
	}
	return roleIDs
}

// defaultRoleIDs returns the roles a new account gets when nobody chooses: the default roles. Superuser roles never
// are among them, like in auth.Store.DefaultRoleIDs.
func defaultRoleIDs(roles []auth.Role) []int64 {
	var roleIDs []int64
	for _, role := range roles {
		if role.IsDefault && !role.IsSuperuser {
			roleIDs = append(roleIDs, role.ID)
		}
	}
	return roleIDs
}

// newUserInput takes over the form of a new account, normalized. Whoever may not assign roles gets the
// default roles, whatever the form says.
func newUserInput(currentUser *auth.CurrentUser, roles []auth.Role, form UserForm) auth.UserInput {
	input := auth.UserInput{Profile: form.Profile, LANCardID: form.LANCardID, Password: form.Password, IsActive: form.IsActive}
	if currentUser.Can(auth.PermUsersRoles) {
		input.RoleIDs = mergeRoles(currentUser, roles, nil, form.RoleIDs)
	} else {
		input.RoleIDs = defaultRoleIDs(roles)
	}
	input.Normalize()
	return input
}

// applyUserForm starts from the stored account and takes over only what the user may change on it, normalized –
// the rest stays, even if the form was tampered with.
func applyUserForm(currentUser *auth.CurrentUser, stored auth.User, roles []auth.Role, form UserForm) auth.UserInput {
	rights := rightsFor(currentUser, &stored)
	input := inputFromUser(stored)
	if rights.canEditProfile {
		input.Profile, input.LANCardID, input.Password = form.Profile, form.LANCardID, form.Password
		if rights.isSelf {
			// A stolen session must not change the own credentials without the current password
			input.Profile.Email, input.Password = stored.Email, ""
		} else {
			input.IsActive = form.IsActive
		}
	}
	if rights.canEditRoles {
		input.RoleIDs = mergeRoles(currentUser, roles, input.RoleIDs, form.RoleIDs)
	}
	input.Normalize()
	return input
}

// validateUserUpdate validates the edit form of an existing account. If the submitted profile is
// exactly the stored one, its errors are skipped: an account created from a Keycloak login has no
// address yet, and an old nickname may contain characters that are refused today, but the orga must
// still be able to lock such an account or change its roles. Password and LAN card are always
// checked, and any edited profile must be complete and valid. Only the address is no error as long as it stays: an old one may
// hold a letter that is refused today, and on the own account the form does not even show the field.
func validateUserUpdate(stored auth.User, input auth.UserInput) map[string]string {
	fieldErrors := input.Validate(false)
	if input.Email == stored.Email {
		delete(fieldErrors, "email")
	}
	if !isSameProfile(stored.Profile, input.Profile) {
		return fieldErrors
	}
	for field := range input.Profile.Validate() {
		delete(fieldErrors, field)
	}
	return fieldErrors
}

// isSameProfile reports whether two (normalized) profiles hold the same details.
func isSameProfile(first, second auth.Profile) bool {
	hasSameBirthDate := first.BirthDate.Equal(second.BirthDate)
	first.BirthDate, second.BirthDate = time.Time{}, time.Time{}
	return hasSameBirthDate && first == second
}

// errFirstAdminUndeletable refuses the deletion of the first administrator.
var errFirstAdminUndeletable = &web.UserError{Status: http.StatusConflict, Message: messages.Text("admin.first_admin_undeletable")}

// forbidden refuses with 403 and an explanatory message.
func forbidden(message string) error {
	return &web.UserError{Status: http.StatusForbidden, Message: message}
}

// checkNoImpersonation refuses what sets credentials or writes about somebody during an impersonation.
func checkNoImpersonation(currentUser *auth.CurrentUser) error {
	if currentUser.IsImpersonating() {
		return forbidden(messages.Text("admin.locked_during_impersonation"))
	}
	return nil
}

// checkUserUpdate checks whether the user may save the form of the account target at all: not during an
// impersonation (the form can set passwords and addresses), and only with the right to its profile or roles.
func checkUserUpdate(currentUser *auth.CurrentUser, target auth.User) error {
	if err := checkNoImpersonation(currentUser); err != nil {
		return err
	}
	if rights := rightsFor(currentUser, &target); !rights.canEditProfile && !rights.canEditRoles {
		return forbidden(messages.Text("admin.user_edit_forbidden"))
	}
	return nil
}

// checkUserManagement checks whether the user may act on the account target. Also during an impersonation,
// which is enough for logging it out: nobody gains rights by that.
func checkUserManagement(currentUser *auth.CurrentUser, target auth.User) error {
	if !rightsFor(currentUser, &target).canEditProfile {
		return forbidden(messages.Text("admin.user_manage_forbidden"))
	}
	return nil
}

// checkInternalNoteChange checks whether the user may write the orga's note about the account target.
func checkInternalNoteChange(currentUser *auth.CurrentUser, target auth.User) error {
	if err := checkNoImpersonation(currentUser); err != nil {
		return err
	}
	return checkUserManagement(currentUser, target)
}

// checkEmailConfirmation checks whether the user may mark the address of the account target as confirmed.
func checkEmailConfirmation(currentUser *auth.CurrentUser, target auth.User) error {
	if currentUser.IsImpersonating() {
		return forbidden(messages.Text("admin.user_manage_forbidden"))
	}
	return checkUserManagement(currentUser, target)
}

// checkSecondFactorRemoval checks whether the user may remove the one-time code of the account target. Not the own one: that asks for password and
// code under "Mein Konto", and a stolen session must not get around it here.
func checkSecondFactorRemoval(currentUser *auth.CurrentUser, target auth.User) error {
	if err := checkNoImpersonation(currentUser); err != nil {
		return err
	}
	if currentUser.ID == target.ID {
		return forbidden(messages.Text("admin.user_second_factor_own"))
	}
	return checkUserManagement(currentUser, target)
}

// checkUserDeletion checks whether the user may delete the account target. The first administrator comes before
// the rights, so that the reason is clear.
func checkUserDeletion(currentUser *auth.CurrentUser, target auth.User) error {
	if target.IsFirstAdmin {
		return errFirstAdminUndeletable
	}
	if !rightsFor(currentUser, &target).canDelete {
		return forbidden(messages.Text("admin.user_delete_forbidden"))
	}
	return nil
}

// impersonationError checks whether currentUser may impersonate the account target and
// otherwise returns the matching message (nil = allowed). The permission users.impersonate
// is already checked by the route; here it is about the individual account.
func impersonationError(currentUser *auth.CurrentUser, target auth.User) *web.UserError {
	switch {
	case currentUser.IsImpersonating():
		return &web.UserError{Status: http.StatusConflict, Message: messages.Text("admin.impersonation_running")}
	case target.ID == currentUser.ID:
		return &web.UserError{Status: http.StatusConflict, Message: messages.Text("admin.impersonate_self")}
	case !target.IsActive:
		return &web.UserError{Status: http.StatusConflict, Message: messages.Text("admin.impersonate_inactive")}
	case !currentUser.CanManage(target):
		return &web.UserError{Status: http.StatusForbidden, Message: messages.Text("admin.impersonate_more_rights")}
	}
	return nil
}

// canImpersonate reports to the interface whether the "Übernehmen" button appears:
// permission users.impersonate and all checks from impersonationError passed.
func canImpersonate(currentUser *auth.CurrentUser, target auth.User) bool {
	return currentUser.Can(auth.PermUsersImpersonate) && impersonationError(currentUser, target) == nil
}

// ---------- Roles ----------

// checkRoleUpdate checks whether the user may save the role: only one whose permissions they hold themselves.
func checkRoleUpdate(currentUser *auth.CurrentUser, role auth.Role) error {
	if role.IsSuperuser && !currentUser.IsSuperuser() {
		return forbidden(messages.Text("admin.role_admin_only"))
	}
	if !currentUser.CanAssign(role) {
		return forbidden(messages.Text("admin.role_update_forbidden"))
	}
	return nil
}

// checkRoleDeletion checks whether the user may delete the role: only one whose permissions they hold
// themselves, and team roles only as administrator. The store protects the system roles.
func checkRoleDeletion(currentUser *auth.CurrentUser, role auth.Role) error {
	if !currentUser.CanAssign(role) {
		return forbidden(messages.Text("admin.role_delete_forbidden"))
	}
	if isTeamRoleLocked(currentUser, role) {
		return forbidden(messages.Text("common.administrators_only"))
	}
	return nil
}

// reservedRoleNames are the names (folded like in foldRoleName) under which other apps look for their administrators.
// Every role becomes a Keycloak group of the same name, and Nextcloud gives the group "admin" full rights.
var reservedRoleNames = []string{"admin", "admins", "administrator", "administrators", "root", "superuser", "superadmin", "sudo", "wheel"}

// checkRoleName checks the (valid, normalized) new name of a role; stored is empty for a new one. A slash separates
// levels in Keycloak's group paths, so nobody may use it. Reserved names are for administrators: whoever only
// manages roles must not gain rights in other apps by a name. An unchanged name can always be saved.
func checkRoleName(currentUser *auth.CurrentUser, stored auth.Role, name string) error {
	switch {
	case name == stored.Name:
		return nil
	case strings.Contains(name, "/"):
		return web.FieldErrors{"name": messages.Text("admin.role_name_slash")}
	case !currentUser.IsSuperuser() && slices.Contains(reservedRoleNames, foldRoleName(name)):
		return web.FieldErrors{"name": messages.Text("admin.role_name_reserved")}
	}
	return nil
}

// foldRoleName makes names comparable without regard to case. Upper case comes first because some letters only meet
// there: the dotless ı becomes I, the long ſ becomes S.
func foldRoleName(name string) string {
	return strings.ToLower(strings.ToUpper(name))
}

// applyRoleForm takes over the form of a role (stored is empty for a new one), normalized. What the user may not
// change keeps its stored state: permissions they do not hold themselves, and for everybody but administrators
// the properties of keepTeamProperties. A superuser role stores no permissions – it has all of them – and is
// never assigned automatically.
func applyRoleForm(currentUser *auth.CurrentUser, stored auth.Role, form RoleForm) auth.RoleInput {
	input := auth.RoleInput{Name: form.Name, Description: form.Description, Color: form.Color, IsDefault: form.IsDefault, IsTeam: form.IsTeam}
	if !currentUser.IsSuperuser() {
		keepTeamProperties(&input, stored)
	}
	for _, group := range auth.Groups() {
		for _, info := range group.Permissions {
			hasPermission := slices.Contains(stored.Permissions, info.Key)
			if currentUser.Can(info.Key) {
				hasPermission = form.Permissions[info.Key]
			}
			if hasPermission {
				input.Permissions = append(input.Permissions, info.Key)
			}
		}
	}
	if stored.IsSuperuser {
		input.Permissions, input.IsDefault = nil, false
	}
	input.Normalize()
	return input
}

// keepTeamProperties puts back what only administrators may change: a team role brings a Keycloak
// account and with it access to other apps, so "team" keeps its stored state. A role that is a
// team role also keeps "default role": otherwise every new account would join the team.
func keepTeamProperties(input *auth.RoleInput, stored auth.Role) {
	input.IsTeam = stored.IsTeam
	if stored.IsTeam {
		input.IsDefault = stored.IsDefault
	}
}

// isTeamRoleLocked reports whether only administrators may delete the role or change who gets it
// automatically: deleting a team role takes the Keycloak account from its holders, just like
// removing "team" from it.
func isTeamRoleLocked(currentUser *auth.CurrentUser, role auth.Role) bool {
	return role.IsTeam && !currentUser.IsSuperuser()
}
