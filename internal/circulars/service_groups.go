// The service: the own recipient groups and their members.

package circulars

import (
	"context"
	"time"

	"respawn/web"
)

// ListGroups returns all groups by name.
func (s *Service) ListGroups(ctx context.Context) ([]Group, error) {
	return s.store.ListGroups(ctx)
}

// GetGroup returns one group or ErrGroupNotFound.
func (s *Service) GetGroup(ctx context.Context, groupID int64) (Group, error) {
	return s.store.GetGroup(ctx, groupID)
}

// CreateGroup creates a group and returns its ID. input is normalized (GroupInput.Normalize); what is
// invalid comes back as web.FieldErrors. Errors: ErrGroupNameTaken, ErrTooManyGroups.
func (s *Service) CreateGroup(ctx context.Context, input GroupInput) (int64, error) {
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		return 0, web.FieldErrors(fieldErrors)
	}
	return s.store.CreateGroup(ctx, input)
}

// RenameGroup changes the name of a group and returns its new state (updated_at); input as in CreateGroup.
// loadedAt is updated_at of the group as the form was loaded: ErrOutdated if somebody renamed it since then.
// Errors: also ErrGroupNotFound and ErrGroupNameTaken.
func (s *Service) RenameGroup(ctx context.Context, groupID int64, loadedAt time.Time, input GroupInput) (updatedAt time.Time, err error) {
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		return time.Time{}, web.FieldErrors(fieldErrors)
	}
	return s.store.RenameGroup(ctx, groupID, loadedAt, input)
}

// DeleteGroup deletes a group with its members (see Store.DeleteGroup); ErrGroupNotFound.
func (s *Service) DeleteGroup(ctx context.Context, groupID int64) error {
	return s.store.DeleteGroup(ctx, groupID)
}

// ---------- Members ----------

// ListMembers returns the members of a group by nickname.
func (s *Service) ListMembers(ctx context.Context, groupID int64) ([]GroupMember, error) {
	return s.store.ListMembers(ctx, groupID)
}

// SearchMemberCandidates returns active accounts that can be added to a group (see
// Store.SearchMemberCandidates); hasMore says there are further hits.
func (s *Service) SearchMemberCandidates(ctx context.Context, groupID int64, query string) (candidates []MemberCandidate, hasMore bool, err error) {
	return s.store.SearchMemberCandidates(ctx, groupID, query)
}

// AddMember puts an active account into a group (see Store.AddMember).
func (s *Service) AddMember(ctx context.Context, groupID, userID int64) error {
	return s.store.AddMember(ctx, groupID, userID)
}

// RemoveMember takes an account out of a group; ErrMemberNotFound if it is not in it.
func (s *Service) RemoveMember(ctx context.Context, groupID, userID int64) error {
	return s.store.RemoveMember(ctx, groupID, userID)
}
