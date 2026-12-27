package competition

import (
	"testing"
	"time"
)

// scheduleTestStart is the tournament start used by the schedule tests.
var scheduleTestStart = time.Date(2026, time.November, 21, 14, 0, 0, 0, time.UTC)

// minutesAfterStart returns the tournament start plus the given minutes.
func minutesAfterStart(minutes int) time.Time {
	return scheduleTestStart.Add(time.Duration(minutes) * time.Minute)
}

// assertStarts compares computed time slot starts with the expected minute offsets.
func assertStarts(t *testing.T, got []time.Time, wantMinutes ...int) {
	t.Helper()
	if len(got) != len(wantMinutes) {
		t.Fatalf("got %d starts, want %d", len(got), len(wantMinutes))
	}
	for i, wantMinute := range wantMinutes {
		if !got[i].Equal(minutesAfterStart(wantMinute)) {
			t.Errorf("time slot %d starts at +%v, want +%d min", i+1, got[i].Sub(scheduleTestStart), wantMinute)
		}
	}
}

// TestScheduleWithoutChangeoverAndBreaks checks that the result equals the old
// formula start + (slot-1) x round time.
func TestScheduleWithoutChangeoverAndBreaks(t *testing.T) {
	schedule := Schedule{RoundMinutes: 45}
	starts := schedule.TimeSlotStarts(scheduleTestStart, 5)
	for i, got := range starts {
		want := scheduleTestStart.Add(time.Duration(i*45) * time.Minute)
		if !got.Equal(want) {
			t.Errorf("time slot %d starts %v, want %v", i+1, got, want)
		}
	}
	if got := schedule.TimeSlotStarts(scheduleTestStart, 0); len(got) != 0 {
		t.Errorf("zero slots returned %d starts", len(got))
	}
}

// TestScheduleChangeover checks that the changeover time is added between rounds.
func TestScheduleChangeover(t *testing.T) {
	schedule := Schedule{RoundMinutes: 30, ChangeoverMinutes: 10}
	assertStarts(t, schedule.TimeSlotStarts(scheduleTestStart, 3), 0, 40, 80)
}

// TestScheduleBreakBoundaries checks the overlap rule at the edge of a break.
func TestScheduleBreakBoundaries(t *testing.T) {
	breakAtSixty := []Break{{StartsAt: minutesAfterStart(60), EndsAt: minutesAfterStart(90)}}
	// Round 2 (30..60) ends exactly when the break begins and stays.
	schedule := Schedule{RoundMinutes: 30, Breaks: breakAtSixty}
	assertStarts(t, schedule.TimeSlotStarts(scheduleTestStart, 4), 0, 30, 90, 120)
	// Round 2 (40..80) reaches into the break and moves to its end, without changeover.
	schedule = Schedule{RoundMinutes: 40, Breaks: breakAtSixty}
	assertStarts(t, schedule.TimeSlotStarts(scheduleTestStart, 3), 0, 90, 130)
}

// TestScheduleFirstSlotInBreakStays checks that time slot 1 is fixed even inside a break.
func TestScheduleFirstSlotInBreakStays(t *testing.T) {
	schedule := Schedule{RoundMinutes: 30, Breaks: []Break{{StartsAt: minutesAfterStart(-10), EndsAt: minutesAfterStart(10)}}}
	assertStarts(t, schedule.TimeSlotStarts(scheduleTestStart, 2), 0, 30)
}

// TestScheduleConsecutiveBreaks checks that several breaks in a row all apply.
func TestScheduleConsecutiveBreaks(t *testing.T) {
	schedule := Schedule{RoundMinutes: 30, Breaks: []Break{
		{StartsAt: minutesAfterStart(50), EndsAt: minutesAfterStart(70)},
		{StartsAt: minutesAfterStart(20), EndsAt: minutesAfterStart(40)},
	}}
	// Slot 2 would start at 30 (overlaps 20..40) -> 40, which overlaps 50..70 -> 70; slot 3 follows at 100.
	assertStarts(t, schedule.TimeSlotStarts(scheduleTestStart, 3), 0, 70, 100)
	// Directly adjacent breaks: 30 -> 40 -> 60.
	schedule = Schedule{RoundMinutes: 30, Breaks: []Break{
		{StartsAt: minutesAfterStart(40), EndsAt: minutesAfterStart(60)},
		{StartsAt: minutesAfterStart(20), EndsAt: minutesAfterStart(40)},
	}}
	assertStarts(t, schedule.TimeSlotStarts(scheduleTestStart, 2), 0, 60)
}

// TestScheduleNotBefore checks the lower bound, applied before the breaks.
func TestScheduleNotBefore(t *testing.T) {
	schedule := Schedule{RoundMinutes: 30, Breaks: []Break{{StartsAt: minutesAfterStart(100), EndsAt: minutesAfterStart(130)}}}
	if got := schedule.NextTimeSlotStart(scheduleTestStart, minutesAfterStart(50)); !got.Equal(minutesAfterStart(50)) {
		t.Errorf("notBefore later than the plan: got +%v", got.Sub(scheduleTestStart))
	}
	if got := schedule.NextTimeSlotStart(scheduleTestStart, minutesAfterStart(110)); !got.Equal(minutesAfterStart(130)) {
		t.Errorf("notBefore inside a break: got +%v", got.Sub(scheduleTestStart))
	}
	if got := schedule.NextTimeSlotStart(scheduleTestStart, minutesAfterStart(-5)); !got.Equal(minutesAfterStart(30)) {
		t.Errorf("notBefore earlier than the plan: got +%v", got.Sub(scheduleTestStart))
	}
}

// TestScheduleKeepsBreaksUnsorted checks that the caller's slice is not reordered.
func TestScheduleKeepsBreaksUnsorted(t *testing.T) {
	breaks := []Break{
		{StartsAt: minutesAfterStart(200), EndsAt: minutesAfterStart(210)},
		{StartsAt: minutesAfterStart(20), EndsAt: minutesAfterStart(40)},
	}
	Schedule{RoundMinutes: 30, Breaks: breaks}.TimeSlotStarts(scheduleTestStart, 4)
	if !breaks[0].StartsAt.Equal(minutesAfterStart(200)) || !breaks[1].StartsAt.Equal(minutesAfterStart(20)) {
		t.Error("the input slice of breaks was reordered")
	}
}
