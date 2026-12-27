// The use cases of highscore tournaments: submit values, decide on them and end a tournament when its end time is reached.

package tournaments

import "context"

// ListHighscoreEntries returns the submissions of a tournament for the review, open ones first; hasMore reports whether
// there are more than shown.
func (s *Service) ListHighscoreEntries(ctx context.Context, tournamentID int64) (entries []HighscoreEntry, hasMore bool, err error) {
	return s.store.ListHighscoreEntries(ctx, tournamentID)
}

// ListHighscoreEntriesOfTeam returns the submissions of a team, newest first.
func (s *Service) ListHighscoreEntriesOfTeam(ctx context.Context, tournamentID, teamID int64) (entries []HighscoreEntry, hasMore bool, err error) {
	return s.store.ListHighscoreEntriesOfTeam(ctx, tournamentID, teamID)
}

// ListConfirmedHighscoreEntries returns every confirmed value – what the highscore list is built from.
func (s *Service) ListConfirmedHighscoreEntries(ctx context.Context, tournamentID int64) ([]HighscoreEntry, error) {
	return s.store.ListConfirmedHighscoreEntries(ctx, tournamentID)
}

// SubmitHighscore lets the captain submit a value, which the orga confirms; for the errors see Store.SubmitHighscore.
func (s *Service) SubmitHighscore(ctx context.Context, tournamentID, userID int64, input HighscoreInput) error {
	return s.store.SubmitHighscore(ctx, tournamentID, userID, input)
}

// ConfirmHighscore confirms a submitted value; for the errors see Store.ConfirmHighscore.
func (s *Service) ConfirmHighscore(ctx context.Context, tournamentID, entryID, actorUserID int64) error {
	return s.store.ConfirmHighscore(ctx, tournamentID, entryID, actorUserID)
}

// RejectHighscore rejects a value or withdraws a confirmed one (isWithdrawal); for the errors see Store.RejectHighscore.
func (s *Service) RejectHighscore(ctx context.Context, tournamentID, entryID int64, reason string, actorUserID int64) (isWithdrawal bool, err error) {
	return s.store.RejectHighscore(ctx, tournamentID, entryID, reason, actorUserID)
}

// EnterHighscore enters a value for a team, confirmed at once; for the errors see Store.EnterHighscore.
func (s *Service) EnterHighscore(ctx context.Context, tournamentID, teamID int64, input HighscoreInput, actorUserID int64) error {
	return s.store.EnterHighscore(ctx, tournamentID, teamID, input, actorUserID)
}

// FinishExpiredHighscoreTournaments ends the highscore tournaments whose end time is reached and returns their number.
// One that fails does not stop the others. Called by a ticker.
func (s *Service) FinishExpiredHighscoreTournaments(ctx context.Context) (int, error) {
	return s.store.FinishExpiredHighscoreTournaments(ctx)
}
