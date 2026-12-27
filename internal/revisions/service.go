// The service: reads versions for the list and the comparison.

package revisions

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/web"
)

// Service reads versions. The areas record and remove them in the transaction in which they save or
// delete the entry (RecordInTx, DeleteAllInTx).
type Service struct {
	store *Store
}

// NewService creates the service on the shared connection pool.
func NewService(db *pgxpool.Pool) *Service {
	return &Service{store: NewStore(db)}
}

// ---------- Reading ----------

// versionsPerPage: versions per page of the version list.
const versionsPerPage = 10

// ListedVersion is a version in the list with its changes compared to the version before it.
type ListedVersion struct {
	Revision
	Changes  Changes
	IsLatest bool
}

// Page is one page of the version list.
type Page struct {
	Versions []ListedVersion // newest first
	Total    int             // versions on all pages
}

// ListPage returns a page of the versions of an entry (page 1 = newest).
func (s *Service) ListPage(ctx context.Context, kind string, entityID int64, page int) (Page, error) {
	revisions, total, err := s.store.ListPage(ctx, kind, entityID, versionsPerPage, web.Offset(page, versionsPerPage))
	if err != nil {
		return Page{}, err
	}
	return Page{Versions: compareWithPrevious(revisions, versionsPerPage, page == 1), Total: total}, nil
}

// compareWithPrevious turns a page from Store.ListPage (newest first) into at most perPage versions with
// their changes. The version after the last one only serves as its predecessor; a version without one is
// the first. The newest version of all is the first one on the first page.
func compareWithPrevious(revisions []Revision, perPage int, isFirstPage bool) []ListedVersion {
	var versions []ListedVersion
	for index, revision := range revisions[:min(len(revisions), perPage)] {
		var previous *Snapshot
		if index+1 < len(revisions) {
			previous = &revisions[index+1].Snapshot
		}
		versions = append(versions, ListedVersion{
			Revision: revision,
			Changes:  compareSnapshots(previous, revision.Snapshot),
			IsLatest: isFirstPage && index == 0,
		})
	}
	return versions
}

// Comparison is a version next to the one before it.
type Comparison struct {
	Revision Revision
	Previous *Revision // nil for version 1
	Changes  Changes
	Blocks   []Block // the text line by line, long unchanged parts collapsed
	IsLatest bool
}

// Compare returns a version of an entry compared to the one before it; ErrNotFound if it does not exist.
func (s *Service) Compare(ctx context.Context, kind string, entityID, version int64) (Comparison, error) {
	// 1. The version, the one before it and whether there is a newer one
	revision, err := s.store.Get(ctx, kind, entityID, version)
	if err != nil {
		return Comparison{}, err
	}
	latestVersion, err := s.store.LatestVersion(ctx, kind, entityID)
	if err != nil {
		return Comparison{}, err
	}
	comparison := Comparison{Revision: revision, IsLatest: revision.Version == latestVersion}
	if previous, err := s.store.Get(ctx, kind, entityID, version-1); err == nil {
		comparison.Previous = &previous
	} else if !errors.Is(err, ErrNotFound) {
		return Comparison{}, err
	}

	// 2. Compare
	var previousSnapshot *Snapshot
	previousBody := ""
	if comparison.Previous != nil {
		previousSnapshot = &comparison.Previous.Snapshot
		previousBody = comparison.Previous.Body
	}
	comparison.Changes = compareSnapshots(previousSnapshot, revision.Snapshot)
	comparison.Blocks = collapseUnchanged(diffLines(previousBody, revision.Body))
	return comparison, nil
}

// Get returns a version of an entry, to restore it; ErrNotFound if it does not exist.
func (s *Service) Get(ctx context.Context, kind string, entityID, version int64) (Revision, error) {
	return s.store.Get(ctx, kind, entityID, version)
}
