package events

// Unit tests of the check-in desk: card numbers, the address of the list, the row and the next
// step of a person. The routes and the database are covered by test/e2e/check_in_test.go.

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"respawn/internal/attendance"
	"respawn/internal/auth"
)

// TestNormalizeLANCardID checks that a scanned or typed number compares with the stored one.
func TestNormalizeLANCardID(t *testing.T) {
	for _, scanned := range []string{"04:a1:b2:c3", "  04:A1:B2:C3 ", "04:A1:b2:C3\n"} {
		if cardNumber := auth.NormalizeLANCardID(scanned); cardNumber != "04:A1:B2:C3" {
			t.Errorf("NormalizeLANCardID(%q) = %q", scanned, cardNumber)
		}
	}
}

// TestLooksLikeCardNumber checks which searches get the hint "unknown card".
func TestLooksLikeCardNumber(t *testing.T) {
	isCardNumber := map[string]bool{
		"0004100001": true, "04:aa:bb:cc": true, "DEADBEEF01": true,
		"": false, "Anna": false, "12345": false, "decade": false, "Mad Max": false,
	}
	for query, want := range isCardNumber {
		if got := looksLikeCardNumber(query); got != want {
			t.Errorf("looksLikeCardNumber(%q) = %v", query, got)
		}
	}
}

// TestCheckInFilterFrom checks that search, filter and page of the address are limited.
func TestCheckInFilterFrom(t *testing.T) {
	query, presence, page := checkInFilterFrom(url.Values{"q": {"  Anna "}, "filter": {"missing"}, "page": {"3"}})
	if query != "Anna" || presence != presenceMissing || page != 3 {
		t.Errorf("got %q, %q, %d", query, presence, page)
	}
	query, presence, page = checkInFilterFrom(url.Values{"q": {strings.Repeat("ä", 500)}, "filter": {"'; DROP"}, "page": {"-1"}})
	if len([]rune(query)) != maxCheckInQueryRunes || presence != presenceAll || page != 1 {
		t.Errorf("got %d runes, %q, %d", len([]rune(query)), presence, page)
	}
}

// TestNewCheckInRow checks the age at the event, the addresses and that the list gets no birth
// date.
func TestNewCheckInRow(t *testing.T) {
	h := &CheckInHandler{location: time.UTC}
	event := Event{ID: 7, StartsAt: time.Date(2030, 8, 10, 18, 0, 0, 0, time.UTC), MinAge: 18}
	attendee := CheckInAttendee{UserID: 3, Status: attendance.StatusRegistered,
		BirthDate: time.Date(2012, 8, 11, 0, 0, 0, 0, time.UTC)}

	row := h.newCheckInRow(event, attendee, "")
	if row.AgeAtStart != 17 || !row.IsUnderage || !row.BirthDate.IsZero() {
		t.Errorf("minor: %+v", row)
	}
	if row.ActionURL != "/management/check-in/7/attendees/3" || row.PersonURL != row.ActionURL {
		t.Errorf("ActionURL = %q, PersonURL = %q", row.ActionURL, row.PersonURL)
	}
	row = h.newCheckInRow(event, attendee, "filter=missing&q=Anna")
	if row.PersonURL != "/management/check-in/7/attendees/3?filter=missing&q=Anna" {
		t.Errorf("PersonURL with filter = %q", row.PersonURL)
	}
}

// TestNextCheckInStep checks which single button the person panel offers in each state.
func TestNextCheckInStep(t *testing.T) {
	arrived := time.Date(2030, 8, 10, 18, 3, 0, 0, time.UTC)
	cases := []struct {
		name          string
		isRegistered  bool
		attendee      CheckInAttendee
		entryFeeCents int
		want          checkInStep
	}{
		{name: "not registered", want: stepRegister, entryFeeCents: 2500},
		{name: "not registered, free event", want: stepRegister},
		{name: "unpaid", isRegistered: true, entryFeeCents: 2500, want: stepPay,
			attendee: CheckInAttendee{Status: attendance.StatusRegistered}},
		{name: "PayPal still checks", isRegistered: true, entryFeeCents: 2500, want: stepPay,
			attendee: CheckInAttendee{Status: attendance.StatusRegistered, HasPendingPayment: true}},
		{name: "registered, free event", isRegistered: true, want: stepCheckIn,
			attendee: CheckInAttendee{Status: attendance.StatusRegistered}},
		{name: "paid", isRegistered: true, entryFeeCents: 2500, want: stepCheckIn,
			attendee: CheckInAttendee{Status: attendance.StatusPaid}},
		{name: "orga", isRegistered: true, entryFeeCents: 2500, want: stepCheckIn,
			attendee: CheckInAttendee{Status: attendance.StatusOrga}},
		{name: "checked in", isRegistered: true, entryFeeCents: 2500, want: stepCheckedIn,
			attendee: CheckInAttendee{Status: attendance.StatusPaid, CheckedInAt: &arrived}},
		{name: "checked in, status set back", isRegistered: true, entryFeeCents: 2500, want: stepCheckedIn,
			attendee: CheckInAttendee{Status: attendance.StatusRegistered, CheckedInAt: &arrived}},
	}
	for _, testCase := range cases {
		if got := nextCheckInStep(testCase.isRegistered, testCase.attendee, testCase.entryFeeCents); got != testCase.want {
			t.Errorf("%s: step %d, want %d", testCase.name, got, testCase.want)
		}
	}
}

// TestFullEventWarning: the panel warns only before registering and taking money, and only once all
// places are paid.
func TestFullEventWarning(t *testing.T) {
	steps := []struct {
		name    string
		step    checkInStep
		isWarns bool
	}{
		{name: "register", step: stepRegister, isWarns: true},
		{name: "pay", step: stepPay, isWarns: true},
		{name: "check in", step: stepCheckIn},
		{name: "checked in", step: stepCheckedIn},
	}
	for _, takenPlaces := range []int{19, 20, 21} {
		for taken, event := range map[string]Event{
			"bezahlt": {MaxParticipants: 20, EntryFeeCents: 2500, PaidCount: takenPlaces, ParticipantCount: takenPlaces + 5},
			"belegt":  {MaxParticipants: 20, ParticipantCount: takenPlaces},
		} {
			for _, testCase := range steps {
				warning := fullEventWarning(event, testCase.step)
				if isExpected := testCase.isWarns && takenPlaces >= 20; isExpected != (warning != "") {
					t.Errorf("%s with %d / 20 %s: warning %q", testCase.name, takenPlaces, taken, warning)
				}
				if warning != "" && !strings.Contains(warning, fmt.Sprintf("Plätze sind %s (%d / 20)", taken, takenPlaces)) {
					t.Errorf("%s: warning without the word or the numbers: %q", testCase.name, warning)
				}
			}
		}
	}
}

// TestLimitWarning: an overbooked event warns after every action, a full one only after a
// registration – and not at all if the event is free, because the registration was allowed to take the last place.
func TestLimitWarning(t *testing.T) {
	event := func(paidCount int) Event {
		return Event{MaxParticipants: 20, EntryFeeCents: 2500, PaidCount: paidCount, ParticipantCount: 30}
	}
	free, full, overbooked := event(19), event(20), event(21)

	for _, isRegistration := range []bool{false, true} {
		if warning := limitWarning(free, isRegistration); warning != "" {
			t.Errorf("free places (registration %t): %q", isRegistration, warning)
		}
		warning := limitWarning(overbooked, isRegistration)
		if warning != "Gespeichert – Achtung: Teilnehmerlimit überschritten (21 / 20 bezahlt)." {
			t.Errorf("overbooked (registration %t): %q", isRegistration, warning)
		}
		if warning := limitWarning(Event{MaxParticipants: 20, ParticipantCount: 20}, isRegistration); warning != "" {
			t.Errorf("free event, last place taken (registration %t): %q", isRegistration, warning)
		}
		warning = limitWarning(Event{MaxParticipants: 20, ParticipantCount: 21, PaidCount: 1}, isRegistration)
		if warning != "Gespeichert – Achtung: Teilnehmerlimit überschritten (21 / 20 belegt)." {
			t.Errorf("free event, overbooked (registration %t): %q", isRegistration, warning)
		}
	}
	if warning := limitWarning(full, false); warning != "" {
		t.Errorf("full, no registration: %q", warning)
	}
	if warning := limitWarning(full, true); warning != "Achtung: Alle Plätze sind bezahlt (20 / 20)." {
		t.Errorf("full, registration: %q", warning)
	}
}
