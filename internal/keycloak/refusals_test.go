package keycloak

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"respawn/internal/keycloak/keycloaktest"
)

// TestRefusesUsername checks which refusals are about the user name, with the bodies of Keycloak 26.8.1.
func TestRefusesUsername(t *testing.T) {
	const readOnly, invalid = `{"field":"username","errorMessage":"error-user-attribute-read-only","params":["username"]}`, `{"field":"email","errorMessage":"error-invalid-email","params":["email"]}`
	for _, testCase := range []struct {
		status int
		body   string
		want   bool
	}{
		{http.StatusBadRequest, readOnly, true},
		{http.StatusBadRequest, `{"errors":[` + readOnly + `,{"field":"username","errorMessage":"error-username-invalid-character"}]}`, true},
		{http.StatusBadRequest, `{"errors":[` + invalid + `,` + readOnly + `]}`, true},
		{http.StatusBadRequest, invalid, false},
		{http.StatusBadRequest, `{"errors":[` + invalid + `]}`, false},
		{http.StatusBadRequest, `<html>username</html>`, false},
		{http.StatusBadRequest, ``, false},
		{http.StatusConflict, readOnly, false},
		{http.StatusNoContent, readOnly, false},
	} {
		if got := (&adminResponse{Status: testCase.status, Body: []byte(testCase.body)}).refusesUsername(); got != testCase.want {
			t.Errorf("%d %s: refusesUsername = %v, want %v", testCase.status, testCase.body, got, testCase.want)
		}
	}
}

// TestRefusals checks what the answers to a new or changed account and to a password mean, with the bodies of Keycloak 26.0.0 and
// 26.8.1. The one of a directory (LDAP) has the form its source gives to every error of a store.
func TestRefusals(t *testing.T) {
	const (
		lastName  = `{"field":"lastName","errorMessage":"error-person-name-invalid-character","params":["lastName"]}`
		firstName = `{"field":"firstName","errorMessage":"error-person-name-invalid-character","params":["firstName"]}`
		phone     = `{"field":"phone","errorMessage":"error-user-attribute-required","params":["phone"]}`
	)
	for _, testCase := range []struct {
		name   string
		status int
		body   string
		want   string // "" = no refusal, so an outage
	}{
		{"last name", http.StatusBadRequest, lastName, "last name"},
		{"first name", http.StatusBadRequest, firstName, "first name"},
		{"both names", http.StatusBadRequest, `{"errors":[` + lastName + `,` + firstName + `]}`, "first name, last name"},
		{"name and another field", http.StatusBadRequest, `{"errors":[` + phone + `,` + lastName + `]}`, "last name"},
		{"another field", http.StatusBadRequest, phone, "account"},
		{"two other fields", http.StatusBadRequest, `{"errors":[` + phone + `,{"field":"email"}]}`, "account"},
		{"password too short", http.StatusBadRequest, `{"error":"invalidPasswordMinLengthMessage","error_description":"Invalid password: minimum length 8."}`,
			"password: Invalid password: minimum length 8."},
		{"password without a description", http.StatusBadRequest, `{"error":"invalidPasswordBlacklistedMessage"}`, "password: invalidPasswordBlacklistedMessage"},
		{"error inside keycloak", http.StatusBadRequest, `{"errorMessage":"Could not create user"}`, ""},
		{"directory behind keycloak", http.StatusBadRequest, `{"error":"Could not modify attribute for DN","error_description":"For more on this error consult the server log."}`, ""},
		{"empty password", http.StatusBadRequest, `{"error":"Empty password not allowed"}`, ""},
		{"page of a proxy", http.StatusBadRequest, `<html>invalidPassword lastName</html>`, ""},
		{"no body", http.StatusBadRequest, ``, ""},
		{"name, but another status", http.StatusInternalServerError, lastName, ""},
		{"password, but another status", http.StatusInternalServerError, `{"error":"invalidPasswordMinLengthMessage"}`, ""},
	} {
		response := &adminResponse{Status: testCase.status, Body: []byte(testCase.body)}
		var got string
		var nameRefusal *NameRefusedError
		var policyError *PasswordPolicyError
		passwordError, refusal := response.passwordPolicyError(), response.accountRefusal()
		switch {
		case errors.As(passwordError, &policyError):
			got = "password: " + policyError.Message
			if refusal != nil {
				t.Errorf("%s: a password and %v at once", testCase.name, refusal)
			}
		case errors.As(refusal, &nameRefusal):
			var names []string
			if nameRefusal.IsFirstNameRefused {
				names = append(names, "first name")
			}
			if nameRefusal.IsLastNameRefused {
				names = append(names, "last name")
			}
			got = strings.Join(names, ", ")
		case refusal != nil:
			got = "account"
		}
		if got != testCase.want {
			t.Errorf("%s: got %q, want %q", testCase.name, got, testCase.want)
		}
		if refusal != nil && (!errors.Is(refusal, ErrAccountRefused) || !errors.Is(refusal, ErrUnavailable)) {
			t.Errorf("%s: %v is not ErrAccountRefused and ErrUnavailable", testCase.name, refusal)
		}
	}
}

// TestRefusedName checks that creating and changing an account report a name with a bracket, and that nothing has changed.
func TestRefusedName(t *testing.T) {
	ctx, client, fake := newGroupTestClient(t)
	userID := fake.AddUser(keycloaktest.User{Email: "a@example.org", FirstName: "Anna", LastName: "Beispiel", IsEnabled: true})
	var nameRefusal *NameRefusedError
	_, err := client.CreateUser(ctx, NewUser{Email: "new@example.org", FirstName: "Neu", LastName: "Muster (Orga)", Password: "langgenug1"})
	if !errors.As(err, &nameRefusal) || nameRefusal.IsFirstNameRefused || !nameRefusal.IsLastNameRefused {
		t.Errorf("CreateUser: err = %v, want the last name to be refused", err)
	}
	refusedName := "Anna & Co"
	err = client.UpdateAccount(ctx, userID, AccountChanges{FirstName: &refusedName})
	if !errors.As(err, &nameRefusal) || !nameRefusal.IsFirstNameRefused || nameRefusal.IsLastNameRefused {
		t.Errorf("UpdateAccount: err = %v, want the first name to be refused", err)
	}
	if stored, _ := fake.User(userID); stored.FirstName != "Anna" || len(fake.Users()) != 1 {
		t.Errorf("after the refusals: %+v, %d users", stored, len(fake.Users()))
	}

	// A 400 without a field is no refusal: it says nothing about the values
	fake.FailAdminRequests(func(method, _ string) int {
		if method == http.MethodPut {
			return http.StatusBadRequest
		}
		return 0
	})
	newName := "Anna-Lena"
	if err := client.UpdateAccount(ctx, userID, AccountChanges{FirstName: &newName}); !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrAccountRefused) {
		t.Errorf("400 without a field: err = %v, want ErrUnavailable and not ErrAccountRefused", err)
	}
}

// TestMakeNameAcceptable checks that only the refused characters go. The fake takes exactly the names Keycloak took when it was
// measured, so every result has to pass there.
func TestMakeNameAcceptable(t *testing.T) {
	ctx, client, fake := newGroupTestClient(t)
	userID := fake.AddUser(keycloaktest.User{Email: "a@example.org", IsEnabled: true})
	for name, want := range map[string]string{
		"Muster (Orga)":               "Muster Orga",
		"Muster(Orga)":                "Muster Orga",
		"[Muster]":                    "Muster",
		"Müller / Schmidt":            "Müller Schmidt",
		"Anna\tLena":                  "Anna Lena",
		"<>&\"$%!#?§;*~/\\|^=[]{}()":  "",
		"":                            "",
		"O'Näil":                      "O'Näil",
		"Jean-Luc":                    "Jean-Luc",
		"D’Arc, geb. Weiß · 2. @ + :": "D’Arc, geb. Weiß · 2. @ + :",
		"Zwei  Leerzeichen":           "Zwei  Leerzeichen",
		"Jo\u0308rg":                  "Jo\u0308rg", // o and a separate diaeresis
	} {
		got := MakeNameAcceptable(name)
		if got != want {
			t.Errorf("MakeNameAcceptable(%q) = %q, want %q", name, got, want)
		}
		if err := client.UpdateAccount(ctx, userID, AccountChanges{FirstName: &got, LastName: &got}); err != nil {
			t.Errorf("%q is still refused: %v", got, err)
		}
	}
}
