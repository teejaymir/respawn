// Seeding list of a tournament in the registration phase (store in store.go): the orga
// ranks the strongest teams before the start (Verwaltung → Turnier, block "Setzliste";
// handlers in admin_seeding.go). The start places them by fixed rules and draws the rest
// (planStart in start_plan.go).
//
// The column tournament_teams.seeding_position is only an ordering key: every change
// here renumbers the list densely (1, 2, 3 …), but removing or leaving teams may leave
// gaps – harmless, because start and preview rank by ORDER BY seeding_position, id and
// skip teams that do not take part (incomplete, disqualified). That is why no deletion
// path of teams has to know about the seeding list.
//
// Every change locks the tournament first (lock order in store.go) and checks: still
// in the registration phase, not highscore (no bracket), the team belongs to the
// tournament. No log entry per change – drag & drop would flood the log; the start
// writes the seeding list actually used into its entry.

package tournaments

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
	"respawn/internal/tournaments/competition"
)

// ---------- Reading ----------

// listSeedingOrder returns the seeded teams of the tournament in the order of the
// seeding list – all of them, including incomplete and disqualified ones (start and
// preview filter them via competition.DrawRanking).
func listSeedingOrder(ctx context.Context, connection database.Querier, tournamentID int64) ([]int64, error) {
	rows, err := connection.Query(ctx, `SELECT id FROM tournament_teams
		WHERE tournament_id = $1 AND seeding_position IS NOT NULL ORDER BY seeding_position, id`, tournamentID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// ---------- Changing ----------

// AddSeededTeam puts the team at the end of the seeding list; an already seeded team
// keeps its place. Errors: ErrTournamentNotFound, ErrAlreadyStarted,
// ErrSeedingNotAvailable, ErrTeamNotFound.
func (s *Store) AddSeededTeam(ctx context.Context, tournamentID, teamID int64) error {
	return s.changeSeeding(ctx, tournamentID, teamID, func(seededTeamIDs []int64) []int64 {
		if slices.Contains(seededTeamIDs, teamID) {
			return seededTeamIDs
		}
		return append(seededTeamIDs, teamID)
	})
}

// RemoveSeededTeam takes the team off the seeding list; the teams behind it move up.
// A team that is not seeded stays unchanged. Errors as AddSeededTeam.
func (s *Store) RemoveSeededTeam(ctx context.Context, tournamentID, teamID int64) error {
	return s.changeSeeding(ctx, tournamentID, teamID, func(seededTeamIDs []int64) []int64 {
		remainingTeamIDs := make([]int64, 0, len(seededTeamIDs))
		for _, seededTeamID := range seededTeamIDs {
			if seededTeamID != teamID {
				remainingTeamIDs = append(remainingTeamIDs, seededTeamID)
			}
		}
		return remainingTeamIDs
	})
}

// MoveSeededTeam moves the team one place up (isUp) or down in the seeding list (the
// buttons ↑/↓). At the edge or for a team that is not seeded nothing changes. Errors as
// AddSeededTeam.
func (s *Store) MoveSeededTeam(ctx context.Context, tournamentID, teamID int64, isUp bool) error {
	return s.changeSeeding(ctx, tournamentID, teamID, func(seededTeamIDs []int64) []int64 {
		return moveSeededTeamID(seededTeamIDs, teamID, isUp)
	})
}

// ReorderSeeding saves the order of the seeding list after drag & drop: requestedTeamIDs
// in the new order. Only seeded teams are taken over – unknown or unseeded IDs are
// ignored, seeded teams missing in the request keep their order behind the named ones
// (mergeSeedingOrder). This way a request built from a page that is no longer current
// can neither seed new teams nor lose seeded ones. Errors: ErrTournamentNotFound,
// ErrAlreadyStarted, ErrSeedingNotAvailable.
func (s *Store) ReorderSeeding(ctx context.Context, tournamentID int64, requestedTeamIDs []int64) error {
	return s.changeSeeding(ctx, tournamentID, 0, func(seededTeamIDs []int64) []int64 {
		return mergeSeedingOrder(seededTeamIDs, requestedTeamIDs)
	})
}

// changeSeeding is the common frame of the changes: lock the tournament, check status,
// mode and – if teamIDToCheck is not 0 – that the team belongs to the tournament, read
// the seeding list, apply change and save the result densely numbered.
func (s *Store) changeSeeding(ctx context.Context, tournamentID, teamIDToCheck int64, change func(seededTeamIDs []int64) []int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock the tournament, check status and mode
		tournament, err := lockTournament(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		if tournament.Status != StatusRegistration {
			return ErrAlreadyStarted
		}
		if tournament.Version.Format == competition.FormatHighscore {
			return ErrSeedingNotAvailable
		}

		// 2. The team must belong to this tournament (the route only names its ID)
		if teamIDToCheck != 0 {
			var isTeamOfTournament bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tournament_teams WHERE id = $1 AND tournament_id = $2)`,
				teamIDToCheck, tournamentID).Scan(&isTeamOfTournament); err != nil {
				return err
			}
			if !isTeamOfTournament {
				return ErrTeamNotFound
			}
		}

		// 3. Change the list and save it
		seededTeamIDs, err := listSeedingOrder(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		return saveSeedingOrder(ctx, tx, tournamentID, change(seededTeamIDs))
	})
}

// saveSeedingOrder stores the seeding list densely numbered from 1: teams that are no
// longer in the list lose their position, the others get their place in the list. The
// condition tournament_id = $1 is the second object check – an ID of another tournament
// never changes anything. The unique constraint is only checked at commit (migration
// 0023), so the renumbering cannot collide with the old positions halfway.
func saveSeedingOrder(ctx context.Context, tx pgx.Tx, tournamentID int64, seededTeamIDs []int64) error {
	if _, err := tx.Exec(ctx, `UPDATE tournament_teams SET seeding_position = NULL
		WHERE tournament_id = $1 AND seeding_position IS NOT NULL AND NOT (id = ANY($2::bigint[]))`,
		tournamentID, seededTeamIDs); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE tournament_teams tt SET seeding_position = requested.position
		FROM unnest($2::bigint[]) WITH ORDINALITY AS requested(team_id, position)
		WHERE tt.tournament_id = $1 AND tt.id = requested.team_id`, tournamentID, seededTeamIDs)
	return err
}

// ---------- Helpers ----------

// mergeSeedingOrder returns the seeding list in the requested order: first the seeded
// teams from requestedTeamIDs in that order (each once; unseeded and unknown IDs are
// ignored), then the seeded teams the request did not name, in their previous order.
func mergeSeedingOrder(seededTeamIDs, requestedTeamIDs []int64) []int64 {
	mergedTeamIDs := make([]int64, 0, len(seededTeamIDs))
	isPlaced := map[int64]bool{}
	for _, teamID := range requestedTeamIDs {
		if slices.Contains(seededTeamIDs, teamID) && !isPlaced[teamID] {
			isPlaced[teamID] = true
			mergedTeamIDs = append(mergedTeamIDs, teamID)
		}
	}
	for _, teamID := range seededTeamIDs {
		if !isPlaced[teamID] {
			mergedTeamIDs = append(mergedTeamIDs, teamID)
		}
	}
	return mergedTeamIDs
}

// moveSeededTeamID returns a copy of the list with teamID swapped with its neighbour
// above (isUp) or below; at the edge or if teamID is not in the list unchanged.
func moveSeededTeamID(seededTeamIDs []int64, teamID int64, isUp bool) []int64 {
	movedTeamIDs := append([]int64(nil), seededTeamIDs...)
	for i, candidateID := range movedTeamIDs {
		if candidateID != teamID {
			continue
		}
		neighbour := i + 1
		if isUp {
			neighbour = i - 1
		}
		if neighbour >= 0 && neighbour < len(movedTeamIDs) {
			movedTeamIDs[i], movedTeamIDs[neighbour] = movedTeamIDs[neighbour], movedTeamIDs[i]
		}
		break
	}
	return movedTeamIDs
}
