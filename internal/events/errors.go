// The errors of the area and what the pages make of them. Whatever a form or an address names may be deleted
// between the check of the service and the save; the foreign key then refuses the save. That is reported like
// something that was already gone at the check.

package events

import (
	"errors"
	"fmt"
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/database"
	"respawn/internal/messages"
	"respawn/internal/payments"
	"respawn/internal/seats"
	"respawn/internal/tournaments"
	"respawn/web"
)

// ErrNotFound: the event does not exist (anymore).
var ErrNotFound = fmt.Errorf("event: %w", database.ErrNotFound)

// ErrChanged: somebody has saved the event since the form was loaded.
var ErrChanged = fmt.Errorf("event: %w", database.ErrChanged)

// ErrHasPaidAttendees: the event has paid participants and therefore must not be
// deleted (otherwise payments would be lost).
var ErrHasPaidAttendees = errors.New("event has paid attendees")

// ErrHasPayments: PayPal holds money of the event that was not refunded (a pending or
// completed payment) – deleting would lose the record of it; refund first.
var ErrHasPayments = errors.New("event has payments that were not refunded")

// ErrEventFull: the event is free and all its places are taken, so nobody can register themselves. With an entry fee
// a full event still takes registrations, and the orga may exceed the limit in both.
var ErrEventFull = errors.New("free event is full")

// ErrSeatsReserved: the seating plan of the event cannot change while seats of it are reserved or
// blocked (internal/seats) – the orga releases them in the seat assignment first.
var ErrSeatsReserved = errors.New("seats of the event are reserved")

// ErrAttendeeNotFound: the user is not registered for the event (anymore).
var ErrAttendeeNotFound = fmt.Errorf("registration: %w", database.ErrNotFound)

// ErrAttendeePaid: the registration has status "paid" – the person cannot withdraw on their own
// (Store.WithdrawAttendee), only the orga can remove them.
var ErrAttendeePaid = errors.New("registration is paid")

// ErrAttendeePaymentHeld: PayPal holds money of the registration (a pending or completed
// payment) – the person cannot withdraw on their own, or the money would have no registration
// left to show and refund it with.
var ErrAttendeePaymentHeld = errors.New("paypal holds money of the registration")

// ---------- References ----------

// Errors for a reference that does not exist (anymore). A missing event is ErrNotFound.
var (
	// ErrAccountNotFound: the account to register or the one at the desk is gone.
	ErrAccountNotFound = fmt.Errorf("account: %w", database.ErrNotFound)
	// ErrLocationNotFound: the location of the event is gone.
	ErrLocationNotFound = fmt.Errorf("location of the event: %w", database.ErrNotFound)
	// ErrSeatingPlanNotFound: the seating plan is gone or belongs to another location.
	ErrSeatingPlanNotFound = fmt.Errorf("seating plan of the event: %w", database.ErrNotFound)
)

// referenceError translates the refusal of a foreign key into the error of what is missing, or into
// ErrSeatsReserved if seats still need the seating plan; other errors pass.
func referenceError(err error) error {
	if !database.IsForeignKeyViolation(err) {
		return err
	}
	switch database.ViolatedConstraintName(err) {
	case "events_location_id_fkey":
		return ErrLocationNotFound
	case "events_seating_plan_id_location_id_fkey":
		return ErrSeatingPlanNotFound
	case "event_seats_event_plan_fkey":
		return ErrSeatsReserved
	case "event_attendees_event_id_fkey":
		return ErrNotFound
	case "event_attendees_user_id_fkey", "event_attendees_checked_in_by_user_id_fkey":
		return ErrAccountNotFound
	}
	return err
}

// ---------- Refusals of the check-in desk ----------

// Refusals of the desk; deskError turns them into messages.
var (
	// ErrCheckInEventEnded: the event is over, and the desk closes with it.
	ErrCheckInEventEnded = errors.New("event is over, its desk is closed")
	// ErrCheckInUnpaid: the registration has status "registered" and the event has an entry fee –
	// it has to be marked paid first.
	ErrCheckInUnpaid = errors.New("registration is not paid")
	// ErrNotAwaitingPayment: the registration is paid or orga already – the desk only turns
	// "registered" into "paid", never anything else.
	ErrNotAwaitingPayment = errors.New("registration is not awaiting payment")
	// ErrPaymentPending: PayPal captured a payment of the person and still checks it; marking the
	// registration paid at the desk would take the money twice.
	ErrPaymentPending = errors.New("paypal still checks a payment of the registration")
	// ErrAlreadyRegistered: registering on site found an existing registration, which the desk
	// never overwrites.
	ErrAlreadyRegistered = errors.New("already registered")
)

// ---------- Answers ----------

// Refusals that already carry their message, for the pages of the area.
var (
	// errEventEnded: someone wants to register or withdraw after the end.
	errEventEnded = &web.UserError{Status: http.StatusConflict, Message: messages.Text("events.ended")}
	// errEventFull is the answer to ErrEventFull.
	errEventFull = &web.UserError{Status: http.StatusConflict, Message: messages.Text("events.full")}
	// errUnknownAttendeeStatus: the status is none of the package attendance (or not allowed at the desk).
	errUnknownAttendeeStatus = &web.UserError{Message: messages.Text("events.unknown_status")}
	errAttendeeNotFound      = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("events.attendee_not_found")}
)

// goneError turns a missing event, account or registration into the 404 of the pages, and an event that somebody
// else has saved meanwhile into the 409 of an outdated form; other errors pass. A page loads the
// event first, but reads it again after a save, and so do the areas it asks for its parts (seats,
// tournaments): each of these reads may come after a deletion and reports it with an error of its own.
//
// It names every error instead of asking for database.ErrNotFound: several different things can be missing
// here, and each has its own message.
func goneError(err error) error {
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, seats.ErrEventNotFound), errors.Is(err, tournaments.ErrEventNotFound),
		errors.Is(err, payments.ErrNotFound): // a payment only disappears together with its event
		return web.ErrEventNotFound
	case errors.Is(err, ErrAccountNotFound), errors.Is(err, auth.ErrNotFound):
		return web.ErrAccountNotFound
	case errors.Is(err, ErrAttendeeNotFound):
		return errAttendeeNotFound
	case errors.Is(err, ErrChanged):
		return web.ErrFormOutdated
	}
	return err
}

// Messages of the desk.
var (
	errCheckInEventEnded         = &web.UserError{Status: http.StatusConflict, Message: messages.Text("events.check_in_event_ended")}
	errCheckInUnpaid             = &web.UserError{Status: http.StatusConflict, Message: messages.Text("events.check_in_unpaid")}
	errCheckInNotAwaitingPayment = &web.UserError{Status: http.StatusConflict, Message: messages.Text("events.check_in_not_awaiting_payment")}
	errCheckInPaymentPending     = &web.UserError{Status: http.StatusConflict, Message: messages.Text("events.check_in_payment_pending")}
	errCheckInAlreadyRegistered  = &web.UserError{Status: http.StatusConflict, Message: messages.Text("events.check_in_already_registered")}
)

// deskError turns the refusals of the desk into its messages, and what is gone into those of goneError; other
// errors, also nil, pass.
func deskError(err error) error {
	switch {
	case errors.Is(err, ErrCheckInEventEnded):
		return errCheckInEventEnded
	case errors.Is(err, ErrAttendeeNotFound):
		return errAttendeeNotFound
	case errors.Is(err, ErrCheckInUnpaid):
		return errCheckInUnpaid
	case errors.Is(err, ErrNotAwaitingPayment):
		return errCheckInNotAwaitingPayment
	case errors.Is(err, ErrPaymentPending):
		return errCheckInPaymentPending
	case errors.Is(err, ErrAlreadyRegistered):
		return errCheckInAlreadyRegistered
	}
	return goneError(err)
}
