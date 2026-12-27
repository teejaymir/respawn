// Database access for the attendance: the ticked blocks of the team members.

package teamplan

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/attendance"
)

// ListPresence returns the ticked block starts of all team members of an
// event (key = user ID), sorted ascending.
func (s *Store) ListPresence(ctx context.Context, eventID int64) (map[int64][]time.Time, error) {
	rows, err := s.db.Query(ctx, `
		SELECT team_presence.user_id, team_presence.block_start
		FROM team_presence
		JOIN event_attendees ON event_attendees.event_id = team_presence.event_id
		                    AND event_attendees.user_id = team_presence.user_id
		WHERE team_presence.event_id = $1 AND event_attendees.status = $2
		ORDER BY team_presence.user_id, team_presence.block_start`, eventID, attendance.StatusOrga)
	if err != nil {
		return nil, err
	}
	presenceByUser := map[int64][]time.Time{}
	var (
		userID     int64
		blockStart time.Time
	)
	_, err = pgx.ForEachRow(rows, []any{&userID, &blockStart}, func() error {
		presenceByUser[userID] = append(presenceByUser[userID], blockStart)
		return nil
	})
	return presenceByUser, err
}

// presentBlockStarts reads the ticked blocks of a user as a set
// (key in UTC, as IsCovered expects it).
func presentBlockStarts(ctx context.Context, tx pgx.Tx, eventID, userID int64) (map[time.Time]bool, error) {
	blockStarts, err := collectTimes(tx.Query(ctx, `
		SELECT block_start FROM team_presence WHERE event_id = $1 AND user_id = $2`, eventID, userID))
	if err != nil {
		return nil, err
	}
	isPresent := make(map[time.Time]bool, len(blockStarts))
	for _, blockStart := range blockStarts {
		isPresent[blockStart.UTC()] = true
	}
	return isPresent, nil
}

// SetPresence ticks a block (isPresent) or unticks it. Errors:
// ErrPlanNotFound, ErrInvalidBlock (no block start in the window),
// ErrNotTeamMember; when unticking, *ConflictError if own shifts
// touch the block (sign off first, then shorten).
func (s *Store) SetPresence(ctx context.Context, eventID, userID int64, blockStart time.Time, isPresent bool) error {
	return s.setPresenceOfBlocks(ctx, eventID, userID, isPresent, func(plan Plan) ([]Block, error) {
		block, found := plan.BlockStartingAt(blockStart)
		if !found {
			return nil, ErrInvalidBlock
		}
		return []Block{block}, nil
	})
}

// SetPresenceForDay ticks or unticks all blocks of one row of the grid at once
// (day = midnight in the time zone of the display). The blocks come from the
// team planning, never from the client. Errors like SetPresence, with
// ErrInvalidDay if no block starts on the day. Unticking is all or nothing: an
// own shift anywhere in the day leaves every tick as it was.
func (s *Store) SetPresenceForDay(ctx context.Context, eventID, userID int64, day time.Time, isPresent bool) error {
	return s.setPresenceOfBlocks(ctx, eventID, userID, isPresent, func(plan Plan) ([]Block, error) {
		blocks := plan.BlocksOfDay(day)
		if len(blocks) == 0 {
			return nil, ErrInvalidDay
		}
		return blocks, nil
	})
}

// setPresenceOfBlocks ticks or unticks, in one transaction, the blocks that
// selectBlocks picks from the team planning. They must be at least one and
// follow each other without a gap (a single block or a row of the grid).
// Errors: ErrPlanNotFound, the error of selectBlocks, ErrNotTeamMember and,
// when unticking, *ConflictError.
func (s *Store) setPresenceOfBlocks(ctx context.Context, eventID, userID int64, isPresent bool,
	selectBlocks func(Plan) ([]Block, error)) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Check planning (shared lock: the window must not change at the same time) and member.
		plan, err := getPlan(ctx, tx, eventID, "FOR SHARE")
		if err != nil {
			return err
		}
		blocks, err := selectBlocks(plan)
		if err != nil {
			return err
		}
		if err := lockTeamMember(ctx, tx, eventID, userID); err != nil {
			return err
		}
		blockStarts := make([]time.Time, len(blocks))
		for i, block := range blocks {
			blockStarts[i] = block.StartsAt
		}

		// 2. Ticking: ticking twice is harmless.
		if isPresent {
			_, err := tx.Exec(ctx, `
				INSERT INTO team_presence (event_id, user_id, block_start)
				SELECT $1::bigint, $2::bigint, unnest($3::timestamptz[])
				ON CONFLICT DO NOTHING`, eventID, userID, blockStarts)
			return err
		}

		// 3. Unticking only without an own shift in these blocks. Because they have
		// no gap, the span from the first to the last one covers exactly them.
		conflictingShifts, err := loadShifts(ctx, tx, `
			WHERE shifts.id IN (SELECT shift_id FROM shift_assignments WHERE event_id = $1 AND user_id = $2)
			  AND shifts.starts_at < $4 AND shifts.ends_at > $3`,
			eventID, userID, blocks[0].StartsAt, blocks[len(blocks)-1].EndsAt)
		if err != nil {
			return err
		}
		if len(conflictingShifts) > 0 {
			return &ConflictError{Shifts: conflictingShifts}
		}
		_, err = tx.Exec(ctx, `
			DELETE FROM team_presence WHERE event_id = $1 AND user_id = $2 AND block_start = ANY($3)`,
			eventID, userID, blockStarts)
		return err
	})
}
