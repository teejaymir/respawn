// The service for what participants do themselves before the start: enter alone, found a team, join one, leave, and as
// captain manage the team. Changes others should hear about fire the hook TeamChanged, and changes of teams are limited
// per account (countTeamChange).

package tournaments

import (
	"context"

	"respawn/internal/ratelimit"
)

// Register enters an account in a tournament with team size 1; for the errors see Store.Register.
func (s *Service) Register(ctx context.Context, tournamentID, userID int64) error {
	return s.store.Register(ctx, tournamentID, userID)
}

// countTeamChange makes a change of a team, unless the account has used up its changes (ErrTooManyTeamChanges). It is
// counted before, so that parallel requests cannot all slip past the limit, and taken back if change fails or reports
// that nothing changed.
func (s *Service) countTeamChange(userID int64, change func() (isChanged bool, err error)) error {
	key := ratelimit.UserKey(userID)
	if !s.teamChangeLimiter.Allow(key) {
		return ErrTooManyTeamChanges
	}
	isChanged, err := change()
	if err != nil || !isChanged {
		s.teamChangeLimiter.Release(key)
	}
	return err
}

// FoundTeam founds a team with the account as captain and returns its ID and password; ErrTooManyTeamChanges, for the
// other errors see Store.FoundTeam.
func (s *Service) FoundTeam(ctx context.Context, tournamentID, userID int64, name string) (teamID int64, joinPassword string, err error) {
	err = s.countTeamChange(userID, func() (bool, error) {
		var err error
		teamID, joinPassword, err = s.store.FoundTeam(ctx, tournamentID, userID, name)
		return true, err
	})
	return teamID, joinPassword, err
}

// JoinTeam adds the account to a team if the team password is right; ErrTooManyTeamChanges, for the other errors see
// Store.JoinTeam.
func (s *Service) JoinTeam(ctx context.Context, tournamentID, teamID, userID int64, password string) error {
	return s.countTeamChange(userID, func() (bool, error) {
		return true, s.store.JoinTeam(ctx, tournamentID, teamID, userID, password)
	})
}

// RegenerateTeamPassword gives the team of a captain a new password; for the errors see Store.RegenerateTeamPassword.
func (s *Service) RegenerateTeamPassword(ctx context.Context, tournamentID, teamID, captainUserID int64) (string, error) {
	return s.store.RegenerateTeamPassword(ctx, tournamentID, teamID, captainUserID)
}

// Leave withdraws an account and refunds its tokens. If it is the captain, the team is dissolved and the other members
// hear about it; a member who leaves tells nobody. For the errors see Store.Leave.
func (s *Service) Leave(ctx context.Context, tournamentID, userID int64) error {
	change, err := s.store.Leave(ctx, tournamentID, userID)
	if err == nil {
		s.reportDissolution(ctx, change)
	}
	return err
}

// LeaveTeam is Leave for the member of a team; isDissolved reports whether the team is gone with its captain. With
// isMemberExpected a captain does not leave (ErrCaptainMeanwhile). For the errors see Store.LeaveTeam.
//
// Dissolving counts as a change of teams, because the members hear about it, but is never refused: the tokens of the
// captain are tied to the team until then. Leaving as a member is free.
func (s *Service) LeaveTeam(ctx context.Context, tournamentID, teamID, userID int64, isMemberExpected bool) (isDissolved bool, err error) {
	change, err := s.store.LeaveTeam(ctx, tournamentID, teamID, userID, isMemberExpected)
	if err != nil {
		return false, err
	}
	isDissolved = change.Kind == TeamChangeDissolved
	if isDissolved {
		s.teamChangeLimiter.Record(ratelimit.UserKey(userID))
	}
	s.reportDissolution(ctx, change)
	return isDissolved, nil
}

// reportDissolution tells the other members if somebody who left dissolved the team as its captain.
func (s *Service) reportDissolution(ctx context.Context, change TeamChange) {
	if change.Kind == TeamChangeDissolved {
		s.reportTeamChange(ctx, change)
	}
}

// RemoveMember lets the captain remove a member, who is told; ErrTooManyTeamChanges, for the other errors see
// Store.RemoveMember.
func (s *Service) RemoveMember(ctx context.Context, tournamentID, teamID, captainUserID, userID int64) error {
	var change TeamChange
	err := s.countTeamChange(captainUserID, func() (bool, error) {
		var err error
		change, err = s.store.RemoveMember(ctx, tournamentID, teamID, captainUserID, userID)
		return true, err
	})
	if err == nil {
		s.reportTeamChange(ctx, change)
	}
	return err
}

// HandOverCaptain lets the captain make another member the captain, who is told. Handing over to oneself changes
// nothing. ErrTooManyTeamChanges, for the other errors see Store.HandOverCaptain.
func (s *Service) HandOverCaptain(ctx context.Context, tournamentID, teamID, captainUserID, newCaptainUserID int64) error {
	var change TeamChange
	err := s.countTeamChange(captainUserID, func() (bool, error) {
		var err error
		change, err = s.store.HandOverCaptain(ctx, tournamentID, teamID, captainUserID, newCaptainUserID)
		return change.Kind != "", err
	})
	if err == nil {
		s.reportTeamChange(ctx, change)
	}
	return err
}

// reportTeamChange fires TeamChanged for a saved change, unless nothing changed or nobody is affected.
func (s *Service) reportTeamChange(ctx context.Context, change TeamChange) {
	if change.Kind != "" && len(change.AffectedUserIDs) > 0 {
		s.TeamChanged.Fire(ctx, change)
	}
}
