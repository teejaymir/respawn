// The service: everything that can be done with the team page and its members.

package team

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/auth"
	"respawn/internal/media"
)

// Service reads the team and changes its details. A photo and its usage in the media library are saved in
// one transaction: either both or nothing.
type Service struct {
	db    *pgxpool.Pool
	store *Store
}

// NewService creates the service on the shared connection pool.
func NewService(db *pgxpool.Pool) *Service {
	return &Service{db: db, store: NewStore(db)}
}

// ---------- Members ----------

// ListPublicMembers returns the members in their order for the public team page: only nickname, motto and photo.
func (s *Service) ListPublicMembers(ctx context.Context) ([]Member, error) {
	return s.store.ListPublicMembers(ctx)
}

// ListMembers returns the members in their order with contact details and roles, for the administration.
func (s *Service) ListMembers(ctx context.Context) ([]Member, error) {
	return s.store.ListMembers(ctx)
}

// GetMember returns a member with contact details and roles; ErrNotFound if the user does not (any more)
// belong to the team.
func (s *Service) GetMember(ctx context.Context, userID int64) (Member, error) {
	return s.store.GetMember(ctx, userID)
}

// GetFormerMember returns somebody who left the team and still has a photo (see FormerMember); ErrNotFound.
func (s *Service) GetFormerMember(ctx context.Context, userID int64) (FormerMember, error) {
	return s.store.GetFormerMember(ctx, userID)
}

// SetMotto saves the motto of a member. An invalid one is a message for the user (NormalizeMotto),
// ErrNotFound as in GetMember.
func (s *Service) SetMotto(ctx context.Context, userID int64, motto string) error {
	motto, err := NormalizeMotto(motto)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := s.store.LockMemberInTx(ctx, tx, userID); err != nil {
			return err
		}
		return s.store.SetMottoInTx(ctx, tx, userID, motto)
	})
}

// SetPhoto sets the photo of a member and reports it to the media library (usage titled with the nickname,
// auto tag "team", deletion protection). ErrNotFound as in GetMember; if the image does not exist (anymore),
// the error is a message for the user (media.LockInTx).
func (s *Service) SetPhoto(ctx context.Context, userID int64, mediaID string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		nickname, err := s.store.LockMemberInTx(ctx, tx, userID)
		if err != nil {
			return err
		}
		if err := media.LockInTx(ctx, tx, mediaID); err != nil {
			return err
		}
		if err := s.store.SetPhotoInTx(ctx, tx, userID, mediaID); err != nil {
			return err
		}
		return media.SyncSingleUsageInTx(ctx, tx, mediaUsageSource, userID, nickname, memberURL(userID), mediaID)
	})
}

// RemovePhoto removes the photo of a current or former member; without a photo nothing happens. The image
// stays in the media library.
func (s *Service) RemovePhoto(ctx context.Context, userID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// Without a photo the usage stays alone: it could belong to the one somebody else is setting right now
		wasRemoved, err := s.store.RemovePhotoInTx(ctx, tx, userID)
		if err != nil || !wasRemoved {
			return err
		}
		return media.SyncSingleUsageInTx(ctx, tx, mediaUsageSource, userID, "", "", "")
	})
}

// ---------- Order ----------

// Move moves a member one place forward (direction -1) or
// back (+1). Afterwards all members get a fixed position 1…n – also
// those who had none so far. This keeps the order unambiguous, even if
// someone joins the team later (they then land at the end). ErrNotFound as in GetMember.
func (s *Service) Move(ctx context.Context, userID int64, direction int) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Load the current order and swap the two places
		memberIDs, err := s.store.LockMemberIDsInTx(ctx, tx)
		if err != nil {
			return err
		}
		currentIndex := slices.Index(memberIDs, userID)
		if currentIndex < 0 {
			return ErrNotFound
		}
		targetIndex := currentIndex + direction
		if targetIndex < 0 || targetIndex >= len(memberIDs) {
			return nil // already at the very front or back
		}
		memberIDs[currentIndex], memberIDs[targetIndex] = memberIDs[targetIndex], memberIDs[currentIndex]

		// 2. Rewrite all positions
		return s.store.SavePositionsInTx(ctx, tx, memberIDs)
	})
}

// Reorder saves the order set via drag & drop. requestedMemberIDs is the wish of the browser and therefore
// untrusted input (see orderMembers).
func (s *Service) Reorder(ctx context.Context, requestedMemberIDs []int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		currentMemberIDs, err := s.store.LockMemberIDsInTx(ctx, tx)
		if err != nil {
			return err
		}
		return s.store.SavePositionsInTx(ctx, tx, orderMembers(currentMemberIDs, requestedMemberIDs))
	})
}

// orderMembers returns the current members in the requested order:
//   - only IDs of current members count, so no team_profiles row is ever created for an arbitrary user ID;
//   - members the request does not name (e.g. someone who joined the team while the page was open) follow in
//     their previous order, so nobody is lost or shuffled by a stale page.
func orderMembers(currentMemberIDs, requestedMemberIDs []int64) []int64 {
	orderedMemberIDs := make([]int64, 0, len(currentMemberIDs))
	for _, memberID := range slices.Concat(requestedMemberIDs, currentMemberIDs) {
		if slices.Contains(currentMemberIDs, memberID) && !slices.Contains(orderedMemberIDs, memberID) {
			orderedMemberIDs = append(orderedMemberIDs, memberID)
		}
	}
	return orderedMemberIDs
}

// ---------- Team photo ----------

// GetGroupPhoto returns the team photo with its caption; without one, MediaID is empty.
func (s *Service) GetGroupPhoto(ctx context.Context) (GroupPhoto, error) {
	return s.store.GetGroupPhoto(ctx)
}

// SetGroupPhoto sets the team photo ("" = none) and reports it to the media library; the caption stays. If the
// image does not exist (anymore), the error is a message for the user (media.LockInTx).
func (s *Service) SetGroupPhoto(ctx context.Context, mediaID string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := s.store.LockGroupPhotoInTx(ctx, tx); err != nil {
			return err
		}
		if err := s.store.SetGroupPhotoInTx(ctx, tx, mediaID); err != nil {
			return err
		}
		if mediaID != "" {
			if err := media.LockInTx(ctx, tx, mediaID); err != nil {
				return err
			}
		}
		return media.SyncSingleUsageInTx(ctx, tx, mediaUsageSource, groupPhotoSourceID, "", groupPhotoURL, mediaID)
	})
}

// SetGroupPhotoCaption saves the caption of the team photo ("" = none). An invalid one is a message for the
// user (NormalizeCaption).
func (s *Service) SetGroupPhotoCaption(ctx context.Context, caption string) error {
	caption, err := NormalizeCaption(caption)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error { return s.store.SetGroupPhotoCaptionInTx(ctx, tx, caption) })
}

// ---------- Deleted accounts ----------

// init registers the clean-up for deleted accounts: team_profiles disappears
// by ON DELETE CASCADE, but the usage record of the photo has no foreign key to
// the account and would otherwise keep the image blocked forever (with a link
// to a page that answers 404).
func init() {
	auth.OnUserDeletion(forgetMemberPhotoUsageInTx)
}

// forgetMemberPhotoUsageInTx removes the usage of a deleted account's photo
// from the media library, inside the transaction of the deletion.
func forgetMemberPhotoUsageInTx(ctx context.Context, tx pgx.Tx, userID int64) error {
	return media.SyncUsagesInTx(ctx, tx, mediaUsageSource, userID, "", "", nil)
}
