// The service for setting up a tournament (orga): the tournament itself, its seeding list, the draw and the start.

package tournaments

import (
	"context"
	"math/rand/v2"
)

// ---------- The tournament ----------

// CreateTournament creates a tournament in the event and returns its ID; for the errors see Store.CreateTournament.
// Check the input with Validate first.
func (s *Service) CreateTournament(ctx context.Context, eventID int64, input TournamentInput) (int64, error) {
	return s.store.CreateTournament(ctx, eventID, input)
}

// UpdateTournament changes a tournament in the registration phase; for the errors see Store.UpdateTournament.
// Check the input with Validate first.
func (s *Service) UpdateTournament(ctx context.Context, tournamentID int64, input TournamentInput, actorUserID int64) error {
	return s.store.UpdateTournament(ctx, tournamentID, input, actorUserID)
}

// UpgradeTournament switches a tournament to the newest version of its template, changes nothing else and returns the
// number of the version; for the errors see Store.UpgradeTournament.
func (s *Service) UpgradeTournament(ctx context.Context, tournamentID, actorUserID int64) (version int, err error) {
	return s.store.UpgradeTournament(ctx, tournamentID, actorUserID)
}

// DeleteTournament deletes a tournament that is not running; all tokens are refunded. Errors: ErrTournamentNotFound,
// ErrAlreadyStarted.
func (s *Service) DeleteTournament(ctx context.Context, tournamentID int64) error {
	return s.store.DeleteTournament(ctx, tournamentID)
}

// ListLogEntries returns the newest log entries of a tournament; hasMore reports whether there are older ones.
func (s *Service) ListLogEntries(ctx context.Context, tournamentID int64) (logEntries []LogEntry, hasMore bool, err error) {
	return s.store.ListLogEntries(ctx, tournamentID)
}

// ---------- Seeding ----------

// AddSeededTeam puts a team at the end of the seeding list; for the errors see Store.AddSeededTeam.
func (s *Service) AddSeededTeam(ctx context.Context, tournamentID, teamID int64) error {
	return s.store.AddSeededTeam(ctx, tournamentID, teamID)
}

// RemoveSeededTeam takes a team off the seeding list. Errors as AddSeededTeam.
func (s *Service) RemoveSeededTeam(ctx context.Context, tournamentID, teamID int64) error {
	return s.store.RemoveSeededTeam(ctx, tournamentID, teamID)
}

// MoveSeededTeam moves a team one place up or down in the seeding list. Errors as AddSeededTeam.
func (s *Service) MoveSeededTeam(ctx context.Context, tournamentID, teamID int64, isUp bool) error {
	return s.store.MoveSeededTeam(ctx, tournamentID, teamID, isUp)
}

// ReorderSeeding saves the order of the seeding list after drag & drop; see Store.ReorderSeeding for teams that are
// missing or not seeded.
func (s *Service) ReorderSeeding(ctx context.Context, tournamentID int64, requestedTeamIDs []int64) error {
	return s.store.ReorderSeeding(ctx, tournamentID, requestedTeamIDs)
}

// ---------- Draw and start ----------

// shuffleTeamIDs shuffles the teams for the bracket (math/rand/v2 is random without a seed;
// cryptographic strength is not needed for the draw).
func shuffleTeamIDs(teamIDs []int64) {
	rand.Shuffle(len(teamIDs), func(i, j int) { teamIDs[i], teamIDs[j] = teamIDs[j], teamIDs[i] })
}

// Draw creates the bracket, which only the orga sees until the start; for the errors see Store.Draw.
func (s *Service) Draw(ctx context.Context, tournamentID, actorUserID int64) error {
	return s.store.Draw(ctx, tournamentID, shuffleTeamIDs, actorUserID)
}

// Start starts a tournament, drawing it first if that has not happened; for the errors see Store.Start.
func (s *Service) Start(ctx context.Context, tournamentID, actorUserID int64) error {
	return s.store.Start(ctx, tournamentID, shuffleTeamIDs, actorUserID)
}

// ResetTournament discards bracket and submissions; the tournament is back in the registration phase. Also takes back a
// draw. For the errors see Store.ResetTournament.
func (s *Service) ResetTournament(ctx context.Context, tournamentID int64, reason string, actorUserID int64) error {
	return s.store.ResetTournament(ctx, tournamentID, reason, actorUserID)
}
