// The use cases of the matches: read them, report a result as a team; confirm, enter and reset it, award a walkover
// and save the note as the orga.

package tournaments

import "context"

// ListMatches returns all matches of a tournament in the order they are played.
func (s *Service) ListMatches(ctx context.Context, tournamentID int64) ([]Match, error) {
	return s.store.ListMatches(ctx, tournamentID)
}

// ListLogEntriesOfMatch returns the newest log entries of a match; hasMore reports whether there are older ones.
func (s *Service) ListLogEntriesOfMatch(ctx context.Context, tournamentID, matchID int64) (logEntries []LogEntry, hasMore bool, err error) {
	return s.store.ListLogEntriesOfMatch(ctx, tournamentID, matchID)
}

// ReportScore lets the captain of one of the two teams report the result; for the errors see Store.ReportScore.
func (s *Service) ReportScore(ctx context.Context, tournamentID, matchID, userID int64, expectedTeams ExpectedTeams, input ReportInput) error {
	return s.store.ReportScore(ctx, tournamentID, matchID, userID, expectedTeams, input)
}

// ConfirmScore confirms the report shownScore for the orga; for the errors see Store.ConfirmScore. isFinished reports
// whether this has finished the tournament (as in SaveScore and SetWalkover).
func (s *Service) ConfirmScore(ctx context.Context, intervention MatchIntervention, shownScore ScoreInput) (isFinished bool, err error) {
	return s.store.ConfirmScore(ctx, intervention, shownScore)
}

// SaveScore enters or corrects a result for the orga. If follow-up matches would be reset that the intervention does not
// name, *FollowUpResetError lists them; for the other errors see Store.SaveScore.
func (s *Service) SaveScore(ctx context.Context, intervention MatchIntervention, score ScoreInput) (isFinished bool, err error) {
	return s.store.SaveScore(ctx, intervention, score)
}

// SetWalkover awards a match to a team without points; confirmation as in SaveScore, errors see Store.SetWalkover.
func (s *Service) SetWalkover(ctx context.Context, intervention MatchIntervention, winnerTeamID int64) (isFinished bool, err error) {
	return s.store.SetWalkover(ctx, intervention, winnerTeamID)
}

// ResetMatch sets a decided or reported match back to open; confirmation as in SaveScore, errors see Store.ResetMatch.
func (s *Service) ResetMatch(ctx context.Context, intervention MatchIntervention) error {
	return s.store.ResetMatch(ctx, intervention)
}

// SaveMatchNote saves the note of a match, which everyone sees; for the errors see Store.SaveMatchNote.
func (s *Service) SaveMatchNote(ctx context.Context, tournamentID, matchID int64, note string, actorUserID int64) error {
	return s.store.SaveMatchNote(ctx, tournamentID, matchID, note, actorUserID)
}
