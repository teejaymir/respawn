// Database access for tournaments in an event: create, change, read, delete
// (Store in store.go).

package tournaments

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
	"respawn/internal/tournaments/competition"
)

// ---------- Tournaments ----------

// tournamentColumns are the columns of a Tournament (alias t, version v, author u).
const tournamentColumns = `t.id, t.event_id, t.name, t.starts_at, t.max_teams, t.token_cost, t.status,
	(SELECT count(*) FROM tournament_teams WHERE tournament_id = t.id), COALESCE(t.swiss_round_count, 0),
	t.submissions_end_at, t.round_minutes, t.changeover_minutes, ` + versionColumns

// tournamentFrom is the FROM for tournamentColumns.
const tournamentFrom = ` FROM tournaments t
	JOIN tournament_template_versions v ON v.id = t.template_version_id
	LEFT JOIN users u ON u.id = v.created_by `

// tournamentTargets returns the scan targets for tournamentColumns.
func tournamentTargets(tournament *Tournament) []any {
	return append([]any{&tournament.ID, &tournament.EventID, &tournament.Name, &tournament.StartsAt,
		&tournament.MaxTeams, &tournament.TokenCost, &tournament.Status, &tournament.TeamCount,
		&tournament.SwissRoundCount, &tournament.SubmissionsEndAt,
		&tournament.RoundMinutesOverride, &tournament.ChangeoverMinutes},
		versionTargets(&tournament.Version)...)
}

// ListTournaments returns the tournaments of an event by start time.
func (s *Store) ListTournaments(ctx context.Context, eventID int64) ([]Tournament, error) {
	return collectTournaments(s.db.Query(ctx, `SELECT `+tournamentColumns+tournamentFrom+`
		WHERE t.event_id = $1 ORDER BY t.starts_at, t.id`, eventID))
}

// ListEnteredTournaments returns the tournaments of the event in which the user has an entry
// (cancelled ones left out): running first, then those in registration (a drawn tournament counts
// as one – it looks like closed registration to the participants), then finished ones, each by start.
// Only the user's own entries are read, so nobody learns about other people's tournaments.
func (s *Store) ListEnteredTournaments(ctx context.Context, eventID, userID int64) ([]Tournament, error) {
	return collectTournaments(s.db.Query(ctx, `SELECT `+tournamentColumns+tournamentFrom+`
		WHERE t.event_id = $1 AND t.status <> 'cancelled'
			AND EXISTS (SELECT 1 FROM tournament_entries e WHERE e.tournament_id = t.id AND e.user_id = $2)
		ORDER BY array_position(ARRAY['running', 'registration', 'finished'],
			CASE WHEN t.status = 'drawn' THEN 'registration' ELSE t.status END), t.starts_at, t.id`,
		eventID, userID))
}

// collectTournaments reads rows with tournamentColumns (pass the result of Query directly).
func collectTournaments(rows pgx.Rows, err error) ([]Tournament, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tournaments []Tournament
	for rows.Next() {
		var tournament Tournament
		if err := rows.Scan(tournamentTargets(&tournament)...); err != nil {
			return nil, err
		}
		tournaments = append(tournaments, tournament)
	}
	return tournaments, rows.Err()
}

// GetTournament returns a tournament with version; ErrTournamentNotFound.
func (s *Store) GetTournament(ctx context.Context, tournamentID int64) (Tournament, error) {
	return getTournament(ctx, s.db, tournamentID)
}

// GetTournamentOfEvent is GetTournament for an address under an event: a tournament of another event is
// not found, otherwise it could be edited through that event. Transactions need not check it again, a
// tournament never changes its event.
func (s *Store) GetTournamentOfEvent(ctx context.Context, eventID, tournamentID int64) (Tournament, error) {
	return scanTournament(s.db.QueryRow(ctx, `SELECT `+tournamentColumns+tournamentFrom+`WHERE t.id = $1 AND t.event_id = $2`,
		tournamentID, eventID))
}

// getTournament reads a tournament with its version; ErrTournamentNotFound. For a change use lockTournament.
func getTournament(ctx context.Context, connection database.Querier, tournamentID int64) (Tournament, error) {
	return scanTournament(connection.QueryRow(ctx, `SELECT `+tournamentColumns+tournamentFrom+`WHERE t.id = $1`, tournamentID))
}

// scanTournament reads the one row with tournamentColumns; ErrTournamentNotFound if there is none.
func scanTournament(row pgx.Row) (Tournament, error) {
	var tournament Tournament
	err := row.Scan(tournamentTargets(&tournament)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return Tournament{}, ErrTournamentNotFound
	}
	return tournament, err
}

// lockTournament locks the tournament row until the end of the transaction and reads the tournament
// after that, in a statement of its own: a statement that had to wait for the lock would still count
// the teams as they were before the wait (one place given away twice) and would not find the
// tournament at all if its version changed meanwhile.
func lockTournament(ctx context.Context, tx pgx.Tx, tournamentID int64) (Tournament, error) {
	if _, err := tx.Exec(ctx, `SELECT 1 FROM tournaments WHERE id = $1 FOR UPDATE`, tournamentID); err != nil {
		return Tournament{}, err
	}
	return getTournament(ctx, tx, tournamentID)
}

// checkStartInEvent checks that startsAt lies within the period of the event (bounds
// included); submissionMinutes > 0 (highscore) additionally requires that
// the end of submitting (startsAt + submissionMinutes) also lies in the event –
// otherwise ErrSubmissionsEndOutsideEvent.
func checkStartInEvent(ctx context.Context, tx pgx.Tx, eventID int64, startsAt time.Time, submissionMinutes int) error {
	event, err := getEventInfo(ctx, tx, eventID)
	if err != nil {
		return err
	}
	if startsAt.Before(event.StartsAt) || startsAt.After(event.EndsAt) {
		return ErrStartOutsideEvent
	}
	if submissionMinutes > 0 && startsAt.Add(time.Duration(submissionMinutes)*time.Minute).After(event.EndsAt) {
		return ErrSubmissionsEndOutsideEvent
	}
	return nil
}

// highscoreMinutes returns the submission duration of a version for highscore, otherwise
// 0 (for checkStartInEvent: other modes have no fixed end).
func highscoreMinutes(version TemplateVersion) int {
	if version.Format != competition.FormatHighscore {
		return 0
	}
	return version.SubmissionMinutes
}

// referenceError translates the error of a statement that writes what a tournament refers to: an event or template
// version that was deleted since it was chosen or checked is reported like one that does not exist.
func referenceError(err error) error {
	if !database.IsForeignKeyViolation(err) {
		return err
	}
	switch database.ViolatedConstraintName(err) {
	case "tournaments_event_id_fkey":
		return ErrEventNotFound
	case "tournaments_template_version_id_fkey":
		return ErrTemplateVersionNotFound
	}
	return err
}

// CreateTournament creates a tournament (check input beforehand with Validate) and
// returns its ID. Errors: ErrEventNotFound, ErrTemplateVersionNotFound, ErrStartOutsideEvent.
func (s *Store) CreateTournament(ctx context.Context, eventID int64, input TournamentInput) (int64, error) {
	var tournamentID int64
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// The version is needed for the end of a highscore tournament.
		version, err := getTemplateVersion(ctx, tx, input.TemplateVersionID)
		if err != nil {
			return err
		}
		if err := checkStartInEvent(ctx, tx, eventID, *input.StartsAt, highscoreMinutes(version)); err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `
			INSERT INTO tournaments (event_id, template_version_id, name, starts_at, max_teams, token_cost)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
			eventID, input.TemplateVersionID, input.Name, *input.StartsAt, *input.MaxTeams, *input.TokenCost).Scan(&tournamentID)
		return referenceError(err)
	})
	return tournamentID, err
}

// checkVersionChange checks that the tournament may switch to newVersion: with existing teams neither the
// team size (ErrTeamSizeLocked) nor the mode (ErrFormatLocked) changes – whoever registered chose this mode
// (number and kind of matches), that must not change silently. Without teams there is nothing to lose.
func checkVersionChange(tournament Tournament, newVersion TemplateVersion) error {
	if tournament.TeamCount == 0 {
		return nil
	}
	if newVersion.TeamSize != tournament.Version.TeamSize {
		return ErrTeamSizeLocked
	}
	if newVersion.Format != tournament.Version.Format {
		return ErrFormatLocked
	}
	return nil
}

// UpdateTournament changes a tournament in the registration phase (input checked),
// including the template version. Errors: ErrTournamentNotFound, ErrAlreadyStarted,
// ErrTemplateVersionNotFound, ErrTeamSizeLocked or ErrFormatLocked (other
// team size or other mode with existing teams), ErrMaxTeamsBelowTeamCount (fewer
// places than registered teams), ErrTokenCostLocked (other token cost with existing
// teams), ErrStartOutsideEvent. actorUserID goes into the
// log; if only the version changes, the entry is called "version_upgraded".
func (s *Store) UpdateTournament(ctx context.Context, tournamentID int64, input TournamentInput, actorUserID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		tournament, err := lockTournament(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		if tournament.Status != StatusRegistration {
			return ErrAlreadyStarted
		}
		actor, err := lockActor(ctx, tx, actorUserID)
		if err != nil {
			return err
		}
		newVersion, err := getTemplateVersion(ctx, tx, input.TemplateVersionID)
		if err != nil {
			return err
		}
		if err := checkVersionChange(tournament, newVersion); err != nil {
			return err
		}
		// The registered teams keep their places: Start takes all of them, so fewer
		// places than teams would only show "10/8" and still build a bracket of 10.
		if *input.MaxTeams < tournament.TeamCount {
			return ErrMaxTeamsBelowTeamCount
		}
		// Registered members have paid tokens_paid at the current cost; another
		// cost would let later members pay differently for the same tournament.
		if *input.TokenCost != tournament.TokenCost && tournament.TeamCount > 0 {
			return ErrTokenCostLocked
		}
		if err := checkStartInEvent(ctx, tx, tournament.EventID, *input.StartsAt, highscoreMinutes(newVersion)); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE tournaments SET template_version_id = $2, name = $3, starts_at = $4, max_teams = $5, token_cost = $6
			WHERE id = $1`, tournamentID, input.TemplateVersionID, input.Name, *input.StartsAt, *input.MaxTeams, *input.TokenCost)
		if err != nil {
			return referenceError(err)
		}

		// Log: name a pure switch to another version separately
		logEntry := logEntryInput{TournamentID: tournamentID, Action: logActionEdited}
		isOnlyVersionChanged := newVersion.ID != tournament.Version.ID && input.Name == tournament.Name &&
			input.StartsAt.Equal(tournament.StartsAt) && *input.MaxTeams == tournament.MaxTeams && *input.TokenCost == tournament.TokenCost
		if isOnlyVersionChanged {
			logEntry.Action = logActionVersionUpgraded
			logEntry.Details.Version = newVersion.Version
		}
		return insertLogEntry(ctx, tx, actor, logEntry)
	})
}

// UpgradeTournament switches a tournament in the registration phase to the newest version of its template
// and returns the number of that version. Only the version changes: everything else stays as it is saved
// now, not as the caller read it before. Errors: ErrTournamentNotFound, ErrNoNewerVersion,
// ErrAlreadyStarted, ErrTeamSizeLocked, ErrFormatLocked, ErrStartOutsideEvent, ErrSubmissionsEndOutsideEvent.
// actorUserID goes into the log.
func (s *Store) UpgradeTournament(ctx context.Context, tournamentID, actorUserID int64) (int, error) {
	var newVersion TemplateVersion
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock, find the newest version
		tournament, err := lockTournament(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		newVersion, err = scanVersion(tx.QueryRow(ctx, versionSQL+latestOfTemplate, tournament.Version.TemplateID), ErrTemplateNotFound)
		if err != nil {
			return err
		}
		if newVersion.Version <= tournament.Version.Version {
			return ErrNoNewerVersion
		}

		// 2. Check as when saving the form (UpdateTournament)
		if tournament.Status != StatusRegistration {
			return ErrAlreadyStarted
		}
		if err := checkVersionChange(tournament, newVersion); err != nil {
			return err
		}
		if err := checkStartInEvent(ctx, tx, tournament.EventID, tournament.StartsAt, highscoreMinutes(newVersion)); err != nil {
			return err
		}

		// 3. Lock whoever acts, switch and log
		actor, err := lockActor(ctx, tx, actorUserID)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE tournaments SET template_version_id = $2 WHERE id = $1`, tournamentID, newVersion.ID); err != nil {
			return referenceError(err)
		}
		return insertLogEntry(ctx, tx, actor, logEntryInput{TournamentID: tournamentID, Action: logActionVersionUpgraded, Details: LogDetails{Version: newVersion.Version}})
	})
	return newVersion.Version, err
}

// DeleteTournament deletes a tournament in the registration phase, a drawn one (the
// bracket goes with it) or a cancelled one; teams, entries, matches and log disappear
// via CASCADE – so all tokens are refunded. Errors: ErrTournamentNotFound,
// ErrAlreadyStarted (running or finished – cancel first).
func (s *Store) DeleteTournament(ctx context.Context, tournamentID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		tournament, err := lockTournament(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		if !tournament.IsInRegistration() && !tournament.IsDrawn() && !tournament.IsCancelled() {
			return ErrAlreadyStarted
		}
		_, err = tx.Exec(ctx, `DELETE FROM tournaments WHERE id = $1`, tournamentID)
		return err
	})
}
