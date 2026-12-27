// The service: the recipient sources of a circular mail and how many accounts they stand for.

package circulars

import "context"

// Recipients are the recipient sources of a circular mail and the number of accounts they stand for.
type Recipients struct {
	Sources []Source
	Total   int // accounts, each once: right now, for a sent mail as frozen at sending
}

// LoadRecipients loads the recipient sources of a circular mail with their counts. Those of a draft or a
// planned mail are the ones of now, the columns are only filled at sending.
func (s *Service) LoadRecipients(ctx context.Context, circular CircularMail) (Recipients, error) {
	sources, err := s.store.ListSources(ctx, circular.ID)
	if err != nil {
		return Recipients{}, err
	}
	recipients := Recipients{Sources: sources}
	if circular.IsSent() {
		for _, source := range sources {
			if source.RecipientCount != nil {
				recipients.Total += *source.RecipientCount
			}
		}
		return recipients, nil
	}
	matches, err := listMatches(ctx, s.db, circular.ID)
	if err != nil {
		return Recipients{}, err
	}
	resolution := pickRecipients(matches)
	recipients.Total = len(resolution.Recipients)
	for i := range sources {
		matched, assigned := resolution.MatchedCounts[sources[i].ID], resolution.AssignedCounts[sources[i].ID]
		sources[i].MatchedCount, sources[i].RecipientCount = &matched, &assigned
	}
	return recipients, nil
}

// SourceChoices are the events, groups and roles the forms offer for a new source.
type SourceChoices struct {
	Events []EventChoice
	Groups []Group
	Roles  []Choice
}

// LoadSourceChoices loads what a source can be made of.
func (s *Service) LoadSourceChoices(ctx context.Context) (choices SourceChoices, err error) {
	if choices.Events, err = s.store.ListEventChoices(ctx); err != nil {
		return SourceChoices{}, err
	}
	if choices.Groups, err = s.store.ListGroups(ctx); err != nil {
		return SourceChoices{}, err
	}
	if choices.Roles, err = s.store.ListRoleChoices(ctx); err != nil {
		return SourceChoices{}, err
	}
	return choices, nil
}

// AddSource adds a recipient source to a draft (see Store.AddSource); ErrSourceInvalid if input does not
// name what its kind needs.
func (s *Service) AddSource(ctx context.Context, circularID int64, input SourceInput) error {
	input.Normalize()
	if !input.IsValid() {
		return ErrSourceInvalid
	}
	return s.store.AddSource(ctx, circularID, input)
}

// RemoveSource removes a recipient source from a draft. Errors: ErrNotFound, ErrNotEditable,
// ErrSourceNotFound (also a source of another circular mail).
func (s *Service) RemoveSource(ctx context.Context, circularID, sourceID int64) error {
	return s.store.RemoveSource(ctx, circularID, sourceID)
}
