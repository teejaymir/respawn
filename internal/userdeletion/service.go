// The deletion sequence and the clean-up of accounts that were never confirmed.

package userdeletion

import (
	"context"
	"errors"
	"log/slog"
	"slices"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/auth"
	"respawn/internal/discord"
	"respawn/internal/discordsync"
	"respawn/internal/keycloaksync"
)

// maxAccountsPerRun caps one ticker run so a large backlog never blocks the minute tick.
const maxAccountsPerRun = 50

// Service deletes accounts. The sync services and the Discord service are nil-safe (their
// methods do nothing without a connection), so none of them needs a guard here.
type Service struct {
	store        *Store
	authStore    *auth.Store
	keycloakSync *keycloaksync.Service
	discordSync  *discordsync.Service
	discord      *discord.Service
	log          *slog.Logger
}

// NewService creates the deletion service.
func NewService(db *pgxpool.Pool, authStore *auth.Store, keycloakSync *keycloaksync.Service, discordSync *discordsync.Service, discordService *discord.Service, log *slog.Logger) *Service {
	return &Service{store: newStore(db), authStore: authStore, keycloakSync: keycloakSync, discordSync: discordSync, discord: discordService, log: log}
}

// Delete removes the account including its Keycloak and Discord side. The refusals of the
// store (auth.ErrLastSuperuser, auth.ErrFirstAdmin) are returned unchanged.
func (s *Service) Delete(ctx context.Context, user auth.User) error {
	return s.deleteAfter(ctx, user, locksBeforeAccount)
}

// deleteAfter is the sequence of Delete with the locks to take before the account. One of them may
// also refuse the deletion with an error; then Keycloak and Discord get back what they had.
func (s *Service) deleteAfter(ctx context.Context, user auth.User, lockFirst []auth.UserDeletionHook) error {
	// 1. Linked accounts are disabled in Keycloak first; if that fails nothing is deleted,
	//    because the person could otherwise still log in to other apps through Keycloak
	shouldEnableAgain, err := s.keycloakSync.PrepareUserDeletion(ctx, user)
	if err != nil {
		return ErrKeycloakUnavailable
	}
	// 2. The Discord member loses its roles and nickname while the link still names it – the
	//    deletion removes the link. Best effort: Discord never blocks the deletion.
	if link, err := s.discord.GetLink(ctx, user.ID); err == nil {
		s.discordSync.RemoveMember(ctx, link.DiscordUserID)
	}
	// 3. Delete locally; if the store refuses, the account stays but was disabled in Keycloak
	//    and cleared in Discord: undo that
	keycloakSubject, err := s.authStore.DeleteUser(ctx, user.ID, lockFirst...)
	if err != nil {
		s.keycloakSync.RestoreAfterRefusedDeletion(ctx, user.ID, shouldEnableAgain)
		s.discordSync.SyncUser(ctx, user.ID)
		return err
	}
	// 4. A synchronisation since step 1 saw an active account and enabled it in Keycloak again, or linked it only then
	s.keycloakSync.FinishUserDeletion(ctx, user.ID, keycloakSubject)
	return nil
}

// DeleteExpiredUnconfirmedAccounts deletes accounts whose e-mail address stayed unconfirmed
// for more than unconfirmedAccountLifetimeDays and returns the IDs it deleted. Such accounts
// cannot log in but would block their address and nickname forever.
//
// Which accounts are kept anyway says expiredUnconfirmedCondition. It is checked again within each
// deletion: requests to Keycloak and Discord lie in between, enough time to confirm an address. A
// failure for one account (for example Keycloak not reachable) is logged and the account is retried by
// the next run.
func (s *Service) DeleteExpiredUnconfirmedAccounts(ctx context.Context) ([]int64, error) {
	// 1. Find the candidates
	candidateIDs, err := s.store.listExpiredUnconfirmedAccountIDs(ctx, maxAccountsPerRun)
	if err != nil {
		return nil, err
	}

	// 2. Delete them one by one; one failure never stops the others
	lockFirst := slices.Concat(locksBeforeAccount, []auth.UserDeletionHook{lockExpiredUnconfirmedInTx})
	var deletedUserIDs []int64
	for _, userID := range candidateIDs {
		user, err := s.authStore.GetUser(ctx, userID)
		if err != nil {
			s.log.Warn("loading unconfirmed account failed", "user_id", userID, "error", err)
			continue
		}
		err = s.deleteAfter(ctx, user, lockFirst)
		if errors.Is(err, errNoLongerExpired) {
			s.log.Info("unconfirmed account kept, it changed meanwhile", "user_id", userID)
			continue
		}
		if err != nil {
			s.log.Warn("deleting unconfirmed account failed", "user_id", userID, "error", err)
			continue
		}
		deletedUserIDs = append(deletedUserIDs, userID)
	}
	return deletedUserIDs, nil
}
