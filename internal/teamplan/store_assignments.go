// Database access for signing up for shifts and signing off.

package teamplan

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Assign signs a user up for a shift – in a transaction with a
// locked shift. Checked in order: team member
// (ErrNotTeamMember), seat free (ErrShiftFull), present in all touched
// blocks (ErrNotPresent), no overlap with an own shift
// (*OverlapError / ErrShiftOverlap) and unless the orga acts (isByOrga): not yet started
// (ErrShiftStarted). If they are already signed up, nothing happens.
// ErrShiftNotFound also for a shift of another event.
func (s *Store) Assign(ctx context.Context, eventID, shiftID, userID int64, isByOrga bool) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock planning, shift type, shift and registration (in this order).
		plan, err := getPlan(ctx, tx, eventID, "FOR SHARE")
		if err != nil {
			return err
		}
		shift, err := lockShift(ctx, tx, eventID, shiftID)
		if err != nil {
			return err
		}
		if err := lockTeamMember(ctx, tx, eventID, userID); err != nil {
			return err
		}

		// 2. Already signed up? Then there is nothing to do (double click).
		var occupancy int
		var isAssigned bool
		err = tx.QueryRow(ctx, `
			SELECT count(*)::int, COALESCE(bool_or(user_id = $2), false)
			FROM shift_assignments WHERE shift_id = $1`, shiftID, userID).Scan(&occupancy, &isAssigned)
		if err != nil {
			return err
		}
		if isAssigned {
			return nil
		}

		// 3. Check the rules.
		if occupancy >= shift.Capacity {
			return ErrShiftFull
		}
		isPresent, err := presentBlockStarts(ctx, tx, eventID, userID)
		if err != nil {
			return err
		}
		if !IsCovered(isPresent, plan.Blocks(), shift.Shift) {
			return ErrNotPresent
		}
		overlappingShift, err := findOverlappingShift(ctx, tx, eventID, userID, shift.Shift)
		if err != nil {
			return err
		}
		if overlappingShift != nil {
			return &OverlapError{Shift: *overlappingShift}
		}
		if !isByOrga && shift.HasStarted {
			return ErrShiftStarted
		}

		// 4. Sign up.
		_, err = tx.Exec(ctx, `
			INSERT INTO shift_assignments (shift_id, event_id, user_id) VALUES ($1, $2, $3)`,
			shiftID, eventID, userID)
		return err
	})
}

// Unassign signs a user off a shift; unless the orga acts (isByOrga) only before
// the start (ErrShiftStarted). ErrShiftNotFound if the shift does not exist
// or belongs to another event; if they were not signed up, nothing happens.
func (s *Store) Unassign(ctx context.Context, eventID, shiftID, userID int64, isByOrga bool) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		shift, err := lockShift(ctx, tx, eventID, shiftID)
		if err != nil {
			return err
		}
		if !isByOrga && shift.HasStarted {
			return ErrShiftStarted
		}
		_, err = tx.Exec(ctx, `DELETE FROM shift_assignments WHERE shift_id = $1 AND user_id = $2`, shiftID, userID)
		return err
	})
}

// findOverlappingShift returns the earliest other shift of the event the person is signed up for that
// overlaps with shift in time; nil if there is none. Shifts that directly adjoin each other do not overlap
// (like Overlaps). The caller holds the registration of the person, so nobody signs them up or moves one of
// their shifts meanwhile. Signing off and deleting a shift do not take that lock: an entry that is just
// disappearing leads to a needless refusal at worst.
func findOverlappingShift(ctx context.Context, tx pgx.Tx, eventID, userID int64, shift Shift) (*Shift, error) {
	overlappingShifts, err := loadShifts(ctx, tx, `
		WHERE shifts.id IN (SELECT shift_id FROM shift_assignments WHERE event_id = $1 AND user_id = $2)
		  AND shifts.id <> $3 AND shifts.starts_at < $5 AND shifts.ends_at > $4`,
		eventID, userID, shift.ID, shift.StartsAt, shift.EndsAt)
	if err != nil || len(overlappingShifts) == 0 {
		return nil, err
	}
	return &overlappingShifts[0], nil
}
