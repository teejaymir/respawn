// Database access for persons who may no longer take part: after a status change
// in the event or after the event itself changed who may (attendance.Rules), they leave the
// tournaments in the registration phase – and a tournament that returns to that
// phase (ResetTournament), because started tournaments keep them.

package tournaments

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// ---------- Eligibility after a status change ----------

// RemoveIneligibleEntries removes the user from all tournaments of the event in
// the registration phase if they are no longer eligible with newStatus (the
// registration status after the change; empty = withdrawn or removed). As captain,
// their team is dissolved (all refunded). Running tournaments stay unchanged. The
// event handlers call this **after** the status change was saved: checkCanEnter locks the
// registration row and reads its status, so an entry at the same time either waits for the
// change and sees the new status, or came before and is removed here. Returns the number of
// tournaments the user was removed from.
func (s *Store) RemoveIneligibleEntries(ctx context.Context, eventID, userID int64, newStatus string) (int, error) {
	removedCount := 0
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		event, err := getEventInfo(ctx, tx, eventID)
		if err != nil {
			return err
		}
		if event.Rules.CanPlay(newStatus) {
			return nil
		}
		openTournamentIDs, err := lockOpenTournaments(ctx, tx, eventID)
		if err != nil {
			return err
		}
		for _, tournamentID := range openTournamentIDs {
			_, err := removeEntry(ctx, tx, tournamentID, userID)
			if errors.Is(err, ErrNotEntered) {
				continue
			}
			if err != nil {
				return err
			}
			removedCount++
		}
		return nil
	})
	return removedCount, err
}

// RemoveIneligible removes everybody who may no longer take part from the tournaments of the event in the
// registration phase (attendance.Rules) – the orga after the event stopped letting them play, registered people after
// it started to cost an entry fee. A captain dissolves the team. Call it after the event was saved: an entry at the
// same time holds its tournament and is waited for here; a later one reads the saved event. Returns the number of
// removed entries, those of the other members of a dissolved team included.
func (s *Store) RemoveIneligible(ctx context.Context, eventID int64) (int, error) {
	removedCount := 0
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		event, err := getEventInfo(ctx, tx, eventID)
		if err != nil {
			return err
		}
		openTournamentIDs, err := lockOpenTournaments(ctx, tx, eventID)
		if err != nil {
			return err
		}
		for _, tournamentID := range openTournamentIDs {
			ineligibleUserIDs, err := listIneligibleEntries(ctx, tx, event, tournamentID)
			if err != nil {
				return err
			}
			for _, userID := range ineligibleUserIDs {
				change, err := removeEntry(ctx, tx, tournamentID, userID)
				switch {
				case errors.Is(err, ErrNotEntered):
					// already removed with the captain's team, and counted there
				case err != nil:
					return err
				case change.Kind == TeamChangeDissolved:
					removedCount += 1 + len(change.AffectedUserIDs)
				default:
					removedCount++
				}
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return removedCount, nil
}

// lockOpenTournaments locks the tournaments of the event in the registration phase, by ID so that concurrent calls do
// not wait on each other crosswise, and returns their IDs. Read the entries after it, in a statement of their own.
func lockOpenTournaments(ctx context.Context, tx pgx.Tx, eventID int64) ([]int64, error) {
	rows, err := tx.Query(ctx, `SELECT id FROM tournaments WHERE event_id = $1 AND status = $2 ORDER BY id FOR UPDATE`,
		eventID, StatusRegistration)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// ---------- Eligibility on a reset ----------

// lockEligibility locks what decides who may take part in the tournament – the event and the registrations of
// everybody entered, ascending by account – until the end of the transaction. A change under way is waited for and
// then counts; a later one waits and then finds the tournament in the registration phase again, where
// RemoveIneligibleEntries and RemoveIneligible take over. Without the locks a person could slip through both.
// Read the eligibility afterwards, in a statement of its own. Needs the tournament locked.
func lockEligibility(ctx context.Context, tx pgx.Tx, tournament Tournament) error {
	if _, err := tx.Exec(ctx, `SELECT 1 FROM events WHERE id = $1 FOR KEY SHARE`, tournament.EventID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
		SELECT 1 FROM event_attendees
		WHERE event_id = $1 AND user_id IN (SELECT user_id FROM tournament_entries WHERE tournament_id = $2)
		ORDER BY user_id FOR SHARE`, tournament.EventID, tournament.ID)
	return err
}

// removeIneligibleFromTournament removes everybody from the tournament who may no longer take part, each with a log
// entry; a captain dissolves the team. Whoever is no longer registered in the event counts as not eligible. Call it
// after lockEligibility and lockActor, and before the remaining teams change.
func removeIneligibleFromTournament(ctx context.Context, tx pgx.Tx, actor lockedActor, tournament Tournament) error {
	event, err := getEventInfo(ctx, tx, tournament.EventID)
	if err != nil {
		return err
	}
	ineligibleUserIDs, err := listIneligibleEntries(ctx, tx, event, tournament.ID)
	if err != nil {
		return err
	}
	for _, userID := range ineligibleUserIDs {
		err := removeEntryWithLog(ctx, tx, actor, tournament, userID, true)
		// ErrNotEntered: already gone with the team of a captain
		if err != nil && !errors.Is(err, ErrNotEntered) {
			return err
		}
	}
	return nil
}

// listIneligibleEntries returns the accounts entered in the tournament that may no longer take part, captains first, so
// that nobody is removed alone and then again with the team.
func listIneligibleEntries(ctx context.Context, tx pgx.Tx, event EventInfo, tournamentID int64) ([]int64, error) {
	rows, err := tx.Query(ctx, `
		SELECT e.user_id, COALESCE(a.status, '')
		FROM tournament_entries e
		JOIN tournament_teams tt ON tt.id = e.team_id
		LEFT JOIN event_attendees a ON a.event_id = e.event_id AND a.user_id = e.user_id
		WHERE e.tournament_id = $1
		ORDER BY (tt.captain_user_id = e.user_id) DESC, e.user_id`, tournamentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ineligibleUserIDs []int64
	for rows.Next() {
		var userID int64
		var attendeeStatus string
		if err := rows.Scan(&userID, &attendeeStatus); err != nil {
			return nil, err
		}
		if !event.Rules.CanPlay(attendeeStatus) {
			ineligibleUserIDs = append(ineligibleUserIDs, userID)
		}
	}
	return ineligibleUserIDs, rows.Err()
}
