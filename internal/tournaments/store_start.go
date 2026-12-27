// Start of a tournament: create the plan with the generators from competition and
// save the matches (Store in store.go).

package tournaments

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/tournaments/competition"
)

// ---------- Draw and start ----------

// Draw draws a tournament: incomplete teams are deleted (tokens refunded), disqualified
// ones stay out (without deleting), the matches with references to the follow-up matches
// and the starts of the time slots (tournament_time_slots) are created, status "drawn".
// The bracket exists then, but nobody except the orga sees it: the public pages treat a
// drawn tournament like one with closed registration, nothing may be played and no
// notification goes out until Start. The orga may still swap pairings, shift the
// schedule or take the draw back (ResetTournament). The plan comes from planStart
// (start_plan.go), the same function the preview of the seeding list uses: seeded teams
// (seeding_position) first, the rest drawn with shuffle (see drawInTx for the modes).
//
// The seeding list stays on the teams. Highscore has no pairings: ErrDrawNotAvailable.
// Errors: ErrTournamentNotFound, ErrDrawNotAvailable, ErrAlreadyStarted (anything but
// the registration phase), ErrNotEnoughTeams, ErrNotEnoughTeamsForDoubleElimination,
// ErrNotEnoughTeamsForGroups, ErrNotEnoughTeamsForSwiss, ErrNotEnoughTeamsForPlayoff
// (then everything stays unchanged, including the incomplete teams). actorUserID goes
// into the log, which also records the seeding list actually used.
func (s *Store) Draw(ctx context.Context, tournamentID int64, shuffle func([]int64), actorUserID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock the tournament, check the status and the mode, lock whoever acts
		tournament, err := lockTournament(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		if tournament.Status != StatusRegistration {
			return ErrAlreadyStarted
		}
		if tournament.Version.Format == competition.FormatHighscore {
			return ErrDrawNotAvailable
		}
		actor, err := lockActor(ctx, tx, actorUserID)
		if err != nil {
			return err
		}

		// 2. Draw, mark as drawn and log
		result, err := drawInTx(ctx, tx, tournament, shuffle)
		if err != nil {
			return err
		}
		if err := saveDrawnStatus(ctx, tx, tournamentID, StatusDrawn, result); err != nil {
			return err
		}
		return insertDrawLogEntry(ctx, tx, actor, tournament, logActionDrawn, result)
	})
}

// Start starts a tournament, status "running":
//   - from the drawn phase only the status changes (the bracket exists already; nothing is
//     drawn again, so the seeding list is not logged again);
//   - from the registration phase it draws first (drawInTx, all in one transaction) –
//     the way it always worked, and the only way for highscore, which has no draw:
//     there only submissions_end_at = start + submission duration and a time slot 1
//     with the start (for the display) are created.
//
// The seeding list stays on the teams (a reset starts with it again). The orga starts the
// knockout stage of group mode later (StartPlayoff), draws further Swiss rounds one by
// one (DrawNextSwissRound).
//
// Errors: ErrTournamentNotFound, ErrAlreadyStarted (running, finished or cancelled),
// and the errors of Draw (then everything stays unchanged). actorUserID goes into the log.
func (s *Store) Start(ctx context.Context, tournamentID int64, shuffle func([]int64), actorUserID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock the tournament, check the status, lock whoever acts
		tournament, err := lockTournament(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		if tournament.Status != StatusRegistration && tournament.Status != StatusDrawn {
			return ErrAlreadyStarted
		}
		actor, err := lockActor(ctx, tx, actorUserID)
		if err != nil {
			return err
		}
		if tournament.Status == StatusDrawn {
			return startDrawnTournament(ctx, tx, actor, tournament)
		}

		// 2. Highscore: no matches – only the end of submitting and a
		// time slot 1 with the start (the display expects time slots).
		if tournament.Version.Format == competition.FormatHighscore {
			result, _, err := removeIncompleteTeams(ctx, tx, tournament)
			if err != nil {
				return err
			}
			submissionsEndAt := tournament.StartsAt.Add(time.Duration(tournament.Version.SubmissionMinutes) * time.Minute)
			if err := insertTimeSlot(ctx, tx, tournamentID, 1, tournament.StartsAt); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE tournaments SET status = $2, submissions_end_at = $3 WHERE id = $1`,
				tournamentID, StatusRunning, submissionsEndAt); err != nil {
				return err
			}
			return insertDrawLogEntry(ctx, tx, actor, tournament, logActionStarted, result)
		}

		// 3. Draw and start in one step, logged as "started" with the seeding list used
		result, err := drawInTx(ctx, tx, tournament, shuffle)
		if err != nil {
			return err
		}
		if err := saveDrawnStatus(ctx, tx, tournamentID, StatusRunning, result); err != nil {
			return err
		}
		return insertDrawLogEntry(ctx, tx, actor, tournament, logActionStarted, result)
	})
}

// saveDrawnStatus saves what a draw changes on the tournament itself: the status (drawn or running) and,
// in the Swiss system, the number of rounds. Both in one statement: if a transaction writes the row
// twice, PostgreSQL checks its foreign keys again and waits for whoever is saving the event.
func saveDrawnStatus(ctx context.Context, tx pgx.Tx, tournamentID int64, status string, result drawResult) error {
	_, err := tx.Exec(ctx, `UPDATE tournaments SET status = $2, swiss_round_count = NULLIF($3, 0) WHERE id = $1`,
		tournamentID, status, result.swissRoundCount)
	return err
}

// startDrawnTournament makes a drawn tournament live: status running and the log entry
// "started" (with the number of teams, without a seeding list – it was logged with the
// draw). The log entry is what the start announcement and notifications wait for, so
// nothing goes out before this call. Tournament and actor are locked by the caller.
func startDrawnTournament(ctx context.Context, tx pgx.Tx, actor lockedActor, tournament Tournament) error {
	var teamCount int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM tournament_teams WHERE tournament_id = $1 AND NOT is_disqualified`,
		tournament.ID).Scan(&teamCount); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE tournaments SET status = $2 WHERE id = $1`, tournament.ID, StatusRunning); err != nil {
		return err
	}
	return insertDrawLogEntry(ctx, tx, actor, tournament, logActionStarted, drawResult{teamCount: teamCount})
}

// drawResult is what a draw (or the start of a highscore tournament) did: for the log the
// number of teams that take part, the number of incomplete teams removed and the seeding
// list actually used (nil = none); for the tournament the number of Swiss rounds.
type drawResult struct {
	teamCount       int
	removedCount    int64
	seededTeamIDs   []int64
	swissRoundCount int // 0 = not the Swiss system; saved by saveDrawnStatus
}

// removeIncompleteTeams deletes the incomplete teams of the tournament (tokens refunded
// by CASCADE) and returns the count of removed and remaining teams plus the IDs of the
// remaining ones that take part, ordered by ID (the order the draw starts from);
// disqualified teams stay out without being deleted. Too few teams → the error of
// checkStartTeamCount; the caller's transaction then rolls the deletion back.
func removeIncompleteTeams(ctx context.Context, tx pgx.Tx, tournament Tournament) (drawResult, []int64, error) {
	// 1. Delete incomplete teams
	deleteTag, err := tx.Exec(ctx, `
		DELETE FROM tournament_teams tt WHERE tt.tournament_id = $1
		AND (SELECT count(*) FROM tournament_entries WHERE team_id = tt.id) < $2`,
		tournament.ID, tournament.Version.TeamSize)
	if err != nil {
		return drawResult{}, nil, err
	}

	// 2. Collect the rest (without disqualified ones) and check the count
	rows, err := tx.Query(ctx, `SELECT id FROM tournament_teams WHERE tournament_id = $1 AND NOT is_disqualified ORDER BY id`, tournament.ID)
	if err != nil {
		return drawResult{}, nil, err
	}
	teamIDs, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return drawResult{}, nil, err
	}
	if err := checkStartTeamCount(tournament.Version, len(teamIDs)); err != nil {
		return drawResult{}, nil, err
	}
	return drawResult{teamCount: len(teamIDs), removedCount: deleteTag.RowsAffected()}, teamIDs, nil
}

// drawInTx draws a bracket tournament inside the caller's transaction (tournament
// locked, status registration, not highscore): removes incomplete teams, plans the
// bracket (planStart) and saves assignments, matches and time slots. The status and the
// number of Swiss rounds are the caller's business (saveDrawnStatus). Modes:
//   - Single or double elimination: seeded teams by standard seeding, otherwise drawn;
//     byes at once as "bye" with the winner advancing; in double elimination
//     afterwards the automatic byes in the losers' bracket.
//   - Group mode: each team gets its draw number (seed = position in the ranking) and its
//     group, plus the group matches. The orga starts the knockout stage later
//     (StartPlayoff).
//   - Swiss system: draw number as in group mode, the number of rounds
//     (in the result) and round 1. The orga draws further rounds
//     one by one (DrawNextSwissRound), if needed the knockout stage afterwards.
//
// The time slots follow the schedule of the tournament (round time, changeover time,
// breaks), starting at tournaments.starts_at.
func drawInTx(ctx context.Context, tx pgx.Tx, tournament Tournament, shuffle func([]int64)) (drawResult, error) {
	// 1. Delete incomplete teams, collect the rest
	result, teamIDs, err := removeIncompleteTeams(ctx, tx, tournament)
	if err != nil {
		return drawResult{}, err
	}

	// 2. Plan (seeding list + draw) in memory and save it
	seededTeamIDs, err := listSeedingOrder(ctx, tx, tournament.ID)
	if err != nil {
		return drawResult{}, err
	}
	plan := planStart(tournament.Version, teamIDs, seededTeamIDs, shuffle)
	if err := saveStartAssignments(ctx, tx, tournament, plan); err != nil {
		return drawResult{}, err
	}
	if err := insertPlannedMatches(ctx, tx, tournament.ID, plan.Matches); err != nil {
		return drawResult{}, err
	}
	// Dead slots in the losers' bracket (losers of a bye) only exist
	// in double elimination: the engine turns the affected matches into
	// byes. For this it needs the references with IDs – so after inserting.
	if tournament.Version.Format == competition.FormatDoubleElimination {
		state, err := loadBracketState(ctx, tx, tournament)
		if err != nil {
			return drawResult{}, err
		}
		state.ResolveAutomaticByes()
		if err := saveBracketState(ctx, tx, state); err != nil {
			return drawResult{}, err
		}
	}
	if err := insertTimeSlotsOfPlan(ctx, tx, tournament, 1, tournament.StartsAt, plan.Matches); err != nil {
		return drawResult{}, err
	}
	result.seededTeamIDs, result.swissRoundCount = plan.SeededTeamIDs(), plan.SwissRoundCount
	return result, nil
}

// insertDrawLogEntry writes the log entry of a draw or start ("ausgelost" resp.
// "Turnier gestartet") with the number of teams (or participants), of the removed
// incomplete ones and the labels of the seeded teams in their order (none = no seeding
// list) into the log.
func insertDrawLogEntry(ctx context.Context, tx pgx.Tx, actor lockedActor, tournament Tournament, action string, result drawResult) error {
	details := LogDetails{TeamCount: result.teamCount, RemovedCount: result.removedCount, IsSinglePlayer: tournament.Version.TeamSize == 1}
	if len(result.seededTeamIDs) > 0 {
		teamLabels, err := loadTeamLabels(ctx, tx, tournament.ID)
		if err != nil {
			return err
		}
		for _, teamID := range result.seededTeamIDs {
			details.SeededTeams = append(details.SeededTeams, teamLabels[teamID])
		}
	}
	return insertLogEntry(ctx, tx, actor, logEntryInput{TournamentID: tournament.ID, Action: action, Details: details})
}

// saveStartAssignments stores what the plan assigns to the teams: in group
// mode and the Swiss system the draw number of every team (seed = position in the
// ranking, from 1 – the last tie-break of the tables, so seeded teams come first), in
// group mode the group of every team.
// Knockout brackets need neither: their order is in the matches.
func saveStartAssignments(ctx context.Context, tx pgx.Tx, tournament Tournament, plan startPlan) error {
	format := tournament.Version.Format
	if format != competition.FormatGroups && format != competition.FormatSwiss {
		return nil
	}
	if _, err := tx.Exec(ctx, `UPDATE tournament_teams tt SET seed = ranked.draw_number
		FROM unnest($2::bigint[]) WITH ORDINALITY AS ranked(team_id, draw_number)
		WHERE tt.tournament_id = $1 AND tt.id = ranked.team_id`, tournament.ID, plan.RankedTeamIDs); err != nil {
		return err
	}
	for groupIndex, groupTeamIDs := range plan.Groups {
		if _, err := tx.Exec(ctx, `UPDATE tournament_teams SET group_number = $2 WHERE id = ANY($1)`,
			groupTeamIDs, groupIndex+1); err != nil {
			return err
		}
	}
	return nil
}

// ---------- Time slots ----------

// insertTimeSlot stores the start of one time slot of the tournament.
func insertTimeSlot(ctx context.Context, tx pgx.Tx, tournamentID int64, timeSlot int, startsAt time.Time) error {
	_, err := tx.Exec(ctx, `INSERT INTO tournament_time_slots (tournament_id, time_slot, starts_at) VALUES ($1, $2, $3)`,
		tournamentID, timeSlot, startsAt)
	return err
}

// insertTimeSlotsOfPlan stores the time slots from firstTimeSlot up to the last
// time slot of the planned matches, spaced by the schedule of the tournament (round time,
// changeover time, breaks read in the same transaction); firstTimeSlot starts
// at firstStartsAt. The count comes from the plan instead of the round count:
// if the third-place match lies before the final, the plan has one more slot.
func insertTimeSlotsOfPlan(ctx context.Context, tx pgx.Tx, tournament Tournament, firstTimeSlot int, firstStartsAt time.Time,
	plannedMatches []competition.PlannedMatch) error {
	lastTimeSlot := firstTimeSlot - 1
	for _, match := range plannedMatches {
		lastTimeSlot = max(lastTimeSlot, match.TimeSlot)
	}
	breaks, err := listBreaks(ctx, tx, tournament.ID)
	if err != nil {
		return err
	}
	startsOfTimeSlots := tournament.Schedule(breaks).TimeSlotStarts(firstStartsAt, lastTimeSlot-firstTimeSlot+1)
	for timeSlot := firstTimeSlot; timeSlot <= lastTimeSlot; timeSlot++ {
		startsAt := startsOfTimeSlots[timeSlot-firstTimeSlot]
		if err := insertTimeSlot(ctx, tx, tournament.ID, timeSlot, startsAt); err != nil {
			return err
		}
	}
	return nil
}

// ---------- Saving matches ----------

// insertPlannedMatches saves planned matches in two steps: first insert all
// matches (RETURNING id), then set the references – a reference can
// only point to a match that already has an ID, and references also go
// backwards in the list (e.g. in the losers' bracket).
func insertPlannedMatches(ctx context.Context, tx pgx.Tx, tournamentID int64, plannedMatches []competition.PlannedMatch) error {
	matchIDs := make([]int64, len(plannedMatches))
	for i, match := range plannedMatches {
		err := tx.QueryRow(ctx, `
			INSERT INTO tournament_matches (tournament_id, stage, group_number, round, position, time_slot,
				team1_id, team2_id, winner_team_id, status)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`,
			tournamentID, match.Stage, match.GroupNumber, match.Round, match.Position, match.TimeSlot,
			match.Team1ID, match.Team2ID, match.WinnerTeamID, match.Status).Scan(&matchIDs[i])
		if err != nil {
			return err
		}
	}
	for i, match := range plannedMatches {
		if match.WinnerNext == nil && match.LoserNext == nil {
			continue
		}
		var winnerNextMatchID, loserNextMatchID *int64
		var winnerNextSlot, loserNextSlot *int
		if match.WinnerNext != nil {
			winnerNextMatchID, winnerNextSlot = &matchIDs[match.WinnerNext.MatchIndex], &match.WinnerNext.Slot
		}
		if match.LoserNext != nil {
			loserNextMatchID, loserNextSlot = &matchIDs[match.LoserNext.MatchIndex], &match.LoserNext.Slot
		}
		_, err := tx.Exec(ctx, `UPDATE tournament_matches SET winner_next_match_id = $2, winner_next_slot = $3,
			loser_next_match_id = $4, loser_next_slot = $5 WHERE id = $1`,
			matchIDs[i], winnerNextMatchID, winnerNextSlot, loserNextMatchID, loserNextSlot)
		if err != nil {
			return err
		}
	}
	return nil
}
