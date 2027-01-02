package security

import (
	"context"
	"testing"

	"respawn/internal/auth"
)

// TestKnownCredentialsOnlyForAdministrators checks that nobody else gets the findings, not even with the permission of the page. The
// service has no store: whoever is not an administrator must not even cause the question to the database.
func TestKnownCredentialsOnlyForAdministrators(t *testing.T) {
	service := &Service{}
	service.CheckKnownCredentials(KnownCredentialCheck{SampleEmailDomain: "respawn.test", IsDatabasePasswordKnown: true,
		IsKeycloakSecretKnown: func() bool { return true }})
	guardRole := auth.Role{ID: 2, Permissions: []auth.Permission{PermManage}}
	for name, viewer := range map[string]*auth.CurrentUser{
		"nobody":                  nil,
		"without a role":          auth.NewCurrentUser(auth.User{ID: 1, IsActive: true}, nil, ""),
		"only security.manage":    auth.NewCurrentUser(auth.User{ID: 2, IsActive: true, Roles: []auth.Role{guardRole}}, nil, ""),
		"taken over by the admin": auth.NewCurrentUser(auth.User{ID: 2, IsActive: true, Roles: []auth.Role{guardRole}}, &auth.User{ID: 1}, ""),
	} {
		known, err := service.KnownCredentials(context.Background(), viewer)
		if err != nil || known != (KnownCredentials{}) {
			t.Errorf("%s: got %+v, %v, want nothing", name, known, err)
		}
	}
}

// TestKnownCredentialsWithoutCheck checks that the development system, where the check is never switched on, finds nothing.
func TestKnownCredentialsWithoutCheck(t *testing.T) {
	administrator := auth.NewCurrentUser(auth.User{ID: 1, IsActive: true, Roles: []auth.Role{{ID: 1, IsSuperuser: true}}}, nil, "")
	known, err := (&Service{}).KnownCredentials(context.Background(), administrator)
	if err != nil || known.IsAny() {
		t.Errorf("got %+v, %v, want nothing", known, err)
	}
}
