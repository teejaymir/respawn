// Unit tests of the login through Keycloak with a one-time code.

package keycloak

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"respawn/internal/keycloak/keycloaktest"
)

// TestAuthenticateWithCode checks which logins Keycloak lets in, what the identity says about the code, and that every call asks exactly once.
func TestAuthenticateWithCode(t *testing.T) {
	const password = "geheim123"
	for _, testCase := range []struct {
		name                     string
		hasCode, isOnlyInBrowser bool
		password, code           string
		want                     error
		isProven                 bool
		failures                 int
	}{
		{"none set up, none typed", false, false, password, "", nil, false, 0},
		{"none set up, one typed", false, false, password, "999999", nil, false, 0},
		{"none set up, wrong password", false, false, "falsch", "111111", ErrInvalidCredentials, false, 1},
		{"set up, none typed", true, false, password, "", ErrInvalidCredentials, false, 1},
		{"set up, right one", true, false, password, "111111", nil, true, 0},
		{"set up, wrong one", true, false, password, "999999", ErrInvalidCredentials, false, 1},
		{"set up, wrong password", true, false, "falsch", "111111", ErrInvalidCredentials, false, 1},
		{"asked only in the browser, none typed", true, true, password, "", nil, false, 0},
		{"asked only in the browser, wrong one", true, true, password, "999999", nil, false, 0},
	} {
		for _, hasMapper := range []bool{false, true} {
			client, fake := newTestClient(t)
			id := fake.AddUser(keycloaktest.User{Email: "a@example.org", Password: password, IsEnabled: true})
			if testCase.hasCode {
				fake.SetUpCode(id, "111111")
			}
			fake.SetAsksCodeOnlyInBrowser(testCase.isOnlyInBrowser)
			if hasMapper {
				fake.SetMethodsClaim(keycloaktest.MethodsClaim)
			}
			identity, err := client.Authenticate(context.Background(), "a@example.org", testCase.password, testCase.code)
			if !errors.Is(err, testCase.want) || identity.HasProvenCode != (testCase.isProven && hasMapper) {
				t.Errorf("%s, mapper %t: proven %t, %v", testCase.name, hasMapper, identity.HasProvenCode, err)
			}
			if codes := fake.LoginCodes(); !slices.Equal(codes, []string{testCase.code}) || fake.TokenRequests() != 1 || fake.FailedLogins(id) != testCase.failures {
				t.Errorf("%s, mapper %t: codes %q, %d requests, %d failures", testCase.name, hasMapper, codes, fake.TokenRequests(), fake.FailedLogins(id))
			}
		}
	}
}

// TestCodeIsValidOnce checks that the fake uses up a code only when it lets somebody in, like Keycloak 26.8.1.
func TestCodeIsValidOnce(t *testing.T) {
	client, fake := newTestClient(t)
	id := fake.AddUser(keycloaktest.User{Email: "a@example.org", Password: "geheim123", IsEnabled: true})
	fake.SetUpCode(id, "111111")
	for number, step := range []struct {
		password string
		want     error
	}{{"falsch", ErrInvalidCredentials}, {"geheim123", nil}, {"geheim123", ErrInvalidCredentials}} {
		if _, err := client.Authenticate(context.Background(), "a@example.org", step.password, "111111"); !errors.Is(err, step.want) {
			t.Errorf("login %d: %v, want %v", number+1, err, step.want)
		}
	}
}

// TestRefusedClientIsAskedOnce checks that a refusal of the client settings does not make the library ask again in another way.
func TestRefusedClientIsAskedOnce(t *testing.T) {
	client, fake := newTestClient(t)
	fake.AnswerTokenRequests(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})
	if _, err := client.Authenticate(context.Background(), "a@example.org", "geheim123", "111111"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("err = %v, want ErrUnavailable", err)
	}
	if codes := fake.LoginCodes(); len(codes) != 1 {
		t.Errorf("%d requests, want 1", len(codes))
	}
}

// TestMethodsClaim checks every form of amr: only one that names the code proves it, never at a login that sent none, and no form fails
// the login.
func TestMethodsClaim(t *testing.T) {
	client, fake := newTestClient(t)
	fake.AddUser(keycloaktest.User{Email: "a@example.org", Password: "geheim123", IsEnabled: true})
	for claim, want := range map[string]bool{
		`["pwd","otp"]`:           true,
		`["otp"]`:                 true,
		`"otp"`:                   true,
		`["pwd"]`:                 false,
		`[]`:                      false,
		`["OTP"]`:                 false,
		`["pwd otp"]`:             false,
		`"pwd"`:                   false,
		`"pwd otp"`:               false,
		`""`:                      false,
		`null`:                    false,
		`7`:                       false,
		`true`:                    false,
		`{"otp":true}`:            false,
		`["otp",7]`:               false,
		`[["otp"]]`:               false,
		`[null,{"method":"otp"}]`: false,
	} {
		fake.SetMethodsClaim(func(bool) any { return json.RawMessage(claim) })
		for code, want := range map[string]bool{"111111": want, "": false} {
			identity, err := client.Authenticate(context.Background(), "a@example.org", "geheim123", code)
			if err != nil || identity.HasProvenCode != want {
				t.Errorf("amr %s, code %q: proven %t, %v, want %t", claim, code, identity.HasProvenCode, err, want)
			}
		}
	}
	if hasCodeMethod(nil) {
		t.Error("a missing amr proves a code")
	}
}

// TestPasswordInDirectory checks that a password in a directory (LDAP) is found, how often Keycloak is asked, and that a failure of any
// question is an error: "no password there" would make the local copy count.
func TestPasswordInDirectory(t *testing.T) {
	const listed, stored = "/credentials", "/configured-user-storage-credential-types"
	for _, testCase := range []struct {
		name                     string
		hasPassword, isDirectory bool
		hasCode                  bool
		questions                []string
	}{
		{"with a password", true, false, false, []string{listed}},
		{"without one", false, false, false, []string{listed, stored}},
		{"without one, with a code", false, false, true, []string{listed, stored}},
		{"in a directory", true, true, false, []string{listed, stored}},
		{"in a directory, with a code", true, true, true, []string{listed, stored}},
	} {
		client, fake := newTestClient(t)
		id := fake.AddUser(keycloaktest.User{Email: "a@example.org", IsEnabled: true, Password: map[bool]string{true: "geheim123"}[testCase.hasPassword]})
		if testCase.isDirectory {
			fake.KeepPasswordInDirectory(id)
		}
		if testCase.hasCode {
			fake.SetUpCode(id)
		}
		var questions []string
		failing := ""
		fake.FailAdminRequests(func(_, apiPath string) int {
			questions = append(questions, strings.TrimPrefix(apiPath, "/users/"+id))
			if apiPath == "/users/"+id+failing {
				return http.StatusInternalServerError
			}
			return 0
		})
		want := LoginMethods{HasPassword: testCase.hasPassword, HasCode: testCase.hasCode}
		if got, err := client.LoginMethods(context.Background(), id); err != nil || got != want || !slices.Equal(questions, testCase.questions) {
			t.Errorf("%s: %+v, %v, asked %q, want %+v, asked %q", testCase.name, got, err, questions, want, testCase.questions)
		}
		for _, failing = range testCase.questions {
			if got, err := client.LoginMethods(context.Background(), id); !errors.Is(err, ErrUnavailable) || got != (LoginMethods{}) {
				t.Errorf("%s, %s fails: %+v, %v, want ErrUnavailable", testCase.name, failing, got, err)
			}
		}
	}
	client, _ := newTestClient(t)
	if _, err := client.LoginMethods(context.Background(), "unknown"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("unknown user: %v, want ErrUnavailable", err)
	}
}

// TestLoginMethods checks that a code counts on its own, with and without a password.
func TestLoginMethods(t *testing.T) {
	client, fake := newTestClient(t)
	for _, want := range []LoginMethods{{}, {HasPassword: true}, {HasCode: true}, {HasPassword: true, HasCode: true}} {
		user := keycloaktest.User{IsEnabled: true}
		if want.HasPassword {
			user.Password = "geheim123"
		}
		id := fake.AddUser(user)
		if want.HasCode {
			fake.SetUpCode(id)
		}
		if got, err := client.LoginMethods(context.Background(), id); err != nil || got != want {
			t.Errorf("LoginMethods = %+v, %v, want %+v", got, err, want)
		}
	}
}
