// Tests for the pure logic around the event admin and the cards: age at the start, the rows of
// the participant list, the form fields for entry fee and IDs, the delete rule and the notes
// after a change by the orga.

package events

import (
	"testing"
	"time"

	"respawn/internal/attendance"
	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/internal/payments"
	"respawn/internal/seats"
	"respawn/web"
)

// birthDate returns a birth date like the database delivers it (midnight UTC).
func birthDate(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// TestIsOldEnough checks the minimum age on the start day of the event – in the configured
// time zone, not in UTC – and that a missing birth date is never old enough.
func TestIsOldEnough(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("time zone Europe/Berlin not available:", err)
	}
	// 23:30 UTC on 13 November is already 00:30 on 14 November in Berlin
	event := Event{StartsAt: time.Date(2026, 11, 13, 23, 30, 0, 0, time.UTC), MinAge: 18}
	testCases := []struct {
		description string
		birthDate   time.Time
		location    *time.Location
		want        bool
	}{
		{"18th birthday on the start day in Berlin", birthDate(2008, 11, 14), berlin, true},
		{"same birthday, but the start day in UTC is the day before", birthDate(2008, 11, 14), time.UTC, false},
		{"18th birthday the day before", birthDate(2008, 11, 13), time.UTC, true},
		{"one day too young", birthDate(2008, 11, 15), berlin, false},
		{"missing birth date", time.Time{}, berlin, false},
	}
	for _, testCase := range testCases {
		if got := isOldEnough(event, testCase.birthDate, testCase.location); got != testCase.want {
			t.Errorf("%s: got %v, want %v", testCase.description, got, testCase.want)
		}
	}
	// Without a minimum age everyone with a birth date may register – a missing one still not
	freeEvent := Event{StartsAt: event.StartsAt}
	if !isOldEnough(freeEvent, birthDate(2020, 1, 1), berlin) || isOldEnough(freeEvent, time.Time{}, berlin) {
		t.Error("minimum age 0: want old enough with a birth date and not without")
	}
}

// TestNewCardsTooYoung checks that only logged-in users too young for the event get the hint.
func TestNewCardsTooYoung(t *testing.T) {
	event := Event{StartsAt: time.Date(2026, 11, 13, 18, 0, 0, 0, time.UTC), MinAge: 18}
	youngUser := &auth.CurrentUser{}
	youngUser.BirthDate = birthDate(2010, 1, 1)
	cards := newCards([]Event{event}, youngUser, time.UTC, true)
	if !cards[0].IsLoggedIn || !cards[0].IsTooYoung || !cards[0].IsOnlinePaymentAvailable {
		t.Errorf("young user: got %+v, want logged in, too young, payment available", cards[0])
	}
	anonymousCards := newCards([]Event{event}, nil, time.UTC, false)
	if anonymousCards[0].IsLoggedIn || anonymousCards[0].IsTooYoung {
		t.Errorf("without login: got %+v, want neither logged in nor too young", anonymousCards[0])
	}
}

// TestNewAttendeeRow checks the age at the start, the underage mark and the PayPal share of a row,
// and that the birth date itself stays out of the template data.
func TestNewAttendeeRow(t *testing.T) {
	startDay := time.Date(2026, 11, 14, 0, 30, 0, 0, time.UTC)
	share := &payments.HeldShare{Share: payments.Share{ID: 3, Status: payments.StatusCompleted}, PayerUserID: 9, PayerNickname: "Nine"}
	testCases := []struct {
		description    string
		birthDate      time.Time
		minAge         int
		wantAge        int
		wantHasNoAge   bool
		wantIsUnderage bool
	}{
		{"18 on the start day", birthDate(2008, 11, 14), 18, 18, false, false},
		{"17 on the start day", birthDate(2008, 11, 15), 18, 17, false, true},
		{"no birth date with a minimum age", time.Time{}, 18, 0, true, true},
		{"no birth date without a minimum age", time.Time{}, 0, 0, true, false},
	}
	for _, testCase := range testCases {
		row := newAttendeeRow(Event{MinAge: testCase.minAge}, Attendee{UserID: 9, BirthDate: testCase.birthDate}, share, startDay)
		if row.AgeAtStart != testCase.wantAge || row.HasNoAge != testCase.wantHasNoAge || row.IsUnderage != testCase.wantIsUnderage {
			t.Errorf("%s: got age %d, no age %v, underage %v; want %d, %v, %v", testCase.description,
				row.AgeAtStart, row.HasNoAge, row.IsUnderage, testCase.wantAge, testCase.wantHasNoAge, testCase.wantIsUnderage)
		}
		if row.Share != share || row.UserID != 9 {
			t.Errorf("%s: payment or attendee not kept", testCase.description)
		}
		if !row.BirthDate.IsZero() {
			t.Errorf("%s: birth date %v reaches the template, only the age may", testCase.description, row.BirthDate)
		}
	}
}

// TestEntryFeeField checks the choice and the amount: "free" drops the amount, with an entry fee there must be one,
// a missing or unknown choice is never free, and a saved fee comes back into the field so that saving again keeps it.
func TestEntryFeeField(t *testing.T) {
	const notValid = -1
	for _, testCase := range []struct {
		choice, value string
		want          int
	}{
		{entryFeeChoiceFree, "", 0},
		{entryFeeChoiceFree, "25", 0},
		{entryFeeChoiceFree, "abc", 0},
		{entryFeeChoiceCosts, "25", 2500},
		{entryFeeChoiceCosts, "0,01", 1},
		{entryFeeChoiceCosts, "", notValid},
		{entryFeeChoiceCosts, "0", notValid},
		{entryFeeChoiceCosts, "0,00", notValid},
		{entryFeeChoiceCosts, "abc", notValid},
		{"", "25", notValid},
		{"", "", notValid},
		{"2", "25", notValid},
	} {
		fee := parseEntryFee(testCase.choice, testCase.value)
		if got := fee; (got == nil) != (testCase.want == notValid) || got != nil && *got != testCase.want {
			t.Errorf("choice %q, amount %q: got %v, want %d", testCase.choice, testCase.value, got, testCase.want)
		}
	}
	if value := formatEntryFeeValue(0); value != "" {
		t.Errorf("free event: got %q, want an empty field", value)
	}
	if value, want := formatEntryFeeValue(1250), "12"+web.DecimalSeparator()+"50"; value != want {
		t.Errorf("1250 cents: got %q, want %q", value, want)
	}
	for _, cents := range []int{5, 50, 1250, 2500, maxEntryFeeCents} {
		if fee := parseEntryFee(entryFeeChoiceCosts, formatEntryFeeValue(cents)); fee == nil || *fee != cents {
			t.Errorf("%d cents: back from the field as %v", cents, fee)
		}
	}
}

// TestParseFormID checks the choice fields: empty is none (nil), anything but a positive
// number becomes 0 – an ID that never exists, so the location check reports it.
func TestParseFormID(t *testing.T) {
	if id := parseFormID(""); id != nil {
		t.Errorf("empty: got %d, want nil", *id)
	}
	for value, want := range map[string]int64{"7": 7, "abc": 0, "0": 0, "-3": 0, "99999999999999999999": 0} {
		if id := parseFormID(value); id == nil || *id != want {
			t.Errorf("%q: got %v, want %d", value, id, want)
		}
	}
}

// TestCanDelete checks the delete rule: no paid participants and no money held by PayPal.
func TestCanDelete(t *testing.T) {
	testCases := []struct {
		event Event
		want  bool
	}{
		{Event{}, true},
		{Event{PaidCount: 1}, false},
		{Event{HasHeldPayments: true}, false},
		{Event{PaidCount: 1, HasHeldPayments: true}, false},
	}
	for _, testCase := range testCases {
		if got := testCase.event.CanDelete(); got != testCase.want {
			t.Errorf("paid %d, held payments %v: got %v, want %v", testCase.event.PaidCount,
				testCase.event.HasHeldPayments, got, testCase.want)
		}
	}
}

// TestViewerStatus checks the status questions the templates ask instead of comparing texts.
func TestViewerStatus(t *testing.T) {
	paidEvent, orgaEvent := Event{ViewerStatus: attendance.StatusPaid}, Event{ViewerStatus: attendance.StatusOrga}
	if !paidEvent.IsViewerPaid() || paidEvent.IsViewerOrga() || !orgaEvent.IsViewerOrga() || orgaEvent.IsViewerPaid() ||
		(Event{}).IsViewerPaid() || (Event{}).IsViewerOrga() {
		t.Error("IsViewerPaid/IsViewerOrga: want true only for their own status")
	}
}

// TestAttendeeChangeNotes checks the text of every fact and their order in the toast: team, tournaments,
// payment, seat.
func TestAttendeeChangeNotes(t *testing.T) {
	seat := &seats.Seat{Group: "A", Number: 7}
	team, tournament := " "+messages.Text("events.team_data_removed_note"), " "+messages.Text("events.tournament_entries_removed_note")
	payment, freedSeat := " "+messages.Text("events.payment_not_refunded_note"), " "+messages.TextWith("events.seat_released_note", "A-07")
	for _, testCase := range []struct {
		description string
		change      AttendeeChange
		want        string
	}{
		{"nothing went", AttendeeChange{Nickname: "Nine", RefundedCents: 2500}, ""},
		{"team left", AttendeeChange{HasLeftTeam: true}, team},
		{"tournaments left", AttendeeChange{HasLeftTournaments: true}, tournament},
		{"money at PayPal", AttendeeChange{IsPaymentHeld: true}, payment},
		{"seat freed", AttendeeChange{ReleasedSeat: seat}, freedSeat},
		{"everything", AttendeeChange{HasLeftTeam: true, HasLeftTournaments: true, IsPaymentHeld: true, ReleasedSeat: seat},
			team + tournament + payment + freedSeat},
	} {
		if got := attendeeChangeNotes(testCase.change); got != testCase.want {
			t.Errorf("%s: got %q, want %q", testCase.description, got, testCase.want)
		}
	}
}

// TestListExistingPage checks that a page behind the end shows the last page with its own number, and that an
// empty list stays on page 1.
func TestListExistingPage(t *testing.T) {
	for _, testCase := range []struct {
		description          string
		rowCount, page       int
		wantRows, wantedPage int
	}{
		{"first page", 5, 1, 2, 1},
		{"last page, not full", 5, 3, 1, 3},
		{"behind the end", 5, 9, 1, 3},
		{"behind a full last page", 4, 3, 2, 2},
		{"empty list", 0, 1, 0, 1},
		{"empty list, old link", 0, 4, 0, 1},
	} {
		// Like the lists of the stores: the total comes from the rows, so an empty page has none
		rows, total, page, err := listExistingPage(testCase.page, 2, func(limit, offset int) ([]int, int, error) {
			end := min(offset+limit, testCase.rowCount)
			if offset >= end {
				return nil, 0, nil
			}
			return make([]int, end-offset), testCase.rowCount, nil
		})
		if err != nil || len(rows) != testCase.wantRows || total != testCase.rowCount || page != testCase.wantedPage {
			t.Errorf("%s: got %d rows, total %d, page %d, error %v; want %d rows, page %d", testCase.description,
				len(rows), total, page, err, testCase.wantRows, testCase.wantedPage)
		}
	}
}

// TestAttendeeRowPayer checks the payer flags of a row: the participant paying alone, somebody
// else paying, a payer whose account was deleted, and no share at all.
func TestAttendeeRowPayer(t *testing.T) {
	testCases := []struct {
		description       string
		share             *payments.HeldShare
		wantIsPaidByOther bool
		wantIsDeleted     bool
	}{
		{"no share", nil, false, false},
		{"participant paid alone", &payments.HeldShare{PayerUserID: 9, PayerNickname: "Nine"}, false, false},
		{"somebody else paid", &payments.HeldShare{PayerUserID: 4, PayerNickname: "Four"}, true, false},
		{"payer account deleted", &payments.HeldShare{PayerUserID: 0}, true, true},
	}
	for _, testCase := range testCases {
		row := newAttendeeRow(Event{}, Attendee{UserID: 9}, testCase.share, time.Now())
		if row.IsPaidByOther() != testCase.wantIsPaidByOther || row.IsPayerDeleted() != testCase.wantIsDeleted {
			t.Errorf("%s: got paid by other %v, deleted %v; want %v, %v", testCase.description,
				row.IsPaidByOther(), row.IsPayerDeleted(), testCase.wantIsPaidByOther, testCase.wantIsDeleted)
		}
	}
}

// TestNewStatusChoices checks that a free event does not offer "bezahlt", except to a person who has it, and that an
// event with an entry fee offers everything.
func TestNewStatusChoices(t *testing.T) {
	withEntryFee := Event{EntryFeeCents: 2500}
	for _, testCase := range []struct {
		description   string
		event         Event
		currentStatus string
		wantPaid      bool
	}{
		{"entry fee, new person", withEntryFee, "", true},
		{"entry fee, registered", withEntryFee, attendance.StatusRegistered, true},
		{"free, new person", Event{}, "", false},
		{"free, registered", Event{}, attendance.StatusRegistered, false},
		{"free, orga", Event{}, attendance.StatusOrga, false},
		{"free, paid earlier", Event{}, attendance.StatusPaid, true},
	} {
		hasPaid, count := false, 0
		for _, option := range newStatusChoices(testCase.event, testCase.currentStatus) {
			hasPaid = hasPaid || option.Value == attendance.StatusPaid
			count++
		}
		if wantCount := map[bool]int{true: 3, false: 2}[testCase.wantPaid]; hasPaid != testCase.wantPaid || count != wantCount {
			t.Errorf("%s: paid offered %v among %d statuses, want %v among %d", testCase.description, hasPaid, count, testCase.wantPaid, wantCount)
		}
	}
}

// TestUpdateNotes checks what the message after saving an event adds: nothing if nothing went, otherwise the exact
// numbers, and the warning of an event that became free with too many people.
func TestUpdateNotes(t *testing.T) {
	overbooked := Event{MaxParticipants: 2, ParticipantCount: 3}
	for _, testCase := range []struct {
		result UpdateResult
		want   string
	}{
		{UpdateResult{}, ""},
		{UpdateResult{ReleasedSeatCount: 3, RemovedEntryCount: 4}, " 3 Sitzplätze freigegeben, 4 Turnier-Einträge entfernt (Tokens erstattet)."},
		{UpdateResult{ReleasedSeatCount: 1}, " 1 Sitzplatz freigegeben."},
		{UpdateResult{RemovedEntryCount: 1}, " 1 Turnier-Eintrag entfernt (Tokens erstattet)."},
		{UpdateResult{Event: overbooked}, ""},
		{UpdateResult{Event: overbooked, IsOverbookedNow: true}, " Achtung: Es sind mehr Leute angemeldet, als Plätze da sind (3 / 2)."},
	} {
		if got := updateNotes(testCase.result); got != testCase.want {
			t.Errorf("%+v: %q, want %q", testCase.result, got, testCase.want)
		}
	}
}

// TestSeatReleasedReasonFits checks that the reason in the message about a freed seat is not longer than one of the orga.
func TestSeatReleasedReasonFits(t *testing.T) {
	if length := len([]rune(messages.Text("events.seat_released_reason"))); length > seats.MaxSeatChangeReasonLength {
		t.Errorf("reason has %d characters, allowed are %d", length, seats.MaxSeatChangeReasonLength)
	}
}
