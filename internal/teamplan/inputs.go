// Inputs of the team planning forms with their checks: the attendance window, a series of shifts and a shift type.

package teamplan

import (
	"math"
	"slices"
	"time"
	"unicode/utf8"

	"respawn/internal/messages"
	"respawn/internal/textcheck"
	"respawn/web"
)

// PlanInput holds the form values of the attendance window (nil = missing or invalid).
type PlanInput struct {
	StartsAt   *time.Time
	EndsAt     *time.Time
	BlockHours *int
}

// Validate returns error messages per form field (presence_starts_at,
// presence_ends_at, block_hours); empty means valid.
func (input PlanInput) Validate() map[string]string {
	fieldErrors := map[string]string{}
	if input.StartsAt == nil {
		fieldErrors["presence_starts_at"] = messages.Text("common.start_required")
	}
	switch {
	case input.EndsAt == nil:
		fieldErrors["presence_ends_at"] = messages.Text("common.end_required")
	case input.StartsAt == nil:
	case !input.EndsAt.After(*input.StartsAt):
		fieldErrors["presence_ends_at"] = messages.Text("teamplan.end_before_start")
	case input.EndsAt.Sub(*input.StartsAt) > maxPresenceWindow:
		fieldErrors["presence_ends_at"] = messages.Text("teamplan.window_too_long")
	}
	if input.BlockHours == nil || !slices.Contains(allowedBlockHours, *input.BlockHours) {
		fieldErrors["block_hours"] = messages.Text("teamplan.block_hours_invalid")
	}
	return fieldErrors
}

// AllowedBlockHours returns the selectable block lengths in hours (for the
// choice field) – a copy, so that nobody changes the allowed values.
func AllowedBlockHours() []int {
	return slices.Clone(allowedBlockHours)
}

// ShiftBatchInput holds the form values of a series of shifts: from StartsAt,
// Count shifts of length DurationHours with Capacity people each follow
// directly one after another. "Schichten hinzufügen" in the tab of a shift type
// sends exactly these fields; ShiftTypeInput embeds them for creating.
type ShiftBatchInput struct {
	StartsAt      *time.Time
	DurationHours *float64
	Capacity      *int
	Count         *int
}

// DurationMinutes returns the length rounded to 15 minutes, in minutes
// (0 = missing, -1 = absurdly large or negative).
func (input ShiftBatchInput) DurationMinutes() int {
	durationHours := input.DurationHours
	if durationHours == nil || math.IsNaN(*durationHours) || math.IsInf(*durationHours, 0) {
		return 0
	}
	roundedMinutes := math.Round(*durationHours*60/shiftMinutesStep) * shiftMinutesStep
	// Checked as float, before converting to int: huge inputs would overflow.
	if roundedMinutes > maxShiftMinutes || roundedMinutes < 0 {
		return -1
	}
	return int(roundedMinutes)
}

// Duration returns the rounded length as a duration.
func (input ShiftBatchInput) Duration() time.Duration {
	return time.Duration(input.DurationMinutes()) * time.Minute
}

// Validate returns error messages per form field (starts_at, duration_hours,
// capacity, count); empty means valid.
func (input ShiftBatchInput) Validate() map[string]string {
	fieldErrors := map[string]string{}
	if input.StartsAt == nil {
		fieldErrors["starts_at"] = messages.Text("teamplan.shift_start_required")
	}
	if durationMinutes := input.DurationMinutes(); durationMinutes < minShiftMinutes || durationMinutes > maxShiftMinutes {
		fieldErrors["duration_hours"] = messages.TextWith("teamplan.duration_invalid", web.CurrentSeparators())
	}
	if !IsValidCapacity(input.Capacity) {
		fieldErrors["capacity"] = capacityErrorMessage
	}
	if input.Count == nil || *input.Count < minShiftCount || *input.Count > maxShiftCount {
		fieldErrors["count"] = messages.TextWith("teamplan.count_invalid", map[string]any{"Min": minShiftCount, "Max": maxShiftCount})
	}
	return fieldErrors
}

// ShiftTypeInput holds the form values of a shift type: its name and the
// first series of shifts (only needed for creating – when changing, only name
// and Capacity count, see ValidateNameAndCapacity). Duration and number of
// people of the series are saved as suggestions of the shift type.
type ShiftTypeInput struct {
	Name string
	ShiftBatchInput
}

// Validate returns error messages per form field (name, capacity, starts_at,
// duration_hours, count) for creating; empty means valid.
func (input ShiftTypeInput) Validate() map[string]string {
	fieldErrors := input.ShiftBatchInput.Validate()
	input.validateName(fieldErrors)
	return fieldErrors
}

// ValidateNameAndCapacity checks only name and number of people – for changing
// a shift type, where length and period no longer change.
func (input ShiftTypeInput) ValidateNameAndCapacity() map[string]string {
	fieldErrors := map[string]string{}
	input.validateName(fieldErrors)
	if !IsValidCapacity(input.Capacity) {
		fieldErrors["capacity"] = capacityErrorMessage
	}
	return fieldErrors
}

// validateName adds an error for a missing or too long name, or one with characters that
// PostgreSQL refuses or that break the line, to fieldErrors.
func (input ShiftTypeInput) validateName(fieldErrors map[string]string) {
	switch nameLength := utf8.RuneCountInString(input.Name); {
	case nameLength == 0:
		fieldErrors["name"] = messages.Text("teamplan.name_required")
	case nameLength > maxShiftTypeNameLength:
		fieldErrors["name"] = messages.TextWith("teamplan.name_too_long", maxShiftTypeNameLength)
	case !textcheck.IsLine(input.Name):
		fieldErrors["name"] = messages.Text("common.invalid_characters")
	}
}

// capacityErrorMessage is the message for a missing or invalid
// number of people – the same for shift type, series of shifts and single shift.
var capacityErrorMessage = messages.TextWith("teamplan.capacity_invalid", map[string]any{"Min": minShiftCapacity, "Max": maxShiftCapacity})

// IsValidCapacity reports whether capacity is given and lies in the allowed range.
func IsValidCapacity(capacity *int) bool {
	return capacity != nil && *capacity >= minShiftCapacity && *capacity <= maxShiftCapacity
}

// CapacityErrorMessage returns the message for an invalid number of people
// (for handlers that check the number individually).
func CapacityErrorMessage() string {
	return capacityErrorMessage
}
