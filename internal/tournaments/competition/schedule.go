// Schedule of a tournament: when the time slots (rounds) start, given the round time,
// the changeover time between two rounds and breaks in which no round may run.
// Pure logic without database and HTTP; the store only reads the saved values.

package competition

import (
	"slices"
	"time"
)

// Break is a period in which no round may run.
type Break struct {
	StartsAt, EndsAt time.Time
}

// Schedule holds everything that decides when the time slots start.
type Schedule struct {
	RoundMinutes      int // duration of one round
	ChangeoverMinutes int // pause between the end of a round and the next start (not after a break)
	Breaks            []Break
}

// TimeSlotStarts returns the starts of the first timeSlotCount time slots.
// Time slot 1 starts exactly at firstStartsAt (fixed, even inside a break); each
// further one at NextTimeSlotStart without a lower bound.
func (schedule Schedule) TimeSlotStarts(firstStartsAt time.Time, timeSlotCount int) []time.Time {
	if timeSlotCount <= 0 {
		return nil
	}
	starts := make([]time.Time, 0, timeSlotCount)
	starts = append(starts, firstStartsAt)
	for len(starts) < timeSlotCount {
		starts = append(starts, schedule.NextTimeSlotStart(starts[len(starts)-1], time.Time{}))
	}
	return starts
}

// NextTimeSlotStart returns the start of the time slot after the one starting at
// previousStartsAt: previous start + round time + changeover time, but not before
// notBefore (a round starting in the past helps nobody). Only then are the breaks
// applied: while the round [start, start + round time) overlaps a break, the start
// moves to the end of that break – without a changeover time after a break. A round
// ending exactly when a break begins does not overlap it.
func (schedule Schedule) NextTimeSlotStart(previousStartsAt, notBefore time.Time) time.Time {
	roundDuration := time.Duration(schedule.RoundMinutes) * time.Minute
	changeoverDuration := time.Duration(schedule.ChangeoverMinutes) * time.Minute

	// 1. Plain step, then the lower bound
	start := previousStartsAt.Add(roundDuration + changeoverDuration)
	if start.Before(notBefore) {
		start = notBefore
	}

	// 2. Move past breaks; sorted copy so the caller's slice stays untouched. Sorting by
	// beginning lets one pass catch breaks that follow each other, the loop catches the rest.
	sortedBreaks := slices.Clone(schedule.Breaks)
	slices.SortFunc(sortedBreaks, func(first, second Break) int { return first.StartsAt.Compare(second.StartsAt) })
	for isMoved := true; isMoved; {
		isMoved = false
		for _, scheduledBreak := range sortedBreaks {
			if start.Before(scheduledBreak.EndsAt) && start.Add(roundDuration).After(scheduledBreak.StartsAt) {
				start = scheduledBreak.EndsAt
				isMoved = true
			}
		}
	}
	return start
}
