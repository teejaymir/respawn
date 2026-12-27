// Database access for the shift types and their shifts.

package teamplan

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
)

// ---------- Reading shift types and shifts ----------

// shiftRow is a row from loadShifts: shift with data of the shift type
// and the signed-up people as parallel arrays (via array_agg, by nickname).
type shiftRow struct {
	ID              int64     `db:"id"`
	ShiftTypeID     int64     `db:"shift_type_id"`
	TypeName        string    `db:"type_name"`
	StartsAt        time.Time `db:"starts_at"`
	EndsAt          time.Time `db:"ends_at"`
	Capacity        int       `db:"capacity"`
	MemberIDs       []int64   `db:"member_ids"`
	MemberNicknames []string  `db:"member_nicknames"`
}

// loadShifts reads shifts including the signed-up people; whereClause restricts
// them (placeholders from $1 with arguments), sorted by start. Runs on
// pool or transaction.
func loadShifts(ctx context.Context, connection database.Querier, whereClause string, arguments ...any) ([]Shift, error) {
	rows, err := connection.Query(ctx, `
		SELECT shifts.id, shifts.shift_type_id, shift_types.name AS type_name,
		       shifts.starts_at, shifts.ends_at, shifts.capacity,
		       COALESCE(assigned.member_ids, '{}') AS member_ids,
		       COALESCE(assigned.member_nicknames, '{}') AS member_nicknames
		FROM shifts JOIN shift_types ON shift_types.id = shifts.shift_type_id
		-- One aggregate per shift delivers both arrays in the same order
		-- (without rows array_agg gives NULL, hence COALESCE above).
		LEFT JOIN LATERAL (
		    SELECT array_agg(users.id ORDER BY lower(users.nickname), users.id) AS member_ids,
		           array_agg(users.nickname ORDER BY lower(users.nickname), users.id) AS member_nicknames
		    FROM shift_assignments JOIN users ON users.id = shift_assignments.user_id
		    WHERE shift_assignments.shift_id = shifts.id) AS assigned ON true
		`+whereClause+`
		ORDER BY shifts.starts_at, shifts.id`, arguments...)
	if err != nil {
		return nil, err
	}
	shiftRows, err := pgx.CollectRows(rows, pgx.RowToStructByName[shiftRow])
	if err != nil {
		return nil, err
	}
	shifts := make([]Shift, len(shiftRows))
	for i, row := range shiftRows {
		members := make([]Member, len(row.MemberIDs))
		for j, memberID := range row.MemberIDs {
			members[j] = Member{UserID: memberID, Nickname: row.MemberNicknames[j]}
		}
		shifts[i] = Shift{ID: row.ID, ShiftTypeID: row.ShiftTypeID, TypeName: row.TypeName,
			StartsAt: row.StartsAt, EndsAt: row.EndsAt, Capacity: row.Capacity, Members: members}
	}
	return shifts, nil
}

// ListShiftTypes returns the shift types of an event by name, each with
// its shifts (by start) and their signed-up people.
//
// Both queries run in one read-only REPEATABLE READ transaction, so they see
// the same snapshot: otherwise a shift type created between them would deliver
// shifts without their shift type. Shifts of an unknown shift type are skipped
// all the same – they must never land under another shift type.
func (s *Store) ListShiftTypes(ctx context.Context, eventID int64) ([]ShiftType, error) {
	var shiftTypes []ShiftType
	err := pgx.BeginTxFunc(ctx, s.db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		// 1. Shift types
		rows, err := tx.Query(ctx, `
			SELECT id, event_id, name, duration_minutes, capacity FROM shift_types
			WHERE event_id = $1 ORDER BY lower(name), id`, eventID)
		if err != nil {
			return err
		}
		shiftTypes, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (ShiftType, error) {
			var shiftType ShiftType
			err := row.Scan(&shiftType.ID, &shiftType.EventID, &shiftType.Name, &shiftType.DurationMinutes, &shiftType.Capacity)
			return shiftType, err
		})
		if err != nil {
			return err
		}

		// 2. All shifts of the event in one query, then assign them to the shift types.
		shifts, err := loadShifts(ctx, tx, `WHERE shift_types.event_id = $1`, eventID)
		if err != nil {
			return err
		}
		typeIndex := make(map[int64]int, len(shiftTypes))
		for i, shiftType := range shiftTypes {
			typeIndex[shiftType.ID] = i
		}
		for _, shift := range shifts {
			index, isKnownType := typeIndex[shift.ShiftTypeID]
			if !isKnownType {
				continue
			}
			shiftTypes[index].Shifts = append(shiftTypes[index].Shifts, shift)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return shiftTypes, nil
}

// CountShifts returns the number of shifts of an event (for the card in the
// admin, which does not need the shifts themselves).
func (s *Store) CountShifts(ctx context.Context, eventID int64) (int, error) {
	var shiftCount int
	err := s.db.QueryRow(ctx, `
		SELECT count(*)::int FROM shifts JOIN shift_types ON shift_types.id = shifts.shift_type_id
		WHERE shift_types.event_id = $1`, eventID).Scan(&shiftCount)
	return shiftCount, err
}

// ListShiftsOfUser returns the shifts in which a user is signed up for this
// event, by start – for "Meine Schichten".
func (s *Store) ListShiftsOfUser(ctx context.Context, eventID, userID int64) ([]Shift, error) {
	return loadShifts(ctx, s.db, `
		WHERE shifts.id IN (SELECT shift_id FROM shift_assignments WHERE event_id = $1 AND user_id = $2)`,
		eventID, userID)
}

// ShiftTypeIDOfShift returns the shift type of a shift of the event;
// ErrShiftNotFound if the shift does not exist or belongs to another event.
// The handlers need it to show the tab of its shift type again after a change
// to the shift.
func (s *Store) ShiftTypeIDOfShift(ctx context.Context, eventID, shiftID int64) (int64, error) {
	var shiftTypeID int64
	err := s.db.QueryRow(ctx, `
		SELECT shifts.shift_type_id FROM shifts JOIN shift_types ON shift_types.id = shifts.shift_type_id
		WHERE shifts.id = $1 AND shift_types.event_id = $2`, shiftID, eventID).Scan(&shiftTypeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrShiftNotFound
	}
	return shiftTypeID, err
}

// ---------- Writing shift types and shifts ----------

// mapUniqueViolation translates duplicate names of a shift type (index
// shift_types_name_key) into ErrNameTaken; other errors stay.
func mapUniqueViolation(err error) error {
	if database.IsUniqueViolation(err, "shift_types_name_key") {
		return ErrNameTaken
	}
	return err
}

// checkShiftLimits checks that the event stays within maxShiftTypesPerEvent
// and maxShiftsPerEvent after adding newShiftTypeCount shift types and
// newShiftCount shifts (ErrTooManyShiftTypes / ErrTooManyShifts). Call it only
// with the plan locked exclusively (planLockForShiftCreation), otherwise two
// simultaneous requests could both still see room.
func checkShiftLimits(ctx context.Context, tx pgx.Tx, eventID int64, newShiftTypeCount, newShiftCount int) error {
	var shiftTypeCount, shiftCount int
	err := tx.QueryRow(ctx, `
		SELECT (SELECT count(*)::int FROM shift_types WHERE event_id = $1),
		       (SELECT count(*)::int FROM shifts JOIN shift_types ON shift_types.id = shifts.shift_type_id
		        WHERE shift_types.event_id = $1)`, eventID).Scan(&shiftTypeCount, &shiftCount)
	if err != nil {
		return err
	}
	if shiftTypeCount+newShiftTypeCount > maxShiftTypesPerEvent {
		return ErrTooManyShiftTypes
	}
	if shiftCount+newShiftCount > maxShiftsPerEvent {
		return ErrTooManyShifts
	}
	return nil
}

// CreateShiftType creates a shift type with the shifts from shiftTimes
// (created with ConsecutiveShiftTimes; check input beforehand with Validate) and
// returns its ID. The number of people applies to these shifts and remains as
// suggestion at the shift type. Errors: ErrPlanNotFound, ErrShiftOutsideWindow, ErrNameTaken,
// ErrTooManyShiftTypes, ErrTooManyShifts.
func (s *Store) CreateShiftType(ctx context.Context, eventID int64, input ShiftTypeInput, shiftTimes [][2]time.Time) (int64, error) {
	var typeID int64
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. All shifts must lie in the window (plan locked, see
		// planLockForShiftCreation), and the event must stay within its limits.
		plan, err := getPlan(ctx, tx, eventID, planLockForShiftCreation)
		if err != nil {
			return err
		}
		for _, times := range shiftTimes {
			if !plan.isWithinWindow(times[0], times[1]) {
				return ErrShiftOutsideWindow
			}
		}
		if err := checkShiftLimits(ctx, tx, eventID, 1, len(shiftTimes)); err != nil {
			return err
		}

		// 2. Save shift type and shifts.
		err = tx.QueryRow(ctx, `
			INSERT INTO shift_types (event_id, name, duration_minutes, capacity) VALUES ($1, $2, $3, $4)
			RETURNING id`, eventID, input.Name, input.DurationMinutes(), *input.Capacity).Scan(&typeID)
		if err != nil {
			return mapUniqueViolation(err)
		}
		for _, times := range shiftTimes {
			if _, err := tx.Exec(ctx, `
				INSERT INTO shifts (shift_type_id, starts_at, ends_at, capacity) VALUES ($1, $2, $3, $4)`,
				typeID, times[0], times[1], *input.Capacity); err != nil {
				return err
			}
		}
		return nil
	})
	return typeID, err
}

// UpdateShiftType changes name and suggested number of people of a
// shift type. With applyToShifts, in the same transaction all of its
// shifts also get this number of people – if one of them would then be below its filling,
// nothing is changed (*CapacityError, errors.Is ErrCapacityTooSmall).
// Also ErrShiftTypeNotFound (also for a shift type of another event), ErrNameTaken.
func (s *Store) UpdateShiftType(ctx context.Context, eventID, typeID int64, name string, capacity int, applyToShifts bool) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// Lock the shift type: Assign locks it in shared mode, so that in the meantime
		// nobody can fill an additional shift. FOR NO KEY UPDATE instead of FOR UPDATE,
		// because the ID stays – adding shifts (foreign key) is not blocked by it.
		var lockedID int64
		err := tx.QueryRow(ctx, `
			SELECT id FROM shift_types WHERE id = $1 AND event_id = $2 FOR NO KEY UPDATE`, typeID, eventID).Scan(&lockedID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrShiftTypeNotFound
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE shift_types SET name = $2, capacity = $3 WHERE id = $1`, typeID, name, capacity); err != nil {
			return mapUniqueViolation(err)
		}
		if !applyToShifts {
			return nil
		}

		// Apply to all shifts: check all first, then set them
		// at once – so nothing is changed on an error (rollback).
		shifts, err := loadShifts(ctx, tx, `WHERE shifts.shift_type_id = $1`, typeID)
		if err != nil {
			return err
		}
		for _, shift := range shifts {
			if len(shift.Members) > capacity {
				return &CapacityError{Shift: shift, Occupancy: len(shift.Members)}
			}
		}
		_, err = tx.Exec(ctx, `UPDATE shifts SET capacity = $2 WHERE shift_type_id = $1`, typeID, capacity)
		return err
	})
}

// DeleteShiftType deletes a shift type including shifts and entries
// (ON DELETE CASCADE); ErrShiftTypeNotFound (also for a shift type of another event).
func (s *Store) DeleteShiftType(ctx context.Context, eventID, typeID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockShiftTypeForDeletion(ctx, tx, eventID, typeID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM shift_types WHERE id = $1`, typeID)
		return err
	})
}

// AddShifts adds the shifts from shiftTimes to a shift type (created
// with ConsecutiveShiftTimes), each with capacity people – all in one transaction: if one of them lies
// outside the attendance window (ErrShiftOutsideWindow), none is
// created. Also ErrShiftTypeNotFound (also for a shift type of another event), ErrPlanNotFound,
// ErrTooManyShifts.
func (s *Store) AddShifts(ctx context.Context, eventID, typeID int64, shiftTimes [][2]time.Time, capacity int) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Load the window (plan locked, see planLockForShiftCreation) and check the shift type.
		plan, err := getPlan(ctx, tx, eventID, planLockForShiftCreation)
		if err != nil {
			return err
		}
		var isKnownShiftType bool
		err = tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM shift_types WHERE id = $1 AND event_id = $2)`, typeID, eventID).Scan(&isKnownShiftType)
		if err != nil {
			return err
		}
		if !isKnownShiftType {
			return ErrShiftTypeNotFound
		}

		// 2. Check all first, then save – so only a part is never created.
		for _, times := range shiftTimes {
			if !plan.isWithinWindow(times[0], times[1]) {
				return ErrShiftOutsideWindow
			}
		}
		if err := checkShiftLimits(ctx, tx, eventID, 0, len(shiftTimes)); err != nil {
			return err
		}
		for _, times := range shiftTimes {
			if _, err := tx.Exec(ctx, `
				INSERT INTO shifts (shift_type_id, starts_at, ends_at, capacity) VALUES ($1, $2, $3, $4)`,
				typeID, times[0], times[1], capacity); err != nil {
				return err
			}
		}
		return nil
	})
}

// UpdateShift moves a shift to a new start and sets its
// number of people; its own length (end − start) remains – shifts of one type
// may have different lengths. The number of people must not be below the
// filling (*CapacityError, errors.Is ErrCapacityTooSmall). If
// members are signed up, all of them must cover the new period
// (ErrShiftNotCovered) and, if the start changes, be in no other shift then
// (*OverlapError with Nickname, errors.Is ErrShiftOverlap). An overlap that already
// exists does not keep the orga from changing the number of people. Also
// ErrShiftNotFound (also for a shift of another event), ErrPlanNotFound, ErrShiftOutsideWindow.
func (s *Store) UpdateShift(ctx context.Context, eventID, shiftID int64, startsAt time.Time, capacity int) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock planning, shift type, shift and the registrations of everybody signed up (in this
		// order), then read who that is. Nobody signs up, unticks a block or leaves the team after that.
		plan, err := getPlan(ctx, tx, eventID, "FOR SHARE")
		if err != nil {
			return err
		}
		shift, err := lockShift(ctx, tx, eventID, shiftID)
		if err != nil {
			return err
		}
		if err := lockMembersOfShifts(ctx, tx, eventID, []int64{shiftID}); err != nil {
			return err
		}
		members, err := listMembersOfShift(ctx, tx, shiftID)
		if err != nil {
			return err
		}

		// 2. Number of people not below the filling?
		if capacity < len(members) {
			return &CapacityError{Shift: shift.Shift, Occupancy: len(members)}
		}

		// 3. New period within the window? Length from the shift itself, not from
		// the shift type (its length is only the suggestion when adding).
		movedShift := Shift{ID: shiftID, StartsAt: startsAt, EndsAt: startsAt.Add(shift.EndsAt.Sub(shift.StartsAt))}
		if !plan.isWithinWindow(movedShift.StartsAt, movedShift.EndsAt) {
			return ErrShiftOutsideWindow
		}

		// 4. Everybody signed up must be present and free then.
		isMoved := !startsAt.Equal(shift.StartsAt)
		if err := checkMembersCanMove(ctx, tx, plan, members, movedShift, isMoved); err != nil {
			return err
		}

		// 5. Save.
		_, err = tx.Exec(ctx, `UPDATE shifts SET starts_at = $2, ends_at = $3, capacity = $4 WHERE id = $1`,
			shiftID, movedShift.StartsAt, movedShift.EndsAt, capacity)
		return err
	})
}

// listMembersOfShift returns the people signed up for a shift, ascending by ID.
func listMembersOfShift(ctx context.Context, tx pgx.Tx, shiftID int64) ([]Member, error) {
	rows, err := tx.Query(ctx, `
		SELECT users.id AS user_id, users.nickname
		FROM shift_assignments JOIN users ON users.id = shift_assignments.user_id
		WHERE shift_assignments.shift_id = $1
		ORDER BY users.id`, shiftID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Member])
}

// checkMembersCanMove checks for the people signed up for a shift that they are present in its new period
// (ErrShiftNotCovered) and, if its start changes (isMoved), in no other shift then (*OverlapError for the
// first person by ID). The caller holds their registrations.
func checkMembersCanMove(ctx context.Context, tx pgx.Tx, plan Plan, members []Member, movedShift Shift, isMoved bool) error {
	blocks := plan.Blocks()
	for _, member := range members {
		isPresent, err := presentBlockStarts(ctx, tx, plan.EventID, member.UserID)
		if err != nil {
			return err
		}
		if !IsCovered(isPresent, blocks, movedShift) {
			return ErrShiftNotCovered
		}
		if !isMoved {
			continue
		}
		overlappingShift, err := findOverlappingShift(ctx, tx, plan.EventID, member.UserID, movedShift)
		if err != nil {
			return err
		}
		if overlappingShift != nil {
			return &OverlapError{Shift: *overlappingShift, Nickname: member.Nickname}
		}
	}
	return nil
}

// DeleteShift deletes a single shift including entries; ErrShiftNotFound
// (also for a shift of another event).
func (s *Store) DeleteShift(ctx context.Context, eventID, shiftID int64) error {
	result, err := s.db.Exec(ctx, `
		DELETE FROM shifts
		WHERE id = $1 AND shift_type_id IN (SELECT id FROM shift_types WHERE event_id = $2)`, shiftID, eventID)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return ErrShiftNotFound
	}
	return nil
}
