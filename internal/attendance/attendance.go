// Package attendance describes the registration status of a user for an event
// (column event_attendees.status): registered, paid or orga.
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
	StatusRegistered = "registered" // registered
	StatusPaid       = "paid"       // paid – only this status takes a seat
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

// IsEligibleForTournament reports whether a status allows joining a tournament:
// paid, or orga if the event allows it (canOrgaJoin).
func IsEligibleForTournament(status string, canOrgaJoin bool) bool {
	return status == StatusPaid || (status == StatusOrga && canOrgaJoin)
}

// SeatHoldingStatuses are the statuses that may hold a seat of the seating plan (internal/seats):
// paid participants and the orga. Who loses such a status (refund, status set back to
// "registered") loses the seat; the orga is placed by the orga, never by itself.
var SeatHoldingStatuses = []string{StatusPaid, StatusOrga}

// CanHoldSeat reports whether a status may hold a seat (SeatHoldingStatuses).
func CanHoldSeat(status string) bool {
	return status == StatusPaid || status == StatusOrga
}

// CanChooseOwnSeat reports whether someone with this status picks their seat themselves while
// the seat selection is open: only paid participants – the orga places its members itself.
func CanChooseOwnSeat(status string) bool {
	return status == StatusPaid
}
