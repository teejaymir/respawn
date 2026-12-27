// The orga's interventions in the course of a tournament: next stage, swapping teams, cancelling, disqualifying.

package tournaments

import "context"

// DrawNextSwissRound pairs the next round of a Swiss tournament; for the errors see Store.DrawNextSwissRound.
func (s *Service) DrawNextSwissRound(ctx context.Context, tournamentID, actorUserID int64) error {
	return s.store.DrawNextSwissRound(ctx, tournamentID, actorUserID)
}

// StartPlayoff starts the knockout stage after the group or Swiss stage; for the errors see Store.StartPlayoff.
func (s *Service) StartPlayoff(ctx context.Context, tournamentID, actorUserID int64) error {
	return s.store.StartPlayoff(ctx, tournamentID, actorUserID)
}

// ListSwappableTeams returns the teams that can change places; see Store.ListSwappableTeams for the rules per format.
func (s *Service) ListSwappableTeams(ctx context.Context, tournamentID int64) ([]SwappableTeam, error) {
	return s.store.ListSwappableTeams(ctx, tournamentID)
}

// SwapTeams lets two teams change places; for the errors see Store.SwapTeams.
func (s *Service) SwapTeams(ctx context.Context, tournamentID, firstTeamID, secondTeamID, actorUserID int64) error {
	return s.store.SwapTeams(ctx, tournamentID, firstTeamID, secondTeamID, actorUserID)
}

// CancelTournament cancels a running or finished tournament, with areTokensRefunded giving back all tokens; for the
// errors see Store.CancelTournament.
func (s *Service) CancelTournament(ctx context.Context, tournamentID int64, areTokensRefunded bool, reason string, actorUserID int64) error {
	return s.store.CancelTournament(ctx, tournamentID, areTokensRefunded, reason, actorUserID)
}

// DisqualifyTeam disqualifies a team of a running or finished tournament, with areTokensRefunded giving back its tokens;
// for the errors see Store.DisqualifyTeam.
func (s *Service) DisqualifyTeam(ctx context.Context, tournamentID, teamID int64, areTokensRefunded bool, reason string, actorUserID int64) (isFinished bool, err error) {
	return s.store.DisqualifyTeam(ctx, tournamentID, teamID, areTokensRefunded, reason, actorUserID)
}

// LiftDisqualification takes back a disqualification; for the errors see Store.LiftDisqualification.
func (s *Service) LiftDisqualification(ctx context.Context, tournamentID, teamID, actorUserID int64) error {
	return s.store.LiftDisqualification(ctx, tournamentID, teamID, actorUserID)
}
