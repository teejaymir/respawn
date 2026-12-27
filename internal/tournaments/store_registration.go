// Database access for registration: entries, founding teams, joining,
// paying tokens – in transactions with the lock order from store.go. The entries
// by the orga are in store_orga_entries.go, leaving and removing in store_leaving.go.

package tournaments

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/attendance"
	"respawn/internal/database"
)

// ---------- Registration ----------

// registrationContext is what every registration checks: the locked tournament and the event.
type registrationContext struct {
	tournament Tournament
	event      EventInfo
}

// beginRegistration locks the tournament, checks that registration is open
// (status registration and start time not reached), and reads the event.
func beginRegistration(ctx context.Context, tx pgx.Tx, tournamentID int64) (registrationContext, error) {
	tournament, err := lockTournament(ctx, tx, tournamentID)
	if err != nil {
		return registrationContext{}, err
	}
	if !isRegistrationOpen(tournament) {
		return registrationContext{}, ErrRegistrationClosed
	}
	event, err := getEventInfo(ctx, tx, tournament.EventID)
	return registrationContext{tournament: tournament, event: event}, err
}

// checkCanEnter checks for a new entry: eligible, not yet in the
// tournament, enough free tokens. The registration row in the event is locked so that
// concurrent registrations in several tournaments do not overdraw the budget; account,
// entry and spent tokens are read after that, so that a change during the wait counts.
// The event is read before (beginRegistration and the like), so a change of its settings
// during the wait does not count here: the entry then stands as if it had come first. If
// the event stops letting orga take part, RemoveIneligibleOrga waits for the tournament
// and removes the entry again, as long as the tournament is in the registration phase.
// A blocked account counts as not eligible: it cannot register itself, and the
// orga must not enter it either (the searches of the orga do not offer it).
func checkCanEnter(ctx context.Context, tx pgx.Tx, registration registrationContext, userID int64) error {
	// 1. Lock the registration in the event
	var attendeeStatus string
	err := tx.QueryRow(ctx, `SELECT status FROM event_attendees WHERE event_id = $1 AND user_id = $2 FOR UPDATE`,
		registration.event.ID, userID).Scan(&attendeeStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotEligible
	}
	if err != nil {
		return err
	}

	// 2. Read and check the rest
	var isActive, isEntered bool
	var spentTokens int
	err = tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM users WHERE id = $2 AND is_active),
			EXISTS (SELECT 1 FROM tournament_entries WHERE tournament_id = $1 AND user_id = $2),
			`+spentTokensSQL("$3", "$2"),
		registration.tournament.ID, userID, registration.event.ID).Scan(&isActive, &isEntered, &spentTokens)
	if err != nil {
		return err
	}
	if !isActive || !attendance.IsEligibleForTournament(attendeeStatus, registration.event.CanOrgaJoin) {
		return ErrNotEligible
	}
	if isEntered {
		return ErrAlreadyEntered
	}
	if registration.event.MaxTournamentTokens-spentTokens < registration.tournament.TokenCost {
		return ErrNotEnoughTokens
	}
	return nil
}

// insertEntry adds the user with the tournament costs to a team.
func insertEntry(ctx context.Context, tx pgx.Tx, registration registrationContext, teamID, userID int64) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO tournament_entries (tournament_id, team_id, event_id, user_id, tokens_paid)
		VALUES ($1, $2, $3, $4, $5)`,
		registration.tournament.ID, teamID, registration.event.ID, userID, registration.tournament.TokenCost)
	return err
}

// createTeamWithCaptain creates a team (name and password empty for size 1),
// adds the captain and returns the ID of the team.
func createTeamWithCaptain(ctx context.Context, tx pgx.Tx, registration registrationContext, userID int64, name, joinPassword string) (int64, error) {
	if registration.tournament.TeamCount >= registration.tournament.MaxTeams {
		return 0, ErrTournamentFull
	}
	var teamID int64
	err := tx.QueryRow(ctx, `
		INSERT INTO tournament_teams (tournament_id, name, captain_user_id, join_password) VALUES ($1, $2, $3, $4) RETURNING id`,
		registration.tournament.ID, name, userID, joinPassword).Scan(&teamID)
	if database.IsUniqueViolation(err, "tournament_teams_name_key") {
		return 0, ErrTeamNameTaken
	}
	if err != nil {
		return 0, err
	}
	return teamID, insertEntry(ctx, tx, registration, teamID, userID)
}

// Register registers a user for a tournament with team size 1 (own
// one-person team) and books the tokens. Errors: ErrTournamentNotFound,
// ErrRegistrationClosed, ErrWrongTeamSize, ErrNotEligible, ErrAlreadyEntered,
// ErrNotEnoughTokens, ErrTournamentFull.
func (s *Store) Register(ctx context.Context, tournamentID, userID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		registration, err := beginRegistration(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		if registration.tournament.Version.TeamSize != 1 {
			return ErrWrongTeamSize
		}
		if err := checkCanEnter(ctx, tx, registration, userID); err != nil {
			return err
		}
		_, err = createTeamWithCaptain(ctx, tx, registration, userID, "", "")
		return err
	})
}

// FoundTeam founds a team (team size > 1) with the user as captain, books
// their tokens and creates the team password for joining. Returns the ID and
// password of the team. Errors as Register, plus ErrInvalidTeamName and ErrTeamNameTaken.
func (s *Store) FoundTeam(ctx context.Context, tournamentID, userID int64, name string) (teamID int64, joinPassword string, err error) {
	name, err = normalizeTeamName(name)
	if err != nil {
		return 0, "", err
	}
	joinPassword, err = GenerateTeamPassword()
	if err != nil {
		return 0, "", err
	}
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		registration, err := beginRegistration(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		if registration.tournament.Version.TeamSize == 1 {
			return ErrWrongTeamSize
		}
		if err := checkCanEnter(ctx, tx, registration, userID); err != nil {
			return err
		}
		teamID, err = createTeamWithCaptain(ctx, tx, registration, userID, name, joinPassword)
		return err
	})
	if err != nil {
		return 0, "", err
	}
	return teamID, joinPassword, nil
}

// ---------- Joining and the captain ----------

// JoinTeam adds the user to an open team and books their tokens
// (even if the maximum number of teams is reached). Errors as Register
// (except ErrTournamentFull), plus ErrTeamNotFound, ErrWrongTeamPassword and
// ErrTeamFull. The password is compared before the other checks (except
// "Anmeldung offen" and "Team existiert"), so that without the password nothing about the
// team or the own eligibility is revealed.
func (s *Store) JoinTeam(ctx context.Context, tournamentID, teamID, userID int64, password string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		registration, err := beginRegistration(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		if registration.tournament.Version.TeamSize == 1 {
			return ErrWrongTeamSize
		}
		var memberCount int
		var joinPassword string
		err = tx.QueryRow(ctx, `
			SELECT (SELECT count(*) FROM tournament_entries WHERE team_id = tournament_teams.id), join_password
			FROM tournament_teams WHERE id = $1 AND tournament_id = $2`, teamID, tournamentID).Scan(&memberCount, &joinPassword)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTeamNotFound
		}
		if err != nil {
			return err
		}
		if !isTeamPasswordCorrect(joinPassword, password) {
			return ErrWrongTeamPassword
		}
		if err := checkCanEnter(ctx, tx, registration, userID); err != nil {
			return err
		}
		if memberCount >= registration.tournament.Version.TeamSize {
			return ErrTeamFull
		}
		return insertEntry(ctx, tx, registration, teamID, userID)
	})
}

// checkCaptainOfTeam locks the team of the tournament and checks that captainID
// is its captain. Errors: ErrTeamNotFound (not a team of this tournament), ErrNotCaptain.
func checkCaptainOfTeam(ctx context.Context, tx pgx.Tx, tournamentID, teamID, captainID int64) error {
	var captainUserID int64
	err := tx.QueryRow(ctx, `SELECT captain_user_id FROM tournament_teams WHERE id = $1 AND tournament_id = $2 FOR UPDATE`,
		teamID, tournamentID).Scan(&captainUserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrTeamNotFound
	}
	if err != nil {
		return err
	}
	if captainUserID != captainID {
		return ErrNotCaptain
	}
	return nil
}

// RegenerateTeamPassword: the captain creates a new team password (the
// old one no longer applies; members stay) and gets it back. Only in
// the registration phase. Errors: ErrTournamentNotFound, ErrRegistrationClosed,
// ErrWrongTeamSize, ErrTeamNotFound, ErrNotCaptain.
func (s *Store) RegenerateTeamPassword(ctx context.Context, tournamentID, teamID, captainID int64) (string, error) {
	joinPassword, err := GenerateTeamPassword()
	if err != nil {
		return "", err
	}
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		registration, err := beginRegistration(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		if registration.tournament.Version.TeamSize == 1 {
			return ErrWrongTeamSize
		}
		if err := checkCaptainOfTeam(ctx, tx, tournamentID, teamID, captainID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE tournament_teams SET join_password = $1 WHERE id = $2`, joinPassword, teamID)
		return err
	})
	if err != nil {
		return "", err
	}
	return joinPassword, nil
}

// HandOverCaptain: the captain makes another member of their team the captain
// (before the start, team size > 1). Handing over to oneself changes nothing: no
// log entry and an empty TeamChange (Kind ""), which the service does not report.
// The log entry names the captain as actor, like ChangeCaptain does for the orga.
// Errors: ErrTournamentNotFound, ErrRegistrationClosed, ErrWrongTeamSize, ErrTeamNotFound,
// ErrNotCaptain, ErrNotEntered (the new captain is not in this team).
func (s *Store) HandOverCaptain(ctx context.Context, tournamentID, teamID, captainUserID, newCaptainUserID int64) (TeamChange, error) {
	var change TeamChange
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Registration open, caller is the captain (a foreign team is 404 before the team size counts), team size > 1
		registration, err := beginRegistration(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		if err := checkCaptainOfTeam(ctx, tx, tournamentID, teamID, captainUserID); err != nil {
			return err
		}
		if registration.tournament.Version.TeamSize == 1 {
			return ErrWrongTeamSize
		}

		// 2. Nothing to do for oneself; otherwise the new captain must be a member (ErrNotEntered)
		if newCaptainUserID == captainUserID {
			return nil
		}
		nickname, actor, err := lockNewCaptain(ctx, tx, teamID, newCaptainUserID, captainUserID)
		if err != nil {
			return err
		}

		// 3. Hand over and log (the team label is read before the change: it
		// may be built from the captain's nickname)
		var teamLabel string
		if err := tx.QueryRow(ctx, `SELECT `+teamLabelSQL("$1::bigint"), teamID).Scan(&teamLabel); err != nil {
			return err
		}
		teamLabel = labelOrDeletedAccount(teamLabel)
		if _, err := tx.Exec(ctx, `UPDATE tournament_teams SET captain_user_id = $2 WHERE id = $1`, teamID, newCaptainUserID); err != nil {
			return err
		}
		if err := insertLogEntry(ctx, tx, actor, logEntryInput{TournamentID: tournamentID, TeamID: &teamID,
			Action: logActionCaptainChanged, Details: LogDetails{Nickname: nickname, Team: teamLabel}}); err != nil {
			return err
		}
		change = TeamChange{Kind: TeamChangeCaptainAssigned, TournamentID: tournamentID, TeamID: teamID, TeamName: teamLabel,
			AffectedUserIDs: []int64{newCaptainUserID}, ActorUserID: captainUserID, ChangedAt: time.Now()}
		return nil
	})
	return change, err
}
