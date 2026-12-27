// Database access for the schedule of a tournament: the breaks in which no round runs
// (Store in store.go) and the settings of the schedule (round time, changeover time).
// Each writing function locks the tournament, checks the status and logs in the same
// transaction, like store_control.go.

package tournaments

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
	"respawn/internal/tournaments/competition"
	"respawn/web"
)

// ListBreaks returns the breaks of the tournament, earliest first.
func (s *Store) ListBreaks(ctx context.Context, tournamentID int64) ([]competition.Break, error) {
	return listBreaks(ctx, s.db, tournamentID)
}

// listBreaks is ListBreaks for the pool and for a transaction, so that starting a
// tournament reads the breaks in the same transaction that saves the time slots.
func listBreaks(ctx context.Context, connection database.Querier, tournamentID int64) ([]competition.Break, error) {
	rows, err := connection.Query(ctx, `SELECT starts_at, ends_at FROM tournament_breaks
		WHERE tournament_id = $1 ORDER BY starts_at, id`, tournamentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var breaks []competition.Break
	for rows.Next() {
		var tournamentBreak competition.Break
		if err := rows.Scan(&tournamentBreak.StartsAt, &tournamentBreak.EndsAt); err != nil {
			return nil, err
		}
		breaks = append(breaks, tournamentBreak)
	}
	return breaks, rows.Err()
}

// ---------- Errors ----------

// Errors of the schedule editor. They live here and not in errors.go; admin_schedule.go
// translates them into messages.
var (
	// ErrBreakNotFound: the break does not exist or belongs to another tournament.
	ErrBreakNotFound = fmt.Errorf("tournament break: %w", database.ErrNotFound)
	// ErrScheduleNotAvailable: highscore tournaments have no rounds, so no schedule.
	ErrScheduleNotAvailable = errors.New("no schedule in this format")
)

// ---------- Break rows ----------

// ScheduledBreak is a saved break with the name the orga gave it (competition.Break
// only carries the period, which is all the schedule calculation needs).
type ScheduledBreak struct {
	ID               int64
	Name             string
	StartsAt, EndsAt time.Time
}

// ListScheduledBreaks returns the breaks of the tournament with ID and name, earliest first
// (the card "Zeitplan" shows and removes them).
func (s *Store) ListScheduledBreaks(ctx context.Context, tournamentID int64) ([]ScheduledBreak, error) {
	rows, err := s.db.Query(ctx, `SELECT id, name, starts_at, ends_at FROM tournament_breaks
		WHERE tournament_id = $1 ORDER BY starts_at, id`, tournamentID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ScheduledBreak, error) {
		var scheduledBreak ScheduledBreak
		err := row.Scan(&scheduledBreak.ID, &scheduledBreak.Name, &scheduledBreak.StartsAt, &scheduledBreak.EndsAt)
		return scheduledBreak, err
	})
}

// ---------- Writing ----------

// lockScheduleEditableTournament locks the tournament and checks that its schedule may be
// changed. This is the ONE place that decides which statuses allow editing: the
// registration phase and the drawn state (before the start). From the start on only
// "Zeitplan verschieben" works.
// Errors: ErrTournamentNotFound, ErrTournamentCancelled, ErrScheduleNotAvailable
// (highscore), ErrAlreadyStarted (running or finished).
func lockScheduleEditableTournament(ctx context.Context, tx pgx.Tx, tournamentID int64) (Tournament, error) {
	tournament, err := lockTournament(ctx, tx, tournamentID)
	if err != nil {
		return Tournament{}, err
	}
	switch {
	case tournament.IsCancelled():
		return Tournament{}, ErrTournamentCancelled
	case tournament.Version.Format == competition.FormatHighscore:
		return Tournament{}, ErrScheduleNotAvailable
	case !tournament.IsInRegistration() && !tournament.IsDrawn():
		return Tournament{}, ErrAlreadyStarted
	}
	return tournament, nil
}

// recomputeTimeSlots recalculates the start of EVERY time slot of a drawn tournament from
// its schedule (start time, round time, changeover time, breaks), replacing start times
// the orga set one by one. Does nothing in the registration phase (no time slots exist
// yet). It reads the tournament and the breaks again inside the transaction, so it sees
// the values the caller has just saved – the tournament the caller holds is the state
// before saving. Time slot 1 keeps tournaments.starts_at, the others follow it.
func recomputeTimeSlots(ctx context.Context, tx pgx.Tx, tournamentID int64) error {
	// 1. Current values (after the caller saved) and the existing time slots
	tournament, err := lockTournament(ctx, tx, tournamentID)
	if err != nil {
		return err
	}
	if !tournament.IsDrawn() {
		return nil
	}
	breaks, err := listBreaks(ctx, tx, tournamentID)
	if err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT time_slot FROM tournament_time_slots WHERE tournament_id = $1 ORDER BY time_slot`, tournamentID)
	if err != nil {
		return err
	}
	timeSlots, err := pgx.CollectRows(rows, pgx.RowTo[int])
	if err != nil {
		return err
	}

	// 2. Calculate from the first time slot on and save (the numbers are consecutive from 1,
	// the schedule yields one start per number)
	if len(timeSlots) == 0 {
		return nil
	}
	timeSlotStarts := tournament.Schedule(breaks).TimeSlotStarts(tournament.StartsAt, timeSlots[len(timeSlots)-1])
	for _, timeSlot := range timeSlots {
		if _, err := tx.Exec(ctx, `UPDATE tournament_time_slots SET starts_at = $3 WHERE tournament_id = $1 AND time_slot = $2`,
			tournamentID, timeSlot, timeSlotStarts[timeSlot-1]); err != nil {
			return err
		}
	}
	return nil
}

// SaveScheduleSettings saves round time (override of the template version, nil = use the
// version's) and changeover time of the tournament and logs it. Invalid values come back
// as web.FieldErrors (round_minutes, changeover_minutes); see
// lockScheduleEditableTournament for the status errors.
func (s *Store) SaveScheduleSettings(ctx context.Context, tournamentID int64, input ScheduleSettingsInput, actorUserID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock and check status, then the input
		tournament, err := lockScheduleEditableTournament(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
			return web.FieldErrors(fieldErrors)
		}

		// 2. Lock whoever acts, save
		actor, err := lockActor(ctx, tx, actorUserID)
		if err != nil {
			return err
		}
		roundMinutes := tournament.Version.RoundMinutes
		if input.IsRoundMinutesEntered {
			roundMinutes = *input.RoundMinutes
		}
		if _, err := tx.Exec(ctx, `UPDATE tournaments SET round_minutes = $2, changeover_minutes = $3 WHERE id = $1`,
			tournamentID, input.RoundMinutesOverride(), *input.ChangeoverMinutes); err != nil {
			return err
		}

		// 3. A drawn tournament has time slots already: recompute all of them
		if err := recomputeTimeSlots(ctx, tx, tournamentID); err != nil {
			return err
		}

		// 4. Log
		return insertLogEntry(ctx, tx, actor, logEntryInput{TournamentID: tournamentID, Action: logActionScheduleSettingsChanged, Details: LogDetails{
			RoundMinutes: roundMinutes, ChangeoverMinutes: *input.ChangeoverMinutes}})
	})
}

// AddBreak adds a break to the schedule and logs it. Field errors (web.FieldErrors): the
// input itself (see BreakInput.Validate), a break that overlaps another one of the
// tournament (break_starts_at) and the limit of maxBreakCount breaks (break_name).
// Count and overlap are checked in the same transaction as the insert, under the lock of
// the tournament, so two parallel requests cannot exceed the limit or overlap.
func (s *Store) AddBreak(ctx context.Context, tournamentID int64, input BreakInput, actorUserID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock, check status and input (with the event period)
		tournament, err := lockScheduleEditableTournament(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		event, err := getEventInfo(ctx, tx, tournament.EventID)
		if err != nil {
			return err
		}
		if fieldErrors := input.Validate(event); len(fieldErrors) > 0 {
			return web.FieldErrors(fieldErrors)
		}

		// 2. Limit and overlap
		breaks, err := listBreaks(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		if fieldErrors := checkNewBreak(breaks, competition.Break{StartsAt: *input.StartsAt, EndsAt: *input.EndsAt}); len(fieldErrors) > 0 {
			return fieldErrors
		}

		// 3. Lock whoever acts, save, recompute the time slots of a drawn tournament and log
		actor, err := lockActor(ctx, tx, actorUserID)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO tournament_breaks (tournament_id, name, starts_at, ends_at)
			VALUES ($1, $2, $3, $4)`, tournamentID, input.Name, *input.StartsAt, *input.EndsAt); err != nil {
			return err
		}
		if err := recomputeTimeSlots(ctx, tx, tournamentID); err != nil {
			return err
		}
		return insertLogEntry(ctx, tx, actor, logEntryInput{TournamentID: tournamentID, Action: logActionBreakAdded, Details: LogDetails{
			BreakName: input.Name, BreakMinutes: int(input.EndsAt.Sub(*input.StartsAt) / time.Minute)}})
	})
}

// RemoveBreak deletes a break of the tournament and logs it. A break of another
// tournament counts as not found (ErrBreakNotFound).
func (s *Store) RemoveBreak(ctx context.Context, tournamentID, breakID, actorUserID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock and check status
		if _, err := lockScheduleEditableTournament(ctx, tx, tournamentID); err != nil {
			return err
		}
		actor, err := lockActor(ctx, tx, actorUserID)
		if err != nil {
			return err
		}

		// 2. Delete (the tournament condition is the ownership check)
		var name string
		var startsAt, endsAt time.Time
		err = tx.QueryRow(ctx, `DELETE FROM tournament_breaks WHERE id = $1 AND tournament_id = $2
			RETURNING name, starts_at, ends_at`, breakID, tournamentID).Scan(&name, &startsAt, &endsAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBreakNotFound
		}
		if err != nil {
			return err
		}

		// 3. Recompute the time slots of a drawn tournament and log
		if err := recomputeTimeSlots(ctx, tx, tournamentID); err != nil {
			return err
		}
		return insertLogEntry(ctx, tx, actor, logEntryInput{TournamentID: tournamentID, Action: logActionBreakRemoved, Details: LogDetails{BreakName: name, BreakMinutes: int(endsAt.Sub(startsAt) / time.Minute)}})
	})
}

// SaveTimeSlotStarts sets the start of every round of a DRAWN tournament one by one
// (starts maps the time slot number to its start; the form of the card "Zeitplan" sends
// one per round) and logs it unless nothing changes. Every existing time slot needs a
// start, they must rise strictly from round to round and lie within the event; time
// slot 1 also sets tournaments.starts_at. All problems come back as web.FieldErrors with
// the field starts_at_<timeSlot>. Status errors: the tournament must be drawn –
// ErrNotStarted in the registration phase (no time slots yet), ErrAlreadyStarted once it
// runs (use "Zeitplan verschieben" then), ErrTournamentCancelled, ErrScheduleNotAvailable
// (highscore).
func (s *Store) SaveTimeSlotStarts(ctx context.Context, tournamentID int64, starts map[int]time.Time, actorUserID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock and check status
		tournament, err := lockScheduleEditableTournament(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		if tournament.IsInRegistration() {
			return ErrNotStarted
		}

		// 2. Saved starts, then check the new ones against them and the event
		savedTimeSlots, err := loadTimeSlots(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		savedStarts := savedTimeSlots.Starts
		event, err := getEventInfo(ctx, tx, tournament.EventID)
		if err != nil {
			return err
		}
		fieldErrors := checkTimeSlotStarts(starts, savedStarts, event)
		if len(fieldErrors) > 0 {
			return fieldErrors
		}

		// 3. Save what changed; nothing changed = no write, no log entry and no wait for the account
		changedStarts := map[int]time.Time{}
		for timeSlot, startsAt := range starts {
			if !startsAt.Equal(savedStarts[timeSlot]) {
				changedStarts[timeSlot] = startsAt
			}
		}
		if len(changedStarts) == 0 {
			return nil
		}
		actor, err := lockActor(ctx, tx, actorUserID)
		if err != nil {
			return err
		}
		for timeSlot, startsAt := range changedStarts {
			if _, err := tx.Exec(ctx, `UPDATE tournament_time_slots SET starts_at = $3 WHERE tournament_id = $1 AND time_slot = $2`,
				tournamentID, timeSlot, startsAt); err != nil {
				return err
			}
			if timeSlot == 1 {
				if _, err := tx.Exec(ctx, `UPDATE tournaments SET starts_at = $2 WHERE id = $1`, tournamentID, startsAt); err != nil {
					return err
				}
			}
		}

		// 4. Log
		return insertLogEntry(ctx, tx, actor, logEntryInput{TournamentID: tournamentID, Action: logActionTimeSlotsSet})
	})
}
