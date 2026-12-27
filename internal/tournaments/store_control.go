// Database access for controlling a whole tournament by the orga:
// shift the schedule, swap pairings of the entry matches, reset to the
// registration phase and cancel. Deleting is in store_tournaments.go
// (DeleteTournament).
//
// As in store_matches.go and store_teams.go, each function locks the tournament
// (lockTournament) and writes a log entry in the same transaction. Cancelled tournaments are frozen
// (ErrTournamentCancelled); in the registration phase there is nothing to control yet
// (ErrNotStarted).

package tournaments

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/tournaments/competition"
)

// ---------- Shared ----------

// lockStartedTournament locks a running or finished tournament. Used by everything that
// needs results or a live bracket (Swiss rounds, knockout stage, ...).
// Cancelled → ErrTournamentCancelled, registration phase and drawn → ErrNotStarted: a
// drawn tournament has a bracket, but nothing may be played in it yet. Operations that
// are allowed in the drawn phase use lockDrawnOrStartedTournament instead.
func lockStartedTournament(ctx context.Context, tx pgx.Tx, tournamentID int64) (Tournament, error) {
	tournament, err := lockDrawnOrStartedTournament(ctx, tx, tournamentID)
	if err != nil {
		return Tournament{}, err
	}
	if tournament.IsDrawn() {
		return Tournament{}, ErrNotStarted
	}
	return tournament, nil
}

// lockDrawnOrStartedTournament locks a tournament that has a bracket: drawn, running or
// finished. For the interventions that work on the bracket itself and are also allowed
// before the start (shifting the schedule, swapping pairings, resetting, cancelling).
// Cancelled → ErrTournamentCancelled, registration phase → ErrNotStarted.
func lockDrawnOrStartedTournament(ctx context.Context, tx pgx.Tx, tournamentID int64) (Tournament, error) {
	tournament, err := lockTournament(ctx, tx, tournamentID)
	if err != nil {
		return Tournament{}, err
	}
	switch {
	case tournament.IsCancelled():
		return Tournament{}, ErrTournamentCancelled
	case tournament.IsInRegistration():
		return Tournament{}, ErrNotStarted
	}
	return tournament, nil
}

// ---------- Schedule ----------

// ShiftSchedule shifts the start times of all time slots from fromTimeSlot by
// shiftMinutes (negative = earlier; check the input beforehand with
// ScheduleShiftInput.Validate). From time slot 1 the whole tournament shifts, so also
// tournaments.starts_at. Errors: ErrTournamentNotFound, ErrTournamentCancelled,
// ErrNotStarted, ErrTimeSlotNotFound (time slot does not exist),
// ErrStartOutsideEvent (a start would lie outside the event),
// ErrScheduleOrderReversed (fromTimeSlot would no longer start after the time
// slot before it). For highscore
// it shifts the end of submitting instead (fromTimeSlot does not count there,
// see shiftSubmissionsEnd).
func (s *Store) ShiftSchedule(ctx context.Context, tournamentID int64, fromTimeSlot, shiftMinutes int, actorUserID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock (a drawn tournament may be shifted too), check the new starts before saving any of them
		tournament, err := lockDrawnOrStartedTournament(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		actor, err := lockActor(ctx, tx, actorUserID)
		if err != nil {
			return err
		}
		if tournament.Version.Format == competition.FormatHighscore {
			return shiftSubmissionsEnd(ctx, tx, actor, tournament, shiftMinutes)
		}
		timeSlots, err := loadTimeSlots(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		event, err := getEventInfo(ctx, tx, tournament.EventID)
		if err != nil {
			return err
		}
		if err := checkScheduleShift(timeSlots, fromTimeSlot, time.Duration(shiftMinutes)*time.Minute, event); err != nil {
			return err
		}

		// 2. Shift and log
		if err := shiftTimeSlots(ctx, tx, tournamentID, fromTimeSlot, shiftMinutes); err != nil {
			return err
		}
		return insertLogEntry(ctx, tx, actor, logEntryInput{TournamentID: tournamentID, Action: logActionScheduleShifted, Details: LogDetails{
			TimeSlot: timeSlots.nameOf(tournament.Version.Format, fromTimeSlot),
			Minutes:  absoluteInt(shiftMinutes), IsLater: shiftMinutes > 0}})
	})
}

// shiftTimeSlots saves the new starts of the time slots from fromTimeSlot on (checked by the caller); time slot 1 is also
// the start of the tournament. make_interval calculates in the database, without a time zone detour.
func shiftTimeSlots(ctx context.Context, tx pgx.Tx, tournamentID int64, fromTimeSlot, shiftMinutes int) error {
	if _, err := tx.Exec(ctx, `UPDATE tournament_time_slots SET starts_at = starts_at + make_interval(mins => $3)
		WHERE tournament_id = $1 AND time_slot >= $2`, tournamentID, fromTimeSlot, shiftMinutes); err != nil {
		return err
	}
	if fromTimeSlot != 1 {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE tournaments SET starts_at = starts_at + make_interval(mins => $2) WHERE id = $1`, tournamentID, shiftMinutes)
	return err
}

// shiftSubmissionsEnd shifts the end of submitting for highscore by
// shiftMinutes (tournament and actor locked). The new end must lie after now
// (ErrSubmissionsEndInPast – otherwise the tournament would end again right away) and
// end at the latest with the event (ErrSubmissionsEndOutsideEvent). If it lies in the
// future for a finished tournament, the tournament runs again.
func shiftSubmissionsEnd(ctx context.Context, tx pgx.Tx, actor lockedActor, tournament Tournament, shiftMinutes int) error {
	// 1. Check new end
	if tournament.SubmissionsEndAt == nil {
		return ErrNotStarted // started highscore tournaments always have an end
	}
	event, err := getEventInfo(ctx, tx, tournament.EventID)
	if err != nil {
		return err
	}
	newEnd := tournament.SubmissionsEndAt.Add(time.Duration(shiftMinutes) * time.Minute)
	if !newEnd.After(time.Now()) {
		return ErrSubmissionsEndInPast
	}
	if newEnd.After(event.EndsAt) {
		return ErrSubmissionsEndOutsideEvent
	}

	// 2. Save; a finished tournament runs again with the new end
	_, err = tx.Exec(ctx, `UPDATE tournaments SET submissions_end_at = submissions_end_at + make_interval(mins => $2),
		status = $3 WHERE id = $1`, tournament.ID, shiftMinutes, StatusRunning)
	if err != nil {
		return err
	}

	// 3. Log
	return insertLogEntry(ctx, tx, actor, logEntryInput{TournamentID: tournament.ID, Action: logActionScheduleShifted, Details: LogDetails{IsSubmissionsEnd: true, Minutes: absoluteInt(shiftMinutes),
		IsLater: shiftMinutes > 0, IsRestarted: tournament.Status == StatusFinished}})
}

// absoluteInt returns the absolute value of an integer.
func absoluteInt(value int) int {
	if value < 0 {
		return -value
	}
	return value
}

// ---------- Swap pairings ----------

// SwappableTeam is a team that can still be swapped, with the place it would give up: its group or its match. Label
// (labels.go) names both ("Name (Viertelfinale · Spiel 2)").
type SwappableTeam struct {
	TeamID      int64
	TeamLabel   string     // team name or nickname
	GroupNumber int        // > 0: the team changes its group, Match is empty then
	Match       LabelParts // the match it plays in
}

// ListSwappableTeams returns the teams in swappable entry matches
// (same rule as the engine: competition.State.IsEntryMatch and IsSwappable),
// ordered by match; in group mode before the knockout stage, instead the
// teams without a decided group match (CanSwapGroupTeam);
// in the Swiss system before the knockout stage, the teams in not yet
// decided matches of the running round (OpenSwissMatchOf). Only drawn and running tournaments – otherwise empty.
func (s *Store) ListSwappableTeams(ctx context.Context, tournamentID int64) ([]SwappableTeam, error) {
	tournament, err := getTournament(ctx, s.db, tournamentID)
	if err != nil {
		return nil, err
	}
	if tournament.Status != StatusRunning && !tournament.IsDrawn() {
		return nil, nil
	}
	state, err := loadBracketState(ctx, s.db, tournament)
	if err != nil {
		return nil, err
	}
	teamLabels, err := loadTeamLabels(ctx, s.db, tournamentID)
	if err != nil {
		return nil, err
	}
	return swappableTeamsOf(state, teamLabels), nil
}

// swappableTeamsOf picks the swappable teams of a running tournament from its
// bracket (rules in ListSwappableTeams), labelled with teamLabels.
func swappableTeamsOf(state *competition.State, teamLabels map[int64]string) []SwappableTeam {
	var swappableTeams []SwappableTeam
	// Group mode before the knockout stage: teams that may still change the group
	// (order of the matches, i.e. by group), each once
	if state.IsGroupSwapPhase() {
		isListed := map[int64]bool{}
		for _, match := range state.Matches() {
			for _, teamID := range []*int64{match.Team1ID, match.Team2ID} {
				if match.Stage != competition.StageGroup || teamID == nil || isListed[*teamID] || !state.CanSwapGroupTeam(*teamID) {
					continue
				}
				isListed[*teamID] = true
				swappableTeams = append(swappableTeams, SwappableTeam{TeamID: *teamID, TeamLabel: teamLabels[*teamID], GroupNumber: match.GroupNumber})
			}
		}
		return swappableTeams
	}
	// Swiss system before the knockout stage: open matches of the running round
	if state.IsSwissSwapPhase() {
		for _, match := range state.Matches() {
			for _, teamID := range []*int64{match.Team1ID, match.Team2ID} {
				if teamID != nil && state.OpenSwissMatchOf(*teamID) == match {
					swappableTeams = append(swappableTeams, SwappableTeam{TeamID: *teamID, TeamLabel: teamLabels[*teamID], Match: matchLabelPartsOf(state, match)})
				}
			}
		}
		return swappableTeams
	}
	for _, match := range state.Matches() {
		if !state.IsEntryMatch(match) || !state.IsSwappable(match) {
			continue
		}
		for _, teamID := range []*int64{match.Team1ID, match.Team2ID} {
			if teamID != nil {
				swappableTeams = append(swappableTeams, SwappableTeam{TeamID: *teamID, TeamLabel: teamLabels[*teamID], Match: matchLabelPartsOf(state, match)})
			}
		}
	}
	return swappableTeams
}

// SwapTeams swaps two teams between entry matches or, in group mode,
// between groups (rules in competition.State.SwapTeams); the log names the
// reports discarded by this. Errors: ErrTournamentNotFound,
// ErrTournamentCancelled, ErrNotStarted, competition.ErrSwapNotAllowed (also in a
// finished tournament), competition.ErrTeamNotInBracket.
func (s *Store) SwapTeams(ctx context.Context, tournamentID, firstTeamID, secondTeamID, actorUserID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock – only drawn and running tournaments still have open entry matches
		tournament, err := lockDrawnOrStartedTournament(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		if tournament.Status != StatusRunning && !tournament.IsDrawn() {
			return competition.ErrSwapNotAllowed
		}
		// Before the matches are read, as in applyMatchChange
		actor, err := lockActor(ctx, tx, actorUserID)
		if err != nil {
			return err
		}

		// 2. Engine: swap, save, update the status (a bye advances immediately)
		state, err := loadBracketState(ctx, tx, tournament)
		if err != nil {
			return err
		}
		isGroupSwap := state.IsGroupSwapPhase()
		if err := state.SwapTeams(firstTeamID, secondTeamID); err != nil {
			return err
		}
		// In group mode the teams also change the group on the team (tables)
		if isGroupSwap {
			if _, err := tx.Exec(ctx, `UPDATE tournament_teams first_team SET group_number = second_team.group_number
				FROM tournament_teams second_team
				WHERE (first_team.id, second_team.id) IN (($1::bigint, $2::bigint), ($2::bigint, $1::bigint))`, firstTeamID, secondTeamID); err != nil {
				return err
			}
		}
		if err := saveBracketState(ctx, tx, state); err != nil {
			return err
		}
		if _, err := syncFinishedStatus(ctx, tx, tournament, state); err != nil {
			return err
		}

		// 3. Log with the reports discarded in follow-up matches
		teamLabels, err := loadTeamLabels(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		var resetMatches []LabelParts
		for _, resetMatch := range state.ResetMatches() {
			resetMatches = append(resetMatches, matchLabelPartsOf(state, resetMatch))
		}
		return insertLogEntry(ctx, tx, actor, logEntryInput{TournamentID: tournamentID, Action: logActionPairingsSwapped, Details: LogDetails{Team: teamLabels[firstTeamID], OtherTeam: teamLabels[secondTeamID],
			ResetMatches: resetMatches}})
	})
}

// ---------- Reset and cancel ----------

// ResetTournament discards the bracket of a drawn, running or finished tournament:
// matches and starts of the time slots are deleted, the tournament is back in the
// registration phase. For highscore the submissions and the end of
// submitting disappear. Teams, entries (including paid tokens), disqualifications and
// the seeding list stay (incomplete teams removed by the draw stay removed) – except for
// persons who may no longer take part: a started tournament keeps them, one in the
// registration phase does not, so they are removed here (refunded; captain → team
// dissolved). Taking back a draw (status drawn) is logged as such, everything else as a reset.
// Errors: ErrReasonTooLong, ErrTournamentNotFound, ErrTournamentCancelled, ErrNotStarted.
func (s *Store) ResetTournament(ctx context.Context, tournamentID int64, reason string, actorUserID int64) error {
	reason, err := normalizeReason(reason)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock the tournament, who may take part and whoever acts
		tournament, err := lockDrawnOrStartedTournament(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		if err := lockEligibility(ctx, tx, tournament); err != nil {
			return err
		}
		actor, err := lockActor(ctx, tx, actorUserID)
		if err != nil {
			return err
		}

		// 2. Discard the run, then remove who may no longer take part. Only then change the
		// remaining teams, so that no row is written twice
		if err := discardRun(ctx, tx, tournamentID); err != nil {
			return err
		}
		if err := removeIneligibleFromTournament(ctx, tx, actor, tournament); err != nil {
			return err
		}
		// The next start assigns draw number and group anew; the seeding list
		// (seeding_position) stays – it is the orga's choice for the next start
		if _, err := tx.Exec(ctx, `UPDATE tournament_teams SET seed = NULL, group_number = 0 WHERE tournament_id = $1`, tournamentID); err != nil {
			return err
		}
		// The number of Swiss rounds and the end of submitting are set anew by the next start
		if _, err := tx.Exec(ctx, `UPDATE tournaments SET status = $2, swiss_round_count = NULL, submissions_end_at = NULL WHERE id = $1`,
			tournamentID, StatusRegistration); err != nil {
			return err
		}

		// 3. Log
		logAction := logActionTournamentReset
		if tournament.IsDrawn() {
			logAction = logActionDrawWithdrawn
		}
		return insertLogEntry(ctx, tx, actor, logEntryInput{TournamentID: tournamentID, Action: logAction, Reason: reason})
	})
}

// discardRun deletes what belongs to one run of a tournament: matches, starts of the time slots and
// highscore submissions. Log entries may refer to matches – the migration then sets match_id to
// NULL, the entry itself stays.
func discardRun(ctx context.Context, tx pgx.Tx, tournamentID int64) error {
	for _, deletion := range []string{
		`DELETE FROM tournament_matches WHERE tournament_id = $1`,
		`DELETE FROM tournament_time_slots WHERE tournament_id = $1`,
		`DELETE FROM tournament_highscore_entries WHERE tournament_id = $1`,
	} {
		if _, err := tx.Exec(ctx, deletion, tournamentID); err != nil {
			return err
		}
	}
	return nil
}

// CancelTournament cancels a running or finished tournament (status
// cancelled, frozen afterwards; the bracket stays visible). With
// areTokensRefunded all participants get their tokens back (tokens_paid 0).
// Errors: ErrReasonTooLong, ErrTournamentNotFound, ErrTournamentCancelled,
// ErrNotStarted (in the registration phase one deletes the tournament instead).
func (s *Store) CancelTournament(ctx context.Context, tournamentID int64, areTokensRefunded bool, reason string, actorUserID int64) error {
	reason, err := normalizeReason(reason)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// A drawn tournament is not cancelled (lockStartedTournament → ErrNotStarted): a
		// cancelled tournament keeps its bracket visible, which would publish a draw that
		// was never played. The orga withdraws the draw or deletes the tournament instead.
		if _, err := lockStartedTournament(ctx, tx, tournamentID); err != nil {
			return err
		}
		actor, err := lockActor(ctx, tx, actorUserID)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE tournaments SET status = $2 WHERE id = $1`, tournamentID, StatusCancelled); err != nil {
			return err
		}
		if areTokensRefunded {
			if _, err := tx.Exec(ctx, `UPDATE tournament_entries SET tokens_paid = 0 WHERE tournament_id = $1`, tournamentID); err != nil {
				return err
			}
		}
		return insertLogEntry(ctx, tx, actor, logEntryInput{TournamentID: tournamentID, Action: logActionTournamentCancelled, Reason: reason,
			Details: LogDetails{IsTokensRefunded: areTokensRefunded}})
	})
}
