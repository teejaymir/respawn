// The service: everything that can be done with sponsors and their levels, and the list of the active sponsors
// for the public sidebar.

package sponsors

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/layoutcache"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/web"
)

// Service reads and changes sponsors and levels. A sponsor and the images it reports to the media library
// are saved in one transaction: either both or nothing.
type Service struct {
	db    *pgxpool.Pool
	store *Store
	log   *slog.Logger

	// sidebar holds the active sponsors: they appear on nearly every public page
	sidebar *layoutcache.Cache[[]web.PublicSponsor]
}

// NewService creates the service on the shared connection pool; call ReloadSidebar before the first page.
func NewService(db *pgxpool.Pool, log *slog.Logger) *Service {
	store := NewStore(db)
	return &Service{db: db, store: store, log: log, sidebar: layoutcache.New("sponsor sidebar", store.ListPublicSponsors)}
}

// ---------- Sidebar ----------

// PublicSponsors returns the active sponsors for the sidebar (web.Options.Sponsors). Callers must not modify
// the list.
func (s *Service) PublicSponsors() []web.PublicSponsor { return s.sidebar.Get() }

// ReloadSidebar reads the active sponsors anew. The service does that itself after every change.
func (s *Service) ReloadSidebar(ctx context.Context) error { return s.sidebar.Reload(ctx) }

// ---------- Sponsors ----------

// List returns the sponsors for the filter in the order of their levels.
func (s *Service) List(ctx context.Context, filter ListFilter) ([]Sponsor, error) {
	return s.store.ListSponsors(ctx, filter)
}

// Get returns a sponsor with all details; ErrNotFound.
func (s *Service) Get(ctx context.Context, sponsorID int64) (Sponsor, error) {
	return s.store.GetSponsor(ctx, sponsorID)
}

// Create creates a sponsor without logo and returns its ID. input is normalized (SponsorInput.Normalize);
// what is invalid comes back as web.FieldErrors, also a name that is taken and a level that is gone.
func (s *Service) Create(ctx context.Context, input SponsorInput) (sponsorID int64, err error) {
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		return 0, web.FieldErrors(fieldErrors)
	}
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if sponsorID, err = s.store.CreateSponsorInTx(ctx, tx, input); err != nil {
			return err
		}
		return s.syncMediaUsagesInTx(ctx, tx, sponsorID)
	})
	return sponsorID, s.sidebar.ReloadAfter(ctx, s.log, fieldErrorOf(err))
}

// Update saves the details of a sponsor; the logo remains. Errors as in Create, ErrNotFound if the sponsor
// does not exist (anymore).
//
// loadedAt is updated_at of the sponsor as the form was loaded. If somebody has saved the details since then,
// nothing is saved and ErrChanged comes back – otherwise a stale tab would put a former sponsor back on
// every page. A new logo does not count: it is not part of the form.
func (s *Service) Update(ctx context.Context, sponsorID int64, loadedAt time.Time, input SponsorInput) error {
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		return web.FieldErrors(fieldErrors)
	}
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		updatedAt, err := s.store.LockInTx(ctx, tx, sponsorID)
		if err != nil {
			return err
		}
		if !updatedAt.Equal(loadedAt) {
			return ErrChanged
		}
		if err := s.store.UpdateSponsorInTx(ctx, tx, sponsorID, input); err != nil {
			return err
		}
		return s.syncMediaUsagesInTx(ctx, tx, sponsorID)
	})
	return s.sidebar.ReloadAfter(ctx, s.log, fieldErrorOf(err))
}

// fieldErrorOf turns the errors that only show up when saving into field errors of the form.
func fieldErrorOf(err error) error {
	switch {
	case errors.Is(err, ErrNameTaken):
		return web.FieldErrors{"name": messages.Text("sponsors.name_taken")}
	case errors.Is(err, ErrLevelNotFound):
		return web.FieldErrors{"level_id": messages.Text("sponsors.level_not_found")}
	case errors.Is(err, ErrLevelNameTaken):
		return web.FieldErrors{"name": messages.Text("sponsors.level_name_taken")}
	}
	return err
}

// SetLogo sets the logo ("" = none); ErrNotFound without sponsor. If the image does not exist (anymore), the
// error is a message for the user (media.LockInTx).
func (s *Service) SetLogo(ctx context.Context, sponsorID int64, mediaID string) error {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := s.store.LockInTx(ctx, tx, sponsorID); err != nil {
			return err
		}
		if mediaID != "" {
			if err := media.LockInTx(ctx, tx, mediaID); err != nil {
				return err
			}
		}
		if err := s.store.SetLogoInTx(ctx, tx, sponsorID, mediaID); err != nil {
			return err
		}
		return s.syncMediaUsagesInTx(ctx, tx, sponsorID)
	})
	return s.sidebar.ReloadAfter(ctx, s.log, err)
}

// Delete deletes a sponsor and its usages in the media library; the images stay there. ErrNotFound if it does
// not exist (anymore).
func (s *Service) Delete(ctx context.Context, sponsorID int64) error {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := s.store.DeleteSponsorInTx(ctx, tx, sponsorID); err != nil {
			return err
		}
		return media.SyncUsagesInTx(ctx, tx, mediaUsageSource, sponsorID, "", "", nil)
	})
	return s.sidebar.ReloadAfter(ctx, s.log, err)
}

// syncMediaUsagesInTx reports logo and images in the info text as one entry to the media library (usage
// record, auto tag "sponsors", deletion protection) – inside the transaction that changes the sponsor, so
// that an image cannot be deleted between saving and reporting it. It comes last: media.SyncUsagesInTx.
func (s *Service) syncMediaUsagesInTx(ctx context.Context, tx pgx.Tx, sponsorID int64) error {
	name, mediaIDs, err := s.store.GetUsageInTx(ctx, tx, sponsorID)
	if err != nil {
		return err
	}
	return media.SyncUsagesInTx(ctx, tx, mediaUsageSource, sponsorID, name, managementSponsorURL(sponsorID), mediaIDs)
}

// ---------- Levels ----------

// ListLevels returns all levels in their order, for the selection in the form.
func (s *Service) ListLevels(ctx context.Context) ([]Level, error) {
	return s.store.ListLevels(ctx)
}

// ListLevelsWithSponsorCounts returns all levels in their order with the number of their sponsors.
func (s *Service) ListLevelsWithSponsorCounts(ctx context.Context) ([]LevelSummary, error) {
	return s.store.ListLevelsWithSponsorCounts(ctx)
}

// CreateLevel creates a level. What is invalid comes back as web.FieldErrors, also a name that is taken.
func (s *Service) CreateLevel(ctx context.Context, input LevelInput) error {
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		return web.FieldErrors(fieldErrors)
	}
	return s.sidebar.ReloadAfter(ctx, s.log, fieldErrorOf(s.store.CreateLevel(ctx, input)))
}

// UpdateLevel renames a level or changes its order, which also sorts the sidebar. Errors as in CreateLevel,
// ErrLevelNotFound if the level does not exist (anymore).
func (s *Service) UpdateLevel(ctx context.Context, levelID int64, input LevelInput) error {
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		return web.FieldErrors(fieldErrors)
	}
	err := s.store.UpdateLevel(ctx, levelID, input)
	if !errors.Is(err, ErrLevelNotFound) { // here the level is the object itself and not a field of the form
		err = fieldErrorOf(err)
	}
	return s.sidebar.ReloadAfter(ctx, s.log, err)
}

// DeleteLevel deletes a level and returns it; its sponsors remain without a level, at the end of the sidebar.
// ErrLevelNotFound if it does not exist (anymore).
func (s *Service) DeleteLevel(ctx context.Context, levelID int64) (Level, error) {
	level, err := s.store.DeleteLevel(ctx, levelID)
	return level, s.sidebar.ReloadAfter(ctx, s.log, err)
}
