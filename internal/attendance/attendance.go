// Package attendance describes the registration status of a user for an event
// (column event_attendees.status): registered, paid or orga, and what each of them allows (Rules).
//
// Why a separate small package: events (registration, participant list),
// tournaments (who may play), teamplan (who belongs to the team) and
// sampledata need the same values and rules, but must not import each
// other (tournaments and teamplan are used by events).
// seats (who may hold a seat) uses them as well. Before, every package had its own copy.
package attendance

import "respawn/internal/messages"

// Status of a registration. Self-registered users are always "registered";
// only the orga sets "paid" and "orga".
const (
	StatusRegistered = "registered" // registered; takes a place only if the event is free
	StatusPaid       = "paid"       // paid – takes a place
	StatusOrga       = "orga"       // orga – does not count toward the limit, belongs to the team
)

// Statuses lists all statuses in the order of the selection fields.
var Statuses = []string{StatusRegistered, StatusPaid, StatusOrga}

// IsKnownStatus reports whether a value (e.g. from a form) is a valid status.
func IsKnownStatus(status string) bool {
	return status == StatusRegistered || status == StatusPaid || status == StatusOrga
}

// StatusLabel returns the label of a status for the user interface.
func StatusLabel(status string) string {
	switch status {
	case StatusPaid:
		return messages.Text("attendance.status_paid")
	case StatusOrga:
		return messages.Text("attendance.status_orga")
	default:
		return messages.Text("attendance.status_registered")
	}
}

// ---------- What a status allows ----------

// IsFree reports whether an event with this entry fee costs nothing. The fee is the only mark of a free event:
// a second one could contradict it.
func IsFree(entryFeeCents int) bool {
	return entryFeeCents == 0
}

// Rules say what the status of a registration allows in one event. They depend on the event: with an entry fee
// only who has paid takes part in everything, without one registering is enough.
//
//	status       with an entry fee          free of charge
//	registered   nothing yet                like paid
//	paid         takes a place, picks a     the same
//	             seat, plays tournaments
//	orga         takes no place, is seated  the same
//	             by the orga, plays only
//	             if the event allows it
type Rules struct {
	// IsFree: the event has no entry fee (IsFree of the fee).
	IsFree bool
	// CanOrgaJoinTournaments: the event lets the orga take part in tournaments.
	CanOrgaJoinTournaments bool
}

// TakesPlace reports whether a registration with this status takes one of the places of the event
// (events.max_participants).
func (rules Rules) TakesPlace(status string) bool {
	return status == StatusPaid || (status == StatusRegistered && rules.IsFree)
}

// CanPlay reports whether this status allows joining a tournament of the event.
func (rules Rules) CanPlay(status string) bool {
	return rules.TakesPlace(status) || (status == StatusOrga && rules.CanOrgaJoinTournaments)
}

// CanChooseOwnSeat reports whether someone with this status picks their seat themselves while the seat selection is
// open: everybody who takes a place. The orga places its members itself.
func (rules Rules) CanChooseOwnSeat(status string) bool {
	return rules.TakesPlace(status)
}

// CanHoldSeat reports whether this status may hold a seat of the seating plan (internal/seats). Who loses such a
// status (refund, set back to "registered") loses the seat.
func (rules Rules) CanHoldSeat(status string) bool {
	return rules.TakesPlace(status) || status == StatusOrga
}

// ---------- The same rules in SQL ----------

// TakesPlaceCondition is TakesPlace as an SQL condition. status and entryFeeCents are SQL expressions for the
// columns event_attendees.status and events.entry_fee_cents, never user input.
func TakesPlaceCondition(status, entryFeeCents string) string {
	return "(" + status + " = '" + StatusPaid + "' OR (" + status + " = '" + StatusRegistered + "' AND " + entryFeeCents + " = 0))"
}

// HoldsSeatCondition is CanHoldSeat as an SQL condition; the arguments are those of TakesPlaceCondition.
func HoldsSeatCondition(status, entryFeeCents string) string {
	return "(" + TakesPlaceCondition(status, entryFeeCents) + " OR " + status + " = '" + StatusOrga + "')"
}
