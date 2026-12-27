// Tests of the rules for breaks, round times and moving the schedule (schedule_checks.go), without database.

package tournaments

import (
	"maps"
	"testing"
	"time"

	"respawn/internal/messages"
	"respawn/internal/tournaments/competition"
	"respawn/web"
)

// scheduleTestStart is the start of the event in these tests; hoursAfter counts from there.
var scheduleTestStart = time.Date(2030, 8, 11, 12, 0, 0, 0, time.UTC)

// hoursAfter returns the moment this many hours after the start of the event.
func hoursAfter(hours int) time.Time { return scheduleTestStart.Add(time.Duration(hours) * time.Hour) }

// TestCheckNewBreak checks the limit and the overlap; breaks may touch.
func TestCheckNewBreak(t *testing.T) {
	breakOf := func(from, to int) competition.Break {
		return competition.Break{StartsAt: hoursAfter(from), EndsAt: hoursAfter(to)}
	}
	overlapError := web.FieldErrors{"break_starts_at": messages.Text("tournaments.break_overlaps")}
	limitError := web.FieldErrors{"break_name": messages.TextWith("tournaments.break_limit_reached", maxBreakCount)}
	var fullList []competition.Break
	for i := range maxBreakCount {
		fullList = append(fullList, breakOf(2*i, 2*i+1))
	}
	testCases := []struct {
		name     string
		breaks   []competition.Break
		newBreak competition.Break
		want     web.FieldErrors
	}{
		{"first break", nil, breakOf(2, 4), nil},
		{"directly before and after another", []competition.Break{breakOf(1, 2), breakOf(4, 5)}, breakOf(2, 4), nil},
		{"begins inside another", []competition.Break{breakOf(1, 3)}, breakOf(2, 4), overlapError},
		{"ends inside another", []competition.Break{breakOf(3, 5)}, breakOf(2, 4), overlapError},
		{"surrounds another", []competition.Break{breakOf(2, 3)}, breakOf(1, 4), overlapError},
		{"same period", []competition.Break{breakOf(2, 4)}, breakOf(2, 4), overlapError},
		{"one below the limit", fullList[:maxBreakCount-1], breakOf(40, 41), nil},
		{"limit reached, before the overlap", fullList, breakOf(0, 1), limitError},
	}
	for _, testCase := range testCases {
		if got := checkNewBreak(testCase.breaks, testCase.newBreak); !maps.Equal(got, testCase.want) {
			t.Errorf("%s: %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

// TestCheckTimeSlotStarts checks that every round has a start, in order and within the event, and that only the first
// problem per round is reported.
func TestCheckTimeSlotStarts(t *testing.T) {
	event := EventInfo{StartsAt: hoursAfter(0), EndsAt: hoursAfter(10)}
	savedStarts := map[int]time.Time{1: hoursAfter(1), 2: hoursAfter(2), 3: hoursAfter(3)}
	missing, unknown := messages.Text("tournaments.time_slot_starts_at_invalid"), messages.Text("tournaments.schedule_time_slot_not_found")
	outside, reversed := messages.Text("tournaments.schedule_outside_event"), messages.Text("tournaments.schedule_order_reversed")
	testCases := []struct {
		name   string
		starts map[int]time.Time
		want   web.FieldErrors
	}{
		{"unchanged", savedStarts, nil},
		{"first and last moment of the event", map[int]time.Time{1: hoursAfter(0), 2: hoursAfter(5), 3: hoursAfter(10)}, nil},
		{"round missing", map[int]time.Time{1: hoursAfter(1), 2: hoursAfter(2)}, web.FieldErrors{"starts_at_3": missing}},
		{"unknown round", map[int]time.Time{1: hoursAfter(1), 2: hoursAfter(2), 3: hoursAfter(3), 4: hoursAfter(4)}, web.FieldErrors{"starts_at_4": unknown}},
		{"same start twice", map[int]time.Time{1: hoursAfter(1), 2: hoursAfter(1), 3: hoursAfter(3)}, web.FieldErrors{"starts_at_2": reversed}},
		{"before the event and after it", map[int]time.Time{1: hoursAfter(-1), 2: hoursAfter(2), 3: hoursAfter(11)},
			web.FieldErrors{"starts_at_1": outside, "starts_at_3": outside}},
		{"outside and reversed: outside", map[int]time.Time{1: hoursAfter(1), 2: hoursAfter(-1), 3: hoursAfter(3)}, web.FieldErrors{"starts_at_2": outside}},
	}
	for _, testCase := range testCases {
		if got := checkTimeSlotStarts(testCase.starts, savedStarts, event); !maps.Equal(got, testCase.want) {
			t.Errorf("%s: %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

// TestCheckScheduleShift checks which time slots may move: they keep their order and stay within the event.
func TestCheckScheduleShift(t *testing.T) {
	event := EventInfo{StartsAt: hoursAfter(0), EndsAt: hoursAfter(10)}
	timeSlots := TimeSlots{Starts: map[int]time.Time{1: hoursAfter(1), 2: hoursAfter(4), 3: hoursAfter(5)}}
	testCases := []struct {
		name         string
		fromTimeSlot int
		shiftHours   int
		want         error
	}{
		{"all later, last one at the end of the event", 1, 5, nil},
		{"all earlier, first one at the start of the event", 1, -1, nil},
		{"from the second on earlier, still in order", 2, -2, nil},
		{"onto the time slot before", 2, -3, ErrScheduleOrderReversed},
		{"before the previous time slot and the event", 2, -5, ErrScheduleOrderReversed},
		{"first one before the event", 1, -2, ErrStartOutsideEvent},
		{"only the last one after the event", 2, 6, ErrStartOutsideEvent},
		{"time slot 0", 0, 1, ErrTimeSlotNotFound},
		{"unknown time slot", 4, 1, ErrTimeSlotNotFound},
	}
	for _, testCase := range testCases {
		if got := checkScheduleShift(timeSlots, testCase.fromTimeSlot, time.Duration(testCase.shiftHours)*time.Hour, event); got != testCase.want {
			t.Errorf("%s: %v, want %v", testCase.name, got, testCase.want)
		}
	}
}
