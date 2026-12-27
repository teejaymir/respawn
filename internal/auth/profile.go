// Personal details of an account (profile): validation and form fields.
// Shared by registration, initial setup, "Mein Konto"
// (internal/account) and user management (internal/admin).

package auth

import (
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"respawn/internal/messages"
	"respawn/internal/textcheck"
)

// Profiles are the personal details of an account: how others see the user
// (nickname, clan) and who is behind it (name, address,
// birth date, email). Only the nickname is public; everything else is
// visible only to the user themselves and the orga.
type Profile struct {
	Nickname   string
	Email      string
	FirstName  string
	LastName   string
	Street     string // Street and house number
	PostalCode string
	City       string
	BirthDate  time.Time // Zero value = missing (only possible on input)
	Clan       string    // optional
}

// Maximum lengths of the details in characters.
const (
	maxNicknameLength = 64
	maxNameLength     = 100 // first and last name, city
	maxStreetLength   = 200
	maxClanLength     = 64
)

// birthDateLayout is the format of <input type="date">.
const birthDateLayout = "2006-01-02"

// postalCodePattern: 3–10 characters from digits, letters, spaces and
// hyphens – covers German (5 digits), Austrian and Swiss
// (4 digits) and e.g. Dutch postal codes ("1234 AB").
var postalCodePattern = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z -]{2,9}$`)

// IsValidPostalCode reports whether a (already trimmed) postal code is valid
// – shared validation for the profile and the address of a location.
func IsValidPostalCode(postalCode string) bool {
	return postalCodePattern.MatchString(postalCode)
}

// FullName returns "Vorname Nachname".
func (profile Profile) FullName() string {
	return strings.TrimSpace(profile.FirstName + " " + profile.LastName)
}

// BirthDateValue returns the birth date as a value for <input type="date"> (empty if missing).
func (profile Profile) BirthDateValue() string {
	if profile.BirthDate.IsZero() {
		return ""
	}
	return profile.BirthDate.Format(birthDateLayout)
}

// ReadProfileForm reads the profile fields from a form (field names like
// the database columns: nickname, first_name, birth_date …). A missing or
// invalid birth date stays the zero value and fails in Validate.
func ReadProfileForm(r *http.Request) Profile {
	profile := Profile{
		Nickname:   r.PostFormValue("nickname"),
		Email:      r.PostFormValue("email"),
		FirstName:  r.PostFormValue("first_name"),
		LastName:   r.PostFormValue("last_name"),
		Street:     r.PostFormValue("street"),
		PostalCode: r.PostFormValue("postal_code"),
		City:       r.PostFormValue("city"),
		Clan:       r.PostFormValue("clan"),
	}
	if birthDate, err := time.Parse(birthDateLayout, strings.TrimSpace(r.PostFormValue("birth_date"))); err == nil {
		profile.BirthDate = birthDate
	}
	profile.Normalize()
	return profile
}

// IsComplete reports whether all required details are present (everything but the clan).
// Accounts created from a Keycloak login start incomplete and fill the rest in afterwards.
func (profile Profile) IsComplete() bool {
	return profile.Nickname != "" && profile.FirstName != "" && profile.LastName != "" &&
		profile.Street != "" && profile.PostalCode != "" && profile.City != "" && !profile.BirthDate.IsZero()
}

// Normalize removes leading and trailing spaces from all details.
func (profile *Profile) Normalize() {
	for _, field := range []*string{&profile.Nickname, &profile.Email, &profile.FirstName, &profile.LastName,
		&profile.Street, &profile.PostalCode, &profile.City, &profile.Clan} {
		*field = strings.TrimSpace(*field)
	}
}

// Validate checks the details and returns error messages per form field;
// empty means valid. Everything except the clan is required.
func (profile Profile) Validate() map[string]string {
	fieldErrors := map[string]string{}
	report := func(field, message string) {
		if message != "" {
			fieldErrors[field] = message
		}
	}
	report("nickname", checkRequired(profile.Nickname, messages.Text("auth.nickname_required"), maxNicknameLength, textcheck.IsName))
	report("first_name", checkRequired(profile.FirstName, messages.Text("auth.first_name_required"), maxNameLength, textcheck.IsLine))
	report("last_name", checkRequired(profile.LastName, messages.Text("auth.last_name_required"), maxNameLength, textcheck.IsLine))
	report("street", checkRequired(profile.Street, messages.Text("common.street_required"), maxStreetLength, textcheck.IsLine))
	report("city", checkRequired(profile.City, messages.Text("common.city_required"), maxNameLength, textcheck.IsLine))
	report("clan", checkText(profile.Clan, maxClanLength, textcheck.IsName))

	switch {
	case profile.PostalCode == "":
		fieldErrors["postal_code"] = messages.Text("common.postal_code_required")
	case !IsValidPostalCode(profile.PostalCode):
		fieldErrors["postal_code"] = messages.Text("common.postal_code_invalid")
	}

	if err := ValidateEmail(profile.Email); err != nil {
		fieldErrors["email"] = err.Error()
	}

	report("birth_date", checkBirthDate(profile.BirthDate))
	return fieldErrors
}

// checkRequired returns the error message of a required text: missingMessage if it is empty, otherwise
// that of checkText; "" means valid.
func checkRequired(value, missingMessage string, maxLength int, hasAllowedCharacters func(string) bool) string {
	if value == "" {
		return missingMessage
	}
	return checkText(value, maxLength, hasAllowedCharacters)
}

// checkText returns the error message of a text that is too long or holds characters it must not have:
// textcheck.IsLine for what fits on one line, textcheck.IsName for names that have to be told apart by
// looking at them. "" means valid.
func checkText(value string, maxLength int, hasAllowedCharacters func(string) bool) string {
	switch {
	case utf8.RuneCountInString(value) > maxLength:
		return messages.TextWith("auth.max_length", maxLength)
	case !hasAllowedCharacters(value):
		return messages.Text("common.invalid_characters")
	}
	return ""
}

// checkBirthDate returns the error message of a birth date: it must be present, not in the future
// and plausible (from 1900); "" means valid.
func checkBirthDate(birthDate time.Time) string {
	switch {
	case birthDate.IsZero():
		return messages.Text("auth.birth_date_required")
	case birthDate.After(time.Now()):
		return messages.Text("auth.birth_date_future")
	case birthDate.Year() < 1900:
		return messages.Text("auth.birth_date_invalid")
	}
	return ""
}

// AgeOn returns the age in full years that someone with birth date
// birthDate has on the calendar day day. Only year, month and day are compared
// (convert day to the desired time zone first). On the birthday itself the
// new year of life already counts; anyone born on 29 February only becomes
// older on 1 March in non-leap years.
func AgeOn(birthDate, day time.Time) int {
	age := day.Year() - birthDate.Year()
	if day.Month() < birthDate.Month() || (day.Month() == birthDate.Month() && day.Day() < birthDate.Day()) {
		age--
	}
	return age
}
