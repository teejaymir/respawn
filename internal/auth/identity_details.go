// The details the check-in desk corrects: who a person is and which card they hold. A type of its
// own, so that the desk cannot write anything else of the account.

package auth

import (
	"strings"
	"time"

	"respawn/internal/messages"
	"respawn/internal/textcheck"
)

// IdentityDetails are first name, last name, birth date and LAN card of an account – all the short
// form of the check-in desk changes. UpdateIdentityDetails writes only these columns.
type IdentityDetails struct {
	FirstName string
	LastName  string
	BirthDate time.Time // zero value = missing (only possible on input)
	LANCardID string    // optional
}

// Normalize removes surrounding spaces and writes the LAN card like it is stored (NormalizeLANCardID).
func (details *IdentityDetails) Normalize() {
	details.FirstName = strings.TrimSpace(details.FirstName)
	details.LastName = strings.TrimSpace(details.LastName)
	details.LANCardID = NormalizeLANCardID(details.LANCardID)
}

// Validate checks normalized details and returns error messages per form field; empty means valid. The
// rules are those of the profile and the user management for the same fields. The rest of the account is
// no concern here: one created from a Keycloak login has no address yet.
func (details IdentityDetails) Validate() map[string]string {
	fieldErrors := map[string]string{}
	report := func(field, message string) {
		if message != "" {
			fieldErrors[field] = message
		}
	}
	report("first_name", checkRequired(details.FirstName, messages.Text("auth.first_name_required"), maxNameLength, textcheck.IsLine))
	report("last_name", checkRequired(details.LastName, messages.Text("auth.last_name_required"), maxNameLength, textcheck.IsLine))
	report("birth_date", checkBirthDate(details.BirthDate))
	report("lan_card_id", checkLANCardID(details.LANCardID))
	return fieldErrors
}
