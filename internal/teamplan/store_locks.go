// Row locks of the team planning. The order is the same everywhere: team planning → shift type →
// shift → registration (see store.go).

package teamplan

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"respawn/internal/attendance"
)

// planLockForShiftCreation is the lock on the plan row when creating shift
// types or shifts: FOR NO KEY UPDATE lets only one such request count at a time
// (checkShiftLimits) and, like FOR SHARE, keeps the window from changing
// meanwhile. It does not block the foreign keys of other tables on team_plans.
const planLockForShiftCreation = "FOR NO KEY UPDATE"

// lockedShift is the data of a shift that lockShift has locked.
type lockedShift struct {
	Shift
	HasStarted bool // start does not lie in the future (according to the database clock)
}

// lockShift locks the shift type of a shift in shared mode (FOR SHARE) and
// then the shift itself (FOR UPDATE, so that its number of people also stays
// the same meanwhile); ErrShiftNotFound, also for a shift of another event. The lock on the shift prevents two
// simultaneous sign-ups from both still seeing a free seat.
//
// Two separate queries on purpose: one query with "FOR UPDATE OF shifts FOR
// SHARE OF shift_types" locks the shift first. UpdateShiftType and
// DeleteShiftType lock the shift type first and then its shifts – the
// opposite order would let PostgreSQL abort one of them with a deadlock.
func lockShift(ctx context.Context, tx pgx.Tx, eventID, shiftID int64) (lockedShift, error) {
	// 1. Shift type (the subquery only finds it, it locks nothing).
	var shift lockedShift
	err := tx.QueryRow(ctx, `
		SELECT id, name FROM shift_types
		WHERE id = (SELECT shift_type_id FROM shifts WHERE id = $1) AND event_id = $2
		FOR SHARE`, shiftID, eventID).Scan(&shift.ShiftTypeID, &shift.TypeName)
	if errors.Is(err, pgx.ErrNoRows) {
		return lockedShift{}, ErrShiftNotFound
	}
	if err != nil {
		return lockedShift{}, err
	}

	// 2. The shift itself; it may have been deleted in the meantime. Its shift
	// type never changes, the condition only keeps both queries consistent.
	err = tx.QueryRow(ctx, `
		SELECT id, starts_at, ends_at, capacity, starts_at <= now()
		FROM shifts WHERE id = $1 AND shift_type_id = $2
		FOR UPDATE`, shiftID, shift.ShiftTypeID).Scan(
		&shift.ID, &shift.StartsAt, &shift.EndsAt, &shift.Capacity, &shift.HasStarted)
	if errors.Is(err, pgx.ErrNoRows) {
		return lockedShift{}, ErrShiftNotFound
	}
	return shift, err
}

// lockTeamMember locks the registration of the user (FOR UPDATE) and reports
// ErrNotTeamMember if they are not orga. The lock keeps simultaneous
// changes to attendance and shifts of the same member apart.
func lockTeamMember(ctx context.Context, tx pgx.Tx, eventID, userID int64) error {
	var status string
	err := tx.QueryRow(ctx, `
		SELECT status FROM event_attendees WHERE event_id = $1 AND user_id = $2 FOR UPDATE`,
		eventID, userID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && status != attendance.StatusOrga) {
		return ErrNotTeamMember
	}
	return err
}

// lockMembersOfShifts locks the registrations (ascending by user ID) of all people signed up for
// one of the shifts. The caller holds the shifts, so nobody signs up for them in the meantime. Whoever
// needs to know who is signed up reads it afterwards in a statement of its own (listMembersOfShift):
// this one may have waited for somebody who was leaving the team, and still sees their entry.
func lockMembersOfShifts(ctx context.Context, tx pgx.Tx, eventID int64, shiftIDs []int64) error {
	_, err := tx.Exec(ctx, `
		SELECT 1 FROM event_attendees
		WHERE event_id = $1 AND user_id IN (SELECT user_id FROM shift_assignments WHERE shift_id = ANY($2))
		ORDER BY user_id FOR UPDATE`, eventID, shiftIDs)
	return err
}

// lockShiftTypeForDeletion locks the team planning, the shift type, its shifts (ascending by ID)
// and the registrations of the people signed up for them; ErrShiftTypeNotFound if the event has no
// such shift type. The cascade then removes entries nobody else is changing: leaving the team
// removes the entries of one person across shifts, in another order than the cascade.
func lockShiftTypeForDeletion(ctx context.Context, tx pgx.Tx, eventID, typeID int64) error {
	if _, err := tx.Exec(ctx, `SELECT 1 FROM team_plans WHERE event_id = $1 FOR SHARE`, eventID); err != nil {
		return err
	}
	var lockedID int64
	err := tx.QueryRow(ctx, `SELECT id FROM shift_types WHERE id = $1 AND event_id = $2 FOR UPDATE`, typeID, eventID).Scan(&lockedID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrShiftTypeNotFound
	}
	if err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT id FROM shifts WHERE shift_type_id = $1 ORDER BY id FOR UPDATE`, typeID)
	if err != nil {
		return err
	}
	shiftIDs, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	return lockMembersOfShifts(ctx, tx, eventID, shiftIDs)
}

// LockForEventDeletionInTx locks the team planning of an event with its shift types and shifts
// (each ascending by ID) before events.Store.Delete locks the event: attendance and shifts hold
// these rows while they wait for a registration, which the deletion removes.
func LockForEventDeletionInTx(ctx context.Context, tx pgx.Tx, eventID int64) error {
	for _, query := range []string{
		`SELECT 1 FROM team_plans WHERE event_id = $1 FOR UPDATE`,
		`SELECT 1 FROM shift_types WHERE event_id = $1 ORDER BY id FOR UPDATE`,
		`SELECT 1 FROM shifts WHERE shift_type_id IN (SELECT id FROM shift_types WHERE event_id = $1) ORDER BY id FOR UPDATE`,
	} {
		if _, err := tx.Exec(ctx, query, eventID); err != nil {
			return err
		}
	}
	return nil
}
