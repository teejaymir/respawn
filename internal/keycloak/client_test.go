package keycloak

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"testing"
	"time"

	"respawn/internal/keycloak/keycloaktest"
)

// settingsFor returns usable settings that point at the fake realm.
func settingsFor(fake *keycloaktest.Server) Settings {
	return Settings{
		IsEnabled: true, IssuerURL: fake.IssuerURL(), ClientID: "respawn", ClientSecret: "respawn-secret",
		AllowsNewUsers: true,
	}
}

// newTestClient starts a fake realm and builds a client for it.
func newTestClient(t *testing.T) (*Client, *keycloaktest.Server) {
	t.Helper()
	fake := keycloaktest.NewServer()
	t.Cleanup(fake.Close)
	client, err := newClient(context.Background(), settingsFor(fake), &http.Client{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return client, fake
}

// TestAuthenticateSuccess checks that the identity comes from the verified ID token.
func TestAuthenticateSuccess(t *testing.T) {
	client, fake := newTestClient(t)
	id := fake.AddUser(keycloaktest.User{Email: "Anna@Example.org", Password: "geheim123", FirstName: "Anna",
		LastName: "Beispiel", IsEnabled: true, IsEmailVerified: true})

	identity, err := client.Authenticate(context.Background(), "anna@example.org", "geheim123", "")
	if err != nil {
		t.Fatal(err)
	}
	want := Identity{Subject: id, Email: "Anna@Example.org", IsEmailVerified: true,
		PreferredUsername: "Anna@Example.org", GivenName: "Anna", FamilyName: "Beispiel"}
	if identity != want {
		t.Errorf("identity = %+v, want %+v", identity, want)
	}
}

// TestAuthenticateFailures checks the mapping of Keycloak's answers to errors.
func TestAuthenticateFailures(t *testing.T) {
	client, fake := newTestClient(t)
	fake.AddUser(keycloaktest.User{Email: "ok@example.org", Password: "geheim123", IsEnabled: true})
	fake.AddUser(keycloaktest.User{Email: "off@example.org", Password: "geheim123", IsEnabled: false})
	fake.AddUser(keycloaktest.User{Email: "todo@example.org", Password: "geheim123", IsEnabled: true,
		RequiredActions: []string{"VERIFY_EMAIL"}})

	cases := []struct {
		name, email, password string
		want                  error
	}{
		{"wrong password", "ok@example.org", "falsch", ErrInvalidCredentials},
		{"unknown user", "nobody@example.org", "geheim123", ErrInvalidCredentials},
		{"disabled", "off@example.org", "geheim123", ErrAccountDisabled},
		{"required action", "todo@example.org", "geheim123", ErrAccountNotReady},
	}
	for _, testCase := range cases {
		if _, err := client.Authenticate(context.Background(), testCase.email, testCase.password, ""); !errors.Is(err, testCase.want) {
			t.Errorf("%s: err = %v, want %v", testCase.name, err, testCase.want)
		}
	}
}

// TestAuthenticateWrongClientSecret checks that a rejected client is a configuration
// problem (ErrUnavailable), not a wrong password of the user.
func TestAuthenticateWrongClientSecret(t *testing.T) {
	client, fake := newTestClient(t)
	fake.AddUser(keycloaktest.User{Email: "ok@example.org", Password: "geheim123", IsEnabled: true})
	fake.SetClient("respawn", "another-secret")

	if _, err := client.Authenticate(context.Background(), "ok@example.org", "geheim123", ""); !errors.Is(err, ErrUnavailable) {
		t.Errorf("err = %v, want ErrUnavailable", err)
	}
}

// TestIssuerMismatch checks that a discovery document with another issuer is refused.
func TestIssuerMismatch(t *testing.T) {
	fake := keycloaktest.NewServer()
	defer fake.Close()
	fake.SetAdvertisedIssuer("https://id.example.org/realms/other")

	_, err := newClient(context.Background(), settingsFor(fake), &http.Client{Timeout: 5 * time.Second})
	var mismatch *issuerMismatchError
	if !errors.Is(err, ErrUnavailable) || !errors.As(err, &mismatch) {
		t.Fatalf("err = %v, want ErrUnavailable with issuer mismatch", err)
	}
	if mismatch.Actual != "https://id.example.org/realms/other" || mismatch.Expected != fake.IssuerURL() {
		t.Errorf("mismatch = %+v", mismatch)
	}
}

// TestInternalURLRewriting checks the backchannel: the realm advertises an unreachable
// public address, discovery runs over the internal URL and all endpoints are rewritten.
func TestInternalURLRewriting(t *testing.T) {
	fake := keycloaktest.NewServer()
	defer fake.Close()
	publicIssuer := "http://keycloak.invalid/realms/" + keycloaktest.RealmName
	fake.SetAdvertisedIssuer(publicIssuer)
	fake.AddUser(keycloaktest.User{Email: "ok@example.org", Password: "geheim123", IsEnabled: true})

	settings := settingsFor(fake)
	settings.IssuerURL = publicIssuer
	settings.InternalURL = fake.IssuerURL()
	client, err := newClient(context.Background(), settings, &http.Client{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Authenticate(context.Background(), "ok@example.org", "geheim123", ""); err != nil {
		t.Errorf("Authenticate via internal URL: %v", err)
	}
	if count, err := client.CountUsers(context.Background()); err != nil || count != 1 {
		t.Errorf("CountUsers = %d, %v", count, err)
	}
}

// TestForeignSignatureRejected checks that an ID token signed by an unknown key is never accepted.
func TestForeignSignatureRejected(t *testing.T) {
	client, fake := newTestClient(t)
	fake.AddUser(keycloaktest.User{Email: "ok@example.org", Password: "geheim123", IsEnabled: true})
	fake.SetSignsWithForeignKey(true)

	if _, err := client.Authenticate(context.Background(), "ok@example.org", "geheim123", ""); !errors.Is(err, ErrUnavailable) {
		t.Errorf("err = %v, want ErrUnavailable", err)
	}
}

// TestAdminUsers checks counting, finding, creating, duplicate and password policy.
func TestAdminUsers(t *testing.T) {
	client, fake := newTestClient(t)
	ctx := context.Background()
	fake.AddUser(keycloaktest.User{Email: "first@example.org", Password: "geheim123", IsEnabled: true})
	fake.SetMinimumPasswordLength(8)

	if count, err := client.CountUsers(ctx); err != nil || count != 1 {
		t.Errorf("CountUsers = %d, %v", count, err)
	}
	// The service account token is fetched once and reused for the following calls
	if _, err := client.CountUsers(ctx); err != nil || fake.TokenRequests() != 1 {
		t.Errorf("token requests = %d, want 1 (err %v)", fake.TokenRequests(), err)
	}

	found, err := client.FindUserByEmail(ctx, "FIRST@example.org")
	if err != nil || found == nil || found.Email != "first@example.org" || !found.IsEnabled {
		t.Errorf("FindUserByEmail = %+v, %v", found, err)
	}
	if missing, err := client.FindUserByEmail(ctx, "missing@example.org"); err != nil || missing != nil {
		t.Errorf("FindUserByEmail(missing) = %+v, %v", missing, err)
	}

	subject, err := client.CreateUser(ctx, NewUser{Email: "new@example.org", FirstName: "Neu", LastName: "Nutzer", Password: "langgenug1", IsEmailVerified: true})
	if err != nil || subject == "" {
		t.Fatalf("CreateUser = %q, %v", subject, err)
	}
	created, isFound := fake.User(subject)
	if !isFound || created.Email != "new@example.org" || created.FirstName != "Neu" || !created.IsEnabled || !created.IsEmailVerified {
		t.Errorf("created user = %+v", created)
	}

	if _, err := client.CreateUser(ctx, NewUser{Email: "new@example.org", Password: "langgenug1"}); !errors.Is(err, ErrEmailTaken) {
		t.Errorf("duplicate: err = %v, want ErrEmailTaken", err)
	}
	if users := fake.Users(); len(users) != 2 {
		t.Errorf("users after duplicate = %d, want 2", len(users))
	}

	_, err = client.CreateUser(ctx, NewUser{Email: "weak@example.org", Password: "kurz"})
	var policyError *PasswordPolicyError
	if !errors.As(err, &policyError) || policyError.Message == "" {
		t.Errorf("weak password: err = %v, want *PasswordPolicyError", err)
	}

	// Without password the account is created on purpose (later versions rely on it)
	passwordlessSubject, err := client.CreateUser(ctx, NewUser{Email: "nopassword@example.org"})
	if err != nil {
		t.Fatal(err)
	}
	if methods, err := client.LoginMethods(ctx, passwordlessSubject); err != nil || methods != (LoginMethods{}) {
		t.Errorf("LoginMethods(passwordless) = %+v, %v", methods, err)
	}
}

// TestSimilarEmail checks which addresses the search takes as equal, like Keycloak 26.8.1, and that HasExactEmail is stricter.
func TestSimilarEmail(t *testing.T) {
	client, fake := newTestClient(t)
	for _, email := range []string{"kelvins@example.org", "ümit@example.org", "anna@müller.de", "åsa@example.org", "ωmega@example.org"} {
		fake.AddUser(keycloaktest.User{Email: email, IsEnabled: true})
	}
	for _, test := range []struct {
		email, stored    string
		isFound, isExact bool
	}{
		{"kelvins@example.org", "kelvins@example.org", true, true},
		{"KELVINS@Example.ORG", "kelvins@example.org", true, true},
		{"\u212aelvins@example.org", "kelvins@example.org", true, false},  // Kelvin sign
		{"kelvin\u017f@example.org", "kelvins@example.org", false, false}, // long s
		{"kelvins@example.org.org", "kelvins@example.org", false, false},
		{"Ümit@example.org", "ümit@example.org", true, true},
		{"umit@example.org", "ümit@example.org", false, false},
		{"Anna@MÜLLER.de", "anna@müller.de", true, true},
		{"\u00c5sa@example.org", "åsa@example.org", true, true},      // A with ring
		{"\u212bsa@example.org", "åsa@example.org", true, false},     // Angstrom sign
		{"\u03a9mega@example.org", "ωmega@example.org", true, true},  // Omega
		{"\u2126mega@example.org", "ωmega@example.org", true, false}, // Ohm sign
	} {
		found, err := client.FindUserByEmail(context.Background(), test.email)
		if err != nil || (found != nil) != test.isFound {
			t.Errorf("FindUserByEmail(%q) = %+v, %v, want found: %t", test.email, found, err, test.isFound)
			continue
		}
		if found != nil && found.HasExactEmail(test.email) != test.isExact {
			t.Errorf("HasExactEmail(%q) = %t, want %t", test.email, !test.isExact, test.isExact)
		}
		if identity := (Identity{Email: test.stored}); identity.HasExactEmail(test.email) != test.isExact {
			t.Errorf("Identity.HasExactEmail(%q) = %t, want %t", test.email, !test.isExact, test.isExact)
		}
	}
}

// TestNewUserState checks what a new user is allowed: it is unverified unless the caller says otherwise, and disabled only while it awaits
// its confirmation.
func TestNewUserState(t *testing.T) {
	client, fake := newTestClient(t)
	for number, test := range []struct {
		user                  NewUser
		isEnabled, isVerified bool
	}{
		{NewUser{}, true, false},
		{NewUser{IsEmailVerified: true}, true, true},
		{NewUser{IsAwaitingEmailConfirmation: true}, false, false},
	} {
		test.user.Email = fmt.Sprintf("state%d@example.org", number)
		subject, err := client.CreateUser(context.Background(), test.user)
		if err != nil {
			t.Fatal(err)
		}
		if created, _ := fake.User(subject); created.IsEnabled != test.isEnabled || created.IsEmailVerified != test.isVerified {
			t.Errorf("%+v: enabled %t, verified %t, want %t, %t", test.user, created.IsEnabled, created.IsEmailVerified, test.isEnabled, test.isVerified)
		}
	}
}

// TestStoredEmail checks that the fake keeps addresses in lower case like Keycloak 26.8.1, whoever creates or changes them through the API.
func TestStoredEmail(t *testing.T) {
	client, fake := newTestClient(t)
	ctx := context.Background()
	subject, err := client.CreateUser(ctx, NewUser{Email: "Ümit@Example.org"})
	if err != nil {
		t.Fatal(err)
	}
	if user, _ := fake.User(subject); user.Email != "ümit@example.org" {
		t.Errorf("created with the address %q", user.Email)
	}
	email, isVerified := "Anna@MÜLLER.de", true
	if err := client.UpdateAccount(ctx, subject, AccountChanges{Email: &email, IsEmailVerified: &isVerified}); err != nil {
		t.Fatal(err)
	}
	if user, _ := fake.User(subject); user.Email != "anna@müller.de" {
		t.Errorf("changed to the address %q", user.Email)
	}
}

// TestAdminPasswordAndEmail checks LoginMethods, SetPassword and UpdateEmail.
func TestAdminPasswordAndEmail(t *testing.T) {
	client, fake := newTestClient(t)
	ctx := context.Background()
	fake.SetMinimumPasswordLength(8)
	subject := fake.AddUser(keycloaktest.User{Email: "a@example.org", Password: "geheim123", IsEnabled: true})
	otherSubject := fake.AddUser(keycloaktest.User{Email: "b@example.org", IsEnabled: true})

	if methods, err := client.LoginMethods(ctx, subject); err != nil || methods != (LoginMethods{HasPassword: true}) {
		t.Errorf("LoginMethods = %+v, %v", methods, err)
	}
	if methods, err := client.LoginMethods(ctx, otherSubject); err != nil || methods != (LoginMethods{}) {
		t.Errorf("LoginMethods(none) = %+v, %v", methods, err)
	}

	if err := client.SetPassword(ctx, otherSubject, "neuespasswort"); err != nil {
		t.Fatal(err)
	}
	if methods, _ := client.LoginMethods(ctx, otherSubject); !methods.HasPassword {
		t.Error("password should be set")
	}
	var policyError *PasswordPolicyError
	if err := client.SetPassword(ctx, otherSubject, "kurz"); !errors.As(err, &policyError) {
		t.Errorf("weak password: err = %v, want *PasswordPolicyError", err)
	}

	if _, err := client.UpdateEmail(ctx, subject, "renamed@example.org", true); err != nil {
		t.Fatal(err)
	}
	if user, _ := fake.User(subject); user.Email != "renamed@example.org" {
		t.Errorf("email = %q", user.Email)
	}
	if _, err := client.UpdateEmail(ctx, subject, "b@example.org", true); !errors.Is(err, ErrEmailTaken) {
		t.Errorf("duplicate: err = %v, want ErrEmailTaken", err)
	}
}

// TestUnavailable checks that a Keycloak that answers 503 is ErrUnavailable everywhere.
func TestUnavailable(t *testing.T) {
	client, fake := newTestClient(t)
	fake.SetUnavailable(true)
	if _, err := client.Authenticate(context.Background(), "a@example.org", "x", ""); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Authenticate err = %v, want ErrUnavailable", err)
	}
	if _, err := client.CountUsers(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Errorf("CountUsers err = %v, want ErrUnavailable", err)
	}
}

// newTestService builds a service without database around the given settings.
func newTestService(settings Settings) *Service {
	return &Service{log: slog.New(slog.DiscardHandler), httpClient: &http.Client{Timeout: 5 * time.Second}, settings: settings}
}

// TestConnectionReport checks the report for a reachable, an unavailable and an unconfigured Keycloak.
func TestConnectionReport(t *testing.T) {
	fake := keycloaktest.NewServer()
	defer fake.Close()
	fake.AddUser(keycloaktest.User{Email: "a@example.org", IsEnabled: true})
	service := newTestService(settingsFor(fake))

	report := service.TestConnection(context.Background())
	if len(report.Steps) != 3 {
		t.Fatalf("steps = %+v, want 3", report.Steps)
	}
	for _, step := range report.Steps {
		if !step.IsOK {
			t.Errorf("step %q failed: %s", step.Name, step.Detail)
		}
	}

	fake.SetUnavailable(true)
	report = service.TestConnection(context.Background())
	if len(report.Steps) != 1 || report.Steps[0].IsOK {
		t.Errorf("unavailable: report = %+v, want one failed step", report)
	}

	unconfigured := newTestService(Settings{})
	report = unconfigured.TestConnection(context.Background())
	if len(report.Steps) != 1 || report.Steps[0].IsOK {
		t.Errorf("unconfigured: report = %+v, want one failed step", report)
	}
}

// TestClientBuildBackoff checks that a failed build is not repeated within the retry
// interval (a down Keycloak must not slow every login down) and is repeated afterwards.
func TestClientBuildBackoff(t *testing.T) {
	fake := keycloaktest.NewServer()
	defer fake.Close()
	service := newTestService(settingsFor(fake))
	service.retryInterval = time.Hour

	fake.SetUnavailable(true)
	if _, err := service.Client(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
	fake.SetUnavailable(false)
	if _, err := service.Client(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Errorf("within the retry interval the failed build must not be repeated, got %v", err)
	}
	service.retryInterval = 0
	if _, err := service.Client(context.Background()); err != nil {
		t.Fatalf("after the retry interval the build must succeed: %v", err)
	}
}

// TestCancelledBuildIsNotRemembered checks that a request that ended during the discovery does not make the next
// ones wait for the retry interval: any visitor could switch Keycloak off for everybody otherwise.
func TestCancelledBuildIsNotRemembered(t *testing.T) {
	fake := keycloaktest.NewServer()
	defer fake.Close()
	service := newTestService(settingsFor(fake))
	service.retryInterval = time.Hour

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.Client(cancelled); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("cancelled: err = %v, want ErrUnavailable", err)
	}
	if _, err := service.Client(context.Background()); err != nil {
		t.Errorf("next request: err = %v, want a client", err)
	}
}

// TestAuthenticateOwnTimeout checks that the time limit of the HTTP client counts as an unavailable Keycloak while the
// request that asked goes on.
func TestAuthenticateOwnTimeout(t *testing.T) {
	fake := keycloaktest.NewServer()
	defer fake.Close()
	service := newTestService(settingsFor(fake))
	client, err := service.Client(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	fake.AnswerTokenRequests(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	client.httpClient = &http.Client{Timeout: 50 * time.Millisecond}
	if _, err := client.Authenticate(context.Background(), "a@example.org", "passwort123", ""); !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrRequestRefused) {
		t.Errorf("err = %v, want ErrUnavailable", err)
	}
}

// TestClientIsNotCachedAfterFailure checks that a failed build is retried on the next call
// (the test service has no retry interval).
func TestClientIsNotCachedAfterFailure(t *testing.T) {
	fake := keycloaktest.NewServer()
	defer fake.Close()
	service := newTestService(settingsFor(fake))

	fake.SetUnavailable(true)
	if _, err := service.Client(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
	fake.SetUnavailable(false)
	first, err := service.Client(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if second, _ := service.Client(context.Background()); second != first {
		t.Error("the built client should be cached")
	}

	var nilService *Service
	if nilService.IsEnabled() {
		t.Error("nil service must report disabled")
	}
	if _, err := newTestService(Settings{}).Client(context.Background()); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("err = %v, want ErrNotConfigured", err)
	}
}

// TestListUsersPages checks that ListUsers returns the realm in pages.
func TestListUsersPages(t *testing.T) {
	client, fake := newTestClient(t)
	for _, email := range []string{"a@example.org", "b@example.org", "c@example.org"} {
		fake.AddUser(keycloaktest.User{Email: email, IsEnabled: true})
	}
	firstPage, err := client.ListUsers(context.Background(), 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	secondPage, err := client.ListUsers(context.Background(), 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(firstPage) != 2 || len(secondPage) != 1 || secondPage[0].Email != "c@example.org" {
		t.Errorf("pages = %+v / %+v", firstPage, secondPage)
	}
}

// ---------- Groups and account updates ----------

// newGroupTestClient returns a client, its fake and a fixed context.
func newGroupTestClient(t *testing.T) (context.Context, *Client, *keycloaktest.Server) {
	t.Helper()
	client, fake := newTestClient(t)
	return context.Background(), client, fake
}

// TestTopLevelGroups checks find, create and duplicate creation of top-level groups, and that
// the search ignores the parents Keycloak returns for matching subgroups.
func TestTopLevelGroups(t *testing.T) {
	ctx, client, fake := newGroupTestClient(t)

	if found, err := client.FindTopLevelGroup(ctx, "Respawn"); err != nil || found != nil {
		t.Fatalf("find without group = %v, %v; want nil, nil", found, err)
	}
	groupID, err := client.CreateTopLevelGroup(ctx, "Respawn")
	if err != nil || groupID == "" {
		t.Fatalf("create = %q, %v", groupID, err)
	}
	found, err := client.FindTopLevelGroup(ctx, "Respawn")
	if err != nil || found == nil || found.ID != groupID || found.Path != "/Respawn" {
		t.Fatalf("find = %+v, %v", found, err)
	}
	if _, err := client.CreateTopLevelGroup(ctx, "Respawn"); !errors.Is(err, ErrGroupNameTaken) {
		t.Errorf("duplicate create err = %v, want ErrGroupNameTaken", err)
	}

	// A subgroup named "Orga" makes the search for "Orga" return its parent "Respawn": not a match
	fake.AddGroup(groupID, "Orga")
	if found, err := client.FindTopLevelGroup(ctx, "Orga"); err != nil || found != nil {
		t.Errorf("find of a subgroup name = %+v, %v; want nil", found, err)
	}
}

// TestChildGroups checks create, duplicate, 404 and paging of child groups.
func TestChildGroups(t *testing.T) {
	ctx, client, fake := newGroupTestClient(t)
	parentID, _ := client.CreateTopLevelGroup(ctx, "Respawn")

	childID, err := client.CreateChildGroup(ctx, parentID, "Orga")
	if err != nil {
		t.Fatal(err)
	}
	if group, found := fake.GroupByPath("/Respawn/Orga"); !found || group.ID != childID || group.ParentID != parentID {
		t.Errorf("fake group = %+v, %v", group, found)
	}
	if _, err := client.CreateChildGroup(ctx, parentID, "Orga"); !errors.Is(err, ErrGroupNameTaken) {
		t.Errorf("duplicate err = %v, want ErrGroupNameTaken", err)
	}
	if _, err := client.CreateChildGroup(ctx, "group-9999", "X"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown parent err = %v, want ErrNotFound", err)
	}

	// 1 + 104 = 105 children: more than one page
	for i := 0; i < 104; i++ {
		fake.AddGroup(parentID, fmt.Sprintf("Role %03d", i))
	}
	children, err := client.ListChildGroups(ctx, parentID)
	if err != nil || len(children) != 105 {
		t.Fatalf("children = %d, %v; want 105", len(children), err)
	}
	if _, err := client.ListChildGroups(ctx, "group-9999"); !errors.Is(err, ErrNotFound) {
		t.Errorf("list of unknown group err = %v, want ErrNotFound", err)
	}
}

// TestRenameGroup checks renaming, the sibling conflict and an unknown group.
func TestRenameGroup(t *testing.T) {
	ctx, client, fake := newGroupTestClient(t)
	parentID, _ := client.CreateTopLevelGroup(ctx, "Respawn")
	orgaID, _ := client.CreateChildGroup(ctx, parentID, "Orga")
	client.CreateChildGroup(ctx, parentID, "Team")

	if err := client.RenameGroup(ctx, orgaID, "Orga-Team"); err != nil {
		t.Fatal(err)
	}
	if _, found := fake.GroupByPath("/Respawn/Orga-Team"); !found {
		t.Error("group was not renamed")
	}
	if err := client.RenameGroup(ctx, orgaID, "Team"); !errors.Is(err, ErrGroupNameTaken) {
		t.Errorf("sibling conflict err = %v, want ErrGroupNameTaken", err)
	}
	if err := client.RenameGroup(ctx, "group-9999", "X"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown group err = %v, want ErrNotFound", err)
	}
}

// TestDeleteGroup checks that the subtree and memberships go, and that deleting twice is fine.
func TestDeleteGroup(t *testing.T) {
	ctx, client, fake := newGroupTestClient(t)
	parentID, _ := client.CreateTopLevelGroup(ctx, "Respawn")
	orgaID, _ := client.CreateChildGroup(ctx, parentID, "Orga")
	userID := fake.AddUser(keycloaktest.User{Email: "a@example.org", IsEnabled: true})
	if err := client.AddUserToGroup(ctx, userID, orgaID); err != nil {
		t.Fatal(err)
	}

	if err := client.DeleteGroup(ctx, parentID); err != nil {
		t.Fatal(err)
	}
	if groups := fake.Groups(); len(groups) != 0 {
		t.Errorf("groups left: %+v", groups)
	}
	if err := client.DeleteGroup(ctx, parentID); err != nil {
		t.Errorf("repeated delete err = %v, want nil", err)
	}
}

// TestGroupMembers checks add, paged list, remove and the tolerant removal of a non-member.
func TestGroupMembers(t *testing.T) {
	ctx, client, fake := newGroupTestClient(t)
	groupID := fake.AddGroup("", "Respawn")

	var userIDs []string
	for i := 0; i < 105; i++ {
		userID := fake.AddUser(keycloaktest.User{Email: fmt.Sprintf("user%03d@example.org", i), IsEnabled: true})
		userIDs = append(userIDs, userID)
		if err := client.AddUserToGroup(ctx, userID, groupID); err != nil {
			t.Fatal(err)
		}
	}
	members, err := client.ListGroupMembers(ctx, groupID)
	if err != nil || len(members) != 105 {
		t.Fatalf("members = %d, %v; want 105", len(members), err)
	}
	seen := map[string]bool{}
	for _, member := range members {
		seen[member.ID] = true
	}
	if len(seen) != 105 {
		t.Errorf("members are not distinct: %d", len(seen))
	}

	if err := client.RemoveUserFromGroup(ctx, userIDs[0], groupID); err != nil {
		t.Fatal(err)
	}
	if err := client.RemoveUserFromGroup(ctx, userIDs[0], groupID); err != nil {
		t.Errorf("removing a non-member err = %v, want nil", err)
	}
	if group, _ := fake.GroupByPath("/Respawn"); len(group.MemberIDs) != 104 {
		t.Errorf("members after removal = %d, want 104", len(group.MemberIDs))
	}
	if err := client.AddUserToGroup(ctx, "user-9999", groupID); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown user err = %v, want ErrNotFound", err)
	}
	if _, err := client.ListGroupMembers(ctx, "group-9999"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown group err = %v, want ErrNotFound", err)
	}
}

// TestGetUser checks reading one user and the 404.
func TestGetUser(t *testing.T) {
	ctx, client, fake := newGroupTestClient(t)
	userID := fake.AddUser(keycloaktest.User{Email: "a@example.org", FirstName: "Anna", LastName: "Beispiel", IsEnabled: true})

	user, err := client.GetUser(ctx, userID)
	if err != nil || user.ID != userID || user.Email != "a@example.org" || user.FirstName != "Anna" || !user.IsEnabled {
		t.Fatalf("user = %+v, %v", user, err)
	}
	if _, err := client.GetUser(ctx, "user-9999"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown user err = %v, want ErrNotFound", err)
	}
}

// TestUpdateEmailWithFixedUsername checks a changed address in a realm that does not let user names change, the
// default of Keycloak: it refuses the whole request because of the name, so the name has to stay.
func TestUpdateEmailWithFixedUsername(t *testing.T) {
	ctx, client, fake := newGroupTestClient(t)
	userID := fake.AddUser(keycloaktest.User{Email: "a@example.org", FirstName: "Anna", LastName: "Beispiel", IsEnabled: true, IsEmailVerified: true})
	fake.AddUser(keycloaktest.User{Email: "b@example.org", IsEnabled: true})

	previous, err := client.UpdateEmail(ctx, userID, "new@example.org", true)
	if want := (StoredEmail{Address: "a@example.org", IsVerified: true}); err != nil || previous != want {
		t.Fatalf("UpdateEmail = %+v, %v, want %+v", previous, err, want)
	}
	stored, _ := fake.User(userID)
	if stored.Email != "new@example.org" || stored.IsEmailVerified || stored.Username != "a@example.org" || stored.FirstName != "Anna" || !stored.IsEnabled {
		t.Errorf("after the change: %+v", stored)
	}
	if _, err := client.UpdateEmail(ctx, userID, "b@example.org", true); !errors.Is(err, ErrEmailTaken) {
		t.Errorf("address of another user: err = %v, want ErrEmailTaken", err)
	}
	// The old address stays taken: it is still a user name
	if _, err := client.CreateUser(ctx, NewUser{Email: "a@example.org"}); !errors.Is(err, ErrEmailTaken) {
		t.Errorf("new user with the old address: err = %v, want ErrEmailTaken", err)
	}
}

// TestUpdateAccount checks every field, that other fields stay, the no-op and the conflict.
func TestUpdateAccount(t *testing.T) {
	ctx, client, fake := newGroupTestClient(t)
	userID := fake.AddUser(keycloaktest.User{Email: "a@example.org", FirstName: "Anna", LastName: "Beispiel",
		IsEnabled: true, IsEmailVerified: true})
	otherID := fake.AddUser(keycloaktest.User{Email: "b@example.org", IsEnabled: true})
	_ = otherID
	fake.SetAllowsUsernameChanges(true)
	text := func(value string) *string { return &value }
	flag := func(value bool) *bool { return &value }

	user := func() keycloaktest.User {
		stored, _ := fake.User(userID)
		return stored
	}

	if err := client.UpdateAccount(ctx, userID, AccountChanges{FirstName: text("Berta")}); err != nil {
		t.Fatal(err)
	}
	if stored := user(); stored.FirstName != "Berta" || stored.LastName != "Beispiel" || stored.Email != "a@example.org" || !stored.IsEnabled {
		t.Errorf("after first name: %+v", stored)
	}
	if err := client.UpdateAccount(ctx, userID, AccountChanges{LastName: text("Muster")}); err != nil {
		t.Fatal(err)
	}
	if stored := user(); stored.FirstName != "Berta" || stored.LastName != "Muster" {
		t.Errorf("after last name: %+v", stored)
	}
	if err := client.UpdateAccount(ctx, userID, AccountChanges{IsEnabled: flag(false)}); err != nil {
		t.Fatal(err)
	}
	if user().IsEnabled {
		t.Error("account was not disabled")
	}
	if err := client.UpdateAccount(ctx, userID, AccountChanges{Email: text("new@example.org")}); err != nil {
		t.Fatal(err)
	}
	if stored := user(); stored.Email != "new@example.org" || stored.Username != "new@example.org" || stored.IsEnabled {
		t.Errorf("after e-mail: %+v", stored)
	}

	// Nothing to change: no request at all
	requestsBefore := fake.UserUpdateRequests()
	if err := client.UpdateAccount(ctx, userID, AccountChanges{}); err != nil {
		t.Fatal(err)
	}
	if fake.UserUpdateRequests() != requestsBefore {
		t.Error("an empty change sent a PUT")
	}
	// Values Keycloak already has: read, but no PUT (the periodic sync passes every field)
	if err := client.UpdateAccount(ctx, userID, AccountChanges{Email: text("new@example.org"), IsEnabled: flag(false)}); err != nil {
		t.Fatal(err)
	}
	if fake.UserUpdateRequests() != requestsBefore {
		t.Error("unchanged values sent a PUT")
	}

	if err := client.UpdateAccount(ctx, userID, AccountChanges{Email: text("b@example.org")}); !errors.Is(err, ErrEmailTaken) {
		t.Errorf("conflict err = %v, want ErrEmailTaken", err)
	}
	if err := client.UpdateAccount(ctx, "user-9999", AccountChanges{FirstName: text("X")}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown user err = %v, want ErrNotFound", err)
	}
	if _, err := client.UpdateEmail(ctx, userID, "again@example.org", true); err != nil {
		t.Errorf("UpdateEmail: %v", err)
	}

	// Names Keycloak does not take, one and both (another body), change nothing at all
	for _, changes := range []AccountChanges{{LastName: text("Muster (Orga)"), IsEnabled: flag(true)},
		{FirstName: text("Berta (1)"), LastName: text("Muster (Orga)")}} {
		if err := client.UpdateAccount(ctx, userID, changes); !errors.Is(err, ErrAccountRefused) || !errors.Is(err, ErrUnavailable) {
			t.Errorf("refused name: err = %v, want ErrAccountRefused and ErrUnavailable", err)
		}
	}
	if stored := user(); stored.FirstName != "Berta" || stored.LastName != "Muster" || stored.IsEnabled {
		t.Errorf("after refused names: %+v", stored)
	}
	// A stored name it would not take today stands in the way of every other change
	fake.SetUserNames(userID, "Berta", "Alt (Orga)")
	if err := client.SetEnabled(ctx, userID, true); !errors.Is(err, ErrAccountRefused) {
		t.Errorf("stored refused name: err = %v, want ErrAccountRefused", err)
	}
	if err := client.UpdateAccount(ctx, userID, AccountChanges{LastName: text("Muster")}); err != nil {
		t.Errorf("replacing the stored refused name: %v", err)
	}
	// An error of Keycloak itself says nothing about the values
	fake.FailAdminRequests(func(method, apiPath string) int {
		if method == http.MethodPut {
			return http.StatusInternalServerError
		}
		return 0
	})
	if err := client.SetEnabled(ctx, userID, true); !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrAccountRefused) {
		t.Errorf("500: err = %v, want ErrUnavailable without ErrAccountRefused", err)
	}
	fake.FailAdminRequests(nil)
	if user().Email != "again@example.org" {
		t.Error("UpdateEmail did not change the address")
	}
}

// TestChangedEmailLosesVerification checks that a really changed address is no longer verified in Keycloak unless the
// caller says so, and that UpdateEmail reports the state before. It holds whether the user name may follow or not.
func TestChangedEmailLosesVerification(t *testing.T) {
	for _, isUsernameFixed := range []bool{false, true} {
		testChangedEmailLosesVerification(t, isUsernameFixed)
	}
}

// testChangedEmailLosesVerification runs the cases in a realm that lets user names change or, the default, does not.
func testChangedEmailLosesVerification(t *testing.T, isUsernameFixed bool) {
	client, fake := newTestClient(t)
	fake.SetAllowsUsernameChanges(!isUsernameFixed)
	yes, no := true, false
	const oldEmail, newEmail = "anna@example.org", "new@example.org"
	for name, testCase := range map[string]struct {
		email        string
		saysVerified *bool // AccountChanges.IsEmailVerified
		wasVerified  bool
		wantVerified bool
	}{
		"changed":                      {newEmail, nil, true, false},
		"changed, was not verified":    {newEmail, nil, false, false},
		"changed, confirmed here":      {newEmail, &yes, false, true},
		"changed, said not confirmed":  {newEmail, &no, true, false},
		"case only":                    {"Anna@Example.org", nil, true, true},
		"unchanged":                    {oldEmail, nil, true, true},
		"unchanged, said unconfirmed":  {oldEmail, &no, true, false},
		"unchanged, confirmed by now":  {oldEmail, &yes, false, true},
		"unchanged and never verified": {oldEmail, nil, false, false},
	} {
		userID := fake.AddUser(keycloaktest.User{Email: oldEmail, IsEnabled: true, IsEmailVerified: testCase.wasVerified})
		requestsBefore := fake.UserUpdateRequests()
		if err := client.UpdateAccount(context.Background(), userID, AccountChanges{Email: &testCase.email, IsEmailVerified: testCase.saysVerified}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if user, _ := fake.User(userID); user.IsEmailVerified != testCase.wantVerified {
			t.Errorf("%s (user name fixed: %v): verified = %v, want %v", name, isUsernameFixed, user.IsEmailVerified, testCase.wantVerified)
		}
		// One request sets everything. With a fixed name Keycloak refuses the first one for a new address as a whole
		maxRequests := 1
		if isUsernameFixed && testCase.email == newEmail {
			maxRequests = 2
		}
		if requests := fake.UserUpdateRequests() - requestsBefore; requests > maxRequests {
			t.Errorf("%s (user name fixed: %v): %d requests, the address must never be verified in between", name, isUsernameFixed, requests)
		}
		fake.RemoveUser(userID)

		userID = fake.AddUser(keycloaktest.User{Email: oldEmail, IsEnabled: true, IsEmailVerified: testCase.wasVerified})
		want := StoredEmail{Address: oldEmail, IsVerified: testCase.wasVerified}
		if previous, err := client.UpdateEmail(context.Background(), userID, testCase.email, testCase.email == newEmail); err != nil || previous != want {
			t.Errorf("%s: UpdateEmail = %+v, %v, want %+v", name, previous, err, want)
		}
		fake.RemoveUser(userID)
	}
}

// TestIsStoredAs checks which addresses Keycloak stores as the same one: in lower case the Kelvin sign is a k, the long s is no s.
func TestIsStoredAs(t *testing.T) {
	for _, test := range []struct {
		stored, email string
		want          bool
	}{
		{"marko@example.org", "Marko@Example.org", true},
		{"marko@example.org", "mar\u212Ao@example.org", true},
		{"ümit@example.org", "Ümit@example.org", true},
		{"straße@example.org", "STRA\u1E9EE@example.org", true},
		{"ni\u03BA\u03BF\u03C2@example.org", "ni\u039A\u039F\u03A3@example.org", true}, // capital sigma at the end of a word
		{"ni\u03BA\u03BF\u03C3@example.org", "ni\u039A\u039F\u03A3@example.org", true},
		{"ni\u03BA\u03BF\u03C2@example.org", "ni\u03BA\u03BF\u03C3@example.org", false}, // both small: two mailboxes, stored as they are
		{"mu\u017Fter@example.org", "muster@example.org", false},
		{"\u00B5@example.org", "\u03BC@example.org", false},
		{"marko@example.org", "marco@example.org", false},
	} {
		if got := IsStoredAs(test.stored, test.email); got != test.want {
			t.Errorf("IsStoredAs(%+q, %+q) = %t, want %t", test.stored, test.email, got, test.want)
		}
	}
}

// TestSimilarEmailUpdate checks what a corrected address sends: the long s is another address in Keycloak, so its correction arrives, not
// verified any more. The Kelvin sign is stored as k, so nothing is to be sent, or every synchronisation would do it again.
func TestSimilarEmailUpdate(t *testing.T) {
	client, fake := newTestClient(t)
	for _, test := range []struct {
		stored, email, want string
		requests            int
		isVerified          bool
	}{
		{"mu\u017Fter@example.org", "muster@example.org", "muster@example.org", 1, false},
		{"ni\u03BA\u03BF\u03C2@example.org", "ni\u03BA\u03BF\u03C3@example.org", "ni\u03BA\u03BF\u03C3@example.org", 1, false},
		{"marko@example.org", "mar\u212Ao@example.org", "marko@example.org", 0, true},
	} {
		userID := fake.AddUser(keycloaktest.User{Email: test.stored, Username: test.stored, IsEnabled: true, IsEmailVerified: true})
		requestsBefore := fake.UserUpdateRequests()
		if err := client.UpdateAccount(context.Background(), userID, AccountChanges{Email: &test.email}); err != nil {
			t.Fatalf("%+q: %v", test.email, err)
		}
		user, _ := fake.User(userID)
		if requests := fake.UserUpdateRequests() - requestsBefore; user.Email != test.want || user.IsEmailVerified != test.isVerified || requests != test.requests {
			t.Errorf("%+q to %+q: stored %+q, verified %t, %d requests", test.stored, test.email, user.Email, user.IsEmailVerified, requests)
		}
		fake.RemoveUser(userID)
	}
}

// TestUpdateEmailToNewMailbox checks the correction of a Kelvin sign to a k: Keycloak has the k already, but only the other mailbox was proven.
func TestUpdateEmailToNewMailbox(t *testing.T) {
	client, fake := newTestClient(t)
	const email = "marko@example.org"
	for _, isNewMailbox := range []bool{true, false} {
		userID := fake.AddUser(keycloaktest.User{Email: email, IsEnabled: true, IsEmailVerified: true})
		previous, err := client.UpdateEmail(context.Background(), userID, email, isNewMailbox)
		if want := (StoredEmail{Address: email, IsVerified: true}); err != nil || previous != want {
			t.Errorf("new mailbox %t: UpdateEmail = %+v, %v, want %+v", isNewMailbox, previous, err, want)
		}
		if user, _ := fake.User(userID); user.IsEmailVerified == isNewMailbox {
			t.Errorf("new mailbox %t: verified = %t", isNewMailbox, user.IsEmailVerified)
		}
		fake.RemoveUser(userID)
	}
}

// TestAccountSyncFlag checks that the sync needs a usable connection and is nil-safe.
func TestAccountSyncFlag(t *testing.T) {
	usable := Settings{IsEnabled: true, IssuerURL: "https://x/realms/y", ClientID: "c", ClientSecret: "s"}
	if newTestService(usable).IsAccountSyncEnabled() {
		t.Error("sync must be off when the setting is off")
	}
	usable.IsAccountSyncEnabled = true
	if !newTestService(usable).IsAccountSyncEnabled() {
		t.Error("sync must be on with usable connection and the setting")
	}
	usable.IsEnabled = false
	if newTestService(usable).IsAccountSyncEnabled() {
		t.Error("sync must be off when the connection is off")
	}
	var missing *Service
	if missing.IsAccountSyncEnabled() {
		t.Error("a nil service must report false")
	}
}

// TestFakeDirectChanges checks the test API that simulates manual changes in Keycloak.
func TestFakeDirectChanges(t *testing.T) {
	ctx, client, fake := newGroupTestClient(t)
	userID := fake.AddUser(keycloaktest.User{Email: "a@example.org", IsEnabled: true})
	groupID := fake.AddGroup("", "Respawn")
	fake.AddGroupMember(groupID, userID)
	fake.SetUserEnabled(userID, false)
	fake.SetUserNames(userID, "Anna", "Beispiel")

	user, err := client.GetUser(ctx, userID)
	if err != nil || user.IsEnabled || user.FirstName != "Anna" || user.LastName != "Beispiel" {
		t.Errorf("user = %+v, %v", user, err)
	}
	members, err := client.ListGroupMembers(ctx, groupID)
	if err != nil || len(members) != 1 || members[0].ID != userID {
		t.Errorf("members = %+v, %v", members, err)
	}
}

// ---------- What a 404 means ----------

// adminCalls lists every call of the client about one user and one group, by name.
func adminCalls(ctx context.Context, client *Client, userID, groupID string) map[string]func() error {
	name := "New"
	return map[string]func() error{
		"GetUser":             func() error { _, err := client.GetUser(ctx, userID); return err },
		"UpdateAccount":       func() error { return client.UpdateAccount(ctx, userID, AccountChanges{FirstName: &name}) },
		"SetPassword":         func() error { return client.SetPassword(ctx, userID, "passwort123") },
		"LoginMethods":        func() error { _, err := client.LoginMethods(ctx, userID); return err },
		"FindUserByEmail":     func() error { _, err := client.FindUserByEmail(ctx, "new@example.org"); return err },
		"ListUsers":           func() error { _, err := client.ListUsers(ctx, 0, 10); return err },
		"CreateUser":          func() error { _, err := client.CreateUser(ctx, NewUser{Email: "new@example.org"}); return err },
		"FindTopLevelGroup":   func() error { _, err := client.FindTopLevelGroup(ctx, "Respawn"); return err },
		"CreateTopLevelGroup": func() error { _, err := client.CreateTopLevelGroup(ctx, "Other"); return err },
		"CreateChildGroup":    func() error { _, err := client.CreateChildGroup(ctx, groupID, "Child"); return err },
		"ListChildGroups":     func() error { _, err := client.ListChildGroups(ctx, groupID); return err },
		"ListGroupMembers":    func() error { _, err := client.ListGroupMembers(ctx, groupID); return err },
		"RenameGroup":         func() error { return client.RenameGroup(ctx, groupID, "Renamed") },
		"AddUserToGroup":      func() error { return client.AddUserToGroup(ctx, userID, groupID) },
		"RemoveUserFromGroup": func() error { return client.RemoveUserFromGroup(ctx, userID, groupID) },
		"DeleteGroup":         func() error { return client.DeleteGroup(ctx, groupID) },
		"CountUsers":          func() error { _, err := client.CountUsers(ctx); return err },
	}
}

// TestNotFoundOfProxyIsOutage checks that a 404 of a proxy in front of Keycloak is an outage in every call and never
// "gone": neither when it hides the whole Admin API nor when it only refuses changes.
func TestNotFoundOfProxyIsOutage(t *testing.T) {
	ctx, client, fake := newGroupTestClient(t)
	userID := fake.AddUser(keycloaktest.User{Email: "a@example.org", IsEnabled: true})
	groupID := fake.AddGroup("", "Respawn")
	readOnlyCalls := []string{"GetUser", "LoginMethods", "FindUserByEmail", "ListUsers", "FindTopLevelGroup",
		"ListChildGroups", "ListGroupMembers", "CountUsers"}

	fake.HideAdminAPI(http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete)
	for name, call := range adminCalls(ctx, client, userID, groupID) {
		if err := call(); !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrNotFound) {
			t.Errorf("Admin API hidden, %s: err = %v, want ErrUnavailable", name, err)
		}
	}
	fake.HideAdminAPI(http.MethodPost, http.MethodPut, http.MethodDelete)
	for name, call := range adminCalls(ctx, client, userID, groupID) {
		err := call()
		if slices.Contains(readOnlyCalls, name) {
			if err != nil {
				t.Errorf("only changes hidden, %s: err = %v, want nil", name, err)
			}
		} else if !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrNotFound) {
			t.Errorf("only changes hidden, %s: err = %v, want ErrUnavailable", name, err)
		}
	}
	fake.HideAdminAPI()

	// A proxy that fails for a moment: only the object is hidden, the user count answers
	for hiddenPath, names := range map[string][]string{
		"/users/" + userID:   {"GetUser", "UpdateAccount", "SetPassword", "LoginMethods", "AddUserToGroup", "RemoveUserFromGroup"},
		"/groups/" + groupID: {"CreateChildGroup", "ListChildGroups", "ListGroupMembers", "RenameGroup", "DeleteGroup"},
	} {
		fake.HideAdminPath(hiddenPath)
		calls := adminCalls(ctx, client, userID, groupID)
		for _, name := range names {
			if err := calls[name](); !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrNotFound) {
				t.Errorf("only %s hidden, %s: err = %v, want ErrUnavailable", hiddenPath, name, err)
			}
		}
	}
	fake.HideAdminPath("")
	if _, found := fake.GroupByPath("/Respawn"); !found {
		t.Error("the group must still exist")
	}
}

// TestIsKeycloakAnswer checks what tells an answer of Keycloak from one of something in front of it.
func TestIsKeycloakAnswer(t *testing.T) {
	for body, want := range map[string]bool{
		`{"error":"User not found"}`:                          true,
		`{"error":"Realm not found.","error_description":""}`: true,
		`{"error":""}`:             false,
		`{"error":404}`:            false,
		`{"message":"no route"}`:   false,
		`{}`:                       false,
		`null`:                     false,
		`"error"`:                  false,
		``:                         false,
		`<html>404</html>`:         false,
		`{"error":"User not found`: false,
	} {
		if got := (&adminResponse{Status: http.StatusNotFound, Body: []byte(body)}).isKeycloakAnswer(); got != want {
			t.Errorf("isKeycloakAnswer(%s) = %v, want %v", body, got, want)
		}
	}
}

// TestNotFoundOfKeycloak checks the counterpart: what Keycloak itself does not know is ErrNotFound, and removing it
// counts as done. Of a membership either side may be missing.
func TestNotFoundOfKeycloak(t *testing.T) {
	ctx, client, fake := newGroupTestClient(t)
	userID := fake.AddUser(keycloaktest.User{Email: "a@example.org", IsEnabled: true})
	groupID := fake.AddGroup("", "Respawn")
	const unknownUser, unknownGroup = "user-9999", "group-9999"

	unknownCalls := adminCalls(ctx, client, unknownUser, unknownGroup)
	for _, name := range []string{"GetUser", "UpdateAccount", "CreateChildGroup", "ListChildGroups", "ListGroupMembers", "RenameGroup"} {
		if err := unknownCalls[name](); err != ErrNotFound {
			t.Errorf("%s: err = %v, want ErrNotFound", name, err)
		}
	}
	if err := client.DeleteGroup(ctx, unknownGroup); err != nil {
		t.Errorf("DeleteGroup: err = %v, want nil", err)
	}
	for _, membership := range [][2]string{{unknownUser, groupID}, {userID, unknownGroup}, {unknownUser, unknownGroup}} {
		if err := client.AddUserToGroup(ctx, membership[0], membership[1]); err != ErrNotFound {
			t.Errorf("AddUserToGroup(%v): err = %v, want ErrNotFound", membership, err)
		}
		if err := client.RemoveUserFromGroup(ctx, membership[0], membership[1]); err != nil {
			t.Errorf("RemoveUserFromGroup(%v): err = %v, want nil", membership, err)
		}
	}
}

// TestTimeoutIsRecognisable: a request that Keycloak does not answer in time is ErrUnavailable and can be told from a
// refusal (keycloaksync ends a run after some of them).
func TestTimeoutIsRecognisable(t *testing.T) {
	client, fake := newTestClient(t)
	subject := fake.AddUser(keycloaktest.User{Email: "slow@example.org", IsEnabled: true})
	if err := client.SetEnabled(context.Background(), subject, false); err != nil {
		t.Fatalf("first request: %v", err)
	}
	client.httpClient.Timeout = 50 * time.Millisecond
	fake.FailAdminRequests(func(string, string) int {
		time.Sleep(200 * time.Millisecond)
		return http.StatusInternalServerError
	})
	err := client.SetEnabled(context.Background(), subject, true)
	if !errors.Is(err, ErrUnavailable) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want ErrUnavailable with context.DeadlineExceeded", err)
	}
}
