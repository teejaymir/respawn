// Database access for the team planning: event data (own query, without internal/events), the planning
// itself with its attendance window, and the team members. Attendance is in store_presence.go, shift types
// and shifts in store_shifts.go, signing up in store_assignments.go, the locks in store_locks.go.
//
// Rules that affect several rows (capacity, attendance, overlap, window) are checked in the
// transaction that writes, behind row locks – otherwise two simultaneous requests could
// together break a rule.
//
// Every method that changes a shift type or shift takes the event of the
// address and restricts its SQL to it (shift_types.event_id): a shift or shift
// type of another event counts as not found (ErrShiftNotFound /
// ErrShiftTypeNotFound). So nobody changes foreign objects, even if a caller
// forgets a check of its own.
//
// Lock order everywhere: team planning → shift type → shift → registration.
// Changing or deleting a shift type locks the shift type and then its shifts
// (deleting: lockShiftTypeForDeletion), so signing up and changing a shift lock
// the shift type before the shift as well (lockShift).

package teamplan

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/attendance"
	"respawn/internal/database"
)

// Store encapsulates all SQL queries of the team planning.
type Store struct {
	db *pgxpool.Pool
}

// NewStore creates a store on the shared connection pool.
func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// ---------- Event data ----------

// EventInfo holds the details of an event that the team planning shows (name and
// period) – deliberately its own small type instead of events.Event, because this
// package does not import events (events imports teamplan).
type EventInfo struct {
	ID       int64
	Name     string
	StartsAt time.Time
	EndsAt   time.Time
}

// GetEventInfo reads the event data for the team planning; ErrEventNotFound,
// if the event does not exist (anymore).
func (s *Store) GetEventInfo(ctx context.Context, eventID int64) (EventInfo, error) {
	var event EventInfo
	err := s.db.QueryRow(ctx, `SELECT id, name, starts_at, ends_at FROM events WHERE id = $1`, eventID).
		Scan(&event.ID, &event.Name, &event.StartsAt, &event.EndsAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return EventInfo{}, ErrEventNotFound
	}
	return event, err
}

// ---------- Team planning ----------

// GetPlan returns the team planning of an event; ErrPlanNotFound if none has been created.
func (s *Store) GetPlan(ctx context.Context, eventID int64) (Plan, error) {
	return getPlan(ctx, s.db, eventID, "")
}

// getPlan reads the team planning with an optional row lock (lockClause like
// "FOR SHARE") – within a transaction or directly on the pool.
func getPlan(ctx context.Context, connection database.Querier, eventID int64, lockClause string) (Plan, error) {
	rows, err := connection.Query(ctx, `
		SELECT event_id, presence_starts_at, presence_ends_at, block_hours
		FROM team_plans WHERE event_id = $1 `+lockClause, eventID)
	if err != nil {
		return Plan{}, err
	}
	plan, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Plan])
	if errors.Is(err, pgx.ErrNoRows) {
		return Plan{}, ErrPlanNotFound
	}
	return plan, err
}

// SavePlan creates the team planning of an event or changes window and
// block length (check input beforehand with Validate). Everything in one transaction
// with a locked plan row, so that nobody ticks off anything meanwhile. Of two people who
// create it at the same time, the later one changes what the first one saved. Errors:
//   - block length changed, but attendance already present → ErrBlockSizeLocked
//   - ticked blocks that no longer lie on the grid in the new window, or
//     shifts outside the new window → ErrWindowTooSmall
//   - event does not exist → ErrEventNotFound
func (s *Store) SavePlan(ctx context.Context, eventID int64, input PlanInput) error {
	newPlan := Plan{EventID: eventID, PresenceStartsAt: *input.StartsAt, PresenceEndsAt: *input.EndsAt, BlockHours: *input.BlockHours}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock the existing planning; without planning there is nothing to check.
		oldPlan, err := getPlan(ctx, tx, eventID, "FOR UPDATE")
		if errors.Is(err, ErrPlanNotFound) {
			isCreated, insertErr := insertPlan(ctx, tx, newPlan)
			if insertErr != nil || isCreated {
				return insertErr
			}
			// Somebody else created it in the meantime. If it is gone again, the event was deleted.
			oldPlan, err = getPlan(ctx, tx, eventID, "FOR UPDATE")
			if errors.Is(err, ErrPlanNotFound) {
				return ErrEventNotFound
			}
		}
		if err != nil {
			return err
		}

		// 2. Attendance and shifts must fit the new window.
		if err := checkPlanChange(ctx, tx, oldPlan, newPlan); err != nil {
			return err
		}

		// 3. Save.
		_, err = tx.Exec(ctx, `
			UPDATE team_plans SET presence_starts_at = $2, presence_ends_at = $3, block_hours = $4
			WHERE event_id = $1`, eventID, newPlan.PresenceStartsAt, newPlan.PresenceEndsAt, newPlan.BlockHours)
		return err
	})
}

// insertPlan creates a team planning; isCreated is false if the event got one in the meantime (the statement
// waits for the transaction that is creating it). ErrEventNotFound if the event does not exist (anymore).
func insertPlan(ctx context.Context, tx pgx.Tx, plan Plan) (isCreated bool, err error) {
	result, err := tx.Exec(ctx, `
		INSERT INTO team_plans (event_id, presence_starts_at, presence_ends_at, block_hours)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (event_id) DO NOTHING`, plan.EventID, plan.PresenceStartsAt, plan.PresenceEndsAt, plan.BlockHours)
	if database.IsForeignKeyViolation(err) {
		return false, ErrEventNotFound
	}
	return result.RowsAffected() == 1, err
}

// checkPlanChange checks that ticked blocks and shifts of the event still fit when oldPlan becomes newPlan
// (ErrBlockSizeLocked, ErrWindowTooSmall). The caller holds the plan row.
func checkPlanChange(ctx context.Context, tx pgx.Tx, oldPlan, newPlan Plan) error {
	// 1. Ticked blocks: block length locked, starts must fit the new grid.
	presentBlockStarts, err := collectTimes(tx.Query(ctx, `
		SELECT DISTINCT block_start FROM team_presence WHERE event_id = $1`, newPlan.EventID))
	if err != nil {
		return err
	}
	if len(presentBlockStarts) > 0 && oldPlan.BlockHours != newPlan.BlockHours {
		return ErrBlockSizeLocked
	}
	for _, blockStart := range presentBlockStarts {
		if !newPlan.IsBlockStart(blockStart) {
			return ErrWindowTooSmall
		}
	}

	// 2. Shifts must lie in the new window.
	var hasShiftOutside bool
	err = tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM shifts JOIN shift_types ON shift_types.id = shifts.shift_type_id
			WHERE shift_types.event_id = $1 AND (shifts.starts_at < $2 OR shifts.ends_at > $3))`,
		newPlan.EventID, newPlan.PresenceStartsAt, newPlan.PresenceEndsAt).Scan(&hasShiftOutside)
	if err != nil {
		return err
	}
	if hasShiftOutside {
		return ErrWindowTooSmall
	}
	return nil
}

// collectTimes reads a column of points in time (pass the result of Query directly).
func collectTimes(rows pgx.Rows, err error) ([]time.Time, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[time.Time])
}

// ---------- Team members ----------

// IsTeamMember reports whether the user has the status orga for this event.
func (s *Store) IsTeamMember(ctx context.Context, eventID, userID int64) (bool, error) {
	var isMember bool
	err := s.db.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM event_attendees WHERE event_id = $1 AND user_id = $2 AND status = $3)`,
		eventID, userID, attendance.StatusOrga).Scan(&isMember)
	return isMember, err
}

// ListTeamMembers returns all team members of an event (status orga), sorted by nickname.
func (s *Store) ListTeamMembers(ctx context.Context, eventID int64) ([]Member, error) {
	rows, err := s.db.Query(ctx, `
		SELECT users.id AS user_id, users.nickname
		FROM event_attendees JOIN users ON users.id = event_attendees.user_id
		WHERE event_attendees.event_id = $1 AND event_attendees.status = $2
		ORDER BY lower(users.nickname), users.id`, eventID, attendance.StatusOrga)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Member])
}

// RemoveMemberInTx deletes attendance and shift entries of a person who is not orga (any more), inside the
// transaction of internal/events that sets the status. Withdrawing and removing need no call, the foreign
// key on event_attendees takes the entries away with the registration.
//
// The caller holds the registration. So does everybody who creates attendance or shift entries of the
// person, and whoever deletes a shift type. Two ways delete an entry without holding it: signing off a
// shift (Unassign) and deleting a single shift (DeleteShift). The change of the status never waits for a
// shift and shares at most one row with each of them, so it and one of them never wait for each other.
func RemoveMemberInTx(ctx context.Context, tx pgx.Tx, eventID, userID int64) error {
	if _, err := tx.Exec(ctx, `DELETE FROM team_presence WHERE event_id = $1 AND user_id = $2`, eventID, userID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM shift_assignments WHERE event_id = $1 AND user_id = $2`, eventID, userID)
	return err
}
