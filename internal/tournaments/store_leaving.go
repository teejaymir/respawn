// Database access for leaving a tournament in the registration phase: a person
// leaves, the captain removes a member, the orga removes a person or a team. The
// entry disappears, and with it the paid tokens (refunded); without its captain a
// team is dissolved. Who has to leave because they are no longer eligible is in
// store_eligibility.go.

package tournaments

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// ---------- Leaving ----------

// removeEntry removes an entry; if the person is captain, the whole
// team is dissolved (all entries via CASCADE, so all refunded).
// ErrNotEntered if the person is not in the tournament. It returns what changed
// for the team (TeamChange, read BEFORE deleting, because a dissolved team
// is gone afterwards): the team and, when it is dissolved, the other members.
func removeEntry(ctx context.Context, tx pgx.Tx, tournamentID, userID int64) (TeamChange, error) {
	// 1. Read team, captain and label before anything is deleted
	change := TeamChange{TournamentID: tournamentID, ActorUserID: userID, ChangedAt: time.Now()}
	var captainUserID int64
	var teamLabel string
	err := tx.QueryRow(ctx, `
		SELECT tournament_teams.id, tournament_teams.captain_user_id, `+teamLabelSQL("tournament_teams.id")+`
		FROM tournament_entries JOIN tournament_teams ON tournament_teams.id = tournament_entries.team_id
		WHERE tournament_entries.tournament_id = $1 AND tournament_entries.user_id = $2`,
		tournamentID, userID).Scan(&change.TeamID, &captainUserID, &teamLabel)
	if errors.Is(err, pgx.ErrNoRows) {
		return TeamChange{}, ErrNotEntered
	}
	if err != nil {
		return TeamChange{}, err
	}
	change.TeamName = labelOrDeletedAccount(teamLabel)

	// 2. Captain: dissolve the team; everyone else in it is affected
	if captainUserID == userID {
		change.Kind = TeamChangeDissolved
		change.AffectedUserIDs, err = otherMemberIDs(ctx, tx, change.TeamID, userID)
		if err != nil {
			return TeamChange{}, err
		}
		_, err = tx.Exec(ctx, `DELETE FROM tournament_teams WHERE id = $1`, change.TeamID)
		return change, err
	}

	// 3. Member: only the own entry goes (the leaver is not told about it)
	change.Kind = TeamChangeMemberRemoved
	change.AffectedUserIDs = []int64{userID}
	_, err = tx.Exec(ctx, `DELETE FROM tournament_entries WHERE tournament_id = $1 AND user_id = $2`, tournamentID, userID)
	return change, err
}

// otherMemberIDs returns the account IDs of all members of the team except excludedUserID,
// in the order they joined.
func otherMemberIDs(ctx context.Context, tx pgx.Tx, teamID, excludedUserID int64) ([]int64, error) {
	rows, err := tx.Query(ctx, `SELECT user_id FROM tournament_entries WHERE team_id = $1 AND user_id <> $2 ORDER BY joined_at, user_id`,
		teamID, excludedUserID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// Leave withdraws the user before the start and refunds the tokens (the
// entry disappears); if the captain leaves, the team is dissolved.
// Returns what changed for the team (TeamChange: dissolved with the other
// members, or the leaver's own removal). Errors: ErrTournamentNotFound,
// ErrRegistrationClosed, ErrNotEntered.
func (s *Store) Leave(ctx context.Context, tournamentID, userID int64) (TeamChange, error) {
	var change TeamChange
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := beginRegistration(ctx, tx, tournamentID); err != nil {
			return err
		}
		var err error
		change, err = removeEntry(ctx, tx, tournamentID, userID)
		return err
	})
	return change, err
}

// LeaveTeam is Leave for a member of a team: teamID must be the team the user is in. If the page
// offered leaving as a plain member (isMemberExpected) and the user has become captain meanwhile,
// it fails instead of dissolving the team for everybody. Errors: ErrTournamentNotFound,
// ErrTeamNotFound, ErrNotEntered (not in this team), ErrRegistrationClosed, ErrCaptainMeanwhile.
func (s *Store) LeaveTeam(ctx context.Context, tournamentID, teamID, userID int64, isMemberExpected bool) (TeamChange, error) {
	var change TeamChange
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock and check: the own team first (404), then whether leaving is still possible
		tournament, err := lockTournament(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		var isCaptain, isMember bool
		err = tx.QueryRow(ctx, `
			SELECT captain_user_id = $3, EXISTS (SELECT 1 FROM tournament_entries WHERE team_id = $1 AND user_id = $3)
			FROM tournament_teams WHERE id = $1 AND tournament_id = $2`, teamID, tournamentID, userID).Scan(&isCaptain, &isMember)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return ErrTeamNotFound
		case err != nil:
			return err
		case !isMember:
			return ErrNotEntered
		case !isRegistrationOpen(tournament):
			return ErrRegistrationClosed
		case isCaptain && isMemberExpected:
			return ErrCaptainMeanwhile
		}

		// 2. Leave
		change, err = removeEntry(ctx, tx, tournamentID, userID)
		return err
	})
	return change, err
}

// RemoveMember: the captain removes a member of their team (refunded).
// Returns the change for the hook (TeamChangeMemberRemoved, the removed member is affected).
// Errors: ErrTournamentNotFound, ErrRegistrationClosed, ErrTeamNotFound,
// ErrNotCaptain, ErrCannotRemoveSelf, ErrNotEntered (not in this team).
func (s *Store) RemoveMember(ctx context.Context, tournamentID, teamID, captainID, userID int64) (TeamChange, error) {
	var change TeamChange
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := beginRegistration(ctx, tx, tournamentID); err != nil {
			return err
		}
		if err := checkCaptainOfTeam(ctx, tx, tournamentID, teamID, captainID); err != nil {
			return err
		}
		if userID == captainID {
			return ErrCannotRemoveSelf
		}
		var teamLabel string
		if err := tx.QueryRow(ctx, `SELECT `+teamLabelSQL("$1::bigint"), teamID).Scan(&teamLabel); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM tournament_entries WHERE team_id = $1 AND user_id = $2`, teamID, userID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotEntered
		}
		change = TeamChange{Kind: TeamChangeMemberRemoved, TournamentID: tournamentID, TeamID: teamID,
			TeamName: labelOrDeletedAccount(teamLabel), AffectedUserIDs: []int64{userID}, ActorUserID: captainID, ChangedAt: time.Now()}
		return nil
	})
	return change, err
}

// ---------- Removal by the orga ----------

// RemoveTeam: the orga removes a team in the registration phase (all refunded).
// Errors: ErrTournamentNotFound, ErrAlreadyStarted, ErrTeamNotFound.
// actorUserID goes into the log.
func (s *Store) RemoveTeam(ctx context.Context, tournamentID, teamID, actorUserID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock the tournament and whoever acts
		tournament, actor, err := lockForRemoval(ctx, tx, tournamentID, actorUserID)
		if err != nil {
			return err
		}

		// 2. Read the label before deleting – afterwards the team no longer exists
		var teamLabel string
		err = tx.QueryRow(ctx, `SELECT `+teamLabelSQL("$1::bigint")+` FROM tournament_teams WHERE id = $1 AND tournament_id = $2`,
			teamID, tournamentID).Scan(&teamLabel)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTeamNotFound
		}
		if err != nil {
			return err
		}
		teamLabel = labelOrDeletedAccount(teamLabel)

		// 3. Delete and log; team_id stays empty: the reference to the deleted team would point nowhere
		if _, err := tx.Exec(ctx, `DELETE FROM tournament_teams WHERE id = $1`, teamID); err != nil {
			return err
		}
		return insertLogEntry(ctx, tx, actor, logEntryInput{TournamentID: tournamentID,
			Action:  logActionTeamRemoved,
			Details: LogDetails{Team: teamLabel, IsSinglePlayer: tournament.Version.TeamSize == 1}})
	})
}

// RemoveEntry: the orga removes a person in the registration phase (refunded;
// captain → team dissolved). Errors: ErrTournamentNotFound, ErrAlreadyStarted,
// ErrNotEntered. actorUserID goes into the log.
func (s *Store) RemoveEntry(ctx context.Context, tournamentID, userID, actorUserID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		tournament, actor, err := lockForRemoval(ctx, tx, tournamentID, actorUserID)
		if err != nil {
			return err
		}
		return removeEntryWithLog(ctx, tx, actor, tournament, userID, false)
	})
}

// lockForRemoval locks the tournament for a removal by the orga and then the account of the orga (lockActor).
// Errors: ErrTournamentNotFound, ErrAlreadyStarted (no longer in the registration phase).
func lockForRemoval(ctx context.Context, tx pgx.Tx, tournamentID, actorUserID int64) (tournament Tournament, actor lockedActor, err error) {
	tournament, err = lockTournament(ctx, tx, tournamentID)
	if err != nil {
		return Tournament{}, lockedActor{}, err
	}
	if tournament.Status != StatusRegistration {
		return Tournament{}, lockedActor{}, ErrAlreadyStarted
	}
	actor, err = lockActor(ctx, tx, actorUserID)
	return tournament, actor, err
}

// removeEntryWithLog removes a person from a tournament (removeEntry) and logs who did it; ErrNotEntered if the person
// is not in it. isNotEligible: the log says that they may no longer take part, instead of a removal by hand. Call it
// with the tournament locked.
func removeEntryWithLog(ctx context.Context, tx pgx.Tx, actor lockedActor, tournament Tournament, userID int64, isNotEligible bool) error {
	// 1. Read beforehand for the log: nickname, team and whether captain
	var nickname, teamLabel string
	var teamID int64
	var isCaptain bool
	err := tx.QueryRow(ctx, `
		SELECT COALESCE(u.nickname, ''), tt.id, `+teamLabelSQL("e.team_id")+`, tt.captain_user_id = e.user_id
		FROM tournament_entries e
		JOIN tournament_teams tt ON tt.id = e.team_id
		LEFT JOIN users u ON u.id = e.user_id
		WHERE e.tournament_id = $1 AND e.user_id = $2`, tournament.ID, userID).Scan(&nickname, &teamID, &teamLabel, &isCaptain)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotEntered
	}
	if err != nil {
		return err
	}

	// 2. Remove and log
	if _, err := removeEntry(ctx, tx, tournament.ID, userID); err != nil {
		return err
	}
	logEntry := logEntryInput{TournamentID: tournament.ID, Action: logActionEntryRemoved,
		Details: LogDetails{Nickname: nickname, Team: labelOrDeletedAccount(teamLabel), IsCaptain: isCaptain,
			IsSinglePlayer: tournament.Version.TeamSize == 1, IsNotEligible: isNotEligible}}
	// The team only stays in the log if it still exists (a captain's removal dissolves it)
	if tournament.Version.TeamSize > 1 && !isCaptain {
		logEntry.TeamID = &teamID
	}
	return insertLogEntry(ctx, tx, actor, logEntry)
}
