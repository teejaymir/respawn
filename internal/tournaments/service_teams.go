// The service for what the orga does with teams and entries, and for people who may no longer take part. Nobody is told
// about these changes; the log of the tournament names who made them.

package tournaments

import "context"

// ---------- Entering people ----------

// ListEntryCandidates returns everybody the orga can enter in the tournament, by nickname.
func (s *Service) ListEntryCandidates(ctx context.Context, tournamentID int64) ([]EntryCandidate, error) {
	return s.store.ListEntryCandidates(ctx, tournamentID)
}

// SearchEntryCandidates returns up to limit of them whose nickname contains query; an empty query finds nobody.
func (s *Service) SearchEntryCandidates(ctx context.Context, tournamentID int64, query string, limit int) (candidates []EntryCandidate, hasMore bool, err error) {
	return s.store.SearchEntryCandidates(ctx, tournamentID, query, limit)
}

// EnterParticipant enters a person in a tournament with team size 1; for the errors see Store.EnterParticipant.
func (s *Service) EnterParticipant(ctx context.Context, tournamentID, userID, actorUserID int64) error {
	return s.store.EnterParticipant(ctx, tournamentID, userID, actorUserID)
}

// CreateTeam creates a team with the chosen captain and returns its ID; for the errors see Store.CreateTeam.
func (s *Service) CreateTeam(ctx context.Context, tournamentID, captainUserID int64, name string, actorUserID int64) (int64, error) {
	return s.store.CreateTeam(ctx, tournamentID, captainUserID, name, actorUserID)
}

// AddMember adds a person to a team without its password; for the errors see Store.AddMember.
func (s *Service) AddMember(ctx context.Context, tournamentID, teamID, userID, actorUserID int64) error {
	return s.store.AddMember(ctx, tournamentID, teamID, userID, actorUserID)
}

// ReplaceMember swaps a member for another person; for the errors see Store.ReplaceMember.
func (s *Service) ReplaceMember(ctx context.Context, tournamentID, teamID, userID, replacementUserID, actorUserID int64) error {
	return s.store.ReplaceMember(ctx, tournamentID, teamID, userID, replacementUserID, actorUserID)
}

// ---------- Changing and removing teams ----------

// RenameTeam gives a team a new name; for the errors see Store.RenameTeam.
func (s *Service) RenameTeam(ctx context.Context, tournamentID, teamID int64, name string, actorUserID int64) error {
	return s.store.RenameTeam(ctx, tournamentID, teamID, name, actorUserID)
}

// ChangeCaptain makes a member of the team the captain; for the errors see Store.ChangeCaptain.
func (s *Service) ChangeCaptain(ctx context.Context, tournamentID, teamID, newCaptainUserID, actorUserID int64) error {
	return s.store.ChangeCaptain(ctx, tournamentID, teamID, newCaptainUserID, actorUserID)
}

// RemoveTeam removes a team before the start and refunds everybody; for the errors see Store.RemoveTeam.
func (s *Service) RemoveTeam(ctx context.Context, tournamentID, teamID, actorUserID int64) error {
	return s.store.RemoveTeam(ctx, tournamentID, teamID, actorUserID)
}

// RemoveEntry removes a person before the start, a captain with the whole team; for the errors see Store.RemoveEntry.
func (s *Service) RemoveEntry(ctx context.Context, tournamentID, userID, actorUserID int64) error {
	return s.store.RemoveEntry(ctx, tournamentID, userID, actorUserID)
}

// ListLogEntriesOfTeam returns the newest log entries of a team; hasMore reports whether there are older ones.
func (s *Service) ListLogEntriesOfTeam(ctx context.Context, tournamentID, teamID int64) (logEntries []LogEntry, hasMore bool, err error) {
	return s.store.ListLogEntriesOfTeam(ctx, tournamentID, teamID)
}

// ---------- People who may no longer take part ----------

// RemoveIneligibleEntries removes an account from the open tournaments of the event if its new registration status
// (empty = none) does not allow them, and returns the number of removed entries. Call it after the status is saved:
// see Store.RemoveIneligibleEntries.
func (s *Service) RemoveIneligibleEntries(ctx context.Context, eventID, userID int64, newStatus string) (int, error) {
	return s.store.RemoveIneligibleEntries(ctx, eventID, userID, newStatus)
}

// RemoveIneligible removes everybody from the open tournaments of an event who may no longer take part, and returns the
// number of removed entries. Call it after the event is saved: see Store.RemoveIneligible.
func (s *Service) RemoveIneligible(ctx context.Context, eventID int64) (int, error) {
	return s.store.RemoveIneligible(ctx, eventID)
}
