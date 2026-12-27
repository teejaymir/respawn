// Unit tests for what the service refuses and what it takes over from a form, without database: every refused
// case with its status and message, tampered forms, and the messages for errors of the store and Keycloak.

package admin

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"respawn/internal/auth"
	"respawn/internal/credentials"
	"respawn/internal/messages"
	"respawn/internal/userdeletion"
	"respawn/web"
)

// newImpersonator returns the user while they are impersonating somebody with the given roles.
func newImpersonator(roles ...auth.Role) *auth.CurrentUser {
	return auth.NewCurrentUser(newAccount(10, roles...), &auth.User{ID: 99}, "")
}

// checkAnswer compares an error with the expected answer; status 0 means allowed.
func checkAnswer(t *testing.T, description string, err error, wantStatus int, wantMessage string) {
	t.Helper()
	if wantStatus == 0 {
		if err != nil {
			t.Errorf("%s: refused with %v", description, err)
		}
		return
	}
	var userError *web.UserError
	if !errors.As(err, &userError) {
		t.Errorf("%s: got %v, want status %d", description, err, wantStatus)
		return
	}
	if userError.Status != wantStatus || userError.Message != wantMessage {
		t.Errorf("%s: %d %q, want %d %q", description, userError.Status, userError.Message, wantStatus, wantMessage)
	}
}

// TestAccountChecks goes through who may do what to which account, with every refused case.
func TestAccountChecks(t *testing.T) {
	admin, orga, helper := newCurrentUser(12, adminRole), newCurrentUser(10, orgaRole), newCurrentUser(11, helperRole)
	weaker, stronger := newAccount(20, helperRole), newAccount(21, leadRole)
	firstAdmin := newAccount(1, adminRole)
	firstAdmin.IsFirstAdmin = true

	const forbiddenStatus, conflict = http.StatusForbidden, http.StatusConflict
	locked := messages.Text("admin.locked_during_impersonation")
	noEdit, noManage := messages.Text("admin.user_edit_forbidden"), messages.Text("admin.user_manage_forbidden")
	noDelete, noFirstDelete := messages.Text("admin.user_delete_forbidden"), messages.Text("admin.first_admin_undeletable")

	testCases := []struct {
		description string
		check       func(*auth.CurrentUser, auth.User) error
		currentUser *auth.CurrentUser
		target      auth.User
		wantStatus  int // 0 = allowed
		wantMessage string
	}{
		{"save a weaker account", checkUserUpdate, orga, weaker, 0, ""},
		{"save the own account", checkUserUpdate, orga, orga.User, 0, ""},
		{"save the first administrator as administrator", checkUserUpdate, admin, firstAdmin, 0, ""},
		{"save an account with more permissions", checkUserUpdate, orga, stronger, forbiddenStatus, noEdit},
		{"save an administrator", checkUserUpdate, orga, firstAdmin, forbiddenStatus, noEdit},
		{"save without users.manage and users.roles", checkUserUpdate, helper, weaker, forbiddenStatus, noEdit},
		{"save during an impersonation", checkUserUpdate, newImpersonator(adminRole), weaker, forbiddenStatus, locked},

		{"log out a weaker account", checkUserManagement, orga, weaker, 0, ""},
		{"log out during an impersonation", checkUserManagement, newImpersonator(orgaRole), weaker, 0, ""},
		{"log out an account with more permissions", checkUserManagement, orga, stronger, forbiddenStatus, noManage},
		{"log out an account with more permissions than the impersonated one", checkUserManagement, newImpersonator(orgaRole), stronger, forbiddenStatus, noManage},
		{"log out without users.manage", checkUserManagement, helper, weaker, forbiddenStatus, noManage},

		{"note about a weaker account", checkInternalNoteChange, orga, weaker, 0, ""},
		{"note about an account with more permissions", checkInternalNoteChange, orga, stronger, forbiddenStatus, noManage},
		{"note during an impersonation", checkInternalNoteChange, newImpersonator(adminRole), weaker, forbiddenStatus, locked},

		{"confirm the address of a weaker account", checkEmailConfirmation, orga, weaker, 0, ""},
		{"confirm the address of an account with more permissions", checkEmailConfirmation, orga, stronger, forbiddenStatus, noManage},
		{"confirm an address during an impersonation", checkEmailConfirmation, newImpersonator(adminRole), weaker, forbiddenStatus, noManage},

		{"delete a weaker account", checkUserDeletion, orga, weaker, 0, ""},
		{"delete during an impersonation", checkUserDeletion, newImpersonator(orgaRole), weaker, 0, ""},
		{"delete the own account", checkUserDeletion, orga, orga.User, forbiddenStatus, noDelete},
		{"delete an account with more permissions", checkUserDeletion, orga, stronger, forbiddenStatus, noDelete},
		{"delete without users.manage", checkUserDeletion, helper, weaker, forbiddenStatus, noDelete},
		{"delete the first administrator as administrator", checkUserDeletion, admin, firstAdmin, conflict, noFirstDelete},
		{"delete the first administrator: the reason comes before the rights", checkUserDeletion, orga, firstAdmin, conflict, noFirstDelete},
	}
	for _, testCase := range testCases {
		checkAnswer(t, testCase.description, testCase.check(testCase.currentUser, testCase.target), testCase.wantStatus, testCase.wantMessage)
	}
	checkAnswer(t, "create an account", checkNoImpersonation(orga), 0, "")
	checkAnswer(t, "create an account during an impersonation", checkNoImpersonation(newImpersonator(adminRole)), forbiddenStatus, locked)
}

// TestRoleChecks goes through who may save and delete which role.
func TestRoleChecks(t *testing.T) {
	admin, lead := newCurrentUser(12, adminRole), newCurrentUser(10, leadRole)
	teamRole := auth.Role{ID: 5, IsTeam: true}
	foreignRole := auth.Role{ID: 6, Permissions: []auth.Permission{auth.PermRolesManage, "settings.manage"}}

	testCases := []struct {
		description string
		check       func(*auth.CurrentUser, auth.Role) error
		currentUser *auth.CurrentUser
		role        auth.Role
		wantStatus  int // 0 = allowed
		wantMessage string
	}{
		{"save a role within the own permissions", checkRoleUpdate, lead, orgaRole, 0, ""},
		{"save a team role within the own permissions", checkRoleUpdate, lead, teamRole, 0, ""},
		{"save the administrator role as administrator", checkRoleUpdate, admin, adminRole, 0, ""},
		{"save the administrator role", checkRoleUpdate, lead, adminRole, http.StatusForbidden, messages.Text("admin.role_admin_only")},
		{"save a role with foreign permissions", checkRoleUpdate, lead, foreignRole, http.StatusForbidden, messages.Text("admin.role_update_forbidden")},

		{"delete a role within the own permissions", checkRoleDeletion, lead, orgaRole, 0, ""},
		{"delete a team role as administrator", checkRoleDeletion, admin, teamRole, 0, ""},
		{"delete a team role", checkRoleDeletion, lead, teamRole, http.StatusForbidden, messages.Text("common.administrators_only")},
		{"delete a role with foreign permissions", checkRoleDeletion, lead, foreignRole, http.StatusForbidden, messages.Text("admin.role_delete_forbidden")},
		{"delete the administrator role", checkRoleDeletion, lead, adminRole, http.StatusForbidden, messages.Text("admin.role_delete_forbidden")},
	}
	for _, testCase := range testCases {
		checkAnswer(t, testCase.description, testCase.check(testCase.currentUser, testCase.role), testCase.wantStatus, testCase.wantMessage)
	}
}

// TestCheckRoleName checks who may give a role which name, and that an unchanged one always passes. Whatever a name can
// hide a reserved one behind (case, also outside ASCII, spaces, invisible characters) is folded, trimmed or refused.
func TestCheckRoleName(t *testing.T) {
	admin, lead := newCurrentUser(12, adminRole), newCurrentUser(10, leadRole)
	reserved, slash := messages.Text("admin.role_name_reserved"), messages.Text("admin.role_name_slash")
	for _, testCase := range []struct {
		name                          string
		stored                        string
		wantForLead, wantForSuperuser string // message at the field, empty = allowed
	}{
		{"Technik", "", "", ""},
		{"Administration", "", "", ""},
		{"administrator", "Technik", reserved, ""},
		{"admin", "", reserved, ""},
		{"Admins", "", reserved, ""},
		{"ADMINISTRATORS", "", reserved, ""},
		{"rooT", "", reserved, ""},
		{"SuperUser", "", reserved, ""},
		{"SUPERADMIN", "", reserved, ""},
		{"Sudo", "", reserved, ""},
		{"wheel", "", reserved, ""},
		{"ADM\u0130N", "", reserved, ""}, // capital I with a dot
		{"adm\u0131n", "", reserved, ""}, // small i without one
		{"\u017fudo", "", reserved, ""},  // long s
		{"admin", "admin", "", ""},
		{"Admin", "admin", reserved, ""},
		{"root", "admin", reserved, ""},
		{"A/B", "", slash, slash},
		{"A/C", "A/B", slash, slash},
		{"A/B", "A/B", "", ""},
	} {
		for actor, want := range map[*auth.CurrentUser]string{lead: testCase.wantForLead, admin: testCase.wantForSuperuser} {
			var fieldErrors web.FieldErrors
			err := checkRoleName(actor, auth.Role{Name: testCase.stored}, testCase.name)
			if errors.As(err, &fieldErrors); fieldErrors["name"] != want || (err != nil) != (want != "") {
				t.Errorf("%q instead of %q, administrator %v: got %v, want %q", testCase.name, testCase.stored, actor == admin, err, want)
			}
		}
	}

	// What checkRoleName does not see: applyRoleForm trims the name, Validate refuses invisible characters
	if input := applyRoleForm(lead, auth.Role{}, RoleForm{Name: " admin\u00a0"}); checkRoleName(lead, auth.Role{}, input.Name) == nil {
		t.Errorf("spaces around the name: %q passed", input.Name)
	}
	for _, name := range []string{"adm\u200bin", "admin\u2060", "\ufeffadmin", "admin\u3164", "ad\u00admin"} {
		if applyRoleForm(lead, auth.Role{}, RoleForm{Name: name}).Validate()["name"] == "" {
			t.Errorf("invisible character in %q passed", name)
		}
	}
}

// TestApplyUserForm checks what a form changes on an existing account: everything on a weaker one, neither
// address, password, lock nor roles on the own one, and only the roles without users.manage.
func TestApplyUserForm(t *testing.T) {
	submitted := validTestProfile()
	submitted.Email, submitted.City = " neu@example.org ", "Bremen"
	form := UserForm{Profile: submitted, LANCardID: " 04a1 ", Password: "neuespw123", IsActive: false, RoleIDs: map[int64]bool{1: true, 2: true}}
	stored := newAccount(20, helperRole)
	stored.Profile = validTestProfile()

	// A weaker account: everything, normalized; the tampered administrator role is not assignable
	input := applyUserForm(newCurrentUser(10, orgaRole), stored, allRoles, form)
	if input.Profile.Email != "neu@example.org" || input.Profile.City != "Bremen" || input.LANCardID != "04A1" || input.Password != "neuespw123" || input.IsActive {
		t.Errorf("weaker account: %+v", input)
	}
	if !slices.Equal(input.RoleIDs, []int64{2}) {
		t.Errorf("weaker account: roles %v, want [2]", input.RoleIDs)
	}

	// The own account: the details, but neither credentials nor lock nor roles
	own := newCurrentUser(10, orgaRole)
	own.Profile = validTestProfile()
	input = applyUserForm(own, own.User, allRoles, form)
	if input.Profile.Email != "lena@example.org" || input.Password != "" || !input.IsActive || !slices.Equal(input.RoleIDs, []int64{2}) {
		t.Errorf("own account: %+v", input)
	}
	if input.Profile.City != "Bremen" {
		t.Errorf("own account: city %q not taken over", input.Profile.City)
	}

	// Only users.roles: the roles, nothing else
	rolesOnly := auth.Role{ID: 5, Permissions: []auth.Permission{auth.PermUsersView, auth.PermUsersRoles}}
	form.RoleIDs = map[int64]bool{}
	input = applyUserForm(newCurrentUser(13, rolesOnly), stored, allRoles, form)
	if input.Profile != stored.Profile || input.LANCardID != "" || input.Password != "" || !input.IsActive || len(input.RoleIDs) != 0 {
		t.Errorf("only users.roles: %+v", input)
	}
}

// TestNewUserInput checks the roles of a new account: the ticked ones as far as they are assignable, and the
// default roles for whoever may not assign any – whatever the form says, and never a superuser role.
func TestNewUserInput(t *testing.T) {
	defaultRole := auth.Role{ID: 6, IsDefault: true}
	superuserDefault := auth.Role{ID: 7, IsDefault: true, IsSuperuser: true}
	roles := append(slices.Clone(allRoles), defaultRole, superuserDefault)
	form := UserForm{Profile: validTestProfile(), Password: "passwort123", IsActive: true, RoleIDs: map[int64]bool{1: true, 3: true}}

	input := newUserInput(newCurrentUser(10, orgaRole), roles, form)
	if !slices.Equal(input.RoleIDs, []int64{3}) || input.Password != "passwort123" || !input.IsActive {
		t.Errorf("with users.roles: %+v, want role 3 only", input)
	}
	manager := newCurrentUser(13, auth.Role{ID: 5, Permissions: []auth.Permission{auth.PermUsersManage}})
	if input := newUserInput(manager, roles, form); !slices.Equal(input.RoleIDs, []int64{6}) {
		t.Errorf("without users.roles: roles %v, want the default role 6", input.RoleIDs)
	}
}

// TestApplyRoleFormSuperuser checks that a superuser role stores no permissions and never becomes a default role.
func TestApplyRoleFormSuperuser(t *testing.T) {
	form := RoleForm{Name: "Admin", IsDefault: true, IsTeam: true, Permissions: map[auth.Permission]bool{auth.PermUsersView: true}}
	input := applyRoleForm(newCurrentUser(12, adminRole), adminRole, form)
	if len(input.Permissions) != 0 || input.IsDefault || !input.IsTeam {
		t.Errorf("superuser role: %+v", input)
	}
}

// TestTranslateErrors checks where the known errors show up in the form, that the protection of the first and the
// last administrator answers 409 on deletion, and that every other error stays as it is.
func TestTranslateErrors(t *testing.T) {
	fields := []struct {
		err   error
		field string
	}{
		{credentials.ErrEmailTaken, "email"},
		{credentials.ErrPasswordRejected, "password"},
		{&credentials.NameRefusedError{IsFirstNameRefused: true}, "first_name"},
		{&credentials.NameRefusedError{IsLastNameRefused: true}, "last_name"},
		{credentials.ErrAccountRefused, "form"},
		{credentials.ErrUnavailable, "form"},
		{auth.ErrNicknameTaken, "nickname"},
		{auth.ErrLANCardTaken, "lan_card_id"},
		{auth.ErrLastSuperuser, "form"},
		{auth.ErrFirstAdmin, "form"},
	}
	for _, testCase := range fields {
		var fieldErrors web.FieldErrors
		err := translateUserError(fmt.Errorf("saving: %w", testCase.err))
		if !errors.As(err, &fieldErrors) || len(fieldErrors) != 1 || fieldErrors[testCase.field] == "" {
			t.Errorf("%v: got %v, want a message at %q", testCase.err, err, testCase.field)
		}
	}

	var bothNames web.FieldErrors
	if err := translateUserError(&credentials.NameRefusedError{IsFirstNameRefused: true, IsLastNameRefused: true}); !errors.As(err, &bothNames) ||
		len(bothNames) != 2 || bothNames["first_name"] != messages.Text("admin.name_refused") || bothNames["last_name"] != messages.Text("admin.name_refused") {
		t.Errorf("both names refused: got %v", err)
	}
	// Both are an ErrUnavailable as well, but not the same answer
	var refused, unavailable web.FieldErrors
	if !errors.As(translateUserError(credentials.ErrAccountRefused), &refused) || !errors.As(translateUserError(credentials.ErrUnavailable), &unavailable) ||
		refused["form"] != messages.Text("admin.keycloak_refused") || unavailable["form"] != messages.Text("admin.keycloak_unavailable") {
		t.Errorf("refused: %v, unavailable: %v", refused, unavailable)
	}

	checkAnswer(t, "delete the last administrator", translateUserDeletionError(auth.ErrLastSuperuser),
		http.StatusConflict, messages.Text("admin.last_admin_undeletable"))
	checkAnswer(t, "delete the first administrator", translateUserDeletionError(auth.ErrFirstAdmin),
		http.StatusConflict, messages.Text("admin.first_admin_undeletable"))
	checkAnswer(t, "delete while keycloak is down", translateUserDeletionError(userdeletion.ErrKeycloakUnavailable),
		http.StatusServiceUnavailable, messages.Text("keycloaksync.delete_unavailable"))

	var fieldErrors web.FieldErrors
	if err := translateRoleError(auth.ErrRoleNameTaken); !errors.As(err, &fieldErrors) || fieldErrors["name"] == "" {
		t.Errorf("taken role name: got %v", err)
	}
	for _, translate := range []func(error) error{translateUserError, translateUserDeletionError, translateRoleError} {
		if err := translate(auth.ErrChanged); !errors.Is(err, auth.ErrChanged) {
			t.Errorf("an outdated form became %v", err)
		}
		if err := translate(nil); err != nil {
			t.Errorf("no error became %v", err)
		}
	}
}
