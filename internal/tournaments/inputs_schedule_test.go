package tournaments

import (
	"strings"
	"testing"
	"time"
)

// intPointer returns a pointer to a number, for inputs in tests.
func intPointer(number int) *int { return &number }

// TestScheduleSettingsInputValidate checks the ranges of round time (5–600, empty = template)
// and changeover time (0–120).
func TestScheduleSettingsInputValidate(t *testing.T) {
	testCases := []struct {
		name            string
		input           ScheduleSettingsInput
		expectedInvalid []string
	}{
		{"empty round time uses the template", ScheduleSettingsInput{ChangeoverMinutes: intPointer(0)}, nil},
		{"smallest values", ScheduleSettingsInput{IsRoundMinutesEntered: true, RoundMinutes: intPointer(5), ChangeoverMinutes: intPointer(0)}, nil},
		{"largest values", ScheduleSettingsInput{IsRoundMinutesEntered: true, RoundMinutes: intPointer(600), ChangeoverMinutes: intPointer(120)}, nil},
		{"round time too small", ScheduleSettingsInput{IsRoundMinutesEntered: true, RoundMinutes: intPointer(4), ChangeoverMinutes: intPointer(0)}, []string{"round_minutes"}},
		{"round time too large", ScheduleSettingsInput{IsRoundMinutesEntered: true, RoundMinutes: intPointer(601), ChangeoverMinutes: intPointer(0)}, []string{"round_minutes"}},
		{"round time not a number", ScheduleSettingsInput{IsRoundMinutesEntered: true, ChangeoverMinutes: intPointer(0)}, []string{"round_minutes"}},
		{"changeover too large", ScheduleSettingsInput{ChangeoverMinutes: intPointer(121)}, []string{"changeover_minutes"}},
		{"changeover negative", ScheduleSettingsInput{ChangeoverMinutes: intPointer(-1)}, []string{"changeover_minutes"}},
		{"changeover missing", ScheduleSettingsInput{}, []string{"changeover_minutes"}},
	}
	for _, testCase := range testCases {
		fieldErrors := testCase.input.Validate()
		if len(fieldErrors) != len(testCase.expectedInvalid) {
			t.Errorf("%s: errors = %v, want fields %v", testCase.name, fieldErrors, testCase.expectedInvalid)
			continue
		}
		for _, field := range testCase.expectedInvalid {
			if fieldErrors[field] == "" {
				t.Errorf("%s: no error for %s: %v", testCase.name, field, fieldErrors)
			}
		}
	}
}

// TestBreakInputValidate checks the name length, the order and length of the period and the
// event period.
func TestBreakInputValidate(t *testing.T) {
	eventStart := time.Date(2026, 11, 13, 18, 0, 0, 0, time.UTC)
	event := EventInfo{StartsAt: eventStart, EndsAt: eventStart.Add(48 * time.Hour)}
	at := func(hours int) *time.Time {
		moment := eventStart.Add(time.Duration(hours) * time.Hour)
		return &moment
	}
	testCases := []struct {
		name          string
		input         BreakInput
		expectedField string // empty = valid
	}{
		{"valid", BreakInput{Name: "Abendessen", StartsAt: at(2), EndsAt: at(3)}, ""},
		{"without name", BreakInput{StartsAt: at(2), EndsAt: at(3)}, ""},
		{"name with NUL", BreakInput{Name: "Abend\x00essen", StartsAt: at(2), EndsAt: at(3)}, "break_name"},
		{"name too long", BreakInput{Name: strings.Repeat("ä", 61), StartsAt: at(2), EndsAt: at(3)}, "break_name"},
		{"name at the limit", BreakInput{Name: strings.Repeat("ä", 60), StartsAt: at(2), EndsAt: at(3)}, ""},
		{"start missing", BreakInput{EndsAt: at(3)}, "break_starts_at"},
		{"end missing", BreakInput{StartsAt: at(2)}, "break_ends_at"},
		{"end before start", BreakInput{StartsAt: at(3), EndsAt: at(2)}, "break_ends_at"},
		{"end equals start", BreakInput{StartsAt: at(3), EndsAt: at(3)}, "break_ends_at"},
		{"longer than 24 hours", BreakInput{StartsAt: at(1), EndsAt: at(26)}, "break_ends_at"},
		{"exactly 24 hours", BreakInput{StartsAt: at(1), EndsAt: at(25)}, ""},
		{"starts before the event", BreakInput{StartsAt: at(-1), EndsAt: at(1)}, "break_starts_at"},
		{"ends after the event", BreakInput{StartsAt: at(47), EndsAt: at(49)}, "break_ends_at"},
		{"starts after the event", BreakInput{StartsAt: at(49), EndsAt: at(50)}, "break_starts_at"},
	}
	for _, testCase := range testCases {
		fieldErrors := testCase.input.Validate(event)
		if testCase.expectedField == "" {
			if len(fieldErrors) != 0 {
				t.Errorf("%s: unexpected errors %v", testCase.name, fieldErrors)
			}
			continue
		}
		if fieldErrors[testCase.expectedField] == "" {
			t.Errorf("%s: no error for %s: %v", testCase.name, testCase.expectedField, fieldErrors)
		}
	}
}

// TestReadTimeSlotStartsInput checks that the fields starts_at_<n> are read per round,
// unreadable and empty values become field errors, other fields are ignored and the number
// of read fields is limited.
func TestReadTimeSlotStartsInput(t *testing.T) {
	form := map[string][]string{
		"starts_at_1":   {"2026-11-13T18:00"},
		"starts_at_2":   {" 2026-11-13T19:30 "},
		"starts_at_3":   {"not a date"},
		"starts_at_4":   {""},
		"starts_at_0":   {"2026-11-13T20:00"},
		"starts_at_x":   {"2026-11-13T20:00"},
		"starts_at_257": {"2026-11-13T20:00"},
		"other":         {"2026-11-13T20:00"},
	}
	input := ReadTimeSlotStartsInput(form, time.UTC)
	if len(input.Starts) != 2 || input.Starts[1].Hour() != 18 || input.Starts[2].Minute() != 30 {
		t.Errorf("starts = %v, want rounds 1 and 2 read", input.Starts)
	}
	if len(input.FieldErrors) != 2 || input.FieldErrors["starts_at_3"] == "" || input.FieldErrors["starts_at_4"] == "" {
		t.Errorf("field errors = %v, want starts_at_3 and starts_at_4", input.FieldErrors)
	}
	if len(input.Entered) != 4 {
		t.Errorf("entered = %v, want the four fields of rounds 1 to 4", input.Entered)
	}
}
