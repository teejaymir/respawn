// Deleting an account, with the clean-up hooks: other areas register what the database
// cannot remove by itself when an account is deleted (rows without a foreign
// key to users, e.g. the usage record of a team photo in the media library).
// auth only runs the hooks and imports none of these areas. The locks of other areas that come
// before the account are passed in the same way (DeleteUser, internal/userdeletion/locks.go).

package auth

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
)

// DeleteUser deletes an account including roles and sessions – but never the last
// administrator (ErrLastSuperuser) and never the first administrator (ErrFirstAdmin).
// The clean-up hooks of other areas run in the same transaction (see OnUserDeletion).
//
// lockFirst locks, in the given order, the rows of other areas that the cascade of the deletion
// reaches. They come before the account: everybody who works on such a row holds it while they wait
// for the account (a foreign key is enough), so the opposite order could make both wait for each
// other. Until the account is locked, further rows can appear (a new team, a ticket assigned just now),
// so lockFirst runs a second time after it, now without waiting. If somebody already holds one of these
// rows, the transaction gives everything back and starts again, and then finds the row in time.
// Locks and hooks only work in the database, so repeating them has no effect outside.
//
// keycloakSubject is the Keycloak account the deleted account was linked to in the end, empty if there was none: it may have been
// linked after the caller had loaded it.
func (s *Store) DeleteUser(ctx context.Context, id int64, lockFirst ...UserDeletionHook) (keycloakSubject string, err error) {
	err = database.RetryOnLockConflict(ctx, func() error {
		keycloakSubject, err = s.deleteUserOnce(ctx, id, lockFirst)
		return err
	})
	if err != nil {
		return "", err
	}
	return keycloakSubject, nil
}

// deleteUserOnce is one attempt of DeleteUser.
func (s *Store) deleteUserOnce(ctx context.Context, id int64, lockFirst []UserDeletionHook) (keycloakSubject string, err error) {
	err = s.withSuperuserCheck(ctx, func(tx pgx.Tx) error {
		// 1. The first administrator stays
		var isFirstAdmin bool
		if err := tx.QueryRow(ctx, `SELECT is_first_admin FROM users WHERE id = $1`, id).Scan(&isFirstAdmin); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if isFirstAdmin {
			return ErrFirstAdmin
		}

		// 2. Lock what names the account, then the account itself. From here on nothing new can refer to it: a row
		// that does needs the account, or one that step 3 locks (a shift entry needs the registration)
		if err := runUserDeletionHooks(ctx, tx, id, lockFirst); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, id); err != nil {
			return err
		}

		// 3. The same once more for what appeared before the account was locked
		if err := database.WithoutWaiting(ctx, tx, func() error { return runUserDeletionHooks(ctx, tx, id, lockFirst) }); err != nil {
			return err
		}

		// 4. Delete, then clean up what the cascade cannot reach
		err := tx.QueryRow(ctx, `DELETE FROM users WHERE id = $1 RETURNING COALESCE(keycloak_subject, '')`, id).Scan(&keycloakSubject)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		return runUserDeletionHooks(ctx, tx, id, userDeletionHooks)
	})
	return keycloakSubject, err
}

// ---------- Clean-up hooks ----------

// UserDeletionHook works on the data of one area inside the transaction of Store.DeleteUser,
// before the account is deleted (lockFirst) or after the account row is gone (OnUserDeletion). An
// error rolls back the whole deletion. The transaction may run again, so a hook only works in the
// database. Those of lockFirst run twice in every attempt and have to bear that.
type UserDeletionHook func(ctx context.Context, tx pgx.Tx, userID int64) error

// userDeletionHooks contains all hooks registered via OnUserDeletion, in registration order.
var userDeletionHooks []UserDeletionHook

// OnUserDeletion registers a hook. Like Define, call it only during package
// initialization (init), so that every hook is known before the first request.
func OnUserDeletion(hook UserDeletionHook) {
	userDeletionHooks = append(userDeletionHooks, hook)
}

// runUserDeletionHooks runs hooks for an account in their order.
func runUserDeletionHooks(ctx context.Context, tx pgx.Tx, userID int64, hooks []UserDeletionHook) error {
	for _, hook := range hooks {
		if err := hook(ctx, tx, userID); err != nil {
			return err
		}
	}
	return nil
}
