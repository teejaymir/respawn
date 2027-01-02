// Tests for validating the form input and the status of an event.

package events

import (
	"slices"
	"strings"
	"testing"
	"time"

	"respawn/internal/attendance"
	"respawn/web"
)

// TestInputValidate checks required fields, name length, that the end lies after the
// start, the limits of the token budget, that a seating plan can only be chosen with a
// location, the seat selection window and the number of roles of a restricted event.
func TestInputValidate(t *testing.T) {
	start := time.Date(2026, 11, 13, 18, 0, 0, 0, time.UTC)
	end := start.Add(44 * time.Hour)
	maxParticipants, minAge, tooManyParticipants, tooOld := 50, 18, 10001, 100
	maxTournamentTokens, tooManyTokens, negativeTokens := 10, 1001, -1
	entryFeeCents, maxEntryFee, tooHighEntryFee, negativeEntryFee := 0, 100000, 100001, -1
	registrationOpensAt := start.Add(-24 * time.Hour)
	var locationID, seatingPlanID int64 = 3, 7
	// valid returns a valid input, which change modifies for the test case.
	valid := func(change func(input *Input)) Input {
		input := Input{Name: "Respawn", StartsAt: &start, EndsAt: &end, MaxParticipants: &maxParticipants, MinAge: &minAge,
			MaxTournamentTokens: &maxTournamentTokens, EntryFeeCents: &entryFeeCents}
		change(&input)
		return input
	}
	// withPlan returns a valid input with location and seating plan, modified by change.
	withPlan := func(change func(input *Input)) Input {
		return valid(func(input *Input) {
			input.LocationID, input.SeatingPlanID = &locationID, &seatingPlanID
			change(input)
		})
	}
	afterEnd := end.Add(time.Minute)
	testCases := []struct {
		description    string
		input          Input
		expectedFields []string
	}{
		{"gültig", valid(func(input *Input) {}), nil},
		{"gültig mit Anmeldebeginn", valid(func(input *Input) { input.RegistrationOpensAt = &registrationOpensAt }), nil},
		{"alles leer", Input{}, []string{"name", "starts_at", "ends_at", "max_participants", "min_age", "max_tournament_tokens", "entry_fee"}},
		{"Name zu lang", valid(func(input *Input) { input.Name = strings.Repeat("ä", 201) }), []string{"name"}},
		{"name of the maximum length", valid(func(input *Input) { input.Name = strings.Repeat("ä", 200) }), nil},
		{"NUL in the name", valid(func(input *Input) { input.Name = "Res\x00pawn" }), []string{"name"}},
		{"broken UTF-8 in the name", valid(func(input *Input) { input.Name = "Res\xffpawn" }), []string{"name"}},
		{"line break in the name", valid(func(input *Input) { input.Name = "Res\npawn" }), []string{"name"}},
		{"Ende vor Beginn", valid(func(input *Input) { input.StartsAt, input.EndsAt = &end, &start }), []string{"ends_at"}},
		{"Ende gleich Beginn", valid(func(input *Input) { input.EndsAt = &start }), []string{"ends_at"}},
		{"zu viele Teilnehmer", valid(func(input *Input) { input.MaxParticipants = &tooManyParticipants }), []string{"max_participants"}},
		{"Mindestalter zu hoch", valid(func(input *Input) { input.MinAge = &tooOld }), []string{"min_age"}},
		{"Anmeldebeginn ungültig", valid(func(input *Input) { input.HasInvalidRegistrationOpensAt = true }), []string{"registration_opens_at"}},
		{"Anmeldebeginn nach dem Ende", valid(func(input *Input) { input.RegistrationOpensAt = &end }), []string{"registration_opens_at"}},
		{"zu viele Tokens", valid(func(input *Input) { input.MaxTournamentTokens = &tooManyTokens }), []string{"max_tournament_tokens"}},
		{"negative Tokens", valid(func(input *Input) { input.MaxTournamentTokens = &negativeTokens }), []string{"max_tournament_tokens"}},
		{"maximum entry fee", valid(func(input *Input) { input.EntryFeeCents = &maxEntryFee }), nil},
		{"entry fee too high", valid(func(input *Input) { input.EntryFeeCents = &tooHighEntryFee }), []string{"entry_fee"}},
		{"negative entry fee", valid(func(input *Input) { input.EntryFeeCents = &negativeEntryFee }), []string{"entry_fee"}},
		{"unreadable entry fee", valid(func(input *Input) { input.EntryFeeCents = nil }), []string{"entry_fee"}},
		{"Location mit Sitzplan", valid(func(input *Input) { input.LocationID, input.SeatingPlanID = &locationID, &seatingPlanID }), nil},
		{"Sitzplan ohne Location", valid(func(input *Input) { input.SeatingPlanID = &seatingPlanID }), []string{"seating_plan_id"}},
		// Restriction to roles
		{"restricted without a role", valid(func(input *Input) { input.IsRestricted = true }), nil},
		{"restricted to the most roles", valid(func(input *Input) {
			input.IsRestricted, input.VisibleRoleIDs = true, make([]int64, maxVisibleRoles)
		}), nil},
		{"restricted to too many roles", valid(func(input *Input) {
			input.IsRestricted, input.VisibleRoleIDs = true, make([]int64, maxVisibleRoles+1)
		}), []string{"visible_role_ids"}},
		{"roles without restriction are ignored", valid(func(input *Input) {
			input.VisibleRoleIDs = make([]int64, maxVisibleRoles+1)
		}), nil},
		// Seat selection window
		{"seat selection with plan", withPlan(func(input *Input) { input.SeatReservationOpensAt = &registrationOpensAt }), nil},
		{"seat selection with end", withPlan(func(input *Input) {
			input.SeatReservationOpensAt, input.SeatReservationClosesAt = &registrationOpensAt, &start
		}), nil},
		{"seat selection until the end of the event", withPlan(func(input *Input) {
			input.SeatReservationOpensAt, input.SeatReservationClosesAt = &registrationOpensAt, &end
		}), nil},
		{"seat selection without plan", valid(func(input *Input) { input.SeatReservationOpensAt = &registrationOpensAt }),
			[]string{"seat_reservation_opens_at"}},
		{"seat selection opens invalid", withPlan(func(input *Input) { input.HasInvalidSeatReservationOpensAt = true }),
			[]string{"seat_reservation_opens_at"}},
		{"seat selection opens at the end", withPlan(func(input *Input) { input.SeatReservationOpensAt = &end }),
			[]string{"seat_reservation_opens_at"}},
		{"seat selection closes invalid", withPlan(func(input *Input) {
			input.SeatReservationOpensAt, input.HasInvalidSeatReservationClosesAt = &registrationOpensAt, true
		}), []string{"seat_reservation_closes_at"}},
		{"seat selection closes without opens", withPlan(func(input *Input) { input.SeatReservationClosesAt = &start }),
			[]string{"seat_reservation_closes_at"}},
		{"seat selection closes before opens", withPlan(func(input *Input) {
			input.SeatReservationOpensAt, input.SeatReservationClosesAt = &start, &registrationOpensAt
		}), []string{"seat_reservation_closes_at"}},
		{"seat selection closes at opens", withPlan(func(input *Input) {
			input.SeatReservationOpensAt, input.SeatReservationClosesAt = &start, &start
		}), []string{"seat_reservation_closes_at"}},
		{"seat selection closes after the end", withPlan(func(input *Input) {
			input.SeatReservationOpensAt, input.SeatReservationClosesAt = &start, &afterEnd
		}), []string{"seat_reservation_closes_at"}},
		{"both seat selection fields invalid", withPlan(func(input *Input) {
			input.HasInvalidSeatReservationOpensAt, input.HasInvalidSeatReservationClosesAt = true, true
		}), []string{"seat_reservation_opens_at", "seat_reservation_closes_at"}},
	}
	for _, testCase := range testCases {
		fieldErrors := testCase.input.Validate()
		if len(fieldErrors) != len(testCase.expectedFields) {
			t.Errorf("%s: error %v, want for %v", testCase.description, fieldErrors, testCase.expectedFields)
			continue
		}
		for _, field := range testCase.expectedFields {
			if fieldErrors[field] == "" {
				t.Errorf("%s: no error for %q", testCase.description, field)
			}
		}
	}
}

// TestEventStatus checks IsRunning and HasEnded for upcoming, running and
// past events, as well as IsFull, IsRegistrationPending and CanViewerCancel.
func TestEventStatus(t *testing.T) {
	now := time.Now()
	upcomingEvent := Event{StartsAt: now.Add(time.Hour), EndsAt: now.Add(2 * time.Hour)}
	runningEvent := Event{StartsAt: now.Add(-time.Hour), EndsAt: now.Add(time.Hour)}
	pastEvent := Event{StartsAt: now.Add(-2 * time.Hour), EndsAt: now.Add(-time.Hour)}

	if upcomingEvent.IsRunning() || upcomingEvent.HasEnded() {
		t.Error("upcoming event: expected neither running nor over")
	}
	if !runningEvent.IsRunning() || runningEvent.HasEnded() {
		t.Error("running event: expected running and not over")
	}
	if pastEvent.IsRunning() || !pastEvent.HasEnded() {
		t.Error("past event: expected over and not running")
	}

	// Places: with an entry fee only who has paid takes one, in a free event everybody registered
	for _, testCase := range []struct {
		description                                    string
		event                                          Event
		wantTaken                                      int
		isFull, isOverbooked, isRegistrationFull, free bool
	}{
		{"entry fee, one of two paid", Event{EntryFeeCents: 1, MaxParticipants: 2, PaidCount: 1, ParticipantCount: 9}, 1, false, false, false, false},
		{"entry fee, all paid", Event{EntryFeeCents: 1, MaxParticipants: 2, PaidCount: 2, ParticipantCount: 9}, 2, true, false, false, false},
		{"entry fee, too many paid", Event{EntryFeeCents: 1, MaxParticipants: 2, PaidCount: 3, ParticipantCount: 9}, 3, true, true, false, false},
		{"free, one of two", Event{MaxParticipants: 2, ParticipantCount: 1}, 1, false, false, false, true},
		{"free, all taken", Event{MaxParticipants: 2, PaidCount: 1, ParticipantCount: 2}, 2, true, false, true, true},
		{"free, too many", Event{MaxParticipants: 2, ParticipantCount: 3}, 3, true, true, true, true},
	} {
		event := testCase.event
		if event.TakenPlaces() != testCase.wantTaken || event.IsFull() != testCase.isFull || event.IsOverbooked() != testCase.isOverbooked ||
			event.IsRegistrationFull() != testCase.isRegistrationFull || event.IsFree() != testCase.free {
			t.Errorf("%s: %d taken, full %v, overbooked %v, registration full %v, free %v", testCase.description, event.TakenPlaces(),
				event.IsFull(), event.IsOverbooked(), event.IsRegistrationFull(), event.IsFree())
		}
	}

	// Registration start
	future, past := now.Add(time.Hour), now.Add(-time.Hour)
	if !(Event{RegistrationOpensAt: &future}).IsRegistrationPending() || (Event{RegistrationOpensAt: &past}).IsRegistrationPending() ||
		(Event{}).IsRegistrationPending() {
		t.Error("IsRegistrationPending: expected only when registration starts in the future")
	}

	// Withdraw yourself: not with status paid
	for status, canCancel := range map[string]bool{
		attendance.StatusRegistered: true, attendance.StatusPaid: false, attendance.StatusOrga: true, "": false,
	} {
		upcomingEvent.ViewerStatus = status
		if upcomingEvent.CanViewerCancel() != canCancel {
			t.Errorf("CanViewerCancel with status %q: want %v", status, canCancel)
		}
	}
	// … and not while PayPal checks a payment, nor after the end
	pendingEvent := upcomingEvent
	pendingEvent.ViewerStatus, pendingEvent.HasViewerPendingPayment = attendance.StatusRegistered, true
	endedEvent := pastEvent
	endedEvent.ViewerStatus = attendance.StatusRegistered
	if pendingEvent.CanViewerCancel() || endedEvent.CanViewerCancel() {
		t.Error("CanViewerCancel: want false with a pending payment and after the end")
	}
}

// TestCanPayOnline checks when the card offers "Mit PayPal bezahlen": registered, entry fee,
// online payment available, not over, a seat free and no payment PayPal still checks.
func TestCanPayOnline(t *testing.T) {
	now := time.Now()
	payable := func(change func(card *Card)) Card {
		card := Card{IsLoggedIn: true, IsOnlinePaymentAvailable: true, Event: Event{
			StartsAt: now.Add(time.Hour), EndsAt: now.Add(2 * time.Hour), MaxParticipants: 2, PaidCount: 1,
			EntryFeeCents: 2500, ViewerStatus: attendance.StatusRegistered}}
		change(&card)
		return card
	}
	testCases := []struct {
		description          string
		card                 Card
		isPaymentOutstanding bool
		canPayOnline         bool
	}{
		{"payable", payable(func(card *Card) {}), true, true},
		{"online payment unavailable", payable(func(card *Card) { card.IsOnlinePaymentAvailable = false }), false, false},
		{"free event", payable(func(card *Card) { card.Event.EntryFeeCents = 0 }), false, false},
		{"already paid", payable(func(card *Card) { card.Event.ViewerStatus = attendance.StatusPaid }), false, false},
		{"orga", payable(func(card *Card) { card.Event.ViewerStatus = attendance.StatusOrga }), false, false},
		{"not registered", payable(func(card *Card) { card.Event.ViewerStatus = "" }), false, false},
		{"event over", payable(func(card *Card) { card.Event.EndsAt = now.Add(-time.Minute) }), false, false},
		{"fully booked", payable(func(card *Card) { card.Event.PaidCount = 2 }), true, false},
		{"pending payment", payable(func(card *Card) { card.Event.HasViewerPendingPayment = true }), true, false},
	}
	for _, testCase := range testCases {
		if got := testCase.card.IsPaymentOutstanding(); got != testCase.isPaymentOutstanding {
			t.Errorf("%s: IsPaymentOutstanding = %v", testCase.description, got)
		}
		if got := testCase.card.CanPayOnline(); got != testCase.canPayOnline {
			t.Errorf("%s: CanPayOnline = %v", testCase.description, got)
		}
	}
}

// TestCanPayForOthers checks when the card links to "Clan-Anmeldung": logged in
// (registered or not), online payment available, entry fee, not over and a seat free.
func TestCanPayForOthers(t *testing.T) {
	now := time.Now()
	card := func(change func(card *Card)) Card {
		card := Card{IsLoggedIn: true, IsOnlinePaymentAvailable: true, Event: Event{
			StartsAt: now.Add(time.Hour), EndsAt: now.Add(2 * time.Hour), MaxParticipants: 2, PaidCount: 1, EntryFeeCents: 2500}}
		change(&card)
		return card
	}
	testCases := []struct {
		description string
		card        Card
		expected    bool
	}{
		{"logged in, not registered", card(func(card *Card) {}), true},
		{"registered", card(func(card *Card) { card.Event.ViewerStatus = attendance.StatusRegistered }), true},
		{"already paid themselves", card(func(card *Card) { card.Event.ViewerStatus = attendance.StatusPaid }), true},
		{"guest", card(func(card *Card) { card.IsLoggedIn = false }), false},
		{"online payment unavailable", card(func(card *Card) { card.IsOnlinePaymentAvailable = false }), false},
		{"free event", card(func(card *Card) { card.Event.EntryFeeCents = 0 }), false},
		{"event over", card(func(card *Card) { card.Event.EndsAt = now.Add(-time.Minute) }), false},
		{"fully booked", card(func(card *Card) { card.Event.PaidCount = 2 }), false},
	}
	for _, testCase := range testCases {
		if got := testCase.card.CanPayForOthers(); got != testCase.expected {
			t.Errorf("%s: CanPayForOthers = %v, want %v", testCase.description, got, testCase.expected)
		}
	}
}

// TestAttendeeFilterQuery checks the URL parameters of the participant filter.
func TestAttendeeFilterQuery(t *testing.T) {
	testCases := []struct {
		query, status string
		page          int
		expected      string
	}{
		{"", "", 1, ""},
		{"", "", 2, "page=2"},
		{"max muster", "paid", 1, "q=max+muster&status=paid"},
		{"a&b", "", 3, "page=3&q=a%26b"},
	}
	for _, testCase := range testCases {
		if filterQuery := web.ListQuery(attendeeFilter(testCase.query, testCase.status), testCase.page); filterQuery != testCase.expected {
			t.Errorf("filter query (%q, %q, %d) = %q, want %q", testCase.query, testCase.status, testCase.page, filterQuery, testCase.expected)
		}
	}
}

// TestPickPersonalEvent checks which event "Meine LAN" is about: a running event the viewer
// attends beats an earlier-listed upcoming one, events they do not attend are skipped, and
// without any attended event there is none.
func TestPickPersonalEvent(t *testing.T) {
	now := time.Now()
	runningEvent := func(id int64, viewerStatus string) Event {
		return Event{ID: id, StartsAt: now.Add(-time.Hour), EndsAt: now.Add(time.Hour), ViewerStatus: viewerStatus}
	}
	upcomingEvent := func(id int64, viewerStatus string) Event {
		return Event{ID: id, StartsAt: now.Add(24 * time.Hour), EndsAt: now.Add(48 * time.Hour), ViewerStatus: viewerStatus}
	}
	testCases := []struct {
		name         string
		upcomingList []Event
		wantEventID  int64 // 0 = none
	}{
		{"nothing attended", []Event{runningEvent(1, ""), upcomingEvent(2, "")}, 0},
		{"no events at all", nil, 0},
		{"running attended event", []Event{runningEvent(1, attendance.StatusPaid), upcomingEvent(2, attendance.StatusPaid)}, 1},
		{"running event wins over an earlier listed upcoming one", []Event{upcomingEvent(1, attendance.StatusPaid), runningEvent(2, attendance.StatusRegistered)}, 2},
		{"running event not attended", []Event{runningEvent(1, ""), upcomingEvent(2, attendance.StatusRegistered)}, 2},
		{"first attended upcoming event", []Event{upcomingEvent(1, ""), upcomingEvent(2, attendance.StatusOrga), upcomingEvent(3, attendance.StatusPaid)}, 2},
	}
	for _, testCase := range testCases {
		event, found := PickPersonalEvent(testCase.upcomingList)
		if testCase.wantEventID == 0 {
			if found {
				t.Errorf("%s: got event %d, want none", testCase.name, event.ID)
			}
			continue
		}
		if !found || event.ID != testCase.wantEventID {
			t.Errorf("%s: got event %d (found %v), want %d", testCase.name, event.ID, found, testCase.wantEventID)
		}
	}
}

// TestParseRoleIDs checks that the role checkboxes give each role once and that an unreadable
// value becomes 0, an ID that is reported as unknown.
func TestParseRoleIDs(t *testing.T) {
	got := parseRoleIDs([]string{"3", "1", "3", "x", "-2", ""})
	if want := []int64{3, 1, 0}; !slices.Equal(got, want) {
		t.Errorf("parseRoleIDs = %v, want %v", got, want)
	}
}
