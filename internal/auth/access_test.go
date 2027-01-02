// Unit tests for the permission rules (Access.Covers, CanManage, CanAssign) and the limits of
// passwords and roles.

package auth

import (
	"strings"
	"testing"
)

// Roles of the tests.
var (
	testAdminRole  = Role{ID: 1, IsSuperuser: true}
	testOrgaRole   = Role{ID: 2, Permissions: []Permission{PermUsersView, PermUsersManage}}
	testHelperRole = Role{ID: 3, Permissions: []Permission{PermUsersView}}
	testOtherRole  = Role{ID: 4, Permissions: []Permission{PermRolesManage}}
)

// TestAccessCovers checks that a superuser covers everything, nobody else covers a superuser,
// and otherwise the other permissions must be a subset.
func TestAccessCovers(t *testing.T) {
	testCases := []struct {
		description string
		own, other  []Role
		want        bool
	}{
		{"superuser covers superuser", []Role{testAdminRole}, []Role{testAdminRole}, true},
		{"superuser covers permissions", []Role{testAdminRole}, []Role{testOrgaRole, testOtherRole}, true},
		{"permissions never cover a superuser", []Role{testOrgaRole, testOtherRole}, []Role{testAdminRole}, false},
		{"superset", []Role{testOrgaRole}, []Role{testHelperRole}, true},
		{"same permissions", []Role{testOrgaRole}, []Role{testOrgaRole}, true},
		{"subset", []Role{testHelperRole}, []Role{testOrgaRole}, false},
		{"disjoint", []Role{testOrgaRole}, []Role{testOtherRole}, false},
		{"union of two roles", []Role{testHelperRole, testOtherRole}, []Role{testOtherRole, testHelperRole}, true},
		{"nothing covers nothing", nil, nil, true},
		{"nothing does not cover permissions", nil, []Role{testHelperRole}, false},
	}
	for _, testCase := range testCases {
		got := accessFromRoles(testCase.own).Covers(accessFromRoles(testCase.other))
		if got != testCase.want {
			t.Errorf("%s: Covers = %v, want %v", testCase.description, got, testCase.want)
		}
	}
}

// TestCanManageAndAssign checks both rules against privilege escalation, including the nil
// user of anonymous requests.
func TestCanManageAndAssign(t *testing.T) {
	orga := NewCurrentUser(User{ID: 1, Roles: []Role{testOrgaRole}}, nil, "")
	if !orga.CanManage(User{Roles: []Role{testHelperRole}}) {
		t.Error("orga cannot manage a helper")
	}
	if orga.CanManage(User{Roles: []Role{testAdminRole}}) {
		t.Error("orga can manage an administrator")
	}
	if orga.CanManage(User{Roles: []Role{testHelperRole, testOtherRole}}) {
		t.Error("orga can manage an account with a foreign permission")
	}
	if !orga.CanAssign(testHelperRole) || orga.CanAssign(testAdminRole) || orga.CanAssign(testOtherRole) {
		t.Error("CanAssign does not follow the own permissions")
	}

	var anonymous *CurrentUser
	if anonymous.CanManage(User{}) || anonymous.CanAssign(Role{}) || anonymous.Can(PermUsersView) || anonymous.IsSuperuser() {
		t.Error("nil user has rights")
	}
}

// TestValidatePassword checks the limits: at least 8 characters (counted as runes), at most
// 72 bytes (the limit of bcrypt), so multi-byte characters reach the upper limit sooner, and no NUL byte.
func TestValidatePassword(t *testing.T) {
	testCases := []struct {
		description string
		password    string
		isValid     bool
	}{
		{"empty", "", false},
		{"7 characters", "abcdefg", false},
		{"8 characters", "abcdefgh", true},
		{"72 bytes", strings.Repeat("a", 72), true},
		{"73 bytes", strings.Repeat("a", 73), false},
		{"7 emojis", strings.Repeat("🎮", 7), false},
		{"8 emojis (32 bytes)", strings.Repeat("🎮", 8), true},
		{"18 emojis (72 bytes)", strings.Repeat("🎮", 18), true},
		{"19 emojis (76 bytes)", strings.Repeat("🎮", 19), false},
		{"with a NUL byte", "abcdefgh\x00", false},
	}
	for _, testCase := range testCases {
		err := ValidatePassword(testCase.password)
		if (err == nil) != testCase.isValid {
			t.Errorf("%s: error %v, want valid %v", testCase.description, err, testCase.isValid)
		}
	}
}

// TestRoleInputValidate checks name length, description length and the color format after
// Normalize.
func TestRoleInputValidate(t *testing.T) {
	testCases := []struct {
		description   string
		input         RoleInput
		expectedField string // empty = valid
	}{
		{"valid", RoleInput{Name: "Orga", Color: "#AABBCC"}, ""},
		{"default color", RoleInput{Name: "Orga"}, ""},
		{"name too short", RoleInput{Name: " O "}, "name"},
		{"name 40 characters", RoleInput{Name: strings.Repeat("ä", 40)}, ""},
		{"name too long", RoleInput{Name: strings.Repeat("ä", 41)}, "name"},
		{"description too long", RoleInput{Name: "Orga", Description: strings.Repeat("a", 201)}, "description"},
		{"name with zero-width space", RoleInput{Name: "Or\u200Bga"}, "name"},
		{"name with NUL", RoleInput{Name: "Or\x00ga"}, "name"},
		{"description with line break", RoleInput{Name: "Orga", Description: "a\nb"}, "description"},
		{"description with broken UTF-8", RoleInput{Name: "Orga", Description: "a\xffb"}, "description"},
		{"color without hash", RoleInput{Name: "Orga", Color: "aabbcc"}, "color"},
		{"color as CSS", RoleInput{Name: "Orga", Color: "red;background:url(x)"}, "color"},
	}
	for _, testCase := range testCases {
		input := testCase.input
		input.Normalize()
		fieldErrors := input.Validate()
		if testCase.expectedField == "" {
			if len(fieldErrors) > 0 {
				t.Errorf("%s: unexpected errors %v", testCase.description, fieldErrors)
			}
			continue
		}
		if _, hasError := fieldErrors[testCase.expectedField]; !hasError || len(fieldErrors) != 1 {
			t.Errorf("%s: errors %v, want only %q", testCase.description, fieldErrors, testCase.expectedField)
		}
	}
}
