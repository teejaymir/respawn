// Database access for entries by the orga: a person or a new team, also after the start time. The rules are those of
// the registration (store_registration.go).

package tournaments

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// beginOrgaEntry locks the tournament for an entry by the orga (EnterParticipant, CreateTeam) and
// reads the event. Like beginRegistration, but the start time does not count: the orga may still
// enter someone at the desk after it, as long as the tournament has not been started.
// Started or cancelled → ErrAlreadyStarted.
func beginOrgaEntry(ctx context.Context, tx pgx.Tx, tournamentID int64) (registrationContext, error) {
	tournament, err := lockTournament(ctx, tx, tournamentID)
	if err != nil {
		return registrationContext{}, err
	}
	if tournament.Status != StatusRegistration {
		return registrationContext{}, ErrAlreadyStarted
	}
	event, err := getEventInfo(ctx, tx, tournament.EventID)
	return registrationContext{tournament: tournament, event: event}, err
}

// EnterParticipant: the orga enters a person in a tournament with team size 1 (own
// one-person team) and books their tokens – for someone at the orga desk without a device.
// Same rules as Register, but also after the start time as long as the tournament has not
// started. Errors: ErrTournamentNotFound, ErrAlreadyStarted, ErrWrongTeamSize, ErrNotEligible,
// ErrAlreadyEntered, ErrNotEnoughTokens, ErrTournamentFull. actorUserID goes into the log.
func (s *Store) EnterParticipant(ctx context.Context, tournamentID, userID, actorUserID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock and check
		registration, err := beginOrgaEntry(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		if registration.tournament.Version.TeamSize != 1 {
			return ErrWrongTeamSize
		}
		if err := checkCanEnter(ctx, tx, registration, userID); err != nil {
			return err
		}
		// 2. Lock whoever acts, enter and log
		actor, err := lockActor(ctx, tx, actorUserID)
		if err != nil {
			return err
		}
		teamID, err := createTeamWithCaptain(ctx, tx, registration, userID, "", "")
		if err != nil {
			return err
		}
		nickname, err := nicknameOfTeamMember(ctx, tx, teamID, userID)
		if err != nil {
			return err
		}
		return insertLogEntry(ctx, tx, actor, logEntryInput{TournamentID: tournamentID, TeamID: &teamID,
			Action: logActionTeamCreated, Details: LogDetails{Nickname: nickname, IsSinglePlayer: true}})
	})
}

// CreateTeam: the orga creates a team (team size > 1) with the chosen captain, books the
// captain's tokens and creates the team password – for a team that forms at the orga desk. The
// orga then adds the further members on the team page (AddMember). Same rules as FoundTeam, but
// also after the start time as long as the tournament has not started. Returns the ID of the team.
// Errors: ErrInvalidTeamName, ErrTournamentNotFound, ErrAlreadyStarted, ErrWrongTeamSize,
// ErrNotEligible, ErrAlreadyEntered, ErrNotEnoughTokens, ErrTournamentFull, ErrTeamNameTaken.
// actorUserID goes into the log.
func (s *Store) CreateTeam(ctx context.Context, tournamentID, captainUserID int64, name string, actorUserID int64) (int64, error) {
	name, err := normalizeTeamName(name)
	if err != nil {
		return 0, err
	}
	joinPassword, err := GenerateTeamPassword()
	if err != nil {
		return 0, err
	}
	var teamID int64
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock and check
		registration, err := beginOrgaEntry(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		if registration.tournament.Version.TeamSize == 1 {
			return ErrWrongTeamSize
		}
		if err := checkCanEnter(ctx, tx, registration, captainUserID); err != nil {
			return err
		}
		// 2. Lock whoever acts, create and log
		actor, err := lockActor(ctx, tx, actorUserID)
		if err != nil {
			return err
		}
		if teamID, err = createTeamWithCaptain(ctx, tx, registration, captainUserID, name, joinPassword); err != nil {
			return err
		}
		nickname, err := nicknameOfTeamMember(ctx, tx, teamID, captainUserID)
		if err != nil {
			return err
		}
		return insertLogEntry(ctx, tx, actor, logEntryInput{TournamentID: tournamentID, TeamID: &teamID,
			Action: logActionTeamCreated, Details: LogDetails{Nickname: nickname, Team: name}})
	})
	if err != nil {
		return 0, err
	}
	return teamID, nil
}
