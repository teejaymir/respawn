// Package events implements the event management: events with name and
// period, to which logged-in users can register and from which they can withdraw.
//
//   - public (handler.go): overview /events, event page, registering and withdrawing
//   - management (permission events.manage): list, page of an event and deletion
//     (admin.go), the form to create and edit (admin_form.go), and the participant list
//     with registering, status changes and refunds by the orga (admin_attendees.go); recording a
//     refund made at PayPal (admin_paypal_refund.go), reached from the payment list of internal/payments
//   - check-in desk (permission events.check_in): list and search (admin_check_in.go), person
//     panel with its forms (admin_check_in_person.go) and the steps from registering on site to
//     checking in (admin_check_in_steps.go)
//   - seat reservation (internal/seats): registers its routes itself; events shows the seat map
//     on the event page (LoadEventSeats via seats.Handler), the window in the form, and frees the
//     seat when the orga sets a status that may not hold one
//   - team planning (internal/teamplan): registers its routes itself; events
//     includes the card in the admin (LoadSummary) and the team section on the
//     event page (LoadEventTeam) via teamplan.Handler, and clears attendance
//     and shifts when someone loses the status orga
//   - home page (internal/home): shows running and upcoming events via
//     LoadUpcomingCards
//
// The orga can restrict an event to selected roles. Who sees it is decided by
// internal/eventaccess: the lists here filter with it, and internal/server closes every address
// below /events/{id} to everybody else.
//
// Data model here, the errors in errors.go, the use cases in service*.go, the database access in store*.go.
package events

import (
	"time"
	"unicode/utf8"

	"respawn/internal/attendance"
	"respawn/internal/auth"
	"respawn/internal/eventaccess"
	"respawn/internal/locations"
	"respawn/internal/messages"
	"respawn/internal/textcheck"
)

// PermManage allows the complete event management, including the list of registered users.
// Registering and withdrawing is allowed for every logged-in user – there is no permission for it,
// only a restricted event is closed to whoever cannot see it (internal/eventaccess, which also
// holds the keys of the two permissions that see every event).
var PermManage = auth.Define(eventaccess.ManagePermissionKey, messages.Text("events.permission_group"), messages.Text("events.permission_manage_label"),
	messages.Text("events.permission_manage_description"))

// PermCheckIn allows operating the check-in desk (admin_check_in.go): check people in, set an unpaid
// registration to paid, register an existing account on site and fix first name, last name, birth
// date and LAN card. It does not include PermManage, so helpers at the desk need nothing else
// (besides management.access).
var PermCheckIn = auth.Define(eventaccess.CheckInPermissionKey, messages.Text("events.permission_group"), messages.Text("events.permission_check_in_label"),
	messages.Text("events.permission_check_in_description"))

// maxNameLength limits the name in characters (like the check in migration 0010_events).
const maxNameLength = 200

// maxEntryFeeCents limits the entry fee (like the check in migration 0010_events and the
// maximum amount of internal/paypal).
const maxEntryFeeCents = 100000

// maxTournamentTokens limits the token budget per person (like the check in migration 0012_tournaments).
const maxTournamentTokens = 1000

// maxVisibleRoles limits how many roles a restricted event can be opened to.
const maxVisibleRoles = 50

// Event is an event with a period and registration rules. ParticipantCount,
// PaidCount and ViewerStatus are computed by the query: ViewerStatus is the
// status of the user for whom the event was loaded (empty = not registered or
// not logged in).
type Event struct {
	ID                  int64      `db:"id"`
	Name                string     `db:"name"`
	StartsAt            time.Time  `db:"starts_at"`
	EndsAt              time.Time  `db:"ends_at"`
	MaxParticipants     int        `db:"max_participants"`      // places; who takes one is decided by attendance.Rules
	MinAge              int        `db:"min_age"`               // minimum age at the start; 0 = none
	RegistrationOpensAt *time.Time `db:"registration_opens_at"` // nil = registration open immediately
	EntryFeeCents       int        `db:"entry_fee_cents"`       // entry fee in cents (EUR); 0 = free: registering is enough for everything
	CreatedAt           time.Time  `db:"created_at"`
	UpdatedAt           time.Time  `db:"updated_at"`
	ParticipantCount    int        `db:"participant_count"` // registered + paid (without orga)
	PaidCount           int        `db:"paid_count"`
	ViewerStatus        string     `db:"viewer_status"`
	// HasViewerPendingPayment: a PayPal payment of the viewer is captured, but PayPal still
	// holds the money (event_payment_shares status pending) – the card shows "PayPal prüft noch".
	HasViewerPendingPayment bool `db:"has_viewer_pending_payment"`
	// PaidByNickname is the nickname of the person who paid the viewer's entry fee through PayPal,
	// when that is somebody else and their account still exists; empty otherwise. The query fills it
	// for the viewer only (never for other users), so the card may show it to the viewer.
	PaidByNickname string `db:"paid_by_nickname"`
	// HasHeldPayments: PayPal holds money of the event that was not refunded (a payment of anyone
	// with status pending or completed) – one half of the rule of CanDelete.
	HasHeldPayments bool `db:"has_held_payments"`

	// Location and seating plan (both optional, nil = none). Name, address and website
	// are added by a subquery (empty without location); the public card shows
	// only the location, the seating plan appears only in the admin.
	LocationID         *int64 `db:"location_id"`
	SeatingPlanID      *int64 `db:"seating_plan_id"`
	LocationName       string `db:"location_name"`
	LocationStreet     string `db:"location_street"`
	LocationPostalCode string `db:"location_postal_code"`
	LocationCity       string `db:"location_city"`
	LocationWebsiteURL string `db:"location_website_url"` // http(s) address, empty = the location has none
	SeatingPlanName    string `db:"seating_plan_name"`

	// Seat selection (internal/seats): from when participants pick their seat themselves
	// (nil = off, only the orga assigns seats) and until when (nil = until the end). The
	// viewer's seat comes from a subquery (empty group = no seat).
	SeatReservationOpensAt  *time.Time `db:"seat_reservation_opens_at"`
	SeatReservationClosesAt *time.Time `db:"seat_reservation_closes_at"`
	ViewerSeatGroup         string     `db:"viewer_seat_group"`
	ViewerSeatNumber        int        `db:"viewer_seat_number"`

	// Tournaments (internal/tournaments): how many tokens each person may spend
	// at most on tournaments in the event, and whether orga may take part.
	MaxTournamentTokens    int  `db:"max_tournament_tokens"`
	CanOrgaJoinTournaments bool `db:"can_orga_join_tournaments"`

	// IsRestricted: only holders of selected roles (Store.ListVisibleRoles), registered people and
	// the event management may know of the event (internal/eventaccess).
	IsRestricted bool `db:"is_restricted"`
}

// VisibleRole is a role that sees a restricted event: what the pages need to name it.
type VisibleRole struct {
	ID    int64  `db:"id"`
	Name  string `db:"name"`
	Color string `db:"color"`
}

// HasLocation reports whether a location is assigned to the event.
func (event Event) HasLocation() bool {
	return event.LocationID != nil
}

// ViewerSeatLabel returns the seat of the viewer ("A-07"); empty if they have none.
func (event Event) ViewerSeatLabel() string {
	if event.ViewerSeatGroup == "" {
		return ""
	}
	return locations.SeatLabel(event.ViewerSeatGroup, event.ViewerSeatNumber)
}

// IsAttending reports whether the user for whom the event was loaded is attending.
func (event Event) IsAttending() bool {
	return event.ViewerStatus != ""
}

// IsViewerPaid reports whether the viewer's registration has status "bezahlt".
func (event Event) IsViewerPaid() bool {
	return event.ViewerStatus == attendance.StatusPaid
}

// IsViewerOrga reports whether the viewer is registered with status "Orga".
func (event Event) IsViewerOrga() bool {
	return event.ViewerStatus == attendance.StatusOrga
}

// IsRegistrationPending reports whether the registration start lies in the future.
func (event Event) IsRegistrationPending() bool {
	return event.RegistrationOpensAt != nil && time.Now().Before(*event.RegistrationOpensAt)
}

// IsFree reports whether the event has no entry fee.
func (event Event) IsFree() bool {
	return attendance.IsFree(event.EntryFeeCents)
}

// Rules tell what the status of a registration allows in the event.
func (event Event) Rules() attendance.Rules {
	return attendance.Rules{IsFree: event.IsFree(), CanOrgaJoinTournaments: event.CanOrgaJoinTournaments}
}

// TakenPlaces is how many of the MaxParticipants places are taken: by everybody registered in a free event,
// otherwise only by those who have paid. The orga takes none.
func (event Event) TakenPlaces() int {
	if event.IsFree() {
		return event.ParticipantCount
	}
	return event.PaidCount
}

// IsFull reports whether all places are taken. With an entry fee registering is still possible, "Ausgebucht" is
// only a hint there; a free event refuses it (IsRegistrationFull).
func (event Event) IsFull() bool {
	return event.TakenPlaces() >= event.MaxParticipants
}

// IsRegistrationFull reports whether nobody can register themselves any more because every place of a free event is
// taken. Only the display – Store.AddAttendee decides.
func (event Event) IsRegistrationFull() bool {
	return event.IsFree() && event.IsFull()
}

// IsOverbooked reports whether more places are taken than there are: the orga may exceed the limit, and it can be
// lowered later.
func (event Event) IsOverbooked() bool {
	return event.TakenPlaces() > event.MaxParticipants
}

// CanDelete reports whether the event may be deleted: only without paid participants and
// while PayPal holds no money of it (HasHeldPayments). Only the display – Store.Delete checks
// the same rule again under the locks of a running payment and decides.
func (event Event) CanDelete() bool {
	return event.PaidCount == 0 && !event.HasHeldPayments
}

// CanViewerCancel reports whether the user may withdraw themselves: only until the
// end, not with status "bezahlt" and not while PayPal checks a payment (then only via the orga).
// Only the display – Store.WithdrawAttendee decides.
func (event Event) CanViewerCancel() bool {
	return event.IsAttending() && !event.IsViewerPaid() && !event.HasViewerPendingPayment &&
		!event.HasEnded()
}

// IsRunning reports whether the event is taking place right now.
func (event Event) IsRunning() bool {
	now := time.Now()
	return !now.Before(event.StartsAt) && now.Before(event.EndsAt)
}

// HasEnded reports whether the event is over. Then registering and withdrawing are no longer possible.
func (event Event) HasEnded() bool {
	return !time.Now().Before(event.EndsAt)
}

// PickPersonalEvent chooses the event the personal page "Meine LAN" is about: the running event
// the viewer attends, otherwise the next upcoming one they attend. upcomingEvents are the
// events that are not over, the earliest first (Store.ListUpcoming loaded for the viewer);
// false = the viewer attends none of them.
func PickPersonalEvent(upcomingEvents []Event) (Event, bool) {
	var nextAttendedEvent *Event
	for i := range upcomingEvents {
		event := &upcomingEvents[i]
		if !event.IsAttending() {
			continue
		}
		if event.IsRunning() {
			return *event, true
		}
		if nextAttendedEvent == nil {
			nextAttendedEvent = event
		}
	}
	if nextAttendedEvent == nil {
		return Event{}, false
	}
	return *nextAttendedEvent, true
}

// Attendee is a user who has registered for an event.
type Attendee struct {
	UserID    int64     `db:"user_id"`
	Nickname  string    `db:"nickname"`
	FullName  string    `db:"full_name"` // first and last name
	Clan      string    `db:"clan"`      // empty = no clan
	Email     string    `db:"email"`
	IsActive  bool      `db:"is_active"`
	Status    string    `db:"status"`
	BirthDate time.Time `db:"birth_date"`
	CreatedAt time.Time `db:"created_at"` // time of the registration
	// Seat in the seating plan (internal/seats); empty group = none
	SeatGroup  string `db:"seat_group"`
	SeatNumber int    `db:"seat_number"`
}

// SeatLabel returns the seat of the registration ("A-07"); empty without seat.
func (attendee Attendee) SeatLabel() string {
	if attendee.SeatGroup == "" {
		return ""
	}
	return locations.SeatLabel(attendee.SeatGroup, attendee.SeatNumber)
}

// StatusLabel returns the status for the user interface ("angemeldet", "bezahlt", "Orga").
func (attendee Attendee) StatusLabel() string {
	return attendance.StatusLabel(attendee.Status)
}

// Card is an event as the card (fragment event_card) needs it: only
// registered users get buttons to register and withdraw, all others get a
// link to the login.
type Card struct {
	Event      Event
	IsLoggedIn bool
	IsTooYoung bool // registered user is younger than MinAge at the start of the event
	// IsOnlinePaymentAvailable: PayPal is ready and the public address is set
	// (payments.Service.IsAvailable) – only then the card offers to pay online.
	IsOnlinePaymentAvailable bool
}

// IsPaymentOutstanding reports whether the viewer still owes an entry fee that can be paid
// online: registered (not paid, not orga), the event has an entry fee and is not over, and
// online payment is available. The card then shows the button or why it is missing.
func (card Card) IsPaymentOutstanding() bool {
	event := card.Event
	return card.IsOnlinePaymentAvailable && event.ViewerStatus == attendance.StatusRegistered &&
		!event.IsFree() && !event.HasEnded()
}

// CanPayOnline reports whether the card shows "Mit PayPal bezahlen": the fee is outstanding,
// a seat is free and no earlier payment is still being checked by PayPal. The handler of
// internal/payments checks the same rules again – this only decides the display.
func (card Card) CanPayOnline() bool {
	return card.IsPaymentOutstanding() && !card.Event.IsFull() && !card.Event.HasViewerPendingPayment
}

// CanPayForOthers reports whether the card links to "Clan-Anmeldung": the viewer is
// logged in (they need not be registered themselves), online payment is available, the event has
// an entry fee, is not over and has a free seat. The page and the handler of internal/payments
// check the same rules again – this only decides the display.
func (card Card) CanPayForOthers() bool {
	event := card.Event
	return card.IsLoggedIn && card.IsOnlinePaymentAvailable && !event.IsFree() && !event.HasEnded() && !event.IsFull()
}

// newCards wraps events as cards for the calling user (nil = not
// registered). location is the time zone in which the start of the event
// counts as the reference date for the age; isOnlinePaymentAvailable tells whether
// the cards may offer to pay the entry fee with PayPal.
func newCards(events []Event, currentUser *auth.CurrentUser, location *time.Location, isOnlinePaymentAvailable bool) []Card {
	cards := make([]Card, len(events))
	for i, event := range events {
		cards[i] = Card{Event: event, IsLoggedIn: currentUser != nil, IsOnlinePaymentAvailable: isOnlinePaymentAvailable}
		if currentUser != nil {
			cards[i].IsTooYoung = !isOldEnough(event, currentUser.BirthDate, location)
		}
	}
	return cards
}

// isOldEnough reports whether someone with birth date birthDate has reached the
// minimum age at the start of the event (calendar day in location).
func isOldEnough(event Event, birthDate time.Time, location *time.Location) bool {
	// A missing birth date (account created from a Keycloak login) is never old enough
	if birthDate.IsZero() {
		return false
	}
	return auth.AgeOn(birthDate, event.StartsAt.In(location)) >= event.MinAge
}

// ageOnDay returns the age somebody has on a day (the start of an event in the configured time zone) for the lists of
// the orga. A missing birth date has no age and counts as underage if the event has a minimum age.
func ageOnDay(birthDate, day time.Time, minAge int) (age int, hasNoAge, isUnderage bool) {
	if birthDate.IsZero() {
		return 0, true, minAge > 0
	}
	age = auth.AgeOn(birthDate, day)
	return age, false, age < minAge
}

// viewerID returns the user ID the queries compute ViewerStatus for; 0 without login (public
// pages), which matches no registration.
func viewerID(currentUser *auth.CurrentUser) int64 {
	if currentUser == nil {
		return 0
	}
	return currentUser.ID
}

// Input holds the values submitted by the form. StartsAt, EndsAt,
// MaxParticipants and MinAge are nil if the value is missing or invalid.
type Input struct {
	Name                          string
	StartsAt                      *time.Time
	EndsAt                        *time.Time
	MaxParticipants               *int
	MinAge                        *int
	RegistrationOpensAt           *time.Time // nil = open immediately
	HasInvalidRegistrationOpensAt bool       // field filled in, but not a valid point in time
	LocationID                    *int64     // nil = no location
	SeatingPlanID                 *int64     // nil = no seating plan; only together with a location
	MaxTournamentTokens           *int       // token budget per person for tournaments (0–1000)
	EntryFeeCents                 *int       // entry fee in cents, 0 = free; nil = neither "free" chosen nor a valid amount
	CanOrgaJoinTournaments        bool       // orga may take part in tournaments
	// IsRestricted and the roles that then see the event; the roles count only with IsRestricted,
	// and none is allowed (then only the event management and registered people see it)
	IsRestricted   bool
	VisibleRoleIDs []int64

	// Seat selection window; both optional (nil = off resp. until the end of the event)
	SeatReservationOpensAt            *time.Time
	SeatReservationClosesAt           *time.Time
	HasInvalidSeatReservationOpensAt  bool // field filled in, but not a valid point in time
	HasInvalidSeatReservationClosesAt bool
}

// Validate returns error messages per field name; empty means valid. Events in
// the past are allowed (e.g. for entering them afterwards).
func (input Input) Validate() map[string]string {
	fieldErrors := map[string]string{}
	switch {
	case input.Name == "":
		fieldErrors["name"] = messages.Text("events.name_required")
	case utf8.RuneCountInString(input.Name) > maxNameLength:
		fieldErrors["name"] = messages.Text("events.name_too_long")
	case !textcheck.IsLine(input.Name):
		// Characters the database refuses, or that would break the line in mails and lists
		fieldErrors["name"] = messages.Text("common.invalid_characters")
	}
	if input.StartsAt == nil {
		fieldErrors["starts_at"] = messages.Text("common.start_required")
	}
	switch {
	case input.EndsAt == nil:
		fieldErrors["ends_at"] = messages.Text("common.end_required")
	case input.StartsAt != nil && !input.EndsAt.After(*input.StartsAt):
		fieldErrors["ends_at"] = messages.Text("events.end_before_start")
	}
	if input.MaxParticipants == nil || *input.MaxParticipants < 1 || *input.MaxParticipants > 10000 {
		fieldErrors["max_participants"] = messages.Text("events.max_participants_invalid")
	}
	if input.MinAge == nil || *input.MinAge < 0 || *input.MinAge > 99 {
		fieldErrors["min_age"] = messages.Text("events.min_age_invalid")
	}
	if input.MaxTournamentTokens == nil || *input.MaxTournamentTokens < 0 || *input.MaxTournamentTokens > maxTournamentTokens {
		fieldErrors["max_tournament_tokens"] = messages.Text("events.max_tournament_tokens_invalid")
	}
	if input.EntryFeeCents == nil || *input.EntryFeeCents < 0 || *input.EntryFeeCents > maxEntryFeeCents {
		fieldErrors["entry_fee"] = messages.Text("events.entry_fee_invalid")
	}
	switch {
	case input.HasInvalidRegistrationOpensAt:
		fieldErrors["registration_opens_at"] = messages.Text("events.registration_opens_at_invalid")
	case input.RegistrationOpensAt != nil && input.EndsAt != nil && !input.RegistrationOpensAt.Before(*input.EndsAt):
		fieldErrors["registration_opens_at"] = messages.Text("events.registration_opens_after_end")
	}
	input.validateSeatReservationWindow(fieldErrors)
	// Whether the roles exist is checked by the service with the database (validateVisibleRoles)
	if input.IsRestricted && len(input.VisibleRoleIDs) > maxVisibleRoles {
		fieldErrors["visible_role_ids"] = messages.TextWith("events.visible_roles_too_many", maxVisibleRoles)
	}
	// Whether location and seating plan exist and belong together is checked by the
	// service with the database (validateLocationChoice); here only the rule
	// "seating plan only with location".
	if input.SeatingPlanID != nil && input.LocationID == nil {
		fieldErrors["seating_plan_id"] = messages.Text("events.location_required_for_seating_plan")
	}
	return fieldErrors
}

// validateSeatReservationWindow checks the seat selection window: valid points in time, a
// closing time only after an opening time, both before the end of the event (the selection
// ends with the event anyway) and an opening time only with a seating plan to choose from.
// The same rules hold in the database (events_seat_reservation_window_check), except those
// that depend on the end and the plan.
func (input Input) validateSeatReservationWindow(fieldErrors map[string]string) {
	switch {
	case input.HasInvalidSeatReservationOpensAt:
		fieldErrors["seat_reservation_opens_at"] = messages.Text("events.seat_reservation_opens_at_invalid")
	case input.SeatReservationOpensAt == nil:
	case input.SeatingPlanID == nil:
		fieldErrors["seat_reservation_opens_at"] = messages.Text("events.seat_reservation_without_seating_plan")
	case input.EndsAt != nil && !input.SeatReservationOpensAt.Before(*input.EndsAt):
		fieldErrors["seat_reservation_opens_at"] = messages.Text("events.seat_reservation_opens_after_end")
	}
	switch {
	case input.HasInvalidSeatReservationClosesAt:
		fieldErrors["seat_reservation_closes_at"] = messages.Text("events.seat_reservation_closes_at_invalid")
	case input.SeatReservationClosesAt == nil:
	case input.SeatReservationOpensAt == nil && !input.HasInvalidSeatReservationOpensAt:
		fieldErrors["seat_reservation_closes_at"] = messages.Text("events.seat_reservation_closes_without_opens")
	case input.SeatReservationOpensAt != nil && !input.SeatReservationClosesAt.After(*input.SeatReservationOpensAt):
		fieldErrors["seat_reservation_closes_at"] = messages.Text("events.seat_reservation_closes_before_opens")
	case input.EndsAt != nil && input.SeatReservationClosesAt.After(*input.EndsAt):
		fieldErrors["seat_reservation_closes_at"] = messages.Text("events.seat_reservation_closes_after_end")
	}
}
