// Rules for changing the schedule that need more than the input itself: the breaks and time slots saved so far. Without
// database and HTTP; the store applies them under the lock (store_schedule.go). What the input alone decides is in
// inputs.go.

package tournaments

import (
	"strconv"
	"time"

	"respawn/internal/messages"
	"respawn/internal/tournaments/competition"
	"respawn/web"
)

// checkNewBreak checks whether the tournament can have one more break next to those it has: at most maxBreakCount
// (field break_name), and no two overlap (break_starts_at) – one may begin when another ends. Empty means valid; the
// limit comes first.
func checkNewBreak(breaks []competition.Break, newBreak competition.Break) web.FieldErrors {
	if len(breaks) >= maxBreakCount {
		return web.FieldErrors{"break_name": messages.TextWith("tournaments.break_limit_reached", maxBreakCount)}
	}
	for _, existingBreak := range breaks {
		if existingBreak.StartsAt.Before(newBreak.EndsAt) && existingBreak.EndsAt.After(newBreak.StartsAt) {
			return web.FieldErrors{"break_starts_at": messages.Text("tournaments.break_overlaps")}
		}
	}
	return nil
}

// checkTimeSlotStarts checks the new starts of all time slots: every saved time slot has
// one, none is unknown, they rise strictly and lie within the event. Messages per field
// starts_at_<timeSlot>; empty means valid. Only the first problem per round is reported.
func checkTimeSlotStarts(starts, savedStarts map[int]time.Time, event EventInfo) web.FieldErrors {
	fieldErrors := web.FieldErrors{}
	for timeSlot := range starts {
		if _, exists := savedStarts[timeSlot]; !exists {
			fieldErrors[timeSlotStartField(timeSlot)] = messages.Text("tournaments.schedule_time_slot_not_found")
		}
	}
	for timeSlot := 1; timeSlot <= len(savedStarts); timeSlot++ {
		startsAt, isGiven := starts[timeSlot]
		field := timeSlotStartField(timeSlot)
		if _, hasError := fieldErrors[field]; hasError {
			continue
		}
		switch {
		case !isGiven:
			fieldErrors[field] = messages.Text("tournaments.time_slot_starts_at_invalid")
		case startsAt.Before(event.StartsAt) || startsAt.After(event.EndsAt):
			fieldErrors[field] = messages.Text("tournaments.schedule_outside_event")
		case timeSlot > 1 && !startsAt.After(starts[timeSlot-1]):
			fieldErrors[field] = messages.Text("tournaments.schedule_order_reversed")
		}
	}
	return fieldErrors
}

// timeSlotStartField is the form field (and field error key) of a round's start.
func timeSlotStartField(timeSlot int) string {
	return "starts_at_" + strconv.Itoa(timeSlot)
}

// checkScheduleShift checks whether the time slots from fromTimeSlot on may move by shift. Errors in this order:
// ErrTimeSlotNotFound, ErrScheduleOrderReversed, ErrStartOutsideEvent (any of the moved starts).
func checkScheduleShift(timeSlots TimeSlots, fromTimeSlot int, shift time.Duration, event EventInfo) error {
	if fromTimeSlot < 1 || fromTimeSlot > len(timeSlots.Starts) {
		return ErrTimeSlotNotFound
	}
	// The first moved time slot still starts after the one before it (the later ones move along). Otherwise the rounds
	// would be shown in the wrong order, and loadNextTimeSlotStart would count the next round from a too early start.
	if fromTimeSlot > 1 && !timeSlots.Starts[fromTimeSlot].Add(shift).After(timeSlots.Starts[fromTimeSlot-1]) {
		return ErrScheduleOrderReversed
	}
	for timeSlot := fromTimeSlot; timeSlot <= len(timeSlots.Starts); timeSlot++ {
		shiftedStart := timeSlots.Starts[timeSlot].Add(shift)
		if shiftedStart.Before(event.StartsAt) || shiftedStart.After(event.EndsAt) {
			return ErrStartOutsideEvent
		}
	}
	return nil
}
