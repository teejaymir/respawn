// Database access for the highscore mode: teams submit values,
// the orga confirms or rejects them (confirmed ones can also be
// withdrawn) or enters a value itself, and a ticker in the server
// ends tournaments whose end time has been reached
// (FinishExpiredHighscoreTournaments, called from cmd/server).
//
// As with the matches, every change first locks the tournament
// (lockTournament), so that submitting, interventions of the orga and the automatic
// end do not work on the same tournament at the same time. The interventions of the orga
// write a log entry with team_id in the same transaction; the
// submitting itself does not. The leaderboard is
// built by buildHighscoreRanking (highscore.go, logic in competition) from the
// submissions.

package tournaments

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
	"respawn/internal/tournaments/competition"
)

// ---------- Reading ----------

// maxOpenHighscoreEntriesPerTeam: submissions of one team (status submitted) that wait for the
// orga. Without it a captain could flood the confirmation list with endless attempts.
const maxOpenHighscoreEntriesPerTeam = 3

// highscoreEntryColumns are the columns of a HighscoreEntry (alias h,
// submitter su, checker ru – both via LEFT JOIN, accounts may have been deleted).
const highscoreEntryColumns = `h.id, h.team_id, COALESCE(su.nickname, ''), h.value, h.note, h.status, h.submitted_at,
	COALESCE(ru.nickname, ''), h.reviewed_at, h.review_reason
	FROM tournament_highscore_entries h
	LEFT JOIN users su ON su.id = h.submitted_by_user_id
	LEFT JOIN users ru ON ru.id = h.reviewed_by_user_id `

// ListHighscoreEntries returns the submissions of a tournament for the review in
// the admin: open ones first (they wait for the orga), then the others, each
// newest first – at most maxListedEntries, so the open ones are never cut off
// first; hasMore reports whether there are more.
func (s *Store) ListHighscoreEntries(ctx context.Context, tournamentID int64) (entries []HighscoreEntry, hasMore bool, err error) {
	return listNewestHighscoreEntries(ctx, s.db, `(h.status = '`+competition.HighscoreSubmitted+`') DESC,`,
		`h.tournament_id = $1`, tournamentID)
}

// ListHighscoreEntriesOfTeam returns the submissions of a team of the tournament,
// newest first (a team of another tournament has none here); limit as
// ListHighscoreEntries.
func (s *Store) ListHighscoreEntriesOfTeam(ctx context.Context, tournamentID, teamID int64) (entries []HighscoreEntry, hasMore bool, err error) {
	return listNewestHighscoreEntries(ctx, s.db, "", `h.tournament_id = $1 AND h.team_id = $2`, tournamentID, teamID)
}

// ListConfirmedHighscoreEntries returns all confirmed values of a tournament –
// the input of the highscore list (buildHighscoreRanking), which needs every
// confirmed value (best per team, number per team). Not capped: each of them was
// confirmed by a person, unlike the submissions.
func (s *Store) ListConfirmedHighscoreEntries(ctx context.Context, tournamentID int64) ([]HighscoreEntry, error) {
	return listConfirmedHighscoreEntries(ctx, s.db, tournamentID)
}

// listConfirmedHighscoreEntries is ListConfirmedHighscoreEntries for the pool or a transaction.
func listConfirmedHighscoreEntries(ctx context.Context, connection database.Querier, tournamentID int64) ([]HighscoreEntry, error) {
	return listHighscoreEntries(ctx, connection, "", `h.tournament_id = $1 AND h.status = $2`, "",
		tournamentID, competition.HighscoreConfirmed)
}

// listNewestHighscoreEntries is listHighscoreEntries with the cap of maxListedEntries.
func listNewestHighscoreEntries(ctx context.Context, connection database.Querier, orderPrefix, condition string,
	arguments ...any) ([]HighscoreEntry, bool, error) {
	limit, arguments := limitSQL(arguments)
	entries, err := listHighscoreEntries(ctx, connection, orderPrefix, condition, limit, arguments...)
	if err != nil {
		return nil, false, err
	}
	entries, hasMore := cutToListLimit(entries)
	return entries, hasMore, nil
}

// listHighscoreEntries reads submissions by condition (alias h), newest first;
// for the same time the ID decides (fixed order). orderPrefix (fixed SQL from the
// code, e.g. open ones first) sorts before that, limit is empty or from limitSQL.
func listHighscoreEntries(ctx context.Context, connection database.Querier, orderPrefix, condition, limit string,
	arguments ...any) ([]HighscoreEntry, error) {
	rows, err := connection.Query(ctx, `SELECT `+highscoreEntryColumns+`WHERE `+condition+`
		ORDER BY `+orderPrefix+` h.submitted_at DESC, h.id DESC`+limit, arguments...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (HighscoreEntry, error) {
		var entry HighscoreEntry
		err := row.Scan(&entry.ID, &entry.TeamID, &entry.SubmittedByNickname, &entry.Value, &entry.Note, &entry.Status,
			&entry.SubmittedAt, &entry.ReviewedByNickname, &entry.ReviewedAt, &entry.ReviewReason)
		return entry, err
	})
}

// loadRankingTeams reads the teams of a tournament as far as
// buildHighscoreRanking needs them: ID, label and disqualification – in the
// caller's transaction.
func loadRankingTeams(ctx context.Context, tx pgx.Tx, tournamentID int64) ([]competition.HighscoreTeam, error) {
	rows, err := tx.Query(ctx, `SELECT tt.id, `+teamLabelExpression+`, tt.is_disqualified
		FROM tournament_teams tt `+captainJoinSQL+`
		WHERE tt.tournament_id = $1`, tournamentID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (competition.HighscoreTeam, error) {
		var team competition.HighscoreTeam
		err := row.Scan(&team.ID, &team.Label, &team.IsDisqualified)
		team.Label = labelOrDeletedAccount(team.Label)
		return team, err
	})
}

// ---------- Submitting ----------

// SubmitHighscore: the captain of a team (for team size 1 the participant)
// submits a value; the orga confirms it. Any number of attempts; the
// best confirmed one counts, but at most maxOpenHighscoreEntriesPerTeam wait for the orga at a
// time. Errors in this order: ErrTournamentNotFound, those of highscoreSubmitError,
// web.FieldErrors (see HighscoreInput.parse), ErrTooManyOpenHighscoreEntries (the team
// has maxOpenHighscoreEntriesPerTeam submissions the orga has not decided on).
func (s *Store) SubmitHighscore(ctx context.Context, tournamentID, userID int64, input HighscoreInput) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock the tournament, then check who submits and whether that is allowed right now
		tournament, err := lockTournament(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		teamID, submitter, err := findHighscoreSubmitter(ctx, tx, tournamentID, userID)
		if err != nil {
			return err
		}
		if err := highscoreSubmitError(tournament, submitter, time.Now()); err != nil {
			return err
		}

		// 2. Check the input
		value, note, fieldErrors := input.parse(tournament.Version.ScoreKind)
		if len(fieldErrors) > 0 {
			return fieldErrors
		}

		// 3. Limit of open submissions; the tournament lock from step 1 serializes parallel requests
		var openEntryCount int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM tournament_highscore_entries
			WHERE tournament_id = $1 AND team_id = $2 AND status = 'submitted'`, tournamentID, teamID).
			Scan(&openEntryCount); err != nil {
			return err
		}
		if openEntryCount >= maxOpenHighscoreEntriesPerTeam {
			return ErrTooManyOpenHighscoreEntries
		}

		// 4. Save (status submitted is the column default)
		_, err = tx.Exec(ctx, `INSERT INTO tournament_highscore_entries (tournament_id, team_id, submitted_by_user_id, value, note)
			VALUES ($1, $2, $3, $4, $5)`, tournamentID, teamID, userID, value, note)
		return err
	})
}

// findHighscoreSubmitter returns the team of the user in the tournament (0 = none) and what highscoreSubmitError needs to
// know about them.
func findHighscoreSubmitter(ctx context.Context, tx pgx.Tx, tournamentID, userID int64) (int64, highscoreSubmitter, error) {
	var teamID int64
	submitter := highscoreSubmitter{isEntered: true}
	err := tx.QueryRow(ctx, `SELECT tt.id, tt.captain_user_id = $2, tt.is_disqualified
		FROM tournament_entries e JOIN tournament_teams tt ON tt.id = e.team_id
		WHERE e.tournament_id = $1 AND e.user_id = $2`, tournamentID, userID).
		Scan(&teamID, &submitter.isCaptain, &submitter.isDisqualified)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, highscoreSubmitter{}, nil
	}
	return teamID, submitter, err
}

// ---------- Interventions by the orga ----------

// lockedHighscoreEntry is a submission that was read under the tournament lock.
type lockedHighscoreEntry struct {
	id, teamID int64
	value      int64
	status     string
	teamLabel  string
}

// lockHighscoreEntry locks the tournament, then the account that reviews (lockActor), and then
// reads the submission: an account deletion clears it from the submissions while the lock waits. The submission must belong to this
// tournament (tournament_id in the query): unknown or foreign →
// ErrHighscoreEntryNotFound. Then as lockStartedTournament: cancelled →
// ErrTournamentCancelled, registration phase → ErrNotStarted.
func lockHighscoreEntry(ctx context.Context, tx pgx.Tx, tournamentID, entryID, actorUserID int64) (Tournament, lockedHighscoreEntry, lockedActor, error) {
	tournament, err := lockTournament(ctx, tx, tournamentID)
	if err != nil {
		return Tournament{}, lockedHighscoreEntry{}, lockedActor{}, err
	}
	actor, err := lockActor(ctx, tx, actorUserID)
	if err != nil {
		return Tournament{}, lockedHighscoreEntry{}, lockedActor{}, err
	}
	entry := lockedHighscoreEntry{id: entryID}
	err = tx.QueryRow(ctx, `SELECT team_id, value, status, `+teamLabelSQL("team_id")+`
		FROM tournament_highscore_entries WHERE id = $1 AND tournament_id = $2`, entryID, tournamentID).
		Scan(&entry.teamID, &entry.value, &entry.status, &entry.teamLabel)
	if errors.Is(err, pgx.ErrNoRows) {
		return Tournament{}, lockedHighscoreEntry{}, lockedActor{}, ErrHighscoreEntryNotFound
	}
	if err != nil {
		return Tournament{}, lockedHighscoreEntry{}, lockedActor{}, err
	}
	switch {
	case tournament.IsCancelled():
		return Tournament{}, lockedHighscoreEntry{}, lockedActor{}, ErrTournamentCancelled
	case tournament.IsInRegistration():
		return Tournament{}, lockedHighscoreEntry{}, lockedActor{}, ErrNotStarted
	}
	entry.teamLabel = labelOrDeletedAccount(entry.teamLabel)
	return tournament, entry, actor, nil
}

// ConfirmHighscore confirms a submitted entry of the tournament – also after the
// end time (the orga often checks only afterwards). Errors: ErrTournamentNotFound,
// ErrHighscoreEntryNotFound (also a submission of another tournament),
// ErrTournamentCancelled, ErrNotStarted, ErrHighscoreNotSubmitted (already
// confirmed or rejected). actorUserID goes into the log.
func (s *Store) ConfirmHighscore(ctx context.Context, tournamentID, entryID, actorUserID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		tournament, entry, actor, err := lockHighscoreEntry(ctx, tx, tournamentID, entryID, actorUserID)
		if err != nil {
			return err
		}
		if entry.status != competition.HighscoreSubmitted {
			return ErrHighscoreNotSubmitted
		}
		if _, err := tx.Exec(ctx, `UPDATE tournament_highscore_entries
			SET status = $2, reviewed_by_user_id = $3, reviewed_at = now(), review_reason = '' WHERE id = $1`,
			entryID, competition.HighscoreConfirmed, actor.nullableID()); err != nil {
			return err
		}
		return insertLogEntry(ctx, tx, actor, logEntryInput{TournamentID: tournament.ID, TeamID: &entry.teamID,
			Action:  logActionHighscoreConfirmed,
			Details: LogDetails{Value: &entry.value, ScoreKind: tournament.Version.ScoreKind, Team: entry.teamLabel}})
	})
}

// RejectHighscore rejects a submission of the tournament, or withdraws a confirmed value
// (afterwards "abgelehnt", no longer counts); the reason (optional,
// normalizeReason) is shown to the team with its submissions. Errors in this order:
// ErrTournamentNotFound, ErrHighscoreEntryNotFound (also foreign), ErrTournamentCancelled,
// ErrNotStarted, ErrHighscoreAlreadyRejected, ErrReasonTooLong, ErrReasonCharacters. isWithdrawal reports whether the value
// was confirmed before (the message then says "withdrawn").
func (s *Store) RejectHighscore(ctx context.Context, tournamentID, entryID int64, reason string, actorUserID int64) (isWithdrawal bool, err error) {
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		tournament, entry, actor, err := lockHighscoreEntry(ctx, tx, tournamentID, entryID, actorUserID)
		if err != nil {
			return err
		}
		if entry.status == competition.HighscoreRejected {
			return ErrHighscoreAlreadyRejected
		}
		// Only now: the page shows an error of the reason at the form of the submission, so there must be one
		reason, err := normalizeReason(reason)
		if err != nil {
			return err
		}
		isWithdrawal = entry.status == competition.HighscoreConfirmed
		if _, err := tx.Exec(ctx, `UPDATE tournament_highscore_entries
			SET status = $2, reviewed_by_user_id = $3, reviewed_at = now(), review_reason = $4 WHERE id = $1`,
			entryID, competition.HighscoreRejected, actor.nullableID(), reason); err != nil {
			return err
		}
		return insertLogEntry(ctx, tx, actor, logEntryInput{TournamentID: tournament.ID, TeamID: &entry.teamID,
			Action: logActionHighscoreRejected, Reason: reason,
			Details: LogDetails{Value: &entry.value, ScoreKind: tournament.Version.ScoreKind, Team: entry.teamLabel,
				IsWithdrawal: isWithdrawal}})
	})
	return isWithdrawal, err
}

// EnterHighscore: the orga enters a value directly for a team (immediately
// confirmed) – also after the end time and in a finished tournament; teamID 0 = no team chosen. Errors in this order:
// ErrTournamentNotFound, ErrNotHighscore, ErrTournamentCancelled, ErrNotStarted, web.FieldErrors (see
// HighscoreInput.parseForTeam), ErrTeamNotFound (not in this tournament), competition.ErrTeamDisqualified.
func (s *Store) EnterHighscore(ctx context.Context, tournamentID, teamID int64, input HighscoreInput, actorUserID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock the tournament and check it, then the input
		tournament, err := lockTournament(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		switch {
		case tournament.Version.Format != competition.FormatHighscore:
			return ErrNotHighscore
		case tournament.IsCancelled():
			return ErrTournamentCancelled
		case tournament.IsInRegistration():
			return ErrNotStarted
		}
		value, note, fieldErrors := input.parseForTeam(tournament.Version.ScoreKind, teamID)
		if len(fieldErrors) > 0 {
			return fieldErrors
		}

		// 2. Whoever acts, then the team, then save as confirmed right away – the orga has checked it itself
		actor, err := lockActor(ctx, tx, actorUserID)
		if err != nil {
			return err
		}
		team, err := findLockedTeam(ctx, tx, tournamentID, teamID)
		if err != nil {
			return err
		}
		if team.isDisqualified {
			return competition.ErrTeamDisqualified
		}
		if _, err := tx.Exec(ctx, `INSERT INTO tournament_highscore_entries
			(tournament_id, team_id, submitted_by_user_id, value, note, status, reviewed_by_user_id, reviewed_at)
			VALUES ($1, $2, $3, $4, $5, $6, $3, now())`,
			tournamentID, teamID, actor.nullableID(), value, note, competition.HighscoreConfirmed); err != nil {
			return err
		}

		// 3. Log
		return insertLogEntry(ctx, tx, actor, logEntryInput{TournamentID: tournamentID, TeamID: &teamID,
			Action:  logActionHighscoreEntered,
			Details: LogDetails{Value: &value, ScoreKind: tournament.Version.ScoreKind, Team: team.label}})
	})
}

// ---------- Automatic end ----------

// FinishExpiredHighscoreTournaments ends all running highscore tournaments
// whose end time has been reached and writes the winner (rank 1 of the
// leaderboard) into the log – without a person (actor NULL). Each tournament in
// its own transaction under its lock, so that it does not collide
// with interventions of the orga (e.g. shifting the end time). A failing tournament
// does not stop the others: its error is collected (errors.Join, with the
// tournament ID) and the loop goes on – otherwise one broken tournament would keep
// every later one running forever. Returns the number of tournaments ended and the
// collected errors; the server calls this every minute.
func (s *Store) FinishExpiredHighscoreTournaments(ctx context.Context) (int, error) {
	// 1. Find candidates (without lock – checked again below)
	rows, err := s.db.Query(ctx, `SELECT t.id FROM tournaments t
		JOIN tournament_template_versions v ON v.id = t.template_version_id
		WHERE v.format = $1 AND t.status = $2 AND t.submissions_end_at <= now()
		ORDER BY t.id`, competition.FormatHighscore, StatusRunning)
	if err != nil {
		return 0, err
	}
	tournamentIDs, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return 0, err
	}

	// 2. End each tournament; during shutdown (ctx ended) there is no point in going on
	finishedCount := 0
	var finishErrors []error
	for _, tournamentID := range tournamentIDs {
		if ctx.Err() != nil {
			finishErrors = append(finishErrors, ctx.Err())
			break
		}
		isFinished, err := s.finishExpiredHighscoreTournament(ctx, tournamentID)
		if err != nil {
			finishErrors = append(finishErrors, fmt.Errorf("tournament %d: %w", tournamentID, err))
			continue
		}
		if isFinished {
			finishedCount++
		}
	}
	return finishedCount, errors.Join(finishErrors...)
}

// finishExpiredHighscoreTournament ends a tournament if, under the
// lock, it is still running and the end time has been reached (the orga could
// have shifted it meanwhile); reports whether it was ended.
func (s *Store) finishExpiredHighscoreTournament(ctx context.Context, tournamentID int64) (bool, error) {
	isFinished := false
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock and check the condition again in the same statement (database clock)
		tournament, err := lockTournament(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE tournaments SET status = $2
			WHERE id = $1 AND status = $3 AND submissions_end_at <= now()`, tournamentID, StatusFinished, StatusRunning)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		isFinished = true

		// 2. Winner from the leaderboard for the log
		entries, err := listConfirmedHighscoreEntries(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		teams, err := loadRankingTeams(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		var details LogDetails
		if ranking := buildHighscoreRanking(entries, teams, tournament.Version.ScoreKind); len(ranking) > 0 {
			details.Winner = ranking[0].Label
			details.Value, details.ScoreKind = &ranking[0].BestValue, tournament.Version.ScoreKind
		}
		return insertLogEntry(ctx, tx, serverActor, logEntryInput{TournamentID: tournamentID, Action: logActionHighscoreFinished, Details: details})
	})
	return isFinished, err
}
