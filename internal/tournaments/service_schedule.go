// The use cases of the schedule: starts of the time slots, breaks, round times and moving the schedule.

package tournaments

import (
	"context"
	"time"

	"respawn/internal/tournaments/competition"
)

// ListTimeSlotStarts returns the start of each time slot; empty before the draw.
func (s *Service) ListTimeSlotStarts(ctx context.Context, tournamentID int64) (map[int]time.Time, error) {
	return s.store.ListTimeSlotStarts(ctx, tournamentID)
}

// GetTimeSlots returns the starts of the time slots together with what their names need, all from the same state.
func (s *Service) GetTimeSlots(ctx context.Context, tournamentID int64) (TimeSlots, error) {
	return s.store.GetTimeSlots(ctx, tournamentID)
}

// ListBreaks returns the breaks of the tournament for the calculation of the schedule, earliest first.
func (s *Service) ListBreaks(ctx context.Context, tournamentID int64) ([]competition.Break, error) {
	return s.store.ListBreaks(ctx, tournamentID)
}

// ListScheduledBreaks returns the breaks of the tournament with ID and name, earliest first.
func (s *Service) ListScheduledBreaks(ctx context.Context, tournamentID int64) ([]ScheduledBreak, error) {
	return s.store.ListScheduledBreaks(ctx, tournamentID)
}

// SaveScheduleSettings saves round and changeover time; for the errors see Store.SaveScheduleSettings.
func (s *Service) SaveScheduleSettings(ctx context.Context, tournamentID int64, input ScheduleSettingsInput, actorUserID int64) error {
	return s.store.SaveScheduleSettings(ctx, tournamentID, input, actorUserID)
}

// AddBreak adds a break to the schedule; for the errors see Store.AddBreak.
func (s *Service) AddBreak(ctx context.Context, tournamentID int64, input BreakInput, actorUserID int64) error {
	return s.store.AddBreak(ctx, tournamentID, input, actorUserID)
}

// RemoveBreak deletes a break; ErrBreakNotFound also for a break of another tournament.
func (s *Service) RemoveBreak(ctx context.Context, tournamentID, breakID, actorUserID int64) error {
	return s.store.RemoveBreak(ctx, tournamentID, breakID, actorUserID)
}

// SaveTimeSlotStarts sets the start of every round of a drawn tournament; for the errors see Store.SaveTimeSlotStarts.
func (s *Service) SaveTimeSlotStarts(ctx context.Context, tournamentID int64, starts map[int]time.Time, actorUserID int64) error {
	return s.store.SaveTimeSlotStarts(ctx, tournamentID, starts, actorUserID)
}

// ShiftSchedule moves all time slots from fromTimeSlot on; for the errors see Store.ShiftSchedule.
func (s *Service) ShiftSchedule(ctx context.Context, tournamentID int64, fromTimeSlot, shiftMinutes int, actorUserID int64) error {
	return s.store.ShiftSchedule(ctx, tournamentID, fromTimeSlot, shiftMinutes, actorUserID)
}
