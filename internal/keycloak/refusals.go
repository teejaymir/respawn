// What a 400 of the Admin API means: a refused password, a refused name, another refused value, or no answer to the
// question at all. Measured with Keycloak 26.0.0 and 26.8.1; how an error of its database or directory (LDAP) looks is
// from their source.

package keycloak

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"unicode"
)

// passwordRefusalPrefix begins the reason of every password rule that comes with Keycloak ("invalidPasswordMinLengthMessage").
// Other errors have the same form without it, an unreachable LDAP server too, so a rule from an extension that does not
// follow the naming counts as an outage.
const passwordRefusalPrefix = "invalidPassword"

// refusedNameCharacters are the characters Keycloak does not take in a first or last name (validator
// person-name-prohibited-characters of the default user profile), besides control characters.
const refusedNameCharacters = "<>&\"$%!#?§;*~/\\|^=[]{}()"

// NameRefusedError says that Keycloak does not take the first name, the last name or both, for example because of a
// bracket. Nothing was changed then. It is an ErrAccountRefused.
type NameRefusedError struct {
	IsFirstNameRefused bool
	IsLastNameRefused  bool
	cause              error
}

// Error is the answer of Keycloak; it names the fields, not their values.
func (err *NameRefusedError) Error() string {
	return err.cause.Error()
}

// Unwrap makes the error an ErrAccountRefused.
func (err *NameRefusedError) Unwrap() error {
	return err.cause
}

// refusedFields returns the fields of a user Keycloak does not take. It names them directly for a single reason and in a
// list for several. None means that the answer is no refusal of a value: an error inside Keycloak has only a
// message, and the page of a proxy is no JSON.
func (response *adminResponse) refusedFields() []string {
	type refusal struct {
		Field string `json:"field"`
	}
	var body struct {
		refusal
		Errors []refusal `json:"errors"`
	}
	if response.Status != http.StatusBadRequest || json.Unmarshal(response.Body, &body) != nil {
		return nil
	}
	var fields []string
	for _, refused := range append(body.Errors, body.refusal) {
		if refused.Field != "" {
			fields = append(fields, refused.Field)
		}
	}
	return fields
}

// refusesUsername reports whether Keycloak refused a change because of the user name, among other reasons or alone.
func (response *adminResponse) refusesUsername() bool {
	return slices.Contains(response.refusedFields(), "username")
}

// accountRefusal returns ErrAccountRefused if Keycloak does not take a value of an account, as a *NameRefusedError if a name
// is among them; nil if the answer is something else.
func (response *adminResponse) accountRefusal() error {
	fields := response.refusedFields()
	if len(fields) == 0 {
		return nil
	}
	refusal := fmt.Errorf("%w: %s", ErrAccountRefused, excerpt(response.Body))
	isFirstNameRefused, isLastNameRefused := slices.Contains(fields, "firstName"), slices.Contains(fields, "lastName")
	if isFirstNameRefused || isLastNameRefused {
		return &NameRefusedError{IsFirstNameRefused: isFirstNameRefused, IsLastNameRefused: isLastNameRefused, cause: refusal}
	}
	return refusal
}

// passwordPolicyError returns the reason why Keycloak does not take a password; nil if the answer is something else.
func (response *adminResponse) passwordPolicyError() error {
	var body struct {
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if response.Status != http.StatusBadRequest || json.Unmarshal(response.Body, &body) != nil ||
		!strings.HasPrefix(body.Error, passwordRefusalPrefix) {
		return nil
	}
	if body.Description == "" {
		return &PasswordPolicyError{Message: body.Error}
	}
	return &PasswordPolicyError{Message: body.Description}
}

// MakeNameAcceptable returns a first or last name without the characters Keycloak refuses: "Muster (Orga)" becomes
// "Muster Orga". A name without any stays as it is. Only for an account that is being locked: there the lock counts, not the name.
func MakeNameAcceptable(name string) string {
	isRefused := func(character rune) bool {
		return unicode.IsControl(character) || strings.ContainsRune(refusedNameCharacters, character)
	}
	if !strings.ContainsFunc(name, isRefused) {
		return name
	}
	withoutRefused := strings.Map(func(character rune) rune {
		if isRefused(character) {
			return ' '
		}
		return character
	}, name)
	return strings.Join(strings.Fields(withoutRefused), " ")
}
