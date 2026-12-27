// Database access for persons who may no longer take part: after a status change
// in the event or after the event stopped letting orga take part, they leave the
// tournaments in the registration phase – and a tournament that returns to that
// phase (ResetTournament), because started tournaments keep them.

package tournaments

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"respawn/internal/attendance"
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
		if attendance.IsEligibleForTournament(newStatus, event.CanOrgaJoin) {
			return nil
		}
		removedCount, err = removeFromOpenTournaments(ctx, tx, eventID, []int64{userID})
		return err
	})
	return removedCount, err
}

// RemoveIneligibleOrga removes all persons with status Orga from the tournaments
// of the event in the registration phase if the event no longer lets orga take part
// (call after switching off can_orga_join_tournaments). Returns
// the number of removed entries (persons per tournament).
func (s *Store) RemoveIneligibleOrga(ctx context.Context, eventID int64) (int, error) {
	removedCount := 0
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		event, err := getEventInfo(ctx, tx, eventID)
		if err != nil {
			return err
		}
		if event.CanOrgaJoin {
			return nil
		}
		rows, err := tx.Query(ctx, `SELECT user_id FROM event_attendees WHERE event_id = $1 AND status = $2`,
			eventID, attendance.StatusOrga)
		if err != nil {
			return err
		}
		orgaUserIDs, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return err
		}
		removedCount, err = removeFromOpenTournaments(ctx, tx, eventID, orgaUserIDs)
		return err
	})
	return removedCount, err
}

// removeFromOpenTournaments removes the users from all tournaments of the event
// in the registration phase (tournaments locked by ID, so that concurrent calls
// do not wait on each other crosswise). Returns the number of removed entries.
func removeFromOpenTournaments(ctx context.Context, tx pgx.Tx, eventID int64, userIDs []int64) (int, error) {
	if len(userIDs) == 0 {
		return 0, nil
	}
	rows, err := tx.Query(ctx, `SELECT id FROM tournaments WHERE event_id = $1 AND status = $2 ORDER BY id FOR UPDATE`,
		eventID, StatusRegistration)
	if err != nil {
		return 0, err
	}
	openTournamentIDs, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return 0, err
	}
	removedCount := 0
	for _, tournamentID := range openTournamentIDs {
		for _, userID := range userIDs {
			_, err := removeEntry(ctx, tx, tournamentID, userID)
			switch {
			case errors.Is(err, ErrNotEntered):
				// not (or no longer) in the tournament – e.g. already removed with the captain's team
			case err != nil:
				return 0, err
			default:
				removedCount++
			}
		}
	}
	return removedCount, nil
}

// ---------- Eligibility on a reset ----------

// lockEligibility locks what decides who may take part in the tournament – the event and the registrations of
// everybody entered, ascending by account – until the end of the transaction. A change under way is waited for and
// then counts; a later one waits and then finds the tournament in the registration phase again, where
// RemoveIneligibleEntries and RemoveIneligibleOrga take over. Without the locks a person could slip through both.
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
	ineligibleUserIDs, err := listIneligibleEntries(ctx, tx, tournament)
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
func listIneligibleEntries(ctx context.Context, tx pgx.Tx, tournament Tournament) ([]int64, error) {
	event, err := getEventInfo(ctx, tx, tournament.EventID)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `
		SELECT e.user_id, COALESCE(a.status, '')
		FROM tournament_entries e
		JOIN tournament_teams tt ON tt.id = e.team_id
		LEFT JOIN event_attendees a ON a.event_id = e.event_id AND a.user_id = e.user_id
		WHERE e.tournament_id = $1
		ORDER BY (tt.captain_user_id = e.user_id) DESC, e.user_id`, tournament.ID)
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
		if !attendance.IsEligibleForTournament(attendeeStatus, event.CanOrgaJoin) {
			ineligibleUserIDs = append(ineligibleUserIDs, userID)
		}
	}
	return ineligibleUserIDs, rows.Err()
}
