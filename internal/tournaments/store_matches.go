// Database access for the orga's interventions in matches: confirm a report,
// enter or correct a result, award a walkover, reset and save the
// note of a match.
//
// Sequence of each change to the bracket (applyMatchChange): lock the tournament, load the whole
// bracket into the engine (competition/bracket_engine.go) with loadBracketState (store_bracket.go),
// apply exactly one operation, save only the changed matches,
// update the tournament status (running ↔ finished) and write a log entry –
// all in one transaction. If the change would reset follow-up matches with
// a result without the orga having confirmed that, the transaction ends with
// *FollowUpResetError (nothing saved); the handler then
// asks.

package tournaments

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"respawn/internal/tournaments/competition"
	"respawn/web"
)

// ---------- Confirmation prompt ----------

// FollowUpResetError reports that the change would reset Matches, but the orga has not agreed to
// each of them yet (MatchIntervention.ConfirmedResetMatchIDs). Nothing was saved.
type FollowUpResetError struct {
	Matches []FollowUpMatch
}

// FollowUpMatch is a match the prompt names: its ID and its label ("Halbfinale · Spiel 1", "Finale").
type FollowUpMatch struct {
	ID    int64
	Label string
}

// Error names the affected matches (only for the log; the interface shows the list).
func (err *FollowUpResetError) Error() string {
	labels := make([]string, len(err.Matches))
	for i, match := range err.Matches {
		labels[i] = match.Label
	}
	return "follow-up matches would be reset: " + strings.Join(labels, ", ")
}

// ---------- Lock and read a match ----------

// storedMatch is a match as read under the tournament lock: just what
// reporting a result needs (reportError, logReportChange). The orga's interventions
// load the whole bracket instead (applyMatchChange).
type storedMatch struct {
	stage            string
	team1ID, team2ID *int64
	status           string
	score1, score2   *int // reported or decided result; nil without one
}

// lockTournamentOfMatch locks the tournament and then reads the match – lock
// order as everywhere: tournament first. The match must belong to this tournament
// (tournament_id in the query), so no caller can change a match via the address
// of another tournament: unknown or foreign match → ErrMatchNotFound. Cancelled →
// ErrTournamentCancelled (frozen), registration phase and drawn →
// competition.ErrMatchClosed (no bracket yet, resp. nothing may be played yet).
func lockTournamentOfMatch(ctx context.Context, tx pgx.Tx, tournamentID, matchID int64) (Tournament, storedMatch, error) {
	return lockTournamentOfMatchOrDrawn(ctx, tx, tournamentID, matchID, false)
}

// lockTournamentOfMatchOrDrawn is lockTournamentOfMatch; isDrawnAllowed lets a drawn
// tournament pass: the orga may prepare notes before the start, and a report is rejected
// by reportError then.
func lockTournamentOfMatchOrDrawn(ctx context.Context, tx pgx.Tx, tournamentID, matchID int64, isDrawnAllowed bool) (Tournament, storedMatch, error) {
	tournament, err := lockTournament(ctx, tx, tournamentID)
	if err != nil {
		return Tournament{}, storedMatch{}, err
	}
	var match storedMatch
	err = tx.QueryRow(ctx, `SELECT stage, team1_id, team2_id, status, score1, score2 FROM tournament_matches
		WHERE id = $1 AND tournament_id = $2`, matchID, tournamentID).
		Scan(&match.stage, &match.team1ID, &match.team2ID, &match.status, &match.score1, &match.score2)
	if errors.Is(err, pgx.ErrNoRows) {
		return Tournament{}, storedMatch{}, ErrMatchNotFound
	}
	if err != nil {
		return Tournament{}, storedMatch{}, err
	}
	switch {
	case tournament.IsCancelled():
		return Tournament{}, storedMatch{}, ErrTournamentCancelled
	case tournament.IsInRegistration(), tournament.IsDrawn() && !isDrawnAllowed:
		return Tournament{}, storedMatch{}, competition.ErrMatchClosed
	}
	return tournament, match, nil
}

// ---------- One change to the bracket ----------

// matchChange describes an intervention in a match for applyMatchChange.
type matchChange struct {
	intervention MatchIntervention
	logAction    string
	// isNeverAsking: the change cannot affect follow-up matches with a result, so there is nothing to confirm.
	isNeverAsking bool
	// outdatedError is the error if other teams play the match than its page showed.
	outdatedError error
	// checkOpen reports why the match cannot be changed in this way (closed, no report).
	checkOpen func(match *competition.Match) error
	// checkInput validates the input for this match (web.FieldErrors); nil = nothing to validate.
	checkInput func(state *competition.State, match *competition.Match) error
	// apply applies the engine operation to the match and returns the
	// log action if it depends on the state (empty = logAction).
	apply func(state *competition.State, match *competition.Match) (string, error)
}

// hasTwoTeams is the checkOpen of a result: only a match with two teams has one, a bye never.
func hasTwoTeams(match *competition.Match) error {
	if match.Team1ID == nil || match.Team2ID == nil || match.Status == competition.MatchBye {
		return competition.ErrMatchClosed
	}
	return nil
}

// check runs the checks of an intervention before the engine changes anything and returns the
// normalized reason. The order is fixed: an error at a field only makes sense for a match
// whose form is on the page and only for the teams it showed, so first whether the match is open
// and still has this pairing, then the input and the reason.
func (change matchChange) check(state *competition.State, match *competition.Match) (reason string, err error) {
	if err := change.checkOpen(match); err != nil {
		return "", err
	}
	if !change.intervention.ExpectedTeams.isPairingOf(match.Team1ID, match.Team2ID) {
		return "", change.outdatedError
	}
	if change.checkInput != nil {
		if err := change.checkInput(state, match); err != nil {
			return "", err
		}
	}
	return normalizeReason(change.intervention.Reason)
}

// applyMatchChange performs an intervention (flow in the file header). Errors:
// ErrTournamentNotFound, ErrMatchNotFound (also a match of another tournament),
// ErrTournamentCancelled, competition.ErrMatchClosed, those of matchChange.check
// (outdatedError, web.FieldErrors, ErrReasonTooLong, ErrReasonCharacters), those of the
// engine operation and *FollowUpResetError. isFinished reports whether the change has finished the tournament.
func (s *Store) applyMatchChange(ctx context.Context, change matchChange) (isFinished bool, err error) {
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock the tournament and whoever acts, load the bracket
		tournament, _, err := lockTournamentOfMatch(ctx, tx, change.intervention.TournamentID, change.intervention.MatchID)
		if err != nil {
			return err
		}
		// Before the matches are read: they name who reported a result, which may be the account being deleted
		actor, err := lockActor(ctx, tx, change.intervention.ActorUserID)
		if err != nil {
			return err
		}
		state, err := loadBracketState(ctx, tx, tournament)
		if err != nil {
			return err
		}
		match := state.MatchByID(change.intervention.MatchID)
		if match == nil {
			return ErrMatchNotFound
		}

		// 2. Check and apply the operation. If follow-up matches would be reset and the orga
		// has not agreed to each of them, roll back and ask – working directly on the
		// state is enough, because nothing is saved yet.
		reason, err := change.check(state, match)
		if err != nil {
			return err
		}
		logAction, err := change.apply(state, match)
		if err != nil {
			return err
		}
		if logAction == "" {
			logAction = change.logAction
		}
		followUps := make([]FollowUpMatch, len(state.ResetMatches()))
		resetMatchParts := make([]LabelParts, len(state.ResetMatches()))
		for i, resetMatch := range state.ResetMatches() {
			resetMatchParts[i] = matchLabelPartsOf(state, resetMatch)
			followUps[i] = FollowUpMatch{ID: resetMatch.ID, Label: resetMatchParts[i].String()}
		}
		if !change.isNeverAsking && !change.intervention.isEveryResetConfirmed(state.ResetMatches()) {
			return &FollowUpResetError{Matches: followUps}
		}

		// 3. Save and update the status
		if err := saveBracketState(ctx, tx, state); err != nil {
			return err
		}
		if isFinished, err = syncFinishedStatus(ctx, tx, tournament, state); err != nil {
			return err
		}

		// 4. Log with the team names of now and the follow-up matches that were reset
		teamLabels, err := loadTeamLabels(ctx, tx, tournament.ID)
		if err != nil {
			return err
		}
		// An empty slot stays empty in the details; the message writes "offen" for it
		teamLabel := func(teamID *int64) string {
			if teamID == nil {
				return ""
			}
			return teamLabels[*teamID]
		}
		matchParts := matchLabelPartsOf(state, match)
		details := LogDetails{Match: &matchParts, ResetMatches: resetMatchParts,
			Team1: teamLabel(match.Team1ID), Team2: teamLabel(match.Team2ID)}
		if match.Score1 != nil && match.Score2 != nil {
			details.Score1, details.Score2 = *match.Score1, *match.Score2
		}
		if match.WinnerID != nil {
			details.Winner, details.Opponent = teamLabel(match.WinnerID), teamLabel(match.OpponentOf(*match.WinnerID))
		}
		return insertLogEntry(ctx, tx, actor, logEntryInput{TournamentID: tournament.ID, MatchID: &match.ID,
			Action: logAction, Details: details, Reason: reason})
	})
	return isFinished, err
}

// ---------- Results ----------

// ConfirmScore: the orga confirms a team's report (points as
// reported); the winner advances, and if it is the final, the tournament is finished.
// A reported match never has decided follow-up matches (their winner was not yet
// there), so no confirmation prompt is needed. shownScore is the report as the
// page showed it: a captain may have overwritten it since. Errors: ErrMatchNotFound,
// ErrTournamentCancelled, competition.ErrMatchClosed, ErrNoReport, ErrReportChanged,
// competition.ErrTeamDisqualified.
func (s *Store) ConfirmScore(ctx context.Context, intervention MatchIntervention, shownScore ScoreInput) (isFinished bool, err error) {
	return s.applyMatchChange(ctx, matchChange{
		intervention: intervention, logAction: logActionScoreConfirmed, isNeverAsking: true, outdatedError: ErrReportChanged,
		checkOpen: func(match *competition.Match) error {
			if match.Status != competition.MatchReported || match.Score1 == nil || match.Score2 == nil {
				return ErrNoReport
			}
			return nil
		},
		checkInput: func(_ *competition.State, match *competition.Match) error {
			if !shownScore.isReportedScoreOf(match) {
				return ErrReportChanged
			}
			return nil
		},
		apply: func(state *competition.State, match *competition.Match) (string, error) {
			return "", state.SetResult(match, *match.Score1, *match.Score2)
		},
	})
}

// SaveScore: the orga enters the result or corrects it (reason optional) – at any
// time, also in a finished tournament. Invalid points or a draw where none is
// allowed → web.FieldErrors with score1 and score2.
// If the winner changes, follow-up matches with a result are reset; unless the
// intervention names each of them, *FollowUpResetError is returned. Further errors:
// ErrMatchNotFound, ErrTournamentCancelled, competition.ErrMatchClosed (no
// match with two teams, bye), ErrMatchChanged, competition.ErrTeamDisqualified,
// ErrReasonTooLong.
func (s *Store) SaveScore(ctx context.Context, intervention MatchIntervention, score ScoreInput) (isFinished bool, err error) {
	return s.applyMatchChange(ctx, matchChange{
		intervention: intervention, outdatedError: ErrMatchChanged, checkOpen: hasTwoTeams,
		checkInput: func(state *competition.State, match *competition.Match) error {
			if fieldErrors := score.Validate(state.CanDraw(match)); len(fieldErrors) > 0 {
				return web.FieldErrors(fieldErrors)
			}
			return nil
		},
		apply: func(state *competition.State, match *competition.Match) (string, error) {
			logAction := logActionScoreEntered
			// The match page pre-fills the form with the report; whoever
			// saves it unchanged confirms it – as the log also records.
			isReportUnchanged := match.Status == competition.MatchReported && match.Score1 != nil && match.Score2 != nil &&
				*match.Score1 == *score.Score1 && *match.Score2 == *score.Score2
			switch {
			case match.IsDecided():
				logAction = logActionScoreCorrected
			case isReportUnchanged:
				logAction = logActionScoreConfirmed
			}
			return logAction, state.SetResult(match, *score.Score1, *score.Score2)
		},
	})
}

// SetWalkover: the orga awards a match as walkover to winnerTeamID (e.g.
// the opponent does not show up), without points; reason optional. Confirmation as
// in SaveScore. Errors: ErrMatchNotFound, ErrTournamentCancelled,
// competition.ErrMatchClosed, ErrMatchChanged, competition.ErrTeamNotInMatch,
// competition.ErrTeamDisqualified, ErrReasonTooLong, *FollowUpResetError.
func (s *Store) SetWalkover(ctx context.Context, intervention MatchIntervention, winnerTeamID int64) (isFinished bool, err error) {
	return s.applyMatchChange(ctx, matchChange{
		intervention: intervention, logAction: logActionWalkover, outdatedError: ErrMatchChanged, checkOpen: hasTwoTeams,
		apply: func(state *competition.State, match *competition.Match) (string, error) {
			return "", state.SetWalkover(match, winnerTeamID)
		},
	})
}

// ResetMatch: the orga sets a decided or reported match back to open
// (points, winner, report empty); follow-up matches with a result are reset
// too – confirmation as in SaveScore. Open matches and byes →
// competition.ErrMatchClosed; otherwise errors as in SetWalkover.
func (s *Store) ResetMatch(ctx context.Context, intervention MatchIntervention) error {
	_, err := s.applyMatchChange(ctx, matchChange{
		intervention: intervention, logAction: logActionMatchReset, outdatedError: ErrMatchChanged,
		checkOpen: func(match *competition.Match) error {
			switch match.Status {
			case competition.MatchReported, competition.MatchConfirmed, competition.MatchWalkover:
				return nil
			}
			return competition.ErrMatchClosed // open, or a bye or skipped rematch that follows from the bracket
		},
		apply: func(state *competition.State, match *competition.Match) (string, error) {
			return "", state.ResetResult(match)
		},
	})
	return err
}

// ---------- Note ----------

// SaveMatchNote saves the note of a match, which everyone sees (trimmed,
// empty = delete) – also for byes. Unchanged note: nothing to do, no log entry.
// Errors: ErrMatchNotFound, ErrTournamentCancelled,
// competition.ErrMatchClosed (registration phase), ErrNoteTooLong. Allowed in the drawn
// phase too.
func (s *Store) SaveMatchNote(ctx context.Context, tournamentID, matchID int64, note string, actorUserID int64) error {
	note, err := normalizeMatchNote(note)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		tournament, _, err := lockTournamentOfMatchOrDrawn(ctx, tx, tournamentID, matchID, true)
		if err != nil {
			return err
		}
		var previousNote string
		if err := tx.QueryRow(ctx, `SELECT note FROM tournament_matches WHERE id = $1`, matchID).Scan(&previousNote); err != nil {
			return err
		}
		if note == previousNote {
			return nil
		}
		actor, err := lockActor(ctx, tx, actorUserID)
		if err != nil {
			return err
		}
		label, err := loadMatchLabelParts(ctx, tx, matchID)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE tournament_matches SET note = $2 WHERE id = $1`, matchID, note); err != nil {
			return err
		}
		return insertLogEntry(ctx, tx, actor, logEntryInput{TournamentID: tournament.ID, MatchID: &matchID,
			Action: logActionNoteSaved, Details: LogDetails{Match: &label, Note: note}})
	})
}

// loadMatchLabelParts names a match for the log without loading the whole bracket (then: matchLabelPartsOf); the name
// needs the number of rounds of its stage (and group).
func loadMatchLabelParts(ctx context.Context, tx pgx.Tx, matchID int64) (LabelParts, error) {
	var stage string
	var groupNumber, round, position, roundCount int
	err := tx.QueryRow(ctx, `SELECT m.stage, m.group_number, m.round, m.position,
		(SELECT max(other.round) FROM tournament_matches other WHERE other.tournament_id = m.tournament_id
			AND other.stage = m.stage AND other.group_number = m.group_number)
		FROM tournament_matches m WHERE m.id = $1`, matchID).
		Scan(&stage, &groupNumber, &round, &position, &roundCount)
	return matchLabelParts(stage, groupNumber, round, position, roundCount), err
}
