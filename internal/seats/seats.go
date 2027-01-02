// Package seats implements the seat reservation of events: participants pick a seat of
// the event's seating plan on the event page while the seat selection is open (who may is decided by
// attendance.Rules: with an entry fee only who has paid, in a free event everybody registered), the orga with
// the permission seats.manage assigns, moves and releases seats and blocks seats in the
// management (Verwaltung → Events → Platzvergabe).
//
//   - Data model (this file): a seat is named by its group and number (Seat, the label A-07) –
//     the cells of a seating plan have no ID of their own (internal/locations). The selection
//     window comes from the event (seat_reservation_opens_at/_closes_at, edited in the event
//     form of internal/events); Window tells whether it is open.
//   - Database: table event_seats (migration 0024_event_seats). The database guarantees one seat per
//     person and one person or block per seat; the store checks in the same transaction that the person
//     may hold a seat, the window is open and the seat exists in the plan. store.go reads,
//     store_reserve.go gives and frees the seats of people, store_blocks.go blocks, unblocks and frees
//     everything, store_messages.go reads what the notifications need, store_locks.go holds the row locks.
//   - Blocks have two origins: the orga blocks a seat for one event (a row in event_seats without
//     a person), or the seating plan blocks it (Cell.Blocked, set in the editor of
//     internal/locations) for every running or upcoming event that uses the plan. A block of the
//     plan has no row of its own: addPlanBlocks (occupancy.go) adds it to what the event holds, and
//     the orga lifts it for one event by occupying or unblocking the seat (table
//     event_lifted_plan_blocks, migration 0048). Everything that shows or counts seats reads
//     them through Store.LoadOccupancy, so page, map and counters cannot disagree.
//   - Losing the seat (store_ineligible.go): ReleaseIfIneligible frees the seat of someone who lost the status
//     (refund in internal/payments, status change in internal/events), ReleaseAllIneligible those of everybody who
//     may no longer have one because the event costs an entry fee now – both in the transaction of the caller;
//     withdrawing and being removed free it through the foreign key.
//   - Service (service.go): everything the pages and other packages do with seats. After the orga changed
//     the seat of a person it fires the hook SeatChanged, once per person and with the reason if there is
//     one; internal/app connects it with internal/notifications. A participant's own choice, blocking and
//     unblocking do not fire it.
//   - Event page (event_page.go): the seat map below the event card, choosing and releasing.
//     internal/events fetches the section via Handler.LoadEventSeats. Without a login the map names
//     neither people nor the reasons of blocks (mapOptions).
//   - Seat assignment: /management/events/{id}/seats for the orga (events.manage and seats.manage).
//     management.go shows the page with map, list and blocked seats and the card on the management page of
//     the event (Handler.LoadSummary), seat_pick.go the page on which a seat is picked,
//     management_changes.go assigns, moves, releases, blocks and frees everything.
//
// Import directions: seats imports locations (plan, seat labels), attendance, auth, database, hooks,
// messages, textcheck and web, never events or payments – both import seats (the event page, the release on
// a status change) – and never notifications, which imports seats, too. The event data it needs it reads
// itself via SQL (Store.GetEvent), like teamplan.
package seats

import (
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"respawn/internal/attendance"
	"respawn/internal/auth"
	"respawn/internal/database"
	"respawn/internal/locations"
	"respawn/internal/messages"
	"respawn/internal/textcheck"
	"respawn/web"
)

// PermManage allows assigning, moving, releasing and blocking seats in the management –
// together with events.manage, because the seat assignment is part of an event's management.
var PermManage = auth.Define("seats.manage", messages.Text("events.permission_group"), messages.Text("seats.permission_manage_label"),
	messages.Text("seats.permission_manage_description"))

// Errors of the store; the handlers turn them into messages – different ones for the participant
// (Handler.translateError) and the orga (translateManagementError).
var (
	// ErrEventNotFound: the event does not exist (anymore).
	ErrEventNotFound = fmt.Errorf("event of the seats: %w", database.ErrNotFound)
	// ErrNoSeatingPlan: the event has no seating plan – there is nothing to reserve.
	ErrNoSeatingPlan = errors.New("event has no seating plan")
	// ErrNotRegistered: the person is not registered for the event.
	ErrNotRegistered = errors.New("not registered for the event")
	// ErrNotEligible: the status of the registration does not allow a seat in this event, or – when
	// choosing oneself – not choosing one's own seat (attendance.Rules).
	ErrNotEligible = errors.New("registration status does not allow this seat")
	// ErrSelectionNotOpen: the person chooses themselves outside the selection window.
	ErrSelectionNotOpen = errors.New("seat selection is not open")
	// ErrSeatNotInPlan: the seating plan has no seat with this group and number.
	ErrSeatNotInPlan = errors.New("seat not in the seating plan")
	// ErrSeatTaken: someone else sits there, or the orga blocked the seat.
	ErrSeatTaken = errors.New("seat taken")
	// ErrSeatingPlanChanged: the seating plan of the event changed while the seat was being
	// saved – the reservation would point at the old plan. Only a safeguard: every caller locks the
	// event first (see mapWriteError).
	ErrSeatingPlanChanged = errors.New("seating plan of the event changed")
	// ErrBlockNotFound: the seat is not blocked.
	ErrBlockNotFound = fmt.Errorf("block of the seat: %w", database.ErrNotFound)
)

// ---------- Reasons ----------

// maxBlockNoteLength limits the note of a blocked seat (like the check in migration 0024_event_seats).
// The seating plan editor limits the reason of its blocks the same way, so the value is defined once.
const maxBlockNoteLength = locations.MaxBlockNoteLength

// MaxSeatChangeReasonLength limits the reason the orga gives when it assigns or moves a seat (like
// the check in migration 0047_seat_change_reason); internal/notifications cuts to it, too.
const MaxSeatChangeReasonLength = 100

// validateBlockNote checks why a seat is blocked: at most maxBlockNoteLength characters on one line. The
// error is a message for the orga (web.UserError).
func validateBlockNote(note string) error {
	if utf8.RuneCountInString(note) > maxBlockNoteLength {
		return &web.UserError{Message: messages.TextWith("seats.block_note_too_long", maxBlockNoteLength)}
	}
	return validateLine(note)
}

// validateChangeReason checks why the orga gives a person this seat: at most MaxSeatChangeReasonLength
// characters on one line, because the reason goes into a mail and a push message. The error is a message
// for the orga (web.UserError).
func validateChangeReason(reason string) error {
	if utf8.RuneCountInString(reason) > MaxSeatChangeReasonLength {
		return &web.UserError{Message: messages.TextWith("seats.seat_change_reason_too_long", MaxSeatChangeReasonLength)}
	}
	return validateLine(reason)
}

// validateLine refuses characters that PostgreSQL does not store or that do not belong on one line.
func validateLine(text string) error {
	if !textcheck.IsLine(text) {
		return &web.UserError{Message: messages.Text("common.invalid_characters")}
	}
	return nil
}

// ---------- Seat, event and window ----------

// Seat names a seat of a seating plan by its group and number.
type Seat struct {
	Group  string
	Number int
}

// Label returns the seat label ("A-07").
func (seat Seat) Label() string { return locations.SeatLabel(seat.Group, seat.Number) }

// ParseSeat reads a seat label from a form ("A-07"); false if it is not one.
func ParseSeat(label string) (Seat, bool) {
	group, number, err := locations.ParseSeatLabel(label)
	if err != nil {
		return Seat{}, false
	}
	return Seat{Group: group, Number: number}, true
}

// Event is what the seat reservation needs from an event; the store reads it via SQL itself
// (see the package comment).
type Event struct {
	ID            int64
	Name          string
	StartsAt      time.Time
	EndsAt        time.Time
	LocationID    *int64 // nil = no location
	SeatingPlanID *int64 // nil = no seating plan, no seats
	EntryFeeCents int    // 0 = free of charge
	Window        Window
}

// Rules tell which registrations of the event may hold and choose a seat.
func (event Event) Rules() attendance.Rules {
	return attendance.Rules{IsFree: attendance.IsFree(event.EntryFeeCents)}
}

// HasSeatingPlan reports whether the event has a seating plan.
func (event Event) HasSeatingPlan() bool { return event.SeatingPlanID != nil }

// Phases of the seat selection (Window.Phase); the templates choose their text by them.
const (
	PhaseOff     = "off"     // no "Platzwahl ab": only the orga assigns seats
	PhasePending = "pending" // "Platzwahl ab" lies in the future
	PhaseOpen    = "open"    // participants pick their seats now
	PhaseClosed  = "closed"  // after "Platzwahl bis" or the end of the event: seats are fixed
)

// Window is the period in which participants pick their seat themselves.
type Window struct {
	OpensAt  *time.Time // nil = selection off
	ClosesAt *time.Time // nil = until the end of the event
	EndsAt   time.Time  // end of the event – the selection never outlasts it
}

// Phase returns where now lies in the window: PhaseOff, PhasePending, PhaseOpen or PhaseClosed.
func (window Window) Phase(now time.Time) string {
	switch {
	case window.OpensAt == nil:
		return PhaseOff
	case now.Before(*window.OpensAt):
		return PhasePending
	case window.ClosesAt != nil && !now.Before(*window.ClosesAt), !now.Before(window.EndsAt):
		return PhaseClosed
	default:
		return PhaseOpen
	}
}

// IsOpen reports whether participants may pick their seat at now.
func (window Window) IsOpen(now time.Time) bool { return window.Phase(now) == PhaseOpen }

// ---------- Occupied seats ----------

// Origins of a block (Reservation.BlockOrigin).
const (
	BlockOriginEvent = "event" // the orga blocked the seat for this event (a row in event_seats without a person)
	BlockOriginPlan  = "plan"  // the seating plan blocks the seat (set in the editor, applies to every event that uses it)
)

// Reservation is an occupied seat of an event: a participant (UserID set) or a block (UserID nil,
// BlockNote says why) – a block of the orga for this event or one of the seating plan.
type Reservation struct {
	Seat
	UserID      *int64
	Nickname    string // empty for a block
	BlockNote   string // empty for a reservation
	BlockOrigin string // BlockOriginEvent or BlockOriginPlan; empty for a reservation
}

// IsBlock reports whether the seat is blocked (no person sits there).
func (reservation Reservation) IsBlock() bool { return reservation.UserID == nil }

// IsPlanBlock reports whether the seating plan blocks the seat (not the orga for this event).
func (reservation Reservation) IsPlanBlock() bool { return reservation.BlockOrigin == BlockOriginPlan }

// ---------- People who may hold a seat ----------

// SeatHolder is a registration that may hold a seat (attendance.Rules) with its seat, for the
// seat assignment of the orga.
type SeatHolder struct {
	UserID     int64  `db:"user_id"`
	Nickname   string `db:"nickname"`
	FullName   string `db:"full_name"` // "Vorname Nachname"
	Status     string `db:"status"`
	SeatGroup  string `db:"seat_group"`  // empty = no seat
	SeatNumber int    `db:"seat_number"` // 0 = no seat
}

// StatusLabel returns the status for the user interface ("angemeldet", "bezahlt", "Orga").
func (holder SeatHolder) StatusLabel() string { return attendance.StatusLabel(holder.Status) }

// HasSeat reports whether the person has a seat.
func (holder SeatHolder) HasSeat() bool { return holder.SeatGroup != "" }

// SeatLabel returns the seat of the person ("A-07"); empty without seat.
func (holder SeatHolder) SeatLabel() string {
	if !holder.HasSeat() {
		return ""
	}
	return locations.SeatLabel(holder.SeatGroup, holder.SeatNumber)
}

// Seat filters of the list in the seat assignment (SeatHolderFilter.Seat).
const (
	SeatFilterWithSeat    = "with"    // only people with a seat
	SeatFilterWithoutSeat = "without" // only people without a seat
)

// SeatHolderFilter controls search, seat filter and paging of the list in the seat assignment.
type SeatHolderFilter struct {
	Query  string // searches nickname, name and clan
	Seat   string // "" = all, SeatFilterWithSeat or SeatFilterWithoutSeat
	Limit  int    // 0 = all
	Offset int
}

// ---------- What a change did ----------

// ReserveResult tells what a reservation changed: the seat the person had before (nil = none) –
// a new seat moves them. IsUnchanged: they already sat there, nothing was written. HasLiftedBlock:
// the seat was blocked and the orga's reservation lifted the block (for this event).
type ReserveResult struct {
	PreviousSeat   *Seat
	IsUnchanged    bool
	HasLiftedBlock bool
}

// ReleasedSeat is a reservation that ClearAll or ReleaseAllIneligible freed: who sat where.
type ReleasedSeat struct {
	UserID int64
	Seat   Seat
}

// ---------- For the notifications ----------

// OpenSelection is a seat selection that is open right now: the event and its opening time.
type OpenSelection struct {
	EventID int64
	OpensAt time.Time
}
