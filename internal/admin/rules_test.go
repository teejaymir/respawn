// Unit tests for the rules against privilege escalation in the user and role administration:
// who may edit which account, which roles can be assigned, which permissions a role form
// takes over and who may impersonate whom. All of them are pure functions without database.

package admin

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"respawn/internal/auth"
	"respawn/internal/messages"
)

// ---------- Test accounts ----------

// Roles of the tests: the administrator role, an orga role that manages users and roles of
// users, a helper role that only views users, and a lead role with more permissions than orga.
var (
	adminRole  = auth.Role{ID: 1, Name: "Admin", IsSuperuser: true}
	orgaRole   = auth.Role{ID: 2, Name: "Orga", Permissions: []auth.Permission{auth.PermUsersView, auth.PermUsersManage, auth.PermUsersRoles, auth.PermUsersImpersonate}}
	helperRole = auth.Role{ID: 3, Name: "Helper", Permissions: []auth.Permission{auth.PermUsersView}}
	leadRole   = auth.Role{ID: 4, Name: "Lead", Permissions: []auth.Permission{auth.PermUsersView, auth.PermUsersManage, auth.PermUsersRoles, auth.PermUsersImpersonate, auth.PermRolesManage}}
	allRoles   = []auth.Role{adminRole, orgaRole, helperRole, leadRole}
)

// newAccount returns an active account with the given roles.
func newAccount(id int64, roles ...auth.Role) auth.User {
	return auth.User{ID: id, IsActive: true, Roles: roles}
}

// newCurrentUser returns the logged-in user with the given roles (no impersonation).
func newCurrentUser(id int64, roles ...auth.Role) *auth.CurrentUser {
	return auth.NewCurrentUser(newAccount(id, roles...), nil, "")
}

// ---------- Users ----------

// TestRightsFor checks what the logged-in user may change on an account: nothing on accounts
// with more permissions, no own roles and no deleting oneself or the first administrator.
func TestRightsFor(t *testing.T) {
	orga := newCurrentUser(10, orgaRole)
	helper := newCurrentUser(11, helperRole)
	admin := newCurrentUser(12, adminRole)
	managerWithoutRoles := newCurrentUser(13, auth.Role{ID: 5, Permissions: []auth.Permission{auth.PermUsersView, auth.PermUsersManage}})
	firstAdmin := newAccount(1, adminRole)
	firstAdmin.IsFirstAdmin = true
	weakerAccount := newAccount(20, helperRole)
	strongerAccount := newAccount(21, leadRole)

	testCases := []struct {
		description string
		currentUser *auth.CurrentUser
		target      *auth.User
		want        userRights
	}{
		{"new account by orga", orga, nil, userRights{canEditProfile: true, canEditRoles: true}},
		{"new account by helper", helper, nil, userRights{}},
		{"own account", orga, &orga.User, userRights{canEditProfile: true, isSelf: true}},
		{"account with fewer permissions", orga, &weakerAccount, userRights{canEditProfile: true, canEditRoles: true, canDelete: true}},
		{"account with more permissions", orga, &strongerAccount, userRights{}},
		{"administrator for orga", orga, &firstAdmin, userRights{}},
		{"first administrator for an administrator", admin, &firstAdmin, userRights{canEditProfile: true, canEditRoles: true}},
		{"without users.roles", managerWithoutRoles, &weakerAccount, userRights{canEditProfile: true, canDelete: true}},
		{"view only", helper, &weakerAccount, userRights{}},
	}
	for _, testCase := range testCases {
		if got := rightsFor(testCase.currentUser, testCase.target); got != testCase.want {
			t.Errorf("%s: rightsFor = %+v, want %+v", testCase.description, got, testCase.want)
		}
	}
}

// TestRoleOptions checks that roles with permissions the user lacks are locked, all roles are
// locked when the roles cannot be edited, and the first administrator keeps its superuser role.
func TestRoleOptions(t *testing.T) {
	isDisabled := func(options []roleOption) map[int64]bool {
		disabledByRole := map[int64]bool{}
		for _, option := range options {
			disabledByRole[option.ID] = option.IsDisabled
		}
		return disabledByRole
	}

	// Orga: the administrator and lead roles hold permissions orga lacks
	options := roleOptions(newCurrentUser(10, orgaRole), allRoles, []int64{3}, true, false)
	want := map[int64]bool{1: true, 2: false, 3: false, 4: true}
	if got := isDisabled(options); !maps.Equal(got, want) {
		t.Errorf("orga: disabled = %v, want %v", got, want)
	}
	if !options[2].IsChecked || options[1].IsChecked {
		t.Error("orga: checked state does not follow the selected role IDs")
	}

	// Not editable: everything locked, even for an administrator
	for _, option := range roleOptions(newCurrentUser(12, adminRole), allRoles, nil, false, false) {
		if !option.IsDisabled {
			t.Errorf("not editable: role %d is not disabled", option.ID)
		}
	}

	// First administrator: the superuser role stays locked for an administrator, the rest not
	options = roleOptions(newCurrentUser(12, adminRole), allRoles, []int64{1}, true, true)
	want = map[int64]bool{1: true, 2: false, 3: false, 4: false}
	if got := isDisabled(options); !maps.Equal(got, want) {
		t.Errorf("first administrator: disabled = %v, want %v", got, want)
	}
}

// TestMergeRoles checks that only assignable roles are taken from the form: a tampered form
// with the administrator role adds nothing, and a role the user cannot assign keeps its state.
func TestMergeRoles(t *testing.T) {
	orga := newCurrentUser(10, orgaRole)
	testCases := []struct {
		description string
		current     []int64
		submitted   map[int64]bool
		want        []int64
	}{
		{"assignable role added", nil, map[int64]bool{3: true}, []int64{3}},
		{"assignable role removed", []int64{2, 3}, map[int64]bool{2: true}, []int64{2}},
		{"tampered administrator role", nil, map[int64]bool{1: true, 3: true}, []int64{3}},
		{"administrator role kept although missing in the form", []int64{1}, map[int64]bool{}, []int64{1}},
		{"lead role kept although missing in the form", []int64{4}, map[int64]bool{3: true}, []int64{3, 4}},
		{"unknown role ID ignored", nil, map[int64]bool{99: true}, nil},
	}
	for _, testCase := range testCases {
		got := mergeRoles(orga, allRoles, testCase.current, testCase.submitted)
		if !slices.Equal(got, testCase.want) {
			t.Errorf("%s: mergeRoles = %v, want %v", testCase.description, got, testCase.want)
		}
	}
}

// validTestProfile returns a complete profile.
func validTestProfile() auth.Profile {
	return auth.Profile{
		Nickname: "Lenox", Email: "lena@example.org", FirstName: "Lena", LastName: "Hoffmann",
		Street: "Hauptstraße 1", PostalCode: "49074", City: "Osnabrück",
		BirthDate: time.Date(1995, 4, 12, 0, 0, 0, 0, time.UTC),
	}
}

// TestValidateUserUpdate checks that an incomplete stored profile can be saved unchanged
// (roles, lock), while an edited profile must be complete and the password is always checked.
func TestValidateUserUpdate(t *testing.T) {
	incompleteProfile := auth.Profile{Nickname: "anna", Email: "anna@example.org", FirstName: "Anna"}
	incompleteUser := auth.User{ID: 5, Profile: incompleteProfile}
	completeUser := auth.User{ID: 6, Profile: validTestProfile()}

	editedProfile := incompleteProfile
	editedProfile.Nickname = "anna-neu"

	// From before nicknames were checked for characters nobody can see
	oldProfile := validTestProfile()
	oldProfile.Nickname = "Le\u200Bnox"
	oldUser := auth.User{ID: 7, Profile: oldProfile}
	editedOldProfile := oldProfile
	editedOldProfile.City = "Bremen"

	// From before addresses were checked for letters that only look like another one (Kelvin sign)
	oldEmailProfile := validTestProfile()
	oldEmailProfile.Email = "mar\u212Ao@example.org"
	oldEmailUser := auth.User{ID: 8, Profile: oldEmailProfile}
	editedOldEmailProfile := oldEmailProfile
	editedOldEmailProfile.City = "Bremen"
	brokenOldEmailProfile := editedOldEmailProfile
	brokenOldEmailProfile.City = ""
	otherOldEmailProfile := oldEmailProfile
	otherOldEmailProfile.Email = "mar\u212Aus@example.org"

	testCases := []struct {
		description string
		stored      auth.User
		input       auth.UserInput
		wantFields  []string
	}{
		{"incomplete profile unchanged", incompleteUser, auth.UserInput{Profile: incompleteProfile}, nil},
		{"incomplete profile unchanged with short password", incompleteUser, auth.UserInput{Profile: incompleteProfile, Password: "short"}, []string{"password"}},
		{"incomplete profile edited", incompleteUser, auth.UserInput{Profile: editedProfile}, []string{"last_name", "street", "postal_code", "city", "birth_date"}},
		{"complete profile", completeUser, auth.UserInput{Profile: validTestProfile()}, nil},
		{"complete profile with an old nickname unchanged", oldUser, auth.UserInput{Profile: oldProfile}, nil},
		{"complete profile with an old nickname edited", oldUser, auth.UserInput{Profile: editedOldProfile}, []string{"nickname"}},
		{"complete profile with an old address unchanged", oldEmailUser, auth.UserInput{Profile: oldEmailProfile}, nil},
		{"complete profile with an old address edited elsewhere", oldEmailUser, auth.UserInput{Profile: editedOldEmailProfile}, nil},
		{"complete profile with an old address and an empty city", oldEmailUser, auth.UserInput{Profile: brokenOldEmailProfile}, []string{"city"}},
		{"old address replaced by another one that is refused", oldEmailUser, auth.UserInput{Profile: otherOldEmailProfile}, []string{"email"}},
		{"complete profile with an invalid LAN card", completeUser, auth.UserInput{Profile: validTestProfile(), LANCardID: "04 A1"}, []string{"lan_card_id"}},
	}
	for _, testCase := range testCases {
		fieldErrors := validateUserUpdate(testCase.stored, testCase.input)
		for _, field := range testCase.wantFields {
			if _, hasError := fieldErrors[field]; !hasError {
				t.Errorf("%s: no error for %q (errors %v)", testCase.description, field, fieldErrors)
			}
		}
		if len(fieldErrors) != len(testCase.wantFields) {
			t.Errorf("%s: errors %v, want only %v", testCase.description, fieldErrors, testCase.wantFields)
		}
	}
}

// TestIsSameProfile checks that the birth date is compared as a moment (the form and the
// database may use different time zones) and every other field exactly.
func TestIsSameProfile(t *testing.T) {
	stored := validTestProfile()
	sameMomentElsewhere := stored
	sameMomentElsewhere.BirthDate = stored.BirthDate.In(time.FixedZone("UTC+2", 2*60*60))
	if !isSameProfile(stored, sameMomentElsewhere) {
		t.Error("same birth date in another time zone counts as different")
	}
	otherDay := stored
	otherDay.BirthDate = stored.BirthDate.AddDate(0, 0, 1)
	if isSameProfile(stored, otherDay) {
		t.Error("different birth date counts as the same")
	}
	otherClan := stored
	otherClan.Clan = "Clan"
	if isSameProfile(stored, otherClan) {
		t.Error("different clan counts as the same")
	}
}

// TestImpersonationError checks the rules for taking over an account: not nested, not
// oneself, not locked accounts and not accounts with more permissions.
func TestImpersonationError(t *testing.T) {
	orga := newCurrentUser(10, orgaRole)
	impersonating := auth.NewCurrentUser(newAccount(10, orgaRole), &auth.User{ID: 99}, "")
	lockedAccount := newAccount(20, helperRole)
	lockedAccount.IsActive = false

	testCases := []struct {
		description string
		currentUser *auth.CurrentUser
		target      auth.User
		wantStatus  int // 0 = allowed
	}{
		{"allowed", orga, newAccount(20, helperRole), 0},
		{"nested", impersonating, newAccount(20, helperRole), http.StatusConflict},
		{"oneself", orga, orga.User, http.StatusConflict},
		{"locked account", orga, lockedAccount, http.StatusConflict},
		{"more permissions", orga, newAccount(21, leadRole), http.StatusForbidden},
		{"administrator", orga, newAccount(22, adminRole), http.StatusForbidden},
	}
	for _, testCase := range testCases {
		userError := impersonationError(testCase.currentUser, testCase.target)
		gotStatus := 0
		if userError != nil {
			gotStatus = userError.Status
		}
		if gotStatus != testCase.wantStatus {
			t.Errorf("%s: status %d, want %d", testCase.description, gotStatus, testCase.wantStatus)
		}
	}

	// The button also needs the permission users.impersonate
	if canImpersonate(newCurrentUser(13, auth.Role{ID: 5, Permissions: []auth.Permission{auth.PermUsersView}}), newAccount(20)) {
		t.Error("button shown without users.impersonate")
	}
	if !canImpersonate(orga, newAccount(20, helperRole)) {
		t.Error("button missing although allowed")
	}
}

// ---------- Roles ----------

// newRoleFormRequest builds a POST request of the role form with the given permissions.
func newRoleFormRequest(permissions ...auth.Permission) *http.Request {
	form := url.Values{"name": {"Helfer"}, "color": {"#AABBCC"}, "is_default": {"on"}}
	for _, permission := range permissions {
		form.Add("permissions", string(permission))
	}
	request := httptest.NewRequest(http.MethodPost, "/admin/roles/3", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return request
}

// roleFormInput reads the request and takes over what the user may change, as creating and saving a role do.
func roleFormInput(request *http.Request, currentUser *auth.CurrentUser, stored auth.Role) auth.RoleInput {
	return applyRoleForm(currentUser, stored, readRoleForm(request))
}

// TestReadRoleForm checks that permissions the editor lacks keep their stored state: a stored
// one stays although the form misses it, a submitted one is ignored.
func TestReadRoleForm(t *testing.T) {
	orga := newCurrentUser(10, orgaRole) // lacks roles.manage

	// A stored permission the editor lacks stays; an own one follows the form
	input := roleFormInput(newRoleFormRequest(auth.PermUsersView), orga, auth.Role{Permissions: []auth.Permission{auth.PermRolesManage, auth.PermUsersManage}})
	if !slices.Contains(input.Permissions, auth.PermRolesManage) {
		t.Errorf("stored foreign permission lost: %v", input.Permissions)
	}
	if slices.Contains(input.Permissions, auth.PermUsersManage) {
		t.Errorf("own permission not removed: %v", input.Permissions)
	}
	if !slices.Contains(input.Permissions, auth.PermUsersView) {
		t.Errorf("own permission not added: %v", input.Permissions)
	}

	// A submitted permission the editor lacks is ignored
	input = roleFormInput(newRoleFormRequest(auth.PermRolesManage), orga, auth.Role{})
	if slices.Contains(input.Permissions, auth.PermRolesManage) {
		t.Errorf("foreign permission taken from the form: %v", input.Permissions)
	}

	// An administrator takes everything from the form; the input is normalized
	input = roleFormInput(newRoleFormRequest(auth.PermRolesManage), newCurrentUser(12, adminRole), auth.Role{})
	if !slices.Equal(input.Permissions, []auth.Permission{auth.PermRolesManage}) {
		t.Errorf("administrator: permissions %v", input.Permissions)
	}
	if !input.IsDefault || input.Color != "#aabbcc" || input.Name != "Helfer" {
		t.Errorf("administrator: fields %+v", input)
	}
}

// TestReadRoleFormTeamProperties checks that only administrators change "team", and that a team
// role keeps "default role" as well; a role outside the team may still become a default role.
func TestReadRoleFormTeamProperties(t *testing.T) {
	editor, administrator := newCurrentUser(10, leadRole), newCurrentUser(12, adminRole)
	testCases := []struct {
		description           string
		currentUser           *auth.CurrentUser
		stored                auth.Role
		isTeam, isDefault     bool // sent with the form
		wantTeam, wantDefault bool
	}{
		{"editor creates a team role", editor, auth.Role{}, true, false, false, false},
		{"editor creates a default role", editor, auth.Role{}, false, true, false, true},
		{"editor sets both on another role", editor, auth.Role{ID: 3}, true, true, false, true},
		{"editor sets default on a team role", editor, auth.Role{ID: 3, IsTeam: true}, true, true, true, false},
		{"editor removes both from a team role", editor, auth.Role{ID: 3, IsTeam: true, IsDefault: true}, false, false, true, true},
		{"administrator creates a team role", administrator, auth.Role{}, true, true, true, true},
		{"administrator removes both", administrator, auth.Role{ID: 3, IsTeam: true, IsDefault: true}, false, false, false, false},
	}
	for _, testCase := range testCases {
		form := url.Values{"name": {"Helfer"}}
		if testCase.isTeam {
			form.Set("is_team", "on")
		}
		if testCase.isDefault {
			form.Set("is_default", "on")
		}
		request := httptest.NewRequest(http.MethodPost, "/admin/roles/3", strings.NewReader(form.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		input := roleFormInput(request, testCase.currentUser, testCase.stored)
		if input.IsTeam != testCase.wantTeam || input.IsDefault != testCase.wantDefault {
			t.Errorf("%s: team %v, default %v, want %v, %v", testCase.description, input.IsTeam, input.IsDefault,
				testCase.wantTeam, testCase.wantDefault)
		}
	}
}

// TestCheckSecondFactorRemoval checks who may remove the one-time code of whom: not the own one, not one of an account with more
// permissions, and nobody during an impersonation.
func TestCheckSecondFactorRemoval(t *testing.T) {
	impersonator := newAccount(12, adminRole)
	for _, testCase := range []struct {
		name        string
		currentUser *auth.CurrentUser
		target      auth.User
		want        error
	}{
		{"weaker account", newCurrentUser(10, orgaRole), newAccount(20, helperRole), nil},
		{"same permissions", newCurrentUser(10, orgaRole), newAccount(21, orgaRole), nil},
		{"more permissions", newCurrentUser(10, orgaRole), newAccount(22, leadRole), forbidden(messages.Text("admin.user_manage_forbidden"))},
		{"without users.manage", newCurrentUser(11, helperRole), newAccount(20, helperRole), forbidden(messages.Text("admin.user_manage_forbidden"))},
		{"own account", newCurrentUser(10, orgaRole), newAccount(10, orgaRole), forbidden(messages.Text("admin.user_second_factor_own"))},
		{"own account of an administrator", newCurrentUser(12, adminRole), newAccount(12, adminRole), forbidden(messages.Text("admin.user_second_factor_own"))},
		{"during an impersonation", auth.NewCurrentUser(newAccount(10, orgaRole), &impersonator, ""), newAccount(20, helperRole),
			forbidden(messages.Text("admin.locked_during_impersonation"))},
	} {
		if err := checkSecondFactorRemoval(testCase.currentUser, testCase.target); !reflect.DeepEqual(err, testCase.want) {
			t.Errorf("%s: %v, want %v", testCase.name, err, testCase.want)
		}
	}
}
