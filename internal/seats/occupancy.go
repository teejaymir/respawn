// What an event holds besides its own rows in event_seats: the blocks of its seating plan.
//
// The seating plan editor marks seats as blocked (locations.Cell.Blocked) – orga tables, emergency
// exits, broken chairs. Such a block has no row per event: it applies to every running or upcoming
// event that uses the plan, also after later changes in the editor. This file holds the one rule
// for it (addPlanBlocks); Store.LoadOccupancy applies it, and the event page, the seat
// assignment and the counters read the seats through it, so they cannot disagree.
//
// The orga lifts a block of the plan for one event by occupying or unblocking the seat in the seat
// assignment (store_blocks.go writes the row in event_lifted_plan_blocks, migration 0048); the plan and all
// other events keep the block.

package seats

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"respawn/internal/locations"
)

// isPlanBlockActive reports whether a block of the seating plan on the seat applies to the event
// at now: the plan blocks the seat and the event is not over. Past events do not hold the plan
// (like in locations.Store.UpdateSeatingPlan), so their seats show only what was reserved or
// blocked for them. Whether the orga lifted the block is a separate question (event_lifted_plan_blocks).
func isPlanBlockActive(cell locations.Cell, event Event, now time.Time) bool {
	return cell.Blocked && event.EndsAt.After(now)
}

// addPlanBlocks returns the rows of event_seats of the event plus the blocks of its seating plan:
// every seat of the plan that is blocked (isPlanBlockActive), that nobody holds or blocked for
// the event already (a person who held the seat before the plan blocked it keeps it – the block
// takes effect once the seat is free) and that the orga has not lifted for this event
// (liftedSeats). The reason comes from the cell. The result is in the order of the plan's groups,
// then by number – the order of the map. reservations is not changed.
func addPlanBlocks(plan locations.SeatingPlan, event Event, reservations []Reservation, liftedSeats map[Seat]bool, now time.Time) []Reservation {
	// 1. Seats that already have a row
	isOccupied := make(map[Seat]bool, len(reservations))
	for _, reservation := range reservations {
		isOccupied[reservation.Seat] = true
	}

	// 2. The blocks of the plan that apply
	occupiedSeats := slices.Clone(reservations)
	for _, cell := range plan.Cells {
		if !cell.IsReservableSeat() || !isPlanBlockActive(cell, event, now) {
			continue
		}
		seat := Seat{Group: cell.Group, Number: cell.Number}
		if isOccupied[seat] || liftedSeats[seat] {
			continue
		}
		occupiedSeats = append(occupiedSeats, Reservation{Seat: seat, BlockNote: cell.BlockNote, BlockOrigin: BlockOriginPlan})
	}

	// 3. In the order of the groups of the plan, then by number; seats of groups the plan no
	//    longer has (reservations of past events) come last
	groupOrder := make(map[string]int, len(plan.SeatGroups))
	for index, seatGroup := range plan.SeatGroups {
		groupOrder[seatGroup.Name] = index
	}
	orderOf := func(group string) int {
		if index, isKnown := groupOrder[group]; isKnown {
			return index
		}
		return len(plan.SeatGroups)
	}
	slices.SortStableFunc(occupiedSeats, func(first, second Reservation) int {
		return cmp.Or(cmp.Compare(orderOf(first.Group), orderOf(second.Group)), strings.Compare(first.Group, second.Group),
			cmp.Compare(first.Number, second.Number))
	})
	return occupiedSeats
}

// Occupancy is a seating plan with the seats of an event that are not free: people and blocks of
// both origins (Reservation.BlockOrigin). Store.LoadOccupancy reads it as one consistent snapshot.
type Occupancy struct {
	Plan         locations.SeatingPlan
	Reservations []Reservation // in the order of the plan's groups, then by number
	// LiftedPlanBlockCount is the number of blocks of the plan that the orga lifted for this event
	// and the plan still has – "Alle Plätze freigeben" brings them back.
	LiftedPlanBlockCount int
}

// Counts returns how many seats have a person, are blocked for this event by the orga and are
// blocked by the seating plan.
func (occupancy Occupancy) Counts() (reservedCount, eventBlockedCount, planBlockedCount int) {
	for _, reservation := range occupancy.Reservations {
		switch {
		case !reservation.IsBlock():
			reservedCount++
		case reservation.IsPlanBlock():
			planBlockedCount++
		default:
			eventBlockedCount++
		}
	}
	return reservedCount, eventBlockedCount, planBlockedCount
}
