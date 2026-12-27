// Database access for the seating plans of a location, including what running events hold of them.

package locations

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
)

// seatingPlanListColumns are the columns of a seating plan without cells – for
// lists, so that the whole grid is not loaded each time.
const seatingPlanListColumns = `id, location_id, name, width, height, seat_count, created_at, updated_at,
	(SELECT count(*) FROM events WHERE seating_plan_id = seating_plans.id)::int AS event_count`

// seatingPlanColumns are all columns of a seating plan, which pgx reads into SeatingPlan by name.
const seatingPlanColumns = seatingPlanListColumns + `, cells, seat_groups`

// ---------- Reading ----------

// ListSeatingPlans returns the seating plans of a location alphabetically, without
// fields (Cells stays empty), with the number of events that use them.
func (s *Store) ListSeatingPlans(ctx context.Context, locationID int64) ([]SeatingPlan, error) {
	rows, err := s.db.Query(ctx, `
		SELECT `+seatingPlanListColumns+` FROM seating_plans
		WHERE location_id = $1
		ORDER BY lower(name), id`, locationID)
	if err != nil {
		return nil, err
	}
	// Lax, because cells is deliberately missing
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[SeatingPlan])
}

// ListSeatingPlanOptions returns the seating plans of a location alphabetically,
// only ID and name – for the choice in the event form.
func (s *Store) ListSeatingPlanOptions(ctx context.Context, locationID int64) ([]SeatingPlan, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, name FROM seating_plans WHERE location_id = $1 ORDER BY lower(name), id`, locationID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[SeatingPlan])
}

// GetSeatingPlan returns a seating plan including its fields. The location is part of the
// query, so that a plan is only reachable under its own location;
// otherwise (or if it does not exist) ErrSeatingPlanNotFound.
func (s *Store) GetSeatingPlan(ctx context.Context, locationID, planID int64) (SeatingPlan, error) {
	rows, err := s.db.Query(ctx, `
		SELECT `+seatingPlanColumns+` FROM seating_plans
		WHERE id = $2 AND location_id = $1`, locationID, planID)
	if err != nil {
		return SeatingPlan{}, err
	}
	plan, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[SeatingPlan])
	if errors.Is(err, pgx.ErrNoRows) {
		return SeatingPlan{}, ErrSeatingPlanNotFound
	}
	return plan, err
}

// ---------- Creating and saving ----------

// CreateSeatingPlan creates an empty seating plan (floor only). ErrNameTaken,
// if the location already has a plan with this name; ErrNotFound, if
// the location does not exist (anymore).
func (s *Store) CreateSeatingPlan(ctx context.Context, locationID int64, input SeatingPlanInput) (SeatingPlan, error) {
	rows, err := s.db.Query(ctx, `
		INSERT INTO seating_plans (location_id, name, width, height) VALUES ($1, $2, $3, $4)
		RETURNING `+seatingPlanColumns, locationID, input.Name, input.Width, input.Height)
	if err != nil {
		return SeatingPlan{}, err
	}
	plan, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[SeatingPlan])
	if database.IsForeignKeyViolation(err) {
		return SeatingPlan{}, ErrNotFound
	}
	if err != nil {
		return SeatingPlan{}, mapUniqueViolation(err)
	}
	return plan, nil
}

// SavedSeatingPlan is what saving a seating plan returns: the new version and the seats the plan
// blocks now although a person already holds them.
type SavedSeatingPlan struct {
	UpdatedAt time.Time
	// HeldBlockedSeats are the seats this save newly blocked that a person holds in a running or
	// upcoming event (labels like A-07, in the order of group and number). They keep their person:
	// the block applies to free seats and takes effect once the seat is freed.
	HeldBlockedSeats []string
}

// UpdateSeatingPlan saves name, size, fields and seat groups of a
// seating plan (check beforehand with ParseSeatGroups and ParseCells) and recounts the
// seats. loadedUpdatedAt is updated_at of the plan as the editor loaded it: the
// editor always sends the whole plan, so a save on top of a newer version would
// silently throw away the changes of the other person – then nothing is saved
// and ErrSeatingPlanChanged comes back. Result on success: the new updated_at,
// which the editor sends with its next save, and the held seats the save newly blocked (see
// SavedSeatingPlan). Also ErrSeatingPlanNotFound or ErrNameTaken.
//
// A seat that a running or upcoming event has reserved or blocked (event_seats, internal/seats)
// must stay in the plan with its group and number – otherwise *ReservedSeatsRemovedError and
// nothing is saved. Past events do not hold the plan: their reservations only document what was.
// The plan row is locked before they are read; a reservation that is being saved holds the same row with
// FOR SHARE (seats.Store), so either it is committed before the check reads the reservations
// or it waits and then checks its seat against the new cells.
//
// A block of the plan that the orga lifted for an event (event_lifted_plan_blocks, internal/seats)
// only stays lifted while the plan blocks the seat without interruption: taking the block away in
// the editor deletes the row, so blocking the seat again applies to every event. Whether a seat was
// blocked before comes from the locked row, not from what the editor loaded.
//
// The events with this plan are locked before the plan, in ascending order: freeing all seats,
// changing the plan of an event and deleting an event hold the event with FOR UPDATE and delete the
// same rows of event_lifted_plan_blocks. Without this lock both sides could delete two of them in
// opposite order; the query planner chooses it. What remains: while this transaction waits for the plan,
// another event can switch to it and get two lifted blocks; if its seats are all freed at that very
// moment, PostgreSQL may end one of the two. Nothing is lost then, and locking the rows in order on
// both sides is not worth it.
func (s *Store) UpdateSeatingPlan(ctx context.Context, locationID, planID int64, loadedUpdatedAt time.Time,
	content SeatingPlanContent) (SavedSeatingPlan, error) {
	// nil would be written as SQL NULL – the columns require a (empty) list
	if content.Cells == nil {
		content.Cells = []Cell{}
	}
	if content.SeatGroups == nil {
		content.SeatGroups = []SeatGroup{}
	}
	var saved SavedSeatingPlan
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock the events with this plan (see above)
		if _, err := tx.Exec(ctx, `SELECT 1 FROM events WHERE seating_plan_id = $1 ORDER BY id FOR KEY SHARE`, planID); err != nil {
			return err
		}

		// 2. Lock the plan and compare the version the editor loaded
		var (
			currentUpdatedAt time.Time
			previousCells    []Cell
		)
		err := tx.QueryRow(ctx, `
			SELECT updated_at, cells FROM seating_plans WHERE id = $2 AND location_id = $1 FOR NO KEY UPDATE`,
			locationID, planID).Scan(&currentUpdatedAt, &previousCells)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrSeatingPlanNotFound
		}
		if err != nil {
			return err
		}
		if !currentUpdatedAt.Equal(loadedUpdatedAt) {
			return ErrSeatingPlanChanged
		}

		// 3. Seats that running and upcoming events use must survive the save
		if err := checkReservedSeatsKept(ctx, tx, planID, content.Cells); err != nil {
			return err
		}

		// 4. Seats this save blocks although a person holds them (they keep them; the editor is told)
		saved.HeldBlockedSeats, err = findHeldBlockedSeats(ctx, tx, planID, previousCells, content.Cells)
		if err != nil {
			return err
		}

		// 5. Save
		err = tx.QueryRow(ctx, `
			UPDATE seating_plans SET name = $3, width = $4, height = $5, cells = $6, seat_count = $7,
				seat_groups = $8, updated_at = now()
			WHERE id = $2 AND location_id = $1
			RETURNING updated_at`, locationID, planID, content.Name, content.Width, content.Height, content.Cells,
			countSeats(content.Cells), content.SeatGroups).
			Scan(&saved.UpdatedAt)
		if err != nil {
			return err
		}

		// 6. Lifted blocks of seats the plan did not block before or does not block anymore
		return deleteOutdatedLiftedBlocks(ctx, tx, planID, previousCells, content.Cells)
	})
	if err != nil {
		return SavedSeatingPlan{}, mapUniqueViolation(err)
	}
	return saved, nil
}

// deleteOutdatedLiftedBlocks deletes the lifted blocks of all events with the plan, except on the seats that
// previousCells and newCells both block. A row on any other seat would lift a block that the editor sets
// later. Directly via SQL on event_lifted_plan_blocks, like checkReservedSeatsKept.
func deleteOutdatedLiftedBlocks(ctx context.Context, tx pgx.Tx, planID int64, previousCells, newCells []Cell) error {
	// 1. The seats that stay blocked, as two lists of the same length; empty lists delete every row
	wasBlocked := findBlockedSeats(previousCells)
	keptGroups, keptNumbers := []string{}, []int{}
	for label, seat := range findBlockedSeats(newCells) {
		if _, staysBlocked := wasBlocked[label]; staysBlocked {
			keptGroups, keptNumbers = append(keptGroups, seat.Group), append(keptNumbers, seat.Number)
		}
	}

	// 2. Delete the others
	_, err := tx.Exec(ctx, `
		DELETE FROM event_lifted_plan_blocks
		WHERE seating_plan_id = $1 AND NOT EXISTS (
			SELECT 1 FROM unnest($2::text[], $3::int[]) AS kept (seat_group, seat_number)
			WHERE kept.seat_group = event_lifted_plan_blocks.seat_group AND kept.seat_number = event_lifted_plan_blocks.seat_number)`,
		planID, keptGroups, keptNumbers)
	return err
}

// findBlockedSeats returns the seats that the cells block by their label. A seat without a group has none
// and cannot be reserved, so it is left out.
func findBlockedSeats(cells []Cell) map[string]Cell {
	blockedSeats := map[string]Cell{}
	for _, cell := range cells {
		if cell.IsReservableSeat() && cell.Blocked {
			blockedSeats[SeatLabel(cell.Group, cell.Number)] = cell
		}
	}
	return blockedSeats
}

// findHeldBlockedSeats returns the labels of the seats that newCells block but previousCells did not,
// and that a person holds in a running or upcoming event of the plan (a reservation in event_seats
// with a user). The block does not take the seat away – the person keeps it –, so the editor reports
// them after saving. Seats without a group cannot be held. Directly via SQL on event_seats and
// events, like checkReservedSeatsKept.
func findHeldBlockedSeats(ctx context.Context, tx pgx.Tx, planID int64, previousCells, newCells []Cell) ([]string, error) {
	// 1. The seats this save newly blocks
	newlyBlocked := findBlockedSeats(newCells)
	for label := range findBlockedSeats(previousCells) {
		delete(newlyBlocked, label)
	}
	if len(newlyBlocked) == 0 {
		return nil, nil
	}

	// 2. Which of them a person holds
	rows, err := tx.Query(ctx, `
		SELECT DISTINCT event_seats.seat_group, event_seats.seat_number
		FROM event_seats
		JOIN events ON events.id = event_seats.event_id
		WHERE event_seats.seating_plan_id = $1 AND event_seats.user_id IS NOT NULL AND events.ends_at > now()`, planID)
	if err != nil {
		return nil, err
	}
	var (
		seatGroup  string
		seatNumber int
		heldSeats  []Cell
	)
	_, err = pgx.ForEachRow(rows, []any{&seatGroup, &seatNumber}, func() error {
		if _, isNewlyBlocked := newlyBlocked[SeatLabel(seatGroup, seatNumber)]; isNewlyBlocked {
			heldSeats = append(heldSeats, Cell{Group: seatGroup, Number: seatNumber})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	// 3. Sorted by group name, then number (the editor shows them as one list)
	slices.SortFunc(heldSeats, func(first, second Cell) int {
		if first.Group != second.Group {
			return strings.Compare(first.Group, second.Group)
		}
		return first.Number - second.Number
	})
	heldLabels := make([]string, len(heldSeats))
	for i, seat := range heldSeats {
		heldLabels[i] = SeatLabel(seat.Group, seat.Number)
	}
	return heldLabels, nil
}

// checkReservedSeatsKept returns *ReservedSeatsRemovedError for the first event (earliest start)
// that has not ended and reserved or blocked a seat of the plan that cells no longer contain with
// the same group and number. Directly via SQL on event_seats and events, without the packages
// seats and events (both import locations – otherwise an import cycle).
func checkReservedSeatsKept(ctx context.Context, tx pgx.Tx, planID int64, cells []Cell) error {
	rows, err := tx.Query(ctx, `
		SELECT events.id, events.name, event_seats.seat_group, event_seats.seat_number
		FROM event_seats
		JOIN events ON events.id = event_seats.event_id
		WHERE event_seats.seating_plan_id = $1 AND events.ends_at > now()
		ORDER BY events.starts_at, events.id, event_seats.seat_group, event_seats.seat_number`, planID)
	if err != nil {
		return err
	}
	var (
		eventID, firstEventID int64
		eventName, seatGroup  string
		seatNumber            int
		removedSeats          *ReservedSeatsRemovedError
	)
	_, err = pgx.ForEachRow(rows, []any{&eventID, &eventName, &seatGroup, &seatNumber}, func() error {
		if HasSeat(cells, seatGroup, seatNumber) {
			return nil
		}
		switch {
		case removedSeats == nil:
			removedSeats, firstEventID = &ReservedSeatsRemovedError{EventName: eventName}, eventID
		case eventID != firstEventID:
			return nil // only the first event is named; fixing it shows the next one
		}
		removedSeats.SeatLabels = append(removedSeats.SeatLabels, SeatLabel(seatGroup, seatNumber))
		return nil
	})
	if err != nil {
		return err
	}
	if removedSeats != nil {
		return removedSeats
	}
	return nil
}

// ---------- Deleting ----------

// DeleteSeatingPlan deletes a seating plan. If an event uses it, the foreign key
// (RESTRICT) prevents the deletion – then ErrInUse.
func (s *Store) DeleteSeatingPlan(ctx context.Context, locationID, planID int64) error {
	result, err := s.db.Exec(ctx, `DELETE FROM seating_plans WHERE id = $2 AND location_id = $1`, locationID, planID)
	if database.IsForeignKeyViolation(err) {
		return ErrInUse
	}
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return ErrSeatingPlanNotFound
	}
	return nil
}
