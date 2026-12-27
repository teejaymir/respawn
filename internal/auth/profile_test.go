// Tests for validating the personal details.

package auth

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// validProfile returns a fully filled-in profile as a starting point.
func validProfile() Profile {
	return Profile{
		Nickname: "Lenox", Email: "lena@example.org", FirstName: "Lena", LastName: "Hoffmann",
		Street: "Hauptstraße 1", PostalCode: "49074", City: "Osnabrück",
		BirthDate: time.Date(1995, 4, 12, 0, 0, 0, 0, time.UTC),
	}
}

// TestProfileValidate checks required fields, formats and that the clan is optional.
func TestProfileValidate(t *testing.T) {
	testCases := []struct {
		description   string
		change        func(profile *Profile)
		expectedField string // empty = valid
	}{
		{"vollständig, ohne Clan", func(profile *Profile) {}, ""},
		{"mit Clan", func(profile *Profile) { profile.Clan = "Pixelpiraten" }, ""},
		{"Clan zu lang", func(profile *Profile) { profile.Clan = strings.Repeat("x", 65) }, "clan"},
		{"Nickname fehlt", func(profile *Profile) { profile.Nickname = "" }, "nickname"},
		{"E-Mail fehlt", func(profile *Profile) { profile.Email = "" }, "email"},
		{"E-Mail mit Namen", func(profile *Profile) { profile.Email = "Lena <lena@example.org>" }, "email"},
		{"Vorname fehlt", func(profile *Profile) { profile.FirstName = "" }, "first_name"},
		{"Nachname fehlt", func(profile *Profile) { profile.LastName = "" }, "last_name"},
		{"Straße fehlt", func(profile *Profile) { profile.Street = "" }, "street"},
		{"Ort fehlt", func(profile *Profile) { profile.City = "" }, "city"},
		{"PLZ fehlt", func(profile *Profile) { profile.PostalCode = "" }, "postal_code"},
		{"PLZ Österreich", func(profile *Profile) { profile.PostalCode = "1010" }, ""},
		{"PLZ Niederlande", func(profile *Profile) { profile.PostalCode = "1234 AB" }, ""},
		{"PLZ mit Sonderzeichen", func(profile *Profile) { profile.PostalCode = "49<74" }, "postal_code"},
		{"Geburtsdatum fehlt", func(profile *Profile) { profile.BirthDate = time.Time{} }, "birth_date"},
		{"Geburtsdatum in der Zukunft", func(profile *Profile) { profile.BirthDate = time.Now().AddDate(1, 0, 0) }, "birth_date"},
		{"Nickname mit Emoji", func(profile *Profile) { profile.Nickname = "Lena \U0001F469\u200D\U0001F4BB" }, ""},
		{"Nickname mit NUL", func(profile *Profile) { profile.Nickname = "Le\x00nox" }, "nickname"},
		{"Nickname mit Leerzeichen ohne Breite", func(profile *Profile) { profile.Nickname = "Le\u200Bnox" }, "nickname"},
		{"Nickname nur aus einem Füllzeichen", func(profile *Profile) { profile.Nickname = "\u3164" }, "nickname"},
		{"Clan mit Schreibrichtung", func(profile *Profile) { profile.Clan = "Pixel\u202Epiraten" }, "clan"},
		{"Vorname mit Zeilenumbruch", func(profile *Profile) { profile.FirstName = "Lena\nMaria" }, "first_name"},
		{"Nachname kein UTF-8", func(profile *Profile) { profile.LastName = "Hoff\xffmann" }, "last_name"},
		{"Straße mit Tabulator", func(profile *Profile) { profile.Street = "Hauptstraße\t1" }, "street"},
		{"Ort mit NUL", func(profile *Profile) { profile.City = "Osna\x00brück" }, "city"},
		{"E-Mail mit Zeilentrenner", func(profile *Profile) { profile.Email = "le\u2028na@example.org" }, "email"},
		{"Geburtsdatum vor 1900", func(profile *Profile) { profile.BirthDate = time.Date(1899, 12, 31, 0, 0, 0, 0, time.UTC) }, "birth_date"},
	}
	for _, testCase := range testCases {
		profile := validProfile()
		testCase.change(&profile)
		fieldErrors := profile.Validate()
		switch {
		case testCase.expectedField == "" && len(fieldErrors) > 0:
			t.Errorf("%s: unexpected errors %v", testCase.description, fieldErrors)
		case testCase.expectedField != "" && (len(fieldErrors) != 1 || fieldErrors[testCase.expectedField] == ""):
			t.Errorf("%s: errors %v, expected only for %q", testCase.description, fieldErrors, testCase.expectedField)
		}
	}
}

// TestReadProfileForm checks that form values are trimmed and the birth date is read.
func TestReadProfileForm(t *testing.T) {
	formValues := url.Values{
		"nickname": {"  Lenox "}, "email": {"lena@example.org"}, "first_name": {"Lena"},
		"last_name": {"Hoffmann"}, "street": {"Hauptstraße 1"}, "postal_code": {" 49074"},
		"city": {"Osnabrück"}, "birth_date": {"1995-04-12"}, "clan": {""},
	}
	request, _ := http.NewRequest(http.MethodPost, "/", strings.NewReader(formValues.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	profile := ReadProfileForm(request)
	if profile != validProfile() {
		t.Errorf("read: %+v", profile)
	}
	if profile.BirthDateValue() != "1995-04-12" {
		t.Errorf("BirthDateValue = %q", profile.BirthDateValue())
	}
}

// TestAgeOn checks the age around the birthday and for 29 February.
func TestAgeOn(t *testing.T) {
	date := func(year int, month time.Month, day int) time.Time {
		return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	}
	testCases := []struct {
		birthDate, day time.Time
		expectedAge    int
	}{
		{date(2008, 5, 10), date(2026, 5, 9), 17},
		{date(2008, 5, 10), date(2026, 5, 10), 18},
		{date(2008, 5, 10), date(2026, 5, 11), 18},
		{date(2008, 2, 29), date(2026, 2, 28), 17},
		{date(2008, 2, 29), date(2026, 3, 1), 18},
	}
	for _, testCase := range testCases {
		if age := AgeOn(testCase.birthDate, testCase.day); age != testCase.expectedAge {
			t.Errorf("AgeOn(%s, %s) = %d, want %d", testCase.birthDate.Format("02.01.2006"),
				testCase.day.Format("02.01.2006"), age, testCase.expectedAge)
		}
	}
}
